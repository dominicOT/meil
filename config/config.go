package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Port                    string
	FirebaseCredentialsPath string
	FirebaseProjectID       string
	SMTPHost                string
	SMTPPort                int
	SMTPUsername            string
	SMTPPassword            string
	SMTPFromEmail           string
	SMTPFromName            string
	CronInterval            string
	PollLimit               int
	WorkerCount             int
	RateLimitPerSec         int
	MaxRetries              int
}

var AppConfig *Config

func LoadConfig() *Config {
	// Load .env file if it exists, but don't fail if it doesn't
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using system environment variables")
	}

	AppConfig = &Config{
		Port:                    getEnv("PORT", "8080"),
		FirebaseCredentialsPath: getEnv("FIREBASE_CREDENTIALS_PATH", "firebase/go-meil-firebase-adminsdk-fbsvc-b54b2ca51e.json"),
		FirebaseProjectID:       getEnv("FIREBASE_PROJECT_ID", "landlord-go-mailing-service"), // default placeholder
		SMTPHost:                getEnv("SMTP_HOST", "smtp.gmail.com"),
		SMTPPort:                getEnvAsInt("SMTP_PORT", 587),
		SMTPUsername:            getEnv("SMTP_USERNAME", ""),
		SMTPPassword:            getEnv("SMTP_PASSWORD", ""),
		SMTPFromEmail:           getEnv("SMTP_FROM_EMAIL", "noreply@example.com"),
		SMTPFromName:            getEnv("SMTP_FROM_NAME", "Mailing Service"),
		CronInterval:            getEnv("CRON_INTERVAL", "*/10 * * * * *"), // default: every 10 seconds (with seconds specifier)
		PollLimit:               getEnvAsInt("POLL_LIMIT", 50),
		WorkerCount:             getEnvAsInt("WORKER_COUNT", 5),
		RateLimitPerSec:         getEnvAsInt("RATE_LIMIT_PER_SEC", 10),
		MaxRetries:              getEnvAsInt("MAX_RETRIES", 3),
	}

	return AppConfig
}

func getEnv(key, defaultValue string) string {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	return value
}

func getEnvAsInt(key string, defaultValue int) int {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(valueStr)
	if err != nil {
		log.Printf("Warning: Invalid value for env var %s (%s). Using default: %d\n", key, valueStr, defaultValue)
		return defaultValue
	}
	return value
}
