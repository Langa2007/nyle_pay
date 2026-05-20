package com.nyle.nylepay.models;

import jakarta.persistence.*;

import java.math.BigDecimal;
import java.time.LocalDateTime;

@Entity
@Table(
    name = "transactions",
    uniqueConstraints = {
        // ACID-Consistency: prevents duplicate Safaricom webhook deliveries from
        // crediting the wallet twice for the same CheckoutRequestID / ConversationID.
        @UniqueConstraint(name = "uq_transaction_external_id", columnNames = {"external_id"})
    },
    indexes = {
        // Fix 6: Indexes for operational dashboards, route queries, and stale-PENDING sweeper
        @Index(name = "idx_tx_user_status",    columnList = "userId, status"),
        @Index(name = "idx_tx_status_ts",      columnList = "status, timestamp"),
        @Index(name = "idx_tx_source_rail",    columnList = "source_rail"),
        @Index(name = "idx_tx_dest_rail",      columnList = "destination_rail"),
        @Index(name = "idx_tx_route_group",    columnList = "route_group")
    }
)
public class Transaction {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    private Long userId;
    private String type;        // "DEPOSIT", "WITHDRAW", "PAYMENT", "CRYPTO_TRANSFER", "SETTLEMENT"
    private String provider;    // "MPESA", "BANK", "BLOCKCHAIN", "PESALINK", etc.
    private BigDecimal amount;
    private String currency;    // "KSH", "USD", "ETH"
    private String status;      // "PENDING", "COMPLETED", "FAILED", "EXPIRED"

    private LocalDateTime timestamp;

    // Fix 6: updatedAt tracked via @PreUpdate — enables stale-PENDING detection
    @Column(name = "updated_at")
    private LocalDateTime updatedAt;

    private String externalId;  // The M-Pesa Receipt or Blockchain Hash

    @Column(columnDefinition = "TEXT")
    private String metadata;    // JSON string for complex routing ops

    @Column(name = "transaction_code", unique = true, length = 32)
    private String transactionCode;   // Unique human-readable reference (e.g. NP2MP-ABC123)

    // Fix 6: Route rail columns — queryable without JSON parsing
    @Column(name = "source_rail", length = 32)
    private String sourceRail;        // e.g. "MPESA", "NYLEPAY_WALLET", "CARD"

    @Column(name = "destination_rail", length = 32)
    private String destinationRail;   // e.g. "PESALINK", "AIRTEL_MONEY", "ONCHAIN"

    @Column(name = "route_group", length = 64)
    private String routeGroup;        // e.g. "MPESA_TO_PESALINK", "WALLET_TO_BANK"

    @PrePersist
    protected void onCreate() {
        if (timestamp == null) timestamp = LocalDateTime.now();
        updatedAt = LocalDateTime.now();
    }

    @PreUpdate
    protected void onUpdate() {
        updatedAt = LocalDateTime.now();
    }

    public Long getId() { return id; }
    public void setId(Long id) { this.id = id; }
    public Long getUserId() { return userId; }
    public void setUserId(Long userId) { this.userId = userId; }
    public String getType() { return type; }
    public void setType(String type) { this.type = type; }
    public String getProvider() { return provider; }
    public void setProvider(String provider) { this.provider = provider; }
    public BigDecimal getAmount() { return amount; }
    public void setAmount(BigDecimal amount) { this.amount = amount; }
    public String getCurrency() { return currency; }
    public void setCurrency(String currency) { this.currency = currency; }
    public String getStatus() { return status; }
    public void setStatus(String status) { this.status = status; }
    public LocalDateTime getTimestamp() { return timestamp; }
    public void setTimestamp(LocalDateTime timestamp) { this.timestamp = timestamp; }
    public LocalDateTime getUpdatedAt() { return updatedAt; }
    public void setUpdatedAt(LocalDateTime updatedAt) { this.updatedAt = updatedAt; }
    public String getExternalId() { return externalId; }
    public void setExternalId(String externalId) { this.externalId = externalId; }
    public String getMetadata() { return metadata; }
    public void setMetadata(String metadata) { this.metadata = metadata; }
    public String getTransactionCode() { return transactionCode; }
    public void setTransactionCode(String transactionCode) { this.transactionCode = transactionCode; }
    public String getSourceRail() { return sourceRail; }
    public void setSourceRail(String sourceRail) { this.sourceRail = sourceRail; }
    public String getDestinationRail() { return destinationRail; }
    public void setDestinationRail(String destinationRail) { this.destinationRail = destinationRail; }
    public String getRouteGroup() { return routeGroup; }
    public void setRouteGroup(String routeGroup) { this.routeGroup = routeGroup; }
}
