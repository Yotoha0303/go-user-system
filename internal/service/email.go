package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"go-user-system/internal/apperror"
	"go-user-system/internal/model"
	"go-user-system/internal/request"
	"go-user-system/internal/response"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	EmailDeliverySent          = "sent"
	EmailDeliveryFailed        = "failed"
	EmailDeliveryNotConfigured = "not_configured"
	EmailDeliveryNotRequired   = "not_required"
	EmailDeliveryAlreadyDone   = "already_verified"

	emailVerificationTTL = 24 * time.Hour
	passwordResetTTL     = time.Hour
	emailTokenWindow     = time.Hour
	verificationLimit    = 5
	passwordResetLimit   = 3
)

type Mailer interface {
	Configured() bool
	Send(ctx context.Context, to string, subject string, body string) error
}

type RegisterResult struct {
	User           *model.User
	DeliveryStatus string
}

type EmailStatusResult struct {
	Email          *string
	EmailVerified  bool
	DeliveryStatus string
}

func NormalizeEmail(value string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(value))
	if email == "" || len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>") {
		return "", ErrEmailInvalid
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || strings.Count(email, "@") != 1 {
		return "", ErrEmailInvalid
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", ErrEmailInvalid
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", ErrEmailInvalid
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", ErrEmailInvalid
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", ErrEmailInvalid
			}
		}
	}
	if len(labels[len(labels)-1]) < 2 {
		return "", ErrEmailInvalid
	}
	return email, nil
}

func (s *UserService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *UserService) emailConfigured() bool {
	return s != nil && s.mailer != nil && s.mailer.Configured() && strings.TrimSpace(s.publicBaseURL) != ""
}

func newEmailToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, hashEmailToken(token), nil
}

func hashEmailToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func (s *UserService) createEmailTokenTx(ctx context.Context, tx *gorm.DB, userID int64, purpose string, email string, ttl time.Duration) (string, error) {
	now := s.currentTime()
	if err := tx.WithContext(ctx).Model(&model.AuthEmailToken{}).
		Where("user_id = ? AND purpose = ? AND used_at IS NULL AND invalidated_at IS NULL", userID, purpose).
		Update("invalidated_at", now).Error; err != nil {
		return "", err
	}
	token, tokenHash, err := newEmailToken()
	if err != nil {
		return "", err
	}
	record := model.AuthEmailToken{
		UserID:    userID,
		Purpose:   purpose,
		Email:     email,
		TokenHash: tokenHash,
		ExpiresAt: now.Add(ttl),
	}
	if err := tx.WithContext(ctx).Create(&record).Error; err != nil {
		return "", err
	}
	return token, nil
}

func (s *UserService) emailTokenCount(ctx context.Context, userID int64, purpose string) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&model.AuthEmailToken{}).
		Where("user_id = ? AND purpose = ? AND created_at >= ?", userID, purpose, s.currentTime().Add(-emailTokenWindow)).
		Count(&count).Error
	return count, err
}

func (s *UserService) sendEmailLink(ctx context.Context, email string, purpose string, token string) string {
	if !s.emailConfigured() {
		return EmailDeliveryNotConfigured
	}
	base := strings.TrimRight(strings.TrimSpace(s.publicBaseURL), "/")
	var subject string
	var body string
	if purpose == model.AuthEmailTokenPurposeVerify {
		link := base + "/verify-email?token=" + url.QueryEscape(token)
		subject = "验证你的 KnowTrace 邮箱"
		body = fmt.Sprintf("你好，\n\n请在 24 小时内打开以下链接验证邮箱：\n%s\n\n如果这不是你的操作，请忽略此邮件。\n", link)
	} else {
		link := base + "/reset-password?token=" + url.QueryEscape(token)
		subject = "重置你的 KnowTrace 密码"
		body = fmt.Sprintf("你好，\n\n请在 1 小时内打开以下链接重置密码：\n%s\n\n重置后，其他设备需要重新登录。如果这不是你的操作，请忽略此邮件。\n", link)
	}
	if err := s.mailer.Send(ctx, email, subject, body); err != nil {
		slog.ErrorContext(ctx, "email delivery failed", "purpose", purpose, "error", err)
		return EmailDeliveryFailed
	}
	return EmailDeliverySent
}

func (s *UserService) issueAndSendEmailToken(ctx context.Context, user *model.User, purpose string, ttl time.Duration) (string, error) {
	if user == nil || user.Email == nil {
		return EmailDeliveryNotRequired, nil
	}
	if !s.emailConfigured() {
		return EmailDeliveryNotConfigured, nil
	}
	var token string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		token, err = s.createEmailTokenTx(ctx, tx, user.ID, purpose, *user.Email, ttl)
		return err
	})
	if err != nil {
		return EmailDeliveryFailed, err
	}
	return s.sendEmailLink(ctx, *user.Email, purpose, token), nil
}

func (s *UserService) ResendEmailVerification(ctx context.Context, userID int64) (*EmailStatusResult, error) {
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}
	if err := s.ensureDB(); err != nil {
		return nil, err
	}
	user, err := s.store.GetUserByID(ctx, s.db, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeEmailUpdateFailed, "读取邮箱状态失败", err)
	}
	if user.Status != model.UserStatusActive {
		return nil, ErrUserDisabled
	}
	if user.Email == nil {
		return nil, ErrEmailInvalid
	}
	if user.EmailVerifiedAt != nil {
		return &EmailStatusResult{Email: user.Email, EmailVerified: true, DeliveryStatus: EmailDeliveryAlreadyDone}, nil
	}
	if !s.emailConfigured() {
		return &EmailStatusResult{Email: user.Email, DeliveryStatus: EmailDeliveryNotConfigured}, ErrEmailDeliveryUnavailable
	}
	count, err := s.emailTokenCount(ctx, user.ID, model.AuthEmailTokenPurposeVerify)
	if err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeEmailUpdateFailed, "读取邮件发送记录失败", err)
	}
	if count >= verificationLimit {
		return nil, ErrEmailRateLimited
	}
	status, err := s.issueAndSendEmailToken(ctx, user, model.AuthEmailTokenPurposeVerify, emailVerificationTTL)
	if err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeEmailUpdateFailed, "发送验证邮件失败", err)
	}
	if status != EmailDeliverySent {
		return &EmailStatusResult{Email: user.Email, DeliveryStatus: status}, ErrEmailDeliveryUnavailable
	}
	return &EmailStatusResult{Email: user.Email, DeliveryStatus: status}, nil
}

func (s *UserService) UpdateEmail(ctx context.Context, userID int64, req request.UpdateEmailRequest) (*EmailStatusResult, error) {
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}
	email, err := NormalizeEmail(req.Email)
	if err != nil {
		return nil, err
	}
	if err := s.ensureDB(); err != nil {
		return nil, err
	}

	var user *model.User
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		user, txErr = s.store.GetUserByIDForUpdate(ctx, tx, userID)
		if errors.Is(txErr, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		if txErr != nil {
			return txErr
		}
		if user.Status != model.UserStatusActive {
			return ErrUserDisabled
		}
		if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.CurrentPassword)) != nil {
			return ErrUserEnteredTheOldPasswordIncorrectly
		}
		if user.Email != nil && *user.Email == email {
			return nil
		}
		existing, lookupErr := s.store.GetUserByEmail(ctx, tx, email)
		if lookupErr == nil && existing != nil && existing.ID != userID {
			return ErrEmailAlreadyExists
		}
		if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
			return lookupErr
		}
		if err := s.store.UpdateEmailByID(ctx, tx, userID, email); err != nil {
			if isUniqueViolation(err, "idx_users_email", "users.email") {
				return ErrEmailAlreadyExists
			}
			return err
		}
		now := s.currentTime()
		if err := tx.WithContext(ctx).Model(&model.AuthEmailToken{}).
			Where("user_id = ? AND used_at IS NULL AND invalidated_at IS NULL", userID).
			Update("invalidated_at", now).Error; err != nil {
			return err
		}
		user.Email = &email
		user.EmailVerifiedAt = nil
		return nil
	})
	if err != nil {
		var appErr *apperror.AppError
		if errors.As(err, &appErr) {
			return nil, err
		}
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeEmailUpdateFailed, "更新邮箱失败", err)
	}
	if user.EmailVerifiedAt != nil {
		return &EmailStatusResult{Email: user.Email, EmailVerified: true, DeliveryStatus: EmailDeliveryAlreadyDone}, nil
	}
	status, issueErr := s.issueAndSendEmailToken(ctx, user, model.AuthEmailTokenPurposeVerify, emailVerificationTTL)
	if issueErr != nil {
		return &EmailStatusResult{Email: user.Email, DeliveryStatus: EmailDeliveryFailed}, nil
	}
	return &EmailStatusResult{Email: user.Email, DeliveryStatus: status}, nil
}

func (s *UserService) VerifyEmail(ctx context.Context, token string) error {
	if strings.TrimSpace(token) == "" {
		return ErrEmailTokenInvalid
	}
	if err := s.ensureDB(); err != nil {
		return err
	}
	now := s.currentTime()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record model.AuthEmailToken
		err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ? AND purpose = ?", hashEmailToken(token), model.AuthEmailTokenPurposeVerify).
			First(&record).Error
		if err != nil {
			return ErrEmailTokenInvalid
		}
		if record.UsedAt != nil || record.InvalidatedAt != nil || !record.ExpiresAt.After(now) {
			return ErrEmailTokenInvalid
		}
		user, err := s.store.GetUserByIDForUpdate(ctx, tx, record.UserID)
		if err != nil || user.Email == nil || *user.Email != record.Email || user.Status != model.UserStatusActive {
			return ErrEmailTokenInvalid
		}
		if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).
			Update("email_verified_at", now).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&model.AuthEmailToken{}).Where("id = ?", record.ID).
			Update("used_at", now).Error; err != nil {
			return err
		}
		return tx.WithContext(ctx).Model(&model.AuthEmailToken{}).
			Where("user_id = ? AND purpose = ? AND id <> ? AND used_at IS NULL AND invalidated_at IS NULL", user.ID, model.AuthEmailTokenPurposeVerify, record.ID).
			Update("invalidated_at", now).Error
	})
}

func (s *UserService) ForgotPassword(ctx context.Context, rawEmail string) error {
	if err := s.ensureDB(); err != nil {
		return err
	}
	if !s.emailConfigured() {
		return ErrEmailDeliveryUnavailable
	}
	email, err := NormalizeEmail(rawEmail)
	if err != nil {
		return nil
	}
	user, err := s.store.GetUserByEmail(ctx, s.db, email)
	if err != nil || user == nil || user.Status != model.UserStatusActive || user.EmailVerifiedAt == nil {
		return nil
	}
	count, err := s.emailTokenCount(ctx, user.ID, model.AuthEmailTokenPurposeReset)
	if err != nil || count >= passwordResetLimit {
		return nil
	}
	_, _ = s.issueAndSendEmailToken(ctx, user, model.AuthEmailTokenPurposeReset, passwordResetTTL)
	return nil
}

func (s *UserService) ResetPassword(ctx context.Context, req request.ResetPasswordRequest) error {
	if strings.TrimSpace(req.Token) == "" {
		return ErrEmailTokenInvalid
	}
	if err := validatePassword(req.NewPassword); err != nil {
		return err
	}
	if err := s.ensureDB(); err != nil {
		return err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		return apperror.Wrap(http.StatusInternalServerError, response.CodeUpdateUserPasswordFailed, "重置密码失败", err)
	}
	now := s.currentTime()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record model.AuthEmailToken
		err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ? AND purpose = ?", hashEmailToken(req.Token), model.AuthEmailTokenPurposeReset).
			First(&record).Error
		if err != nil {
			return ErrEmailTokenInvalid
		}
		if record.UsedAt != nil || record.InvalidatedAt != nil || !record.ExpiresAt.After(now) {
			return ErrEmailTokenInvalid
		}
		user, err := s.store.GetUserByIDForUpdate(ctx, tx, record.UserID)
		if err != nil || user.Email == nil || *user.Email != record.Email || user.EmailVerifiedAt == nil || user.Status != model.UserStatusActive {
			return ErrEmailTokenInvalid
		}
		if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.NewPassword)) == nil {
			return ErrUserPasswordNoDifference
		}
		if err := tx.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]interface{}{
			"password_hash": string(passwordHash),
			"auth_version":  gorm.Expr("auth_version + 1"),
		}).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&model.AuthEmailToken{}).Where("id = ?", record.ID).
			Update("used_at", now).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Model(&model.AuthEmailToken{}).
			Where("user_id = ? AND purpose = ? AND id <> ? AND used_at IS NULL AND invalidated_at IS NULL", user.ID, model.AuthEmailTokenPurposeReset, record.ID).
			Update("invalidated_at", now).Error; err != nil {
			return err
		}
		if s.refreshRepo != nil {
			return s.refreshRepo.RevokeAllByUserID(ctx, tx, user.ID, now, model.RefreshTokenRevokedReasonPasswordChange)
		}
		return nil
	})
}

func isUniqueViolation(err error, needles ...string) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	if !strings.Contains(message, "unique") && !strings.Contains(message, "duplicate") {
		return false
	}
	for _, needle := range needles {
		if strings.Contains(message, strings.ToLower(needle)) {
			return true
		}
	}
	return len(needles) == 0
}
