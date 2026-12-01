# Go Port Constitution Invariants

For NylePay's Java-to-Go rewrite, preserve behavior from Java source and tests, constrain implementation changes to `nylepay-go/`, and never substitute fake provider success.

## What Happened
For NylePay task t1, the approved clarification selected Go 1.22 and standard-library `net/http`, required API/security/data/financial parity, and left persistence migration strategy for discovery. The project docs reinforce callback-confirmed settlement, exact fee calculations, and atomic ledger movements.

## Takeaway
Port endpoint and provider behavior only with source evidence. Use exact decimal arithmetic for all financial values; preserve atomicity and idempotency; verify real HTTP behavior; and report unported features without implying parity. Keep database/schema migration undecided until the source schema and safe migration approach are reviewed.

## History
- 2026-12-01 (nyle_pay/t1): initial
