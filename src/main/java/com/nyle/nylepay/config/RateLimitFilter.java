package com.nyle.nylepay.config;

import io.github.bucket4j.Bandwidth;
import io.github.bucket4j.Bucket;
import io.github.bucket4j.BucketConfiguration;
import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;
import java.time.Duration;
import java.time.Instant;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Per-IP rate limiting filter using a token-bucket algorithm.
 *
 * Multi-instance safe:
 *   Rate counters are stored in Redis so all Render/Kubernetes instances
 *   share a single global rate limit per IP. Falls back to in-memory if Redis
 *   is unavailable (degrades gracefully — does not block traffic).
 *
 * Algorithm:
 *   Sliding window counter in Redis (INCR + EXPIRE) gives near-equivalent
 *   behaviour to token buckets without requiring the Bucket4j Redis extension
 *   (which needs a separate dependency). This keeps the pom.xml minimal.
 *
 * Endpoint tiers:
 *   /api/auth/**         — 20 req/min  (login brute-force)
 *   /api/payments/local — 15 req/min  (local payment abuse)
 *   /api/payments/**    — 30 req/min  (payment endpoints)
 *   /api/kyc/**         — 10 req/min  (KYC submissions)
 *   Everything else     — configurable (default 100)
 *
 * Webhook endpoints (/webhook/) are always excluded — they come from
 * Safaricom, Stripe, Flutterwave etc. and must not be rate-limited.
 */
@Component
public class RateLimitFilter extends OncePerRequestFilter {

    private static final Logger log = LoggerFactory.getLogger(RateLimitFilter.class);

    @Value("${rate.limit.enabled:true}")
    private boolean rateLimitEnabled;

    @Value("${rate.limit.requests-per-minute:100}")
    private int requestsPerMinute;

    private final StringRedisTemplate redisTemplate;

    // In-memory fallback — used when Redis is unavailable
    private final Map<String, InMemoryCounter> fallbackCounters = new ConcurrentHashMap<>();

    public RateLimitFilter(StringRedisTemplate redisTemplate) {
        this.redisTemplate = redisTemplate;
    }

    @Override
    protected void doFilterInternal(HttpServletRequest request,
                                    HttpServletResponse response,
                                    FilterChain filterChain) throws ServletException, IOException {

        if (!rateLimitEnabled) {
            filterChain.doFilter(request, response);
            return;
        }

        String path = request.getRequestURI();

        // Webhooks always bypass rate limiting
        if (path.contains("/webhook/")) {
            filterChain.doFilter(request, response);
            return;
        }

        String clientIp = extractClientIp(request);
        int limit = getLimitForPath(path);
        String bucketKey = "ratelimit:" + clientIp + ":" + getPathCategory(path);

        boolean allowed = checkAndIncrement(bucketKey, limit);
        if (allowed) {
            filterChain.doFilter(request, response);
        } else {
            log.warn("Rate limit exceeded: ip={} path={} limit={}/min", clientIp, path, limit);
            response.setStatus(HttpStatus.TOO_MANY_REQUESTS.value());
            response.setContentType("application/json");
            response.getWriter().write(
                "{\"success\":false,\"message\":\"Too many requests. Please slow down and try again in a minute.\"}"
            );
        }
    }

    /**
     * Increment counter in Redis with a 60-second TTL window.
     * Returns true if the request is within the limit.
     * Falls back to in-memory counter if Redis is unavailable.
     */
    private boolean checkAndIncrement(String key, int limit) {
        try {
            Long count = redisTemplate.opsForValue().increment(key);
            if (count != null && count == 1) {
                // First request in this window — set 60s expiry
                redisTemplate.expire(key, Duration.ofSeconds(60));
            }
            return count == null || count <= limit;
        } catch (Exception e) {
            // Redis unavailable — fall back to in-memory
            log.debug("RateLimitFilter: Redis unavailable, using in-memory fallback: {}", e.getMessage());
            return checkInMemory(key, limit);
        }
    }

    /** Simple in-memory sliding window fallback (single-instance only). */
    private boolean checkInMemory(String key, int limit) {
        long now = Instant.now().getEpochSecond();
        InMemoryCounter counter = fallbackCounters.compute(key, (k, existing) -> {
            if (existing == null || now - existing.windowStart >= 60) {
                return new InMemoryCounter(now, 1);
            }
            existing.count++;
            return existing;
        });
        return counter.count <= limit;
    }

    private int getLimitForPath(String path) {
        if (path.startsWith("/api/auth/"))              return 20;
        if (path.startsWith("/api/payments/local/"))    return 15;
        if (path.startsWith("/api/payments/"))          return 30;
        if (path.startsWith("/api/kyc/"))               return 10;
        return requestsPerMinute;
    }

    private String getPathCategory(String path) {
        if (path.startsWith("/api/auth/"))              return "auth";
        if (path.startsWith("/api/payments/local/"))    return "local";
        if (path.startsWith("/api/payments/"))          return "payments";
        if (path.startsWith("/api/kyc/"))               return "kyc";
        return "general";
    }

    private String extractClientIp(HttpServletRequest request) {
        String xff = request.getHeader("X-Forwarded-For");
        if (xff != null && !xff.isBlank()) return xff.split(",")[0].trim();
        String xri = request.getHeader("X-Real-IP");
        if (xri != null && !xri.isBlank()) return xri;
        return request.getRemoteAddr();
    }

    private static class InMemoryCounter {
        long windowStart;
        int count;
        InMemoryCounter(long windowStart, int count) {
            this.windowStart = windowStart;
            this.count = count;
        }
    }
}
