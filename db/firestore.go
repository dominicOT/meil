package db

import (
	"context"
	"fmt"
	"log"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/api/option"
	"landlord-go-mailing-service/config"
)

var Client *firestore.Client

// InitFirestore initializes the Firestore client
func InitFirestore(cfg *config.Config) error {
	ctx := context.Background()
	sa := option.WithCredentialsFile(cfg.FirebaseCredentialsPath)
	
	client, err := firestore.NewClient(ctx, firestore.DetectProjectID, sa)
	if err != nil {
		return fmt.Errorf("failed to initialize firestore client: %w", err)
	}

	Client = client
	log.Println("Firestore client initialized successfully")
	return nil
}

// CloseFirestore closes the Firestore client
func CloseFirestore() {
	if Client != nil {
		Client.Close()
		log.Println("Firestore client closed")
	}
}

// QueueMailJob inserts a new mail job into the mail_queue collection
func QueueMailJob(ctx context.Context, job *MailJob) (string, error) {
	docRef := Client.Collection("mail_queue").NewDoc()
	job.ID = docRef.ID
	job.Status = StatusPending
	job.Retries = 0
	job.CreatedAt = time.Now()
	job.UpdatedAt = time.Now()

	_, err := docRef.Set(ctx, job)
	if err != nil {
		return "", fmt.Errorf("failed to queue mail job: %w", err)
	}

	// Write audit log
	_ = LogAudit(ctx, &AuditLog{
		MailID:    job.ID,
		Action:    "queued",
		Details:   fmt.Sprintf("Mail queued to: %v, subject: %q", job.To, job.Subject),
		Timestamp: time.Now(),
	})

	return job.ID, nil
}

// GetMailJob retrieves a mail job from the mail_queue collection
func GetMailJob(ctx context.Context, id string) (*MailJob, error) {
	doc, err := Client.Collection("mail_queue").Doc(id).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch mail job: %w", err)
	}

	var job MailJob
	if err := doc.DataTo(&job); err != nil {
		return nil, fmt.Errorf("failed to parse mail job: %w", err)
	}
	job.ID = doc.Ref.ID
	return &job, nil
}

// GetPendingMails fetches up to 'limit' pending mails, ordered by 'created_at' ascending
func GetPendingMails(ctx context.Context, limit int) ([]*MailJob, error) {
	iter := Client.Collection("mail_queue").
		Where("status", "==", StatusPending).
		OrderBy("created_at", firestore.Asc).
		Limit(limit).
		Documents(ctx)

	docs, err := iter.GetAll()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch pending mails: %w", err)
	}

	var jobs []*MailJob
	for _, doc := range docs {
		var job MailJob
		if err := doc.DataTo(&job); err != nil {
			log.Printf("Error decoding job doc %s: %v", doc.Ref.ID, err)
			continue
		}
		job.ID = doc.Ref.ID
		jobs = append(jobs, &job)
	}

	return jobs, nil
}

// LockMailJob transactionally updates a job's status to processing if it is pending
func LockMailJob(ctx context.Context, id string) (bool, error) {
	docRef := Client.Collection("mail_queue").Doc(id)
	locked := false

	err := Client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		doc, err := tx.Get(docRef)
		if err != nil {
			return err
		}

		var job MailJob
		if err := doc.DataTo(&job); err != nil {
			return err
		}

		if job.Status != StatusPending {
			// Already locked or processed by another poller/worker
			return fmt.Errorf("job already processing or completed")
		}

		locked = true
		return tx.Update(docRef, []firestore.Update{
			{Path: "status", Value: StatusProcessing},
			{Path: "updated_at", Value: time.Now()},
		})
	})

	if err != nil {
		return false, nil // returning false without error as it's a normal concurrency situation
	}

	return locked, nil
}

// MoveToSentMails transactionally moves a mail from mail_queue to sent_mails
func MoveToSentMails(ctx context.Context, job *MailJob) error {
	queueDocRef := Client.Collection("mail_queue").Doc(job.ID)
	sentDocRef := Client.Collection("sent_mails").Doc(job.ID)

	sentMail := SentMail{
		ID:                job.ID,
		To:                job.To,
		Cc:                job.Cc,
		Bcc:               job.Bcc,
		Subject:           job.Subject,
		Body:              job.Body,
		SentAt:            time.Now(),
		Retries:           job.Retries,
		OriginalCreatedAt: job.CreatedAt,
	}

	err := Client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		// Set in sent_mails collection
		err := tx.Set(sentDocRef, sentMail)
		if err != nil {
			return err
		}
		// Delete from mail_queue collection
		return tx.Delete(queueDocRef)
	})

	if err != nil {
		return fmt.Errorf("failed transaction moving job to sent_mails: %w", err)
	}

	// Log success
	_ = LogAudit(ctx, &AuditLog{
		MailID:    job.ID,
		Action:    "sent_success",
		Details:   fmt.Sprintf("Mail successfully sent and archived. Recipients: %v", job.To),
		Timestamp: time.Now(),
	})

	return nil
}

// UpdateMailJobStatus updates status and retry count of a job in mail_queue
func UpdateMailJobStatus(ctx context.Context, id string, status string, lastErr string, retries int) error {
	docRef := Client.Collection("mail_queue").Doc(id)
	_, err := docRef.Update(ctx, []firestore.Update{
		{Path: "status", Value: status},
		{Path: "last_error", Value: lastErr},
		{Path: "retries", Value: retries},
		{Path: "updated_at", Value: time.Now()},
	})

	if err != nil {
		return fmt.Errorf("failed to update mail job status: %w", err)
	}

	// Write audit log entry
	action := "send_failed_retry"
	if status == StatusFailed {
		action = "send_failed_permanent"
	}
	_ = LogAudit(ctx, &AuditLog{
		MailID:    id,
		Action:    action,
		Details:   fmt.Sprintf("Status: %s. Attempt: %d. Error: %s", status, retries, lastErr),
		Timestamp: time.Now(),
	})

	return nil
}

// LogAudit writes a new audit entry to audit_logs
func LogAudit(ctx context.Context, logEntry *AuditLog) error {
	docRef := Client.Collection("audit_logs").NewDoc()
	logEntry.ID = docRef.ID
	if logEntry.Timestamp.IsZero() {
		logEntry.Timestamp = time.Now()
	}

	_, err := docRef.Set(ctx, logEntry)
	if err != nil {
		log.Printf("Error writing audit log: %v", err)
		return err
	}
	return nil
}

// ResetOrphanedJobs finds jobs stuck in 'processing' status and resets them to 'pending'
func ResetOrphanedJobs(ctx context.Context, ageThreshold time.Duration) (int, error) {
	iter := Client.Collection("mail_queue").
		Where("status", "==", StatusProcessing).
		Documents(ctx)

	docs, err := iter.GetAll()
	if err != nil {
		return 0, fmt.Errorf("failed to fetch orphaned jobs: %w", err)
	}

	cutoff := time.Now().Add(-ageThreshold)
	resetCount := 0

	for _, doc := range docs {
		var job MailJob
		if err := doc.DataTo(&job); err != nil {
			continue
		}

		if job.UpdatedAt.Before(cutoff) {
			_, err := doc.Ref.Update(ctx, []firestore.Update{
				{Path: "status", Value: StatusPending},
				{Path: "updated_at", Value: time.Now()},
				{Path: "last_error", Value: fmt.Sprintf("Orphaned job reset (stuck in processing for %v)", ageThreshold)},
			})
			if err != nil {
				log.Printf("Failed to reset orphaned job %s: %v", doc.Ref.ID, err)
				continue
			}
			resetCount++

			_ = LogAudit(ctx, &AuditLog{
				MailID:    doc.Ref.ID,
				Action:    "orphaned_reset",
				Details:   fmt.Sprintf("Job was stuck in processing since %s, reset to pending", job.UpdatedAt.Format(time.RFC3339)),
				Timestamp: time.Now(),
			})
		}
	}

	return resetCount, nil
}
