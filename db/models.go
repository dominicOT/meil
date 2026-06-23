package db

import "time"

// Status values for mail in the queue
const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusFailed     = "failed"
)

// MailJob represents a mail job in the queue
type MailJob struct {
	ID         string    `firestore:"id,omitempty" json:"id"`
	To         []string  `firestore:"to" json:"to"`
	Cc         []string  `firestore:"cc,omitempty" json:"cc,omitempty"`
	Bcc        []string  `firestore:"bcc,omitempty" json:"bcc,omitempty"`
	Subject    string    `firestore:"subject" json:"subject"`
	Body       string    `firestore:"body" json:"body"`
	Status     string    `firestore:"status" json:"status"`
	Retries    int       `firestore:"retries" json:"retries"`
	MaxRetries int       `firestore:"max_retries" json:"max_retries"`
	LastError  string    `firestore:"last_error,omitempty" json:"last_error,omitempty"`
	CreatedAt  time.Time `firestore:"created_at" json:"created_at"`
	UpdatedAt  time.Time `firestore:"updated_at" json:"updated_at"`
}

// SentMail represents a successfully sent mail
type SentMail struct {
	ID                string    `firestore:"id" json:"id"`
	To                []string  `firestore:"to" json:"to"`
	Cc                []string  `firestore:"cc,omitempty" json:"cc,omitempty"`
	Bcc               []string  `firestore:"bcc,omitempty" json:"bcc,omitempty"`
	Subject           string    `firestore:"subject" json:"subject"`
	Body              string    `firestore:"body" json:"body"`
	SentAt            time.Time `firestore:"sent_at" json:"sent_at"`
	Retries           int       `firestore:"retries" json:"retries"`
	OriginalCreatedAt time.Time `firestore:"original_created_at" json:"original_created_at"`
}

// AuditLog represents an entry in the audit logs
type AuditLog struct {
	ID        string    `firestore:"id,omitempty" json:"id,omitempty"`
	MailID    string    `firestore:"mail_id" json:"mail_id"`
	Action    string    `firestore:"action" json:"action"`
	Details   string    `firestore:"details,omitempty" json:"details,omitempty"`
	Timestamp time.Time `firestore:"timestamp" json:"timestamp"`
}
