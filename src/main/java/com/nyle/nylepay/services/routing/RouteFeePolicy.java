package com.nyle.nylepay.services.routing;

import com.nyle.nylepay.models.Merchant;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Central transaction fee policy for non-crypto NylePay rails.
 *
 * Fees are calculated as:
 * base NylePay fee + excise duty on the fee + optional VAT on the fee.
 *
 * The VAT component defaults to zero because the 2026 Finance Bill is still a
 * proposal. If it becomes law, set nylepay.fees.vat-rate without changing code.
 */
@Service
public class RouteFeePolicy {

    @Value("${merchant.fee-percent:1.5}")
    private BigDecimal defaultMerchantFeePercent = BigDecimal.valueOf(1.50);

    @Value("${nylepay.fees.excise-rate:15.00}")
    private BigDecimal exciseRatePercent = BigDecimal.valueOf(15.00);

    @Value("${nylepay.fees.vat-rate:0.00}")
    private BigDecimal vatRatePercent = BigDecimal.ZERO;

    public FeeBreakdown quote(String sourceRail, String destinationRail, BigDecimal amount) {
        return quote(sourceRail, destinationRail, amount, "KSH", null);
    }

    public FeeBreakdown quote(String sourceRail, String destinationRail, BigDecimal amount, String currency) {
        return quote(sourceRail, destinationRail, amount, currency, null);
    }

    public FeeBreakdown quote(String sourceRail, String destinationRail, BigDecimal amount,
            String currency, Merchant merchant) {
        BigDecimal safeAmount = money(amount);
        String source = normalizeRail(sourceRail);
        String destination = normalizeRail(destinationRail);
        String normalizedCurrency = normalizeCurrency(currency);

        FeeBase feeBase = baseFee(source, destination, safeAmount, normalizedCurrency, merchant);
        BigDecimal excise = feeBase.taxable
                ? percentOf(feeBase.amount, exciseRatePercent)
                : BigDecimal.ZERO.setScale(2, RoundingMode.HALF_UP);
        BigDecimal vat = feeBase.taxable
                ? percentOf(feeBase.amount, vatRatePercent)
                : BigDecimal.ZERO.setScale(2, RoundingMode.HALF_UP);
        BigDecimal customerFee = money(feeBase.amount.add(excise).add(vat));

        return new FeeBreakdown(
                source,
                destination,
                normalizedCurrency,
                safeAmount,
                money(feeBase.amount),
                excise,
                vat,
                customerFee,
                money(safeAmount.add(customerFee)),
                feeBase.policy,
                feeBase.taxable);
    }

    public BigDecimal calculate(String sourceRail, String destinationRail, BigDecimal amount, Merchant merchant) {
        return quote(sourceRail, destinationRail, amount, "KSH", merchant).customerFee();
    }

    public BigDecimal calculate(String sourceRail, String destinationRail, BigDecimal amount) {
        return quote(sourceRail, destinationRail, amount).customerFee();
    }

    public BigDecimal calculate(String sourceRail, String destinationRail, BigDecimal amount, String currency) {
        return quote(sourceRail, destinationRail, amount, currency).customerFee();
    }

    public BigDecimal getPercent(String sourceRail, String destinationRail, Merchant merchant) {
        FeeBreakdown quote = quote(sourceRail, destinationRail, BigDecimal.valueOf(10_000), "KSH", merchant);
        if (quote.amount().compareTo(BigDecimal.ZERO) == 0) {
            return BigDecimal.ZERO.setScale(2, RoundingMode.HALF_UP);
        }
        return quote.baseFee()
                .multiply(BigDecimal.valueOf(100))
                .divide(quote.amount(), 2, RoundingMode.HALF_UP);
    }

    private FeeBase baseFee(String sourceRail, String destinationRail, BigDecimal amount,
            String currency, Merchant merchant) {
        if (touchesCrypto(sourceRail, destinationRail)) {
            return percentage(amount, BigDecimal.valueOf(1.50), false, "legacy_crypto_fee");
        }

        if ("NYLEPAY_WALLET".equals(destinationRail) && !"NYLEPAY_WALLET".equals(sourceRail)) {
            return fixed(BigDecimal.ZERO, "inbound_top_up_free");
        }

        if ("NYLEPAY_WALLET".equals(sourceRail) && "NYLEPAY_WALLET".equals(destinationRail)) {
            return fixed(band(amount, List.of(
                    new Band("10000", "0"),
                    new Band("50000", "5"),
                    new Band("150000", "10"),
                    new Band("500000", "20"),
                    new Band(null, "30"))), "nylepay_to_nylepay_internal");
        }

        if ("TILL".equals(destinationRail) || "MERCHANT_TILL".equals(destinationRail)) {
            return fixed(BigDecimal.ZERO, "till_payment_free");
        }

        if ("MPESA".equals(destinationRail) || "SEND_MONEY".equals(destinationRail)
                || "POCHI".equals(destinationRail)) {
            return fixed(mobileMoneyBand(amount, "MPESA"), "nylepay_to_mpesa_band");
        }

        if ("AIRTEL_MONEY".equals(destinationRail)) {
            return fixed(mobileMoneyBand(amount, "AIRTEL_MONEY"), "nylepay_to_airtel_money_band");
        }

        if ("PAYBILL".equals(destinationRail)) {
            return fixed(band(amount, List.of(
                    new Band("100", "0"),
                    new Band("500", "3"),
                    new Band("1000", "5"),
                    new Band("2500", "8"),
                    new Band("5000", "12"),
                    new Band("10000", "16"),
                    new Band("20000", "22"),
                    new Band("50000", "30"),
                    new Band(null, "40"))), "paybill_band");
        }

        if ("BANK".equals(destinationRail) || "PESALINK".equals(destinationRail)) {
            return fixed(bankBand(amount), "nylepay_to_bank_band");
        }

        if ("VISA".equals(destinationRail) || "GLOBALPAY".equals(destinationRail)
                || "CARD".equals(destinationRail)) {
            return fixed(cardBand(amount, currency), "visa_globalpay_band");
        }

        if ("MERCHANT".equals(destinationRail)) {
            BigDecimal percent = merchant != null && merchant.getFeePercent() != null
                    && merchant.getFeePercent().compareTo(BigDecimal.ZERO) > 0
                    ? merchant.getFeePercent()
                    : defaultMerchantFeePercent;
            return percentage(amount, percent, true, "merchant_percent");
        }

        if ("PAYPAL".equals(sourceRail) || "PAYPAL".equals(destinationRail)) {
            return percentage(amount, BigDecimal.valueOf(2.50), true, "paypal_percent");
        }

        return percentage(amount, BigDecimal.valueOf(1.00), true, "default_local_percent");
    }

    private BigDecimal mobileMoneyBand(BigDecimal amount, String rail) {
        boolean airtel = "AIRTEL_MONEY".equals(rail);
        return band(amount, List.of(
                new Band("100", "0"),
                new Band("500", airtel ? "4" : "5"),
                new Band("1000", airtel ? "7" : "8"),
                new Band("2500", airtel ? "10" : "12"),
                new Band("5000", airtel ? "14" : "16"),
                new Band("10000", airtel ? "18" : "22"),
                new Band("20000", airtel ? "24" : "28"),
                new Band("35000", airtel ? "30" : "35"),
                new Band("50000", airtel ? "38" : "45"),
                new Band("150000", airtel ? "50" : "55"),
                new Band(null, airtel ? "65" : "70")));
    }

    private BigDecimal bankBand(BigDecimal amount) {
        return band(amount, List.of(
                new Band("100", "0"),
                new Band("5000", "25"),
                new Band("20000", "35"),
                new Band("50000", "50"),
                new Band("150000", "75"),
                new Band("500000", "100"),
                new Band(null, "150")));
    }

    private BigDecimal cardBand(BigDecimal amount, String currency) {
        if (!"KSH".equals(currency)) {
            BigDecimal percentFee = amount.multiply(BigDecimal.valueOf(0.012));
            BigDecimal min = BigDecimal.valueOf(0.50);
            BigDecimal max = BigDecimal.valueOf(25);
            if (percentFee.compareTo(min) < 0) {
                return min;
            }
            if (percentFee.compareTo(max) > 0) {
                return max;
            }
            return percentFee;
        }
        return band(amount, List.of(
                new Band("500", "25"),
                new Band("5000", "45"),
                new Band("20000", "80"),
                new Band("50000", "150"),
                new Band("150000", "250"),
                new Band(null, "400")));
    }

    private FeeBase fixed(BigDecimal amount, String policy) {
        return new FeeBase(money(amount), true, policy);
    }

    private FeeBase percentage(BigDecimal amount, BigDecimal percent, boolean taxable, String policy) {
        return new FeeBase(percentOf(amount, percent), taxable, policy);
    }

    private BigDecimal band(BigDecimal amount, List<Band> bands) {
        for (Band band : bands) {
            if (band.upperInclusive == null
                    || amount.compareTo(new BigDecimal(band.upperInclusive)) <= 0) {
                return new BigDecimal(band.fee);
            }
        }
        return BigDecimal.ZERO;
    }

    private BigDecimal percentOf(BigDecimal amount, BigDecimal percent) {
        return money(amount.multiply(percent).divide(BigDecimal.valueOf(100), 6, RoundingMode.HALF_UP));
    }

    private BigDecimal money(BigDecimal value) {
        return (value == null ? BigDecimal.ZERO : value).setScale(2, RoundingMode.HALF_UP);
    }

    private String normalizeRail(String rail) {
        String normalized = rail == null ? "" : rail.trim().toUpperCase();
        return switch (normalized) {
            case "WALLET" -> "NYLEPAY_WALLET";
            case "AIRTEL", "AIRTELMONEY" -> "AIRTEL_MONEY";
            case "PESA_LINK", "IPSL" -> "PESALINK";
            case "VISA_DIRECT" -> "VISA";
            default -> normalized;
        };
    }

    private String normalizeCurrency(String currency) {
        String normalized = currency == null || currency.isBlank() ? "KSH" : currency.trim().toUpperCase();
        return "KES".equals(normalized) ? "KSH" : normalized;
    }

    private boolean touchesCrypto(String sourceRail, String destinationRail) {
        return "ONCHAIN".equals(sourceRail)
                || "ONCHAIN".equals(destinationRail)
                || "CEX".equals(sourceRail)
                || "CEX".equals(destinationRail)
                || "CRYPTO".equals(sourceRail)
                || "CRYPTO".equals(destinationRail);
    }

    private record Band(String upperInclusive, String fee) {
    }

    private record FeeBase(BigDecimal amount, boolean taxable, String policy) {
    }

    public record FeeBreakdown(
            String sourceRail,
            String destinationRail,
            String currency,
            BigDecimal amount,
            BigDecimal baseFee,
            BigDecimal exciseDuty,
            BigDecimal vat,
            BigDecimal customerFee,
            BigDecimal totalDebit,
            String policy,
            boolean taxable) {

        public Map<String, Object> asMap() {
            Map<String, Object> map = new LinkedHashMap<>();
            map.put("sourceRail", sourceRail);
            map.put("destinationRail", destinationRail);
            map.put("currency", currency);
            map.put("amount", amount);
            map.put("baseFee", baseFee);
            map.put("exciseDuty", exciseDuty);
            map.put("vat", vat);
            map.put("customerFee", customerFee);
            map.put("totalDebit", totalDebit);
            map.put("policy", policy);
            map.put("taxable", taxable);
            return map;
        }
    }
}
