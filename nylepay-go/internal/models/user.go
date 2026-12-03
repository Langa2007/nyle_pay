// Package models contains the Go equivalents of the Java JPA entities.
// Field-for-field ports of com.nyle.nylepay.models.
package models

import "time"

// User maps to the "users" table (Java: models.User).
// Role: USER | ADMIN | COMPLIANCE. AccountStatus workflow values include
// ACTIVE, INACTIVE, FROZEN, BLOCKED, SUCCESSION_HOLD, and SUCCESSION_SETTLED.
// KycStatus / BankVerificationStatus: NONE | PENDING | VERIFIED | REJECTED.
type User struct {
	ID                         int64      `json:"id" db:"id"`
	FullName                   string     `json:"fullName" db:"full_name"`
	Email                      string     `json:"email" db:"email"`
	Password                   string     `json:"-" db:"password"` // bcrypt hash, never serialized
	EmailVerified              bool       `json:"emailVerified" db:"email_verified"`
	EmailVerificationToken     string     `json:"-" db:"email_verification_token"`
	EmailVerificationExpiresAt *time.Time `json:"-" db:"email_verification_expires_at"`
	Role                       string     `json:"role" db:"role"`
	AccountNumber              string     `json:"accountNumber" db:"account_number"` // NylePay identity, e.g. NPYAZJ78923

	// Financial rails
	MpesaNumber            string `json:"mpesaNumber" db:"mpesa_number"`
	MpesaVerified          bool   `json:"mpesaVerified" db:"mpesa_verified"`
	BankAccountNumber      string `json:"bankAccountNumber" db:"bank_account_number"`
	BankName               string `json:"bankName" db:"bank_name"`
	BankVerificationStatus string `json:"bankVerificationStatus" db:"bank_verification_status"`
	CryptoAddress          string `json:"cryptoAddress" db:"crypto_address"`

	// KYC — Central Bank of Kenya requirement
	KycStatus     string     `json:"kycStatus" db:"kyc_status"`
	KycProvider   string     `json:"kycProvider" db:"kyc_provider"`   // "SMILE_IDENTITY" | "MANUAL"
	KycReference  string     `json:"kycReference" db:"kyc_reference"` // provider job ID
	KycVerifiedAt *time.Time `json:"kycVerifiedAt" db:"kyc_verified_at"`

	// 2FA / OTP
	OTPEnabled bool   `json:"otpEnabled" db:"otp_enabled"`
	OTPSecret  string `json:"-" db:"otp_secret"` // TOTP secret; null if SMS-only

	// App PIN stored as BCrypt hash — never the raw 4-digit value.
	AppPinHash      string     `json:"-" db:"app_pin_hash"`
	AppPinUpdatedAt *time.Time `json:"-" db:"app_pin_updated_at"`
	AppLastUnlockAt *time.Time `json:"-" db:"app_last_unlock_at"`

	// Brute-force protection
	FailedLoginAttempts int        `json:"-" db:"failed_login_attempts"`
	LockoutUntil        *time.Time `json:"-" db:"lockout_until"`

	// Compliance controls: ACTIVE | FROZEN | BLOCKED
	AccountStatus      string     `json:"accountStatus" db:"account_status"`
	LegalHoldAuthority string     `json:"-" db:"legal_hold_authority"`
	LegalHoldReference string     `json:"-" db:"legal_hold_reference"`
	LegalHoldReason    string     `json:"-" db:"legal_hold_reason"`
	LegalHoldUntil     *time.Time `json:"-" db:"legal_hold_until"`
	LegalHoldUpdatedAt *time.Time `json:"-" db:"legal_hold_updated_at"`

	CreatedAt time.Time `json:"createdAt" db:"created_at"`
}
