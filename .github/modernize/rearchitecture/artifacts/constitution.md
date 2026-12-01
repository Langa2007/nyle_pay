<!--
Sync Impact Report
- Version change: none → 1.0.0 (initial constitution for the Go rewrite)
- Modified principles: none (initial adoption)
- Added sections: five core principles; target Go stack; port constraints; workflow and verification
- Removed sections: none
- Templates requiring updates:
  - ✅ /skills/creating-implementation-plan/templates/plan-template.md — Constitution Check is present
   - ✅ /skills/feature-inventory/templates/spec-template.md — explicitly governed by constitution.md
  - ⚠ /skills/breaking-down-tasks/templates/tasks-template.md — file not found; no sync check possible
- Follow-up TODOs: assess database/schema migration strategy during research; confirm production
  performance baseline before making no-regression claims.
-->
# NylePay Go Port Constitution

## Migration Mode

**Mode**: REWRITE

**Justification**: The existing Java backend is the behavioral source of truth. Its behavior
is being reimplemented in the existing `nylepay-go/` module, rather than mechanically
upgrading the Java application. The Java backend remains intact and must not be modified.

## Core Principles

### I. Source Fidelity and Scope Isolation

Treat `src/main/java/com/nyle/nylepay/` and its relevant tests and documentation as the
authoritative evidence for existing backend behavior. Implement the port only in
`nylepay-go/`. Do not delete, edit, or overwrite Java source or tests, and do not modify
frontend, Flutter, or unrelated project files. Do not invent behavior when source evidence
is incomplete; record the uncertainty and escalate it to the responsible role.

### II. Observable API and Security Parity

Preserve the Java backend's externally observable API: route paths and methods, request
and response JSON names and shapes, status codes, validation rules, and error behavior.
Preserve authentication, authorization, token, and rate-limit behavior based on source
inspection. Use Go's standard-library `net/http` as the selected HTTP runtime. Do not
silently add, remove, or weaken API or security behavior.

### III. Exact Financial and Ledger Safety

Never use binary floating-point types for money, fees, balances, rates, or other financial
quantities. Preserve exact-decimal arithmetic, currency precision, rounding, fee and tax
rules, balance checks, and ledger semantics. A transfer of value must preserve the source
system's atomicity, idempotency, and state-transition guarantees; tests must cover failure
and retry paths as well as successful paths. No handler or provider adapter may return a
success result unless the operation has actually succeeded according to the existing
business and provider contract.

### IV. Persistence and Provider Truth

Preserve existing persistence meaning: entity identity, nullability, constraints, query
semantics, transaction boundaries, locking, and durable state transitions. Preserve real
provider integrations and callback verification behavior. Never substitute a fake
success-path provider, in-memory store, or no-op for required production behavior.
Database migration and schema evolution remain undecided until the discovery and data
design work documents the current schema and safe migration approach; do not assume that
the rewrite may reset or silently alter existing data.

### V. Evidence-Based Delivery and Honest Status

Implement in coherent, source-anchored batches and add focused Go parity tests for each
implemented behavior. Run relevant Go tests and builds; exercise implemented HTTP routes
at runtime when applicable. Report exact test commands and outcomes, implemented scope,
remaining behavior, and blockers. Claim complete parity only when every in-scope behavior
has traceable implementation and verification evidence; partial implementation must be
reported as partial.

## Target Technology Stack

| Component | Target Version | Notes |
|-----------|---------------|-------|
| Go runtime | 1.22 | Version declared by the existing `nylepay-go/go.mod`; do not silently change it |
| HTTP | Go standard library `net/http` | Selected in the approved clarification |
| Build and test | Go toolchain | Module root is `nylepay-go/`; validate with Go module commands |
| Database | PostgreSQL | Existing Java project uses PostgreSQL; Go persistence and migration details are TBD |
| Financial decimal | `shopspring/decimal` v1.4.0 | Already declared by the Go module; do not use `float32` or `float64` for money |

## Port Constraints

- The implementation destination is `nylepay-go/`; governance artifacts are written only
  to the task's declared artifact path.
- The Java application is a read-only behavioral reference for this rewrite and remains
  present and unchanged.
- All API, authentication, authorization, validation, persistence, transaction,
  idempotency, financial, and provider behavior must be traced to source evidence before
  being declared ported.
- The approved performance assumption is to match the current production baseline with no
  regression. Establish a comparable baseline before asserting performance parity.
- The approved database migration answer is TBD pending research. No destructive schema
  or data migration may be inferred from that answer.

## Port Workflow and Verification

1. Trace behavior to the Java source, tests, and relevant project policy documents before
   implementing it in Go.
2. Implement behavior in bounded, coherent slices. Each slice must include focused parity
   tests for relevant success, validation, authorization, persistence, and failure cases.
3. Run Go tests and build checks for the changed module. For implemented HTTP behavior,
   verify actual runtime responses rather than treating compilation as endpoint evidence.
4. Do not mark an unimplemented endpoint, provider, or persistence path as complete. List
   its status and blocker explicitly in the batch report.
5. Escalate unresolved architecture or data-migration decisions to the role that owns
   them; do not encode an unapproved assumption in production behavior.

## Governance

This constitution governs work on the NylePay Java-to-Go backend rewrite and supplements
the approved clarification. If project evidence or an approved requirement appears to
conflict with a principle, pause the affected decision and request resolution; do not
silently override either source. Amendments require a documented rationale, review by the
coordinator, and a semantic-version update: MAJOR for incompatible principle changes,
MINOR for new or materially expanded requirements, and PATCH for non-semantic
clarifications. Work products must be checked against these principles before downstream
execution advances. Any violation of scope, financial safety, security parity, or truthful
completion is a blocker.

**Version**: 1.0.0 | **Ratified**: 2026-12-01 | **Last Amended**: 2026-12-01

## Upstream Artifacts Consumed

- `.github/modernize/rearchitecture/clarification.md` — approved runtime, API, security,
  scope, performance, and success constraints.
- `.github/modernize/rearchitecture/clarification-answers.md` — explicit user decisions and
  approved default for the performance target.
- `.github/modernize/rearchitecture/artifacts/project-profile.yaml` — rewrite scope and
  frontend/Java exclusions.
- `nylepay-go/README.md`, `nylepay-go/go.mod`, and `pom.xml` — current target module
  version/runtime and source-stack context.
- `AUTH_SECURITY.md`, `FUNDS_FLOW.md`, `TRANSACTION_FEES_POLICY.md`, and
  `ACCOUNT_POLICY.md` — existing security, funds movement, fees, and account invariants.

## Evidence Mapping

- `clarification.md#Backend` and `clarification-answers.md#Backend` → runtime/API/security
  principles and target technology stack above.
- `clarification.md#Generic` and `clarification-answers.md#General` → source scope,
  evidence-based delivery, parity testing, and no-fake-success constraints above.
- `project-profile.yaml#assessment` → REWRITE mode, Java source-of-truth boundary, and
  `nylepay-go/` implementation scope above.
- `AUTH_SECURITY.md#JWT Secret Handling` and `AUTH_SECURITY.md#Backend PIN model` →
  authentication and security parity principle above.
- `FUNDS_FLOW.md#ACID Compliance & Safety` and
  `TRANSACTION_FEES_POLICY.md#Tax Treatment` → exact financial, ledger, transaction, and
  provider verification principles above.
- `nylepay-go/go.mod` → Go 1.22 and `shopspring/decimal` v1.4.0 target stack entries.

## Validation

- Placeholder scan: passed; no unresolved template tokens remain.
- Date and version check: passed; version is 1.0.0 and both dates use ISO format.
- Scope check: no Java, frontend, Flutter, or Go implementation files were changed by this
  task.
- Constitution/template alignment: the plan template has a Constitution Check and the
  feature-spec template points to `constitution.md`; the task template path was not found
  and is recorded as follow-up in the Sync Impact Report.
