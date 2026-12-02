package cex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

func TestLinkedBinanceAccountCanSellAndWithdrawOnChain(t *testing.T) {
	const (
		apiKey        = "linked-binance-api-key"
		apiSecret     = "linked-binance-api-secret"
		encryptionKey = "01234567890123456789012345678901"
	)
	var orderSeen, withdrawalSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-MBX-APIKEY") != apiKey {
			t.Errorf("API key header = %q", r.Header.Get("X-MBX-APIKEY"))
		}
		query := r.URL.Query()
		if r.URL.Path != "/api/v3/account" {
			signature := query.Get("signature")
			query.Del("signature")
			if got, want := signature, hmacHex(apiSecret, query.Encode()); got != want {
				t.Errorf("signature = %q, want %q", got, want)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/account":
			_, _ = w.Write([]byte(`{"balances":[]}`))
		case "/api/v3/order":
			orderSeen = true
			if r.Method != http.MethodPost || query.Get("symbol") != "ETHUSDT" ||
				query.Get("side") != "SELL" || query.Get("quantity") != "0.5" {
				t.Errorf("unexpected Binance sell request: method=%s query=%v", r.Method, query)
			}
			_, _ = w.Write([]byte(`{"status":"FILLED","orderId":12,"executedQty":"0.5","cummulativeQuoteQty":"1500"}`))
		case "/sapi/v1/capital/withdraw/apply":
			withdrawalSeen = true
			if r.Method != http.MethodPost || query.Get("coin") != "ETH" ||
				query.Get("network") != "ETH" || query.Get("address") != "0x1111111111111111111111111111111111111111" ||
				query.Get("amount") != "0.25" {
				t.Errorf("unexpected Binance withdrawal request: method=%s query=%v", r.Method, query)
			}
			_, _ = w.Write([]byte(`{"id":"withdraw-77"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	repository := &memoryKeyRepository{}
	service := NewService(repository, encryptionKey, config.CEXConfig{
		LiveMode: true, BinanceBaseURL: server.URL,
	}, server.Client())
	if err := service.LinkAccount(context.Background(), 7, "BINANCE", apiKey, apiSecret); err != nil {
		t.Fatal(err)
	}

	sell, err := service.SellToFiat(
		context.Background(), 7, "BINANCE", "ETH", decimal.RequireFromString("0.5"), "KES",
	)
	if err != nil {
		t.Fatal(err)
	}
	if sell["status"] != "FILLED" ||
		!sell["receivedAmount"].(decimal.Decimal).Equal(decimal.NewFromInt(194250)) ||
		sell["receivedFiat"] != "KES" {
		t.Fatalf("Binance sell result = %#v", sell)
	}
	withdrawal, err := service.WithdrawOnChain(
		context.Background(), 7, "BINANCE", "ETH", decimal.RequireFromString("0.25"),
		"0x1111111111111111111111111111111111111111", "ETH",
	)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawal["id"] != "withdraw-77" || withdrawal["status"] != "INITIATED" ||
		!orderSeen || !withdrawalSeen {
		t.Fatalf("Binance withdrawal = %#v, orderSeen=%v withdrawalSeen=%v", withdrawal, orderSeen, withdrawalSeen)
	}
}

func TestLinkedBybitAccountCanSellAndWithdrawOnChain(t *testing.T) {
	const (
		apiKey        = "linked-bybit-api-key"
		apiSecret     = "linked-bybit-api-secret"
		encryptionKey = "01234567890123456789012345678901"
	)
	var orderSeen, withdrawalSeen bool
	orderCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BAPI-API-KEY") != apiKey {
			t.Errorf("Bybit API key header = %q", r.Header.Get("X-BAPI-API-KEY"))
		}
		timestamp := r.Header.Get("X-BAPI-TIMESTAMP")
		window := r.Header.Get("X-BAPI-RECV-WINDOW")
		if r.URL.Path == "/v5/user/query-api" {
			if got, want := r.Header.Get("X-BAPI-SIGN"), hmacHex(apiSecret, timestamp+apiKey+window); got != want {
				t.Errorf("Bybit verification signature = %q, want %q", got, want)
			}
			_, _ = w.Write([]byte(`{"retCode":0,"result":{}}`))
			return
		}
		body, err := readBody(r)
		if err != nil {
			t.Errorf("read Bybit request body: %v", err)
			return
		}
		if got, want := r.Header.Get("X-BAPI-SIGN"), hmacHex(apiSecret, timestamp+apiKey+window+string(body)); got != want {
			t.Errorf("Bybit POST signature = %q, want %q", got, want)
		}
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Errorf("decode Bybit request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v5/order/create":
			orderSeen = true
			orderCount++
			if payload["symbol"] != "ETHUSDT" || payload["side"] != "Sell" ||
				payload["qty"] != "0.5" || r.Method != http.MethodPost {
				t.Errorf("unexpected Bybit order request: %v", payload)
			}
			if orderCount == 1 {
				_, _ = w.Write([]byte(`{"retCode":0,"result":{"orderId":"order-1","orderStatus":"Filled","cumExecQty":"0.5","cumExecValue":"1500"}}`))
			} else {
				_, _ = w.Write([]byte(`{"retCode":0,"result":{"orderId":"order-2","orderStatus":"Created"}}`))
			}
		case "/v5/asset/withdraw/create":
			withdrawalSeen = true
			if payload["coin"] != "ETH" || payload["chain"] != "ETH" ||
				payload["address"] != "0x1111111111111111111111111111111111111111" ||
				payload["amount"] != "0.25" {
				t.Errorf("unexpected Bybit withdrawal request: %v", payload)
			}
			_, _ = w.Write([]byte(`{"retCode":0,"result":{"id":"withdraw-88"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	repository := &memoryKeyRepository{}
	service := NewService(repository, encryptionKey, config.CEXConfig{
		LiveMode: true, BybitBaseURL: server.URL,
	}, server.Client())
	if err := service.LinkAccount(context.Background(), 9, "BYBIT", apiKey, apiSecret); err != nil {
		t.Fatal(err)
	}
	sell, err := service.SellToFiat(
		context.Background(), 9, "BYBIT", "ETH", decimal.RequireFromString("0.5"), "KES",
	)
	if err != nil {
		t.Fatal(err)
	}
	if sell["orderId"] != "order-1" ||
		!sell["receivedAmount"].(decimal.Decimal).Equal(decimal.NewFromInt(193500)) {
		t.Fatalf("Bybit sell result = %#v", sell)
	}
	pendingSell, err := service.SellToFiat(
		context.Background(), 9, "BYBIT", "ETH", decimal.RequireFromString("0.5"), "KES",
	)
	if err != nil || pendingSell["status"] != "PROCESSING" || pendingSell["orderId"] != "order-2" {
		t.Fatalf("pending Bybit sell result = %#v, error=%v", pendingSell, err)
	}
	withdrawal, err := service.ExternalWithdraw(
		context.Background(), 9, "BYBIT", "ETH", decimal.RequireFromString("0.25"),
		"0x1111111111111111111111111111111111111111",
	)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawal["id"] != "withdraw-88" || withdrawal["network"] != "ETH" ||
		withdrawal["status"] != "INITIATED" ||
		!orderSeen || !withdrawalSeen {
		t.Fatalf("Bybit withdrawal = %#v, orderSeen=%v withdrawalSeen=%v",
			withdrawal, orderSeen, withdrawalSeen)
	}
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, 1<<20))
}

func TestLinkedExchangeWriteOperationsRequireLiveModeAndLinkedCredentials(t *testing.T) {
	service := NewService(&memoryKeyRepository{}, "01234567890123456789012345678901", config.CEXConfig{}, nil)
	if _, err := service.SellToFiat(
		context.Background(), 1, "BINANCE", "ETH", decimal.NewFromInt(1), "KES",
	); err != ErrUnavailable {
		t.Fatalf("SellToFiat in disabled mode error = %v", err)
	}

	service = NewService(&memoryKeyRepository{}, "01234567890123456789012345678901",
		config.CEXConfig{LiveMode: true}, nil)
	_, err := service.WithdrawOnChain(context.Background(), 1, "BINANCE", "ETH",
		decimal.NewFromInt(1), "0x1111111111111111111111111111111111111111", "ETH")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("withdrawal without linked credentials error = %v", err)
	}
}
