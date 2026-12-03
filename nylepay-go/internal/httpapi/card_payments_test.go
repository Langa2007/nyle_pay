package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/card"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type cardPaymentTestBackend struct {
	*fakeBackend
	pendingInput      store.CardPaymentIntent
	pendingCalls      int
	paystackReference string
	paystackAmount    decimal.Decimal
	paystackCurrency  string
	paystackCalls     int
	stripeIntentID    string
	stripeAmount      int64
	stripeCurrency    string
	stripeCalls       int
}

func (f *cardPaymentTestBackend) CreatePendingCardDeposit(
	_ context.Context,
	input store.CardPaymentIntent,
) (models.Transaction, error) {
	f.pendingCalls++
	f.pendingInput = input
	return models.Transaction{ID: 73, UserID: input.UserID, ExternalID: input.ExternalID}, nil
}

func (f *cardPaymentTestBackend) ProcessPaystackPaymentSuccess(
	_ context.Context,
	reference string,
	amount decimal.Decimal,
	currency string,
) (bool, error) {
	f.paystackCalls++
	f.paystackReference, f.paystackAmount, f.paystackCurrency = reference, amount, currency
	return true, nil
}

func (f *cardPaymentTestBackend) ProcessStripePaymentSuccess(
	_ context.Context,
	intentID string,
	amount int64,
	currency string,
) (bool, error) {
	f.stripeCalls++
	f.stripeIntentID, f.stripeAmount, f.stripeCurrency = intentID, amount, currency
	return true, nil
}

func TestCardDepositRoutesCreatePendingTransactionsAndApplyAMLThreshold(t *testing.T) {
	backend, server, token := newCardPaymentHTTPTest(t)

	paystack := cardJSONRequest(t, server, token, "/api/card/paystack/initiate",
		`{"amount":12.34,"currency":"KES","email":"payer@example.test"}`)
	if paystack.Code != http.StatusOK {
		t.Fatalf("Paystack status=%d body=%s", paystack.Code, paystack.Body.String())
	}
	var paystackResult map[string]any
	if err := json.Unmarshal(paystack.Body.Bytes(), &paystackResult); err != nil {
		t.Fatal(err)
	}
	if paystackResult["provider"] != "PAYSTACK" || paystackResult["transactionId"] != float64(73) ||
		paystackResult["reference"] == "" || paystackResult["paystackData"] == nil {
		t.Fatalf("Paystack response=%#v", paystackResult)
	}
	if backend.pendingCalls != 1 || backend.pendingInput.UserID != backend.user.ID ||
		backend.pendingInput.Provider != "PAYSTACK" ||
		!backend.pendingInput.Amount.Equal(decimal.RequireFromString("12.34")) ||
		backend.pendingInput.Currency != "KES" {
		t.Fatalf("Paystack pending input=%+v calls=%d", backend.pendingInput, backend.pendingCalls)
	}

	stripe := cardJSONRequest(t, server, token, "/api/card/stripe/initiate",
		`{"amount":9.99}`)
	if stripe.Code != http.StatusOK {
		t.Fatalf("Stripe status=%d body=%s", stripe.Code, stripe.Body.String())
	}
	var stripeResult map[string]any
	if err := json.Unmarshal(stripe.Body.Bytes(), &stripeResult); err != nil {
		t.Fatal(err)
	}
	if stripeResult["provider"] != "STRIPE" || stripeResult["clientSecret"] == "" ||
		stripeResult["paymentIntentId"] == "" || stripeResult["transactionId"] != float64(73) {
		t.Fatalf("Stripe response=%#v", stripeResult)
	}
	if backend.pendingCalls != 2 || backend.pendingInput.Provider != "STRIPE" ||
		backend.pendingInput.Currency != "USD" {
		t.Fatalf("Stripe pending input=%+v calls=%d", backend.pendingInput, backend.pendingCalls)
	}

	blocked := cardJSONRequest(t, server, token, "/api/card/paystack/initiate",
		`{"amount":1000000,"currency":"KES"}`)
	if blocked.Code != http.StatusForbidden || backend.pendingCalls != 2 {
		t.Fatalf("AML response=%d %s; pending calls=%d", blocked.Code, blocked.Body.String(), backend.pendingCalls)
	}
}

func TestCardWebhooksVerifySignaturesAndProcessSuccessEvents(t *testing.T) {
	backend, server, token := newCardPaymentHTTPTest(t)

	paystackPayload := `{"event":"charge.success","data":{"reference":"NPY-PS-1234","amount":123450,"currency":"KES"}}`
	paystackRequest := httptest.NewRequest(http.MethodPost, "/api/card/webhook/paystack", strings.NewReader(paystackPayload))
	paystackRequest.Header.Set("x-paystack-signature", paystackTestSignature("paystack-test-secret", []byte(paystackPayload)))
	paystackResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(paystackResponse, paystackRequest)
	if paystackResponse.Code != http.StatusOK || paystackResponse.Body.String() != "OK" {
		t.Fatalf("Paystack webhook status=%d body=%s", paystackResponse.Code, paystackResponse.Body.String())
	}
	if backend.paystackCalls != 1 || backend.paystackReference != "NPY-PS-1234" ||
		!backend.paystackAmount.Equal(decimal.RequireFromString("1234.5")) ||
		backend.paystackCurrency != "KES" {
		t.Fatalf("Paystack callback reference=%q amount=%s currency=%q calls=%d",
			backend.paystackReference, backend.paystackAmount, backend.paystackCurrency, backend.paystackCalls)
	}

	stripePayload := `{"type":"payment_intent.succeeded","data":{"object":{"id":"pi_1234","amount":1999,"currency":"usd"}}}`
	stripeRequest := httptest.NewRequest(http.MethodPost, "/api/card/webhook/stripe", strings.NewReader(stripePayload))
	stripeRequest.Header.Set("Stripe-Signature", stripeTestSignature("stripe-test-secret", stripePayload, time.Now().Unix()))
	stripeResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(stripeResponse, stripeRequest)
	if stripeResponse.Code != http.StatusOK || stripeResponse.Body.String() != "OK" {
		t.Fatalf("Stripe webhook status=%d body=%s", stripeResponse.Code, stripeResponse.Body.String())
	}
	if backend.stripeCalls != 1 || backend.stripeIntentID != "pi_1234" ||
		backend.stripeAmount != 1999 || backend.stripeCurrency != "usd" {
		t.Fatalf("Stripe callback id=%q amount=%d currency=%q calls=%d",
			backend.stripeIntentID, backend.stripeAmount, backend.stripeCurrency, backend.stripeCalls)
	}

	invalid := httptest.NewRequest(http.MethodPost, "/api/card/webhook/paystack", strings.NewReader(paystackPayload))
	invalid.Header.Set("x-paystack-signature", "invalid")
	invalidResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(invalidResponse, invalid)
	if invalidResponse.Code != http.StatusUnauthorized || backend.paystackCalls != 1 {
		t.Fatalf("invalid signature response=%d calls=%d", invalidResponse.Code, backend.paystackCalls)
	}

	unauthenticated := httptest.NewRequest(
		http.MethodPost, "/api/card/paystack/initiate", strings.NewReader(`{"amount":1}`),
	)
	unauthenticatedResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("card initiation without JWT status=%d", unauthenticatedResponse.Code)
	}

	verify := httptest.NewRequest(http.MethodGet, "/api/card/paystack/verify/NPY-PS-1234", nil)
	verify.Header.Set("Authorization", "Bearer "+token)
	verifyResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(verifyResponse, verify)
	if verifyResponse.Code != http.StatusOK {
		t.Fatalf("Paystack verify status=%d body=%s", verifyResponse.Code, verifyResponse.Body.String())
	}
}

func newCardPaymentHTTPTest(t *testing.T) (*cardPaymentTestBackend, *Server, string) {
	t.Helper()
	const jwtSecret = "card-payments-test-jwt-secret-at-least-32-bytes"
	base := &fakeBackend{user: models.User{
		ID: 19, Email: "card-user@example.test", FullName: "Card User", Role: "USER",
	}}
	backend := &cardPaymentTestBackend{fakeBackend: base}
	server := New(backend, jwtSecret, time.Hour)
	server.ConfigureCardPaymentServices(
		card.NewPaystackClient(config.PaystackConfig{SecretKey: "paystack-test-secret"}, nil),
		card.NewStripeClient(config.StripeConfig{WebhookSecret: "stripe-test-secret"}, nil),
	)
	token, err := auth.Issue([]byte(jwtSecret), base.user.Email, base.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return backend, server, token
}

func cardJSONRequest(t *testing.T, server *Server, token, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func paystackTestSignature(secret string, raw []byte) string {
	mac := hmac.New(sha512.New, []byte(secret))
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func stripeTestSignature(secret, payload string, timestamp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", timestamp, payload)
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}
