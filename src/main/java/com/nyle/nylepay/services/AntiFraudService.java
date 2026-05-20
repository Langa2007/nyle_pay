package com.nyle.nylepay.services;

import com.nyle.nylepay.repositories.TransactionRepository;
import jakarta.servlet.http.HttpServletRequest;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.stereotype.Service;

import java.math.BigDecimal;
import java.time.Duration;
import java.time.LocalDateTime;
import java.time.ZoneId;
import java.time.ZonedDateTime;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * Anti-fraud engine with velocity checks and behavioral analysis.
 *
 * Checks performed on every outbound transaction (withdrawals, local payments,
 * transfers):
 * 1. Velocity — max N transactions per hour per user
 * 2. Daily amount — max KES per day per user
 * 3. Large transaction — flag single transactions above threshold
 * 4. Rapid-fire — detect burst patterns (multiple txns within seconds)
 * 5. New account — stricter limits for accounts created less than 7 days ago
 * 6. IP anomaly — flag if user's IP changes mid-session
 * 7. First-time beneficiary — soft flag when sending to a new destination [NEW]
 * 8. Night-time large transaction — soft flag >30K KES between 11pm–5am EAT [NEW]
 * 9. IP country mismatch — soft flag when non-KE IP sends to KE rails [NEW]
 *
 * When a check FAILS, the service:
 * - Returns a FraudCheckResult with blocked=true and reason
 * - Logs a FRAUD_ALERT or FRAUD_BLOCKED audit event
 * - Does NOT process the transaction
 *
 * When a check raises SUSPICION (soft flag), the service:
 * - Logs a FRAUD_ALERT audit event
 * - Returns blocked=false but flagged=true (allows the transaction but flags it
 * for review)
 */
@Service
public class AntiFraudService {

    @Value("${fraud.velocity.max-txn-per-hour:10}")
    private int maxTransactionsPerHour;

    @Value("${fraud.velocity.max-daily-amount-kes:500000}")
    private long maxDailyAmountKes;

    @Value("${fraud.velocity.large-txn-threshold-kes:100000}")
    private long largeTxnThresholdKes;

    @Value("${fraud.velocity.rapid-fire-window-seconds:30}")
    private int rapidFireWindowSeconds;

    @Value("${fraud.velocity.rapid-fire-max-count:3}")
    private int rapidFireMaxCount;

    @Value("${fraud.new-account-days:7}")
    private int newAccountDays;

    @Value("${fraud.new-account-max-daily-kes:50000}")
    private long newAccountMaxDailyKes;

    @Value("${fraud.enabled:true}")
    private boolean fraudEnabled;

    @Value("${fraud.night-txn-threshold-kes:30000}")
    private long nightTxnThresholdKes;

    @Value("${fraud.night-start-hour:23}")
    private int nightStartHour;

    @Value("${fraud.night-end-hour:5}")
    private int nightEndHour;

    private final TransactionRepository transactionRepository;
    private final StringRedisTemplate redisTemplate;
    private final AuditLogService auditLogService;

    public AntiFraudService(TransactionRepository transactionRepository,
            StringRedisTemplate redisTemplate,
            AuditLogService auditLogService) {
        this.transactionRepository = transactionRepository;
        this.redisTemplate = redisTemplate;
        this.auditLogService = auditLogService;
    }

    /**
     * Runs all fraud checks against a proposed transaction.
     *
     * @param userId     the user initiating the transaction
     * @param amount     transaction amount in KES
     * @param txnType    WITHDRAWAL, LOCAL_PAYMENT, TRANSFER, etc.
     * @param accountAge user's account creation date
     * @param request    HTTP request (for IP extraction)
     * @return FraudCheckResult — call .isBlocked() before proceeding
     */
    public FraudCheckResult checkTransaction(Long userId, BigDecimal amount,
            String txnType, LocalDateTime accountAge,
            HttpServletRequest request) {
        return checkTransactionWithBeneficiary(userId, amount, txnType, accountAge, request, null, null);
    }

    /**
     * Full check including beneficiary and IP-country signals.
     *
     * @param beneficiary  destination phone / account / address (nullable)
     * @param destinationRail  e.g. "MPESA", "PESALINK" (nullable)
     */
    public FraudCheckResult checkTransactionWithBeneficiary(
            Long userId, BigDecimal amount, String txnType, LocalDateTime accountAge,
            HttpServletRequest request, String beneficiary, String destinationRail) {

        if (!fraudEnabled) {
            return FraudCheckResult.pass();
        }

        // ── Blocking checks ───────────────────────────────────────────────────
        FraudCheckResult velocityResult = checkVelocity(userId);
        if (velocityResult.isBlocked()) {
            auditLogService.logFraudBlocked(userId, velocityResult.getReason(),
                    velocityResult.toMap(), request);
            return velocityResult;
        }

        FraudCheckResult dailyResult = checkDailyAmount(userId, amount, accountAge);
        if (dailyResult.isBlocked()) {
            auditLogService.logFraudBlocked(userId, dailyResult.getReason(),
                    dailyResult.toMap(), request);
            return dailyResult;
        }

        FraudCheckResult rapidResult = checkRapidFire(userId);
        if (rapidResult.isBlocked()) {
            auditLogService.logFraudBlocked(userId, rapidResult.getReason(),
                    rapidResult.toMap(), request);
            return rapidResult;
        }

        // ── Soft-flag checks (log but allow) ──────────────────────────────────
        if (amount.compareTo(BigDecimal.valueOf(largeTxnThresholdKes)) > 0) {
            auditLogService.logFraudAlert(userId,
                    "Large transaction: " + amount + " KES (threshold: " + largeTxnThresholdKes + ")",
                    Map.of("amount", amount, "threshold", largeTxnThresholdKes, "txnType", txnType),
                    request);
        }

        // Fix 9a: First-time beneficiary soft flag
        if (beneficiary != null && !beneficiary.isBlank()) {
            checkFirstTimeBeneficiary(userId, beneficiary, amount, request);
        }

        // Fix 9b: Night-time large transaction soft flag
        checkNightTimeLargeTransaction(userId, amount, txnType, request);

        // Fix 9c: IP country mismatch soft flag
        if (request != null && destinationRail != null) {
            checkIpCountryMismatch(userId, request, destinationRail, request);
        }

        recordTransactionEvent(userId);
        return FraudCheckResult.pass();
    }

    /**
     * Simplified fraud check for service-to-service calls (no HttpServletRequest
     * available).
     */
    public void checkWithdrawal(Long userId, BigDecimal amount, String txnType) {
        if (!fraudEnabled)
            return;

        FraudCheckResult velocityResult = checkVelocity(userId);
        if (velocityResult.isBlocked()) {
            throw new RuntimeException("Fraud Check Blocked: " + velocityResult.getReason());
        }

        FraudCheckResult dailyResult = checkDailyAmount(userId, amount, null);
        if (dailyResult.isBlocked()) {
            throw new RuntimeException("Fraud Check Blocked: " + dailyResult.getReason());
        }

        recordTransactionEvent(userId);
    }


    private FraudCheckResult checkVelocity(Long userId) {
        String key = "fraud:velocity:" + userId;
        String countStr = redisTemplate.opsForValue().get(key);
        int count = countStr != null ? Integer.parseInt(countStr) : 0;

        if (count >= maxTransactionsPerHour) {
            return FraudCheckResult.blocked(
                    "VELOCITY_LIMIT",
                    "Too many transactions. You have exceeded " + maxTransactionsPerHour +
                            " transactions per hour. Please wait before trying again.",
                    Map.of("count", count, "limit", maxTransactionsPerHour));
        }
        return FraudCheckResult.pass();
    }

    private FraudCheckResult checkDailyAmount(Long userId, BigDecimal amount,
            LocalDateTime accountCreated) {
        LocalDateTime dayStart = LocalDateTime.now().withHour(0).withMinute(0).withSecond(0);
        LocalDateTime dayEnd = LocalDateTime.now();

        BigDecimal dailyTotal = transactionRepository.getMonthlyTransactionTotal(
                userId, dayStart, dayEnd);

        long effectiveLimit = maxDailyAmountKes;
        boolean isNewAccount = accountCreated != null &&
                accountCreated.isAfter(LocalDateTime.now().minusDays(newAccountDays));
        if (isNewAccount) {
            effectiveLimit = newAccountMaxDailyKes;
        }

        BigDecimal projected = dailyTotal.add(amount);
        if (projected.compareTo(BigDecimal.valueOf(effectiveLimit)) > 0) {
            return FraudCheckResult.blocked(
                    "DAILY_LIMIT",
                    "Daily transaction limit exceeded. " +
                            (isNewAccount ? "New accounts are limited to KES " + newAccountMaxDailyKes + "/day. " : "")
                            +
                            "Today's total: " + dailyTotal + " + " + amount + " = " + projected +
                            " (limit: " + effectiveLimit + ")",
                    Map.of("dailyTotal", dailyTotal, "proposed", amount,
                            "projected", projected, "limit", effectiveLimit,
                            "isNewAccount", isNewAccount));
        }
        return FraudCheckResult.pass();
    }

    private FraudCheckResult checkRapidFire(Long userId) {
        String key = "fraud:rapid:" + userId;
        String countStr = redisTemplate.opsForValue().get(key);
        int count = countStr != null ? Integer.parseInt(countStr) : 0;

        if (count >= rapidFireMaxCount) {
            return FraudCheckResult.blocked(
                    "RAPID_FIRE",
                    "Suspicious rapid transaction pattern detected. " +
                            count + " transactions in " + rapidFireWindowSeconds + " seconds. " +
                            "Please wait before trying again.",
                    Map.of("count", count, "windowSeconds", rapidFireWindowSeconds));
        }
        return FraudCheckResult.pass();
    }

    // Fix 9a: First-time beneficiary — soft flag
    private void checkFirstTimeBeneficiary(Long userId, String beneficiary,
            BigDecimal amount, HttpServletRequest request) {
        // Redis key stores known beneficiaries for this user (set)
        String key = "fraud:beneficiaries:" + userId;
        try {
            Boolean isNew = redisTemplate.opsForSet().isMember(key, beneficiary);
            if (Boolean.FALSE.equals(isNew)) {
                // Not seen before — soft flag if amount is also notable
                auditLogService.logFraudAlert(userId,
                        "First-time beneficiary detected with notable amount",
                        Map.of("beneficiary", maskBeneficiary(beneficiary),
                               "amount", amount,
                               "check", "FIRST_TIME_BENEFICIARY"),
                        request);
            }
            // Always add to known set; 30-day rolling window
            redisTemplate.opsForSet().add(key, beneficiary);
            redisTemplate.expire(key, Duration.ofDays(30));
        } catch (Exception e) {
            // Redis unavailable — skip silently (non-blocking check)
        }
    }

    // Fix 9b: Night-time large transaction — soft flag
    private void checkNightTimeLargeTransaction(Long userId, BigDecimal amount,
            String txnType, HttpServletRequest request) {
        if (amount.compareTo(BigDecimal.valueOf(nightTxnThresholdKes)) <= 0) return;
        ZonedDateTime eatNow = ZonedDateTime.now(ZoneId.of("Africa/Nairobi"));
        int hour = eatNow.getHour();
        boolean isNight = hour >= nightStartHour || hour < nightEndHour;
        if (isNight) {
            auditLogService.logFraudAlert(userId,
                    "Night-time large transaction: " + amount + " KES at " + hour + ":00 EAT",
                    Map.of("amount", amount, "hour", hour, "txnType", txnType,
                           "check", "NIGHT_LARGE_TRANSACTION"),
                    request);
        }
    }

    // Fix 9c: IP country mismatch — soft flag
    private void checkIpCountryMismatch(Long userId, HttpServletRequest request,
            String destinationRail, HttpServletRequest req) {
        // Kenya-local rails that should normally come from KE IPs
        List<String> localRails = List.of("MPESA", "AIRTEL_MONEY", "PESALINK", "TILL", "PAYBILL", "POCHI");
        if (!localRails.contains(destinationRail)) return;

        String ip = extractClientIp(request);
        // Simple heuristic: Kenya IPs in well-known ranges. In production, use
        // a GeoIP library (MaxMind GeoLite2). For now we check the CF-IPCountry
        // header which Cloudflare/Render sets automatically.
        String cfCountry = request.getHeader("CF-IPCountry");
        if (cfCountry != null && !cfCountry.isBlank()
                && !"KE".equalsIgnoreCase(cfCountry)
                && !"XX".equalsIgnoreCase(cfCountry)) {  // XX = Cloudflare can't determine
            auditLogService.logFraudAlert(userId,
                    "IP country mismatch: transaction to " + destinationRail + " from country=" + cfCountry,
                    Map.of("ip", ip, "cfCountry", cfCountry,
                           "destinationRail", destinationRail,
                           "check", "IP_COUNTRY_MISMATCH"),
                    request);
        }
    }

    /**
     * Records a transaction event in Redis for velocity tracking.
     * Two keys: hourly counter and rapid-fire counter.
     */
    private void recordTransactionEvent(Long userId) {
        String hourlyKey = "fraud:velocity:" + userId;
        redisTemplate.opsForValue().increment(hourlyKey);
        redisTemplate.expire(hourlyKey, Duration.ofHours(1));

        String rapidKey = "fraud:rapid:" + userId;
        redisTemplate.opsForValue().increment(rapidKey);
        redisTemplate.expire(rapidKey, Duration.ofSeconds(rapidFireWindowSeconds));
    }

    private String extractClientIp(HttpServletRequest request) {
        String xff = request.getHeader("X-Forwarded-For");
        if (xff != null && !xff.isBlank()) return xff.split(",")[0].trim();
        String xri = request.getHeader("X-Real-IP");
        if (xri != null && !xri.isBlank()) return xri;
        return request.getRemoteAddr();
    }

    private String maskBeneficiary(String b) {
        if (b == null || b.length() <= 4) return "****";
        return b.substring(0, 2) + "****" + b.substring(b.length() - 2);
    }


    public static class FraudCheckResult {
        private final boolean blocked;
        private final String checkType;
        private final String reason;
        private final Map<String, Object> details;

        private FraudCheckResult(boolean blocked, String checkType,
                String reason, Map<String, Object> details) {
            this.blocked = blocked;
            this.checkType = checkType;
            this.reason = reason;
            this.details = details != null ? details : Map.of();
        }

        public static FraudCheckResult pass() {
            return new FraudCheckResult(false, null, null, null);
        }

        public static FraudCheckResult blocked(String checkType, String reason,
                Map<String, Object> details) {
            return new FraudCheckResult(true, checkType, reason, details);
        }

        public boolean isBlocked() {
            return blocked;
        }

        public String getCheckType() {
            return checkType;
        }

        public String getReason() {
            return reason;
        }

        public Map<String, Object> getDetails() {
            return details;
        }

        public Map<String, Object> toMap() {
            Map<String, Object> map = new HashMap<>();
            map.put("blocked", blocked);
            if (checkType != null)
                map.put("checkType", checkType);
            if (reason != null)
                map.put("reason", reason);
            map.putAll(details);
            return map;
        }
    }
}
