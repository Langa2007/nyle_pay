package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
)

func TestRouteReferenceIsStableAndRequestBound(t *testing.T) {
	input := WalletRouteInput{
		UserID: 42, RecipientUserID: 77,
		SourceRail: "NYLEPAY_WALLET", DestinationRail: "NYLEPAY_WALLET",
		SourceAsset: "KSH", DestinationAsset: "KSH",
		Amount: decimal.NewFromInt(250), Purpose: "invoice", IdempotencyKey: "client-retry-key",
	}
	reference, requestHash, keyHash, err := routeReference(input)
	if err != nil {
		t.Fatal(err)
	}
	retryReference, retryRequestHash, retryKeyHash, err := routeReference(input)
	if err != nil {
		t.Fatal(err)
	}
	if reference != retryReference || requestHash != retryRequestHash || keyHash != retryKeyHash {
		t.Fatal("same route idempotency key did not produce stable identifiers")
	}
	if strings.Contains(reference, input.IdempotencyKey) || strings.Contains(keyHash, input.IdempotencyKey) {
		t.Fatal("raw idempotency key was persisted in the route reference")
	}

	input.Amount = decimal.NewFromInt(251)
	changedReference, changedRequestHash, changedKeyHash, err := routeReference(input)
	if err != nil {
		t.Fatal(err)
	}
	if changedReference != reference || changedKeyHash != keyHash || changedRequestHash == requestHash {
		t.Fatal("same key with a changed request was not distinguishable")
	}
}

func TestRouteReferenceWithoutClientKeyIsUnique(t *testing.T) {
	input := WalletRouteInput{UserID: 42, IdempotencyKey: ""}
	first, _, _, err := routeReference(input)
	if err != nil {
		t.Fatal(err)
	}
	second, _, _, err := routeReference(input)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("route executions without client keys should have unique references")
	}
}

func TestExecuteWalletConversionIsAtomicAndIdempotent(t *testing.T) {
	script := &routeStoreScript{
		wallets:  map[int64]int64{42: 1},
		statuses: map[int64]string{42: "ACTIVE"},
		balances: map[string]decimal.Decimal{
			"1:USDT": decimal.NewFromInt(10),
			"1:ETH":  decimal.Zero,
		},
		transactions: make(map[string]models.Transaction),
	}
	db := sql.OpenDB(routeStoreConnector{script: script})
	defer db.Close()
	backend := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long", FeeRates{})
	input := WalletRouteInput{
		UserID: 42, SourceRail: "NYLEPAY_WALLET", DestinationRail: "NYLEPAY_WALLET",
		SourceAsset: "USDT", DestinationAsset: "ETH",
		Amount: decimal.NewFromInt(10), Rate: decimal.NewFromInt(10),
		IdempotencyKey: "conversion-request",
		Quote:          map[string]any{"fxRate": decimal.NewFromInt(10)},
	}
	transaction, err := backend.ExecuteWalletRoute(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if transaction.Type != "CONVERSION" || transaction.Status != "COMPLETED" ||
		transaction.TransactionCode == "" {
		t.Fatalf("conversion transaction = %+v", transaction)
	}
	if !script.balances["1:USDT"].IsZero() ||
		!script.balances["1:ETH"].Equal(decimal.RequireFromString("99")) {
		t.Fatalf("conversion balances = %+v", script.balances)
	}
	if len(script.transactions) != 1 || script.feeTransactions != 1 || script.balanceWrites != 2 {
		t.Fatalf("first conversion writes: transactions=%d fees=%d balances=%d",
			len(script.transactions), script.feeTransactions, script.balanceWrites)
	}

	retry, err := backend.ExecuteWalletRoute(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID != transaction.ID || retry.TransactionCode != transaction.TransactionCode ||
		script.balanceWrites != 2 || len(script.transactions) != 1 {
		t.Fatalf("retry was not idempotent: first=%+v retry=%+v writes=%d",
			transaction, retry, script.balanceWrites)
	}

	input.Amount = decimal.NewFromInt(9)
	if _, err := backend.ExecuteWalletRoute(context.Background(), input); !errors.Is(err, ErrRouteIdempotencyConflict) {
		t.Fatalf("reused key with changed request returned %v, want idempotency conflict", err)
	}
	if script.balanceWrites != 2 || !script.balances["1:ETH"].Equal(decimal.RequireFromString("99")) {
		t.Fatalf("conflicting retry changed balances: %+v", script.balances)
	}
}

func TestExecuteWalletTransferChargesQuotedFeeAndIsIdempotent(t *testing.T) {
	script := &routeStoreScript{
		wallets:  map[int64]int64{42: 1, 77: 2},
		statuses: map[int64]string{42: "ACTIVE"},
		balances: map[string]decimal.Decimal{
			"1:KSH": decimal.NewFromInt(100000),
			"2:KSH": decimal.Zero,
		},
		transactions: make(map[string]models.Transaction),
	}
	db := sql.OpenDB(routeStoreConnector{script: script})
	defer db.Close()
	backend := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long", FeeRates{})
	input := WalletRouteInput{
		UserID: 42, RecipientUserID: 77,
		SourceRail: "NYLEPAY_WALLET", DestinationRail: "NYLEPAY_WALLET",
		SourceAsset: "KSH", DestinationAsset: "KSH",
		Amount: decimal.NewFromInt(60000), CustomerFee: decimal.RequireFromString("11.5"),
		IdempotencyKey: "wallet-transfer",
	}
	transaction, err := backend.ExecuteWalletRoute(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if transaction.Type != "TRANSFER_OUT" ||
		!transaction.Amount.Equal(decimal.NewFromInt(-60000)) ||
		!script.balances["1:KSH"].Equal(decimal.RequireFromString("39988.5")) ||
		!script.balances["2:KSH"].Equal(decimal.NewFromInt(60000)) ||
		script.feeTransactions != 1 || script.recipientTransactions != 1 {
		t.Fatalf("transfer result=%+v balances=%+v fees=%d recipients=%d",
			transaction, script.balances, script.feeTransactions, script.recipientTransactions)
	}
	if _, err := backend.ExecuteWalletRoute(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if script.balanceWrites != 2 || len(script.transactions) != 1 ||
		script.feeTransactions != 1 || script.recipientTransactions != 1 {
		t.Fatalf("transfer retry duplicated effects: balances=%d tx=%d fees=%d recipients=%d",
			script.balanceWrites, len(script.transactions), script.feeTransactions, script.recipientTransactions)
	}
}

type routeStoreConnector struct {
	script *routeStoreScript
}

func (c routeStoreConnector) Connect(context.Context) (driver.Conn, error) {
	return &routeStoreConn{script: c.script}, nil
}

func (routeStoreConnector) Driver() driver.Driver {
	return routeStoreDriver{}
}

type routeStoreDriver struct{}

func (routeStoreDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use Connector")
}

type routeStoreConn struct {
	script *routeStoreScript
}

func (c *routeStoreConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements are not supported")
}

func (*routeStoreConn) Close() error {
	return nil
}

func (*routeStoreConn) Begin() (driver.Tx, error) {
	return nil, errors.New("use BeginTx")
}

func (c *routeStoreConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return routeStoreTx{}, nil
}

func (c *routeStoreConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.script.mu.Lock()
	defer c.script.mu.Unlock()
	switch {
	case strings.Contains(query, "SELECT id FROM wallets"):
		userID := args[0].Value.(int64)
		walletID, ok := c.script.wallets[userID]
		if !ok {
			return &routeStoreRows{}, nil
		}
		return routeStoreSingleRow([]string{"id"}, walletID), nil
	case strings.Contains(query, "SELECT account_status FROM users"):
		userID := args[0].Value.(int64)
		status, ok := c.script.statuses[userID]
		if !ok {
			return &routeStoreRows{}, nil
		}
		return routeStoreSingleRow([]string{"account_status"}, status), nil
	case strings.Contains(query, "FROM transactions WHERE user_id = $1 AND external_id = $2"):
		userID, externalID := args[0].Value.(int64), args[1].Value.(string)
		transaction, ok := c.script.transactions[externalID]
		if !ok || transaction.UserID != userID {
			return &routeStoreRows{}, nil
		}
		var updatedAt any
		if transaction.UpdatedAt != nil {
			updatedAt = *transaction.UpdatedAt
		}
		return routeStoreSingleRow(transactionColumnsList(),
			transaction.ID, transaction.UserID, transaction.Type, transaction.Provider,
			transaction.Amount.String(), transaction.Currency, transaction.Status,
			transaction.Timestamp, updatedAt, transaction.ExternalID,
			transaction.Metadata, transaction.TransactionCode, transaction.SourceRail,
			transaction.DestinationRail, transaction.RouteGroup), nil
	case strings.Contains(query, "SELECT amount FROM wallet_balances"):
		walletID, currency := args[0].Value.(int64), args[1].Value.(string)
		amount, ok := c.script.balances[fmt.Sprintf("%d:%s", walletID, currency)]
		if !ok {
			return &routeStoreRows{}, nil
		}
		return routeStoreSingleRow([]string{"amount"}, amount.String()), nil
	case strings.Contains(query, "INSERT INTO transactions") && strings.Contains(query, "RETURNING"):
		transaction := models.Transaction{
			ID: int64(len(c.script.transactions) + 1), UserID: args[0].Value.(int64),
			Type: args[1].Value.(string), Provider: args[2].Value.(string),
			Amount:   decimal.RequireFromString(args[3].Value.(string)),
			Currency: args[4].Value.(string), Status: "COMPLETED",
			Timestamp: time.Now(), ExternalID: args[5].Value.(string),
			TransactionCode: args[6].Value.(string), Metadata: args[7].Value.(string),
			SourceRail: args[8].Value.(string), DestinationRail: args[9].Value.(string),
			RouteGroup: args[10].Value.(string),
		}
		c.script.transactions[transaction.ExternalID] = transaction
		return routeStoreSingleRow(transactionColumnsList(),
			transaction.ID, transaction.UserID, transaction.Type, transaction.Provider,
			transaction.Amount.String(), transaction.Currency, transaction.Status,
			transaction.Timestamp, transaction.Timestamp, transaction.ExternalID,
			transaction.Metadata, transaction.TransactionCode, transaction.SourceRail,
			transaction.DestinationRail, transaction.RouteGroup), nil
	default:
		return nil, fmt.Errorf("unexpected route query: %s", query)
	}
}

func (c *routeStoreConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.script.mu.Lock()
	defer c.script.mu.Unlock()
	switch {
	case strings.Contains(query, "INSERT INTO wallet_balances"):
		walletID, currency := args[0].Value.(int64), args[1].Value.(string)
		c.script.balances[fmt.Sprintf("%d:%s", walletID, currency)] =
			decimal.RequireFromString(args[2].Value.(string))
		c.script.balanceWrites++
	case strings.Contains(query, "INSERT INTO transactions") && strings.Contains(query, "'FEE'"):
		c.script.feeTransactions++
	case strings.Contains(query, "INSERT INTO transactions") && strings.Contains(query, "'TRANSFER_IN'"):
		c.script.recipientTransactions++
	default:
		return nil, fmt.Errorf("unexpected route exec: %s", query)
	}
	return driver.RowsAffected(1), nil
}

type routeStoreTx struct{}

func (routeStoreTx) Commit() error {
	return nil
}

func (routeStoreTx) Rollback() error {
	return nil
}

type routeStoreRows struct {
	columns []string
	values  []driver.Value
	done    bool
}

func routeStoreSingleRow(columns []string, values ...any) *routeStoreRows {
	row := &routeStoreRows{columns: columns, values: make([]driver.Value, len(values))}
	for index, value := range values {
		row.values[index] = value
	}
	return row
}

func transactionColumnsList() []string {
	return []string{
		"id", "user_id", "type", "provider", "amount", "currency", "status",
		"timestamp", "updated_at", "external_id", "metadata", "transaction_code",
		"source_rail", "destination_rail", "route_group",
	}
}

func (r routeStoreRows) Columns() []string {
	return r.columns
}

func (r *routeStoreRows) Close() error {
	return nil
}

func (r *routeStoreRows) Next(destination []driver.Value) error {
	if r.done || len(r.values) == 0 {
		return io.EOF
	}
	r.done = true
	copy(destination, r.values)
	return nil
}

type routeStoreScript struct {
	mu                    sync.Mutex
	wallets               map[int64]int64
	statuses              map[int64]string
	balances              map[string]decimal.Decimal
	transactions          map[string]models.Transaction
	balanceWrites         int
	feeTransactions       int
	recipientTransactions int
}
