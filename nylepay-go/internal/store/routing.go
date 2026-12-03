package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

var ErrRouteIdempotencyConflict = errors.New("idempotency key was already used for a different route request")

type WalletRouteInput struct {
	UserID           int64
	RecipientUserID  int64
	SourceRail       string
	DestinationRail  string
	SourceAsset      string
	DestinationAsset string
	Amount           decimal.Decimal
	Rate             decimal.Decimal
	CustomerFee      decimal.Decimal
	Purpose          string
	IdempotencyKey   string
	Quote            map[string]any
}

func (p *Postgres) ExecuteWalletRoute(ctx context.Context, input WalletRouteInput) (models.Transaction, error) {
	if input.UserID <= 0 || input.Amount.LessThan(decimal.RequireFromString("0.01")) {
		return models.Transaction{}, errors.New("valid user and route amount are required")
	}
	if !strings.EqualFold(input.SourceRail, "NYLEPAY_WALLET") {
		return models.Transaction{}, errors.New("wallet-funded routing is required")
	}
	if input.SourceAsset != input.DestinationAsset {
		return p.executeWalletConversion(ctx, input)
	}
	if !strings.EqualFold(input.DestinationRail, "NYLEPAY_WALLET") || input.RecipientUserID <= 0 {
		return models.Transaction{}, errors.New("this wallet-funded route is not automated")
	}
	return p.executeWalletTransfer(ctx, input)
}

func (p *Postgres) RouteTransaction(ctx context.Context, userID int64, routeID string) (models.Transaction, error) {
	routeID = strings.TrimSpace(routeID)
	if userID <= 0 || routeID == "" {
		return models.Transaction{}, ErrNotFound
	}
	var id int64
	if parsed, err := strconv.ParseInt(routeID, 10, 64); err == nil && parsed > 0 {
		id = parsed
	}
	return scanTransaction(p.db.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND (
    ($2 > 0 AND id = $2) OR transaction_code = $3 OR external_id = $3
)
ORDER BY CASE WHEN transaction_code = $3 THEN 0 WHEN external_id = $3 THEN 1 ELSE 2 END
LIMIT 1`, userID, id, routeID))
}

func (p *Postgres) executeWalletConversion(ctx context.Context, input WalletRouteInput) (models.Transaction, error) {
	if !input.Rate.IsPositive() {
		return models.Transaction{}, errors.New("exchange rate must be greater than zero")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()

	var walletID int64
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, input.UserID,
	).Scan(&walletID)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Transaction{}, ErrNotFound
	}
	if err != nil {
		return models.Transaction{}, err
	}
	if err := ensureRouteAccountActive(ctx, tx, input.UserID); err != nil {
		return models.Transaction{}, err
	}
	reference, requestHash, keyHash, err := routeReference(input)
	if err != nil {
		return models.Transaction{}, err
	}
	if existing, lookupErr := routeTransactionByExternalID(ctx, tx, input.UserID, reference); lookupErr == nil {
		return existingRouteTransaction(existing, requestHash)
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return models.Transaction{}, lookupErr
	}

	fromBalance, err := balanceForUpdate(ctx, tx, walletID, input.SourceAsset)
	if err != nil {
		return models.Transaction{}, err
	}
	if fromBalance.LessThan(input.Amount) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	toBalance, err := balanceForUpdate(ctx, tx, walletID, input.DestinationAsset)
	if err != nil {
		return models.Transaction{}, err
	}
	gross := input.Amount.Mul(input.Rate)
	fee := gross.Mul(decimal.RequireFromString("0.01"))
	converted := gross.Sub(fee)
	if converted.IsNegative() {
		return models.Transaction{}, errors.New("conversion fee exceeds converted amount")
	}
	if err := setBalance(ctx, tx, walletID, input.SourceAsset, fromBalance.Sub(input.Amount)); err != nil {
		return models.Transaction{}, err
	}
	if err := setBalance(ctx, tx, walletID, input.DestinationAsset, toBalance.Add(converted)); err != nil {
		return models.Transaction{}, err
	}
	metadata := routeMetadata(input, requestHash, keyHash)
	metadata["toCurrency"] = input.DestinationAsset
	metadata["exchangeRate"] = input.Rate.String()
	metadata["convertedAmount"] = converted.String()
	metadata["fee"] = fee.String()
	transaction, err := insertRouteTransaction(
		ctx, tx, input.UserID, "CONVERSION", "EXCHANGE", input.Amount,
		input.SourceAsset, reference, "RTE", metadata, input.SourceRail,
		input.DestinationRail, input.SourceRail+"_TO_"+input.DestinationRail,
	)
	if err != nil {
		return models.Transaction{}, err
	}
	if fee.IsPositive() {
		feeCode, err := newTransactionCode("FEE")
		if err != nil {
			return models.Transaction{}, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code)
VALUES ($1, 'FEE', 'EXCHANGE', $2, $3, 'COMPLETED', $4, $5)`,
			input.UserID, fee.Neg().String(), input.DestinationAsset, "FEE_"+reference, feeCode); err != nil {
			return models.Transaction{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) executeWalletTransfer(ctx context.Context, input WalletRouteInput) (models.Transaction, error) {
	if input.UserID == input.RecipientUserID {
		return models.Transaction{}, errors.New("cannot route a wallet transfer to the same user")
	}
	if input.CustomerFee.IsNegative() {
		return models.Transaction{}, errors.New("route fee cannot be negative")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()

	ids := []int64{input.UserID, input.RecipientUserID}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	wallets := make(map[int64]int64, len(ids))
	for _, userID := range ids {
		var walletID int64
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, userID,
		).Scan(&walletID)
		if errors.Is(err, sql.ErrNoRows) {
			return models.Transaction{}, ErrNotFound
		}
		if err != nil {
			return models.Transaction{}, err
		}
		wallets[userID] = walletID
	}
	if err := ensureRouteAccountActive(ctx, tx, input.UserID); err != nil {
		return models.Transaction{}, err
	}
	reference, requestHash, keyHash, err := routeReference(input)
	if err != nil {
		return models.Transaction{}, err
	}
	if existing, lookupErr := routeTransactionByExternalID(ctx, tx, input.UserID, reference); lookupErr == nil {
		return existingRouteTransaction(existing, requestHash)
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return models.Transaction{}, lookupErr
	}

	fromBalance, err := balanceForUpdate(ctx, tx, wallets[input.UserID], input.SourceAsset)
	if err != nil {
		return models.Transaction{}, err
	}
	totalDebit := input.Amount.Add(input.CustomerFee)
	if fromBalance.LessThan(totalDebit) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	toBalance, err := balanceForUpdate(ctx, tx, wallets[input.RecipientUserID], input.DestinationAsset)
	if err != nil {
		return models.Transaction{}, err
	}
	if err := setBalance(ctx, tx, wallets[input.UserID], input.SourceAsset, fromBalance.Sub(totalDebit)); err != nil {
		return models.Transaction{}, err
	}
	if err := setBalance(ctx, tx, wallets[input.RecipientUserID], input.DestinationAsset, toBalance.Add(input.Amount)); err != nil {
		return models.Transaction{}, err
	}

	metadata := routeMetadata(input, requestHash, keyHash)
	metadata["recipientUserId"] = input.RecipientUserID
	metadata["fee"] = input.CustomerFee.String()
	metadata["reversalStatus"] = "NONE"
	transaction, err := insertRouteTransaction(
		ctx, tx, input.UserID, "TRANSFER_OUT", "NYLEPAY", input.Amount.Neg(),
		input.SourceAsset, reference, "RTE", metadata, input.SourceRail,
		input.DestinationRail, input.SourceRail+"_TO_"+input.DestinationRail,
	)
	if err != nil {
		return models.Transaction{}, err
	}
	recipientCode, err := newTransactionCode("TRFIN")
	if err != nil {
		return models.Transaction{}, err
	}
	recipientMetadata, err := json.Marshal(map[string]any{
		"transferReference":   reference,
		"senderUserId":        input.UserID,
		"senderTransactionId": transaction.ID,
	})
	if err != nil {
		return models.Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata,
     source_rail, destination_rail, route_group)
VALUES ($1, 'TRANSFER_IN', 'NYLEPAY', $2, $3, 'COMPLETED', $4, $5, $6, $7, $8, $9)`,
		input.RecipientUserID, input.Amount.String(), input.DestinationAsset,
		reference+"_IN", recipientCode, string(recipientMetadata),
		input.SourceRail, input.DestinationRail, input.SourceRail+"_TO_"+input.DestinationRail); err != nil {
		return models.Transaction{}, err
	}
	if input.CustomerFee.IsPositive() {
		feeCode, err := newTransactionCode("FEE")
		if err != nil {
			return models.Transaction{}, err
		}
		feeMetadata, err := json.Marshal(map[string]any{"route": metadata["route"]})
		if err != nil {
			return models.Transaction{}, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'FEE', 'NYLEPAY', $2, $3, 'COMPLETED', $4, $5, $6)`,
			input.UserID, input.CustomerFee.Neg().String(), input.SourceAsset,
			"FEE_"+reference, feeCode, string(feeMetadata)); err != nil {
			return models.Transaction{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func routeReference(input WalletRouteInput) (string, string, string, error) {
	requestShape := struct {
		UserID           int64           `json:"userId"`
		RecipientUserID  int64           `json:"recipientUserId"`
		SourceRail       string          `json:"sourceRail"`
		DestinationRail  string          `json:"destinationRail"`
		SourceAsset      string          `json:"sourceAsset"`
		DestinationAsset string          `json:"destinationAsset"`
		Amount           decimal.Decimal `json:"amount"`
		Purpose          string          `json:"purpose"`
	}{
		input.UserID, input.RecipientUserID, input.SourceRail, input.DestinationRail,
		input.SourceAsset, input.DestinationAsset, input.Amount, input.Purpose,
	}
	encodedRequest, err := json.Marshal(requestShape)
	if err != nil {
		return "", "", "", err
	}
	requestHashBytes := sha256.Sum256(encodedRequest)
	requestHash := hex.EncodeToString(requestHashBytes[:])
	key := strings.TrimSpace(input.IdempotencyKey)
	if key == "" {
		random := make([]byte, 16)
		if _, err := rand.Read(random); err != nil {
			return "", "", "", err
		}
		return fmt.Sprintf("RTE_%d_%s", input.UserID, hex.EncodeToString(random)), requestHash, "", nil
	}
	keyHashBytes := sha256.Sum256([]byte(key))
	keyHash := hex.EncodeToString(keyHashBytes[:])
	return fmt.Sprintf("RTE_%d_%s", input.UserID, keyHash), requestHash, keyHash, nil
}

func routeMetadata(input WalletRouteInput, requestHash, keyHash string) map[string]any {
	metadata := map[string]any{
		"route":       input.SourceRail + "_TO_" + input.DestinationRail,
		"purpose":     input.Purpose,
		"requestHash": requestHash,
		"quote":       input.Quote,
	}
	if keyHash != "" {
		metadata["idempotencyKeyHash"] = keyHash
	}
	return metadata
}

func routeTransactionByExternalID(ctx context.Context, tx *sql.Tx, userID int64, externalID string) (models.Transaction, error) {
	return scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE user_id = $1 AND external_id = $2`,
		userID, externalID))
}

func existingRouteTransaction(transaction models.Transaction, requestHash string) (models.Transaction, error) {
	var metadata map[string]any
	if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil {
		return models.Transaction{}, errors.New("stored route idempotency result is invalid")
	}
	if metadata["requestHash"] != requestHash {
		return models.Transaction{}, ErrRouteIdempotencyConflict
	}
	return transaction, nil
}

func ensureRouteAccountActive(ctx context.Context, tx *sql.Tx, userID int64) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT account_status FROM users WHERE id = $1`, userID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return checkOutgoingAccountStatus(status)
}

func insertRouteTransaction(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	transactionType, provider string,
	amount decimal.Decimal,
	currency, externalID, codePrefix string,
	metadata map[string]any,
	sourceRail, destinationRail, routeGroup string,
) (models.Transaction, error) {
	transactionCode, err := newTransactionCode(codePrefix)
	if err != nil {
		return models.Transaction{}, err
	}
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, err
	}
	return scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata,
     source_rail, destination_rail, route_group)
VALUES ($1, $2, $3, $4, $5, 'COMPLETED', $6, $7, $8, $9, $10, $11)
RETURNING `+transactionColumns,
		userID, transactionType, provider, amount.String(), currency, externalID,
		transactionCode, string(encodedMetadata), sourceRail, destinationRail, routeGroup))
}
