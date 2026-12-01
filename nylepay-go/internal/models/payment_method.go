package models

import "time"

// PaymentMethod maps to the "payment_methods" table (Java: models.PaymentMethod).
// Details is a JSON document in a TEXT column.
type PaymentMethod struct {
	ID        int64     `json:"id" db:"id"`
	UserID    int64     `json:"userId" db:"user_id"`
	Type      string    `json:"type" db:"type"`
	Details   string    `json:"details" db:"details"`
	IsDefault bool      `json:"isDefault" db:"is_default"`
	IsVerified bool     `json:"isVerified" db:"is_verified"`
	CreatedAt time.Time `json:"createdAt" db:"created_at"`
}
