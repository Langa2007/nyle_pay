package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// Refund maps to the "refunds" table (Java: models.Refund). Status: PENDING | ...
type Refund struct {
	ID                int64           `json:"id" db:"id"`
	TransactionID     int64           `json:"transactionId" db:"transaction_id"`
	CheckoutSessionID *int64          `json:"checkoutSessionId" db:"checkout_session_id"`
	MerchantID        int64           `json:"merchantId" db:"merchant_id"`
	CustomerID        *int64          `json:"customerId" db:"customer_id"`
	Amount            decimal.Decimal `json:"amount" db:"amount"`
	Currency          string          `json:"currency" db:"currency"`
	Reason            string          `json:"reason" db:"reason"`
	Status            string          `json:"status" db:"status"`
	ProviderRefundID  string          `json:"providerRefundId" db:"provider_refund_id"`
	CreatedAt         time.Time       `json:"createdAt" db:"created_at"`
}
