package queue

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/robfig/cron/v3"
	"landlord-go-mailing-service/config"
	"landlord-go-mailing-service/db"
	"landlord-go-mailing-service/mailer"
)

type QueueManager struct {
	config      *config.Config
	mailer      mailer.Mailer
	jobChan     chan *db.MailJob
	cronService *cron.Cron
	rateLimiter <-chan time.Time
	ctx         context.Context
	cancel      context.CancelFunc
}

// NewQueueManager initializes and returns a QueueManager instance
func NewQueueManager(cfg *config.Config, m mailer.Mailer) *QueueManager {
	ctx, cancel := context.WithCancel(context.Background())

	var rateLimiter <-chan time.Time
	if cfg.RateLimitPerSec > 0 {
		// Define interval for ticker.
		// For example, 10 per sec means 1 tick every 100 milliseconds
		interval := time.Second / time.Duration(cfg.RateLimitPerSec)
		rateLimiter = time.Tick(interval)
		log.Printf("Global worker rate limiter set to %d emails/sec (interval: %v)\n", cfg.RateLimitPerSec, interval)
	}

	return &QueueManager{
		config:      cfg,
		mailer:      m,
		jobChan:     make(chan *db.MailJob, cfg.PollLimit*2), // buffer larger than poll limit to prevent immediate blocking
		cronService: cron.New(cron.WithSeconds()),
		rateLimiter: rateLimiter,
		ctx:         ctx,
		cancel:      cancel,
	}
}

// Start spawns workers and schedules the cron poller
func (q *QueueManager) Start() {
	log.Printf("Starting QueueManager with %d concurrent workers...\n", q.config.WorkerCount)

	// 1. Spawn concurrent workers
	for i := 1; i <= q.config.WorkerCount; i++ {
		go q.startWorker(i)
	}

	// 2. Perform initial reset for any stuck processing jobs from previous crash/restart
	go q.runOrphanedCleanup()

	// 3. Register and schedule poller cron
	_, err := q.cronService.AddFunc(q.config.CronInterval, func() {
		q.pollAndEnqueue()
	})
	if err != nil {
		log.Fatalf("Failed to schedule cron poller: %v", err)
	}

	// 4. Register and schedule orphaned jobs cleaner cron (runs hourly)
	_, err = q.cronService.AddFunc("0 * * * *", func() {
		q.runOrphanedCleanup()
	})
	if err != nil {
		log.Printf("Warning: Failed to schedule hourly orphaned cleanup cron: %v\n", err)
	}

	q.cronService.Start()
	log.Printf("Queue Poller scheduled successfully. Interval: %s\n", q.config.CronInterval)
}

// Stop gracefully shuts down workers and cron poller
func (q *QueueManager) Stop() {
	log.Println("Stopping QueueManager...")
	q.cronService.Stop()
	q.cancel()
	close(q.jobChan)
	log.Println("QueueManager stopped")
}

// startWorker processes queued mail jobs indefinitely
func (q *QueueManager) startWorker(workerID int) {
	log.Printf("[Worker %d] Online and ready\n", workerID)
	for {
		select {
		case <-q.ctx.Done():
			log.Printf("[Worker %d] Offline (shutdown signal received)\n", workerID)
			return
		case job, ok := <-q.jobChan:
			if !ok {
				log.Printf("[Worker %d] Offline (job channel closed)\n", workerID)
				return
			}

			// Apply global rate limiting tick
			if q.rateLimiter != nil {
				<-q.rateLimiter
			}

			q.processJob(workerID, job)
		}
	}
}

// processJob handles SMTP sending, success move, failure retries, and audit logging
func (q *QueueManager) processJob(workerID int, job *db.MailJob) {
	log.Printf("[Worker %d] Processing Mail ID: %s to %v (Subject: %q)\n", workerID, job.ID, job.To, job.Subject)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Log attempt
	_ = db.LogAudit(ctx, &db.AuditLog{
		MailID:    job.ID,
		Action:    "processing_start",
		Details:   fmt.Sprintf("Worker %d began processing mailing job", workerID),
		Timestamp: time.Now(),
	})

	// Perform actual mail sending via mailer engine
	err := q.mailer.Send(job.To, job.Cc, job.Bcc, job.Subject, job.Body)
	if err != nil {
		newRetries := job.Retries + 1
		log.Printf("[Worker %d] Failed to send Mail ID %s: %v. Retries: %d/%d\n", workerID, job.ID, err, newRetries, job.MaxRetries)

		if newRetries < job.MaxRetries {
			// Reset back to pending for next poller cycle and save retry count
			errUpdate := db.UpdateMailJobStatus(ctx, job.ID, db.StatusPending, err.Error(), newRetries)
			if errUpdate != nil {
				log.Printf("[Worker %d] Error putting mail back to pending: %v\n", workerID, errUpdate)
			}
		} else {
			// Retries exhausted. Mark job as permanently failed
			errUpdate := db.UpdateMailJobStatus(ctx, job.ID, db.StatusFailed, err.Error(), newRetries)
			if errUpdate != nil {
				log.Printf("[Worker %d] Error marking mail as failed permanently: %v\n", workerID, errUpdate)
			}
		}
		return
	}

	// Success: Move mail document to 'sent_mails' and delete from 'mail_queue'
	err = db.MoveToSentMails(ctx, job)
	if err != nil {
		log.Printf("[Worker %d] Critical error archiving sent mail %s: %v\n", workerID, job.ID, err)
		return
	}

	log.Printf("[Worker %d] Successfully sent and archived Mail ID: %s\n", workerID, job.ID)
}

// pollAndEnqueue pulls pending mail jobs from Firestore and queues them in-memory
func (q *QueueManager) pollAndEnqueue() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	jobs, err := db.GetPendingMails(ctx, q.config.PollLimit)
	if err != nil {
		log.Printf("[Poller] Error retrieving pending mails: %v\n", err)
		return
	}

	if len(jobs) == 0 {
		return
	}

	log.Printf("[Poller] Fetched %d pending mail jobs from queue\n", len(jobs))

	for _, job := range jobs {
		// Attempt to atomically lock the job so multiple poller nodes don't fetch/send duplicates
		locked, err := db.LockMailJob(ctx, job.ID)
		if err != nil {
			log.Printf("[Poller] Error trying to lock job %s: %v\n", job.ID, err)
			continue
		}

		if !locked {
			// Job was already picked up/locked by another worker instance
			continue
		}

		// Push the job to the workers channel
		select {
		case q.jobChan <- job:
			// Enqueued in channel
		default:
			// Queue is full. Revert status back to pending so we can pick it up next time
			log.Printf("[Poller] Worker queue full. Deferring and resetting job %s to pending\n", job.ID)
			_ = db.UpdateMailJobStatus(ctx, job.ID, db.StatusPending, "Worker channel full. Postponed", job.Retries)
		}
	}
}

// runOrphanedCleanup cleans up jobs stuck in 'processing' state (e.g. if container crashed mid-execution)
func (q *QueueManager) runOrphanedCleanup() {
	log.Println("[Cleanup] Checking for orphaned processing jobs...")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// If job has been in processing state for > 5 minutes, reset it
	count, err := db.ResetOrphanedJobs(ctx, 5*time.Minute)
	if err != nil {
		log.Printf("[Cleanup] Error cleaning up orphaned jobs: %v\n", err)
		return
	}

	if count > 0 {
		log.Printf("[Cleanup] Successfully reset %d stuck processing jobs to pending\n", count)
	}
}
