package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

var (
	ErrCheckoutNotActive             = errors.New("checkout session is not active")
	ErrCheckoutExpired               = errors.New("checkout session has expired")
	ErrCheckoutCurrencyMismatch      = errors.New("wallet checkout currency must match the merchant settlement currency")
	ErrInvalidRefundAmount           = errors.New("refund amount exceeds the remaining refundable amount")
	ErrRefundTransactionNotCompleted = errors.New("only completed transactions can be refunded")
	ErrProviderRefundUnavailable     = errors.New("provider refunds are not configured")
	ErrMerchantAlreadyRegistered     = errors.New("user already has a merchant account")
	ErrMerchantPaymentNotRefundable  = errors.New("transaction is not a refundable merchant wallet payment")
	ErrMerchantTransferCurrency      = errors.New("M-Pesa transfers require KES settlement currency")
)

const merchantColumns = `id, user_id, COALESCE(business_name, ''),
    COALESCE(business_email, ''), COALESCE(webhook_url, ''),
    COALESCE(webhook_secret, ''), COALESCE(public_key, ''),
    COALESCE(encrypted_secret_key, ''), COALESCE(status, 'PENDING'),
    COALESCE(kyc_status, 'NONE'), COALESCE(settlement_account_id, 0),
    COALESCE(settlement_currency, 'KES'), COALESCE(fee_percent, 1.5),
    COALESCE(pending_settlement, 0), COALESCE(settlement_phone, ''),
    COALESCE(settlement_bank_account, ''), COALESCE(settlement_bank_name, ''),
    created_at`

const checkoutSessionColumns = `id, merchant_id, customer_id, amount,
    COALESCE(currency, ''), COALESCE(description, ''), COALESCE(provider, ''),
    COALESCE(payment_method, ''), COALESCE(customer_email, ''),
    COALESCE(customer_phone, ''), COALESCE(provider_intent_id, ''),
    COALESCE(reference, ''), COALESCE(status, 'PENDING'),
    COALESCE(redirect_url, ''), COALESCE(callback_url, ''),
    COALESCE(metadata, ''), created_at, expires_at`

func (p *Postgres) scanMerchant(row rowScanner) (models.Merchant, error) {
	var merchant models.Merchant
	err := row.Scan(
		&merchant.ID, &merchant.UserID, &merchant.BusinessName, &merchant.BusinessEmail,
		&merchant.WebhookURL, &merchant.WebhookSecret, &merchant.PublicKey,
		&merchant.EncryptedSecretKey, &merchant.Status, &merchant.KycStatus,
		&merchant.SettlementAccountID, &merchant.SettlementCurrency, &merchant.FeePercent,
		&merchant.PendingSettlement, &merchant.SettlementPhone,
		&merchant.SettlementBankAccount, &merchant.SettlementBankName, &merchant.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Merchant{}, ErrNotFound
	}
	if err != nil {
		return models.Merchant{}, err
	}
	for _, field := range []*string{
		&merchant.BusinessName, &merchant.BusinessEmail, &merchant.SettlementPhone,
		&merchant.SettlementBankAccount, &merchant.SettlementBankName,
	} {
		*field, err = p.decryptPII(*field)
		if err != nil {
			return models.Merchant{}, err
		}
	}
	return merchant, err
}

func (p *Postgres) scanCheckoutSession(row rowScanner) (models.CheckoutSession, error) {
	var session models.CheckoutSession
	err := row.Scan(
		&session.ID, &session.MerchantID, &session.CustomerID, &session.Amount,
		&session.Currency, &session.Description, &session.Provider, &session.PaymentMethod,
		&session.CustomerEmail, &session.CustomerPhone, &session.ProviderIntentID,
		&session.Reference, &session.Status, &session.RedirectURL, &session.CallbackURL,
		&session.Metadata, &session.CreatedAt, &session.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.CheckoutSession{}, ErrNotFound
	}
	if err != nil {
		return models.CheckoutSession{}, err
	}
	session.CustomerEmail, err = p.decryptPII(session.CustomerEmail)
	if err != nil {
		return models.CheckoutSession{}, err
	}
	session.CustomerPhone, err = p.decryptPII(session.CustomerPhone)
	return session, err
}

func (p *Postgres) RegisterMerchant(ctx context.Context, merchant models.Merchant) (models.Merchant, error) {
	encryptedName, err := p.encryptPII(merchant.BusinessName)
	if err != nil {
		return models.Merchant{}, err
	}
	encryptedEmail, err := p.encryptPII(merchant.BusinessEmail)
	if err != nil {
		return models.Merchant{}, err
	}
	result, err := p.scanMerchant(p.db.QueryRowContext(ctx, `
INSERT INTO merchants (
    user_id, business_name, business_email, webhook_url, webhook_secret,
    public_key, encrypted_secret_key, status, kyc_status
) VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7, 'PENDING', 'NONE')
RETURNING `+merchantColumns,
		merchant.UserID, encryptedName, encryptedEmail, merchant.WebhookURL,
		merchant.WebhookSecret, merchant.PublicKey, merchant.EncryptedSecretKey))
	if err != nil {
		if isUniqueViolation(err) {
			return models.Merchant{}, ErrMerchantAlreadyRegistered
		}
		return models.Merchant{}, err
	}
	return result, nil
}

func (p *Postgres) MerchantByUserID(ctx context.Context, userID int64) (models.Merchant, error) {
	return p.scanMerchant(p.db.QueryRowContext(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE user_id = $1`, userID))
}

func (p *Postgres) MerchantByID(ctx context.Context, merchantID int64) (models.Merchant, error) {
	return p.scanMerchant(p.db.QueryRowContext(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE id = $1`, merchantID))
}

func (p *Postgres) MerchantAPIKeyCandidates(ctx context.Context) ([]models.Merchant, error) {
	rows, err := p.db.QueryContext(ctx, `
SELECT id, COALESCE(encrypted_secret_key, ''), COALESCE(status, 'PENDING'),
       COALESCE(settlement_currency, 'KES'), COALESCE(pending_settlement, 0)
FROM merchants
WHERE UPPER(status) IN ('ACTIVE', 'SANDBOX')
  AND encrypted_secret_key IS NOT NULL
  AND encrypted_secret_key <> ''
ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	merchants := make([]models.Merchant, 0)
	for rows.Next() {
		var merchant models.Merchant
		if err := rows.Scan(
			&merchant.ID, &merchant.EncryptedSecretKey, &merchant.Status,
			&merchant.SettlementCurrency, &merchant.PendingSettlement,
		); err != nil {
			return nil, err
		}
		merchants = append(merchants, merchant)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return merchants, nil
}

func (p *Postgres) ReserveMerchantAPITransfer(
	ctx context.Context,
	merchantID int64,
	amount decimal.Decimal,
	reference, destination string,
) (models.Transaction, error) {
	if amount.Sign() <= 0 {
		return models.Transaction{}, errors.New("amount must be greater than zero")
	}
	if strings.TrimSpace(reference) == "" || strings.TrimSpace(destination) == "" {
		return models.Transaction{}, errors.New("transfer reference and destination are required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()

	merchant, err := p.scanMerchant(tx.QueryRowContext(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE id = $1 FOR UPDATE`, merchantID))
	if err != nil {
		return models.Transaction{}, err
	}
	if !strings.EqualFold(merchant.Status, "ACTIVE") {
		return models.Transaction{}, ErrInactiveAccount
	}
	if !strings.EqualFold(merchant.SettlementCurrency, "KES") {
		return models.Transaction{}, ErrMerchantTransferCurrency
	}
	if merchant.PendingSettlement.LessThan(amount) {
		return models.Transaction{}, ErrInsufficientFunds
	}

	metadata, err := json.Marshal(map[string]any{
		"merchantId":  merchant.ID,
		"destination": destination,
		"reference":   reference,
	})
	if err != nil {
		return models.Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE merchants SET pending_settlement = $2
WHERE id = $1`, merchant.ID, merchant.PendingSettlement.Sub(amount).String()); err != nil {
		return models.Transaction{}, err
	}

	var transaction models.Transaction
	err = tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, metadata)
VALUES ($1, 'MERCHANT_API_TRANSFER', 'MPESA', $2, $3, 'PROCESSING', $4, $5)
RETURNING id, user_id, type, provider, amount, currency, status, timestamp,
          COALESCE(external_id, ''), COALESCE(metadata, '')`,
		merchant.UserID, amount.Neg().String(), merchant.SettlementCurrency,
		reference, string(metadata),
	).Scan(
		&transaction.ID, &transaction.UserID, &transaction.Type, &transaction.Provider,
		&transaction.Amount, &transaction.Currency, &transaction.Status, &transaction.Timestamp,
		&transaction.ExternalID, &transaction.Metadata,
	)
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) CompleteMerchantAPITransfer(
	ctx context.Context,
	transactionID int64,
	providerResponse map[string]any,
	failed bool,
) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var transactionType, status, metadata string
	var amount decimal.Decimal
	if err := tx.QueryRowContext(ctx, `
SELECT type, status, amount, COALESCE(metadata, '')
FROM transactions WHERE id = $1 FOR UPDATE`, transactionID).Scan(
		&transactionType, &status, &amount, &metadata,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if transactionType != "MERCHANT_API_TRANSFER" {
		return errors.New("transaction is not a merchant API transfer")
	}
	if !strings.EqualFold(status, "PROCESSING") {
		return nil
	}

	var details map[string]any
	if err := json.Unmarshal([]byte(metadata), &details); err != nil {
		return err
	}
	if details == nil {
		return errors.New("merchant transfer metadata is empty")
	}
	details["providerResponse"] = providerResponse
	nextStatus := "PROCESSING"
	if failed {
		var reference struct {
			MerchantID int64 `json:"merchantId"`
		}
		if err := json.Unmarshal([]byte(metadata), &reference); err != nil {
			return err
		}
		if reference.MerchantID <= 0 {
			return errors.New("merchant transfer metadata has no valid merchant ID")
		}
		result, err := tx.ExecContext(ctx, `
UPDATE merchants SET pending_settlement = pending_settlement + $2
WHERE id = $1`, reference.MerchantID, amount.Abs().String())
		if err != nil {
			return err
		}
		updated, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if updated == 0 {
			return ErrNotFound
		}
		nextStatus = "FAILED"
	}
	encodedMetadata, err := json.Marshal(details)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, nextStatus, string(encodedMetadata)); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) UpdateMerchantSettlementAccount(
	ctx context.Context,
	userID int64,
	accountType, phone, bankName, accountNumber, currency string,
) error {
	var result sql.Result
	var err error
	if strings.EqualFold(accountType, "MPESA") {
		encryptedPhone, encryptErr := p.encryptPII(phone)
		if encryptErr != nil {
			return encryptErr
		}
		result, err = p.db.ExecContext(ctx, `
UPDATE merchants SET settlement_phone = $1, settlement_currency = 'KES'
WHERE user_id = $2`, encryptedPhone, userID)
	} else {
		encryptedBankName, encryptErr := p.encryptPII(bankName)
		if encryptErr != nil {
			return encryptErr
		}
		encryptedAccount, encryptErr := p.encryptPII(accountNumber)
		if encryptErr != nil {
			return encryptErr
		}
		result, err = p.db.ExecContext(ctx, `
UPDATE merchants SET settlement_bank_name = $1, settlement_bank_account = $2,
    settlement_currency = $3
WHERE user_id = $4`, encryptedBankName, encryptedAccount, currency, userID)
	}
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) CreateMerchantCheckoutSession(
	ctx context.Context,
	session models.CheckoutSession,
) (models.CheckoutSession, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.CheckoutSession{}, err
	}
	defer tx.Rollback()

	var status string
	if err := tx.QueryRowContext(ctx,
		`SELECT status FROM merchants WHERE id = $1 FOR UPDATE`, session.MerchantID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.CheckoutSession{}, ErrNotFound
		}
		return models.CheckoutSession{}, err
	}
	if !strings.EqualFold(status, "ACTIVE") {
		return models.CheckoutSession{}, ErrInactiveAccount
	}
	created, err := p.scanCheckoutSession(tx.QueryRowContext(ctx, `
INSERT INTO checkout_sessions (
    merchant_id, amount, currency, description, reference, redirect_url,
    callback_url, status, created_at, expires_at
) VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), 'PENDING', $8, $9)
RETURNING `+checkoutSessionColumns,
		session.MerchantID, session.Amount.String(), session.Currency, session.Description,
		session.Reference, session.RedirectURL, session.CallbackURL, session.CreatedAt,
		session.ExpiresAt))
	if err != nil {
		return models.CheckoutSession{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.CheckoutSession{}, err
	}
	return created, nil
}

func (p *Postgres) MerchantCheckoutSessions(
	ctx context.Context,
	merchantID int64,
) ([]models.CheckoutSession, error) {
	rows, err := p.db.QueryContext(ctx, `
SELECT `+checkoutSessionColumns+`
FROM checkout_sessions WHERE merchant_id = $1 ORDER BY created_at DESC`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := make([]models.CheckoutSession, 0)
	for rows.Next() {
		session, err := p.scanCheckoutSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func (p *Postgres) CheckoutSessionByReference(
	ctx context.Context,
	reference string,
) (models.CheckoutSession, string, error) {
	session, err := p.scanCheckoutSession(p.db.QueryRowContext(ctx, `
SELECT `+checkoutSessionColumns+`
FROM checkout_sessions WHERE reference = $1`, reference))
	if err != nil {
		return models.CheckoutSession{}, "", err
	}
	var merchantName string
	if err := p.db.QueryRowContext(ctx,
		`SELECT COALESCE(business_name, '') FROM merchants WHERE id = $1`, session.MerchantID,
	).Scan(&merchantName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.CheckoutSession{}, "", ErrNotFound
		}
		return models.CheckoutSession{}, "", err
	}
	return session, merchantName, nil
}

func (p *Postgres) CheckoutSessionByProviderIntentID(
	ctx context.Context,
	intentID string,
) (models.CheckoutSession, error) {
	return p.scanCheckoutSession(p.db.QueryRowContext(ctx, `
SELECT `+checkoutSessionColumns+`
FROM checkout_sessions WHERE provider_intent_id = $1`, intentID))
}

func (p *Postgres) ExpireCheckoutSession(ctx context.Context, reference string) error {
	_, err := p.db.ExecContext(ctx, `
UPDATE checkout_sessions SET status = 'EXPIRED'
WHERE reference = $1 AND status = 'PENDING'`, reference)
	return err
}

func (p *Postgres) UpdateCheckoutPaymentDetails(
	ctx context.Context,
	reference, method, email, phone string,
) error {
	encryptedEmail, err := p.encryptPII(email)
	if err != nil {
		return err
	}
	encryptedPhone, err := p.encryptPII(phone)
	if err != nil {
		return err
	}
	result, err := p.db.ExecContext(ctx, `
UPDATE checkout_sessions
SET payment_method = $1, customer_email = $2, customer_phone = $3
WHERE reference = $4 AND status = 'PENDING'`, method, encryptedEmail, encryptedPhone, reference)
	if err != nil {
		return err
	}
	return checkoutUpdateResult(result)
}

func (p *Postgres) SetCheckoutProviderIntent(
	ctx context.Context,
	reference, provider, intentID string,
) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE checkout_sessions
SET provider = $1, provider_intent_id = NULLIF($2, '')
WHERE reference = $3 AND status = 'PENDING'`, provider, intentID, reference)
	if err != nil {
		return err
	}
	return checkoutUpdateResult(result)
}

func checkoutUpdateResult(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrCheckoutNotActive
	}
	return nil
}

func (p *Postgres) ActivateMerchant(ctx context.Context, merchantID int64) (models.Merchant, error) {
	merchant, err := p.scanMerchant(p.db.QueryRowContext(ctx, `
UPDATE merchants SET status = 'ACTIVE' WHERE id = $1 RETURNING `+merchantColumns, merchantID))
	return merchant, err
}

func (p *Postgres) CheckoutWalletPayment(
	ctx context.Context,
	reference string,
	customerID int64,
) (models.CheckoutSession, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.CheckoutSession{}, err
	}
	defer tx.Rollback()

	session, err := p.scanCheckoutSession(tx.QueryRowContext(ctx,
		`SELECT `+checkoutSessionColumns+` FROM checkout_sessions WHERE reference = $1 FOR UPDATE`,
		reference))
	if err != nil {
		return models.CheckoutSession{}, err
	}
	if session.Status != "PENDING" {
		return models.CheckoutSession{}, ErrCheckoutNotActive
	}
	if session.ExpiresAt != nil && time.Now().After(*session.ExpiresAt) {
		if _, err := tx.ExecContext(ctx,
			`UPDATE checkout_sessions SET status = 'EXPIRED' WHERE id = $1`, session.ID); err != nil {
			return models.CheckoutSession{}, err
		}
		if err := tx.Commit(); err != nil {
			return models.CheckoutSession{}, err
		}
		return models.CheckoutSession{}, ErrCheckoutExpired
	}

	merchant, err := p.scanMerchant(tx.QueryRowContext(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE id = $1 FOR UPDATE`, session.MerchantID))
	if err != nil {
		return models.CheckoutSession{}, err
	}
	if !strings.EqualFold(merchant.Status, "ACTIVE") {
		return models.CheckoutSession{}, ErrInactiveAccount
	}
	var accountStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT account_status FROM users WHERE id = $1 FOR UPDATE`, customerID).Scan(&accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.CheckoutSession{}, ErrNotFound
		}
		return models.CheckoutSession{}, err
	}
	if err := checkOutgoingAccountStatus(accountStatus); err != nil {
		return models.CheckoutSession{}, err
	}
	if !strings.EqualFold(session.Currency, merchant.SettlementCurrency) {
		return models.CheckoutSession{}, ErrCheckoutCurrencyMismatch
	}
	if merchant.FeePercent.IsNegative() || merchant.FeePercent.GreaterThanOrEqual(decimal.NewFromInt(100)) {
		return models.CheckoutSession{}, errors.New("merchant fee configuration is invalid")
	}

	var walletID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, customerID,
	).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.CheckoutSession{}, ErrNotFound
		}
		return models.CheckoutSession{}, err
	}
	walletCurrency := checkoutWalletCurrency(session.Currency)
	balance, err := balanceForUpdate(ctx, tx, walletID, walletCurrency)
	if err != nil {
		return models.CheckoutSession{}, err
	}
	if balance.LessThan(session.Amount) {
		return models.CheckoutSession{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, walletCurrency, balance.Sub(session.Amount)); err != nil {
		return models.CheckoutSession{}, err
	}

	fee := session.Amount.Mul(merchant.FeePercent).Div(decimal.NewFromInt(100)).Round(2)
	netSettlement := session.Amount.Sub(fee)
	metadata, err := json.Marshal(map[string]any{
		"checkoutReference": session.Reference,
		"merchantId":        merchant.ID,
	})
	if err != nil {
		return models.CheckoutSession{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, metadata)
VALUES ($1, 'CHECKOUT_PAYMENT', 'NYLEPAY_WALLET', $2, $3, 'COMPLETED', $4, $5)`,
		customerID, session.Amount.Neg().String(), walletCurrency,
		"CHECKOUT_"+session.Reference, string(metadata)); err != nil {
		return models.CheckoutSession{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE merchants SET pending_settlement = pending_settlement + $1 WHERE id = $2`,
		netSettlement.String(), merchant.ID); err != nil {
		return models.CheckoutSession{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE checkout_sessions
SET status = 'COMPLETED', provider = 'NYLEPAY_WALLET', customer_id = $1
WHERE id = $2`, customerID, session.ID); err != nil {
		return models.CheckoutSession{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.CheckoutSession{}, err
	}
	session.CustomerID = &customerID
	session.Status = "COMPLETED"
	session.Provider = "NYLEPAY_WALLET"
	return session, nil
}

func checkoutWalletCurrency(currency string) string {
	if strings.EqualFold(currency, "KES") {
		return "KSH"
	}
	return strings.ToUpper(currency)
}

func (p *Postgres) InitiateMerchantRefund(
	ctx context.Context,
	merchantID, transactionID int64,
	requestedAmount *decimal.Decimal,
	reason string,
) (models.Refund, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Refund{}, err
	}
	defer tx.Rollback()

	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return models.Refund{}, err
	}
	if !strings.EqualFold(transaction.Status, "COMPLETED") &&
		!strings.EqualFold(transaction.Status, "PARTIALLY_REFUNDED") {
		return models.Refund{}, ErrRefundTransactionNotCompleted
	}
	if !strings.EqualFold(transaction.Type, "CHECKOUT_PAYMENT") ||
		!strings.EqualFold(transaction.Provider, "NYLEPAY_WALLET") {
		return models.Refund{}, ErrProviderRefundUnavailable
	}

	var metadata struct {
		CheckoutReference string `json:"checkoutReference"`
	}
	if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil || metadata.CheckoutReference == "" {
		return models.Refund{}, ErrMerchantPaymentNotRefundable
	}
	session, err := p.scanCheckoutSession(tx.QueryRowContext(ctx,
		`SELECT `+checkoutSessionColumns+` FROM checkout_sessions WHERE reference = $1 FOR UPDATE`,
		metadata.CheckoutReference))
	if err != nil {
		return models.Refund{}, err
	}
	if session.MerchantID != merchantID || session.CustomerID == nil ||
		*session.CustomerID != transaction.UserID {
		return models.Refund{}, ErrMerchantPaymentNotRefundable
	}

	originalAmount := transaction.Amount.Abs()
	var previouslyRefunded decimal.Decimal
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(amount), 0) FROM refunds WHERE transaction_id = $1 AND status = 'SUCCEEDED'`,
		transactionID).Scan(&previouslyRefunded); err != nil {
		return models.Refund{}, err
	}
	refundAmount := originalAmount.Sub(previouslyRefunded)
	if requestedAmount != nil {
		refundAmount = *requestedAmount
	}
	if refundAmount.Sign() <= 0 || refundAmount.GreaterThan(originalAmount.Sub(previouslyRefunded)) {
		return models.Refund{}, ErrInvalidRefundAmount
	}

	merchant, err := p.scanMerchant(tx.QueryRowContext(ctx,
		`SELECT `+merchantColumns+` FROM merchants WHERE id = $1 FOR UPDATE`, merchantID))
	if err != nil {
		return models.Refund{}, err
	}
	customerID := *session.CustomerID
	walletCurrency := checkoutWalletCurrency(session.Currency)
	pendingDebit := decimal.Zero
	if merchant.PendingSettlement.IsPositive() {
		pendingDebit = decimal.Min(merchant.PendingSettlement, refundAmount)
	}
	merchantWalletDebit := refundAmount.Sub(pendingDebit)

	userIDs := []int64{customerID}
	if merchant.UserID != customerID && merchantWalletDebit.IsPositive() {
		userIDs = append(userIDs, merchant.UserID)
	}
	sort.Slice(userIDs, func(i, j int) bool { return userIDs[i] < userIDs[j] })
	walletIDs := make(map[int64]int64, len(userIDs))
	for _, userID := range userIDs {
		walletID, err := lockWalletForUser(ctx, tx, userID)
		if err != nil {
			return models.Refund{}, err
		}
		walletIDs[userID] = walletID
	}
	customerWalletID := walletIDs[customerID]
	if merchant.UserID == customerID {
		customerBalance, err := balanceForUpdate(ctx, tx, customerWalletID, walletCurrency)
		if err != nil {
			return models.Refund{}, err
		}
		if err := setBalance(ctx, tx, customerWalletID, walletCurrency,
			customerBalance.Sub(merchantWalletDebit).Add(refundAmount)); err != nil {
			return models.Refund{}, err
		}
	} else {
		customerBalance, err := balanceForUpdate(ctx, tx, customerWalletID, walletCurrency)
		if err != nil {
			return models.Refund{}, err
		}
		if merchantWalletDebit.IsPositive() {
			merchantWalletID := walletIDs[merchant.UserID]
			merchantBalance, err := balanceForUpdate(ctx, tx, merchantWalletID, walletCurrency)
			if err != nil {
				return models.Refund{}, err
			}
			if merchantBalance.LessThan(merchantWalletDebit) {
				return models.Refund{}, ErrInsufficientFunds
			}
			if err := setBalance(ctx, tx, merchantWalletID, walletCurrency,
				merchantBalance.Sub(merchantWalletDebit)); err != nil {
				return models.Refund{}, err
			}
		}
		if err := setBalance(ctx, tx, customerWalletID, walletCurrency,
			customerBalance.Add(refundAmount)); err != nil {
			return models.Refund{}, err
		}
	}
	if pendingDebit.IsPositive() {
		if _, err := tx.ExecContext(ctx, `
UPDATE merchants SET pending_settlement = pending_settlement - $1 WHERE id = $2`,
			pendingDebit.String(), merchantID); err != nil {
			return models.Refund{}, err
		}
	}

	transactionStatus := "PARTIALLY_REFUNDED"
	if previouslyRefunded.Add(refundAmount).GreaterThanOrEqual(originalAmount) {
		transactionStatus = "REFUNDED"
	}
	var refund models.Refund
	err = tx.QueryRowContext(ctx, `
INSERT INTO refunds (
    transaction_id, checkout_session_id, merchant_id, customer_id,
    amount, currency, reason, status, provider_refund_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, 'SUCCEEDED', $8)
RETURNING id, transaction_id, checkout_session_id, merchant_id, customer_id,
    amount, currency, reason, status, COALESCE(provider_refund_id, ''), created_at`,
		transactionID, session.ID, merchantID, customerID, refundAmount.String(),
		transaction.Currency, reason, "NYLEPAY_WALLET_"+session.Reference,
	).Scan(&refund.ID, &refund.TransactionID, &refund.CheckoutSessionID, &refund.MerchantID,
		&refund.CustomerID, &refund.Amount, &refund.Currency, &refund.Reason,
		&refund.Status, &refund.ProviderRefundID, &refund.CreatedAt)
	if err != nil {
		return models.Refund{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2`,
		transactionStatus, transactionID); err != nil {
		return models.Refund{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Refund{}, err
	}
	return refund, nil
}

func lockWalletForUser(ctx context.Context, tx *sql.Tx, userID int64) (int64, error) {
	var walletID int64
	if err := tx.QueryRowContext(ctx, `
SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return walletID, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (p *Postgres) settleCheckoutMpesaCallback(
	ctx context.Context,
	tx *sql.Tx,
	externalID, resultCode string,
	callbackAmount *decimal.Decimal,
) (bool, error) {
	session, err := p.scanCheckoutSession(tx.QueryRowContext(ctx, `
SELECT `+checkoutSessionColumns+`
FROM checkout_sessions WHERE provider_intent_id = $1 FOR UPDATE`, externalID))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if session.Status == "COMPLETED" || session.Status == "FAILED" ||
		session.Status == "PENDING_REVIEW" {
		return false, nil
	}
	status := "FAILED"
	if resultCode == "0" {
		expectedProviderAmount := session.Amount.Ceil()
		if !session.Amount.Equal(expectedProviderAmount) ||
			callbackAmount == nil || callbackAmount.Sign() <= 0 ||
			!callbackAmount.Equal(expectedProviderAmount) {
			metadata := readTransactionMetadata(session.Metadata)
			metadata["reviewRequired"] = true
			metadata["reviewReason"] = "M-Pesa callback amount does not match the checkout amount"
			metadata["requestedAmount"] = session.Amount.String()
			metadata["expectedProviderAmount"] = expectedProviderAmount.String()
			if callbackAmount == nil {
				metadata["callbackAmountMissing"] = true
			} else {
				metadata["callbackAmount"] = callbackAmount.String()
			}
			encodedMetadata, err := json.Marshal(metadata)
			if err != nil {
				return false, err
			}
			if _, err := tx.ExecContext(ctx, `
UPDATE checkout_sessions SET status = 'PENDING_REVIEW', metadata = $1 WHERE id = $2`,
				string(encodedMetadata), session.ID); err != nil {
				return false, err
			}
			if err := tx.Commit(); err != nil {
				return false, err
			}
			return true, nil
		}
		status = "COMPLETED"
		merchant, err := p.scanMerchant(tx.QueryRowContext(ctx,
			`SELECT `+merchantColumns+` FROM merchants WHERE id = $1 FOR UPDATE`, session.MerchantID))
		if err != nil {
			return false, err
		}
		if merchant.FeePercent.IsNegative() || merchant.FeePercent.GreaterThanOrEqual(decimal.NewFromInt(100)) {
			return false, errors.New("merchant fee configuration is invalid")
		}
		fee := session.Amount.Mul(merchant.FeePercent).Div(decimal.NewFromInt(100)).Round(2)
		netSettlement := session.Amount.Sub(fee)
		if _, err := tx.ExecContext(ctx, `
UPDATE merchants SET pending_settlement = pending_settlement + $1 WHERE id = $2`,
			netSettlement.String(), merchant.ID); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE checkout_sessions SET status = $1 WHERE id = $2`, status, session.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
