# DBA Session Log

## [t2.2] Resolved persistence and migration discovery risks
- Source evidence shows 13 PostgreSQL-backed entity/table pairs, 13 repositories, `ddl-auto=update`, no checked-in migrations, and a critical pessimistic-lock/wallet-exact-decimal seam.
- The live schema and migration history are unavailable, so destructive or constraint-changing migrations are prohibited until schema introspection and data-quality validation run.
- Recommended cutover: capture schema baseline, use additive versioned SQL migrations, preserve Java/Go compatibility, backfill in bounded batches, and require snapshot/restore plus rollback evidence.
- Reconciliation and durable idempotency are required at provider/database boundaries; `@Transactional` alone is not a distributed transaction.
- Learnings consumed: [architect/provider-db-transaction-seam]

## [t2.2.1] Defined non-destructive schema and deployment gates
- The approved clarification defaults do not resolve the database-migration question: data migration remains TBD and does not authorize live DDL or cutover.
- Java wallet mappings and repository code establish source invariants (exact decimal, `(wallet_id, currency_code)` balances and transactional row locking), but do not prove the live PostgreSQL schema enforces them.
- Go currently has no PostgreSQL driver/store or migration runner; its inherited `JPAAutoDDL` setting must not become production schema-update behavior.
- Defined additive expand-and-contract migrations and a production blocker boundary requiring authorized live baseline, data-quality validation, recovery proof, migration rehearsal, and DevOps/backend approval.
- Learnings consumed: [dba/postgresql-migration-safety]
