package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

var (
	ErrNotFound             = errors.New("resource not found")
	ErrInsufficientFunds    = errors.New("insufficient balance")
	ErrDuplicateEmail       = errors.New("user with this email already exists")
	ErrDuplicatePhone       = errors.New("MPesa number already registered")
	ErrInactiveAccount      = errors.New("account cannot initiate outgoing transactions")
	ErrKYCTransactionLimit  = errors.New("transaction blocked: KYC monthly limit exceeded")
	ErrFraudVelocityLimit   = errors.New("transaction blocked: hourly transaction limit exceeded")
	ErrFraudRapidFire       = errors.New("transaction blocked: rapid transaction pattern detected")
	ErrFraudDailyLimit      = errors.New("transaction blocked: daily transaction limit exceeded")
	ErrChallengeRateLimited = errors.New("verification code was recently sent")
	ErrKYCAlreadyVerified   = errors.New("identity is already verified")
)

type Postgres struct {
	db            *sql.DB
	feeRates      FeeRates
	encryptionKey string
}

type FeeRates struct {
	ExciseRate decimal.Decimal
	VATRate    decimal.Decimal
}

func DefaultFeeRates() FeeRates {
	return FeeRates{
		ExciseRate: decimal.NewFromInt(15),
		VATRate:    decimal.Zero,
	}
}

func ParseFeeRates(exciseRate, vatRate string) (FeeRates, error) {
	defaults := DefaultFeeRates()
	excise := defaults.ExciseRate
	if strings.TrimSpace(exciseRate) != "" {
		parsed, err := decimal.NewFromString(exciseRate)
		if err != nil || parsed.IsNegative() {
			return FeeRates{}, errors.New("invalid M-Pesa excise rate")
		}
		excise = parsed
	}
	vat := defaults.VATRate
	if strings.TrimSpace(vatRate) != "" {
		parsed, err := decimal.NewFromString(vatRate)
		if err != nil || parsed.IsNegative() {
			return FeeRates{}, errors.New("invalid M-Pesa VAT rate")
		}
		vat = parsed
	}
	return FeeRates{ExciseRate: excise, VATRate: vat}, nil
}

func NewPostgres(db *sql.DB, encryptionKey string, configuredRates ...FeeRates) *Postgres {
	rates := DefaultFeeRates()
	if len(configuredRates) > 0 {
		rates = configuredRates[0]
	}
	return &Postgres{db: db, feeRates: rates, encryptionKey: encryptionKey}
}

func (p *Postgres) EnsureSchema(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS users (
    id BIGSERIAL PRIMARY KEY,
    full_name TEXT NOT NULL,
    email TEXT NOT NULL UNIQUE,
    email_lookup_hash VARCHAR(64),
    password VARCHAR(255) NOT NULL,
    email_verified BOOLEAN NOT NULL DEFAULT FALSE,
    email_verification_token VARCHAR(255),
    email_verification_expires_at TIMESTAMP,
    role VARCHAR(32) NOT NULL DEFAULT 'USER',
    account_number VARCHAR(32) UNIQUE,
    mpesa_number TEXT UNIQUE,
    mpesa_lookup_hash VARCHAR(64),
    mpesa_verified BOOLEAN NOT NULL DEFAULT FALSE,
    bank_account_number TEXT,
    bank_name TEXT,
    bank_verification_status VARCHAR(32) NOT NULL DEFAULT 'NONE',
    crypto_address TEXT,
    kyc_status VARCHAR(32) NOT NULL DEFAULT 'NONE',
    kyc_provider VARCHAR(64),
    kyc_reference VARCHAR(255),
    kyc_verified_at TIMESTAMP,
    otp_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    otp_secret VARCHAR(255),
    app_pin_hash VARCHAR(255),
    app_pin_updated_at TIMESTAMP,
    app_last_unlock_at TIMESTAMP,
    app_pin_failed_attempts INTEGER NOT NULL DEFAULT 0,
    app_pin_lockout_until TIMESTAMPTZ,
    account_status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE',
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    lockout_until TIMESTAMP,
    legal_hold_authority VARCHAR(255),
    legal_hold_reference VARCHAR(255),
    legal_hold_reason TEXT,
    legal_hold_until TIMESTAMP,
    legal_hold_updated_at TIMESTAMP,
    last_activity_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS mpesa_verified BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_lookup_hash VARCHAR(64);
ALTER TABLE users ADD COLUMN IF NOT EXISTS mpesa_lookup_hash VARCHAR(64);
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verification_token VARCHAR(255);
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verification_expires_at TIMESTAMP;
ALTER TABLE users ADD COLUMN IF NOT EXISTS app_pin_failed_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS app_pin_lockout_until TIMESTAMPTZ;
ALTER TABLE users ALTER COLUMN full_name TYPE TEXT;
ALTER TABLE users ALTER COLUMN email TYPE TEXT;
ALTER TABLE users ALTER COLUMN mpesa_number TYPE TEXT;
ALTER TABLE users ALTER COLUMN bank_account_number TYPE TEXT;
ALTER TABLE users ALTER COLUMN bank_name TYPE TEXT;
ALTER TABLE users ALTER COLUMN crypto_address TYPE TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_lookup_hash
    ON users(email_lookup_hash) WHERE email_lookup_hash IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_mpesa_lookup_hash
    ON users(mpesa_lookup_hash) WHERE mpesa_lookup_hash IS NOT NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS otp_secret VARCHAR(255);
ALTER TABLE users ADD COLUMN IF NOT EXISTS legal_hold_authority VARCHAR(255);
ALTER TABLE users ADD COLUMN IF NOT EXISTS legal_hold_reference VARCHAR(255);
ALTER TABLE users ADD COLUMN IF NOT EXISTS legal_hold_reason TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS legal_hold_until TIMESTAMP;
ALTER TABLE users ADD COLUMN IF NOT EXISTS legal_hold_updated_at TIMESTAMP;
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_activity_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP;
CREATE TABLE IF NOT EXISTS issued_account_numbers (
    account_number VARCHAR(32) PRIMARY KEY,
    user_id BIGINT NOT NULL UNIQUE,
    issued_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    retired_at TIMESTAMPTZ
);
INSERT INTO issued_account_numbers (account_number, user_id)
SELECT account_number, id FROM users WHERE account_number IS NOT NULL
ON CONFLICT (account_number) DO NOTHING;
CREATE TABLE IF NOT EXISTS user_next_of_kin (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    phone TEXT NOT NULL,
    relationship TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS succession_claims (
    id BIGSERIAL PRIMARY KEY,
    deceased_user_id BIGINT NOT NULL REFERENCES users(id),
    claimant_user_id BIGINT NOT NULL REFERENCES users(id),
    target_account_number VARCHAR(32) NOT NULL,
    relationship TEXT NOT NULL,
    death_certificate_reference TEXT NOT NULL,
    succession_document_reference TEXT NOT NULL,
    payout_method VARCHAR(32) NOT NULL,
    payout_destination TEXT NOT NULL,
    payout_account_name TEXT NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'PENDING_REVIEW',
    previous_account_status VARCHAR(20) NOT NULL,
    review_notes TEXT,
    reviewer_user_id BIGINT,
    reviewed_at TIMESTAMPTZ,
    payout_reference TEXT,
    settled_by BIGINT,
    settled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_succession_claims_status_created
    ON succession_claims(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_succession_claims_deceased
    ON succession_claims(deceased_user_id, status);
CREATE TABLE IF NOT EXISTS auth_challenges (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose VARCHAR(64) NOT NULL,
    token_hash CHAR(64) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    verified_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, purpose)
);
CREATE TABLE IF NOT EXISTS auth_sessions (
    session_id VARCHAR(64) PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_auth_sessions_user_expiry
    ON auth_sessions(user_id, expires_at DESC);
CREATE TABLE IF NOT EXISTS auth_refresh_tokens (
    token_hash CHAR(64) PRIMARY KEY,
    session_id VARCHAR(64) NOT NULL REFERENCES auth_sessions(session_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_auth_refresh_tokens_session
    ON auth_refresh_tokens(session_id);
CREATE TABLE IF NOT EXISTS wallets (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    default_currency VARCHAR(8) NOT NULL DEFAULT 'KSH',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_wallets_user_id ON wallets(user_id);
CREATE TABLE IF NOT EXISTS wallet_balances (
    wallet_id BIGINT NOT NULL REFERENCES wallets(id) ON DELETE CASCADE,
    currency_code VARCHAR(8) NOT NULL,
    amount NUMERIC(38, 18) NOT NULL DEFAULT 0,
    PRIMARY KEY (wallet_id, currency_code)
);
CREATE TABLE IF NOT EXISTS crypto_wallets (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    chain VARCHAR(20) NOT NULL,
    address TEXT NOT NULL,
    address_lookup_hash VARCHAR(64),
    encrypted_private_key VARCHAR(1024) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_crypto_wallet_user_chain UNIQUE (user_id, chain)
);
ALTER TABLE crypto_wallets ADD COLUMN IF NOT EXISTS address_lookup_hash VARCHAR(64);
ALTER TABLE crypto_wallets ALTER COLUMN address TYPE TEXT;
CREATE INDEX IF NOT EXISTS idx_crypto_wallets_address_hash ON crypto_wallets(address_lookup_hash);
CREATE TABLE IF NOT EXISTS user_bank_details (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bank_name TEXT NOT NULL,
    bank_code VARCHAR(64) NOT NULL,
    account_number TEXT NOT NULL,
    account_lookup_hash VARCHAR(64),
    account_name TEXT NOT NULL,
    verification_status VARCHAR(32) NOT NULL DEFAULT 'VERIFIED',
    verified_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
ALTER TABLE user_bank_details ADD COLUMN IF NOT EXISTS account_lookup_hash VARCHAR(64);
ALTER TABLE user_bank_details ALTER COLUMN bank_name TYPE TEXT;
ALTER TABLE user_bank_details ALTER COLUMN account_number TYPE TEXT;
ALTER TABLE user_bank_details ALTER COLUMN account_name TYPE TEXT;
ALTER TABLE user_bank_details DROP CONSTRAINT IF EXISTS user_bank_details_user_id_bank_code_account_number_key;
CREATE UNIQUE INDEX IF NOT EXISTS uq_user_bank_account_lookup
    ON user_bank_details(user_id, bank_code, account_lookup_hash);
CREATE INDEX IF NOT EXISTS idx_user_bank_details_user ON user_bank_details(user_id, verified_at DESC);
CREATE TABLE IF NOT EXISTS user_exchange_keys (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    exchange_name VARCHAR(32) NOT NULL,
    encrypted_api_key VARCHAR(2048) NOT NULL,
    encrypted_api_secret VARCHAR(2048) NOT NULL,
    linked_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (user_id, exchange_name)
);
CREATE INDEX IF NOT EXISTS idx_user_exchange_keys_user ON user_exchange_keys(user_id);
CREATE TABLE IF NOT EXISTS merchants (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    business_name TEXT,
    business_email TEXT,
    webhook_url TEXT,
    webhook_secret VARCHAR(255),
    public_key VARCHAR(64) UNIQUE,
    encrypted_secret_key VARCHAR(1024),
    status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
    kyc_status VARCHAR(32) NOT NULL DEFAULT 'NONE',
    settlement_account_id BIGINT,
    settlement_currency VARCHAR(8) NOT NULL DEFAULT 'KES',
    fee_percent NUMERIC(10, 4) NOT NULL DEFAULT 1.5,
    pending_settlement NUMERIC(19, 4) NOT NULL DEFAULT 0,
    settlement_phone TEXT,
    settlement_bank_account TEXT,
    settlement_bank_name TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_merchants_user_id UNIQUE (user_id)
);
ALTER TABLE merchants ALTER COLUMN business_name TYPE TEXT;
ALTER TABLE merchants ALTER COLUMN business_email TYPE TEXT;
ALTER TABLE merchants ALTER COLUMN settlement_phone TYPE TEXT;
ALTER TABLE merchants ALTER COLUMN settlement_bank_account TYPE TEXT;
ALTER TABLE merchants ALTER COLUMN settlement_bank_name TYPE TEXT;
CREATE TABLE IF NOT EXISTS transactions (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    type VARCHAR(64) NOT NULL,
    provider VARCHAR(64),
    amount NUMERIC(38, 18) NOT NULL,
    currency VARCHAR(16) NOT NULL,
    status VARCHAR(32) NOT NULL,
    timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    external_id VARCHAR(255) UNIQUE,
    metadata TEXT,
    transaction_code VARCHAR(32) UNIQUE,
    source_rail VARCHAR(32),
    destination_rail VARCHAR(32),
    route_group VARCHAR(64)
);
CREATE INDEX IF NOT EXISTS idx_transactions_user_timestamp ON transactions(user_id, timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_transactions_user_status ON transactions(user_id, status);
CREATE TABLE IF NOT EXISTS checkout_sessions (
    id BIGSERIAL PRIMARY KEY,
    merchant_id BIGINT NOT NULL,
    customer_id BIGINT,
    amount NUMERIC(38, 18) NOT NULL,
    currency VARCHAR(16),
    description TEXT,
    provider VARCHAR(64),
    payment_method VARCHAR(64),
    customer_email TEXT,
    customer_phone TEXT,
    provider_intent_id VARCHAR(255),
    reference VARCHAR(255) UNIQUE,
    status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
    redirect_url TEXT,
    callback_url TEXT,
    metadata TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at TIMESTAMP
);
ALTER TABLE checkout_sessions ALTER COLUMN customer_email TYPE TEXT;
ALTER TABLE checkout_sessions ALTER COLUMN customer_phone TYPE TEXT;
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_merchant_created ON checkout_sessions(merchant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_checkout_sessions_provider_intent ON checkout_sessions(provider_intent_id);
CREATE TABLE IF NOT EXISTS refunds (
    id BIGSERIAL PRIMARY KEY,
    transaction_id BIGINT NOT NULL REFERENCES transactions(id),
    checkout_session_id BIGINT REFERENCES checkout_sessions(id),
    merchant_id BIGINT NOT NULL REFERENCES merchants(id),
    customer_id BIGINT REFERENCES users(id),
    amount NUMERIC(38, 18) NOT NULL,
    currency VARCHAR(16) NOT NULL,
    reason VARCHAR(255) NOT NULL,
    status VARCHAR(32) NOT NULL,
    provider_refund_id VARCHAR(255),
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
ALTER TABLE refunds ADD COLUMN IF NOT EXISTS checkout_session_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_refunds_transaction_id ON refunds(transaction_id);
CREATE TABLE IF NOT EXISTS webhook_delivery_logs (
    id BIGSERIAL PRIMARY KEY,
    event_id VARCHAR(64) NOT NULL,
    merchant_id BIGINT NOT NULL,
    event_type VARCHAR(64),
    payload TEXT,
    status VARCHAR(32),
    attempts INTEGER NOT NULL DEFAULT 0,
    last_http_status INTEGER,
    last_error TEXT,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_attempt_at TIMESTAMP,
    next_retry_at TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_wdl_merchant_status ON webhook_delivery_logs(merchant_id, status);
CREATE INDEX IF NOT EXISTS idx_wdl_status_next_retry ON webhook_delivery_logs(status, next_retry_at);
CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT,
    event_type VARCHAR(128) NOT NULL,
    description TEXT NOT NULL,
    ip_address VARCHAR(64),
    user_agent TEXT,
    outcome VARCHAR(32) NOT NULL,
    metadata TEXT,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_user_timestamp ON audit_logs(user_id, timestamp DESC);`
	for _, statement := range strings.Split(schema, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := p.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if _, err := p.db.ExecContext(ctx, `
CREATE OR REPLACE FUNCTION prevent_audit_log_mutation() RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit log records are append-only';
END;
$$ LANGUAGE plpgsql`); err != nil {
		return err
	}
	if _, err := p.db.ExecContext(ctx, `
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgname = 'audit_logs_immutable' AND NOT tgisinternal
    ) THEN
        CREATE TRIGGER audit_logs_immutable
        BEFORE UPDATE OR DELETE ON audit_logs
        FOR EACH ROW EXECUTE FUNCTION prevent_audit_log_mutation();
    END IF;
END;
$$`); err != nil {
		return err
	}
	return nil
}

type Registration struct {
	FullName      string
	Email         string
	Password      string
	MpesaNumber   string
	Currencies    []string
	AccountStatus string
	EmailVerified bool
}

type BankDepositIntent struct {
	UserID             int64
	Amount             decimal.Decimal
	Currency           string
	BankCode           string
	BankName           string
	AccountNumber      string
	AccountName        string
	Country            string
	RequestedReference string
}

type CryptoWalletResult struct {
	Address         string   `json:"address"`
	Chains          []string `json:"chains"`
	SupportedTokens []string `json:"supportedTokens"`
	Message         string   `json:"message"`
}

type BusinessRegistrationInput struct {
	BusinessName          string
	BusinessEmail         string
	WebhookURL            string
	SettlementMethod      string
	SettlementPhone       string
	SettlementBankName    string
	SettlementBankAccount string
	PublicKey             string
	EncryptedSecretKey    string
	WebhookSecret         string
}

type MpesaWithdrawalReservation struct {
	Transaction models.Transaction
	Fee         decimal.Decimal
}

func (p *Postgres) CreateUser(ctx context.Context, input Registration) (models.User, error) {
	input.Email = strings.ToLower(strings.TrimSpace(input.Email))
	emailHash, err := p.piiLookupHash("email", input.Email)
	if err != nil {
		return models.User{}, err
	}
	encryptedName, err := p.encryptPII(input.FullName)
	if err != nil {
		return models.User{}, err
	}
	encryptedEmail, err := p.encryptPII(input.Email)
	if err != nil {
		return models.User{}, err
	}
	var mpesaHash any
	encryptedMpesa, err := p.encryptPII(input.MpesaNumber)
	if err != nil {
		return models.User{}, err
	}
	if input.MpesaNumber != "" {
		hash, err := p.piiLookupHash("mpesa", input.MpesaNumber)
		if err != nil {
			return models.User{}, err
		}
		mpesaHash = hash
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.User{}, err
	}
	defer tx.Rollback()

	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE email_lookup_hash = $1)`, emailHash,
	).Scan(&exists); err != nil {
		return models.User{}, err
	}
	if exists {
		return models.User{}, ErrDuplicateEmail
	}
	if input.MpesaNumber != "" {
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM users WHERE mpesa_lookup_hash = $1)`, mpesaHash,
		).Scan(&exists); err != nil {
			return models.User{}, err
		}
		if exists {
			return models.User{}, ErrDuplicatePhone
		}
	}

	user, err := p.scanUser(tx.QueryRowContext(ctx, `
INSERT INTO users (
    full_name, email, email_lookup_hash, password,
    mpesa_number, mpesa_lookup_hash, account_status, email_verified
)
VALUES (
    $1, $2, $3, $4, NULLIF($5, ''), $6,
    COALESCE(NULLIF($7, ''), 'ACTIVE'), $8
)
RETURNING `+userColumns,
		encryptedName, encryptedEmail, emailHash, input.Password,
		encryptedMpesa, mpesaHash, input.AccountStatus, input.EmailVerified,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "mpesa") {
				return models.User{}, ErrDuplicatePhone
			}
			return models.User{}, ErrDuplicateEmail
		}
		return models.User{}, err
	}

	var walletID int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO wallets (user_id) VALUES ($1) RETURNING id`, user.ID,
	).Scan(&walletID)
	if err != nil {
		return models.User{}, err
	}
	for _, currency := range input.Currencies {
		if _, err = tx.ExecContext(ctx,
			`INSERT INTO wallet_balances (wallet_id, currency_code, amount) VALUES ($1, $2, 0)`,
			walletID, currency,
		); err != nil {
			return models.User{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (p *Postgres) CreateCryptoWallet(
	ctx context.Context,
	userID int64,
	generatedAddress, generatedEncryptedKey string,
) (CryptoWalletResult, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return CryptoWalletResult{}, err
	}
	defer tx.Rollback()

	var lockedUserID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID,
	).Scan(&lockedUserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CryptoWalletResult{}, ErrNotFound
		}
		return CryptoWalletResult{}, err
	}

	chains := []string{"ETHEREUM", "POLYGON", "ARBITRUM", "BASE"}
	tokens := []string{"ETH", "USDT", "USDC", "DAI"}
	address, encryptedKey := generatedAddress, generatedEncryptedKey
	rows, err := tx.QueryContext(ctx, `
SELECT address, encrypted_private_key FROM crypto_wallets
WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return CryptoWalletResult{}, err
	}
	hasExisting := false
	for rows.Next() {
		var existingAddress, existingEncryptedKey string
		if err := rows.Scan(&existingAddress, &existingEncryptedKey); err != nil {
			rows.Close()
			return CryptoWalletResult{}, err
		}
		existingAddress, err = p.decryptPII(existingAddress)
		if err != nil {
			rows.Close()
			return CryptoWalletResult{}, err
		}
		if !hasExisting {
			address, encryptedKey = existingAddress, existingEncryptedKey
			hasExisting = true
			continue
		}
		if !strings.EqualFold(address, existingAddress) || encryptedKey != existingEncryptedKey {
			rows.Close()
			return CryptoWalletResult{}, errors.New("inconsistent crypto wallet records")
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return CryptoWalletResult{}, err
	}
	if err := rows.Close(); err != nil {
		return CryptoWalletResult{}, err
	}
	if strings.TrimSpace(address) == "" || strings.TrimSpace(encryptedKey) == "" {
		return CryptoWalletResult{}, errors.New("crypto wallet key material is required")
	}
	addressHash, err := p.piiLookupHash("crypto_address", address)
	if err != nil {
		return CryptoWalletResult{}, err
	}
	encryptedAddress, err := p.encryptPII(address)
	if err != nil {
		return CryptoWalletResult{}, err
	}

	for _, chain := range chains {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO crypto_wallets (user_id, chain, address, address_lookup_hash, encrypted_private_key)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, chain) DO NOTHING`,
			userID, chain, encryptedAddress, addressHash, encryptedKey,
		); err != nil {
			return CryptoWalletResult{}, err
		}
	}

	var walletID int64
	err = tx.QueryRowContext(ctx, `
SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID,
	).Scan(&walletID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx,
			`INSERT INTO wallets (user_id) VALUES ($1) RETURNING id`, userID,
		).Scan(&walletID)
	}
	if err != nil {
		return CryptoWalletResult{}, err
	}
	for _, currency := range []string{"ETH", "USDT", "USDC", "DAI", "KSH", "USD"} {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO wallet_balances (wallet_id, currency_code, amount)
VALUES ($1, $2, 0)
ON CONFLICT (wallet_id, currency_code) DO NOTHING`, walletID, currency); err != nil {
			return CryptoWalletResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET crypto_address = $1 WHERE id = $2`, encryptedAddress, userID,
	); err != nil {
		return CryptoWalletResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return CryptoWalletResult{}, err
	}

	return CryptoWalletResult{
		Address:         address,
		Chains:          chains,
		SupportedTokens: tokens,
		Message:         "Custody wallet created on Ethereum, Polygon, Arbitrum, and Base. Deposit to the address above on any of these chains.",
	}, nil
}

const businessMerchantColumns = `id, user_id, COALESCE(business_name, ''),
    COALESCE(business_email, ''), COALESCE(webhook_url, ''),
    COALESCE(webhook_secret, ''), COALESCE(public_key, ''),
    COALESCE(encrypted_secret_key, ''), COALESCE(status, 'PENDING'),
    COALESCE(kyc_status, 'NONE')`

func (p *Postgres) scanBusinessMerchant(row *sql.Row) (models.Merchant, error) {
	var merchant models.Merchant
	err := row.Scan(
		&merchant.ID, &merchant.UserID, &merchant.BusinessName, &merchant.BusinessEmail,
		&merchant.WebhookURL, &merchant.WebhookSecret, &merchant.PublicKey,
		&merchant.EncryptedSecretKey, &merchant.Status, &merchant.KycStatus,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Merchant{}, ErrNotFound
	}
	if err != nil {
		return models.Merchant{}, err
	}
	for _, field := range []*string{&merchant.BusinessName, &merchant.BusinessEmail} {
		*field, err = p.decryptPII(*field)
		if err != nil {
			return models.Merchant{}, err
		}
	}
	return merchant, err
}

func lockBusinessUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	var lockedUserID int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID,
	).Scan(&lockedUserID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (p *Postgres) GetOrCreateSandboxWorkspace(
	ctx context.Context,
	userID int64,
	email, publicKey, encryptedSecretKey, webhookSecret string,
) (models.Merchant, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Merchant{}, err
	}
	defer tx.Rollback()
	if err := lockBusinessUser(ctx, tx, userID); err != nil {
		return models.Merchant{}, err
	}

	merchant, err := p.scanBusinessMerchant(tx.QueryRowContext(ctx,
		`SELECT `+businessMerchantColumns+` FROM merchants WHERE user_id = $1 FOR UPDATE`, userID,
	))
	if err == nil {
		if err := tx.Commit(); err != nil {
			return models.Merchant{}, err
		}
		return merchant, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return models.Merchant{}, err
	}
	if publicKey == "" || encryptedSecretKey == "" || webhookSecret == "" {
		return models.Merchant{}, errors.New("sandbox credential material is required")
	}
	encryptedEmail, err := p.encryptPII(email)
	if err != nil {
		return models.Merchant{}, err
	}
	merchant, err = p.scanBusinessMerchant(tx.QueryRowContext(ctx, `
INSERT INTO merchants (
    user_id, business_name, business_email, public_key, encrypted_secret_key,
    webhook_secret, status, kyc_status
) VALUES ($1, 'Sandbox Workspace', $2, $3, $4, $5, 'SANDBOX', 'NONE')
RETURNING `+businessMerchantColumns, userID, encryptedEmail, publicKey, encryptedSecretKey, webhookSecret))
	if err != nil {
		return models.Merchant{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Merchant{}, err
	}
	return merchant, nil
}

func (p *Postgres) RegisterBusiness(
	ctx context.Context,
	userID int64,
	input BusinessRegistrationInput,
) (models.Merchant, bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Merchant{}, false, err
	}
	defer tx.Rollback()
	if err := lockBusinessUser(ctx, tx, userID); err != nil {
		return models.Merchant{}, false, err
	}

	merchant, err := p.scanBusinessMerchant(tx.QueryRowContext(ctx,
		`SELECT `+businessMerchantColumns+` FROM merchants WHERE user_id = $1 FOR UPDATE`, userID,
	))
	create := errors.Is(err, ErrNotFound)
	if err != nil && !create {
		return models.Merchant{}, false, err
	}
	if input.BusinessName == "" {
		return models.Merchant{}, false, errors.New("businessName is required")
	}
	if input.PublicKey == "" || input.EncryptedSecretKey == "" || input.WebhookSecret == "" {
		return models.Merchant{}, false, errors.New("production credential material is required")
	}
	encryptedBusinessName, err := p.encryptPII(input.BusinessName)
	if err != nil {
		return models.Merchant{}, false, err
	}
	encryptedBusinessEmail, err := p.encryptPII(input.BusinessEmail)
	if err != nil {
		return models.Merchant{}, false, err
	}
	encryptedSettlementPhone, err := p.encryptPII(input.SettlementPhone)
	if err != nil {
		return models.Merchant{}, false, err
	}
	encryptedSettlementBankName, err := p.encryptPII(input.SettlementBankName)
	if err != nil {
		return models.Merchant{}, false, err
	}
	encryptedSettlementBankAccount, err := p.encryptPII(input.SettlementBankAccount)
	if err != nil {
		return models.Merchant{}, false, err
	}

	if create {
		merchant, err = p.scanBusinessMerchant(tx.QueryRowContext(ctx, `
INSERT INTO merchants (
    user_id, business_name, business_email, webhook_url, webhook_secret,
    public_key, encrypted_secret_key, status, kyc_status,
    settlement_phone, settlement_bank_name, settlement_bank_account
) VALUES ($1, $2, $3, $4, $5, $6, $7, 'PENDING', 'PENDING',
          NULLIF($8, ''), NULLIF($9, ''), NULLIF($10, ''))
RETURNING `+businessMerchantColumns,
			userID, encryptedBusinessName, encryptedBusinessEmail, input.WebhookURL, input.WebhookSecret,
			input.PublicKey, input.EncryptedSecretKey,
			encryptedSettlementPhone, encryptedSettlementBankName, encryptedSettlementBankAccount,
		))
		if err != nil {
			return models.Merchant{}, false, err
		}
	} else {
		rotateSecrets := strings.HasPrefix(merchant.PublicKey, "npy_test_pk_")
		merchant, err = p.scanBusinessMerchant(tx.QueryRowContext(ctx, `
UPDATE merchants SET
    business_name = $1,
    business_email = $2,
    webhook_url = $3,
    webhook_secret = CASE WHEN $4 THEN $5 ELSE webhook_secret END,
    public_key = CASE WHEN $4 THEN $6 ELSE public_key END,
    encrypted_secret_key = CASE WHEN $4 THEN $7 ELSE encrypted_secret_key END,
    status = 'PENDING',
    kyc_status = 'PENDING',
    settlement_phone = COALESCE(NULLIF($8, ''), settlement_phone),
    settlement_bank_name = COALESCE(NULLIF($9, ''), settlement_bank_name),
    settlement_bank_account = COALESCE(NULLIF($10, ''), settlement_bank_account)
WHERE user_id = $11
RETURNING `+businessMerchantColumns,
			encryptedBusinessName, encryptedBusinessEmail, input.WebhookURL, rotateSecrets,
			input.WebhookSecret, input.PublicKey, input.EncryptedSecretKey,
			encryptedSettlementPhone, encryptedSettlementBankName, encryptedSettlementBankAccount,
			userID,
		))
		if err != nil {
			return models.Merchant{}, false, err
		}
		if err := tx.Commit(); err != nil {
			return models.Merchant{}, false, err
		}
		return merchant, rotateSecrets, nil
	}

	if err := tx.Commit(); err != nil {
		return models.Merchant{}, false, err
	}
	return merchant, true, nil
}

func (p *Postgres) SaveKYCSubmission(ctx context.Context, userID int64, provider, reference string) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE users
SET kyc_status = 'PENDING', kyc_provider = $1, kyc_reference = $2, kyc_verified_at = NULL
WHERE id = $3 AND COALESCE(kyc_status, 'NONE') <> 'VERIFIED'`, provider, reference, userID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows > 0 {
		return nil
	}
	var status string
	if err := p.db.QueryRowContext(ctx,
		`SELECT COALESCE(kyc_status, 'NONE') FROM users WHERE id = $1`, userID,
	).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if strings.EqualFold(status, "VERIFIED") {
		return ErrKYCAlreadyVerified
	}
	return ErrNotFound
}

func (p *Postgres) ProcessKYCResult(ctx context.Context, reference string, verified bool) error {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return errors.New("KYC job reference is required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var userID int64
	var accountNumber string
	err = tx.QueryRowContext(ctx, `
SELECT id, COALESCE(account_number, '')
FROM users
WHERE kyc_reference = $1
LIMIT 1
FOR UPDATE`, reference).Scan(&userID, &accountNumber)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	if !verified {
		if _, err := tx.ExecContext(ctx, `
UPDATE users
SET kyc_status = 'REJECTED',
    kyc_provider = 'SMILE_IDENTITY',
    kyc_verified_at = NULL
WHERE id = $1`, userID); err != nil {
			return err
		}
		return tx.Commit()
	}

	if accountNumber != "" {
		if _, err := tx.ExecContext(ctx, `
UPDATE users
SET kyc_status = 'VERIFIED',
    kyc_provider = 'SMILE_IDENTITY',
    kyc_verified_at = COALESCE(kyc_verified_at, CURRENT_TIMESTAMP)
WHERE id = $1`, userID); err != nil {
			return err
		}
		return tx.Commit()
	}

	for attempt := 0; attempt < 10; attempt++ {
		candidate, err := newAccountNumber()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SAVEPOINT kyc_account_number`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO issued_account_numbers (account_number, user_id)
VALUES ($1, $2)`, candidate, userID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				if _, rollbackErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT kyc_account_number`); rollbackErr != nil {
					return rollbackErr
				}
				if _, releaseErr := tx.ExecContext(ctx, `RELEASE SAVEPOINT kyc_account_number`); releaseErr != nil {
					return releaseErr
				}
				continue
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE users
SET account_number = $1,
    kyc_status = 'VERIFIED',
    kyc_provider = 'SMILE_IDENTITY',
    kyc_verified_at = COALESCE(kyc_verified_at, CURRENT_TIMESTAMP)
WHERE id = $2`, candidate, userID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				if _, rollbackErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT kyc_account_number`); rollbackErr != nil {
					return rollbackErr
				}
				if _, releaseErr := tx.ExecContext(ctx, `RELEASE SAVEPOINT kyc_account_number`); releaseErr != nil {
					return releaseErr
				}
				continue
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `RELEASE SAVEPOINT kyc_account_number`); err != nil {
			return err
		}
		return tx.Commit()
	}
	return errors.New("failed to generate a unique account number")
}

func newAccountNumber() (string, error) {
	var entropy [8]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", fmt.Errorf("generate account number: %w", err)
	}
	accountNumber := make([]byte, 11)
	copy(accountNumber, "NPY")
	for index, value := range entropy {
		accountNumber[index+3] = nylePayAccountNumberAlphabet[value&31]
	}
	return string(accountNumber), nil
}

const nylePayAccountNumberAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func IsNylePayAccountNumber(accountNumber string) bool {
	if len(accountNumber) != 11 || !strings.HasPrefix(accountNumber, "NPY") {
		return false
	}
	for _, character := range accountNumber[3:] {
		if !strings.ContainsRune(nylePayAccountNumberAlphabet, character) {
			return false
		}
	}
	return true
}

func (p *Postgres) UserByEmail(ctx context.Context, email string) (models.User, error) {
	lookupHash, err := p.piiLookupHash("email", email)
	if err != nil {
		return models.User{}, err
	}
	return p.scanUser(p.db.QueryRowContext(ctx, `
SELECT `+userColumns+`
FROM users WHERE email_lookup_hash = $1`, lookupHash))
}

func (p *Postgres) UserByID(ctx context.Context, id int64) (models.User, error) {
	return p.scanUser(p.db.QueryRowContext(ctx, `
SELECT `+userColumns+`
FROM users WHERE id = $1`, id))
}

func (p *Postgres) UserByIdentifier(ctx context.Context, identifier string) (models.User, error) {
	identifier = strings.TrimSpace(identifier)
	var query string
	var argument any
	switch {
	case IsNylePayAccountNumber(strings.ToUpper(identifier)):
		query = `SELECT ` + userColumns + ` FROM users WHERE UPPER(account_number) = $1`
	case strings.Contains(identifier, "@"):
		query = `SELECT ` + userColumns + ` FROM users WHERE email_lookup_hash = $1 AND email_verified = TRUE`
		var err error
		argument, err = p.piiLookupHash("email", identifier)
		if err != nil {
			return models.User{}, err
		}
	default:
		query = `SELECT ` + userColumns + ` FROM users WHERE mpesa_lookup_hash = $1 AND mpesa_verified = TRUE`
		var err error
		argument, err = p.piiLookupHash("mpesa", identifier)
		if err != nil {
			return models.User{}, err
		}
	}
	if argument == nil {
		argument = strings.ToUpper(identifier)
	}
	return p.scanUser(p.db.QueryRowContext(ctx, query, argument))
}

func (p *Postgres) UpdateMpesaNumber(ctx context.Context, userID int64, number string) (models.User, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.User{}, err
	}
	defer tx.Rollback()
	var exists bool
	lookupHash, err := p.piiLookupHash("mpesa", number)
	if err != nil {
		return models.User{}, err
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE mpesa_lookup_hash = $1 AND id <> $2)`,
		lookupHash, userID).Scan(&exists); err != nil {
		return models.User{}, err
	}
	if exists {
		return models.User{}, ErrDuplicatePhone
	}
	encryptedNumber, err := p.encryptPII(number)
	if err != nil {
		return models.User{}, err
	}
	user, err := p.scanUser(tx.QueryRowContext(ctx,
		`UPDATE users SET mpesa_number = $1, mpesa_lookup_hash = $2, mpesa_verified = FALSE WHERE id = $3 RETURNING `+userColumns,
		encryptedNumber, lookupHash, userID))
	if err != nil {
		return models.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (p *Postgres) UpdateBankAccount(ctx context.Context, userID int64, accountNumber, bankName string) (models.User, error) {
	encryptedAccount, err := p.encryptPII(accountNumber)
	if err != nil {
		return models.User{}, err
	}
	encryptedBankName, err := p.encryptPII(bankName)
	if err != nil {
		return models.User{}, err
	}
	user, err := p.scanUser(p.db.QueryRowContext(ctx, `
UPDATE users
SET bank_account_number = $1, bank_name = $2, bank_verification_status = 'PENDING'
WHERE id = $3
RETURNING `+userColumns, encryptedAccount, encryptedBankName, userID))
	return user, err
}

func (p *Postgres) UpdateProfileName(ctx context.Context, userID int64, fullName *string) (models.User, error) {
	if fullName == nil {
		return p.UserByID(ctx, userID)
	}
	encryptedName, err := p.encryptPII(*fullName)
	if err != nil {
		return models.User{}, err
	}
	return p.scanUser(p.db.QueryRowContext(ctx,
		`UPDATE users SET full_name = $1 WHERE id = $2 RETURNING `+userColumns,
		encryptedName, userID))
}

func (p *Postgres) SetAppPIN(ctx context.Context, userID int64, passwordHash string) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE users
SET app_pin_hash = $1, app_pin_updated_at = CURRENT_TIMESTAMP, app_last_unlock_at = CURRENT_TIMESTAMP,
    app_pin_failed_attempts = 0, app_pin_lockout_until = NULL
WHERE id = $2`, passwordHash, userID)
	if err != nil {
		return err
	}
	return requireUpdatedRow(result)
}

func (p *Postgres) AppPINHash(ctx context.Context, userID int64) (string, error) {
	var hash sql.NullString
	err := p.db.QueryRowContext(ctx,
		`SELECT app_pin_hash FROM users WHERE id = $1`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if !hash.Valid {
		return "", nil
	}
	return hash.String, nil
}

func (p *Postgres) RecordAppPINUnlock(ctx context.Context, userID int64) error {
	result, err := p.db.ExecContext(ctx,
		`UPDATE users SET app_last_unlock_at = CURRENT_TIMESTAMP WHERE id = $1`, userID)
	if err != nil {
		return err
	}
	return requireUpdatedRow(result)
}

func (p *Postgres) AppPINLockoutUntil(ctx context.Context, userID int64) (time.Time, error) {
	var lockoutUntil sql.NullTime
	err := p.db.QueryRowContext(ctx,
		`SELECT app_pin_lockout_until FROM users WHERE id = $1`, userID).Scan(&lockoutUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	if !lockoutUntil.Valid {
		return time.Time{}, nil
	}
	return lockoutUntil.Time, nil
}

func (p *Postgres) RecordAppPINFailure(ctx context.Context, userID int64, now time.Time) (time.Time, error) {
	var lockoutUntil sql.NullTime
	err := p.db.QueryRowContext(ctx, `
UPDATE users
SET app_pin_failed_attempts = app_pin_failed_attempts + 1,
    app_pin_lockout_until = CASE
        WHEN app_pin_failed_attempts + 1 >= 5
            THEN CASE WHEN app_pin_lockout_until > $2
                      THEN app_pin_lockout_until
                      ELSE $2 + INTERVAL '30 minutes' END
        ELSE app_pin_lockout_until
    END
WHERE id = $1
RETURNING app_pin_lockout_until`, userID, now).Scan(&lockoutUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	if !lockoutUntil.Valid {
		return time.Time{}, nil
	}
	return lockoutUntil.Time, nil
}

func (p *Postgres) ResetAppPINFailures(ctx context.Context, userID int64) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE users SET app_pin_failed_attempts = 0, app_pin_lockout_until = NULL
WHERE id = $1`, userID)
	if err != nil {
		return err
	}
	return requireUpdatedRow(result)
}

func requireUpdatedRow(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) SearchUsers(ctx context.Context, email, phone string) ([]models.User, error) {
	var query string
	var value string
	var err error
	switch {
	case email != "":
		query = `SELECT ` + userColumns + ` FROM users WHERE email_lookup_hash = $1 AND email_verified = TRUE`
		value, err = p.piiLookupHash("email", email)
	case phone != "":
		query = `SELECT ` + userColumns + ` FROM users WHERE mpesa_lookup_hash = $1 AND mpesa_verified = TRUE`
		value, err = p.piiLookupHash("mpesa", phone)
	default:
		return []models.User{}, nil
	}
	if err != nil {
		return nil, err
	}
	user, err := p.scanUser(p.db.QueryRowContext(ctx, query, value))
	if errors.Is(err, ErrNotFound) {
		return []models.User{}, nil
	}
	if err != nil {
		return nil, err
	}
	return []models.User{user}, nil
}

const userColumns = `id, COALESCE(full_name, ''), email, password,
    COALESCE(email_verified, FALSE), COALESCE(role, 'USER'), COALESCE(account_number, ''),
    COALESCE(mpesa_number, ''), COALESCE(mpesa_verified, FALSE), COALESCE(bank_account_number, ''), COALESCE(bank_name, ''),
    COALESCE(bank_verification_status, 'NONE'), COALESCE(crypto_address, ''),
    COALESCE(kyc_status, 'NONE'), COALESCE(kyc_provider, ''), COALESCE(kyc_reference, ''),
    kyc_verified_at, COALESCE(otp_enabled, FALSE), COALESCE(failed_login_attempts, 0),
    lockout_until, COALESCE(account_status, 'ACTIVE'), created_at,
    COALESCE(legal_hold_authority, ''), COALESCE(legal_hold_reference, ''),
    COALESCE(legal_hold_reason, ''), legal_hold_until, legal_hold_updated_at`

func (p *Postgres) scanUser(row *sql.Row) (models.User, error) {
	var user models.User
	var kycVerifiedAt, lockoutUntil, legalHoldUntil, legalHoldUpdatedAt sql.NullTime
	err := row.Scan(
		&user.ID, &user.FullName, &user.Email, &user.Password, &user.EmailVerified,
		&user.Role, &user.AccountNumber, &user.MpesaNumber, &user.MpesaVerified,
		&user.BankAccountNumber,
		&user.BankName, &user.BankVerificationStatus, &user.CryptoAddress, &user.KycStatus,
		&user.KycProvider, &user.KycReference, &kycVerifiedAt, &user.OTPEnabled,
		&user.FailedLoginAttempts, &lockoutUntil, &user.AccountStatus, &user.CreatedAt,
		&user.LegalHoldAuthority, &user.LegalHoldReference, &user.LegalHoldReason,
		&legalHoldUntil, &legalHoldUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	if kycVerifiedAt.Valid {
		user.KycVerifiedAt = &kycVerifiedAt.Time
	}
	if lockoutUntil.Valid {
		user.LockoutUntil = &lockoutUntil.Time
	}
	if legalHoldUntil.Valid {
		user.LegalHoldUntil = &legalHoldUntil.Time
	}
	if legalHoldUpdatedAt.Valid {
		user.LegalHoldUpdatedAt = &legalHoldUpdatedAt.Time
	}
	for _, field := range []*string{
		&user.FullName, &user.Email, &user.MpesaNumber, &user.BankAccountNumber,
		&user.BankName, &user.CryptoAddress,
	} {
		*field, err = p.decryptPII(*field)
		if err != nil {
			return models.User{}, err
		}
	}
	return user, err
}

func (p *Postgres) RecordLoginFailure(ctx context.Context, userID int64) error {
	_, err := p.db.ExecContext(ctx, `
UPDATE users
SET failed_login_attempts = failed_login_attempts + 1,
    lockout_until = CASE WHEN failed_login_attempts + 1 >= 5
                         THEN CURRENT_TIMESTAMP + INTERVAL '30 minutes'
                         ELSE lockout_until END
WHERE id = $1`, userID)
	return err
}

func (p *Postgres) ResetLoginFailures(ctx context.Context, userID int64) error {
	_, err := p.db.ExecContext(ctx,
		`UPDATE users SET failed_login_attempts = 0, lockout_until = NULL, last_activity_at = CURRENT_TIMESTAMP WHERE id = $1`, userID)
	return err
}

func (p *Postgres) TouchUserActivity(ctx context.Context, userID int64) error {
	_, err := p.db.ExecContext(ctx, `
UPDATE users
SET last_activity_at = CURRENT_TIMESTAMP
WHERE id = $1 AND account_status = 'ACTIVE'
  AND last_activity_at < CURRENT_TIMESTAMP - INTERVAL '1 hour'`, userID)
	return err
}

func (p *Postgres) MarkInactiveAccounts(ctx context.Context) (int64, error) {
	result, err := p.db.ExecContext(ctx, `
UPDATE users
SET account_status = 'INACTIVE'
WHERE account_status = 'ACTIVE'
  AND last_activity_at < CURRENT_TIMESTAMP - INTERVAL '6 months'`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (p *Postgres) TransactionByID(ctx context.Context, id int64) (models.Transaction, error) {
	transaction, err := scanTransaction(p.db.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, id))
	return transaction, err
}

func (p *Postgres) TransactionByExternalID(ctx context.Context, externalID string) (models.Transaction, error) {
	return scanTransaction(p.db.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1`, externalID))
}

func (p *Postgres) CreatePendingMpesaDeposit(ctx context.Context, userID int64, amount decimal.Decimal, externalID string) (models.Transaction, error) {
	if amount.Sign() <= 0 {
		return models.Transaction{}, errors.New("amount must be greater than zero")
	}
	if strings.TrimSpace(externalID) == "" {
		return models.Transaction{}, errors.New("M-Pesa checkout request ID is required")
	}
	code, err := newTransactionCode("MP2NP")
	if err != nil {
		return models.Transaction{}, err
	}
	var exists bool
	if err := p.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
		return models.Transaction{}, err
	}
	if !exists {
		return models.Transaction{}, ErrNotFound
	}
	return scanTransaction(p.db.QueryRowContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code)
VALUES ($1, 'DEPOSIT', 'MPESA', $2, 'KSH', 'PENDING', $3, $4)
RETURNING `+transactionColumns, userID, amount.String(), externalID, code))
}

func (p *Postgres) SettleMpesaCallback(
	ctx context.Context,
	externalID, resultCode, receiptNumber, phoneNumber string,
	callbackAmount *decimal.Decimal,
	details map[string]any,
) (bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1 FOR UPDATE`, externalID))
	if errors.Is(err, ErrNotFound) {
		return p.settleCheckoutMpesaCallback(ctx, tx, externalID, resultCode, callbackAmount)
	}
	if err != nil {
		return false, err
	}
	if strings.EqualFold(transaction.Status, "COMPLETED") ||
		strings.EqualFold(transaction.Status, "FAILED") ||
		strings.EqualFold(transaction.Status, "PENDING_REVIEW") {
		return false, nil
	}

	metadata := make(map[string]any)
	if transaction.Metadata != "" {
		_ = json.Unmarshal([]byte(transaction.Metadata), &metadata)
	}
	if metadata == nil {
		metadata = make(map[string]any)
	}
	metadata["lastMpesaCallback"] = details
	metadata["mpesaReceiptNumber"] = nullableString(receiptNumber)
	metadata["mpesaPhoneNumber"] = nullableString(phoneNumber)

	status := "FAILED"
	if resultCode == "0" {
		if callbackAmount == nil || callbackAmount.Sign() <= 0 ||
			!callbackAmount.Equal(transaction.Amount) {
			status = "PENDING_REVIEW"
			metadata["reviewRequired"] = true
			metadata["amountMismatch"] = true
			metadata["reviewReason"] = "M-Pesa callback amount does not match the pending deposit"
			metadata["requestedAmount"] = transaction.Amount.String()
			if callbackAmount == nil {
				metadata["callbackAmountMissing"] = true
			} else {
				metadata["callbackAmount"] = callbackAmount.String()
			}
		} else {
			status = "COMPLETED"
		}
		if status == "COMPLETED" {
			var walletID int64
			err = tx.QueryRowContext(ctx,
				`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`,
				transaction.UserID).Scan(&walletID)
			if errors.Is(err, sql.ErrNoRows) {
				return false, ErrNotFound
			}
			if err != nil {
				return false, err
			}
			balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
			if err != nil {
				return false, err
			}
			if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(*callbackAmount)); err != nil {
				return false, err
			}
			if phoneNumber != "" {
				encryptedPhone, err := p.encryptPII(phoneNumber)
				if err != nil {
					return false, err
				}
				phoneHash, err := p.piiLookupHash("mpesa", phoneNumber)
				if err != nil {
					return false, err
				}
				if _, err := tx.ExecContext(ctx, `
UPDATE users
SET mpesa_number = $2, mpesa_lookup_hash = $3
WHERE id = $1 AND (mpesa_number IS NULL OR mpesa_number = '')`,
					transaction.UserID, encryptedPhone, phoneHash); err != nil {
					return false, err
				}
			}
		}
	}

	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, status, string(encodedMetadata)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func newTransactionCode(prefix string) (string, error) {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return prefix + "-" + strings.ToUpper(hex.EncodeToString(random)), nil
}

func (p *Postgres) CreatePendingBankDeposit(ctx context.Context, input BankDepositIntent) (models.Transaction, error) {
	if input.Amount.Sign() <= 0 {
		return models.Transaction{}, errors.New("amount must be greater than zero")
	}
	bankCode := strings.ToUpper(strings.TrimSpace(input.BankCode))
	if bankCode == "" {
		return models.Transaction{}, errors.New("bank code is required for bank deposits")
	}
	accountNumber := sanitizeBankAccountNumber(input.AccountNumber)
	if accountNumber == "" {
		return models.Transaction{}, errors.New("bank account number is required for bank deposits")
	}
	country := strings.ToUpper(strings.TrimSpace(input.Country))
	if country == "" {
		country = "KE"
	}
	currency := normalizeBankCurrency(input.Currency)
	reference := strings.ToUpper(strings.TrimSpace(input.RequestedReference))
	if reference == "" {
		reference = fmt.Sprintf("BNK_DEP_%d_%d", input.UserID, time.Now().UnixMilli())
	}

	var exists bool
	if err := p.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, input.UserID).Scan(&exists); err != nil {
		return models.Transaction{}, err
	}
	if !exists {
		return models.Transaction{}, ErrNotFound
	}
	code, err := newTransactionCode("BK2NP")
	if err != nil {
		return models.Transaction{}, err
	}
	metadata, err := json.Marshal(map[string]string{
		"sourceBankCode":      bankCode,
		"sourceBankName":      strings.TrimSpace(input.BankName),
		"sourceAccountNumber": accountNumber,
		"sourceAccountName":   strings.TrimSpace(input.AccountName),
		"country":             country,
		"flow":                "BANK_TO_WALLET",
		"collectionReference": reference,
	})
	if err != nil {
		return models.Transaction{}, err
	}
	return scanTransaction(p.db.QueryRowContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'DEPOSIT', 'BANK', $2, $3, 'PENDING', $4, $5, $6)
RETURNING `+transactionColumns,
		input.UserID, input.Amount.String(), currency, reference, code, string(metadata)))
}

func sanitizeBankAccountNumber(accountNumber string) string {
	var sanitized strings.Builder
	for _, char := range accountNumber {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			sanitized.WriteRune(char)
		}
	}
	return sanitized.String()
}

func normalizeBankCurrency(currency string) string {
	if strings.TrimSpace(currency) == "" {
		return "KSH"
	}
	normalized := strings.ToUpper(strings.TrimSpace(currency))
	if normalized == "KES" {
		return "KSH"
	}
	return normalized
}

func checkOutgoingAccountStatus(status string) error {
	if !strings.EqualFold(status, "ACTIVE") {
		return ErrInactiveAccount
	}
	return nil
}

func (p *Postgres) ReserveMpesaWithdrawal(ctx context.Context, userID int64, amount decimal.Decimal, phone string) (MpesaWithdrawalReservation, error) {
	if amount.LessThan(decimal.NewFromInt(100)) {
		return MpesaWithdrawalReservation{}, errors.New("minimum M-Pesa withdrawal is 100 KSH")
	}
	if amount.Sign() <= 0 {
		return MpesaWithdrawalReservation{}, errors.New("amount must be greater than zero")
	}
	fee, baseFee, exciseDuty, vat := mpesaWithdrawalFeeBreakdown(amount, p.feeRates)
	totalDebit := amount.Add(fee)
	code, err := newTransactionCode("NP2MP")
	if err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	externalID := fmt.Sprintf("WDR_%d_%d_%s", time.Now().UnixMilli(), userID, strings.TrimPrefix(code, "NP2MP-"))

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	defer tx.Rollback()

	var accountStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT account_status FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MpesaWithdrawalReservation{}, ErrNotFound
		}
		return MpesaWithdrawalReservation{}, err
	}
	if err := checkOutgoingAccountStatus(accountStatus); err != nil {
		return MpesaWithdrawalReservation{}, err
	}

	var walletID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MpesaWithdrawalReservation{}, ErrNotFound
		}
		return MpesaWithdrawalReservation{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, "KSH")
	if err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	if balance.LessThan(totalDebit) {
		return MpesaWithdrawalReservation{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, "KSH", balance.Sub(totalDebit)); err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	metadata, err := json.Marshal(map[string]any{
		"destination":     phone,
		"fee":             json.Number(fee.String()),
		"baseFee":         json.Number(baseFee.String()),
		"exciseDuty":      json.Number(exciseDuty.String()),
		"vat":             json.Number(vat.String()),
		"feePolicy":       "nylepay_to_mpesa_band",
		"feeTaxable":      true,
		"requestedAmount": json.Number(amount.String()),
		"totalDeduction":  json.Number(totalDebit.String()),
	})
	if err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'WITHDRAW', 'MPESA', $2, 'KSH', 'PROCESSING', $3, $4, $5)
RETURNING `+transactionColumns,
		userID, amount.String(), externalID, code, string(metadata)))
	if err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	if err := tx.Commit(); err != nil {
		return MpesaWithdrawalReservation{}, err
	}
	return MpesaWithdrawalReservation{Transaction: transaction, Fee: fee}, nil
}

func mpesaWithdrawalFeeBreakdown(amount decimal.Decimal, rates FeeRates) (decimal.Decimal, decimal.Decimal, decimal.Decimal, decimal.Decimal) {
	rounded := amount.Round(2)
	bands := []struct {
		upper decimal.Decimal
		fee   decimal.Decimal
	}{
		{decimal.NewFromInt(100), decimal.Zero},
		{decimal.NewFromInt(500), decimal.NewFromInt(5)},
		{decimal.NewFromInt(1000), decimal.NewFromInt(8)},
		{decimal.NewFromInt(2500), decimal.NewFromInt(12)},
		{decimal.NewFromInt(5000), decimal.NewFromInt(16)},
		{decimal.NewFromInt(10000), decimal.NewFromInt(22)},
		{decimal.NewFromInt(20000), decimal.NewFromInt(28)},
		{decimal.NewFromInt(35000), decimal.NewFromInt(35)},
		{decimal.NewFromInt(50000), decimal.NewFromInt(45)},
		{decimal.NewFromInt(150000), decimal.NewFromInt(55)},
	}
	baseFee := decimal.NewFromInt(70)
	for _, band := range bands {
		if rounded.LessThanOrEqual(band.upper) {
			baseFee = band.fee
			break
		}
	}
	exciseDuty := baseFee.Mul(rates.ExciseRate).Div(decimal.NewFromInt(100)).Round(2)
	vat := baseFee.Mul(rates.VATRate).Div(decimal.NewFromInt(100)).Round(2)
	fee := baseFee.Add(exciseDuty).Add(vat).Round(2)
	return fee, baseFee, exciseDuty, vat
}

func (p *Postgres) UpdateMpesaWithdrawalProviderResponse(ctx context.Context, transactionID int64, response map[string]any) (models.Transaction, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return models.Transaction{}, err
	}
	if !isMpesaWithdrawal(transaction) {
		return models.Transaction{}, errors.New("M-Pesa withdrawal transaction not found")
	}
	if isFinalTransactionStatus(transaction.Status) {
		if err := tx.Commit(); err != nil {
			return models.Transaction{}, err
		}
		return transaction, nil
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	conversationID := metadataString(response["ConversationID"])
	originatorID := metadataString(response["OriginatorConversationID"])
	metadata["conversationId"] = nullableString(conversationID)
	metadata["originatorConversationId"] = nullableString(originatorID)
	metadata["providerResponse"] = response
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, err
	}

	externalID := transaction.ExternalID
	providerReference := conversationID
	if providerReference == "" {
		providerReference = originatorID
	}
	if providerReference != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM transactions WHERE external_id = $1 AND id <> $2)`,
			providerReference, transaction.ID).Scan(&exists); err != nil {
			return models.Transaction{}, err
		}
		if !exists {
			externalID = providerReference
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET external_id = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, externalID, string(encodedMetadata)); err != nil {
		return models.Transaction{}, err
	}
	updated, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, transaction.ID))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return updated, nil
}

func (p *Postgres) FailMpesaWithdrawalInitiation(ctx context.Context, transactionID int64, failureDetails map[string]any) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return err
	}
	if !isMpesaWithdrawal(transaction) {
		return errors.New("M-Pesa withdrawal transaction not found")
	}
	if isFinalTransactionStatus(transaction.Status) {
		return tx.Commit()
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	metadata["providerInitiationFailure"] = failureDetails
	if err := p.refundMpesaWithdrawal(ctx, tx, transaction, metadata); err != nil {
		return err
	}
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'FAILED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, string(encodedMetadata)); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) ProcessMpesaWithdrawalCallback(ctx context.Context, reference string, timeout bool, resultCode string, details map[string]any) (bool, error) {
	candidate, err := p.findMpesaWithdrawalByReference(ctx, reference)
	if err != nil {
		return false, err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, candidate.ID))
	if err != nil {
		return false, err
	}
	if !isMpesaWithdrawal(transaction) || !matchesMpesaWithdrawalReference(transaction, reference) {
		return false, ErrNotFound
	}
	if isFinalTransactionStatus(transaction.Status) {
		return false, nil
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	status := "FAILED"
	if timeout {
		metadata["lastMpesaTimeout"] = details
	} else {
		metadata["lastMpesaDisbursementResult"] = details
	}
	if !timeout && resultCode == "0" {
		status = "COMPLETED"
		if err := p.createMpesaWithdrawalFee(ctx, tx, transaction, metadata); err != nil {
			return false, err
		}
	} else if err := p.refundMpesaWithdrawal(ctx, tx, transaction, metadata); err != nil {
		return false, err
	}
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, status, string(encodedMetadata)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (p *Postgres) findMpesaWithdrawalByReference(ctx context.Context, reference string) (models.Transaction, error) {
	if strings.TrimSpace(reference) == "" {
		return models.Transaction{}, ErrNotFound
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE type = 'WITHDRAW' AND provider = 'MPESA'
  AND status IN ('PROCESSING', 'FAILED', 'COMPLETED')
  AND (external_id = $1 OR metadata LIKE '%' || $1 || '%')
ORDER BY timestamp DESC`, reference)
	if err != nil {
		return models.Transaction{}, err
	}
	defer rows.Close()
	for rows.Next() {
		transaction, err := scanTransaction(rows)
		if err != nil {
			return models.Transaction{}, err
		}
		if matchesMpesaWithdrawalReference(transaction, reference) {
			return transaction, nil
		}
	}
	if err := rows.Err(); err != nil {
		return models.Transaction{}, err
	}
	return models.Transaction{}, ErrNotFound
}

func matchesMpesaWithdrawalReference(transaction models.Transaction, reference string) bool {
	if transaction.ExternalID == reference {
		return true
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	if metadataString(metadata["conversationId"]) == reference ||
		metadataString(metadata["originatorConversationId"]) == reference {
		return true
	}
	if providerResponse, ok := metadata["providerResponse"].(map[string]any); ok {
		return metadataString(providerResponse["ConversationID"]) == reference ||
			metadataString(providerResponse["OriginatorConversationID"]) == reference
	}
	return false
}

func isMpesaWithdrawal(transaction models.Transaction) bool {
	return strings.EqualFold(transaction.Type, "WITHDRAW") && strings.EqualFold(transaction.Provider, "MPESA")
}

func isFinalTransactionStatus(status string) bool {
	return strings.EqualFold(status, "COMPLETED") || strings.EqualFold(status, "FAILED")
}

func readTransactionMetadata(raw string) map[string]any {
	metadata := make(map[string]any)
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&metadata); err != nil || metadata == nil {
		return make(map[string]any)
	}
	return metadata
}

func metadataString(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func metadataDecimal(metadata map[string]any, key string) (decimal.Decimal, bool) {
	value := metadata[key]
	if value == nil {
		return decimal.Zero, false
	}
	amount, err := decimal.NewFromString(metadataString(value))
	return amount, err == nil
}

func (p *Postgres) refundMpesaWithdrawal(ctx context.Context, tx *sql.Tx, transaction models.Transaction, metadata map[string]any) error {
	if refunded, _ := metadata["refunded"].(bool); refunded {
		return nil
	}
	fee, ok := metadataDecimal(metadata, "fee")
	if !ok {
		fee, _, _, _ = mpesaWithdrawalFeeBreakdown(transaction.Amount, p.feeRates)
	}
	refundAmount := transaction.Amount.Add(fee)
	var walletID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, transaction.UserID).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
	if err != nil {
		return err
	}
	if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(refundAmount)); err != nil {
		return err
	}
	metadata["refunded"] = true
	metadata["refundAmount"] = json.Number(refundAmount.String())
	return nil
}

func (p *Postgres) createMpesaWithdrawalFee(ctx context.Context, tx *sql.Tx, transaction models.Transaction, metadata map[string]any) error {
	fee, ok := metadataDecimal(metadata, "fee")
	if !ok || fee.Sign() <= 0 {
		return nil
	}
	externalID := "FEE_" + transaction.ExternalID
	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM transactions WHERE external_id = $1)`, externalID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id)
VALUES ($1, 'FEE', 'MPESA', $2, $3, 'COMPLETED', $4)`,
		transaction.UserID, fee.Neg().String(), transaction.Currency, externalID)
	return err
}

type TransactionStats struct {
	TotalTransactions      int64           `json:"totalTransactions"`
	SuccessfulTransactions int64           `json:"successfulTransactions"`
	FailedTransactions     int64           `json:"failedTransactions"`
	PendingTransactions    int64           `json:"pendingTransactions"`
	TotalDeposits          decimal.Decimal `json:"totalDeposits"`
	TotalWithdrawals       decimal.Decimal `json:"totalWithdrawals"`
	TotalTransfersIn       decimal.Decimal `json:"totalTransfersIn"`
	TotalTransfersOut      decimal.Decimal `json:"totalTransfersOut"`
	TotalFees              decimal.Decimal `json:"totalFees"`
	NetFlow                decimal.Decimal `json:"netFlow"`
	FirstTransaction       *time.Time      `json:"firstTransaction"`
	LastTransaction        *time.Time      `json:"lastTransaction"`
}

func (p *Postgres) UserTransactions(ctx context.Context, userID int64, page, size int) ([]models.Transaction, TransactionStats, error) {
	offset := page * size
	rows, err := p.db.QueryContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions WHERE user_id = $1
ORDER BY timestamp DESC
LIMIT $2 OFFSET $3`, userID, size, offset)
	if err != nil {
		return nil, TransactionStats{}, err
	}
	transactions := make([]models.Transaction, 0)
	for rows.Next() {
		transaction, scanErr := scanTransaction(rows)
		if scanErr != nil {
			rows.Close()
			return nil, TransactionStats{}, scanErr
		}
		transactions = append(transactions, transaction)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, TransactionStats{}, err
	}
	if err := rows.Close(); err != nil {
		return nil, TransactionStats{}, err
	}

	var stats TransactionStats
	var first, last sql.NullTime
	err = p.db.QueryRowContext(ctx, `
SELECT
    COUNT(*),
    COUNT(*) FILTER (WHERE status = 'COMPLETED'),
    COUNT(*) FILTER (WHERE status = 'FAILED'),
    COUNT(*) FILTER (WHERE status = 'PENDING'),
    COALESCE(SUM(amount) FILTER (WHERE status = 'COMPLETED' AND type = 'DEPOSIT'), 0),
    COALESCE(SUM(amount) FILTER (WHERE status = 'COMPLETED' AND type = 'WITHDRAW'), 0),
    COALESCE(SUM(amount) FILTER (WHERE status = 'COMPLETED' AND type = 'TRANSFER_IN'), 0),
    COALESCE(SUM(ABS(amount)) FILTER (WHERE status = 'COMPLETED' AND type = 'TRANSFER_OUT'), 0),
    COALESCE(SUM(ABS(amount)) FILTER (WHERE status = 'COMPLETED' AND type = 'FEE'), 0),
    MIN(timestamp), MAX(timestamp)
FROM transactions WHERE user_id = $1`, userID).Scan(
		&stats.TotalTransactions, &stats.SuccessfulTransactions, &stats.FailedTransactions,
		&stats.PendingTransactions, &stats.TotalDeposits, &stats.TotalWithdrawals,
		&stats.TotalTransfersIn, &stats.TotalTransfersOut, &stats.TotalFees, &first, &last)
	if err != nil {
		return nil, TransactionStats{}, err
	}
	if first.Valid {
		stats.FirstTransaction = &first.Time
	}
	if last.Valid {
		stats.LastTransaction = &last.Time
	}
	stats.NetFlow = stats.TotalDeposits.Sub(stats.TotalWithdrawals).Sub(stats.TotalTransfersOut).Sub(stats.TotalFees)
	return transactions, stats, nil
}

const transactionColumns = `id, user_id, COALESCE(type, ''), COALESCE(provider, ''),
    amount, COALESCE(currency, ''), COALESCE(status, ''), timestamp, updated_at,
    COALESCE(external_id, ''), COALESCE(metadata, ''), COALESCE(transaction_code, ''),
    COALESCE(source_rail, ''), COALESCE(destination_rail, ''), COALESCE(route_group, '')`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTransaction(row rowScanner) (models.Transaction, error) {
	var transaction models.Transaction
	var updatedAt sql.NullTime
	err := row.Scan(
		&transaction.ID, &transaction.UserID, &transaction.Type, &transaction.Provider,
		&transaction.Amount, &transaction.Currency, &transaction.Status, &transaction.Timestamp,
		&updatedAt, &transaction.ExternalID, &transaction.Metadata, &transaction.TransactionCode,
		&transaction.SourceRail, &transaction.DestinationRail, &transaction.RouteGroup)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Transaction{}, ErrNotFound
	}
	if updatedAt.Valid {
		transaction.UpdatedAt = &updatedAt.Time
	}
	return transaction, err
}

func (p *Postgres) Balances(ctx context.Context, userID int64) (map[string]decimal.Decimal, error) {
	rows, err := p.db.QueryContext(ctx, `
SELECT wb.currency_code, wb.amount
FROM wallet_balances wb JOIN wallets w ON w.id = wb.wallet_id
WHERE w.user_id = $1 ORDER BY wb.currency_code`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	balances := make(map[string]decimal.Decimal)
	for rows.Next() {
		var currency string
		var amount decimal.Decimal
		if err := rows.Scan(&currency, &amount); err != nil {
			return nil, err
		}
		balances[currency] = amount
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(balances) == 0 {
		var exists bool
		if err := p.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM wallets WHERE user_id = $1)`, userID).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrNotFound
		}
	}
	return balances, nil
}

func (p *Postgres) Transfer(ctx context.Context, fromID, toID int64, currency string, amount decimal.Decimal) (decimal.Decimal, decimal.Decimal, error) {
	if fromID == toID {
		return decimal.Zero, decimal.Zero, errors.New("cannot transfer to the same user")
	}
	if amount.Sign() <= 0 {
		return decimal.Zero, decimal.Zero, errors.New("amount must be greater than zero")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	defer tx.Rollback()

	ids := []int64{fromID, toID}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	wallets := make(map[int64]int64, 2)
	for _, userID := range ids {
		var walletID int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID).Scan(&walletID)
		if errors.Is(err, sql.ErrNoRows) {
			return decimal.Zero, decimal.Zero, ErrNotFound
		}
		if err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		wallets[userID] = walletID
	}
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT account_status FROM users WHERE id = $1`, fromID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return decimal.Zero, decimal.Zero, ErrNotFound
		}
		return decimal.Zero, decimal.Zero, err
	}
	if err := checkOutgoingAccountStatus(status); err != nil {
		return decimal.Zero, decimal.Zero, err
	}

	fromBalance, err := balanceForUpdate(ctx, tx, wallets[fromID], currency)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if fromBalance.LessThan(amount) {
		return decimal.Zero, decimal.Zero, ErrInsufficientFunds
	}
	toBalance, err := balanceForUpdate(ctx, tx, wallets[toID], currency)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	fromBalance = fromBalance.Sub(amount)
	toBalance = toBalance.Add(amount)
	if err = setBalance(ctx, tx, wallets[fromID], currency, fromBalance); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if err = setBalance(ctx, tx, wallets[toID], currency, toBalance); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	transferReference := fmt.Sprintf("TRF_%d_%d_%d", time.Now().UnixNano(), fromID, toID)
	senderMetadata := map[string]any{
		"transferReference":   transferReference,
		"recipientUserId":     toID,
		"recipientIdentifier": strconv.FormatInt(toID, 10),
		"reversalStatus":      "NONE",
	}
	encodedSenderMetadata, err := json.Marshal(senderMetadata)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	senderCode, err := newTransactionCode("TRFOUT")
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	var senderTransactionID int64
	if err := tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'TRANSFER_OUT', 'NYLEPAY', $2, $3, 'COMPLETED', $4, $5, $6)
RETURNING id`,
		fromID, amount.Neg().String(), currency, transferReference+"_OUT",
		senderCode, string(encodedSenderMetadata)).Scan(&senderTransactionID); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	recipientCode, err := newTransactionCode("TRFIN")
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	recipientMetadata, err := json.Marshal(map[string]any{
		"transferReference":   transferReference,
		"senderUserId":        fromID,
		"senderTransactionId": senderTransactionID,
	})
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	var recipientTransactionID int64
	if err := tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'TRANSFER_IN', 'NYLEPAY', $2, $3, 'COMPLETED', $4, $5, $6)
RETURNING id`,
		toID, amount.String(), currency, transferReference+"_IN",
		recipientCode, string(recipientMetadata)).Scan(&recipientTransactionID); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	senderMetadata["recipientTransactionId"] = recipientTransactionID
	encodedSenderMetadata, err = json.Marshal(senderMetadata)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, senderTransactionID, string(encodedSenderMetadata)); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if err = tx.Commit(); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	return fromBalance, toBalance, nil
}

func (p *Postgres) Convert(ctx context.Context, userID int64, fromCurrency, toCurrency string, amount, rate decimal.Decimal) (decimal.Decimal, decimal.Decimal, error) {
	if amount.Sign() <= 0 {
		return decimal.Zero, decimal.Zero, errors.New("amount must be greater than zero")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	defer tx.Rollback()
	var walletID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID).Scan(&walletID)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, decimal.Zero, ErrNotFound
	}
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT account_status FROM users WHERE id = $1`, userID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return decimal.Zero, decimal.Zero, ErrNotFound
		}
		return decimal.Zero, decimal.Zero, err
	}
	if err := checkOutgoingAccountStatus(status); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if rate.Sign() <= 0 {
		return decimal.Zero, decimal.Zero, errors.New("exchange rate must be greater than zero")
	}
	grossConverted := amount.Mul(rate)
	fee := grossConverted.Mul(decimal.NewFromFloat(0.01))
	converted := grossConverted.Sub(fee)
	if fromCurrency == toCurrency {
		balance, err := balanceForUpdate(ctx, tx, walletID, fromCurrency)
		if err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		if balance.LessThan(amount) {
			return decimal.Zero, decimal.Zero, ErrInsufficientFunds
		}
		balance = balance.Sub(amount).Add(converted)
		if err = setBalance(ctx, tx, walletID, fromCurrency, balance); err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		if err := recordConversionLedger(ctx, tx, userID, fromCurrency, toCurrency, amount, rate, converted, fee); err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		if err = tx.Commit(); err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		return converted, rate, nil
	}
	fromBalance, err := balanceForUpdate(ctx, tx, walletID, fromCurrency)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if fromBalance.LessThan(amount) {
		return decimal.Zero, decimal.Zero, ErrInsufficientFunds
	}
	toBalance, err := balanceForUpdate(ctx, tx, walletID, toCurrency)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	fromBalance = fromBalance.Sub(amount)
	toBalance = toBalance.Add(converted)
	if err = setBalance(ctx, tx, walletID, fromCurrency, fromBalance); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if err = setBalance(ctx, tx, walletID, toCurrency, toBalance); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if err := recordConversionLedger(ctx, tx, userID, fromCurrency, toCurrency, amount, rate, converted, fee); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if err = tx.Commit(); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	return converted, rate, nil
}

func recordConversionLedger(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	fromCurrency, toCurrency string,
	amount, rate, converted, fee decimal.Decimal,
) error {
	transactionCode, err := newTransactionCode("CNV")
	if err != nil {
		return err
	}
	externalID := fmt.Sprintf("CVT_%d_%d", time.Now().UnixNano(), userID)
	metadata, err := json.Marshal(map[string]string{
		"toCurrency":      toCurrency,
		"exchangeRate":    rate.String(),
		"convertedAmount": converted.String(),
		"fee":             fee.String(),
	})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'CONVERSION', 'EXCHANGE', $2, $3, 'COMPLETED', $4, $5, $6)`,
		userID, amount.String(), fromCurrency, externalID, transactionCode, string(metadata)); err != nil {
		return err
	}
	if fee.Sign() <= 0 {
		return nil
	}
	feeCode, err := newTransactionCode("FEE")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code)
VALUES ($1, 'FEE', 'EXCHANGE', $2, $3, 'COMPLETED', $4, $5)`,
		userID, fee.Neg().String(), toCurrency, "FEE_"+externalID, feeCode)
	return err
}

func balanceForUpdate(ctx context.Context, tx *sql.Tx, walletID int64, currency string) (decimal.Decimal, error) {
	var amount decimal.Decimal
	err := tx.QueryRowContext(ctx, `
SELECT amount FROM wallet_balances WHERE wallet_id = $1 AND currency_code = $2 FOR UPDATE`,
		walletID, currency).Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, nil
	}
	return amount, err
}

func setBalance(ctx context.Context, tx *sql.Tx, walletID int64, currency string, amount decimal.Decimal) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO wallet_balances (wallet_id, currency_code, amount) VALUES ($1, $2, $3)
ON CONFLICT (wallet_id, currency_code) DO UPDATE SET amount = EXCLUDED.amount`,
		walletID, currency, amount.String())
	if err != nil {
		return fmt.Errorf("save %s balance: %w", currency, err)
	}
	return nil
}
