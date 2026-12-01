package models

import "time"

// WebhookDeliveryLog maps to the "webhook_delivery_logs" table
// (Java: models.WebhookDeliveryLog).
type WebhookDeliveryLog struct {
	ID             int64      `json:"id" db:"id"`
	EventID        string     `json:"eventId" db:"event_id"`
	MerchantID     int64      `json:"merchantId" db:"merchant_id"`
	EventType      string     `json:"eventType" db:"event_type"`
	Payload        string     `json:"payload" db:"payload"` // JSON, TEXT
	Status         string     `json:"status" db:"status"`
	Attempts       int        `json:"attempts" db:"attempts"`
	LastHTTPStatus *int       `json:"lastHttpStatus" db:"last_http_status"`
	LastError      string     `json:"lastError" db:"last_error"`
	CreatedAt      time.Time  `json:"createdAt" db:"created_at"`
	LastAttemptAt  *time.Time `json:"lastAttemptAt" db:"last_attempt_at"`
	NextRetryAt    *time.Time `json:"nextRetryAt" db:"next_retry_at"`
}
