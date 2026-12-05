package config

import "testing"

func TestValidateEmailConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  EmailConfig
		wantErr bool
	}{
		{name: "unconfigured public URL only", config: EmailConfig{PublicBaseURL: "https://knowtrace.example"}},
		{name: "resend valid", config: EmailConfig{Provider: "resend", APIKey: "key", From: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}},
		{name: "sendgrid valid", config: EmailConfig{Provider: "sendgrid", APIKey: "key", From: "KnowTrace <no-reply@example.com>", PublicBaseURL: "https://knowtrace.example"}},
		{name: "brevo valid", config: EmailConfig{Provider: "brevo", APIKey: "key", From: "KnowTrace <no-reply@example.com>", PublicBaseURL: "https://knowtrace.example"}},
		{name: "api missing key", config: EmailConfig{Provider: "resend", From: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
		{name: "api missing from", config: EmailConfig{Provider: "sendgrid", APIKey: "key", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
		{name: "unknown provider", config: EmailConfig{Provider: "other", APIKey: "key", From: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
		{name: "api key without provider", config: EmailConfig{APIKey: "key", From: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
		{name: "invalid from", config: EmailConfig{Provider: "resend", APIKey: "key", From: "not-an-email", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
		{name: "legacy smtp", config: EmailConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: "starttls", SMTPFrom: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}},
		{name: "explicit smtp missing host", config: EmailConfig{Provider: "smtp", From: "no-reply@example.com", PublicBaseURL: "https://knowtrace.example"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateEmailConfig(tt.config)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
