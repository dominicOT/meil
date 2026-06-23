package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"

	"landlord-go-mailing-service/api"
	"landlord-go-mailing-service/config"
	"landlord-go-mailing-service/db"
	"landlord-go-mailing-service/mailer"
	"landlord-go-mailing-service/queue"
)

func main() {
	log.Println("Starting Landlord Mailing Service...")

	// 1. Load configuration
	cfg := config.LoadConfig()

	// 2. Initialize Firestore Database Connection
	err := db.InitFirestore(cfg)
	if err != nil {
		log.Fatalf("Critical error initializing Firestore: %v", err)
	}
	defer db.CloseFirestore()

	// 3. Initialize Mailer Engine (fallback to Mock if SMTP credentials are not filled)
	var mailerEngine mailer.Mailer
	if cfg.SMTPUsername == "" || cfg.SMTPUsername == "your_smtp_username" {
		log.Println("[Mailer] SMTP_USERNAME is empty or default. Falling back to Mock Mailer...")
		mailerEngine = mailer.NewMockMailer()
	} else {
		log.Printf("[Mailer] SMTP Mailer initialized on host %s:%d\n", cfg.SMTPHost, cfg.SMTPPort)
		mailerEngine = mailer.NewSMTPMailer(cfg)
	}

	// 4. Initialize and start Queue Manager (Poller & Workers)
	queueMgr := queue.NewQueueManager(cfg, mailerEngine)
	queueMgr.Start()
	defer queueMgr.Stop()

	// 5. Initialize and start API Server
	apiServer := api.NewAPIServer(cfg)
	apiServer.Start()
	defer apiServer.Stop()

	log.Println("Mailing Service successfully initialized and running.")

	// 6. Set up SIGINT/SIGTERM listener for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Received termination signal. Shutting down gracefully...")
}
