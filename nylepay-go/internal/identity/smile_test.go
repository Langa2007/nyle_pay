package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/config"
)

func TestSmileClientSubmitsIdentityAndReturnsOnlyJobReference(t *testing.T) {
	const partnerID, apiKey = "partner-test", "api-key-test"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/id_verification" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
		}
		expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(partnerID+":"+apiKey))
		if r.Header.Get("Authorization") != expectedAuth {
			t.Errorf("provider Authorization header = %q", r.Header.Get("Authorization"))
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		if payload["partner_id"] != partnerID || payload["country"] != "KE" ||
			payload["id_type"] != "PASSPORT" || payload["id_number"] != "P123456" ||
			payload["user_id"] != "NYLE_42" || payload["selfie_image"] != "aGVsbG8=" {
			t.Errorf("unexpected provider payload: %#v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"SmileJobID":"smile-job-42"}`))
	}))
	defer server.Close()

	client := NewSmileClient(config.SmileIdentityConfig{
		BaseURL: server.URL + "/v1", PartnerID: partnerID, APIKey: apiKey, LiveMode: true,
	}, server.Client())
	jobReference, err := client.Submit(context.Background(), 42, "PASSPORT", "P123456", "KE", "aGVsbG8=")
	if err != nil {
		t.Fatal(err)
	}
	if jobReference != "smile-job-42" {
		t.Fatalf("job reference = %q", jobReference)
	}
}

func TestSmileClientRejectsDisabledOrUnconfiguredProvider(t *testing.T) {
	disabled := NewSmileClient(config.SmileIdentityConfig{
		PartnerID: "partner", APIKey: "key", LiveMode: false,
	}, nil)
	if _, err := disabled.Submit(context.Background(), 1, "PASSPORT", "P123", "KE", ""); err != ErrSmileDisabled {
		t.Fatalf("disabled provider error = %v", err)
	}

	unconfigured := NewSmileClient(config.SmileIdentityConfig{LiveMode: true}, nil)
	if _, err := unconfigured.Submit(context.Background(), 1, "PASSPORT", "P123", "KE", ""); err != ErrSmileNotConfigured {
		t.Fatalf("unconfigured provider error = %v", err)
	}
}

func TestSmileClientDoesNotReturnProviderErrorBody(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "private provider detail", http.StatusBadRequest)
	}))
	defer server.Close()
	client := NewSmileClient(config.SmileIdentityConfig{
		BaseURL: server.URL, PartnerID: "partner", APIKey: "key", LiveMode: true,
	}, server.Client())
	_, err := client.Submit(context.Background(), 1, "PASSPORT", "P123", "KE", "")
	if err == nil || strings.Contains(err.Error(), "private provider detail") {
		t.Fatalf("provider error exposed its response body: %v", err)
	}
}

func TestSmileClientDoesNotFollowProviderRedirects(t *testing.T) {
	var redirectTargetCalled atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectTargetCalled.Store(true)
		_, _ = w.Write([]byte(`{"SmileJobID":"unexpected"}`))
	}))
	defer target.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	client := NewSmileClient(config.SmileIdentityConfig{
		BaseURL: source.URL, PartnerID: "partner", APIKey: "key", LiveMode: true,
	}, source.Client())
	_, err := client.Submit(context.Background(), 1, "PASSPORT", "P123", "KE", "")
	if err == nil || redirectTargetCalled.Load() {
		t.Fatalf("provider redirect was followed: err=%v targetCalled=%t", err, redirectTargetCalled.Load())
	}
}

func TestSmileClientVerifiesWebhookSignatureAndTimestamp(t *testing.T) {
	const partnerID, apiKey = "partner-test", "api-key-test"
	client := NewSmileClient(config.SmileIdentityConfig{
		PartnerID: partnerID, APIKey: apiKey, LiveMode: true,
	}, nil)
	timestamp := time.Now().UTC().Format(time.RFC3339)
	mac := hmac.New(sha256.New, []byte(apiKey))
	_, _ = mac.Write([]byte(timestamp + partnerID + "sid_request"))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	if !client.VerifyWebhook(timestamp, signature) {
		t.Fatal("valid Smile Identity webhook signature was rejected")
	}
	if client.VerifyWebhook(timestamp, signature+"tampered") {
		t.Fatal("tampered Smile Identity webhook signature was accepted")
	}

	staleTimestamp := time.Now().Add(-6 * time.Minute).UTC().Format(time.RFC3339)
	mac = hmac.New(sha256.New, []byte(apiKey))
	_, _ = mac.Write([]byte(staleTimestamp + partnerID + "sid_request"))
	staleSignature := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if client.VerifyWebhook(staleTimestamp, staleSignature) {
		t.Fatal("stale Smile Identity webhook was accepted")
	}
}
