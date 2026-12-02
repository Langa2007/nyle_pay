package store

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestVisaWithdrawalFeeBreakdownMatchesJavaCardPolicy(t *testing.T) {
	tests := []struct {
		name     string
		amount   string
		currency string
		baseFee  string
		excise   string
		totalFee string
	}{
		{name: "USD minimum fee", amount: "10", currency: "USD", baseFee: "0.5", excise: "0.08", totalFee: "0.58"},
		{name: "USD capped fee", amount: "5000", currency: "USD", baseFee: "25", excise: "3.75", totalFee: "28.75"},
		{name: "KES card band", amount: "100000", currency: "KSH", baseFee: "250", excise: "37.5", totalFee: "287.5"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			base, excise, _, fee := visaWithdrawalFeeBreakdown(
				decimal.RequireFromString(test.amount), test.currency, DefaultFeeRates(),
			)
			if !base.Equal(decimal.RequireFromString(test.baseFee)) ||
				!excise.Equal(decimal.RequireFromString(test.excise)) ||
				!fee.Equal(decimal.RequireFromString(test.totalFee)) {
				t.Fatalf("base/excise/fee = %s/%s/%s", base, excise, fee)
			}
		})
	}
}
