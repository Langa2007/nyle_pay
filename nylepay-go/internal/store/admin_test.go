package store

import (
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/models"
)

func TestAdminPrivacySafeUserMasksPersonalIdentifiers(t *testing.T) {
	createdAt := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	user := models.User{
		ID: 19, FullName: "Private Person", Email: "private@example.test",
		AccountNumber: "NPY12345678", MpesaNumber: "254712345678",
		BankAccountNumber: "bank-account", CryptoAddress: "crypto-address",
		EmailVerified: true, AccountStatus: "ACTIVE", KycStatus: "VERIFIED",
		CreatedAt: createdAt,
	}

	summary := adminPrivacySafeUser(user)
	if summary["emailMasked"] != "p***@example.test" ||
		summary["accountNumberMasked"] != "****5678" ||
		summary["mpesaMasked"] != "****5678" {
		t.Fatalf("unexpected masked identifiers: %#v", summary)
	}
	if summary["hasBankAccount"] != true || summary["hasCryptoAddress"] != true {
		t.Fatalf("privacy summary omitted presence flags: %#v", summary)
	}
	serialized := strings.ToLower(strings.Join([]string{
		summary["emailMasked"].(string),
		summary["accountNumberMasked"].(string),
		summary["mpesaMasked"].(string),
	}, " "))
	for _, privateValue := range []string{"private@example.test", "npy12345678", "254712345678", "bank-account", "crypto-address"} {
		if strings.Contains(serialized, privateValue) {
			t.Errorf("privacy summary contains unmasked data %q", privateValue)
		}
	}
	if _, ok := summary["fullName"]; ok {
		t.Fatalf("privacy summary unexpectedly includes full name: %#v", summary)
	}
}

func TestAdminPrivacySafeUserIncludesLegalHoldSummary(t *testing.T) {
	holdUntil := time.Date(2025, time.March, 4, 5, 6, 7, 0, time.UTC)
	summary := adminPrivacySafeUser(models.User{
		ID: 3, LegalHoldAuthority: "COURT", LegalHoldReference: "order-42",
		LegalHoldUntil: &holdUntil,
	})
	hold, ok := summary["legalHold"].(map[string]any)
	if !ok {
		t.Fatalf("legal hold summary = %#v, want map", summary["legalHold"])
	}
	if hold["authority"] != "COURT" || hold["reference"] != "order-42" || hold["until"] != holdUntil {
		t.Fatalf("unexpected legal hold summary: %#v", hold)
	}
}

func TestPageCountRoundsUp(t *testing.T) {
	for _, test := range []struct {
		total int64
		size  int
		want  int
	}{
		{0, 20, 0},
		{1, 20, 1},
		{20, 20, 1},
		{21, 20, 2},
		{100, 0, 0},
	} {
		if got := pageCount(test.total, test.size); got != test.want {
			t.Errorf("pageCount(%d, %d) = %d, want %d", test.total, test.size, got, test.want)
		}
	}
}
