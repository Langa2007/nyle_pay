package card

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

const stripeWebhookTolerance = 5 * time.Minute

type StripeClient struct {
	config config.StripeConfig
	client *http.Client
}

type StripeWebhookEvent struct {
	Type     string
	ObjectID string
	Amount   int64
	Currency string
}

func NewStripeClient(settings config.StripeConfig, client *http.Client) *StripeClient {
	if strings.TrimSpace(settings.BaseURL) == "" {
		settings.BaseURL = "https://api.stripe.com"
	}
	return &StripeClient{config: settings, client: providerHTTPClient(client)}
}

func (c *StripeClient) CreatePaymentIntent(
	ctx context.Context,
	amountCents int64,
	currency, description, idempotencyKey string,
) (map[string]any, error) {
	if amountCents <= 0 || strings.TrimSpace(currency) == "" || strings.TrimSpace(idempotencyKey) == "" {
		return nil, ErrInvalidRequest
	}
	if !c.config.LiveMode {
		return map[string]any{
			"id":            "pi_SANDBOX_" + idempotencyKey,
			"client_secret": "pi_SANDBOX_secret_test",
			"status":        "requires_payment_method",
			"amount":        amountCents,
			"currency":      strings.ToLower(currency),
		}, nil
	}
	if strings.TrimSpace(c.config.SecretKey) == "" {
		return nil, ErrNotConfigured
	}
	endpoint, err := providerURL(c.config.BaseURL, "/v1/payment_intents")
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"amount":                    {strconv.FormatInt(amountCents, 10)},
		"currency":                  {strings.ToLower(strings.TrimSpace(currency))},
		"description":               {description},
		"payment_method_types[0]":   {"card"},
		"metadata[idempotency_key]": {idempotencyKey},
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+c.config.SecretKey)
	headers.Set("Content-Type", "application/x-www-form-urlencoded")
	headers.Set("Accept", "application/json")
	headers.Set("Idempotency-Key", idempotencyKey)
	result, err := providerRequest(ctx, c.client, http.MethodPost, endpoint, strings.NewReader(form.Encode()), headers)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *StripeClient) VerifyWebhook(rawPayload, signatureHeader string) (StripeWebhookEvent, error) {
	if !verifyStripeSignature(c.config.WebhookSecret, rawPayload, signatureHeader, time.Now()) {
		return StripeWebhookEvent{}, ErrInvalidSignature
	}
	var payload struct {
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID       string      `json:"id"`
				Amount   json.Number `json:"amount"`
				Currency string      `json:"currency"`
			} `json:"object"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(strings.NewReader(rawPayload))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return StripeWebhookEvent{}, errors.New("invalid Stripe event")
	}
	event := StripeWebhookEvent{
		Type:     payload.Type,
		ObjectID: payload.Data.Object.ID,
		Currency: payload.Data.Object.Currency,
	}
	if payload.Data.Object.Amount != "" {
		amount, err := strconv.ParseInt(payload.Data.Object.Amount.String(), 10, 64)
		if err != nil {
			return StripeWebhookEvent{}, errors.New("invalid Stripe event amount")
		}
		event.Amount = amount
	}
	if event.Type == "payment_intent.succeeded" &&
		(event.ObjectID == "" || event.Amount <= 0 || event.Currency == "") {
		return StripeWebhookEvent{}, errors.New("Stripe payment intent event is incomplete")
	}
	return event, nil
}

func verifyStripeSignature(secret, rawPayload, signatureHeader string, now time.Time) bool {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(signatureHeader) == "" {
		return false
	}
	var timestamp int64
	var signatures [][]byte
	for _, field := range strings.Split(signatureHeader, ",") {
		key, value, found := strings.Cut(strings.TrimSpace(field), "=")
		if !found {
			continue
		}
		switch key {
		case "t":
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return false
			}
			timestamp = parsed
		case "v1":
			signature, err := hex.DecodeString(value)
			if err == nil {
				signatures = append(signatures, signature)
			}
		}
	}
	if timestamp == 0 || len(signatures) == 0 ||
		now.Sub(time.Unix(timestamp, 0)) > stripeWebhookTolerance ||
		time.Unix(timestamp, 0).Sub(now) > stripeWebhookTolerance {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", timestamp, rawPayload)
	expected := mac.Sum(nil)
	for _, signature := range signatures {
		if hmac.Equal(expected, signature) {
			return true
		}
	}
	return false
}
