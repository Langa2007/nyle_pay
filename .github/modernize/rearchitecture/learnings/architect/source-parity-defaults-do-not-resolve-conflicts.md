# Source Parity Defaults Do Not Resolve Conflicts

Approved defaults for API/security parity and Java source fidelity do not settle explicit source-versus-acceptance contradictions; record each conflict and its evidence gate.

## What Happened

For NylePay task t2.1.1, the clarification approved Go `net/http`, preserving Java API/security behavior, and honest partial-status reporting. Static review still found source/acceptance gaps in merchant JWT/filter composition, on-chain callback access/body binding and confirmation lookup, merchant webhook retries, and route-execution idempotency. The approved defaults settled the target runtime and scope but did not authorize a silent behavior change or waive explicit REQ-024/035/036.

## Takeaway

When porting a system under “preserve source behavior” plus explicit parity requirements, distinguish approved target defaults from discrepancy resolution. Anchor the source behavior and acceptance requirement separately; mark runtime-dependent behavior unresolved, and identify whether the target must satisfy the explicit requirement beyond current source behavior. Never describe a code change as source-equivalent when it fixes a verified source defect.

## History
- 2026-12-01 (nyle_pay/t2.1.1): initial
