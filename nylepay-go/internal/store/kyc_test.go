package store

import (
	"testing"
)

func TestNewAccountNumberUsesNylePayFormat(t *testing.T) {
	accountNumber, err := newAccountNumber()
	if err != nil {
		t.Fatal(err)
	}
	if !IsNylePayAccountNumber(accountNumber) {
		t.Fatalf("account number %q has an invalid format", accountNumber)
	}
}

func TestIsNylePayAccountNumberRejectsInvalidFormats(t *testing.T) {
	for _, invalid := range []string{
		"NPY00000042",
		"NPYAZJ7892",
		"NPYAZJ7892!",
		"npyAZJ78923",
	} {
		if IsNylePayAccountNumber(invalid) {
			t.Errorf("IsNylePayAccountNumber(%q) = true, want false", invalid)
		}
	}
}
