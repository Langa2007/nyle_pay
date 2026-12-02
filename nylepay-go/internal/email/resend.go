// Package email sends transactional messages through configured email providers.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

type Sender interface {
	Send(context.Context, string, string, string) error
}

type ResendClient struct {
	apiKey     string
	fromEmail  string
	baseURL    string
	httpClient *http.Client
}

func NewResendClient(cfg config.ResendConfig, httpClient *http.Client) *ResendClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.resend.com"
	}
	return &ResendClient{
		apiKey:     cfg.APIKey,
		fromEmail:  cfg.FromEmail,
		baseURL:    baseURL,
		httpClient: httpClient,
	}
}

func (c *ResendClient) Send(ctx context.Context, to, subject, htmlBody string) error {
	if strings.TrimSpace(c.apiKey) == "" {
		return errors.New("Resend API key is not configured")
	}
	if strings.TrimSpace(c.fromEmail) == "" || strings.TrimSpace(to) == "" || strings.TrimSpace(subject) == "" {
		return errors.New("email sender, recipient, and subject are required")
	}
	if err := validateBaseURL(c.baseURL); err != nil {
		return err
	}

	payload, err := json.Marshal(map[string]any{
		"from":    c.fromEmail,
		"to":      []string{to},
		"subject": subject,
		"html":    htmlBody,
	})
	if err != nil {
		return errors.New("email request could not be encoded")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/emails", bytes.NewReader(payload))
	if err != nil {
		return errors.New("email request could not be created")
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Content-Type", "application/json")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return errors.New("email provider request failed")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("email provider returned HTTP %d", response.StatusCode)
	}
	return nil
}

func (c *ResendClient) SendWelcome(ctx context.Context, to, fullName string) error {
	const welcome = `<div style="font-family:Arial,sans-serif;max-width:600px;margin:auto">
<h1>Welcome to NylePay</h1>
<p>Hi {{.Name}},</p>
<p>Your NylePay account is ready.</p>
</div>`
	tmpl, err := template.New("welcome").Parse(welcome)
	if err != nil {
		return errors.New("welcome email template is invalid")
	}
	var body bytes.Buffer
	if err := tmpl.Execute(&body, struct{ Name string }{Name: fullName}); err != nil {
		return errors.New("welcome email could not be rendered")
	}
	return c.Send(ctx, to, "Welcome to NylePay", body.String())
}

func validateBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("email provider base URL is invalid")
	}
	if parsed.Scheme != "https" {
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "http" || (host != "localhost" && host != "127.0.0.1" && host != "::1") {
			return errors.New("email provider base URL must use HTTPS")
		}
	}
	return nil
}
