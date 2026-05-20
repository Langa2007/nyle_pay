package com.nyle.nylepay.models;

import jakarta.persistence.*;
import java.time.LocalDateTime;

/**
 * Persists every outbound webhook delivery attempt.
 *
 * Purpose:
 *   - Enables admin retry of failed deliveries without data loss.
 *   - Provides a compliance audit trail of all merchant notifications.
 *   - Powers the /api/admin/webhooks/failed endpoint.
 */
@Entity
@Table(name = "webhook_delivery_logs",
       indexes = {
           @Index(name = "idx_wdl_merchant_status", columnList = "merchant_id, status"),
           @Index(name = "idx_wdl_status_next_retry", columnList = "status, next_retry_at")
       })
public class WebhookDeliveryLog {

    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "event_id", nullable = false, length = 64)
    private String eventId;            // UUID — stable across retries

    @Column(name = "merchant_id", nullable = false)
    private Long merchantId;

    @Column(name = "event_type", length = 64)
    private String eventType;          // "payment.succeeded", "refund.succeeded", ...

    @Column(name = "payload", columnDefinition = "TEXT")
    private String payload;            // JSON payload sent to merchant

    @Column(name = "status", length = 32)
    private String status;             // PENDING | DELIVERED | FAILED | RETRYING

    @Column(name = "attempts")
    private int attempts = 0;

    @Column(name = "last_http_status")
    private Integer lastHttpStatus;

    @Column(name = "last_error", columnDefinition = "TEXT")
    private String lastError;

    @Column(name = "created_at")
    private LocalDateTime createdAt = LocalDateTime.now();

    @Column(name = "last_attempt_at")
    private LocalDateTime lastAttemptAt;

    @Column(name = "next_retry_at")
    private LocalDateTime nextRetryAt;

    public Long getId()                         { return id; }
    public void setId(Long id)                  { this.id = id; }
    public String getEventId()                  { return eventId; }
    public void setEventId(String eventId)      { this.eventId = eventId; }
    public Long getMerchantId()                 { return merchantId; }
    public void setMerchantId(Long merchantId)  { this.merchantId = merchantId; }
    public String getEventType()                { return eventType; }
    public void setEventType(String eventType)  { this.eventType = eventType; }
    public String getPayload()                  { return payload; }
    public void setPayload(String payload)      { this.payload = payload; }
    public String getStatus()                   { return status; }
    public void setStatus(String status)        { this.status = status; }
    public int getAttempts()                    { return attempts; }
    public void setAttempts(int attempts)       { this.attempts = attempts; }
    public Integer getLastHttpStatus()                      { return lastHttpStatus; }
    public void setLastHttpStatus(Integer lastHttpStatus)   { this.lastHttpStatus = lastHttpStatus; }
    public String getLastError()                { return lastError; }
    public void setLastError(String lastError)  { this.lastError = lastError; }
    public LocalDateTime getCreatedAt()                         { return createdAt; }
    public void setCreatedAt(LocalDateTime createdAt)           { this.createdAt = createdAt; }
    public LocalDateTime getLastAttemptAt()                     { return lastAttemptAt; }
    public void setLastAttemptAt(LocalDateTime lastAttemptAt)   { this.lastAttemptAt = lastAttemptAt; }
    public LocalDateTime getNextRetryAt()                       { return nextRetryAt; }
    public void setNextRetryAt(LocalDateTime nextRetryAt)       { this.nextRetryAt = nextRetryAt; }
}
