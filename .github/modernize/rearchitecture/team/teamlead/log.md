## [t1] Establish Go-port constitution and invariants
- Codebase/domain discoveries: The approved target is Go 1.22 with standard-library `net/http`; the existing Go module declares `shopspring/decimal` v1.4.0. Project policy docs emphasize callback-confirmed provider outcomes, atomic value movements, and exact fee/tax calculations.
- Wrong assumptions and corrections: Database/schema migration strategy remains explicitly TBD; do not infer that the Go port can reset or change existing data.
- Debugging dead-ends and what actually worked: No teamlead context, decisions, log, inbox, or learnings files existed at preflight. Clarification and repository policy documentation supplied sufficient evidence to establish behavior-preservation invariants without reading source code.
- Techniques/patterns worth reusing for future tasks: Trace Go port requirements to the clarification and domain policy docs, then require implementation batches to state source evidence and test outcomes; treat Java as read-only behavioral reference.
- Learnings consumed: [(none)]
