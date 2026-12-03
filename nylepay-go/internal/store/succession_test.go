package store

import (
	"context"
	"errors"
	"testing"
)

func TestSuccessionReviewRequiresBothEvidenceChecks(t *testing.T) {
	postgres := &Postgres{}
	err := postgres.ReviewSuccessionClaim(
		context.Background(), 1, 2, "APPROVE", "Reviewed evidence", true, false,
	)
	if !errors.Is(err, ErrSuccessionEvidenceUnverified) {
		t.Fatalf("review error = %v, want %v", err, ErrSuccessionEvidenceUnverified)
	}
}

func TestSuccessionClaimRejectsInvalidAccountBeforeDatabaseAccess(t *testing.T) {
	postgres := &Postgres{}
	err := postgres.CreateSuccessionClaim(context.Background(), SuccessionClaimInput{
		ClaimantUserID: 2, TargetAccountNumber: "12345",
		Relationship: "sibling", DeathCertificateReference: "dc-1",
		SuccessionDocumentReference: "grant-1", PayoutMethod: "NYLEPAY_WALLET",
		PayoutDestination: "NPYBCDF1234",
	})
	if !errors.Is(err, ErrInvalidSuccessionClaim) {
		t.Fatalf("claim error = %v, want %v", err, ErrInvalidSuccessionClaim)
	}
}

func TestSuccessionClaimListRejectsUnknownStatusBeforeDatabaseAccess(t *testing.T) {
	postgres := &Postgres{}
	_, _, err := postgres.ListSuccessionClaims(context.Background(), 0, 20, "UNKNOWN")
	if !errors.Is(err, ErrInvalidSuccessionStatus) {
		t.Fatalf("list error = %v, want %v", err, ErrInvalidSuccessionStatus)
	}
}
