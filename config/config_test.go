package config

import (
	"os"
	"testing"
)

func TestLoadConfigDefaults(t *testing.T) {
	// Clear relevant env vars to test defaults
	os.Unsetenv("PORT")
	os.Unsetenv("SMTP_HOST")

	cfg := LoadConfig()

	if cfg.Port != "8080" {
		t.Errorf("expected Port to be 8080, got %s", cfg.Port)
	}

	if cfg.SMTPHost != "smtp.gmail.com" {
		t.Errorf("expected SMTPHost to be smtp.gmail.com, got %s", cfg.SMTPHost)
	}
}

func TestLoadConfigOverridden(t *testing.T) {
	os.Setenv("PORT", "9090")
	os.Setenv("SMTP_HOST", "smtp.sendgrid.net")
	defer func() {
		os.Unsetenv("PORT")
		os.Unsetenv("SMTP_HOST")
	}()

	cfg := LoadConfig()

	if cfg.Port != "9090" {
		t.Errorf("expected Port to be 9090, got %s", cfg.Port)
	}

	if cfg.SMTPHost != "smtp.sendgrid.net" {
		t.Errorf("expected SMTPHost to be smtp.sendgrid.net, got %s", cfg.SMTPHost)
	}
}
