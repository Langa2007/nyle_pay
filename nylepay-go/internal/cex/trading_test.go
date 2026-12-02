package cex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestTradingClientGetsTickerAndCrossRate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/ticker/price" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("symbol") {
		case "ETHUSDT":
			_, _ = w.Write([]byte(`{"symbol":"ETHUSDT","price":"3000.00"}`))
		case "BTCUSDT":
			_, _ = w.Write([]byte(`{"symbol":"BTCUSDT","price":"60000.00"}`))
		default:
			http.Error(w, "unknown symbol", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client := NewTradingClient(config.CEXConfig{BinanceBaseURL: server.URL}, config.CryptoConfig{}, server.Client())
	rate, err := client.ExchangeRate(context.Background(), "ETH", "USDT")
	if err != nil || !rate.Equal(decimal.NewFromInt(3000)) {
		t.Fatalf("ETH/USDT rate = %s, error = %v", rate, err)
	}
	rate, err = client.ExchangeRate(context.Background(), "BTC", "ETH")
	if err != nil || !rate.Round(10).Equal(decimal.RequireFromString("20")) {
		t.Fatalf("BTC/ETH cross rate = %s, error = %v", rate, err)
	}
}

func TestTradingClientSignsMarketOrderAndWithdrawal(t *testing.T) {
	const apiKey = "test-crypto-api-key"
	const apiSecret = "test-crypto-api-secret"
	var orderSeen, withdrawalSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-MBX-APIKEY") != apiKey {
			t.Errorf("API key header = %q", r.Header.Get("X-MBX-APIKEY"))
		}
		query := r.URL.Query()
		signature := query.Get("signature")
		query.Del("signature")
		if got, want := signature, hmacHex(apiSecret, query.Encode()); got != want {
			t.Errorf("request signature = %q, want %q", got, want)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/order":
			orderSeen = true
			if query.Get("symbol") != "ETHUSDT" || query.Get("side") != "SELL" ||
				query.Get("quantity") != "0.5" || query.Get("newClientOrderId") != "NYL_1_ORDER" {
				t.Errorf("unexpected market order query: %v", query)
			}
			_, _ = w.Write([]byte(`{"status":"FILLED","orderId":1001,"executedQty":"0.5","cummulativeQuoteQty":"1490"}`))
		case "/sapi/v1/capital/withdraw/apply":
			withdrawalSeen = true
			if query.Get("coin") != "USDT" || query.Get("network") != "ETH" ||
				query.Get("address") != "0x1111111111111111111111111111111111111111" {
				t.Errorf("unexpected withdrawal query: %v", query)
			}
			_, _ = w.Write([]byte(`{"id":"withdraw-77"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := NewTradingClient(config.CEXConfig{BinanceBaseURL: server.URL}, config.CryptoConfig{
		LiveMode:         true,
		BinanceAPIKey:    apiKey,
		BinanceAPISecret: apiSecret,
	}, server.Client())
	order, err := client.PlaceMarketOrder(context.Background(), "ETHUSDT", "SELL", "0.5", "NYL_1_ORDER")
	if err != nil {
		t.Fatal(err)
	}
	if order["status"] != "FILLED" {
		t.Fatalf("order response = %#v", order)
	}
	withdrawal, err := client.Withdraw(context.Background(), "USDT", decimal.RequireFromString("5"),
		"0x1111111111111111111111111111111111111111", "ETH")
	if err != nil {
		t.Fatal(err)
	}
	if withdrawal["id"] != "withdraw-77" || withdrawal["status"] != "SUCCESS" {
		t.Fatalf("withdrawal response = %#v", withdrawal)
	}
	if !orderSeen || !withdrawalSeen {
		t.Fatalf("requests seen: order=%v withdrawal=%v", orderSeen, withdrawalSeen)
	}
}

func TestTradingOperationsFailClosedOrSimulateWhenLiveModeDisabled(t *testing.T) {
	client := NewTradingClient(config.CEXConfig{}, config.CryptoConfig{}, nil)
	order, err := client.PlaceMarketOrder(context.Background(), "ETHUSDT", "SELL", "0.1", "NYL_1")
	if err != nil || order["status"] != "SIMULATED_SUCCESS" {
		t.Fatalf("simulated order = %#v, error = %v", order, err)
	}
	withdrawal, err := client.Withdraw(context.Background(), "USDT", decimal.NewFromInt(1), "address", "")
	if err != nil || withdrawal["status"] != "SUCCESS" {
		t.Fatalf("simulated withdrawal = %#v, error = %v", withdrawal, err)
	}
	client = NewTradingClient(config.CEXConfig{}, config.CryptoConfig{LiveMode: true}, nil)
	if _, err := client.PlaceMarketOrder(context.Background(), "ETHUSDT", "SELL", "0.1", "NYL_1"); !errors.Is(err, ErrTradingUnavailable) {
		t.Fatalf("unconfigured live order error = %v", err)
	}
}
