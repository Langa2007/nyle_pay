package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
)

type fakeSuccessionBackend struct {
	*fakeBackend
	nextOfKin       store.NextOfKin
	setNextOfKin    int
	claimInput      store.SuccessionClaimInput
	claimCalls      int
	complianceAudit int
	auditError      error
	reviewCalls     int
}

func (f *fakeSuccessionBackend) SetNextOfKin(_ context.Context, _ int64, details store.NextOfKin) error {
	f.setNextOfKin++
	f.nextOfKin = details
	return nil
}

func (f *fakeSuccessionBackend) NextOfKin(context.Context, int64) (store.NextOfKin, error) {
	return f.nextOfKin, nil
}

func (f *fakeSuccessionBackend) CreateSuccessionClaim(_ context.Context, input store.SuccessionClaimInput) error {
	f.claimCalls++
	f.claimInput = input
	return nil
}

func (f *fakeSuccessionBackend) SuccessionClaimsByClaimant(context.Context, int64) ([]map[string]any, error) {
	return []map[string]any{}, nil
}

func (f *fakeSuccessionBackend) ListSuccessionClaims(context.Context, int, int, string) ([]store.SuccessionClaim, int64, error) {
	return []store.SuccessionClaim{}, 0, nil
}

func (f *fakeSuccessionBackend) ReviewSuccessionClaim(
	_ context.Context, _ int64, _ int64, decision, _ string, deathCertificateVerified, successionDocumentsVerified bool,
) error {
	f.reviewCalls++
	if decision == "APPROVE" && (!deathCertificateVerified || !successionDocumentsVerified) {
		return store.ErrSuccessionEvidenceUnverified
	}
	return nil
}

func (f *fakeSuccessionBackend) SettleSuccessionClaim(context.Context, int64, int64, string) error {
	return nil
}

func (f *fakeSuccessionBackend) RecordComplianceAccess(context.Context, int64, string, string, string, string, string) error {
	f.complianceAudit++
	return f.auditError
}

func successionRequest(t *testing.T, backend *fakeSuccessionBackend, role, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	const secret = "test-secret-with-32-bytes-long-enough"
	backend.user.Role = role
	server := New(backend, secret, time.Hour)
	token, err := auth.Issue([]byte(secret), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestNextOfKinRoutesAreOwnerScopedAndNormalizePhone(t *testing.T) {
	backend := &fakeSuccessionBackend{fakeBackend: &fakeBackend{user: models.User{
		ID: 1, Email: "user@example.test", AccountStatus: "ACTIVE",
	}}}

	response := successionRequest(t, backend, "USER", http.MethodPut,
		"/api/users/2/next-of-kin",
		`{"name":"Relative","phone":"0712345678","relationship":"sibling"}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("other user's next-of-kin update status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if backend.setNextOfKin != 0 {
		t.Fatal("next-of-kin details were saved for another user")
	}

	response = successionRequest(t, backend, "USER", http.MethodPut,
		"/api/users/1/next-of-kin",
		`{"name":"Relative","phone":"0712345678","relationship":"sibling"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("owner next-of-kin update status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if backend.nextOfKin.Phone != "254712345678" {
		t.Fatalf("saved next-of-kin phone = %q, want normalized phone", backend.nextOfKin.Phone)
	}
}

func TestComplianceSuccessionRoutesRequireRoleAndFailClosedAudit(t *testing.T) {
	backend := &fakeSuccessionBackend{fakeBackend: &fakeBackend{user: models.User{
		ID: 1, Email: "reviewer@example.test", AccountStatus: "ACTIVE",
	}}}
	response := successionRequest(t, backend, "USER", http.MethodPost,
		"/api/compliance/succession/claims/9/review",
		`{"decision":"APPROVE","notes":"Documents reviewed","deathCertificateVerified":true,"successionDocumentsVerified":true}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-compliance review status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if backend.complianceAudit != 0 || backend.reviewCalls != 0 {
		t.Fatal("unauthorized request reached compliance audit or review")
	}

	backend.auditError = errors.New("audit store unavailable")
	response = successionRequest(t, backend, "COMPLIANCE", http.MethodPost,
		"/api/compliance/succession/claims/9/review",
		`{"decision":"APPROVE","notes":"Documents reviewed","deathCertificateVerified":true,"successionDocumentsVerified":true}`)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("audit failure status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if backend.reviewCalls != 0 {
		t.Fatal("review proceeded despite compliance audit failure")
	}

	backend.auditError = nil
	response = successionRequest(t, backend, "COMPLIANCE", http.MethodPost,
		"/api/compliance/succession/claims/9/review",
		`{"decision":"APPROVE","notes":"Documents reviewed","deathCertificateVerified":true,"successionDocumentsVerified":true}`)
	if response.Code != http.StatusOK {
		t.Fatalf("verified review status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if backend.reviewCalls != 1 {
		t.Fatalf("verified review calls = %d, want 1", backend.reviewCalls)
	}
}

func TestComplianceReviewRequiresBothEvidenceChecks(t *testing.T) {
	backend := &fakeSuccessionBackend{fakeBackend: &fakeBackend{user: models.User{
		ID: 1, Email: "reviewer@example.test", Role: "COMPLIANCE", AccountStatus: "ACTIVE",
	}}}
	response := successionRequest(t, backend, "COMPLIANCE", http.MethodPost,
		"/api/compliance/succession/claims/9/review",
		`{"decision":"APPROVE","notes":"Documents reviewed","deathCertificateVerified":true}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("review missing document verification status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if backend.complianceAudit != 1 || backend.reviewCalls != 1 {
		t.Fatalf("audit calls = %d and review calls = %d, want 1 and 1", backend.complianceAudit, backend.reviewCalls)
	}
}

func TestSuccessionClaimRequiresVerifiedEmailAndUsesAuthenticatedClaimant(t *testing.T) {
	backend := &fakeSuccessionBackend{fakeBackend: &fakeBackend{user: models.User{
		ID: 7, Email: "claimant@example.test", AccountStatus: "ACTIVE",
	}}}
	body := `{"accountNumber":"NPYAZJ78923","relationship":"sibling","deathCertificateReference":"dc-1","successionDocumentReference":"grant-1","payoutMethod":"NYLEPAY_WALLET","payoutDestination":"NPYBCDF1234"}`

	response := successionRequest(t, backend, "USER", http.MethodPost, "/api/succession/claims", body)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unverified claimant status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if backend.claimCalls != 0 {
		t.Fatal("unverified claimant reached succession claim service")
	}

	backend.user.EmailVerified = true
	response = successionRequest(t, backend, "USER", http.MethodPost, "/api/succession/claims", body)
	if response.Code != http.StatusAccepted {
		t.Fatalf("verified claimant status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body)
	}
	if backend.claimCalls != 1 || backend.claimInput.ClaimantUserID != 7 {
		t.Fatalf("claim calls = %d, claimant user ID = %d, want 1 and 7", backend.claimCalls, backend.claimInput.ClaimantUserID)
	}
}

var _ nextOfKinBackend = (*store.Postgres)(nil)
var _ successionBackend = (*store.Postgres)(nil)
