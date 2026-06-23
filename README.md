# Landlord Go Mailing Service (`go-meil`)

A highly performant, concurrent, and rate-limited email queue and API service built in Go. It utilizes Google Cloud Firestore as its persistent storage, transaction queue, and audit log layer. It is designed for reliable, distributed email processing with automatic retries, concurrency control, and global rate-limiting.

---

## Key Features

- **REST API Endpoint**: Quick and simple endpoint to queue email jobs (`POST /api/send`), fetch mail status (`GET /api/status/{id}`), and query complete event logs (`GET /api/logs/{id}`).
- **Transaction-Safe Queue Poller**: Periodically fetches pending jobs and uses Firestore transactions to lease/lock them. Multiple running instances of this service can scale horizontally without duplicate processing.
- **Worker Pool**: Spawns concurrent, configurable worker goroutines to process and send emails in parallel.
- **Global Rate Limiting**: Limit the maximum number of emails dispatched per second to stay within SMTP provider limits.
- **Robust Error Handling & Retries**: Tracks delivery failures, saves last-known errors to Firestore, and retries up to a configured threshold.
- **Audit Logs**: Automatically logs every lifecycle state change (`queued`, `processing_start`, `sent_success`, `send_failed_retry`, `send_failed_permanent`, `orphaned_reset`) to a dedicated Firestore collection.
- **Orphaned Job Recovery**: Scans for and resets jobs stuck in the `processing` state (e.g., due to an abrupt container/server crash) back to `pending`.
- **Mock Fallback**: Automatically falls back to a mock logging mailer if SMTP credentials are left blank, making local development and testing painless.

---

## Architecture Diagram

```
                 +-------------------+
                 |    HTTP Client    |
                 +---------+---------+
                           |
                           v  (POST /api/send)
                 +---------+---------+
                 |    API Server     |
                 +---------+---------+
                           |
                           v  (Writes queue items & audit logs)
                 +---------+---------+
                 |     Firestore     | <========================================+
                 +---------+---------+                                          |
                           ^                                                    |
                           |  (Periodic poll & transactional lock)              |
                 +---------+---------+                                          |
                 |   Queue Poller    |                                          |
                 +---------+---------+                                          |
                           |                                                    |
                           v  (Dispatches via Go channels)                      |
                 +---------+---------+                                          |
                 |    Worker Pool    |                                          |
                 +----+-----------+--+                                          |
                      |           |                                             |
                      v           v                                             |
                  [Worker 1]  [Worker 2] ...                                    |
                      |           |                                             |
                      |           v (Delivers HTML/text emails)                 |
                      |     +-----+-------------+                               |
                      |     |    SMTP Server    |                               |
                      |     +-------------------+                               |
                      |                                                         |
                      +---------------------------------------------------------+
                                    (Updates job status & deletes on success)
```

---

## Firestore Schema

The service relies on three collections in your Firestore database:

### 1. `mail_queue`
Stores active email jobs. When a job is successfully sent, it is atomically archived into `sent_mails` and deleted from `mail_queue`.
- `id` (string): Firestore auto-generated ID.
- `to` (array of strings): Recipient email addresses.
- `cc` (array of strings, optional): CC email addresses.
- `bcc` (array of strings, optional): BCC email addresses.
- `subject` (string): Email subject line.
- `body` (string): HTML or plaintext body.
- `status` (string): One of `pending`, `processing`, or `failed`.
- `retries` (integer): Number of failed attempts.
- `max_retries` (integer): Maximum retry threshold.
- `last_error` (string, optional): Error message from the last failed attempt.
- `created_at` (timestamp): Queue entry creation time.
- `updated_at` (timestamp): Last modification time.

### 2. `sent_mails`
Stores archive of successfully delivered emails.
- `id` (string): Kept identical to the original `mail_queue` document ID.
- `to` / `cc` / `bcc` / `subject` / `body` (fields matched from original job).
- `sent_at` (timestamp): Time when the email was successfully sent.
- `retries` (integer): Total retries taken to deliver.
- `original_created_at` (timestamp): The original queue entry creation time.

### 3. `audit_logs`
Logs detailed tracking events for auditability.
- `id` (string): Firestore auto-generated ID.
- `mail_id` (string): ID of the corresponding mail job.
- `action` (string): Event type (`queued`, `processing_start`, `sent_success`, `send_failed_retry`, `send_failed_permanent`, `orphaned_reset`).
- `details` (string): Detailed message (e.g. error trace, worker ID).
- `timestamp` (timestamp): Event emission time.

---

## Configuration (Environment Variables)

Configuration is managed via environment variables. You can also place a `.env` file in the root directory.

| Variable Name | Description | Default Value |
| :--- | :--- | :--- |
| `PORT` | The port the HTTP API server binds to. | `8080` |
| `FIREBASE_CREDENTIALS_PATH` | Path to the Firebase service account JSON file. | `firebase/go-meil-firebase-adminsdk-fbsvc-b54b2ca51e.json` |
| `FIREBASE_PROJECT_ID` | Your Google Cloud / Firebase Project ID. | `landlord-go-mailing-service` |
| `SMTP_HOST` | Host address of your SMTP server. | `smtp.gmail.com` |
| `SMTP_PORT` | Port of your SMTP server. | `587` |
| `SMTP_USERNAME` | SMTP authentication username. If empty, Mock Mailer is used. | *Empty* (triggers Mock Mailer) |
| `SMTP_PASSWORD` | SMTP authentication password. | *Empty* |
| `SMTP_FROM_EMAIL` | Sender email address (`From` header). | `noreply@example.com` |
| `SMTP_FROM_NAME` | Sender display name. | `Mailing Service` |
| `CRON_INTERVAL` | Cron schedule for polling the Firestore database (supports seconds). | `*/10 * * * * *` (every 10 seconds) |
| `POLL_LIMIT` | Maximum number of pending jobs pulled per poller cycle. | `50` |
| `WORKER_COUNT` | Number of concurrent worker goroutines. | `5` |
| `RATE_LIMIT_PER_SEC` | Max emails dispatched globally per second across all workers. | `10` |
| `MAX_RETRIES` | Default retry limit per job if not overridden in the API request. | `3` |

---

## Quick Start & Deployment Guide

### Prerequisites
- [Go 1.26+](https://go.dev/dl/) installed locally.
- A **Google Cloud/Firebase Project** with Firestore Database enabled.
- A service account with **Cloud Datastore User** or **Owner** permission. Download the private key in JSON format.
- (Optional) An SMTP server or delivery service credentials (like SendGrid, Mailgun, AWS SES, or Gmail SMTP).

---

### Step 1: Firebase & Firestore Configuration
1. Go to the [Firebase Console](https://console.firebase.google.com/) or [Google Cloud Console](https://console.cloud.google.com/).
2. Enable **Cloud Firestore** in your project (choose **Native Mode**).
3. Create a **Service Account**:
   - Navigate to **Project Settings** > **Service Accounts** in the Firebase Console.
   - Click **Generate New Private Key** and download the `.json` file.
4. Place this file safely inside your project directory (e.g., rename/move to `firebase/credentials.json`) or configure the `FIREBASE_CREDENTIALS_PATH` environment variable to point to its absolute/relative path.

---

### Step 2: Local Setup
1. Clone the repository to your server or local environment:
   ```bash
   git clone <repository-url>
   cd go-meil
   ```

2. Copy the example environment file and edit the configurations:
   ```bash
   cp .env.example .env
   ```

3. Open `.env` and fill in your values:
   ```env
   PORT=8080
   FIREBASE_CREDENTIALS_PATH=firebase/credentials.json
   FIREBASE_PROJECT_ID=your-firebase-project-id

   # For real mail delivery, enter SMTP credentials. Leave empty to use Mock Mailer.
   SMTP_HOST=smtp.gmail.com
   SMTP_PORT=587
   SMTP_USERNAME=your_username@gmail.com
   SMTP_PASSWORD=your_app_specific_password
   SMTP_FROM_EMAIL=your_username@gmail.com
   SMTP_FROM_NAME=My Awesome App
   ```

---

### Step 3: Run the Application Locally
To start the application, run:
```bash
go run main.go
```
The console output will indicate which SMTP settings are active and confirm successful Firestore connection:
```text
Starting Landlord Mailing Service...
Firestore client initialized successfully
[Mailer] SMTP Mailer initialized on host smtp.gmail.com:587
Starting QueueManager with 5 concurrent workers...
Queue Poller scheduled successfully. Interval: */10 * * * * *
Starting HTTP API Server on port 8080...
Mailing Service successfully initialized and running.
```

---

### Step 4: Production Deployment

#### Option A: Running with Docker
You can easily package this service into a Docker container. Create a `Dockerfile` in the root directory:

```dockerfile
# Build Stage
FROM golang:1.26.3-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o mailing-service main.go

# Production Stage
FROM alpine:3.19
RUN apk --no-cache add ca-certificates tzdata
WORKDIR /app
COPY --from=builder /app/mailing-service .

# Create directory for credentials if needed
RUN mkdir -p firebase

EXPOSE 8080
CMD ["./mailing-service"]
```

Build and run the container:
```bash
docker build -t mailing-service .
docker run -d \
  -p 8080:8080 \
  -v $(pwd)/firebase:/app/firebase \
  --env-file .env \
  mailing-service
```

#### Option B: Deploying to Google Cloud Run / AWS Fargate
Since this is a stateless application (relying on Firestore for state), it is extremely suitable for container platforms:
1. **Google Cloud Run**: 
   - Deploy the container and grant the Cloud Run Service Account the `Datastore User` IAM role.
   - You can omit the service account JSON key because the Firestore client automatically authenticates using Google Cloud metadata services when running in the GCP environment (e.g., Google Cloud Run, GKE, or GCE).

---

## API Reference

### 1. Health Check
Checks if the web server is responsive.
- **URL**: `/health`
- **Method**: `GET`
- **Response**: `200 OK` (plain text)

---

### 2. Queue an Email
Queues a new email job to be sent asynchronously.
- **URL**: `/api/send`
- **Method**: `POST`
- **Headers**: `Content-Type: application/json`
- **Request Body**:
  ```json
  {
    "to": ["recipient1@example.com", "recipient2@example.com"],
    "cc": ["cc_recipient@example.com"],
    "bcc": ["bcc_recipient@example.com"],
    "subject": "Reset Password Request",
    "body": "<h1>Reset Password</h1><p>Click <a href='#'>here</a> to reset.</p>",
    "max_retries": 5
  }
  ```
- **Response**: `202 Accepted`
  ```json
  {
    "id": "A4XyYqOqLp49G76s",
    "status": "pending",
    "message": "Mail job successfully queued"
  }
  ```

---

### 3. Check Mail Status
Retrieves current processing status of an email by its ID. It automatically searches both the active queue (`mail_queue`) and the archive of completed emails (`sent_mails`).
- **URL**: `/api/status/{id}`
- **Method**: `GET`
- **Response (If in queue)**: `200 OK`
  ```json
  {
    "id": "A4XyYqOqLp49G76s",
    "to": ["recipient1@example.com"],
    "subject": "Reset Password Request",
    "status": "pending",
    "retries": 0,
    "created_at": "2026-06-23T10:15:30Z"
  }
  ```
- **Response (If sent)**: `200 OK`
  ```json
  {
    "id": "A4XyYqOqLp49G76s",
    "to": ["recipient1@example.com"],
    "subject": "Reset Password Request",
    "status": "sent",
    "retries": 1,
    "created_at": "2026-06-23T10:15:30Z",
    "sent_at": "2026-06-23T10:15:42Z"
  }
  ```

---

### 4. Fetch Delivery & Audit Logs
Fetches a chronological list of audit log events recorded for a specific email ID.
- **URL**: `/api/logs/{id}`
- **Method**: `GET`
- **Response**: `200 OK`
  ```json
  [
    {
      "id": "LogDocID1",
      "mail_id": "A4XyYqOqLp49G76s",
      "action": "queued",
      "details": "Mail queued to: [recipient1@example.com], subject: \"Reset Password Request\"",
      "timestamp": "2026-06-23T10:15:30Z"
    },
    {
      "id": "LogDocID2",
      "mail_id": "A4XyYqOqLp49G76s",
      "action": "processing_start",
      "details": "Worker 2 began processing mailing job",
      "timestamp": "2026-06-23T10:15:40Z"
    },
    {
      "id": "LogDocID3",
      "mail_id": "A4XyYqOqLp49G76s",
      "action": "sent_success",
      "details": "Mail successfully sent and archived. Recipients: [recipient1@example.com]",
      "timestamp": "2026-06-23T10:15:42Z"
    }
  ]
  ```

---

## Concurrency & Performance Tuning

For high-throughput deployment environments, fine-tune performance via `.env` variables:
- **`WORKER_COUNT`**: Increase this if you have multiple CPU cores and want to maximize parallelism. 
- **`RATE_LIMIT_PER_SEC`**: Adjust to avoid getting blocked or flagged by commercial SMTP relays (e.g. Google Workspace SMTP has a 100-recipients-per-second limit).
- **`POLL_LIMIT`**: Increase if your mail queue routinely contains thousands of pending items. This ensures enough jobs are retrieved to keep all concurrent workers fully saturated.
- **`CRON_INTERVAL`**: Shorten (e.g. `*/1 * * * * *` for every 1 second) to minimize processing latency for newly queued emails.
