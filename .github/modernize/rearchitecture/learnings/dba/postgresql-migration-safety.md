# PostgreSQL Migration Safety

For this rewrite, live PostgreSQL schema evidence takes precedence over JPA annotations and Hibernate's implicit update behavior.

## What Happened

During NylePay task t2.2, source inspection found 13 JPA entities, 13 repositories, PostgreSQL, and `spring.jpa.hibernate.ddl-auto=update`, but no checked-in migration history or live schema was available. That is not enough evidence to safely add constraints or change column types.

## Takeaway

Use an additive, versioned, forward-only SQL migration strategy with explicit baselines, live data validation, bounded backfills, and tested rollback or snapshot restore. Preserve names and IDs, keep Java and Go schema-compatible during cutover, and never use Hibernate DDL auto-update as the production migration mechanism. Keep production DDL/cutover blocked until authorized live-schema evidence, data-quality results, recovery proof, and an operational deployment plan are available; clarification approval alone is not database-change approval.

Money must remain PostgreSQL `NUMERIC`/Go exact decimal, wallet mutations must use PostgreSQL row locks inside transactions, and external IDs must remain database-enforced uniqueness contracts.

## History
- 2026-12-01 (nyle_pay/t2.2): initial
- 2026-12-01 (nyle_pay/t2.2.1): added production deployment blocker boundary and clarified that approved clarification defaults do not authorize DDL or cutover
