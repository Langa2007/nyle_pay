package dto

import (
	"time"

	"github.com/shopspring/decimal"
)

// LoginRequest — Java: LoginRequest.
type LoginRequest struct {
	Email    string `json:"email" validate:"required"`
	Password string `json:"password" validate:"required"`
}

// RegisterRequest — Java: RegisterRequest.
type RegisterRequest struct {
	FullName    string `json:"fullName" validate:"required"`
	Email       string `json:"email" validate:"required,email"`
	Password    string `json:"password" validate:"required"`
	MpesaNumber string `json:"mpesaNumber"`
	CountryCode string `json:"countryCode" validate:"required"`
	PhoneNumber string `json:"phoneNumber"`
}

// TransactionRequest — Java: TransactionRequest.
type TransactionRequest struct {
	UserID      int64           `json:"userId" validate:"required"`
	Type        string          `json:"type" validate:"required"` // DEPOSIT | WITHDRAW | TRANSFER | CONVERSION
	Currency    string          `json:"currency" validate:"required"`
	Amount      decimal.Decimal `json:"amount" validate:"required"`
	Destination string          `json:"destination"` // for transfers/withdrawals
	Provider    string          `json:"provider"`    // MPESA | BANK | CRYPTO
	Description string          `json:"description"`
	ToCurrency  string          `json:"toCurrency"` // for conversions
}

// TransferRequest — Java: TransferRequest.
type TransferRequest struct {
	FromUserID   int64           `json:"fromUserId" validate:"required"`
	ToIdentifier string          `json:"toIdentifier" validate:"required"` // email, phone, or user ID
	Amount       decimal.Decimal `json:"amount" validate:"required"`
	Currency     string          `json:"currency" validate:"required"`
	Description  string          `json:"description"`
}

// DepositRequest — Java: DepositRequest.
type DepositRequest struct {
	UserID       int64           `json:"userId" validate:"required"`
	Amount       decimal.Decimal `json:"amount" validate:"required"`
	Currency     string          `json:"currency" validate:"required"` // "KSH", "USD"
	MpesaNumber  string          `json:"mpesaNumber"`
	Method       string          `json:"method"` // MPESA | BANK
	BankReference string         `json:"bankReference"`
	BankCode     string          `json:"bankCode"`
	BankName     string          `json:"bankName"`
	BankAccount  string          `json:"bankAccount"`
	AccountName  string          `json:"accountName"`
	Country      string          `json:"country"`
}

// WithdrawalRequest — Java: WithdrawalRequest.
type WithdrawalRequest struct {
	UserID        int64           `json:"userId" validate:"required"`
	Amount        decimal.Decimal `json:"amount" validate:"required"`
	Currency      string          `json:"currency" validate:"required"`
	Method        string          `json:"method" validate:"required"` // MPESA | BANK | CRYPTO
	MpesaNumber   string          `json:"mpesaNumber"`
	BankAccount   string          `json:"bankAccount"`
	BankName      string          `json:"bankName"`
	BankCode      string          `json:"bankCode"`
	AccountName   string          `json:"accountName"`
	BankCountry   string          `json:"bankCountry"`
	SwiftCode     string          `json:"swiftCode"`
	CryptoAddress string          `json:"cryptoAddress"`
}

// ConversionRequest — Java: ConversionRequest.
type ConversionRequest struct {
	UserID      int64           `json:"userId" validate:"required"`
	FromCurrency string          `json:"fromCurrency" validate:"required"`
	ToCurrency  string          `json:"toCurrency" validate:"required"`
	Amount      decimal.Decimal `json:"amount" validate:"required"`
}

// LocalPaymentRequest — Java: LocalPaymentRequest. PaymentType: TILL | PAYBILL | POCHI | SEND.
type LocalPaymentRequest struct {
	UserID       int64           `json:"userId" validate:"required"`
	PaymentType  string          `json:"paymentType" validate:"required"` // TILL, PAYBILL, POCHI, SEND
	Amount       decimal.Decimal `json:"amount" validate:"required"`
	TillNumber   string          `json:"tillNumber"`
	PaybillNumber string         `json:"paybillNumber"`
	AccountNumber string         `json:"accountNumber"`
	RecipientPhone string        `json:"recipientPhone"`
	Description  string          `json:"description"`
}

// BankLinkRequest — Java: BankLinkRequest.
type BankLinkRequest struct {
	UserID        int64  `json:"userId"`
	BankName      string `json:"bankName"`
	BankCode      string `json:"bankCode"`
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
}

// BankTransferRequest — Java: BankTransferRequest.
type BankTransferRequest struct {
	UserID       int64           `json:"userId"`
	BankDetailID string          `json:"bankDetailId"` // optional if using saved detail
	Amount       decimal.Decimal `json:"amount"`
	Currency     string          `json:"currency"` // "KSH"
	Narration    string          `json:"narration"`
}

// CexLinkRequest — Java: CexLinkRequest. API key/secret are encrypted at rest.
type CexLinkRequest struct {
	UserID       int64  `json:"userId"`
	ExchangeName string `json:"exchangeName"`
	APIKey       string `json:"apiKey"`
	APISecret    string `json:"apiSecret"`
}

// RouteRequest — Java: RouteRequest (routing engine input).
type RouteRequest struct {
	SourceRail      string            `json:"sourceRail" validate:"required"`
	DestinationRail string            `json:"destinationRail" validate:"required"`
	SourceAsset     string            `json:"sourceAsset" validate:"required"`
	DestinationAsset string           `json:"destinationAsset"`
	Amount          decimal.Decimal   `json:"amount" validate:"required"`
	Country         string            `json:"country"` // default "KE"
	Purpose         string            `json:"purpose"`
	IdempotencyKey  string            `json:"idempotencyKey"`
	Destination     map[string]string `json:"destination"`
	Metadata        map[string]string `json:"metadata"`
}

// LegalHoldRequest — Java: LegalHoldRequest (compliance).
type LegalHoldRequest struct {
	Action            string     `json:"action" validate:"required"`
	Authority         string     `json:"authority" validate:"required"`
	CourtOrderReference string   `json:"courtOrderReference" validate:"required"`
	Reason            string     `json:"reason" validate:"required"`
	HoldUntil         *time.Time `json:"holdUntil"`
}

// ReversalRequest — Java: ReversalRequest.
type ReversalRequest struct {
	SenderUserID int64  `json:"senderUserId" validate:"required"`
	Reason       string `json:"reason" validate:"required"`
	ContactPhone string `json:"contactPhone"`
}

// ReversalResolutionRequest — Java: ReversalResolutionRequest.
type ReversalResolutionRequest struct {
	RecipientOutcome  string `json:"recipientOutcome" validate:"required"`
	SupportAgentUserID int64 `json:"supportAgentUserId"`
	Notes             string `json:"notes"`
}
