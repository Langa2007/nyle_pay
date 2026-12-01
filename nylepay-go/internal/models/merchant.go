package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// Merchant maps to the "merchants" table (Java: models.Merchant).
// SecretKey is AES-256-GCM encrypted at rest (same pattern as CEX keys);
// PublicKey is safe to expose on the merchant's frontend;
// WebhookSecret signs outbound webhook deliveries (HMAC-SHA256).
// Status: PENDING | ACTIVE | SUSPENDED. KycStatus: NONE | PENDING | VERIFIED | REJECTED.
type Merchant struct {
	ID           int64  `json:"id" db:"id"`
	UserID       int64  `json:"userId" db:"user_id"` // owning NylePay user
	BusinessName string `json:"businessName" db:"business_name"`
	BusinessEmail string `json:"businessEmail" db:"business_email"`

	WebhookURL    string `json:"webhookUrl" db:"webhook_url"`     // must be HTTPS in production
	WebhookSecret string `json:"-" db:"webhook_secret"`           // HMAC signing secret (plaintext, internal only)
	PublicKey     string `json:"publicKey" db:"public_key"`       // safe to expose on checkout page
	EncryptedSecretKey string `json:"-" db:"encrypted_secret_key"` // AES-256-GCM, never returned in API responses

	Status    string `json:"status" db:"status"`
	KycStatus string `json:"kycStatus" db:"kyc_status"`

	SettlementAccountID int64  `json:"settlementAccountId" db:"settlement_account_id"` // UserBankDetail.id or MPESA settlement record
	SettlementCurrency  string `json:"settlementCurrency" db:"settlement_currency"`
	FeePercent          decimal.Decimal `json:"feePercent" db:"fee_percent"` // e.g. 1.5
	PendingSettlement   decimal.Decimal `json:"pendingSettlement" db:"pending_settlement"`

	SettlementPhone       string `json:"settlementPhone" db:"settlement_phone"`
	SettlementBankAccount string `json:"settlementBankAccount" db:"settlement_bank_account"`
	SettlementBankName    string `json:"settlementBankName" db:"settlement_bank_name"`

	CreatedAt time.Time `json:"createdAt" db:"created_at"`
}
