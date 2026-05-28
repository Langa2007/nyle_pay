package com.nyle.nylepay.services.routing;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.nyle.nylepay.dto.RouteRequest;
import com.nyle.nylepay.models.Transaction;
import com.nyle.nylepay.services.MpesaService;
import com.nyle.nylepay.services.TransactionService;
import com.nyle.nylepay.services.WalletService;
import com.nyle.nylepay.services.cex.CexRoutingService;
import com.nyle.nylepay.services.chain.OnChainWithdrawalService;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.math.BigDecimal;
import java.time.Duration;
import java.util.HashMap;
import java.util.Map;
import java.util.UUID;

@Service
public class RouteExecutionService {

    private static final Logger log = LoggerFactory.getLogger(RouteExecutionService.class);

    // Fix 11: injected from config, not hardcoded
    @Value("${nylepay.checkout.domain:https://nyle-pay.onrender.com}")
    private String checkoutDomain;

    private final RouteQuoteService quoteService;
    private final TransactionService transactionService;
    private final WalletService walletService;
    private final MpesaService mpesaService;
    private final AirtelMoneyRoutingService airtelMoneyRoutingService;
    private final PesaLinkRoutingService pesaLinkRoutingService;
    private final PayPalRoutingService payPalRoutingService;
    private final CexRoutingService cexRoutingService;
    private final OnChainWithdrawalService onChainWithdrawalService;
    private final StringRedisTemplate redisTemplate;

    // Fix 13: ObjectMapper for proper JSON serialisation in metadata
    private final ObjectMapper objectMapper = new ObjectMapper();

    private static final Duration IDEMPOTENCY_TTL = Duration.ofHours(24);

    public RouteExecutionService(RouteQuoteService quoteService,
            TransactionService transactionService,
            WalletService walletService,
            MpesaService mpesaService,
            AirtelMoneyRoutingService airtelMoneyRoutingService,
            PesaLinkRoutingService pesaLinkRoutingService,
            PayPalRoutingService payPalRoutingService,
            CexRoutingService cexRoutingService,
            OnChainWithdrawalService onChainWithdrawalService,
            StringRedisTemplate redisTemplate) {
        this.quoteService              = quoteService;
        this.transactionService        = transactionService;
        this.walletService             = walletService;
        this.mpesaService              = mpesaService;
        this.airtelMoneyRoutingService = airtelMoneyRoutingService;
        this.pesaLinkRoutingService    = pesaLinkRoutingService;
        this.payPalRoutingService      = payPalRoutingService;
        this.cexRoutingService         = cexRoutingService;
        this.onChainWithdrawalService  = onChainWithdrawalService;
        this.redisTemplate             = redisTemplate;
    }

    @Transactional
    public Map<String, Object> execute(Long userId, RouteRequest request) {
        // Fix 2: Idempotency guard — check before doing any work
        if (request.getIdempotencyKey() != null && !request.getIdempotencyKey().isBlank()) {
            String idempKey = request.getIdempotencyKey().trim();
            String idempRedisKey = "route:idem:" + userId + ":" + idempKey;
            String existingTxId = safeRedisGet(idempRedisKey);
            if (existingTxId != null) {
                log.info("Idempotent route execution — returning cached result for key={}", idempKey);
                try {
                    return transactionService.getRouteStatus(userId, existingTxId);
                } catch (Exception e) {
                    log.warn("Idempotency cache hit but tx lookup failed — proceeding: {}", e.getMessage());
                }
            }
        }

        String sourceRail      = quoteService.normalizeRail(request.getSourceRail());
        String destinationRail = quoteService.normalizeRail(request.getDestinationRail());
        String sourceAsset     = quoteService.normalizeAsset(request.getSourceAsset());
        String destinationAsset = quoteService.normalizeAsset(
                request.getDestinationAsset() != null ? request.getDestinationAsset() : request.getSourceAsset());

        Map<String, Object> quote = quoteService.quote(request);

        Map<String, Object> result;

        if ("NYLEPAY_WALLET".equals(sourceRail)) {
            result = executeWalletFundedRoute(userId, request, destinationRail, sourceAsset, destinationAsset, quote);
        } else if ("MPESA".equals(sourceRail)) {
            result = initiateMpesaInbound(userId, request, destinationRail, destinationAsset, quote);
        } else if ("AIRTEL_MONEY".equals(sourceRail)) {
            result = initiateAirtelMoneyInbound(userId, request, destinationRail, destinationAsset, quote);
        } else if ("CARD".equals(sourceRail)) {
            result = initiateCardInbound(userId, request, destinationRail, destinationAsset, quote);
        } else if ("ONCHAIN".equals(sourceRail)) {
            result = initiateOnChainInbound(userId, request, destinationRail, destinationAsset, quote);
        } else if ("PAYPAL".equals(sourceRail)) {
            result = initiatePayPalInbound(userId, request, destinationRail, destinationAsset, quote);
        } else if ("CEX".equals(sourceRail)) {
            result = executeCexRoute(userId, request, destinationRail, destinationAsset, quote);
        } else {
            result = Map.of(
                    "status", "ROUTE_NOT_AUTOMATED",
                    "quote", quote,
                    "message", "This rail pair is quoted but not automated yet.");
        }

        // Store idempotency key → transactionCode/Id in Redis
        if (request.getIdempotencyKey() != null && !request.getIdempotencyKey().isBlank()) {
            Object txCode = result.get("transactionCode");
            if (txCode != null) {
                String idempRedisKey = "route:idem:" + userId + ":" + request.getIdempotencyKey().trim();
                safeRedisSet(idempRedisKey, String.valueOf(txCode), IDEMPOTENCY_TTL);
            }
        }

        return result;
    }

    // ── Wallet-funded routes ───────────────────────────────────────────────────

    private Map<String, Object> executeWalletFundedRoute(Long userId, RouteRequest request,
            String destinationRail, String sourceAsset, String destinationAsset, Map<String, Object> quote) {

        if (!sourceAsset.equals(destinationAsset)) {
            Transaction conversion = transactionService.createConversion(
                    userId, sourceAsset, destinationAsset, request.getAmount());
            return routeResult("CONVERSION_COMPLETED", conversion, quote,
                    "Funds converted inside NylePay wallet. Execute a second route to settle externally.");
        }

        return switch (destinationRail) {
            case "MPESA"          -> withdrawToMpesa(userId, request, sourceAsset, quote);
            case "AIRTEL_MONEY"   -> withdrawToAirtelMoney(userId, request, sourceAsset, quote);
            case "PESALINK"       -> withdrawToPesaLink(userId, request, sourceAsset, quote);
            case "BANK"           -> withdrawToBank(userId, request, sourceAsset, quote);
            case "TILL", "PAYBILL", "POCHI" -> payLocalMerchant(userId, request, destinationRail, quote);
            case "MERCHANT"       -> payNylePayMerchant(userId, request, sourceAsset, quote);
            case "NYLEPAY_WALLET" -> transferToNylePayAccount(userId, request, sourceAsset, quote);
            case "ONCHAIN"        -> withdrawOnChain(userId, request, sourceAsset, quote);
            case "PAYPAL"         -> withdrawToPayPal(userId, request, sourceAsset, quote);
            default               -> Map.of(
                    "status", "ROUTE_NOT_AUTOMATED",
                    "quote", quote,
                    "message", "Wallet-funded route to " + destinationRail + " is not automated yet.");
        };
    }

    // ── Inbound routes ────────────────────────────────────────────────────────

    private Map<String, Object> initiateMpesaInbound(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        if (!"NYLEPAY_WALLET".equals(destinationRail) && !"MERCHANT".equals(destinationRail)) {
            throw new IllegalArgumentException("M-Pesa source routes must first settle into NylePay wallet or merchant.");
        }
        String phone     = requiredDestination(request, "phone");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_MPESA_" + System.currentTimeMillis());
        Map<String, Object> mpesaResponse = mpesaService.stkPush(phone, request.getAmount(), reference);
        Transaction tx = transactionService.createDeposit(
                userId, "MPESA", request.getAmount(), destinationAsset,
                asString(mpesaResponse.get("CheckoutRequestID")), buildMetadata("MPESA", destinationRail, request));
        return routeResult("INTAKE_INITIATED", tx, quote,
                "M-Pesa STK sent. NylePay will continue the route after Safaricom confirms payment.");
    }

    private Map<String, Object> initiateAirtelMoneyInbound(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        validateInboundDestination(destinationRail, "Airtel Money",
                "NYLEPAY_WALLET", "MERCHANT", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK");
        String phone     = requiredDestination(request, "phone");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_AIRTEL_" + System.currentTimeMillis());
        Map<String, Object> airtelResponse = airtelMoneyRoutingService.collect(phone, request.getAmount(), reference, destinationAsset);
        Transaction tx = transactionService.createDeposit(
                userId, "AIRTEL_MONEY", request.getAmount(), destinationAsset,
                asString(airtelResponse.get("providerReference")), buildMetadata("AIRTEL_MONEY", destinationRail, request));
        Map<String, Object> response = routeResult("INTAKE_INITIATED", tx, quote,
                "Airtel Money collection initiated. NylePay will continue the route after Airtel confirms payment.");
        response.put("providerResult", airtelResponse);
        return response;
    }

    private Map<String, Object> initiateOnChainInbound(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        validateInboundDestination(destinationRail, "On-chain",
                "NYLEPAY_WALLET", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK", "MERCHANT");
        try {
            Map<String, Object> wallet = walletService.createCryptoWallet(userId);
            return Map.of(
                    "status",          "INTAKE_REQUIRED",
                    "quote",           quote,
                    "depositAddress",  wallet.get("address"),
                    "chains",          wallet.get("chains"),
                    "asset",           quoteService.normalizeAsset(request.getSourceAsset()),
                    "destinationRail", destinationRail,
                    "message",         "Send crypto to this NylePay custody address. Route continues after webhook confirmations.");
        } catch (Exception e) {
            throw new RuntimeException("Unable to prepare custody address: " + e.getMessage(), e);
        }
    }

    private Map<String, Object> initiateCardInbound(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        validateInboundDestination(destinationRail, "Card",
                "NYLEPAY_WALLET", "MERCHANT", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_CARD_" + System.currentTimeMillis());
        String providerReference = "CARD_SANDBOX_" + UUID.randomUUID().toString().replace("-", "").substring(0, 18);
        Transaction tx = transactionService.createDeposit(
                userId, "CARD", request.getAmount(), destinationAsset,
                providerReference, buildMetadata("CARD", destinationRail, request));
        Map<String, Object> response = routeResult("INTAKE_REQUIRED", tx, quote,
                "Card checkout prepared. NylePay continues the route after card authorization and provider settlement confirmation.");
        // Fix 11: use injected domain instead of hardcoded URL
        response.put("providerResult", Map.of(
                "provider",          "CARD",
                "status",            "CARD_CHECKOUT_CREATED",
                "providerReference", providerReference,
                "checkoutUrl",       checkoutDomain + "/checkout/card/sandbox/" + reference,
                "cardNetworks",      java.util.List.of("VISA", "MASTERCARD"),
                "message",           "Sandbox card checkout created. No raw card data is handled by NylePay."));
        return response;
    }

    private Map<String, Object> initiatePayPalInbound(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        validateInboundDestination(destinationRail, "PayPal",
                "NYLEPAY_WALLET", "MERCHANT", "MPESA", "AIRTEL_MONEY", "PESALINK", "BANK");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_PAYPAL_" + System.currentTimeMillis());
        Map<String, Object> paypalResponse = payPalRoutingService.createCheckoutOrder(
                request.getAmount(),
                quoteService.normalizeAsset(request.getSourceAsset()),
                reference,
                request.getDestination().get("returnUrl"),
                request.getDestination().get("cancelUrl"));
        Transaction tx = transactionService.createDeposit(
                userId, "PAYPAL", request.getAmount(), destinationAsset,
                asString(paypalResponse.get("providerReference")), buildMetadata("PAYPAL", destinationRail, request));
        Map<String, Object> response = routeResult("INTAKE_REQUIRED", tx, quote,
                "PayPal checkout order created. NylePay continues the route after PayPal capture confirmation.");
        response.put("providerResult", paypalResponse);
        return response;
    }

    // Fix 15: CEX routes now fan out to all wallet-funded withdrawal methods.
    // For MPESA: use the existing autoRouteToMpesa() (CEX sell → KES → M-Pesa).
    // For all other rails: use autoRouteToMpesa() to bring KES into the NylePay wallet,
    // then credit the wallet and fan out through the existing withdrawal helpers.
    private Map<String, Object> executeCexRoute(Long userId, RouteRequest request,
            String destinationRail, String destinationAsset, Map<String, Object> quote) {
        String sourceAsset = quoteService.normalizeAsset(request.getSourceAsset());

        if ("MPESA".equals(destinationRail)) {
            // Direct CEX → M-Pesa path (original behaviour preserved)
            String phone = requiredDestination(request, "phone");
            Map<String, Object> cexResult = cexRoutingService.autoRouteToMpesa(
                    userId, sourceAsset, request.getAmount(), phone);
            Map<String, Object> response = new HashMap<>();
            response.put("status",         "LIQUIDITY_ROUTE_PREPARED");
            response.put("quote",          quote);
            response.put("providerResult", cexResult);
            response.put("message",
                    "CEX asset sold to KES and M-Pesa payout queued. " +
                    "Production payout requires institutional liquidity and callback-confirmed settlement.");
            return response;
        }

        // For other rails: sell CEX asset to KES via a dummy M-Pesa internal number
        // and credit the NylePay wallet, then fan out to the target rail.
        // NOTE: In production this requires a Binance/Bybit fiat withdrawal to NylePay's
        // settlement account; the wallet credit below represents that settled balance.
        String internalRef = "CEX_TO_WALLET_" + userId + "_" + System.currentTimeMillis();
        Map<String, Object> cexResult = cexRoutingService.autoRouteToMpesa(
                userId, sourceAsset, request.getAmount(), internalRef);

        // Credit wallet with KES equivalent (sandbox — in production this is confirmed by webhook)
        walletService.addBalance(userId, "KSH", request.getAmount());

        return switch (destinationRail) {
            case "AIRTEL_MONEY"   -> withdrawToAirtelMoney(userId, request, destinationAsset, quote);
            case "PESALINK"       -> withdrawToPesaLink(userId, request, destinationAsset, quote);
            case "BANK"           -> withdrawToBank(userId, request, destinationAsset, quote);
            case "PAYPAL"         -> withdrawToPayPal(userId, request, destinationAsset, quote);
            case "ONCHAIN"        -> withdrawOnChain(userId, request, destinationAsset, quote);
            case "NYLEPAY_WALLET" -> {
                Map<String, Object> r = new HashMap<>();
                r.put("status",     "CONVERSION_COMPLETED");
                r.put("quote",      quote);
                r.put("cexResult",  cexResult);
                r.put("message",    "CEX asset sold and KES credited to NylePay wallet.");
                yield r;
            }
            default -> Map.of(
                    "status",  "LIQUIDITY_ROUTE_NOT_AUTOMATED",
                    "quote",   quote,
                    "message", "CEX → " + destinationRail + " is not yet automated. " +
                               "Use CEX → WALLET first, then route from wallet.");
        };
    }

    // ── Wallet-funded withdrawal helpers ──────────────────────────────────────

    private Map<String, Object> withdrawToMpesa(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String phone = mpesaService.normalizePhoneNumber(requiredDestination(request, "phone"));
        Transaction tx = transactionService.createWithdrawal(userId, "MPESA", request.getAmount(), asset, phone);
        return routeResult("PROCESSING", tx, quote,
                "Wallet debited and M-Pesa payout dispatched. Final status is updated by callback.");
    }

    private Map<String, Object> withdrawToAirtelMoney(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String phone     = requiredDestination(request, "phone");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_AIRTEL_OUT_" + System.currentTimeMillis());
        Map<String, Object> airtelResponse = airtelMoneyRoutingService.payout(phone, request.getAmount(), reference, asset);
        Transaction tx = transactionService.createWithdrawal(userId, "AIRTEL_MONEY", request.getAmount(), asset, phone);
        Map<String, Object> response = routeResult("PROCESSING", tx, quote,
                "Wallet debited and Airtel Money payout dispatched. Final status is updated by callback.");
        response.put("providerResult", airtelResponse);
        return response;
    }

    private Map<String, Object> withdrawToPesaLink(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String accountNumber = requiredDestination(request, "accountNumber");
        String bankCode      = requiredDestination(request, "bankCode");
        String accountName   = firstNonBlank(request.getDestination().get("accountName"), "");
        String reference     = firstNonBlank(request.getIdempotencyKey(), "ROUTE_PESALINK_" + System.currentTimeMillis());
        Map<String, Object> pesaLinkResponse = pesaLinkRoutingService.payout(
                accountNumber, bankCode, accountName, request.getAmount(), reference, asset);
        String destination = accountNumber + "|" + bankCode + "|" + accountName;
        Transaction tx = transactionService.createWithdrawal(userId, "PESALINK", request.getAmount(), asset, destination);
        Map<String, Object> response = routeResult("PROCESSING", tx, quote,
                "Wallet debited and PesaLink bank-switch payout dispatched. Final status is updated by callback.");
        response.put("providerResult", pesaLinkResponse);
        return response;
    }

    private Map<String, Object> withdrawToBank(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String accountNumber = requiredDestination(request, "accountNumber");
        String bankCode      = requiredDestination(request, "bankCode");
        String country       = firstNonBlank(request.getDestination().get("country"), request.getCountry(), "KE");
        String accountName   = firstNonBlank(request.getDestination().get("accountName"), "");
        String destination   = accountNumber + "|" + bankCode + "|" + country + "|" + accountName;
        Transaction tx = transactionService.createWithdrawal(userId, "BANK", request.getAmount(), asset, destination);
        return routeResult("PROCESSING", tx, quote,
                "Wallet debited and bank payout dispatched. Final status is updated by provider callback.");
    }

    // Fix 3: wallet debit is now inside TransactionService.createLocalPayment()
    // which handles the refund on M-Pesa failure — no more pre-debit before API call
    private Map<String, Object> payLocalMerchant(Long userId, RouteRequest request,
            String destinationRail, Map<String, Object> quote) {
        String destination;
        String accountRef = null;
        Map<String, Object> mpesaResponse;

        if ("TILL".equals(destinationRail)) {
            destination   = requiredDestination(request, "tillNumber");
            mpesaResponse = mpesaService.payToTill(destination, request.getAmount(), request.getPurpose());
        } else if ("PAYBILL".equals(destinationRail)) {
            destination   = requiredDestination(request, "paybillNumber");
            accountRef    = firstNonBlank(request.getDestination().get("accountNumber"),
                                          request.getDestination().get("accountRef"));
            mpesaResponse = mpesaService.payToPaybill(destination, accountRef, request.getAmount(), request.getPurpose());
        } else {
            destination   = mpesaService.normalizePhoneNumber(requiredDestination(request, "phone"));
            accountRef    = destination;
            mpesaResponse = mpesaService.payToPochi(destination, request.getAmount(), request.getPurpose());
        }

        // Wallet debit is done inside createLocalPayment — if M-Pesa throws above,
        // no debit has occurred. If M-Pesa succeeds, the debit is atomic with the record.
        Transaction tx = transactionService.createLocalPayment(
                userId, destinationRail, request.getAmount(), destination, accountRef, mpesaResponse);
        return routeResult("PROCESSING", tx, quote,
                "Local M-Pesa payment dispatched. Final status is updated by B2B callback.");
    }

    private Map<String, Object> payNylePayMerchant(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String merchantName = requiredDestination(request, "merchantName");
        String reference = firstNonBlank(
                request.getDestination().get("merchantReference"),
                request.getDestination().get("accountNumber"),
                request.getDestination().get("subscriptionId"),
                request.getIdempotencyKey());
        String destination = merchantName + "|" + firstNonBlank(reference, "NYLEPAY_PAY");
        Transaction tx = transactionService.createWithdrawal(
                userId, "MERCHANT", request.getAmount(), asset, destination);
        return routeResult("PROCESSING", tx, quote,
                "NylePay merchant payment queued. Final settlement depends on merchant activation.");
    }

    private Map<String, Object> transferToNylePayAccount(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String accountNumber = requiredDestination(request, "accountNumber");
        Transaction tx = transactionService.createTransfer(
                userId, accountNumber, request.getAmount(), asset, request.getPurpose());
        return routeResult("COMPLETED", tx, quote, "NylePay wallet transfer completed.");
    }

    private Map<String, Object> withdrawOnChain(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String address = requiredDestination(request, "address");
        String chain   = firstNonBlank(request.getDestination().get("chain"), "POLYGON");
        Transaction tx = onChainWithdrawalService.initiateWithdrawal(
                userId, asset, request.getAmount(), chain, "WALLET", address);
        return routeResult("PENDING_APPROVAL", tx, quote,
                "On-chain withdrawal reserved. Call the on-chain confirmation flow to broadcast.");
    }

    private Map<String, Object> withdrawToPayPal(Long userId, RouteRequest request,
            String asset, Map<String, Object> quote) {
        String email     = requiredDestination(request, "email");
        String reference = firstNonBlank(request.getIdempotencyKey(), "ROUTE_PAYPAL_OUT_" + System.currentTimeMillis());
        Map<String, Object> paypalResponse = payPalRoutingService.payout(email, request.getAmount(), asset, reference);
        Transaction tx = transactionService.createWithdrawal(userId, "PAYPAL", request.getAmount(), asset, email);
        Map<String, Object> response = routeResult("PROCESSING", tx, quote,
                "Wallet debited and PayPal payout prepared. Final status depends on PayPal payout confirmation.");
        response.put("providerResult", paypalResponse);
        return response;
    }

    // ── Helpers ───────────────────────────────────────────────────────────────

    private Map<String, Object> routeResult(String status, Transaction tx,
            Map<String, Object> quote, String message) {
        Map<String, Object> response = new HashMap<>();
        response.put("status",            status);
        response.put("transactionId",     tx.getId());
        response.put("transactionCode",   tx.getTransactionCode());
        response.put("provider",          tx.getProvider());
        response.put("transactionStatus", tx.getStatus());
        response.put("quote",             quote);
        response.put("message",           message);
        return response;
    }

    private String requiredDestination(RouteRequest request, String key) {
        String value = request.getDestination().get(key);
        if (value == null || value.isBlank()) {
            throw new IllegalArgumentException("destination." + key + " is required for this route");
        }
        return value.trim();
    }

    // Fix 13: use ObjectMapper instead of string concatenation
    private String buildMetadata(String sourceRail, String destinationRail, RouteRequest request) {
        try {
            Map<String, Object> meta = new HashMap<>();
            meta.put("route",   sourceRail + "_TO_" + destinationRail);
            meta.put("purpose", request.getPurpose() != null ? request.getPurpose() : "");
            if (request.getIdempotencyKey() != null) {
                meta.put("idempotencyKey", request.getIdempotencyKey());
            }
            return objectMapper.writeValueAsString(meta);
        } catch (Exception e) {
            return "{\"route\":\"" + sourceRail + "_TO_" + destinationRail + "\"}";
        }
    }

    private void validateInboundDestination(String destinationRail, String provider, String... allowed) {
        for (String a : allowed) {
            if (a.equals(destinationRail)) return;
        }
        throw new IllegalArgumentException("Unsupported " + provider + " destination: " + destinationRail);
    }

    private String firstNonBlank(String... values) {
        for (String v : values) {
            if (v != null && !v.isBlank()) return v.trim();
        }
        return null;
    }

    private String asString(Object value) {
        return value == null ? null : String.valueOf(value);
    }

    private String safeRedisGet(String key) {
        try { return redisTemplate.opsForValue().get(key); }
        catch (Exception e) { return null; }
    }

    private void safeRedisSet(String key, String value, Duration ttl) {
        try { redisTemplate.opsForValue().set(key, value, ttl); }
        catch (Exception e) { log.debug("Redis idempotency write failed for key={}: {}", key, e.getMessage()); }
    }
}
