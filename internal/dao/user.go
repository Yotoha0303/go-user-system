package dao

import (
	"context"
	"go-user-system/internal/model"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func CreateUser(ctx context.Context, db *gorm.DB, user *model.User) error {
	return withContext(ctx, db).Create(user).Error
}

func GetUserByUsername(ctx context.Context, db *gorm.DB, username string) (*model.User, error) {
	var user model.User
	return &user, withContext(ctx, db).Where("username =?", username).First(&user).Error
}

func GetUserByEmail(ctx context.Context, db *gorm.DB, email string) (*model.User, error) {
	var user model.User
	return &user, withContext(ctx, db).Where("lower(email) = lower(?)", email).First(&user).Error
}

func GetUsersByIdentifier(ctx context.Context, db *gorm.DB, identifier string) ([]model.User, error) {
	var users []model.User
	err := withContext(ctx, db).
		Where("lower(username) = lower(?) OR lower(email) = lower(?)", identifier, identifier).
		Order("id ASC").
		Find(&users).Error
	return users, err
}

func UpdateEmailByID(ctx context.Context, db *gorm.DB, id int64, email string) error {
	return withContext(ctx, db).Where("id = ?", id).Model(&model.User{}).Updates(map[string]interface{}{
		"email":             email,
		"email_verified_at": nil,
	}).Error
}

func GetUserByID(ctx context.Context, db *gorm.DB, id int64) (*model.User, error) {
	var user model.User
	return &user, withContext(ctx, db).Where("id = ?", id).First(&user).Error
}

func GetUserByIDForUpdate(ctx context.Context, db *gorm.DB, id int64) (*model.User, error) {
	var user model.User
	return &user, withContext(ctx, db).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&user).Error
}

func UpdateNicknameByID(ctx context.Context, db *gorm.DB, id int64, nickname string) error {
	return withContext(ctx, db).Where("id = ?", id).Model(&model.User{}).Update("nickname", nickname).Error
}

func UpdateLastLoginAtByID(ctx context.Context, db *gorm.DB, id int64, lastLoginAt time.Time) error {
	return withContext(ctx, db).Where("id = ?", id).Model(&model.User{}).Update("last_login_at", lastLoginAt).Error
}

func withContext(ctx context.Context, db *gorm.DB) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return db.WithContext(ctx)
}

func UpdateUserPasswordByUserID(ctx context.Context, db *gorm.DB, userID int64, oldPasswordHash, newPasswordHash string) error {
	result := withContext(ctx, db).
		Where("password_hash = ? and id = ?", oldPasswordHash, userID).
		Model(&model.User{}).
		Updates(map[string]interface{}{
			"password_hash": newPasswordHash,
			"auth_version":  gorm.Expr("auth_version + 1"),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListUser(ctx context.Context, db *gorm.DB, limit, offset int) (model.User, error) {
	var user model.User
	return user, withContext(ctx, db).Find(user).Limit(limit).Offset(offset).Error
}

func UserDisabled(ctx context.Context, db *gorm.DB, userID int64) error {
	return withContext(ctx, db).Where("id = ? and status = ?", userID, model.UserStatusActive).Model(&model.User{}).Update("status", model.UserStatusDisabled).Error
}
