package email

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nyle/nylepay/internal/config"
)

func TestResendClientSendsAuthenticatedEmail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-api-key" {
			t.Errorf("authorization header was not set")
		}
		var payload struct {
			From    string   `json:"from"`
			To      []string `json:"to"`
			Subject string   `json:"subject"`
			HTML    string   `json:"html"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.From != "NylePay <nylepay@example.test>" ||
			len(payload.To) != 1 || payload.To[0] != "user@example.test" ||
			payload.Subject != "Welcome" || payload.HTML != "<p>Welcome</p>" {
			t.Errorf("unexpected payload: %#v", payload)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	client := NewResendClient(config.ResendConfig{
		APIKey:    "test-api-key",
		FromEmail: "NylePay <nylepay@example.test>",
		BaseURL:   server.URL,
	}, server.Client())
	if err := client.Send(context.Background(), "user@example.test", "Welcome", "<p>Welcome</p>"); err != nil {
		t.Fatal(err)
	}
}

func TestResendClientRejectsRemoteHTTPAndMissingKey(t *testing.T) {
	client := NewResendClient(config.ResendConfig{
		APIKey:    "test-api-key",
		FromEmail: "nylepay@example.test",
		BaseURL:   "http://provider.example.test",
	}, nil)
	if err := client.Send(context.Background(), "user@example.test", "Welcome", "body"); err == nil {
		t.Fatal("expected remote HTTP base URL to be rejected")
	}

	client = NewResendClient(config.ResendConfig{FromEmail: "nylepay@example.test"}, nil)
	if err := client.Send(context.Background(), "user@example.test", "Welcome", "body"); err == nil ||
		!strings.Contains(err.Error(), "API key is not configured") {
		t.Fatalf("expected missing API key error, got %v", err)
	}
}

func TestWelcomeTemplateEscapesUserSuppliedName(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			HTML string `json:"html"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		body = payload.HTML
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	client := NewResendClient(config.ResendConfig{
		APIKey: "test-api-key", FromEmail: "nylepay@example.test", BaseURL: server.URL,
	}, server.Client())
	if err := client.SendWelcome(context.Background(), "user@example.test", `<script>alert(1)</script>`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("welcome template did not escape the user's name: %s", body)
	}
}

func TestAccountSecurityEmailTemplatesEscapeDynamicContent(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			HTML string `json:"html"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, payload.HTML)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	client := NewResendClient(config.ResendConfig{
		APIKey: "test-api-key", FromEmail: "nylepay@example.test", BaseURL: server.URL,
	}, server.Client())
	if err := client.SendBusinessAccessVerification(context.Background(), "user@example.test",
		`<script>alert(1)</script>`, "123456"); err != nil {
		t.Fatal(err)
	}
	if err := client.SendPasswordReset(context.Background(), "user@example.test",
		`<script>alert(1)</script>`, "https://business.example.test/reset?token=abc&source=email"); err != nil {
		t.Fatal(err)
	}
	if err := client.SendSecurityCode(context.Background(), "user@example.test",
		`<script>alert(1)</script>`, "profile update", "654321"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 3 {
		t.Fatalf("expected 3 security emails, got %d", len(bodies))
	}
	for _, body := range bodies {
		if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
			t.Fatalf("dynamic email content was not escaped: %s", body)
		}
	}
	if !strings.Contains(bodies[1], "https://business.example.test/reset?token=abc&amp;source=email") {
		t.Fatalf("reset link was not safely rendered: %s", bodies[1])
	}
}
