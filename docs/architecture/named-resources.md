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
