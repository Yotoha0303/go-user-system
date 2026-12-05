package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go-user-system/internal/apperror"
	"go-user-system/internal/model"
	"go-user-system/internal/request"
	"go-user-system/internal/response"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	MinPasswordCharacters = 12
	MaxPasswordBytes      = 72
)

var dummyPasswordHash = []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")

func (s *UserService) ensureDB() error {
	if s == nil || s.db == nil {
		return ErrDatabaseNotInitialized
	}
	return nil
}

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < MinPasswordCharacters || len([]byte(password)) > MaxPasswordBytes {
		return ErrPasswordTooShortOrTooLong
	}
	return nil
}

func generatedUsernameBase(email string) string {
	local, _, _ := strings.Cut(email, "@")
	var builder strings.Builder
	lastSeparator := false
	for _, r := range strings.ToLower(local) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			builder.WriteRune(r)
			lastSeparator = false
			continue
		}
		if builder.Len() > 0 && !lastSeparator {
			builder.WriteByte('-')
			lastSeparator = true
		}
	}
	base := strings.Trim(builder.String(), "-_")
	if len(base) > 48 {
		base = strings.Trim(base[:48], "-_")
	}
	if len(base) < 3 {
		if base == "" {
			base = "user"
		} else {
			base = "user-" + base
		}
	}
	return base
}

func generatedUsername(email string, attempt int) string {
	base := generatedUsernameBase(email)
	if attempt == 0 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, attempt+1)
}

func (s *UserService) Register(ctx context.Context, req request.RegisterRequest) (*RegisterResult, error) {
	username := strings.TrimSpace(req.Username)
	autoUsername := username == ""
	if !autoUsername && (len(username) < 3 || len(username) > 64) {
		return nil, ErrUsernameTooShort
	}
	if err := validatePassword(req.Password); err != nil {
		return nil, err
	}
	var email *string
	if strings.TrimSpace(req.Email) != "" {
		normalized, err := NormalizeEmail(req.Email)
		if err != nil {
			return nil, err
		}
		email = &normalized
	}
	if autoUsername && email == nil {
		return nil, ErrUsernameTooShort
	}
	if err := s.ensureDB(); err != nil {
		return nil, err
	}
	if email != nil {
		existing, err := s.store.GetUserByEmail(ctx, s.db, *email)
		if err == nil && existing != nil {
			return nil, ErrEmailAlreadyExists
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeRegisterFailed, "注册失败", err)
		}
	}

	hashBytes, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeRegisterFailed, "注册失败", err)
	}

	var user model.User
	var verificationToken string
	for attempt := 0; attempt < 1000; attempt++ {
		candidate := username
		if autoUsername {
			candidate = generatedUsername(*email, attempt)
		}
		userInfo, lookupErr := s.store.GetUserByUsername(ctx, s.db, candidate)
		if lookupErr == nil && userInfo != nil {
			if autoUsername {
				continue
			}
			return nil, ErrUsernameAlreadyExists
		}
		if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
			return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeRegisterFailed, "注册失败", lookupErr)
		}

		user = model.User{
			Username:     candidate,
			Email:        email,
			PasswordHash: string(hashBytes),
			Nickname:     candidate,
			Status:       model.UserStatusActive,
		}
		verificationToken = ""
		create := func(tx *gorm.DB) error {
			if err := s.store.CreateUser(ctx, tx, &user); err != nil {
				return err
			}
			if s.rbacRepo != nil {
				if err := s.rbacRepo.AssignRoleToUserByCode(ctx, tx, user.ID, model.RoleCodeUser); err != nil {
					return err
				}
			}
			if email != nil && s.emailConfigured() {
				var err error
				verificationToken, err = s.createEmailTokenTx(ctx, tx, user.ID, model.AuthEmailTokenPurposeVerify, *email, emailVerificationTTL)
				if err != nil {
					return err
				}
			}
			return nil
		}
		if s.rbacRepo == nil && email == nil {
			err = create(s.db)
		} else {
			err = s.db.WithContext(ctx).Transaction(create)
		}
		if err == nil {
			break
		}
		if isUniqueViolation(err, "idx_users_email", "users.email") {
			return nil, ErrEmailAlreadyExists
		}
		if isUniqueViolation(err, "idx_username", "users.username") {
			if autoUsername {
				continue
			}
			return nil, ErrUsernameAlreadyExists
		}
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeRegisterFailed, "注册失败", err)
	}
	if user.Username == "" {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeRegisterFailed, "注册失败", errors.New("could not allocate a unique username"))
	}

	status := EmailDeliveryNotRequired
	if email != nil {
		if !s.emailConfigured() {
			status = EmailDeliveryNotConfigured
		} else {
			status = s.sendEmailLink(ctx, *email, model.AuthEmailTokenPurposeVerify, verificationToken)
		}
	}
	return &RegisterResult{User: &user, DeliveryStatus: status}, nil
}

func (s *UserService) Login(ctx context.Context, req request.LoginRequest) (*model.User, error) {
	identifier := strings.TrimSpace(req.LoginIdentifier())
	if identifier == "" {
		return nil, ErrInvalidCredentials
	}
	if err := s.ensureDB(); err != nil {
		return nil, err
	}

	users, err := s.store.GetUsersByIdentifier(ctx, s.db, identifier)
	if err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeLoginFailed, "登录错误", err)
	}
	if len(users) != 1 {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(req.Password))
		return nil, ErrInvalidCredentials
	}
	user := &users[0]
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	if user.Status != model.UserStatusActive {
		return nil, ErrInvalidCredentials
	}

	lastLoginAt := s.currentTime()
	if err := s.store.UpdateLastLoginAtByID(ctx, s.db, user.ID, lastLoginAt); err != nil {
		return nil, apperror.Wrap(http.StatusInternalServerError, response.CodeLoginFailed, "登录错误", err)
	}
	user.LastLoginAt = &lastLoginAt
	return user, nil
}

func (s *UserService) GetProfile(ctx context.Context, userID int64) (*model.User, error) {
	if userID <= 0 {
		return nil, ErrInvalidUserID
	}

	if err := s.ensureDB(); err != nil {
		return nil, err
	}

	user, err := s.store.GetUserByID(ctx, s.db, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, apperror.Wrap(
			http.StatusInternalServerError,
			response.CodeGetProfileFailed,
			"获取用户信息失败",
			err,
		)
	}

	if user.Status != model.UserStatusActive {
		return nil, ErrUserDisabled
	}

	return user, nil
}

func (s *UserService) UpdateNickname(ctx context.Context, userID int64, nickname string) error {
	if userID <= 0 {
		return ErrInvalidUserID
	}

	nickname = strings.TrimSpace(nickname)

	if nickname == "" {
		return ErrNicknameEmpty
	}

	if len(nickname) > 64 {
		return ErrNicknameTooLong
	}

	if err := s.ensureDB(); err != nil {
		return err
	}

	user, err := s.store.GetUserByID(ctx, s.db, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return apperror.Wrap(
			http.StatusInternalServerError,
			response.CodeUpdateNicknameFailed,
			"更改昵称失败",
			err,
		)
	}

	if user.Nickname == nickname {
		return nil
	}

	if user.Status != model.UserStatusActive {
		return ErrUserDisabled
	}

	if err := s.store.UpdateNicknameByID(ctx, s.db, userID, nickname); err != nil {
		return apperror.Wrap(
			http.StatusInternalServerError,
			response.CodeUpdateNicknameFailed,
			"更改昵称失败",
			err,
		)
	}
	return nil
}

func (s *UserService) UpdateUserPassword(ctx context.Context, userID int64, req request.UpdatePasswordRequest) error {
	if userID <= 0 {
		return ErrInvalidUserID
	}
	if err := s.ensureDB(); err != nil {
		return err
	}
	if req.OldPassword == req.NewPassword {
		return ErrUserPasswordNoDifference
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		user, err := s.store.GetUserByIDForUpdate(ctx, tx, userID)
		if err != nil {
			return ErrUserNotFound
		}

		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.OldPassword)); err != nil {
			return ErrUserEnteredTheOldPasswordIncorrectly
		}

		if err := validatePassword(req.NewPassword); err != nil {
			return err
		}

		passwordHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
		if err != nil {
			return ErrInvalidCredentials
		}
		if err := s.store.UpdateUserPasswordByUserID(ctx, tx, userID, user.PasswordHash, string(passwordHash)); err != nil {
			return apperror.Wrap(
				http.StatusInternalServerError,
				response.CodeUpdateUserPasswordFailed,
				"修改密码失败",
				err,
			)
		}

		if s.refreshRepo != nil {
			if err := s.refreshRepo.RevokeAllByUserID(ctx, tx, userID, time.Now(), model.RefreshTokenRevokedReasonPasswordChange); err != nil {
				return apperror.Wrap(
					http.StatusInternalServerError,
					response.CodeUpdateUserPasswordFailed,
					"修改密码失败",
					err,
				)
			}
		}

		return nil
	})
}
