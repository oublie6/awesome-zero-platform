# Platform-core SQL and observability migration

Status: candidate, not yet CI qualified. Source reference: main 152a9b87ca5d3a96bd459df033d9cb76d733b175; baseline d0f3eac passed ci/full (48756776842). This migration is confined to platform-core.

## Ownership and contracts

Identity and Admin ordinary SQL operations use go-zero sqlx wrapping the existing database/sql pool. Explicit native transactions remain for locks, commit/rollback semantics and existing callback contracts; transaction spans cover the outcome after cleanup and omit raw errors. SQL statement logging is disabled. MySQL duplicate/FK constraint conflicts are acceptable breaker outcomes, while callers receive original errors. No schema or API migration. Existing Handle contract retained; concrete Resource exposes SqlConn; adapter wrappers share the physical pool. Casbin and remaining native call paths are tracked separately.

Redis model caching uses DB 0. Reject a nonzero DB when the go-zero model cache is enabled; native nonzero DB clients remain valid without model cache. This is an intentional fail-fast configuration correction. Native pool settings and lifecycle are unchanged. The managed Redis client migration is deferred to avoid duplicating or silently misrouting pools. Slow command log threshold is extended, not a guarantee that every upstream error log is sanitized.

HTTP logs gain stable action/module/duration fields and route trace correlation, omit query/header content. Metrics bound method and path labels to prevent high-cardinality arbitrary input; dashboards expecting literal Admin paths must use /admin/:resource. Native Redis pool gauges exclude managed pools; the metrics endpoint selects go-zero Redis metric families rather than merging the whole global registry. WebSocket application messages receive bounded spans and generic error status, not payloads or credentials. This does not yet implement session revocation changes or configure an external trace collector.

## Evidence and rollback

CI covers Go formatting, module parity, compilation, unit/race, real MySQL/Redis, Admin and runtime smoke tests. New regressions cover transaction outcomes/error redaction, Redis DB validation, metrics label bounds and collector duplication, HTTP log trace correlation and WebSocket message tracing. The candidate requires its own CI results and subsequent independent acceptance. Roll back by reverting the candidate on platform-core; no data migration or main change.

## Casbin and exporter configuration checkpoint

Casbin policy loading, ordinary mutations and version reads use sqlx over the same pool. Explicit clustered transactions and native Redis Pub/Sub semantics remain; transaction spans cover commit/rollback. APP_LOG_MODE=file with APP_LOG_PATH and APP_TELEMETRY_ENDPOINT opt into file logging and OTLP gRPC. No collector is needed in default deployments. The previous run failed formatting; candidate removes the extra trailing blank line and retains all gates. Real collector validation remains pending.
