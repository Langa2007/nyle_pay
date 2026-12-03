package store

import (
	"context"
	"database/sql"
	"strings"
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
		amount: "25.5", status: "PENDING", externalID: "NPY-PS-456", provider: "PAYSTACK",
		transactionType: "DEPOSIT", currency: "KES",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()
	postgres := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long")

	processed, err := postgres.ProcessPaystackPaymentSuccess(
		context.Background(), "NPY-PS-456", decimal.RequireFromString("25.5"), "KES",
	)
	if err != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, err)
	}
	processed, err = postgres.ProcessPaystackPaymentSuccess(
		context.Background(), "NPY-PS-456", decimal.RequireFromString("25.5"), "KES",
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

func TestCardPaymentMismatchRequiresReviewWithoutCredit(t *testing.T) {
	tests := []struct {
		name             string
		provider         string
		expectedCurrency string
		expectedAmount   string
		receivedCurrency string
		receivedAmount   string
	}{
		{
			name: "Paystack amount mismatch", provider: "PAYSTACK",
			expectedCurrency: "KES", expectedAmount: "25",
			receivedCurrency: "KES", receivedAmount: "25.01",
		},
		{
			name: "Paystack currency mismatch", provider: "PAYSTACK",
			expectedCurrency: "KES", expectedAmount: "25",
			receivedCurrency: "USD", receivedAmount: "25",
		},
		{
			name: "Stripe amount mismatch", provider: "STRIPE",
			expectedCurrency: "USD", expectedAmount: "25",
			receivedCurrency: "USD", receivedAmount: "24.99",
		},
		{
			name: "Stripe currency mismatch", provider: "STRIPE",
			expectedCurrency: "USD", expectedAmount: "25",
			receivedCurrency: "EUR", receivedAmount: "25",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			script := &localPaymentScript{
				accountStatus: "ACTIVE", balance: "4", transactionID: 604, userID: 7,
				amount: test.expectedAmount, status: "PENDING", externalID: "card-review",
				provider: test.provider, transactionType: "DEPOSIT", currency: test.expectedCurrency,
			}
			db := sql.OpenDB(localPaymentConnector{script: script})
			db.SetMaxOpenConns(1)
			defer db.Close()
			postgres := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long")

			receivedAmount := decimal.RequireFromString(test.receivedAmount)
			var processed bool
			var err error
			if test.provider == "PAYSTACK" {
				processed, err = postgres.ProcessPaystackPaymentSuccess(
					context.Background(), "card-review", receivedAmount, test.receivedCurrency,
				)
			} else {
				amountCents := receivedAmount.Mul(decimal.NewFromInt(100)).IntPart()
				processed, err = postgres.ProcessStripePaymentSuccess(
					context.Background(), "card-review", amountCents, test.receivedCurrency,
				)
			}
			if err != nil || !processed {
				t.Fatalf("processed=%t err=%v", processed, err)
			}
			script.mu.Lock()
			if script.status != "PENDING_REVIEW" || script.balance != "4" ||
				script.balanceWrites != 0 || !strings.Contains(script.metadata, `"reviewRequired":true`) {
				script.mu.Unlock()
				t.Fatalf("status=%s balance=%s writes=%d metadata=%s",
					script.status, script.balance, script.balanceWrites, script.metadata)
			}
			script.mu.Unlock()

			var replayed bool
			if test.provider == "PAYSTACK" {
				replayed, err = postgres.ProcessPaystackPaymentSuccess(
					context.Background(), "card-review",
					decimal.RequireFromString(test.expectedAmount), test.expectedCurrency,
				)
			} else {
				expectedCents := decimal.RequireFromString(test.expectedAmount).
					Mul(decimal.NewFromInt(100)).IntPart()
				replayed, err = postgres.ProcessStripePaymentSuccess(
					context.Background(), "card-review", expectedCents, test.expectedCurrency,
				)
			}
			if err != nil || replayed {
				t.Fatalf("reviewed event was automatically reprocessed: processed=%t err=%v", replayed, err)
			}
			script.mu.Lock()
			defer script.mu.Unlock()
			if script.balance != "4" || script.balanceWrites != 0 {
				t.Fatalf("review replay credited wallet: balance=%s writes=%d", script.balance, script.balanceWrites)
			}
		})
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

func TestMpesaAmountMismatchRequiresReviewWithoutCredit(t *testing.T) {
	script := &localPaymentScript{
		accountStatus: "ACTIVE", balance: "4", transactionID: 605, userID: 7,
		amount: "25", status: "PENDING", externalID: "mpesa-review", provider: "MPESA",
		transactionType: "DEPOSIT", currency: "KSH",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()
	postgres := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long")

	processed, err := postgres.SettleMpesaCallback(
		context.Background(), "mpesa-review", "0", "RCP123", "254712345678",
		decimalPtr(decimal.NewFromInt(24)), map[string]any{"result": "success"},
	)
	if err != nil || !processed {
		t.Fatalf("processed=%t err=%v", processed, err)
	}
	script.mu.Lock()
	if script.status != "PENDING_REVIEW" || script.balance != "4" ||
		script.balanceWrites != 0 || !strings.Contains(script.metadata, `"amountMismatch":true`) {
		script.mu.Unlock()
		t.Fatalf("status=%s balance=%s writes=%d metadata=%s",
			script.status, script.balance, script.balanceWrites, script.metadata)
	}
	script.mu.Unlock()

	processed, err = postgres.SettleMpesaCallback(
		context.Background(), "mpesa-review", "0", "RCP123", "254712345678",
		decimalPtr(decimal.NewFromInt(25)), map[string]any{"result": "success"},
	)
	if err != nil || processed {
		t.Fatalf("mismatched transaction was automatically reprocessed: processed=%t err=%v", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "4" || script.balanceWrites != 0 {
		t.Fatalf("review replay credited wallet: balance=%s writes=%d", script.balance, script.balanceWrites)
	}
}

func decimalPtr(amount decimal.Decimal) *decimal.Decimal {
	return &amount
}
