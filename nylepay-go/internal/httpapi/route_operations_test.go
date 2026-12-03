package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type routeOperationsTestBackend struct {
	Backend
	recipient   models.User
	transaction models.Transaction
	input       store.WalletRouteInput
	calls       int
	err         error
}

func (f *routeOperationsTestBackend) UserByIdentifier(_ context.Context, identifier string) (models.User, error) {
	if identifier != "NPY22222242" && identifier != "ada@example.com" {
		return models.User{}, store.ErrNotFound
	}
	return f.recipient, nil
}

func (f *routeOperationsTestBackend) ExecuteWalletRoute(_ context.Context, input store.WalletRouteInput) (models.Transaction, error) {
	f.calls++
	f.input = input
	if f.err != nil {
		return models.Transaction{}, f.err
	}
	return f.transaction, nil
}

func (f *routeOperationsTestBackend) RouteTransaction(_ context.Context, userID int64, routeID string) (models.Transaction, error) {
	if userID != f.transaction.UserID ||
		(routeID != f.transaction.TransactionCode && routeID != "17") {
		return models.Transaction{}, store.ErrNotFound
	}
	return f.transaction, nil
}

func TestRouteExecuteRequiresAccountNumberForHighValueContactTransfer(t *testing.T) {
	server, token := cryptoAuthenticatedServer(cryptoTestBackend())
	backend := &routeOperationsTestBackend{Backend: server.backend, recipient: models.User{ID: 77}}
	server.backend = backend
	request := httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(
		`{"sourceRail":"WALLET","destinationRail":"WALLET","sourceAsset":"KSH","amount":"10000.01","destination":{"recipientIdentifier":"ada@example.com"}}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || backend.calls != 0 ||
		!strings.Contains(response.Body.String(), "NylePay account number") {
		t.Fatalf("high-value contact transfer = %d %s; calls=%d",
			response.Code, response.Body.String(), backend.calls)
	}
}

func TestRouteQuoteAndCapabilitiesArePublic(t *testing.T) {
	server := newCryptoTestServer(cryptoTestBackend())
	quoteRequest := `{"sourceRail":"wallet","destinationRail":"bank","sourceAsset":"KSH","amount":"1000"}`
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/api/routes/quote", strings.NewReader(quoteRequest),
	))
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"message":"Route quote generated"`) ||
		!strings.Contains(response.Body.String(), `"route":"NYLEPAY_WALLET_TO_BANK"`) ||
		!strings.Contains(response.Body.String(), `"rateSource":"identity"`) {
		t.Fatalf("route quote response = %d %s", response.Code, response.Body.String())
	}

	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodGet, "/api/routes/capabilities", nil,
	))
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"country":"KE"`) ||
		!strings.Contains(response.Body.String(), `"automatedRoutes":["NYLEPAY_WALLET_TO_NYLEPAY_WALLET"]`) {
		t.Fatalf("route capabilities response = %d %s", response.Code, response.Body.String())
	}
}

func TestRouteQuoteRejectsInvalidRequestAndUsesStaticFallbackForKnownFX(t *testing.T) {
	server := newCryptoTestServer(cryptoTestBackend())
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost,
		"/api/routes/quote",
		strings.NewReader(`{"sourceRail":"WALLET","destinationRail":"BANK","sourceAsset":"DOGE","amount":"10"}`)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unsupported asset quote status = %d, want bad request", response.Code)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/routes/quote",
		strings.NewReader(`{"sourceRail":"WALLET","destinationRail":"WALLET","sourceAsset":"KSH","destinationAsset":"USD","amount":"1000"}`))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"rateSource":"static_fallback"`) ||
		!strings.Contains(response.Body.String(), `"fxRate":"0.0077"`) {
		t.Fatalf("static FX route quote = %d %s", response.Code, response.Body.String())
	}
}

func TestRouteExecuteUsesAuthenticatedUserAndRoutesSupportedWalletOperations(t *testing.T) {
	server, token := cryptoAuthenticatedServer(cryptoTestBackend())
	backend := &routeOperationsTestBackend{
		Backend:   server.backend,
		recipient: models.User{ID: 77},
		transaction: models.Transaction{
			ID: 17, UserID: 42, Type: "TRANSFER_OUT", Provider: "NYLEPAY",
			Amount: decimal.NewFromInt(-60000), Currency: "KSH",
			Status: "COMPLETED", TransactionCode: "RTE-ABC12345",
			Metadata: `{"route":"NYLEPAY_WALLET_TO_NYLEPAY_WALLET","purpose":"rent"}`,
		},
	}
	server.backend = backend
	request := httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(
		`{"userId":999,"sourceRail":"WALLET","destinationRail":"WALLET","sourceAsset":"KSH","amount":"60000","purpose":"rent","idempotencyKey":"rent-2026-01","destination":{"accountNumber":"NPY22222242"}}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		backend.calls != 1 || backend.input.UserID != 42 ||
		backend.input.RecipientUserID != 77 ||
		!backend.input.CustomerFee.Equal(decimal.RequireFromString("11.5")) ||
		backend.input.IdempotencyKey != "rent-2026-01" ||
		!strings.Contains(response.Body.String(), `"status":"COMPLETED"`) {
		t.Fatalf("wallet route response = %d %s; calls=%d input=%+v",
			response.Code, response.Body.String(), backend.calls, backend.input)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(
		`{"sourceRail":"MPESA","destinationRail":"NYLEPAY_WALLET","sourceAsset":"KSH","amount":"100"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"status":"ROUTE_NOT_AUTOMATED"`) ||
		backend.calls != 1 {
		t.Fatalf("unsupported inbound route response = %d %s; calls=%d",
			response.Code, response.Body.String(), backend.calls)
	}
}

func TestRouteExecuteConversionAndAuthRequirements(t *testing.T) {
	server, token := cryptoAuthenticatedServer(cryptoTestBackend())
	backend := &routeOperationsTestBackend{
		Backend: server.backend,
		transaction: models.Transaction{
			ID: 18, UserID: 42, Type: "CONVERSION", Provider: "EXCHANGE",
			Amount: decimal.NewFromInt(1000), Currency: "KSH", Status: "COMPLETED",
			TransactionCode: "RTE-ABC12346",
			Metadata:        `{"route":"NYLEPAY_WALLET_TO_NYLEPAY_WALLET","purpose":"exchange"}`,
		},
	}
	server.backend = backend
	body := `{"sourceRail":"NYLEPAY_WALLET","destinationRail":"MPESA","sourceAsset":"KSH","destinationAsset":"USD","amount":"1000","purpose":"exchange"}`

	request := httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(body))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated route execute status = %d, want unauthorized", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		backend.input.SourceAsset != "KSH" || backend.input.DestinationAsset != "USD" ||
		!backend.input.Rate.Equal(decimal.RequireFromString("0.0077")) ||
		!strings.Contains(response.Body.String(), `"status":"CONVERSION_COMPLETED"`) {
		t.Fatalf("wallet conversion response = %d %s; input=%+v",
			response.Code, response.Body.String(), backend.input)
	}
}

func TestRouteStatusIsAuthenticatedAndReturnsOwnedTransaction(t *testing.T) {
	server, token := cryptoAuthenticatedServer(cryptoTestBackend())
	backend := &routeOperationsTestBackend{
		Backend: server.backend,
		transaction: models.Transaction{
			ID: 17, UserID: 42, Type: "TRANSFER_OUT", Provider: "NYLEPAY",
			Amount: decimal.NewFromInt(-10), Currency: "KSH", Status: "COMPLETED",
			TransactionCode: "RTE-ABC12345", Metadata: `{"route":"NYLEPAY_WALLET_TO_NYLEPAY_WALLET","purpose":"test"}`,
		},
	}
	server.backend = backend

	request := httptest.NewRequest(http.MethodGet, "/api/routes/RTE-ABC12345", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated route status = %d, want unauthorized", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/routes/RTE-ABC12345", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"routeId":"RTE-ABC12345"`) ||
		!strings.Contains(response.Body.String(), `"amount":"-10"`) {
		t.Fatalf("route status response = %d %s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/routes/999", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing route status = %d, want not found", response.Code)
	}
}

func TestSandboxHealthIsPublicAndDoesNotClaimSandboxWhenDisabled(t *testing.T) {
	server := newCryptoTestServer(cryptoTestBackend())
	server.ConfigureRouting("KE", false, "nylepay-go", "15", "0")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/sandbox/health", nil))
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"status":"UP"`) ||
		!strings.Contains(response.Body.String(), `"sandbox":false`) ||
		!strings.Contains(response.Body.String(), `"environment":"PRODUCTION"`) ||
		strings.Contains(response.Body.String(), "Real transactions are enabled") {
		t.Fatalf("sandbox health response = %d %s", response.Code, response.Body.String())
	}
}

func TestRouteHandlerSurfacesIdempotencyConflict(t *testing.T) {
	server, token := cryptoAuthenticatedServer(cryptoTestBackend())
	backend := &routeOperationsTestBackend{
		Backend:   server.backend,
		recipient: models.User{ID: 77},
		err:       store.ErrRouteIdempotencyConflict,
	}
	server.backend = backend
	request := httptest.NewRequest(http.MethodPost, "/api/routes/execute", strings.NewReader(
		`{"sourceRail":"WALLET","destinationRail":"WALLET","sourceAsset":"KSH","amount":"10","idempotencyKey":"same-key","destination":{"accountNumber":"NPY22222242"}}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), "idempotency key was already used") {
		t.Fatalf("idempotency conflict response = %d %s", response.Code, response.Body.String())
	}
}
