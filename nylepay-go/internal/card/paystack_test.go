package card

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestPaystackClientInitializeVerifyAndSignature(t *testing.T) {
	var initPayload map[string]any
	var authorization string
	var verifyPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		switch r.URL.EscapedPath() {
		case "/transaction/initialize":
			decoder := json.NewDecoder(r.Body)
			decoder.UseNumber()
			if err := decoder.Decode(&initPayload); err != nil {
				t.Errorf("decode initialization request: %v", err)
			}
			_, _ = io.WriteString(w, `{"status":true,"data":{"authorization_url":"https://checkout.paystack.com/example"}}`)
		case "/transaction/verify/ref%2Fone":
			verifyPath = r.URL.EscapedPath()
			_, _ = io.WriteString(w, `{"status":true,"data":{"status":"success"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewPaystackClient(config.PaystackConfig{
		BaseURL:   server.URL,
		SecretKey: "paystack-test-secret",
		LiveMode:  true,
	}, server.Client())
	result, err := client.InitializeTransaction(context.Background(), PaystackInitializeRequest{
		Email: "customer@example.test", Amount: decimal.RequireFromString("12.34"),
		Currency: "KES", Reference: "NPY-PS-1234", CallbackURL: "https://nylepay.example/return",
	})
	if err != nil || result["status"] != true {
		t.Fatalf("initialize result=%#v err=%v", result, err)
	}
	if authorization != "Bearer paystack-test-secret" ||
		initPayload["amount"] != json.Number("1234") ||
		initPayload["reference"] != "NPY-PS-1234" ||
		initPayload["callback_url"] != "https://nylepay.example/return" {
		t.Fatalf("authorization=%q init payload=%#v", authorization, initPayload)
	}
	if _, err := client.VerifyTransaction(context.Background(), "ref/one"); err != nil {
		t.Fatal(err)
	}
	if verifyPath != "/transaction/verify/ref%2Fone" {
		t.Fatalf("verify path=%q", verifyPath)
	}

	rawBody := []byte(`{"event":"charge.success"}`)
	mac := hmac.New(sha512.New, []byte("paystack-test-secret"))
	_, _ = mac.Write(rawBody)
	signature := hex.EncodeToString(mac.Sum(nil))
	if !client.VerifyWebhookSignature(rawBody, signature) {
		t.Fatal("valid Paystack signature rejected")
	}
	if client.VerifyWebhookSignature(append(rawBody, ' '), signature) {
		t.Fatal("signature accepted for altered body")
	}
}

func TestPaystackSandboxAndMinorUnitValidation(t *testing.T) {
	client := NewPaystackClient(config.PaystackConfig{}, nil)
	result, err := client.InitializeTransaction(context.Background(), PaystackInitializeRequest{
		Email: "customer@example.test", Amount: decimal.NewFromInt(1),
		Currency: "KES", Reference: "NPY-PS-SANDBOX",
	})
	if err != nil || result["status"] != true {
		t.Fatalf("sandbox initialize result=%#v err=%v", result, err)
	}
	if _, err := client.InitializeTransaction(context.Background(), PaystackInitializeRequest{
		Email: "customer@example.test", Amount: decimal.RequireFromString("1.001"),
		Currency: "KES", Reference: "NPY-PS-INVALID",
	}); err == nil {
		t.Fatal("amount with fractional minor unit was accepted")
	}
}
