package sms

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/config"
)

func TestAfricaTalkingSendsFormEncodedSmsWithCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/version1/messaging" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("apiKey") != "test-api-key" {
			t.Error("API key header was not set")
		}
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("unexpected content type %q", r.Header.Get("Content-Type"))
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			t.Fatal(err)
		}
		if form.Get("username") != "sandbox" || form.Get("to") != "+254712345678" ||
			form.Get("message") != "Your NylePay verification code is 123456" ||
			form.Get("from") != "NYLEPAY" {
			t.Errorf("unexpected form body: %v", form)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"SMSMessageData":{"Recipients":[{"status":"Success","statusCode":102}]}}`)
	}))
	defer server.Close()

	client := NewAfricaTalkingClient(config.AfricaTalkingConfig{
		APIKey: "test-api-key", Username: "sandbox", BaseURL: server.URL + "/version1/messaging",
		SenderID: "NYLEPAY",
	}, server.Client())
	if err := client.Send(context.Background(), "+254712345678", "Your NylePay verification code is 123456"); err != nil {
		t.Fatal(err)
	}
}

func TestAfricaTalkingRejectsProviderRecipientFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"SMSMessageData":{"Recipients":[{"status":"Failed","statusCode":403}]}}`)
	}))
	defer server.Close()

	client := NewAfricaTalkingClient(config.AfricaTalkingConfig{
		APIKey: "test-api-key", Username: "sandbox", BaseURL: server.URL + "/messaging",
	}, server.Client())
	if err := client.Send(context.Background(), "+254712345678", "code"); err == nil ||
		!strings.Contains(err.Error(), "did not accept") {
		t.Fatalf("expected provider recipient failure, got %v", err)
	}
}

func TestAfricaTalkingRejectsMissingCredentialsAndInsecureRemoteEndpoint(t *testing.T) {
	client := NewAfricaTalkingClient(config.AfricaTalkingConfig{
		Username: "sandbox", BaseURL: "https://api.example.test/messaging",
	}, nil)
	if err := client.Send(context.Background(), "+254712345678", "code"); err == nil ||
		!strings.Contains(err.Error(), "credentials are not configured") {
		t.Fatalf("expected missing credentials error, got %v", err)
	}

	client = NewAfricaTalkingClient(config.AfricaTalkingConfig{
		APIKey: "test-api-key", Username: "sandbox", BaseURL: "http://provider.example.test/messaging",
	}, nil)
	if err := client.Send(context.Background(), "+254712345678", "code"); err == nil ||
		!strings.Contains(err.Error(), "must use HTTPS") {
		t.Fatalf("expected insecure endpoint error, got %v", err)
	}
}
