# 05 — Simplicity and Readability

Status: **mandatory design principle**, user-approved 2026-12-13.

The whole project should remain easy to read, understand, modify, test and operate. Prefer the simplest correct design, not the fewest lines of code. Apply this principle to foundation, platform, applications, future business modules, clients, configuration, deployment, and tests. It does not silently expand an active Goal.

## Design rules

- **KISS and YAGNI:** solve the actual requirement. Start with ordinary typed functions, structs and explicit composition. Do not add layers, frameworks, interfaces, state machines, distributed services or configuration switches merely for hypothetical reuse or future scaling.
- **Reuse before invention:** prefer the Go standard library, existing repository capabilities, and maintained go-zero or third-party public APIs. Verify pinned-version behavior, security, license, cancellation, consistency and lifecycle before adopting a dependency. Extend with the smallest necessary adapter; do not introduce a large framework for a narrow gap or maintain competing implementations without a demonstrated need.
- **Make control flow visible:** use meaningful names, cohesive functions, early error returns and explicit dependencies. Prefer straightforward branching to deep nesting, hidden callbacks, reflection, unnecessary factories or clever abstractions. Keep interfaces small and owned by their actual consumers. Group code by responsibility rather than mechanically splitting it into layers or files.
- **Single source of truth:** keep ownership, state transitions, version checks and error semantics explicit. Avoid duplicate mutable state, implicit side effects and redundant configuration. Keep successful and failed operations distinguishable; a cache or notification failure must not be mistaken for a rolled-back durable commit.
- **Simple concurrency and recovery:** use well-understood library primitives and proven patterns only where needed. Prefer isolated candidate state and publication after confirmation, short clear critical sections, callbacks outside reentrant lock boundaries, bounded cancellation, and idempotent recovery. Document the actual invariant and failure semantics rather than adding ad hoc flags, sleeps or retries.
- **Readable at the call site:** a reviewer should be able to understand what an operation does, what it owns, how it can fail, and how resources are released without following a long chain of indirection. Comments explain non-obvious constraints, tradeoffs and invariants rather than repeating the code. Keep tests deterministic and focused on observable behavior.
- **Simplify safely:** remove obsolete paths, duplicate logic and unnecessary abstractions in the affected scope when compatibility permits. Do not rewrite unrelated working modules for stylistic purity. Preserve security, correctness, transaction boundaries, performance requirements, public contracts and meaningful test coverage.

## Design and review gate

Before adding complexity, identify the concrete requirement, why a simpler existing solution is insufficient, and how the added behavior will be verified. For nontrivial decisions compare at least the existing/standard approach with the proposed change; choose the smallest approach that preserves all required invariants.

During ChatGPT self-review and Codex independent acceptance, check whether:

- the happy path, error path and resource ownership can be followed directly;
- each abstraction, dependency and state field has a real purpose;
- mature components or already-proven repository patterns can replace bespoke mechanisms;
- synchronization, cancellation, publication and retry rules are understandable and testable;
- unnecessary indirection or duplicated logic can be removed without weakening required behavior.

Treat demonstrable unnecessary complexity and unclear correctness-critical control flow as review findings. Do not use arbitrary line counts, file counts or an aesthetic preference as a substitute for evidence. Simplicity is subordinate to correct behavior, but unnecessary complexity is not justified by invoking reliability alone.

For current PC-0001 timing and partial-commit repairs, consult proven patterns in the game branch as read-only reference; do not import game-specific code into platform-core or copy an older implementation that reintroduces known defects.
