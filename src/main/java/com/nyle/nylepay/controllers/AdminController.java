package com.nyle.nylepay.controllers;

import com.nyle.nylepay.dto.ApiResponse;
import com.nyle.nylepay.dto.LegalHoldRequest;
import com.nyle.nylepay.dto.ReversalResolutionRequest;
import com.nyle.nylepay.models.Merchant;
import com.nyle.nylepay.models.User;
import com.nyle.nylepay.services.AdminService;
import com.nyle.nylepay.services.TransactionService;
import com.nyle.nylepay.services.UserService;
import com.nyle.nylepay.services.merchant.WebhookDeliveryService;
import jakarta.validation.Valid;
import org.springframework.format.annotation.DateTimeFormat;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.*;

import java.math.BigDecimal;
import java.time.LocalDate;
import java.util.Map;

@RestController
@RequestMapping("/api/admin")
public class AdminController {
    
    private final AdminService adminService;
    private final TransactionService transactionService;
    private final UserService userService;
    private final WebhookDeliveryService webhookDeliveryService;

    public AdminController(AdminService adminService,
            TransactionService transactionService,
            UserService userService,
            WebhookDeliveryService webhookDeliveryService) {
        this.adminService            = adminService;
        this.transactionService      = transactionService;
        this.userService             = userService;
        this.webhookDeliveryService  = webhookDeliveryService;
    }

    // DASHBOARD METRICS
    @GetMapping("/metrics")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getMetrics() {
        try {
            var metrics = adminService.getDashboardMetrics();
            return ResponseEntity.ok(ApiResponse.success("Metrics retrieved", metrics));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    // TRANSACTION MONITORING
    @GetMapping("/transactions")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getTransactions(
            @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size,
            @RequestParam(required = false) String status) {
        try {
            var transactions = adminService.getAllTransactions(page, size, status);
            return ResponseEntity.ok(ApiResponse.success("Transactions retrieved", Map.of(
                    "content", transactions.getContent(),
                    "totalPages", transactions.getTotalPages(),
                    "totalElements", transactions.getTotalElements(),
                    "page", page,
                    "size", size)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PutMapping("/transactions/{id}/status")
    public ResponseEntity<ApiResponse<String>> updateTransactionStatus(
            @PathVariable Long id,
            @RequestParam String status,
            @RequestParam(required = false) String notes) {
        try {
            transactionService.updateTransactionStatus(id, status, notes);
            return ResponseEntity.ok(ApiResponse.success("Transaction status updated"));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/transactions/{id}/reversal/resolve")
    public ResponseEntity<ApiResponse<Map<String, Object>>> resolveReversal(
            @PathVariable Long id,
            @Valid @RequestBody ReversalResolutionRequest request) {
        try {
            Map<String, Object> response = transactionService.resolveTransferReversal(
                    id,
                    request.getRecipientOutcome(),
                    request.getSupportAgentUserId(),
                    request.getNotes());
            return ResponseEntity.ok(ApiResponse.success("Reversal review recorded", response));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    // USER MANAGEMENT
    @GetMapping("/users")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getUsers(
            @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {
        try {
            var metrics = adminService.getDashboardMetrics();
            return ResponseEntity.ok(ApiResponse.success("User aggregate retrieved", Map.of(
                    "totalUsers", metrics.getOrDefault("totalUsers", 0),
                    "message", "User directory listing is disabled. Use /api/admin/users/search with a specific identifier.")));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/users/{userId}")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getUserDetail(
            @PathVariable Long userId) {
        try {
            var detail = adminService.searchUserPrivacySafe("USER_ID", String.valueOf(userId));
            return ResponseEntity.ok(ApiResponse.success("User detail retrieved", detail));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/users/search")
    public ResponseEntity<ApiResponse<Map<String, Object>>> searchUser(
            @RequestParam(required = false) String identifierType,
            @RequestParam String identifier) {
        try {
            return ResponseEntity.ok(ApiResponse.success(
                    "User lookup completed",
                    adminService.searchUserPrivacySafe(identifierType, identifier)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/users/gdpr-erasure")
    public ResponseEntity<ApiResponse<Map<String, Object>>> eraseUserForGdpr(
            @RequestBody Map<String, Object> body) {
        try {
            Map<String, Object> result = adminService.eraseUserForGdpr(
                    asString(body.get("identifierType")),
                    asString(body.get("identifier")),
                    asString(body.get("requestReference")),
                    asString(body.get("reason")));
            return ResponseEntity.ok(ApiResponse.success("GDPR erasure recorded", result));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/transaction-record")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getTransactionRecord(
            @RequestParam(required = false) String identifierType,
            @RequestParam String identifier,
            @RequestParam @DateTimeFormat(iso = DateTimeFormat.ISO.DATE) LocalDate startDate,
            @RequestParam @DateTimeFormat(iso = DateTimeFormat.ISO.DATE) LocalDate endDate,
            @RequestParam String purpose,
            @RequestParam(required = false) String authorityReference) {
        try {
            Map<String, Object> result = adminService.getTransactionRecord(
                    identifierType, identifier, startDate, endDate, purpose, authorityReference);
            return ResponseEntity.ok(ApiResponse.success("Transaction record generated", result));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    // MERCHANT + API OPERATIONS
    @GetMapping("/merchants/metrics")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getMerchantMetrics() {
        try {
            return ResponseEntity.ok(ApiResponse.success(
                    "Merchant API metrics retrieved",
                    adminService.getMerchantMetrics()));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/merchants")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getMerchants(
            @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "50") int size,
            @RequestParam(required = false) String status) {
        try {
            var merchants = adminService.getAllMerchants(page, size, status);
            return ResponseEntity.ok(ApiResponse.success("Merchants retrieved", Map.of(
                    "content", merchants.getContent(),
                    "totalPages", merchants.getTotalPages(),
                    "totalElements", merchants.getTotalElements(),
                    "page", page,
                    "size", size)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @GetMapping("/merchants/{merchantId}")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getMerchantDetail(@PathVariable Long merchantId) {
        try {
            return ResponseEntity.ok(ApiResponse.success(
                    "Merchant detail retrieved",
                    adminService.getMerchantDetail(merchantId)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/merchants/{merchantId}/approval")
    public ResponseEntity<ApiResponse<Map<String, Object>>> updateMerchantApproval(
            @PathVariable Long merchantId,
            @RequestBody Map<String, Object> body) {
        try {
            BigDecimal feePercent = body.get("feePercent") != null
                    ? new BigDecimal(body.get("feePercent").toString())
                    : null;
            Merchant merchant = adminService.updateMerchantApproval(
                    merchantId,
                    asString(body.get("status")),
                    asString(body.get("kycStatus")),
                    feePercent);
            return ResponseEntity.ok(ApiResponse.success("Merchant approval updated", Map.of(
                    "merchantId", merchant.getId(),
                    "status", merchant.getStatus(),
                    "kycStatus", merchant.getKycStatus(),
                    "feePercent", merchant.getFeePercent())));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/users/{userId}/legal-hold")
    public ResponseEntity<ApiResponse<Map<String, Object>>> applyLegalHold(
            @PathVariable Long userId,
            @Valid @RequestBody LegalHoldRequest request) {
        try {
            User user = userService.applyLegalHold(
                    userId,
                    request.getAction(),
                    request.getAuthority(),
                    request.getCourtOrderReference(),
                    request.getReason(),
                    request.getHoldUntil());
            return ResponseEntity.ok(ApiResponse.success("Account legal hold updated", Map.of(
                    "userId", user.getId(),
                    "accountStatus", user.getAccountStatus(),
                    "authority", user.getLegalHoldAuthority(),
                    "courtOrderReference", user.getLegalHoldReference(),
                    "holdUntil", user.getLegalHoldUntil() != null ? user.getLegalHoldUntil() : "")));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    // WEBHOOK DELIVERY — Fix 10: visibility + manual retry
    @GetMapping("/webhooks/failed")
    public ResponseEntity<ApiResponse<Map<String, Object>>> getFailedWebhooks(
            @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {
        try {
            var result = webhookDeliveryService.getFailedDeliveries(page, size);
            return ResponseEntity.ok(ApiResponse.success("Failed webhook deliveries", Map.of(
                    "content",       result.getContent(),
                    "totalPages",    result.getTotalPages(),
                    "totalElements", result.getTotalElements(),
                    "page",  page,
                    "size",  size)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/webhooks/{id}/retry")
    public ResponseEntity<ApiResponse<String>> retryWebhookDelivery(@PathVariable Long id) {
        try {
            webhookDeliveryService.adminRetry(id);
            return ResponseEntity.ok(ApiResponse.success("Webhook retry queued for delivery log id=" + id));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    private String asString(Object value) {
        return value == null ? null : value.toString();
    }
}
