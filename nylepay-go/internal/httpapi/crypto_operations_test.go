package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
)

type cryptoOperationsTestBackend struct {
	*fakeBackend
	walletRecord           store.CryptoWalletRecord
	depositTransaction     models.Transaction
	depositFound           bool
	depositCalls           int
	depositInput           store.OnChainDepositInput
	confirmedTransaction   models.Transaction
	withdrawalInput        store.OnChainWithdrawalInput
	withdrawalTransaction  models.Transaction
	claimCalls             int
	withdrawalStatus       string
	withdrawalExternalID   string
	swapReservation        store.CryptoSwapReservation
	swapCompleteCalls      int
	swapFailureCalls       int
	cryptoWithdrawalCalls  int
	cryptoWithdrawalStatus string
	confirmations          int
	minimumConfirmations   int
}

func (f *cryptoOperationsTestBackend) CryptoWalletByUserChain(_ context.Context, userID int64, chain string) (store.CryptoWalletRecord, error) {
	if f.walletRecord.UserID != userID || !strings.EqualFold(f.walletRecord.Chain, chain) {
		return store.CryptoWalletRecord{}, store.ErrNotFound
	}
	return f.walletRecord, nil
}

func (f *cryptoOperationsTestBackend) ProcessOnChainDeposit(
	_ context.Context,
	input store.OnChainDepositInput,
) (models.Transaction, bool, error) {
	f.depositCalls++
	f.depositInput = input
	return f.depositTransaction, f.depositFound, nil
}

func (f *cryptoOperationsTestBackend) CryptoDepositByHash(context.Context, int64, string) (models.Transaction, error) {
	return f.depositTransaction, nil
}

func (f *cryptoOperationsTestBackend) ConfirmOnChainDeposit(
	_ context.Context, _ int64, _ string, confirmations, minimumConfirmations int,
) (models.Transaction, error) {
	f.confirmations = confirmations
	f.minimumConfirmations = minimumConfirmations
	return f.confirmedTransaction, nil
}

func (f *cryptoOperationsTestBackend) InitiateOnChainWithdrawal(
	_ context.Context,
	input store.OnChainWithdrawalInput,
) (models.Transaction, error) {
	f.withdrawalInput = input
	return f.withdrawalTransaction, nil
}

func (f *cryptoOperationsTestBackend) OnChainWithdrawalByID(context.Context, int64, int64) (models.Transaction, error) {
	return f.withdrawalTransaction, nil
}

func (f *cryptoOperationsTestBackend) ClaimOnChainWithdrawal(context.Context, int64, int64) (models.Transaction, error) {
	f.claimCalls++
	return f.withdrawalTransaction, nil
}

func (f *cryptoOperationsTestBackend) UpdateOnChainWithdrawal(
	_ context.Context,
	_, _ int64,
	status, externalID, _ string,
) (models.Transaction, error) {
	f.withdrawalStatus = status
	f.withdrawalExternalID = externalID
	transaction := f.withdrawalTransaction
	transaction.Status = status
	transaction.ExternalID = externalID
	return transaction, nil
}

func (f *cryptoOperationsTestBackend) ReserveCryptoSwap(
	_ context.Context,
	input store.CryptoSwapReservation,
) (models.Transaction, error) {
	f.swapReservation = input
	return models.Transaction{ID: 61, UserID: input.UserID, TransactionCode: "CSW-1"}, nil
}

func (f *cryptoOperationsTestBackend) MarkCryptoSwapProcessing(context.Context, int64, string) error {
	return nil
}

func (f *cryptoOperationsTestBackend) CompleteCryptoSwap(
	context.Context,
	int64,
	string,
	string,
	decimal.Decimal,
	decimal.Decimal,
) (models.Transaction, decimal.Decimal, error) {
	f.swapCompleteCalls++
	return models.Transaction{ID: 61, TransactionCode: "CSW-1"}, decimal.RequireFromString("99"), nil
}

func TestCryptoSwapAmountsUseProviderFillAndRejectOverspend(t *testing.T) {
	tests := []struct {
		name        string
		order       map[string]any
		live        bool
		side        string
		reserved    string
		rate        string
		wantSpent   string
		wantReceive string
		wantErr     bool
	}{
		{
			name:  "buy uses actual quote spend and base output",
			order: map[string]any{"executedQty": "0.03", "cummulativeQuoteQty": "89.4"},
			live:  true, side: "BUY", reserved: "100", rate: "3000",
			wantSpent: "89.4", wantReceive: "0.03",
		},
		{
			name:  "sell uses actual base spend and quote output",
			order: map[string]any{"executedQty": "0.5", "cummulativeQuoteQty": "1490"},
			live:  true, side: "SELL", reserved: "1", rate: "3000",
			wantSpent: "0.5", wantReceive: "1490",
		},
		{
			name: "simulation reflects source-side fee",
			live: false, side: "BUY", reserved: "100", rate: "2",
			wantSpent: "99.8", wantReceive: "199.6",
		},
		{
			name:  "rejects provider spend above reservation",
			order: map[string]any{"executedQty": "0.03", "cummulativeQuoteQty": "100.01"},
			live:  true, side: "BUY", reserved: "100", rate: "3000",
			wantErr: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			spent, received, _, err := cryptoSwapAmounts(
				test.order, test.live, test.side,
				decimal.RequireFromString(test.reserved), decimal.RequireFromString(test.rate),
			)
			if (err != nil) != test.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, test.wantErr)
			}
			if test.wantErr {
				return
			}
			if !spent.Equal(decimal.RequireFromString(test.wantSpent)) ||
				!received.Equal(decimal.RequireFromString(test.wantReceive)) {
				t.Fatalf("spent=%s received=%s", spent, received)
			}
		})
	}
}

func (f *cryptoOperationsTestBackend) FailCryptoSwap(context.Context, int64, string, string) error {
	f.swapFailureCalls++
	return nil
}

func (f *cryptoOperationsTestBackend) ReserveCryptoWithdrawal(
	context.Context,
	int64,
	string,
	decimal.Decimal,
	string,
) (models.Transaction, error) {
	f.cryptoWithdrawalCalls++
	return models.Transaction{ID: 71, UserID: f.user.ID, ExternalID: "CRYPTO_PENDING", TransactionCode: "CRWD-1"}, nil
}

func (f *cryptoOperationsTestBackend) UpdateCryptoWithdrawal(
	_ context.Context,
	_, _ int64,
	status, _, _ string,
) (models.Transaction, error) {
	f.cryptoWithdrawalStatus = status
	return models.Transaction{ID: 71, UserID: f.user.ID, Status: status, TransactionCode: "CRWD-1"}, nil
}

type cryptoOperationsTestTrading struct {
	rate          decimal.Decimal
	order         map[string]any
	withdrawal    map[string]any
	orderCalls    int
	withdrawCalls int
}

func (f *cryptoOperationsTestTrading) ExchangeRate(context.Context, string, string) (decimal.Decimal, error) {
	return f.rate, nil
}

func (f *cryptoOperationsTestTrading) PlaceMarketOrder(
	context.Context, string, string, string, string,
) (map[string]any, error) {
	f.orderCalls++
	return f.order, nil
}

func (f *cryptoOperationsTestTrading) Withdraw(
	context.Context, string, decimal.Decimal, string, string,
) (map[string]any, error) {
	f.withdrawCalls++
	return f.withdrawal, nil
}

func TestCryptoDepositWebhookVerifiesSignatureAndForwardsDeposit(t *testing.T) {
	backend := cryptoTestBackend()
	backend.depositFound = true
	backend.depositTransaction = models.Transaction{Status: "CONFIRMING"}
	server := newCryptoTestServer(backend)
	server.cryptoConfig.WebhookSecret = "crypto-webhook-test-secret"
	server.cryptoConfig.MinConfirmations = 6
	body := `{"toAddress":"0x1111111111111111111111111111111111111111","txHash":"0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","asset":"USDT","amount":"2.5","chain":"ETHEREUM","confirmations":2}`
	mac := hmac.New(sha256.New, []byte(server.cryptoConfig.WebhookSecret))
	_, _ = mac.Write([]byte(body))

	request := httptest.NewRequest(http.MethodPost, "/api/crypto/webhook/deposit", strings.NewReader(body))
	request.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "status=CONFIRMING") {
		t.Fatalf("webhook response = %d %q", response.Code, response.Body.String())
	}
	if backend.depositCalls != 1 || backend.depositInput.Confirmations != 2 ||
		backend.depositInput.Asset != "USDT" || !backend.depositInput.Amount.Equal(decimal.RequireFromString("2.5")) {
		t.Fatalf("deposit processing call = %#v, calls=%d", backend.depositInput, backend.depositCalls)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/crypto/webhook/deposit", strings.NewReader(body))
	request.Header.Set("X-Signature", strings.Repeat("0", 64))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || backend.depositCalls != 1 {
		t.Fatalf("invalid signature response = %d; deposit calls = %d", response.Code, backend.depositCalls)
	}
}

func TestCryptoDepositAddressRequiresOwnerAndReturnsConfiguredWallet(t *testing.T) {
	backend := cryptoTestBackend()
	backend.walletRecord = store.CryptoWalletRecord{
		UserID: 42, Chain: "BASE", Address: "0x1111111111111111111111111111111111111111",
	}
	server, token := cryptoAuthenticatedServer(backend)

	request := httptest.NewRequest(http.MethodGet,
		"/api/crypto/deposit-address?userId=42&asset=usdc&chain=base", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("deposit address status = %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			Asset   string `json:"asset"`
			Chain   string `json:"chain"`
			Address string `json:"address"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Success || result.Data.Asset != "USDC" || result.Data.Chain != "BASE" ||
		result.Data.Address != backend.walletRecord.Address {
		t.Fatalf("deposit address result = %#v", result)
	}

	request = httptest.NewRequest(http.MethodGet,
		"/api/crypto/deposit-address?userId=7&asset=USDC&chain=BASE", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-user address status = %d, want forbidden", response.Code)
	}
}

func TestCryptoDepositConfirmationUsesConfiguredChainRPC(t *testing.T) {
	const txHash = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	backend := cryptoTestBackend()
	backend.depositTransaction = models.Transaction{
		ID: 88, UserID: 42, Type: "DEPOSIT", Provider: "ONCHAIN_ETHEREUM",
		ExternalID: txHash, Status: "CONFIRMING",
	}
	backend.confirmedTransaction = models.Transaction{
		ID: 88, UserID: 42, Type: "DEPOSIT", Provider: "ONCHAIN_ETHEREUM",
		ExternalID: txHash, Status: "COMPLETED", Currency: "ETH", Amount: decimal.NewFromInt(1),
	}
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode JSON-RPC request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case "eth_getTransactionByHash":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"hash":"` + txHash + `","blockNumber":"0x1"}}`))
		case "eth_blockNumber":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":"0x6"}`))
		default:
			t.Errorf("unexpected RPC method %q", request.Method)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}`))
		}
	}))
	defer rpc.Close()
	server, token := cryptoAuthenticatedServer(backend)
	server.cryptoConfig.EthereumRPCURL = rpc.URL

	request := httptest.NewRequest(http.MethodPost, "/api/crypto/deposit/"+txHash+"/confirm", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.confirmations != 6 ||
		backend.minimumConfirmations != 6 || !strings.Contains(response.Body.String(), "COMPLETED") {
		t.Fatalf("confirmation response = %d %s; confirmations=%d minimum=%d",
			response.Code, response.Body.String(), backend.confirmations, backend.minimumConfirmations)
	}
}

func TestOnChainWithdrawalInitiationAndConfirmationAreUserOwned(t *testing.T) {
	backend := cryptoTestBackend()
	backend.withdrawalTransaction = models.Transaction{
		ID: 19, UserID: 42, Status: "PENDING_APPROVAL", Amount: decimal.NewFromInt(1),
		Currency: "ETH",
		Metadata: `{"chain":"ETHEREUM","asset":"ETH","destination":"0x1111111111111111111111111111111111111111","destinationType":"WALLET"}`,
	}
	server, token := cryptoAuthenticatedServer(backend)

	body := `{"userId":42,"asset":"ETH","amount":"1","chain":"ETHEREUM","destinationType":"WALLET","destination":"0x1111111111111111111111111111111111111111"}`
	request := httptest.NewRequest(http.MethodPost, "/api/crypto/withdraw/initiate", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.withdrawalInput.UserID != 42 ||
		backend.withdrawalInput.DestinationType != "WALLET" {
		t.Fatalf("initiate response = %d %s, input = %#v", response.Code, response.Body.String(), backend.withdrawalInput)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/crypto/withdraw/19/confirm", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.claimCalls != 1 ||
		backend.withdrawalStatus != "PROCESSING" || !strings.HasPrefix(backend.withdrawalExternalID, "SIMULATED_TX_") {
		t.Fatalf("confirm response = %d %s; claims=%d status=%q externalID=%q",
			response.Code, response.Body.String(), backend.claimCalls, backend.withdrawalStatus, backend.withdrawalExternalID)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/crypto/withdraw/initiate",
		strings.NewReader(strings.Replace(body, `"userId":42`, `"userId":7`, 1)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-user withdrawal status = %d, want forbidden", response.Code)
	}
}

func TestOnChainWithdrawalStatusIsScopedToAuthenticatedUser(t *testing.T) {
	backend := cryptoTestBackend()
	backend.withdrawalTransaction = models.Transaction{
		ID: 19, UserID: 42, Type: "WITHDRAW", Provider: "ONCHAIN_ETHEREUM",
		Status: "PROCESSING", Amount: decimal.NewFromInt(1), Currency: "ETH",
		ExternalID: "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	server, token := cryptoAuthenticatedServer(backend)
	request := httptest.NewRequest(http.MethodGet, "/api/crypto/withdraw/19/status", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"PROCESSING"`) {
		t.Fatalf("status response = %d %s", response.Code, response.Body.String())
	}
}

func TestCryptoSwapUsesReservationBeforeExecutionAndSettlement(t *testing.T) {
	backend := cryptoTestBackend()
	server, token := cryptoAuthenticatedServer(backend)
	trading := &cryptoOperationsTestTrading{
		rate:  decimal.NewFromInt(100),
		order: map[string]any{"status": "SIMULATED_SUCCESS", "orderId": "NYL_TEST"},
	}
	server.cryptoTrading = trading
	request := httptest.NewRequest(http.MethodPost,
		"/api/crypto/swap?userId=42&fromAsset=USDT&toAsset=ETH&amount=1", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.swapReservation.UserID != 42 ||
		backend.swapReservation.FromAsset != "USDT" || backend.swapCompleteCalls != 1 ||
		trading.orderCalls != 1 || backend.swapFailureCalls != 0 {
		t.Fatalf("swap response = %d %s; reservation=%#v complete=%d order=%d fail=%d",
			response.Code, response.Body.String(), backend.swapReservation,
			backend.swapCompleteCalls, trading.orderCalls, backend.swapFailureCalls)
	}
}

func TestExchangeRateRouteUsesPublicQuoteWithoutAuthentication(t *testing.T) {
	server := newCryptoTestServer(cryptoTestBackend())
	trading := &cryptoOperationsTestTrading{rate: decimal.RequireFromString("3000.25")}
	server.cryptoTrading = trading
	request := httptest.NewRequest(http.MethodGet, "/api/exchange/rate?from=eth&to=usdt", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `"from":"ETH"`) ||
		!strings.Contains(response.Body.String(), `"to":"USDT"`) ||
		!strings.Contains(response.Body.String(), `"rate":"3000.25"`) {
		t.Fatalf("exchange-rate response = %d %s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/exchange/rate?from=ETH&to=ETH", nil)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("same-asset quote status = %d, want bad request", response.Code)
	}
}

func TestExchangeSwapUsesAuthenticatedUserAndJavaRequestShape(t *testing.T) {
	backend := cryptoTestBackend()
	server, token := cryptoAuthenticatedServer(backend)
	trading := &cryptoOperationsTestTrading{
		rate:  decimal.NewFromInt(3000),
		order: map[string]any{"status": "SIMULATED_SUCCESS", "orderId": "NYL_TEST"},
	}
	server.cryptoTrading = trading
	request := httptest.NewRequest(http.MethodPost, "/api/exchange/swap",
		strings.NewReader(`{"from":"USDT","to":"ETH","amount":"10"}`))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.swapReservation.UserID != 42 ||
		backend.swapReservation.FromAsset != "USDT" || backend.swapReservation.ToAsset != "ETH" ||
		!backend.swapReservation.Amount.Equal(decimal.NewFromInt(10)) ||
		backend.swapCompleteCalls != 1 || trading.orderCalls != 1 {
		t.Fatalf("exchange swap response = %d %s; reservation=%#v complete=%d order=%d",
			response.Code, response.Body.String(), backend.swapReservation,
			backend.swapCompleteCalls, trading.orderCalls)
	}
	if !strings.Contains(response.Body.String(), "Crypto Swap executed successfully") ||
		!strings.Contains(response.Body.String(), "Transaction Code: CSW-1") ||
		!strings.Contains(response.Body.String(), `"status":"SIMULATED"`) {
		t.Fatalf("unexpected exchange swap response: %s", response.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/api/exchange/swap",
		strings.NewReader(`{"from":"USDT","to":"ETH","amount":"10"}`))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated exchange swap status = %d, want unauthorized", response.Code)
	}
}

func TestCryptoWithdrawalRequiresVerifiedKYCAndUsesLiveProviderOnlyAfterReservation(t *testing.T) {
	backend := cryptoTestBackend()
	server, token := cryptoAuthenticatedServer(backend)
	server.cryptoTrading = &cryptoOperationsTestTrading{
		withdrawal: map[string]any{"id": "withdraw-1", "status": "SUCCESS"},
	}
	url := "/api/crypto/withdraw-to-cex?userId=42&asset=USDT&amount=1&destinationAddress=0x1111111111111111111111111111111111111111"
	request := httptest.NewRequest(http.MethodPost, url, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.cryptoWithdrawalCalls != 1 ||
		backend.cryptoWithdrawalStatus != "COMPLETED" {
		t.Fatalf("withdrawal response = %d %s; reservations=%d status=%q",
			response.Code, response.Body.String(), backend.cryptoWithdrawalCalls, backend.cryptoWithdrawalStatus)
	}

	backend.user.KycStatus = "PENDING"
	request = httptest.NewRequest(http.MethodPost, url, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || backend.cryptoWithdrawalCalls != 1 {
		t.Fatalf("unverified withdrawal response = %d; reservations=%d",
			response.Code, backend.cryptoWithdrawalCalls)
	}
}

func cryptoTestBackend() *cryptoOperationsTestBackend {
	return &cryptoOperationsTestBackend{
		fakeBackend: &fakeBackend{user: models.User{
			ID: 42, Email: "ada@example.com", Role: "USER", KycStatus: "VERIFIED", AccountStatus: "ACTIVE",
		}},
	}
}

func newCryptoTestServer(backend *cryptoOperationsTestBackend) *Server {
	server := New(backend, "crypto-test-jwt-secret-at-least-32-bytes", time.Hour)
	server.cryptoConfig = config.CryptoConfig{MinConfirmations: 6}
	return server
}

func cryptoAuthenticatedServer(backend *cryptoOperationsTestBackend) (*Server, string) {
	const secret = "crypto-test-jwt-secret-at-least-32-bytes"
	server := New(backend, secret, time.Hour)
	server.cryptoConfig = config.CryptoConfig{MinConfirmations: 6}
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		panic(err)
	}
	return server, token
}
