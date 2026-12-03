package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type fakeAdminBackend struct {
	*fakeBackend
	adminAccessCalls int
	adminAccessError error
}

func (f *fakeAdminBackend) RecordAdminAccess(
	context.Context, int64, string, string, string, string, string,
) error {
	f.adminAccessCalls++
	return f.adminAccessError
}

func (f *fakeAdminBackend) AdminDashboardMetrics(context.Context) (map[string]any, error) {
	return map[string]any{"totalUsers": int64(4)}, nil
}

func (f *fakeAdminBackend) AdminTransactions(_ context.Context, _, _ int, _ string) (store.AdminPage[models.Transaction], error) {
	return store.AdminPage[models.Transaction]{Content: []models.Transaction{}, TotalPages: 0, TotalElements: 0}, nil
}

func (f *fakeAdminBackend) AdminUpdateTransactionStatus(context.Context, int64, string, string) error {
	return nil
}

func (f *fakeAdminBackend) AdminResolveTransferReversal(context.Context, int64, string, int64, string) (map[string]any, error) {
	return map[string]any{"status": "DISPUTED_POLICE_REPORT_REQUIRED"}, nil
}

func (f *fakeAdminBackend) AdminUserCount(context.Context) (int64, error) {
	return 4, nil
}

func (f *fakeAdminBackend) AdminUserDetail(context.Context, int64) (map[string]any, error) {
	return map[string]any{"userId": int64(1), "emailMasked": "u***@example.test"}, nil
}

func (f *fakeAdminBackend) AdminSearchUser(context.Context, string, string) (map[string]any, error) {
	return map[string]any{"userId": int64(1), "emailMasked": "u***@example.test"}, nil
}

func (f *fakeAdminBackend) AdminEraseUser(context.Context, string, string, string, string) (map[string]any, error) {
	return map[string]any{"status": "GDPR_ERASED", "financialRecordsRetained": true}, nil
}

func (f *fakeAdminBackend) AdminTransactionRecord(context.Context, string, string, time.Time, time.Time, string, string) (map[string]any, error) {
	return map[string]any{"recordCount": 0}, nil
}

func (f *fakeAdminBackend) AdminMerchantMetrics(context.Context) (map[string]any, error) {
	return map[string]any{"totalMerchants": int64(0)}, nil
}

func (f *fakeAdminBackend) AdminMerchants(_ context.Context, _, _ int, _ string) (store.AdminPage[models.Merchant], error) {
	return store.AdminPage[models.Merchant]{Content: []models.Merchant{}, TotalPages: 0, TotalElements: 0}, nil
}

func (f *fakeAdminBackend) AdminMerchantDetail(context.Context, int64) (map[string]any, error) {
	return map[string]any{"checkoutSessions": 0}, nil
}

func (f *fakeAdminBackend) AdminUpdateMerchantApproval(_ context.Context, id int64, status, kycStatus string, feePercent *decimal.Decimal) (models.Merchant, error) {
	merchant := models.Merchant{ID: id, Status: status, KycStatus: kycStatus}
	if feePercent != nil {
		merchant.FeePercent = *feePercent
	}
	return merchant, nil
}

func (f *fakeAdminBackend) AdminApplyLegalHold(_ context.Context, id int64, action, authority, reference, _ string, holdUntil *time.Time) (models.User, error) {
	status := "FROZEN"
	if strings.EqualFold(action, "BLOCK") {
		status = "BLOCKED"
	} else if strings.EqualFold(action, "UNFREEZE") || strings.EqualFold(action, "UNBLOCK") || strings.EqualFold(action, "RELEASE") {
		status = "ACTIVE"
	}
	return models.User{
		ID: id, AccountStatus: status, LegalHoldAuthority: authority,
		LegalHoldReference: reference, LegalHoldUntil: holdUntil,
	}, nil
}

func (f *fakeAdminBackend) AdminFailedWebhooks(context.Context, int, int) (store.AdminPage[models.WebhookDeliveryLog], error) {
	return store.AdminPage[models.WebhookDeliveryLog]{Content: []models.WebhookDeliveryLog{}}, nil
}

func (f *fakeAdminBackend) AdminRetryWebhook(context.Context, int64) error {
	return nil
}

func TestAdminRoutesRequireDatabaseAdminRole(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeAdminBackend{fakeBackend: &fakeBackend{
		user: models.User{ID: 1, Email: "admin@example.test", Role: "USER"},
	}}
	server := New(backend, secret, time.Hour)
	token, err := auth.Issue([]byte(secret), backend.user.Email, "ADMIN", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/admin/metrics", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("admin route status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if backend.adminAccessCalls != 0 {
		t.Fatal("non-admin request was recorded as authorized admin access")
	}

	backend.user.Role = "ADMIN"
	token, err = auth.Issue([]byte(secret), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/admin/metrics", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("database admin with non-admin token claim status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
	}
	if backend.adminAccessCalls != 1 {
		t.Fatalf("admin access calls = %d, want 1", backend.adminAccessCalls)
	}
}

func TestAdminRoutesReturnSuccessfulResponses(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeAdminBackend{fakeBackend: &fakeBackend{
		user: models.User{ID: 1, Email: "admin@example.test", Role: "ADMIN"},
	}}
	server := New(backend, secret, time.Hour)
	token, err := auth.Issue([]byte(secret), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/admin/metrics", ""},
		{http.MethodGet, "/api/admin/transactions", ""},
		{http.MethodPut, "/api/admin/transactions/1/status?status=COMPLETED&notes=test", ""},
		{http.MethodPost, "/api/admin/transactions/1/reversal/resolve", `{"recipientOutcome":"NO_RESPONSE"}`},
		{http.MethodGet, "/api/admin/users", ""},
		{http.MethodGet, "/api/admin/users/1", ""},
		{http.MethodGet, "/api/admin/users/search?identifier=1", ""},
		{http.MethodPost, "/api/admin/users/gdpr-erasure", `{"identifier":"1","requestReference":"req-1","reason":"request"}`},
		{http.MethodGet, "/api/admin/transaction-record?identifier=1&startDate=2025-01-01&endDate=2025-01-02&purpose=review", ""},
		{http.MethodGet, "/api/admin/merchants/metrics", ""},
		{http.MethodGet, "/api/admin/merchants", ""},
		{http.MethodGet, "/api/admin/merchants/1", ""},
		{http.MethodPost, "/api/admin/merchants/1/approval", `{"status":"ACTIVE","kycStatus":"VERIFIED","feePercent":1.5}`},
		{http.MethodPost, "/api/admin/users/1/legal-hold", `{"action":"FREEZE","authority":"court","courtOrderReference":"order-1","reason":"review"}`},
		{http.MethodGet, "/api/admin/webhooks/failed", ""},
		{http.MethodPost, "/api/admin/webhooks/1/retry", ""},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body)
			}
			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body["success"] != true {
				t.Fatalf("response success = %v, want true: %s", body["success"], response.Body)
			}
		})
	}
}
