## [t3] Inventory Java backend endpoints, behaviors, and parity requirements
- Reconciled 110 method-level endpoint mappings across 20 Java controller classes; do not use README estimates or controller count alone.
- Security parity depends on the public-route allowlist in `SecurityConfig` and `JwtAuthenticationFilter`, plus ADMIN role checks and merchant auth handling.
- Financial parity requires exact-decimal bands, 15% excise, 0% current VAT, atomic balance transitions, locking, idempotency, and real provider callback verification.
- The Go target is currently Phase 1 only: models/DTO/config plus `/healthz`; repositories, handlers, services, security, providers, and persistence are unimplemented.
- Learnings consumed: pm/(none).
