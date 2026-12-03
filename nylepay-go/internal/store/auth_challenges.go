package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"github.com/nyle/nylepay/internal/models"
)

const maxChallengeAttempts = 5

func (p *Postgres) CreateAuthChallenge(
	ctx context.Context,
	userID int64,
	purpose, tokenHash string,
	expiresAt, createdAt, rateLimitBefore time.Time,
) error {
	result, err := p.db.ExecContext(ctx, `
INSERT INTO auth_challenges (user_id, purpose, token_hash, expires_at, created_at, attempts, verified_at)
VALUES ($1, $2, $3, $4, $5, 0, NULL)
ON CONFLICT (user_id, purpose) DO UPDATE
SET token_hash = EXCLUDED.token_hash,
    expires_at = EXCLUDED.expires_at,
    created_at = EXCLUDED.created_at,
    attempts = 0,
    verified_at = NULL
WHERE auth_challenges.created_at <= $6`,
		userID, purpose, tokenHash, expiresAt, createdAt, rateLimitBefore)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrChallengeRateLimited
	}
	return nil
}

func (p *Postgres) DeleteAuthChallenge(ctx context.Context, userID int64, purpose string) error {
	_, err := p.db.ExecContext(ctx,
		`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = $2`,
		userID, purpose)
	return err
}

func (p *Postgres) VerifyAuthChallenge(
	ctx context.Context,
	userID int64,
	purpose, tokenHash string,
	now time.Time,
) (bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var storedHash string
	var expiresAt time.Time
	var attempts int
	var verifiedAt sql.NullTime
	err = tx.QueryRowContext(ctx, `
SELECT token_hash, expires_at, attempts, verified_at
FROM auth_challenges
WHERE user_id = $1 AND purpose = $2
FOR UPDATE`, userID, purpose).Scan(&storedHash, &expiresAt, &attempts, &verifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if verifiedAt.Valid {
		return false, nil
	}
	if !expiresAt.After(now) || attempts >= maxChallengeAttempts {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = $2`,
			userID, purpose); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	if len(storedHash) != len(tokenHash) ||
		subtle.ConstantTimeCompare([]byte(storedHash), []byte(tokenHash)) != 1 {
		if attempts+1 >= maxChallengeAttempts {
			_, err = tx.ExecContext(ctx,
				`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = $2`,
				userID, purpose)
		} else {
			_, err = tx.ExecContext(ctx,
				`UPDATE auth_challenges SET attempts = attempts + 1 WHERE user_id = $1 AND purpose = $2`,
				userID, purpose)
		}
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE auth_challenges SET verified_at = $3 WHERE user_id = $1 AND purpose = $2`,
		userID, purpose, now); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (p *Postgres) ConsumeVerifiedAuthChallenge(
	ctx context.Context,
	userID int64,
	purpose string,
	now, verifiedAfter time.Time,
) error {
	result, err := p.db.ExecContext(ctx, `
DELETE FROM auth_challenges
WHERE user_id = $1 AND purpose = $2
  AND expires_at > $3 AND verified_at IS NOT NULL AND verified_at >= $4`,
		userID, purpose, now, verifiedAfter)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) ConfirmBusinessAccess(
	ctx context.Context,
	email, tokenHash string,
	now time.Time,
) (models.User, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.User{}, err
	}
	defer tx.Rollback()

	var userID int64
	var storedHash string
	var expiresAt time.Time
	var attempts int
	var verifiedAt sql.NullTime
	emailHash, err := p.piiLookupHash("email", email)
	if err != nil {
		return models.User{}, err
	}
	err = tx.QueryRowContext(ctx, `
SELECT u.id, c.token_hash, c.expires_at, c.attempts, c.verified_at
FROM users u
JOIN auth_challenges c ON c.user_id = u.id AND c.purpose = 'BUSINESS_ACCESS'
WHERE u.email_lookup_hash = $1
FOR UPDATE OF u, c`, emailHash).Scan(&userID, &storedHash, &expiresAt, &attempts, &verifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	if err != nil {
		return models.User{}, err
	}
	if !expiresAt.After(now) || attempts >= maxChallengeAttempts || verifiedAt.Valid {
		return models.User{}, ErrNotFound
	}
	if len(storedHash) != len(tokenHash) ||
		subtle.ConstantTimeCompare([]byte(storedHash), []byte(tokenHash)) != 1 {
		if attempts+1 >= maxChallengeAttempts {
			_, err = tx.ExecContext(ctx,
				`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = 'BUSINESS_ACCESS'`,
				userID)
		} else {
			_, err = tx.ExecContext(ctx,
				`UPDATE auth_challenges SET attempts = attempts + 1 WHERE user_id = $1 AND purpose = 'BUSINESS_ACCESS'`,
				userID)
		}
		if err != nil {
			return models.User{}, err
		}
		if err := tx.Commit(); err != nil {
			return models.User{}, err
		}
		return models.User{}, ErrNotFound
	}
	user, err := p.scanUser(tx.QueryRowContext(ctx, `
UPDATE users
SET email_verified = TRUE,
    account_status = CASE WHEN account_status = 'PENDING_EMAIL' THEN 'ACTIVE' ELSE account_status END
WHERE id = $1
RETURNING `+userColumns, userID))
	if err != nil {
		return models.User{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = 'BUSINESS_ACCESS'`,
		userID); err != nil {
		return models.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (p *Postgres) ResetPasswordWithToken(
	ctx context.Context,
	tokenHash, passwordHash string,
	now time.Time,
) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var userID int64
	var expiresAt time.Time
	err = tx.QueryRowContext(ctx, `
SELECT user_id, expires_at
FROM auth_challenges
WHERE purpose = 'PASSWORD_RESET' AND token_hash = $1
FOR UPDATE`, tokenHash).Scan(&userID, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !expiresAt.After(now) {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET password = $1,
    account_status = CASE WHEN account_status = 'PENDING_EMAIL' THEN 'ACTIVE' ELSE account_status END,
    failed_login_attempts = 0,
    lockout_until = NULL
WHERE id = $2`, passwordHash, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = 'PASSWORD_RESET'`,
		userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE auth_sessions SET revoked_at = COALESCE(revoked_at, $2)
WHERE user_id = $1 AND revoked_at IS NULL`, userID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) SetOTPEnabled(ctx context.Context, userID int64, enabled bool) error {
	result, err := p.db.ExecContext(ctx,
		`UPDATE users SET otp_enabled = $1 WHERE id = $2`,
		enabled, userID)
	if err != nil {
		return err
	}
	return requireUpdatedRow(result)
}

func (p *Postgres) VerifyMpesaChallenge(
	ctx context.Context,
	userID int64,
	tokenHash string,
	now time.Time,
) (bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var storedHash string
	var expiresAt time.Time
	var attempts int
	err = tx.QueryRowContext(ctx, `
SELECT token_hash, expires_at, attempts
FROM auth_challenges
WHERE user_id = $1 AND purpose = 'MPESA_VERIFICATION'
FOR UPDATE`, userID).Scan(&storedHash, &expiresAt, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !expiresAt.After(now) || attempts >= maxChallengeAttempts {
		return false, nil
	}
	if len(storedHash) != len(tokenHash) ||
		subtle.ConstantTimeCompare([]byte(storedHash), []byte(tokenHash)) != 1 {
		if attempts+1 >= maxChallengeAttempts {
			_, err = tx.ExecContext(ctx,
				`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = 'MPESA_VERIFICATION'`,
				userID)
		} else {
			_, err = tx.ExecContext(ctx, `
UPDATE auth_challenges SET attempts = attempts + 1
WHERE user_id = $1 AND purpose = 'MPESA_VERIFICATION'`, userID)
		}
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET mpesa_verified = TRUE WHERE id = $1`,
		userID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_challenges WHERE user_id = $1 AND purpose = 'MPESA_VERIFICATION'`,
		userID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
