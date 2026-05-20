package com.nyle.nylepay.services.routing;

import com.nyle.nylepay.models.Merchant;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

import java.math.BigDecimal;
import java.math.RoundingMode;

/**
 * Centralized fee calculation for all route types.
 *
 * Priority (highest wins):
 *   1. Per-merchant override (merchant.feePercent from DB)
 *   2. Route-type policy (crypto, PayPal, wallet transfer, etc.)
 *   3. Default consumer rate (${merchant.fee-percent})
 *
 * All callers — RouteQuoteService and TransactionService — use this class
 * to ensure fees are always calculated the same way regardless of entry point.
 */
@Service
public class RouteFeePolicy {

    @Value("${merchant.fee-percent:1.5}")
    private BigDecimal defaultMerchantFeePercent;

    /**
     * Returns the fee amount to deduct from {@code amount}.
     *
     * @param sourceRail      normalised source rail
     * @param destinationRail normalised destination rail
     * @param amount          gross amount (destination currency)
     * @param merchant        nullable — if non-null, uses merchant's configured fee rate
     */
    public BigDecimal calculate(String sourceRail, String destinationRail,
                                BigDecimal amount, Merchant merchant) {
        BigDecimal percent = resolvePercent(sourceRail, destinationRail, merchant);
        return amount.multiply(percent)
                     .divide(BigDecimal.valueOf(100), 2, RoundingMode.HALF_UP);
    }

    /** Overload without merchant context — uses system defaults. */
    public BigDecimal calculate(String sourceRail, String destinationRail, BigDecimal amount) {
        return calculate(sourceRail, destinationRail, amount, null);
    }

    // ── Internal logic ────────────────────────────────────────────────────────

    private BigDecimal resolvePercent(String sourceRail, String destinationRail, Merchant merchant) {

        // Wallet-to-wallet (internal) — cheapest
        if ("NYLEPAY_WALLET".equals(sourceRail) && "NYLEPAY_WALLET".equals(destinationRail)) {
            return BigDecimal.valueOf(0.25);
        }

        // Crypto / on-chain — highest due to gas cost buffer
        if ("ONCHAIN".equals(sourceRail) || "ONCHAIN".equals(destinationRail)
                || "CEX".equals(sourceRail)) {
            return BigDecimal.valueOf(1.5);
        }

        // PayPal — processing premium
        if ("PAYPAL".equals(sourceRail) || "PAYPAL".equals(destinationRail)) {
            return BigDecimal.valueOf(2.5);
        }

        // Merchant destination — use per-merchant rate if available, else default
        if ("MERCHANT".equals(destinationRail)) {
            if (merchant != null && merchant.getFeePercent() != null
                    && merchant.getFeePercent().compareTo(BigDecimal.ZERO) > 0) {
                return merchant.getFeePercent();
            }
            return defaultMerchantFeePercent;
        }

        // Consumer-initiated routes — flat 1% for local rails
        return BigDecimal.valueOf(1.0);
    }

    /** Exposes the percent for informational / quote display. */
    public BigDecimal getPercent(String sourceRail, String destinationRail, Merchant merchant) {
        return resolvePercent(sourceRail, destinationRail, merchant);
    }
}
