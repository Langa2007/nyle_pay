# Provider and Database Transaction Seam

External payment/provider side effects cannot be undone by a PostgreSQL rollback; port work must preserve durable state, idempotency, and reconciliation across that seam.

## What Happened
During NylePay task t2, inspection of Java wallet, on-chain, settlement, and webhook paths showed `@Transactional` database operations alongside provider dispatch/callback work. The database transaction protects local state but is not a distributed transaction with a provider.

## Takeaway
When designing the Go port, document each external call's point relative to local transaction/state transitions. Define duplicate/retry handling and recovery for provider success followed by local persistence or response failure. Do not equate transaction rollback with provider rollback.

## History
- 2026-12-01 (nyle_pay/t2): initial
