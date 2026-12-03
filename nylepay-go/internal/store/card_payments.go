package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

type CardPaymentIntent struct {
	UserID     int64
	Provider   string
	Amount     decimal.Decimal
	Currency   string
	ExternalID string
}

func (p *Postgres) CreatePendingCardDeposit(ctx context.Context, input CardPaymentIntent) (models.Transaction, error) {
	input.Provider = strings.ToUpper(strings.TrimSpace(input.Provider))
	input.Currency = strings.ToUpper(strings.TrimSpace(input.Currency))
	input.ExternalID = strings.TrimSpace(input.ExternalID)
	if input.UserID <= 0 || input.Amount.Sign() <= 0 || input.Currency == "" || input.ExternalID == "" ||
		(input.Provider != "PAYSTACK" && input.Provider != "STRIPE") {
		return models.Transaction{}, errors.New("valid card deposit details are required")
	}
	code, err := newTransactionCode("CARD")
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
INSERT INTO transactions (user_id, type, provider, amount, currency, status, external_id, transaction_code, source_rail)
VALUES ($1, 'DEPOSIT', $2, $3, $4, 'PENDING', $5, $6, 'CARD')
RETURNING `+transactionColumns,
		input.UserID, input.Provider, input.Amount.String(), input.Currency, input.ExternalID, code))
}

func (p *Postgres) ProcessPaystackPaymentSuccess(
	ctx context.Context,
	reference string,
	amount decimal.Decimal,
	currency string,
) (bool, error) {
	return p.processCardPaymentSuccess(ctx, "PAYSTACK", reference, amount, currency)
}

func (p *Postgres) ProcessStripePaymentSuccess(
	ctx context.Context,
	paymentIntentID string,
	amountCents int64,
	currency string,
) (bool, error) {
	if amountCents <= 0 || strings.TrimSpace(currency) == "" {
		return false, errors.New("valid Stripe payment amount and currency are required")
	}
	amount := decimal.NewFromInt(amountCents).Div(decimal.NewFromInt(100))
	return p.processCardPaymentSuccess(ctx, "STRIPE", paymentIntentID, amount, strings.ToUpper(currency))
}

func (p *Postgres) processCardPaymentSuccess(
	ctx context.Context,
	provider, externalID string,
	amount decimal.Decimal,
	currency string,
) (bool, error) {
	if strings.TrimSpace(externalID) == "" || amount.Sign() <= 0 {
		return false, errors.New("valid card payment reference and amount are required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+` FROM transactions
WHERE external_id = $1 FOR UPDATE`, strings.TrimSpace(externalID)))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !strings.EqualFold(transaction.Provider, provider) ||
		!strings.EqualFold(transaction.Type, "DEPOSIT") {
		return false, tx.Commit()
	}
	if isFinalTransactionStatus(transaction.Status) ||
		strings.EqualFold(transaction.Status, "PENDING_REVIEW") {
		return false, tx.Commit()
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	expectedCurrency := strings.ToUpper(strings.TrimSpace(transaction.Currency))
	if !amount.Equal(transaction.Amount) || currency != expectedCurrency {
		metadata := readTransactionMetadata(transaction.Metadata)
		metadata["reviewRequired"] = true
		metadata["reviewReason"] = "card payment amount or currency does not match the pending intent"
		metadata["expectedAmount"] = transaction.Amount.String()
		metadata["receivedAmount"] = amount.String()
		metadata["expectedCurrency"] = expectedCurrency
		metadata["receivedCurrency"] = currency
		encodedMetadata, err := json.Marshal(metadata)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'PENDING_REVIEW', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, string(encodedMetadata)); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return true, nil
	}
	walletID, err := lockWalletForUser(ctx, tx, transaction.UserID)
	if err != nil {
		return false, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
	if err != nil {
		return false, err
	}
	if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(amount)); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'COMPLETED', updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
