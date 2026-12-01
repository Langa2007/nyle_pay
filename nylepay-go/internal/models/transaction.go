package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// Transaction maps to the "transactions" table (Java: models.Transaction).
// Type: DEPOSIT | WITHDRAW | TRANSFER | CONVERSION (and others).
// SourceRail/DestinationRail: e.g. MPESA, BANK, CRYPTO, CARD, INTERNAL.
type Transaction struct {
	ID              int64           `json:"id" db:"id"`
	UserID          int64           `json:"userId" db:"user_id"`
	Type            string          `json:"type" db:"type"`
	Provider        string          `json:"provider" db:"provider"`
	Amount          decimal.Decimal `json:"amount" db:"amount"`
	Currency        string          `json:"currency" db:"currency"`
	Status          string          `json:"status" db:"status"`
	Timestamp       time.Time       `json:"timestamp" db:"timestamp"`
	UpdatedAt       *time.Time      `json:"updatedAt" db:"updated_at"`
	ExternalID      string          `json:"externalId" db:"external_id"`
	Metadata        string          `json:"metadata" db:"metadata"` // JSON, TEXT column
	TransactionCode string          `json:"transactionCode" db:"transaction_code"` // unique, 32 chars
	SourceRail      string          `json:"sourceRail" db:"source_rail"`
	DestinationRail string          `json:"destinationRail" db:"destination_rail"`
	RouteGroup      string          `json:"routeGroup" db:"route_group"`
}
