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
	"github.com/shopspring/decimal"
)

type paymentRailsTestBackend struct {
	*fakeBackend
	reversalCalls int
	reversalUser  int64
	reversalID    int64
	callbackCalls int
	callbackRefs  []string
	callbackType  string
	callbackOK    bool
	convertCalls  int
	convertUser   int64
	convertFrom   string
	convertTo     string
	convertAmount decimal.Decimal
	convertRate   decimal.Decimal
}

func (f *paymentRailsTestBackend) RequestTransferReversal(
	_ context.Context, userID, transactionID int64, reason, _ string,
) (map[string]any, error) {
	f.reversalCalls++
	f.reversalUser, f.reversalID = userID, transactionID
	return map[string]any{"transactionId": transactionID, "status": "REQUESTED", "reason": reason}, nil
}

func (f *paymentRailsTestBackend) ProcessPaymentRailCallback(
	_ context.Context, references []string, provider string, _ bool, _ map[string]any,
) (bool, error) {
	f.callbackCalls++
	f.callbackRefs, f.callbackType = references, provider
	return f.callbackOK, nil
}

func (f *paymentRailsTestBackend) Convert(
	_ context.Context, userID int64, fromCurrency, toCurrency string, amount, rate decimal.Decimal,
) (decimal.Decimal, decimal.Decimal, error) {
	f.convertCalls++
	f.convertUser, f.convertFrom, f.convertTo = userID, fromCurrency, toCurrency
	f.convertAmount, f.convertRate = amount, rate
	converted := amount.Mul(rate)
	return converted.Sub(converted.Mul(decimal.RequireFromString("0.01"))), rate, nil
}

func paymentRailsTestServer(t *testing.T, backend Backend) (*Server, string) {
	t.Helper()
	const secret = "test-secret-with-32-bytes-long-enough"
	user, err := backend.UserByEmail(context.Background(), "ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.Issue([]byte(secret), user.Email, user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return New(backend, secret, time.Hour), token
}

func TestPaymentTransferAndConversionEnforceAuthenticatedOwner(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		body       string
		wantStatus int
	}{
		{
			name:       "transfer rejects spoofed sender",
			path:       "/api/payments/transfer",
			body:       `{"fromUserId":2,"toIdentifier":"1","amount":10,"currency":"KSH"}`,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "conversion rejects spoofed user",
			path:       "/api/payments/convert",
			body:       `{"userId":2,"fromCurrency":"USD","toCurrency":"KSH","amount":10}`,
			wantStatus: http.StatusForbidden,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
			server, token := paymentRailsTestServer(t, backend)
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
		})
	}
}

func TestPaymentTransferResolvesRecipientAndMovesRequestedAmount(t *testing.T) {
	backend := &fakeBackend{
		user:        models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
		fromBalance: decimal.NewFromInt(90),
		toBalance:   decimal.NewFromInt(10),
	}
	server, token := paymentRailsTestServer(t, backend)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/transfer", strings.NewReader(
		`{"fromUserId":1,"toIdentifier":"1","amount":10,"currency":"ksh","description":"test"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if !backend.lastTransfer.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("transfer amount = %s, want 10", backend.lastTransfer)
	}
}

func TestPaymentConversionUsesJavaRatesAndFee(t *testing.T) {
	backend := &paymentRailsTestBackend{
		fakeBackend: &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}},
	}
	server, token := paymentRailsTestServer(t, backend)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/convert", strings.NewReader(
		`{"userId":1,"fromCurrency":"eth","toCurrency":"btc","amount":3}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if backend.convertCalls != 1 || backend.convertUser != 1 ||
		backend.convertFrom != "ETH" || backend.convertTo != "BTC" ||
		!backend.convertAmount.Equal(decimal.NewFromInt(3)) ||
		!backend.convertRate.Equal(decimal.RequireFromString("0.067")) {
		t.Fatalf("unexpected conversion call: %#v", backend)
	}
	var responseBody struct {
		Data struct {
			FinalAmount decimal.Decimal `json:"finalAmount"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &responseBody); err != nil {
		t.Fatal(err)
	}
	if !responseBody.Data.FinalAmount.Equal(decimal.RequireFromString("0.19899")) {
		t.Fatalf("final amount = %s, want 0.19899", responseBody.Data.FinalAmount)
	}
}

func TestPaymentReversalUsesAuthenticatedSender(t *testing.T) {
	backend := &paymentRailsTestBackend{
		fakeBackend: &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}},
	}
	server, token := paymentRailsTestServer(t, backend)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/transactions/42/reversal-requests", strings.NewReader(
		`{"senderUserId":2,"reason":"wrong recipient"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || backend.reversalCalls != 0 {
		t.Fatalf("status=%d calls=%d, expected forbidden without store call", response.Code, backend.reversalCalls)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/payments/transactions/42/reversal-requests", strings.NewReader(
		`{"senderUserId":1,"reason":"wrong recipient","contactPhone":"254700000000"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.reversalCalls != 1 ||
		backend.reversalUser != 1 || backend.reversalID != 42 {
		t.Fatalf("status=%d calls=%d user=%d transaction=%d, expected owned reversal request",
			response.Code, backend.reversalCalls, backend.reversalUser, backend.reversalID)
	}
}

func TestPaymentWebhooksRequireConfiguredSecrets(t *testing.T) {
	backend := &paymentRailsTestBackend{fakeBackend: &fakeBackend{}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	for _, test := range []struct {
		path   string
		header string
		body   string
	}{
		{
			path:   "/api/payments/webhook/mpesa/b2b",
			header: "X-Mpesa-Webhook-Secret",
			body:   `{"ConversationID":"conv-1","ResultCode":0}`,
		},
		{
			path:   "/api/payments/webhook/bank",
			header: "X-Verif-Hash",
			body:   `{"data":{"tx_ref":"ref-1","status":"successful"}}`,
		},
	} {
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		request.Header.Set(test.header, "secret")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusServiceUnavailable {
			t.Errorf("%s status = %d, want 503: %s", test.path, response.Code, response.Body.String())
		}
	}
}

func TestPaymentWebhooksValidateAndProcessConfiguredCallback(t *testing.T) {
	backend := &paymentRailsTestBackend{
		fakeBackend: &fakeBackend{},
		callbackOK:  true,
	}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	server.ConfigurePaymentWebhookSecrets("mpesa-secret", "bank-secret")
	tests := []struct {
		path       string
		header     string
		secret     string
		body       string
		wantKind   string
		wantRef    string
		wantStatus int
	}{
		{
			path:       "/api/payments/webhook/mpesa/b2b?token=mpesa-secret",
			header:     "X-Mpesa-Webhook-Secret",
			secret:     "mpesa-secret",
			body:       `{"ConversationID":"conv-1","OriginatorConversationID":"orig-1","ResultCode":0}`,
			wantKind:   "MPESA_B2B",
			wantRef:    "conv-1",
			wantStatus: http.StatusOK,
		},
		{
			path:       "/api/payments/webhook/bank",
			header:     "X-Verif-Hash",
			secret:     "bank-secret",
			body:       `{"data":{"tx_ref":"ref-1","status":"successful"}}`,
			wantKind:   "BANK",
			wantRef:    "ref-1",
			wantStatus: http.StatusOK,
		},
	}
	for _, test := range tests {
		callsBefore := backend.callbackCalls
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		request.Header.Set(test.header, "wrong-secret")
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized || backend.callbackCalls != callsBefore {
			t.Errorf("%s invalid signature status = %d, callback calls = %d, want 401/no processing: %s",
				test.path, response.Code, backend.callbackCalls, response.Body.String())
			continue
		}
		request = httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		if test.header != "" {
			request.Header.Set(test.header, test.secret)
		}
		response = httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != test.wantStatus {
			t.Errorf("%s status = %d, want %d: %s", test.path, response.Code, test.wantStatus, response.Body.String())
		}
		if backend.callbackType != test.wantKind || len(backend.callbackRefs) == 0 ||
			backend.callbackRefs[0] != test.wantRef {
			t.Errorf("%s callback = kind %q refs %#v, want %q/%q",
				test.path, backend.callbackType, backend.callbackRefs, test.wantKind, test.wantRef)
		}
	}
	if backend.callbackCalls != len(tests) {
		t.Fatalf("callback calls = %d, want %d", backend.callbackCalls, len(tests))
	}
}

func TestPaymentProviderRoutesFailExplicitlyWhenUnavailable(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server, token := paymentRailsTestServer(t, backend)
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/payments/bank/link", `{"userId":1,"bankCode":"001","accountNumber":"123"}`},
		{http.MethodPost, "/api/payments/bank/route-to-mpesa", `{"userId":1,"bankCode":"001","accountNumber":"123","amount":10,"mpesaNumber":"254700000000"}`},
		{http.MethodPost, "/api/payments/visa/send", `{"userId":1}`},
		{http.MethodPost, "/api/payments/cex/connect", `{"userId":1,"exchange":"BINANCE","apiKey":"key","apiSecret":"secret"}`},
		{http.MethodGet, "/api/payments/cex/1/balances", ""},
		{http.MethodPost, "/api/payments/cex/withdraw", `{"userId":1,"asset":"USDT","amount":1,"mpesaNumber":"254700000000"}`},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s status = %d, want 503: %s", test.method, test.path, response.Code, response.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err == nil &&
			(payload["success"] != false || payload["message"] == nil) {
			t.Errorf("%s %s did not return an explicit error", test.method, test.path)
		}
	}
}
