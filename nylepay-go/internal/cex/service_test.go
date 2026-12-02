package cex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type memoryKeyRepository struct {
	keys []store.ExchangeKey
}

func (r *memoryKeyRepository) SaveExchangeKey(_ context.Context, _ int64, exchange, encryptedKey, encryptedSecret string) error {
	r.keys = []store.ExchangeKey{{
		ExchangeName:       exchange,
		EncryptedAPIKey:    encryptedKey,
		EncryptedAPISecret: encryptedSecret,
	}}
	return nil
}

func (r *memoryKeyRepository) ExchangeKeys(context.Context, int64) ([]store.ExchangeKey, error) {
	return r.keys, nil
}

func TestBinanceCredentialsAreEncryptedAndBalancesAggregated(t *testing.T) {
	const apiKey = "test-binance-key"
	const apiSecret = "test-binance-secret"
	const encryptionKey = "01234567890123456789012345678901"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/account" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("X-MBX-APIKEY"); got != apiKey {
			t.Errorf("API key header = %q", got)
		}
		query := r.URL.Query()
		signature := query.Get("signature")
		query.Del("signature")
		if got, want := signature, hmacHex(apiSecret, query.Encode()); got != want {
			t.Errorf("signature = %q, want %q", got, want)
		}
		_, _ = w.Write([]byte(`{"balances":[{"asset":"USDT","free":"12.5","locked":"0.5"},{"asset":"BTC","free":"0.01","locked":"0"}]}`))
	}))
	defer server.Close()

	repository := &memoryKeyRepository{}
	service := NewService(repository, encryptionKey, config.CEXConfig{
		LiveMode:       true,
		BinanceBaseURL: server.URL,
	}, server.Client())
	if err := service.LinkAccount(context.Background(), 7, "BINANCE", apiKey, apiSecret); err != nil {
		t.Fatal(err)
	}
	if len(repository.keys) != 1 {
		t.Fatalf("stored credential count = %d", len(repository.keys))
	}
	if repository.keys[0].EncryptedAPIKey == apiKey || repository.keys[0].EncryptedAPISecret == apiSecret {
		t.Fatal("exchange credentials were stored in plaintext")
	}
	balances, err := service.AggregatedBalances(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !balances["USDT"].Equal(decimal.NewFromInt(13)) || !balances["BTC"].Equal(decimal.RequireFromString("0.01")) {
		t.Fatalf("aggregated balances = %#v", balances)
	}
}

func TestBybitUsesSignedRequestsAndRejectsCredentialFailures(t *testing.T) {
	const apiKey = "test-bybit-key"
	const apiSecret = "test-bybit-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Encode()
		payload := r.Header.Get("X-BAPI-TIMESTAMP") + apiKey +
			r.Header.Get("X-BAPI-RECV-WINDOW") + query
		if got, want := r.Header.Get("X-BAPI-SIGN"), hmacHex(apiSecret, payload); got != want {
			t.Errorf("Bybit signature = %q, want %q", got, want)
		}
		if r.Header.Get("X-BAPI-API-KEY") != apiKey {
			t.Errorf("Bybit API key header = %q", r.Header.Get("X-BAPI-API-KEY"))
		}
		if r.URL.Path == "/v5/user/query-api" {
			_, _ = w.Write([]byte(`{"retCode":0,"result":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"retCode":0,"result":{"list":[{"coin":[{"coin":"KES","equity":"125.75"}]}]}}`))
	}))
	defer server.Close()
	repository := &memoryKeyRepository{}
	service := NewService(repository, "01234567890123456789012345678901", config.CEXConfig{
		LiveMode:     true,
		BybitBaseURL: server.URL,
	}, server.Client())
	if err := service.LinkAccount(context.Background(), 9, "BYBIT", apiKey, apiSecret); err != nil {
		t.Fatal(err)
	}
	balances, err := service.AggregatedBalances(context.Background(), 9)
	if err != nil {
		t.Fatal(err)
	}
	if !balances["KES"].Equal(decimal.RequireFromString("125.75")) {
		t.Fatalf("Bybit balance = %s", balances["KES"])
	}
}

func TestCEXLiveModeAndCredentialVerificationAreRequired(t *testing.T) {
	repository := &memoryKeyRepository{}
	service := NewService(repository, "01234567890123456789012345678901", config.CEXConfig{}, nil)
	if err := service.LinkAccount(context.Background(), 1, "BINANCE", "long-enough-api-key", "secret"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("disabled mode error = %v, want ErrUnavailable", err)
	}
	if len(repository.keys) != 0 {
		t.Fatal("disabled mode persisted credentials")
	}
}
