# Security Policy Layers and Source Conflicts

When porting web behavior, preserve and test each framework security layer independently; duplicated route matchers and implementation comments can disagree with actual effective behavior.

## What Happened
During NylePay task t2.1, static review showed public-route rules in `SecurityConfig` and `JwtAuthenticationFilter`, plus a separate merchant-key filter and rate-limit bypass. The merchant route was not excluded from JWT parsing. The on-chain webhook expected HMAC but was absent from the public matchers. Other source comments described retries that the code did not execute.

## Takeaway
Build a method/path policy matrix from the complete effective middleware chain and verify composition at runtime. Record source-vs-inventory mismatches as unresolved contracts; do not silently “fix” or reproduce them without a decision. For payment providers, distinguish durable state logging from an actual retry/dispatch.

## History
- 2026-12-01 (nyle_pay/t2.1): initial
