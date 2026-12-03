package routing

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestNormalizeRequestAppliesJavaAliasesAndDefaults(t *testing.T) {
	request, err := NormalizeRequest(Request{
		SourceRail:      "wallet",
		DestinationRail: "PESA_LINK",
		SourceAsset:     "kes",
		Amount:          decimal.RequireFromString("100.00"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if request.SourceRail != "NYLEPAY_WALLET" ||
		request.DestinationRail != "PESALINK" ||
		request.SourceAsset != "KSH" ||
		request.DestinationAsset != "KSH" ||
		request.Country != "KE" {
		t.Fatalf("normalized request = %+v", request)
	}
}

func TestNormalizeRequestRejectsUnsupportedAssetsRailsAndAmounts(t *testing.T) {
	tests := []struct {
		name    string
		request Request
	}{
		{"missing rail", Request{DestinationRail: "BANK", SourceAsset: "KSH", Amount: decimal.NewFromInt(1)}},
		{"unsupported rail", Request{SourceRail: "UNKNOWN", DestinationRail: "BANK", SourceAsset: "KSH", Amount: decimal.NewFromInt(1)}},
		{"unsupported asset", Request{SourceRail: "WALLET", DestinationRail: "WALLET", SourceAsset: "DOGE", Amount: decimal.NewFromInt(1)}},
		{"minimum amount", Request{SourceRail: "WALLET", DestinationRail: "WALLET", SourceAsset: "KSH", Amount: decimal.RequireFromString("0.009")}},
		{"unsupported country", Request{SourceRail: "WALLET", DestinationRail: "WALLET", SourceAsset: "KSH", Amount: decimal.NewFromInt(1), Country: "US"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NormalizeRequest(test.request); err == nil {
				t.Fatal("NormalizeRequest succeeded; want validation error")
			}
		})
	}
}

func TestQuoteContainsFeeBreakdownAndEstimatedMetadata(t *testing.T) {
	request, err := NormalizeRequest(Request{
		SourceRail: "WALLET", DestinationRail: "BANK", SourceAsset: "KSH",
		Amount: decimal.NewFromInt(1000),
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	quote, err := Quote(request, decimal.NewFromInt(1), "static_fallback", "15", "0", now)
	if err != nil {
		t.Fatal(err)
	}
	if quote["route"] != "NYLEPAY_WALLET_TO_BANK" ||
		quote["rateSource"] != "static_fallback" ||
		quote["estimatedSpeed"] != "minutes to T+1 depending on bank/provider" {
		t.Fatalf("quote metadata = %#v", quote)
	}
	if !quote["totalFee"].(decimal.Decimal).Equal(decimal.RequireFromString("28.75")) ||
		!quote["totalDebit"].(decimal.Decimal).Equal(decimal.RequireFromString("1028.75")) ||
		quote["quoteExpiresAt"] != "2026-12-03T10:05:00Z" {
		t.Fatalf("quote values = %#v", quote)
	}
}

func TestStaticRateUsesKnownPairsAndRejectsUnknownAssets(t *testing.T) {
	rate, err := StaticRate("KSH", "USD")
	if err != nil || !rate.Equal(decimal.RequireFromString("0.0077")) {
		t.Fatalf("KSH/USD rate = %s, err=%v", rate, err)
	}
	if _, err := StaticRate("KSH", "DOGE"); err == nil {
		t.Fatal("unknown asset rate unexpectedly succeeded")
	}
}
