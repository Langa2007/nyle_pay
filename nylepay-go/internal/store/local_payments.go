package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

type LocalMpesaPaymentIntent struct {
	UserID        int64
	PaymentType   string
	Amount        decimal.Decimal
	Destination   string
	AccountNumber string
	Description   string
}

type LocalMpesaPaymentReservation struct {
	Transaction models.Transaction
	Fee         decimal.Decimal
}

func localMpesaFeeBreakdown(paymentType string, amount decimal.Decimal, rates FeeRates) (
	fee, baseFee, exciseDuty, vat decimal.Decimal, policy string, err error,
) {
	amount = amount.Round(2)
	switch strings.ToUpper(strings.TrimSpace(paymentType)) {
	case "TILL":
		policy = "till_payment_free"
	case "PAYBILL":
		policy = "paybill_band"
		bands := []struct {
			upper decimal.Decimal
			fee   decimal.Decimal
		}{
			{decimal.NewFromInt(100), decimal.Zero},
			{decimal.NewFromInt(500), decimal.NewFromInt(3)},
			{decimal.NewFromInt(1000), decimal.NewFromInt(5)},
			{decimal.NewFromInt(2500), decimal.NewFromInt(8)},
			{decimal.NewFromInt(5000), decimal.NewFromInt(12)},
			{decimal.NewFromInt(10000), decimal.NewFromInt(16)},
			{decimal.NewFromInt(20000), decimal.NewFromInt(22)},
			{decimal.NewFromInt(50000), decimal.NewFromInt(30)},
		}
		baseFee = decimal.NewFromInt(40)
		for _, band := range bands {
			if amount.LessThanOrEqual(band.upper) {
				baseFee = band.fee
				break
			}
		}
	case "POCHI", "SEND_MONEY":
		policy = "nylepay_to_mpesa_band"
		fee, baseFee, exciseDuty, vat = mpesaWithdrawalFeeBreakdown(amount, rates)
		return fee, baseFee, exciseDuty, vat, policy, nil
	default:
		return decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero, "", errors.New("unsupported local M-Pesa payment type")
	}
	exciseDuty = baseFee.Mul(rates.ExciseRate).Div(decimal.NewFromInt(100)).Round(2)
	vat = baseFee.Mul(rates.VATRate).Div(decimal.NewFromInt(100)).Round(2)
	fee = baseFee.Add(exciseDuty).Add(vat).Round(2)
	return fee, baseFee, exciseDuty, vat, policy, nil
}

func (p *Postgres) ReserveLocalMpesaPayment(
	ctx context.Context,
	input LocalMpesaPaymentIntent,
) (LocalMpesaPaymentReservation, error) {
	input.PaymentType = strings.ToUpper(strings.TrimSpace(input.PaymentType))
	if input.UserID <= 0 {
		return LocalMpesaPaymentReservation{}, errors.New("user ID is required")
	}
	if input.Amount.LessThan(decimal.NewFromInt(1)) {
		return LocalMpesaPaymentReservation{}, errors.New("minimum payment amount is KES 1")
	}
	if input.Amount.GreaterThan(decimal.NewFromInt(999999)) {
		return LocalMpesaPaymentReservation{}, errors.New("maximum single payment amount is KES 999,999")
	}
	if strings.TrimSpace(input.Destination) == "" {
		return LocalMpesaPaymentReservation{}, errors.New("payment destination is required")
	}
	fee, baseFee, exciseDuty, vat, feePolicy, err := localMpesaFeeBreakdown(input.PaymentType, input.Amount, p.feeRates)
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	totalDebit := input.Amount.Add(fee)
	code, err := newTransactionCode("LPM")
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	externalID := "LOCAL_" + strings.ReplaceAll(code, "-", "_")

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	defer tx.Rollback()

	var accountStatus, kycStatus string
	var createdAt time.Time
	if err := tx.QueryRowContext(ctx, `
SELECT account_status, kyc_status, created_at FROM users WHERE id = $1 FOR UPDATE`,
		input.UserID).Scan(&accountStatus, &kycStatus, &createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LocalMpesaPaymentReservation{}, ErrNotFound
		}
		return LocalMpesaPaymentReservation{}, err
	}
	if err := checkOutgoingAccountStatus(accountStatus); err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	now := time.Now()
	if err := checkLocalMpesaLimits(ctx, tx, input.UserID, kycStatus, createdAt, input.Amount, now); err != nil {
		return LocalMpesaPaymentReservation{}, err
	}

	var walletID int64
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, input.UserID).Scan(&walletID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LocalMpesaPaymentReservation{}, ErrNotFound
		}
		return LocalMpesaPaymentReservation{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, "KSH")
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	if balance.LessThan(totalDebit) {
		return LocalMpesaPaymentReservation{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, "KSH", balance.Sub(totalDebit)); err != nil {
		return LocalMpesaPaymentReservation{}, err
	}

	metadata, err := json.Marshal(map[string]any{
		"paymentType":       input.PaymentType,
		"destination":       strings.TrimSpace(input.Destination),
		"accountReference":  nullableString(strings.TrimSpace(input.AccountNumber)),
		"description":       nullableString(strings.TrimSpace(input.Description)),
		"internalReference": externalID,
		"fee":               json.Number(fee.String()),
		"baseFee":           json.Number(baseFee.String()),
		"exciseDuty":        json.Number(exciseDuty.String()),
		"vat":               json.Number(vat.String()),
		"feePolicy":         feePolicy,
		"feeTaxable":        true,
		"requestedAmount":   json.Number(input.Amount.String()),
		"totalDeduction":    json.Number(totalDebit.String()),
	})
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	destinationRail := input.PaymentType
	if input.PaymentType == "SEND_MONEY" {
		destinationRail = "MPESA"
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions (
    user_id, type, provider, amount, currency, status, external_id, transaction_code,
    metadata, source_rail, destination_rail
)
VALUES ($1, 'LOCAL_PAYMENT', $2, $3, 'KSH', 'PENDING', $4, $5, $6, 'NYLEPAY_WALLET', $7)
RETURNING `+transactionColumns,
		input.UserID, "MPESA_"+input.PaymentType, input.Amount.String(), externalID, code, string(metadata), destinationRail))
	if err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	if err := tx.Commit(); err != nil {
		return LocalMpesaPaymentReservation{}, err
	}
	return LocalMpesaPaymentReservation{Transaction: transaction, Fee: fee}, nil
}

func checkLocalMpesaLimits(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	kycStatus string,
	createdAt time.Time,
	amount decimal.Decimal,
	now time.Time,
) error {
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	nextMonth := monthStart.AddDate(0, 1, 0)
	var monthlyTotal, dailyTotal decimal.Decimal
	if err := tx.QueryRowContext(ctx, `
SELECT
    COALESCE(SUM(ABS(amount)) FILTER (
        WHERE timestamp >= $2 AND timestamp < $3
    ), 0),
    COALESCE(SUM(ABS(amount)) FILTER (
        WHERE timestamp >= $4 AND timestamp <= $5
    ), 0)
FROM transactions
WHERE user_id = $1 AND status = 'COMPLETED'`,
		userID, monthStart, nextMonth, dayStart, now).Scan(&monthlyTotal, &dailyTotal); err != nil {
		return err
	}

	var hourlyCount, rapidCount int64
	if err := tx.QueryRowContext(ctx, `
SELECT
    COUNT(*) FILTER (WHERE timestamp >= $2),
    COUNT(*) FILTER (WHERE timestamp >= $3)
FROM transactions
WHERE user_id = $1`,
		userID, now.Add(-time.Hour), now.Add(-30*time.Second)).Scan(&hourlyCount, &rapidCount); err != nil {
		return err
	}
	if hourlyCount >= 10 {
		return ErrFraudVelocityLimit
	}
	if rapidCount >= 3 {
		return ErrFraudRapidFire
	}

	dailyLimit := decimal.NewFromInt(500000)
	if createdAt.After(now.AddDate(0, 0, -7)) {
		dailyLimit = decimal.NewFromInt(50000)
	}
	if dailyTotal.Add(amount).GreaterThan(dailyLimit) {
		return ErrFraudDailyLimit
	}
	if !strings.EqualFold(kycStatus, "VERIFIED") &&
		monthlyTotal.Add(amount).GreaterThan(decimal.NewFromInt(70000)) {
		return ErrKYCTransactionLimit
	}
	return nil
}

func (p *Postgres) UpdateLocalMpesaPaymentProviderResponse(
	ctx context.Context,
	transactionID int64,
	response map[string]any,
) (models.Transaction, error) {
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
	if !isLocalMpesaPayment(transaction) {
		return models.Transaction{}, errors.New("local M-Pesa payment not found")
	}
	if isFinalTransactionStatus(transaction.Status) {
		if err := tx.Commit(); err != nil {
			return models.Transaction{}, err
		}
		return transaction, nil
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	metadata["providerResponse"] = response
	metadata["mpesaResponse"] = response
	setLocalMpesaProviderReferences(metadata, response)
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, err
	}
	externalID := transaction.ExternalID
	providerReference := firstLocalMpesaReference(response)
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
WHERE id = $1`, transaction.ID, externalID, string(encoded)); err != nil {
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

func (p *Postgres) FailLocalMpesaPaymentInitiation(
	ctx context.Context,
	transactionID int64,
	failureDetails map[string]any,
) error {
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
	if !isLocalMpesaPayment(transaction) {
		return errors.New("local M-Pesa payment not found")
	}
	if isFinalTransactionStatus(transaction.Status) {
		return tx.Commit()
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	metadata["providerInitiationFailure"] = failureDetails
	if err := refundLocalMpesaPayment(ctx, tx, transaction, metadata, true); err != nil {
		return err
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'FAILED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, string(encoded)); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) ProcessLocalMpesaPaymentCallback(
	ctx context.Context,
	references []string,
	timeout bool,
	resultCode string,
	details map[string]any,
) (bool, error) {
	transaction, err := p.findLocalMpesaPayment(ctx, references)
	if err != nil {
		return false, err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	transaction, err = scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transaction.ID))
	if err != nil {
		return false, err
	}
	if !isLocalMpesaPayment(transaction) {
		return false, ErrNotFound
	}
	if isFinalTransactionStatus(transaction.Status) {
		return false, tx.Commit()
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	if timeout {
		metadata["mpesaTimeout"] = details
	} else {
		metadata["mpesaResult"] = details
	}
	success := !timeout && strings.TrimSpace(resultCode) == "0"
	status := "FAILED"
	if success {
		status = "COMPLETED"
	} else if err := refundLocalMpesaPayment(
		ctx, tx, transaction, metadata, strings.EqualFold(transaction.Provider, "MPESA_SEND_MONEY"),
	); err != nil {
		return false, err
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, status, string(encoded)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (p *Postgres) findLocalMpesaPayment(ctx context.Context, references []string) (models.Transaction, error) {
	for _, reference := range references {
		reference = strings.TrimSpace(reference)
		if reference == "" {
			continue
		}
		rows, err := p.db.QueryContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE type = 'LOCAL_PAYMENT'
  AND provider IN ('MPESA_TILL', 'MPESA_PAYBILL', 'MPESA_POCHI', 'MPESA_SEND_MONEY')
  AND (external_id = $1 OR metadata LIKE '%' || $1 || '%')
ORDER BY timestamp DESC`, reference)
		if err != nil {
			return models.Transaction{}, err
		}
		for rows.Next() {
			transaction, scanErr := scanTransaction(rows)
			if scanErr != nil {
				rows.Close()
				return models.Transaction{}, scanErr
			}
			if matchesLocalMpesaReference(transaction, reference) {
				if err := rows.Close(); err != nil {
					return models.Transaction{}, err
				}
				return transaction, nil
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return models.Transaction{}, err
		}
		if err := rows.Close(); err != nil {
			return models.Transaction{}, err
		}
	}
	return models.Transaction{}, ErrNotFound
}

func matchesLocalMpesaReference(transaction models.Transaction, reference string) bool {
	if transaction.ExternalID == reference {
		return true
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	for _, key := range []string{"conversationId", "originatorConversationId", "transactionId"} {
		if metadataString(metadata[key]) == reference {
			return true
		}
	}
	providerResponse, _ := metadata["providerResponse"].(map[string]any)
	for _, key := range []string{"ConversationID", "OriginatorConversationID", "TransactionID"} {
		if metadataString(providerResponse[key]) == reference {
			return true
		}
	}
	mpesaResponse, _ := metadata["mpesaResponse"].(map[string]any)
	for _, key := range []string{"ConversationID", "OriginatorConversationID", "TransactionID"} {
		if metadataString(mpesaResponse[key]) == reference {
			return true
		}
	}
	return false
}

func setLocalMpesaProviderReferences(metadata, response map[string]any) {
	metadata["conversationId"] = nullableString(metadataString(response["ConversationID"]))
	metadata["originatorConversationId"] = nullableString(metadataString(response["OriginatorConversationID"]))
	metadata["providerTransactionId"] = nullableString(metadataString(response["TransactionID"]))
}

func firstLocalMpesaReference(response map[string]any) string {
	for _, key := range []string{"ConversationID", "OriginatorConversationID"} {
		if reference := metadataString(response[key]); reference != "" {
			return reference
		}
	}
	return ""
}

func isLocalMpesaPayment(transaction models.Transaction) bool {
	if !strings.EqualFold(transaction.Type, "LOCAL_PAYMENT") {
		return false
	}
	switch strings.ToUpper(transaction.Provider) {
	case "MPESA_TILL", "MPESA_PAYBILL", "MPESA_POCHI", "MPESA_SEND_MONEY":
		return true
	default:
		return false
	}
}

func refundLocalMpesaPayment(
	ctx context.Context,
	tx *sql.Tx,
	transaction models.Transaction,
	metadata map[string]any,
	includeFee bool,
) error {
	if refunded, _ := metadata["refunded"].(bool); refunded {
		return nil
	}
	fee, ok := metadataDecimal(metadata, "fee")
	if !ok {
		return errors.New("local M-Pesa payment is missing its reserved fee")
	}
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
	refundAmount := transaction.Amount
	if includeFee {
		refundAmount = refundAmount.Add(fee)
	}
	if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(refundAmount)); err != nil {
		return err
	}
	metadata["refunded"] = true
	metadata["refundAmount"] = json.Number(refundAmount.String())
	return nil
}
