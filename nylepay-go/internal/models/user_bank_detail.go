package models

import "time"

// UserBankDetail maps to the "user_bank_details" table (Java: models.UserBankDetail).
type UserBankDetail struct {
	ID            int64     `json:"id" db:"id"`
	UserID        int64     `json:"userId" db:"user_id"`
	BankName      string    `json:"bankName" db:"bank_name"`
	BankCode      string    `json:"bankCode" db:"bank_code"`
	AccountNumber string    `json:"accountNumber" db:"account_number"`
	AccountName   string    `json:"accountName" db:"account_name"`
	Country       string    `json:"country" db:"country"`
	Verified      bool      `json:"verified" db:"verified"`
	CreatedAt     time.Time `json:"createdAt" db:"created_at"`
}
