package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/nyle/nylepay/internal/secretstore"
)

const encryptedPIIPrefix = "enc:v1:"

func (p *Postgres) encryptPII(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if len([]byte(p.encryptionKey)) < 32 {
		return "", secretstore.ErrInvalidEncryptionSecret
	}
	encrypted, err := secretstore.EncryptAESGCM(p.encryptionKey, []byte(value))
	if err != nil {
		return "", fmt.Errorf("encrypt personal data: %w", err)
	}
	return encryptedPIIPrefix + encrypted, nil
}

func (p *Postgres) decryptPII(value string) (string, error) {
	if value == "" || !strings.HasPrefix(value, encryptedPIIPrefix) {
		return value, nil
	}
	if len([]byte(p.encryptionKey)) < 32 {
		return "", secretstore.ErrInvalidEncryptionSecret
	}
	plaintext, err := secretstore.DecryptAESGCM(
		p.encryptionKey, strings.TrimPrefix(value, encryptedPIIPrefix),
	)
	if err != nil {
		return "", fmt.Errorf("decrypt personal data: %w", err)
	}
	return string(plaintext), nil
}

func (p *Postgres) piiLookupHash(kind, value string) (string, error) {
	if len([]byte(p.encryptionKey)) < 32 {
		return "", secretstore.ErrInvalidEncryptionSecret
	}
	normalized := strings.TrimSpace(value)
	if kind == "email" || kind == "crypto_address" {
		normalized = strings.ToLower(normalized)
	}
	if normalized == "" {
		return "", errors.New("cannot index empty personal data")
	}
	mac := hmac.New(sha256.New, []byte(p.encryptionKey))
	_, _ = mac.Write([]byte("nylepay-pii-index:v1:" + kind + ":" + normalized))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (p *Postgres) EncryptExistingUserPII(ctx context.Context) error {
	if len([]byte(p.encryptionKey)) < 32 {
		return secretstore.ErrInvalidEncryptionSecret
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
SELECT id, COALESCE(full_name, ''), COALESCE(email, ''),
       COALESCE(mpesa_number, ''), COALESCE(bank_account_number, ''),
       COALESCE(bank_name, ''), COALESCE(crypto_address, ''),
       email_lookup_hash, mpesa_lookup_hash
FROM users
FOR UPDATE`)
	if err != nil {
		return fmt.Errorf("read user personal data for encryption: %w", err)
	}
	type userPII struct {
		id                int64
		fullName          string
		email             string
		mpesaNumber       string
		bankAccountNumber string
		bankName          string
		cryptoAddress     string
		emailLookupHash   sql.NullString
		mpesaLookupHash   sql.NullString
	}
	users := make([]userPII, 0)
	for rows.Next() {
		var user userPII
		if err := rows.Scan(
			&user.id, &user.fullName, &user.email, &user.mpesaNumber,
			&user.bankAccountNumber, &user.bankName, &user.cryptoAddress,
			&user.emailLookupHash, &user.mpesaLookupHash,
		); err != nil {
			rows.Close()
			return fmt.Errorf("read user personal data for encryption: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read user personal data for encryption: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close user personal data query: %w", err)
	}

	for _, user := range users {
		values := []*string{
			&user.fullName, &user.email, &user.mpesaNumber,
			&user.bankAccountNumber, &user.bankName, &user.cryptoAddress,
		}
		needsUpdate := !user.emailLookupHash.Valid
		for _, value := range values {
			wasEncrypted := strings.HasPrefix(*value, encryptedPIIPrefix)
			decrypted, err := p.decryptPII(*value)
			if err != nil {
				return fmt.Errorf("decrypt user %d personal data: %w", user.id, err)
			}
			*value = decrypted
			if decrypted != "" && !wasEncrypted {
				needsUpdate = true
			}
		}
		if user.mpesaNumber != "" && !user.mpesaLookupHash.Valid {
			needsUpdate = true
		}
		if !needsUpdate {
			continue
		}

		emailHash, err := p.piiLookupHash("email", user.email)
		if err != nil {
			return fmt.Errorf("index user %d email: %w", user.id, err)
		}
		var mpesaHash any
		if user.mpesaNumber != "" {
			hash, err := p.piiLookupHash("mpesa", user.mpesaNumber)
			if err != nil {
				return fmt.Errorf("index user %d phone: %w", user.id, err)
			}
			mpesaHash = hash
		}
		for _, value := range values {
			encrypted, err := p.encryptPII(*value)
			if err != nil {
				return fmt.Errorf("encrypt user %d personal data: %w", user.id, err)
			}
			*value = encrypted
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE users
SET full_name = $2, email = $3, email_lookup_hash = $4,
    mpesa_number = NULLIF($5, ''), mpesa_lookup_hash = $6,
    bank_account_number = NULLIF($7, ''), bank_name = NULLIF($8, ''),
    crypto_address = NULLIF($9, '')
WHERE id = $1`,
			user.id, user.fullName, user.email, emailHash, user.mpesaNumber,
			mpesaHash, user.bankAccountNumber, user.bankName, user.cryptoAddress,
		); err != nil {
			return fmt.Errorf("store encrypted user %d personal data: %w", user.id, err)
		}
	}
	bankRows, err := tx.QueryContext(ctx, `
SELECT id, bank_name, account_number, account_name, account_lookup_hash
FROM user_bank_details
FOR UPDATE`)
	if err != nil {
		return fmt.Errorf("read bank details for encryption: %w", err)
	}
	type bankPII struct {
		id            int64
		bankName      string
		accountNumber string
		accountName   string
		accountHash   sql.NullString
	}
	bankDetails := make([]bankPII, 0)
	for bankRows.Next() {
		var detail bankPII
		if err := bankRows.Scan(
			&detail.id, &detail.bankName, &detail.accountNumber,
			&detail.accountName, &detail.accountHash,
		); err != nil {
			bankRows.Close()
			return fmt.Errorf("read bank details for encryption: %w", err)
		}
		bankDetails = append(bankDetails, detail)
	}
	if err := bankRows.Err(); err != nil {
		bankRows.Close()
		return fmt.Errorf("read bank details for encryption: %w", err)
	}
	if err := bankRows.Close(); err != nil {
		return fmt.Errorf("close bank details query: %w", err)
	}
	for _, detail := range bankDetails {
		values := []*string{&detail.bankName, &detail.accountNumber, &detail.accountName}
		needsUpdate := !detail.accountHash.Valid
		for _, value := range values {
			wasEncrypted := strings.HasPrefix(*value, encryptedPIIPrefix)
			decrypted, err := p.decryptPII(*value)
			if err != nil {
				return fmt.Errorf("decrypt bank detail %d: %w", detail.id, err)
			}
			*value = decrypted
			if decrypted != "" && !wasEncrypted {
				needsUpdate = true
			}
		}
		if !needsUpdate {
			continue
		}
		accountHash, err := p.piiLookupHash("bank_account", detail.accountNumber)
		if err != nil {
			return fmt.Errorf("index bank detail %d: %w", detail.id, err)
		}
		for _, value := range values {
			encrypted, err := p.encryptPII(*value)
			if err != nil {
				return fmt.Errorf("encrypt bank detail %d: %w", detail.id, err)
			}
			*value = encrypted
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE user_bank_details
SET bank_name = $2, account_number = $3, account_lookup_hash = $4, account_name = $5
WHERE id = $1`,
			detail.id, detail.bankName, detail.accountNumber, accountHash, detail.accountName,
		); err != nil {
			return fmt.Errorf("store encrypted bank detail %d: %w", detail.id, err)
		}
	}
	walletRows, err := tx.QueryContext(ctx, `
SELECT id, address, address_lookup_hash
FROM crypto_wallets
FOR UPDATE`)
	if err != nil {
		return fmt.Errorf("read crypto wallet addresses for encryption: %w", err)
	}
	type walletPII struct {
		id          int64
		address     string
		addressHash sql.NullString
	}
	wallets := make([]walletPII, 0)
	for walletRows.Next() {
		var wallet walletPII
		if err := walletRows.Scan(&wallet.id, &wallet.address, &wallet.addressHash); err != nil {
			walletRows.Close()
			return fmt.Errorf("read crypto wallet addresses for encryption: %w", err)
		}
		wallets = append(wallets, wallet)
	}
	if err := walletRows.Err(); err != nil {
		walletRows.Close()
		return fmt.Errorf("read crypto wallet addresses for encryption: %w", err)
	}
	if err := walletRows.Close(); err != nil {
		return fmt.Errorf("close crypto wallet address query: %w", err)
	}
	for _, wallet := range wallets {
		wasEncrypted := strings.HasPrefix(wallet.address, encryptedPIIPrefix)
		address, err := p.decryptPII(wallet.address)
		if err != nil {
			return fmt.Errorf("decrypt crypto wallet %d address: %w", wallet.id, err)
		}
		if wasEncrypted && wallet.addressHash.Valid {
			continue
		}
		addressHash, err := p.piiLookupHash("crypto_address", address)
		if err != nil {
			return fmt.Errorf("index crypto wallet %d address: %w", wallet.id, err)
		}
		encryptedAddress, err := p.encryptPII(address)
		if err != nil {
			return fmt.Errorf("encrypt crypto wallet %d address: %w", wallet.id, err)
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE crypto_wallets
SET address = $2, address_lookup_hash = $3
WHERE id = $1`, wallet.id, encryptedAddress, addressHash); err != nil {
			return fmt.Errorf("store encrypted crypto wallet %d address: %w", wallet.id, err)
		}
	}
	merchantRows, err := tx.QueryContext(ctx, `
SELECT id, COALESCE(business_name, ''), COALESCE(business_email, ''),
       COALESCE(settlement_phone, ''), COALESCE(settlement_bank_account, ''),
       COALESCE(settlement_bank_name, '')
FROM merchants
FOR UPDATE`)
	if err != nil {
		return fmt.Errorf("read merchant personal data for encryption: %w", err)
	}
	type merchantPII struct {
		id                 int64
		businessName       string
		businessEmail      string
		settlementPhone    string
		settlementBankAcct string
		settlementBankName string
	}
	merchants := make([]merchantPII, 0)
	for merchantRows.Next() {
		var merchant merchantPII
		if err := merchantRows.Scan(
			&merchant.id, &merchant.businessName, &merchant.businessEmail,
			&merchant.settlementPhone, &merchant.settlementBankAcct, &merchant.settlementBankName,
		); err != nil {
			merchantRows.Close()
			return fmt.Errorf("read merchant personal data for encryption: %w", err)
		}
		merchants = append(merchants, merchant)
	}
	if err := merchantRows.Err(); err != nil {
		merchantRows.Close()
		return fmt.Errorf("read merchant personal data for encryption: %w", err)
	}
	if err := merchantRows.Close(); err != nil {
		return fmt.Errorf("close merchant personal data query: %w", err)
	}
	for _, merchant := range merchants {
		values := []*string{
			&merchant.businessName, &merchant.businessEmail, &merchant.settlementPhone,
			&merchant.settlementBankAcct, &merchant.settlementBankName,
		}
		needsUpdate := false
		for _, value := range values {
			wasEncrypted := strings.HasPrefix(*value, encryptedPIIPrefix)
			decrypted, err := p.decryptPII(*value)
			if err != nil {
				return fmt.Errorf("decrypt merchant %d personal data: %w", merchant.id, err)
			}
			*value = decrypted
			if decrypted != "" && !wasEncrypted {
				needsUpdate = true
			}
		}
		if !needsUpdate {
			continue
		}
		for _, value := range values {
			encrypted, err := p.encryptPII(*value)
			if err != nil {
				return fmt.Errorf("encrypt merchant %d personal data: %w", merchant.id, err)
			}
			*value = encrypted
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE merchants
SET business_name = NULLIF($2, ''), business_email = NULLIF($3, ''),
    settlement_phone = NULLIF($4, ''), settlement_bank_account = NULLIF($5, ''),
    settlement_bank_name = NULLIF($6, '')
WHERE id = $1`,
			merchant.id, merchant.businessName, merchant.businessEmail, merchant.settlementPhone,
			merchant.settlementBankAcct, merchant.settlementBankName,
		); err != nil {
			return fmt.Errorf("store encrypted merchant %d personal data: %w", merchant.id, err)
		}
	}
	checkoutRows, err := tx.QueryContext(ctx, `
SELECT id, COALESCE(customer_email, ''), COALESCE(customer_phone, '')
FROM checkout_sessions
FOR UPDATE`)
	if err != nil {
		return fmt.Errorf("read checkout customer data for encryption: %w", err)
	}
	type checkoutPII struct {
		id    int64
		email string
		phone string
	}
	checkouts := make([]checkoutPII, 0)
	for checkoutRows.Next() {
		var checkout checkoutPII
		if err := checkoutRows.Scan(&checkout.id, &checkout.email, &checkout.phone); err != nil {
			checkoutRows.Close()
			return fmt.Errorf("read checkout customer data for encryption: %w", err)
		}
		checkouts = append(checkouts, checkout)
	}
	if err := checkoutRows.Err(); err != nil {
		checkoutRows.Close()
		return fmt.Errorf("read checkout customer data for encryption: %w", err)
	}
	if err := checkoutRows.Close(); err != nil {
		return fmt.Errorf("close checkout customer data query: %w", err)
	}
	for _, checkout := range checkouts {
		emailWasEncrypted := strings.HasPrefix(checkout.email, encryptedPIIPrefix)
		phoneWasEncrypted := strings.HasPrefix(checkout.phone, encryptedPIIPrefix)
		checkout.email, err = p.decryptPII(checkout.email)
		if err != nil {
			return fmt.Errorf("decrypt checkout %d email: %w", checkout.id, err)
		}
		checkout.phone, err = p.decryptPII(checkout.phone)
		if err != nil {
			return fmt.Errorf("decrypt checkout %d phone: %w", checkout.id, err)
		}
		if (checkout.email == "" || emailWasEncrypted) && (checkout.phone == "" || phoneWasEncrypted) {
			continue
		}
		checkout.email, err = p.encryptPII(checkout.email)
		if err != nil {
			return fmt.Errorf("encrypt checkout %d email: %w", checkout.id, err)
		}
		checkout.phone, err = p.encryptPII(checkout.phone)
		if err != nil {
			return fmt.Errorf("encrypt checkout %d phone: %w", checkout.id, err)
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE checkout_sessions
SET customer_email = NULLIF($2, ''), customer_phone = NULLIF($3, '')
WHERE id = $1`, checkout.id, checkout.email, checkout.phone); err != nil {
			return fmt.Errorf("store encrypted checkout %d data: %w", checkout.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit user personal-data encryption: %w", err)
	}
	return nil
}
