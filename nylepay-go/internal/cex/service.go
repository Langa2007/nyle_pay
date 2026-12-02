package cex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

var (
	ErrUnavailable       = errors.New("CEX live mode is disabled or encryption is unavailable")
	ErrUnsupported       = errors.New("unsupported CEX provider")
	ErrInvalidCredential = errors.New("exchange API credentials could not be verified")
)

type KeyRepository interface {
	SaveExchangeKey(context.Context, int64, string, string, string) error
	ExchangeKeys(context.Context, int64) ([]store.ExchangeKey, error)
}

type exchangeProvider interface {
	VerifyConnection(context.Context, string, string) error
	FetchBalances(context.Context, string, string) (map[string]decimal.Decimal, error)
}

type Service struct {
	repository    KeyRepository
	encryptionKey string
	liveMode      bool
	providers     map[string]exchangeProvider
}

func NewService(repository KeyRepository, encryptionKey string, settings config.CEXConfig, client *http.Client) *Service {
	if settings.BinanceBaseURL == "" {
		settings.BinanceBaseURL = "https://api.binance.com"
	}
	if settings.BybitBaseURL == "" {
		settings.BybitBaseURL = "https://api.bybit.com"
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
	return &Service{
		repository:    repository,
		encryptionKey: encryptionKey,
		liveMode:      settings.LiveMode,
		providers: map[string]exchangeProvider{
			"BINANCE": &binanceProvider{baseURL: settings.BinanceBaseURL, live: settings.LiveMode, client: &clientCopy},
			"BYBIT":   &bybitProvider{baseURL: settings.BybitBaseURL, live: settings.LiveMode, client: &clientCopy},
		},
	}
}

func (s *Service) LinkAccount(ctx context.Context, userID int64, exchange, apiKey, apiSecret string) error {
	if !s.liveMode || s.repository == nil || len([]byte(s.encryptionKey)) < 32 {
		return ErrUnavailable
	}
	if userID <= 0 || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiSecret) == "" {
		return errors.New("user and exchange credentials are required")
	}
	exchange = strings.ToUpper(strings.TrimSpace(exchange))
	provider, ok := s.providers[exchange]
	if !ok {
		return ErrUnsupported
	}
	if err := provider.VerifyConnection(ctx, apiKey, apiSecret); err != nil {
		return ErrInvalidCredential
	}
	encryptedKey, err := secretstore.EncryptAESGCM(s.encryptionKey, []byte(apiKey))
	if err != nil {
		return fmt.Errorf("encrypt exchange API key: %w", err)
	}
	encryptedSecret, err := secretstore.EncryptAESGCM(s.encryptionKey, []byte(apiSecret))
	if err != nil {
		return fmt.Errorf("encrypt exchange API secret: %w", err)
	}
	return s.repository.SaveExchangeKey(ctx, userID, exchange, encryptedKey, encryptedSecret)
}

func (s *Service) AggregatedBalances(ctx context.Context, userID int64) (map[string]decimal.Decimal, error) {
	if !s.liveMode || s.repository == nil || len([]byte(s.encryptionKey)) < 32 {
		return nil, ErrUnavailable
	}
	keys, err := s.repository.ExchangeKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	totals := make(map[string]decimal.Decimal)
	for _, key := range keys {
		provider, ok := s.providers[strings.ToUpper(key.ExchangeName)]
		if !ok {
			return nil, ErrUnsupported
		}
		apiKey, err := secretstore.DecryptAESGCM(s.encryptionKey, key.EncryptedAPIKey)
		if err != nil {
			return nil, errors.New("stored exchange API key could not be decrypted")
		}
		apiSecret, err := secretstore.DecryptAESGCM(s.encryptionKey, key.EncryptedAPISecret)
		if err != nil {
			clear(apiKey)
			return nil, errors.New("stored exchange API secret could not be decrypted")
		}
		balances, fetchErr := provider.FetchBalances(ctx, string(apiKey), string(apiSecret))
		clear(apiKey)
		clear(apiSecret)
		if fetchErr != nil {
			return nil, fetchErr
		}
		for asset, amount := range balances {
			totals[strings.ToUpper(asset)] = totals[strings.ToUpper(asset)].Add(amount)
		}
	}
	return totals, nil
}
