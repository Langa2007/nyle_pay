package models

import "time"

// UserExchangeKey maps to the "user_exchange_keys" table (Java: models.UserExchangeKey).
// API key/secret are AES-256-GCM encrypted at rest.
type UserExchangeKey struct {
	ID               int64     `json:"id" db:"id"`
	UserID           int64     `json:"userId" db:"user_id"`
	ExchangeName     string    `json:"exchangeName" db:"exchange_name"`
	EncryptedAPIKey  string    `json:"-" db:"encrypted_api_key"`
	EncryptedAPISecret string  `json:"-" db:"encrypted_api_secret"`
	LinkedAt         time.Time `json:"linkedAt" db:"linked_at"`
}
