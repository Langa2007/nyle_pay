package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/secretstore"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
)

type fakeBackend struct {
	user                      models.User
	registration              store.Registration
	fromBalance               decimal.Decimal
	toBalance                 decimal.Decimal
	lastTransfer              decimal.Decimal
	lastMPesa                 string
	lastBank                  string
	lastBankName              string
	lastFullName              string
	lastPage                  int
	lastSize                  int
	transaction               models.Transaction
	pinHash                   string
	pinUnlocks                int
	settled                   int
	callbackCode              string
	callbackAmount            *decimal.Decimal
	callbackDetails           map[string]any
	bankDepositInput          store.BankDepositIntent
	bankDepositCalls          int
	cryptoWalletCalls         int
	cryptoWalletAddress       string
	cryptoWalletEncryptedKey  string
	kycProvider               string
	kycReference              string
	kycResultCalls            int
	merchant                  models.Merchant
	merchantExists            bool
	workspaceCalls            int
	businessInput             store.BusinessRegistrationInput
	withdrawalPhone           string
	withdrawalAmount          decimal.Decimal
	withdrawalReserveCalls    int
	withdrawalProviderUpdates int
	withdrawalFailures        int
	withdrawalCallbackCalls   int
	withdrawalCallbackRef     string
	withdrawalCallbackTimeout bool
	withdrawalCallbackCode    string
	challenges                map[string]fakeChallenge
	authSessions              map[string]fakeAuthSession
	refreshTokens             map[string]string
	usedRefreshTokens         map[string]string
	appPINFailures            int
	appPINLockout             time.Time
	loginFailureErr           error
}

type fakeAuthSession struct {
	userID    int64
	expiresAt time.Time
	revoked   bool
}

type fakeChallenge struct {
	hash       string
	expiresAt  time.Time
	createdAt  time.Time
	attempts   int
	verifiedAt *time.Time
}

type fakeWelcomeMailer struct {
	calls int
	to    string
	name  string
	err   error
}

type fakeSecurityMailer struct {
	businessCode string
	passwordURL  string
	otpCode      string
	otpPurpose   string
	err          error
}

type fakeIdentityProvider struct {
	calls           int
	userID          int64
	documentType    string
	documentNumber  string
	country         string
	selfie          string
	jobReference    string
	err             error
	webhookVerified bool
}

func (f *fakeIdentityProvider) Submit(
	_ context.Context,
	userID int64,
	documentType, documentNumber, country, selfie string,
) (string, error) {
	f.calls++
	f.userID, f.documentType, f.documentNumber = userID, documentType, documentNumber
	f.country, f.selfie = country, selfie
	return f.jobReference, f.err
}

func (f *fakeIdentityProvider) VerifyWebhook(_, _ string) bool {
	return f.webhookVerified
}

func (f *fakeSecurityMailer) SendWelcome(context.Context, string, string) error {
	return f.err
}

func (f *fakeSecurityMailer) Send(context.Context, string, string, string) error {
	return f.err
}

func (f *fakeSecurityMailer) SendBusinessAccessVerification(_ context.Context, _, _, code string) error {
	f.businessCode = code
	return f.err
}

func (f *fakeSecurityMailer) SendPasswordReset(_ context.Context, _, _, resetURL string) error {
	f.passwordURL = resetURL
	return f.err
}

func (f *fakeSecurityMailer) SendSecurityCode(_ context.Context, _, _, purpose, code string) error {
	f.otpPurpose, f.otpCode = purpose, code
	return f.err
}

type fakeSMSSender struct {
	to      string
	message string
	err     error
}

func (f *fakeSMSSender) Send(_ context.Context, to, message string) error {
	f.to, f.message = to, message
	return f.err
}

func (f *fakeWelcomeMailer) SendWelcome(_ context.Context, to, name string) error {
	f.calls++
	f.to, f.name = to, name
	return f.err
}

func (f *fakeBackend) CreateUser(_ context.Context, input store.Registration) (models.User, error) {
	f.registration = input
	accountStatus := input.AccountStatus
	if accountStatus == "" {
		accountStatus = "ACTIVE"
	}
	f.user = models.User{
		ID: 1, FullName: input.FullName, Email: input.Email, Password: input.Password,
		Role: "USER", AccountStatus: accountStatus, EmailVerified: input.EmailVerified,
	}
	return f.user, nil
}

func (f *fakeBackend) CreateCryptoWallet(
	_ context.Context, _ int64, address, encryptedKey string,
) (store.CryptoWalletResult, error) {
	f.cryptoWalletCalls++
	f.cryptoWalletAddress, f.cryptoWalletEncryptedKey = address, encryptedKey
	return store.CryptoWalletResult{
		Address:         address,
		Chains:          []string{"ETHEREUM", "POLYGON", "ARBITRUM", "BASE"},
		SupportedTokens: []string{"ETH", "USDT", "USDC", "DAI"},
		Message:         "Custody wallet created on Ethereum, Polygon, Arbitrum, and Base.",
	}, nil
}

func (f *fakeBackend) SaveKYCSubmission(
	_ context.Context, _ int64, provider, reference string,
) error {
	f.kycProvider, f.kycReference = provider, reference
	f.user.KycStatus = "PENDING"
	f.user.KycProvider = provider
	f.user.KycReference = reference
	return nil
}

func (f *fakeBackend) ProcessKYCResult(_ context.Context, reference string, verified bool) error {
	f.kycResultCalls++
	if reference != f.user.KycReference {
		return store.ErrNotFound
	}
	f.user.KycProvider = "SMILE_IDENTITY"
	if verified {
		f.user.KycStatus = "VERIFIED"
		verifiedAt := time.Now()
		f.user.KycVerifiedAt = &verifiedAt
		if f.user.AccountNumber == "" {
			f.user.AccountNumber = "NPYABCDEFGH"
		}
	} else {
		f.user.KycStatus = "REJECTED"
		f.user.KycVerifiedAt = nil
	}
	return nil
}

func (f *fakeBackend) GetOrCreateSandboxWorkspace(
	_ context.Context, userID int64, email, publicKey, encryptedSecretKey, webhookSecret string,
) (models.Merchant, error) {
	f.workspaceCalls++
	if !f.merchantExists {
		f.merchant = models.Merchant{
			ID: 42, UserID: userID, BusinessName: "Sandbox Workspace", BusinessEmail: email,
			PublicKey: publicKey, EncryptedSecretKey: encryptedSecretKey,
			WebhookSecret: webhookSecret, Status: "SANDBOX", KycStatus: "NONE",
		}
		f.merchantExists = true
	}
	return f.merchant, nil
}

func (f *fakeBackend) RegisterBusiness(
	_ context.Context, userID int64, input store.BusinessRegistrationInput,
) (models.Merchant, bool, error) {
	f.businessInput = input
	secretVisible := !f.merchantExists || strings.HasPrefix(f.merchant.PublicKey, "npy_test_pk_")
	if !f.merchantExists {
		f.merchant = models.Merchant{ID: 43, UserID: userID}
	}
	if secretVisible {
		f.merchant.PublicKey = input.PublicKey
		f.merchant.EncryptedSecretKey = input.EncryptedSecretKey
		f.merchant.WebhookSecret = input.WebhookSecret
	}
	f.merchant.BusinessName = input.BusinessName
	f.merchant.BusinessEmail = input.BusinessEmail
	f.merchant.WebhookURL = input.WebhookURL
	f.merchant.Status = "PENDING"
	f.merchant.KycStatus = "PENDING"
	if input.SettlementPhone != "" {
		f.merchant.SettlementPhone = input.SettlementPhone
	}
	if input.SettlementBankName != "" {
		f.merchant.SettlementBankName = input.SettlementBankName
	}
	if input.SettlementBankAccount != "" {
		f.merchant.SettlementBankAccount = input.SettlementBankAccount
	}
	f.merchantExists = true
	return f.merchant, secretVisible, nil
}

func (f *fakeBackend) UserByEmail(_ context.Context, email string) (models.User, error) {
	if email != f.user.Email {
		return models.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBackend) UserByID(_ context.Context, id int64) (models.User, error) {
	if id != f.user.ID {
		return models.User{}, store.ErrNotFound
	}
	return f.user, nil
}

func (f *fakeBackend) UpdateMpesaNumber(_ context.Context, _ int64, number string) (models.User, error) {
	f.lastMPesa = number
	f.user.MpesaNumber = number
	f.user.MpesaVerified = false
	return f.user, nil
}

func (f *fakeBackend) UpdateBankAccount(_ context.Context, _ int64, number, name string) (models.User, error) {
	f.lastBank, f.lastBankName = number, name
	f.user.BankAccountNumber, f.user.BankName = number, name
	f.user.BankVerificationStatus = "PENDING"
	return f.user, nil
}

func (f *fakeBackend) UpdateProfileName(_ context.Context, _ int64, fullName *string) (models.User, error) {
	if fullName != nil {
		f.lastFullName = *fullName
		f.user.FullName = *fullName
	}
	return f.user, nil
}

func (f *fakeBackend) SearchUsers(_ context.Context, email, phone string) ([]models.User, error) {
	if (email != "" && email == f.user.Email) || (phone != "" && phone == f.user.MpesaNumber) {
		return []models.User{f.user}, nil
	}
	return []models.User{}, nil
}

func (f *fakeBackend) SetAppPIN(_ context.Context, _ int64, hash string) error {
	f.pinHash = hash
	f.appPINFailures = 0
	f.appPINLockout = time.Time{}
	return nil
}

func (f *fakeBackend) AppPINHash(context.Context, int64) (string, error) {
	return f.pinHash, nil
}

func (f *fakeBackend) RecordAppPINUnlock(context.Context, int64) error {
	f.pinUnlocks++
	return nil
}

func (f *fakeBackend) AppPINLockoutUntil(context.Context, int64) (time.Time, error) {
	return f.appPINLockout, nil
}

func (f *fakeBackend) RecordAppPINFailure(_ context.Context, _ int64, now time.Time) (time.Time, error) {
	f.appPINFailures++
	if f.appPINFailures >= 5 {
		f.appPINLockout = now.Add(30 * time.Minute)
	}
	return f.appPINLockout, nil
}

func (f *fakeBackend) ResetAppPINFailures(context.Context, int64) error {
	f.appPINFailures = 0
	f.appPINLockout = time.Time{}
	return nil
}

func (f *fakeBackend) CreateAuthSession(
	_ context.Context, sessionID string, userID int64, refreshHash string, expiresAt time.Time,
) error {
	if f.authSessions == nil {
		f.authSessions = make(map[string]fakeAuthSession)
		f.refreshTokens = make(map[string]string)
		f.usedRefreshTokens = make(map[string]string)
	}
	f.authSessions[sessionID] = fakeAuthSession{userID: userID, expiresAt: expiresAt}
	f.refreshTokens[refreshHash] = sessionID
	return nil
}

func (f *fakeBackend) AuthSessionActive(_ context.Context, sessionID string, userID int64, now time.Time) (bool, error) {
	session, exists := f.authSessions[sessionID]
	if !exists {
		return true, nil
	}
	return session.userID == userID && !session.revoked && session.expiresAt.After(now), nil
}

func (f *fakeBackend) RotateAuthSession(
	_ context.Context, oldHash, newHash string, now, newExpiresAt time.Time,
) (models.User, string, error) {
	sessionID, exists := f.refreshTokens[oldHash]
	if !exists {
		if sessionID, used := f.usedRefreshTokens[oldHash]; used {
			session := f.authSessions[sessionID]
			session.revoked = true
			f.authSessions[sessionID] = session
			return models.User{}, "", store.ErrRefreshTokenReused
		}
		return models.User{}, "", store.ErrAuthSessionNotFound
	}
	session := f.authSessions[sessionID]
	if session.revoked || !session.expiresAt.After(now) {
		return models.User{}, "", store.ErrAuthSessionNotFound
	}
	if session.userID != f.user.ID || !strings.EqualFold(f.user.AccountStatus, "ACTIVE") {
		return models.User{}, "", store.ErrInactiveAccount
	}
	delete(f.refreshTokens, oldHash)
	f.usedRefreshTokens[oldHash] = sessionID
	f.refreshTokens[newHash] = sessionID
	session.expiresAt = newExpiresAt
	f.authSessions[sessionID] = session
	return f.user, sessionID, nil
}

func (f *fakeBackend) RevokeAuthSessionByRefreshHash(_ context.Context, refreshHash string, _ time.Time) error {
	if sessionID, exists := f.refreshTokens[refreshHash]; exists {
		session := f.authSessions[sessionID]
		session.revoked = true
		f.authSessions[sessionID] = session
	}
	return nil
}

func (f *fakeBackend) RevokeAuthSession(_ context.Context, sessionID string, _ time.Time) error {
	if session, exists := f.authSessions[sessionID]; exists {
		session.revoked = true
		f.authSessions[sessionID] = session
	}
	return nil
}

func (f *fakeBackend) RecordLoginFailure(context.Context, int64) error { return f.loginFailureErr }
func (f *fakeBackend) ResetLoginFailures(context.Context, int64) error { return nil }
func (f *fakeBackend) RecordAdminAccess(context.Context, int64, string, string, string, string, string) error {
	return nil
}

func (f *fakeBackend) CreateAuthChallenge(
	_ context.Context, userID int64, purpose, tokenHash string,
	expiresAt, createdAt, rateLimitBefore time.Time,
) error {
	if f.challenges == nil {
		f.challenges = make(map[string]fakeChallenge)
	}
	key := fmt.Sprintf("%d:%s", userID, purpose)
	if previous, ok := f.challenges[key]; ok && previous.createdAt.After(rateLimitBefore) {
		return store.ErrChallengeRateLimited
	}
	f.challenges[key] = fakeChallenge{hash: tokenHash, expiresAt: expiresAt, createdAt: createdAt}
	return nil
}

func (f *fakeBackend) DeleteAuthChallenge(_ context.Context, userID int64, purpose string) error {
	delete(f.challenges, fmt.Sprintf("%d:%s", userID, purpose))
	return nil
}

func (f *fakeBackend) VerifyAuthChallenge(
	_ context.Context, userID int64, purpose, tokenHash string, now time.Time,
) (bool, error) {
	key := fmt.Sprintf("%d:%s", userID, purpose)
	challenge, ok := f.challenges[key]
	if !ok || !challenge.expiresAt.After(now) || challenge.attempts >= 5 || challenge.verifiedAt != nil {
		delete(f.challenges, key)
		return false, nil
	}
	if challenge.hash != tokenHash {
		challenge.attempts++
		if challenge.attempts >= 5 {
			delete(f.challenges, key)
		} else {
			f.challenges[key] = challenge
		}
		return false, nil
	}
	verifiedAt := now
	challenge.verifiedAt = &verifiedAt
	f.challenges[key] = challenge
	return true, nil
}

func (f *fakeBackend) ConsumeVerifiedAuthChallenge(
	_ context.Context, userID int64, purpose string, now, verifiedAfter time.Time,
) error {
	key := fmt.Sprintf("%d:%s", userID, purpose)
	challenge, ok := f.challenges[key]
	if !ok || !challenge.expiresAt.After(now) || challenge.verifiedAt == nil ||
		challenge.verifiedAt.Before(verifiedAfter) {
		return store.ErrNotFound
	}
	delete(f.challenges, key)
	return nil
}

func seedVerifiedOTP(f *fakeBackend, purpose string) {
	if f.challenges == nil {
		f.challenges = make(map[string]fakeChallenge)
	}
	now := time.Now().UTC()
	f.challenges[fmt.Sprintf("%d:OTP_%s", f.user.ID, purpose)] = fakeChallenge{
		expiresAt: now.Add(5 * time.Minute), verifiedAt: &now,
	}
}

func (f *fakeBackend) ConfirmBusinessAccess(
	_ context.Context, email, tokenHash string, now time.Time,
) (models.User, error) {
	key := fmt.Sprintf("%d:BUSINESS_ACCESS", f.user.ID)
	challenge, ok := f.challenges[key]
	if email != f.user.Email || !ok || !challenge.expiresAt.After(now) ||
		challenge.attempts >= 5 || challenge.hash != tokenHash {
		return models.User{}, store.ErrNotFound
	}
	delete(f.challenges, key)
	f.user.EmailVerified = true
	if f.user.AccountStatus == "PENDING_EMAIL" {
		f.user.AccountStatus = "ACTIVE"
	}
	return f.user, nil
}

func (f *fakeBackend) ResetPasswordWithToken(
	_ context.Context, tokenHash, passwordHash string, now time.Time,
) error {
	for key, challenge := range f.challenges {
		if strings.HasSuffix(key, ":PASSWORD_RESET") && challenge.hash == tokenHash &&
			challenge.expiresAt.After(now) {
			f.user.Password = passwordHash
			if f.user.AccountStatus == "PENDING_EMAIL" {
				f.user.AccountStatus = "ACTIVE"
			}
			delete(f.challenges, key)
			return nil
		}
	}
	return store.ErrNotFound
}

func (f *fakeBackend) SetOTPEnabled(_ context.Context, _ int64, enabled bool) error {
	f.user.OTPEnabled = enabled
	return nil
}

func (f *fakeBackend) VerifyMpesaChallenge(
	_ context.Context, userID int64, tokenHash string, now time.Time,
) (bool, error) {
	key := fmt.Sprintf("%d:MPESA_VERIFICATION", userID)
	challenge, ok := f.challenges[key]
	if !ok || !challenge.expiresAt.After(now) || challenge.attempts >= 5 {
		return false, nil
	}
	if challenge.hash != tokenHash {
		challenge.attempts++
		f.challenges[key] = challenge
		return false, nil
	}
	f.user.MpesaVerified = true
	delete(f.challenges, key)
	return true, nil
}

func (f *fakeBackend) Balances(_ context.Context, id int64) (map[string]decimal.Decimal, error) {
	if id != f.user.ID {
		return nil, store.ErrNotFound
	}
	return map[string]decimal.Decimal{"KSH": decimal.NewFromInt(100)}, nil
}

func (f *fakeBackend) Transfer(_ context.Context, _, _ int64, _ string, amount decimal.Decimal) (decimal.Decimal, decimal.Decimal, error) {
	f.lastTransfer = amount
	return f.fromBalance, f.toBalance, nil
}

func (f *fakeBackend) Convert(context.Context, int64, string, string, decimal.Decimal, decimal.Decimal) (decimal.Decimal, decimal.Decimal, error) {
	return decimal.Zero, decimal.Zero, nil
}

func (f *fakeBackend) TransactionByID(_ context.Context, id int64) (models.Transaction, error) {
	if id != f.transaction.ID {
		return models.Transaction{}, store.ErrNotFound
	}
	return f.transaction, nil
}

func (f *fakeBackend) UserTransactions(_ context.Context, _ int64, page, size int) ([]models.Transaction, store.TransactionStats, error) {
	f.lastPage, f.lastSize = page, size
	return []models.Transaction{f.transaction}, store.TransactionStats{TotalTransactions: 1}, nil
}

func (f *fakeBackend) CreatePendingMpesaDeposit(_ context.Context, userID int64, amount decimal.Decimal, externalID string) (models.Transaction, error) {
	f.transaction = models.Transaction{
		ID:              22,
		UserID:          userID,
		Type:            "DEPOSIT",
		Provider:        "MPESA",
		Amount:          amount,
		Currency:        "KSH",
		Status:          "PENDING",
		ExternalID:      externalID,
		TransactionCode: "MP2NP-1234ABCD",
	}
	return f.transaction, nil
}

func (f *fakeBackend) TransactionByExternalID(_ context.Context, externalID string) (models.Transaction, error) {
	if f.transaction.ExternalID != externalID {
		return models.Transaction{}, store.ErrNotFound
	}
	return f.transaction, nil
}

func (f *fakeBackend) SettleMpesaCallback(_ context.Context, externalID, resultCode, _, _ string, amount *decimal.Decimal, details map[string]any) (bool, error) {
	if externalID != f.transaction.ExternalID {
		return false, store.ErrNotFound
	}
	f.settled++
	f.callbackCode = resultCode
	f.callbackAmount = amount
	f.callbackDetails = details
	return true, nil
}

func (f *fakeBackend) CreatePendingBankDeposit(_ context.Context, input store.BankDepositIntent) (models.Transaction, error) {
	f.bankDepositInput = input
	f.bankDepositCalls++
	f.transaction = models.Transaction{
		ID:              31,
		UserID:          input.UserID,
		Type:            "DEPOSIT",
		Provider:        "BANK",
		Amount:          input.Amount,
		Currency:        "KSH",
		Status:          "PENDING",
		ExternalID:      "REF-123",
		TransactionCode: "BK2NP-ABCDEF12",
	}
	return f.transaction, nil
}

func (f *fakeBackend) ReserveMpesaWithdrawal(_ context.Context, userID int64, amount decimal.Decimal, phone string) (store.MpesaWithdrawalReservation, error) {
	f.withdrawalReserveCalls++
	f.withdrawalPhone, f.withdrawalAmount = phone, amount
	f.transaction = models.Transaction{
		ID:              41,
		UserID:          userID,
		Type:            "WITHDRAW",
		Provider:        "MPESA",
		Amount:          amount,
		Currency:        "KSH",
		Status:          "PROCESSING",
		ExternalID:      "WDR_123",
		TransactionCode: "NP2MP-1234ABCD",
	}
	return store.MpesaWithdrawalReservation{Transaction: f.transaction, Fee: decimal.RequireFromString("5.75")}, nil
}

func (f *fakeBackend) UpdateMpesaWithdrawalProviderResponse(_ context.Context, _ int64, response map[string]any) (models.Transaction, error) {
	f.withdrawalProviderUpdates++
	if reference := mpesaString(response["ConversationID"]); reference != "" {
		f.transaction.ExternalID = reference
	} else if reference := mpesaString(response["OriginatorConversationID"]); reference != "" {
		f.transaction.ExternalID = reference
	}
	return f.transaction, nil
}

func (f *fakeBackend) FailMpesaWithdrawalInitiation(_ context.Context, _ int64, _ map[string]any) error {
	f.withdrawalFailures++
	f.transaction.Status = "FAILED"
	return nil
}

func (f *fakeBackend) ProcessMpesaWithdrawalCallback(_ context.Context, reference string, timeout bool, resultCode string, _ map[string]any) (bool, error) {
	if reference != f.transaction.ExternalID {
		return false, store.ErrNotFound
	}
	if strings.EqualFold(f.transaction.Status, "COMPLETED") || strings.EqualFold(f.transaction.Status, "FAILED") {
		return false, nil
	}
	f.withdrawalCallbackCalls++
	f.withdrawalCallbackRef = reference
	f.withdrawalCallbackTimeout = timeout
	f.withdrawalCallbackCode = resultCode
	if !timeout && resultCode == "0" {
		f.transaction.Status = "COMPLETED"
	} else {
		f.transaction.Status = "FAILED"
	}
	return true, nil
}

type fakeMpesaProvider struct {
	stkResponse    map[string]any
	statusResponse map[string]any
	b2cResponse    map[string]any
	stkPhone       string
	stkAmount      decimal.Decimal
	stkReference   string
	b2cPhone       string
	b2cAmount      decimal.Decimal
	b2cRemarks     string
	stkCalls       int
	statusCalls    int
	b2cCalls       int
	stkError       error
	statusError    error
	b2cError       error
}

func (f *fakeMpesaProvider) InitiateSTKPush(_ context.Context, phone string, amount decimal.Decimal, reference string) (map[string]any, error) {
	f.stkCalls++
	f.stkPhone, f.stkAmount, f.stkReference = phone, amount, reference
	return f.stkResponse, f.stkError
}

func (f *fakeMpesaProvider) CheckSTKStatus(_ context.Context, _ string) (map[string]any, error) {
	f.statusCalls++
	return f.statusResponse, f.statusError
}

func (f *fakeMpesaProvider) InitiateB2C(_ context.Context, phone string, amount decimal.Decimal, remarks string) (map[string]any, error) {
	f.b2cCalls++
	f.b2cPhone, f.b2cAmount, f.b2cRemarks = phone, amount, remarks
	return f.b2cResponse, f.b2cError
}

func (f *fakeMpesaProvider) VerifyB2CCallbackToken(token string) bool {
	return token == "test-callback-secret-with-at-least-32-bytes"
}

func TestRegisterHashesPasswordAndCreatesExpectedWalletCurrencies(t *testing.T) {
	backend := &fakeBackend{}
	mailer := &fakeWelcomeMailer{}
	server := NewWithEmailProvider(
		backend,
		"test-secret-with-32-bytes-long-enough",
		time.Hour,
		nil,
		defaultBankCollectionConfig(),
		mailer,
	)
	request := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(
		`{"fullName":"Ada Lovelace","email":"ada@example.com","password":"correct horse","countryCode":"KE","mpesaNumber":"254712345678"}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("register status %d: %s", response.Code, response.Body)
	}
	if backend.registration.Password == "correct horse" {
		t.Fatal("password was stored without hashing")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(backend.registration.Password), []byte("correct horse")); err != nil {
		t.Fatalf("stored hash does not verify: %v", err)
	}
	if strings.Join(backend.registration.Currencies, ",") != "USD,KSH" {
		t.Fatalf("unexpected initial currencies: %v", backend.registration.Currencies)
	}
	if strings.Contains(response.Body.String(), "correct horse") {
		t.Fatal("registration response exposed the password")
	}
	if mailer.calls != 1 || mailer.to != "ada@example.com" || mailer.name != "Ada Lovelace" {
		t.Fatalf("unexpected welcome email delivery: %#v", mailer)
	}
}

func TestRegisterDoesNotFailWhenWelcomeEmailDeliveryFails(t *testing.T) {
	mailer := &fakeWelcomeMailer{err: errors.New("provider unavailable")}
	server := NewWithEmailProvider(
		&fakeBackend{},
		"test-secret-with-32-bytes-long-enough",
		time.Hour,
		nil,
		defaultBankCollectionConfig(),
		mailer,
	)
	request := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(
		`{"fullName":"Ada Lovelace","email":"ada@example.com","password":"correct horse","countryCode":"KE"}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("register status %d: %s", response.Code, response.Body)
	}
}

func TestAuthenticatedUserRoutesAreScopedToTokenSubject(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE"}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		path string
		want int
	}{
		{path: "/api/users/1/balance", want: http.StatusOK},
		{path: "/api/users/2/balance", want: http.StatusForbidden},
		{path: "/api/users/1/balance", want: http.StatusUnauthorized},
	} {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		if test.want != http.StatusUnauthorized {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != test.want {
			t.Errorf("%s status %d, want %d", test.path, response.Code, test.want)
		}
	}
}

func TestInactiveAccountCannotUseExistingAccessOrRefreshToken(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "INACTIVE",
	}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/users/1/balance", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusLocked {
		t.Fatalf("inactive account access status %d, want %d: %s", response.Code, http.StatusLocked, response.Body)
	}

	refresh, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.CreateAuthSession(context.Background(), "inactive-session", 1,
		auth.HashRefreshToken(refresh), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	refreshBody, _ := json.Marshal(map[string]string{"refreshToken": refresh})
	request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh-token", strings.NewReader(string(refreshBody)))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusLocked {
		t.Fatalf("inactive account refresh status %d, want %d: %s", response.Code, http.StatusLocked, response.Body)
	}
}

func TestTransferParsesExactDecimalAmount(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE"}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/users/1/transfer?toUserId=2&currency=KSH&amount=0.123456789", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("transfer status %d: %s", response.Code, response.Body)
	}
	if !backend.lastTransfer.Equal(decimal.RequireFromString("0.123456789")) {
		t.Fatalf("transfer amount lost precision: %s", backend.lastTransfer)
	}
	var envelope map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope["success"] != true {
		t.Fatalf("invalid success response: %s (err %v)", response.Body, err)
	}
}

func TestCorsAllowsConfiguredWebAndLocalOriginsOnly(t *testing.T) {
	server := New(&fakeBackend{}, "test-secret-with-32-bytes-long-enough", time.Hour)
	for _, test := range []struct {
		origin string
		want   string
	}{
		{origin: "https://nyle-pay.vercel.app", want: "https://nyle-pay.vercel.app"},
		{origin: "http://localhost:3000", want: "http://localhost:3000"},
		{origin: "http://localhost.attacker.test:3000", want: ""},
	} {
		request := httptest.NewRequest(http.MethodOptions, "/api/users/1", nil)
		request.Header.Set("Origin", test.origin)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if got := response.Header().Get("Access-Control-Allow-Origin"); got != test.want {
			t.Errorf("origin %q allowed as %q, want %q", test.origin, got, test.want)
		}
	}
}

func TestMpesaDepositRequiresOwnerAndPersistsAcceptedCheckout(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE"}}
	provider := &fakeMpesaProvider{
		stkResponse: map[string]any{"ResponseCode": "0", "CheckoutRequestID": "ws_CO_123"},
	}
	server := NewWithMpesa(backend, secret, time.Hour, provider)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name       string
		userID     int
		authorized bool
		wantStatus int
	}{
		{name: "unauthenticated", userID: 1, wantStatus: http.StatusUnauthorized},
		{name: "different user", userID: 2, authorized: true, wantStatus: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/mpesa",
				strings.NewReader(fmt.Sprintf(`{"userId":%d,"amount":10,"currency":"KSH","mpesaNumber":"254712345678","method":"MPESA"}`, test.userID)))
			if test.authorized {
				request.Header.Set("Authorization", "Bearer "+token)
			}
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status %d, want %d: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
	if provider.stkCalls != 0 {
		t.Fatalf("provider called before ownership was verified: %d calls", provider.stkCalls)
	}

	fractionalRequest := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/mpesa", strings.NewReader(
		`{"userId":1,"amount":10.99,"currency":"KES","mpesaNumber":"0712345678","method":"MPESA"}`,
	))
	fractionalRequest.Header.Set("Authorization", "Bearer "+token)
	fractionalResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(fractionalResponse, fractionalRequest)
	if fractionalResponse.Code != http.StatusBadRequest || provider.stkCalls != 0 {
		t.Fatalf("fractional deposit status=%d provider calls=%d: %s",
			fractionalResponse.Code, provider.stkCalls, fractionalResponse.Body)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/mpesa", strings.NewReader(
		`{"userId":1,"amount":10,"currency":"KES","mpesaNumber":"0712345678","method":"MPESA"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("deposit status %d: %s", response.Code, response.Body)
	}
	if provider.stkCalls != 1 || provider.stkPhone != "254712345678" ||
		!provider.stkAmount.Equal(decimal.NewFromInt(10)) ||
		!strings.HasPrefix(provider.stkReference, "DEPOSIT_") {
		t.Fatalf("unexpected provider invocation: %#v", provider)
	}
	if backend.transaction.ExternalID != "ws_CO_123" || backend.transaction.Currency != "KSH" ||
		!backend.transaction.Amount.Equal(decimal.NewFromInt(10)) ||
		backend.transaction.Status != "PENDING" {
		t.Fatalf("unexpected pending transaction: %#v", backend.transaction)
	}
}

func TestMpesaCallbackVerifiesProviderStatusAndAcknowledgesReplay(t *testing.T) {
	backend := &fakeBackend{transaction: models.Transaction{
		ID: 22, UserID: 1, Type: "DEPOSIT", Provider: "MPESA",
		Amount: decimal.RequireFromString("10.99"), Currency: "KSH",
		Status: "PENDING", ExternalID: "ws_CO_123",
	}}
	provider := &fakeMpesaProvider{statusResponse: map[string]any{
		"CheckoutRequestID": "ws_CO_123", "ResultCode": "0",
	}}
	server := NewWithMpesa(backend, "test-secret-with-32-bytes-long-enough", time.Hour, provider)
	payload := `{"Body":{"stkCallback":{"ResultCode":0,"ResultDesc":"Success","CheckoutRequestID":"ws_CO_123","MerchantRequestID":"merchant-1","CallbackMetadata":{"Item":[{"Name":"Amount","Value":10},{"Name":"MpesaReceiptNumber","Value":"RCP123"},{"Name":"PhoneNumber","Value":254712345678}]}}}}`

	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(payload))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.settled != 1 {
		t.Fatalf("callback response status=%d settled=%d: %s", response.Code, backend.settled, response.Body)
	}
	if provider.statusCalls != 1 || backend.callbackCode != "0" ||
		backend.callbackAmount == nil || !backend.callbackAmount.Equal(decimal.NewFromInt(10)) ||
		mpesaString(backend.callbackDetails["MpesaReceiptNumber"]) != "RCP123" {
		t.Fatalf("unexpected settlement arguments: provider=%#v backend=%#v", provider, backend)
	}

	backend.transaction.Status = "COMPLETED"
	replay := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(payload))
	replayResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(replayResponse, replay)
	if replayResponse.Code != http.StatusOK || backend.settled != 1 || provider.statusCalls != 1 {
		t.Fatalf("replayed callback was not safely acknowledged: status=%d settled=%d status checks=%d",
			replayResponse.Code, backend.settled, provider.statusCalls)
	}
}

func TestMpesaCallbackDoesNotSettleWhenProviderStatusDoesNotMatch(t *testing.T) {
	backend := &fakeBackend{transaction: models.Transaction{
		ID: 22, UserID: 1, Type: "DEPOSIT", Provider: "MPESA",
		Amount: decimal.NewFromInt(10), Currency: "KSH",
		Status: "PENDING", ExternalID: "ws_CO_123",
	}}
	provider := &fakeMpesaProvider{statusResponse: map[string]any{
		"CheckoutRequestID": "ws_CO_other", "ResultCode": "0",
	}}
	server := NewWithMpesa(backend, "test-secret-with-32-bytes-long-enough", time.Hour, provider)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(
		`{"Body":{"stkCallback":{"ResultCode":0,"CheckoutRequestID":"ws_CO_123"}}}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || backend.settled != 0 {
		t.Fatalf("unverified callback was not rejected: status=%d settled=%d", response.Code, backend.settled)
	}
}

func TestMpesaCallbackForwardsAmountMismatchForReview(t *testing.T) {
	backend := &fakeBackend{transaction: models.Transaction{
		ID: 22, UserID: 1, Type: "DEPOSIT", Provider: "MPESA",
		Amount: decimal.RequireFromString("10.99"), Currency: "KSH",
		Status: "PENDING", ExternalID: "ws_CO_123",
	}}
	provider := &fakeMpesaProvider{statusResponse: map[string]any{
		"CheckoutRequestID": "ws_CO_123", "ResultCode": "0",
	}}
	server := NewWithMpesa(backend, "test-secret-with-32-bytes-long-enough", time.Hour, provider)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa", strings.NewReader(
		`{"Body":{"stkCallback":{"ResultCode":0,"CheckoutRequestID":"ws_CO_123","CallbackMetadata":{"Item":[{"Name":"Amount","Value":1000}]}}}}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.settled != 1 ||
		backend.callbackAmount == nil || !backend.callbackAmount.Equal(decimal.NewFromInt(1000)) {
		t.Fatalf("callback amount mismatch was not routed for review: status=%d settled=%d amount=%v",
			response.Code, backend.settled, backend.callbackAmount)
	}
}

func TestBankDepositReturnsConfiguredInstructionsAndPendingReference(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	collection := config.BankCollectionConfig{
		BankName:      "Settlement Bank",
		BankCode:      "COLLECT01",
		AccountName:   "NylePay Collections",
		AccountNumber: "99887766",
		SwiftCode:     "NYLPKE01",
	}
	server := NewWithPaymentConfig(backend, secret, time.Hour, nil, collection)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/bank", strings.NewReader(
		`{"userId":1,"amount":150.25,"currency":"KES","method":"BANK","bankCode":"kcb","bankName":" KCB Bank ","bankAccount":"12-34 567","accountName":" Ada Lovelace ","country":"ke","bankReference":" ref-123 "}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("bank deposit status %d: %s", response.Code, response.Body)
	}
	if backend.bankDepositCalls != 1 || backend.bankDepositInput.UserID != 1 ||
		!backend.bankDepositInput.Amount.Equal(decimal.RequireFromString("150.25")) ||
		backend.bankDepositInput.BankCode != "kcb" ||
		backend.bankDepositInput.BankName != " KCB Bank " ||
		backend.bankDepositInput.AccountNumber != "12-34 567" ||
		backend.bankDepositInput.Country != "ke" ||
		backend.bankDepositInput.RequestedReference != " ref-123 " {
		t.Fatalf("unexpected bank deposit intent: %#v", backend.bankDepositInput)
	}
	if backend.transaction.Type != "DEPOSIT" || backend.transaction.Provider != "BANK" ||
		backend.transaction.Status != "PENDING" {
		t.Fatalf("bank deposit was not kept pending: %#v", backend.transaction)
	}

	var envelope struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.Success || envelope.Message != "Bank deposit instructions generated" ||
		envelope.Data["reference"] != "REF-123" || envelope.Data["status"] != "PENDING" ||
		envelope.Data["transactionCode"] != "BK2NP-ABCDEF12" {
		t.Fatalf("unexpected bank deposit response: %#v", envelope)
	}
	details, ok := envelope.Data["bankDetails"].(map[string]any)
	if !ok || details["bankName"] != collection.BankName || details["bankCode"] != collection.BankCode ||
		details["accountNumber"] != collection.AccountNumber || details["accountName"] != collection.AccountName ||
		details["swiftCode"] != collection.SwiftCode || details["reference"] != "REF-123" ||
		details["currency"] != "KSH" || details["amount"] != float64(150.25) {
		t.Fatalf("unexpected collection details: %#v", envelope.Data["bankDetails"])
	}
	if !strings.Contains(envelope.Data["instructions"].(string), "BK2NP-ABCDEF12") {
		t.Fatalf("instructions omitted transaction code: %#v", envelope.Data["instructions"])
	}
}

func TestBankDepositRejectsPlaceholderCollectionAccount(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := New(backend, secret, time.Hour)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/bank", strings.NewReader(
		`{"userId":1,"amount":150,"currency":"KES","method":"BANK","bankCode":"kcb","bankAccount":"12345"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || backend.bankDepositCalls != 0 {
		t.Fatalf("placeholder collection account was used: status=%d calls=%d body=%s",
			response.Code, backend.bankDepositCalls, response.Body)
	}
}

func TestBankDepositValidatesMethodAndRequiredSourceDetails(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := New(backend, secret, time.Hour)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		body        string
		wantMessage string
	}{
		{
			name:        "wrong method",
			body:        `{"userId":1,"amount":10,"currency":"KSH","method":"MPESA"}`,
			wantMessage: "Deposit method must be BANK",
		},
		{
			name:        "missing bank code and name",
			body:        `{"userId":1,"amount":10,"currency":"KSH","method":"BANK","bankAccount":"1234"}`,
			wantMessage: "bankCode is required for bank deposits",
		},
		{
			name:        "missing account",
			body:        `{"userId":1,"amount":10,"currency":"KSH","method":"BANK","bankCode":"KCB"}`,
			wantMessage: "bankAccount is required for bank deposits",
		},
		{
			name:        "amount below minimum",
			body:        `{"userId":1,"amount":9.99,"currency":"KSH","method":"BANK","bankCode":"KCB","bankAccount":"1234"}`,
			wantMessage: "Minimum deposit is 10",
		},
		{
			name:        "currency required",
			body:        `{"userId":1,"amount":10,"method":"BANK","bankCode":"KCB","bankAccount":"1234"}`,
			wantMessage: "Currency is required",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/payments/deposit/bank", strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), test.wantMessage) {
				t.Fatalf("status=%d body=%s; want 400 containing %q", response.Code, response.Body, test.wantMessage)
			}
		})
	}
	if backend.bankDepositCalls != 0 {
		t.Fatalf("invalid requests created %d deposit intents", backend.bankDepositCalls)
	}
}

func TestMpesaWithdrawalReservesAndStaysProcessingUntilResultCallback(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeMpesaProvider{b2cResponse: map[string]any{
		"ResponseCode": "0", "ConversationID": "AG_123", "OriginatorConversationID": "AG_ORIG_123",
	}}
	server := NewWithMpesa(backend, secret, time.Hour, provider)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/payments/withdraw", strings.NewReader(
		`{"userId":1,"amount":125.50,"currency":"KES","method":"MPESA","mpesaNumber":"254712345678"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("withdraw status %d: %s", response.Code, response.Body)
	}
	if backend.withdrawalReserveCalls != 1 || provider.b2cCalls != 1 ||
		backend.withdrawalPhone != "254712345678" || provider.b2cPhone != "254712345678" ||
		!provider.b2cAmount.Equal(decimal.RequireFromString("125.50")) ||
		provider.b2cRemarks != "NylePay Withdrawal" ||
		backend.transaction.Status != "PROCESSING" ||
		backend.withdrawalProviderUpdates != 1 {
		t.Fatalf("unexpected withdrawal initiation state: backend=%#v provider=%#v", backend, provider)
	}
	var envelope struct {
		Success bool           `json:"success"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.Success || envelope.Data["status"] != "PROCESSING" ||
		envelope.Data["currency"] != "KSH" || envelope.Data["method"] != "MPESA" ||
		envelope.Data["estimatedCompletion"] != "1-3 business days" {
		t.Fatalf("unexpected withdrawal response: %#v", envelope)
	}

	callback := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa/result?token=test-callback-secret-with-at-least-32-bytes", strings.NewReader(
		`{"Result":{"ResultCode":0,"ResultDesc":"The service request is processed successfully.","ConversationID":"AG_123","OriginatorConversationID":"AG_ORIG_123","TransactionID":"TX123","ResultParameters":{"ResultParameter":[{"Key":"TransactionReceipt","Value":"RCP123"}]}}}`,
	))
	callbackResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(callbackResponse, callback)
	if callbackResponse.Code != http.StatusOK || callbackResponse.Body.String() != "Result processed successfully" ||
		backend.transaction.Status != "COMPLETED" || backend.withdrawalCallbackCalls != 1 ||
		backend.withdrawalCallbackRef != "AG_123" || backend.withdrawalCallbackCode != "0" ||
		backend.withdrawalFailures != 0 {
		t.Fatalf("result callback response=%d %q state=%#v", callbackResponse.Code, callbackResponse.Body, backend)
	}

	replay := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa/result?token=test-callback-secret-with-at-least-32-bytes", strings.NewReader(
		`{"Result":{"ResultCode":0,"ConversationID":"AG_123"}}`,
	))
	replayResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(replayResponse, replay)
	if replayResponse.Code != http.StatusOK || backend.withdrawalCallbackCalls != 1 {
		t.Fatalf("replayed callback changed final state: %d calls=%d", replayResponse.Code, backend.withdrawalCallbackCalls)
	}
}

func TestMpesaWithdrawalFailureAndTimeoutCallbacksArePublicAndTerminal(t *testing.T) {
	for _, test := range []struct {
		name        string
		path        string
		payload     string
		isTimeout   bool
		wantMessage string
	}{
		{
			name:        "failed result refunds",
			path:        "/api/payments/webhook/mpesa/result",
			payload:     `{"Result":{"ResultCode":1032,"ConversationID":"AG_FAIL","OriginatorConversationID":"AG_ORIG_FAIL"}}`,
			wantMessage: "Result processed successfully",
		},
		{
			name:        "timeout refunds",
			path:        "/api/payments/webhook/mpesa/timeout",
			payload:     `{"Result":{"ResultCode":0,"ConversationID":"AG_TIMEOUT","OriginatorConversationID":"AG_ORIG_TIMEOUT"}}`,
			isTimeout:   true,
			wantMessage: "Timeout processed successfully",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend := &fakeBackend{transaction: models.Transaction{
				ID: 51, UserID: 1, Type: "WITHDRAW", Provider: "MPESA",
				Amount: decimal.NewFromInt(250), Currency: "KSH",
				Status: "PROCESSING", ExternalID: "AG_FAIL",
			}}
			if test.isTimeout {
				backend.transaction.ExternalID = "AG_TIMEOUT"
			}
			server := NewWithMpesa(
				backend,
				"test-secret-with-32-bytes-long-enough",
				time.Hour,
				&fakeMpesaProvider{},
			)
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.payload))
			request.URL.RawQuery = "token=test-callback-secret-with-at-least-32-bytes"
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Body.String() != test.wantMessage ||
				backend.transaction.Status != "FAILED" || backend.withdrawalCallbackCalls != 1 ||
				backend.withdrawalCallbackTimeout != test.isTimeout {
				t.Fatalf("callback response=%d %q state=%#v", response.Code, response.Body, backend)
			}
		})
	}
}

func TestMpesaDisbursementCallbacksRequireConfiguredSharedToken(t *testing.T) {
	backend := &fakeBackend{transaction: models.Transaction{
		ID: 52, UserID: 1, Type: "WITHDRAW", Provider: "MPESA",
		Amount: decimal.NewFromInt(250), Currency: "KSH",
		Status: "PROCESSING", ExternalID: "AG_123",
	}}
	server := NewWithMpesa(
		backend,
		"test-secret-with-32-bytes-long-enough",
		time.Hour,
		&fakeMpesaProvider{},
	)
	request := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/mpesa/result", strings.NewReader(
		`{"Result":{"ResultCode":0,"ConversationID":"AG_123"}}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || backend.withdrawalCallbackCalls != 0 {
		t.Fatalf("callback without shared token was processed: status=%d calls=%d", response.Code, backend.withdrawalCallbackCalls)
	}
}

func TestAmbiguousMpesaWithdrawalInitiationKeepsFundsReserved(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeMpesaProvider{b2cError: fmt.Errorf("connection lost after request")}
	server := NewWithMpesa(backend, secret, time.Hour, provider)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/payments/withdraw", strings.NewReader(
		`{"userId":1,"amount":150,"currency":"KSH","method":"MPESA","mpesaNumber":"254712345678"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || backend.transaction.Status != "PROCESSING" ||
		backend.withdrawalFailures != 0 {
		t.Fatalf("ambiguous request was incorrectly refunded: status=%d transaction=%s failures=%d",
			response.Code, backend.transaction.Status, backend.withdrawalFailures)
	}
}

func TestDefinitiveMpesaB2CRejectionRefundsReservation(t *testing.T) {
	providerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/v1/generate" {
			_, _ = w.Write([]byte(`{"access_token":"access-token"}`))
			return
		}
		http.Error(w, "invalid B2C request", http.StatusBadRequest)
	}))
	defer providerServer.Close()
	client := mpesa.NewClient(config.MpesaConfig{
		ConsumerKey:        "consumer-key",
		ConsumerSecret:     "consumer-secret",
		Shortcode:          "174379",
		InitiatorName:      "nylepay",
		SecurityCredential: "encoded-credential",
		ResultURL:          "https://payments.example.test/api/payments/webhook/mpesa/result",
		TimeoutURL:         "https://payments.example.test/api/payments/webhook/mpesa/timeout",
		WebhookSecret:      "callback-secret-with-at-least-32-bytes",
	}, providerServer.Client(), providerServer.URL)
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := NewWithMpesa(backend, secret, time.Hour, client)
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/payments/withdraw", strings.NewReader(
		`{"userId":1,"amount":150,"currency":"KSH","method":"MPESA","mpesaNumber":"254712345678"}`,
	))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || backend.withdrawalReserveCalls != 1 ||
		backend.withdrawalFailures != 1 || backend.transaction.Status != "FAILED" {
		t.Fatalf("definitive rejection was not refunded: status=%d reserve=%d failures=%d transaction=%s",
			response.Code, backend.withdrawalReserveCalls, backend.withdrawalFailures, backend.transaction.Status)
	}
}

func TestAccountUpdatesPreserveValidationAndRequireSmsConfiguration(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	send := func(path, method, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}

	profileResponse := send("/api/users/1/profile", http.MethodPut,
		`{"fullName":"Ada Lovelace","phoneNumber":"+254712345678"}`)
	if profileResponse.Code != http.StatusOK || backend.lastFullName != "Ada Lovelace" {
		t.Fatalf("profile update failed: %d %s", profileResponse.Code, profileResponse.Body)
	}
	bankResponse := send("/api/users/1/bank?bankAccountNumber=123-45-678&bankName=KCB", http.MethodPut, "")
	if bankResponse.Code != http.StatusOK || backend.lastBank != "12345678" || backend.user.BankVerificationStatus != "PENDING" {
		t.Fatalf("bank update failed: %d %s", bankResponse.Code, bankResponse.Body)
	}
	mpesaResponse := send("/api/users/1/mpesa?mpesaNumber=254712345678", http.MethodPut, "")
	if mpesaResponse.Code != http.StatusServiceUnavailable || strings.Contains(mpesaResponse.Body.String(), `"smsSent":true`) {
		t.Fatalf("M-Pesa update should fail explicitly when verification SMS is not configured: %d %s",
			mpesaResponse.Code, mpesaResponse.Body)
	}
	invalidResponse := send("/api/users/1/mpesa?mpesaNumber=123", http.MethodPut, "")
	if invalidResponse.Code != http.StatusBadRequest {
		t.Fatalf("invalid M-Pesa number accepted: %d", invalidResponse.Code)
	}
}

func TestBusinessAccessRequestAndConfirmation(t *testing.T) {
	backend := &fakeBackend{}
	mailer := &fakeSecurityMailer{}
	server := NewWithAccountSecurityProviders(
		backend, "test-secret-with-32-bytes-long-enough", time.Hour, nil,
		defaultBankCollectionConfig(), mailer, &fakeSMSSender{}, "https://business.example.test",
	)

	request := httptest.NewRequest(http.MethodPost, "/api/auth/business-access/request", strings.NewReader(
		`{"fullName":"Ada Lovelace","email":"ada@example.com","password":"SecurePass!234","mode":"signup"}`,
	))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.user.AccountStatus != "PENDING_EMAIL" {
		t.Fatalf("business access request failed: %d %s", response.Code, response.Body)
	}
	if mailer.businessCode == "" || strings.Contains(response.Body.String(), mailer.businessCode) {
		t.Fatal("business verification code was not delivered privately")
	}

	request = httptest.NewRequest(http.MethodPost, "/api/auth/business-access/confirm", strings.NewReader(
		fmt.Sprintf(`{"email":"ada@example.com","code":%q}`, mailer.businessCode),
	))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !backend.user.EmailVerified ||
		backend.user.AccountStatus != "ACTIVE" || !strings.Contains(response.Body.String(), `"token"`) {
		t.Fatalf("business access confirmation failed: %d %s", response.Code, response.Body)
	}
}

func TestPasswordResetUsesExpiringSingleUseToken(t *testing.T) {
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("OldSecurePass!123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeBackend{user: models.User{
		ID: 1, FullName: "Ada Lovelace", Email: "ada@example.com",
		Password: string(passwordHash), Role: "USER", AccountStatus: "ACTIVE",
	}}
	mailer := &fakeSecurityMailer{}
	server := NewWithAccountSecurityProviders(
		backend, "test-secret-with-32-bytes-long-enough", time.Hour, nil,
		defaultBankCollectionConfig(), mailer, &fakeSMSSender{}, "https://business.example.test",
	)

	request := httptest.NewRequest(http.MethodPost, "/api/auth/forgot-password",
		strings.NewReader(`{"email":"ada@example.com"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || mailer.passwordURL == "" {
		t.Fatalf("password reset request failed: %d %s", response.Code, response.Body)
	}
	if strings.Contains(response.Body.String(), "ada@example.com") || strings.Contains(response.Body.String(), "token") {
		t.Fatal("password reset request exposed account or token information")
	}
	resetURL, err := url.Parse(mailer.passwordURL)
	if err != nil {
		t.Fatal(err)
	}
	token := resetURL.Query().Get("token")
	resetBody := fmt.Sprintf(`{"token":%q,"newPassword":%q}`, token, "NewSecurePass!456")
	request = httptest.NewRequest(http.MethodPost, "/api/auth/reset-password", strings.NewReader(resetBody))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || bcrypt.CompareHashAndPassword(
		[]byte(backend.user.Password), []byte("NewSecurePass!456"),
	) != nil {
		t.Fatalf("password reset failed: %d %s", response.Code, response.Body)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/auth/reset-password", strings.NewReader(resetBody))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("password reset token was reusable: %d %s", response.Code, response.Body)
	}
}

func TestLoginFailsClosedWhenFailureCounterCannotBePersisted(t *testing.T) {
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeBackend{
		user: models.User{
			ID: 1, Email: "ada@example.com", Password: string(passwordHash),
			Role: "USER", AccountStatus: "ACTIVE",
		},
		loginFailureErr: errors.New("database unavailable"),
	}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"email":"ada@example.com","password":"wrong password"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("login did not fail closed: status %d, response %s", response.Code, response.Body)
	}
}

func TestOtpSetupAndLoginRequireVerifiedCodes(t *testing.T) {
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("correct horse"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeBackend{user: models.User{
		ID: 1, FullName: "Ada Lovelace", Email: "ada@example.com",
		Password: string(passwordHash), Role: "USER", AccountStatus: "ACTIVE",
	}}
	mailer := &fakeSecurityMailer{}
	server := NewWithAccountSecurityProviders(
		backend, "test-secret-with-32-bytes-long-enough", time.Hour, nil,
		defaultBankCollectionConfig(), mailer, &fakeSMSSender{}, "https://business.example.test",
	)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	authHeader := "Bearer " + token
	send := func(path, body string, authenticated bool) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if authenticated {
			request.Header.Set("Authorization", authHeader)
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}

	if response := send("/api/auth/otp/request?userId=1&purpose=ENABLE_2FA", "", true); response.Code != http.StatusOK {
		t.Fatalf("OTP request failed: %d %s", response.Code, response.Body)
	}
	verifyURL := "/api/auth/otp/verify?userId=1&purpose=ENABLE_2FA"
	if response := send(verifyURL, fmt.Sprintf(`{"otp":%q}`, mailer.otpCode), true); response.Code != http.StatusOK {
		t.Fatalf("OTP verification failed: %d %s", response.Code, response.Body)
	}
	if response := send("/api/auth/otp/enable?userId=1", "", true); response.Code != http.StatusOK ||
		!backend.user.OTPEnabled {
		t.Fatalf("2FA enable failed: %d %s", response.Code, response.Body)
	}
	if response := send("/api/auth/otp/request?userId=1&purpose=DISABLE_2FA", "", true); response.Code != http.StatusOK {
		t.Fatalf("OTP request for 2FA disable failed: %d %s", response.Code, response.Body)
	}
	disableVerifyURL := "/api/auth/otp/verify?userId=1&purpose=DISABLE_2FA"
	if response := send(disableVerifyURL, fmt.Sprintf(`{"otp":%q}`, mailer.otpCode), true); response.Code != http.StatusOK {
		t.Fatalf("OTP verification for 2FA disable failed: %d %s", response.Code, response.Body)
	}
	if response := send("/api/auth/otp/disable?userId=1", "", true); response.Code != http.StatusOK ||
		backend.user.OTPEnabled {
		t.Fatalf("2FA disable failed: %d %s", response.Code, response.Body)
	}
	backend.user.OTPEnabled = true

	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(
		`{"email":"ada@example.com","password":"correct horse"}`,
	))
	loginResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(loginResponse, login)
	if loginResponse.Code != http.StatusAccepted || strings.Contains(loginResponse.Body.String(), `"token"`) {
		t.Fatalf("OTP-enabled login issued access without verification: %d %s", loginResponse.Code, loginResponse.Body)
	}
	loginVerify := "/api/auth/otp/verify?userId=1&purpose=LOGIN"
	loginVerifyResponse := send(loginVerify, fmt.Sprintf(`{"otp":%q}`, mailer.otpCode), false)
	if loginVerifyResponse.Code != http.StatusOK || !strings.Contains(loginVerifyResponse.Body.String(), `"token"`) {
		t.Fatalf("verified OTP did not complete login: %d %s", loginVerifyResponse.Code, loginVerifyResponse.Body)
	}
}

func TestMpesaVerificationRequiresSmsAndAuthenticatedOwner(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE",
	}}
	mailer := &fakeSecurityMailer{}
	smsSender := &fakeSMSSender{}
	server := NewWithAccountSecurityProviders(
		backend, "test-secret-with-32-bytes-long-enough", time.Hour, nil,
		defaultBankCollectionConfig(), mailer, smsSender, "https://business.example.test",
	)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), backend.user.Email, "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	update := httptest.NewRequest(http.MethodPut, "/api/users/1/mpesa?mpesaNumber=254712345678", nil)
	update.Header.Set("Authorization", "Bearer "+token)
	updateResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(updateResponse, update)
	if updateResponse.Code != http.StatusOK || smsSender.to != "254712345678" ||
		!strings.Contains(smsSender.message, "NylePay verification code") {
		t.Fatalf("M-Pesa verification code was not sent: %d %s", updateResponse.Code, updateResponse.Body)
	}

	verifyURL := "/api/auth/verify-mpesa?userId=1"
	verifyBody := fmt.Sprintf(`{"verificationCode":%q}`,
		strings.TrimPrefix(smsSender.message, "Your NylePay verification code is "))
	unauthenticated := httptest.NewRequest(http.MethodPost, verifyURL, strings.NewReader(verifyBody))
	unauthenticatedResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated M-Pesa verification was accepted: %d", unauthenticatedResponse.Code)
	}

	verify := httptest.NewRequest(http.MethodPost, verifyURL, strings.NewReader(verifyBody))
	verify.Header.Set("Authorization", "Bearer "+token)
	verifyResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(verifyResponse, verify)
	if verifyResponse.Code != http.StatusOK || !backend.user.MpesaVerified {
		t.Fatalf("M-Pesa verification failed: %d %s", verifyResponse.Code, verifyResponse.Body)
	}
}

func TestTransactionReadsArePaginatedAndScopedToOwner(t *testing.T) {
	backend := &fakeBackend{
		user:        models.User{ID: 1, Email: "ada@example.com", Role: "USER"},
		transaction: models.Transaction{ID: 90, UserID: 1, Type: "DEPOSIT", Status: "COMPLETED"},
	}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/payments/user/1/transactions?page=2&size=5", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || backend.lastPage != 2 || backend.lastSize != 5 {
		t.Fatalf("transaction list pagination failed: %d %s", response.Code, response.Body)
	}
	var envelope struct {
		Data struct {
			Page         int                  `json:"page"`
			Size         int                  `json:"size"`
			Transactions []models.Transaction `json:"transactions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Page != 2 || envelope.Data.Size != 5 || len(envelope.Data.Transactions) != 1 {
		t.Fatalf("unexpected page response: %+v", envelope.Data)
	}

	detail := httptest.NewRequest(http.MethodGet, "/api/payments/transaction/90", nil)
	detail.Header.Set("Authorization", "Bearer "+token)
	detailResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(detailResponse, detail)
	if detailResponse.Code != http.StatusOK {
		t.Fatalf("transaction detail failed: %d %s", detailResponse.Code, detailResponse.Body)
	}
	backend.transaction.UserID = 2
	detail = httptest.NewRequest(http.MethodGet, "/api/payments/transaction/90", nil)
	detail.Header.Set("Authorization", "Bearer "+token)
	detailResponse = httptest.NewRecorder()
	server.Handler().ServeHTTP(detailResponse, detail)
	if detailResponse.Code != http.StatusForbidden {
		t.Fatalf("transaction detail leaked another user's data: status %d", detailResponse.Code)
	}
}

func TestAppPINIsHashedAndOnlyValidPINUnlocks(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"), "ada@example.com", "USER", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(pin string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"pin": pin})
		request := httptest.NewRequest(http.MethodPost, "/api/app-pin/setup", strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}
	setup := call("0492")
	if setup.Code != http.StatusOK {
		t.Fatalf("PIN setup failed: %d %s", setup.Code, setup.Body)
	}
	if backend.pinHash == "0492" || bcrypt.CompareHashAndPassword([]byte(backend.pinHash), []byte("0492")) != nil {
		t.Fatal("PIN was not stored as a valid BCrypt hash")
	}
	if response := call("49x2"); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed PIN was accepted: %d", response.Code)
	}

	verify := func(pin string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"pin": pin})
		request := httptest.NewRequest(http.MethodPost, "/api/app-pin/verify", strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}
	if response := verify("0000"); response.Code != http.StatusUnauthorized || backend.pinUnlocks != 0 {
		t.Fatalf("invalid PIN unlocked the app: status %d unlocks %d", response.Code, backend.pinUnlocks)
	}
	if response := verify("0492"); response.Code != http.StatusOK || backend.pinUnlocks != 1 {
		t.Fatalf("valid PIN verification failed: status %d unlocks %d", response.Code, backend.pinUnlocks)
	}
}

func TestAppPINVerificationLocksAfterFiveFailures(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE",
	}}
	hash, err := bcrypt.GenerateFromPassword([]byte("0492"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	backend.pinHash = string(hash)
	token, err := auth.Issue([]byte("test-secret-with-32-bytes-long-enough"),
		backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	server := New(backend, "test-secret-with-32-bytes-long-enough", time.Hour)
	verify := func(pin string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"pin": pin})
		request := httptest.NewRequest(http.MethodPost, "/api/app-pin/verify", strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		return response
	}
	for attempt := 1; attempt <= 5; attempt++ {
		response := verify("0000")
		want := http.StatusUnauthorized
		if attempt == 5 {
			want = http.StatusLocked
		}
		if response.Code != want {
			t.Fatalf("PIN attempt %d returned %d, want %d: %s", attempt, response.Code, want, response.Body)
		}
	}
	if response := verify("0492"); response.Code != http.StatusLocked || backend.pinUnlocks != 0 {
		t.Fatalf("locked PIN accepted a correct value: status %d unlocks %d", response.Code, backend.pinUnlocks)
	}
	backend.appPINLockout = time.Now().Add(-time.Minute)
	if response := verify("0492"); response.Code != http.StatusOK || backend.pinUnlocks != 1 {
		t.Fatalf("correct PIN was not accepted after lockout expiry: status %d unlocks %d", response.Code, backend.pinUnlocks)
	}
}

func TestRefreshTokenRotatesAndRejectsUnknownTokens(t *testing.T) {
	key := []byte("test-secret-with-32-bytes-long-enough")
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", AccountStatus: "ACTIVE",
	}}
	server := New(backend, string(key), time.Hour)
	refresh, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.CreateAuthSession(context.Background(), "refresh-session", 1,
		auth.HashRefreshToken(refresh), time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	refreshBody, _ := json.Marshal(map[string]string{"refreshToken": refresh})
	request := httptest.NewRequest(http.MethodPost, "/api/auth/refresh-token", strings.NewReader(string(refreshBody)))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("valid refresh token rejected: %d %s", response.Code, response.Body)
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	access, ok := envelope.Data["accessToken"].(string)
	if !ok {
		t.Fatalf("refreshed access token missing: %s", response.Body)
	}
	claims, err := auth.Parse(key, access)
	if err != nil || claims.Subject != backend.user.Email {
		t.Fatalf("returned access token invalid: claims=%+v err=%v", claims, err)
	}
	profileRequest := httptest.NewRequest(http.MethodGet, "/api/users/1/balance", nil)
	profileRequest.Header.Set("Authorization", "Bearer "+access)
	profileResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(profileResponse, profileRequest)
	if profileResponse.Code != http.StatusOK {
		t.Fatalf("new access token did not use the refreshed session: %d %s", profileResponse.Code, profileResponse.Body)
	}

	reusedBody, _ := json.Marshal(map[string]string{"refreshToken": refresh})
	request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh-token", strings.NewReader(string(reusedBody)))
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("reused refresh token returned %d, want unauthorized", response.Code)
	}
	profileRequest = httptest.NewRequest(http.MethodGet, "/api/users/1/balance", nil)
	profileRequest.Header.Set("Authorization", "Bearer "+access)
	profileResponse = httptest.NewRecorder()
	server.Handler().ServeHTTP(profileResponse, profileRequest)
	if profileResponse.Code != http.StatusUnauthorized {
		t.Fatalf("refresh reuse did not revoke the associated access session: %d %s",
			profileResponse.Code, profileResponse.Body)
	}
	unknown, err := auth.NewOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		token string
		want  int
	}{
		{token: unknown, want: http.StatusUnauthorized},
		{token: "", want: http.StatusBadRequest},
	} {
		body, _ := json.Marshal(map[string]string{"refreshToken": test.token})
		request = httptest.NewRequest(http.MethodPost, "/api/auth/refresh-token", strings.NewReader(string(body)))
		response = httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != test.want {
			t.Errorf("refresh token %q returned %d, want %d", test.token, response.Code, test.want)
		}
	}
}

func TestLogoutRevokesAccessToken(t *testing.T) {
	key := []byte("test-secret-with-32-bytes-long-enough")
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server := New(backend, string(key), time.Hour)
	token, err := auth.Issue(key, backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := auth.Parse(key, token)
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.CreateAuthSession(context.Background(), claims.Session, backend.user.ID,
		"logout-refresh-hash", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	logout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logout.Header.Set("Authorization", "Bearer "+token)
	logoutResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusOK {
		t.Fatalf("logout acknowledgement failed: %d %s", logoutResponse.Code, logoutResponse.Body)
	}
	profile := httptest.NewRequest(http.MethodGet, "/api/users/1/balance", nil)
	profile.Header.Set("Authorization", "Bearer "+token)
	profileResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(profileResponse, profile)
	if profileResponse.Code != http.StatusUnauthorized {
		t.Fatalf("logout did not revoke access token: %d %s", profileResponse.Code, profileResponse.Body)
	}
}

func TestCryptoWalletCreationRoutesPersistEncryptedKeysAndKeepThemPrivate(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		path string
		raw  bool
	}{
		{path: "/api/users/1/crypto-wallet"},
		{path: "/api/wallet/create-crypto/1", raw: true},
	} {
		server := New(backend, secret, time.Hour)
		server.encryptionSecretKey = "wallet-encryption-secret-for-tests"
		request := httptest.NewRequest(http.MethodPost, test.path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("POST %s failed: %d %s", test.path, response.Code, response.Body)
		}
		if !strings.Contains(response.Body.String(), "ETHEREUM") ||
			!strings.Contains(response.Body.String(), "supportedTokens") {
			t.Errorf("POST %s did not return wallet metadata: %s", test.path, response.Body)
		}
		if !test.raw && !strings.Contains(response.Body.String(), "Crypto wallet created successfully") {
			t.Errorf("user wallet route did not use the success envelope: %s", response.Body)
		}
		if test.raw && strings.Contains(response.Body.String(), `"status"`) {
			t.Errorf("wallet route should return the Java raw response shape: %s", response.Body)
		}
		if backend.cryptoWalletAddress == "" || backend.cryptoWalletEncryptedKey == "" {
			t.Fatal("wallet address or encrypted private key was not persisted")
		}
		if strings.Contains(response.Body.String(), backend.cryptoWalletEncryptedKey) {
			t.Fatal("response exposed the encrypted private key")
		}
	}

	request := httptest.NewRequest(http.MethodPost, "/api/wallet/create-crypto/2", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	New(backend, secret, time.Hour).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("wallet creation for another user returned %d, want forbidden", response.Code)
	}
}

func TestIdentityVerificationSubmitsAndPersistsOnlyProviderReference(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeIdentityProvider{jobReference: "smile-job-123"}
	server := New(backend, secret, time.Hour)
	server.identityProvider = provider
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	query := url.Values{
		"documentType":   {"ID"},
		"documentNumber": {"ID-PRIVATE-7281"},
		"country":        {"ke"},
	}
	request := httptest.NewRequest(http.MethodPost, "/api/users/1/verify-identity?"+query.Encode(), nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("identity submission failed: %d %s", response.Code, response.Body)
	}
	if provider.calls != 1 || provider.userID != 1 ||
		provider.documentType != "NATIONAL_ID" || provider.documentNumber != "ID-PRIVATE-7281" ||
		provider.country != "KE" {
		t.Fatalf("provider received unexpected identity request: %+v", provider)
	}
	if backend.kycProvider != "SMILE_IDENTITY" || backend.kycReference != "smile-job-123" ||
		backend.user.KycStatus != "PENDING" {
		t.Fatalf("KYC submission was not persisted: %+v", backend.user)
	}
	if strings.Contains(response.Body.String(), "ID-PRIVATE-7281") ||
		!strings.Contains(response.Body.String(), "smile-job-123") {
		t.Fatalf("response leaked identity data or omitted job reference: %s", response.Body)
	}
}

func TestIdentityVerificationAcceptsJSONBodyAndDefaultCountry(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeIdentityProvider{jobReference: "smile-json-123"}
	server := New(backend, secret, time.Hour)
	server.identityProvider = provider
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"documentType":"DRIVER_LICENSE","documentNumber":"DL-12345","selfieBase64":"aGVsbG8="}`
	request := httptest.NewRequest(http.MethodPost, "/api/users/1/verify-identity", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("JSON identity submission failed: %d %s", response.Code, response.Body)
	}
	if provider.documentType != "DRIVERS_LICENSE" || provider.country != "KE" || provider.selfie != "aGVsbG8=" {
		t.Fatalf("JSON identity request was not normalized: %+v", provider)
	}
}

func TestPendingIdentityVerificationIsNotSubmittedAgain(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", KycStatus: "PENDING", KycReference: "smile-existing",
	}}
	provider := &fakeIdentityProvider{jobReference: "unused"}
	server := New(backend, secret, time.Hour)
	server.identityProvider = provider
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost,
		"/api/users/1/verify-identity?documentType=PASSPORT&documentNumber=P123456", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || provider.calls != 0 ||
		!strings.Contains(response.Body.String(), "smile-existing") {
		t.Fatalf("pending verification was resubmitted: %d calls=%d %s", response.Code, provider.calls, response.Body)
	}
}

func TestIdentityVerificationRejectsInvalidInputAndDoesNotAutoApprove(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeIdentityProvider{jobReference: "unused"}
	server := New(backend, secret, time.Hour)
	server.identityProvider = provider
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost,
		"/api/users/1/verify-identity?documentType=PASSPORT&documentNumber=P123456&country=KE&selfieBase64=not-base64", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || provider.calls != 0 {
		t.Fatalf("invalid selfie returned %d and invoked provider %d times", response.Code, provider.calls)
	}

	server.identityProvider = nil
	request = httptest.NewRequest(http.MethodPost,
		"/api/users/1/verify-identity?documentType=PASSPORT&documentNumber=P123456", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "VERIFIED") {
		t.Fatalf("unconfigured identity provider did not fail safely: %d %s", response.Code, response.Body)
	}
}

func TestVerifiedIdentityIsNotResubmitted(t *testing.T) {
	const secret = "test-secret-with-32-bytes-long-enough"
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", KycStatus: "VERIFIED",
	}}
	provider := &fakeIdentityProvider{}
	server := New(backend, secret, time.Hour)
	server.identityProvider = provider
	token, err := auth.Issue([]byte(secret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost,
		"/api/users/1/verify-identity?documentType=PASSPORT&documentNumber=P123456", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || provider.calls != 0 ||
		!strings.Contains(response.Body.String(), "ALREADY_VERIFIED") {
		t.Fatalf("verified user was resubmitted: %d calls=%d %s", response.Code, provider.calls, response.Body)
	}
}

func TestKYCStatusReturnsAuthenticatedUserStatusAndLimit(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", KycStatus: "VERIFIED",
		KycProvider: "SMILE_IDENTITY",
	}}
	server, token := businessServerWithToken(t, backend, "")
	response := businessRequest(server, token, http.MethodGet, "/api/kyc/status", "")
	if response.Code != http.StatusOK {
		t.Fatalf("KYC status failed: %d %s", response.Code, response.Body)
	}
	var data map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["kycStatus"] != "VERIFIED" || data["kycProvider"] != "SMILE_IDENTITY" ||
		data["verifiedAt"] != "" || data["monthlyLimit"] != float64(70000) {
		t.Fatalf("unexpected KYC status response: %#v", data)
	}
	if _, wrapped := data["success"]; wrapped {
		t.Fatalf("KYC status did not preserve the Java response shape: %#v", data)
	}
}

func TestKYCSubmitUsesJavaRequestFieldsAndDoesNotEchoDocumentNumber(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	provider := &fakeIdentityProvider{jobReference: "smile-kyc-123"}
	server, token := businessServerWithToken(t, backend, "")
	server.identityProvider = provider
	body := `{"idType":"NATIONAL_ID","idNumber":"PRIVATE-ID-1234","country":"ke"}`
	response := businessRequest(server, token, http.MethodPost, "/api/kyc/submit", body)
	if response.Code != http.StatusOK {
		t.Fatalf("KYC submission failed: %d %s", response.Code, response.Body)
	}
	var data map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["status"] != "PENDING" || data["jobReference"] != "smile-kyc-123" ||
		provider.calls != 1 || provider.documentType != "NATIONAL_ID" ||
		provider.documentNumber != "PRIVATE-ID-1234" || provider.country != "KE" {
		t.Fatalf("KYC request was not normalized or submitted: data=%#v provider=%+v", data, provider)
	}
	if backend.kycProvider != "SMILE_IDENTITY" || backend.kycReference != "smile-kyc-123" ||
		backend.user.KycStatus != "PENDING" {
		t.Fatalf("KYC job was not persisted: %+v", backend.user)
	}
	if strings.Contains(response.Body.String(), "PRIVATE-ID-1234") {
		t.Fatalf("KYC response exposed document data: %s", response.Body)
	}
}

func TestKYCWebhookRequiresSignatureAndUpdatesVerificationResult(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", KycStatus: "PENDING",
		KycProvider: "SMILE_IDENTITY", KycReference: "smile-hook-123",
	}}
	provider := &fakeIdentityProvider{}
	server, _ := businessServerWithToken(t, backend, "")
	server.identityProvider = provider
	body := `{"SmileJobID":"smile-hook-123","ResultCode":"0810","id_number":"PRIVATE-ID-1234"}`
	request := httptest.NewRequest(http.MethodPost, "/api/kyc/webhook", strings.NewReader(body))
	request.Header.Set("Response-Timestamp", "2026-04-22T12:00:00Z")
	request.Header.Set("Response-Signature", "test-signature")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || backend.kycResultCalls != 0 {
		t.Fatalf("unsigned KYC result was accepted: %d calls=%d %s", response.Code, backend.kycResultCalls, response.Body)
	}

	provider.webhookVerified = true
	request = httptest.NewRequest(http.MethodPost, "/api/kyc/webhook", strings.NewReader(body))
	request.Header.Set("Response-Timestamp", "2026-04-22T12:00:00Z")
	request.Header.Set("Response-Signature", "test-signature")
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "OK" ||
		backend.kycResultCalls != 1 || backend.user.KycStatus != "VERIFIED" ||
		backend.user.AccountNumber == "" {
		t.Fatalf("valid KYC result was not processed: %d calls=%d user=%+v body=%s",
			response.Code, backend.kycResultCalls, backend.user, response.Body)
	}
	if strings.Contains(response.Body.String(), "PRIVATE-ID-1234") {
		t.Fatal("KYC webhook response exposed identity data")
	}
}

func TestKYCWebhookRejectsUnknownJobReference(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", Role: "USER", KycStatus: "PENDING",
		KycReference: "another-job",
	}}
	provider := &fakeIdentityProvider{webhookVerified: true}
	server, _ := businessServerWithToken(t, backend, "")
	server.identityProvider = provider
	request := httptest.NewRequest(http.MethodPost, "/api/kyc/webhook",
		strings.NewReader(`{"SmileJobID":"unknown-job","ResultCode":"0810"}`))
	request.Header.Set("Response-Timestamp", "2026-04-22T12:00:00Z")
	request.Header.Set("Response-Signature", "test-signature")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || backend.kycResultCalls != 1 {
		t.Fatalf("unknown KYC result was not rejected: %d calls=%d %s",
			response.Code, backend.kycResultCalls, response.Body)
	}
}

func businessServerWithToken(t *testing.T, backend *fakeBackend, encryptionSecret string) (*Server, string) {
	t.Helper()
	const jwtSecret = "test-secret-with-32-bytes-long-enough"
	server := New(backend, jwtSecret, time.Hour)
	server.encryptionSecretKey = encryptionSecret
	token, err := auth.Issue([]byte(jwtSecret), backend.user.Email, backend.user.Role, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return server, token
}

func businessRequest(server *Server, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func businessResponseData(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode business response: %v: %s", err, response.Body)
	}
	return envelope.Data
}

func TestBusinessMeAndSandboxKeysCreateAndReuseWorkspace(t *testing.T) {
	backend := &fakeBackend{user: models.User{
		ID: 1, Email: "ada@example.com", FullName: "Ada Lovelace",
		AccountNumber: "NPYABC1234", EmailVerified: true, Role: "USER",
	}}
	server, token := businessServerWithToken(t, backend, "business-encryption-key-at-least-32-bytes")
	me := businessRequest(server, token, http.MethodGet, "/api/business/me", "")
	if me.Code != http.StatusOK {
		t.Fatalf("business profile failed: %d %s", me.Code, me.Body)
	}
	meData := businessResponseData(t, me)
	if meData["businessName"] != "Sandbox Workspace" || meData["email"] != backend.user.Email ||
		meData["emailVerified"] != true {
		t.Fatalf("business profile is incomplete: %#v", meData)
	}
	apiKeys, ok := meData["apiKeys"].(map[string]any)
	if !ok {
		t.Fatalf("business profile omitted apiKeys: %#v", meData)
	}
	secretKey, ok := apiKeys["secretKey"].(string)
	if !ok || !strings.HasPrefix(secretKey, "npy_test_sk_") {
		t.Fatalf("sandbox secret key was not returned: %#v", apiKeys)
	}
	decrypted, err := secretstore.DecryptAESGCM(server.encryptionSecretKey, backend.merchant.EncryptedSecretKey)
	if err != nil || string(decrypted) != secretKey {
		t.Fatalf("sandbox secret was not encrypted at rest: err=%v", err)
	}
	clear(decrypted)
	if strings.Contains(me.Body.String(), backend.merchant.EncryptedSecretKey) {
		t.Fatal("business response exposed the encrypted secret key")
	}

	keysResponse := businessRequest(server, token, http.MethodGet, "/api/business/sandbox-keys", "")
	if keysResponse.Code != http.StatusOK {
		t.Fatalf("sandbox key lookup failed: %d %s", keysResponse.Code, keysResponse.Body)
	}
	keys := businessResponseData(t, keysResponse)
	if keys["secretKey"] != secretKey || backend.workspaceCalls != 2 {
		t.Fatalf("sandbox workspace did not reuse credentials: keys=%#v calls=%d", keys, backend.workspaceCalls)
	}
}

func TestBusinessRegistrationReturnsProductionSecretsOnlyWhenGenerated(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server, token := businessServerWithToken(t, backend, "business-encryption-key-at-least-32-bytes")
	seedVerifiedOTP(backend, "PRODUCTION_CREDENTIALS")
	body := `{"businessName":"Ada Labs","webhookUrl":"https://merchant.example.test/events"}`
	created := businessRequest(server, token, http.MethodPost, "/api/business/register", body)
	if created.Code != http.StatusOK {
		t.Fatalf("business registration failed: %d %s", created.Code, created.Body)
	}
	createdData := businessResponseData(t, created)
	secretKey, ok := createdData["secretKey"].(string)
	if !ok || !strings.HasPrefix(secretKey, "npy_sec_") ||
		createdData["status"] != "PENDING" || createdData["settlementMethod"] != "MPESA" {
		t.Fatalf("new business credentials are incomplete: %#v", createdData)
	}
	if backend.businessInput.BusinessEmail != backend.user.Email ||
		backend.businessInput.WebhookURL != "https://merchant.example.test/events" {
		t.Fatalf("business defaults or webhook URL were not persisted: %+v", backend.businessInput)
	}
	decrypted, err := secretstore.DecryptAESGCM(server.encryptionSecretKey, backend.merchant.EncryptedSecretKey)
	if err != nil || string(decrypted) != secretKey {
		t.Fatalf("production secret was not encrypted at rest: err=%v", err)
	}
	clear(decrypted)
	if strings.Contains(created.Body.String(), backend.merchant.EncryptedSecretKey) {
		t.Fatal("business response exposed the encrypted production secret")
	}

	seedVerifiedOTP(backend, "PRODUCTION_CREDENTIALS")
	updated := businessRequest(server, token, http.MethodPost, "/api/business/register",
		`{"businessName":"Ada Labs Updated"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("business profile update failed: %d %s", updated.Code, updated.Body)
	}
	updatedData := businessResponseData(t, updated)
	if _, exposed := updatedData["secretKey"]; exposed {
		t.Fatalf("existing production secret was returned again: %#v", updatedData)
	}
	if updatedData["hasSecretKey"] != true || backend.merchant.BusinessName != "Ada Labs Updated" {
		t.Fatalf("business profile update did not preserve key or update name: %#v", updatedData)
	}
}

func TestBusinessRegistrationUpgradesSandboxCredentialsAndValidatesWebhookURL(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server, token := businessServerWithToken(t, backend, "business-encryption-key-at-least-32-bytes")
	sandbox := businessRequest(server, token, http.MethodGet, "/api/business/sandbox-keys", "")
	if sandbox.Code != http.StatusOK {
		t.Fatalf("sandbox setup failed: %d %s", sandbox.Code, sandbox.Body)
	}
	oldPublicKey := backend.merchant.PublicKey
	seedVerifiedOTP(backend, "PRODUCTION_CREDENTIALS")
	registered := businessRequest(server, token, http.MethodPost, "/api/business/register",
		`{"businessName":"Ada Labs","webhookUrl":"https://merchant.example.test/hook"}`)
	if registered.Code != http.StatusOK {
		t.Fatalf("sandbox-to-business registration failed: %d %s", registered.Code, registered.Body)
	}
	data := businessResponseData(t, registered)
	if backend.merchant.PublicKey == oldPublicKey || !strings.HasPrefix(backend.merchant.PublicKey, "npy_pub_") {
		t.Fatalf("sandbox credentials were not rotated: old=%s new=%s", oldPublicKey, backend.merchant.PublicKey)
	}
	if _, exposed := data["secretKey"]; !exposed {
		t.Fatalf("new production key was not returned once: %#v", data)
	}

	invalidWebhook := businessRequest(server, token, http.MethodPost, "/api/business/register",
		`{"businessName":"Ada Labs","webhookUrl":"http://merchant.example.test/hook"}`)
	if invalidWebhook.Code != http.StatusBadRequest {
		t.Fatalf("non-HTTPS webhook URL returned %d, want bad request", invalidWebhook.Code)
	}
}

func TestBusinessAccessRequiresAuthenticationAndEncryptionKey(t *testing.T) {
	backend := &fakeBackend{user: models.User{ID: 1, Email: "ada@example.com", Role: "USER"}}
	server, token := businessServerWithToken(t, backend, "")
	unauthenticated := httptest.NewRecorder()
	server.Handler().ServeHTTP(unauthenticated,
		httptest.NewRequest(http.MethodGet, "/api/business/me", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated business access returned %d", unauthenticated.Code)
	}

	response := businessRequest(server, token, http.MethodGet, "/api/business/sandbox-keys", "")
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "secretKey") {
		t.Fatalf("missing encryption key was not handled safely: %d %s", response.Code, response.Body)
	}
}
