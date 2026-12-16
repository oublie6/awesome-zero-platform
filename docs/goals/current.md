# Goal PC-0001: Standalone platform baseline

## Status
- State: in_progress
- Started: 2026-12-11
- Completed:
- Blockers: Local Git/DNS and Go 1.25.8 unavailable; user-authorized immutable GitHub API candidate + CI alternative. Initial baseline CI succeeded; migration candidate and independent acceptance pending.

## Goal
Establish the standalone platform-core branch without game code or game deployment dependencies; selectively bring forward verified platform improvements before named resources and Nacos. Parent: 7796e86faf89e0f919e359cb142fab06dfaa598c. Main is read-only for migration research.

## References
- AGENTS.md
- docs/architecture/overview.md
- docs/architecture/secure-envelope-v1.md
- GitHub issue #20 (named clients and baseline)
- GitHub issue #19 (Nacos integration; subsequent phase)

## Deliverables
1. Remove product-specific Cocos skeleton and CI dependency; preserve shared Go/TypeScript HPKE, Admin, identity, authorization and realtime capabilities.
2. Branch CI with the existing full gates and new standalone boundary check; preserve Goal 0019 historical report.
3. Selectively migrate go-zero SQL/Redis integration and credential redaction, REST DSL/middleware and realtime tracing, unified AccountID and third-party linking with safety fixes, Kubernetes ELK/Prometheus/Grafana/Jaeger persistence. Review dependencies and test each increment. Do not copy game code or tables.
4. Verify standalone deployment with real MySQL/Redis and no game credentials, source or data. No deployment into the game environment.

## Constraints
- No main changes, force push, wholesale merge or game-specific feature.
- Existing MySQL contracts remain; named clients and Nacos follow once this baseline passes. See #20 for full later scope.
- ChatGPT develops and fixes; Codex accepts only after candidate CI success.

## Acceptance Criteria
- Standalone boundary check, goctl generation parity, go mod tidy parity, formatting, unit/race/build, Admin build, HPKE interoperability, real dependency integration, production runtime and applicable Kubernetes rendering all pass on exact candidate.
- Migrated common capabilities have evidence, including SQL/Redis tracing and redaction, identity binding security, HTTP/WSS, and observability persistence. No unqualified migration claims.
- Codex independently accepts candidate; report evidence and unresolved gaps.

## Working State
- Initial checkpoint d0f3eac: standalone boundary and all CI jobs passed (run 48756776842; ci/full success).
- Migration candidate: go-zero SQL wrappers over existing DB pool, identity/Admin nontransactional SQL call paths, transaction tracing, Redis cache DB guard and slow log protection, bounded HTTP metric labels, native Redis pool metrics, access log fields and route trace correlation, WebSocket message spans. Existing account schema, authentication and transaction contracts preserved. Do not interpret this candidate as CI-qualified until its own CI passes.
- Remaining: complete Redis native/managed integration without breaking nonzero DB or pool ownership, remaining Casbin Redis integration, HTTP DSL/middleware, account linking and session revocation, Kubernetes observability and independent acceptance.
- Verification: b4e22b0 run 48766222447 failed formatting; integration, Admin and HPKE succeeded, runtime skipped. This candidate removes trailing blank line in accesslog and adds Casbin SQL/policy transaction tracing and opt-in logging/OTLP configuration; CI pending.

## Completion Report
Not complete.

## Named resource candidate checkpoint

205a74a run 49074900135 failed only at the Kustomize patch target; runtime skipped. Explicit patch targets added. Named MySQL and Redis resource maps, independent secret references, explicit platform bindings, optional connectivity, deterministic startup and reverse shutdown now compose the actual app. Legacy singleton configs are normalized to the same owner. Existing MySQL schema retained. The native Redis client and separate go-zero model cache remain; no claim of single pool for cached DB 0 or completed Redis migration. Other resource types, identity linking, Nacos and full validation are outstanding. Candidate CI pending.

## External resource candidate

f8edfea CI 49076905433 failed new named startup test because Readiness/Startup sections were omitted from fixture. Both sections added. External database adapters, Kafka producers, Nacos SDK naming/config/watch/registration, HTTP guarded discovery transport and named-resource wiring now added to candidate. New upstream module dependencies require go mod tidy with pinned toolchain; exact go.sum is not fabricated. The CI diff must be applied and gates rerun. Go formatting/compilation, actual server interoperability, optional recovery and all external integration checks remain pending. Baseline PC-0001 remains in progress; identity linking/session revocation, REST DSL, managed Redis lifecycle, go-stash and independent acceptance are still outstanding. No deployment or main changes.

## External integration and lock checkpoint

Run 49077611674 integration job 150965125170 generated the actual Go 1.25.8 tidy diff and failed the lock parity gate. Both go.mod and go.sum were reconstructed from that diff with all source context and hunk lengths checked. Add disposable PostgreSQL, Kafka and Nacos services and real client integration tests to ci/full. No external production connection or deployment. Driver integration, SDK freshness, all test outcomes and Java fixture still require evidence.

## Account and external integration checkpoint

- Candidate 8ba665f migrates standalone account linking, credential fingerprint checks, WeChat verification, epoch-based session revocation, realtime revocation and fixed route inventory; schema 0009 contains two additive generic identity tables. No game schema or routes. Fixed route source parity checked (48 routes); CI parser and parity gate added. See docs/architecture/identity-migration.md.
- 65b7b77 added disposable external dependency tests; 2849dbc repaired workflow YAML. Run 49077959740 reached gofmt and failed on a single HTTP transport alignment; 173240a applies the exact patch. New candidate CI is unverified.
- Outstanding: exact-head full CI including actual PostgreSQL/Kafka/Nacos, vendor-authorized DM8 driver plus live database test, Spring Cloud bidirectional interoperability, Kafka consumer/authenticated producer, safe Redis model-cache integration, go-stash path, complete production/runtime and independent Codex acceptance. Do not mark completed based on source-only migration.

## CI configuration repair

Run 49078304574 failed unit and integration at TestNamedResourcesBindPlatformAndCloseAll: conf.Load invokes Config.Validate before named resources are normalized. Decode into a defined method-free config type, then retain application Prepare, environment, ResolveResources and full Validate. Prepare singleton defaults only in legacy mode and reject mixed definitions including address-only overrides. Added regression for mixed mode. Candidate CI pending.

## Buffered log pipeline candidate

Added an opt-in Kustomize overlay and independent upstream go-stash v1.2.0 image recipe. Filebeat -> dedicated Kafka -> go-stash -> existing ES/Kibana; direct Filebeat -> ES remains default. Real synthetic log test added to ci/full, including trace/span and serviceName. No application business code or dependency changes. Private development only; image publication, ES 9 compatibility and full CI pending. No production deployment. Upstream bulk failure handling does not guarantee lossless delivery.

## CI #1685 repair checkpoint

Run 49080110430: unit, MySQL/Redis integration, Admin and HPKE passed; PostgreSQL and Kafka passed; Nacos failed initial configuration retrieval after successful real registration/discovery/HTTP; log job failed because Filebeat never harvested the short file (default 1024-byte fingerprint threshold). Runtime skipped. Add bounded missing-config reads, separate invalid vs unavailable errors, raw-string validation parity, real read visibility and invalid-update/recovery assertions. The precise Nacos failure subtype was hidden by the old error; retry is not a confirmed diagnosis. Both Filebeat modes use 64-byte fingerprints with documented collision/replay tradeoffs. Retain a sub-1024-byte end-to-end fixture and improve synthetic-only failure diagnostics. No business log integration code, dependency changes or deployment. Candidate CI pending.

## Independent acceptance repair candidate

CI #1686 on 51db3a2 succeeded (8/8 jobs, ci/full). Codex report docs/reports/pc-0001-independent-acceptance-51db3a2.md concluded FAIL (F01 P1 and F02-F05 P2). Keep that immutable report and SHA as development rollback reference, not independent PASS. Repair candidate: bracket Casbin policy reload with durable versions for startup/reconciliation/committed writes and serialize lifecycle; Nacos watch generation, close ordering and per-key subscription ownership; sanitized SQL operation spans over actual sqlx execution including prepared and transaction sessions; Redis native command/pipeline hooks and sanitized rotation; exact owned model-cache binding, no global address-keyed cache pool. Real startup-revocation and Redis ACL regressions added, plus deterministic Nacos/trace/binding tests. New exact-SHA CI and Codex reacceptance required. Other known scope limitations remain unchanged; no deployment or main change.


## Round 2 repair candidate

- Refactor policy synchronization around a MySQL repeatable-read snapshot and independent Casbin Enforcer; serialize publication with the existing state lock and fail closed on known stale/failed synchronization. Both write modes use the same versioned transaction.
- Nacos validation outside locks, generation-checked publication and serialized go-zero notifications; no callback self-drain on close.
- Context-aware singleflight with independent result objects and bounded work; positive and negative TTL jitter.
- Authoritative Admin metadata, revoke-before-delete, guarded role creation/assignment/expert writes and safe retries. Identity committed writes do not masquerade as failed because an auxiliary cache cannot be invalidated.
- Regression tests and CI required on the exact new candidate. Round 2 historical FAIL is retained; no independent acceptance claimed.

## Round 3 repair candidate

Codex report docs/reports/pc-0001-round3-acceptance-855b7f2.md: historical R2-01 through R2-05 direct scenarios PASS; independent result FAIL for R3-01 through R3-03 (three P2). Repair only those root causes and related entrypoints:
- Separate observed and accepted Nacos generations; bounded ordered installation buffer, fail rather than silently overflow, preserve lock-free user callbacks and serialized notifications.
- Require the Admin-owned role catalog at the deployed Coordinator, hide low-level Engine, validate all grant/assignment/raw-write paths under the existing lock; use explicit policy removal for legacy cleanup.
- Reuse the named-lock connection for all scoped SQL, including go-zero statements, Identity and Casbin native transactions; order connection acquisition before engine adminMu, verify release and discard uncertain connections. Real single-connection role/account lifecycle and concurrent probe regressions plus deterministic lock and Nacos tests.
- No new external dependency, no schema or main changes. Retain accepted Casbin snapshot and Model Cache semantics. Exact candidate CI and independent reacceptance required; PC-0001 remains in_progress.

## Round 4 repair candidate

Round 4 independent report docs/reports/pc-0001-round4-acceptance-70029d4.md confirms all three R3 direct regressions and identifies R4-01 (P2): inconsistent member-query normalization. Restore role-name whitespace handling and share canonical UUID principal handling between Admin account operations and the deployed Coordinator, including raw policy subjects. Role names remain case-sensitive. Preserve policy snapshot and connection ownership behavior. Add focused Admin invariant and real membership-read regression tests. No schema, dependency, CI or main changes; no migration of existing policy data. Exact candidate CI and independent acceptance required. PC-0001 remains in_progress.

## Round 5 repair candidate

Round 5 report docs/reports/pc-0001-round5-acceptance-9768fa9.md confirms R4-01 PASS and identifies R5-01 (P2), a historical UUID policy compatibility issue. Canonicalize stored account subjects consistently for snapshots, authoritative reads and mutation transforms. Collapse equivalent stored rules without relaxing strict duplicate checks on new imports; retain role casing, malformed-row validation, no-op semantics and versioned persistence. Add snapshot and disposable database regressions. No standalone migration, schema, dependency or main changes. Exact candidate CI and independent acceptance required; PC-0001 remains in_progress.

## Stage 01 Kafka Consumer design (2026-12-15)

User-authorized [detailed design](../architecture/kafka-consumer-design.md) for the next remaining PC-0001 capability. Design-only checkpoint: preserve existing Producer contract, use pinned kafka-go group generation rather than kq.Queue for strict after-success commit and partition isolation. Implementation, CI and independent acceptance remain pending; no main/deployment changes. Round 6 historical acceptance unchanged; PC-0001 remains in_progress.

## Stage 01 Kafka Consumer development candidate (2026-12-15)

Implemented pinned kafka-go group/generation and exact-position Conn batch fetch, synchronous after-success commits, retry/park/DLQ, TLS/SASL, cached group readiness and committed lag, typed named consumer resources, explicit app Handler binding, drain-before-dependencies, bounded metrics and W3C traces. Added unit/real consumer group, restart, reset, DLQ and SASL/TLS fixtures to external integration; original producer contract preserved. The source candidate has not yet passed compilation, tidy, gofmt, CI or independent acceptance in the current environment. C01–C12 remain the target; actual crash/response-loss, retention deletion, network fault, non-cooperative shutdown, trace propagation, large-message and sustained resource measurements must still be verified, and additional regressions added where needed. No deployment, main change, or Goal completion.

Stage 01 CI correction: 9066b48 run 49428211103 passed tidy and failed formatting; applied exact six-file Go 1.25.8 formatting patch from job 152146307472. 6556ca3 run 49428507464 failed workflow parsing (duplicate runtime/report from replacement expansion); reconstructed from prior valid workflow and verified job uniqueness. New candidate CI pending; no tests claimed passed.

Stage 01 self-review increment: close admission under the same lock as drain, invalidate readiness immediately on generation cancellation, classify certificate failures, and add actual disposable subprocess crash before/after commit plus broker-verified graceful/forced drain and exported OTel parent tests. Source-only until CI proves them. Unknown commit network fault, real retention deletion, full soak/performance and mTLS remain explicitly unverified.

Stage 01 CI #1706 (82e428c, run 49428925901): unit (including race/build), integration, secure_envelope, admin_web and log_integration passed; report published ci/full failure. All three disposable external services became healthy, but Kafka 3.9.1 rejected configuring two SCRAM mechanisms for one user in a single alteration request (DuplicateResourceException). Split the two credential initializations into separate commands; preserve PLAIN, both SCRAM tests, TLS verification and all existing gates. External tests did not execute on #1706; runtime was skipped. New candidate CI pending; no independent acceptance or deployment.


## Stage 01 Kafka Consumer acceptance repair (2026-12-16)

Codex [independent acceptance](../reports/pc-0001-stage01-kafka-consumer-acceptance-d4cc8d5.md) on d4cc8d5 concluded FAIL: K01 P1, K02 P2, K03–K06 P3. Report-only b24e7fb triggered CI #1708 (49513043898): external Kafka fixture first-write failures in GroupReal and CrashReal/after-commit; database/Nacos and the other five verification jobs passed, runtime skipped, report published failure. Repair candidate addresses all six findings: original force/generation signals checked at lifecycle admission and cached readiness; valid empty watermark polling separated from real errors; fixed rebalance counter/duration; bounded leader readiness and explicit-rejection-only fixture retry; typed owner-stop-before-Run classification. Add deterministic cancellation/gate/readiness tests and actual broker idle, rebalance and drain/restart assertions. No dependency, schema, Producer, main or deployment changes. Candidate is unverified until its own CI; local Go toolchain and Git access unavailable. PC-0001 remains in_progress, historical reports retained; no Stage 02 or independent PASS claimed.
