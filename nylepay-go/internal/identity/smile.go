package identity

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

var (
	ErrSmileDisabled      = errors.New("identity verification is disabled")
	ErrSmileNotConfigured = errors.New("identity verification provider is not configured")
)

type SmileSubmitter interface {
	Submit(context.Context, int64, string, string, string, string) (string, error)
}

type SmileWebhookVerifier interface {
	VerifyWebhook(timestamp, signature string) bool
}

type SmileClient struct {
	config config.SmileIdentityConfig
	client *http.Client
}

func NewSmileClient(settings config.SmileIdentityConfig, client *http.Client) *SmileClient {
	if settings.BaseURL == "" {
		settings.BaseURL = "https://api.smileidentity.com/v1"
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	clientCopy := *client
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &SmileClient{config: settings, client: &clientCopy}
}

func (c *SmileClient) Submit(
	ctx context.Context,
	userID int64,
	documentType, documentNumber, country, selfieBase64 string,
) (string, error) {
	if !c.config.LiveMode {
		return "", ErrSmileDisabled
	}
	if c.config.PartnerID == "" || c.config.APIKey == "" {
		return "", ErrSmileNotConfigured
	}

	baseURL, err := url.Parse(strings.TrimRight(c.config.BaseURL, "/"))
	if err != nil || baseURL.Scheme != "https" || baseURL.Host == "" ||
		baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" {
		return "", errors.New("identity provider URL must use HTTPS")
	}
	baseURL.Path = strings.TrimRight(baseURL.Path, "/") + "/id_verification"

	payload := map[string]any{
		"partner_id": c.config.PartnerID,
		"job_type":   1,
		"country":    strings.ToUpper(country),
		"id_type":    documentType,
		"id_number":  documentNumber,
		"user_id":    "NYLE_" + strconv.FormatInt(userID, 10),
	}
	if selfieBase64 != "" {
		payload["selfie_image"] = selfieBase64
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode identity request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL.String(), bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create identity request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString(
		[]byte(c.config.PartnerID+":"+c.config.APIKey),
	))

	response, err := c.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("submit identity verification: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read identity provider response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("identity provider returned HTTP %d", response.StatusCode)
	}

	var result map[string]any
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return "", errors.New("identity provider returned an invalid response")
	}
	jobReference := strings.TrimSpace(fmt.Sprint(result["SmileJobID"]))
	if jobReference == "" || jobReference == "<nil>" || jobReference == "UNKNOWN" {
		return "", errors.New("identity provider response did not include a job reference")
	}
	return jobReference, nil
}

func (c *SmileClient) VerifyWebhook(timestamp, signature string) bool {
	if c.config.PartnerID == "" || c.config.APIKey == "" || timestamp == "" || signature == "" {
		return false
	}
	sentAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil || time.Since(sentAt) > 5*time.Minute || time.Until(sentAt) > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(c.config.APIKey))
	_, _ = mac.Write([]byte(timestamp + c.config.PartnerID + "sid_request"))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}
