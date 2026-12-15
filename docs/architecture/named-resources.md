# Named resources: MySQL and Redis checkpoint

Status: development candidate. This checkpoint introduces typed multi-instance MySQL and Redis maps and actual application assembly, not a database compatibility framework. Existing MySQL SQL, schema and account contracts stay unchanged.

## Config

Do not mix legacy top-level MySQL/Redis definitions with Resources. Existing singleton deployments retain APP_MYSQL_* and APP_REDIS_* environment overrides and normalize to an internal resource named platform. Named mode uses explicit PasswordEnv references; legacy environment overrides do not apply. Both maps and all three bindings must be supplied.

```yaml
Resources:
  MySQL:
    platform:
      Addr: mysql:3306
      Database: awesome_zero_platform
      User: app
      PasswordEnv: PLATFORM_MYSQL_PASSWORD
      ParseTime: true
    reporting:
      Addr: report-mysql:3306
      Database: reports
      User: report
      PasswordEnv: REPORT_MYSQL_PASSWORD
      ParseTime: true
      Optional: true
  Redis:
    session:
      Addr: redis:6379
      PasswordEnv: SESSION_REDIS_PASSWORD
      DB: 1
    cache:
      Addr: redis:6379
      PasswordEnv: CACHE_REDIS_PASSWORD
      DB: 0
      Model:
        Enabled: true
        KeyPrefix: awesome-zero-platform:model
        TTL: 10m
        NotFoundTTL: 1m
Platform:
  Database: platform
  SessionRedis: session
  CacheRedis: cache
```

Optional means connectivity is not mandatory at startup or readiness. Invalid configuration still fails; the owned pool stays available for driver-managed reconnection, and callers must handle operational errors. Use PingMySQL/PingRedis with a bounded context to inspect optional availability. Required resources are connected at startup; failures roll back all earlier opens. All bindings must be required, even if model caching is disabled. Maps are immutable, initialization sorted and shutdown reverse order. Consumers receive typed borrowed clients through constructors and never close them. MySQL uses sqlx over the native physical pool. Redis preserves native DB/pool/lifecycle semantics for sessions and Pub/Sub; DB 0 model caching still uses the framework-managed pool. Fully eliminating this separate pool requires further work. Do not claim that Redis migration is complete. Required readiness checks retain existing timeout semantics; additional probes increase total check duration, which must be accounted for when selecting resource counts and HTTP deadlines.

Resource changes require restart. No dynamic swapping or global driver switch. DM, PostgreSQL, Kafka, HTTP and Nacos are outstanding and are not yet supported by this checkpoint. Use distinct resource credentials. Never log config or raw driver errors. Rollback is a source revert and restoration of the previous singleton config; no schema changes.

Acceptance: named YAML app startup, explicit bindings, deterministic order, rollback, optional readiness isolation, redaction, closed/missing lookup, race, and existing real MySQL/Redis integrations must pass CI. Real multi-database and external service integration remain later gates.

## External resource checkpoint (candidate; dependency lock and CI pending)

Named PostgreSQL uses pgx/v5 stdlib; named DM uses an approved separately registered official dm driver. Neither changes MySQL platform SQL. No vendor DM driver is included. Missing DM driver is a hard configuration error even for Optional resources. Consumers configure DataSourceEnv, pool sizes, lifetimes and timeouts. PostgreSQL v5.13.0 requires Go >=1.25.0, compatible with the pinned toolchain. Kafka uses go-queue kq v1.2.2 synchronous topic-bound producers and Kafka metadata readiness; the initial adapter supports plaintext brokers only. Consumers and SASL/TLS producers remain separate work. Nacos SDK v2.3.6 supports named namespaces, authentication references, TLS, registration and discovery. HTTP uses go-zero httpc with per-service origin guard, bounded transport, exact logical host/TLS identity, CIDR restrictions on discovered IPs, no redirect following and no custom retries. Discovery polls SDK cached service metadata with server timestamp expiry, so stale or empty results fail closed. One resolver per configured HTTP resource. Real churn and refresh behavior still need validation. Required static HTTP uses an explicit health endpoint, optional HTTP avoids startup probe. Never put secrets or sensitive personal data in URLs: pinned httpc logs URLs and traces paths. Registration uses explicit reachable advertised IP/port and polls the actual local plain HTTP readiness endpoint. Deregisters before shutdown; SDK calls use SDK timeouts. Config-center helper validates candidate content before notifying go-zero, keeps last good text, disables configuration logs. Business parameter snapshots are immutable; resource and credential updates require restart. Call the returned unsubscribe function before stopping the resource owner. Config center does not yet replace local app bootstrap config. No live deployment or Spring Cloud fixture run is claimed.

## Acceptance repair: owned Redis model cache

F05 replaces the address-keyed global cache node in the application path with a narrow owned-pool backend; go-zero singleflight, JSON encoding and expiry jitter remain. The cache borrows the exact CacheRedis binding and refuses mismatched address/DB/username/password or missing owner. No cache-specific connection or background cleaner survives Resources.Close. Existing JSON and negative marker '*' remain compatible; DB0 configuration restriction retained. Invalidation failures now propagate to callers rather than being silently retried by a global worker; a write may already have committed, so callers must not blindly retry non-idempotent mutations. This is cache-aside, not a distributed transaction or a guarantee against concurrent refill after invalidation. Tests cover exact identity and independent ACLs. Prior checkpoints above are historical.


## Round 2 cache cancellation and committed-write semantics

Model cache retains its borrowed Redis pool and JSON/negative-marker wire format. The owned backend uses resenje.org/singleflight v0.4.3 (BSD-style, Go 1.18 module, no external module dependencies): each waiter has independent cancellation; shared work receives a separate context with a five-second upper bound and an independently allocated destination. All callers decode their own result. Both TTLs use the existing go-zero jitter. The shared loader must honor its context; this is not a mechanism to forcibly interrupt arbitrary Go code. Admin role/resource metadata bypasses the cache. Identity cache invalidation after committed writes is best effort and logs a generic failure; stale profile data can remain until TTL, and security decisions must use fresh authority. Explicit ModelCache.DelCtx still returns actual Redis errors.

## Round 3 Nacos and MySQL coordination

Nacos observed and accepted generations are distinct. Any watch observation fences an older catch-up read; only a validated observation advances accepted generation. A slow valid event remains eligible after a newer invalid event, and a newer accepted valid event cannot be overwritten. During SDK listener installation, up to 64 raw events are retained in order, then validated outside lifecycle locks; overflow fails initialization and attempts cancellation instead of silently losing the last valid value. The existing serialized go-zero notification and unsubscribe ownership contracts remain. In-flight callbacks are not synchronously drained by Close.

Named-lock SQL borrows the existing MySQL pool and the reserved connection, preserving the one-pool ownership contract. All critical SQL must receive the callback context, and no scoped SQL may be run in an escaping goroutine. Prepared statements are not exported from a reserved connection scope; ordinary unscoped prepared statements remain supported. No automatic fallback to another connection is permitted for scoped writes after connection loss.

## Stage 01 Kafka consumer integration (unverified candidate)

See [detailed design and acceptance matrix](kafka-consumer-design.md). Resources.Kafka retains its existing producer meaning. Resources.KafkaConsumers is a separate opt-in typed map. Config preparation validates limits, duplicate exact subscriptions and environment/certificate references. Required consumers add a cached readiness probe; optional consumers do not. App assembly uses NewWithKafkaHandlers and explicit typed bindings; stock app-api intentionally refuses an unbound configured consumer. Resource shutdown stops intake for all consumers before closing dependencies. If a handler does not cooperate with cancellation, close reports incomplete drain and leaves its dependencies intact. The configured drain timeout is not a guarantee that a misbehaving handler or an already-running SDK network call has stopped. No production consumer is enabled by default. No claimed acceptance until C01–C12 evidence and independent review.
