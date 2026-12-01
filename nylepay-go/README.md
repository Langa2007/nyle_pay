# nylepay-go

Go port of the NylePay digital wallet and payment gateway platform
(originally Spring Boot 4 / Java 25 — `nyle_pay-main`).

Motivation: the Maven build took 8+ minutes; Go compiles this entire
module in seconds.

## Status — Phase 1 of the Java-to-Go conversion

### Ported (faithful, field-for-field)
| Java | Go |
|---|---|
| `models/*` (13 JPA entities) | `internal/models/*` |
| `dto/*` (16 request types + `ApiResponse<T>`) | `internal/dto/*` |
| `application.properties` | `internal/config` (env-driven) |
| `NylepayApplication.java` | `cmd/server/main.go` (bootstrap skeleton) |

Decisions made:
- `BigDecimal` -> `github.com/shopspring/decimal` (never float64 for money).
- `LocalDateTime` -> `time.Time`; nullable columns use pointers.
- Entities keep the same JSON names and column names, so the existing
  PostgreSQL schema and the three frontends (consumer-web, merchant-web,
  admin-web) keep working unchanged.

### Not yet ported (the integration-heavy layer — next phases)
| Java | Proposed Go equivalent |
|---|---|
| `repositories/*` (13 Spring Data JPA repos) | `internal/store` with `pgx` + SQL |
| `services/*` (wallet, payments, routing, cex, card, chain, kyc, merchant) | `internal/service/*` |
| `controllers/*` (19 REST controllers) | `internal/api/*` handlers on `net/http` (or chi) |
| `config/SecurityConfig` + JWT filters | `internal/auth` (golang-jwt + middleware) |
| `config/RateLimitFilter` (Bucket4j) | `internal/ratelimit` (stdlib token bucket) |
| Redis idempotency cache | `internal/idempotency` |
| Stripe Java SDK usage | `github.com/stripe/stripe-go/v79` |
| Web3j on-chain code | `github.com/ethereum/go-ethereum` |
| M-Pesa Daraja client | `internal/providers/mpesa` (plain HTTP) |

## Build & run

```bash
go mod tidy
cp .env.example .env   # fill in secrets
go run ./cmd/server
```

Build time: seconds, not 8 minutes.
