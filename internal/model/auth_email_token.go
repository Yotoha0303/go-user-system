package model

import "time"

const (
	AuthEmailTokenPurposeVerify = "verify_email"
	AuthEmailTokenPurposeReset  = "reset_password"
)

type AuthEmailToken struct {
	ID            int64      `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID        int64      `gorm:"not null;index:idx_auth_email_tokens_user_purpose" json:"user_id"`
	Purpose       string     `gorm:"size:32;not null;index:idx_auth_email_tokens_user_purpose" json:"purpose"`
	Email         string     `gorm:"size:254;not null" json:"email"`
	TokenHash     string     `gorm:"size:64;not null;uniqueIndex:uk_auth_email_tokens_hash" json:"-"`
	ExpiresAt     time.Time  `gorm:"not null;index:idx_auth_email_tokens_expires_at" json:"expires_at"`
	UsedAt        *time.Time `gorm:"column:used_at" json:"used_at,omitempty"`
	InvalidatedAt *time.Time `gorm:"column:invalidated_at" json:"invalidated_at,omitempty"`
	CreatedAt     time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt     time.Time  `gorm:"autoUpdateTime" json:"updated_at"`
}

func (AuthEmailToken) TableName() string { return "auth_email_tokens" }
