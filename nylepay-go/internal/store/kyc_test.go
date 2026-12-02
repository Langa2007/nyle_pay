package store

import (
	"strings"
	"testing"
)

func TestNewAccountNumberUsesNylePayFormat(t *testing.T) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	accountNumber, err := newAccountNumber()
	if err != nil {
		t.Fatal(err)
	}
	if len(accountNumber) != 11 || !strings.HasPrefix(accountNumber, "NPY") {
		t.Fatalf("account number %q has an invalid format", accountNumber)
	}
	for _, character := range accountNumber[3:] {
		if !strings.ContainsRune(alphabet, character) {
			t.Fatalf("account number %q contains unsupported character %q", accountNumber, character)
		}
	}
}
