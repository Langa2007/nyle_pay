package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// CheckoutSession maps to the "checkout_sessions" table (Java: models.CheckoutSession).
// Status: PENDING | ... (provider-driven lifecycle).
type CheckoutSession struct {
	ID               int64           `json:"id" db:"id"`
	MerchantID       int64           `json:"merchantId" db:"merchant_id"`
	CustomerID       *int64          `json:"customerId" db:"customer_id"`
	Amount           decimal.Decimal `json:"amount" db:"amount"`
	Currency         string          `json:"currency" db:"currency"`
	Description      string          `json:"description" db:"description"`
	Provider         string          `json:"provider" db:"provider"`
	PaymentMethod    string          `json:"paymentMethod" db:"payment_method"`
	CustomerEmail    string          `json:"customerEmail" db:"customer_email"`
	CustomerPhone    string          `json:"customerPhone" db:"customer_phone"`
	ProviderIntentID string          `json:"providerIntentId" db:"provider_intent_id"`
	Reference        string          `json:"reference" db:"reference"` // unique
	Status           string          `json:"status" db:"status"`
	RedirectURL      string          `json:"redirectUrl" db:"redirect_url"`
	CallbackURL      string          `json:"callbackUrl" db:"callback_url"`
	Metadata         string          `json:"metadata" db:"metadata"` // JSON, TEXT column
	CreatedAt        time.Time       `json:"createdAt" db:"created_at"`
	ExpiresAt        *time.Time      `json:"expiresAt" db:"expires_at"`
}
