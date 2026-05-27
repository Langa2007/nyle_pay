package com.nyle.nylepay.services.routing;

import org.junit.jupiter.api.Test;

import java.math.BigDecimal;

import static org.junit.jupiter.api.Assertions.assertEquals;

class RouteFeePolicyTest {

    private final RouteFeePolicy policy = new RouteFeePolicy();

    @Test
    void nylepayToNylepayIsFreeUpToTenThousand() {
        RouteFeePolicy.FeeBreakdown fee = policy.quote(
                "NYLEPAY_WALLET", "NYLEPAY_WALLET", new BigDecimal("10000"), "KSH");

        assertEquals(new BigDecimal("0.00"), fee.baseFee());
        assertEquals(new BigDecimal("0.00"), fee.customerFee());
        assertEquals(new BigDecimal("10000.00"), fee.totalDebit());
    }

    @Test
    void nylepayToNylepayChargesSmallFeeAboveTenThousand() {
        RouteFeePolicy.FeeBreakdown fee = policy.quote(
                "NYLEPAY_WALLET", "NYLEPAY_WALLET", new BigDecimal("10001"), "KSH");

        assertEquals(new BigDecimal("5.00"), fee.baseFee());
        assertEquals(new BigDecimal("0.75"), fee.exciseDuty());
        assertEquals(new BigDecimal("5.75"), fee.customerFee());
    }

    @Test
    void mpesaBandStartsChargingAfterOneHundred() {
        RouteFeePolicy.FeeBreakdown free = policy.quote(
                "NYLEPAY_WALLET", "MPESA", new BigDecimal("100"), "KSH");
        RouteFeePolicy.FeeBreakdown charged = policy.quote(
                "NYLEPAY_WALLET", "MPESA", new BigDecimal("101"), "KSH");

        assertEquals(new BigDecimal("0.00"), free.customerFee());
        assertEquals(new BigDecimal("5.00"), charged.baseFee());
        assertEquals(new BigDecimal("5.75"), charged.customerFee());
    }

    @Test
    void tillPaymentIsFree() {
        RouteFeePolicy.FeeBreakdown fee = policy.quote(
                "NYLEPAY_WALLET", "TILL", new BigDecimal("50000"), "KSH");

        assertEquals(new BigDecimal("0.00"), fee.customerFee());
        assertEquals("till_payment_free", fee.policy());
    }

    @Test
    void bankAndVisaHaveBandFees() {
        RouteFeePolicy.FeeBreakdown bank = policy.quote(
                "NYLEPAY_WALLET", "BANK", new BigDecimal("15000"), "KSH");
        RouteFeePolicy.FeeBreakdown visa = policy.quote(
                "NYLEPAY_WALLET", "VISA", new BigDecimal("15000"), "KSH");

        assertEquals(new BigDecimal("35.00"), bank.baseFee());
        assertEquals(new BigDecimal("40.25"), bank.customerFee());
        assertEquals(new BigDecimal("80.00"), visa.baseFee());
        assertEquals(new BigDecimal("92.00"), visa.customerFee());
    }
}
