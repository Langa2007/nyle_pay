package cex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

var (
	ErrTradingUnavailable = errors.New("crypto exchange live execution is disabled or not configured")
	ErrOrderRejected      = errors.New("Binance rejected the market order")
	ErrWithdrawalRejected = errors.New("Binance rejected the withdrawal")
)

type TradingClient struct {
	baseURL   string
	apiKey    string
	apiSecret string
	liveMode  bool
	client    *http.Client
}

func NewTradingClient(settings config.CEXConfig, crypto config.CryptoConfig, client *http.Client) *TradingClient {
	baseURL := settings.BinanceBaseURL
	if baseURL == "" {
		baseURL = "https://api.binance.com"
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	clientCopy := *client
	if clientCopy.Timeout <= 0 {
		clientCopy.Timeout = 15 * time.Second
	}
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &TradingClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    strings.TrimSpace(crypto.BinanceAPIKey),
		apiSecret: crypto.BinanceAPISecret,
		liveMode:  crypto.LiveMode,
		client:    &clientCopy,
	}
}

func (c *TradingClient) ExchangeRate(ctx context.Context, fromAsset, toAsset string) (decimal.Decimal, error) {
	fromAsset = strings.ToUpper(strings.TrimSpace(fromAsset))
	toAsset = strings.ToUpper(strings.TrimSpace(toAsset))
	if fromAsset == "" || toAsset == "" || fromAsset == toAsset {
		return decimal.Zero, errors.New("different source and destination assets are required")
	}
	if rate, err := c.tickerPrice(ctx, fromAsset+toAsset); err == nil {
		return rate, nil
	}
	if reverseRate, err := c.tickerPrice(ctx, toAsset+fromAsset); err == nil && reverseRate.IsPositive() {
		return decimal.NewFromInt(1).DivRound(reverseRate, 18), nil
	}
	if fromAsset != "USDT" && toAsset != "USDT" {
		first, err := c.ExchangeRate(ctx, fromAsset, "USDT")
		if err != nil {
			return decimal.Zero, err
		}
		second, err := c.ExchangeRate(ctx, "USDT", toAsset)
		if err != nil {
			return decimal.Zero, err
		}
		return first.Mul(second), nil
	}
	return decimal.Zero, fmt.Errorf("Binance rate not found for %s/%s", fromAsset, toAsset)
}

func (c *TradingClient) PlaceMarketOrder(
	ctx context.Context,
	symbol, side, quantity, clientOrderID string,
) (map[string]any, error) {
	if !c.liveMode {
		return map[string]any{
			"status":        "SIMULATED_SUCCESS",
			"orderId":       clientOrderID,
			"clientOrderId": clientOrderID,
			"executedQty":   quantity,
		}, nil
	}
	if err := c.ready(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(symbol) == "" || strings.TrimSpace(clientOrderID) == "" ||
		(strings.ToUpper(side) != "BUY" && strings.ToUpper(side) != "SELL") {
		return nil, errors.New("valid symbol, side, and client order ID are required")
	}
	orderQuantity, err := decimal.NewFromString(quantity)
	if err != nil || !orderQuantity.IsPositive() {
		return nil, errors.New("market order quantity must be positive")
	}
	query := url.Values{}
	query.Set("symbol", strings.ToUpper(strings.TrimSpace(symbol)))
	query.Set("side", strings.ToUpper(strings.TrimSpace(side)))
	query.Set("type", "MARKET")
	query.Set("quantity", quantity)
	query.Set("newClientOrderId", clientOrderID)
	query.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, status, err := c.signedRequest(ctx, http.MethodPost, "/api/v3/order", query)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
			return nil, fmt.Errorf("%w (HTTP %d)", ErrOrderRejected, status)
		}
		return nil, fmt.Errorf("Binance order outcome is uncertain (HTTP %d)", status)
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errors.New("Binance returned an invalid order response")
	}
	orderStatus := strings.ToUpper(stringField(result["status"]))
	if orderStatus != "FILLED" && orderStatus != "PARTIALLY_FILLED" {
		return nil, fmt.Errorf("%w (status=%s)", ErrOrderRejected, orderStatus)
	}
	return result, nil
}

func (c *TradingClient) Withdraw(
	ctx context.Context,
	asset string,
	amount decimal.Decimal,
	address, network string,
) (map[string]any, error) {
	if !c.liveMode {
		return map[string]any{
			"status": "SUCCESS",
			"txHash": "SIMULATED_WITHDRAWAL",
		}, nil
	}
	if err := c.ready(); err != nil {
		return nil, err
	}
	if amount.Sign() <= 0 || strings.TrimSpace(address) == "" {
		return nil, errors.New("positive amount and destination address are required")
	}
	query := url.Values{}
	query.Set("coin", strings.ToUpper(strings.TrimSpace(asset)))
	query.Set("address", strings.TrimSpace(address))
	query.Set("amount", amount.String())
	if strings.TrimSpace(network) != "" {
		query.Set("network", strings.TrimSpace(network))
	}
	query.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, status, err := c.signedRequest(ctx, http.MethodPost, "/sapi/v1/capital/withdraw/apply", query)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
			return nil, fmt.Errorf("%w (HTTP %d)", ErrWithdrawalRejected, status)
		}
		return nil, fmt.Errorf("Binance withdrawal outcome is uncertain (HTTP %d)", status)
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errors.New("Binance returned an invalid withdrawal response")
	}
	if len(result) == 0 {
		return nil, errors.New("Binance returned an empty withdrawal response")
	}
	result["status"] = "SUCCESS"
	return result, nil
}

func (c *TradingClient) tickerPrice(ctx context.Context, symbol string) (decimal.Decimal, error) {
	base, err := providerBaseURL(c.baseURL)
	if err != nil {
		return decimal.Zero, err
	}
	target := base + "/api/v3/ticker/price?symbol=" + url.QueryEscape(strings.ToUpper(symbol))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return decimal.Zero, errors.New("could not create Binance ticker request")
	}
	body, status, err := doProviderRequest(c.client, request)
	if err != nil {
		return decimal.Zero, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return decimal.Zero, fmt.Errorf("Binance ticker request failed (HTTP %d)", status)
	}
	var result struct {
		Price string `json:"price"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return decimal.Zero, errors.New("Binance returned an invalid ticker response")
	}
	price, err := decimal.NewFromString(result.Price)
	if err != nil || !price.IsPositive() {
		return decimal.Zero, errors.New("Binance returned an invalid ticker price")
	}
	return price, nil
}

func (c *TradingClient) signedRequest(
	ctx context.Context,
	method, endpoint string,
	query url.Values,
) ([]byte, int, error) {
	base, err := providerBaseURL(c.baseURL)
	if err != nil {
		return nil, 0, err
	}
	signature := hmacHex(c.apiSecret, query.Encode())
	query.Set("signature", signature)
	request, err := http.NewRequestWithContext(ctx, method, base+endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, 0, errors.New("could not create Binance request")
	}
	request.Header.Set("X-MBX-APIKEY", c.apiKey)
	return doProviderRequest(c.client, request)
}

func (c *TradingClient) ready() error {
	if !c.liveMode || c.apiKey == "" || c.apiSecret == "" {
		return ErrTradingUnavailable
	}
	if _, err := providerBaseURL(c.baseURL); err != nil {
		return ErrTradingUnavailable
	}
	return nil
}

func stringField(value any) string {
	if value == nil {
		return ""
	}
	text, _ := value.(string)
	return text
}
