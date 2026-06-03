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
import org.springframework.security.crypto.password.PasswordEncoder;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.time.LocalDateTime;
import java.time.LocalDate;
import java.time.LocalTime;
import java.util.*;

@Service
public class AdminService {

    private final UserRepository userRepository;
    private final TransactionRepository transactionRepository;
    private final MerchantRepository merchantRepository;
    private final CheckoutSessionRepository checkoutSessionRepository;
    private final WebhookDeliveryLogRepository webhookDeliveryLogRepository;
    private final PasswordEncoder passwordEncoder;

    public AdminService(UserRepository userRepository,
                        TransactionRepository transactionRepository,
                        MerchantRepository merchantRepository,
                        CheckoutSessionRepository checkoutSessionRepository,
                        WebhookDeliveryLogRepository webhookDeliveryLogRepository,
                        PasswordEncoder passwordEncoder) {
        this.userRepository = userRepository;
        this.transactionRepository = transactionRepository;
        this.merchantRepository = merchantRepository;
        this.checkoutSessionRepository = checkoutSessionRepository;
        this.webhookDeliveryLogRepository = webhookDeliveryLogRepository;
        this.passwordEncoder = passwordEncoder;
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

    public Map<String, Object> searchUserPrivacySafe(String identifierType, String identifier) {
        User user = resolveUser(identifierType, identifier);
        return privacySafeUser(user);
    }

    public Map<String, Object> getTransactionRecord(String identifierType, String identifier,
                                                    LocalDate startDate, LocalDate endDate,
                                                    String purpose, String authorityReference) {
        if (startDate == null || endDate == null) {
            throw new RuntimeException("startDate and endDate are required");
        }
        if (endDate.isBefore(startDate)) {
            throw new RuntimeException("endDate cannot be before startDate");
        }
        if (purpose == null || purpose.isBlank()) {
            throw new RuntimeException("purpose is required");
        }

        User user = resolveUser(identifierType, identifier);
        LocalDateTime start = startDate.atStartOfDay();
        LocalDateTime end = endDate.atTime(LocalTime.MAX);
        List<Transaction> records = transactionRepository.findByUserIdAndTimestampBetween(user.getId(), start, end);

        Map<String, BigDecimal> volumeByCurrency = new LinkedHashMap<>();
        Map<String, Long> statusBreakdown = new LinkedHashMap<>();
        Map<String, Long> typeBreakdown = new LinkedHashMap<>();
        for (Transaction tx : records) {
            incrementCount(statusBreakdown, safe(tx.getStatus(), "UNKNOWN"));
            incrementCount(typeBreakdown, safe(tx.getType(), "UNKNOWN"));
            if (tx.getAmount() != null) {
                volumeByCurrency.merge(safe(tx.getCurrency(), "UNKNOWN"), tx.getAmount(), BigDecimal::add);
            }
        }

        Map<String, Object> response = new LinkedHashMap<>();
        response.put("generatedAt", LocalDateTime.now());
        response.put("purpose", purpose);
        response.put("authorityReference", safe(authorityReference, ""));
        response.put("period", Map.of("startDate", startDate, "endDate", endDate));
        response.put("user", privacySafeUser(user));
        response.put("recordCount", records.size());
        response.put("volumeByCurrency", volumeByCurrency);
        response.put("statusBreakdown", statusBreakdown);
        response.put("typeBreakdown", typeBreakdown);
        response.put("transactions", records.stream()
                .sorted(Comparator.comparing(Transaction::getTimestamp, Comparator.nullsLast(Comparator.naturalOrder())))
                .map(this::transactionRecordRow)
                .toList());
        return response;
    }

    @Transactional
    public Map<String, Object> eraseUserForGdpr(String identifierType, String identifier,
                                                String requestReference, String reason) {
        if (requestReference == null || requestReference.isBlank()) {
            throw new RuntimeException("requestReference is required");
        }
        if (reason == null || reason.isBlank()) {
            throw new RuntimeException("reason is required");
        }

        User user = resolveUser(identifierType, identifier);
        Long userId = user.getId();

        merchantRepository.findByUserId(userId).ifPresent(merchant -> {
            merchant.setStatus("SUSPENDED");
            merchant.setKycStatus("REJECTED");
            merchant.setBusinessName("GDPR erased merchant " + merchant.getId());
            merchant.setBusinessEmail("erased-merchant-" + merchant.getId() + "@nylepay.invalid");
            merchant.setWebhookUrl(null);
            merchant.setSettlementPhone(null);
            merchant.setSettlementBankAccount(null);
            merchant.setSettlementBankName(null);
            merchantRepository.save(merchant);
        });

        user.setFullName("GDPR erased user " + userId);
        user.setEmail("erased-user-" + userId + "-" + UUID.randomUUID() + "@nylepay.invalid");
        user.setPassword(passwordEncoder.encode(UUID.randomUUID().toString()));
        user.setEmailVerified(false);
        user.setEmailVerificationToken(null);
        user.setEmailVerificationExpiresAt(null);
        user.setAccountNumber(null);
        user.setMpesaNumber(null);
        user.setBankAccountNumber(null);
        user.setBankName(null);
        user.setBankVerificationStatus("NONE");
        user.setCryptoAddress(null);
        user.setKycStatus("ERASED");
        user.setKycProvider(null);
        user.setKycReference(null);
        user.setKycVerifiedAt(null);
        user.setOtpEnabled(false);
        user.setOtpSecret(null);
        user.setAppPinHash(null);
        user.setAppPinUpdatedAt(null);
        user.setAppLastUnlockAt(null);
        user.setFailedLoginAttempts(0);
        user.setLockoutUntil(null);
        user.setAccountStatus("GDPR_ERASED");
        user.setLegalHoldAuthority("GDPR");
        user.setLegalHoldReference(requestReference);
        user.setLegalHoldReason(reason);
        user.setLegalHoldUntil(null);
        user.setLegalHoldUpdatedAt(LocalDateTime.now());
        userRepository.save(user);

        return Map.of(
                "userId", userId,
                "status", "GDPR_ERASED",
                "requestReference", requestReference,
                "financialRecordsRetained", true,
                "message", "User personal data anonymized. Financial and audit records remain retained for legal/compliance obligations.");
    }

    public Map<String, Object> getMerchantMetrics() {
        List<Merchant> merchants = merchantRepository.findAll();

        Map<String, Long> statusBreakdown = new LinkedHashMap<>();
        BigDecimal pendingSettlement = BigDecimal.ZERO;
        for (Merchant merchant : merchants) {
            incrementCount(statusBreakdown, statusOf(merchant));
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
            incrementCount(sessionStatus, session.getStatus() != null ? session.getStatus() : "UNKNOWN");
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

    private void incrementCount(Map<String, Long> counts, String key) {
        Long existing = counts.get(key);
        counts.put(key, existing == null ? 1L : existing.longValue() + 1L);
    }

    private User resolveUser(String identifierType, String identifier) {
        if (identifier == null || identifier.isBlank()) {
            throw new RuntimeException("identifier is required");
        }

        String type = identifierType != null ? identifierType.trim().toUpperCase(Locale.ROOT) : "";
        String value = identifier.trim();

        Optional<User> user;
        switch (type) {
            case "USER_ID":
            case "ID":
                user = parseLong(value).flatMap(userRepository::findById);
                break;
            case "ACCOUNT_NUMBER":
                user = userRepository.findByAccountNumber(value.toUpperCase(Locale.ROOT));
                break;
            case "KYC_REFERENCE":
            case "ID_NUMBER":
                user = userRepository.findByKycReference(value);
                break;
            default:
                if (value.matches("\\d+")) {
                    user = parseLong(value).flatMap(userRepository::findById);
                } else if (value.toUpperCase(Locale.ROOT).startsWith("NPY")) {
                    user = userRepository.findByAccountNumber(value.toUpperCase(Locale.ROOT));
                } else {
                    user = userRepository.findByKycReference(value);
                }
                break;
        }

        return user.orElseThrow(() -> new RuntimeException("User not found for supplied identifier"));
    }

    private Optional<Long> parseLong(String value) {
        try {
            return Optional.of(Long.parseLong(value));
        } catch (NumberFormatException e) {
            return Optional.empty();
        }
    }

    private Map<String, Object> privacySafeUser(User user) {
        Map<String, Object> summary = new LinkedHashMap<>();
        summary.put("userId", user.getId());
        summary.put("accountStatus", safe(user.getAccountStatus(), "UNKNOWN"));
        summary.put("kycStatus", safe(user.getKycStatus(), "UNKNOWN"));
        summary.put("emailVerified", user.isEmailVerified());
        summary.put("createdAt", user.getCreatedAt());
        summary.put("accountNumberMasked", maskTail(user.getAccountNumber()));
        summary.put("emailMasked", maskEmail(user.getEmail()));
        summary.put("mpesaMasked", maskTail(user.getMpesaNumber()));
        summary.put("hasBankAccount", user.getBankAccountNumber() != null && !user.getBankAccountNumber().isBlank());
        summary.put("hasCryptoAddress", user.getCryptoAddress() != null && !user.getCryptoAddress().isBlank());
        summary.put("legalHold", user.getLegalHoldReference() != null ? Map.of(
                "authority", safe(user.getLegalHoldAuthority(), ""),
                "reference", safe(user.getLegalHoldReference(), ""),
                "until", user.getLegalHoldUntil() != null ? user.getLegalHoldUntil() : "") : null);
        return summary;
    }

    private Map<String, Object> transactionRecordRow(Transaction tx) {
        Map<String, Object> row = new LinkedHashMap<>();
        row.put("transactionId", tx.getId());
        row.put("transactionCode", tx.getTransactionCode());
        row.put("timestamp", tx.getTimestamp());
        row.put("type", tx.getType());
        row.put("provider", tx.getProvider());
        row.put("amount", tx.getAmount());
        row.put("currency", tx.getCurrency());
        row.put("status", tx.getStatus());
        row.put("sourceRail", tx.getSourceRail());
        row.put("destinationRail", tx.getDestinationRail());
        row.put("routeGroup", tx.getRouteGroup());
        row.put("externalId", tx.getExternalId());
        row.put("metadata", tx.getMetadata());
        return row;
    }

    private String maskTail(String value) {
        if (value == null || value.isBlank()) return "";
        int keep = Math.min(4, value.length());
        return "****" + value.substring(value.length() - keep);
    }

    private String maskEmail(String value) {
        if (value == null || value.isBlank() || !value.contains("@")) return "";
        String[] parts = value.split("@", 2);
        String prefix = parts[0].isBlank() ? "*" : parts[0].substring(0, 1) + "***";
        return prefix + "@" + parts[1];
    }

    private String safe(String value, String fallback) {
        return value == null || value.isBlank() ? fallback : value;
    }
}
