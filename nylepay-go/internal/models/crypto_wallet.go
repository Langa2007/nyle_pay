package models

import "time"

// CryptoWallet maps to the "crypto_wallets" table (Java: models.CryptoWallet).
// Private keys are AES-256-GCM encrypted at rest — same pattern as CEX keys.
type CryptoWallet struct {
	ID                 int64     `json:"id" db:"id"`
	UserID             int64     `json:"userId" db:"user_id"`
	Chain              string    `json:"chain" db:"chain"`   // e.g. "ETH", "BSC", "POLYGON"
	Address            string    `json:"address" db:"address"` // 42-char EVM address
	EncryptedPrivateKey string   `json:"-" db:"encrypted_private_key"`
	CreatedAt          time.Time `json:"createdAt" db:"created_at"`
}
