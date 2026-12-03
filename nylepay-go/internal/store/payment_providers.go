package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

type BankDetail struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"userId"`
	BankName      string    `json:"bankName"`
	BankCode      string    `json:"bankCode"`
	AccountNumber string    `json:"accountNumber"`
	AccountName   string    `json:"accountName"`
	VerifiedAt    time.Time `json:"verifiedAt"`
}

type BankToMpesaIntent struct {
	UserID        int64
	Amount        decimal.Decimal
	Reference     string
	BankCode      string
	AccountNumber string
	MpesaNumber   string
}

type ExchangeKey struct {
	ExchangeName       string
	EncryptedAPIKey    string
	EncryptedAPISecret string
}

func (p *Postgres) SaveVerifiedBankDetail(ctx context.Context, userID int64, bankName, bankCode, accountNumber, accountName string) (BankDetail, error) {
	bankName = strings.TrimSpace(bankName)
	bankCode = strings.TrimSpace(bankCode)
	accountNumber = strings.TrimSpace(accountNumber)
	accountName = strings.TrimSpace(accountName)
	if userID <= 0 || bankCode == "" || accountNumber == "" || accountName == "" {
		return BankDetail{}, errors.New("verified bank details are required")
	}
	accountHash, err := p.piiLookupHash("bank_account", accountNumber)
	if err != nil {
		return BankDetail{}, err
	}
	encryptedBankName, err := p.encryptPII(bankName)
	if err != nil {
		return BankDetail{}, err
	}
	encryptedAccount, err := p.encryptPII(accountNumber)
	if err != nil {
		return BankDetail{}, err
	}
	encryptedAccountName, err := p.encryptPII(accountName)
	if err != nil {
		return BankDetail{}, err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return BankDetail{}, err
	}
	defer tx.Rollback()

	var detail BankDetail
	err = tx.QueryRowContext(ctx, `
INSERT INTO user_bank_details (
    user_id, bank_name, bank_code, account_number, account_lookup_hash, account_name
)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, bank_code, account_lookup_hash)
DO UPDATE SET bank_name = EXCLUDED.bank_name, account_name = EXCLUDED.account_name,
    verification_status = 'VERIFIED', verified_at = CURRENT_TIMESTAMP
RETURNING id, user_id, bank_name, bank_code, account_number, account_name, verified_at`,
		userID, encryptedBankName, bankCode, encryptedAccount, accountHash, encryptedAccountName).Scan(
		&detail.ID, &detail.UserID, &detail.BankName, &detail.BankCode,
		&detail.AccountNumber, &detail.AccountName, &detail.VerifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BankDetail{}, ErrNotFound
	}
	if err != nil {
		return BankDetail{}, err
	}
	detail.BankName, err = p.decryptPII(detail.BankName)
	if err != nil {
		return BankDetail{}, err
	}
	detail.AccountNumber, err = p.decryptPII(detail.AccountNumber)
	if err != nil {
		return BankDetail{}, err
	}
	detail.AccountName, err = p.decryptPII(detail.AccountName)
	if err != nil {
		return BankDetail{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users SET bank_account_number = $1, bank_name = $2, bank_verification_status = 'VERIFIED'
WHERE id = $3`, encryptedAccount, encryptedBankName, userID); err != nil {
		return BankDetail{}, err
	}
	if err := tx.Commit(); err != nil {
		return BankDetail{}, err
	}
	return detail, nil
}

func (p *Postgres) SaveExchangeKey(ctx context.Context, userID int64, exchange, encryptedKey, encryptedSecret string) error {
	exchange = strings.ToUpper(strings.TrimSpace(exchange))
	if userID <= 0 || (exchange != "BINANCE" && exchange != "BYBIT") ||
		strings.TrimSpace(encryptedKey) == "" || strings.TrimSpace(encryptedSecret) == "" {
		return errors.New("valid encrypted exchange credentials are required")
	}
	_, err := p.db.ExecContext(ctx, `
INSERT INTO user_exchange_keys (user_id, exchange_name, encrypted_api_key, encrypted_api_secret)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, exchange_name)
DO UPDATE SET encrypted_api_key = EXCLUDED.encrypted_api_key,
    encrypted_api_secret = EXCLUDED.encrypted_api_secret, linked_at = CURRENT_TIMESTAMP`,
		userID, exchange, encryptedKey, encryptedSecret)
	return err
}

func (p *Postgres) ExchangeKeys(ctx context.Context, userID int64) ([]ExchangeKey, error) {
	rows, err := p.db.QueryContext(ctx, `
SELECT exchange_name, encrypted_api_key, encrypted_api_secret
FROM user_exchange_keys WHERE user_id = $1 ORDER BY exchange_name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]ExchangeKey, 0)
	for rows.Next() {
		var key ExchangeKey
		if err := rows.Scan(&key.ExchangeName, &key.EncryptedAPIKey, &key.EncryptedAPISecret); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (p *Postgres) CreatePendingBankToMpesa(ctx context.Context, input BankToMpesaIntent) (models.Transaction, error) {
	if input.UserID <= 0 || input.Amount.Sign() <= 0 || strings.TrimSpace(input.Reference) == "" {
		return models.Transaction{}, errors.New("user, reference, and positive amount are required")
	}
	code, err := newTransactionCode("B2MP")
	if err != nil {
		return models.Transaction{}, err
	}
	metadata, err := json.Marshal(map[string]any{
		"nextLeg":     "MPESA_PUSH",
		"mpesaNumber": strings.TrimSpace(input.MpesaNumber),
	})
	if err != nil {
		return models.Transaction{}, err
	}
	var exists bool
	if err := p.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, input.UserID).Scan(&exists); err != nil {
		return models.Transaction{}, err
	}
	if !exists {
		return models.Transaction{}, ErrNotFound
	}
	return scanTransaction(p.db.QueryRowContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'DEPOSIT', 'BANK', $2, 'KSH', 'PENDING', $3, $4, $5)
RETURNING `+transactionColumns,
		input.UserID, input.Amount.String(), strings.TrimSpace(input.Reference), code, string(metadata)))
}

func (p *Postgres) RecordBankTransferInitiation(ctx context.Context, reference string, providerResponse map[string]any, definitiveFailure bool) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1 FOR UPDATE`, strings.TrimSpace(reference)))
	if err != nil {
		return err
	}
	if !strings.EqualFold(transaction.Provider, "BANK") || !strings.EqualFold(transaction.Type, "DEPOSIT") {
		return errors.New("bank-to-M-Pesa transaction not found")
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	metadata["bankTransferResponse"] = providerResponse
	metadata["bankTransferRecordedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	if definitiveFailure && strings.EqualFold(transaction.Status, "PENDING") {
		transaction.Status = "FAILED"
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP WHERE id = $1`,
		transaction.ID, transaction.Status, string(encoded)); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) ClaimBankToMpesaDispatch(ctx context.Context, reference string) (models.Transaction, bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, false, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1 FOR UPDATE`, strings.TrimSpace(reference)))
	if err != nil {
		return models.Transaction{}, false, err
	}
	if !strings.EqualFold(transaction.Provider, "BANK") || !strings.EqualFold(transaction.Type, "DEPOSIT") {
		return models.Transaction{}, false, ErrNotFound
	}
	if !strings.EqualFold(transaction.Status, "COMPLETED") {
		return models.Transaction{}, false, nil
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	mpesaNumber := strings.TrimSpace(fmt.Sprint(metadata["mpesaNumber"]))
	if !strings.EqualFold(fmt.Sprint(metadata["nextLeg"]), "MPESA_PUSH") ||
		mpesaNumber == "" || mpesaNumber == "<nil>" {
		return models.Transaction{}, false, nil
	}
	if strings.TrimSpace(fmt.Sprint(metadata["mpesaDispatchStatus"])) != "" {
		return models.Transaction{}, false, nil
	}
	metadata["mpesaDispatchStatus"] = "DISPATCHING"
	metadata["mpesaDispatchStartedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET metadata = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`,
		transaction.ID, string(encoded)); err != nil {
		return models.Transaction{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, false, err
	}
	transaction.Metadata = string(encoded)
	return transaction, true, nil
}

func (p *Postgres) CompleteBankToMpesaDispatch(ctx context.Context, transactionID int64, status string, response map[string]any) error {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != "SUBMITTED" && status != "REJECTED" && status != "UNKNOWN" {
		return errors.New("invalid M-Pesa dispatch status")
	}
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
	if !strings.EqualFold(transaction.Provider, "BANK") ||
		!strings.EqualFold(transaction.Type, "DEPOSIT") {
		return ErrNotFound
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	if !strings.EqualFold(fmt.Sprint(metadata["mpesaDispatchStatus"]), "DISPATCHING") {
		return errors.New("M-Pesa dispatch is not in progress")
	}
	metadata["mpesaDispatchStatus"] = status
	metadata["mpesaDispatchResponse"] = response
	metadata["mpesaDispatchCompletedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET metadata = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`,
		transactionID, string(encoded)); err != nil {
		return err
	}
	return tx.Commit()
}

type VisaWithdrawalIntent struct {
	UserID        int64
	Amount        decimal.Decimal
	Currency      string
	RecipientName string
	Country       string
	CardLast4     string
}

func (p *Postgres) QueueVisaWithdrawal(ctx context.Context, input VisaWithdrawalIntent) (models.Transaction, error) {
	if input.UserID <= 0 || input.Amount.Sign() <= 0 || strings.TrimSpace(input.Currency) == "" ||
		strings.TrimSpace(input.RecipientName) == "" || strings.TrimSpace(input.Country) == "" ||
		len(input.CardLast4) != 4 {
		return models.Transaction{}, errors.New("valid Visa withdrawal details are required")
	}
	if input.Amount.LessThan(decimal.NewFromInt(10)) {
		return models.Transaction{}, errors.New("minimum withdrawal amount is 10")
	}
	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	if currency == "KES" {
		currency = "KSH"
	}
	baseFee, exciseDuty, vat, fee := visaWithdrawalFeeBreakdown(input.Amount, currency, p.feeRates)
	totalDebit := input.Amount.Add(fee)
	code, err := newTransactionCode("VISA")
	if err != nil {
		return models.Transaction{}, err
	}
	externalID := fmt.Sprintf("VISA_%d_%s", time.Now().UnixMilli(), strings.TrimPrefix(code, "VISA-"))
	metadata, err := json.Marshal(map[string]any{
		"destination":    "VISA|****" + input.CardLast4 + "|" + strings.TrimSpace(input.Country) + "|" + strings.TrimSpace(input.RecipientName),
		"cardLast4":      input.CardLast4,
		"recipientName":  strings.TrimSpace(input.RecipientName),
		"country":        strings.TrimSpace(input.Country),
		"settlement":     "QUEUED_PROVIDER_NOT_ACTIVE",
		"baseFee":        json.Number(baseFee.String()),
		"exciseDuty":     json.Number(exciseDuty.String()),
		"vat":            json.Number(vat.String()),
		"fee":            json.Number(fee.String()),
		"feePolicy":      "card_band",
		"feeTaxable":     true,
		"totalDeduction": json.Number(totalDebit.String()),
	})
	if err != nil {
		return models.Transaction{}, err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	var accountStatus string
	if err := tx.QueryRowContext(ctx, `SELECT account_status FROM users WHERE id = $1 FOR UPDATE`, input.UserID).Scan(&accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Transaction{}, ErrNotFound
		}
		return models.Transaction{}, err
	}
	if err := checkOutgoingAccountStatus(accountStatus); err != nil {
		return models.Transaction{}, err
	}
	var walletID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, input.UserID).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Transaction{}, ErrNotFound
		}
		return models.Transaction{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, currency)
	if err != nil {
		return models.Transaction{}, err
	}
	if balance.LessThan(totalDebit) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, currency, balance.Sub(totalDebit)); err != nil {
		return models.Transaction{}, err
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'WITHDRAW', 'VISA', $2, $3, 'PROCESSING', $4, $5, $6)
RETURNING `+transactionColumns, input.UserID, input.Amount.String(), currency, externalID, code, string(metadata)))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func visaWithdrawalFeeBreakdown(amount decimal.Decimal, currency string, rates FeeRates) (decimal.Decimal, decimal.Decimal, decimal.Decimal, decimal.Decimal) {
	base := amount.Round(2)
	var baseFee decimal.Decimal
	if currency == "KSH" {
		bands := []struct {
			upper decimal.Decimal
			fee   decimal.Decimal
		}{
			{decimal.NewFromInt(500), decimal.NewFromInt(25)},
			{decimal.NewFromInt(5000), decimal.NewFromInt(45)},
			{decimal.NewFromInt(20000), decimal.NewFromInt(80)},
			{decimal.NewFromInt(50000), decimal.NewFromInt(150)},
			{decimal.NewFromInt(150000), decimal.NewFromInt(250)},
			{decimal.Zero, decimal.NewFromInt(400)},
		}
		for _, band := range bands {
			if band.upper.IsZero() || base.LessThanOrEqual(band.upper) {
				baseFee = band.fee
				break
			}
		}
	} else {
		baseFee = base.Mul(decimal.RequireFromString("0.012"))
		if baseFee.LessThan(decimal.RequireFromString("0.50")) {
			baseFee = decimal.RequireFromString("0.50")
		}
		if baseFee.GreaterThan(decimal.NewFromInt(25)) {
			baseFee = decimal.NewFromInt(25)
		}
	}
	baseFee = baseFee.Round(2)
	excise := baseFee.Mul(rates.ExciseRate).Div(decimal.NewFromInt(100)).Round(2)
	vat := baseFee.Mul(rates.VATRate).Div(decimal.NewFromInt(100)).Round(2)
	fee := baseFee.Add(excise).Add(vat).Round(2)
	return baseFee, excise, vat, fee
}
