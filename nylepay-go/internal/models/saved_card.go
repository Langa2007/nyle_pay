package models

import "time"

// SavedCard maps to the "saved_cards" table (Java: models.SavedCard).
type SavedCard struct {
	ID          int64     `json:"id" db:"id"`
	UserID      int64     `json:"userId" db:"user_id"`
	Provider    string    `json:"provider" db:"provider"` // e.g. "STRIPE"
	TokenID     string    `json:"tokenId" db:"token_id"`
	Last4       string    `json:"last4" db:"last4"`
	Brand       string    `json:"brand" db:"brand"`
	ExpiryMonth int       `json:"expiryMonth" db:"expiry_month"`
	ExpiryYear  int       `json:"expiryYear" db:"expiry_year"`
	Fingerprint string    `json:"fingerprint" db:"fingerprint"`
	IsDefault   bool      `json:"isDefault" db:"is_default"`
	IsActive    bool      `json:"isActive" db:"is_active"`
	CreatedAt   time.Time `json:"createdAt" db:"created_at"`
}
