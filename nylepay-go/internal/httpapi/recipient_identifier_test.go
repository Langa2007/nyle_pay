package httpapi

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestRecipientIdentifierForTransfer(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		currency string
		amount   string
		want     string
		wantErr  bool
	}{
		{
			name: "account number has no low-risk limit", value: "npyazj78923",
			currency: "USD", amount: "60000", want: "NPYAZJ78923",
		},
		{
			name: "verified email lookup is allowed under the limit", value: "Ada@example.com",
			currency: "KSH", amount: "10000", want: "ada@example.com",
		},
		{
			name: "phone lookup is allowed under the limit", value: "0712345678",
			currency: "KES", amount: "100", want: "254712345678",
		},
		{
			name: "email lookup above the limit requires account number", value: "ada@example.com",
			currency: "KSH", amount: "10000.01", wantErr: true,
		},
		{
			name: "email lookup in a foreign currency requires account number", value: "ada@example.com",
			currency: "USD", amount: "10", wantErr: true,
		},
		{
			name: "invalid NPY number is rejected", value: "NPY00000042",
			currency: "KSH", amount: "10", wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			amount, err := decimal.NewFromString(test.amount)
			if err != nil {
				t.Fatal(err)
			}
			got, err := recipientIdentifierForTransfer(test.value, test.currency, amount)
			if (err != nil) != test.wantErr {
				t.Fatalf("recipientIdentifierForTransfer() error = %v, wantErr %v", err, test.wantErr)
			}
			if err == nil && got != test.want {
				t.Fatalf("recipientIdentifierForTransfer() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestMaskNylePayAccountNumber(t *testing.T) {
	if got := maskNylePayAccountNumber("NPYAZJ78923"); got != "NPYAZJ*****" {
		t.Fatalf("maskNylePayAccountNumber() = %q, want NPYAZJ*****", got)
	}
	if got := maskNylePayAccountNumber("NPY00000042"); got != "" {
		t.Fatalf("invalid account number mask = %q, want empty", got)
	}
}
