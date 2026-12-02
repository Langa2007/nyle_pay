package mpesa

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/config"
	"github.com/shopspring/decimal"
)

type Client struct {
	config     config.MpesaConfig
	httpClient *http.Client
	baseURL    string
}

type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("M-Pesa returned HTTP %d", e.StatusCode)
}

type B2CInitiationError struct {
	requestSent bool
	definitive  bool
	err         error
}

type B2BInitiationError struct {
	requestSent bool
	definitive  bool
	err         error
}

func (e *B2CInitiationError) Error() string {
	return e.err.Error()
}

func (e *B2CInitiationError) Unwrap() error {
	return e.err
}

func (e *B2BInitiationError) Error() string {
	return e.err.Error()
}

func (e *B2BInitiationError) Unwrap() error {
	return e.err
}

func IsDefinitiveB2CFailure(err error) bool {
	var initiationError *B2CInitiationError
	return errors.As(err, &initiationError) && (!initiationError.requestSent || initiationError.definitive)
}

func IsDefinitiveB2BFailure(err error) bool {
	var initiationError *B2BInitiationError
	return errors.As(err, &initiationError) && (!initiationError.requestSent || initiationError.definitive)
}

func NewClient(cfg config.MpesaConfig, httpClient *http.Client, baseURLOverride string) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	baseURL := baseURLOverride
	if baseURL == "" {
		baseURL = cfg.BaseURL
	}
	return &Client{
		config:     cfg,
		httpClient: httpClient,
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

func (c *Client) InitiateSTKPush(ctx context.Context, phone string, amount decimal.Decimal, reference string) (map[string]any, error) {
	phone, err := NormalizePhoneNumber(phone)
	if err != nil {
		return nil, err
	}
	if err := c.validateConfig(true); err != nil {
		return nil, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}

	timestamp := time.Now().Format("20060102150405")
	password := base64.StdEncoding.EncodeToString([]byte(c.config.Shortcode + c.config.Passkey + timestamp))
	transactionType := c.config.STKTransactionType
	if transactionType == "" {
		transactionType = "CustomerPayBillOnline"
	}
	body := map[string]any{
		"BusinessShortCode": c.config.Shortcode,
		"Password":          password,
		"Timestamp":         timestamp,
		"TransactionType":   transactionType,
		"Amount":            int32(amount.IntPart()),
		"PartyA":            phone,
		"PartyB":            c.config.Shortcode,
		"PhoneNumber":       phone,
		"CallBackURL":       c.config.CallbackURL,
		"AccountReference":  reference,
		"TransactionDesc":   "NylePay Deposit",
	}
	return c.providerRequest(ctx, http.MethodPost, "/mpesa/stkpush/v1/processrequest", token, body)
}

func (c *Client) CheckSTKStatus(ctx context.Context, checkoutRequestID string) (map[string]any, error) {
	if strings.TrimSpace(checkoutRequestID) == "" {
		return nil, errors.New("checkout request ID is required")
	}
	if err := c.validateConfig(true); err != nil {
		return nil, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	timestamp := time.Now().Format("20060102150405")
	password := base64.StdEncoding.EncodeToString([]byte(c.config.Shortcode + c.config.Passkey + timestamp))
	body := map[string]any{
		"BusinessShortCode": c.config.Shortcode,
		"Password":          password,
		"Timestamp":         timestamp,
		"CheckoutRequestID": checkoutRequestID,
	}
	return c.providerRequest(ctx, http.MethodPost, "/mpesa/stkpushquery/v1/query", token, body)
}

func (c *Client) InitiateB2C(ctx context.Context, phone string, amount decimal.Decimal, remarks string) (map[string]any, error) {
	phone, err := NormalizePhoneNumber(phone)
	if err != nil {
		return nil, &B2CInitiationError{err: err}
	}
	if amount.Sign() <= 0 {
		return nil, &B2CInitiationError{err: errors.New("amount must be greater than zero")}
	}
	if err := c.validateB2CConfig(); err != nil {
		return nil, &B2CInitiationError{err: err}
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, &B2CInitiationError{err: err}
	}
	body := map[string]any{
		"InitiatorName":      c.config.InitiatorName,
		"SecurityCredential": c.config.SecurityCredential,
		"CommandID":          "BusinessPayment",
		"Amount":             decimalPreservingScale(amount),
		"PartyA":             c.config.Shortcode,
		"PartyB":             phone,
		"Remarks":            remarks,
		"QueueTimeOutURL":    callbackURLWithToken(c.config.TimeoutURL, c.config.WebhookSecret),
		"ResultURL":          callbackURLWithToken(c.config.ResultURL, c.config.WebhookSecret),
		"Occasion":           "NylePay Withdrawal",
	}
	result, err := c.providerRequest(ctx, http.MethodPost, "/mpesa/b2c/v1/paymentrequest", token, body)
	if err != nil {
		definitive := false
		var statusError *HTTPStatusError
		if errors.As(err, &statusError) && statusError.StatusCode >= 400 && statusError.StatusCode < 500 {
			definitive = true
		}
		return nil, &B2CInitiationError{requestSent: true, definitive: definitive, err: err}
	}
	if result == nil {
		result = make(map[string]any)
	}
	result["transactionType"] = "B2C"
	result["timestamp"] = time.Now().Local().Format("2006-01-02T15:04:05.999999999")
	return result, nil
}

func (c *Client) InitiateB2B(
	ctx context.Context,
	commandID, recipient, accountReference string,
	amount decimal.Decimal,
	remarks string,
) (map[string]any, error) {
	commandID = strings.TrimSpace(commandID)
	if commandID != "BusinessBuyGoods" && commandID != "BusinessPayBill" {
		return nil, &B2BInitiationError{err: errors.New("unsupported M-Pesa B2B command")}
	}
	recipient = strings.TrimSpace(recipient)
	accountReference = strings.TrimSpace(accountReference)
	if recipient == "" || accountReference == "" {
		return nil, &B2BInitiationError{err: errors.New("M-Pesa B2B recipient and account reference are required")}
	}
	if amount.Sign() <= 0 || !amount.Equal(amount.Truncate(0)) {
		return nil, &B2BInitiationError{err: errors.New("M-Pesa B2B amount must be a positive whole number")}
	}
	if err := c.validateB2BConfig(); err != nil {
		return nil, &B2BInitiationError{err: err}
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, &B2BInitiationError{err: err}
	}
	if strings.TrimSpace(remarks) == "" {
		remarks = "NylePay local payment"
	}
	body := map[string]any{
		"Initiator":              c.config.InitiatorName,
		"SecurityCredential":     c.config.SecurityCredential,
		"CommandID":              commandID,
		"SenderIdentifierType":   "4",
		"RecieverIdentifierType": "4",
		"Amount":                 amount.IntPart(),
		"PartyA":                 c.config.Shortcode,
		"PartyB":                 recipient,
		"Remarks":                remarks,
		"QueueTimeOutURL":        callbackURLWithToken(c.config.TimeoutURL, c.config.WebhookSecret),
		"ResultURL":              callbackURLWithToken(c.config.B2BResultURL, c.config.WebhookSecret),
		"AccountReference":       accountReference,
	}
	if commandID == "BusinessBuyGoods" {
		body["RecieverIdentifierType"] = "2"
	}
	result, err := c.providerRequest(ctx, http.MethodPost, "/mpesa/b2b/v1/paymentrequest", token, body)
	if err != nil {
		definitive := false
		var statusError *HTTPStatusError
		if errors.As(err, &statusError) && statusError.StatusCode >= 400 && statusError.StatusCode < 500 {
			definitive = true
		}
		return nil, &B2BInitiationError{requestSent: true, definitive: definitive, err: err}
	}
	if result == nil {
		result = make(map[string]any)
	}
	return result, nil
}

func decimalPreservingScale(amount decimal.Decimal) string {
	exponent := amount.Exponent()
	if exponent < 0 && exponent >= -18 {
		return amount.StringFixed(-exponent)
	}
	return amount.String()
}

func (c *Client) VerifyB2CCallbackToken(token string) bool {
	secret := c.config.WebhookSecret
	return secret != "" && subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}

func callbackURLWithToken(rawURL, token string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	query := parsed.Query()
	query.Set("token", token)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func NormalizePhoneNumber(raw string) (string, error) {
	phone := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
	phone = strings.TrimPrefix(phone, "+")
	switch {
	case len(phone) == 10 && strings.HasPrefix(phone, "07"):
		phone = "254" + phone[1:]
	case len(phone) == 9 && strings.HasPrefix(phone, "7"):
		phone = "254" + phone
	case len(phone) == 12 && strings.HasPrefix(phone, "2547"):
		// Already normalized.
	default:
		return "", errors.New("invalid M-Pesa phone number; use 2547XXXXXXXX")
	}
	for _, digit := range phone {
		if digit < '0' || digit > '9' {
			return "", errors.New("invalid M-Pesa phone number; use 2547XXXXXXXX")
		}
	}
	return phone, nil
}

func (c *Client) validateConfig(requirePasskey bool) error {
	if err := c.validateCredentials(); err != nil {
		return err
	}
	if requirePasskey && c.config.Passkey == "" {
		return errors.New("M-Pesa passkey is not configured")
	}
	if !validCallbackURL(c.config.CallbackURL) {
		return errors.New("M-Pesa callback URL is not configured")
	}
	return nil
}

func (c *Client) validateB2CConfig() error {
	if err := c.validateCredentials(); err != nil {
		return err
	}
	if strings.TrimSpace(c.config.InitiatorName) == "" ||
		strings.TrimSpace(c.config.SecurityCredential) == "" ||
		strings.EqualFold(strings.TrimSpace(c.config.SecurityCredential), "your-security-credential") {
		return errors.New("M-Pesa B2C credentials are not configured")
	}
	if len([]byte(strings.TrimSpace(c.config.WebhookSecret))) < 32 ||
		!validCallbackURL(c.config.ResultURL) || !validCallbackURL(c.config.TimeoutURL) {
		return errors.New("M-Pesa B2C callback URLs are not configured")
	}
	return nil
}

func (c *Client) validateB2BConfig() error {
	if err := c.validateCredentials(); err != nil {
		return err
	}
	if strings.TrimSpace(c.config.InitiatorName) == "" ||
		strings.TrimSpace(c.config.SecurityCredential) == "" ||
		strings.EqualFold(strings.TrimSpace(c.config.SecurityCredential), "your-security-credential") {
		return errors.New("M-Pesa B2B credentials are not configured")
	}
	if len([]byte(strings.TrimSpace(c.config.WebhookSecret))) < 32 ||
		!validCallbackURL(c.config.B2BResultURL) || !validCallbackURL(c.config.TimeoutURL) {
		return errors.New("M-Pesa B2B callback URLs are not configured")
	}
	return nil
}

func (c *Client) validateCredentials() error {
	if c.config.ConsumerKey == "" || c.config.ConsumerSecret == "" || c.config.Shortcode == "" {
		return errors.New("M-Pesa credentials are not configured")
	}
	parsed, err := url.Parse(c.baseURL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("M-Pesa API base URL is not configured")
	}
	if parsed.Scheme != "https" {
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "http" || (host != "localhost" && host != "127.0.0.1" && host != "::1") {
			return errors.New("M-Pesa API base URL must use HTTPS")
		}
	}
	return nil
}

func validCallbackURL(value string) bool {
	callback, err := url.Parse(value)
	return err == nil && (callback.Scheme == "https" || callback.Scheme == "http") &&
		callback.Host != "" && callback.Hostname() != "yourdomain.com"
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	endpoint := c.baseURL + "/oauth/v1/generate?grant_type=client_credentials"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", errors.New("M-Pesa OAuth request could not be created")
	}
	request.SetBasicAuth(c.config.ConsumerKey, c.config.ConsumerSecret)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", errors.New("M-Pesa OAuth request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var result struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", errors.New("M-Pesa OAuth returned an invalid response")
	}
	if result.AccessToken == "" {
		return "", errors.New("M-Pesa OAuth response omitted access_token")
	}
	return result.AccessToken, nil
}

func (c *Client) providerRequest(ctx context.Context, method, path, token string, body map[string]any) (map[string]any, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("M-Pesa request could not be created")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, errors.New("M-Pesa request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &HTTPStatusError{StatusCode: response.StatusCode}
	}
	var result map[string]any
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, errors.New("M-Pesa returned an invalid response")
	}
	return result, nil
}
