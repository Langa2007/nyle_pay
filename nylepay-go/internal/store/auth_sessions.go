package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/models"
)

var (
	ErrAuthSessionNotFound = errors.New("authentication session not found or expired")
	ErrRefreshTokenReused  = errors.New("refresh token reuse detected")
)

func (p *Postgres) CreateAuthSession(
	ctx context.Context,
	sessionID string,
	userID int64,
	refreshTokenHash string,
	expiresAt time.Time,
) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO auth_sessions (session_id, user_id, expires_at)
VALUES ($1, $2, $3)`, sessionID, userID, expiresAt); err != nil {
		return fmt.Errorf("create authentication session: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO auth_refresh_tokens (token_hash, session_id, expires_at)
VALUES ($1, $2, $3)`, refreshTokenHash, sessionID, expiresAt); err != nil {
		return fmt.Errorf("store refresh token digest: %w", err)
	}
	return tx.Commit()
}

func (p *Postgres) AuthSessionActive(
	ctx context.Context,
	sessionID string,
	userID int64,
	now time.Time,
) (bool, error) {
	var active bool
	err := p.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM auth_sessions
    WHERE session_id = $1 AND user_id = $2
      AND revoked_at IS NULL AND expires_at > $3
)`, sessionID, userID, now).Scan(&active)
	return active, err
}

func (p *Postgres) RotateAuthSession(
	ctx context.Context,
	oldRefreshHash, newRefreshHash string,
	now, newExpiresAt time.Time,
) (models.User, string, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.User{}, "", err
	}
	defer tx.Rollback()

	var sessionID string
	var userID int64
	var tokenExpiresAt, sessionExpiresAt time.Time
	var tokenUsedAt, revokedAt sql.NullTime
	err = tx.QueryRowContext(ctx, `
SELECT t.session_id, s.user_id, t.expires_at, t.used_at,
       s.expires_at, s.revoked_at
FROM auth_refresh_tokens t
JOIN auth_sessions s ON s.session_id = t.session_id
WHERE t.token_hash = $1
FOR UPDATE OF t, s`, oldRefreshHash).Scan(
		&sessionID, &userID, &tokenExpiresAt, &tokenUsedAt,
		&sessionExpiresAt, &revokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, "", ErrAuthSessionNotFound
	}
	if err != nil {
		return models.User{}, "", err
	}
	if tokenUsedAt.Valid {
		if _, err := tx.ExecContext(ctx, `
UPDATE auth_sessions SET revoked_at = COALESCE(revoked_at, $2)
WHERE session_id = $1`, sessionID, now); err != nil {
			return models.User{}, "", err
		}
		if err := tx.Commit(); err != nil {
			return models.User{}, "", err
		}
		return models.User{}, "", ErrRefreshTokenReused
	}
	if !tokenExpiresAt.After(now) || !sessionExpiresAt.After(now) || revokedAt.Valid {
		return models.User{}, "", ErrAuthSessionNotFound
	}

	user, err := p.scanUser(tx.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = $1 FOR UPDATE`, userID))
	if err != nil {
		return models.User{}, "", err
	}
	if !strings.EqualFold(user.AccountStatus, "ACTIVE") {
		return models.User{}, "", ErrInactiveAccount
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET last_activity_at = CURRENT_TIMESTAMP
WHERE id = $1 AND account_status = 'ACTIVE'
  AND last_activity_at < CURRENT_TIMESTAMP - INTERVAL '1 hour'`, userID); err != nil {
		return models.User{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE auth_refresh_tokens SET used_at = $2
WHERE token_hash = $1`, oldRefreshHash, now); err != nil {
		return models.User{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE auth_sessions SET expires_at = $2
WHERE session_id = $1 AND revoked_at IS NULL`, sessionID, newExpiresAt); err != nil {
		return models.User{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO auth_refresh_tokens (token_hash, session_id, expires_at)
VALUES ($1, $2, $3)`, newRefreshHash, sessionID, newExpiresAt); err != nil {
		return models.User{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return models.User{}, "", err
	}
	return user, sessionID, nil
}

func (p *Postgres) RevokeAuthSessionByRefreshHash(ctx context.Context, refreshHash string, now time.Time) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE auth_sessions
SET revoked_at = COALESCE(revoked_at, $2)
WHERE session_id = (
    SELECT session_id FROM auth_refresh_tokens WHERE token_hash = $1
)`, refreshHash, now)
	if err != nil {
		return fmt.Errorf("revoke authentication session: %w", err)
	}
	if _, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("confirm authentication session revocation: %w", err)
	}
	return nil
}

func (p *Postgres) RevokeAuthSession(ctx context.Context, sessionID string, now time.Time) error {
	_, err := p.db.ExecContext(ctx, `
UPDATE auth_sessions
SET revoked_at = COALESCE(revoked_at, $2)
WHERE session_id = $1`, sessionID, now)
	if err != nil {
		return fmt.Errorf("revoke authentication session: %w", err)
	}
	return nil
}
