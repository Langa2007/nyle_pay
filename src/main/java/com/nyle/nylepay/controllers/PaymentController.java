package com.nyle.nylepay.controllers;

import com.nyle.nylepay.dto.ApiResponse;
import com.nyle.nylepay.dto.BankLinkRequest;
import com.nyle.nylepay.dto.ConversionRequest;
import com.nyle.nylepay.dto.DepositRequest;
import com.nyle.nylepay.dto.ReversalRequest;
import com.nyle.nylepay.dto.TransferRequest;
import com.nyle.nylepay.dto.WithdrawalRequest;
import com.nyle.nylepay.models.UserBankDetail;
import com.nyle.nylepay.repositories.UserBankDetailRepository;
import com.nyle.nylepay.services.BankTransferService;
import com.nyle.nylepay.services.MpesaService;
import com.nyle.nylepay.services.TransactionService;
import com.nyle.nylepay.services.providers.FlutterwaveService;
import com.nyle.nylepay.services.routing.ExchangeRoutingService;
import jakarta.validation.Valid;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.*;
import com.nyle.nylepay.services.cex.CexRoutingService;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.math.BigDecimal;
import java.util.HashMap;
import java.util.Map;

@RestController
@RequestMapping("/api/payments")
public class PaymentController {
    private static final Logger log = LoggerFactory.getLogger(PaymentController.class);

    private final MpesaService mpesaService;
    private final TransactionService transactionService;
    private final CexRoutingService cexRoutingService;
    private final UserBankDetailRepository userBankDetailRepository;
    private final ExchangeRoutingService exchangeRoutingService;
    private final FlutterwaveService flutterwaveService;
    private final BankTransferService bankTransferService;

    @Value("${nylepay.bank.collection.bank-name:NylePay Settlement Bank}")
    private String collectionBankName;

    @Value("${nylepay.bank.collection.account-name:NylePay Limited}")
    private String collectionAccountName;

    @Value("${nylepay.bank.collection.account-number:1234567890}")
    private String collectionAccountNumber;

    @Value("${nylepay.bank.collection.bank-code:NYP001}")
    private String collectionBankCode;

    @Value("${nylepay.bank.collection.swift-code:NYPWKENA}")
    private String collectionSwiftCode;

    public PaymentController(MpesaService mpesaService,
            TransactionService transactionService,
            CexRoutingService cexRoutingService,
            UserBankDetailRepository userBankDetailRepository,
            ExchangeRoutingService exchangeRoutingService,
            FlutterwaveService flutterwaveService,
            BankTransferService bankTransferService) {
        this.mpesaService = mpesaService;
        this.transactionService = transactionService;
        this.cexRoutingService = cexRoutingService;
        this.userBankDetailRepository = userBankDetailRepository;
        this.exchangeRoutingService = exchangeRoutingService;
        this.flutterwaveService = flutterwaveService;
        this.bankTransferService = bankTransferService;
    }

    @PostMapping("/deposit/mpesa")
    public ResponseEntity<ApiResponse<Map<String, Object>>> mpesaDeposit(
            @Valid @RequestBody DepositRequest request) {

        try {
            if (!"MPESA".equalsIgnoreCase(request.getMethod())) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("Deposit method must be MPESA "));
            }

            String normalizedPhoneNumber = mpesaService.normalizePhoneNumber(request.getMpesaNumber());
            String currency = normalizeMpesaCurrency(request.getCurrency());

            if (currency == null) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("MPesa deposits are only supported in KSH/KES"));
            }

            // Initiate MPesa STK push
            Map<String, Object> mpesaResponse = mpesaService.stkPush(
                    normalizedPhoneNumber,
                    request.getAmount(),
                    "DEPOSIT_" + System.currentTimeMillis());

            // Create pending transaction
            var transaction = transactionService.createDeposit(
                    request.getUserId(),
                    "MPESA",
                    request.getAmount(),
                    currency,
                    (String) mpesaResponse.get("CheckoutRequestID"),
                    null // No routing metadata
            );

            Map<String, Object> response = Map.of(
                "transactionId", transaction.getId(),
                "transactionCode", transaction.getTransactionCode(),
                "mpesaResponse", mpesaResponse,
                "message", "MPesa payment initiated. Please check your phone to complete payment. Transaction Code: " + transaction.getTransactionCode()
            );

            return ResponseEntity.ok(ApiResponse.success(
                "Deposit initiated successfully",
                response
            ));

        } catch (Exception e) {
            log.error("Internal error during M-Pesa deposit: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                .body(ApiResponse.error("Unable to initiate deposit. Please verify your details and try again."));
        }
    }

    @PostMapping("/deposit/bank")
    public ResponseEntity<ApiResponse<Map<String, Object>>> bankDeposit(
            @Valid @RequestBody DepositRequest request) {

        try {
            if (!"BANK".equalsIgnoreCase(request.getMethod())) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("Deposit method must be BANK"));
            }

            String bankCode = firstNonBlank(request.getBankCode(), request.getBankName());
            String bankAccount = request.getBankAccount();
            String accountName = request.getAccountName();

            if (bankCode == null || bankCode.isBlank()) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("bankCode is required for bank deposits"));
            }
            if (bankAccount == null || bankAccount.isBlank()) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("bankAccount is required for bank deposits"));
            }

            var transaction = transactionService.createBankDepositIntent(
                    request.getUserId(),
                    request.getAmount(),
                    request.getCurrency(),
                    bankCode,
                    request.getBankName(),
                    bankAccount,
                    accountName,
                    request.getCountry(),
                    request.getBankReference());

            Map<String, Object> bankDetails = new HashMap<>();
            bankDetails.put("bankName", collectionBankName);
            bankDetails.put("bankCode", collectionBankCode);
            bankDetails.put("accountNumber", collectionAccountNumber);
            bankDetails.put("accountName", collectionAccountName);
            bankDetails.put("swiftCode", collectionSwiftCode);
            bankDetails.put("reference", transaction.getExternalId());
            bankDetails.put("amount", request.getAmount());
            bankDetails.put("currency", normalizeBankCurrency(request.getCurrency()));

            Map<String, Object> response = Map.of(
                "transactionId", transaction.getId(),
                "transactionCode", transaction.getTransactionCode(),
                "reference", transaction.getExternalId(),
                "status", transaction.getStatus(),
                "bankDetails", bankDetails,
                "instructions", "Transfer the exact amount from your bank to the settlement account above and include the reference exactly as shown. Transaction Code: " + transaction.getTransactionCode()
            );

            return ResponseEntity.ok(ApiResponse.success(
                "Bank deposit instructions generated",
                response
            ));

        } catch (Exception e) {
            log.error("Internal error during bank deposit: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                .body(ApiResponse.error("Unable to generate deposit instructions. Please try again later."));
        }
    }

    @PostMapping("/bank/link")
    public ResponseEntity<ApiResponse<UserBankDetail>> linkBank(
            @Valid @RequestBody BankLinkRequest request) {
        try {
            Map<String, Object> resolved = bankTransferService.resolveAccount(
                    request.getAccountNumber(), request.getBankCode());
            String resolvedAccountName = firstNonBlank(
                    asString(resolved.get("account_name")),
                    request.getAccountName());

            UserBankDetail detail = userBankDetailRepository
                    .findByUserIdAndAccountNumber(request.getUserId(), request.getAccountNumber())
                    .orElseGet(UserBankDetail::new);
            detail.setUserId(request.getUserId());
            detail.setBankName(request.getBankName());
            detail.setBankCode(request.getBankCode());
            detail.setAccountNumber(request.getAccountNumber());
            detail.setAccountName(resolvedAccountName);
            detail.setCountry("KE");
            detail.setVerified(true);

            UserBankDetail saved = userBankDetailRepository.save(detail);
            return ResponseEntity.ok(ApiResponse.success("Bank account linked successfully", saved));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/bank/route-to-mpesa")
    public ResponseEntity<ApiResponse<Map<String, Object>>> routeBankToMpesa(
            @RequestBody Map<String, Object> request) {
        try {
            Long userId = Long.valueOf(request.get("userId").toString());
            String bankCode = request.get("bankCode").toString();
            String accountNumber = request.get("accountNumber").toString();
            BigDecimal amount = new BigDecimal(request.get("amount").toString());
            String mpesaNumber = request.get("mpesaNumber").toString();

            Map<String, Object> result = exchangeRoutingService.moveBankToMpesa(
                    userId, bankCode, accountNumber, amount, mpesaNumber);

            return ResponseEntity.ok(ApiResponse.success("Bank to M-Pesa payment initiated", result));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/visa/send")
    public ResponseEntity<ApiResponse<Map<String, Object>>> visaSend(
            @RequestBody Map<String, Object> request) {
        try {
            Long userId = Long.valueOf(request.get("userId").toString());
            BigDecimal amount = new BigDecimal(request.get("amount").toString());
            String currency = firstNonBlank(asString(request.get("currency")), "USD").toUpperCase();
            String method = firstNonBlank(asString(request.get("method")), "VISA_DIRECT").toUpperCase();
            String cardNumber = digitsOnly(asString(request.get("cardNumber")));
            String cvv = digitsOnly(asString(request.get("cvv")));
            String recipientName = firstNonBlank(asString(request.get("recipientName")), "");
            String country = firstNonBlank(asString(request.get("country")), "");

            if (!("VISA_DIRECT".equals(method) || "GLOBALPAY".equals(method))) {
                return ResponseEntity.badRequest().body(ApiResponse.error("Unsupported card transfer method"));
            }
            if (cardNumber == null || !cardNumber.matches("\\d{16}")) {
                return ResponseEntity.badRequest().body(ApiResponse.error("Card number must be 16 digits"));
            }
            if (cvv == null || !cvv.matches("\\d{3,4}")) {
                return ResponseEntity.badRequest().body(ApiResponse.error("Card CVV must be 3 or 4 digits"));
            }
            if (recipientName.isBlank()) {
                return ResponseEntity.badRequest().body(ApiResponse.error("recipientName is required"));
            }
            if ("VISA_DIRECT".equals(method) && country.isBlank()) {
                return ResponseEntity.badRequest().body(ApiResponse.error("country is required"));
            }

            String provider = "GLOBALPAY".equals(method) ? "GLOBALPAY" : "VISA";
            String routeContext = "GLOBALPAY".equals(method)
                    ? firstNonBlank(country, "GLOBALPAY_PAYMENT")
                    : country;
            String destination = provider + "|" + maskCard(cardNumber) + "|" + routeContext + "|" + recipientName;
            var transaction = transactionService.createWithdrawal(userId, provider, amount, currency, destination);

            Map<String, Object> data = new HashMap<>();
            data.put("transactionId", transaction.getId());
            data.put("transactionCode", transaction.getTransactionCode());
            data.put("provider", provider);
            data.put("recipientName", recipientName);
            data.put("cardLast4", cardNumber.substring(cardNumber.length() - 4));
            if (!country.isBlank() && "VISA_DIRECT".equals(method)) {
                data.put("country", country);
            }
            data.put("amount", amount);
            data.put("currency", currency);
            data.put("status", transaction.getStatus());
            data.put("message", "Card transfer is queued in NylePay. Live settlement depends on provider activation.");

            return ResponseEntity.ok(ApiResponse.success(
                    provider + " transfer queued. Transaction Code: " + transaction.getTransactionCode(),
                    data));
        } catch (Exception e) {
            log.error("Internal error during card transfer: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error("Unable to queue card transfer. Please verify your details and try again."));
        }
    }

    @PostMapping("/withdraw")
    public ResponseEntity<ApiResponse<Map<String, Object>>> withdraw(
            @Valid @RequestBody WithdrawalRequest request) {

        try {
            String currency = request.getCurrency();
            if ("MPESA".equalsIgnoreCase(request.getMethod())) {
                currency = normalizeMpesaCurrency(request.getCurrency());
                if (currency == null) {
                    return ResponseEntity.badRequest()
                            .body(ApiResponse.error("MPesa withdrawals are only supported in KSH/KES"));
                }
            }

            var transaction = transactionService.createWithdrawal(
                    request.getUserId(),
                    request.getMethod(),
                    request.getAmount(),
                    currency,
                    getDestination(request));

            Map<String, Object> response = Map.of(
                    "transactionId", transaction.getId(),
                    "transactionCode", transaction.getTransactionCode(),
                    "amount", request.getAmount(),
                    "currency", currency,
                    "method", request.getMethod(),
                    "status", transaction.getStatus(),
                    "estimatedCompletion", "1-3 business days");

            return ResponseEntity.ok(ApiResponse.success(
                    "Withdrawal request submitted. Transaction Code: " + transaction.getTransactionCode(),
                    response));

        } catch (Exception e) {
            log.error("Internal error during withdrawal: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error("Unable to process withdrawal. Please check your balance and try again."));
        }
    }

    @PostMapping("/transfer")
    public ResponseEntity<ApiResponse<Map<String, Object>>> transfer(
            @Valid @RequestBody TransferRequest request) {

        try {
            var transaction = transactionService.createTransfer(
                    request.getFromUserId(),
                    request.getToIdentifier(),
                    request.getAmount(),
                    request.getCurrency(),
                    request.getDescription());

            Map<String, Object> response = Map.of(
                    "transactionId", transaction.getId(),
                    "transactionCode", transaction.getTransactionCode(),
                    "fromUserId", request.getFromUserId(),
                    "toIdentifier", request.getToIdentifier(),
                    "amount", request.getAmount(),
                    "currency", request.getCurrency(),
                    "status", transaction.getStatus());

            return ResponseEntity.ok(ApiResponse.success(
                    "Transfer initiated successfully. Transaction Code: " + transaction.getTransactionCode(),
                    response));

        } catch (Exception e) {
            log.error("Internal error during transfer: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error("Unable to complete transfer. Please verify recipient details and try again."));
        }
    }

    @PostMapping("/transactions/{id}/reversal-requests")
    public ResponseEntity<ApiResponse<Map<String, Object>>> requestReversal(
            @PathVariable Long id,
            @Valid @RequestBody ReversalRequest request) {
        try {
            Map<String, Object> response = transactionService.requestTransferReversal(
                    request.getSenderUserId(),
                    id,
                    request.getReason(),
                    request.getContactPhone());
            return ResponseEntity.ok(ApiResponse.success("Reversal request submitted", response));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/convert")
    public ResponseEntity<ApiResponse<Map<String, Object>>> convertCurrency(
            @Valid @RequestBody ConversionRequest request) {

        try {
            var transaction = transactionService.createConversion(
                    request.getUserId(),
                    request.getFromCurrency(),
                    request.getToCurrency(),
                    request.getAmount());

            Map<String, Object> response = Map.of(
                    "transactionId", transaction.getId(),
                    "transactionCode", transaction.getTransactionCode(),
                    "fromCurrency", request.getFromCurrency(),
                    "toCurrency", request.getToCurrency(),
                    "amount", request.getAmount(),
                    "exchangeRate", transaction.getAmount(), // Amount after conversion
                    "status", transaction.getStatus());

            return ResponseEntity.ok(ApiResponse.success(
                    "Currency conversion initiated. Transaction Code: " + transaction.getTransactionCode(),
                    response));

        } catch (Exception e) {
            log.error("Internal error during currency conversion: {}", e.getMessage(), e);
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error("Unable to perform conversion. Please try again later."));
        }
    }

    @GetMapping("/transaction/{id}")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getTransaction(
            @PathVariable Long id) {

        try {
            var transaction = transactionService.getTransactionById(id);

            if (transaction.isEmpty()) {
                return ResponseEntity.badRequest()
                        .body(ApiResponse.error("Transaction not found"));
            }

            return ResponseEntity.ok(ApiResponse.success(
                    "Transaction retrieved",
                    Map.of("transaction", transaction.get())));

        } catch (Exception e) {
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/user/{userId}/transactions")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getUserTransactions(
            @PathVariable Long userId,
            @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {

        try {
            var transactions = transactionService.getUserTransactions(userId, page, size);
            var stats = transactionService.getTransactionStats(userId);

            Map<String, Object> response = Map.of(
                    "transactions", transactions,
                    "stats", stats,
                    "page", page,
                    "size", size);

            return ResponseEntity.ok(ApiResponse.success(
                    "Transactions retrieved",
                    response));

        } catch (Exception e) {
            return ResponseEntity.badRequest()
                    .body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/webhook/mpesa")
    public ResponseEntity<String> mpesaWebhook(@RequestBody Map<String, Object> payload) {
        try {
            transactionService.processMpesaCallback(payload);
            return ResponseEntity.ok("Callback processed successfully");
        } catch (Exception e) {
            return ResponseEntity.badRequest().body("Error processing callback");
        }
    }

    @PostMapping("/webhook/mpesa/result")
    public ResponseEntity<String> mpesaResultWebhook(@RequestBody Map<String, Object> payload) {
        try {
            transactionService.processMpesaDisbursementResult(payload);
            return ResponseEntity.ok("Result processed successfully");
        } catch (Exception e) {
            return ResponseEntity.badRequest().body("Error processing result callback");
        }
    }

    @PostMapping("/webhook/mpesa/timeout")
    public ResponseEntity<String> mpesaTimeoutWebhook(@RequestBody Map<String, Object> payload) {
        try {
            transactionService.processMpesaDisbursementTimeout(payload);
            return ResponseEntity.ok("Timeout processed successfully");
        } catch (Exception e) {
            return ResponseEntity.badRequest().body("Error processing timeout callback");
        }
    }

    /**
     * Safaricom B2B result callback for Till, Paybill, and Pochi payments.
     */
    @PostMapping("/webhook/mpesa/b2b")
    public ResponseEntity<String> mpesaB2BWebhook(@RequestBody Map<String, Object> payload) {
        try {
            transactionService.processB2BCallback(payload);
            return ResponseEntity.ok("B2B callback processed successfully");
        } catch (Exception e) {
            return ResponseEntity.badRequest().body("Error processing B2B callback");
        }
    }

    @PostMapping("/webhook/bank")
    public ResponseEntity<String> bankWebhook(
            @RequestBody Map<String, Object> payload,
            @RequestHeader(value = "X-Verif-Hash", required = false) String verifHash) {
        // Security: reject unsigned or tampered webhooks before any processing
        if (!flutterwaveService.verifyWebhookSignature(verifHash)) {
            return ResponseEntity.status(401).body("Unauthorized: invalid or missing X-Verif-Hash");
        }
        try {
            transactionService.processBankCallback(payload);
            return ResponseEntity.ok("Callback processed successfully");
        } catch (Exception e) {
            return ResponseEntity.badRequest().body("Error processing callback");
        }
    }

    @PostMapping("/cex/connect")
    public ResponseEntity<ApiResponse<String>> connectCex(
            @RequestBody Map<String, Object> request) {
        try {
            Long userId = Long.valueOf(request.get("userId").toString());
            String exchange = request.get("exchange").toString();
            String apiKey = request.get("apiKey").toString();
            String apiSecret = request.get("apiSecret").toString();

            cexRoutingService.linkAccount(userId, exchange, apiKey, apiSecret);

            return ResponseEntity.ok(ApiResponse.success("Successfully linked " + exchange + " account", null));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/cex/{userId}/balances")
    public ResponseEntity<ApiResponse<Map<String, BigDecimal>>> getCexBalances(
            @PathVariable Long userId) {
        try {
            Map<String, BigDecimal> balances = cexRoutingService.getAggregatedBalances(userId);
            return ResponseEntity.ok(ApiResponse.success("Balances fetched successfully", balances));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/cex/withdraw")
    public ResponseEntity<ApiResponse<Map<String, Object>>> cexWithdrawToMpesa(
            @RequestBody Map<String, Object> request) {
        try {
            Long userId = Long.valueOf(request.get("userId").toString());
            String asset = request.get("asset").toString();
            BigDecimal amount = new BigDecimal(request.get("amount").toString());
            String mpesaNumber = request.get("mpesaNumber").toString();

            Map<String, Object> result = cexRoutingService.autoRouteToMpesa(userId, asset, amount, mpesaNumber);

            return ResponseEntity.ok(ApiResponse.success("CEX Withdrawal to M-Pesa initiated", result));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    private String getDestination(WithdrawalRequest request) {
        switch (request.getMethod().toUpperCase()) {
            case "MPESA":
                return mpesaService.normalizePhoneNumber(request.getMpesaNumber());
            case "BANK":
                String accountNumber = request.getBankAccount();
                if (accountNumber == null || accountNumber.isBlank()) {
                    throw new IllegalArgumentException("bankAccount is required for BANK withdrawals");
                }
                String bankCode = firstNonBlank(request.getBankCode(), request.getBankName());
                if (bankCode == null || bankCode.isBlank()) {
                    throw new IllegalArgumentException("bankCode is required for BANK withdrawals");
                }
                String bankCountry = firstNonBlank(request.getBankCountry(), "KE");
                String accountName = firstNonBlank(request.getAccountName(), "");
                return accountNumber + "|" + bankCode + "|" + bankCountry + "|" + accountName;
            case "CRYPTO":
                return request.getCryptoAddress();
            default:
                throw new IllegalArgumentException("Invalid withdrawal method");
        }
    }

    private String normalizeMpesaCurrency(String currency) {
        if (currency == null) {
            return null;
        }

        String normalized = currency.trim().toUpperCase();
        if ("KES".equals(normalized) || "KSH".equals(normalized)) {
            return "KSH";
        }
        return null;
    }

    private String normalizeBankCurrency(String currency) {
        if (currency == null || currency.isBlank()) {
            return "KSH";
        }
        String normalized = currency.trim().toUpperCase();
        return "KES".equals(normalized) ? "KSH" : normalized;
    }

    private String firstNonBlank(String... values) {
        for (String value : values) {
            if (value != null && !value.isBlank()) {
                return value.trim();
            }
        }
        return null;
    }

    private String asString(Object value) {
        return value == null ? null : String.valueOf(value);
    }

    private String digitsOnly(String value) {
        return value == null ? null : value.replaceAll("[^0-9]", "");
    }

    private String maskCard(String cardNumber) {
        if (cardNumber == null || cardNumber.length() < 4) {
            return "****";
        }
        return "************" + cardNumber.substring(cardNumber.length() - 4);
    }
}
