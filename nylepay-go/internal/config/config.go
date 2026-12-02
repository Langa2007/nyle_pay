// Package config loads application settings from environment variables,
// mirroring src/main/resources/application.properties.
// Defaults match the Java ${VAR:default} expressions.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	AppName string
	Port    string
	Address string

	CheckoutDomain string // nylepay.checkout.domain
	BusinessWebURL string // nylepay.business-web-url

	// Admin seed account (from env — never hardcode credentials)
	AdminEmail    string `json:"-"`
	AdminPassword string `json:"-"`
	AdminFullName string

	// Database (Neon Cloud PostgreSQL)
	DatabaseURL      string `json:"-"`
	DatabaseUser     string `json:"-"`
	DatabasePassword string `json:"-"`
	JPAAutoDDL       string // e.g. "update" in dev, "validate" in prod

	// Security
	JWTSecret            string `json:"-"`
	JWTExpiration        int64  // ms, default 86400000 (24h)
	JWTRefreshExpiration int64  // ms, default 604800000 (7d)
	EncryptionSecretKey  string `json:"-"` // AES-256-GCM key for wallet and merchant secrets

	// Routing engine
	RoutingHomeCountry string // default "KE"
	RoutingSandbox     bool   // NYLEPAY_SANDBOX_ENABLED

	// M-Pesa Daraja
	Mpesa MpesaConfig

	// Payment, identity, and market-data providers
	Providers ProviderConfig
	CEX       CEXConfig

	// Bank collection instructions
	BankCollection BankCollectionConfig

	// Transaction fees
	Fees FeeConfig

	// Redis (rate limiting, idempotency cache)
	Redis RedisConfig
}

type MpesaConfig struct {
	BaseURL            string `json:"-"`
	Environment        string // sandbox | production
	ConsumerKey        string `json:"-"`
	ConsumerSecret     string `json:"-"`
	Shortcode          string // default "174379"
	InitiatorName      string
	SecurityCredential string `json:"-"`
	Passkey            string `json:"-"`
	STKTransactionType string
	CallbackURL        string `json:"-"`
	ResultURL          string `json:"-"`
	TimeoutURL         string `json:"-"`
	B2BResultURL       string `json:"-"`
	ValidationURL      string `json:"-"`
	WebhookSecret      string `json:"-"`
	ConfirmationURL    string `json:"-"`
}

type RedisConfig struct {
	URL string `json:"-"` // e.g. redis://default:pass@host:6379
}

type BankCollectionConfig struct {
	BankName      string `json:"-"`
	BankCode      string `json:"-"`
	AccountName   string `json:"-"`
	AccountNumber string `json:"-"`
	SwiftCode     string `json:"-"`
}

type FeeConfig struct {
	ExciseRate string
	VATRate    string
}

type ProviderConfig struct {
	AirtelMoney   AirtelMoneyConfig
	PesaLink      PesaLinkConfig
	Resend        ResendConfig
	AfricaTalking AfricaTalkingConfig
	Flutterwave   FlutterwaveConfig
	Paystack      PaystackConfig
	Stripe        StripeConfig
	PayPal        PayPalConfig
	SmileIdentity SmileIdentityConfig
	AML           AMLConfig
	ExchangeRate  ExchangeRateConfig
	Crypto        CryptoConfig
}

type AirtelMoneyConfig struct {
	ClientID     string `json:"-"`
	ClientSecret string `json:"-"`
	BaseURL      string `json:"-"`
	Country      string
	Currency     string
	CallbackURL  string `json:"-"`
	LiveMode     bool
}

type PesaLinkConfig struct {
	ClientID      string `json:"-"`
	ClientSecret  string `json:"-"`
	BaseURL       string `json:"-"`
	ParticipantID string
	CallbackURL   string `json:"-"`
	LiveMode      bool
}

type ResendConfig struct {
	APIKey    string `json:"-"`
	BaseURL   string `json:"-"`
	FromEmail string
}

type AfricaTalkingConfig struct {
	APIKey   string `json:"-"`
	Username string
	BaseURL  string `json:"-"`
	SenderID string
}

type FlutterwaveConfig struct {
	BaseURL       string `json:"-"`
	SecretKey     string `json:"-"`
	PublicKey     string `json:"-"`
	EncryptionKey string `json:"-"`
	WebhookSecret string `json:"-"`
	CallbackURL   string `json:"-"`
	LiveMode      bool
}

type CEXConfig struct {
	LiveMode       bool
	BinanceBaseURL string `json:"-"`
	BybitBaseURL   string `json:"-"`
}

type PaystackConfig struct {
	BaseURL       string `json:"-"`
	SecretKey     string `json:"-"`
	PublicKey     string `json:"-"`
	WebhookSecret string `json:"-"`
	LiveMode      bool
}

type StripeConfig struct {
	BaseURL       string `json:"-"`
	SecretKey     string `json:"-"`
	WebhookSecret string `json:"-"`
	LiveMode      bool
}

type PayPalConfig struct {
	BaseURL       string `json:"-"`
	ClientID      string `json:"-"`
	ClientSecret  string `json:"-"`
	WebhookID     string `json:"-"`
	WebhookSecret string `json:"-"`
	LiveMode      bool
}

type SmileIdentityConfig struct {
	BaseURL   string `json:"-"`
	PartnerID string `json:"-"`
	APIKey    string `json:"-"`
	LiveMode  bool
}

type AMLConfig struct {
	BaseURL  string `json:"-"`
	APIKey   string `json:"-"`
	LiveMode bool
}

type ExchangeRateConfig struct {
	BaseURL      string `json:"-"`
	APIKey       string `json:"-"`
	CoinGeckoURL string `json:"-"`
	CoinGeckoKey string `json:"-"`
}

type CryptoConfig struct {
	WebhookSecret        string `json:"-"`
	LiveMode             bool
	BinanceAPIKey        string `json:"-"`
	BinanceAPISecret     string `json:"-"`
	EthereumRPCURL       string `json:"-"`
	PolygonRPCURL        string `json:"-"`
	ArbitrumRPCURL       string `json:"-"`
	BaseRPCURL           string `json:"-"`
	MinConfirmations     int
	PolygonUSDTContract  string `json:"-"`
	PolygonUSDCContract  string `json:"-"`
	PolygonDAIContract   string `json:"-"`
	ArbitrumUSDTContract string `json:"-"`
	ArbitrumUSDCContract string `json:"-"`
	ArbitrumDAIContract  string `json:"-"`
	BaseUSDTContract     string `json:"-"`
	BaseUSDCContract     string `json:"-"`
	BaseDAIContract      string `json:"-"`
}

// LoadDotEnv loads .env from the current working directory. Missing .env is
// normal when the process environment is supplied by a container or host.
func LoadDotEnv() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}
	return nil
}

// Load reads configuration from the environment.
func Load() *Config {
	return &Config{
		AppName: getEnv("SPRING_APPLICATION_NAME", "nylepay"),
		Port:    getEnv("PORT", "8080"),
		Address: getEnv("SERVER_ADDRESS", "0.0.0.0"),

		CheckoutDomain: getEnv("NYLEPAY_CHECKOUT_DOMAIN", "https://nyle-pay.onrender.com"),
		BusinessWebURL: getEnv("NYLEPAY_BUSINESS_WEB_URL", "https://nyle-pay.vercel.app"),

		AdminEmail:    os.Getenv("ADMIN_EMAIL"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
		AdminFullName: getEnv("ADMIN_FULL_NAME", "Admin User"),

		DatabaseURL:      os.Getenv("SPRING_DATASOURCE_URL"),
		DatabaseUser:     os.Getenv("SPRING_DATASOURCE_USERNAME"),
		DatabasePassword: os.Getenv("SPRING_DATASOURCE_PASSWORD"),
		JPAAutoDDL:       getEnv("SPRING_JPA_HIBERNATE_DDL_AUTO", "update"),

		JWTSecret:            os.Getenv("JWT_SECRET"),
		JWTExpiration:        getEnvInt64("JWT_EXPIRATION", 86400000),
		JWTRefreshExpiration: getEnvInt64("JWT_REFRESH_EXPIRATION", 604800000),
		EncryptionSecretKey:  os.Getenv("SECURITY_ENCRYPTION_KEY"),

		RoutingHomeCountry: getEnv("NYLEPAY_ROUTING_HOME_COUNTRY", "KE"),
		RoutingSandbox:     getEnvBool("NYLEPAY_SANDBOX_ENABLED", false),

		Mpesa: MpesaConfig{
			BaseURL:            os.Getenv("MPESA_BASE_URL"),
			Environment:        getEnv("MPESA_ENVIRONMENT", "sandbox"),
			ConsumerKey:        os.Getenv("MPESA_CONSUMER_KEY"),
			ConsumerSecret:     os.Getenv("MPESA_CONSUMER_SECRET"),
			Shortcode:          getEnv("MPESA_SHORTCODE", "174379"),
			InitiatorName:      getEnv("MPESA_INITIATOR_NAME", "nylepay"),
			SecurityCredential: os.Getenv("MPESA_SECURITY_CREDENTIAL"),
			Passkey:            os.Getenv("MPESA_PASSKEY"),
			STKTransactionType: getEnv("MPESA_STK_TRANSACTION_TYPE", "CustomerPayBillOnline"),
			CallbackURL:        getEnv("MPESA_CALLBACK_URL", "https://yourdomain.com/api/payments/webhook/mpesa"),
			ResultURL:          getEnv("MPESA_RESULT_URL", "https://yourdomain.com/api/payments/webhook/mpesa/result"),
			TimeoutURL:         getEnv("MPESA_TIMEOUT_URL", "https://yourdomain.com/api/payments/webhook/mpesa/timeout"),
			B2BResultURL:       getEnv("MPESA_B2B_RESULT_URL", "https://yourdomain.com/api/payments/webhook/mpesa/b2b"),
			ValidationURL:      getEnv("MPESA_VALIDATION_URL", "https://yourdomain.com/api/payments/webhook/mpesa/validation"),
			WebhookSecret:      os.Getenv("MPESA_WEBHOOK_SECRET"),
			ConfirmationURL:    os.Getenv("MPESA_CONFIRMATION_URL"),
		},

		Providers: ProviderConfig{
			AirtelMoney: AirtelMoneyConfig{
				ClientID:     os.Getenv("AIRTEL_MONEY_CLIENT_ID"),
				ClientSecret: os.Getenv("AIRTEL_MONEY_CLIENT_SECRET"),
				BaseURL:      getEnv("AIRTEL_MONEY_BASE_URL", "https://openapi.airtel.africa"),
				Country:      getEnv("AIRTEL_MONEY_COUNTRY", "KE"),
				Currency:     getEnv("AIRTEL_MONEY_CURRENCY", "KES"),
				CallbackURL:  getEnv("AIRTEL_MONEY_CALLBACK_URL", "https://yourdomain.com/api/payments/webhook/airtel-money"),
				LiveMode:     getEnvBool("AIRTEL_MONEY_LIVE_MODE", false),
			},
			PesaLink: PesaLinkConfig{
				ClientID:      os.Getenv("PESALINK_CLIENT_ID"),
				ClientSecret:  os.Getenv("PESALINK_CLIENT_SECRET"),
				BaseURL:       getEnv("PESALINK_BASE_URL", "https://sandbox.pesalink.co.ke"),
				ParticipantID: os.Getenv("PESALINK_PARTICIPANT_ID"),
				CallbackURL:   getEnv("PESALINK_CALLBACK_URL", "https://yourdomain.com/api/payments/webhook/pesalink"),
				LiveMode:      getEnvBool("PESALINK_LIVE_MODE", false),
			},
			Resend: ResendConfig{
				APIKey:    os.Getenv("RESEND_API_KEY"),
				BaseURL:   getEnv("RESEND_BASE_URL", "https://api.resend.com"),
				FromEmail: getEnv("RESEND_FROM_EMAIL", "onboarding@resend.dev"),
			},
			AfricaTalking: AfricaTalkingConfig{
				APIKey:   os.Getenv("AFRICASTALKING_API_KEY"),
				Username: getEnv("AFRICASTALKING_USERNAME", "sandbox"),
				BaseURL:  getEnv("AFRICASTALKING_BASE_URL", "https://api.sandbox.africastalking.com/version1/messaging"),
				SenderID: os.Getenv("AFRICASTALKING_SENDER_ID"),
			},
			Flutterwave: FlutterwaveConfig{
				BaseURL:       getEnv("FLUTTERWAVE_BASE_URL", "https://api.flutterwave.com/v3"),
				SecretKey:     os.Getenv("FLUTTERWAVE_SECRET_KEY"),
				PublicKey:     os.Getenv("FLUTTERWAVE_PUBLIC_KEY"),
				EncryptionKey: os.Getenv("FLUTTERWAVE_ENC_KEY"),
				WebhookSecret: os.Getenv("FLUTTERWAVE_WEBHOOK_SECRET"),
				CallbackURL:   os.Getenv("FLUTTERWAVE_CALLBACK_URL"),
				LiveMode:      getEnvBool("FLUTTERWAVE_LIVE_MODE", false),
			},
			Paystack: PaystackConfig{
				BaseURL:       getEnv("PAYSTACK_BASE_URL", "https://api.paystack.co"),
				SecretKey:     os.Getenv("PAYSTACK_SECRET_KEY"),
				PublicKey:     os.Getenv("PAYSTACK_PUBLIC_KEY"),
				WebhookSecret: os.Getenv("PAYSTACK_WEBHOOK_SECRET"),
				LiveMode:      getEnvBool("PAYSTACK_LIVE_MODE", false),
			},
			Stripe: StripeConfig{
				BaseURL:       getEnv("STRIPE_BASE_URL", "https://api.stripe.com"),
				SecretKey:     os.Getenv("STRIPE_SECRET_KEY"),
				WebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
				LiveMode:      getEnvBool("STRIPE_LIVE_MODE", false),
			},
			PayPal: PayPalConfig{
				BaseURL:       getEnv("PAYPAL_BASE_URL", "https://api-m.sandbox.paypal.com"),
				ClientID:      os.Getenv("PAYPAL_CLIENT_ID"),
				ClientSecret:  os.Getenv("PAYPAL_CLIENT_SECRET"),
				WebhookID:     os.Getenv("PAYPAL_WEBHOOK_ID"),
				WebhookSecret: os.Getenv("PAYPAL_WEBHOOK_SECRET"),
				LiveMode:      getEnvBool("PAYPAL_LIVE_MODE", false),
			},
			SmileIdentity: SmileIdentityConfig{
				BaseURL:   getEnv("SMILE_BASE_URL", "https://api.smileidentity.com/v1"),
				PartnerID: os.Getenv("SMILE_PARTNER_ID"),
				APIKey:    os.Getenv("SMILE_API_KEY"),
				LiveMode:  getEnvBool("SMILE_LIVE_MODE", false),
			},
			AML: AMLConfig{
				BaseURL:  os.Getenv("COMPLYADVANTAGE_BASE_URL"),
				APIKey:   os.Getenv("COMPLYADVANTAGE_API_KEY"),
				LiveMode: getEnvBool("AML_LIVE_MODE", false),
			},
			ExchangeRate: ExchangeRateConfig{
				BaseURL:      os.Getenv("EXCHANGERATE_BASE_URL"),
				APIKey:       os.Getenv("EXCHANGERATE_API_KEY"),
				CoinGeckoURL: getEnv("COINGECKO_BASE_URL", "https://api.coingecko.com/api/v3"),
				CoinGeckoKey: os.Getenv("COINGECKO_API_KEY"),
			},
			Crypto: CryptoConfig{
				WebhookSecret:        os.Getenv("CRYPTO_WEBHOOK_SECRET"),
				LiveMode:             getEnvBool("CRYPTO_LIVE_MODE", false),
				BinanceAPIKey:        os.Getenv("CRYPTO_BINANCE_API_KEY"),
				BinanceAPISecret:     os.Getenv("CRYPTO_BINANCE_API_SECRET"),
				EthereumRPCURL:       os.Getenv("ETHEREUM_RPC_URL"),
				PolygonRPCURL:        os.Getenv("POLYGON_RPC_URL"),
				ArbitrumRPCURL:       os.Getenv("ARBITRUM_RPC_URL"),
				BaseRPCURL:           os.Getenv("BASE_RPC_URL"),
				MinConfirmations:     getEnvInt("CRYPTO_MIN_CONFIRMATIONS", 6),
				PolygonUSDTContract:  os.Getenv("POLYGON_USDT_CONTRACT"),
				PolygonUSDCContract:  os.Getenv("POLYGON_USDC_CONTRACT"),
				PolygonDAIContract:   os.Getenv("POLYGON_DAI_CONTRACT"),
				ArbitrumUSDTContract: os.Getenv("ARBITRUM_USDT_CONTRACT"),
				ArbitrumUSDCContract: os.Getenv("ARBITRUM_USDC_CONTRACT"),
				ArbitrumDAIContract:  os.Getenv("ARBITRUM_DAI_CONTRACT"),
				BaseUSDTContract:     os.Getenv("BASE_USDT_CONTRACT"),
				BaseUSDCContract:     os.Getenv("BASE_USDC_CONTRACT"),
				BaseDAIContract:      os.Getenv("BASE_DAI_CONTRACT"),
			},
		},
		CEX: CEXConfig{
			LiveMode:       getEnvBool("CEX_LIVE_MODE", false),
			BinanceBaseURL: getEnv("BINANCE_BASE_URL", "https://api.binance.com"),
			BybitBaseURL:   getEnv("BYBIT_BASE_URL", "https://api.bybit.com"),
		},

		BankCollection: BankCollectionConfig{
			BankName:      getEnv("NYLEPAY_BANK_COLLECTION_BANK_NAME", "NylePay Settlement Bank"),
			BankCode:      getEnv("NYLEPAY_BANK_COLLECTION_BANK_CODE", "NYP001"),
			AccountName:   getEnv("NYLEPAY_BANK_COLLECTION_ACCOUNT_NAME", "NylePay Limited"),
			AccountNumber: getEnv("NYLEPAY_BANK_COLLECTION_ACCOUNT_NUMBER", "1234567890"),
			SwiftCode:     getEnv("NYLEPAY_BANK_COLLECTION_SWIFT_CODE", "NYPWKENA"),
		},

		Fees: FeeConfig{
			ExciseRate: getEnv("NYLEPAY_FEES_EXCISE_RATE", "15.00"),
			VATRate:    getEnv("NYLEPAY_FEES_VAT_RATE", "0.00"),
		},

		Redis: RedisConfig{URL: os.Getenv("REDIS_URL")},
	}
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return def
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return def
	}
	return parsed
}

func getEnvInt64(key string, def int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func getEnvBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}
