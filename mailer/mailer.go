package mailer

import (
	"fmt"
	"log"
	"net/smtp"
	"strings"
	"landlord-go-mailing-service/config"
)

type Mailer interface {
	Send(to []string, cc []string, bcc []string, subject string, body string) error
}

type SMTPMailer struct {
	config *config.Config
}

func NewSMTPMailer(cfg *config.Config) *SMTPMailer {
	return &SMTPMailer{config: cfg}
}

func (m *SMTPMailer) Send(to []string, cc []string, bcc []string, subject string, body string) error {
	addr := fmt.Sprintf("%s:%d", m.config.SMTPHost, m.config.SMTPPort)

	var message strings.Builder
	
	// Format From Name and Email
	fromStr := fmt.Sprintf("%s <%s>", m.config.SMTPFromName, m.config.SMTPFromEmail)
	if m.config.SMTPFromName == "" {
		fromStr = m.config.SMTPFromEmail
	}

	message.WriteString(fmt.Sprintf("From: %s\r\n", fromStr))
	message.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(to, ", ")))
	if len(cc) > 0 {
		message.WriteString(fmt.Sprintf("Cc: %s\r\n", strings.Join(cc, ", ")))
	}
	message.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	message.WriteString("MIME-Version: 1.0\r\n")
	message.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	message.WriteString("\r\n") // End of headers
	message.WriteString(body)

	// All envelope recipients: To + Cc + Bcc
	var envelopeRecipients []string
	envelopeRecipients = append(envelopeRecipients, to...)
	envelopeRecipients = append(envelopeRecipients, cc...)
	envelopeRecipients = append(envelopeRecipients, bcc...)

	var auth smtp.Auth
	if m.config.SMTPUsername != "" {
		auth = smtp.PlainAuth("", m.config.SMTPUsername, m.config.SMTPPassword, m.config.SMTPHost)
	}

	err := smtp.SendMail(addr, auth, m.config.SMTPFromEmail, envelopeRecipients, []byte(message.String()))
	if err != nil {
		return fmt.Errorf("smtp send failed: %w", err)
	}

	return nil
}

type MockMailer struct{}

func NewMockMailer() *MockMailer {
	return &MockMailer{}
}

func (m *MockMailer) Send(to []string, cc []string, bcc []string, subject string, body string) error {
	log.Printf("[MOCK MAILER] Simulated mail delivery to: %v (Cc: %v, Bcc: %v), Subject: %q\n", to, cc, bcc, subject)
	return nil
}
