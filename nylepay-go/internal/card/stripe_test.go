package card

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

func TestStripeClientCreatesPaymentIntentWithIdempotency(t *testing.T) {
	var payload url.Values
	var authorization, idempotencyKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		idempotencyKey = r.Header.Get("Idempotency-Key")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read Stripe request: %v", err)
		}
		payload, err = url.ParseQuery(string(body))
		if err != nil {
			t.Errorf("parse Stripe form: %v", err)
		}
		_, _ = io.WriteString(w, `{"id":"pi_123","client_secret":"pi_123_secret","status":"requires_payment_method"}`)
	}))
	defer server.Close()

	client := NewStripeClient(config.StripeConfig{
		BaseURL:   server.URL,
		SecretKey: "stripe-test-secret",
		LiveMode:  true,
	}, server.Client())
	result, err := client.CreatePaymentIntent(
		context.Background(), 1234, "USD", "NylePay Wallet Top-up", "NPY-STR-7-123",
	)
	if err != nil || result["id"] != "pi_123" {
		t.Fatalf("intent result=%#v err=%v", result, err)
	}
	if authorization != "Bearer stripe-test-secret" || idempotencyKey != "NPY-STR-7-123" ||
		payload.Get("amount") != "1234" || payload.Get("currency") != "usd" ||
		payload.Get("payment_method_types[0]") != "card" ||
		payload.Get("metadata[idempotency_key]") != idempotencyKey {
		t.Fatalf("authorization=%q idempotency=%q payload=%#v",
			authorization, idempotencyKey, payload)
	}
}

func TestStripeWebhookVerifiesSignatureAndTimestamp(t *testing.T) {
	payload := `{"type":"payment_intent.succeeded","data":{"object":{"id":"pi_123","amount":1234,"currency":"usd"}}}`
	secret := "whsec-test-secret"
	now := time.Now()
	signature := stripeTestSignature(secret, payload, now.Unix())
	client := NewStripeClient(config.StripeConfig{WebhookSecret: secret}, nil)
	event, err := client.VerifyWebhook(payload, signature)
	if err != nil || event.Type != "payment_intent.succeeded" ||
		event.ObjectID != "pi_123" || event.Amount != 1234 || event.Currency != "usd" {
		t.Fatalf("event=%+v err=%v", event, err)
	}
	if _, err := client.VerifyWebhook(payload+" ", signature); err == nil {
		t.Fatal("Stripe signature accepted for altered body")
	}
	stale := stripeTestSignature(secret, payload, now.Add(-10*time.Minute).Unix())
	if _, err := client.VerifyWebhook(payload, stale); err == nil {
		t.Fatal("stale Stripe signature accepted")
	}
}

func stripeTestSignature(secret, payload string, timestamp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", timestamp, payload)
	return "t=" + strconv.FormatInt(timestamp, 10) + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func TestProviderURLRejectsNonLoopbackHTTP(t *testing.T) {
	if _, err := providerURL("http://payments.example", "/v1/payment_intents"); err == nil {
		t.Fatal("non-loopback HTTP provider URL accepted")
	}
	if _, err := providerURL("https://user:pass@payments.example", "/v1/payment_intents"); err == nil {
		t.Fatal("provider URL with user info accepted")
	}
	if _, err := providerURL("http://127.0.0.1:1234", "/v1/payment_intents"); err != nil {
		t.Fatalf("loopback HTTP URL rejected: %v", err)
	}
}
