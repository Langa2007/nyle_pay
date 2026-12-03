package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

type bankDepositConnector struct {
	script *bankDepositScript
}

func (c bankDepositConnector) Connect(context.Context) (driver.Conn, error) {
	return &bankDepositConn{script: c.script}, nil
}

func (bankDepositConnector) Driver() driver.Driver {
	return bankDepositDriver{}
}

type bankDepositDriver struct{}

func (bankDepositDriver) Open(string) (driver.Conn, error) {
	return nil, fmt.Errorf("use Connector")
}

type bankDepositConn struct {
	script *bankDepositScript
}

func (c *bankDepositConn) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("prepared statements are not supported")
}

func (*bankDepositConn) Close() error {
	return nil
}

func (*bankDepositConn) Begin() (driver.Tx, error) {
	return nil, fmt.Errorf("transactions are not expected")
}

func (c *bankDepositConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.script.mu.Lock()
	defer c.script.mu.Unlock()
	c.script.queries = append(c.script.queries, query)
	c.script.args = append(c.script.args, append([]driver.NamedValue(nil), args...))

	if strings.Contains(query, "SELECT EXISTS(SELECT 1 FROM users") {
		return &bankDepositRows{columns: []string{"exists"}, values: []driver.Value{true}}, nil
	}
	if strings.Contains(query, "INSERT INTO transactions") {
		if len(args) != 6 {
			return nil, fmt.Errorf("expected 6 transaction parameters, got %d", len(args))
		}
		now := time.Now()
		return &bankDepositRows{
			columns: []string{
				"id", "user_id", "type", "provider", "amount", "currency", "status",
				"timestamp", "updated_at", "external_id", "metadata", "transaction_code",
				"source_rail", "destination_rail", "route_group",
			},
			values: []driver.Value{
				int64(77), args[0].Value, "DEPOSIT", "BANK", args[1].Value, args[2].Value,
				"PENDING", now, now, args[3].Value, args[5].Value, args[4].Value, "", "", "",
			},
		}, nil
	}
	return nil, fmt.Errorf("unexpected query: %s", query)
}

type bankDepositRows struct {
	columns []string
	values  []driver.Value
	done    bool
}

func (r *bankDepositRows) Columns() []string {
	return r.columns
}

func (*bankDepositRows) Close() error {
	return nil
}

func (r *bankDepositRows) Next(destination []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(destination, r.values)
	return nil
}

type bankDepositScript struct {
	mu      sync.Mutex
	queries []string
	args    [][]driver.NamedValue
}

func TestCreatePendingBankDepositPersistsNormalizedIntent(t *testing.T) {
	tests := []struct {
		name       string
		requestRef string
		wantRef    string
	}{
		{name: "requested reference", requestRef: " custom-123 ", wantRef: "CUSTOM-123"},
		{name: "generated reference", wantRef: "BNK_DEP_7_"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			script := &bankDepositScript{}
			db := sql.OpenDB(bankDepositConnector{script: script})
			defer db.Close()

			transaction, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").CreatePendingBankDeposit(context.Background(), BankDepositIntent{
				UserID:             7,
				Amount:             decimal.RequireFromString("125.50"),
				Currency:           "kes",
				BankCode:           " ab12 ",
				BankName:           " Origin Bank ",
				AccountNumber:      " 00-12 aB ",
				AccountName:        " Alice User ",
				Country:            " us ",
				RequestedReference: test.requestRef,
			})
			if err != nil {
				t.Fatal(err)
			}
			if transaction.ID != 77 || transaction.UserID != 7 || transaction.Type != "DEPOSIT" ||
				transaction.Provider != "BANK" || transaction.Currency != "KSH" ||
				transaction.Status != "PENDING" ||
				!transaction.Amount.Equal(decimal.RequireFromString("125.50")) ||
				!strings.HasPrefix(transaction.TransactionCode, "BK2NP-") {
				t.Fatalf("unexpected persisted transaction: %#v", transaction)
			}
			if test.requestRef != "" {
				if transaction.ExternalID != test.wantRef {
					t.Fatalf("reference = %q, want %q", transaction.ExternalID, test.wantRef)
				}
			} else if !strings.HasPrefix(transaction.ExternalID, test.wantRef) {
				t.Fatalf("generated reference = %q, want prefix %q", transaction.ExternalID, test.wantRef)
			}

			var metadata map[string]any
			if err := json.Unmarshal([]byte(transaction.Metadata), &metadata); err != nil {
				t.Fatal(err)
			}
			expectedMetadata := map[string]string{
				"sourceBankCode":      "AB12",
				"sourceBankName":      "Origin Bank",
				"sourceAccountNumber": "0012aB",
				"sourceAccountName":   "Alice User",
				"country":             "US",
				"flow":                "BANK_TO_WALLET",
				"collectionReference": transaction.ExternalID,
			}
			for key, expected := range expectedMetadata {
				if metadata[key] != expected {
					t.Errorf("metadata[%q] = %#v, want %q", key, metadata[key], expected)
				}
			}

			script.mu.Lock()
			defer script.mu.Unlock()
			if len(script.queries) != 2 || !strings.Contains(script.queries[1], "INSERT INTO transactions") ||
				!strings.Contains(script.queries[1], "status, external_id, transaction_code, metadata") {
				t.Fatalf("unexpected persistence queries: %#v", script.queries)
			}
			insertArgs := script.args[1]
			if insertArgs[0].Value != int64(7) || insertArgs[1].Value != "125.5" ||
				insertArgs[2].Value != "KSH" || insertArgs[3].Value != transaction.ExternalID {
				t.Fatalf("unexpected insert parameters: %#v", insertArgs)
			}
		})
	}
}

func TestMpesaWithdrawalFeeBreakdownMatchesConfiguredPolicy(t *testing.T) {
	tests := []struct {
		amount  string
		baseFee string
		excise  string
		vat     string
		fee     string
	}{
		{amount: "100", baseFee: "0", excise: "0", vat: "0", fee: "0"},
		{amount: "100.01", baseFee: "5", excise: "0.75", vat: "0", fee: "5.75"},
		{amount: "500.01", baseFee: "8", excise: "1.2", vat: "0", fee: "9.2"},
		{amount: "35000", baseFee: "35", excise: "5.25", vat: "0", fee: "40.25"},
		{amount: "150000.01", baseFee: "70", excise: "10.5", vat: "0", fee: "80.5"},
	}
	for _, test := range tests {
		fee, baseFee, excise, vat := mpesaWithdrawalFeeBreakdown(
			decimal.RequireFromString(test.amount), DefaultFeeRates())
		if !baseFee.Equal(decimal.RequireFromString(test.baseFee)) ||
			!excise.Equal(decimal.RequireFromString(test.excise)) ||
			!vat.Equal(decimal.RequireFromString(test.vat)) ||
			!fee.Equal(decimal.RequireFromString(test.fee)) {
			t.Errorf("amount %s: got base=%s excise=%s vat=%s fee=%s",
				test.amount, baseFee, excise, vat, fee)
		}
	}

	customRates, err := ParseFeeRates("10", "5")
	if err != nil {
		t.Fatal(err)
	}
	fee, baseFee, excise, vat := mpesaWithdrawalFeeBreakdown(decimal.NewFromInt(250), customRates)
	if !baseFee.Equal(decimal.NewFromInt(5)) || !excise.Equal(decimal.RequireFromString("0.5")) ||
		!vat.Equal(decimal.RequireFromString("0.25")) || !fee.Equal(decimal.RequireFromString("5.75")) {
		t.Fatalf("configured rates did not apply: base=%s excise=%s vat=%s fee=%s", baseFee, excise, vat, fee)
	}
	if _, err := ParseFeeRates("-1", "0"); err == nil {
		t.Fatal("negative excise rate was accepted")
	}
}
