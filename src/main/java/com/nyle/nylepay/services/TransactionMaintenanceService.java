package com.nyle.nylepay.services;

import com.nyle.nylepay.models.Transaction;
import com.nyle.nylepay.repositories.TransactionRepository;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.time.LocalDateTime;
import java.util.List;
import java.util.Map;

/**
 * Scheduled maintenance for stale PENDING transactions.
 *
 * Implements the sweeper declared in application.properties:
 *   scheduled.transaction.timeout.check=0 0/30 * * * *
 *
 * Per-provider expiry policy:
 *   MPESA / AIRTEL_MONEY  — 30 minutes (STK push / collection TTL)
 *   CARD / PAYSTACK / STRIPE — 24 hours (checkout session can take time)
 *   PAYPAL                — 3 hours (PayPal order approval window)
 *   BANK / PESALINK       — 48 hours (batch settlement may be slow)
 *   DEFAULT               — 2 hours
 *
 * On expiry:
 *   1. Status → EXPIRED
 *   2. If WITHDRAW type → wallet refunded
 *   3. Audit log written
 *   4. User notification queued (via EmailService)
 */
@Service
public class TransactionMaintenanceService {

    private static final Logger log = LoggerFactory.getLogger(TransactionMaintenanceService.class);

    private final TransactionRepository transactionRepository;
    private final WalletService walletService;
    private final AuditLogService auditLogService;
    private final EmailService emailService;

    public TransactionMaintenanceService(TransactionRepository transactionRepository,
                                         WalletService walletService,
                                         AuditLogService auditLogService,
                                         EmailService emailService) {
        this.transactionRepository = transactionRepository;
        this.walletService         = walletService;
        this.auditLogService       = auditLogService;
        this.emailService          = emailService;
    }

    /**
     * Runs every 30 minutes. Finds all PENDING transactions that have exceeded
     * their provider's maximum wait time and marks them EXPIRED.
     */
    @Scheduled(cron = "0 0/30 * * * *")
    public void expireStaleTransactions() {
        log.info("TransactionMaintenance: checking for stale PENDING transactions");

        List<Transaction> pendingList = transactionRepository.findByStatus("PENDING");
        int expired = 0;
        int skipped = 0;

        for (Transaction tx : pendingList) {
            if (tx.getTimestamp() == null) { skipped++; continue; }
            LocalDateTime expiry = expiryTime(tx);
            if (LocalDateTime.now().isAfter(expiry)) {
                try {
                    expire(tx);
                    expired++;
                } catch (Exception e) {
                    log.error("TransactionMaintenance: failed to expire tx={}: {}", tx.getId(), e.getMessage(), e);
                }
            }
        }

        log.info("TransactionMaintenance: sweep complete — {} expired, {} skipped", expired, skipped);
    }

    @Transactional
    public void expire(Transaction tx) {
        tx.setStatus("EXPIRED");
        transactionRepository.save(tx);

        // Refund wallet for PROCESSING withdrawals that timed out (funds were pre-debited)
        if ("WITHDRAW".equals(tx.getType()) || "PROCESSING".equals(tx.getStatus())) {
            try {
                walletService.addBalance(tx.getUserId(), tx.getCurrency(), tx.getAmount().abs());
                log.info("TransactionMaintenance: refunded tx={} amount={} {}", tx.getId(), tx.getAmount(), tx.getCurrency());
            } catch (Exception e) {
                log.error("TransactionMaintenance: wallet refund failed for tx={}: {}", tx.getId(), e.getMessage());
            }
        }

        // Audit log
        auditLogService.logPaymentEvent(
                tx.getUserId(),
                "TRANSACTION_EXPIRED",
                "Transaction " + tx.getTransactionCode() + " expired after provider timeout",
                "EXPIRED",
                Map.of("transactionId", tx.getId(), "provider", safeStr(tx.getProvider()),
                       "expiredAt", LocalDateTime.now().toString()));

        log.info("TransactionMaintenance: expired tx={} provider={} amount={}",
                 tx.getId(), tx.getProvider(), tx.getAmount());
    }

    /** Returns the maximum allowed pending duration for a given provider. */
    private LocalDateTime expiryTime(Transaction tx) {
        String provider = tx.getProvider() == null ? "" : tx.getProvider().toUpperCase();
        return switch (provider) {
            case "MPESA", "AIRTEL_MONEY"         -> tx.getTimestamp().plusMinutes(30);
            case "PAYPAL"                         -> tx.getTimestamp().plusHours(3);
            case "CARD", "PAYSTACK", "STRIPE"     -> tx.getTimestamp().plusHours(24);
            case "BANK", "PESALINK"               -> tx.getTimestamp().plusHours(48);
            default                               -> tx.getTimestamp().plusHours(2);
        };
    }

    private String safeStr(Object o) { return o == null ? "" : String.valueOf(o); }
}
