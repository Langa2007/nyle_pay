package sms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

type Sender interface {
	Send(context.Context, string, string) error
}

type AfricaTalkingClient struct {
	apiKey     string
	username   string
	senderID   string
	endpoint   string
	httpClient *http.Client
}

func NewAfricaTalkingClient(cfg config.AfricaTalkingConfig, httpClient *http.Client) *AfricaTalkingClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://api.sandbox.africastalking.com/version1/messaging"
	}
	return &AfricaTalkingClient{
		apiKey:     cfg.APIKey,
		username:   cfg.Username,
		senderID:   cfg.SenderID,
		endpoint:   endpoint,
		httpClient: httpClient,
	}
}

func (c *AfricaTalkingClient) Send(ctx context.Context, to, message string) error {
	if strings.TrimSpace(c.apiKey) == "" || strings.TrimSpace(c.username) == "" {
		return errors.New("Africa's Talking credentials are not configured")
	}
	to = strings.TrimSpace(to)
	if to == "" || strings.TrimSpace(message) == "" {
		return errors.New("SMS recipient and message are required")
	}
	if !strings.HasPrefix(to, "+") {
		to = "+" + to
	}
	if !validE164(to) {
		return errors.New("SMS recipient must be an international phone number")
	}
	if err := validateEndpoint(c.endpoint); err != nil {
		return err
	}

	form := url.Values{
		"username": {c.username},
		"to":       {to},
		"message":  {message},
	}
	if strings.TrimSpace(c.senderID) != "" {
		form.Set("from", c.senderID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("SMS request could not be created")
	}
	request.Header.Set("apiKey", c.apiKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return errors.New("SMS provider request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return fmt.Errorf("SMS provider returned HTTP %d", response.StatusCode)
	}
	var result struct {
		SMSMessageData struct {
			Recipients []struct {
				Status     string `json:"status"`
				StatusCode int    `json:"statusCode"`
			} `json:"Recipients"`
		} `json:"SMSMessageData"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return errors.New("SMS provider returned an invalid response")
	}
	if len(result.SMSMessageData.Recipients) != 1 {
		return errors.New("SMS provider did not confirm delivery to the recipient")
	}
	recipient := result.SMSMessageData.Recipients[0]
	if !strings.EqualFold(recipient.Status, "Success") &&
		recipient.StatusCode != 101 && recipient.StatusCode != 102 {
		return errors.New("SMS provider did not accept the message")
	}
	return nil
}

func validE164(value string) bool {
	if len(value) < 9 || len(value) > 16 || value[0] != '+' || value[1] == '0' {
		return false
	}
	for _, character := range value[1:] {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("SMS provider endpoint is invalid")
	}
	if parsed.Scheme != "https" {
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "http" || (host != "localhost" && host != "127.0.0.1" && host != "::1") {
			return errors.New("SMS provider endpoint must use HTTPS")
		}
	}
	return nil
}
