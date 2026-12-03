// Command server boots the NylePay Go API.
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nyle/nylepay/internal/card"
	"github.com/nyle/nylepay/internal/cex"
	"github.com/nyle/nylepay/internal/config"
	"github.com/nyle/nylepay/internal/email"
	"github.com/nyle/nylepay/internal/flutterwave"
	"github.com/nyle/nylepay/internal/httpapi"
	"github.com/nyle/nylepay/internal/identity"
	"github.com/nyle/nylepay/internal/mpesa"
	"github.com/nyle/nylepay/internal/sms"
	"github.com/nyle/nylepay/internal/store"
)

func main() {
	if err := config.LoadDotEnv(); err != nil {
		log.Fatalf("load environment file: %v", err)
	}
	cfg := config.Load()

	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	if len([]byte(cfg.JWTSecret)) < 32 {
		log.Fatal("JWT_SECRET must be at least 32 bytes")
	}
	if len([]byte(cfg.EncryptionSecretKey)) < 32 {
		log.Fatal("SECURITY_ENCRYPTION_KEY is required and must be at least 32 bytes")
	}
	if cfg.DatabaseURL == "" {
		log.Fatal("SPRING_DATASOURCE_URL is required")
	}

	db, err := sql.Open("pgx", postgresURL(cfg.DatabaseURL, cfg.DatabaseUser, cfg.DatabasePassword))
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	feeRates, err := store.ParseFeeRates(cfg.Fees.ExciseRate, cfg.Fees.VATRate)
	if err != nil {
		log.Fatalf("invalid fee configuration: %v", err)
	}
	repository := store.NewPostgres(db, cfg.EncryptionSecretKey, feeRates)
	if err := repository.EnsureSchema(ctx); err != nil {
		log.Fatalf("ensure database schema: %v", err)
	}
	if err := repository.EncryptExistingUserPII(ctx); err != nil {
		log.Fatalf("encrypt existing user data: %v", err)
	}
	inactiveCount, err := repository.MarkInactiveAccounts(ctx)
	if err != nil {
		log.Fatalf("mark inactive accounts: %v", err)
	}
	if inactiveCount > 0 {
		log.Printf("marked %d account(s) inactive after six months without activity", inactiveCount)
	}
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			sweepCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			count, err := repository.MarkInactiveAccounts(sweepCtx)
			cancel()
			if err != nil {
				log.Printf("mark inactive accounts: %v", err)
				continue
			}
			if count > 0 {
				log.Printf("marked %d account(s) inactive after six months without activity", count)
			}
		}
	}()

	mpesaClient := mpesa.NewClient(cfg.Mpesa, nil, "")
	emailSender := email.NewResendClient(cfg.Providers.Resend, nil)
	smsSender := sms.NewAfricaTalkingClient(cfg.Providers.AfricaTalking, nil)
	api := httpapi.NewWithUserIdentityProviders(
		repository,
		cfg.JWTSecret,
		time.Duration(cfg.JWTExpiration)*time.Millisecond,
		mpesaClient,
		cfg.BankCollection,
		emailSender,
		smsSender,
		cfg.BusinessWebURL,
		httpapi.UserIdentityOptions{
			SmileIdentity:       identity.NewSmileClient(cfg.Providers.SmileIdentity, nil),
			EncryptionSecretKey: cfg.EncryptionSecretKey,
			CheckoutDomain:      cfg.CheckoutDomain,
			PaystackPublicKey:   cfg.Providers.Paystack.PublicKey,
		},
	)
	api.SetRefreshLifetime(time.Duration(cfg.JWTRefreshExpiration) * time.Millisecond)
	api.ConfigurePaymentWebhookSecrets(cfg.Mpesa.WebhookSecret, cfg.Providers.Flutterwave.WebhookSecret)
	api.ConfigureCardPaymentServices(
		card.NewPaystackClient(cfg.Providers.Paystack, nil),
		card.NewStripeClient(cfg.Providers.Stripe, nil),
	)
	api.ConfigurePaymentRailServices(
		flutterwave.NewClient(cfg.Providers.Flutterwave, nil),
		cex.NewService(repository, cfg.EncryptionSecretKey, cfg.CEX, nil),
		cfg.Providers.Flutterwave.CallbackURL,
	)
	api.ConfigureCryptoOperations(cfg.Providers.Crypto, cfg.CEX)
	api.ConfigureRouting(
		cfg.RoutingHomeCountry, cfg.RoutingSandbox, cfg.AppName,
		cfg.Fees.ExciseRate, cfg.Fees.VATRate,
	)
	api.ConfigureMarketRates(cfg.Providers.ExchangeRate)
	handler := api.Handler()
	addr := cfg.Address + ":" + cfg.Port
	log.Printf("nylepay (go) listening on %s", addr)
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func postgresURL(rawURL, username, password string) string {
	rawURL = strings.TrimPrefix(rawURL, "jdbc:")
	parsed, err := url.Parse(rawURL)
	if err != nil {
		log.Fatalf("invalid database URL: %v", err)
	}
	if parsed.User == nil && username != "" {
		parsed.User = url.UserPassword(username, password)
	}
	if parsed.Scheme == "postgresql" {
		parsed.Scheme = "postgres"
	}
	if parsed.Scheme != "postgres" {
		log.Fatalf("unsupported database URL scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Path == "" {
		log.Fatal("invalid PostgreSQL database URL")
	}
	return parsed.String()
}
