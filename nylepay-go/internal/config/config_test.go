package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnvLoadsValuesAndReportsParseErrors(t *testing.T) {
	const key = "NYLEPAY_DOTENV_TEST_VALUE"
	originalValue, wasSet := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if wasSet {
			_ = os.Setenv(key, originalValue)
		} else {
			_ = os.Unsetenv(key)
		}
	})

	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tempDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDirectory, ".env"), []byte(key+"=loaded-from-dotenv\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tempDirectory); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(workingDirectory); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	if err := LoadDotEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(key); got != "loaded-from-dotenv" {
		t.Fatalf("dotenv value = %q, want %q", got, "loaded-from-dotenv")
	}

	if err := os.WriteFile(filepath.Join(tempDirectory, ".env"), []byte("invalid dotenv line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := LoadDotEnv(); err == nil {
		t.Fatal("expected malformed .env to return an error")
	}
}

func TestLoadReadsMpesabaseURLAndProviderSettings(t *testing.T) {
	t.Setenv("MPESA_BASE_URL", "https://private-mpesa.example.test/api")
	t.Setenv("MPESA_CONSUMER_KEY", "mpesa-consumer-key")
	t.Setenv("AIRTEL_MONEY_BASE_URL", "https://private-airtel.example.test")
	t.Setenv("AIRTEL_MONEY_CLIENT_SECRET", "airtel-client-secret")
	t.Setenv("AFRICASTALKING_API_KEY", "sms-api-key")
	t.Setenv("AFRICASTALKING_USERNAME", "nylepay")
	t.Setenv("AFRICASTALKING_BASE_URL", "https://sms.example.test/messaging")
	t.Setenv("SMILE_BASE_URL", "https://identity.example.test/v1")
	t.Setenv("SMILE_PARTNER_ID", "identity-partner")
	t.Setenv("SMILE_API_KEY", "identity-api-key")
	t.Setenv("SMILE_LIVE_MODE", "true")

	cfg := Load()
	if cfg.Mpesa.BaseURL != "https://private-mpesa.example.test/api" ||
		cfg.Mpesa.ConsumerKey != "mpesa-consumer-key" {
		t.Fatalf("M-Pesa configuration was not loaded from the environment")
	}
	if cfg.Providers.AirtelMoney.BaseURL != "https://private-airtel.example.test" ||
		cfg.Providers.AirtelMoney.ClientSecret != "airtel-client-secret" {
		t.Fatal("Airtel Money configuration was not loaded from the environment")
	}
	if cfg.Providers.AfricaTalking.APIKey != "sms-api-key" ||
		cfg.Providers.AfricaTalking.Username != "nylepay" ||
		cfg.Providers.AfricaTalking.BaseURL != "https://sms.example.test/messaging" {
		t.Fatal("Africa's Talking configuration was not loaded from the environment")
	}
	if cfg.Providers.SmileIdentity.BaseURL != "https://identity.example.test/v1" ||
		cfg.Providers.SmileIdentity.PartnerID != "identity-partner" ||
		cfg.Providers.SmileIdentity.APIKey != "identity-api-key" ||
		!cfg.Providers.SmileIdentity.LiveMode {
		t.Fatal("Smile Identity configuration was not loaded from the environment")
	}
}

func TestLoadReadsFlutterwaveAndCEXSettings(t *testing.T) {
	t.Setenv("FLUTTERWAVE_BASE_URL", "https://private-flutterwave.example.test/v3")
	t.Setenv("FLUTTERWAVE_SECRET_KEY", "flutterwave-secret")
	t.Setenv("FLUTTERWAVE_CALLBACK_URL", "https://private-app.example.test/api/payments/webhook/bank")
	t.Setenv("FLUTTERWAVE_LIVE_MODE", "true")
	t.Setenv("CEX_LIVE_MODE", "true")
	t.Setenv("BINANCE_BASE_URL", "https://private-binance.example.test")
	t.Setenv("BYBIT_BASE_URL", "https://private-bybit.example.test")

	cfg := Load()
	if cfg.Providers.Flutterwave.BaseURL != "https://private-flutterwave.example.test/v3" ||
		cfg.Providers.Flutterwave.SecretKey != "flutterwave-secret" ||
		cfg.Providers.Flutterwave.CallbackURL != "https://private-app.example.test/api/payments/webhook/bank" ||
		!cfg.Providers.Flutterwave.LiveMode {
		t.Fatal("Flutterwave settings were not loaded from the environment")
	}
	if !cfg.CEX.LiveMode ||
		cfg.CEX.BinanceBaseURL != "https://private-binance.example.test" ||
		cfg.CEX.BybitBaseURL != "https://private-bybit.example.test" {
		t.Fatal("CEX settings were not loaded from the environment")
	}
}

func TestSensitiveConfigurationIsNotJSONSerialized(t *testing.T) {
	cfg := &Config{
		AdminEmail:          "admin@example.test",
		AdminPassword:       "admin-password",
		DatabaseURL:         "postgres://user:db-password@db.example.test/nylepay",
		DatabasePassword:    "db-password",
		JWTSecret:           "jwt-secret",
		EncryptionSecretKey: "encryption-key",
		Mpesa: MpesaConfig{
			BaseURL:        "https://private-mpesa.example.test",
			ConsumerSecret: "mpesa-secret",
			CallbackURL:    "https://private-callback.example.test",
		},
		Providers: ProviderConfig{
			Flutterwave: FlutterwaveConfig{
				BaseURL:       "https://private-flutterwave.example.test/v3",
				SecretKey:     "flutterwave-secret",
				CallbackURL:   "https://private-callback.example.test/bank",
				WebhookSecret: "flutterwave-webhook-secret",
			},
			AfricaTalking: AfricaTalkingConfig{
				APIKey:  "sms-secret",
				BaseURL: "https://private-sms.example.test/messaging",
			},
			SmileIdentity: SmileIdentityConfig{
				BaseURL:   "https://private-identity.example.test/v1",
				PartnerID: "identity-partner-secret",
				APIKey:    "identity-api-key-secret",
			},
			Paystack: PaystackConfig{
				BaseURL:   "https://private-paystack.example.test",
				SecretKey: "paystack-secret",
			},
			Crypto: CryptoConfig{
				EthereumRPCURL: "https://private-rpc.example.test/key",
			},
		},
		CEX: CEXConfig{
			BinanceBaseURL: "https://private-binance.example.test",
			BybitBaseURL:   "https://private-bybit.example.test",
		},
		BankCollection: BankCollectionConfig{AccountNumber: "123456789"},
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"admin@example.test",
		"admin-password",
		"postgres://user:db-password@db.example.test/nylepay",
		"db-password",
		"jwt-secret",
		"encryption-key",
		"https://private-mpesa.example.test",
		"mpesa-secret",
		"https://private-callback.example.test",
		"sms-secret",
		"https://private-sms.example.test/messaging",
		"https://private-identity.example.test/v1",
		"identity-partner-secret",
		"identity-api-key-secret",
		"https://private-paystack.example.test",
		"paystack-secret",
		"https://private-flutterwave.example.test/v3",
		"flutterwave-secret",
		"https://private-callback.example.test/bank",
		"flutterwave-webhook-secret",
		"https://private-binance.example.test",
		"https://private-bybit.example.test",
		"https://private-rpc.example.test/key",
		"123456789",
	} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("serialized configuration leaked %q: %s", secret, encoded)
		}
	}
}
