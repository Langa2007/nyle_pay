package card

import (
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
)

var (
	ErrNotConfigured    = errors.New("card provider credentials are not configured")
	ErrInvalidRequest   = errors.New("invalid card payment request")
	ErrRejected         = errors.New("card provider rejected the request")
	ErrInvalidSignature = errors.New("invalid card webhook signature")
)

const maxProviderResponseBytes = 1 << 20

func providerHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	copy := *client
	if copy.Timeout <= 0 {
		copy.Timeout = 15 * time.Second
	}
	copy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &copy
}

func providerURL(rawBase, endpoint string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(rawBase))
	if err != nil || base.Host == "" || base.User != nil ||
		base.RawQuery != "" || base.Fragment != "" ||
		(base.Scheme != "https" && !(base.Scheme == "http" && isLoopbackHost(base.Hostname()))) {
		return "", ErrNotConfigured
	}
	base.Path = strings.TrimRight(base.Path, "/") + endpoint
	base.RawPath = ""
	return base.String(), nil
}

func providerPathSegment(rawEndpoint, segment string) (string, error) {
	endpoint, err := url.Parse(rawEndpoint)
	if err != nil {
		return "", ErrInvalidRequest
	}
	escapedPath := endpoint.EscapedPath() + url.PathEscape(segment)
	decodedPath, err := url.PathUnescape(escapedPath)
	if err != nil {
		return "", ErrInvalidRequest
	}
	endpoint.Path = decodedPath
	endpoint.RawPath = escapedPath
	return endpoint.String(), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func providerRequest(
	ctx context.Context,
	client *http.Client,
	method, endpoint string,
	body io.Reader,
	headers http.Header,
) (map[string]any, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("create card provider request: %w", err)
	}
	request.Header = headers.Clone()
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("card provider request failed")
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, maxProviderResponseBytes+1))
	if err != nil {
		return nil, errors.New("read card provider response")
	}
	if len(responseBody) > maxProviderResponseBytes {
		return nil, errors.New("card provider response is too large")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		if response.StatusCode >= http.StatusBadRequest && response.StatusCode < http.StatusInternalServerError {
			return nil, ErrRejected
		}
		return nil, fmt.Errorf("card provider returned HTTP %d", response.StatusCode)
	}
	var result map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(responseBody)))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, errors.New("card provider returned an invalid response")
	}
	return result, nil
}
