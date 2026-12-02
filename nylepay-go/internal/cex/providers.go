package cex

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type binanceProvider struct {
	baseURL string
	live    bool
	client  *http.Client
}

func (p *binanceProvider) VerifyConnection(ctx context.Context, apiKey, apiSecret string) error {
	if !p.live {
		if len(apiKey) < 10 {
			return ErrInvalidCredential
		}
		return nil
	}
	_, err := p.account(ctx, apiKey, apiSecret)
	return err
}

func (p *binanceProvider) FetchBalances(ctx context.Context, apiKey, apiSecret string) (map[string]decimal.Decimal, error) {
	if !p.live {
		return map[string]decimal.Decimal{}, nil
	}
	account, err := p.account(ctx, apiKey, apiSecret)
	if err != nil {
		return nil, err
	}
	balances := make(map[string]decimal.Decimal)
	for _, entry := range account.Balances {
		free, err := decimal.NewFromString(entry.Free)
		if err != nil {
			return nil, errors.New("Binance returned an invalid balance")
		}
		locked, err := decimal.NewFromString(entry.Locked)
		if err != nil {
			return nil, errors.New("Binance returned an invalid balance")
		}
		amount := free.Add(locked)
		if amount.IsPositive() {
			balances[strings.ToUpper(entry.Asset)] = amount
		}
	}
	return balances, nil
}

func (p *binanceProvider) SellToFiat(
	ctx context.Context,
	asset string,
	amount decimal.Decimal,
	targetFiat, apiKey, apiSecret string,
) (map[string]any, error) {
	if !p.live {
		return nil, ErrTradingUnavailable
	}
	if amount.Sign() <= 0 || asset == "" || asset == "USDT" {
		return nil, errors.New("positive amount and a sellable asset are required")
	}
	query := url.Values{}
	query.Set("symbol", asset+"USDT")
	query.Set("side", "SELL")
	query.Set("type", "MARKET")
	query.Set("quantity", amount.String())
	query.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, status, err := p.signedRequest(ctx, http.MethodPost, "/api/v3/order", query, apiKey, apiSecret)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Binance rejected the market sell (HTTP %d)", status)
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errors.New("Binance returned an invalid market order response")
	}
	if strings.TrimSpace(fmt.Sprint(result["orderId"])) == "" || fmt.Sprint(result["orderId"]) == "<nil>" {
		return nil, errors.New("Binance market order response has no order ID")
	}
	orderStatus := strings.ToUpper(stringField(result["status"]))
	if orderStatus != "FILLED" && orderStatus != "PARTIALLY_FILLED" {
		return nil, fmt.Errorf("Binance market sell was not filled (status=%s)", orderStatus)
	}
	received, err := decimal.NewFromString(stringField(result["cummulativeQuoteQty"]))
	if err != nil || received.Sign() <= 0 {
		return nil, errors.New("Binance returned an invalid executed quote amount")
	}
	receivedFiat := received
	if targetFiat == "KES" {
		receivedFiat = received.Mul(decimal.RequireFromString("129.5"))
	}
	result["soldAsset"] = asset
	result["soldAmount"] = amount
	result["receivedFiat"] = targetFiat
	result["receivedAmount"] = receivedFiat
	return result, nil
}

func (p *binanceProvider) WithdrawOnChain(
	ctx context.Context,
	asset string,
	amount decimal.Decimal,
	destination, network, apiKey, apiSecret string,
) (map[string]any, error) {
	if !p.live {
		return nil, ErrTradingUnavailable
	}
	if amount.Sign() <= 0 || asset == "" || destination == "" || network == "" {
		return nil, errors.New("positive amount, asset, destination, and network are required")
	}
	query := url.Values{}
	query.Set("coin", asset)
	query.Set("address", destination)
	query.Set("network", network)
	query.Set("amount", amount.String())
	query.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	body, status, err := p.signedRequest(
		ctx, http.MethodPost, "/sapi/v1/capital/withdraw/apply", query, apiKey, apiSecret,
	)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Binance rejected the exchange withdrawal (HTTP %d)", status)
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil || len(result) == 0 ||
		strings.TrimSpace(fmt.Sprint(result["id"])) == "" || fmt.Sprint(result["id"]) == "<nil>" {
		return nil, errors.New("Binance returned an invalid withdrawal response")
	}
	result["status"] = "INITIATED"
	result["destination"] = destination
	result["network"] = network
	return result, nil
}

func (p *binanceProvider) signedRequest(
	ctx context.Context,
	method, endpoint string,
	query url.Values,
	apiKey, apiSecret string,
) ([]byte, int, error) {
	base, err := providerBaseURL(p.baseURL)
	if err != nil {
		return nil, 0, err
	}
	query.Set("recvWindow", "5000")
	query.Set("signature", hmacHex(apiSecret, query.Encode()))
	request, err := http.NewRequestWithContext(
		ctx, method, base+endpoint+"?"+query.Encode(), nil,
	)
	if err != nil {
		return nil, 0, errors.New("could not create Binance request")
	}
	request.Header.Set("X-MBX-APIKEY", apiKey)
	return doProviderRequest(p.client, request)
}

func (p *binanceProvider) account(ctx context.Context, apiKey, apiSecret string) (*binanceAccount, error) {
	base, err := providerBaseURL(p.baseURL)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Set("timestamp", strconv.FormatInt(time.Now().UnixMilli(), 10))
	query.Set("recvWindow", "5000")
	signature := hmacHex(apiSecret, query.Encode())
	query.Set("signature", signature)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v3/account?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("could not create Binance account request")
	}
	request.Header.Set("X-MBX-APIKEY", apiKey)
	responseBody, status, err := doProviderRequest(p.client, request)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("Binance rejected the account request (HTTP %d)", status)
	}
	var result binanceAccount
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return nil, errors.New("Binance returned an invalid account response")
	}
	return &result, nil
}

type binanceAccount struct {
	Balances []struct {
		Asset  string `json:"asset"`
		Free   string `json:"free"`
		Locked string `json:"locked"`
	} `json:"balances"`
}

type bybitProvider struct {
	baseURL string
	live    bool
	client  *http.Client
}

func (p *bybitProvider) VerifyConnection(ctx context.Context, apiKey, apiSecret string) error {
	if !p.live {
		if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiSecret) == "" {
			return ErrInvalidCredential
		}
		return nil
	}
	_, err := p.request(ctx, apiKey, apiSecret, "/v5/user/query-api", "")
	return err
}

func (p *bybitProvider) FetchBalances(ctx context.Context, apiKey, apiSecret string) (map[string]decimal.Decimal, error) {
	if !p.live {
		return map[string]decimal.Decimal{}, nil
	}
	body, err := p.request(ctx, apiKey, apiSecret, "/v5/account/wallet-balance", "accountType=UNIFIED")
	if err != nil {
		return nil, err
	}
	var result struct {
		Result struct {
			List []struct {
				Coins []struct {
					Coin   string `json:"coin"`
					Equity string `json:"equity"`
				} `json:"coin"`
			} `json:"list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errors.New("Bybit returned an invalid balance response")
	}
	balances := make(map[string]decimal.Decimal)
	for _, account := range result.Result.List {
		for _, coin := range account.Coins {
			amount, err := decimal.NewFromString(coin.Equity)
			if err != nil {
				return nil, errors.New("Bybit returned an invalid balance")
			}
			if amount.IsPositive() {
				balances[strings.ToUpper(coin.Coin)] = balances[strings.ToUpper(coin.Coin)].Add(amount)
			}
		}
	}
	return balances, nil
}

func (p *bybitProvider) SellToFiat(
	ctx context.Context,
	asset string,
	amount decimal.Decimal,
	targetFiat, apiKey, apiSecret string,
) (map[string]any, error) {
	if !p.live {
		return nil, ErrTradingUnavailable
	}
	if amount.Sign() <= 0 || asset == "" || asset == "USDT" {
		return nil, errors.New("positive amount and a sellable asset are required")
	}
	requestBody, err := json.Marshal(struct {
		Category  string `json:"category"`
		Symbol    string `json:"symbol"`
		Side      string `json:"side"`
		OrderType string `json:"orderType"`
		Quantity  string `json:"qty"`
	}{
		Category: "spot", Symbol: asset + "USDT", Side: "Sell",
		OrderType: "Market", Quantity: amount.String(),
	})
	if err != nil {
		return nil, errors.New("could not encode Bybit order request")
	}
	body, err := p.signedPost(ctx, apiKey, apiSecret, "/v5/order/create", requestBody)
	if err != nil {
		return nil, err
	}
	var result struct {
		Result struct {
			OrderID string `json:"orderId"`
			Status  string `json:"orderStatus"`
			Value   string `json:"cumExecValue"`
			Qty     string `json:"cumExecQty"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, errors.New("Bybit returned an invalid market order response")
	}
	if strings.TrimSpace(result.Result.OrderID) == "" {
		return nil, errors.New("Bybit market order response has no order ID")
	}
	received := decimal.Zero
	if strings.TrimSpace(result.Result.Value) != "" {
		var err error
		received, err = decimal.NewFromString(result.Result.Value)
		if err != nil || received.Sign() < 0 {
			return nil, errors.New("Bybit returned an invalid executed sell amount")
		}
	}
	if received.IsZero() {
		return map[string]any{
			"status": "PROCESSING", "orderId": result.Result.OrderID,
			"soldAsset": asset, "soldAmount": amount,
			"receivedFiat": targetFiat, "receivedAmount": decimal.Zero,
			"executedQty": result.Result.Qty, "orderStatus": result.Result.Status,
		}, nil
	}
	receivedFiat := received
	if targetFiat == "KES" {
		receivedFiat = received.Mul(decimal.NewFromInt(129))
	}
	return map[string]any{
		"status": "SUCCESS", "orderId": result.Result.OrderID,
		"soldAsset": asset, "soldAmount": amount,
		"receivedFiat": targetFiat, "receivedAmount": receivedFiat,
		"executedQty": result.Result.Qty, "orderStatus": result.Result.Status,
	}, nil
}

func (p *bybitProvider) WithdrawOnChain(
	ctx context.Context,
	asset string,
	amount decimal.Decimal,
	destination, network, apiKey, apiSecret string,
) (map[string]any, error) {
	if !p.live {
		return nil, ErrTradingUnavailable
	}
	if amount.Sign() <= 0 || asset == "" || destination == "" || network == "" {
		return nil, errors.New("positive amount, asset, destination, and network are required")
	}
	requestBody, err := json.Marshal(struct {
		Coin        string `json:"coin"`
		Chain       string `json:"chain"`
		Address     string `json:"address"`
		Amount      string `json:"amount"`
		AccountType string `json:"accountType"`
	}{
		Coin: asset, Chain: network, Address: destination,
		Amount: amount.String(), AccountType: "UNIFIED",
	})
	if err != nil {
		return nil, errors.New("could not encode Bybit withdrawal request")
	}
	body, err := p.signedPost(ctx, apiKey, apiSecret, "/v5/asset/withdraw/create", requestBody)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Result) == 0 ||
		strings.TrimSpace(stringField(envelope.Result["id"])) == "" {
		return nil, errors.New("Bybit returned an invalid withdrawal response")
	}
	envelope.Result["status"] = "INITIATED"
	envelope.Result["destination"] = destination
	envelope.Result["network"] = network
	return envelope.Result, nil
}

func (p *bybitProvider) signedPost(
	ctx context.Context,
	apiKey, apiSecret, endpoint string,
	requestBody []byte,
) ([]byte, error) {
	base, err := providerBaseURL(p.baseURL)
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"
	body := string(requestBody)
	signature := hmacHex(apiSecret, timestamp+apiKey+recvWindow+body)
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, base+endpoint, strings.NewReader(body),
	)
	if err != nil {
		return nil, errors.New("could not create Bybit request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-BAPI-API-KEY", apiKey)
	request.Header.Set("X-BAPI-TIMESTAMP", timestamp)
	request.Header.Set("X-BAPI-RECV-WINDOW", recvWindow)
	request.Header.Set("X-BAPI-SIGN", signature)
	responseBody, status, err := doProviderRequest(p.client, request)
	if err != nil {
		return nil, err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Bybit rejected the request (HTTP %d)", status)
	}
	var envelope struct {
		RetCode *int `json:"retCode"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil || envelope.RetCode == nil {
		return nil, errors.New("Bybit returned an invalid response")
	}
	if *envelope.RetCode != 0 {
		return nil, errors.New("Bybit rejected the request")
	}
	return responseBody, nil
}

func (p *bybitProvider) request(ctx context.Context, apiKey, apiSecret, endpoint, query string) ([]byte, error) {
	base, err := providerBaseURL(p.baseURL)
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	recvWindow := "5000"
	signaturePayload := timestamp + apiKey + recvWindow + query
	signature := hmacHex(apiSecret, signaturePayload)
	target := base + endpoint
	if query != "" {
		target += "?" + query
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errors.New("could not create Bybit request")
	}
	request.Header.Set("X-BAPI-API-KEY", apiKey)
	request.Header.Set("X-BAPI-TIMESTAMP", timestamp)
	request.Header.Set("X-BAPI-RECV-WINDOW", recvWindow)
	request.Header.Set("X-BAPI-SIGN", signature)
	responseBody, status, err := doProviderRequest(p.client, request)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("Bybit rejected the request (HTTP %d)", status)
	}
	var envelope struct {
		RetCode *int `json:"retCode"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil || envelope.RetCode == nil {
		return nil, errors.New("Bybit returned an invalid response")
	}
	if *envelope.RetCode != 0 {
		return nil, errors.New("Bybit rejected the credentials or request")
	}
	return responseBody, nil
}

func providerBaseURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("invalid CEX provider URL")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopback(parsed.Hostname())) {
		return "", errors.New("CEX provider URL must use HTTPS")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func doProviderRequest(client *http.Client, request *http.Request) ([]byte, int, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, errors.New("CEX provider request failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, response.StatusCode, errors.New("could not read CEX provider response")
	}
	return body, response.StatusCode, nil
}

func hmacHex(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}
