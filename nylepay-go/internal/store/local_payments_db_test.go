package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

type localPaymentConnector struct {
	script *localPaymentScript
}

func (c localPaymentConnector) Connect(context.Context) (driver.Conn, error) {
	return &localPaymentConn{script: c.script}, nil
}

func (c localPaymentConnector) Driver() driver.Driver {
	return localPaymentDriver{}
}

type localPaymentDriver struct{}

func (localPaymentDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use Connector")
}

type localPaymentConn struct {
	script *localPaymentScript
}

func (c *localPaymentConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements are not supported")
}

func (*localPaymentConn) Close() error {
	return nil
}

func (*localPaymentConn) Begin() (driver.Tx, error) {
	return nil, errors.New("use BeginTx")
}

func (c *localPaymentConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &localPaymentTx{script: c.script}, nil
}

func (c *localPaymentConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.script.mu.Lock()
	defer c.script.mu.Unlock()
	switch {
	case strings.Contains(query, "SELECT account_status, kyc_status, created_at FROM users"):
		return localPaymentResult([]string{"account_status", "kyc_status", "created_at"},
			c.script.accountStatus, c.script.kycStatus, c.script.createdAt), nil
	case strings.Contains(query, "SUM(ABS(amount)) FILTER"):
		return localPaymentResult([]string{"monthly_total", "daily_total"},
			c.script.monthlyTotal, c.script.dailyTotal), nil
	case strings.Contains(query, "COUNT(*) FILTER"):
		return localPaymentResult([]string{"hourly_count", "rapid_count"},
			c.script.hourlyCount, c.script.rapidCount), nil
	case strings.Contains(query, "SELECT EXISTS(SELECT 1 FROM users"):
		return localPaymentResult([]string{"exists"}, true), nil
	case strings.Contains(query, "SELECT id FROM wallets"):
		return localPaymentResult([]string{"id"}, int64(11)), nil
	case strings.Contains(query, "SELECT amount FROM wallet_balances"):
		return localPaymentResult([]string{"amount"}, c.script.balance), nil
	case strings.Contains(query, "INSERT INTO transactions"):
		if strings.Contains(query, "'DEPOSIT'") {
			return localPaymentResult(transactionResultColumns, cardPaymentTransactionValues(args)...), nil
		}
		return localPaymentResult(transactionResultColumns, localPaymentTransactionValues(args)...), nil
	case strings.Contains(query, "WHERE type = 'LOCAL_PAYMENT'"):
		return localPaymentResult(transactionResultColumns, c.script.transactionValues()...), nil
	case strings.Contains(query, "FROM transactions") && strings.Contains(query, "external_id = $1 FOR UPDATE"):
		return localPaymentResult(transactionResultColumns, c.script.transactionValues()...), nil
	case strings.Contains(query, "FROM transactions WHERE id = $1 FOR UPDATE"):
		return localPaymentResult(transactionResultColumns, c.script.transactionValues()...), nil
	default:
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
}

func (c *localPaymentConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.script.mu.Lock()
	defer c.script.mu.Unlock()
	switch {
	case strings.Contains(query, "UPDATE transactions SET status = 'PENDING_REVIEW'"):
		c.script.status = "PENDING_REVIEW"
		c.script.metadata = driverValueString(args[1].Value)
		c.script.transactionUpdates++
		return driver.RowsAffected(1), nil
	case strings.Contains(query, "INSERT INTO wallet_balances"):
		c.script.balance = driverValueString(args[2].Value)
		c.script.balanceWrites++
		return driver.RowsAffected(1), nil
	case strings.Contains(query, "UPDATE transactions SET status"):
		if len(args) == 3 {
			c.script.status = driverValueString(args[1].Value)
			c.script.metadata = driverValueString(args[2].Value)
		} else if strings.Contains(query, "status = 'FAILED'") {
			c.script.status = "FAILED"
			c.script.metadata = driverValueString(args[1].Value)
		} else if strings.Contains(query, "status = 'COMPLETED'") {
			c.script.status = "COMPLETED"
		} else {
			c.script.status = driverValueString(args[1].Value)
		}
		c.script.transactionUpdates++
		return driver.RowsAffected(1), nil
	default:
		return nil, fmt.Errorf("unexpected exec: %s", query)
	}
}

type localPaymentTx struct {
	script *localPaymentScript
}

func (tx *localPaymentTx) Commit() error {
	tx.script.mu.Lock()
	defer tx.script.mu.Unlock()
	tx.script.commits++
	return nil
}

func (tx *localPaymentTx) Rollback() error {
	tx.script.mu.Lock()
	defer tx.script.mu.Unlock()
	tx.script.rollbacks++
	return nil
}

type localPaymentScript struct {
	mu                 sync.Mutex
	accountStatus      string
	kycStatus          string
	createdAt          time.Time
	monthlyTotal       string
	dailyTotal         string
	hourlyCount        int64
	rapidCount         int64
	balance            string
	balanceWrites      int
	commits            int
	rollbacks          int
	transactionID      int64
	userID             int64
	amount             string
	status             string
	externalID         string
	metadata           string
	transactionCode    string
	provider           string
	destinationRail    string
	transactionType    string
	currency           string
	transactionUpdates int
}

func (s *localPaymentScript) transactionValues() []driver.Value {
	transactionType := s.transactionType
	if transactionType == "" {
		transactionType = "LOCAL_PAYMENT"
	}
	currency := s.currency
	if currency == "" {
		currency = "KSH"
	}
	return []driver.Value{
		s.transactionID, s.userID, transactionType, s.provider, s.amount, currency,
		s.status, time.Now(), time.Now(), s.externalID, s.metadata, s.transactionCode,
		"NYLEPAY_WALLET", s.destinationRail, "",
	}
}

func cardPaymentTransactionValues(args []driver.NamedValue) []driver.Value {
	now := time.Now()
	return []driver.Value{
		int64(601), args[0].Value, "DEPOSIT", args[1].Value, args[2].Value, args[3].Value,
		"PENDING", now, now, args[4].Value, "", args[5].Value, "CARD", "", "",
	}
}

var transactionResultColumns = []string{
	"id", "user_id", "type", "provider", "amount", "currency", "status",
	"timestamp", "updated_at", "external_id", "metadata", "transaction_code",
	"source_rail", "destination_rail", "route_group",
}

func localPaymentTransactionValues(args []driver.NamedValue) []driver.Value {
	now := time.Now()
	return []driver.Value{
		int64(501), args[0].Value, "LOCAL_PAYMENT", args[1].Value, args[2].Value, "KSH",
		"PENDING", now, now, args[3].Value, args[5].Value, args[4].Value,
		"NYLEPAY_WALLET", args[6].Value, "",
	}
}

type localPaymentRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func (r *localPaymentRows) Columns() []string {
	return r.columns
}

func (*localPaymentRows) Close() error {
	return nil
}

func (r *localPaymentRows) Next(destination []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(destination, r.values[r.index])
	r.index++
	return nil
}

func localPaymentResult(columns []string, values ...driver.Value) driver.Rows {
	return &localPaymentRows{columns: columns, values: [][]driver.Value{values}}
}

func driverValueString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func TestReserveLocalMpesaPaymentDebitsAmountAndFeeAtomically(t *testing.T) {
	script := &localPaymentScript{
		accountStatus: "ACTIVE",
		kycStatus:     "VERIFIED",
		createdAt:     time.Now().AddDate(-1, 0, 0),
		monthlyTotal:  "0",
		dailyTotal:    "0",
		balance:       "1000",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	reservation, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ReserveLocalMpesaPayment(context.Background(), LocalMpesaPaymentIntent{
		UserID: 1, PaymentType: "PAYBILL", Amount: decimal.NewFromInt(101),
		Destination: "123456", AccountNumber: "INV-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if reservation.Transaction.Type != "LOCAL_PAYMENT" ||
		reservation.Transaction.Provider != "MPESA_PAYBILL" ||
		reservation.Transaction.Status != "PENDING" ||
		!reservation.Fee.Equal(decimal.RequireFromString("3.45")) {
		t.Fatalf("unexpected reservation: %#v", reservation)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "895.55" || script.balanceWrites != 1 || script.commits != 1 ||
		script.rollbacks != 0 {
		t.Fatalf("balance=%s writes=%d commits=%d rollbacks=%d",
			script.balance, script.balanceWrites, script.commits, script.rollbacks)
	}
}

func TestReserveLocalMpesaPaymentRejectsLimitAndInsufficientBalance(t *testing.T) {
	tests := []struct {
		name      string
		kycStatus string
		monthly   string
		balance   string
		daily     string
		hourly    int64
		rapid     int64
		wantErr   error
	}{
		{
			name: "unverified monthly limit", kycStatus: "PENDING",
			monthly: "69900", balance: "1000", wantErr: ErrKYCTransactionLimit,
		},
		{
			name: "hourly velocity limit", kycStatus: "VERIFIED",
			monthly: "0", daily: "0", hourly: 10, balance: "1000", wantErr: ErrFraudVelocityLimit,
		},
		{
			name: "rapid fire limit", kycStatus: "VERIFIED",
			monthly: "0", daily: "0", rapid: 3, balance: "1000", wantErr: ErrFraudRapidFire,
		},
		{
			name: "daily amount limit", kycStatus: "VERIFIED",
			monthly: "0", daily: "499950", balance: "1000", wantErr: ErrFraudDailyLimit,
		},
		{
			name: "insufficient funds", kycStatus: "VERIFIED",
			monthly: "0", balance: "100", wantErr: ErrInsufficientFunds,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dailyTotal := test.daily
			if dailyTotal == "" {
				dailyTotal = "0"
			}
			script := &localPaymentScript{
				accountStatus: "ACTIVE",
				kycStatus:     test.kycStatus,
				createdAt:     time.Now().AddDate(-1, 0, 0),
				monthlyTotal:  test.monthly,
				dailyTotal:    dailyTotal,
				hourlyCount:   test.hourly,
				rapidCount:    test.rapid,
				balance:       test.balance,
			}
			db := sql.OpenDB(localPaymentConnector{script: script})
			db.SetMaxOpenConns(1)
			defer db.Close()
			_, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ReserveLocalMpesaPayment(context.Background(), LocalMpesaPaymentIntent{
				UserID: 1, PaymentType: "PAYBILL", Amount: decimal.NewFromInt(101),
				Destination: "123456",
			})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
			script.mu.Lock()
			defer script.mu.Unlock()
			if script.balanceWrites != 0 || script.commits != 0 || script.rollbacks != 1 {
				t.Fatalf("balanceWrites=%d commits=%d rollbacks=%d",
					script.balanceWrites, script.commits, script.rollbacks)
			}
		})
	}
}

func TestSuccessfulLocalMpesaCallbackCompletesWithoutRefund(t *testing.T) {
	metadata, err := json.Marshal(map[string]any{
		"fee":              json.Number("3.45"),
		"conversationId":   "conv-success",
		"providerResponse": map[string]any{"ConversationID": "conv-success"},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := &localPaymentScript{
		accountStatus:   "ACTIVE",
		kycStatus:       "VERIFIED",
		createdAt:       time.Now().AddDate(-1, 0, 0),
		balance:         "10",
		transactionID:   502,
		userID:          1,
		amount:          "100",
		status:          "PENDING",
		externalID:      "conv-success",
		metadata:        string(metadata),
		transactionCode: "LPM-DEF12345",
		provider:        "MPESA_TILL",
		destinationRail: "TILL",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	processed, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ProcessLocalMpesaPaymentCallback(
		context.Background(), []string{"conv-success"}, false, "0", map[string]any{"ResultCode": "0"},
	)
	if err != nil || !processed {
		t.Fatalf("callback processed=%t err=%v, want processed without error", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.status != "COMPLETED" || script.balance != "10" ||
		script.balanceWrites != 0 || script.transactionUpdates != 1 || script.commits != 1 {
		t.Fatalf("status=%s balance=%s balanceWrites=%d updates=%d commits=%d",
			script.status, script.balance, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}

func TestLocalMpesaInitiationFailureRefundsAmountAndFee(t *testing.T) {
	script := localPaymentFailureScript(t, "MPESA_TILL", "initiation-1")
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	if err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").FailLocalMpesaPaymentInitiation(
		context.Background(), script.transactionID, map[string]any{"reason": "provider rejection"},
	); err != nil {
		t.Fatal(err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "113.45" || script.status != "FAILED" ||
		script.balanceWrites != 1 || script.transactionUpdates != 1 || script.commits != 1 {
		t.Fatalf("status=%s balance=%s writes=%d updates=%d commits=%d",
			script.status, script.balance, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}

func TestFailedLocalSendMoneyCallbackRefundsAmountAndFee(t *testing.T) {
	script := localPaymentFailureScript(t, "MPESA_SEND_MONEY", "send-1")
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	processed, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ProcessLocalMpesaPaymentCallback(
		context.Background(), []string{"send-1"}, false, "1", map[string]any{"ResultCode": "1"},
	)
	if err != nil || !processed {
		t.Fatalf("callback processed=%t err=%v, want processed without error", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "113.45" || script.status != "FAILED" ||
		script.balanceWrites != 1 || script.transactionUpdates != 1 || script.commits != 1 {
		t.Fatalf("status=%s balance=%s writes=%d updates=%d commits=%d",
			script.status, script.balance, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}

func TestFailedLocalMpesaCallbackRefundsOnce(t *testing.T) {
	metadata, err := json.Marshal(map[string]any{
		"fee":              json.Number("3.45"),
		"conversationId":   "conv-1",
		"providerResponse": map[string]any{"ConversationID": "conv-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := &localPaymentScript{
		accountStatus:   "ACTIVE",
		kycStatus:       "VERIFIED",
		createdAt:       time.Now().AddDate(-1, 0, 0),
		balance:         "10",
		transactionID:   501,
		userID:          1,
		amount:          "100",
		status:          "PENDING",
		externalID:      "conv-1",
		metadata:        string(metadata),
		transactionCode: "LPM-ABC12345",
		provider:        "MPESA_TILL",
		destinationRail: "TILL",
	}
	db := sql.OpenDB(localPaymentConnector{script: script})
	db.SetMaxOpenConns(1)
	defer db.Close()

	processed, err := NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ProcessLocalMpesaPaymentCallback(
		context.Background(), []string{"conv-1"}, false, "1", map[string]any{"ResultCode": "1"},
	)
	if err != nil || !processed {
		t.Fatalf("callback processed=%t err=%v, want processed without error", processed, err)
	}
	script.mu.Lock()
	if script.balance != "110" || script.status != "FAILED" ||
		script.balanceWrites != 1 || script.transactionUpdates != 1 || script.commits != 1 {
		t.Fatalf("after failure: balance=%s status=%s balanceWrites=%d updates=%d commits=%d",
			script.balance, script.status, script.balanceWrites, script.transactionUpdates, script.commits)
	}
	script.mu.Unlock()

	processed, err = NewPostgres(db, "test-encryption-key-at-least-32-bytes-long").ProcessLocalMpesaPaymentCallback(
		context.Background(), []string{"conv-1"}, false, "1", map[string]any{"ResultCode": "1"},
	)
	if err != nil || processed {
		t.Fatalf("duplicate callback processed=%t err=%v, want idempotent no-op", processed, err)
	}
	script.mu.Lock()
	defer script.mu.Unlock()
	if script.balance != "110" || script.balanceWrites != 1 || script.transactionUpdates != 1 ||
		script.commits != 2 {
		t.Fatalf("duplicate callback changed ledger: balance=%s writes=%d updates=%d commits=%d",
			script.balance, script.balanceWrites, script.transactionUpdates, script.commits)
	}
}

func localPaymentFailureScript(t *testing.T, provider, reference string) *localPaymentScript {
	t.Helper()
	metadata, err := json.Marshal(map[string]any{
		"fee":              json.Number("3.45"),
		"conversationId":   reference,
		"providerResponse": map[string]any{"ConversationID": reference},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &localPaymentScript{
		accountStatus:   "ACTIVE",
		kycStatus:       "VERIFIED",
		createdAt:       time.Now().AddDate(-1, 0, 0),
		balance:         "10",
		transactionID:   503,
		userID:          1,
		amount:          "100",
		status:          "PENDING",
		externalID:      reference,
		metadata:        string(metadata),
		transactionCode: "LPM-ABC12345",
		provider:        provider,
		destinationRail: "TILL",
	}
}
