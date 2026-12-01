package models

import (
	"time"

	"github.com/shopspring/decimal"
)

// Wallet maps to the "wallets" table (Java: models.Wallet).
// Balances mirrors the JPA @ElementCollection wallet_balances table
// (wallet_id, currency_code, amount).
type Wallet struct {
	ID              int64              `json:"id" db:"id"`
	UserID          int64              `json:"userId" db:"user_id"`
	Balances        map[string]Balance `json:"balances" db:"-"`
	DefaultCurrency string             `json:"defaultCurrency" db:"default_currency"` // "KSH"
	Amount          decimal.Decimal    `json:"amount" db:"amount"`
	CreatedAt       time.Time          `json:"createdAt" db:"created_at"`
}

// Balance is the embeddable value type from Wallet.Balance.
type Balance struct {
	Amount decimal.Decimal `json:"amount"`
}

// WalletBalanceRow is one row of the wallet_balances collection table.
type WalletBalanceRow struct {
	WalletID     int64           `db:"wallet_id"`
	CurrencyCode string          `db:"currency_code"`
	Amount       decimal.Decimal `db:"amount"`
}
