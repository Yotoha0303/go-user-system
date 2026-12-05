package mailer

import (
	"context"
	"errors"
	"strings"
)

// Mailer is the email delivery boundary used by the auth service.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, to string, subject string, body string) error
}

// Config selects an HTTPS email API provider or the legacy SMTP transport.
type Config struct {
	Provider string
	APIKey   string
	From     string
	SMTP     SMTPConfig
}

type unconfiguredMailer struct{}

func (unconfiguredMailer) Configured() bool { return false }
func (unconfiguredMailer) Send(context.Context, string, string, string) error {
	return errors.New("email provider is not configured")
}

// New returns the configured mailer. An empty provider preserves the legacy
// SMTP behaviour when SMTP settings are present.
func New(config Config) Mailer {
	provider := strings.ToLower(strings.TrimSpace(config.Provider))
	if provider == "" && (strings.TrimSpace(config.SMTP.Host) != "" || strings.TrimSpace(config.SMTP.Username) != "" || config.SMTP.Password != "" || strings.TrimSpace(config.SMTP.From) != "") {
		provider = "smtp"
	}
	switch provider {
	case "resend", "sendgrid", "brevo":
		return NewAPIMailer(APIConfig{Provider: provider, APIKey: config.APIKey, From: config.From})
	case "smtp":
		smtpConfig := config.SMTP
		if strings.TrimSpace(smtpConfig.From) == "" {
			smtpConfig.From = config.From
		}
		return NewSMTPMailer(smtpConfig)
	default:
		return unconfiguredMailer{}
	}
}
