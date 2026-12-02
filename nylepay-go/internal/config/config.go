// Package config loads application settings from environment variables,
// mirroring src/main/resources/application.properties.
// Defaults match the Java ${VAR:default} expressions.
package config

import (
	"os"
	"strconv"
)

type Config struct {
	AppName string
	Port    string
	Address string

	CheckoutDomain string // nylepay.checkout.domain
	BusinessWebURL string // nylepay.business-web-url

	// Admin seed account (from env — never hardcode credentials)
	AdminEmail    string
	AdminPassword string
	AdminFullName string

	// Database (Neon Cloud PostgreSQL)
	DatabaseURL      string
	DatabaseUser     string
	DatabasePassword string
	JPAAutoDDL       string // e.g. "update" in dev, "validate" in prod

	// Security
	JWTSecret            string
	JWTExpiration        int64  // ms, default 86400000 (24h)
	JWTRefreshExpiration int64  // ms, default 604800000 (7d)
	EncryptionSecretKey  string // AES-256-GCM key for CEX keys / merchant secret keys

	// Routing engine
	RoutingHomeCountry string // default "KE"
	RoutingSandbox     bool   // NYLEPAY_SANDBOX_ENABLED

	// M-Pesa Daraja
	Mpesa MpesaConfig

	// Bank collection instructions
	BankCollection BankCollectionConfig

	// Transaction fees
	Fees FeeConfig

	// Redis (rate limiting, idempotency cache)
	Redis RedisConfig
}

type MpesaConfig struct {
	Environment        string // sandbox | production
	ConsumerKey        string
	ConsumerSecret     string
	Shortcode          string // default "174379"
	InitiatorName      string
	SecurityCredential string
	Passkey            string
	STKTransactionType string
	CallbackURL        string
	ResultURL          string
	TimeoutURL         string
	WebhookSecret      string
	ConfirmationURL    string
}

type RedisConfig struct {
	URL string // e.g. redis://default:pass@host:6379
}

type BankCollectionConfig struct {
	BankName      string
	BankCode      string
	AccountName   string
	AccountNumber string
	SwiftCode     string
}

type FeeConfig struct {
	ExciseRate string
	VATRate    string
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
			Environment:        getEnv("MPESA_ENVIRONMENT", "sandbox"),
			ConsumerKey:        os.Getenv("MPESA_CONSUMER_KEY"),
			ConsumerSecret:     os.Getenv("MPESA_CONSUMER_SECRET"),
			Shortcode:          getEnv("MPESA_SHORTCODE", "174379"),
			InitiatorName:      getEnv("MPESA_INITIATOR_NAME", "nylepay"),
			SecurityCredential: getEnv("MPESA_SECURITY_CREDENTIAL", "your-security-credential"),
			Passkey:            os.Getenv("MPESA_PASSKEY"),
			STKTransactionType: getEnv("MPESA_STK_TRANSACTION_TYPE", "CustomerPayBillOnline"),
			CallbackURL:        getEnv("MPESA_CALLBACK_URL", "https://yourdomain.com/api/payments/webhook/mpesa"),
			ResultURL:          getEnv("MPESA_RESULT_URL", "https://yourdomain.com/api/payments/webhook/mpesa/result"),
			TimeoutURL:         getEnv("MPESA_TIMEOUT_URL", "https://yourdomain.com/api/payments/webhook/mpesa/timeout"),
			WebhookSecret:      os.Getenv("MPESA_WEBHOOK_SECRET"),
			ConfirmationURL:    os.Getenv("MPESA_CONFIRMATION_URL"),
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
