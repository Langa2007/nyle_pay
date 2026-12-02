package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

type centralizedExchangeTestService struct {
	linkCalls int
	userID    int64
	exchange  string
	apiKey    string
	apiSecret string
	balances  map[string]decimal.Decimal
}

func (f *centralizedExchangeTestService) LinkAccount(
	_ context.Context, userID int64, exchange, apiKey, apiSecret string,
) error {
	f.linkCalls++
	f.userID, f.exchange, f.apiKey, f.apiSecret = userID, exchange, apiKey, apiSecret
	return nil
}

func (f *centralizedExchangeTestService) AggregatedBalances(
	context.Context, int64,
) (map[string]decimal.Decimal, error) {
	return f.balances, nil
}

func TestJavaCompatibleCEXLinkAndBalancesRoutes(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 42, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE",
	}}
	server, token := paymentRailsTestServer(t, backend)
	service := &centralizedExchangeTestService{balances: map[string]decimal.Decimal{
		"USDT": decimal.RequireFromString("12.5"),
		"BTC":  decimal.RequireFromString("0.01"),
	}}
	server.ConfigurePaymentRailServices(nil, service, "")

	request := httptest.NewRequest(http.MethodPost, "/api/cex/link", strings.NewReader(
		`{"userId":42,"exchangeName":"BINANCE","apiKey":"test-api-key","apiSecret":"test-api-secret"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || service.linkCalls != 1 || service.userID != 42 ||
		service.exchange != "BINANCE" || service.apiKey != "test-api-key" ||
		service.apiSecret != "test-api-secret" {
		t.Fatalf("link response = %d %s; service = %#v", response.Code, response.Body.String(), service)
	}
	var linkResult map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &linkResult); err != nil {
		t.Fatal(err)
	}
	if linkResult["message"] != "BINANCE linked successfully" ||
		strings.Contains(response.Body.String(), service.apiKey) ||
		strings.Contains(response.Body.String(), service.apiSecret) {
		t.Fatalf("link response exposed credentials or returned unexpected message: %s", response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/cex/balances?userId=42", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var balances map[string]decimal.Decimal
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &balances) != nil ||
		!balances["USDT"].Equal(decimal.RequireFromString("12.5")) ||
		!balances["BTC"].Equal(decimal.RequireFromString("0.01")) {
		t.Fatalf("balances response = %d %s; balances = %#v", response.Code, response.Body.String(), balances)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/cex/balances?userId=7", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-user balances status = %d, want forbidden", response.Code)
	}
}

func TestCEXMpesaWithdrawalRouteRemainsExplicitlyDisabled(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 42, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE",
	}}
	server, token := paymentRailsTestServer(t, backend)
	request := httptest.NewRequest(http.MethodPost,
		"/api/cex/withdraw?userId=42&asset=USDT&amount=10&mpesaNumber=254712345678", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable ||
		!strings.Contains(response.Body.String(), "remain disabled") {
		t.Fatalf("CEX M-Pesa withdrawal response = %d %s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost,
		"/api/cex/withdraw?userId=7&asset=USDT&amount=10&mpesaNumber=254712345678", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-user withdrawal status = %d, want forbidden", response.Code)
	}
}
