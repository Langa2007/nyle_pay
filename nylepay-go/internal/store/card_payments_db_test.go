package store

import (
	"context"
	"database/sql"
	"testing"

	"github.com/shopspring/decimal"
)

func TestCardDepositCreatesPendingProviderTransaction(t *testing.T) {
	script := &localPaymentScript{transactionID: 601}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	transaction, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").CreatePendingCardDeposit(context.Background(), CardPaymentIntent{
		UserID: 7, Provider: "PAYSTACK", Amount: decimal.RequireFromString("25.50"),
		Currency: "KES", ExternalID: "NPY-PS-123",
	})
	if err != nil {
		t.Fatal(err)
	}
	if transaction.ID != 601 || transaction.UserID != 7 || transaction.Type != "DEPOSIT" ||
		transaction.Provider != "PAYSTACK" || transaction.Status != "PENDING" ||
		transaction.ExternalID != "NPY-PS-123" ||
		!transaction.Amount.Equal(decimal.RequireFromString("25.50")) {
		t.Fatalf("pending card transaction=%+v", transaction)
	}
}

func TestPaystackPaymentSuccessCreditsWalletExactlyOnce(t *testing.T) {
	script := &localPaymentScript{
		accountStatus: "ACTIVE", balance: "4", transactionID: 602, userID: 7,
		amount: "25", status: "PENDING", externalID: "NPY-PS-456", provider: "PAYSTACK",
		transactionType: "DEPOSIT", currency: "KES",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()
	postgres := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long")

	processed, err := postgres.ProcessPaystackPaymentSuccess(
		context.Background(), "NPY-PS-456", decimal.RequireFromString("25.5"),
	)
	if err != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, err)
	}
	processed, err = postgres.ProcessPaystackPaymentSuccess(
		context.Background(), "NPY-PS-456", decimal.RequireFromString("25.5"),
	)
	if err != nil || processed {
		t.Fatalf("duplicate processed=%t err=%v", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "29.5" || script.status != "COMPLETED" ||
		script.balanceWrites != 1 || script.transactionUpdates != 1 || script.commits != 2 {
		t.Fatalf("balance=%s status=%s balanceWrites=%d updates=%d commits=%d",
			script.balance, script.status, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}

func TestStripePaymentSuccessUsesWebhookCurrencyAndMinorUnits(t *testing.T) {
	script := &localPaymentScript{
		accountStatus: "ACTIVE", balance: "1", transactionID: 603, userID: 7,
		amount: "12.99", status: "PENDING", externalID: "pi_789", provider: "STRIPE",
		transactionType: "DEPOSIT", currency: "USD",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	processed, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ProcessStripePaymentSuccess(
		context.Background(), "pi_789", 1299, "usd",
	)
	if err != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "13.99" || script.status != "COMPLETED" ||
		script.balanceWrites != 1 || script.transactionUpdates != 1 || script.commits != 1 {
		t.Fatalf("balance=%s status=%s balanceWrites=%d updates=%d commits=%d",
			script.balance, script.status, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}
