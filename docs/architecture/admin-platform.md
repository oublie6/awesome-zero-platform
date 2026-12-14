# Admin platform architecture

## Purpose

The Admin platform is the reusable control plane for Awesome Zero Platform. It owns platform administration, not product business workflows. Future Vue user clients and Mini Program clients stay separate and may reuse only stable authentication and API contracts.

## Two information densities, one source of truth

Admin modules expose a standard view for routine administrators and a technical view for backend and security engineers. These are presentation modes over the same application services:

```text
Vue standard view ─┐
                   ├─ Admin HTTP API ─ Admin application service ─ platform ports
Vue expert view ───┘                                      ├─ identity
                                                         ├─ authn sessions
                                                         └─ authz plugin
```

The expert view never writes adapter tables directly. Casbin policies are validated and applied through the authorization plugin, which persists through its adapter and refreshes its in-memory enforcer.

## Server packages

- `server/platform/admin` coordinates account, role, resource, session, audit, bootstrap, and policy-administration use cases.
- `server/platform/admin/mysqlstore` owns role metadata, resource catalog, and audit persistence.
- `server/platform/identity` remains the owner of accounts and password credentials.
- `server/platform/authn` exposes a narrow session-administration port.
- `server/platform/authz` exposes a separate `Administrator` port. Request authorization still depends only on `Authorizer`.
- `server/apps/app-api/internal/adminhttp` maps the Admin HTTP contract and enforces authentication plus the current request path and method.

This separation keeps normal request paths independent from expert tooling and keeps Casbin replaceable.

## Authorization views

The standard authorization view manages a resource catalog and role permissions. A resource defines a stable code, module, display name, Casbin-compatible resource pattern, and allowed actions. Saving a role permission produces `p` rules through the plugin.

The expert authorization view exposes engine capabilities, the read-only model, raw `p` and `g` rules, batch validation/replacement, and an Enforce explanation endpoint. Replacement is blocked unless it preserves:

- the `platform_super_admin, /*, .*` wildcard permission;
- at least one `g` membership for `platform_super_admin`.

## Bootstrap

No default account or password is committed. When `APP_ADMIN_BOOTSTRAP_TOKEN` is configured and no super administrator exists, a one-time public bootstrap endpoint can create the first account. The token is compared by SHA-256 digest using constant-time comparison. After bootstrap, remove the environment variable.

## Client structure

`clients/admin-web` is a Vue 3, TypeScript, Vite, Pinia, Vue Router, and Element Plus application. Its HTTP client encapsulates token storage and single-flight refresh. Access and refresh tokens are stored in session storage because the current server returns JSON tokens; this vault can be replaced when refresh tokens move to HttpOnly cookies.

## Safety boundaries

- Backend authorization is authoritative; hidden menus and buttons are usability only.
- Passwords and tokens are never written to audit events.
- Secrets are never returned by configuration diagnostics.
- System resources and the last super administrator cannot be removed.
- Account disable and password reset revoke active Redis sessions.
- Raw policy replacement is validated before persistence and retains the previous in-memory policy if saving fails.


## Role mutation and cache authority (Round 2 repair)

Admin role and resource metadata reads bypass Redis. All deployed role creation, deletion, assignment and expert replacement paths share the existing cross-instance authorization coordination lock. Membership checks use the authoritative policy store. Deletion removes the role's policy and hierarchy references before deleting metadata; metadata failure leaves an empty role and retry is safe. Recreating a missing role clears any legacy orphan rules under the same lock before inserting it. UUID account principals and role names have separate namespaces. Expert policy replacement requires role metadata for non-account principals and grouping targets. These operations are not an atomic cross-module transaction: a failed metadata write may leave a revoked role. No game dependency or new distributed transaction framework is introduced.

## Round 3 role-owner and connection scope

The deployed Casbin Coordinator requires a narrow RoleCatalog implemented by the Admin metadata owner even when Admin HTTP is disabled. It validates canonical role names under the existing shared lock for every grant, membership and raw replacement; UUID account principals remain Identity-owned. Its low-level Engine is private. Explicit removal operations are allowed for legacy orphan cleanup. Admin uses the narrow DeleteRole policy operation for cleanup, rather than reading, filtering and rewriting all rules. Initial account creation still checks its requested roles before committing account data.

MySQL named-lock scopes reserve one physical connection from the existing pool and all synchronous SQL in that scope uses it. Native transactions retain their original boundaries; scoped standalone go-zero statements use short sql.Tx sessions because the pinned sqlx API does not support sql.Conn sessions. Connection acquisition precedes the policy mutex in all database-backed engine operations. This supports MaxOpenConns=1 and lets a holder progress even if all other connections are occupied by waiters. Lock scope contexts must not escape to asynchronous work or unrelated pools. Release failure discards the connection and reports uncertain lock release (earlier durable commits are not rolled back). No extra pool, schema or middleware is introduced.

## Round 5 stored principal compatibility

UUID account subjects use one canonical Identity representation across stored-policy reads, snapshot construction and mutations. Previously accepted UUID spellings represent the same account, so identical logical rules collapse to one, while distinct permissions and memberships for that account are retained. Non-UUID role names remain case-sensitive; grouping targets are role names, not account aliases. Invalid stored rules still fail validation. New raw imports reject duplicate canonical rules.

Reading policies does not modify the database. An unchanged logical mutation remains a no-op; a subsequent successful changed mutation writes canonical rules using the existing versioned policy transaction and confirmation path. No independent migration, schema change or new dependency is introduced. Existing noncanonical data should be reviewed before deployment because previously separate spellings of the same account now resolve consistently to that account. Upgrade authorization replicas together rather than rely on mixed old/new principal semantics. No production data is inspected or changed by the repair.
