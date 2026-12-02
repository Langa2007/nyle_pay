package mpesa

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestInitiateSTKPushAndCheckStatus(t *testing.T) {
	var tokenRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/v1/generate":
			tokenRequests++
			username, password, ok := r.BasicAuth()
			if !ok || username != "consumer-key" || password != "consumer-secret" {
				t.Errorf("unexpected OAuth credentials: %q %q", username, password)
			}
			if r.URL.Query().Get("grant_type") != "client_credentials" {
				t.Errorf("unexpected grant type: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
		case "/mpesa/stkpush/v1/processrequest":
			assertBearerAndJSON(t, r)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["Amount"] != float64(123) || body["PartyA"] != "254712345678" ||
				body["PhoneNumber"] != "254712345678" || body["PartyB"] != "174379" ||
				body["TransactionType"] != "CustomerPayBillOnline" ||
				body["CallBackURL"] != "https://payments.example.test/api/payments/webhook/mpesa" ||
				body["AccountReference"] != "DEPOSIT_123" || body["TransactionDesc"] != "NylePay Deposit" {
				t.Errorf("unexpected STK request body: %#v", body)
			}
			timestamp, ok := body["Timestamp"].(string)
			if !ok || !regexp.MustCompile(`^\d{14}$`).MatchString(timestamp) {
				t.Errorf("invalid timestamp: %#v", body["Timestamp"])
			}
			expectedPassword := base64.StdEncoding.EncodeToString([]byte("174379passkey" + timestamp))
			if body["Password"] != expectedPassword {
				t.Errorf("password is not derived from shortcode, passkey, and timestamp")
			}
			_, _ = w.Write([]byte(`{"ResponseCode":"0","CheckoutRequestID":"ws_CO_123"}`))
		case "/mpesa/stkpushquery/v1/query":
			assertBearerAndJSON(t, r)
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["CheckoutRequestID"] != "ws_CO_123" || body["BusinessShortCode"] != "174379" {
				t.Errorf("unexpected status query: %#v", body)
			}
			_, _ = w.Write([]byte(`{"CheckoutRequestID":"ws_CO_123","ResultCode":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cfg := testConfig()
	cfg.BaseURL = server.URL
	client := NewClient(cfg, server.Client(), "")
	stkResponse, err := client.InitiateSTKPush(context.Background(), "0712345678", decimal.RequireFromString("123.99"), "DEPOSIT_123")
	if err != nil {
		t.Fatal(err)
	}
	if stkResponse["CheckoutRequestID"] != "ws_CO_123" {
		t.Fatalf("unexpected STK response: %#v", stkResponse)
	}
	status, err := client.CheckSTKStatus(context.Background(), "ws_CO_123")
	if err != nil {
		t.Fatal(err)
	}
	if status["CheckoutRequestID"] != "ws_CO_123" || status["ResultCode"] != json.Number("0") {
		t.Fatalf("unexpected status response: %#v", status)
	}
	if tokenRequests != 2 {
		t.Fatalf("expected a fresh OAuth token for each request, got %d", tokenRequests)
	}
}

func TestInitiateSTKPushRejectsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v1/generate" {
			_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
			return
		}
		http.Error(w, "provider error", http.StatusUnauthorized)
	}))
	defer server.Close()
	client := NewClient(testConfig(), server.Client(), server.URL)
	if _, err := client.InitiateSTKPush(context.Background(), "254712345678", decimal.NewFromInt(10), "ref"); err == nil {
		t.Fatal("expected provider HTTP error")
	}
}

func TestInitiateSTKPushRequiresHTTPSForRemoteBaseURL(t *testing.T) {
	cfg := testConfig()
	cfg.BaseURL = "http://provider.example.test"
	client := NewClient(cfg, nil, "")
	if _, err := client.InitiateSTKPush(
		context.Background(),
		"254712345678",
		decimal.NewFromInt(10),
		"ref",
	); err == nil || err.Error() != "M-Pesa API base URL must use HTTPS" {
		t.Fatalf("expected HTTPS validation error, got %v", err)
	}
}

func TestOAuthTransportErrorDoesNotExposeConfiguredBaseURL(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	baseURL := server.URL
	server.Close()

	cfg := testConfig()
	cfg.BaseURL = baseURL
	client := NewClient(cfg, server.Client(), "")
	_, err := client.accessToken(context.Background())
	if err == nil {
		t.Fatal("expected OAuth transport error")
	}
	if strings.Contains(err.Error(), baseURL) {
		t.Fatalf("OAuth error exposed configured base URL: %v", err)
	}
}

func TestInitiateB2CUsesConfiguredPayloadAndReturnsProviderIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v1/generate" {
			_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
			return
		}
		if r.URL.Path != "/mpesa/b2c/v1/paymentrequest" {
			http.NotFound(w, r)
			return
		}
		assertBearerAndJSON(t, r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		expected := map[string]any{
			"InitiatorName":      "nylepay",
			"SecurityCredential": "encoded-credential",
			"CommandID":          "BusinessPayment",
			"Amount":             "125.50",
			"PartyA":             "174379",
			"PartyB":             "254712345678",
			"Remarks":            "NylePay Withdrawal",
			"QueueTimeOutURL":    "https://payments.example.test/api/payments/webhook/mpesa/timeout?token=callback-secret-with-at-least-32-bytes",
			"ResultURL":          "https://payments.example.test/api/payments/webhook/mpesa/result?token=callback-secret-with-at-least-32-bytes",
			"Occasion":           "NylePay Withdrawal",
		}
		for key, value := range expected {
			if body[key] != value {
				t.Errorf("B2C field %s = %#v, want %#v", key, body[key], value)
			}
		}
		_, _ = w.Write([]byte(`{"ResponseCode":"0","ConversationID":"AG_123","OriginatorConversationID":"AG_ORIG_123"}`))
	}))
	defer server.Close()

	client := NewClient(testB2CConfig(), server.Client(), server.URL)
	result, err := client.InitiateB2C(
		context.Background(),
		"0712345678",
		decimal.RequireFromString("125.50"),
		"NylePay Withdrawal",
	)
	if err != nil {
		t.Fatal(err)
	}
	if result["ResponseCode"] != "0" || result["ConversationID"] != "AG_123" ||
		result["OriginatorConversationID"] != "AG_ORIG_123" || result["transactionType"] != "B2C" ||
		result["timestamp"] == "" {
		t.Fatalf("unexpected B2C result: %#v", result)
	}
	if !client.VerifyB2CCallbackToken("callback-secret-with-at-least-32-bytes") ||
		client.VerifyB2CCallbackToken("wrong") {
		t.Fatal("B2C callback token validation failed")
	}
}

func TestB2CInitiationFailureClassification(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     int
		wantRefund bool
	}{
		{name: "explicit rejection", status: http.StatusBadRequest, wantRefund: true},
		{name: "provider server error is ambiguous", status: http.StatusInternalServerError, wantRefund: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/v1/generate" {
					_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
					return
				}
				http.Error(w, "provider response", test.status)
			}))
			defer server.Close()
			client := NewClient(testB2CConfig(), server.Client(), server.URL)
			_, err := client.InitiateB2C(context.Background(), "254712345678", decimal.NewFromInt(100), "NylePay Withdrawal")
			if err == nil || IsDefinitiveB2CFailure(err) != test.wantRefund {
				t.Fatalf("error=%v definitive=%t, want definitive=%t", err, IsDefinitiveB2CFailure(err), test.wantRefund)
			}
		})
	}
}

func TestInitiateB2BUsesTillAndPaybillContracts(t *testing.T) {
	tests := []struct {
		commandID string
		recipient string
		account   string
		idType    string
	}{
		{"BusinessBuyGoods", "123456", "NPY_TILL_ABC123", "2"},
		{"BusinessPayBill", "654321", "invoice-17", "4"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v1/generate" {
			_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
			return
		}
		if r.URL.Path != "/mpesa/b2b/v1/paymentrequest" {
			http.NotFound(w, r)
			return
		}
		assertBearerAndJSON(t, r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		for _, test := range tests {
			if body["CommandID"] != test.commandID {
				continue
			}
			if body["Initiator"] != "nylepay" || body["SecurityCredential"] != "encoded-credential" ||
				body["SenderIdentifierType"] != "4" || body["RecieverIdentifierType"] != test.idType ||
				body["Amount"] != float64(250) || body["PartyA"] != "174379" ||
				body["PartyB"] != test.recipient || body["AccountReference"] != test.account ||
				body["Remarks"] != "test payment" ||
				body["QueueTimeOutURL"] != "https://payments.example.test/api/payments/webhook/mpesa/timeout?token=callback-secret-with-at-least-32-bytes" ||
				body["ResultURL"] != "https://payments.example.test/api/payments/webhook/mpesa/b2b?token=callback-secret-with-at-least-32-bytes" {
				t.Errorf("unexpected B2B body for %s: %#v", test.commandID, body)
			}
			_, _ = w.Write([]byte(`{"ResponseCode":"0","ConversationID":"B2B_123","OriginatorConversationID":"B2B_ORIG_123"}`))
			return
		}
		t.Errorf("unexpected B2B command: %#v", body)
	}))
	defer server.Close()

	cfg := testB2CConfig()
	cfg.B2BResultURL = "https://payments.example.test/api/payments/webhook/mpesa/b2b"
	client := NewClient(cfg, server.Client(), server.URL)
	for _, test := range tests {
		result, err := client.InitiateB2B(context.Background(), test.commandID, test.recipient,
			test.account, decimal.NewFromInt(250), "test payment")
		if err != nil {
			t.Fatalf("%s initiation failed: %v", test.commandID, err)
		}
		if result["ResponseCode"] != "0" || result["ConversationID"] != "B2B_123" {
			t.Fatalf("unexpected %s response: %#v", test.commandID, result)
		}
	}
}

func TestB2BInitiationRejectsFractionalAmountsAndClassifiesProviderFailures(t *testing.T) {
	client := NewClient(testB2CConfig(), nil, "https://api.safaricom.example")
	if _, err := client.InitiateB2B(context.Background(), "BusinessPayBill", "123456",
		"ref-1", decimal.RequireFromString("10.25"), "test"); err == nil {
		t.Fatal("fractional B2B amount unexpectedly accepted")
	}

	for _, test := range []struct {
		name       string
		status     int
		wantRefund bool
	}{
		{name: "explicit rejection", status: http.StatusBadRequest, wantRefund: true},
		{name: "provider server error is ambiguous", status: http.StatusInternalServerError, wantRefund: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/v1/generate" {
					_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
					return
				}
				http.Error(w, "provider response", test.status)
			}))
			defer server.Close()
			cfg := testB2CConfig()
			cfg.B2BResultURL = "https://payments.example.test/api/payments/webhook/mpesa/b2b"
			provider := NewClient(cfg, server.Client(), server.URL)
			_, err := provider.InitiateB2B(context.Background(), "BusinessPayBill", "123456",
				"ref-1", decimal.NewFromInt(100), "test")
			if err == nil || IsDefinitiveB2BFailure(err) != test.wantRefund {
				t.Fatalf("error=%v definitive=%t, want definitive=%t", err, IsDefinitiveB2BFailure(err), test.wantRefund)
			}
		})
	}
}

func TestNormalizePhoneNumber(t *testing.T) {
	tests := map[string]string{
		"0712345678":    "254712345678",
		"712345678":     "254712345678",
		"+254712345678": "254712345678",
		"254712345678":  "254712345678",
	}
	for input, expected := range tests {
		t.Run(input, func(t *testing.T) {
			actual, err := NormalizePhoneNumber(input)
			if err != nil || actual != expected {
				t.Fatalf("NormalizePhoneNumber(%q) = %q, %v; want %q", input, actual, err, expected)
			}
		})
	}
	for _, invalid := range []string{"", "0612345678", "25471234567x", "123"} {
		if _, err := NormalizePhoneNumber(invalid); err == nil {
			t.Errorf("NormalizePhoneNumber(%q) unexpectedly succeeded", invalid)
		}
	}
}

func assertBearerAndJSON(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Header.Get("Authorization") != "Bearer access-token" {
		t.Errorf("unexpected Authorization header: %q", r.Header.Get("Authorization"))
	}
	if r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("unexpected Content-Type: %q", r.Header.Get("Content-Type"))
	}
}

func testConfig() config.MpesaConfig {
	return config.MpesaConfig{
		ConsumerKey:        "consumer-key",
		ConsumerSecret:     "consumer-secret",
		Shortcode:          "174379",
		Passkey:            "passkey",
		STKTransactionType: "CustomerPayBillOnline",
		CallbackURL:        "https://payments.example.test/api/payments/webhook/mpesa",
	}
}

func testB2CConfig() config.MpesaConfig {
	return config.MpesaConfig{
		Environment:        "sandbox",
		ConsumerKey:        "consumer-key",
		ConsumerSecret:     "consumer-secret",
		Shortcode:          "174379",
		InitiatorName:      "nylepay",
		SecurityCredential: "encoded-credential",
		ResultURL:          "https://payments.example.test/api/payments/webhook/mpesa/result",
		TimeoutURL:         "https://payments.example.test/api/payments/webhook/mpesa/timeout",
		B2BResultURL:       "https://payments.example.test/api/payments/webhook/mpesa/b2b",
		WebhookSecret:      "callback-secret-with-at-least-32-bytes",
	}
}

func ExampleNormalizePhoneNumber() {
	phone, err := NormalizePhoneNumber("0712345678")
	fmt.Println(phone, err)
	// Output: 254712345678 <nil>
}
