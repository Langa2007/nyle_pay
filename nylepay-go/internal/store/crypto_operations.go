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

type CryptoWalletRecord struct {
	UserID              int64
	Chain               string
	Address             string
	EncryptedPrivateKey string
}

type OnChainDepositInput struct {
	Address              string
	TransactionHash      string
	Asset                string
	Chain                string
	Amount               decimal.Decimal
	Confirmations        int
	MinimumConfirmations int
}

type OnChainWithdrawalInput struct {
	UserID          int64
	Asset           string
	Amount          decimal.Decimal
	Chain           string
	DestinationType string
	Destination     string
}

type CryptoSwapReservation struct {
	UserID        int64
	FromAsset     string
	ToAsset       string
	Amount        decimal.Decimal
	ClientOrderID string
}

func (p *Postgres) CryptoWalletByUserChain(ctx context.Context, userID int64, chain string) (CryptoWalletRecord, error) {
	var wallet CryptoWalletRecord
	err := p.db.QueryRowContext(ctx, `
SELECT user_id, chain, address, encrypted_private_key
FROM crypto_wallets
WHERE user_id = $1 AND chain = $2`, userID, strings.ToUpper(strings.TrimSpace(chain))).Scan(
		&wallet.UserID, &wallet.Chain, &wallet.Address, &wallet.EncryptedPrivateKey)
	if errors.Is(err, sql.ErrNoRows) {
		return CryptoWalletRecord{}, ErrNotFound
	}
	if err != nil {
		return CryptoWalletRecord{}, err
	}
	wallet.Address, err = p.decryptPII(wallet.Address)
	return wallet, err
}

func (p *Postgres) CryptoDepositByHash(ctx context.Context, userID int64, txHash string) (models.Transaction, error) {
	transaction, err := scanTransaction(p.db.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND external_id = $2 AND type = 'DEPOSIT'
  AND LEFT(provider, 8) = 'ONCHAIN_'`, userID, txHash))
	if err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) ProcessOnChainDeposit(
	ctx context.Context,
	input OnChainDepositInput,
) (models.Transaction, bool, error) {
	input.Address = strings.TrimSpace(input.Address)
	input.TransactionHash = strings.TrimSpace(input.TransactionHash)
	input.Asset = strings.ToUpper(strings.TrimSpace(input.Asset))
	input.Chain = strings.ToUpper(strings.TrimSpace(input.Chain))
	if input.Amount.Sign() <= 0 || input.MinimumConfirmations <= 0 || input.Confirmations < 0 ||
		!isOnChainAsset(input.Asset) || !isOnChainChain(input.Chain) ||
		!strings.HasPrefix(strings.ToLower(input.TransactionHash), "0x") || len(input.TransactionHash) != 66 {
		return models.Transaction{}, false, errors.New("invalid on-chain deposit fields")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, false, err
	}
	defer tx.Rollback()

	var userID int64
	addressHash, err := p.piiLookupHash("crypto_address", input.Address)
	if err != nil {
		return models.Transaction{}, false, err
	}
	err = tx.QueryRowContext(ctx, `
SELECT user_id FROM crypto_wallets
WHERE chain = $1 AND address_lookup_hash = $2
ORDER BY id LIMIT 1`, input.Chain, addressHash).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Transaction{}, false, nil
	}
	if err != nil {
		return models.Transaction{}, false, err
	}

	metadata, err := json.Marshal(map[string]any{
		"chain":         input.Chain,
		"toAddress":     input.Address,
		"confirmations": input.Confirmations,
	})
	if err != nil {
		return models.Transaction{}, false, err
	}
	status := "CONFIRMING"
	if input.Confirmations >= input.MinimumConfirmations {
		status = "COMPLETED"
	}
	code, err := newTransactionCode("CRDEP")
	if err != nil {
		return models.Transaction{}, false, err
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'DEPOSIT', $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (external_id) DO NOTHING
RETURNING `+transactionColumns,
		userID, "ONCHAIN_"+input.Chain, input.Amount.String(), input.Asset, status,
		input.TransactionHash, code, string(metadata)))
	if errors.Is(err, ErrNotFound) {
		transaction, err = scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+` FROM transactions WHERE external_id = $1 FOR UPDATE`,
			input.TransactionHash))
		if err != nil {
			return models.Transaction{}, false, err
		}
		if !onChainDepositMatches(transaction, userID, input) {
			return models.Transaction{}, false, errors.New("on-chain transaction hash conflicts with an existing deposit")
		}
		if transaction.Status == "CONFIRMING" && input.Confirmations >= input.MinimumConfirmations {
			transaction, err = p.finalizeOnChainDeposit(ctx, tx, transaction, input.Confirmations)
			if err != nil {
				return models.Transaction{}, false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return models.Transaction{}, false, err
		}
		return transaction, true, nil
	}
	if err != nil {
		return models.Transaction{}, false, err
	}
	if status == "COMPLETED" {
		if err := p.creditOnChainDeposit(ctx, tx, userID, input.Asset, input.Amount); err != nil {
			return models.Transaction{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, false, err
	}
	return transaction, true, nil
}

func (p *Postgres) ConfirmOnChainDeposit(
	ctx context.Context,
	userID int64,
	txHash string,
	confirmations, minimumConfirmations int,
) (models.Transaction, error) {
	if userID <= 0 || strings.TrimSpace(txHash) == "" || confirmations < 0 || minimumConfirmations <= 0 {
		return models.Transaction{}, errors.New("invalid deposit confirmation request")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND external_id = $2 AND type = 'DEPOSIT'
  AND LEFT(provider, 8) = 'ONCHAIN_'
FOR UPDATE`, userID, txHash))
	if err != nil {
		return models.Transaction{}, err
	}
	if transaction.Status == "COMPLETED" {
		return transaction, nil
	}
	if transaction.Status != "CONFIRMING" || confirmations < minimumConfirmations {
		return transaction, errors.New("deposit has not reached the required confirmations")
	}
	transaction, err = p.finalizeOnChainDeposit(ctx, tx, transaction, confirmations)
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) finalizeOnChainDeposit(
	ctx context.Context,
	tx *sql.Tx,
	transaction models.Transaction,
	confirmations int,
) (models.Transaction, error) {
	if transaction.Status != "CONFIRMING" {
		return transaction, nil
	}
	if err := p.creditOnChainDeposit(ctx, tx, transaction.UserID, transaction.Currency, transaction.Amount); err != nil {
		return models.Transaction{}, err
	}
	metadata := map[string]any{}
	if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil {
		return models.Transaction{}, errors.New("stored on-chain deposit metadata is invalid")
	}
	metadata["confirmations"] = confirmations
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'COMPLETED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'CONFIRMING'`, transaction.ID, string(encodedMetadata)); err != nil {
		return models.Transaction{}, err
	}
	return scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, transaction.ID))
}

func (p *Postgres) creditOnChainDeposit(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	asset string,
	amount decimal.Decimal,
) error {
	walletID, err := lockWalletForUser(ctx, tx, userID)
	if err != nil {
		return err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, asset)
	if err != nil {
		return err
	}
	return setBalance(ctx, tx, walletID, asset, balance.Add(amount))
}

func onChainDepositMatches(transaction models.Transaction, userID int64, input OnChainDepositInput) bool {
	if transaction.UserID != userID || transaction.Provider != "ONCHAIN_"+input.Chain ||
		transaction.Currency != input.Asset || !transaction.Amount.Equal(input.Amount) {
		return false
	}
	metadata := map[string]any{}
	if json.Unmarshal([]byte(transaction.Metadata), &metadata) != nil {
		return false
	}
	address, _ := metadata["toAddress"].(string)
	chain, _ := metadata["chain"].(string)
	return strings.EqualFold(address, input.Address) && strings.EqualFold(chain, input.Chain)
}

func (p *Postgres) InitiateOnChainWithdrawal(
	ctx context.Context,
	input OnChainWithdrawalInput,
) (models.Transaction, error) {
	input.Asset = strings.ToUpper(strings.TrimSpace(input.Asset))
	input.Chain = strings.ToUpper(strings.TrimSpace(input.Chain))
	input.DestinationType = strings.ToUpper(strings.TrimSpace(input.DestinationType))
	input.Destination = strings.TrimSpace(input.Destination)
	if input.UserID <= 0 || input.Amount.Sign() <= 0 || !isOnChainAsset(input.Asset) ||
		!isOnChainChain(input.Chain) || input.Destination == "" ||
		(input.DestinationType != "WALLET" && input.DestinationType != "MPESA" && input.DestinationType != "BANK") {
		return models.Transaction{}, errors.New("invalid on-chain withdrawal fields")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	var accountStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT account_status FROM users WHERE id = $1 FOR UPDATE`, input.UserID).Scan(&accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Transaction{}, ErrNotFound
		}
		return models.Transaction{}, err
	}
	if err := checkOutgoingAccountStatus(accountStatus); err != nil {
		return models.Transaction{}, err
	}
	var walletExists bool
	if err := tx.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM crypto_wallets WHERE user_id = $1 AND chain = $2)`,
		input.UserID, input.Chain).Scan(&walletExists); err != nil {
		return models.Transaction{}, err
	}
	if !walletExists {
		return models.Transaction{}, ErrNotFound
	}
	walletID, err := lockWalletForUser(ctx, tx, input.UserID)
	if err != nil {
		return models.Transaction{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, input.Asset)
	if err != nil {
		return models.Transaction{}, err
	}
	if balance.LessThan(input.Amount) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, input.Asset, balance.Sub(input.Amount)); err != nil {
		return models.Transaction{}, err
	}
	metadata, err := json.Marshal(map[string]string{
		"chain": input.Chain, "asset": input.Asset, "destination": input.Destination,
		"destinationType": input.DestinationType, "amount": input.Amount.String(),
	})
	if err != nil {
		return models.Transaction{}, err
	}
	code, err := newTransactionCode("OCW")
	if err != nil {
		return models.Transaction{}, err
	}
	externalID := fmt.Sprintf("OC_PENDING_%d_%d", input.UserID, time.Now().UnixNano())
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'WITHDRAW', $2, $3, $4, 'PENDING_APPROVAL', $5, $6, $7)
RETURNING `+transactionColumns,
		input.UserID, "ONCHAIN_"+input.Chain, input.Amount.String(), input.Asset,
		externalID, code, string(metadata)))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) OnChainWithdrawalByID(ctx context.Context, userID, transactionID int64) (models.Transaction, error) {
	return scanTransaction(p.db.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE id = $1 AND user_id = $2 AND type = 'WITHDRAW' AND LEFT(provider, 8) = 'ONCHAIN_'`,
		transactionID, userID))
}

func (p *Postgres) ClaimOnChainWithdrawal(ctx context.Context, userID, transactionID int64) (models.Transaction, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE id = $1 AND user_id = $2 AND type = 'WITHDRAW' AND LEFT(provider, 8) = 'ONCHAIN_'
FOR UPDATE`, transactionID, userID))
	if err != nil {
		return models.Transaction{}, err
	}
	if transaction.Status != "PENDING_APPROVAL" {
		return models.Transaction{}, errors.New("withdrawal is not awaiting confirmation")
	}
	transaction, err = scanTransaction(tx.QueryRowContext(ctx, `
UPDATE transactions
SET status = 'PROCESSING', external_id = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING `+transactionColumns, transactionID,
		fmt.Sprintf("OC_DISPATCHING_%d_%d", transactionID, time.Now().UnixNano())))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) UpdateOnChainWithdrawal(
	ctx context.Context,
	userID, transactionID int64,
	status, externalID, failureReason string,
) (models.Transaction, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != "PROCESSING" && status != "FAILED" {
		return models.Transaction{}, errors.New("invalid on-chain withdrawal status")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE id = $1 AND user_id = $2 AND type = 'WITHDRAW' AND LEFT(provider, 8) = 'ONCHAIN_'
FOR UPDATE`, transactionID, userID))
	if err != nil {
		return models.Transaction{}, err
	}
	if transaction.Status == "FAILED" {
		if status == "FAILED" {
			return transaction, nil
		}
		return models.Transaction{}, errors.New("withdrawal is already finalized")
	}
	if transaction.Status == "COMPLETED" {
		return models.Transaction{}, errors.New("withdrawal is already finalized")
	}
	if transaction.Status != "PROCESSING" {
		return models.Transaction{}, errors.New("withdrawal dispatch has not been claimed")
	}
	if status == "FAILED" && transaction.Status != "FAILED" {
		walletID, err := lockWalletForUser(ctx, tx, userID)
		if err != nil {
			return models.Transaction{}, err
		}
		balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
		if err != nil {
			return models.Transaction{}, err
		}
		if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(transaction.Amount)); err != nil {
			return models.Transaction{}, err
		}
		metadata := map[string]any{}
		if json.Unmarshal([]byte(transaction.Metadata), &metadata) != nil {
			return models.Transaction{}, errors.New("stored withdrawal metadata is invalid")
		}
		if failureReason != "" {
			metadata["failureReason"] = failureReason
		}
		encodedMetadata, err := json.Marshal(metadata)
		if err != nil {
			return models.Transaction{}, err
		}
		_, err = tx.ExecContext(ctx, `
UPDATE transactions
SET status = 'FAILED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, string(encodedMetadata))
		if err != nil {
			return models.Transaction{}, err
		}
	} else if status == "PROCESSING" {
		_, err = tx.ExecContext(ctx, `
UPDATE transactions
SET external_id = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, externalID)
		if err != nil {
			return models.Transaction{}, err
		}
	}
	transaction, err = scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, transactionID))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) ReserveCryptoSwap(ctx context.Context, input CryptoSwapReservation) (models.Transaction, error) {
	input.FromAsset = strings.ToUpper(strings.TrimSpace(input.FromAsset))
	input.ToAsset = strings.ToUpper(strings.TrimSpace(input.ToAsset))
	input.ClientOrderID = strings.TrimSpace(input.ClientOrderID)
	if input.UserID <= 0 || input.Amount.Sign() <= 0 || input.FromAsset == "" ||
		input.ToAsset == "" || input.FromAsset == input.ToAsset || input.ClientOrderID == "" {
		return models.Transaction{}, errors.New("invalid crypto swap fields")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	if err := ensureActiveUser(ctx, tx, input.UserID); err != nil {
		return models.Transaction{}, err
	}
	walletID, err := lockWalletForUser(ctx, tx, input.UserID)
	if err != nil {
		return models.Transaction{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, input.FromAsset)
	if err != nil {
		return models.Transaction{}, err
	}
	if balance.LessThan(input.Amount) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, input.FromAsset, balance.Sub(input.Amount)); err != nil {
		return models.Transaction{}, err
	}
	metadata, err := json.Marshal(map[string]string{
		"fromAsset": input.FromAsset,
		"toAsset":   input.ToAsset,
	})
	if err != nil {
		return models.Transaction{}, err
	}
	code, err := newTransactionCode("CSW")
	if err != nil {
		return models.Transaction{}, err
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'CONVERSION', 'BINANCE', $2, $3, 'PENDING', $4, $5, $6)
RETURNING `+transactionColumns,
		input.UserID, input.Amount.String(), input.FromAsset, input.ClientOrderID, code, string(metadata)))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) MarkCryptoSwapProcessing(ctx context.Context, userID int64, clientOrderID string) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE transactions SET status = 'PROCESSING', updated_at = CURRENT_TIMESTAMP
WHERE user_id = $1 AND external_id = $2 AND type = 'CONVERSION'
  AND provider = 'BINANCE' AND status = 'PENDING'`, userID, clientOrderID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errors.New("crypto swap is no longer pending")
	}
	return nil
}

func (p *Postgres) CompleteCryptoSwap(
	ctx context.Context,
	userID int64,
	clientOrderID, toAsset string,
	spentAmount, receivedAmount decimal.Decimal,
) (models.Transaction, decimal.Decimal, error) {
	toAsset = strings.ToUpper(strings.TrimSpace(toAsset))
	if userID <= 0 || strings.TrimSpace(clientOrderID) == "" || toAsset == "" ||
		spentAmount.Sign() <= 0 || receivedAmount.Sign() <= 0 {
		return models.Transaction{}, decimal.Zero, errors.New("invalid crypto swap completion")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND external_id = $2 AND type = 'CONVERSION'
  AND provider = 'BINANCE'
FOR UPDATE`, userID, clientOrderID))
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	metadata := map[string]string{}
	if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil {
		return models.Transaction{}, decimal.Zero, errors.New("stored crypto swap metadata is invalid")
	}
	if !strings.EqualFold(metadata["toAsset"], toAsset) {
		return models.Transaction{}, decimal.Zero, errors.New("crypto swap destination asset does not match")
	}
	if transaction.Status == "COMPLETED" {
		converted, err := decimal.NewFromString(metadata["convertedAmount"])
		if err != nil {
			return models.Transaction{}, decimal.Zero, errors.New("stored crypto swap output is invalid")
		}
		return transaction, converted, nil
	}
	if transaction.Status != "PENDING" && transaction.Status != "PROCESSING" {
		return models.Transaction{}, decimal.Zero, errors.New("crypto swap is no longer pending")
	}
	if spentAmount.GreaterThan(transaction.Amount) {
		return models.Transaction{}, decimal.Zero, errors.New("crypto swap spent amount exceeds the reserved input")
	}
	walletID, err := lockWalletForUser(ctx, tx, userID)
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	refundAmount := transaction.Amount.Sub(spentAmount)
	if refundAmount.IsPositive() {
		sourceBalance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
		if err != nil {
			return models.Transaction{}, decimal.Zero, err
		}
		if err := setBalance(ctx, tx, walletID, transaction.Currency, sourceBalance.Add(refundAmount)); err != nil {
			return models.Transaction{}, decimal.Zero, err
		}
	}
	grossAmount := receivedAmount
	fee := grossAmount.Mul(decimal.NewFromFloat(0.01))
	converted := grossAmount.Sub(fee)
	balance, err := balanceForUpdate(ctx, tx, walletID, toAsset)
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	if err := setBalance(ctx, tx, walletID, toAsset, balance.Add(converted)); err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	metadata["spentAmount"] = spentAmount.String()
	metadata["receivedAmount"] = receivedAmount.String()
	metadata["exchangeRate"] = receivedAmount.Div(spentAmount).String()
	metadata["convertedAmount"] = converted.String()
	metadata["fee"] = fee.String()
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'COMPLETED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transaction.ID, string(encodedMetadata)); err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	if fee.IsPositive() {
		feeCode, err := newTransactionCode("FEE")
		if err != nil {
			return models.Transaction{}, decimal.Zero, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code)
VALUES ($1, 'FEE', 'BINANCE', $2, $3, 'COMPLETED', $4, $5)
ON CONFLICT (external_id) DO NOTHING`,
			userID, fee.Neg().String(), toAsset, "FEE_"+clientOrderID, feeCode); err != nil {
			return models.Transaction{}, decimal.Zero, err
		}
	}
	transaction, err = scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, transaction.ID))
	if err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, decimal.Zero, err
	}
	return transaction, converted, nil
}

func (p *Postgres) FailCryptoSwap(ctx context.Context, userID int64, clientOrderID, reason string) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND external_id = $2 AND type = 'CONVERSION'
  AND provider = 'BINANCE'
FOR UPDATE`, userID, clientOrderID))
	if err != nil {
		return err
	}
	if transaction.Status == "FAILED" {
		return nil
	}
	if transaction.Status == "COMPLETED" {
		return errors.New("completed crypto swap cannot be refunded")
	}
	walletID, err := lockWalletForUser(ctx, tx, userID)
	if err != nil {
		return err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
	if err != nil {
		return err
	}
	if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(transaction.Amount)); err != nil {
		return err
	}
	metadata := map[string]any{}
	if json.Unmarshal([]byte(transaction.Metadata), &metadata) != nil {
		return errors.New("stored crypto swap metadata is invalid")
	}
	if reason != "" {
		metadata["failureReason"] = reason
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

func (p *Postgres) ReserveCryptoWithdrawal(
	ctx context.Context,
	userID int64,
	asset string,
	amount decimal.Decimal,
	destination string,
) (models.Transaction, error) {
	asset = strings.ToUpper(strings.TrimSpace(asset))
	destination = strings.TrimSpace(destination)
	if userID <= 0 || asset == "" || amount.Sign() <= 0 || destination == "" {
		return models.Transaction{}, errors.New("invalid crypto withdrawal fields")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	if err := ensureActiveUser(ctx, tx, userID); err != nil {
		return models.Transaction{}, err
	}
	walletID, err := lockWalletForUser(ctx, tx, userID)
	if err != nil {
		return models.Transaction{}, err
	}
	balance, err := balanceForUpdate(ctx, tx, walletID, asset)
	if err != nil {
		return models.Transaction{}, err
	}
	if balance.LessThan(amount) {
		return models.Transaction{}, ErrInsufficientFunds
	}
	if err := setBalance(ctx, tx, walletID, asset, balance.Sub(amount)); err != nil {
		return models.Transaction{}, err
	}
	externalID := fmt.Sprintf("CRYPTO_PENDING_%d_%d", userID, time.Now().UnixNano())
	code, err := newTransactionCode("CRWD")
	if err != nil {
		return models.Transaction{}, err
	}
	metadata, err := json.Marshal(map[string]string{"destination": destination})
	if err != nil {
		return models.Transaction{}, err
	}
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, 'WITHDRAW', 'CRYPTO', $2, $3, 'PROCESSING', $4, $5, $6)
RETURNING `+transactionColumns,
		userID, amount.String(), asset, externalID, code, string(metadata)))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func (p *Postgres) UpdateCryptoWithdrawal(
	ctx context.Context,
	userID, transactionID int64,
	status, externalID, failureReason string,
) (models.Transaction, error) {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status != "PROCESSING" && status != "COMPLETED" && status != "FAILED" {
		return models.Transaction{}, errors.New("invalid crypto withdrawal status")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return models.Transaction{}, err
	}
	defer tx.Rollback()
	transaction, err := scanTransaction(tx.QueryRowContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE id = $1 AND user_id = $2 AND type = 'WITHDRAW' AND provider = 'CRYPTO'
FOR UPDATE`, transactionID, userID))
	if err != nil {
		return models.Transaction{}, err
	}
	if transaction.Status == "COMPLETED" || transaction.Status == "FAILED" {
		return transaction, nil
	}
	if status == "FAILED" {
		walletID, err := lockWalletForUser(ctx, tx, userID)
		if err != nil {
			return models.Transaction{}, err
		}
		balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
		if err != nil {
			return models.Transaction{}, err
		}
		if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(transaction.Amount)); err != nil {
			return models.Transaction{}, err
		}
		metadata := map[string]any{}
		if json.Unmarshal([]byte(transaction.Metadata), &metadata) != nil {
			return models.Transaction{}, errors.New("stored crypto withdrawal metadata is invalid")
		}
		if failureReason != "" {
			metadata["failureReason"] = failureReason
		}
		encodedMetadata, err := json.Marshal(metadata)
		if err != nil {
			return models.Transaction{}, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = 'FAILED', metadata = $2, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, string(encodedMetadata)); err != nil {
			return models.Transaction{}, err
		}
	} else if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, external_id = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, status, externalID); err != nil {
		return models.Transaction{}, err
	}
	transaction, err = scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1`, transactionID))
	if err != nil {
		return models.Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return models.Transaction{}, err
	}
	return transaction, nil
}

func ensureActiveUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	var accountStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT account_status FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return checkOutgoingAccountStatus(accountStatus)
}

func isOnChainChain(chain string) bool {
	switch chain {
	case "ETHEREUM", "POLYGON", "ARBITRUM", "BASE":
		return true
	default:
		return false
	}
}

func isOnChainAsset(asset string) bool {
	switch asset {
	case "ETH", "USDT", "USDC", "DAI":
		return true
	default:
		return false
	}
}
