package mailer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAPIMailerResend(t *testing.T) {
	var gotPath, gotAuth, gotContentType string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	mailer := NewAPIMailer(APIConfig{Provider: "resend", APIKey: "test-key", From: "KnowTrace <no-reply@example.com>", BaseURL: server.URL})
	if err := mailer.Send(context.Background(), "user@example.com", "Verify", "Open <link>\nNext"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotPath != "/emails" || gotAuth != "Bearer test-key" || gotContentType != "application/json" {
		t.Fatalf("request = path %q auth %q content-type %q", gotPath, gotAuth, gotContentType)
	}
	if payload["from"] != "KnowTrace <no-reply@example.com>" || payload["subject"] != "Verify" || payload["text"] != "Open <link>\nNext" {
		t.Fatalf("payload = %#v", payload)
	}
	to, ok := payload["to"].([]any)
	if !ok || len(to) != 1 || to[0] != "user@example.com" {
		t.Fatalf("to = %#v", payload["to"])
	}
	if html, _ := payload["html"].(string); !strings.Contains(html, "&lt;link&gt;<br>Next") {
		t.Fatalf("html = %q", html)
	}
}

func TestAPIMailerSendGrid(t *testing.T) {
	var gotPath, gotAuth string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	mailer := NewAPIMailer(APIConfig{Provider: "sendgrid", APIKey: "test-key", From: "KnowTrace <no-reply@example.com>", BaseURL: server.URL})
	if err := mailer.Send(context.Background(), "user@example.com", "Reset", "Body"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotPath != "/v3/mail/send" || gotAuth != "Bearer test-key" {
		t.Fatalf("request = path %q auth %q", gotPath, gotAuth)
	}
	personalizations, ok := payload["personalizations"].([]any)
	if !ok || len(personalizations) != 1 {
		t.Fatalf("personalizations = %#v", payload["personalizations"])
	}
	from, ok := payload["from"].(map[string]any)
	if !ok || from["email"] != "no-reply@example.com" || from["name"] != "KnowTrace" {
		t.Fatalf("from = %#v", payload["from"])
	}
	content, ok := payload["content"].([]any)
	if !ok || len(content) != 2 {
		t.Fatalf("content = %#v", payload["content"])
	}
}

func TestAPIMailerBrevo(t *testing.T) {
	var gotPath, gotAPIKey, gotAuth, gotContentType string
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("api-key")
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	mailer := NewAPIMailer(APIConfig{Provider: "brevo", APIKey: "test-key", From: "KnowTrace <no-reply@example.com>", BaseURL: server.URL})
	if err := mailer.Send(context.Background(), "user@example.com", "Verify", "Open link\nNext"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotPath != "/v3/smtp/email" || gotAPIKey != "test-key" || gotAuth != "" || gotContentType != "application/json" {
		t.Fatalf("request = path %q api-key %q auth %q content-type %q", gotPath, gotAPIKey, gotAuth, gotContentType)
	}
	sender, ok := payload["sender"].(map[string]any)
	if !ok || sender["email"] != "no-reply@example.com" || sender["name"] != "KnowTrace" {
		t.Fatalf("sender = %#v", payload["sender"])
	}
	to, ok := payload["to"].([]any)
	if !ok || len(to) != 1 {
		t.Fatalf("to = %#v", payload["to"])
	}
	recipient, ok := to[0].(map[string]any)
	if !ok || recipient["email"] != "user@example.com" {
		t.Fatalf("recipient = %#v", to[0])
	}
	if payload["subject"] != "Verify" || payload["textContent"] != "Open link\nNext" {
		t.Fatalf("payload = %#v", payload)
	}
	if _, exists := payload["htmlContent"]; exists {
		t.Fatalf("Brevo request must use one body type: %#v", payload)
	}
}

func TestAPIMailerNon2xxDoesNotLeakSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("test-key user@example.com provider detail"))
	}))
	defer server.Close()

	mailer := NewAPIMailer(APIConfig{Provider: "resend", APIKey: "test-key", From: "no-reply@example.com", BaseURL: server.URL})
	err := mailer.Send(context.Background(), "user@example.com", "Verify", "Body")
	if err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "test-key") || strings.Contains(err.Error(), "user@example.com") || strings.Contains(err.Error(), "provider detail") {
		t.Fatalf("error leaked sensitive detail: %v", err)
	}
}

func TestAPIMailerTimeoutAndMissingConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mailer := NewAPIMailer(APIConfig{
		Provider: "sendgrid", APIKey: "test-key", From: "no-reply@example.com", BaseURL: server.URL,
		HTTPClient: &http.Client{Timeout: 10 * time.Millisecond},
	})
	if err := mailer.Send(context.Background(), "user@example.com", "Verify", "Body"); err == nil {
		t.Fatal("expected timeout error")
	}

	missing := NewAPIMailer(APIConfig{Provider: "resend", From: "no-reply@example.com"})
	if missing.Configured() {
		t.Fatal("missing API key must not be configured")
	}
	if err := missing.Send(context.Background(), "user@example.com", "Verify", "Body"); err == nil {
		t.Fatal("expected not configured error")
	}
}
