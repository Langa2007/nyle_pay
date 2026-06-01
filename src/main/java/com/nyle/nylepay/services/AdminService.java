package com.nyle.nylepay.services;

import com.nyle.nylepay.models.Transaction;
import com.nyle.nylepay.models.User;
import com.nyle.nylepay.models.Merchant;
import com.nyle.nylepay.repositories.CheckoutSessionRepository;
import com.nyle.nylepay.repositories.MerchantRepository;
import com.nyle.nylepay.repositories.TransactionRepository;
import com.nyle.nylepay.repositories.UserRepository;
import com.nyle.nylepay.repositories.WebhookDeliveryLogRepository;
import org.springframework.data.domain.Page;
import org.springframework.data.domain.PageRequest;
import org.springframework.data.domain.Sort;
import org.springframework.stereotype.Service;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.time.LocalDateTime;
import java.util.*;

@Service
public class AdminService {

    private final UserRepository userRepository;
    private final TransactionRepository transactionRepository;
    private final MerchantRepository merchantRepository;
    private final CheckoutSessionRepository checkoutSessionRepository;
    private final WebhookDeliveryLogRepository webhookDeliveryLogRepository;

    public AdminService(UserRepository userRepository,
                        TransactionRepository transactionRepository,
                        MerchantRepository merchantRepository,
                        CheckoutSessionRepository checkoutSessionRepository,
                        WebhookDeliveryLogRepository webhookDeliveryLogRepository) {
        this.userRepository = userRepository;
        this.transactionRepository = transactionRepository;
        this.merchantRepository = merchantRepository;
        this.checkoutSessionRepository = checkoutSessionRepository;
        this.webhookDeliveryLogRepository = webhookDeliveryLogRepository;
    }

    public Map<String, Object> getDashboardMetrics() {
        Map<String, Object> metrics = new LinkedHashMap<>();

        long totalUsers = userRepository.count();
        metrics.put("totalUsers", totalUsers);

        long totalTransactions = transactionRepository.count();
        List<Transaction> allTransactions = transactionRepository.findAll();

        long completed = allTransactions.stream().filter(t -> "COMPLETED".equals(t.getStatus())).count();
        long pending = allTransactions.stream().filter(t -> "PENDING".equals(t.getStatus())).count();
        long failed = allTransactions.stream().filter(t -> "FAILED".equals(t.getStatus())).count();

        metrics.put("totalTransactions", totalTransactions);
        metrics.put("completedTransactions", completed);
        metrics.put("pendingTransactions", pending);
        metrics.put("failedTransactions", failed);

        double successRate = totalTransactions > 0
                ? (double) completed / totalTransactions * 100
                : 0;
        metrics.put("successRate", BigDecimal.valueOf(successRate).setScale(1, RoundingMode.HALF_UP));

        Map<String, BigDecimal> volumeByCurrency = new LinkedHashMap<>();
        for (Transaction t : allTransactions) {
            if ("COMPLETED".equals(t.getStatus()) && t.getAmount() != null) {
                volumeByCurrency.merge(
                    t.getCurrency() != null ? t.getCurrency() : "UNKNOWN",
                    t.getAmount(),
                    BigDecimal::add
                );
            }
        }
        metrics.put("volumeByCurrency", volumeByCurrency);

        Map<String, Long> typeBreakdown = new LinkedHashMap<>();
        for (Transaction t : allTransactions) {
            typeBreakdown.merge(t.getType() != null ? t.getType() : "UNKNOWN", 1L, (a, b) -> a + b);
        }
        metrics.put("transactionTypes", typeBreakdown);

        List<Map<String, Object>> dailyVolume = new ArrayList<>();
        for (int i = 6; i >= 0; i--) {
            LocalDateTime dayStart = LocalDateTime.now().minusDays(i).toLocalDate().atStartOfDay();
            LocalDateTime dayEnd = dayStart.plusDays(1);

            List<Transaction> dayTransactions = transactionRepository
                    .findByTimestampBetween(dayStart, dayEnd);

            BigDecimal dayTotal = dayTransactions.stream()
                    .filter(t -> "COMPLETED".equals(t.getStatus()) && t.getAmount() != null)
                    .map(Transaction::getAmount)
                    .reduce(BigDecimal.ZERO, BigDecimal::add);

            Map<String, Object> dayData = new LinkedHashMap<>();
            dayData.put("date", dayStart.toLocalDate().toString());
            dayData.put("volume", dayTotal);
            dayData.put("count", dayTransactions.size());
            dailyVolume.add(dayData);
        }
        metrics.put("dailyVolume", dailyVolume);

        return metrics;
    }

    public Page<Transaction> getAllTransactions(int page, int size, String status) {
        PageRequest pageRequest = PageRequest.of(page, size, Sort.by("timestamp").descending());
        if (status != null && !status.isEmpty()) {
            return transactionRepository.findByStatus(status, pageRequest);
        }
        return transactionRepository.findAll(pageRequest);
    }

    public Page<User> getAllUsers(int page, int size) {
        return userRepository.findAll(PageRequest.of(page, size, Sort.by("id").descending()));
    }

    public Map<String, Object> getUserDetail(Long userId) {
        User user = userRepository.findById(userId)
                .orElseThrow(() -> new RuntimeException("User not found"));

        List<Transaction> userTransactions = transactionRepository.findByUserId(userId);

        BigDecimal totalVolume = userTransactions.stream()
                .filter(t -> "COMPLETED".equals(t.getStatus()) && t.getAmount() != null)
                .map(Transaction::getAmount)
                .reduce(BigDecimal.ZERO, BigDecimal::add);

        Map<String, Object> detail = new LinkedHashMap<>();
        detail.put("user", user);
        detail.put("totalTransactions", userTransactions.size());
        detail.put("totalVolume", totalVolume);
        detail.put("recentTransactions", userTransactions.stream()
                .sorted(Comparator.comparing(Transaction::getTimestamp, Comparator.nullsLast(Comparator.reverseOrder())))
                .limit(10)
                .toList());

        return detail;
    }

    public Map<String, Object> getMerchantMetrics() {
        List<Merchant> merchants = merchantRepository.findAll();

        Map<String, Long> statusBreakdown = new LinkedHashMap<>();
        BigDecimal pendingSettlement = BigDecimal.ZERO;
        for (Merchant merchant : merchants) {
            statusBreakdown.merge(statusOf(merchant), 1L, Long::sum);
            if (merchant.getPendingSettlement() != null) {
                pendingSettlement = pendingSettlement.add(merchant.getPendingSettlement());
            }
        }

        Map<String, Object> metrics = new LinkedHashMap<>();
        metrics.put("totalMerchants", merchants.size());
        metrics.put("sandboxMerchants", statusBreakdown.getOrDefault("SANDBOX", 0L));
        metrics.put("pendingApproval", statusBreakdown.getOrDefault("PENDING", 0L));
        metrics.put("liveMerchants", statusBreakdown.getOrDefault("ACTIVE", 0L));
        metrics.put("suspendedMerchants", statusBreakdown.getOrDefault("SUSPENDED", 0L));
        metrics.put("statusBreakdown", statusBreakdown);
        metrics.put("checkoutSessions", checkoutSessionRepository.count());
        metrics.put("failedWebhooks", webhookDeliveryLogRepository.findByStatus(
                "FAILED", PageRequest.of(0, 1)).getTotalElements());
        metrics.put("pendingSettlement", pendingSettlement);
        metrics.put("apiUsers", merchants.stream().filter(m -> m.getEncryptedSecretKey() != null).count());
        metrics.put("realApiUsers", merchants.stream().filter(m -> "ACTIVE".equals(statusOf(m))).count());
        metrics.put("sandboxApiUsers", merchants.stream().filter(m -> "SANDBOX".equals(statusOf(m))).count());
        return metrics;
    }

    public Page<Merchant> getAllMerchants(int page, int size, String status) {
        PageRequest pageRequest = PageRequest.of(page, size, Sort.by("createdAt").descending());
        if (status != null && !status.isBlank()) {
            return merchantRepository.findByStatus(status, pageRequest);
        }
        return merchantRepository.findAll(pageRequest);
    }

    public Map<String, Object> getMerchantDetail(Long merchantId) {
        Merchant merchant = merchantRepository.findById(merchantId)
                .orElseThrow(() -> new RuntimeException("Merchant not found"));

        var sessions = checkoutSessionRepository.findByMerchantIdOrderByCreatedAtDesc(merchantId);
        Map<String, Long> sessionStatus = new LinkedHashMap<>();
        BigDecimal completedVolume = BigDecimal.ZERO;
        for (var session : sessions) {
            sessionStatus.merge(session.getStatus() != null ? session.getStatus() : "UNKNOWN", 1L, Long::sum);
            if ("COMPLETED".equals(session.getStatus()) && session.getAmount() != null) {
                completedVolume = completedVolume.add(session.getAmount());
            }
        }

        Map<String, Object> detail = new LinkedHashMap<>();
        detail.put("merchant", merchant);
        detail.put("checkoutSessions", sessions.size());
        detail.put("sessionStatus", sessionStatus);
        detail.put("completedCheckoutVolume", completedVolume);
        detail.put("failedWebhooks", webhookDeliveryLogRepository.countByMerchantIdAndStatus(merchantId, "FAILED"));
        detail.put("recentSessions", sessions.stream().limit(10).toList());
        return detail;
    }

    public Merchant updateMerchantApproval(Long merchantId, String status, String kycStatus, BigDecimal feePercent) {
        Merchant merchant = merchantRepository.findById(merchantId)
                .orElseThrow(() -> new RuntimeException("Merchant not found"));

        if (status != null && !status.isBlank()) {
            merchant.setStatus(status.toUpperCase(Locale.ROOT));
        }
        if (kycStatus != null && !kycStatus.isBlank()) {
            merchant.setKycStatus(kycStatus.toUpperCase(Locale.ROOT));
        }
        if (feePercent != null && feePercent.compareTo(BigDecimal.ZERO) > 0) {
            merchant.setFeePercent(feePercent);
        }
        return merchantRepository.save(merchant);
    }

    private String statusOf(Merchant merchant) {
        return merchant.getStatus() != null ? merchant.getStatus().toUpperCase(Locale.ROOT) : "UNKNOWN";
    }
}
