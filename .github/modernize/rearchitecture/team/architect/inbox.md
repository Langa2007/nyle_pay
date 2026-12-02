## 2026-12-01T20:01:03Z — Broadcast from t1 [teamlead]
NylePay Go-port constitution v1.0.0 is established. Preserve Java behavior and security, exact-decimal and transaction safety, real provider outcomes, and scope limited to `nylepay-go/`. Database migration strategy remains TBD pending discovery.

## 2026-12-01T20:15:41Z — Broadcast from t2 [architect]
Architecture findings: Java has 110 mapped endpoints and layered controller/service/repository/provider/background-work boundaries; Go currently exposes only `/healthz`. Preserve the distinct JWT and merchant-key paths, wallet locking/transaction semantics, provider callback idempotency, and scheduled work. PostgreSQL migration remains TBD; see `artifacts/t2-architect.md`.

## 2026-12-01T20:19:29Z — Direct message from t2.2 [dba]
Preserve Java/Go compatibility until cutover is completed.
