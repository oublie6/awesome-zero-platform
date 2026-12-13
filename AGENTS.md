# AGENTS.md

## Product and boundaries

This branch, `platform-core`, is the independently deployable, reusable go-zero platform. The user explicitly authorized this branch instead of main, and GitHub API + CI as an alternative to local Git execution on 2026-12-11. Main is the existing game product; do not edit, merge into, deploy over, or rewrite main as part of this branch's goals.

- Modular monolith first; extract services only for demonstrated independent scaling, ownership or deployment needs.
- `server/foundation` owns technical infrastructure, `server/platform` owns reusable account/authentication/authorization/Admin/realtime capabilities, and `server/apps` composes runnable processes. No concrete business or game client belongs on this branch.
- Foundation never imports platform or apps; platform never imports apps or concrete business. Use narrow typed dependency injection and module-owned tables. External integrations use explicit versioned contracts rather than other modules' tables.
- Maintain the complete current platform schema and seed. Never add a concrete business's tables or run destructive migration against an existing environment.
- go-zero First: use maintained version-compatible go-zero components in actual call paths, extend only missing capabilities; native clients may coexist for exact unsupported operations, confined to adapters. Verify cancellation, transactions, cache/session DB selection, connection pools, error semantics, tracing and sensitive-data redaction.
- Configuration-driven Named Clients: typed maps by resource type and instance name; configure only needed instances, with explicit platform MySQL/Redis bindings. One owned resource/pool per configured instance; typed dependency injection; required versus optional resource health; deterministic initialization, rollback and idempotent reverse-order close. Do not build SQL dialect conversion, generic ORM, universal client protocol, reflection plugin system or cross-database transactions. Resource connection changes require restart in v1.
- No speculative frameworks, generic dumping grounds or game-specific APIs. Preserve public contracts and security; document ownership, migration, rollback and verifiable behavior before implementation.

## Simplicity and readability — mandatory design principle

All designs, code changes, refactors and independent reviews MUST follow [05 — Simplicity and readability](docs/principles/05-simplicity-and-readability.md). Choose the simplest correct solution with explicit ownership and visible control flow. Prefer verified standard-library, go-zero and mature existing components over custom infrastructure when their semantics match. Do not trade correctness, security, recovery or test coverage for fewer lines of code. Any added complexity must have a concrete requirement and evidence; remove unnecessary indirection within the affected scope.

## Branch and execution workflow

1. Read this file, `docs/goals/current.md` and its explicitly referenced documents; inspect relevant source and existing tests. Only execute the authorized goal. Do not rewrite historical reports.
2. Local path: require clean platform-core checkout and `git pull --ff-only` from origin/platform-core. No force pushes. If local changes exist, preserve them; do not switch or overwrite them.
3. API alternative (user-authorized): resolve platform-core HEAD and its tree, read every affected file from that exact immutable commit, inspect existing changes and construct one reviewed incremental tree on that parent. Re-read HEAD before publishing; update only platform-core using a fast-forward ref update with expected parent SHA. If HEAD changed, stop and reconcile, never force. Verify the published commit and diff. Do not claim a local checkout or local compile when unavailable.
4. ChatGPT owns design, implementation, tests, code review, all available local checks, CI analysis and fixes. When the local toolchain is unavailable, publish a clearly marked unverified candidate to platform-core for CI. Do not claim acceptance, release or deployment before actual CI and independent acceptance evidence.
5. CI must verify the exact candidate SHA using the pinned Go/goctl/Node versions; retain module, generated code, format, race, unit, integration, Admin, HPKE and runtime tests. If API-triggered push does not create a workflow, use an authorized workflow dispatch (or ask the user to dispatch from Actions when unavailable); never invent passing status.
6. Codex only performs independent acceptance after CI succeeds; it does not implement, repair or silently change tests or production files. Findings return to ChatGPT. Record exact SHA, commands, PASS/FAIL/BLOCKED and evidence. No concurrent edits. ChatGPT reviews report and marks completed only when all criteria pass. No production deployment without explicit user authorization.
7. Separate implemented facts, unverified candidates, pending work and blockers. Report actual commits and evidence. Goal states: idle, ready, in_progress, completed, blocked. Do not archive until completed. Preserve historical evidence.

## Engineering gates

- Validate inputs, secrets, resource limits, failure paths and dependency boundaries; use real integrations where claims depend on behavior of external services.
- Keep goctl generated files distinguishable from handwritten files. Public API and schema changes update their corresponding docs.
- Prefer small reviewable changes. Run memory-intensive local checks sequentially (e.g. go test -p 1 -parallel 1); clean up test resources. Never log DSNs, credentials, tokens or sensitive request/SQL payloads.
- Never weaken security or test semantics merely to make CI green. For each failed or unavailable gate, state the blocker and evidence.
