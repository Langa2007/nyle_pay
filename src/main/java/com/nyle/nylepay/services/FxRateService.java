package com.nyle.nylepay.services;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Service;
import org.springframework.web.client.RestTemplate;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.time.Duration;
import java.util.HashMap;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Real-time FX rate service.
 *
 * Architecture:
 *   1. Primary source  — ExchangeRate-API (fiat: KES, USD, EUR, GBP)
 *   2. Secondary source — CoinGecko free tier (crypto: BTC, ETH, USDT, USDC, DAI)
 *   3. Redis cache     — 10-min TTL; every instance reads the same rates
 *   4. In-memory cache — last known good rate; survives Redis unavailability
 *   5. Static fallback — only used on very first start if all sources fail
 *
 * Refresh:
 *   Rates are refreshed every 5 minutes via @Scheduled.
 *   The scheduler is driven by Spring's task executor, not a blocking HTTP call on the
 *   hot path — quote/execute calls always read from cache.
 */
@Service
public class FxRateService {

    private static final Logger log = LoggerFactory.getLogger(FxRateService.class);

    // Redis key prefix
    private static final String REDIS_PREFIX = "fx:rate:";
    private static final Duration CACHE_TTL  = Duration.ofMinutes(10);

    // Static last-resort fallbacks (used only when all API sources fail on first boot)
    private static final Map<String, BigDecimal> STATIC_FALLBACK = Map.of(
            "KSH_USD",  BigDecimal.valueOf(0.0077),
            "USD_KSH",  BigDecimal.valueOf(129.5),
            "USDT_KSH", BigDecimal.valueOf(129.5),
            "USDC_KSH", BigDecimal.valueOf(129.5),
            "DAI_KSH",  BigDecimal.valueOf(129.5),
            "KSH_USDT", BigDecimal.valueOf(0.0077),
            "KSH_USDC", BigDecimal.valueOf(0.0077),
            "ETH_KSH",  BigDecimal.valueOf(450000),
            "BTC_KSH",  BigDecimal.valueOf(13000000)
    );

    // Stablecoins whose USD price is always 1.0
    private static final Set<String> STABLECOINS = Set.of("USDT", "USDC", "DAI");

    @Value("${exchangerate.api.key:}")
    private String exchangeRateApiKey;

    @Value("${coingecko.api.key:}")
    private String coingeckoApiKey;

    private final StringRedisTemplate redisTemplate;
    private final ObjectMapper objectMapper = new ObjectMapper();
    private final RestTemplate restTemplate = new RestTemplate();

    // In-memory last-known-good — keyed as "FROM_TO"
    private final Map<String, BigDecimal> lastKnown = new ConcurrentHashMap<>(STATIC_FALLBACK);

    public FxRateService(StringRedisTemplate redisTemplate) {
        this.redisTemplate = redisTemplate;
    }

    /**
     * Returns the exchange rate from {@code from} to {@code to}.
     * Always returns a non-null, non-zero value (falls back through the chain).
     */
    public BigDecimal getRate(String from, String to) {
        if (from == null || to == null) return BigDecimal.ONE;
        String f = normalise(from);
        String t = normalise(to);
        if (f.equals(t)) return BigDecimal.ONE;

        // 1. Try Redis
        String redisKey = REDIS_PREFIX + f + "_" + t;
        String cached = safeRedisGet(redisKey);
        if (cached != null) {
            try { return new BigDecimal(cached); } catch (NumberFormatException ignored) {}
        }

        // 2. Try inverse from Redis
        String inverseKey = REDIS_PREFIX + t + "_" + f;
        String inverseCached = safeRedisGet(inverseKey);
        if (inverseCached != null) {
            try {
                BigDecimal inv = new BigDecimal(inverseCached);
                if (inv.compareTo(BigDecimal.ZERO) > 0) {
                    BigDecimal rate = BigDecimal.ONE.divide(inv, 8, RoundingMode.HALF_UP);
                    cacheRate(f, t, rate);
                    return rate;
                }
            } catch (NumberFormatException ignored) {}
        }

        // 3. In-memory last known
        String key = f + "_" + t;
        if (lastKnown.containsKey(key)) {
            return lastKnown.get(key);
        }
        String inverseInMemKey = t + "_" + f;
        if (lastKnown.containsKey(inverseInMemKey)) {
            BigDecimal inv = lastKnown.get(inverseInMemKey);
            if (inv.compareTo(BigDecimal.ZERO) > 0) {
                return BigDecimal.ONE.divide(inv, 8, RoundingMode.HALF_UP);
            }
        }

        // 4. Try deriving through USD
        BigDecimal fromToUsd = toUsdRate(f);
        BigDecimal toFromUsd = toUsdRate(t);
        if (fromToUsd != null && toFromUsd != null && toFromUsd.compareTo(BigDecimal.ZERO) > 0) {
            BigDecimal rate = fromToUsd.divide(toFromUsd, 8, RoundingMode.HALF_UP);
            cacheRate(f, t, rate);
            return rate;
        }

        log.warn("FxRateService: no rate found for {}/{}, returning 1.0", from, to);
        return BigDecimal.ONE;
    }

    /**
     * Scheduled refresh — runs every 5 minutes.
     * Fetches fiat rates (ExchangeRate-API) and crypto rates (CoinGecko) in sequence.
     */
    @Scheduled(fixedRateString = "${fx.refresh.interval-ms:300000}", initialDelay = 0)
    public void refreshRates() {
        log.debug("FxRateService: refreshing rates from external APIs");
        refreshFiatRates();
        refreshCryptoRates();
    }

    // ── Fiat: ExchangeRate-API ─────────────────────────────────────────────────

    private void refreshFiatRates() {
        // ExchangeRate-API v6 free tier doesn't require a key; key unlocks higher limits
        String url = exchangeRateApiKey != null && !exchangeRateApiKey.isBlank()
                ? "https://v6.exchangerate-api.com/v6/" + exchangeRateApiKey + "/latest/USD"
                : "https://open.er-api.com/v6/latest/USD";
        try {
            String response = restTemplate.getForObject(url, String.class);
            JsonNode root = objectMapper.readTree(response);
            JsonNode rates = root.path("rates");
            if (rates.isMissingNode()) {
                log.warn("FxRateService: ExchangeRate-API response missing 'rates' field");
                return;
            }
            // KES / USD
            double kesPerUsd = rates.path("KES").asDouble(0);
            if (kesPerUsd > 0) {
                BigDecimal usdToKes = BigDecimal.valueOf(kesPerUsd).setScale(4, RoundingMode.HALF_UP);
                BigDecimal kesToUsd = BigDecimal.ONE.divide(usdToKes, 8, RoundingMode.HALF_UP);
                cacheRate("USD", "KSH", usdToKes);
                cacheRate("USD", "KES", usdToKes);
                cacheRate("KSH", "USD", kesToUsd);
                cacheRate("KES", "USD",  kesToUsd);
                // Stablecoins ~ USD
                for (String stable : STABLECOINS) {
                    cacheRate(stable, "KSH", usdToKes);
                    cacheRate("KSH", stable, kesToUsd);
                }
            }
            log.info("FxRateService: fiat rates updated — KES/USD={}", kesPerUsd > 0 ? kesPerUsd : "unavailable");
        } catch (Exception e) {
            log.warn("FxRateService: fiat rate refresh failed ({}), using last known", e.getMessage());
        }
    }

    // ── Crypto: CoinGecko ─────────────────────────────────────────────────────

    private void refreshCryptoRates() {
        // CoinGecko free endpoint (vs_currencies=kes,usd)
        String url = "https://api.coingecko.com/api/v3/simple/price" +
                "?ids=ethereum,bitcoin,tether,usd-coin,dai" +
                "&vs_currencies=usd,kes";
        try {
            Map<String, String> headers = new HashMap<>();
            if (coingeckoApiKey != null && !coingeckoApiKey.isBlank()) {
                headers.put("x-cg-demo-api-key", coingeckoApiKey);
            }
            org.springframework.http.HttpHeaders httpHeaders = new org.springframework.http.HttpHeaders();
            headers.forEach(httpHeaders::set);
            org.springframework.http.HttpEntity<Void> entity = new org.springframework.http.HttpEntity<>(httpHeaders);
            String response = restTemplate.exchange(
                    url, org.springframework.http.HttpMethod.GET, entity, String.class).getBody();
            JsonNode root = objectMapper.readTree(response);

            parseAndCache(root, "ethereum", "ETH");
            parseAndCache(root, "bitcoin",  "BTC");
            // USDT/USDC/DAI are pegged — refresh via fiat path, not needed here

            log.info("FxRateService: crypto rates updated from CoinGecko");
        } catch (Exception e) {
            log.warn("FxRateService: crypto rate refresh failed ({}), using last known", e.getMessage());
        }
    }

    private void parseAndCache(JsonNode root, String geckoId, String symbol) {
        JsonNode node = root.path(geckoId);
        if (node.isMissingNode()) return;

        double usdPrice = node.path("usd").asDouble(0);
        double kesPrice = node.path("kes").asDouble(0);

        if (usdPrice > 0) {
            cacheRate(symbol, "USD", BigDecimal.valueOf(usdPrice).setScale(4, RoundingMode.HALF_UP));
            cacheRate("USD", symbol, BigDecimal.ONE.divide(BigDecimal.valueOf(usdPrice), 8, RoundingMode.HALF_UP));
        }
        if (kesPrice > 0) {
            cacheRate(symbol, "KSH", BigDecimal.valueOf(kesPrice).setScale(2, RoundingMode.HALF_UP));
            cacheRate("KSH", symbol, BigDecimal.ONE.divide(BigDecimal.valueOf(kesPrice), 8, RoundingMode.HALF_UP));
        }
    }

    // ── Helpers ───────────────────────────────────────────────────────────────

    private void cacheRate(String from, String to, BigDecimal rate) {
        String key = from + "_" + to;
        lastKnown.put(key, rate);
        try {
            redisTemplate.opsForValue().set(REDIS_PREFIX + key, rate.toPlainString(), CACHE_TTL);
        } catch (Exception e) {
            log.debug("FxRateService: Redis write failed for {} — continuing with in-memory only", key);
        }
    }

    /** Returns the rate of {@code asset} expressed in USD, or null if unknown. */
    private BigDecimal toUsdRate(String asset) {
        if ("USD".equals(asset)) return BigDecimal.ONE;
        if (STABLECOINS.contains(asset)) return BigDecimal.ONE;
        String k = asset + "_USD";
        if (lastKnown.containsKey(k)) return lastKnown.get(k);
        String rk = safeRedisGet(REDIS_PREFIX + k);
        if (rk != null) { try { return new BigDecimal(rk); } catch (NumberFormatException ignored) {} }
        return null;
    }

    private String safeRedisGet(String key) {
        try { return redisTemplate.opsForValue().get(key); }
        catch (Exception e) { return null; }
    }

    private String normalise(String asset) {
        if (asset == null) return "";
        String upper = asset.trim().toUpperCase();
        return "KES".equals(upper) ? "KSH" : upper;
    }
}
