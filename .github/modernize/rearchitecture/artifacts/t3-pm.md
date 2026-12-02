# t3 — Java Backend Endpoint, Behavior, and Parity Inventory

**Task**: t3  
**Role**: pm  
**Phase**: Discovery  
**Status**: Complete — inventory and parity requirements established  

## Scope Baseline

- **Discovery method**: Source scan of `src/main/java/com/nyle/nylepay/`, project policy documents, Java test inventory, and the Phase 1 Go target.
- **Java production classes**: 119 reported; 20 controller classes include 19 REST controllers plus one hosted-checkout MVC controller.
- **Method-level endpoint mappings**: 110.
- **Repositories**: 13.
- **Services**: 42 Java service files reported across root and feature subpackages.
- **Tests**: 7 Java test files reported.
- **Items in scope**: Every Java method-level HTTP mapping, the public/authenticated route policy, provider callbacks, financial rules, persistence semantics, and observable success/error behavior.
- **Items not in scope**: Frontends, Flutter, Java source modification, and unrelated project files.

## Upstream Artifacts Consumed

- `/home/langa/Projects/nyle_pay/.github/modernize/rearchitecture/artifacts/constitution.md` — rewrite, source-fidelity, security, financial, persistence, and honest-status constraints.
- `/home/langa/Projects/nyle_pay/.github/modernize/rearchitecture/clarification.md` — Go `net/http`, preserve API behavior, preserve auth, PostgreSQL migration TBD, default SLA, and partial-test posture.
- `/home/langa/Projects/nyle_pay/AUTH_SECURITY.md` — JWT, PIN, merchant-session, and login security behavior.
- `/home/langa/Projects/nyle_pay/FUNDS_FLOW.md` — wallet, transaction, gateway, CEX, and ACID flows.
- `/home/langa/Projects/nyle_pay/TRANSACTION_FEES_POLICY.md` — fee, excise, VAT, amount-band, and balance rules.
- `/home/langa/Projects/nyle_pay/ACCOUNT_POLICY.md` — account identifiers, privacy, no-recycling, and legal hold principles.

## Evidence Mapping

- `constitution.md#Observable API and Security Parity` → REQ-001 through REQ-009.
- `constitution.md#Exact Financial and Ledger Safety` → REQ-010 through REQ-016.
- `constitution.md#Persistence and Provider Truth` → REQ-017 through REQ-024.
- `clarification.md#Backend` → REQ-001, REQ-025, and Go-hosted implementation requirement.
- `AUTH_SECURITY.md#JWT Secret Handling` and `#Backend PIN model` → REQ-004 through REQ-007.
- `FUNDS_FLOW.md#ACID Compliance & Safety` → REQ-012 through REQ-018.
- `TRANSACTION_FEES_POLICY.md#Implemented Backend Flow` → REQ-010, REQ-014, and REQ-015.
- `ACCOUNT_POLICY.md#Account Creation & Identifiers` → REQ-027 and REQ-028.

## Current Go Baseline

The Go target currently has:

- 17 Go files.
- 13 Java-equivalent model files, DTO/config packages, and server bootstrap.
- Exact-decimal DTO support using `shopspring/decimal`.
- `GET /healthz` only.
- No repository/store, service, controller/handler, auth/security, idempotency, provider, or CEX/crypto implementation.
- No Go API parity test scripts were found.
- `go test ./...` is currently blocked by the missing `github.com/shopspring/decimal` `go.sum` entry.

## API Endpoint Inventory

The standard success envelope is `{"success":true,"message":"...","data":...}`. The standard error envelope is `{"success":false,"message":"...","data":...}` where applicable. Validation failures use HTTP 400 and a field-error map. Not-found uses HTTP 404. Insufficient balance uses HTTP 400. Internal exceptions use HTTP 500 or a runtime-specific 400 as defined by the Java global exception handler.

| Controller | Count | Routes |
|---|---:|---|
| AppPinController | 2 | `POST /api/app-pin/setup`; `POST /api/app-pin/verify` |
| RouteController | 4 | `POST /api/routes/quote`; `POST /api/routes/execute`; `GET /api/routes/capabilities`; `GET /api/routes/{routeId}` |
| OnChainController | 5 | `POST /api/crypto/webhook/deposit`; `POST /api/crypto/deposit/{txHash}/confirm`; `POST /api/crypto/withdraw/initiate`; `POST /api/crypto/withdraw/{transactionId}/confirm`; `GET /api/crypto/withdraw/{transactionId}/status` |
| SandboxController | 1 | `GET /api/sandbox/health` |
| UserController | 11 | `GET /api/users/{userId}`; `PUT /api/users/{userId}/mpesa`; `PUT /api/users/{userId}/bank`; `POST /api/users/{userId}/crypto-wallet`; `GET /api/users/{userId}/balance`; `GET /api/users/{userId}/balance/{currency}`; `POST /api/users/{userId}/transfer`; `POST /api/users/{userId}/convert`; `GET /api/users/search`; `PUT /api/users/{userId}/profile`; `POST /api/users/{userId}/verify-identity` |
| MerchantApiController | 3 | `GET /api/v1/merchant/balance`; `POST /api/v1/merchant/charges`; `POST /api/v1/merchant/transfers` |
| AuthController | 13 | `POST /api/auth/business-access/request`; `POST /api/auth/business-access/confirm`; `POST /api/auth/register`; `POST /api/auth/login`; `POST /api/auth/verify-mpesa`; `POST /api/auth/refresh-token`; `POST /api/auth/logout`; `POST /api/auth/forgot-password`; `POST /api/auth/reset-password`; `POST /api/auth/otp/request`; `POST /api/auth/otp/verify`; `POST /api/auth/otp/enable`; `POST /api/auth/otp/disable` |
| ExchangeController | 2 | `GET /api/exchange/rate`; `POST /api/exchange/swap` |
| WalletController | 2 | `POST /api/wallet/create-crypto/{userId}`; `GET /api/wallet/balances/{userId}` |
| AdminController | 16 | `GET /api/admin/metrics`; `GET /api/admin/transactions`; `PUT /api/admin/transactions/{id}/status`; `POST /api/admin/transactions/{id}/reversal/resolve`; `GET /api/admin/users`; `GET /api/admin/users/{userId}`; `GET /api/admin/users/search`; `POST /api/admin/users/gdpr-erasure`; `GET /api/admin/transaction-record`; `GET /api/admin/merchants/metrics`; `GET /api/admin/merchants`; `GET /api/admin/merchants/{merchantId}`; `POST /api/admin/merchants/{merchantId}/approval`; `POST /api/admin/users/{userId}/legal-hold`; `GET /api/admin/webhooks/failed`; `POST /api/admin/webhooks/{id}/retry` |
| CardController | 5 | `POST /api/card/paystack/initiate`; `POST /api/card/stripe/initiate`; `POST /api/card/webhook/paystack`; `POST /api/card/webhook/stripe`; `GET /api/card/paystack/verify/{reference}` |
| MerchantController | 7 | `POST /api/merchant/register`; `GET /api/merchant/profile`; `POST /api/merchant/payment-link`; `GET /api/merchant/payments`; `POST /api/merchant/refund`; `POST /api/merchant/settlement-account`; `POST /api/merchant/activate/{merchantId}` |
| CexController | 3 | `POST /api/cex/link`; `GET /api/cex/balances`; `POST /api/cex/withdraw` |
| CheckoutPageController | 1 | `GET /checkout/{reference}` |
| BusinessController | 3 | `GET /api/business/me`; `GET /api/business/sandbox-keys`; `POST /api/business/register` |
| LocalPaymentController | 4 | `POST /api/payments/local/till`; `POST /api/payments/local/paybill`; `POST /api/payments/local/pochi`; `POST /api/payments/local/send` |
| CryptoController | 3 | `GET /api/crypto/deposit-address`; `POST /api/crypto/swap`; `POST /api/crypto/withdraw-to-cex` |
| CheckoutController | 3 | `GET /api/merchant/pay/{reference}`; `POST /api/merchant/pay/{reference}/initiate`; `GET /api/merchant/pay/{reference}/status` |
| KycController | 3 | `GET /api/kyc/status`; `POST /api/kyc/submit`; `POST /api/kyc/webhook` |
| PaymentController | 19 | `POST /api/payments/deposit/mpesa`; `POST /api/payments/deposit/bank`; `POST /api/payments/bank/link`; `POST /api/payments/bank/route-to-mpesa`; `POST /api/payments/visa/send`; `POST /api/payments/withdraw`; `POST /api/payments/transfer`; `POST /api/payments/transactions/{id}/reversal-requests`; `POST /api/payments/convert`; `GET /api/payments/transaction/{id}`; `GET /api/payments/user/{userId}/transactions`; `POST /api/payments/webhook/mpesa`; `POST /api/payments/webhook/mpesa/result`; `POST /api/payments/webhook/mpesa/timeout`; `POST /api/payments/webhook/mpesa/b2b`; `POST /api/payments/webhook/bank`; `POST /api/payments/cex/connect`; `GET /api/payments/cex/{userId}/balances`; `POST /api/payments/cex/withdraw` |
| ExchangeController duplicate inventory note | 0 | The same Java controller has 2 mappings already counted above; no duplicate endpoint exists. |

**Endpoint count reconciliation**: 110 method mappings across 20 Java controller classes. The final reconciliation table omits the Exchange duplicate note as an endpoint row.

## User Scenarios and Testing

### P1 — Authenticate and establish a session

**Journey**: A user or merchant registers or logs in, verifies any required email or M-Pesa step, receives a bearer JWT, and can access protected operations.

**Acceptance**:

1. Given valid credentials, when login completes, then the response returns the Java-compatible data shape and a valid signed access token.
2. Given no or invalid bearer credentials, when a protected route is called, then the server returns HTTP 401 with `{"success":false,"message":"Authentication required."}`.
3. Given valid credentials but insufficient role, when an admin or activation route is called, then the server returns HTTP 403 with `{"success":false,"message":"Access denied."}`.
4. Given an expired or invalid refresh token, when refresh is requested, then no replacement session is issued.

### P1 — Move, convert, and withdraw exact-value funds

**Journey**: A user deposits, transfers, converts, pays locally, or withdraws funds. The system validates the request, checks balances and limits, executes one durable state transition, and dispatches to the real provider or ledger.

**Acceptance**:

1. Given any amount-bearing API request, when it is parsed and calculated, then decimal arithmetic is exact and no binary floating-point value is used.
2. Given insufficient funds including fees, when a payout or local payment is requested, then no wallet debit or external dispatch occurs and HTTP 400 is returned.
3. Given a provider success callback, when the callback is verified and processed, then the wallet/ledger and transaction state are finalized exactly once.
4. Given a provider failure or callback retry, when the operation is retried, then no duplicate credit/debit or provider side effect occurs.
5. Given an internal P2P transfer, when the database transaction completes, then the sender debit and recipient credit are atomic.

### P1 — Execute provider callbacks safely

**Journey**: M-Pesa, bank, Paystack, Stripe, KYC, or on-chain callbacks arrive. The system authenticates the callback according to Java/provider rules and applies the corresponding state transition once.

**Acceptance**:

1. Given a signed or verified callback, when its reference is new, then the matching deposit, fee ledger, or transaction state is applied once.
2. Given an invalid signature, unknown reference, duplicate callback, or replay, when processed, then no funds move and the response matches the Java provider contract.
3. Given a provider timeout or API failure, when dispatch is attempted, then the wallet state is rolled back or remains pending according to Java semantics, never falsely successful.

### P2 — Administer users, merchants, reversals, and compliance

**Journey**: An administrator views metrics and records, changes transaction status, resolves reversal requests, erases GDPR data, applies legal holds, or retries failed webhooks.

**Acceptance**:

1. Given an ADMIN role, when an admin route is called, then the Java response shape and filter behavior are preserved.
2. Given a non-admin role, when an admin route is called, then HTTP 403 is returned.
3. Given a reversal or legal-hold request, when it is applied, then audit and state semantics match the Java source.
4. Given GDPR erasure, when it runs, then the Java-defined state and privacy behavior are preserved; no synthetic success is returned.

### P2 — Run merchant checkout and hosted payment flows

**Journey**: A merchant creates a payment link or charge, a customer opens a public checkout, initiates a wallet/card payment, and receives final status.

**Acceptance**:

1. Given a public checkout reference, when it is queried or initiated, then `/api/merchant/pay/{reference}` and `/checkout/{reference}` preserve Java behavior and response shape.
2. Given a card initiation, when a provider checkout is unavailable or credentials are invalid, then no fake success or false provider URL is returned.
3. Given a completed checkout, when merchant fee and settlement are applied, then merchant credit, platform fee, and real-time settlement preserve the Java ledger semantics.

### P3 — Manage CEX, crypto, KYC, and routing capabilities

**Journey**: A user links a CEX, receives balances, swaps or withdraws, manages wallet addresses, submits KYC, or quotes/runs an internal route.

**Acceptance**:

1. Given a CEX API credential or provider operation, when executed, then encrypted credentials and real provider responses are used.
2. Given route quote or execute, when a quote is requested or a route is run, then fee policy and idempotency key behavior are preserved.
3. Given a KYC submission or callback, when Smile Identity or the configured provider responds, then no unverified status is promoted to success.

## Functional Requirements

### HTTP Contract

- **REQ-001**: The Go target MUST expose all 110 Java method-level mappings with exact HTTP methods and path patterns.
- **REQ-002**: The Go target MUST preserve Java JSON field names and the standard success/error envelope structure.
- **REQ-003**: The Go target MUST preserve the Java HTTP status behavior: 400 for validation, insufficient balance, and Java NylePay/runtime errors; 404 for missing resources; 401 for missing authentication; 403 for authorization denial; 500 for unexpected server exceptions.
- **REQ-004**: The Go target MUST preserve public-route matching, including auth routes, sandbox health/diagnostics, route quote/capabilities, M-Pesa and other provider webhooks, public merchant checkout, hosted checkout, Swagger/API docs, and static assets.
- **REQ-005**: Protected routes MUST require a bearer JWT except for the Java public-route allowlist and the merchant API's headless authentication filter.
- **REQ-006**: `/api/admin/**` and `/api/merchant/activate/**` MUST require the Java `ROLE_ADMIN` equivalent.
- **REQ-007**: CORS MUST preserve Java allowed origins/patterns, methods, headers, credential behavior, and exposed `Authorization` header.
- **REQ-008**: Stateless session behavior MUST be preserved; the backend MUST NOT introduce cookies or session revocation semantics absent from Java without explicit approval.
- **REQ-009**: The Go target MUST preserve validation field names and `Validation failed` field-map behavior.

### Authentication and Account

- **REQ-010**: JWT generation, username subject extraction, expiration, refresh-token, and signature behavior MUST match Java for the configured secret.
- **REQ-011**: Logout, forgot-password, reset-password, OTP request/verify/enable/disable, and M-Pesa verification MUST have Java-compatible state transitions and response shapes.
- **REQ-012**: App PIN setup and verification MUST store and compare a password hash, not a raw PIN, and update `appLastUnlockAt` only on successful verification.
- **REQ-013**: BCrypt-compatible PIN/password verification MUST be preserved or use a compatible library with an explicitly verified credential format.
- **REQ-014**: Account numbers MUST be exactly `NPY` plus 8 cryptographically random alphanumeric characters.
- **REQ-015**: Account numbers MUST never be recycled; inactive or closed accounts remain unavailable for reassignment.
- **REQ-016**: Public account numbers MUST be masked; full identifiers are restricted to authorized internal access.

### Financial and Fee Behavior

- **REQ-017**: Every money, fee, balance, conversion rate, tax, and total value MUST use exact decimal arithmetic; binary floating-point types are prohibited in financial calculations.
- **REQ-018**: Internal transfers MUST execute as an atomic debit/credit transaction preserving the ecosystem balance.
- **REQ-019**: Payout and local-payment operations MUST verify balance including the customer fee before any debit or provider dispatch.
- **REQ-020**: Fee metadata MUST preserve `baseFee`, `exciseDuty`, `vat`, `customerFee`, `totalDebit`, `feePolicy`, `feeTaxable`, and `totalDeduction` semantics.
- **REQ-021**: NylePay-to-NylePay and M-Pesa/Airtel/bank/paybill/till/pochi/Visa fee bands MUST match the published Java policy, including 15% excise and 0% current VAT.
- **REQ-022**: A transfer of value MUST follow verify-debit-dispatch-finalize semantics: provider success commits/finalizes; provider failure returns or rolls back the wallet deduction according to Java semantics.
- **REQ-023**: Pessimistic locking or an equivalent durable guard MUST prevent concurrent balance updates and overspending.
- **REQ-024**: Retry and replay processing MUST be idempotent for route execution, deposits, withdrawals, callbacks, and reversals.
- **REQ-025**: The Go implementation MUST never return success for an external provider operation unless its real provider outcome has succeeded or Java defines the operation as successful.

### Persistence and State

- **REQ-026**: The Go store MUST preserve 13 repository responsibilities and entity identity, nullability, constraints, and existing PostgreSQL schema meanings.
- **REQ-027**: Transaction boundaries, ledger entries, lock behavior, and state transitions MUST match the Java source; no schema reset or destructive migration may be assumed.
- **REQ-028**: The Go store MUST preserve the Java no-recycling, merchant, refund, webhook, KYC, checkout, wallet, card, CEX, and audit entity semantics.
- **REQ-029**: Every durable state-changing operation MUST write appropriate audit evidence and preserve who/what/where/when records according to Java behavior.
- **REQ-030**: GDPR erasure, legal hold, account retirement, and next-of-kin-sensitive flows MUST preserve the Java/legal-policy data lifecycle without inventing behavior.

### Providers

- **REQ-031**: M-Pesa C2B/STK, B2C, B2B, and Daraja callback behavior MUST use real provider integration and Java-compatible callback references and responses.
- **REQ-032**: Bank and Flutterwave/Paystack flows MUST preserve real initiation, callback, verification, and payout behavior.
- **REQ-033**: Paystack and Stripe card initiation, HMAC/signature verification, callbacks, and verification MUST preserve Java behavior.
- **REQ-034**: Binance and Bybit CEX and crypto/withdrawal flows MUST use real provider APIs and credentials; no fake balances or successful withdrawals are allowed.
- **REQ-035**: On-chain deposit/withdrawal and KYC callbacks MUST verify provider authenticity and apply a state transition once.
- **REQ-036**: Merchant webhook delivery MUST retain payload, status, retry, and failed-delivery semantics, and retries MUST not duplicate downstream business effects.

### Key Entities

- User, Merchant, Wallet, CryptoWallet, UserBankDetail, PaymentMethod, SavedCard, Transaction, Refund, CheckoutSession, WebhookDeliveryLog, AuditLog, and UserExchangeKey.

## Edge Cases

- Missing or malformed bearer token on a protected route.
- Expired or invalid JWT signature/refresh token.
- Insufficient balance after exact fee calculation.
- Decimal scale, rounding, negative amount, and amount outside policy bands.
- Provider callback received twice, out of order, or after timeout.
- Invalid callback signature or unknown provider reference.
- Concurrent P2P transfer, withdrawal, refund, or wallet conversion.
- CEX credential change or provider outage.
- Duplicate route execution with the same idempotency key.
- Invalid CEX API key/secret or on-chain transaction hash.
- Non-admin access to `/api/admin/**`.
- GDPR erasure with open transactions or legal hold.
- Account number collision or attempted recycling.
- Database unavailable or transaction rollback after external provider dispatch.
- Card, M-Pesa, bank, or KYC callback with partial or missing fields.

## Parity Gap Matrix

| Domain | Java evidence | Go status | Remaining blocker |
|---|---|---|---|
| Models/DTO/config | 119 Java classes; DTO/models source | Phase 1 field/JSON ports exist | DTO validation/runtime behavior and exact JSON shape need endpoint-by-endpoint verification |
| HTTP routes | 110 mappings across 20 controllers | Not implemented; only `/healthz` | Implement all handler routes and public/security allowlists |
| Authentication | Spring Security, JWT, BCrypt, merchant filter | Not implemented | Preserve JWT claims, credential format, roles, and filter ordering |
| Persistence | 13 repositories and 13 Go model counterparts | No store/repository implementation | PostgreSQL SQL, migrations, locking, and transaction design |
| Wallet and ledger | Java wallet/transaction services | Not implemented | Atomic store/service behavior and ledger semantics |
| Fee policy | Policy bands and Java fee engine | Not implemented | Port exact decimal bands and test boundaries |
| M-Pesa/bank/card | Java provider services and callbacks | Not implemented | Real credentials, callback verification, and retry semantics |
| CEX/crypto/KYC | CEX, on-chain, and KYC services | Not implemented | Provider SDK/API integration and callback verification |
| Merchant/checkout | Merchant and checkout controllers/services | Not implemented | Checkout state, settlement, refunds, and real provider outcomes |
| Admin/compliance | Admin and audit services | Not implemented | ADMIN role, GDPR, legal hold, reversal, and audit behavior |
| Idempotency | Route request key and provider callbacks | Not implemented | Define and implement durable idempotency semantics |
| Test/build | 7 Java tests; no Go API scripts found | Go test blocked by missing decimal `go.sum` entry | Add lock data, focused Go parity tests, runtime probes |

## Success Criteria

- **SC-001**: 100 of 100 in-scope route domains are traceable to a Java source mapping and a Go implementation status; this discovery inventory accounts for 110 mappings.
- **SC-002**: 100% of implemented routes return Java-compatible HTTP status and JSON shape in focused runtime tests.
- **SC-003**: 100% of money-bearing implemented tests use decimal values and cover success, insufficient-funds, provider-failure, retry, and duplicate-callback cases.
- **SC-004**: 100% of protected route tests distinguish unauthenticated, forbidden, and public behavior according to Java.
- **SC-005**: 100% of provider-integrated tests exercise real adapter contract outcomes or are stopped as blockers; no fake success is accepted.
- **SC-006**: End-to-end parity is reported as complete only after every in-scope endpoint and behavior has source traceability and passing verification evidence.

## Requirements Quality Checklist

- [x] Scope baseline identifies all discovery sources and counts.
- [x] Endpoint inventory reconciles to 110 method mappings across 20 controllers.
- [x] User journeys cover auth, funds, callbacks, admin, merchant, CEX, crypto, and KYC.
- [x] Every functional requirement uses a unique `REQ-XXX` identifier.
- [x] Acceptance scenarios are concrete and externally observable.
- [x] Financial, transaction, provider, persistence, security, validation, and edge behavior are represented.
- [x] Go Phase 1 state and exact remaining gaps are recorded.
- [ ] Runtime implementation and parity tests — not complete in this discovery task.
- [ ] Complete provider and database behavior parity — requires downstream implementation and verification.

## Verification

- Inventory extraction completed with a source script over `src/main/java/com/nyle/nylepay/controllers`.
- 20 controller files found and 110 method-level mappings reconciled.
- No Java, Go, frontend, or Flutter source files were modified by this PM inventory task.
- No implementation test was run for this read-only discovery artifact.

## Implementation Status Summary

**Completed in this task**: Java endpoint and behavior inventory; route and security baseline; financial, persistence, provider, and compliance parity requirements.

**Not completed**: Actual Go implementation, Go route parity, provider adapters, persistence/store, auth middleware, and runtime tests.

**Blocking gaps**:

- PostgreSQL migration and transaction design remains TBD and requires DBA research.
- No production baseline exists for SLA/performance verification.
- The Go module currently cannot build/test until the decimal dependency checksum is resolved.
- Provider credentials and callback verification details must come from real environment configuration and Java source/provider behavior; they must not be fabricated.
