package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go-user-system/internal/model"
	"go-user-system/internal/request"
	"go-user-system/internal/testutil"

	"gorm.io/gorm"
)

type fakeMailer struct {
	configured bool
	err        error
	messages   []string
}

func (m *fakeMailer) Configured() bool { return m.configured }
func (m *fakeMailer) Send(ctx context.Context, to string, subject string, body string) error {
	m.messages = append(m.messages, to+"\n"+subject+"\n"+body)
	return m.err
}

func TestNormalizeEmail(t *testing.T) {
	got, err := NormalizeEmail("  Alice.Smith+Tag@Example.COM ")
	if err != nil || got != "alice.smith+tag@example.com" {
		t.Fatalf("NormalizeEmail = %q, %v", got, err)
	}
	for _, invalid := range []string{"", "alice", "alice@example", "alice@@example.com", ".alice@example.com", "alice@-example.com", "alice@example..com", "Alice <alice@example.com>"} {
		if _, err := NormalizeEmail(invalid); err == nil {
			t.Fatalf("NormalizeEmail(%q) unexpectedly succeeded", invalid)
		}
	}
}

func TestLoginIdentifierAmbiguityFailsClosed(t *testing.T) {
	hash := passwordHash(t, "correct-password")
	store := &fakeUserStore{usersByIdentifier: []model.User{
		{ID: 1, Username: "same@example.com", PasswordHash: hash, Status: model.UserStatusActive},
		{ID: 2, Username: "bob", PasswordHash: hash, Status: model.UserStatusActive},
	}}
	service := newUnitUserService(store)
	if _, err := service.Login(context.Background(), request.LoginRequest{Identifier: "same@example.com", Password: "correct-password"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("ambiguous login error = %v", err)
	}
}

func TestEmailTokenHashDoesNotStoreRawToken(t *testing.T) {
	token, hash, err := newEmailToken()
	if err != nil {
		t.Fatal(err)
	}
	if token == hash || len(hash) != 64 || hash != hashEmailToken(token) {
		t.Fatalf("token hash mismatch")
	}
}

func TestEmailAuthIntegration(t *testing.T) {
	db := testutil.OpenMySQL(t)
	testutil.ResetTables(t, db, "auth_email_tokens", "refresh_tokens", "user_roles", "roles", "users")
	testutil.CreateUsersTable(t, db)
	testutil.CreateAuthEmailTokensTable(t, db)
	testutil.CreateRefreshTokensTable(t, db)
	testutil.CreateRoleAssignmentTables(t, db)
	t.Cleanup(func() {
		testutil.ResetTables(t, db, "auth_email_tokens", "refresh_tokens", "user_roles", "roles", "users")
		testutil.CloseMySQL(t, db)
	})

	mailer := &fakeMailer{configured: true}
	service := NewUserServiceWithOptions(db, UserServiceOptions{Mailer: mailer, PublicBaseURL: "https://knowtrace.example"})
	ctx := context.Background()
	username := testutil.UniqueName(t, "email_user")
	email := username + "@example.com"
	result, err := service.Register(ctx, request.RegisterRequest{Username: username, Email: strings.ToUpper(email), Password: "correct-password"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if result.DeliveryStatus != EmailDeliverySent || result.User.Email == nil || *result.User.Email != email {
		t.Fatalf("register result = %#v", result)
	}
	if len(mailer.messages) != 1 || !strings.Contains(mailer.messages[0], "/verify-email?token=") {
		t.Fatalf("verification mail = %#v", mailer.messages)
	}
	verifyToken := tokenFromMail(t, mailer.messages[0])
	var stored model.AuthEmailToken
	if err := db.Where("user_id = ? AND purpose = ?", result.User.ID, model.AuthEmailTokenPurposeVerify).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.TokenHash == verifyToken || stored.TokenHash != hashEmailToken(verifyToken) {
		t.Fatalf("stored token is not hashed")
	}

	// Unverified email cannot be used for password reset.
	if err := service.ForgotPassword(ctx, email); err != nil {
		t.Fatal(err)
	}
	if len(mailer.messages) != 1 {
		t.Fatalf("unverified email received reset mail")
	}

	// Resend invalidates the first verification token.
	if _, err := service.ResendEmailVerification(ctx, result.User.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.VerifyEmail(ctx, verifyToken); !errors.Is(err, ErrEmailTokenInvalid) {
		t.Fatalf("old verify token error = %v", err)
	}
	verifyToken = tokenFromMail(t, mailer.messages[len(mailer.messages)-1])
	if err := service.VerifyEmail(ctx, verifyToken); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := service.VerifyEmail(ctx, verifyToken); !errors.Is(err, ErrEmailTokenInvalid) {
		t.Fatalf("reused verify token error = %v", err)
	}

	if _, err := service.Login(ctx, request.LoginRequest{Identifier: strings.ToUpper(email), Password: "correct-password"}); err != nil {
		t.Fatalf("email login: %v", err)
	}
	if _, err := service.Login(ctx, request.LoginRequest{Username: username, Password: "correct-password"}); err != nil {
		t.Fatalf("username login: %v", err)
	}
	if _, err := service.Register(ctx, request.RegisterRequest{Username: username + "_other", Email: email, Password: "correct-password"}); !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("duplicate email error = %v", err)
	}

	// Existing account without email remains able to log in by username.
	legacyName := testutil.UniqueName(t, "legacy_user")
	if _, err := service.Register(ctx, request.RegisterRequest{Username: legacyName, Password: "correct-password"}); err != nil {
		t.Fatalf("legacy register: %v", err)
	}
	if _, err := service.Login(ctx, request.LoginRequest{Identifier: legacyName, Password: "correct-password"}); err != nil {
		t.Fatalf("legacy login: %v", err)
	}

	// Reset revokes refresh tokens and increments auth_version.
	var before model.User
	if err := db.First(&before, result.User.ID).Error; err != nil {
		t.Fatal(err)
	}
	refresh := model.RefreshToken{UserID: result.User.ID, JTI: "reset-jti", FamilyID: "reset-jti", TokenHash: strings.Repeat("a", 64), ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&refresh).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.ForgotPassword(ctx, email); err != nil {
		t.Fatal(err)
	}
	resetToken := tokenFromMail(t, mailer.messages[len(mailer.messages)-1])
	if err := service.ResetPassword(ctx, request.ResetPasswordRequest{Token: resetToken, NewPassword: "new-correct-password"}); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := service.ResetPassword(ctx, request.ResetPasswordRequest{Token: resetToken, NewPassword: "another-password"}); !errors.Is(err, ErrEmailTokenInvalid) {
		t.Fatalf("reused reset token error = %v", err)
	}
	var after model.User
	if err := db.First(&after, result.User.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.AuthVersion != before.AuthVersion+1 {
		t.Fatalf("auth version %d -> %d", before.AuthVersion, after.AuthVersion)
	}
	var revoked model.RefreshToken
	if err := db.First(&revoked, refresh.ID).Error; err != nil {
		t.Fatal(err)
	}
	if revoked.RevokedAt == nil {
		t.Fatalf("refresh token was not revoked")
	}

	// Changing email resets verification.
	newEmail := username + ".new@example.com"
	status, err := service.UpdateEmail(ctx, result.User.ID, request.UpdateEmailRequest{Email: newEmail, CurrentPassword: "new-correct-password"})
	if err != nil {
		t.Fatalf("update email: %v", err)
	}
	if status.EmailVerified || status.DeliveryStatus != EmailDeliverySent {
		t.Fatalf("update email status = %#v", status)
	}
	var changed model.User
	if err := db.First(&changed, result.User.ID).Error; err != nil {
		t.Fatal(err)
	}
	if changed.Email == nil || *changed.Email != newEmail || changed.EmailVerifiedAt != nil {
		t.Fatalf("changed user email = %#v", changed)
	}

	// Expired token is rejected.
	expiredToken, expiredHash, err := newEmailToken()
	if err != nil {
		t.Fatal(err)
	}
	expired := model.AuthEmailToken{UserID: result.User.ID, Purpose: model.AuthEmailTokenPurposeVerify, Email: newEmail, TokenHash: expiredHash, ExpiresAt: time.Now().Add(-time.Minute)}
	if err := db.Create(&expired).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.VerifyEmail(ctx, expiredToken); !errors.Is(err, ErrEmailTokenInvalid) {
		t.Fatalf("expired token error = %v", err)
	}
	_ = gorm.ErrRecordNotFound
}

func tokenFromMail(t *testing.T, message string) string {
	t.Helper()
	index := strings.Index(message, "token=")
	if index < 0 {
		t.Fatalf("mail has no token: %s", message)
	}
	rest := message[index+len("token="):]
	if end := strings.IndexAny(rest, " \r\n"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}
