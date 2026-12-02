package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

var (
	ErrDisabled       = errors.New("Flutterwave live mode is disabled")
	ErrNotConfigured  = errors.New("Flutterwave credentials are not configured")
	ErrRejected       = errors.New("Flutterwave rejected the request")
	ErrInvalidRequest = errors.New("invalid Flutterwave request")
)

type Client struct {
	config config.FlutterwaveConfig
	client *http.Client
}

func NewClient(settings config.FlutterwaveConfig, client *http.Client) *Client {
	if settings.BaseURL == "" {
		settings.BaseURL = "https://api.flutterwave.com/v3"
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
	return &Client{config: settings, client: &clientCopy}
}

func (c *Client) ResolveAccount(ctx context.Context, accountNumber, bankCode string) (string, error) {
	if err := c.ready(); err != nil {
		return "", err
	}
	response, err := c.request(ctx, http.MethodPost, "/accounts/resolve", map[string]any{
		"account_number": accountNumber,
		"account_bank":   bankCode,
	})
	if err != nil {
		return "", err
	}
	data, _ := response["data"].(map[string]any)
	accountName := strings.TrimSpace(stringValue(data["account_name"]))
	if accountName == "" {
		return "", errors.New("Flutterwave response did not include the resolved account name")
	}
	return accountName, nil
}

type TransferRequest struct {
	AccountNumber string
	BankCode      string
	Amount        decimal.Decimal
	Currency      string
	Narration     string
	Reference     string
	CallbackURL   string
}

func (c *Client) InitiateTransfer(ctx context.Context, input TransferRequest) (map[string]any, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	callbackURL, err := validateURL(input.CallbackURL)
	if err != nil {
		return nil, fmt.Errorf("%w: callback URL must be a valid HTTPS URL", ErrInvalidRequest)
	}
	if input.Amount.Sign() <= 0 || strings.TrimSpace(input.Reference) == "" {
		return nil, fmt.Errorf("%w: positive amount and reference are required", ErrInvalidRequest)
	}
	return c.request(ctx, http.MethodPost, "/transfers", map[string]any{
		"account_bank":   strings.TrimSpace(input.BankCode),
		"account_number": strings.TrimSpace(input.AccountNumber),
		"amount":         input.Amount.String(),
		"currency":       strings.ToUpper(strings.TrimSpace(input.Currency)),
		"narration":      strings.TrimSpace(input.Narration),
		"reference":      strings.TrimSpace(input.Reference),
		"callback_url":   callbackURL,
		"debit_currency": "KSH",
	})
}

func (c *Client) ready() error {
	if !c.config.LiveMode {
		return ErrDisabled
	}
	if strings.TrimSpace(c.config.SecretKey) == "" {
		return ErrNotConfigured
	}
	_, err := validateURL(c.config.BaseURL)
	if err != nil {
		return fmt.Errorf("%w: base URL must be a valid HTTPS URL", ErrNotConfigured)
	}
	return nil
}

func (c *Client) request(ctx context.Context, method, endpoint string, payload map[string]any) (map[string]any, error) {
	base, _ := validateURL(c.config.BaseURL)
	baseURL, _ := url.Parse(base)
	baseURL.Path = strings.TrimRight(baseURL.Path, "/") + endpoint
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode Flutterwave request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, method, baseURL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create Flutterwave request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+c.config.SecretKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("call Flutterwave: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, errors.New("read Flutterwave response")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return nil, fmt.Errorf("%w (HTTP %d)", ErrRejected, response.StatusCode)
		}
		return nil, fmt.Errorf("Flutterwave returned HTTP %d", response.StatusCode)
	}
	var result map[string]any
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return nil, errors.New("Flutterwave returned an invalid response")
	}
	if status := strings.ToLower(stringValue(result["status"])); status != "success" {
		return nil, ErrRejected
	}
	return result, nil
}

func validateURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("invalid provider URL")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return "", errors.New("provider URL must use HTTPS")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func ReferenceFromResponse(response map[string]any) (string, string) {
	data, _ := response["data"].(map[string]any)
	id := stringValue(data["id"])
	reference := stringValue(data["reference"])
	if id == "" {
		id = stringValue(response["id"])
	}
	if reference == "" {
		reference = stringValue(response["reference"])
	}
	if id == "" && reference != "" {
		id = reference
	}
	if reference == "" && id != "" {
		reference = id
	}
	return id, reference
}

func HTTPStatus(err error) int {
	var providerErr *url.Error
	if errors.As(err, &providerErr) {
		return http.StatusBadGateway
	}
	if errors.Is(err, ErrDisabled) || errors.Is(err, ErrNotConfigured) {
		return http.StatusServiceUnavailable
	}
	if errors.Is(err, ErrInvalidRequest) {
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func IsDefinitiveFailure(err error) bool {
	return errors.Is(err, ErrDisabled) ||
		errors.Is(err, ErrNotConfigured) ||
		errors.Is(err, ErrRejected) ||
		errors.Is(err, ErrInvalidRequest)
}
