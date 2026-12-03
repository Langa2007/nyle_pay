package store

import (
	"errors"
	"testing"
)

func TestCheckOutgoingAccountStatus(t *testing.T) {
	for _, status := range []string{"ACTIVE", "active", "Active"} {
		if err := checkOutgoingAccountStatus(status); err != nil {
			t.Errorf("status %q rejected: %v", status, err)
		}
	}

	for _, status := range []string{"FROZEN", "BLOCKED", "INACTIVE", ""} {
		if err := checkOutgoingAccountStatus(status); !errors.Is(err, ErrInactiveAccount) {
			t.Errorf("status %q returned %v, want ErrInactiveAccount", status, err)
		}
	}
}
