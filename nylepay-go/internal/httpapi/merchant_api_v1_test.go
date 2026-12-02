package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/shopspring/decimal"
)

type merchantAPITestBackend struct {
	*fakeBackend
	merchant          models.Merchant
	reservedAmount    decimal.Decimal
	reservedReference string
	reservedTarget    string
	reserveCalls      int
	completedID       int64
	completedResponse map[string]any
	completedFailed   bool
	completeCalls     int
}

func (f *merchantAPITestBackend) MerchantAPIKeyCandidates(context.Context) ([]models.Merchant, error) {
	return []models.Merchant{f.merchant}, nil
}

func (f *merchantAPITestBackend) ReserveMerchantAPITransfer(
	_ context.Context, merchantID int64, amount decimal.Decimal, reference, destination string,
) (models.Transaction, error) {
	f.reserveCalls++
	f.reservedAmount = amount
	f.reservedReference = reference
	f.reservedTarget = destination
	return models.Transaction{ID: 73, UserID: merchantID, Type: "MERCHANT_API_TRANSFER"}, nil
}

func (f *merchantAPITestBackend) CompleteMerchantAPITransfer(
	_ context.Context, transactionID int64, response map[string]any, failed bool,
) error {
	f.completeCalls++
	f.completedID = transactionID
	f.completedResponse = response
	f.completedFailed = failed
	return nil
}

func newMerchantAPITestServer(t *testing.T, status, key string, provider *fakeMpesaProvider) (*Server, *merchantAPITestBackend) {
	t.Helper()
	const encryptionKey = "merchant-api-test-encryption-key-32-bytes"
	encryptedKey, err := secretstore.EncryptAESGCM(encryptionKey, []byte(key))
	if err != nil {
		t.Fatal(err)
	}
	backend := &merchantAPITestBackend{
		fakeBackend: &fakeBackend{},
		merchant: models.Merchant{
			ID: 19, UserID: 7, Status: status,
			EncryptedSecretKey: encryptedKey,
			SettlementCurrency: "KES",
			PendingSettlement:  decimal.RequireFromString("500.00"),
		},
	}
	server := NewWithMpesa(backend, "test-jwt-secret-with-more-than-32-bytes", time.Hour, provider)
	server.encryptionSecretKey = encryptionKey
	return server, backend
}

func merchantAPIRequest(server *Server, method, path, key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestVersionedMerchantSandboxBalanceChargeAndTransfer(t *testing.T) {
	const key = "npy_test_sk_0123456789abcdef0123456789abcdef"
	server, backend := newMerchantAPITestServer(t, "SANDBOX", key, nil)

	balance := merchantAPIRequest(server, http.MethodGet, "/api/v1/merchant/balance", key, "")
	if balance.Code != http.StatusOK {
		t.Fatalf("balance status = %d, body = %s", balance.Code, balance.Body)
	}
	var balanceBody struct {
		Data struct {
			Mode              string          `json:"mode"`
			PendingSettlement json.RawMessage `json:"pendingSettlement"`
		} `json:"data"`
	}
	if err := json.Unmarshal(balance.Body.Bytes(), &balanceBody); err != nil {
		t.Fatal(err)
	}
	if balanceBody.Data.Mode != "SANDBOX" || string(balanceBody.Data.PendingSettlement) != "250000.00" {
		t.Fatalf("sandbox balance data = %+v", balanceBody.Data)
	}

	charge := merchantAPIRequest(server, http.MethodPost, "/api/v1/merchant/charges", key, `{"amount":250}`)
	if charge.Code != http.StatusOK || !strings.Contains(charge.Body.String(), `"status":"SUCCEEDED"`) ||
		!strings.Contains(charge.Body.String(), `"message":"No real money moved"`) {
		t.Fatalf("sandbox charge status = %d, body = %s", charge.Code, charge.Body)
	}

	transfer := merchantAPIRequest(server, http.MethodPost, "/api/v1/merchant/transfers", key, `{"amount":500}`)
	if transfer.Code != http.StatusOK || !strings.Contains(transfer.Body.String(), `"status":"COMPLETED"`) ||
		!strings.Contains(transfer.Body.String(), `"destination":"sandbox-destination"`) {
		t.Fatalf("sandbox transfer status = %d, body = %s", transfer.Code, transfer.Body)
	}
	if backend.reserveCalls != 0 {
		t.Fatal("sandbox transfer reserved live merchant funds")
	}
}

func TestVersionedMerchantAPIRejectsMissingAndWrongModeKeys(t *testing.T) {
	const testKey = "npy_test_sk_0123456789abcdef0123456789abcdef"
	server, _ := newMerchantAPITestServer(t, "SANDBOX", testKey, nil)

	missing := httptest.NewRecorder()
	server.Handler().ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/merchant/balance", nil))
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, body = %s", missing.Code, missing.Body)
	}

	wrongMode := merchantAPIRequest(
		server, http.MethodGet, "/api/v1/merchant/balance",
		"npy_sec_0123456789abcdef0123456789abcdef", "",
	)
	if wrongMode.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-mode key status = %d, body = %s", wrongMode.Code, wrongMode.Body)
	}
}

func TestVersionedMerchantLiveChargeUsesMerchantKeyAndRoundsUp(t *testing.T) {
	const key = "npy_sec_0123456789abcdef0123456789abcdef"
	provider := &fakeMpesaProvider{stkResponse: map[string]any{"CheckoutRequestID": "checkout-19"}}
	server, _ := newMerchantAPITestServer(t, "ACTIVE", key, provider)

	balance := merchantAPIRequest(server, http.MethodGet, "/api/v1/merchant/balance", key, "")
	if balance.Code != http.StatusOK ||
		!strings.Contains(balance.Body.String(), `"mode":"LIVE"`) ||
		!strings.Contains(balance.Body.String(), `"pendingSettlement":500`) {
		t.Fatalf("live balance status = %d, body = %s", balance.Code, balance.Body)
	}

	response := merchantAPIRequest(
		server, http.MethodPost, "/api/v1/merchant/charges", key,
		`{"amount":"100.01","phone":"254712345678","reference":"order-19"}`,
	)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"PENDING"`) {
		t.Fatalf("live charge status = %d, body = %s", response.Code, response.Body)
	}
	if provider.stkCalls != 1 || provider.stkAmount.String() != "101" ||
		provider.stkPhone != "254712345678" || provider.stkReference != "order-19" {
		t.Fatalf("M-Pesa charge request = %+v", provider)
	}

	tooLarge := merchantAPIRequest(
		server, http.MethodPost, "/api/v1/merchant/charges", key,
		`{"amount":"2147483648","phone":"254712345678"}`,
	)
	if tooLarge.Code != http.StatusBadRequest || provider.stkCalls != 1 {
		t.Fatalf("overflowing M-Pesa amount status = %d, provider calls = %d", tooLarge.Code, provider.stkCalls)
	}
}

func TestVersionedMerchantLiveTransferInitiatesPayout(t *testing.T) {
	const key = "npy_sec_0123456789abcdef0123456789abcdef"
	provider := &fakeMpesaProvider{b2cResponse: map[string]any{"ResponseCode": "0"}}
	server, backend := newMerchantAPITestServer(t, "ACTIVE", key, provider)

	response := merchantAPIRequest(
		server, http.MethodPost, "/api/v1/merchant/transfers", key,
		`{"amount":"100","destinationId":"254712345678"}`,
	)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"PROCESSING"`) {
		t.Fatalf("transfer status = %d, body = %s", response.Code, response.Body)
	}
	if provider.b2cCalls != 1 || backend.reserveCalls != 1 ||
		backend.completeCalls != 1 || backend.completedFailed {
		t.Fatalf("M-Pesa payout was not initiated and persisted: backend=%+v provider=%+v", backend, provider)
	}
}

func TestVersionedMerchantLiveTransferReservesFundsAndHandlesProviderRejection(t *testing.T) {
	const key = "npy_sec_0123456789abcdef0123456789abcdef"
	provider := &fakeMpesaProvider{b2cResponse: map[string]any{"ResponseCode": "1"}}
	server, backend := newMerchantAPITestServer(t, "ACTIVE", key, provider)

	response := merchantAPIRequest(
		server, http.MethodPost, "/api/v1/merchant/transfers", key,
		`{"amount":"100.50","destinationType":"MPESA","destinationId":"+254712345678"}`,
	)
	if response.Code != http.StatusBadGateway {
		t.Fatalf("transfer status = %d, body = %s", response.Code, response.Body)
	}
	if provider.b2cCalls != 1 || provider.b2cAmount.String() != "100" ||
		backend.reserveCalls != 1 || backend.reservedAmount.String() != "100.5" ||
		backend.reservedTarget != "254712345678" {
		t.Fatalf("transfer reservation/provider call mismatch: backend=%+v provider=%+v", backend, provider)
	}
	if backend.completeCalls != 1 || !backend.completedFailed || backend.completedID != 73 {
		t.Fatalf("provider rejection was not persisted and released: %+v", backend)
	}
}
