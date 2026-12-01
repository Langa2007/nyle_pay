package models

import "time"

// AuditLog maps to the "audit_logs" table (Java: models.AuditLog).
// Outcome: e.g. SUCCESS | FAILURE. Metadata is a JSON document (TEXT).
type AuditLog struct {
	ID          int64     `json:"id" db:"id"`
	UserID      *int64    `json:"userId" db:"user_id"`
	EventType   string    `json:"eventType" db:"event_type"`
	Description string    `json:"description" db:"description"`
	IPAddress   string    `json:"ipAddress" db:"ip_address"`
	UserAgent   string    `json:"userAgent" db:"user_agent"`
	Outcome     string    `json:"outcome" db:"outcome"`
	Metadata    string    `json:"metadata" db:"metadata"`
	Timestamp   time.Time `json:"timestamp" db:"timestamp"`
}
