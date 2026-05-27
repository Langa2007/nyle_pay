package com.nyle.nylepay.services.routing;

import com.nyle.nylepay.dto.RouteRequest;
import com.nyle.nylepay.services.FxRateService;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.util.*;

@Service
public class RouteQuoteService {

    private final FxRateService fxRateService;
    private final RouteFeePolicy feePolicy;

    // Configurable supported countries — extend without code changes
    @Value("${nylepay.routing.supported-countries:KE}")
    private String supportedCountriesConfig;

    public RouteQuoteService(FxRateService fxRateService, RouteFeePolicy feePolicy) {
        this.fxRateService = fxRateService;
        this.feePolicy     = feePolicy;
    }

    public Map<String, Object> quote(RouteRequest request) {
        String sourceRail      = normalizeRail(request.getSourceRail());
        String destinationRail = normalizeRail(request.getDestinationRail());
        String sourceAsset     = normalizeAsset(request.getSourceAsset());
        String destinationAsset = normalizeAsset(
                request.getDestinationAsset() != null ? request.getDestinationAsset() : request.getSourceAsset());
        String country = normalizeCountry(request.getCountry());

        validateRoute(sourceRail, destinationRail, country);

        // Live rate from FxRateService (Redis-backed, auto-refreshed every 5 min)
        BigDecimal fxRate        = fxRateService.getRate(sourceAsset, destinationAsset);
        BigDecimal destinationAmount = request.getAmount().multiply(fxRate).setScale(2, RoundingMode.HALF_UP);
        RouteFeePolicy.FeeBreakdown fee = feePolicy.quote(
                sourceRail, destinationRail, destinationAmount, destinationAsset);
        BigDecimal nylePayFee    = fee.customerFee();
        BigDecimal providerCostEstimate = estimateNetworkFee(sourceRail, destinationRail, destinationAsset);
        BigDecimal networkFee    = BigDecimal.ZERO.setScale(2, RoundingMode.HALF_UP);
        BigDecimal netAmount     = destinationAmount;
        if (netAmount.compareTo(BigDecimal.ZERO) < 0) {
            netAmount = BigDecimal.ZERO;
        }

        Map<String, Object> quote = new LinkedHashMap<>();
        quote.put("route",             sourceRail + "_TO_" + destinationRail);
        quote.put("country",           country);
        quote.put("sourceRail",        sourceRail);
        quote.put("destinationRail",   destinationRail);
        quote.put("sourceAsset",       sourceAsset);
        quote.put("destinationAsset",  destinationAsset);
        quote.put("amountIn",          request.getAmount());
        quote.put("fxRate",            fxRate);
        quote.put("grossAmountOut",    destinationAmount);
        quote.put("nylePayFee",        nylePayFee);
        quote.put("baseFee",           fee.baseFee());
        quote.put("exciseDuty",        fee.exciseDuty());
        quote.put("vat",               fee.vat());
        quote.put("totalFee",          fee.customerFee());
        quote.put("totalDebit",        fee.totalDebit());
        quote.put("feePolicy",         fee.policy());
        quote.put("feeBreakdown",      fee.asMap());
        quote.put("feePercent",        feePolicy.getPercent(sourceRail, destinationRail, null));
        quote.put("networkFeeEstimate",networkFee);
        quote.put("providerCostEstimate",providerCostEstimate);
        quote.put("netAmountOut",      netAmount);
        quote.put("estimatedSpeed",    estimateSpeed(sourceRail, destinationRail));
        quote.put("settlementMode",    settlementMode(sourceRail, destinationRail));
        quote.put("legs",              buildLegs(sourceRail, destinationRail, sourceAsset, destinationAsset));
        quote.put("quoteExpiresAt",    java.time.LocalDateTime.now().plusMinutes(5).toString());
        quote.put("rateSource",        "live");
        quote.put("message",           "Quote valid for 5 minutes. FX rate is live and locked at execution start.");
        return quote;
    }

    // ── Validation ─────────────────────────────────────────────────────────────

    private void validateRoute(String sourceRail, String destinationRail, String country) {
        Set<String> supported = supportedCountries();
        if (!supported.contains(country)) {
            throw new IllegalArgumentException(
                    "Unsupported country: " + country + ". Supported: " + supported);
        }

        List<String> supportedRails = List.of(
                "NYLEPAY_WALLET", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK",
                "CARD", "VISA", "GLOBALPAY", "ONCHAIN", "CEX", "PAYPAL", "TILL", "PAYBILL", "POCHI", "MERCHANT");
        if (!supportedRails.contains(sourceRail)) {
            throw new IllegalArgumentException("Unsupported sourceRail: " + sourceRail);
        }
        if (!supportedRails.contains(destinationRail)) {
            throw new IllegalArgumentException("Unsupported destinationRail: " + destinationRail);
        }
    }

    private Set<String> supportedCountries() {
        Set<String> set = new LinkedHashSet<>();
        for (String c : supportedCountriesConfig.split(",")) {
            String trimmed = c.trim().toUpperCase();
            if (!trimmed.isEmpty()) set.add(trimmed);
        }
        return set.isEmpty() ? Set.of("KE") : set;
    }

    // ── Network fee estimates (flat KES amounts) ───────────────────────────────

    private BigDecimal estimateNetworkFee(String sourceRail, String destinationRail, String asset) {
        if ("MPESA".equals(destinationRail) || "AIRTEL_MONEY".equals(destinationRail)
                || "TILL".equals(destinationRail)
                || "PAYBILL".equals(destinationRail) || "POCHI".equals(destinationRail)) {
            return BigDecimal.valueOf(5);
        }
        if ("PESALINK".equals(destinationRail)) {
            return BigDecimal.valueOf(25);
        }
        if ("BANK".equals(destinationRail)) {
            return BigDecimal.valueOf(30);
        }
        if ("CARD".equals(sourceRail) || "CARD".equals(destinationRail)
                || "PAYPAL".equals(sourceRail) || "PAYPAL".equals(destinationRail)) {
            return BigDecimal.valueOf(45);
        }
        if ("ONCHAIN".equals(destinationRail) || "ONCHAIN".equals(sourceRail)) {
            return isKes(asset) ? BigDecimal.valueOf(150) : BigDecimal.valueOf(1);
        }
        return BigDecimal.ZERO;
    }

    // ── Route metadata ─────────────────────────────────────────────────────────

    private List<Map<String, Object>> buildLegs(String sourceRail, String destinationRail,
                                                String sourceAsset, String destinationAsset) {
        List<Map<String, Object>> legs = new ArrayList<>();
        legs.add(Map.of("step", 1, "rail", sourceRail, "action", "collect", "asset", sourceAsset));
        if (!sourceAsset.equals(destinationAsset)) {
            legs.add(Map.of("step", legs.size() + 1, "rail", "NYLEPAY_ROUTER", "action", "convert",
                    "from", sourceAsset, "to", destinationAsset));
        }
        legs.add(Map.of("step", legs.size() + 1, "rail", destinationRail,
                "action", "settle", "asset", destinationAsset));
        return legs;
    }

    private String estimateSpeed(String sourceRail, String destinationRail) {
        if ("NYLEPAY_WALLET".equals(sourceRail) && "NYLEPAY_WALLET".equals(destinationRail)) return "instant";
        if ("ONCHAIN".equals(sourceRail) || "ONCHAIN".equals(destinationRail)) return "5-30 minutes after confirmations";
        if ("PAYPAL".equals(sourceRail))      return "after PayPal checkout capture and risk review";
        if ("PAYPAL".equals(destinationRail)) return "provider-dependent after PayPal payout submission";
        if ("PESALINK".equals(destinationRail)) return "near real-time bank switch settlement";
        if ("AIRTEL_MONEY".equals(sourceRail) || "AIRTEL_MONEY".equals(destinationRail)) return "near real-time after Airtel Money callback";
        if ("BANK".equals(destinationRail))   return "minutes to T+1 depending on bank/provider";
        return "near real-time after provider callback";
    }

    private String settlementMode(String sourceRail, String destinationRail) {
        if ("NYLEPAY_WALLET".equals(sourceRail)) return "wallet-funded";
        if (Set.of("MPESA", "AIRTEL_MONEY", "PESALINK", "BANK", "CARD", "ONCHAIN", "PAYPAL")
               .contains(sourceRail)) return "inbound-confirmation-required";
        if ("CEX".equals(sourceRail)) return "liquidity-provider-required";
        return "provider-confirmation-required";
    }

    // ── Normalisation helpers ─────────────────────────────────────────────────

    public String normalizeRail(String rail) {
        String normalized = rail == null ? "" : rail.trim().toUpperCase();
        return switch (normalized) {
            case "WALLET"                         -> "NYLEPAY_WALLET";
            case "AIRTEL", "AIRTELMONEY"          -> "AIRTEL_MONEY";
            case "PESA_LINK", "IPSL"              -> "PESALINK";
            default                               -> normalized;
        };
    }

    public String normalizeAsset(String asset) {
        String normalized = asset == null ? "KSH" : asset.trim().toUpperCase();
        return "KES".equals(normalized) ? "KSH" : normalized;
    }

    public String normalizeCountry(String country) {
        return country == null || country.isBlank() ? "KE" : country.trim().toUpperCase();
    }

    private boolean isKes(String asset) {
        return "KES".equals(asset) || "KSH".equals(asset);
    }
}
