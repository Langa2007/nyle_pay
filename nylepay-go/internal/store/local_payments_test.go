package store

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestLocalMpesaFeeBreakdownMatchesJavaBands(t *testing.T) {
	tests := []struct {
		paymentType string
		amount      string
		wantBase    string
		wantFee     string
		wantPolicy  string
	}{
		{"TILL", "999999", "0", "0", "till_payment_free"},
		{"PAYBILL", "100", "0", "0", "paybill_band"},
		{"PAYBILL", "101", "3", "3.45", "paybill_band"},
		{"PAYBILL", "50000", "30", "34.5", "paybill_band"},
		{"PAYBILL", "50000.01", "40", "46", "paybill_band"},
		{"POCHI", "101", "5", "5.75", "nylepay_to_mpesa_band"},
		{"SEND_MONEY", "200000", "70", "80.5", "nylepay_to_mpesa_band"},
	}
	for _, test := range tests {
		t.Run(test.paymentType+"/"+test.amount, func(t *testing.T) {
			fee, base, _, _, policy, err := localMpesaFeeBreakdown(
				test.paymentType,
				decimal.RequireFromString(test.amount),
				DefaultFeeRates(),
			)
			if err != nil {
				t.Fatal(err)
			}
			if !base.Equal(decimal.RequireFromString(test.wantBase)) ||
				!fee.Equal(decimal.RequireFromString(test.wantFee)) ||
				policy != test.wantPolicy {
				t.Fatalf("got base=%s fee=%s policy=%s, want base=%s fee=%s policy=%s",
					base, fee, policy, test.wantBase, test.wantFee, test.wantPolicy)
			}
		})
	}
}
