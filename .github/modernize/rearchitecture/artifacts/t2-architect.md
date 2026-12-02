# t2 — Java Backend Architecture, Go Boundary, and Migration Risks

## Summary

The Java backend is a layered Spring Boot service. HTTP controllers delegate to Spring-managed services; services coordinate 13 Spring Data JPA repositories and 13 PostgreSQL-backed entities, with security filters, validation/exception handling, provider adapters, and scheduled/async work around the request path. The current Go module is only a bootstrap and model/config/DTO port: it exposes `GET /healthz`, not Java API behavior.

The approved rewrite boundary is `nylepay-go/`. Keep Java as the unchanged behavioral reference; do not infer that every Java source file is a Go rewrite target. The target acceptance described by the upstream artifacts covers 110 Java method-level endpoint mappings and their dependent behavior. The Go implementation is currently far short of this boundary. Persistence/schema migration strategy remains unresolved.

## Java System Structure

### Runtime and request path

`NylepayApplication.main` starts Spring Boot and enables async execution and scheduled tasks (`src/main/java/com/nyle/nylepay/NylepayApplication.java:8-13`). Component scanning wires controllers, services, repositories, and filters. The primary request path is:

`HTTP / Spring MVC controller → Spring service → Spring Data JPA repository → PostgreSQL`

Cross-cutting request processing includes JWT authentication, merchant API-key authentication, role checks, CORS, rate limiting, request logging, DTO validation, and the global exception handler. `SecurityConfig` defines the public-route allowlist, ADMIN checks, stateless sessions, CORS, and authentication/authorization error bodies (`config/SecurityConfig.java:47-122`). `JwtAuthenticationFilter` and `MerchantAuthFilter` provide distinct user and merchant authentication paths. `RateLimitFilter` uses Redis with an in-memory fallback and applies route-category limits (`config/RateLimitFilter.java:45-163`). `GlobalExceptionHandler` maps not-found to 404, validation and domain/runtime exceptions to 400, and unexpected exceptions to 500 (`exceptions/GlobalExceptionHandler.java`).

### Source inventory

Counts are from the Java source tree, excluding generated/build output:

| Layer/package | Java files | Role |
|---|---:|---|
| `controllers/` (including `controllers/api/v1/`) | 20 | REST endpoints plus hosted checkout MVC page |
| `services/` (including feature subpackages) | 42 | Business orchestration, domain operations, provider clients, scheduling |
| `repositories/` | 13 | Spring Data JPA interfaces |
| `models/` | 13 | Persisted entities |
| `dto/` | 16 | Request/response types |
| `config/` | 9 | Security, filters, async, web, admin initialization, API docs |
| `exceptions/` | 4 | Domain exceptions and controller advice |
| `utils/` | 1 | Encryption helper |
| Application bootstrap | 1 | Spring Boot entry point |
| **Total** | **119** | Production Java classes |

The 110 endpoint mappings are inventoried by controller and route in `t3-pm.md`; treat that artifact as the route-surface index, not as evidence that any route is already ported.

### Functional areas and important edges

- **Identity and account security:** registration/login, JWT refresh/logout, OTP, PIN, password reset, user profile and account state; `AuthController`, `AppPinController`, `UserController`, `UserService`, `JwtService`, and authentication filters.
- **Wallet, transactions, and payments:** balances, transfers, deposits, withdrawals, conversions, reversals, transaction history, and local payment rails; `PaymentController`, `LocalPaymentController`, `WalletService`, and `TransactionService`.
- **Routing and fees:** quote/capability/execute endpoints and rail adapters for Airtel Money, PesaLink, PayPal, and exchange routing; `RouteController` and `services/routing/`.
- **Merchant and checkout:** merchant onboarding/activation, payment links, public checkout, refunds, settlement, merchant API keys, and outbound merchant webhooks; `MerchantController`, `CheckoutController`, `CheckoutPageController`, `MerchantApiController`, and `services/merchant/`.
- **Cards, CEX, crypto, and on-chain:** Paystack/Stripe, Binance/Bybit, custody wallets, chain deposit/withdrawal, and swaps; `CardController`, `CexController`, `CryptoController`, `WalletController`, `OnChainController`, and corresponding provider/service packages.
- **KYC/AML and administration:** identity submissions/callbacks, AML screening, admin metrics/actions, legal hold, GDPR erasure, and audit records.
- **Provider callback surfaces:** M-Pesa, bank, card, KYC, merchant-webhook, and on-chain events; these enter via controllers and alter durable transaction/wallet state through services.

### Persistence and state

PostgreSQL is configured through Spring datasource properties and JPA/Hibernate (`src/main/resources/application.properties`). The 13 entity/table pairs are `User/users`, `Wallet/wallets`, `Transaction/transactions`, `Merchant/merchants`, `CheckoutSession/checkout_sessions`, `CryptoWallet/crypto_wallets`, `PaymentMethod/payment_methods`, `SavedCard/saved_cards`, `Refund/refunds`, `UserBankDetail/user_bank_details`, `UserExchangeKey/user_exchange_keys`, `AuditLog/audit_logs`, and `WebhookDeliveryLog/webhook_delivery_logs`.

Most entity relationships are represented by scalar IDs rather than object associations. `Wallet` stores currency amounts as an `@ElementCollection` in `wallet_balances`, keyed by `wallet_id` and `currency_code` (`models/Wallet.java:11-22`). Preserve identity, table/column names, defaults, nullability, unique/index constraints, amount precision, and string-valued status/type fields. Notable uniqueness contracts include transaction `external_id` and `transaction_code`, checkout reference, crypto wallet `(user_id, chain)`, and saved-card `(userId, fingerprint, provider)`.

Amounts use Java `BigDecimal`; timestamps are generally `LocalDateTime`. The wallet repository exposes a pessimistic write query for balance mutation (`repositories/WalletRepository.java:22-27`). `WalletService` performs balance changes under transactions and acquires that row lock (`services/WalletService.java:101-155`). Transactional operations also appear in payment, routing, merchant, KYC, user, and on-chain services. Do not collapse these into independent non-atomic SQL writes.

### Configuration and external work

`application.properties` is the primary configuration source. It covers server binding, PostgreSQL/JPA, JWT, encryption, Redis/cache, CORS, limits, rate limiting, sandbox/live flags, callback URLs, fees, fraud thresholds, checkout URLs, and provider credentials/configuration. Values are injected from environment variables where configured. Provider settings cover M-Pesa, Airtel Money, PesaLink, Flutterwave, Paystack, Stripe, PayPal, Binance, Bybit, Smile Identity/AML, and EVM RPC/webhook settings. Do not copy secret values or development defaults into Go code.

`@EnableScheduling` activates periodic transaction maintenance, FX refresh, and merchant webhook retries. `AsyncConfig` declares bounded async executors; email/audit and merchant webhook delivery use async work. Merchant webhook events are signed and logged, with immediate and scheduled retries (`services/merchant/WebhookDeliveryService.java`). These are backend runtime responsibilities, not merely controller side effects.

## Go Boundary and Current State

The target module boundary is `nylepay-go/`, using Go 1.22 and standard-library `net/http` per the approved clarification. Existing Go code consists of 17 `.go` files: `cmd/server/main.go`, `internal/config`, `internal/dto`, and 13 `internal/models` files. The models/DTOs use `shopspring/decimal` for exact amounts and preserve Java-oriented JSON naming; configuration loads environment variables.

`cmd/server/main.go` currently validates presence of `JWT_SECRET` and `SPRING_DATASOURCE_URL`, then registers only `GET /healthz`; it does not open a database connection, authenticate requests, or expose Java application routes. `go.mod` declares only `shopspring/decimal`; no PostgreSQL driver, HTTP handler/service/repository, provider, rate-limit, or idempotency implementation is present. `nylepay-go/README.md` explicitly marks repository, service, controller, security, provider, and idempotency layers unported.

Observed migration cut lines for design are:

1. **HTTP/API boundary:** Java controllers and hosted checkout → Go router/handlers; retain method/path, request/response JSON, status, validation, and public/protected distinctions.
2. **Security boundary:** Spring filters and authorization → Go middleware; preserve the JWT user path, merchant API-key path, ADMIN checks, CORS, rate limits, and error shapes as separate observable behaviors.
3. **Application boundary:** Spring services → Go use cases/services; keep business rules out of HTTP and SQL adapters.
4. **Persistence boundary:** 13 JPA repositories/entities → PostgreSQL store operations; preserve existing schema meaning and explicit transaction/locking behavior.
5. **Integration boundary:** provider clients/callbacks → provider-specific adapters; preserve signatures, authentication, callback references, real outcomes, retries, and idempotency.
6. **Background-work boundary:** `@Scheduled`/`@Async` jobs → Go worker/scheduler behavior; preserve timing intent, durability, retry limits, and graceful shutdown semantics where applicable.

These are migration seams and candidate package responsibilities, not a final Go package design. Task t4 owns design decisions about package names, module splits, sequencing, and exact persistence/transaction APIs. The Java tree remains unchanged and is the behavioral source of truth; no Java cleanup or deletion is part of this boundary.

## Migration Risks

Severity describes the risk of losing behavior during the port, not a security finding.

| Severity | Risk / evidence | Required design or implementation control |
|---|---|---|
| **Critical** | **Value movement is concurrency- and transaction-sensitive.** Java uses `BigDecimal`, `@Transactional`, and pessimistic wallet row locks (`WalletService.java:101-155`; `WalletRepository.java:22-27`). External provider calls and DB state transitions can span a transaction boundary. | Keep money exact-decimal end to end; define lock ordering and atomic store operations; preserve each state transition and rollback/refund path. Test concurrent balance mutations, provider failure, retries, and duplicate callbacks. Never report success without a real successful outcome unless the source explicitly represents a sandbox operation and sandbox mode is explicitly enabled. |
| **Critical** | **Authentication is not a single bearer-token check.** Spring Security has a public matcher list and ADMIN rules; `MerchantAuthFilter` separately handles merchant keys and route API paths. JWT filtering has its own public-path exclusions. | Port the effective behavior of the complete filter chain, including method/path matching and order, not one copied allowlist. Keep merchant API-key authentication distinct from user JWT and admin authorization. Verify 401/403 response bodies, public routes, CORS preflight, and protected routes. |
| **High** | **Large observable surface is absent in Go.** Java has 110 method-level endpoint mappings; Go currently serves only `/healthz`. `t3-pm.md` records route-level contracts and remaining parity requirements. | Use the PM inventory as the exhaustive route checklist. Treat each route as unported until a real handler and parity evidence exist; do not infer completion from models/DTOs or a successful build. |
| **High** | **Schema and persistence migration is undecided.** Java uses PostgreSQL/JPA and `ddl-auto` defaults to `update`; the clarification explicitly leaves migration strategy TBD. | Do not reset, recreate, or destructively transform production data. DBA must document the live schema, existing constraints, and safe migration/cutover before implementation adopts SQL or migration tooling. |
| **High** | **Callbacks and idempotency are durability contracts.** Transactions use unique external IDs; on-chain deposits verify HMAC and use confirmation state; webhook delivery persists attempts and schedules retries (`OnChainDepositService.java`; `WebhookDeliveryService.java`). | Preserve provider-specific signature checks, event/reference mapping, replay handling, durable state changes, retry semantics, and callback response contracts. Define recovery for the case where a provider succeeds but the local commit/response fails. |
| **High** | **Scheduled and asynchronous work can be lost or multiplied.** Java runs FX refresh, transaction expiration, and webhook retries with scheduling and async executors (`NylepayApplication.java:9-10`; `config/AsyncConfig.java`). | Inventory every scheduled/async method and define Go worker ownership, concurrency, retry, shutdown, and multi-instance coordination. Avoid per-process duplicate execution for jobs that mutate durable state. |
| **High** | **Provider integration is broad and configuration-sensitive.** Multiple providers have sandbox/live modes, callback URLs, secrets, and real external side effects. | Keep provider adapters isolated; externalize secrets/config; preserve test/live distinctions. No fake success adapters or synthetic production references. A provider with missing credentials/config is a blocker, not a success response. |
| **Medium–High** | **Validation, serialization, and error semantics are framework-driven.** Java uses request DTO annotations and `ControllerAdvice`; Go struct tags alone do not execute equivalent validation. | Implement explicit decoding/validation and preserve field names, omitted/null behavior, status codes, and response envelopes. Test malformed JSON, field-level failures, and domain errors against Java behavior. |
| **Medium–High** | **Runtime configuration has many properties and defaults.** `application.properties` carries rates, limits, provider modes, scheduling, and security settings; Go config currently maps only a subset. | Build a property-to-environment mapping before wiring handlers. Keep production-critical secrets out of defaults and document exact activation requirements; do not silently drop non-defaulted properties. |
| **Medium** | **Java's synchronous servlet request model coexists with bounded async pools and schedulers.** Go's `net/http` uses goroutines and has different lifecycle/cancellation behavior. | Preserve timeout/cancellation behavior and avoid tying provider side effects to a client disconnect where Java does not. Establish explicit worker lifecycles and bounded concurrency. |

## Downstream Use

- Use `constitution.md` for immutable scope, exact-decimal, security, provider-truth, and verification invariants.
- Use `t3-pm.md` for the exhaustive method/path inventory, observable API requirements, and current Go parity gap matrix.
- Use this artifact for layer boundaries, source-to-target seams, current Go incompleteness, and risks that design must resolve.
- Use `clarification.md` for approved runtime/API/auth scope and the unresolved database migration decision. Do not ask again about resolved defaults.
- Task t4 should decide the target package decomposition and orchestration. Task t5 should resolve schema, SQL, and transaction migration semantics.

## Upstream Artifacts Consumed

- `.github/modernize/rearchitecture/artifacts/constitution.md` — rewrite scope, Java source-of-truth, target Go/net/http constraints, exact-decimal and real-provider invariants.
- `.github/modernize/rearchitecture/clarification.md` — approved API/security/performance constraints and database migration status.
- `.github/modernize/rearchitecture/clarification-answers.md` — confirms user answers and approved default performance assumption.
- `.github/modernize/rearchitecture/artifacts/t3-pm.md` — route count, endpoint inventory, parity requirements, and Go baseline.
- `.github/modernize/rearchitecture/learnings/teamlead/go-port-constitution-invariants.md` — reinforces scope isolation and no fake provider success.

## Evidence Mapping

- `constitution.md#I. Source Fidelity and Scope Isolation` + `clarification.md#Generic` → Go-only target boundary, unchanged Java source, and explicit partial-port status above.
- `constitution.md#II. Observable API and Security Parity` + `clarification.md#Backend` → controller/security seams and API parity controls above.
- `constitution.md#III. Exact Financial and Ledger Safety` + `WalletRepository.java:22-27` + `WalletService.java:101-155` → critical exact-decimal, row-lock, transaction, and retry risk.
- `constitution.md#IV. Persistence and Provider Truth` + `clarification.md#Backend` → unresolved PostgreSQL migration risk and provider-truth boundary.
- `t3-pm.md#Scope Baseline` + `t3-pm.md#API Endpoint Inventory` → 119 Java classes, 20 controllers, 110 mapped endpoints, and route-surface checklist.
- `t3-pm.md#Current Go Baseline` + `cmd/server/main.go:16-32` + `nylepay-go/README.md#Status — Phase 1` → Go currently has only `/healthz` and lacks runtime layers.
- `NylepayApplication.java:8-13` + `config/AsyncConfig.java` + `WebhookDeliveryService.java` → async/scheduled work and worker-lifecycle migration risk.
- `application.properties` + `pom.xml` + `nylepay-go/go.mod` → existing Java/runtime/provider configuration and Go module boundary.

## Verification

- Read-only source inventory verified package counts, route mapping annotations, entities/table names, transaction/locking annotations, runtime configuration, and Go module contents using repository file listings and targeted searches.
- No Java, Go, frontend, Flutter, or unrelated project source was modified.
- No build or test was run: this is a documentation-only discovery task. The known Go test dependency blocker is recorded in `t3-pm.md#Current Go Baseline`.
