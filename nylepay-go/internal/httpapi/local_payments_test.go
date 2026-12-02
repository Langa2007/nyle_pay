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
	"github.com/shopspring/decimal"
)

type localPaymentTestBackend struct {
	*fakeBackend
	intent          store.LocalMpesaPaymentIntent
	reserveCalls    int
	updateCalls     int
	failureCalls    int
	reserveErr      error
	updateErr       error
	failureErr      error
	callbackRefs    []string
	callbackTimeout bool
	callbackCode    string
}

func (f *localPaymentTestBackend) ReserveLocalMpesaPayment(
	_ context.Context,
	input store.LocalMpesaPaymentIntent,
) (store.LocalMpesaPaymentReservation, error) {
	f.reserveCalls++
	f.intent = input
	if f.reserveErr != nil {
		return store.LocalMpesaPaymentReservation{}, f.reserveErr
	}
	f.transaction = models.Transaction{
		ID:              123,
		UserID:          input.UserID,
		Type:            "LOCAL_PAYMENT",
		Provider:        "MPESA_" + input.PaymentType,
		Amount:          input.Amount,
		Currency:        "KSH",
		Status:          "PENDING",
		ExternalID:      "LOCAL_123",
		TransactionCode: "LPM-12345678",
	}
	return store.LocalMpesaPaymentReservation{Transaction: f.transaction}, nil
}

func (f *localPaymentTestBackend) UpdateLocalMpesaPaymentProviderResponse(
	_ context.Context,
	_ int64,
	response map[string]any,
) (models.Transaction, error) {
	f.updateCalls++
	if f.updateErr != nil {
		return models.Transaction{}, f.updateErr
	}
	if reference := mpesaString(response["ConversationID"]); reference != "" {
		f.transaction.ExternalID = reference
	}
	return f.transaction, nil
}

func (f *localPaymentTestBackend) FailLocalMpesaPaymentInitiation(
	_ context.Context,
	_ int64,
	_ map[string]any,
) error {
	f.failureCalls++
	if f.failureErr != nil {
		return f.failureErr
	}
	f.transaction.Status = "FAILED"
	return nil
}

func (f *localPaymentTestBackend) ProcessLocalMpesaPaymentCallback(
	_ context.Context,
	references []string,
	timeout bool,
	resultCode string,
	_ map[string]any,
) (bool, error) {
	f.callbackRefs = references
	f.callbackTimeout = timeout
	f.callbackCode = resultCode
	if f.transaction.ExternalID != "" && containsString(references, f.transaction.ExternalID) {
		return true, nil
	}
	return false, store.ErrNotFound
}

type localPaymentTestProvider struct {
	b2bCommand   string
	b2bRecipient string
	b2bAccount   string
	b2bAmount    decimal.Decimal
	b2bRemarks   string
	b2bResponse  map[string]any
	b2bError     error
	b2cPhone     string
	b2cAmount    decimal.Decimal
	b2cRemarks   string
	b2cResponse  map[string]any
	b2cError     error
}

func (*localPaymentTestProvider) InitiateSTKPush(context.Context, string, decimal.Decimal, string) (map[string]any, error) {
	return nil, errors.New("unexpected STK call")
}

func (*localPaymentTestProvider) CheckSTKStatus(context.Context, string) (map[string]any, error) {
	return nil, errors.New("unexpected STK status call")
}

func (f *localPaymentTestProvider) InitiateB2B(
	_ context.Context,
	commandID, recipient, accountReference string,
	amount decimal.Decimal,
	remarks string,
) (map[string]any, error) {
	f.b2bCommand, f.b2bRecipient, f.b2bAccount = commandID, recipient, accountReference
	f.b2bAmount, f.b2bRemarks = amount, remarks
	return f.b2bResponse, f.b2bError
}

func (f *localPaymentTestProvider) InitiateB2C(
	_ context.Context,
	phone string,
	amount decimal.Decimal,
	remarks string,
) (map[string]any, error) {
	f.b2cPhone, f.b2cAmount, f.b2cRemarks = phone, amount, remarks
	return f.b2cResponse, f.b2cError
}

func (*localPaymentTestProvider) VerifyB2CCallbackToken(token string) bool {
	return token == "local-payment-callback-secret-with-32-bytes"
}

func TestLocalMpesaTillReservesWalletAndUsesB2B(t *testing.T) {
	backend := &localPaymentTestBackend{fakeBackend: &fakeBackend{
		user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
	}}
	provider := &localPaymentTestProvider{
		b2bResponse: map[string]any{
			"ResponseCode": "0", "ConversationID": "conv-till-1",
		},
	}
	server, token := localPaymentTestServer(t, backend, provider)
	response := localPaymentRequest(t, server, token, "/api/payments/local/till",
		`{"userId":1,"paymentType":"TILL","amount":101,"tillNumber":"123456","description":"lunch"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body)
	}
	if backend.reserveCalls != 1 || backend.intent.PaymentType != "TILL" ||
		backend.intent.Destination != "123456" || backend.intent.Amount.String() != "101" {
		t.Fatalf("unexpected wallet reservation: %#v", backend)
	}
	if provider.b2bCommand != "BusinessBuyGoods" || provider.b2bRecipient != "123456" ||
		!provider.b2bAmount.Equal(decimal.NewFromInt(101)) ||
		!strings.HasPrefix(provider.b2bAccount, "NPY_TILL_") || provider.b2bRemarks != "lunch" {
		t.Fatalf("unexpected M-Pesa B2B request: %#v", provider)
	}
	if backend.updateCalls != 1 || backend.failureCalls != 0 {
		t.Fatalf("provider result persistence calls: update=%d fail=%d", backend.updateCalls, backend.failureCalls)
	}
}

func TestLocalMpesaPochiAndSendNormalizeRecipientPhone(t *testing.T) {
	tests := []struct {
		path          string
		paymentType   string
		wantCommand   string
		wantRecipient string
		wantAccount   string
	}{
		{
			path: "/api/payments/local/pochi", paymentType: "POCHI",
			wantCommand: "BusinessPayBill", wantRecipient: "440000", wantAccount: "254712345678",
		},
		{
			path: "/api/payments/local/send", paymentType: "SEND",
			wantRecipient: "254712345678",
		},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			backend := &localPaymentTestBackend{fakeBackend: &fakeBackend{
				user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
			}}
			provider := &localPaymentTestProvider{
				b2bResponse: map[string]any{"ResponseCode": "0", "ConversationID": "conv-1"},
				b2cResponse: map[string]any{"ResponseCode": "0", "ConversationID": "conv-2"},
			}
			server, token := localPaymentTestServer(t, backend, provider)
			body := `{"userId":1,"paymentType":"` + test.paymentType + `","amount":125,"recipientPhone":"0712345678"}`
			response := localPaymentRequest(t, server, token, test.path, body)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", response.Code, response.Body)
			}
			if backend.intent.PaymentType == "" {
				t.Fatal("local payment was not reserved")
			}
			if test.paymentType == "POCHI" {
				if provider.b2bCommand != test.wantCommand || provider.b2bRecipient != test.wantRecipient ||
					provider.b2bAccount != test.wantAccount || backend.intent.Destination != "440000" {
					t.Fatalf("unexpected Pochi request: provider=%#v intent=%#v", provider, backend.intent)
				}
			} else if provider.b2cPhone != test.wantRecipient || backend.intent.Destination != test.wantRecipient {
				t.Fatalf("unexpected Send Money request: provider=%#v intent=%#v", provider, backend.intent)
			}
		})
	}
}

func TestLocalMpesaRejectsSpoofedOwnerAndFractionalB2BAmount(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCalls  int
	}{
		{
			name:       "spoofed owner",
			body:       `{"userId":2,"paymentType":"TILL","amount":10,"tillNumber":"123456"}`,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "fractional B2B amount",
			body:       `{"userId":1,"paymentType":"TILL","amount":10.25,"tillNumber":"123456"}`,
			wantStatus: http.StatusBadRequest,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := &localPaymentTestBackend{fakeBackend: &fakeBackend{
				user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
			}}
			provider := &localPaymentTestProvider{}
			server, token := localPaymentTestServer(t, backend, provider)
			response := localPaymentRequest(t, server, token, "/api/payments/local/till", test.body)
			if response.Code != test.wantStatus || backend.reserveCalls != test.wantCalls {
				t.Fatalf("status=%d reserveCalls=%d, want status=%d reserveCalls=%d",
					response.Code, backend.reserveCalls, test.wantStatus, test.wantCalls)
			}
		})
	}
}

func TestLocalMpesaAmbiguousProviderFailureKeepsReservationPending(t *testing.T) {
	backend := &localPaymentTestBackend{fakeBackend: &fakeBackend{
		user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
	}}
	provider := &localPaymentTestProvider{b2bError: errors.New("network failure")}
	server, token := localPaymentTestServer(t, backend, provider)
	response := localPaymentRequest(t, server, token, "/api/payments/local/paybill",
		`{"userId":1,"paymentType":"PAYBILL","amount":100,"paybillNumber":"123456"}`)
	if response.Code != http.StatusAccepted || backend.reserveCalls != 1 ||
		backend.failureCalls != 0 || backend.updateCalls != 0 {
		t.Fatalf("status=%d reserve=%d failure=%d update=%d: %s",
			response.Code, backend.reserveCalls, backend.failureCalls, backend.updateCalls, response.Body)
	}
}

func TestLocalMpesaB2BCallbackCompletesLocalPaymentFlow(t *testing.T) {
	backend := &localPaymentTestBackend{fakeBackend: &fakeBackend{
		user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
	}}
	provider := &localPaymentTestProvider{
		b2bResponse: map[string]any{"ResponseCode": "0", "ConversationID": "conv-paybill"},
	}
	server, token := localPaymentTestServer(t, backend, provider)
	server.ConfigurePaymentWebhookSecrets("local-payment-callback-secret-with-32-bytes", "")
	initiation := localPaymentRequest(t, server, token, "/api/payments/local/paybill",
		`{"userId":1,"paymentType":"PAYBILL","amount":100,"paybillNumber":"123456","accountNumber":"INV-1"}`)
	if initiation.Code != http.StatusOK {
		t.Fatalf("initiation status = %d: %s", initiation.Code, initiation.Body)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa/b2b", strings.NewReader(
		`{"Result":{"ResultCode":0,"ConversationID":"conv-paybill","OriginatorConversationID":"orig-paybill"}}`,
	))
	request.Header.Set("X-Mpesa-Webhook-Secret", "local-payment-callback-secret-with-32-bytes")
	callback := httptest.NewRecorder()
	server.Handler().ServeHTTP(callback, request)
	if callback.Code != http.StatusOK || backend.callbackCode != "0" ||
		backend.callbackTimeout || !containsString(backend.callbackRefs, "conv-paybill") {
		t.Fatalf("callback status=%d refs=%v code=%q timeout=%t: %s",
			callback.Code, backend.callbackRefs, backend.callbackCode, backend.callbackTimeout, callback.Body)
	}
}

func localPaymentTestServer(
	t *testing.T,
	backend *localPaymentTestBackend,
	provider MpesaProvider,
) (*Server, string) {
	t.Helper()
	const secret = "test-secret-with-32-bytes-long-enough"
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return NewWithMpesa(backend, secret, time.Hour, provider), token
}

func localPaymentRequest(
	t *testing.T,
	server *Server,
	token, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
