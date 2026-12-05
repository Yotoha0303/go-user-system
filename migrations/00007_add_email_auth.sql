-- +goose NO TRANSACTION

-- +goose Up
ALTER TABLE users
    ADD COLUMN email VARCHAR(254) NULL DEFAULT NULL AFTER username,
    ADD COLUMN email_verified_at DATETIME(3) NULL DEFAULT NULL AFTER email,
    ADD UNIQUE KEY idx_users_email (email);

CREATE TABLE auth_email_tokens (
    id BIGINT NOT NULL AUTO_INCREMENT,
    user_id BIGINT NOT NULL,
    purpose VARCHAR(32) NOT NULL,
    email VARCHAR(254) NOT NULL,
    token_hash CHAR(64) NOT NULL,
    expires_at DATETIME(3) NOT NULL,
    used_at DATETIME(3) NULL DEFAULT NULL,
    invalidated_at DATETIME(3) NULL DEFAULT NULL,
    created_at DATETIME(3) NULL DEFAULT NULL,
    updated_at DATETIME(3) NULL DEFAULT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_auth_email_tokens_hash (token_hash),
    KEY idx_auth_email_tokens_user_purpose (user_id, purpose, created_at),
    KEY idx_auth_email_tokens_expires_at (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS auth_email_tokens;

ALTER TABLE users
    DROP KEY idx_users_email,
    DROP COLUMN email_verified_at,
    DROP COLUMN email;
