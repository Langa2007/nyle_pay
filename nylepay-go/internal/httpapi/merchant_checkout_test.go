package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type merchantCheckoutTestBackend struct {
	*fakeBackend
	merchant          models.Merchant
	session           models.CheckoutSession
	registered        models.Merchant
	createdSession    models.CheckoutSession
	walletPaymentCall int
	callbackCalls     int
	callbackResult    string
	callbackAmount     *decimal.Decimal
}

func (f *merchantCheckoutTestBackend) RegisterMerchant(_ context.Context, merchant models.Merchant) (models.Merchant, error) {
	merchant.ID = 9
	merchant.Status = "PENDING"
	merchant.KycStatus = "NONE"
	f.registered = merchant
	f.merchant = merchant
	return merchant, nil
}

func (f *merchantCheckoutTestBackend) MerchantByUserID(_ context.Context, userID int64) (models.Merchant, error) {
	if f.merchant.ID == 0 || f.merchant.UserID != userID {
		return models.Merchant{}, store.ErrNotFound
	}
	return f.merchant, nil
}

func (f *merchantCheckoutTestBackend) MerchantByID(_ context.Context, merchantID int64) (models.Merchant, error) {
	if f.merchant.ID != merchantID {
		return models.Merchant{}, store.ErrNotFound
	}
	return f.merchant, nil
}

func (f *merchantCheckoutTestBackend) UpdateMerchantSettlementAccount(
	_ context.Context, _ int64, _ string, _ string, _ string, _ string, _ string,
) error {
	return nil
}

func (f *merchantCheckoutTestBackend) CreateMerchantCheckoutSession(
	_ context.Context, session models.CheckoutSession,
) (models.CheckoutSession, error) {
	session.ID = 11
	f.createdSession = session
	f.session = session
	return session, nil
}

func (f *merchantCheckoutTestBackend) MerchantCheckoutSessions(
	_ context.Context, _ int64,
) ([]models.CheckoutSession, error) {
	return []models.CheckoutSession{f.session}, nil
}

func (f *merchantCheckoutTestBackend) CheckoutSessionByReference(
	_ context.Context, reference string,
) (models.CheckoutSession, string, error) {
	if f.session.Reference != reference {
		return models.CheckoutSession{}, "", store.ErrNotFound
	}
	return f.session, f.merchant.BusinessName, nil
}

func (f *merchantCheckoutTestBackend) CheckoutSessionByProviderIntentID(
	_ context.Context, intentID string,
) (models.CheckoutSession, error) {
	if f.session.ProviderIntentID != intentID {
		return models.CheckoutSession{}, store.ErrNotFound
	}
	return f.session, nil
}

func (f *merchantCheckoutTestBackend) UpdateCheckoutPaymentDetails(
	_ context.Context, _ string, method, email, phone string,
) error {
	f.session.PaymentMethod, f.session.CustomerEmail, f.session.CustomerPhone = method, email, phone
	return nil
}

func (f *merchantCheckoutTestBackend) SetCheckoutProviderIntent(
	_ context.Context, _ string, provider, intentID string,
) error {
	f.session.Provider, f.session.ProviderIntentID = provider, intentID
	return nil
}

func (f *merchantCheckoutTestBackend) ExpireCheckoutSession(_ context.Context, _ string) error {
	f.session.Status = "EXPIRED"
	return nil
}

func (f *merchantCheckoutTestBackend) CheckoutWalletPayment(
	_ context.Context, _ string, customerID int64,
) (models.CheckoutSession, error) {
	f.walletPaymentCall++
	f.session.Status = "COMPLETED"
	f.session.CustomerID = &customerID
	f.session.Provider = "NYLEPAY_WALLET"
	return f.session, nil
}

func (f *merchantCheckoutTestBackend) InitiateMerchantRefund(
	_ context.Context, _, _ int64, _ *decimal.Decimal, _ string,
) (models.Refund, error) {
	return models.Refund{ID: 2, Status: "SUCCEEDED"}, nil
}

func (f *merchantCheckoutTestBackend) ActivateMerchant(
	_ context.Context, merchantID int64,
) (models.Merchant, error) {
	if merchantID != f.merchant.ID {
		return models.Merchant{}, store.ErrNotFound
	}
	f.merchant.Status = "ACTIVE"
	return f.merchant, nil
}

func (f *merchantCheckoutTestBackend) CreatePendingMpesaDeposit(
	_ context.Context, _ int64, _ decimal.Decimal, _ string,
) (models.Transaction, error) {
	return models.Transaction{}, nil
}

func (f *merchantCheckoutTestBackend) TransactionByExternalID(
	_ context.Context, _ string,
) (models.Transaction, error) {
	return models.Transaction{}, store.ErrNotFound
}

func (f *merchantCheckoutTestBackend) SettleMpesaCallback(
	_ context.Context, _, resultCode, _, _ string, callbackAmount *decimal.Decimal, _ map[string]any,
) (bool, error) {
	f.callbackCalls++
	f.callbackResult = resultCode
	f.callbackAmount = callbackAmount
	if resultCode == "0" &&
		(!f.session.Amount.Equal(f.session.Amount.Truncate(0)) ||
			callbackAmount == nil || !callbackAmount.Equal(f.session.Amount.Ceil())) {
		f.session.Status = "PENDING_REVIEW"
	} else if resultCode == "0" {
		f.session.Status = "COMPLETED"
	} else {
		f.session.Status = "FAILED"
	}
	return true, nil
}

type merchantCheckoutTestMpesa struct {
	initiateCalls int
}

func (f *merchantCheckoutTestMpesa) InitiateSTKPush(
	_ context.Context, _ string, _ decimal.Decimal, _ string,
) (map[string]any, error) {
	f.initiateCalls++
	return map[string]any{"CheckoutRequestID": "MPESA-REQ-11"}, nil
}

func (f *merchantCheckoutTestMpesa) CheckSTKStatus(
	_ context.Context, requestID string,
) (map[string]any, error) {
	return map[string]any{"CheckoutRequestID": requestID, "ResultCode": "0"}, nil
}

func newMerchantCheckoutTestServer(t *testing.T) (*Server, *merchantCheckoutTestBackend, string) {
	t.Helper()
	backend := &merchantCheckoutTestBackend{
		fakeBackend: &fakeBackend{user: models.User{
			ID: 1, FullName: "Ada Lovelace", Email: "ada@example.com", Role: "USER",
		}},
		merchant: models.Merchant{
			ID: 9, UserID: 1, BusinessName: "Example Shop", BusinessEmail: "payments@example.com",
			PublicKey: "npy_pub_test", WebhookURL: "https://merchant.example.test/events",
			WebhookSecret: "private-webhook-secret", EncryptedSecretKey: "encrypted-private-secret",
			Status: "ACTIVE", KycStatus: "VERIFIED", FeePercent: decimal.RequireFromString("1.5"),
			PendingSettlement: decimal.RequireFromString("20"), SettlementCurrency: "KES",
		},
		session: models.CheckoutSession{
			ID: 11, MerchantID: 9, Amount: decimal.NewFromInt(250), Currency: "KES",
			Description: "Order #12", Reference: "NPY-LNK-TEST", Status: "PENDING",
			CreatedAt: time.Now(), ExpiresAt: timePointer(time.Now().Add(time.Hour)),
			RedirectURL: "https://merchant.example.test/return",
		},
	}
	const jwtSecret = "test-secret-with-32-bytes-long-enough"
	server := New(backend, jwtSecret, time.Hour)
	server.encryptionSecretKey = "encryption-secret-with-at-least-32-bytes"
	server.checkoutDomain = "https://checkout.example.test"
	server.paystackPublicKey = "pk_test_checkout_public"
	token, err := auth.Issue([]byte(jwtSecret), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return server, backend, token
}

func TestMerchantRegistrationRevealsSecretsOnceAndProfileHidesThem(t *testing.T) {
	server, backend, token := newMerchantCheckoutTestServer(t)
	request := httptest.NewRequest(http.MethodPost, "/api/merchant/register", strings.NewReader(
		`{"businessName":"New Shop","businessEmail":"shop@example.com","webhookUrl":"https://shop.example.com/events"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("register status = %d, body = %s", response.Code, response.Body)
	}
	var registration struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &registration); err != nil {
		t.Fatal(err)
	}
	secretKey, ok := registration.Data["secretKey"].(string)
	if !ok || secretKey == "" || registration.Data["webhookSecret"] != backend.registered.WebhookSecret {
		t.Fatalf("one-time credentials missing from registration response: %+v", registration.Data)
	}
	decrypted, err := secretstore.DecryptAESGCM(server.encryptionSecretKey, backend.registered.EncryptedSecretKey)
	if err != nil || string(decrypted) != secretKey {
		t.Fatalf("merchant secret was not encrypted at rest: err=%v", err)
	}
	clear(decrypted)

	profileRequest := httptest.NewRequest(http.MethodGet, "/api/merchant/profile", nil)
	profileRequest.Header.Set("Authorization", "Bearer "+token)
	profileResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(profileResponse, profileRequest)
	if profileResponse.Code != http.StatusOK {
		t.Fatalf("profile status = %d, body = %s", profileResponse.Code, profileResponse.Body)
	}
	if strings.Contains(profileResponse.Body.String(), "webhookSecret") ||
		strings.Contains(profileResponse.Body.String(), "secretKey") ||
		strings.Contains(profileResponse.Body.String(), "encrypted-private-secret") {
		t.Fatalf("merchant profile exposed credentials: %s", profileResponse.Body)
	}
}

func TestHostedCheckoutAndSessionArePublicAndServeEmbeddedAssets(t *testing.T) {
	server, _, _ := newMerchantCheckoutTestServer(t)
	redirectRequest := httptest.NewRequest(http.MethodGet, "/checkout/NPY-LNK-TEST", nil)
	redirectResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(redirectResponse, redirectRequest)
	if redirectResponse.Code != http.StatusFound ||
		redirectResponse.Header().Get("Location") != "/checkout/index.html?ref=NPY-LNK-TEST" {
		t.Fatalf("hosted checkout redirect = %d %q", redirectResponse.Code, redirectResponse.Header().Get("Location"))
	}

	for _, path := range []string{
		"/checkout/index.html", "/checkout/checkout.js", "/checkout/checkout.css",
		"/api/merchant/pay/NPY-LNK-TEST", "/api/merchant/pay/NPY-LNK-TEST/status",
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("public GET %s status = %d, body = %s", path, response.Code, response.Body)
		}
		if path == "/checkout/index.html" &&
			!strings.Contains(response.Body.String(), `window.PAYSTACK_PUBLIC_KEY = "pk_test_checkout_public"`) {
			t.Errorf("checkout page did not inject configured public key: %s", response.Body)
		}
		if strings.Contains(response.Body.String(), "encrypted-private-secret") ||
			strings.Contains(response.Body.String(), "private-webhook-secret") {
			t.Errorf("public checkout response exposed merchant credentials at %s", path)
		}
		if path == "/checkout/checkout.js" && strings.Contains(response.Body.String(), "pk_test_mock") {
			t.Error("checkout page must not fall back to a fake Paystack key")
		}
	}
}

func TestPaymentLinkUsesConfiguredCheckoutDomain(t *testing.T) {
	server, backend, token := newMerchantCheckoutTestServer(t)
	request := httptest.NewRequest(http.MethodPost, "/api/merchant/payment-link", strings.NewReader(
		`{"amount":125.50,"currency":"KES","description":"Order 12","redirectUrl":"https://shop.example.test/return","expiryMinutes":30}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("payment-link status = %d, body = %s", response.Code, response.Body)
	}
	if !strings.HasPrefix(backend.createdSession.Reference, "NPY-LNK-") ||
		backend.createdSession.Currency != "KES" ||
		backend.createdSession.Amount.String() != "125.5" ||
		backend.createdSession.ExpiresAt == nil {
		t.Fatalf("payment link session fields are incorrect: %+v", backend.createdSession)
	}
	if !strings.Contains(response.Body.String(), "https://checkout.example.test/checkout/") {
		t.Fatalf("payment URL did not use configured checkout domain: %s", response.Body)
	}
}

func TestMerchantPaymentsRefundAndSettlementRoutes(t *testing.T) {
	server, backend, token := newMerchantCheckoutTestServer(t)
	seedVerifiedOTP(backend.fakeBackend, "SETTLEMENT_ACCOUNT")
	tests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/merchant/payments", ""},
		{http.MethodPost, "/api/merchant/refund", `{"transactionId":12,"reason":"CUSTOMER_REQUEST"}`},
		{http.MethodPost, "/api/merchant/settlement-account", `{"type":"MPESA","phone":"254712345678"}`},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("%s %s status = %d, body = %s", test.method, test.path, response.Code, response.Body)
		}
	}
}

func TestWalletCheckoutRequiresMatchingAuthenticatedUser(t *testing.T) {
	server, backend, token := newMerchantCheckoutTestServer(t)
	call := func(body, authorization string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost,
			"/api/merchant/pay/NPY-LNK-TEST/initiate", strings.NewReader(body))
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}
	if response := call(`{"method":"NYLEPAY_WALLET","userId":1}`, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("wallet checkout without token status = %d", response.Code)
	}
	if response := call(`{"method":"NYLEPAY_WALLET","userId":2}`, "Bearer "+token); response.Code != http.StatusForbidden {
		t.Fatalf("wallet checkout with a different user ID status = %d", response.Code)
	}
	if backend.walletPaymentCall != 0 {
		t.Fatal("wallet was charged before authenticating the customer")
	}
	if response := call(`{"method":"NYLEPAY_WALLET","userId":1}`, "Bearer "+token); response.Code != http.StatusOK {
		t.Fatalf("authenticated wallet checkout status = %d, body = %s", response.Code, response.Body)
	}
	if backend.walletPaymentCall != 1 {
		t.Fatalf("wallet payment calls = %d, want 1", backend.walletPaymentCall)
	}
}

func TestMpesaCheckoutCallbackCompletesSession(t *testing.T) {
	server, backend, _ := newMerchantCheckoutTestServer(t)
	server.mpesa = &merchantCheckoutTestMpesa{}
	requestBody := `{"method":"MPESA","phone":"254712345678","email":"buyer@example.com"}`
	initiate := httptest.NewRequest(http.MethodPost,
		"/api/merchant/pay/NPY-LNK-TEST/initiate", strings.NewReader(requestBody))
	initiateResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(initiateResponse, initiate)
	if initiateResponse.Code != http.StatusOK ||
		backend.session.ProviderIntentID != "MPESA-REQ-11" {
		t.Fatalf("M-Pesa initiation failed: status=%d body=%s session=%+v",
			initiateResponse.Code, initiateResponse.Body, backend.session)
	}

	callback := `{"Body":{"stkCallback":{"CheckoutRequestID":"MPESA-REQ-11","ResultCode":0,"CallbackMetadata":{"Item":[{"Name":"Amount","Value":250}]}}}}`
	callbackRequest := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(callback))
	callbackResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(callbackResponse, callbackRequest)
	if callbackResponse.Code != http.StatusOK || backend.callbackCalls != 1 ||
		backend.callbackResult != "0" || backend.session.Status != "COMPLETED" {
		t.Fatalf("M-Pesa checkout callback failed: status=%d body=%s calls=%d result=%q session=%+v",
			callbackResponse.Code, callbackResponse.Body, backend.callbackCalls,
			backend.callbackResult, backend.session)
	}
	duplicate := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(callback))
	duplicateResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(duplicateResponse, duplicate)
	if duplicateResponse.Code != http.StatusOK || backend.callbackCalls != 1 {
		t.Fatalf("duplicate M-Pesa callback was not idempotent: status=%d calls=%d",
			duplicateResponse.Code, backend.callbackCalls)
	}
}

func TestMpesaCheckoutCallbackAmountMismatchRequiresReview(t *testing.T) {
	server, backend, _ := newMerchantCheckoutTestServer(t)
	server.mpesa = &merchantCheckoutTestMpesa{}
	backend.session.ProviderIntentID = "MPESA-REQ-11"
	callback := `{"Body":{"stkCallback":{"CheckoutRequestID":"MPESA-REQ-11","ResultCode":0,"CallbackMetadata":{"Item":[{"Name":"Amount","Value":249}]}}}}`
	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(callback))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.callbackCalls != 1 ||
		backend.session.Status != "PENDING_REVIEW" || backend.callbackAmount == nil ||
		!backend.callbackAmount.Equal(decimal.NewFromInt(249)) {
		t.Fatalf("mismatched checkout callback status=%d calls=%d session=%+v amount=%v body=%s",
			response.Code, backend.callbackCalls, backend.session, backend.callbackAmount, response.Body)
	}

	replay := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(callback))
	replayResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(replayResponse, replay)
	if replayResponse.Code != http.StatusOK || backend.callbackCalls != 1 {
		t.Fatalf("reviewed checkout callback was not safely acknowledged: status=%d calls=%d",
			replayResponse.Code, backend.callbackCalls)
	}
}

func TestMpesaCheckoutRejectsFractionalShillingAmount(t *testing.T) {
	server, backend, _ := newMerchantCheckoutTestServer(t)
	server.mpesa = &merchantCheckoutTestMpesa{}
	backend.session.Amount = decimal.RequireFromString("250.50")
	request := httptest.NewRequest(http.MethodPost,
		"/api/merchant/pay/NPY-LNK-TEST/initiate",
		strings.NewReader(`{"method":"MPESA","phone":"254712345678"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	provider := server.mpesa.(*merchantCheckoutTestMpesa)
	if response.Code != http.StatusBadRequest || provider.initiateCalls != 0 {
		t.Fatalf("fractional checkout status=%d provider calls=%d: %s",
			response.Code, provider.initiateCalls, response.Body)
	}
}

func TestCardCheckoutFailsExplicitlyWhenPublicKeyIsNotConfigured(t *testing.T) {
	server, _, _ := newMerchantCheckoutTestServer(t)
	server.paystackPublicKey = ""
	request := httptest.NewRequest(http.MethodPost,
		"/api/merchant/pay/NPY-LNK-TEST/initiate",
		strings.NewReader(`{"method":"CARD","email":"buyer@example.com"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured card checkout status = %d, body = %s", response.Code, response.Body)
	}
}

func TestCardCheckoutInitiatesWithPublicKeyConfigured(t *testing.T) {
	server, backend, _ := newMerchantCheckoutTestServer(t)
	request := httptest.NewRequest(http.MethodPost,
		"/api/merchant/pay/NPY-LNK-TEST/initiate",
		strings.NewReader(`{"method":"CARD","email":"buyer@example.com"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.session.Provider != "PAYSTACK" {
		t.Fatalf("card checkout initiation failed: status=%d body=%s provider=%s",
			response.Code, response.Body, backend.session.Provider)
	}
	if !strings.Contains(response.Body.String(), `"amount":25000`) ||
		!strings.Contains(response.Body.String(), `"currency":"KES"`) {
		t.Fatalf("card checkout response has incorrect Paystack amount or currency: %s", response.Body)
	}
}

func TestMerchantActivationUsesCurrentDatabaseRole(t *testing.T) {
	server, backend, token := newMerchantCheckoutTestServer(t)
	request := httptest.NewRequest(http.MethodPost, "/api/merchant/activate/9", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-admin activation status = %d, body = %s", response.Code, response.Body)
	}
	if backend.merchant.Status != "ACTIVE" {
		t.Fatal("non-admin activation changed merchant state")
	}

	backend.user.Role = "ADMIN"
	adminToken, err := auth.Issue([]byte(server.jwtSecret), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/merchant/activate/9", nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("database-admin activation status = %d, body = %s", response.Code, response.Body)
	}
}
