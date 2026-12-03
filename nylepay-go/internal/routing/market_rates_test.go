package routing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestMarketRateClientUsesFiatAndCryptoProvidersAndCachesResponses(t *testing.T) {
	var fiatCalls, cryptoCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/USD":
			fiatCalls.Add(1)
			_, _ = w.Write([]byte(`{"conversion_rates":{"KES":130}}`))
		case "/simple/price":
			cryptoCalls.Add(1)
			if r.URL.Query().Get("ids") != "ethereum,bitcoin" ||
				r.URL.Query().Get("vs_currencies") != "usd" ||
				r.Header.Get("x-cg-demo-api-key") != "test-key" {
				t.Errorf("unexpected CoinGecko request: %s headers=%v", r.URL.String(), r.Header)
			}
			_, _ = w.Write([]byte(`{"ethereum":{"usd":3000},"bitcoin":{"usd":60000}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewMarketRateClient(config.ExchangeRateConfig{
		BaseURL: server.URL, CoinGeckoURL: server.URL, CoinGeckoKey: "test-key",
	}, server.Client())
	rate, err := client.ExchangeRate(context.Background(), "KSH", "ETH")
	if err != nil {
		t.Fatal(err)
	}
	want := decimal.RequireFromString("0.007692307692307692").DivRound(decimal.NewFromInt(3000), 18)
	if !rate.Equal(want) {
		t.Fatalf("KSH/ETH rate = %s, want %s", rate, want)
	}
	if _, err := client.ExchangeRate(context.Background(), "KSH", "BTC"); err != nil {
		t.Fatal(err)
	}
	if fiatCalls.Load() != 1 || cryptoCalls.Load() != 1 {
		t.Fatalf("provider calls = fiat %d, crypto %d; want one each due to cache",
			fiatCalls.Load(), cryptoCalls.Load())
	}
}

func TestMarketRateClientSurfacesProviderErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := NewMarketRateClient(config.ExchangeRateConfig{
		BaseURL: server.URL, CoinGeckoURL: server.URL,
	}, server.Client())
	if _, err := client.ExchangeRate(context.Background(), "KSH", "USD"); err == nil {
		t.Fatal("provider failure was hidden")
	}
}
