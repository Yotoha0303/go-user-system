package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

const (
	resendEndpoint   = "https://api.resend.com/emails"
	sendGridEndpoint = "https://api.sendgrid.com/v3/mail/send"
	brevoEndpoint    = "https://api.brevo.com/v3/smtp/email"
)

// APIConfig configures a transactional email HTTPS API provider.
// BaseURL is only an override seam for tests; production uses the provider's
// official HTTPS endpoint.
type APIConfig struct {
	Provider   string
	APIKey     string
	From       string
	BaseURL    string
	HTTPClient *http.Client
}

type APIMailer struct {
	config APIConfig
	client *http.Client
}

func NewAPIMailer(config APIConfig) *APIMailer {
	config.Provider = strings.ToLower(strings.TrimSpace(config.Provider))
	config.APIKey = strings.TrimSpace(config.APIKey)
	config.From = strings.TrimSpace(config.From)
	config.BaseURL = strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &APIMailer{config: config, client: client}
}

func (m *APIMailer) Configured() bool {
	if m == nil || m.config.APIKey == "" || m.config.From == "" {
		return false
	}
	switch m.config.Provider {
	case "resend", "sendgrid", "brevo":
	default:
		return false
	}
	_, err := mail.ParseAddress(m.config.From)
	return err == nil
}

func (m *APIMailer) endpoint() string {
	if m.config.BaseURL != "" {
		switch m.config.Provider {
		case "resend":
			return m.config.BaseURL + "/emails"
		case "brevo":
			return m.config.BaseURL + "/v3/smtp/email"
		default:
			return m.config.BaseURL + "/v3/mail/send"
		}
	}
	switch m.config.Provider {
	case "resend":
		return resendEndpoint
	case "brevo":
		return brevoEndpoint
	default:
		return sendGridEndpoint
	}
}

func htmlBody(body string) string {
	escaped := html.EscapeString(body)
	escaped = strings.ReplaceAll(escaped, "\r\n", "\n")
	escaped = strings.ReplaceAll(escaped, "\n", "<br>")
	return "<p>" + escaped + "</p>"
}

func (m *APIMailer) payload(from *mail.Address, recipient *mail.Address, subject string, body string) any {
	if m.config.Provider == "resend" {
		return map[string]any{
			"from":    m.config.From,
			"to":      []string{recipient.Address},
			"subject": subject,
			"text":    body,
			"html":    htmlBody(body),
		}
	}
	fromPayload := map[string]string{"email": from.Address}
	if from.Name != "" {
		fromPayload["name"] = from.Name
	}
	if m.config.Provider == "brevo" {
		return map[string]any{
			"sender":      fromPayload,
			"to":          []map[string]string{{"email": recipient.Address}},
			"subject":     subject,
			"textContent": body,
		}
	}
	return map[string]any{
		"personalizations": []map[string]any{
			{"to": []map[string]string{{"email": recipient.Address}}},
		},
		"from":    fromPayload,
		"subject": subject,
		"content": []map[string]string{
			{"type": "text/plain", "value": body},
			{"type": "text/html", "value": htmlBody(body)},
		},
	}
}

func (m *APIMailer) Send(ctx context.Context, to string, subject string, body string) error {
	if !m.Configured() {
		return errors.New("email api provider is not configured")
	}
	from, err := mail.ParseAddress(m.config.From)
	if err != nil {
		return errors.New("email api from address is invalid")
	}
	recipient, err := mail.ParseAddress(to)
	if err != nil {
		return errors.New("email recipient is invalid")
	}
	encoded, err := json.Marshal(m.payload(from, recipient, subject, body))
	if err != nil {
		return fmt.Errorf("encode %s email api request: %w", m.config.Provider, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint(), bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("create %s email api request: %w", m.config.Provider, err)
	}
	if m.config.Provider == "brevo" {
		request.Header.Set("api-key", m.config.APIKey)
	} else {
		request.Header.Set("Authorization", "Bearer "+m.config.APIKey)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, err := m.client.Do(request)
	if err != nil {
		return fmt.Errorf("%s email api request failed: %w", m.config.Provider, err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%s email api returned status %d", m.config.Provider, response.StatusCode)
	}
	return nil
}
