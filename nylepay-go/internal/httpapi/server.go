package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nyle/nylepay/internal/auth"
	"github.com/nyle/nylepay/internal/card"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/dto"
	"github.com/nyle/nylepay/internal/identity"
	"github.com/nyle/nylepay/internal/models"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/store"
	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
)

type Backend interface {
	CreateUser(context.Context, store.Registration) (models.User, error)
	UserByEmail(context.Context, string) (models.User, error)
	UserByID(context.Context, int64) (models.User, error)
	UpdateMpesaNumber(context.Context, int64, string) (models.User, error)
	UpdateBankAccount(context.Context, int64, string, string) (models.User, error)
	UpdateProfileName(context.Context, int64, *string) (models.User, error)
	SearchUsers(context.Context, string, string) ([]models.User, error)
	SetAppPIN(context.Context, int64, string) error
	AppPINHash(context.Context, int64) (string, error)
	RecordAppPINUnlock(context.Context, int64) error
	AppPINLockoutUntil(context.Context, int64) (time.Time, error)
	RecordAppPINFailure(context.Context, int64, time.Time) (time.Time, error)
	ResetAppPINFailures(context.Context, int64) error
	CreateAuthSession(context.Context, string, int64, string, time.Time) error
	AuthSessionActive(context.Context, string, int64, time.Time) (bool, error)
	RotateAuthSession(context.Context, string, string, time.Time, time.Time) (models.User, string, error)
	RevokeAuthSessionByRefreshHash(context.Context, string, time.Time) error
	RevokeAuthSession(context.Context, string, time.Time) error
	RecordLoginFailure(context.Context, int64) error
	ResetLoginFailures(context.Context, int64) error
	Balances(context.Context, int64) (map[string]decimal.Decimal, error)
	Transfer(context.Context, int64, int64, string, decimal.Decimal) (decimal.Decimal, decimal.Decimal, error)
	Convert(context.Context, int64, string, string, decimal.Decimal, decimal.Decimal) (decimal.Decimal, decimal.Decimal, error)
	TransactionByID(context.Context, int64) (models.Transaction, error)
	UserTransactions(context.Context, int64, int, int) ([]models.Transaction, store.TransactionStats, error)
}

type Server struct {
	backend         Backend
	jwtSecret       []byte
	tokenLifetime   time.Duration
	refreshLifetime time.Duration
	mpesa           MpesaProvider
	email           interface {
		SendWelcome(context.Context, string, string) error
	}
	securityEmail accountSecurityEmailSender
	sms           interface {
		Send(context.Context, string, string) error
	}
	businessWebURL      string
	checkoutDomain      string
	paystackPublicKey   string
	bankCollection      config.BankCollectionConfig
	identityProvider    identity.SmileSubmitter
	encryptionSecretKey string
	mpesaWebhookSecret  string
	bankWebhookSecret   string
	bankProvider        bankRailProvider
	cexService          cexAccountService
	cryptoConfig        config.CryptoConfig
	cryptoCEXConfig     config.CEXConfig
	cryptoTrading       cryptoTradingOperations
	bankCallbackURL     string
	paystackCard        *card.PaystackClient
	stripeCard          *card.StripeClient
	routingHomeCountry  string
	routingSandbox      bool
	routingAppName      string
	routingExciseRate   string
	routingVATRate      string
	routeRateMu         sync.RWMutex
	routeRateCache      map[string]cachedRouteRate
	routeMarketRates    routeMarketRateProvider
}

type UserIdentityOptions struct {
	SmileIdentity       identity.SmileSubmitter
	EncryptionSecretKey string
	CheckoutDomain      string
	PaystackPublicKey   string
}

type accountSecurityEmailSender interface {
	Send(context.Context, string, string, string) error
	SendBusinessAccessVerification(context.Context, string, string, string) error
	SendPasswordReset(context.Context, string, string, string) error
	SendSecurityCode(context.Context, string, string, string, string) error
}

type MpesaProvider interface {
	InitiateSTKPush(context.Context, string, decimal.Decimal, string) (map[string]any, error)
	CheckSTKStatus(context.Context, string) (map[string]any, error)
}

type mpesaStore interface {
	CreatePendingMpesaDeposit(context.Context, int64, decimal.Decimal, string) (models.Transaction, error)
	TransactionByExternalID(context.Context, string) (models.Transaction, error)
	SettleMpesaCallback(context.Context, string, string, string, string, *decimal.Decimal, map[string]any) (bool, error)
}

type bankDepositStore interface {
	CreatePendingBankDeposit(context.Context, store.BankDepositIntent) (models.Transaction, error)
}

type cryptoWalletBackend interface {
	CreateCryptoWallet(context.Context, int64, string, string) (store.CryptoWalletResult, error)
}

type cryptoOperationsBackend interface {
	cryptoWalletBackend
	CryptoWalletByUserChain(context.Context, int64, string) (store.CryptoWalletRecord, error)
	ProcessOnChainDeposit(context.Context, store.OnChainDepositInput) (models.Transaction, bool, error)
	CryptoDepositByHash(context.Context, int64, string) (models.Transaction, error)
	ConfirmOnChainDeposit(context.Context, int64, string, int, int) (models.Transaction, error)
	InitiateOnChainWithdrawal(context.Context, store.OnChainWithdrawalInput) (models.Transaction, error)
	OnChainWithdrawalByID(context.Context, int64, int64) (models.Transaction, error)
	ClaimOnChainWithdrawal(context.Context, int64, int64) (models.Transaction, error)
	UpdateOnChainWithdrawal(context.Context, int64, int64, string, string, string) (models.Transaction, error)
	ReserveCryptoSwap(context.Context, store.CryptoSwapReservation) (models.Transaction, error)
	MarkCryptoSwapProcessing(context.Context, int64, string) error
	CompleteCryptoSwap(context.Context, int64, string, string, decimal.Decimal, decimal.Decimal) (models.Transaction, decimal.Decimal, error)
	FailCryptoSwap(context.Context, int64, string, string) error
	ReserveCryptoWithdrawal(context.Context, int64, string, decimal.Decimal, string) (models.Transaction, error)
	UpdateCryptoWithdrawal(context.Context, int64, int64, string, string, string) (models.Transaction, error)
}

type cryptoTradingOperations interface {
	ExchangeRate(context.Context, string, string) (decimal.Decimal, error)
	PlaceMarketOrder(context.Context, string, string, string, string) (map[string]any, error)
	Withdraw(context.Context, string, decimal.Decimal, string, string) (map[string]any, error)
}

type identitySubmissionBackend interface {
	SaveKYCSubmission(context.Context, int64, string, string) error
}

type kycWebhookBackend interface {
	ProcessKYCResult(context.Context, string, bool) error
}

type businessAccessBackend interface {
	GetOrCreateSandboxWorkspace(context.Context, int64, string, string, string, string) (models.Merchant, error)
	RegisterBusiness(context.Context, int64, store.BusinessRegistrationInput) (models.Merchant, bool, error)
}

type mpesaWithdrawalStore interface {
	ReserveMpesaWithdrawal(context.Context, int64, decimal.Decimal, string) (store.MpesaWithdrawalReservation, error)
	UpdateMpesaWithdrawalProviderResponse(context.Context, int64, map[string]any) (models.Transaction, error)
	FailMpesaWithdrawalInitiation(context.Context, int64, map[string]any) error
	ProcessMpesaWithdrawalCallback(context.Context, string, bool, string, map[string]any) (bool, error)
}

type mpesaB2CProvider interface {
	InitiateB2C(context.Context, string, decimal.Decimal, string) (map[string]any, error)
}

type localMpesaB2BProvider interface {
	InitiateB2B(context.Context, string, string, string, decimal.Decimal, string) (map[string]any, error)
}

type mpesaB2CCallbackTokenVerifier interface {
	VerifyB2CCallbackToken(string) bool
}

func New(backend Backend, jwtSecret string, tokenLifetime time.Duration) *Server {
	return NewWithMpesa(backend, jwtSecret, tokenLifetime, nil)
}

func NewWithMpesa(backend Backend, jwtSecret string, tokenLifetime time.Duration, provider MpesaProvider) *Server {
	return NewWithPaymentConfig(backend, jwtSecret, tokenLifetime, provider, defaultBankCollectionConfig())
}

func NewWithPaymentConfig(
	backend Backend,
	jwtSecret string,
	tokenLifetime time.Duration,
	provider MpesaProvider,
	bankCollection config.BankCollectionConfig,
) *Server {
	if tokenLifetime <= 0 {
		tokenLifetime = 15 * time.Minute
	}
	return &Server{
		backend:            backend,
		jwtSecret:          []byte(jwtSecret),
		tokenLifetime:      tokenLifetime,
		refreshLifetime:    7 * 24 * time.Hour,
		mpesa:              provider,
		bankCollection:     bankCollection,
		routingHomeCountry: "KE",
		routingAppName:     "nylepay",
		routingExciseRate:  "15",
		routingVATRate:     "0",
	}
}

func (s *Server) SetRefreshLifetime(lifetime time.Duration) {
	if lifetime > 0 {
		s.refreshLifetime = lifetime
	}
}

func NewWithEmailProvider(
	backend Backend,
	jwtSecret string,
	tokenLifetime time.Duration,
	provider MpesaProvider,
	bankCollection config.BankCollectionConfig,
	emailSender interface {
		SendWelcome(context.Context, string, string) error
	},
) *Server {
	server := NewWithPaymentConfig(backend, jwtSecret, tokenLifetime, provider, bankCollection)
	server.email = emailSender
	if securityEmail, ok := emailSender.(accountSecurityEmailSender); ok {
		server.securityEmail = securityEmail
	}
	return server
}

func NewWithUserIdentityProviders(
	backend Backend,
	jwtSecret string,
	tokenLifetime time.Duration,
	provider MpesaProvider,
	bankCollection config.BankCollectionConfig,
	emailSender interface {
		SendWelcome(context.Context, string, string) error
		Send(context.Context, string, string, string) error
		SendBusinessAccessVerification(context.Context, string, string, string) error
		SendPasswordReset(context.Context, string, string, string) error
		SendSecurityCode(context.Context, string, string, string, string) error
	},
	smsSender interface {
		Send(context.Context, string, string) error
	},
	businessWebURL string,
	userIdentity UserIdentityOptions,
) *Server {
	server := NewWithAccountSecurityProviders(
		backend, jwtSecret, tokenLifetime, provider, bankCollection,
		emailSender, smsSender, businessWebURL,
	)
	server.identityProvider = userIdentity.SmileIdentity
	server.encryptionSecretKey = userIdentity.EncryptionSecretKey
	server.checkoutDomain = strings.TrimRight(strings.TrimSpace(userIdentity.CheckoutDomain), "/")
	if server.checkoutDomain == "" {
		server.checkoutDomain = "https://nyle-pay.onrender.com"
	}
	server.paystackPublicKey = userIdentity.PaystackPublicKey
	return server
}

func NewWithAccountSecurityProviders(
	backend Backend,
	jwtSecret string,
	tokenLifetime time.Duration,
	provider MpesaProvider,
	bankCollection config.BankCollectionConfig,
	emailSender interface {
		SendWelcome(context.Context, string, string) error
		Send(context.Context, string, string, string) error
		SendBusinessAccessVerification(context.Context, string, string, string) error
		SendPasswordReset(context.Context, string, string, string) error
		SendSecurityCode(context.Context, string, string, string, string) error
	},
	smsSender interface {
		Send(context.Context, string, string) error
	},
	businessWebURL string,
) *Server {
	server := NewWithEmailProvider(backend, jwtSecret, tokenLifetime, provider, bankCollection, emailSender)
	server.sms = smsSender
	server.businessWebURL = strings.TrimRight(businessWebURL, "/")
	if server.businessWebURL == "" {
		server.businessWebURL = "https://nyle-pay.vercel.app"
	}
	return server
}

func defaultBankCollectionConfig() config.BankCollectionConfig {
	return config.BankCollectionConfig{
		BankName:      "NylePay Settlement Bank",
		BankCode:      "NYP001",
		AccountName:   "NylePay Limited",
		AccountNumber: "1234567890",
		SwiftCode:     "NYPWKENA",
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/refresh-token", s.refreshToken)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("POST /api/auth/business-access/request", s.requestBusinessAccess)
	mux.HandleFunc("POST /api/auth/business-access/confirm", s.confirmBusinessAccess)
	mux.HandleFunc("POST /api/auth/verify-mpesa", s.verifyMpesa)
	mux.HandleFunc("PUT /api/users/{id}/next-of-kin", s.setNextOfKin)
	mux.HandleFunc("GET /api/users/{id}/next-of-kin", s.getNextOfKin)
	mux.HandleFunc("POST /api/succession/claims", s.createSuccessionClaim)
	mux.HandleFunc("GET /api/succession/claims/mine", s.mySuccessionClaims)
	mux.HandleFunc("POST /api/auth/forgot-password", s.forgotPassword)
	mux.HandleFunc("POST /api/auth/reset-password", s.resetPassword)
	mux.HandleFunc("POST /api/auth/otp/request", s.requestOTP)
	mux.HandleFunc("POST /api/auth/otp/verify", s.verifyOTP)
	mux.HandleFunc("POST /api/auth/otp/enable", s.enableOTP)
	mux.HandleFunc("POST /api/auth/otp/disable", s.disableOTP)
	mux.HandleFunc("GET /api/business/me", s.businessMe)
	mux.HandleFunc("GET /api/business/sandbox-keys", s.sandboxKeys)
	mux.HandleFunc("POST /api/business/register", s.registerBusiness)
	mux.HandleFunc("POST /api/app-pin/setup", s.setupAppPIN)
	mux.HandleFunc("POST /api/app-pin/verify", s.verifyAppPIN)
	mux.HandleFunc("GET /api/users/search", s.searchUsers)
	mux.HandleFunc("GET /api/users/{id}", s.profile)
	mux.HandleFunc("PUT /api/users/{id}/mpesa", s.updateMpesa)
	mux.HandleFunc("PUT /api/users/{id}/bank", s.updateBank)
	mux.HandleFunc("PUT /api/users/{id}/profile", s.updateProfile)
	mux.HandleFunc("POST /api/users/{id}/crypto-wallet", s.createCryptoWallet)
	mux.HandleFunc("POST /api/users/{id}/verify-identity", s.verifyIdentity)
	mux.HandleFunc("GET /api/kyc/status", s.kycStatus)
	mux.HandleFunc("POST /api/kyc/submit", s.submitKYC)
	mux.HandleFunc("POST /api/kyc/webhook", s.kycWebhook)
	mux.HandleFunc("GET /api/users/{id}/balance", s.balances)
	mux.HandleFunc("GET /api/users/{id}/balance/{currency}", s.balance)
	mux.HandleFunc("POST /api/users/{id}/transfer", s.transfer)
	mux.HandleFunc("POST /api/users/{id}/convert", s.convert)
	mux.HandleFunc("GET /api/wallet/balances/{id}", s.balances)
	mux.HandleFunc("POST /api/wallet/create-crypto/{id}", s.createCryptoWallet)
	mux.HandleFunc("GET /api/payments/transaction/{id}", s.transactionByID)
	mux.HandleFunc("GET /api/payments/user/{id}/transactions", s.userTransactions)
	mux.HandleFunc("POST /api/payments/deposit/mpesa", s.mpesaDeposit)
	mux.HandleFunc("POST /api/payments/deposit/bank", s.bankDeposit)
	mux.HandleFunc("POST /api/payments/withdraw", s.mpesaWithdraw)
	mux.HandleFunc("POST /api/payments/local/till", s.localMpesaTill)
	mux.HandleFunc("POST /api/payments/local/paybill", s.localMpesaPaybill)
	mux.HandleFunc("POST /api/payments/local/pochi", s.localMpesaPochi)
	mux.HandleFunc("POST /api/payments/local/send", s.localMpesaSend)
	mux.HandleFunc("POST /api/payments/webhook/mpesa", s.mpesaWebhook)
	mux.HandleFunc("POST /api/payments/webhook/mpesa/result", s.mpesaResultWebhook)
	mux.HandleFunc("POST /api/payments/webhook/mpesa/timeout", s.mpesaTimeoutWebhook)
	mux.HandleFunc("POST /api/payments/bank/link", s.linkBank)
	mux.HandleFunc("POST /api/payments/bank/route-to-mpesa", s.routeBankToMpesa)
	mux.HandleFunc("POST /api/payments/visa/send", s.visaSend)
	mux.HandleFunc("POST /api/payments/transfer", s.paymentTransfer)
	mux.HandleFunc("POST /api/payments/transactions/{id}/reversal-requests", s.requestPaymentReversal)
	mux.HandleFunc("POST /api/payments/convert", s.paymentConvert)
	mux.HandleFunc("POST /api/payments/webhook/mpesa/b2b", s.mpesaB2BWebhook)
	mux.HandleFunc("POST /api/payments/webhook/bank", s.bankWebhook)
	mux.HandleFunc("POST /api/payments/cex/connect", s.connectCEX)
	mux.HandleFunc("GET /api/payments/cex/{userId}/balances", s.cexBalances)
	mux.HandleFunc("POST /api/payments/cex/withdraw", s.cexWithdraw)
	mux.HandleFunc("POST /api/cex/link", s.linkCEX)
	mux.HandleFunc("GET /api/cex/balances", s.cexBalancesByQuery)
	mux.HandleFunc("POST /api/cex/withdraw", s.cexWithdrawByQuery)
	mux.HandleFunc("POST /api/card/paystack/initiate", s.initiatePaystackCard)
	mux.HandleFunc("POST /api/card/stripe/initiate", s.initiateStripeCard)
	mux.HandleFunc("POST /api/card/webhook/paystack", s.paystackCardWebhook)
	mux.HandleFunc("POST /api/card/webhook/stripe", s.stripeCardWebhook)
	mux.HandleFunc("GET /api/card/paystack/verify/{reference}", s.verifyPaystackCard)
	mux.HandleFunc("GET /api/crypto/deposit-address", s.cryptoDepositAddress)
	mux.HandleFunc("POST /api/crypto/swap", s.cryptoSwap)
	mux.HandleFunc("POST /api/crypto/withdraw-to-cex", s.cryptoWithdrawToCEX)
	mux.HandleFunc("POST /api/crypto/webhook/deposit", s.cryptoDepositWebhook)
	mux.HandleFunc("POST /api/crypto/deposit/{txHash}/confirm", s.confirmCryptoDeposit)
	mux.HandleFunc("POST /api/crypto/withdraw/initiate", s.initiateOnChainWithdrawal)
	mux.HandleFunc("POST /api/crypto/withdraw/{transactionId}/confirm", s.confirmOnChainWithdrawal)
	mux.HandleFunc("GET /api/crypto/withdraw/{transactionId}/status", s.onChainWithdrawalStatus)
	mux.HandleFunc("GET /api/exchange/rate", s.exchangeRate)
	mux.HandleFunc("POST /api/exchange/swap", s.exchangeSwap)
	mux.HandleFunc("POST /api/routes/quote", s.routeQuote)
	mux.HandleFunc("POST /api/routes/execute", s.routeExecute)
	mux.HandleFunc("GET /api/routes/capabilities", s.routeCapabilities)
	mux.HandleFunc("GET /api/routes/{routeId}", s.routeStatus)
	mux.HandleFunc("GET /api/sandbox/health", s.sandboxHealth)
	mux.HandleFunc("GET /api/admin/metrics", s.adminOnly(s.adminMetrics))
	mux.HandleFunc("GET /api/admin/transactions", s.adminOnly(s.adminTransactions))
	mux.HandleFunc("PUT /api/admin/transactions/{id}/status", s.adminOnly(s.adminUpdateTransactionStatus))
	mux.HandleFunc("POST /api/admin/transactions/{id}/reversal/resolve", s.adminOnly(s.adminResolveReversal))
	mux.HandleFunc("GET /api/admin/users", s.adminOnly(s.adminUsers))
	mux.HandleFunc("GET /api/admin/users/{userId}", s.adminOnly(s.adminUserDetail))
	mux.HandleFunc("GET /api/admin/users/search", s.adminOnly(s.adminSearchUser))
	mux.HandleFunc("POST /api/admin/users/gdpr-erasure", s.adminOnly(s.adminGDPRerasure))
	mux.HandleFunc("GET /api/admin/transaction-record", s.adminOnly(s.adminTransactionRecord))
	mux.HandleFunc("GET /api/admin/merchants/metrics", s.adminOnly(s.adminMerchantMetrics))
	mux.HandleFunc("GET /api/admin/merchants", s.adminOnly(s.adminMerchants))
	mux.HandleFunc("GET /api/admin/merchants/{merchantId}", s.adminOnly(s.adminMerchantDetail))
	mux.HandleFunc("POST /api/admin/merchants/{merchantId}/approval", s.adminOnly(s.adminMerchantApproval))
	mux.HandleFunc("POST /api/admin/users/{userId}/legal-hold", s.adminOnly(s.adminLegalHold))
	mux.HandleFunc("GET /api/admin/webhooks/failed", s.adminOnly(s.adminFailedWebhooks))
	mux.HandleFunc("POST /api/admin/webhooks/{id}/retry", s.adminOnly(s.adminRetryWebhook))
	mux.HandleFunc("GET /api/compliance/succession/claims", s.complianceOnly(s.complianceSuccessionClaims))
	mux.HandleFunc("POST /api/compliance/succession/claims/{claimId}/review", s.complianceOnly(s.reviewSuccessionClaim))
	mux.HandleFunc("POST /api/compliance/succession/claims/{claimId}/settle", s.complianceOnly(s.settleSuccessionClaim))
	mux.HandleFunc("POST /api/merchant/register", s.registerMerchant)
	mux.HandleFunc("GET /api/merchant/profile", s.merchantProfile)
	mux.HandleFunc("POST /api/merchant/payment-link", s.createMerchantPaymentLink)
	mux.HandleFunc("GET /api/merchant/payments", s.merchantPayments)
	mux.HandleFunc("POST /api/merchant/refund", s.refundMerchantPayment)
	mux.HandleFunc("POST /api/merchant/settlement-account", s.updateMerchantSettlementAccount)
	mux.HandleFunc("POST /api/merchant/activate/{merchantId}", s.adminOnly(s.activateMerchant))
	mux.HandleFunc("GET /api/merchant/pay/{reference}", s.getCheckoutSession)
	mux.HandleFunc("POST /api/merchant/pay/{reference}/initiate", s.initiateCheckoutPayment)
	mux.HandleFunc("GET /api/merchant/pay/{reference}/status", s.getCheckoutStatus)
	mux.HandleFunc("GET /checkout/{reference}", s.checkoutPage)
	mux.HandleFunc("GET /checkout/index.html", s.checkoutIndex)
	mux.HandleFunc("GET /checkout/checkout.js", s.checkoutAsset)
	mux.HandleFunc("GET /checkout/checkout.css", s.checkoutAsset)
	mux.Handle("GET /api/v1/merchant/balance", s.merchantAPIOnly(s.versionedMerchantBalance))
	mux.Handle("POST /api/v1/merchant/charges", s.merchantAPIOnly(s.versionedMerchantCharge))
	mux.Handle("POST /api/v1/merchant/transfers", s.merchantAPIOnly(s.versionedMerchantTransfer))
	return s.cors(s.authenticate(mux))
}

type contextKey int

const claimsKey contextKey = iota

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/api/auth/register" ||
			r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/refresh-token" ||
			r.URL.Path == "/api/auth/logout" ||
			r.URL.Path == "/api/auth/business-access/request" ||
			r.URL.Path == "/api/auth/business-access/confirm" ||
			r.URL.Path == "/api/auth/forgot-password" ||
			r.URL.Path == "/api/auth/reset-password" ||
			r.URL.Path == "/api/kyc/webhook" ||
			(r.URL.Path == "/api/auth/otp/verify" && strings.EqualFold(r.URL.Query().Get("purpose"), "LOGIN")) ||
			r.URL.Path == "/api/payments/webhook/mpesa" ||
			r.URL.Path == "/api/payments/webhook/mpesa/result" ||
			r.URL.Path == "/api/payments/webhook/mpesa/timeout" ||
			r.URL.Path == "/api/payments/webhook/mpesa/b2b" ||
			r.URL.Path == "/api/payments/webhook/bank" ||
			r.URL.Path == "/api/card/webhook/paystack" ||
			r.URL.Path == "/api/card/webhook/stripe" ||
			r.URL.Path == "/api/crypto/webhook/deposit" ||
			r.URL.Path == "/api/exchange/rate" ||
			r.URL.Path == "/api/routes/quote" ||
			r.URL.Path == "/api/routes/capabilities" ||
			r.URL.Path == "/api/sandbox/health" ||
			strings.HasPrefix(r.URL.Path, "/api/v1/merchant/") ||
			strings.HasPrefix(r.URL.Path, "/api/merchant/pay/") ||
			strings.HasPrefix(r.URL.Path, "/checkout/") {
			next.ServeHTTP(w, r)
			return
		}
		header := strings.Fields(r.Header.Get("Authorization"))
		if len(header) != 2 || !strings.EqualFold(header[0], "Bearer") {
			writeError(w, http.StatusUnauthorized, "Authentication required.")
			return
		}
		claims, err := auth.Parse(s.jwtSecret, header[1])
		if err != nil {
			writeError(w, http.StatusUnauthorized, "Authentication required.")
			return
		}
		user, err := s.backend.UserByEmail(r.Context(), claims.Subject)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "Authentication required.")
			return
		}
		if err != nil {
			log.Printf("load authenticated user: %v", err)
			writeError(w, http.StatusServiceUnavailable, "Unable to verify account status.")
			return
		}
		if user.AccountStatus != "" && !strings.EqualFold(user.AccountStatus, "ACTIVE") {
			writeError(w, http.StatusLocked, "Account is "+user.AccountStatus+". Please contact NylePay support.")
			return
		}
		active, err := s.backend.AuthSessionActive(r.Context(), claims.Session, user.ID, time.Now().UTC())
		if err != nil {
			log.Printf("verify authentication session for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to verify authentication session.")
			return
		}
		if !active {
			writeError(w, http.StatusUnauthorized, "Authentication session expired. Please sign in again.")
			return
		}
		if err := s.touchUserActivity(r.Context(), user.ID); err != nil {
			log.Printf("record account activity for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to verify account status.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsKey, claims)))
	})
}

func (s *Server) touchUserActivity(ctx context.Context, userID int64) error {
	tracker, ok := s.backend.(interface {
		TouchUserActivity(context.Context, int64) error
	})
	if !ok {
		return nil
	}
	return tracker.TouchUserActivity(ctx, userID)
}

func (s *Server) cors(next http.Handler) http.Handler {
	allowed := map[string]struct{}{
		"https://nyle-pay.vercel.app":   {},
		"https://nyle-pay.onrender.com": {},
		"https://nylepay.com":           {},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		_, originAllowed := allowed[origin]
		if isDevelopmentOrigin(origin) {
			originAllowed = true
		}
		if originAllowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Expose-Headers", "Authorization")
			w.Header().Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			if originAllowed {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				if requested := r.Header.Get("Access-Control-Request-Headers"); requested != "" {
					w.Header().Set("Access-Control-Allow-Headers", requested)
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isDevelopmentOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "localhost" && host != "127.0.0.1" {
		return false
	}
	port, err := strconv.Atoi(parsed.Port())
	return err == nil && port > 0 && port <= 65535
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, dto.Ok[any]("nylepay go service is up", nil))
}

func (s *Server) mpesaDeposit(w http.ResponseWriter, r *http.Request) {
	if s.mpesa == nil {
		writeError(w, http.StatusServiceUnavailable, "M-Pesa deposits are not configured")
		return
	}
	backend, ok := s.backend.(mpesaStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "M-Pesa deposits are not available")
		return
	}
	var request dto.DepositRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if !strings.EqualFold(request.Method, "MPESA") {
		writeError(w, http.StatusBadRequest, "Deposit method must be MPESA")
		return
	}
	if request.Amount.LessThan(decimal.NewFromInt(10)) {
		writeError(w, http.StatusBadRequest, "Minimum deposit is 10")
		return
	}
	if request.Amount.Sign() <= 0 {
		writeError(w, http.StatusBadRequest, "Amount must be greater than zero")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(request.Currency))
	if currency != "KSH" && currency != "KES" {
		writeError(w, http.StatusBadRequest, "MPesa deposits are only supported in KSH/KES")
		return
	}
	phone, err := mpesa.NormalizePhoneNumber(request.MpesaNumber)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid MPesa number format")
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if request.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "User ID is required")
		return
	}
	if request.UserID != user.ID && !strings.EqualFold(user.Role, "ADMIN") {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	reference := "DEPOSIT_" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	providerResponse, err := s.mpesa.InitiateSTKPush(r.Context(), phone, request.Amount, reference)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to initiate deposit. Please verify your details and try again.")
		return
	}
	checkoutID := mpesaString(providerResponse["CheckoutRequestID"])
	if checkoutID == "" || (providerResponse["ResponseCode"] != nil && mpesaString(providerResponse["ResponseCode"]) != "0") {
		writeError(w, http.StatusBadGateway, "M-Pesa did not accept the deposit request")
		return
	}
	transaction, err := backend.CreatePendingMpesaDeposit(r.Context(), request.UserID, request.Amount, checkoutID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to save pending deposit")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Deposit initiated successfully", map[string]any{
		"transactionId":   transaction.ID,
		"transactionCode": transaction.TransactionCode,
		"mpesaResponse":   providerResponse,
		"message":         "MPesa payment initiated. Please check your phone to complete payment. Transaction Code: " + transaction.TransactionCode,
	}))
}

func (s *Server) bankDeposit(w http.ResponseWriter, r *http.Request) {
	backend, ok := s.backend.(bankDepositStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Bank deposits are not available")
		return
	}
	var request dto.DepositRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if request.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "User ID is required")
		return
	}
	if request.Amount.LessThan(decimal.NewFromInt(10)) {
		writeError(w, http.StatusBadRequest, "Minimum deposit is 10")
		return
	}
	if strings.TrimSpace(request.Currency) == "" {
		writeError(w, http.StatusBadRequest, "Currency is required")
		return
	}
	if !strings.EqualFold(request.Method, "BANK") {
		writeError(w, http.StatusBadRequest, "Deposit method must be BANK")
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if request.UserID != user.ID && !strings.EqualFold(user.Role, "ADMIN") {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	bankCode := firstNonBlank(request.BankCode, request.BankName)
	if bankCode == "" {
		writeError(w, http.StatusBadRequest, "bankCode is required for bank deposits")
		return
	}
	if strings.TrimSpace(request.BankAccount) == "" {
		writeError(w, http.StatusBadRequest, "bankAccount is required for bank deposits")
		return
	}
	if strings.TrimSpace(s.bankCollection.AccountNumber) == "" ||
		strings.TrimSpace(s.bankCollection.AccountNumber) == "1234567890" {
		writeError(w, http.StatusServiceUnavailable, "Bank collection account is not configured")
		return
	}
	transaction, err := backend.CreatePendingBankDeposit(r.Context(), store.BankDepositIntent{
		UserID:             request.UserID,
		Amount:             request.Amount,
		Currency:           request.Currency,
		BankCode:           bankCode,
		BankName:           request.BankName,
		AccountNumber:      request.BankAccount,
		AccountName:        request.AccountName,
		Country:            request.Country,
		RequestedReference: request.BankReference,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to generate deposit instructions. Please try again later.")
		return
	}
	currency := normalizeBankCurrency(request.Currency)
	bankDetails := map[string]any{
		"bankName":      s.bankCollection.BankName,
		"bankCode":      s.bankCollection.BankCode,
		"accountNumber": s.bankCollection.AccountNumber,
		"accountName":   s.bankCollection.AccountName,
		"swiftCode":     s.bankCollection.SwiftCode,
		"reference":     transaction.ExternalID,
		"amount":        json.Number(request.Amount.String()),
		"currency":      currency,
	}
	writeJSON(w, http.StatusOK, dto.Ok("Bank deposit instructions generated", map[string]any{
		"transactionId":   transaction.ID,
		"transactionCode": transaction.TransactionCode,
		"reference":       transaction.ExternalID,
		"status":          transaction.Status,
		"bankDetails":     bankDetails,
		"instructions":    "Transfer the exact amount from your bank to the settlement account above and include the reference exactly as shown. Transaction Code: " + transaction.TransactionCode,
	}))
}

func (s *Server) mpesaWithdraw(w http.ResponseWriter, r *http.Request) {
	provider, providerOK := s.mpesa.(mpesaB2CProvider)
	backend, backendOK := s.backend.(mpesaWithdrawalStore)
	if !providerOK || !backendOK {
		writeError(w, http.StatusServiceUnavailable, "M-Pesa withdrawals are not configured")
		return
	}
	var request dto.WithdrawalRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if request.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "User ID is required")
		return
	}
	if request.Amount.LessThan(decimal.NewFromInt(100)) {
		writeError(w, http.StatusBadRequest, "Minimum withdrawal is 100")
		return
	}
	if strings.TrimSpace(request.Currency) == "" {
		writeError(w, http.StatusBadRequest, "Currency is required")
		return
	}
	if strings.TrimSpace(request.Method) == "" {
		writeError(w, http.StatusBadRequest, "Method is required")
		return
	}
	if !strings.EqualFold(request.Method, "MPESA") {
		writeError(w, http.StatusBadRequest, "Only MPESA withdrawals are currently supported")
		return
	}
	currency := normalizeMpesaCurrency(request.Currency)
	if currency == "" {
		writeError(w, http.StatusBadRequest, "MPesa withdrawals are only supported in KSH/KES")
		return
	}
	if !validMpesa(request.MpesaNumber) {
		writeError(w, http.StatusBadRequest, "Invalid MPesa number format")
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if request.UserID != user.ID && !strings.EqualFold(user.Role, "ADMIN") {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}

	reservation, err := backend.ReserveMpesaWithdrawal(r.Context(), request.UserID, request.Amount, request.MpesaNumber)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to process withdrawal. Please check your balance and try again.")
		return
	}
	transaction := reservation.Transaction
	providerResponse, err := provider.InitiateB2C(r.Context(), request.MpesaNumber, request.Amount, "NylePay Withdrawal")
	if err != nil {
		if !mpesa.IsDefinitiveB2CFailure(err) {
			s.writeMpesaWithdrawalResponse(w, http.StatusAccepted,
				"Withdrawal request is processing. Provider confirmation is pending.", request, currency, transaction)
			return
		}
		if failErr := backend.FailMpesaWithdrawalInitiation(r.Context(), transaction.ID, map[string]any{
			"reason": "M-Pesa rejected the withdrawal initiation",
		}); failErr != nil {
			s.writeMpesaWithdrawalResponse(w, http.StatusAccepted,
				"Withdrawal request is processing. Provider confirmation is pending.", request, currency, transaction)
			return
		}
		writeError(w, http.StatusBadRequest, "Unable to process withdrawal. Please check your balance and try again.")
		return
	}
	if responseCode := mpesaString(providerResponse["ResponseCode"]); responseCode != "" && responseCode != "0" {
		if failErr := backend.FailMpesaWithdrawalInitiation(r.Context(), transaction.ID, map[string]any{
			"reason":           "M-Pesa rejected the withdrawal initiation",
			"providerResponse": providerResponse,
		}); failErr != nil {
			s.writeMpesaWithdrawalResponse(w, http.StatusAccepted,
				"Withdrawal request is processing. Provider confirmation is pending.", request, currency, transaction)
			return
		}
		writeError(w, http.StatusBadRequest, "Unable to process withdrawal. Please check your balance and try again.")
		return
	}
	transaction, err = backend.UpdateMpesaWithdrawalProviderResponse(r.Context(), transaction.ID, providerResponse)
	if err != nil {
		s.writeMpesaWithdrawalResponse(w, http.StatusAccepted,
			"Withdrawal request is processing. Provider confirmation is pending.", request, currency, transaction)
		return
	}
	if mpesaString(providerResponse["ConversationID"]) == "" &&
		mpesaString(providerResponse["OriginatorConversationID"]) == "" {
		s.writeMpesaWithdrawalResponse(w, http.StatusAccepted,
			"Withdrawal request is processing. Provider confirmation is pending.", request, currency, transaction)
		return
	}
	s.writeMpesaWithdrawalResponse(w, http.StatusOK,
		"Withdrawal request submitted. Transaction Code: "+transaction.TransactionCode,
		request, currency, transaction)
}

func (s *Server) writeMpesaWithdrawalResponse(
	w http.ResponseWriter,
	status int,
	message string,
	request dto.WithdrawalRequest,
	currency string,
	transaction models.Transaction,
) {
	writeJSON(w, status, dto.Ok(message, map[string]any{
		"transactionId":       transaction.ID,
		"transactionCode":     transaction.TransactionCode,
		"amount":              json.Number(request.Amount.String()),
		"currency":            currency,
		"method":              request.Method,
		"status":              transaction.Status,
		"estimatedCompletion": "1-3 business days",
	}))
}

func (s *Server) mpesaWebhook(w http.ResponseWriter, r *http.Request) {
	provider, providerOK := s.mpesa.(interface {
		CheckSTKStatus(context.Context, string) (map[string]any, error)
	})
	backend, backendOK := s.backend.(mpesaStore)
	if !providerOK || !backendOK {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	var payload map[string]any
	if !decodeCallbackBody(w, r, &payload) {
		return
	}
	details := mpesaCallbackDetails(payload)
	checkoutID := mpesaString(details["CheckoutRequestID"])
	if checkoutID == "" {
		writeText(w, http.StatusOK, "Callback processed successfully")
		return
	}
	transaction, err := backend.TransactionByExternalID(r.Context(), checkoutID)
	if errors.Is(err, store.ErrNotFound) {
		checkoutBackend, ok := s.backend.(interface {
			CheckoutSessionByProviderIntentID(context.Context, string) (models.CheckoutSession, error)
		})
		if !ok {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		session, sessionErr := checkoutBackend.CheckoutSessionByProviderIntentID(r.Context(), checkoutID)
		if errors.Is(sessionErr, store.ErrNotFound) {
			writeText(w, http.StatusOK, "Callback processed successfully")
			return
		}
		if sessionErr != nil {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		if strings.EqualFold(session.Status, "COMPLETED") || strings.EqualFold(session.Status, "FAILED") {
			writeText(w, http.StatusOK, "Callback processed successfully")
			return
		}
		resultCode := mpesaString(details["ResultCode"])
		if resultCode == "" {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		statusResponse, statusErr := provider.CheckSTKStatus(r.Context(), checkoutID)
		if statusErr != nil || mpesaString(statusResponse["CheckoutRequestID"]) != checkoutID ||
			mpesaString(statusResponse["ResultCode"]) != resultCode {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		callbackAmount := mpesaDecimal(details["Amount"])
		if resultCode == "0" &&
			(callbackAmount == nil || !callbackAmount.Equal(session.Amount.Ceil())) {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		if _, err := backend.SettleMpesaCallback(
			r.Context(), checkoutID, resultCode, mpesaString(details["MpesaReceiptNumber"]),
			mpesaString(details["PhoneNumber"]), callbackAmount, details,
		); err != nil {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
		writeText(w, http.StatusOK, "Callback processed successfully")
		return
	}
	if err != nil {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	if !strings.EqualFold(transaction.Type, "DEPOSIT") || !strings.EqualFold(transaction.Provider, "MPESA") {
		writeText(w, http.StatusOK, "Callback processed successfully")
		return
	}
	if strings.EqualFold(transaction.Status, "COMPLETED") || strings.EqualFold(transaction.Status, "FAILED") {
		writeText(w, http.StatusOK, "Callback processed successfully")
		return
	}

	resultCode := mpesaString(details["ResultCode"])
	if resultCode == "" {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	statusResponse, err := provider.CheckSTKStatus(r.Context(), checkoutID)
	if err != nil || mpesaString(statusResponse["CheckoutRequestID"]) != checkoutID ||
		mpesaString(statusResponse["ResultCode"]) != resultCode {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	callbackAmount := mpesaDecimal(details["Amount"])
	if resultCode == "0" {
		expectedAmount := decimal.NewFromInt(int64(int32(transaction.Amount.IntPart())))
		if callbackAmount == nil || !callbackAmount.Equal(expectedAmount) {
			writeText(w, http.StatusServiceUnavailable, "Error processing callback")
			return
		}
	}
	_, err = backend.SettleMpesaCallback(
		r.Context(),
		checkoutID,
		resultCode,
		mpesaString(details["MpesaReceiptNumber"]),
		mpesaString(details["PhoneNumber"]),
		callbackAmount,
		details,
	)
	if err != nil {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	writeText(w, http.StatusOK, "Callback processed successfully")
}

func (s *Server) mpesaResultWebhook(w http.ResponseWriter, r *http.Request) {
	s.mpesaDisbursementWebhook(w, r, false)
}

func (s *Server) mpesaTimeoutWebhook(w http.ResponseWriter, r *http.Request) {
	s.mpesaDisbursementWebhook(w, r, true)
}

func (s *Server) mpesaDisbursementWebhook(w http.ResponseWriter, r *http.Request, timeout bool) {
	verifier, verifierOK := s.mpesa.(mpesaB2CCallbackTokenVerifier)
	if !verifierOK || !verifier.VerifyB2CCallbackToken(r.URL.Query().Get("token")) {
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	backend, ok := s.backend.(mpesaWithdrawalStore)
	if !ok {
		writeText(w, http.StatusServiceUnavailable, "Error processing callback")
		return
	}
	var payload map[string]any
	if !decodeCallbackBody(w, r, &payload) {
		return
	}
	details := mpesaDisbursementDetails(payload)
	reference := firstNonBlank(mpesaString(details["ConversationID"]), mpesaString(details["OriginatorConversationID"]))
	if reference == "" {
		if timeout {
			writeText(w, http.StatusOK, "Timeout processed successfully")
		} else {
			writeText(w, http.StatusOK, "Result processed successfully")
		}
		return
	}
	if localBackend, ok := s.backend.(localMpesaCallbackStore); ok {
		_, localErr := localBackend.ProcessLocalMpesaPaymentCallback(
			r.Context(),
			[]string{
				mpesaString(details["ConversationID"]),
				mpesaString(details["OriginatorConversationID"]),
				mpesaString(details["TransactionID"]),
			},
			timeout,
			mpesaString(details["ResultCode"]),
			details,
		)
		if localErr == nil {
			if timeout {
				writeText(w, http.StatusOK, "Timeout processed successfully")
			} else {
				writeText(w, http.StatusOK, "Result processed successfully")
			}
			return
		}
		if !errors.Is(localErr, store.ErrNotFound) {
			if timeout {
				writeText(w, http.StatusServiceUnavailable, "Error processing timeout callback")
			} else {
				writeText(w, http.StatusServiceUnavailable, "Error processing result callback")
			}
			return
		}
	}
	_, err := backend.ProcessMpesaWithdrawalCallback(
		r.Context(),
		reference,
		timeout,
		mpesaString(details["ResultCode"]),
		details,
	)
	if errors.Is(err, store.ErrNotFound) {
		if timeout {
			writeText(w, http.StatusBadRequest, "Error processing timeout callback")
		} else {
			writeText(w, http.StatusBadRequest, "Error processing result callback")
		}
		return
	}
	if err != nil {
		if timeout {
			writeText(w, http.StatusServiceUnavailable, "Error processing timeout callback")
		} else {
			writeText(w, http.StatusServiceUnavailable, "Error processing result callback")
		}
		return
	}
	if timeout {
		writeText(w, http.StatusOK, "Timeout processed successfully")
	} else {
		writeText(w, http.StatusOK, "Result processed successfully")
	}
}

func mpesaDisbursementDetails(payload map[string]any) map[string]any {
	result := mpesaMap(payload["Result"])
	if len(result) == 0 {
		result = payload
	}
	details := make(map[string]any)
	for _, key := range []string{
		"ResultType", "ResultCode", "ResultDesc", "OriginatorConversationID",
		"ConversationID", "TransactionID",
	} {
		if value, ok := result[key]; ok {
			details[key] = value
		}
	}
	parameters := mpesaMap(result["ResultParameters"])
	items, _ := parameters["ResultParameter"].([]any)
	if singleItem, ok := parameters["ResultParameter"].(map[string]any); ok {
		items = []any{singleItem}
	}
	for _, rawItem := range items {
		item := mpesaMap(rawItem)
		key := firstNonBlank(mpesaString(item["Key"]), mpesaString(item["Name"]))
		if value := item["Value"]; key != "" && value != nil {
			details[key] = value
		}
	}
	return details
}

func decodeCallbackBody(w http.ResponseWriter, r *http.Request, destination *map[string]any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		writeText(w, http.StatusBadRequest, "Invalid callback")
		return false
	}
	var extra any
	if !errors.Is(decoder.Decode(&extra), io.EOF) {
		writeText(w, http.StatusBadRequest, "Invalid callback")
		return false
	}
	return true
}

func mpesaCallbackDetails(payload map[string]any) map[string]any {
	body := mpesaMap(payload["Body"])
	callback := mpesaMap(body["stkCallback"])
	if len(callback) == 0 {
		callback = mpesaMap(payload["stkCallback"])
	}
	details := map[string]any{
		"ResultCode":        callback["ResultCode"],
		"ResultDesc":        callback["ResultDesc"],
		"MerchantRequestID": callback["MerchantRequestID"],
		"CheckoutRequestID": callback["CheckoutRequestID"],
		"Body":              body,
	}
	metadata := mpesaMap(callback["CallbackMetadata"])
	items, _ := metadata["Item"].([]any)
	if singleItem, ok := metadata["Item"].(map[string]any); ok {
		items = []any{singleItem}
	}
	for _, rawItem := range items {
		item := mpesaMap(rawItem)
		name, value := mpesaString(item["Name"]), item["Value"]
		if name != "" && value != nil {
			details[name] = value
		}
	}
	return details
}

func mpesaMap(value any) map[string]any {
	if result, ok := value.(map[string]any); ok {
		return result
	}
	return map[string]any{}
}

func mpesaString(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func mpesaDecimal(value any) *decimal.Decimal {
	text := mpesaString(value)
	if text == "" {
		return nil
	}
	amount, err := decimal.NewFromString(text)
	if err != nil {
		return nil
	}
	return &amount
}

func firstNonBlank(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func normalizeBankCurrency(currency string) string {
	normalized := strings.ToUpper(strings.TrimSpace(currency))
	if normalized == "KES" {
		return "KSH"
	}
	return normalized
}

func normalizeMpesaCurrency(currency string) string {
	normalized := strings.ToUpper(strings.TrimSpace(currency))
	if normalized == "KES" || normalized == "KSH" {
		return "KSH"
	}
	return ""
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var request dto.RegisterRequest
	if !decodeBody(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.FullName) == "" || utf8.RuneCountInString(request.FullName) < 2 ||
		utf8.RuneCountInString(request.FullName) > 100 || len(request.Password) < 6 ||
		len(request.CountryCode) != 2 {
		writeError(w, http.StatusBadRequest, "Full name, email, password and country code are required")
		return
	}
	parsedEmail, err := mail.ParseAddress(request.Email)
	if err != nil || parsedEmail.Address != request.Email {
		writeError(w, http.StatusBadRequest, "Invalid email format")
		return
	}
	if request.MpesaNumber != "" && !validMpesa(request.MpesaNumber) {
		writeError(w, http.StatusBadRequest, "Invalid MPesa number format. Expected: 2547XXXXXXXX")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(request.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to complete registration. Please try again or contact support.")
		return
	}
	currencies := walletCurrencies(request.CountryCode)
	user, err := s.backend.CreateUser(r.Context(), store.Registration{
		FullName: request.FullName, Email: request.Email, Password: string(hash),
		MpesaNumber: request.MpesaNumber, Currencies: currencies,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrDuplicateEmail):
			writeError(w, http.StatusBadRequest, "User with this email already exists")
		case errors.Is(err, store.ErrDuplicatePhone):
			writeError(w, http.StatusBadRequest, "MPesa number already registered")
		default:
			writeError(w, http.StatusBadRequest, "Unable to complete registration. Please try again or contact support.")
		}
		return
	}
	if s.email != nil {
		emailCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		if err := s.email.SendWelcome(emailCtx, user.Email, user.FullName); err != nil {
			log.Printf("welcome email delivery failed: %v", err)
		}
		cancel()
	}
	data := map[string]any{
		"success": true, "message": "User registered successfully",
		"userId": user.ID, "email": user.Email, "requiresVerification": request.MpesaNumber != "",
	}
	if request.MpesaNumber != "" {
		data["mpesaNumber"] = request.MpesaNumber
	}
	writeJSON(w, http.StatusOK, dto.Ok("Registration successful. Please verify your email.", data))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var request dto.LoginRequest
	if !decodeBody(w, r, &request) {
		return
	}
	email, emailErr := mail.ParseAddress(request.Email)
	if request.Password == "" || emailErr != nil || email.Address != request.Email {
		writeError(w, http.StatusBadRequest, "Email and password are required")
		return
	}
	user, err := s.backend.UserByEmail(r.Context(), request.Email)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if !strings.EqualFold(user.AccountStatus, "ACTIVE") {
		writeError(w, http.StatusLocked, "Account is "+user.AccountStatus+". Please contact NylePay support.")
		return
	}
	if user.LockoutUntil != nil && user.LockoutUntil.After(time.Now()) {
		writeError(w, http.StatusLocked, "Account is locked due to too many failed attempts. Try again later.")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(request.Password)) != nil {
		if err := s.backend.RecordLoginFailure(r.Context(), user.ID); err != nil {
			log.Printf("record failed login for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to process login. Please try again later.")
			return
		}
		writeError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if user.OTPEnabled {
		if err := s.issueOTP(r.Context(), user, "LOGIN"); err != nil {
			log.Printf("login OTP delivery failed for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to deliver login code. Please try again later.")
			return
		}
		writeJSON(w, http.StatusAccepted, dto.Ok("OTP verification required", map[string]any{
			"userId": user.ID, "otpRequired": true, "expiresInSeconds": int64((5 * time.Minute).Seconds()),
		}))
		return
	}
	if err := s.backend.ResetLoginFailures(r.Context(), user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to process login. Please try again later.")
		return
	}
	tokens, err := s.issueAuthTokens(r.Context(), user)
	if err != nil {
		log.Printf("create authentication session for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "Unable to process login. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Login successful", map[string]any{
		"userId": user.ID, "email": user.Email, "fullName": user.FullName,
		"token": tokens["token"], "accessToken": tokens["accessToken"],
		"refreshToken": tokens["refreshToken"], "expiresIn": tokens["expiresIn"],
		"accountNumber": user.AccountNumber, "otpEnabled": user.OTPEnabled,
	}))
}

func (s *Server) refreshToken(w http.ResponseWriter, r *http.Request) {
	var request struct {
		RefreshToken string `json:"refreshToken"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	if request.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refreshToken is required")
		return
	}
	newToken, err := auth.NewOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to refresh session")
		return
	}
	now := time.Now().UTC()
	user, sessionID, err := s.backend.RotateAuthSession(
		r.Context(), auth.HashRefreshToken(request.RefreshToken), auth.HashRefreshToken(newToken),
		now, now.Add(s.refreshLifetime),
	)
	if errors.Is(err, store.ErrInactiveAccount) {
		writeError(w, http.StatusLocked, "Account is not available for sign-in. Please contact NylePay support.")
		return
	}
	if errors.Is(err, store.ErrAuthSessionNotFound) || errors.Is(err, store.ErrRefreshTokenReused) {
		writeError(w, http.StatusUnauthorized, "Refresh session is invalid or expired. Please sign in again.")
		return
	}
	if err != nil {
		log.Printf("rotate authentication session: %v", err)
		writeError(w, http.StatusServiceUnavailable, "Unable to refresh session")
		return
	}
	accessToken, err := auth.Issue(s.jwtSecret, user.Email, user.Role, s.tokenLifetime, sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to refresh session")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Token refreshed successfully", map[string]any{
		"token": accessToken, "accessToken": accessToken, "refreshToken": newToken,
		"expiresIn": int64(s.tokenLifetime.Seconds()),
	}))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	var request struct {
		RefreshToken string `json:"refreshToken"`
	}
	if r.Body != nil && r.ContentLength != 0 && !decodeBody(w, r, &request) {
		return
	}
	now := time.Now().UTC()
	if request.RefreshToken != "" {
		if err := s.backend.RevokeAuthSessionByRefreshHash(r.Context(), auth.HashRefreshToken(request.RefreshToken), now); err != nil {
			log.Printf("revoke authentication session: %v", err)
			writeError(w, http.StatusServiceUnavailable, "Unable to log out")
			return
		}
	} else {
		header := strings.Fields(r.Header.Get("Authorization"))
		if len(header) != 2 || !strings.EqualFold(header[0], "Bearer") {
			writeError(w, http.StatusBadRequest, "A refresh token or access token is required")
			return
		}
		claims, err := auth.Parse(s.jwtSecret, header[1])
		if err != nil {
			writeError(w, http.StatusUnauthorized, "Invalid access token")
			return
		}
		if err := s.backend.RevokeAuthSession(r.Context(), claims.Session, now); err != nil {
			log.Printf("revoke authentication session: %v", err)
			writeError(w, http.StatusServiceUnavailable, "Unable to log out")
			return
		}
	}
	writeJSON(w, http.StatusOK, dto.Ok[any]("Logged out successfully", nil))
}

func (s *Server) issueAuthTokens(ctx context.Context, user models.User) (map[string]any, error) {
	sessionID, err := auth.NewOpaqueToken()
	if err != nil {
		return nil, err
	}
	refreshToken, err := auth.NewOpaqueToken()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := s.backend.CreateAuthSession(
		ctx, sessionID, user.ID, auth.HashRefreshToken(refreshToken), now.Add(s.refreshLifetime),
	); err != nil {
		return nil, err
	}
	accessToken, err := auth.Issue(s.jwtSecret, user.Email, user.Role, s.tokenLifetime, sessionID)
	if err != nil {
		if revokeErr := s.backend.RevokeAuthSession(ctx, sessionID, time.Now().UTC()); revokeErr != nil {
			log.Printf("revoke incomplete authentication session %s: %v", sessionID, revokeErr)
		}
		return nil, err
	}
	return map[string]any{
		"token": accessToken, "accessToken": accessToken, "refreshToken": refreshToken,
		"expiresIn": int64(s.tokenLifetime.Seconds()),
	}, nil
}

func (s *Server) setupAppPIN(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request struct {
		PIN string `json:"pin"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	if !validAppPIN(request.PIN) {
		writeError(w, http.StatusBadRequest, "A valid 4 digit PIN is required")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(request.PIN), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to save App PIN")
		return
	}
	if err := s.backend.SetAppPIN(r.Context(), user.ID, string(hash)); err != nil {
		writeError(w, http.StatusBadRequest, "Unable to save App PIN")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("App PIN saved", map[string]any{"pinSet": true}))
}

func (s *Server) verifyAppPIN(w http.ResponseWriter, r *http.Request) {
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	var request struct {
		PIN string `json:"pin"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	if !validAppPIN(request.PIN) {
		writeError(w, http.StatusBadRequest, "A valid 4 digit PIN is required")
		return
	}
	lockoutUntil, err := s.backend.AppPINLockoutUntil(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify App PIN")
		return
	}
	if lockoutUntil.After(time.Now()) {
		writeError(w, http.StatusLocked, "App PIN is locked due to too many failed attempts. Try again later.")
		return
	}
	hash, err := s.backend.AppPINHash(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify App PIN")
		return
	}
	if hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(request.PIN)) != nil {
		lockoutUntil, err := s.backend.RecordAppPINFailure(r.Context(), user.ID, time.Now().UTC())
		if err != nil {
			log.Printf("record failed App PIN verification for user %d: %v", user.ID, err)
			writeError(w, http.StatusServiceUnavailable, "Unable to verify App PIN")
			return
		}
		if lockoutUntil.After(time.Now()) {
			writeError(w, http.StatusLocked, "App PIN is locked due to too many failed attempts. Try again later.")
			return
		}
		writeError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}
	if err := s.backend.ResetAppPINFailures(r.Context(), user.ID); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify App PIN")
		return
	}
	if err := s.backend.RecordAppPINUnlock(r.Context(), user.ID); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Unable to verify App PIN")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("PIN verified", map[string]any{"verified": true}))
}

func validAppPIN(pin string) bool {
	if len(pin) != 4 {
		return false
	}
	for _, digit := range pin {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	user, err := s.backend.UserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "User not found")
		return
	}
	balances, err := s.backend.Balances(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to retrieve profile. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("User profile retrieved", map[string]any{"user": user, "balances": balances}))
}

func (s *Server) updateMpesa(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	number := r.URL.Query().Get("mpesaNumber")
	if !validMpesa(number) {
		writeError(w, http.StatusBadRequest, "Invalid MPesa number format. Expected format: 2547XXXXXXXX")
		return
	}
	user, err := s.backend.UpdateMpesaNumber(r.Context(), userID, number)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusBadRequest, "User not found")
		case errors.Is(err, store.ErrDuplicatePhone):
			writeError(w, http.StatusBadRequest, "MPesa number already registered to another user")
		default:
			writeError(w, http.StatusBadRequest, "Unable to update MPesa number. Please verify the format and try again.")
		}
		return
	}
	securityBackend, ok := s.accountSecurityBackend(w)
	if !ok {
		return
	}
	code, err := randomSecurityCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Unable to create M-Pesa verification code")
		return
	}
	now := time.Now().UTC()
	purpose := "MPESA_VERIFICATION"
	if err := securityBackend.CreateAuthChallenge(
		r.Context(), userID, purpose, s.challengeDigest(userID, purpose, code),
		now.Add(5*time.Minute), now, now.Add(-time.Minute),
	); err != nil {
		s.writeChallengeError(w, err)
		return
	}
	if s.sms == nil {
		_ = securityBackend.DeleteAuthChallenge(r.Context(), userID, purpose)
		writeError(w, http.StatusServiceUnavailable, "SMS verification is not configured")
		return
	}
	if err := s.sms.Send(r.Context(), number, "Your NylePay verification code is "+code); err != nil {
		_ = securityBackend.DeleteAuthChallenge(r.Context(), userID, purpose)
		log.Printf("M-Pesa verification SMS delivery failed for user %d: %v", userID, err)
		writeError(w, http.StatusServiceUnavailable, "Unable to send verification SMS. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok(
		"M-Pesa number saved; verification code sent",
		map[string]any{"user": user, "verificationRequired": true, "smsSent": true},
	))
}

func (s *Server) updateBank(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	accountNumber := r.URL.Query().Get("bankAccountNumber")
	bankName := r.URL.Query().Get("bankName")
	if strings.TrimSpace(accountNumber) == "" || strings.TrimSpace(bankName) == "" {
		writeError(w, http.StatusBadRequest, "Bank account number and bank name are required")
		return
	}
	var cleaned strings.Builder
	for _, char := range accountNumber {
		if char >= '0' && char <= '9' {
			cleaned.WriteRune(char)
		}
	}
	accountNumber = cleaned.String()
	if len(accountNumber) < 5 {
		writeError(w, http.StatusBadRequest, "Invalid bank account number")
		return
	}
	user, err := s.backend.UpdateBankAccount(r.Context(), userID, accountNumber, bankName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "User not found")
		} else {
			writeError(w, http.StatusBadRequest, "Unable to update bank account. Please check your details and try again.")
		}
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Bank account updated successfully", map[string]any{"user": user}))
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	var updates map[string]any
	if !decodeBody(w, r, &updates) {
		return
	}
	var fullName *string
	if value, present := updates["fullName"]; present && value != nil {
		name, ok := value.(string)
		if !ok {
			writeError(w, http.StatusBadRequest, "fullName must be a string")
			return
		}
		if utf8.RuneCountInString(name) >= 2 {
			fullName = &name
		}
	}
	user, err := s.backend.UpdateProfileName(r.Context(), userID, fullName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "User not found")
		} else {
			writeError(w, http.StatusBadRequest, "Unable to update profile. Please try again later.")
		}
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Profile updated successfully", map[string]any{"user": user}))
}

func (s *Server) searchUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticatedUser(w, r); !ok {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("email")))
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	if email != "" && phone != "" {
		writeError(w, http.StatusBadRequest, "search by either email or phone, not both")
		return
	}
	if phone != "" {
		normalized, err := mpesa.NormalizePhoneNumber(phone)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid phone number")
			return
		}
		phone = normalized
	}
	users, err := s.backend.SearchUsers(r.Context(), email, phone)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Search failed. Please try again later.")
		return
	}
	previews := make([]map[string]any, 0, len(users))
	for _, user := range users {
		previews = append(previews, map[string]any{
			"fullName":            user.FullName,
			"accountNumberMasked": maskNylePayAccountNumber(user.AccountNumber),
		})
	}
	message := "Users found"
	if len(previews) == 0 {
		message = "No users found"
	}
	writeJSON(w, http.StatusOK, dto.Ok(message, map[string]any{"users": previews}))
}

func (s *Server) balances(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	balances, err := s.backend.Balances(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to retrieve balances.")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/wallet/") {
		writeJSON(w, http.StatusOK, map[string]any{"balances": balances})
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Balances retrieved", map[string]any{"balances": balances}))
}

func (s *Server) balance(w http.ResponseWriter, r *http.Request) {
	id, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	currency := r.PathValue("currency")
	balances, err := s.backend.Balances(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Unable to retrieve balance.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Balance retrieved", map[string]any{
		"currency": currency, "balance": balances[currency],
	}))
}

func (s *Server) transfer(w http.ResponseWriter, r *http.Request) {
	fromID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	toID, err := strconv.ParseInt(r.URL.Query().Get("toUserId"), 10, 64)
	if err != nil || toID <= 0 {
		writeError(w, http.StatusBadRequest, "A valid recipient user ID is required")
		return
	}
	amount, err := parseAmount(r.URL.Query().Get("amount"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "A valid positive amount is required")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("currency")))
	if currency == "" {
		writeError(w, http.StatusBadRequest, "Currency is required")
		return
	}
	fromBalance, toBalance, err := s.backend.Transfer(r.Context(), fromID, toID, currency, amount)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transfer completed successfully", map[string]any{
		"success": true, "message": "Transfer successful",
		"senderBalance": fromBalance, "receiverBalance": toBalance,
	}))
}

func (s *Server) convert(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	from := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("fromCurrency")))
	to := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("toCurrency")))
	amount, err := parseAmount(r.URL.Query().Get("amount"))
	if err != nil || from == "" || to == "" {
		writeError(w, http.StatusBadRequest, "Valid currencies and a positive amount are required")
		return
	}
	rate := conversionRate(from, to)
	converted, rate, err := s.backend.Convert(r.Context(), userID, from, to, amount, rate)
	if err != nil {
		writeFinancialError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Currency conversion completed", map[string]any{
		"success": true, "fromCurrency": from, "toCurrency": to,
		"amount": amount, "rate": rate, "finalAmount": converted,
	}))
}

func (s *Server) transactionByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid transaction ID")
		return
	}
	transaction, err := s.backend.TransactionByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Transaction not found")
		return
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return
	}
	if transaction.UserID != user.ID && !strings.EqualFold(user.Role, "ADMIN") {
		writeError(w, http.StatusForbidden, "Access denied.")
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transaction retrieved", map[string]any{"transaction": transaction}))
}

func (s *Server) userTransactions(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.ownedUser(w, r)
	if !ok {
		return
	}
	page, err := queryInt(r, "page", 0)
	if err != nil || page < 0 || page > 1_000_000 {
		writeError(w, http.StatusBadRequest, "page must be a non-negative integer")
		return
	}
	size, err := queryInt(r, "size", 20)
	if err != nil || size < 1 || size > 100 {
		writeError(w, http.StatusBadRequest, "size must be between 1 and 100")
		return
	}
	transactions, stats, err := s.backend.UserTransactions(r.Context(), userID, page, size)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, dto.Ok("Transactions retrieved", map[string]any{
		"transactions": transactions, "stats": stats, "page": page, "size": size,
	}))
}

func queryInt(r *http.Request, key string, defaultValue int) (int, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return defaultValue, nil
	}
	return strconv.Atoi(value)
}

func (s *Server) ownedUser(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid user ID")
		return 0, false
	}
	user, ok := s.authenticatedUser(w, r)
	if !ok {
		return 0, false
	}
	if user.ID != id && !strings.EqualFold(user.Role, "ADMIN") {
		writeError(w, http.StatusForbidden, "Access denied.")
		return 0, false
	}
	return id, true
}

func (s *Server) authenticatedUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	claims, ok := r.Context().Value(claimsKey).(auth.Claims)
	if !ok {
		writeError(w, http.StatusForbidden, "Access denied.")
		return models.User{}, false
	}
	user, err := s.backend.UserByEmail(r.Context(), claims.Subject)
	if err != nil {
		writeError(w, http.StatusForbidden, "Access denied.")
		return models.User{}, false
	}
	return user, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, destination any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

func walletCurrencies(country string) []string {
	currencies := []string{"USD"}
	if country == "KE" {
		currencies = append(currencies, "KSH")
	}
	if strings.Contains("|AT|BE|BG|CY|CZ|DE|DK|EE|ES|FI|FR|GR|HR|HU|IE|IT|LT|LU|LV|MT|NL|PL|PT|RO|SE|SI|SK|", "|"+country+"|") {
		currencies = append(currencies, "EUR")
	}
	if country == "GB" {
		currencies = append(currencies, "GBP")
	}
	return currencies
}

func validMpesa(number string) bool {
	if len(number) != 12 || !strings.HasPrefix(number, "2547") {
		return false
	}
	for _, char := range number {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func parseAmount(value string) (decimal.Decimal, error) {
	amount, err := decimal.NewFromString(value)
	if err != nil || amount.Sign() <= 0 {
		return decimal.Zero, fmt.Errorf("invalid amount")
	}
	return amount, nil
}

func conversionRate(from, to string) decimal.Decimal {
	switch {
	case from == "ETH" && to == "USD":
		return decimal.NewFromInt(3000)
	case from == "USD" && to == "ETH":
		return decimal.RequireFromString("0.0003")
	case from == "KSH" && to == "USD":
		return decimal.NewFromFloat(0.0067)
	case from == "USD" && to == "KSH":
		return decimal.NewFromInt(150)
	case from == "KSH" && to == "ETH":
		return decimal.RequireFromString("0.00002")
	case from == "ETH" && to == "KSH":
		return decimal.NewFromInt(450000)
	case from == "USD" && to == "BTC":
		return decimal.RequireFromString("0.000022")
	case from == "BTC" && to == "USD":
		return decimal.NewFromInt(45000)
	case from == "ETH" && to == "BTC":
		return decimal.RequireFromString("0.067")
	case from == "BTC" && to == "ETH":
		return decimal.NewFromInt(15)
	default:
		return decimal.NewFromInt(1)
	}
}

func writeFinancialError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusBadRequest, "User or wallet not found")
	case errors.Is(err, store.ErrInsufficientFunds):
		writeError(w, http.StatusBadRequest, "Insufficient balance")
	case errors.Is(err, store.ErrInactiveAccount):
		writeError(w, http.StatusBadRequest, "Account cannot initiate outgoing transactions")
	case errors.Is(err, store.ErrKYCTransactionLimit):
		writeError(w, http.StatusBadRequest,
			"Transaction blocked: KYC not verified or monthly limit exceeded. Complete KYC at /api/kyc/submit to increase your limits.")
	case errors.Is(err, store.ErrFraudVelocityLimit):
		writeError(w, http.StatusBadRequest,
			"Too many transactions. You have exceeded 10 transactions per hour. Please wait before trying again.")
	case errors.Is(err, store.ErrFraudRapidFire):
		writeError(w, http.StatusBadRequest,
			"Suspicious rapid transaction pattern detected. Please wait before trying again.")
	case errors.Is(err, store.ErrFraudDailyLimit):
		writeError(w, http.StatusBadRequest, "Daily transaction limit exceeded.")
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, dto.Err(message))
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeText(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, value)
}
