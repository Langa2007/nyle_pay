package flutterwave

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestResolveAccountAndInitiateTransferUseFlutterwaveContract(t *testing.T) {
	var paths []string
	var authorization string
	var transferPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		authorization = r.Header.Get("Authorization")
		if r.URL.Path == "/v3/accounts/resolve" {
			_, _ = w.Write([]byte(`{"status":"success","data":{"account_name":"Ada Lovelace"}}`))
			return
		}
		if r.URL.Path != "/v3/transfers" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&transferPayload); err != nil {
			t.Errorf("decode transfer body: %v", err)
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"id":17,"reference":"bank-ref"}}`))
	}))
	defer server.Close()

	client := NewClient(config.FlutterwaveConfig{
		BaseURL:   server.URL + "/v3",
		SecretKey: "test-secret",
		LiveMode:  true,
	}, server.Client())
	accountName, err := client.ResolveAccount(context.Background(), "0123456789", "001")
	if err != nil {
		t.Fatal(err)
	}
	if accountName != "Ada Lovelace" {
		t.Fatalf("resolved account name = %q", accountName)
	}
	transfer, err := client.InitiateTransfer(context.Background(), TransferRequest{
		AccountNumber: "0123456789",
		BankCode:      "001",
		Amount:        decimal.NewFromInt(250),
		Currency:      "KES",
		Narration:     "NylePay Routing to M-Pesa",
		Reference:     "bank-ref",
		CallbackURL:   "https://nylepay.example/api/payments/webhook/bank",
	})
	if err != nil {
		t.Fatal(err)
	}
	if transfer["status"] != "success" {
		t.Fatalf("transfer result = %#v", transfer)
	}
	if authorization != "Bearer test-secret" {
		t.Fatalf("authorization header = %q", authorization)
	}
	if len(paths) != 2 || paths[0] != "/v3/accounts/resolve" || paths[1] != "/v3/transfers" {
		t.Fatalf("provider paths = %#v", paths)
	}
	if transferPayload["reference"] != "bank-ref" ||
		transferPayload["account_number"] != "0123456789" ||
		transferPayload["currency"] != "KES" ||
		transferPayload["amount"] != "250" ||
		transferPayload["debit_currency"] != "KSH" {
		t.Fatalf("transfer payload = %#v", transferPayload)
	}
}

func TestFlutterwaveRejectsDisabledModeAndInsecureCallback(t *testing.T) {
	disabled := NewClient(config.FlutterwaveConfig{SecretKey: "configured"}, nil)
	if _, err := disabled.ResolveAccount(context.Background(), "123", "001"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled client error = %v, want ErrDisabled", err)
	}

	client := NewClient(config.FlutterwaveConfig{
		BaseURL:   "https://api.flutterwave.com/v3",
		SecretKey: "test-secret",
		LiveMode:  true,
	}, nil)
	_, err := client.InitiateTransfer(context.Background(), TransferRequest{
		AccountNumber: "123",
		BankCode:      "001",
		Amount:        decimal.NewFromInt(1),
		Reference:     "ref",
		CallbackURL:   "http://example.com/callback",
	})
	if err == nil {
		t.Fatal("insecure callback URL unexpectedly accepted")
	}
}
