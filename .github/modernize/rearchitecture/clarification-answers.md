---
schema: clarification-answers/v1
status: submitted
generated_at: "2026-12-01T19:50:38.233Z"
scope: [backend, generic]
questions_file: clarification-questions.json
---

# Rearchitecture Clarification Answers

## ⚙️ Backend

- **B1** Which Go backend framework/runtime version should the port target? The existing Go source and go.mod must be inspected before adopting README proposals.
  - answer: Go standard library net/http
  - source: user
- **B2** What API contract policy should the port follow?
  - answer: must preserve
  - source: user
- **B3** Which database/schema migration strategy applies while preserving existing persistence semantics?
  - answer: TBD / assess in research phase
  - source: user
- **B4** Should the Go implementation preserve the existing Java authentication and authorization mechanism and behavior?
  - answer: Preserve existing Java auth/security behavior as requested; inspect source before choosing Go libraries
  - source: user
- **B5** What latency, throughput, or availability targets should constrain the port?
  - answer: match current production baseline; no regression
  - source: default applied

## 📋 General

- **G1** What observable result defines success for this work?
  - answer: Implement actual Go behavior in coherent batches with focused tests; preserve routes, response shapes, auth/security, persistence semantics, validation, financial decimal safety, transaction/idempotency behavior, and providers. Never claim unimplemented behavior; report what is ported, what remains, and blockers.
  - source: user
- **G2** Which files or components must not be changed?
  - answer: Do not delete, edit, or overwrite the Java application. Do not modify web/mobile frontends or unrelated files. Only edit nylepay-go/.
  - source: user
- **G3** How should existing tests and the Go test suite be handled?
  - answer: partial: preserve Java tests/source untouched; add focused Go parity tests and report blockers
  - source: user
- **G4** Where should the rewritten backend be implemented?
  - answer: nylepay-go/
  - source: user
- **G5** Any additional constraints or implementation expectations?
  - answer: None beyond the decisions listed in this specification.
  - source: user
