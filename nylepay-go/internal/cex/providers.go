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
		RetCode int `json:"retCode"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, errors.New("Bybit returned an invalid response")
	}
	if envelope.RetCode != 0 {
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
