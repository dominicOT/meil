package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"landlord-go-mailing-service/config"
	"landlord-go-mailing-service/db"
)

type APIServer struct {
	config *config.Config
	server *http.Server
}

type SendMailRequest struct {
	To         []string `json:"to"`
	Cc         []string `json:"cc,omitempty"`
	Bcc        []string `json:"bcc,omitempty"`
	Subject    string   `json:"subject"`
	Body       string   `json:"body"`
	MaxRetries *int     `json:"max_retries,omitempty"`
}

type SendMailResponse struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type MailStatusResponse struct {
	ID        string    `json:"id"`
	To        []string  `json:"to"`
	Subject   string    `json:"subject"`
	Status    string    `json:"status"`
	Retries   int       `json:"retries"`
	LastError string    `json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	SentAt    time.Time `json:"sent_at,omitempty"`
}

func NewAPIServer(cfg *config.Config) *APIServer {
	mux := http.NewServeMux()

	server := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	api := &APIServer{
		config: cfg,
		server: server,
	}

	// Route definitions
	mux.HandleFunc("POST /api/send", api.handleSendMail)
	mux.HandleFunc("GET /api/status/{id}", api.handleGetStatus)
	mux.HandleFunc("GET /api/logs/{id}", api.handleGetLogs)
	mux.HandleFunc("GET /health", api.handleHealthCheck)

	return api
}

// Start starts the HTTP REST server
func (s *APIServer) Start() {
	log.Printf("Starting HTTP API Server on port %s...\n", s.config.Port)
	go func() {
		if err := s.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("API server failed: %v", err)
		}
	}()
}

// Stop gracefully shuts down the HTTP server
func (s *APIServer) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	log.Println("Shutting down API Server...")
	if err := s.server.Shutdown(ctx); err != nil {
		log.Printf("API Server Shutdown failed: %v\n", err)
	} else {
		log.Println("API Server gracefully stopped")
	}
}

// POST /api/send
func (s *APIServer) handleSendMail(w http.ResponseWriter, r *http.Request) {
	var req SendMailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeJSONError(w, http.StatusBadRequest, "Invalid JSON body: "+err.Error())
		return
	}

	// Validation
	if len(req.To) == 0 {
		s.writeJSONError(w, http.StatusBadRequest, "Recipient 'to' field is required and cannot be empty")
		return
	}
	for _, email := range req.To {
		if !strings.Contains(email, "@") {
			s.writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Invalid email address: %s", email))
			return
		}
	}
	if strings.TrimSpace(req.Subject) == "" {
		s.writeJSONError(w, http.StatusBadRequest, "Subject is required")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		s.writeJSONError(w, http.StatusBadRequest, "Body is required")
		return
	}

	maxRetries := s.config.MaxRetries
	if req.MaxRetries != nil {
		maxRetries = *req.MaxRetries
	}

	job := &db.MailJob{
		To:         req.To,
		Cc:         req.Cc,
		Bcc:        req.Bcc,
		Subject:    req.Subject,
		Body:       req.Body,
		MaxRetries: maxRetries,
	}

	ctx := r.Context()
	id, err := db.QueueMailJob(ctx, job)
	if err != nil {
		log.Printf("Error queueing mail job: %v\n", err)
		s.writeJSONError(w, http.StatusInternalServerError, "Failed to queue mail job")
		return
	}

	s.writeJSONResponse(w, http.StatusAccepted, SendMailResponse{
		ID:      id,
		Status:  db.StatusPending,
		Message: "Mail job successfully queued",
	})
}

// GET /api/status/{id}
func (s *APIServer) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		s.writeJSONError(w, http.StatusBadRequest, "Missing parameter 'id'")
		return
	}

	ctx := r.Context()

	// 1. Try to fetch from mail_queue
	job, err := db.GetMailJob(ctx, id)
	if err == nil {
		s.writeJSONResponse(w, http.StatusOK, MailStatusResponse{
			ID:        job.ID,
			To:        job.To,
			Subject:   job.Subject,
			Status:    job.Status,
			Retries:   job.Retries,
			LastError: job.LastError,
			CreatedAt: job.CreatedAt,
		})
		return
	}

	// Check if the error is "not found"
	if status.Code(err) == codes.NotFound || strings.Contains(err.Error(), "NotFound") {
		// 2. Try to fetch from sent_mails
		doc, errSent := db.Client.Collection("sent_mails").Doc(id).Get(ctx)
		if errSent == nil {
			var sentMail db.SentMail
			if errDecode := doc.DataTo(&sentMail); errDecode == nil {
				s.writeJSONResponse(w, http.StatusOK, MailStatusResponse{
					ID:        sentMail.ID,
					To:        sentMail.To,
					Subject:   sentMail.Subject,
					Status:    "sent",
					Retries:   sentMail.Retries,
					SentAt:    sentMail.SentAt,
					CreatedAt: sentMail.OriginalCreatedAt,
				})
				return
			}
		}

		s.writeJSONError(w, http.StatusNotFound, fmt.Sprintf("Mail job %s not found in active queue or sent records", id))
		return
	}

	log.Printf("Error fetching job status for %s: %v\n", id, err)
	s.writeJSONError(w, http.StatusInternalServerError, "Internal server error looking up status")
}

// GET /api/logs/{id}
func (s *APIServer) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		s.writeJSONError(w, http.StatusBadRequest, "Missing parameter 'id'")
		return
	}

	ctx := r.Context()

	// Query audit_logs where mail_id == id, ordered by timestamp
	iter := db.Client.Collection("audit_logs").
		Where("mail_id", "==", id).
		OrderBy("timestamp", firestore.Asc).
		Documents(ctx)

	docs, err := iter.GetAll()
	if err != nil {
		log.Printf("Error querying audit logs for %s: %v\n", id, err)
		s.writeJSONError(w, http.StatusInternalServerError, "Internal server error looking up audit logs")
		return
	}

	var logs []db.AuditLog
	for _, doc := range docs {
		var l db.AuditLog
		if err := doc.DataTo(&l); err == nil {
			l.ID = doc.Ref.ID
			logs = append(logs, l)
		}
	}

	if len(logs) == 0 {
		// Check if document exists at all in sent_mails or queue to return appropriate 404
		_, errQ := db.GetMailJob(ctx, id)
		_, errS := db.Client.Collection("sent_mails").Doc(id).Get(ctx)
		if errQ != nil && errS != nil {
			s.writeJSONError(w, http.StatusNotFound, fmt.Sprintf("No logs or mail found for ID: %s", id))
			return
		}
	}

	s.writeJSONResponse(w, http.StatusOK, logs)
}

// GET /health
func (s *APIServer) handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

func (s *APIServer) writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	s.writeJSONResponse(w, statusCode, map[string]string{"error": message})
}

func (s *APIServer) writeJSONResponse(w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("Error encoding JSON response: %v\n", err)
	}
}
