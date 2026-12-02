package card

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

type PaystackClient struct {
	config config.PaystackConfig
	client *http.Client
}

type PaystackInitializeRequest struct {
	Email       string
	Amount      decimal.Decimal
	Currency    string
	Reference   string
	CallbackURL string
}

func NewPaystackClient(settings config.PaystackConfig, client *http.Client) *PaystackClient {
	if strings.TrimSpace(settings.BaseURL) == "" {
		settings.BaseURL = "https://api.paystack.co"
	}
	return &PaystackClient{config: settings, client: providerHTTPClient(client)}
}

func (c *PaystackClient) InitializeTransaction(
	ctx context.Context,
	input PaystackInitializeRequest,
) (map[string]any, error) {
	minorAmount := input.Amount.Mul(decimal.NewFromInt(100))
	if input.Amount.Sign() <= 0 || !minorAmount.Equal(minorAmount.Truncate(0)) ||
		strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.Currency) == "" ||
		strings.TrimSpace(input.Reference) == "" {
		return nil, ErrInvalidRequest
	}
	minorAmountInt64 := minorAmount.IntPart()
	if !decimal.NewFromInt(minorAmountInt64).Equal(minorAmount) {
		return nil, ErrInvalidRequest
	}
	if !c.config.LiveMode {
		return map[string]any{
			"status":  true,
			"message": "Authorization URL created (SANDBOX)",
			"data": map[string]any{
				"authorization_url": "https://checkout.paystack.com/sandbox",
				"access_code":       "SANDBOX_ACCESS_CODE",
				"reference":         input.Reference,
			},
		}, nil
	}
	if strings.TrimSpace(c.config.SecretKey) == "" {
		return nil, ErrNotConfigured
	}
	endpoint, err := providerURL(c.config.BaseURL, "/transaction/initialize")
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"email":        strings.TrimSpace(input.Email),
		"amount":       minorAmountInt64,
		"currency":     strings.TrimSpace(input.Currency),
		"reference":    strings.TrimSpace(input.Reference),
		"callback_url": input.CallbackURL,
	})
	if err != nil {
		return nil, fmt.Errorf("encode Paystack request: %w", err)
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+c.config.SecretKey)
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json")
	result, err := providerRequest(ctx, c.client, http.MethodPost, endpoint, bytes.NewReader(payload), headers)
	if err != nil {
		return nil, err
	}
	if accepted, ok := result["status"].(bool); ok && !accepted {
		return nil, ErrRejected
	}
	return result, nil
}

func (c *PaystackClient) VerifyTransaction(ctx context.Context, reference string) (map[string]any, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return nil, ErrInvalidRequest
	}
	if !c.config.LiveMode {
		return map[string]any{
			"status": true,
			"data": map[string]any{
				"status":    "success",
				"reference": reference,
				"amount":    10000,
				"currency":  "KES",
			},
		}, nil
	}
	if strings.TrimSpace(c.config.SecretKey) == "" {
		return nil, ErrNotConfigured
	}
	endpoint, err := providerURL(c.config.BaseURL, "/transaction/verify/")
	if err != nil {
		return nil, err
	}
	endpoint, err = providerPathSegment(endpoint, reference)
	if err != nil {
		return nil, err
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+c.config.SecretKey)
	headers.Set("Accept", "application/json")
	return providerRequest(ctx, c.client, http.MethodGet, endpoint, nil, headers)
}

func (c *PaystackClient) VerifyWebhookSignature(rawBody []byte, signature string) bool {
	if strings.TrimSpace(c.config.SecretKey) == "" || signature == "" {
		return false
	}
	mac := hmac.New(sha512.New, []byte(c.config.SecretKey))
	_, _ = mac.Write(rawBody)
	expected := []byte(hex.EncodeToString(mac.Sum(nil)))
	return hmac.Equal(expected, []byte(signature))
}

func PaystackMinorAmount(raw json.Number) (decimal.Decimal, error) {
	minorUnits, err := decimal.NewFromString(raw.String())
	if err != nil || !minorUnits.Equal(minorUnits.Truncate(0)) {
		return decimal.Zero, errors.New("invalid Paystack amount")
	}
	return minorUnits.Div(decimal.NewFromInt(100)), nil
}
