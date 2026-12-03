# Java-to-Go Backend Parity: Remaining Gaps

**Purpose:** inventory Java backend functionality that is still absent or only partially implemented in `nylepay-go`. This report is intentionally focused on gaps; it is not a feature specification or a list of already-ported functionality.

## Executive finding

**Do not delete the Java source if the Go backend is expected to replace it with feature parity.**

At the time of this comparison:

- Java registers **110 method-level controller routes** across 20 controllers.
- Go registers **109 `/api/...` routes** (plus `GET /healthz` and hosted checkout routes).
- Matching by HTTP method and route pattern, **no Java controller routes remain absent from Go**.
- One matching route, `POST /api/payments/withdraw`, is **partial**: Go handles M-Pesa withdrawals, not the Java controller's multi-method withdrawal contract.
- Route matching alone does not establish request/response or business-rule parity for other matching routes.

The Java Airtel Money and PesaLink route adapters contain sandbox behavior and explicitly do not provide a live adapter when live mode is enabled. Their existence in Java should not be treated as proof that production provider behavior is already complete.

## Completed from this report

### Authentication and account security — DONE (9/9 routes)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/auth/business-access/request` | Done |
| POST | `/api/auth/business-access/confirm` | Done |
| POST | `/api/auth/verify-mpesa` | Done |
| POST | `/api/auth/forgot-password` | Done |
| POST | `/api/auth/reset-password` | Done |
| POST | `/api/auth/otp/request` | Done |
| POST | `/api/auth/otp/verify` | Done |
| POST | `/api/auth/otp/enable` | Done |
| POST | `/api/auth/otp/disable` | Done |

Implemented with durable, expiring, one-time challenges; authenticated ownership checks for account operations; password-reset token hashing; email verification and reset delivery; M-Pesa SMS verification; OTP rate/attempt limits; and OTP-gated login when 2FA is enabled.

### User identity and wallet — DONE (3/3 routes)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/users/{userId}/crypto-wallet` | Done |
| POST | `/api/users/{userId}/verify-identity` | Done |
| POST | `/api/wallet/create-crypto/{userId}` | Done |

Both wallet routes create the same idempotent EVM custody wallet across Ethereum, Polygon, Arbitrum, and Base; private keys are encrypted with `SECURITY_ENCRYPTION_KEY` and never returned. Identity submission sends the document to Smile Identity only when its live integration is enabled, stores the provider job reference/status (not the document number), and does not auto-approve when provider credentials or live mode are unavailable. AML transaction screening remains outstanding.

### Business access — DONE (3/3 routes)

| Method | Java route | Go status |
|---|---|---|
| GET | `/api/business/me` | Done |
| GET | `/api/business/sandbox-keys` | Done |
| POST | `/api/business/register` | Done |

Sandbox and production secret keys are encrypted at rest with `SECURITY_ENCRYPTION_KEY`; sandbox credentials are revealed for the developer workspace, while production secrets are returned only when first generated or when upgrading a sandbox workspace. Those credentials now authenticate the versioned merchant API; the implementation is listed below.

### KYC — DONE (3/3 routes)

| Method | Java route | Go status |
|---|---|---|
| GET | `/api/kyc/status` | Done |
| POST | `/api/kyc/submit` | Done |
| POST | `/api/kyc/webhook` | Done |

KYC submission reuses the Smile Identity integration and Java request fields; identity documents are not echoed or logged. The callback validates Smile ID's signed timestamp and freshness window before applying a result, and successful verification assigns an account number. Go does not auto-approve submissions when the provider is disabled. The displayed unverified monthly limit is not yet enforced by transaction routes; `canTransact` and AML screening remain gaps.

### Administration and compliance — DONE (16/16 routes)

| Method | Java route | Go status |
|---|---|---|
| GET | `/api/admin/metrics` | Done |
| GET | `/api/admin/transactions` | Done |
| PUT | `/api/admin/transactions/{id}/status` | Done |
| POST | `/api/admin/transactions/{id}/reversal/resolve` | Done |
| GET | `/api/admin/users` | Done |
| GET | `/api/admin/users/{userId}` | Done |
| GET | `/api/admin/users/search` | Done |
| POST | `/api/admin/users/gdpr-erasure` | Done |
| GET | `/api/admin/transaction-record` | Done |
| GET | `/api/admin/merchants/metrics` | Done |
| GET | `/api/admin/merchants` | Done |
| GET | `/api/admin/merchants/{merchantId}` | Done |
| POST | `/api/admin/merchants/{merchantId}/approval` | Done |
| POST | `/api/admin/users/{userId}/legal-hold` | Done |
| GET | `/api/admin/webhooks/failed` | Done |
| POST | `/api/admin/webhooks/{id}/retry` | Done |

Every admin route checks the authenticated user's current database role. User details and searches are privacy-safe; GDPR erasure anonymizes account and merchant data while retaining financial records. Deposit completion and transfer reversal update wallet balances and transaction records atomically. Failed webhook retry matches Java's queued `RETRYING` state.

### Merchant and checkout — DONE (11/11 routes)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/merchant/register` | Done |
| GET | `/api/merchant/profile` | Done |
| POST | `/api/merchant/payment-link` | Done |
| GET | `/api/merchant/payments` | Done |
| POST | `/api/merchant/refund` | Done |
| POST | `/api/merchant/settlement-account` | Done |
| POST | `/api/merchant/activate/{merchantId}` | Done |
| GET | `/api/merchant/pay/{reference}` | Done |
| POST | `/api/merchant/pay/{reference}/initiate` | Done |
| GET | `/api/merchant/pay/{reference}/status` | Done |
| GET | `/checkout/{reference}` | Done |

Merchant secret keys are encrypted at rest and shown only during registration. Checkout and hosted assets are public; wallet payment requires a valid customer JWT matching the supplied user ID. M-Pesa callbacks now complete checkout sessions idempotently and retain the merchant's net amount as pending settlement. Provider refunds, automatic merchant settlements, webhook delivery, and card-payment completion still need their provider/service implementations; see the service gaps below.

### Versioned merchant API — DONE (3/3 routes)

| Method | Java route | Go status |
|---|---|---|
| GET | `/api/v1/merchant/balance` | Done |
| POST | `/api/v1/merchant/charges` | Done |
| POST | `/api/v1/merchant/transfers` | Done |

These routes use the encrypted merchant secret key (`npy_sec_...` or `npy_test_sk_...`), not a user JWT. Sandbox balance/charge/transfer behavior is simulated; live charges use M-Pesa STK Push, and live transfers reserve settlement funds before initiating M-Pesa B2C. Provider callbacks do not yet finalize merchant API transfer records, so live transfers can remain `PROCESSING`.

### Payment rails and provider operations — CORE SERVICES IMPLEMENTED; SELECTED FLOWS REMAIN DISABLED

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/payments/bank/link` | Implemented; live-mode Flutterwave account resolution and verified bank-detail persistence |
| POST | `/api/payments/bank/route-to-mpesa` | Implemented; initiates Flutterwave transfer and only requests M-Pesa B2C after a successful bank callback |
| POST | `/api/payments/visa/send` | Implemented to Java's extent; validates and queues the withdrawal, reserves amount plus card fee, and stores only masked card details |
| POST | `/api/payments/transfer` | Wallet transfer works with authenticated sender ownership and Java recipient identifiers; Java transfer fee policy and receipt fields are not yet matched |
| POST | `/api/payments/transactions/{id}/reversal-requests` | Done; sender ownership, completed-transfer checks, and single-workflow reversal metadata are persisted |
| POST | `/api/payments/convert` | Done; Java fixed-rate pairs and the 1% conversion fee are applied and ledgered; live FX refresh and Java receipt fields are not implemented |
| POST | `/api/payments/webhook/mpesa/b2b` | Done; requires the configured M-Pesa webhook secret and processes matching transactions idempotently |
| POST | `/api/payments/webhook/bank` | Done; validates Flutterwave's configured `X-Verif-Hash` and processes matching bank transactions idempotently |
| POST | `/api/payments/cex/connect` | Implemented for live-mode Binance/Bybit read access; credentials are encrypted at rest |
| GET | `/api/payments/cex/{userId}/balances` | Implemented for live-mode Binance/Bybit balance retrieval and aggregation |
| POST | `/api/payments/cex/withdraw` | Intentionally disabled per user choice; Java sells assets but does not complete an M-Pesa payout |

Flutterwave and CEX live calls are opt-in. The bank-to-M-Pesa route mirrors Java's Flutterwave outbound bank-transfer contract; it does not debit the user's bank account. M-Pesa dispatch status is recorded as submitted, rejected, or unknown, but its final disbursement callback is not linked back to this route. Visa remains a queued withdrawal because Java has no live Visa settlement provider. Callback secrets and provider credentials come from environment-backed configuration; credentials are not included in responses or logs. These limits, wallet-transfer fee/receipt differences, and the remaining gaps below mean Java deletion is still unsafe.

### Local M-Pesa payments — DONE (4/4 routes)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/payments/local/till` | Done |
| POST | `/api/payments/local/paybill` | Done |
| POST | `/api/payments/local/pochi` | Done |
| POST | `/api/payments/local/send` | Done |

The Go routes reserve wallet funds transactionally, apply the Java fee bands and blocking KYC/fraud limits, and reconcile provider callbacks idempotently. Failed/timed-out Till, Paybill, and Pochi callbacks refund principal only to match Java; definitive provider-initiation rejection reverses the full reservation. Send Money callback refunds are a Go extension because Java has no equivalent callback flow. Java audit/email notifications and soft fraud-alert behavior remain outstanding.

### Cards — DONE (5/5 routes)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/card/paystack/initiate` | Done |
| POST | `/api/card/stripe/initiate` | Done |
| POST | `/api/card/webhook/paystack` | Done |
| POST | `/api/card/webhook/stripe` | Done |
| GET | `/api/card/paystack/verify/{reference}` | Done |

Initiation and Paystack verification require JWT authentication. Paystack HMAC-SHA512 and Stripe timestamped HMAC-SHA256 signatures are checked against the raw webhook body before processing; successful events credit the wallet and finalize the transaction atomically and idempotently. Card data is entered with the provider and is not stored by Go. The Java AML KES threshold behavior for these endpoints is preserved; separate AML service and saved-card persistence gaps remain listed below.

### Crypto and on-chain — ROUTES IMPLEMENTED (8/8; service gaps remain)

| Method | Java route | Status |
|---|---|---|
| GET | `/api/crypto/deposit-address` | Done |
| POST | `/api/crypto/swap` | Done |
| POST | `/api/crypto/withdraw-to-cex` | Done |
| POST | `/api/crypto/webhook/deposit` | Done |
| POST | `/api/crypto/deposit/{txHash}/confirm` | Done |
| POST | `/api/crypto/withdraw/initiate` | Done |
| POST | `/api/crypto/withdraw/{transactionId}/confirm` | Done |
| GET | `/api/crypto/withdraw/{transactionId}/status` | Done |

These routes use authenticated user ownership, HMAC-verified and idempotent deposits, confirmation checks against configured EVM RPCs, transactional balance reservations/refunds, and Binance execution disabled unless `CRYPTO_LIVE_MODE=true`. Swap settlement uses provider-reported fills and returns unspent reserved input. CEX withdrawals require verified KYC, but monthly limits, AML/fraud checks, and audit logging are not implemented. On-chain withdrawals remain `PROCESSING` until an external finality/reconciliation workflow is added. Ethereum token contracts are configured in code; Polygon, Arbitrum, and Base token withdrawals require verified contract addresses in configuration. No live exchange order or blockchain transaction was submitted during validation.

### Centralized exchanges — ROUTES IMPLEMENTED (3/3; M-Pesa withdrawal disabled)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/cex/link` | Done |
| GET | `/api/cex/balances` | Done |
| POST | `/api/cex/withdraw` | Registered; returns 503 by explicit choice |

Linking and aggregated balances use authenticated ownership, Binance/Bybit signed requests, and AES-GCM encrypted per-user API credentials. Linked-account sell-to-fiat and on-chain withdrawal provider operations require `CEX_LIVE_MODE=true`; no real exchange requests were made during implementation. CEX-to-M-Pesa remains disabled because Java's flow does not complete the M-Pesa payout.

### Exchange — ROUTES IMPLEMENTED (2/2)

| Method | Java route | Go status |
|---|---|---|
| GET | `/api/exchange/rate` | Done; public live quote |
| POST | `/api/exchange/swap` | Done; authenticated, uses the authenticated user's account |

Exchange swaps reuse the crypto swap reservation, Binance execution, and settlement flow. Live trades remain disabled unless `CRYPTO_LIVE_MODE=true`; the route tests use a simulated provider and submit no live orders.

### Routing and sandbox — ROUTES IMPLEMENTED (5/5; execution remains partial)

| Method | Java route | Go status |
|---|---|---|
| POST | `/api/routes/quote` | Done; public quote with live market rates when available and explicit static fallback |
| POST | `/api/routes/execute` | Done; authenticated wallet transfer and wallet conversion |
| GET | `/api/routes/capabilities` | Done; public |
| GET | `/api/routes/{routeId}` | Done; authenticated, scoped to the current user |
| GET | `/api/sandbox/health` | Done; public and does not claim that provider live modes are enabled |

Route quotes use the configured ExchangeRate-API and CoinGecko sources with a five-minute cache; static rates are explicitly identified as fallbacks. Wallet-to-wallet transfers debit the quoted fee and persist an idempotency reference atomically; wallet currency conversions are also persisted and idempotent. Other source/destination rail combinations remain quote-only and return `ROUTE_NOT_AUTOMATED`; provider-specific orchestration, scheduled FX refresh, and conversion quote/settlement parity are not complete. Tests used local fake providers; no external market or payment provider was contacted during validation.

## Remaining missing API routes

**Total remaining absent Java controller routes: 0.** This is route registration coverage only. It does not imply full behavioral or service parity.

## Partial route behavior

### `POST /api/payments/withdraw`

The Go route invokes the M-Pesa withdrawal handler. It does not implement the broader Java payment-controller withdrawal behavior across the other supported methods/rails. Treat this API as **partial**, not as Java-equivalent.

Overlapping method/path matches are only route-level matches. Their behavioral parity (validation, response shape, state changes, provider behavior, and error handling) still needs endpoint-by-endpoint verification before Java can be removed. Routing execution remains limited to internal wallet transfers and conversions; other rail pairs are quote-only in Go.

## Missing or incomplete service functions

The Java service layer contains 42 source files. Go has core auth, M-Pesa, HTTP, identity, wallet, email, and PostgreSQL packages, plus partial crypto, CEX, and EVM equivalents described below. A matching configuration struct or Go model is not a service implementation.

### Authentication, identity, and email

- **OTP/2FA (`OtpService`)**: request, verification, enable/disable, rate limits, and login challenge are implemented. Java's `requiresOtp` helper has no callers in Java controllers, so it has no separate route behavior to port.
- **Account recovery and verification**: business-access request/confirmation, password reset, M-Pesa verification, and Smile Identity submission are implemented. KYC result processing is implemented; AML workflows remain absent.
- **KYC/AML (`KycService`, `AmlScreeningService`)**: Smile Identity submission, `processKycWebhook`, and `getKycStatus` are implemented. Card deposits preserve Java's KES conversion and AML threshold decision; `canTransact` and AML screening for other transaction flows remain missing. Java's ComplyAdvantage call is itself a TODO, and no FRC report filing is implemented.
- **Email notifications (`EmailService`)**: transaction notifications remain absent. Go Resend now handles registration welcome email, business-access verification, password reset, and security codes.

### Routing, FX, and banking

- **Route quote/execution (`RouteQuoteService`, `RouteExecutionService`)**: `quote`, `normalizeRail`, `normalizeAsset`, `normalizeCountry`, and `execute`, including route status lookup.
- **Fees (`RouteFeePolicy`)**: `quote`, `calculate`, and `getPercent` by rail, currency, and merchant.
- **Provider adapters**: `AirtelMoneyRoutingService.collect`/`payout`, `PesaLinkRoutingService.payout`, and `PayPalRoutingService.createCheckoutOrder`/`payout`. Java's Airtel Money and PesaLink live-mode adapters are themselves stubs, as noted above.
- **Cross-rail movement (`ExchangeRoutingService`)**: `moveBankToMpesa` now initiates the Java-compatible Flutterwave transfer and dispatches M-Pesa B2C after bank confirmation; final M-Pesa disbursement callback reconciliation is not linked to this route. `moveCexToBank` remains absent.
- **FX service (`FxRateService`)**: Go conversion now uses Java's fixed currency pairs and 1% fee and records conversion/fee ledger entries. Live `getRate` behavior and scheduled rate refresh/caching remain absent.
- **Bank transfer (`BankTransferService`)**: `initiateLocalBankTransfer` and `resolveAccount` are implemented through the Go Flutterwave client and remain disabled unless live mode and credentials are configured.
- **Flutterwave provider (`services/providers/FlutterwaveService`)**: `X-Verif-Hash` callback validation, transfer initiation, and account resolution are implemented; broader provider operations are not.

### Payments, cards, crypto, and exchanges

- **Card processing**: Paystack/Stripe initiation, Paystack verification, signed webhooks, and idempotent wallet credits are implemented. Provider refund methods (`PaystackCardService.refund`, `StripeCardService.refund`) remain absent; saved-card persistence also remains absent.
- **Crypto exchange (`CryptoExchangeService`)**: Go now provides equivalents for `processIncomingDeposit`, `getOrCreateDepositAddress`, `withdrawToExternal`, `getExchangeRate`, and `swapCrypto` through the crypto HTTP handlers, store, and Binance client. Live execution is opt-in. AML/fraud screening and audit events remain absent.
- **CEX integrations**: Binance/Bybit `verifyConnection`, `fetchBalances`, encrypted credential persistence, `linkAccount`, and `getAggregatedBalances` are implemented. Linked-account `sellToFiat`, `withdrawOnChain`, and legacy `externalWithdraw` operations are implemented behind `CEX_LIVE_MODE`; `autoRouteToMpesa` remains intentionally disabled per user choice. Separate NylePay crypto trading/withdrawal uses `CRYPTO_LIVE_MODE`.
- **On-chain operations (`OnChainDepositService`, `OnChainWithdrawalService`)**: Go now verifies deposit webhook HMACs, records/idempotently credits confirmed deposits, creates custody addresses, reserves and dispatches withdrawals, and checks RPC confirmations. Withdrawal finality callbacks/reconciliation remain absent; records can remain `PROCESSING`.
- **Expanded M-Pesa service operations**: `registerURLs`, `simulateC2B`, `getAccountBalance`, `validateCallback`, `extractTransactionDetails`, and `extractDisbursementDetails` are not exposed by Go routes. Local Till, Paybill, and Pochi payment routes are implemented.

### Merchants, audit, administration, and fraud

- **Merchant lifecycle (`MerchantService`)**: registration, payment links, merchant session queries, and activation are implemented. The versioned merchant API authenticates encrypted API keys, simulates sandbox operations, initiates live M-Pesa charges, and reserves funds for live M-Pesa transfers; transfer callbacks do not yet finalize those records.
- **Refunds and settlements (`RefundService`, `SettlementService`)**: wallet-checkout refunds are atomic; Paystack/Stripe provider refunds, automatic M-Pesa/bank settlements, `processPendingSettlements`, and `settleMerchantRealTime` remain absent. Go retains confirmed checkout amounts in `pending_settlement` unless a merchant API transfer explicitly reserves them for an M-Pesa payout.
- **Merchant webhooks (`WebhookDeliveryService`)**: `deliverPaymentSuccess`, `deliverRefundSuccess`, `retryFailedDeliveries`, `adminRetry`, and `getFailedDeliveries`, including failed-delivery persistence and scheduled retries.
- **Administration (`AdminService`)**: the 16 controller routes are implemented in Go HTTP/store code. The admin role guard, privacy-safe lookup, transaction records, GDPR anonymization, merchant approval, legal holds, and webhook retry are covered; Java's unexposed paginated user-directory service method and audit logging are not ported.
- **Fraud checks (`AntiFraudService`)**: `checkTransaction`, `checkTransactionWithBeneficiary`, and `checkWithdrawal`, including velocity/daily-limit/rapid-fire checks, beneficiary and location signals, soft flags, and fraud blocking.
- **Audit logging (`AuditLogService`)**: event/login/fraud/payment/KYC/admin-action logging; `getUserAuditLog`, `getRecentFraudAlerts`, `exportUserAuditTrail`, `countRecentFailedLogins`, and `countIpEvents`.

### Transaction maintenance and operational behavior

- **Stale transaction sweeper (`TransactionMaintenanceService`)**: scheduled provider-specific expiration, withdrawal refunds, and audit events (`expireStaleTransactions`, `expire`).
- **Scheduled jobs**: Java refreshes FX rates every five minutes, expires stale transactions every 30 minutes, and retries failed merchant webhooks on a schedule. These jobs are not present in the Go backend.
- **Asynchronous workflows**: Java uses async execution for email, audit, and webhook delivery. Corresponding complete Go workflows, persistence, retry, and failure handling are not implemented.

### Java service-class inventory

This accounts for all **42 Java service-layer source files**. "Core counterpart" means Go has some related functionality; it does not assert method-for-method parity.

| Java package | Java service classes | Go status |
|---|---|---|
| Core services | `AdminService` | Core admin routes implemented in Go HTTP/store code; Java-only unexposed user-directory method remains absent |
| Core services | `AntiFraudService`, `AuditLogService`, `CryptoExchangeService`, `FxRateService`, `TransactionMaintenanceService` | Partial: crypto exchange/deposit/withdrawal functionality now exists in Go HTTP/store/provider code; AML/fraud checks, audit logging, FX live refresh, and transaction maintenance remain absent |
| Core services | `BankTransferService`, `BinanceApiClient` | Partial: Flutterwave account resolution/transfers and Binance live account verification/balances exist; remaining provider operations are documented above |
| Core services | `OtpService` | Core OTP and 2FA flows implemented; Java's payment-operation helper has no controller callers |
| Core services | `EmailService` | Partial: welcome, business verification, reset, and OTP email are wired; transaction notifications remain absent |
| Core services | `MpesaService` | Partial: core M-Pesa deposit/withdrawal and M-Pesa number verification exist; additional Java operations are listed above |
| Core services | `AuthenticatedUserResolver`, `CustomUserDetailsService`, `JwtService` | Related user lookup/auth/token functions exist in Go handlers/auth; full behavior parity has not been established |
| Core services | `TransactionService`, `UserService`, `WalletService` | Partial: basic transaction, user, balance, transfer, conversion, reversal-request, callback settlement, and encrypted EVM wallet paths exist; transfer fee/receipt parity and other workflows listed in this report remain missing |
| `services/routing` | `AirtelMoneyRoutingService`, `ExchangeRoutingService`, `PayPalRoutingService`, `PesaLinkRoutingService`, `RouteExecutionService`, `RouteFeePolicy`, `RouteQuoteService` | Partial equivalent in `internal/routing`, `internal/httpapi`, and `internal/store`: route quote, capabilities, status, sandbox health, atomic/idempotent wallet transfer and conversion exist; provider-specific route execution remains absent |
| `services/card` | `CardPaymentService`, `PaystackCardService`, `StripeCardService` | No equivalent card service package |
| `services/cex` | `BinanceProviderImpl`, `BybitApiClient`, `BybitProviderImpl`, `CexRoutingService`, `ICexProvider` | Partial equivalent in `internal/cex`: Binance/Bybit linked-account verification, balances, sell-to-fiat and external withdrawal are implemented behind `CEX_LIVE_MODE`; CEX-to-M-Pesa routing is intentionally disabled |
| `services/chain` | `ChainConfig`, `OnChainDepositService`, `OnChainWithdrawalService` | Partial equivalent in `internal/chain`, `internal/httpapi`, and `internal/store`: EVM transaction signing, RPC confirmation checks, deposit accounting, and withdrawal dispatch exist; withdrawal finality reconciliation remains absent |
| `services/kyc` | `AmlScreeningService`, `KycService` | Partial: KYC submit/status/webhook routes are implemented; monthly-limit enforcement and AML screening remain missing |
| `services/merchant` | `MerchantService`, `RefundService`, `SettlementService`, `WebhookDeliveryService` | No equivalent merchant service package |
| `services/providers` | `FlutterwaveService` | Partial equivalent in `internal/flutterwave`: account resolution, bank transfer initiation, and existing webhook validation |

## Persistence gaps

Go's `internal/store/postgres.go` creates these tables:

- `users`
- `auth_challenges`
- `wallets`
- `wallet_balances`
- `crypto_wallets`
- `transactions`
- `merchants` (business workspace and registration fields)
- `checkout_sessions`
- `webhook_delivery_logs`
- `user_bank_details` (verified bank accounts)
- `user_exchange_keys` (AES-GCM encrypted API credentials)

The following Java entity/repository-backed data has no corresponding Go table/repository implementation:

- `audit_logs`
- `payment_methods`
- `saved_cards`
- `refunds`
The Go schema now includes the email-verification, OTP-secret, and legal-hold fields used by the implemented flows. These schema additions are applied by `EnsureSchema`; no `.env` database migration was run during this implementation.

## Cross-cutting gaps

- **Rate limiting**: Go enforces per-user/per-purpose challenge rate limits in PostgreSQL. Java's broader `RateLimitFilter` behavior remains unimplemented; Redis configuration alone is not rate limiting.
- **Merchant authentication and authorization**: the versioned merchant API validates encrypted secret keys against the current merchant status, separate from user JWTs; admin routes check the authenticated user's current database role.
- **Sensitive-data encryption**: crypto-wallet private keys, merchant API secrets, and CEX API credentials are encrypted at rest with `SECURITY_ENCRYPTION_KEY`.
- **Operational administration**: Java has admin initialization, API documentation configuration, and broader exception/security configuration. The admin routes listed as complete are implemented; initialization, documentation, and broader configuration remain gaps.

## Java deletion decision

This comparison does **not** support deleting the Java backend yet. All Java controller route patterns are now registered in Go, but generic payment withdrawal remains partial, most routing rail combinations are quote-only, and major service, persistence, provider, security, and scheduled-job behavior is still missing. Crypto/on-chain routes now exist, but on-chain withdrawal finality reconciliation, AML/fraud controls, and audit logging remain gaps. Before Java removal, implement or explicitly retire each listed capability, then verify route contracts and critical workflows against the Java behavior.

## Source basis

- Java routes: `src/main/java/com/nyle/nylepay/controllers/` (20 controller classes, 110 method mappings).
- Java services: `src/main/java/com/nyle/nylepay/services/` (42 source files).
- Java entities and repositories: `src/main/java/com/nyle/nylepay/models/` and `src/main/java/com/nyle/nylepay/repositories/`.
- Go route registry: `nylepay-go/internal/httpapi/server.go`.
- Go schema: `nylepay-go/internal/store/postgres.go`.
- Go domain structs: `nylepay-go/internal/models/`.
