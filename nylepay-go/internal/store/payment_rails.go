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

func (p *Postgres) RequestTransferReversal(
	ctx context.Context,
	senderID, transactionID int64,
	reason, contactPhone string,
) (map[string]any, error) {
	if senderID <= 0 || transactionID <= 0 || strings.TrimSpace(reason) == "" {
		return nil, errors.New("sender, transaction, and reason are required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return nil, err
	}
	if transaction.UserID != senderID {
		return nil, errors.New("only the sender can request reversal for this transaction")
	}
	if !strings.EqualFold(transaction.Type, "TRANSFER_OUT") ||
		!strings.EqualFold(transaction.Status, "COMPLETED") {
		return nil, errors.New("only completed wallet transfers can be reviewed for reversal")
	}

	metadata := readTransactionMetadata(transaction.Metadata)
	if metadata["recipientUserId"] == nil {
		return nil, errors.New("transfer is missing recipient linkage")
	}
	reversalStatusValue, hasReversalStatus := metadata["reversalStatus"]
	reversalStatus := strings.TrimSpace(fmt.Sprint(reversalStatusValue))
	if hasReversalStatus && !strings.EqualFold(reversalStatus, "NONE") {
		return nil, errors.New("a reversal workflow is already recorded for this transfer")
	}
	metadata["reversalStatus"] = "REQUESTED"
	metadata["reversalReason"] = strings.TrimSpace(reason)
	metadata["senderContactPhone"] = strings.TrimSpace(contactPhone)
	metadata["reversalRequestedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, string(encoded)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{
		"transactionId": transaction.ID,
		"status":        "REQUESTED",
		"message":       "Reversal request received. Support will review the case.",
	}, nil
}

func (p *Postgres) ProcessPaymentRailCallback(
	ctx context.Context,
	externalIDs []string,
	provider string,
	success bool,
	details map[string]any,
) (bool, error) {
	if len(externalIDs) == 0 {
		return false, errors.New("provider transaction reference is required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var transaction models.Transaction
	for _, externalID := range externalIDs {
		externalID = strings.TrimSpace(externalID)
		if externalID == "" {
			continue
		}
		transaction, err = scanTransaction(tx.QueryRowContext(ctx,
			`SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1 FOR UPDATE`, externalID))
		if err == nil {
			break
		}
		if !errors.Is(err, ErrNotFound) {
			return false, err
		}
	}
	if transaction.ID == 0 {
		return false, ErrNotFound
	}
	if provider == "BANK" && !strings.EqualFold(transaction.Provider, "BANK") {
		return false, ErrNotFound
	}
	if provider == "MPESA_B2B" && !strings.Contains(strings.ToUpper(transaction.Provider), "MPESA") {
		return false, ErrNotFound
	}
	if isFinalTransactionStatus(transaction.Status) {
		return false, tx.Commit()
	}

	metadata := readTransactionMetadata(transaction.Metadata)
	metadata["paymentRailCallback"] = details
	metadata["paymentRailCallbackProvider"] = provider
	status := "FAILED"
	if success {
		status = "COMPLETED"
		if strings.EqualFold(transaction.Type, "DEPOSIT") {
			if err := p.adjustWalletBalance(ctx, tx, transaction.UserID, transaction.Currency, transaction.Amount); err != nil {
				return false, err
			}
		}
	} else if strings.EqualFold(transaction.Type, "WITHDRAW") {
		refund := transaction.Amount
		if fee := decimalFromMetadata(metadata["fee"]); fee.IsPositive() {
			refund = refund.Add(fee)
		}
		if err := p.adjustWalletBalance(ctx, tx, transaction.UserID, transaction.Currency, refund); err != nil {
			return false, err
		}
		metadata["refunded"] = true
		metadata["refundAmount"] = refund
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

func (p *Postgres) adjustWalletBalance(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	currency string,
	delta decimal.Decimal,
) error {
	var walletID int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID).Scan(&walletID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, currency)
	if err != nil {
		return err
	}
	return setBalance(ctx, tx, walletID, currency, balance.Add(delta))
}

func decimalFromMetadata(value any) decimal.Decimal {
	switch typed := value.(type) {
	case json.Number:
		parsed, _ := decimal.NewFromString(typed.String())
		return parsed
	case string:
		parsed, _ := decimal.NewFromString(typed)
		return parsed
	default:
		return decimal.Zero
	}
}
