package httpapi

import (
	"errors"
	"net/mail"
	"strings"

	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

var errNylePayAccountNumberRequired = errors.New("use the NylePay account number for this transfer")

func recipientIdentifierForTransfer(identifier, currency string, amount decimal.Decimal) (string, error) {
	normalized, isAccountNumber, err := normalizeRecipientIdentifier(identifier)
	if err != nil {
		return "", err
	}
	if isAccountNumber {
		return normalized, nil
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if (currency != "KSH" && currency != "KES") ||
		amount.GreaterThan(decimal.NewFromInt(10_000)) {
		return "", errNylePayAccountNumberRequired
	}
	return normalized, nil
}

func normalizeRecipientIdentifier(identifier string) (string, bool, error) {
	identifier = strings.TrimSpace(identifier)
	upper := strings.ToUpper(identifier)
	if store.IsNylePayAccountNumber(upper) {
		return upper, true, nil
	}
	if strings.HasPrefix(upper, "NPY") {
		return "", false, errors.New("invalid NylePay account number")
	}
	if address, err := mail.ParseAddress(identifier); err == nil && address.Address == identifier {
		return strings.ToLower(address.Address), false, nil
	}
	phone, err := mpesa.NormalizePhoneNumber(identifier)
	if err != nil {
		return "", false, errors.New("recipient must be a NylePay account number, verified email, or verified phone number")
	}
	return phone, false, nil
}

func maskNylePayAccountNumber(accountNumber string) string {
	if !store.IsNylePayAccountNumber(strings.ToUpper(accountNumber)) {
		return ""
	}
	return strings.ToUpper(accountNumber[:6]) + "*****"
}
