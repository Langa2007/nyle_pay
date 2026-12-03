package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

type MarketRateClient struct {
	fiatURL      string
	coinGeckoURL string
	coinGeckoKey string
	client       *http.Client
	mu           sync.RWMutex
	fiatRates    cachedFiatRates
	cryptoRates  cachedCryptoRates
}

type cachedFiatRates struct {
	rates     map[string]decimal.Decimal
	expiresAt time.Time
}

type cachedCryptoRates struct {
	rates     map[string]decimal.Decimal
	expiresAt time.Time
}

func NewMarketRateClient(settings config.ExchangeRateConfig, client *http.Client) *MarketRateClient {
	base := strings.TrimRight(strings.TrimSpace(settings.BaseURL), "/")
	if base == "" {
		if settings.APIKey != "" {
			base = "https://v6.exchangerate-api.com/v6/" + url.PathEscape(settings.APIKey)
		} else {
			base = "https://open.er-api.com/v6"
		}
	}
	if !strings.HasSuffix(base, "/latest/USD") {
		base += "/latest/USD"
	}
	coinGeckoURL := strings.TrimRight(strings.TrimSpace(settings.CoinGeckoURL), "/")
	if coinGeckoURL == "" {
		coinGeckoURL = "https://api.coingecko.com/api/v3"
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &MarketRateClient{
		fiatURL:      base,
		coinGeckoURL: coinGeckoURL, coinGeckoKey: settings.CoinGeckoKey,
		client: client,
	}
}

func (c *MarketRateClient) ExchangeRate(ctx context.Context, from, to string) (decimal.Decimal, error) {
	from, to = normalizeAsset(from), normalizeAsset(to)
	if !contains(supportedAssets, from) || !contains(supportedAssets, to) {
		return decimal.Zero, fmt.Errorf("unsupported asset pair %s/%s", from, to)
	}
	if from == to {
		return decimal.NewFromInt(1), nil
	}

	fromUSD, err := c.usdPrice(ctx, from)
	if err != nil {
		return decimal.Zero, err
	}
	toUSD, err := c.usdPrice(ctx, to)
	if err != nil {
		return decimal.Zero, err
	}
	if !toUSD.IsPositive() {
		return decimal.Zero, fmt.Errorf("market price for %s must be positive", to)
	}
	return fromUSD.DivRound(toUSD, 18), nil
}

func (c *MarketRateClient) usdPrice(ctx context.Context, asset string) (decimal.Decimal, error) {
	switch asset {
	case "USD", "USDT", "USDC", "DAI":
		return decimal.NewFromInt(1), nil
	case "KSH":
		rates, err := c.getFiatRates(ctx)
		if err != nil {
			return decimal.Zero, err
		}
		kshPerUSD := rates["KES"]
		if !kshPerUSD.IsPositive() {
			return decimal.Zero, errors.New("fiat rates response has no positive KES rate")
		}
		return decimal.NewFromInt(1).DivRound(kshPerUSD, 18), nil
	case "ETH", "BTC":
		rates, err := c.getCryptoRates(ctx)
		if err != nil {
			return decimal.Zero, err
		}
		price := rates[asset]
		if !price.IsPositive() {
			return decimal.Zero, fmt.Errorf("crypto rates response has no positive %s price", asset)
		}
		return price, nil
	default:
		return decimal.Zero, fmt.Errorf("unsupported asset %s", asset)
	}
}

func (c *MarketRateClient) getFiatRates(ctx context.Context) (map[string]decimal.Decimal, error) {
	c.mu.RLock()
	cached := c.fiatRates
	c.mu.RUnlock()
	if time.Now().Before(cached.expiresAt) && len(cached.rates) > 0 {
		return cached.rates, nil
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.fiatURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create fiat rates request: %w", err)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request fiat rates: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("fiat rates provider returned HTTP %d", response.StatusCode)
	}
	var payload struct {
		Rates           map[string]json.Number `json:"rates"`
		ConversionRates map[string]json.Number `json:"conversion_rates"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode fiat rates response: %w", err)
	}
	rawRates := payload.Rates
	if len(rawRates) == 0 {
		rawRates = payload.ConversionRates
	}
	rates := make(map[string]decimal.Decimal, len(rawRates))
	for currency, raw := range rawRates {
		value, err := decimal.NewFromString(raw.String())
		if err == nil && value.IsPositive() {
			rates[strings.ToUpper(currency)] = value
		}
	}
	if len(rates) == 0 {
		return nil, errors.New("fiat rates provider returned no usable rates")
	}
	c.mu.Lock()
	c.fiatRates = cachedFiatRates{rates: rates, expiresAt: time.Now().Add(5 * time.Minute)}
	c.mu.Unlock()
	return rates, nil
}

func (c *MarketRateClient) getCryptoRates(ctx context.Context) (map[string]decimal.Decimal, error) {
	c.mu.RLock()
	cached := c.cryptoRates
	c.mu.RUnlock()
	if time.Now().Before(cached.expiresAt) && len(cached.rates) > 0 {
		return cached.rates, nil
	}

	endpoint, err := url.Parse(c.coinGeckoURL + "/simple/price")
	if err != nil {
		return nil, fmt.Errorf("invalid CoinGecko base URL: %w", err)
	}
	query := endpoint.Query()
	query.Set("ids", "ethereum,bitcoin")
	query.Set("vs_currencies", "usd")
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create crypto rates request: %w", err)
	}
	if c.coinGeckoKey != "" {
		request.Header.Set("x-cg-demo-api-key", c.coinGeckoKey)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request crypto rates: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("crypto rates provider returned HTTP %d", response.StatusCode)
	}
	var payload map[string]map[string]json.Number
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode crypto rates response: %w", err)
	}
	rates := make(map[string]decimal.Decimal, 2)
	for asset, id := range map[string]string{"ETH": "ethereum", "BTC": "bitcoin"} {
		if raw, ok := payload[id]["usd"]; ok {
			value, err := decimal.NewFromString(raw.String())
			if err == nil && value.IsPositive() {
				rates[asset] = value
			}
		}
	}
	if len(rates) == 0 {
		return nil, errors.New("crypto rates provider returned no usable rates")
	}
	c.mu.Lock()
	c.cryptoRates = cachedCryptoRates{rates: rates, expiresAt: time.Now().Add(5 * time.Minute)}
	c.mu.Unlock()
	return rates, nil
}
