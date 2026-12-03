package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nyle/nylepay/internal/models"
	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
)

type AdminPage[T any] struct {
	Content       []T
	TotalPages    int
	TotalElements int64
}

func (p *Postgres) RecordAdminAccess(
	ctx context.Context,
	actorID int64,
	method, path, purpose, ipAddress, userAgent string,
) error {
	return p.recordPrivilegedAccess(
		ctx, actorID, "ADMIN_ACCESS", method, path, purpose, ipAddress, userAgent,
	)
}

func (p *Postgres) RecordComplianceAccess(
	ctx context.Context,
	actorID int64,
	method, path, purpose, ipAddress, userAgent string,
) error {
	return p.recordPrivilegedAccess(
		ctx, actorID, "COMPLIANCE_ACCESS", method, path, purpose, ipAddress, userAgent,
	)
}

func (p *Postgres) recordPrivilegedAccess(
	ctx context.Context,
	actorID int64,
	eventType, method, path, purpose, ipAddress, userAgent string,
) error {
	metadata, err := json.Marshal(map[string]string{
		"method": method, "path": path, "purpose": purpose,
	})
	if err != nil {
		return fmt.Errorf("encode admin access metadata: %w", err)
	}
	_, err = p.db.ExecContext(ctx, `
INSERT INTO audit_logs (user_id, event_type, description, ip_address, user_agent, outcome, metadata)
VALUES ($1, $2, $3, $4, $5, 'REQUESTED', $6)`,
		actorID, eventType, path, ipAddress, userAgent, string(metadata))
	if err != nil {
		return fmt.Errorf("record admin access: %w", err)
	}
	return nil
}

func (p *Postgres) AdminDashboardMetrics(ctx context.Context) (map[string]any, error) {
	var totalUsers, totalTransactions, completed, pending, failed int64
	err := p.db.QueryRowContext(ctx, `
SELECT
    (SELECT COUNT(*) FROM users),
    COUNT(*),
    COUNT(*) FILTER (WHERE status = 'COMPLETED'),
    COUNT(*) FILTER (WHERE status = 'PENDING'),
    COUNT(*) FILTER (WHERE status = 'FAILED')
FROM transactions`).Scan(&totalUsers, &totalTransactions, &completed, &pending, &failed)
	if err != nil {
		return nil, err
	}

	successRate := float64(0)
	if totalTransactions > 0 {
		successRate = math.Round(float64(completed)*1000/float64(totalTransactions)) / 10
	}
	metrics := map[string]any{
		"totalUsers":            totalUsers,
		"totalTransactions":     totalTransactions,
		"completedTransactions": completed,
		"pendingTransactions":   pending,
		"failedTransactions":    failed,
		"successRate":           successRate,
		"volumeByCurrency":      map[string]decimal.Decimal{},
		"transactionTypes":      map[string]int64{},
		"dailyVolume":           []map[string]any{},
	}

	volumeByCurrency := metrics["volumeByCurrency"].(map[string]decimal.Decimal)
	rows, err := p.db.QueryContext(ctx, `
SELECT COALESCE(currency, 'UNKNOWN'), COALESCE(SUM(amount), 0)
FROM transactions
WHERE status = 'COMPLETED'
GROUP BY COALESCE(currency, 'UNKNOWN')
ORDER BY COALESCE(currency, 'UNKNOWN')`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var currency string
		var volume decimal.Decimal
		if err := rows.Scan(&currency, &volume); err != nil {
			rows.Close()
			return nil, err
		}
		volumeByCurrency[currency] = volume
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	transactionTypes := metrics["transactionTypes"].(map[string]int64)
	rows, err = p.db.QueryContext(ctx, `
SELECT COALESCE(type, 'UNKNOWN'), COUNT(*)
FROM transactions
GROUP BY COALESCE(type, 'UNKNOWN')
ORDER BY COALESCE(type, 'UNKNOWN')`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var transactionType string
		var count int64
		if err := rows.Scan(&transactionType, &count); err != nil {
			rows.Close()
			return nil, err
		}
		transactionTypes[transactionType] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	today := time.Now()
	start := time.Date(today.Year(), today.Month(), today.Day()-6, 0, 0, 0, 0, today.Location())
	end := time.Date(today.Year(), today.Month(), today.Day()+1, 0, 0, 0, 0, today.Location())
	daily := make(map[string]map[string]any, 7)
	rows, err = p.db.QueryContext(ctx, `
SELECT DATE(timestamp), COUNT(*),
       COALESCE(SUM(amount) FILTER (WHERE status = 'COMPLETED'), 0)
FROM transactions
WHERE timestamp >= $1 AND timestamp < $2
GROUP BY DATE(timestamp)`, start, end)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var day time.Time
		var count int64
		var volume decimal.Decimal
		if err := rows.Scan(&day, &count, &volume); err != nil {
			rows.Close()
			return nil, err
		}
		daily[day.Format("2006-01-02")] = map[string]any{
			"date": day.Format("2006-01-02"), "count": count, "volume": volume,
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	dailyVolume := make([]map[string]any, 0, 7)
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		key := day.Format("2006-01-02")
		if record, ok := daily[key]; ok {
			dailyVolume = append(dailyVolume, record)
		} else {
			dailyVolume = append(dailyVolume, map[string]any{
				"date": key, "count": int64(0), "volume": decimal.Zero,
			})
		}
	}
	metrics["dailyVolume"] = dailyVolume
	return metrics, nil
}

func (p *Postgres) AdminTransactions(ctx context.Context, page, size int, status string) (AdminPage[models.Transaction], error) {
	var total int64
	if err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM transactions
WHERE ($1 = '' OR status = $1)`, status).Scan(&total); err != nil {
		return AdminPage[models.Transaction]{}, err
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE ($1 = '' OR status = $1)
ORDER BY timestamp DESC
LIMIT $2 OFFSET $3`, status, size, page*size)
	if err != nil {
		return AdminPage[models.Transaction]{}, err
	}
	content := make([]models.Transaction, 0)
	for rows.Next() {
		transaction, scanErr := scanTransaction(rows)
		if scanErr != nil {
			rows.Close()
			return AdminPage[models.Transaction]{}, scanErr
		}
		content = append(content, transaction)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AdminPage[models.Transaction]{}, err
	}
	if err := rows.Close(); err != nil {
		return AdminPage[models.Transaction]{}, err
	}
	return AdminPage[models.Transaction]{
		Content: content, TotalPages: pageCount(total, size), TotalElements: total,
	}, nil
}

func (p *Postgres) AdminUserCount(ctx context.Context) (int64, error) {
	var count int64
	err := p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (p *Postgres) AdminUserDetail(ctx context.Context, userID int64) (map[string]any, error) {
	return p.AdminSearchUser(ctx, "USER_ID", strconv.FormatInt(userID, 10))
}

func (p *Postgres) AdminSearchUser(ctx context.Context, identifierType, identifier string) (map[string]any, error) {
	user, err := p.resolveAdminUser(ctx, identifierType, identifier)
	if err != nil {
		return nil, err
	}
	return adminPrivacySafeUser(user), nil
}

func (p *Postgres) resolveAdminUser(ctx context.Context, identifierType, identifier string) (models.User, error) {
	value := strings.TrimSpace(identifier)
	if value == "" {
		return models.User{}, errors.New("identifier is required")
	}
	kind := strings.ToUpper(strings.TrimSpace(identifierType))
	var query string
	var argument any
	switch kind {
	case "USER_ID", "ID":
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return models.User{}, ErrNotFound
		}
		query, argument = `SELECT `+userColumns+` FROM users WHERE id = $1`, id
	case "ACCOUNT_NUMBER":
		query, argument = `SELECT `+userColumns+` FROM users WHERE UPPER(account_number) = $1`, strings.ToUpper(value)
	case "KYC_REFERENCE", "ID_NUMBER":
		query, argument = `SELECT `+userColumns+` FROM users WHERE kyc_reference = $1`, value
	default:
		if id, err := strconv.ParseInt(value, 10, 64); err == nil {
			query, argument = `SELECT `+userColumns+` FROM users WHERE id = $1`, id
		} else if strings.HasPrefix(strings.ToUpper(value), "NPY") {
			query, argument = `SELECT `+userColumns+` FROM users WHERE UPPER(account_number) = $1`, strings.ToUpper(value)
		} else {
			query, argument = `SELECT `+userColumns+` FROM users WHERE kyc_reference = $1`, value
		}
	}
	return p.scanUser(p.db.QueryRowContext(ctx, query, argument))
}

func adminPrivacySafeUser(user models.User) map[string]any {
	var legalHold any
	if user.LegalHoldReference != "" {
		until := any("")
		if user.LegalHoldUntil != nil {
			until = *user.LegalHoldUntil
		}
		legalHold = map[string]any{
			"authority": user.LegalHoldAuthority,
			"reference": user.LegalHoldReference,
			"until":     until,
		}
	}
	return map[string]any{
		"userId":              user.ID,
		"accountStatus":       nonBlankOr(user.AccountStatus, "UNKNOWN"),
		"kycStatus":           nonBlankOr(user.KycStatus, "UNKNOWN"),
		"emailVerified":       user.EmailVerified,
		"createdAt":           user.CreatedAt,
		"accountNumberMasked": maskAdminTail(user.AccountNumber),
		"emailMasked":         maskAdminEmail(user.Email),
		"mpesaMasked":         maskAdminTail(user.MpesaNumber),
		"hasBankAccount":      strings.TrimSpace(user.BankAccountNumber) != "",
		"hasCryptoAddress":    strings.TrimSpace(user.CryptoAddress) != "",
		"legalHold":           legalHold,
	}
}

func maskAdminTail(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if len(value) > 4 {
		value = value[len(value)-4:]
	}
	return "****" + value
}

func maskAdminEmail(value string) string {
	value = strings.TrimSpace(value)
	at := strings.IndexByte(value, '@')
	if value == "" || at < 0 {
		return ""
	}
	prefix := "*"
	if at > 0 {
		prefix = value[:1] + "***"
	}
	return prefix + value[at:]
}

func nonBlankOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func pageCount(total int64, size int) int {
	if total == 0 || size <= 0 {
		return 0
	}
	return int((total + int64(size) - 1) / int64(size))
}

func (p *Postgres) AdminTransactionRecord(
	ctx context.Context,
	identifierType, identifier string,
	startDate, endDate time.Time,
	purpose, authorityReference string,
) (map[string]any, error) {
	if strings.TrimSpace(purpose) == "" {
		return nil, errors.New("purpose is required")
	}
	if endDate.Before(startDate) {
		return nil, errors.New("endDate cannot be before startDate")
	}
	user, err := p.resolveAdminUser(ctx, identifierType, identifier)
	if err != nil {
		return nil, err
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT `+transactionColumns+`
FROM transactions
WHERE user_id = $1 AND timestamp >= $2 AND timestamp < $3
ORDER BY timestamp ASC`, user.ID, startDate, endDate.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	transactions := make([]models.Transaction, 0)
	volumeByCurrency := make(map[string]decimal.Decimal)
	statusBreakdown := make(map[string]int64)
	typeBreakdown := make(map[string]int64)
	for rows.Next() {
		transaction, scanErr := scanTransaction(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		transactions = append(transactions, transaction)
		currency := nonBlankOr(transaction.Currency, "UNKNOWN")
		status := nonBlankOr(transaction.Status, "UNKNOWN")
		transactionType := nonBlankOr(transaction.Type, "UNKNOWN")
		volumeByCurrency[currency] = volumeByCurrency[currency].Add(transaction.Amount)
		statusBreakdown[status]++
		typeBreakdown[transactionType]++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	recordRows := make([]map[string]any, 0, len(transactions))
	for _, transaction := range transactions {
		recordRows = append(recordRows, map[string]any{
			"transactionId": transaction.ID, "transactionCode": transaction.TransactionCode,
			"timestamp": transaction.Timestamp, "type": transaction.Type, "provider": transaction.Provider,
			"amount": transaction.Amount, "currency": transaction.Currency, "status": transaction.Status,
			"sourceRail": transaction.SourceRail, "destinationRail": transaction.DestinationRail,
			"routeGroup": transaction.RouteGroup, "externalId": transaction.ExternalID,
			"metadata": transaction.Metadata,
		})
	}
	return map[string]any{
		"generatedAt": time.Now(), "purpose": purpose,
		"authorityReference": nonBlankOr(authorityReference, ""),
		"period": map[string]string{
			"startDate": startDate.Format("2006-01-02"),
			"endDate":   endDate.Format("2006-01-02"),
		},
		"user": adminPrivacySafeUser(user), "recordCount": len(transactions),
		"volumeByCurrency": volumeByCurrency, "statusBreakdown": statusBreakdown,
		"typeBreakdown": typeBreakdown, "transactions": recordRows,
	}, nil
}

const adminMerchantColumns = `id, user_id, COALESCE(business_name, ''),
    COALESCE(business_email, ''), COALESCE(webhook_url, ''),
    COALESCE(webhook_secret, ''), COALESCE(public_key, ''),
    COALESCE(encrypted_secret_key, ''), COALESCE(status, 'PENDING'),
    COALESCE(kyc_status, 'NONE'), COALESCE(settlement_account_id, 0),
    COALESCE(settlement_currency, 'KES'), COALESCE(fee_percent, 0),
    COALESCE(pending_settlement, 0), COALESCE(settlement_phone, ''),
    COALESCE(settlement_bank_account, ''), COALESCE(settlement_bank_name, ''), created_at`

func (p *Postgres) scanAdminMerchant(row rowScanner) (models.Merchant, error) {
	var merchant models.Merchant
	err := row.Scan(
		&merchant.ID, &merchant.UserID, &merchant.BusinessName, &merchant.BusinessEmail,
		&merchant.WebhookURL, &merchant.WebhookSecret, &merchant.PublicKey,
		&merchant.EncryptedSecretKey, &merchant.Status, &merchant.KycStatus,
		&merchant.SettlementAccountID, &merchant.SettlementCurrency, &merchant.FeePercent,
		&merchant.PendingSettlement, &merchant.SettlementPhone, &merchant.SettlementBankAccount,
		&merchant.SettlementBankName, &merchant.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Merchant{}, ErrNotFound
	}
	if err != nil {
		return models.Merchant{}, err
	}
	for _, field := range []*string{
		&merchant.BusinessName, &merchant.BusinessEmail, &merchant.SettlementPhone,
		&merchant.SettlementBankAccount, &merchant.SettlementBankName,
	} {
		*field, err = p.decryptPII(*field)
		if err != nil {
			return models.Merchant{}, err
		}
	}
	return merchant, err
}

func (p *Postgres) AdminMerchantMetrics(ctx context.Context) (map[string]any, error) {
	var total, checkoutSessions, failedWebhooks, apiUsers, realAPIUsers, sandboxAPIUsers int64
	var pendingSettlement decimal.Decimal
	var pending, active, suspended, sandbox int64
	err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*),
       COUNT(*) FILTER (WHERE UPPER(status) = 'PENDING'),
       COUNT(*) FILTER (WHERE UPPER(status) = 'ACTIVE'),
       COUNT(*) FILTER (WHERE UPPER(status) = 'SUSPENDED'),
       COUNT(*) FILTER (WHERE UPPER(status) = 'SANDBOX'),
       COUNT(*) FILTER (WHERE encrypted_secret_key IS NOT NULL),
       COUNT(*) FILTER (WHERE UPPER(status) = 'ACTIVE'),
       COUNT(*) FILTER (WHERE UPPER(status) = 'SANDBOX'),
       COALESCE(SUM(pending_settlement), 0)
FROM merchants`).Scan(
		&total, &pending, &active, &suspended, &sandbox,
		&apiUsers, &realAPIUsers, &sandboxAPIUsers, &pendingSettlement,
	)
	if err != nil {
		return nil, err
	}
	statusBreakdown := make(map[string]int64)
	rows, err := p.db.QueryContext(ctx, `
SELECT COALESCE(NULLIF(UPPER(status), ''), 'UNKNOWN'), COUNT(*)
FROM merchants
GROUP BY COALESCE(NULLIF(UPPER(status), ''), 'UNKNOWN')`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return nil, err
		}
		statusBreakdown[status] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM checkout_sessions`).Scan(&checkoutSessions); err != nil {
		return nil, err
	}
	if err := p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM webhook_delivery_logs WHERE status = 'FAILED'`).Scan(&failedWebhooks); err != nil {
		return nil, err
	}
	return map[string]any{
		"totalMerchants": total, "sandboxMerchants": sandbox, "pendingApproval": pending,
		"liveMerchants": active, "suspendedMerchants": suspended,
		"statusBreakdown":  statusBreakdown,
		"checkoutSessions": checkoutSessions, "failedWebhooks": failedWebhooks,
		"pendingSettlement": pendingSettlement, "apiUsers": apiUsers,
		"realApiUsers": realAPIUsers, "sandboxApiUsers": sandboxAPIUsers,
	}, nil
}

func (p *Postgres) AdminMerchants(ctx context.Context, page, size int, status string) (AdminPage[models.Merchant], error) {
	var total int64
	if err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM merchants
WHERE ($1 = '' OR status = $1)`, status).Scan(&total); err != nil {
		return AdminPage[models.Merchant]{}, err
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT `+adminMerchantColumns+`
FROM merchants
WHERE ($1 = '' OR status = $1)
ORDER BY created_at DESC
LIMIT $2 OFFSET $3`, status, size, page*size)
	if err != nil {
		return AdminPage[models.Merchant]{}, err
	}
	content := make([]models.Merchant, 0)
	for rows.Next() {
		merchant, scanErr := p.scanAdminMerchant(rows)
		if scanErr != nil {
			rows.Close()
			return AdminPage[models.Merchant]{}, scanErr
		}
		content = append(content, merchant)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AdminPage[models.Merchant]{}, err
	}
	if err := rows.Close(); err != nil {
		return AdminPage[models.Merchant]{}, err
	}
	return AdminPage[models.Merchant]{
		Content: content, TotalPages: pageCount(total, size), TotalElements: total,
	}, nil
}

func (p *Postgres) AdminMerchantDetail(ctx context.Context, merchantID int64) (map[string]any, error) {
	merchant, err := p.scanAdminMerchant(p.db.QueryRowContext(ctx,
		`SELECT `+adminMerchantColumns+` FROM merchants WHERE id = $1`, merchantID))
	if err != nil {
		return nil, err
	}
	var totalSessions, failedWebhooks int64
	var completedVolume decimal.Decimal
	if err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*), COALESCE(SUM(amount) FILTER (WHERE status = 'COMPLETED'), 0)
FROM checkout_sessions WHERE merchant_id = $1`, merchantID).Scan(
		&totalSessions, &completedVolume,
	); err != nil {
		return nil, err
	}

	rows, err := p.db.QueryContext(ctx, `
SELECT COALESCE(status, 'UNKNOWN'), COUNT(*) FROM checkout_sessions
WHERE merchant_id = $1 GROUP BY COALESCE(status, 'UNKNOWN')`, merchantID)
	if err != nil {
		return nil, err
	}
	sessionStatus := make(map[string]int64)
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return nil, err
		}
		sessionStatus[nonBlankOr(status, "UNKNOWN")] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	rows, err = p.db.QueryContext(ctx, `
SELECT id, merchant_id, customer_id, amount, COALESCE(currency, ''),
       COALESCE(description, ''), COALESCE(provider, ''), COALESCE(payment_method, ''),
       COALESCE(customer_email, ''), COALESCE(customer_phone, ''),
       COALESCE(provider_intent_id, ''), COALESCE(reference, ''),
       COALESCE(status, 'PENDING'), COALESCE(redirect_url, ''),
       COALESCE(callback_url, ''), COALESCE(metadata, ''), created_at, expires_at
FROM checkout_sessions
WHERE merchant_id = $1
ORDER BY created_at DESC
LIMIT 10`, merchantID)
	if err != nil {
		return nil, err
	}
	recentSessions := make([]models.CheckoutSession, 0)
	for rows.Next() {
		var session models.CheckoutSession
		var customerID sql.NullInt64
		var expiresAt sql.NullTime
		if err := rows.Scan(
			&session.ID, &session.MerchantID, &customerID, &session.Amount, &session.Currency,
			&session.Description, &session.Provider, &session.PaymentMethod, &session.CustomerEmail,
			&session.CustomerPhone, &session.ProviderIntentID, &session.Reference, &session.Status,
			&session.RedirectURL, &session.CallbackURL, &session.Metadata, &session.CreatedAt, &expiresAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if customerID.Valid {
			session.CustomerID = &customerID.Int64
		}
		if expiresAt.Valid {
			session.ExpiresAt = &expiresAt.Time
		}
		session.CustomerEmail, err = p.decryptPII(session.CustomerEmail)
		if err != nil {
			rows.Close()
			return nil, err
		}
		session.CustomerPhone, err = p.decryptPII(session.CustomerPhone)
		if err != nil {
			rows.Close()
			return nil, err
		}
		recentSessions = append(recentSessions, session)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := p.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM webhook_delivery_logs
WHERE merchant_id = $1 AND status = 'FAILED'`, merchantID).Scan(&failedWebhooks); err != nil {
		return nil, err
	}
	return map[string]any{
		"merchant": merchant, "checkoutSessions": totalSessions,
		"sessionStatus": sessionStatus, "completedCheckoutVolume": completedVolume,
		"failedWebhooks": failedWebhooks, "recentSessions": recentSessions,
	}, nil
}

func (p *Postgres) AdminFailedWebhooks(ctx context.Context, page, size int) (AdminPage[models.WebhookDeliveryLog], error) {
	var total int64
	if err := p.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM webhook_delivery_logs WHERE status = 'FAILED'`).Scan(&total); err != nil {
		return AdminPage[models.WebhookDeliveryLog]{}, err
	}
	rows, err := p.db.QueryContext(ctx, `
SELECT id, COALESCE(event_id, ''), merchant_id, COALESCE(event_type, ''),
       COALESCE(payload, ''), COALESCE(status, ''), COALESCE(attempts, 0),
       last_http_status, COALESCE(last_error, ''), created_at, last_attempt_at, next_retry_at
FROM webhook_delivery_logs
WHERE status = 'FAILED'
ORDER BY last_attempt_at DESC NULLS LAST
LIMIT $1 OFFSET $2`, size, page*size)
	if err != nil {
		return AdminPage[models.WebhookDeliveryLog]{}, err
	}
	content := make([]models.WebhookDeliveryLog, 0)
	for rows.Next() {
		var delivery models.WebhookDeliveryLog
		var httpStatus sql.NullInt64
		var lastAttemptAt, nextRetryAt sql.NullTime
		if err := rows.Scan(
			&delivery.ID, &delivery.EventID, &delivery.MerchantID, &delivery.EventType,
			&delivery.Payload, &delivery.Status, &delivery.Attempts, &httpStatus,
			&delivery.LastError, &delivery.CreatedAt, &lastAttemptAt, &nextRetryAt,
		); err != nil {
			rows.Close()
			return AdminPage[models.WebhookDeliveryLog]{}, err
		}
		if httpStatus.Valid {
			status := int(httpStatus.Int64)
			delivery.LastHTTPStatus = &status
		}
		if lastAttemptAt.Valid {
			delivery.LastAttemptAt = &lastAttemptAt.Time
		}
		if nextRetryAt.Valid {
			delivery.NextRetryAt = &nextRetryAt.Time
		}
		content = append(content, delivery)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AdminPage[models.WebhookDeliveryLog]{}, err
	}
	if err := rows.Close(); err != nil {
		return AdminPage[models.WebhookDeliveryLog]{}, err
	}
	return AdminPage[models.WebhookDeliveryLog]{
		Content: content, TotalPages: pageCount(total, size), TotalElements: total,
	}, nil
}

func (p *Postgres) AdminUpdateMerchantApproval(
	ctx context.Context,
	merchantID int64,
	status, kycStatus string,
	feePercent *decimal.Decimal,
) (models.Merchant, error) {
	var fee any
	if feePercent != nil && feePercent.Sign() > 0 {
		fee = feePercent.String()
	}
	return p.scanAdminMerchant(p.db.QueryRowContext(ctx, `
UPDATE merchants
SET status = CASE WHEN $2 = '' THEN status ELSE $2 END,
    kyc_status = CASE WHEN $3 = '' THEN kyc_status ELSE $3 END,
    fee_percent = CASE WHEN $4::numeric IS NULL THEN fee_percent ELSE $4 END
WHERE id = $1
RETURNING `+adminMerchantColumns,
		merchantID, strings.ToUpper(strings.TrimSpace(status)),
		strings.ToUpper(strings.TrimSpace(kycStatus)), fee))
}

func (p *Postgres) AdminApplyLegalHold(
	ctx context.Context,
	userID int64,
	action, authority, reference, reason string,
	holdUntil *time.Time,
) (models.User, error) {
	action = strings.ToUpper(strings.TrimSpace(action))
	accountStatus := ""
	switch action {
	case "FREEZE":
		accountStatus = "FROZEN"
	case "BLOCK":
		accountStatus = "BLOCKED"
	case "UNFREEZE", "UNBLOCK", "RELEASE":
		accountStatus = "ACTIVE"
	default:
		return models.User{}, fmt.Errorf("unsupported legal hold action %q", action)
	}
	return p.scanUser(p.db.QueryRowContext(ctx, `
UPDATE users
SET account_status = $2,
    legal_hold_authority = $3,
    legal_hold_reference = $4,
    legal_hold_reason = $5,
    legal_hold_until = CASE WHEN $6 THEN NULL ELSE $7 END,
    legal_hold_updated_at = CURRENT_TIMESTAMP
WHERE id = $1
RETURNING `+userColumns,
		userID, accountStatus, strings.TrimSpace(authority), strings.TrimSpace(reference),
		strings.TrimSpace(reason), action != "FREEZE" && action != "BLOCK", holdUntil))
}

func (p *Postgres) AdminRetryWebhook(ctx context.Context, id int64) error {
	result, err := p.db.ExecContext(ctx, `
UPDATE webhook_delivery_logs
SET status = 'RETRYING',
    attempts = attempts + 1,
    last_attempt_at = CURRENT_TIMESTAMP,
    next_retry_at = CURRENT_TIMESTAMP + INTERVAL '15 minutes'
WHERE id = $1`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) AdminEraseUser(
	ctx context.Context,
	identifierType, identifier, requestReference, reason string,
) (map[string]any, error) {
	requestReference = strings.TrimSpace(requestReference)
	reason = strings.TrimSpace(reason)
	if requestReference == "" {
		return nil, errors.New("requestReference is required")
	}
	if reason == "" {
		return nil, errors.New("reason is required")
	}
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("generate anonymized credentials: %w", err)
	}
	randomSuffix := hex.EncodeToString(randomBytes)
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(randomSuffix), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("invalidate erased user credentials: %w", err)
	}

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	user, err := p.resolveAdminUserTx(ctx, tx, identifierType, identifier)
	if err != nil {
		return nil, err
	}
	user, err = p.scanUser(tx.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = $1 FOR UPDATE`, user.ID))
	if err != nil {
		return nil, err
	}
	userID := user.ID
	if _, err := tx.ExecContext(ctx, `
UPDATE merchants
SET status = 'SUSPENDED',
    kyc_status = 'REJECTED',
    business_name = NULL,
    business_email = NULL,
    webhook_url = NULL,
    webhook_secret = NULL,
    public_key = NULL,
    encrypted_secret_key = NULL,
    settlement_account_id = NULL,
    settlement_phone = NULL,
    settlement_bank_account = NULL,
    settlement_bank_name = NULL
WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if user.AccountNumber != "" {
		if _, err := tx.ExecContext(ctx, `
UPDATE issued_account_numbers
SET retired_at = COALESCE(retired_at, CURRENT_TIMESTAMP)
WHERE account_number = $1`, user.AccountNumber); err != nil {
			return nil, err
		}
	}
	userEmail := fmt.Sprintf("erased-user-%d-%s@nylepay.invalid", userID, randomSuffix)
	erasedName := fmt.Sprintf("GDPR erased user %d", userID)
	encryptedName, err := p.encryptPII(erasedName)
	if err != nil {
		return nil, err
	}
	encryptedEmail, err := p.encryptPII(userEmail)
	if err != nil {
		return nil, err
	}
	emailHash, err := p.piiLookupHash("email", userEmail)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET full_name = $2,
    email = $3,
    email_lookup_hash = $7,
    password = $4,
    email_verified = FALSE,
    email_verification_token = NULL,
    email_verification_expires_at = NULL,
    account_number = NULL,
    mpesa_number = NULL,
    mpesa_lookup_hash = NULL,
    mpesa_verified = FALSE,
    bank_account_number = NULL,
    bank_name = NULL,
    bank_verification_status = 'NONE',
    crypto_address = NULL,
    kyc_status = 'ERASED',
    kyc_provider = NULL,
    kyc_reference = NULL,
    kyc_verified_at = NULL,
    otp_enabled = FALSE,
    otp_secret = NULL,
    app_pin_hash = NULL,
    app_pin_updated_at = NULL,
    app_last_unlock_at = NULL,
    failed_login_attempts = 0,
    lockout_until = NULL,
    account_status = 'GDPR_ERASED',
    legal_hold_authority = 'GDPR',
    legal_hold_reference = $5,
    legal_hold_reason = $6,
    legal_hold_until = NULL,
    legal_hold_updated_at = CURRENT_TIMESTAMP
WHERE id = $1`,
		userID, encryptedName, encryptedEmail, string(passwordHash),
		requestReference, reason, emailHash); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM crypto_wallets WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_bank_details WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM auth_challenges WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{
		"userId": userID, "status": "GDPR_ERASED", "requestReference": requestReference,
		"financialRecordsRetained": true,
		"message":                  "User personal data anonymized. Financial and audit records remain retained for legal/compliance obligations.",
	}, nil
}

func (p *Postgres) resolveAdminUserTx(
	ctx context.Context,
	tx *sql.Tx,
	identifierType, identifier string,
) (models.User, error) {
	value := strings.TrimSpace(identifier)
	if value == "" {
		return models.User{}, errors.New("identifier is required")
	}
	kind := strings.ToUpper(strings.TrimSpace(identifierType))
	var query string
	var argument any
	switch kind {
	case "USER_ID", "ID":
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return models.User{}, ErrNotFound
		}
		query, argument = `SELECT `+userColumns+` FROM users WHERE id = $1`, id
	case "ACCOUNT_NUMBER":
		query, argument = `SELECT `+userColumns+` FROM users WHERE UPPER(account_number) = $1`, strings.ToUpper(value)
	case "KYC_REFERENCE", "ID_NUMBER":
		query, argument = `SELECT `+userColumns+` FROM users WHERE kyc_reference = $1`, value
	default:
		if id, err := strconv.ParseInt(value, 10, 64); err == nil {
			query, argument = `SELECT `+userColumns+` FROM users WHERE id = $1`, id
		} else if strings.HasPrefix(strings.ToUpper(value), "NPY") {
			query, argument = `SELECT `+userColumns+` FROM users WHERE UPPER(account_number) = $1`, strings.ToUpper(value)
		} else {
			query, argument = `SELECT `+userColumns+` FROM users WHERE kyc_reference = $1`, value
		}
	}
	return p.scanUser(tx.QueryRowContext(ctx, query, argument))
}

func (p *Postgres) AdminUpdateTransactionStatus(ctx context.Context, transactionID int64, status, _ string) error {
	status = strings.ToUpper(strings.TrimSpace(status))
	if status == "" {
		return errors.New("status is required")
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	transaction, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return err
	}
	metadata := readTransactionMetadata(transaction.Metadata)
	isDeposit := strings.EqualFold(transaction.Type, "DEPOSIT")
	if isDeposit && strings.EqualFold(transaction.Status, "COMPLETED") {
		metadata["adminDepositCredited"] = true
	}
	if isDeposit &&
		(strings.EqualFold(transaction.Status, "PENDING") ||
			strings.EqualFold(transaction.Status, "PENDING_REVIEW")) &&
		status == "COMPLETED" {
		alreadyCredited, _ := metadata["adminDepositCredited"].(bool)
		if !alreadyCredited {
			var walletID int64
			err := tx.QueryRowContext(ctx,
				`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`,
				transaction.UserID).Scan(&walletID)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			balance, err := balanceForUpdate(ctx, tx, walletID, transaction.Currency)
			if err != nil {
				return err
			}
			if err := setBalance(ctx, tx, walletID, transaction.Currency, balance.Add(transaction.Amount)); err != nil {
				return err
			}
			metadata["adminDepositCredited"] = true
		}
	}
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, transactionID, status, string(encodedMetadata)); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *Postgres) AdminResolveTransferReversal(
	ctx context.Context,
	transactionID int64,
	recipientOutcome string,
	supportAgentUserID int64,
	notes string,
) (map[string]any, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	input, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if err != nil {
		return nil, err
	}
	sender := input
	if strings.EqualFold(input.Type, "TRANSFER_IN") {
		senderID, ok := metadataInt64(readTransactionMetadata(input.Metadata)["senderTransactionId"])
		if !ok {
			return nil, errors.New("Only NylePay wallet transfers can be reversed through this workflow")
		}
		sender, err = scanTransaction(tx.QueryRowContext(ctx,
			`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, senderID))
		if err != nil {
			return nil, fmt.Errorf("sender transaction not found: %w", err)
		}
	}
	if !strings.EqualFold(sender.Type, "TRANSFER_OUT") {
		return nil, errors.New("Only NylePay wallet transfers can be reversed through this workflow")
	}
	metadata := readTransactionMetadata(sender.Metadata)
	recipientID, ok := metadataInt64(metadata["recipientUserId"])
	if !ok {
		return nil, errors.New("This transfer is missing recipient linkage")
	}
	if strings.EqualFold(metadataString(metadata["reversalStatus"]), "COMPLETED") ||
		strings.EqualFold(sender.Status, "REVERSED") {
		return nil, errors.New("This transfer has already been reversed")
	}

	outcome := strings.ToUpper(strings.TrimSpace(recipientOutcome))
	metadata["supportAgentUserId"] = supportAgentUserID
	metadata["supportNotes"] = notes
	metadata["recipientCallOutcome"] = outcome
	metadata["reversalReviewedAt"] = time.Now().Format(time.RFC3339Nano)
	switch outcome {
	case "EXPECTED_FUNDS", "RECIPIENT_DISPUTES":
		metadata["reversalStatus"] = "DISPUTED_POLICE_REPORT_REQUIRED"
		if err := updateTransactionMetadata(ctx, tx, sender.ID, metadata, sender.Status); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return map[string]any{
			"transactionId": sender.ID, "status": "DISPUTED_POLICE_REPORT_REQUIRED",
			"message": "Recipient says they expected the funds. Advise sender to report the matter to police for further reversal action.",
		}, nil
	case "NO_RESPONSE", "PHONE_OFF", "RECIPIENT_UNREACHABLE", "RECIPIENT_CONSENTS":
	default:
		return nil, fmt.Errorf("unsupported recipient outcome: %s", recipientOutcome)
	}

	amount := sender.Amount.Abs()
	walletIDs, err := lockAdminWallets(ctx, tx, sender.UserID, recipientID)
	if err != nil {
		return nil, err
	}
	recipientBalance, err := balanceForUpdate(ctx, tx, walletIDs[recipientID], sender.Currency)
	if err != nil {
		return nil, err
	}
	if recipientBalance.LessThan(amount) {
		metadata["reversalStatus"] = "INSUFFICIENT_RECIPIENT_FUNDS"
		metadata["recipientBalanceAtReview"] = recipientBalance.String()
		if err := updateTransactionMetadata(ctx, tx, sender.ID, metadata, sender.Status); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return map[string]any{
			"transactionId": sender.ID, "status": "INSUFFICIENT_RECIPIENT_FUNDS",
			"message": "Recipient account does not have enough available funds to complete the reversal.",
		}, nil
	}
	senderBalance, err := balanceForUpdate(ctx, tx, walletIDs[sender.UserID], sender.Currency)
	if err != nil {
		return nil, err
	}
	if err := setBalance(ctx, tx, walletIDs[recipientID], sender.Currency, recipientBalance.Sub(amount)); err != nil {
		return nil, err
	}
	if err := setBalance(ctx, tx, walletIDs[sender.UserID], sender.Currency, senderBalance.Add(amount)); err != nil {
		return nil, err
	}
	reversalReference := fmt.Sprintf("REV_%d_%d", time.Now().UnixMilli(), sender.ID)
	senderReversalID, err := createAdminReversalLedger(
		ctx, tx, sender.UserID, "REVERSAL_IN", amount, sender.Currency,
		reversalReference+"_IN", sender, outcome, notes,
	)
	if err != nil {
		return nil, err
	}
	recipientReversalID, err := createAdminReversalLedger(
		ctx, tx, recipientID, "REVERSAL_OUT", amount.Neg(), sender.Currency,
		reversalReference+"_OUT", sender, outcome, notes,
	)
	if err != nil {
		return nil, err
	}
	metadata["reversalStatus"] = "COMPLETED"
	metadata["reversedAt"] = time.Now().Format(time.RFC3339Nano)
	metadata["senderReversalTransactionId"] = senderReversalID
	metadata["recipientReversalTransactionId"] = recipientReversalID
	if err := updateTransactionMetadata(ctx, tx, sender.ID, metadata, "REVERSED"); err != nil {
		return nil, err
	}
	if recipientTransactionID, ok := metadataInt64(metadata["recipientTransactionId"]); ok {
		if err := updateLinkedRecipientReversal(ctx, tx, recipientTransactionID, senderReversalID, recipientReversalID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{
		"transactionId": sender.ID, "status": "COMPLETED", "amount": amount,
		"currency": sender.Currency, "message": "Reversal completed from recipient available balance.",
	}, nil
}

func metadataInt64(value any) (int64, bool) {
	if value == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(metadataString(value), 10, 64)
	return id, err == nil && id > 0
}

func lockAdminWallets(ctx context.Context, tx *sql.Tx, senderID, recipientID int64) (map[int64]int64, error) {
	if senderID == recipientID {
		return nil, errors.New("sender and recipient must be different users")
	}
	ids := []int64{senderID, recipientID}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
	}
	wallets := make(map[int64]int64, 2)
	for _, userID := range ids {
		var walletID int64
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM wallets WHERE user_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`,
			userID).Scan(&walletID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		wallets[userID] = walletID
	}
	return wallets, nil
}

func updateTransactionMetadata(ctx context.Context, tx *sql.Tx, id int64, metadata map[string]any, status string) error {
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
UPDATE transactions SET status = $2, metadata = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1`, id, status, encoded)
	return err
}

func createAdminReversalLedger(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	transactionType string,
	amount decimal.Decimal,
	currency, externalID string,
	original models.Transaction,
	outcome, notes string,
) (int64, error) {
	code, err := newTransactionCode("REV")
	if err != nil {
		return 0, err
	}
	metadata, err := json.Marshal(map[string]any{
		"originalTransactionId":   original.ID,
		"originalTransactionCode": original.TransactionCode,
		"recipientCallOutcome":    outcome,
		"supportNotes":            notes,
	})
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
INSERT INTO transactions
    (user_id, type, provider, amount, currency, status, external_id, transaction_code, metadata)
VALUES ($1, $2, 'NYLEPAY_SUPPORT', $3, $4, 'COMPLETED', $5, $6, $7)
RETURNING id`,
		userID, transactionType, amount.String(), currency, externalID, code, metadata).Scan(&id)
	return id, err
}

func updateLinkedRecipientReversal(
	ctx context.Context,
	tx *sql.Tx,
	transactionID, senderReversalID, recipientReversalID int64,
) error {
	recipient, err := scanTransaction(tx.QueryRowContext(ctx,
		`SELECT `+transactionColumns+` FROM transactions WHERE id = $1 FOR UPDATE`, transactionID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	metadata := readTransactionMetadata(recipient.Metadata)
	metadata["reversalStatus"] = "COMPLETED"
	metadata["senderReversalTransactionId"] = senderReversalID
	metadata["recipientReversalTransactionId"] = recipientReversalID
	return updateTransactionMetadata(ctx, tx, recipient.ID, metadata, "REVERSED")
}
