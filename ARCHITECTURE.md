# Architecture Overview

This document describes the broker, its standalone ExtProc service, and their trust boundaries.
The [constitution](.specify/memory/constitution.md) and accepted decisions in [the ADR index](#10-architecture-decision-records-adrs) govern changes.
Source links identify the implementation or contract behind each overview.

## 1. Project Structure

| Path | Responsibility |
|---|---|
| [cmd/](cmd/) | Broker and ExtProc executable entry points |
| [internal/domain/](internal/domain/) | Broker domain models and services |
| [internal/ports/](internal/ports/) | Configuration and infrastructure contracts |
| [internal/adapters/](internal/adapters/) | HTTP, storage, encryption, and external-service adapters |
| [internal/app/](internal/app/) | Broker dependency construction |
| [internal/config/](internal/config/) | Broker configuration loading and validation |
| [internal/extproc/](internal/extproc/) | Standalone ExtProc configuration and request processing |
| [web/src/](web/src/) | React pages, hooks, API clients, and shared design system |
| [api/](api/) | End-user and administrative OpenAPI contracts |
| [migrations/](migrations/) | PostgreSQL up and down migrations |
| [tests/](tests/) | Backend, ExtProc, browser, and integration suites |
| [configs/](configs/) and [examples/config/](examples/config/) | Environment configuration and operator examples |
| [build/docker/](build/docker/) | Broker, ExtProc, migration, and development container definitions |
| [charts/agentic-identity-broker/](charts/agentic-identity-broker/) | Broker Helm deployment |
| [infra/cdk/](infra/cdk/) | AWS encryption infrastructure |
| [mocks/](mocks/) | Local OAuth2, CIMD, gateway, and MCP services |
| [scripts/](scripts/) and [justfile](justfile) | Development and verification commands |
| [docs/](docs/) and [assets/docusaurus/](assets/docusaurus/) | Operator documentation and documentation-site tooling |
| [specs/](specs/) and [adrs/](adrs/) | Feature artifacts and architecture decisions |
| [.github/workflows/](.github/workflows/) | CI, security, coverage, and release workflows |

Generated outputs are not source packages. The [build recipes](justfile) produce binaries in `bin/` and the [Vite build](web/vite.config.ts) produces `web/dist/`.
Dependency versions belong to [go.mod](go.mod), [web/package.json](web/package.json), [web/package-lock.json](web/package-lock.json), and [infra/cdk/go.mod](infra/cdk/go.mod).

## 2. High-Level System Diagram

```mermaid
flowchart LR
    Browser[User browser] --> Proxy[Trusted authentication proxy]
    Proxy --> EndUser[Broker end-user server]
    Admin[Administrative client] --> AdminServer[Broker admin server]
    EndUser --> Domain[Broker domain services]
    AdminServer --> Domain
    Domain --> Ports[Ports and adapters]
    Ports --> Postgres[(PostgreSQL)]
    Ports --> Encryption[AWS KMS and DynamoDB]
    Ports --> OAuth[Third-party OAuth2 providers]
    Agent[Agent client] --> Gateway[Gateway]
    Gateway <-->|ExtProc gRPC| ExtProc[Standalone ExtProc]
    ExtProc -->|Token exchange and approval API| EndUser
    Gateway --> Target[Protected service]
```

The diagram shows the trusted-header deployment model, not a universal authentication configuration.
The end-user and administrative listeners have separate routing and authentication configuration.
The deployment must restrict administrative access and prevent clients from forging trusted proxy headers.
Sources: [004-dual-server-isolation.md](adrs/004-dual-server-isolation.md), [end-user routing](internal/adapters/http/routing/enduser.go), [admin routing](internal/adapters/http/routing/admin.go), and [security assurance case](docs/resources/assurance-case.md).

The [builder](internal/app/builder.go) connects broker domain services to their ports and adapters.
The [PostgreSQL adapter](internal/adapters/storage/postgres/) is the broker's only storage adapter in all environments.
See [20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md).
ExtProc has its own process and configuration under accepted [011-extproc-standalone-binary.md](adrs/011-extproc-standalone-binary.md).
Its metadata trust boundary is defined by accepted [036-extproc-metadata-token-exchange-input.md](adrs/036-extproc-metadata-token-exchange-input.md).

## 3. Core Components

### 3.1. Identity Broker Service

The broker manages agent delegation, third-party OAuth2 sessions, token exchange, and tool approvals.
The [end-user contract](api/enduser/openapi.yaml) and [admin contract](api/admin/openapi.yaml) define its HTTP surfaces.
Its Go dependencies and toolchain are declared in [go.mod](go.mod), rather than copied into this overview.

#### 3.1.1. Configuration Subsystem

The [configuration port](internal/ports/config.go) defines broker configuration.
The [loader](internal/config/loader.go) applies defaults, loads environment files and YAML, expands environment references, binds CLI flags, and validates the result.
Explicit environment bindings override YAML. Bound CLI flags have higher precedence.
The loader rejects invalid configuration instead of starting with an unvalidated result.
The [configuration reference](docs/configuration.md) documents supported inputs and environment variables.

Runtime reload is not available: `Loader.Reload` returns an error.
Server, storage, authentication, encryption, and telemetry configuration already exist in the [configuration schema](internal/ports/config.go).
The separate [ExtProc loader](internal/extproc/config/loader.go) owns `EXTPROC_*` configuration, as required by accepted [011-extproc-standalone-binary.md](adrs/011-extproc-standalone-binary.md).
Both loaders use [configutil](internal/configutil/viper.go) to preserve literal dots in map keys. Each service owns its defaults and loading policy.
AWS TLS verification bypass (`encryption.aws_kms.disable_ssl`) requires explicit `GO_ENV=development`. Every other environment, including unset, rejects it before AWS client initialization.

#### 3.1.2. Single Page Application (Consent Frontend)

The frontend manages delegations, third-party sessions, and tool approvals.
It uses React, TypeScript, React Router, Axios, and Tailwind CSS.
Exact dependencies and scripts belong to [web/package.json](web/package.json) and [its lockfile](web/package-lock.json).

**Source map**:

| Source | Responsibility |
|---|---|
| [App.tsx](web/src/App.tsx) | Root router, lazy page imports, error boundary, and toast provider |
| [pages/](web/src/pages/) | Delegation, session, and approval views |
| [components/](web/src/components/) | Application components |
| [design-system/](web/src/design-system/) | Shared components, semantic tokens, and design guidance |
| [hooks/](web/src/hooks/) | Page data and interaction hooks |
| [services/api/](web/src/services/api/) | Typed API calls and response handling |
| [vite.config.ts](web/vite.config.ts) | Development proxy, aliases, and production build |
| [vitest.config.ts](web/vitest.config.ts) | Frontend unit-test configuration |
| [tests/e2e/frontend/](tests/e2e/frontend/) | Ginkgo browser journeys through Playwright |

**Routing and serving**:

The [root-mounted SPA decision](adrs/035-root-mounted-spa.md) replaces the mount and build-path portions of [005-spa-serving-pattern.md](adrs/005-spa-serving-pattern.md).
The broker serves `web/dist` from its working directory.
The [end-user router](internal/adapters/http/routing/enduser.go) reserves `/api`, `/oauth2`, `/.well-known`, and `/health` before the SPA fallback.
It mounts the SPA for browser `GET` and `HEAD` requests.

The [React router](web/src/App.tsx) redirects `/` to `/delegations` with history replacement.
It also serves `/agents/:agentId`, `/sessions`, `/sessions/:service`, `/approvals`, and `/approvals/:id`.
The [API client](web/src/services/api/client.ts) uses the relative base URL `/api` and normalizes error responses.

**Development and build**:

The [Vite configuration](web/vite.config.ts) uses base `/`, output directory `dist`, and Terser minification.
Its development server requests port 3000 but permits a fallback port.
It proxies backend namespaces to `VITE_API_URL`, or `http://localhost:8000` by default, and injects the development principal `dev@example.com`.
This proxy identity is development behavior, not a production authentication control.
The [justfile](justfile) provides `just web-dev`, `just web-build`, `just web-test`, and `just test-e2e-frontend`.

**Security and accessibility**:

The [end-user routing](internal/adapters/http/routing/enduser.go) applies `http.CrossOriginProtection` to consent mutations and browser approval decisions.
These protections do not use the previously documented CSRF cookie and request-token scheme.
Authentication belongs to the configured server middleware, not the React client.

The [constitution, Principle XI](.specify/memory/constitution.md#xi-design-system-compliance--consistency) requires semantic tokens and WCAG 2.1 AA checks in the single light theme.
Component-library selection alone does not prove accessibility compliance.
The [design-system index](web/src/design-system/docs/INDEX.md) routes contributors to component and accessibility guidance.

**Verification**:

Vitest runs through [web/package.json](web/package.json).
Browser acceptance tests already exist in the [frontend suite](tests/e2e/frontend/frontend_suite_test.go).
The [E2E guide](tests/e2e/README.md) distinguishes built-bundle tests from development-server tests.
The [frontend suite instructions](tests/e2e/frontend/AGENTS.md#running-frontend-e2e-tests) document the development-worker and proxy-identity constraints.

Consent selections across OAuth redirects follow [037-consent-selection-oauth-redirect-state.md](adrs/037-consent-selection-oauth-redirect-state.md).
Sources: [AgentGrantDetailPage.tsx](web/src/pages/AgentGrantDetailPage.tsx) and [Feature 008](specs/008-thirdparty-oauth2-sessions/spec.md).

#### 3.1.3. Builder Pattern and Dependency Injection

**Purpose**: Central DI wiring for all application components. All service instantiation happens in `internal/app/builder.go` via the `Builder` struct and `NewBuilder().With*().Build()` pattern.

**OTel Provider Wiring** (Feature 017):

The OTel provider is initialized in `Build()` and follows the app-layer provider pattern documented in [ADR 011](adrs/011-opentelemetry-provider-pattern.md):

```
Build()
  ├── NewProvider(ctx, cfg.Telemetry, logger)    // Initialize TracerProvider, MeterProvider, LoggerProvider
  ├── otel.SetTracerProvider(tp)                  // Register globally for child spans in adapters
  ├── otel.SetMeterProvider(mp)                   // Register globally (otelchi uses this for HTTP metrics)
  └── store shutdown func on App.ShutdownTelemetry
```

**Test Override Pattern** (mirrors `WithEncryption`):

```go
// WithTracerProvider sets a custom TracerProvider for testing.
// When set, this provider is registered as the global provider instead of
// the one created by NewProvider().
func (b *Builder) WithTracerProvider(tp *sdktrace.TracerProvider) *Builder
```

Tests use `bootstrap.NewInMemoryTracerProvider()` to get a `*tracetest.SpanRecorder`-backed provider and inject it via `builder.WithTracerProvider(tp)`.

**Graceful Shutdown Sequence**:

On normal shutdown, both HTTP servers drain. Then the CLI calls `App.Shutdown` with the configured `server.shutdown.timeout`. Startup failures after application construction also call `App.Shutdown`.

```
HTTP servers drain → local/hybrid OAuth2 cleanup stops → ledger retention stops → admitted session refreshes drain → remaining application resources and telemetry shut down → shared upstream transport closes idle connections
```

The builder composes one `App.Shutdown` function. It stops the local/hybrid `SessionCleanup` worker first. If the ledger is enabled, shutdown cancels the retention worker and waits for it to exit. Then `OAuth2SessionService.Close` rejects new submissions and waits for admitted background refreshes within the shutdown deadline. It cancels refresh contexts after the drain or when the deadline expires. Telemetry remains active during this drain, and the shared upstream transport closes idle connections last. Expiry of the deadline can still interrupt a provider call after refresh-token rotation.

**Token exchange diagnostic boundary**:

Domain errors expose immutable, typed, credential-free diagnostics. Telemetry excludes wrapped causes and sensitive request data. Recovery URLs remain in direct protocol responses, not telemetry. ExtProc derives its own diagnostics without importing broker domain packages. The [token-exchange reference](docs/reference/token-exchange.md#diagnostic-attributes) defines attribute values and classification rules.

**Service-specific session recovery ([044-service-specific-session-recovery-url](adrs/044-service-specific-session-recovery-url.md))**: A resolved third-party service and configured `PublicURL` determine the RFC 8693 `error_uri`. For missing, expired, scope-deficient, provider-rejected, or identity-mismatched sessions, it is `<public URL>/api/third-party/{serviceId}/oauth2/authorize?redirect_uri=<url.QueryEscape(<public URL>/sessions/<identifier>)>`, where `<identifier>` is the current canonical ID or the UUID ([20261106-141214-service-session-recovery-return](adrs/20261106-141214-service-session-recovery-return.md) supersedes the generic `/sessions` return). The browser GET starts third-party OAuth with PKCE; the handler validates the return URI against the configured public origin, and the callback returns to that service page. Recoverable errors after service resolution also carry the service's Virtual Service Scope as `scope`. The broker never constructs this link from a caller-provided origin or service ID. Third-party grant errors still link to `/agents/{agent-id}`; non-recoverable errors have no link. The broker's `/oauth2/token` sends no `WWW-Authenticate` for any exchange; human-category local impersonation consent denials return `400 invalid_grant` with the consent `error_uri` ([20261120-145501-human-impersonation-consent-status](adrs/20261120-145501-human-impersonation-consent-status.md)). ExtProc forwards a broker-provided URI unchanged in its existing 403 challenge and URL-elicitation body.

#### 3.1.4. End-to-End Testing Architecture

The E2E suites exercise backend HTTP contracts, ExtProc processing, and browser journeys.
Accepted [007-e2e-testing-with-ginkgo](adrs/007-e2e-testing-with-ginkgo.md) defines the Ginkgo acceptance-test pattern.
[20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md) replaces its database setup.
[20261210-160625-embedded-postgres-test-servers](adrs/20261210-160625-embedded-postgres-test-servers.md) starts PostgreSQL for Go tests as an embedded server, not a container.
The [constitution, Principle XIII](.specify/memory/constitution.md#xiii-end-to-end-acceptance-testing--spec-traceability) requires traceability from acceptance scenarios to complete journeys.

The [bootstrap](tests/e2e/bootstrap/) wraps production construction and server routing.
The backend HTTP and browser suites each share one embedded PostgreSQL server across Ginkgo workers.
The storage factory clones an isolated database per test from the migrated template and drops the clone during cleanup.
Each [test server](tests/e2e/bootstrap/test_server.go) exposes one base URL and serves either end-user or admin routes.
Tests that need both route types require separate end-user and admin `TestServer` instances.
The [frontend suite](tests/e2e/frontend/frontend_suite_test.go) adds Playwright browser setup.
Fixtures and helpers belong to [tests/e2e/fixtures/](tests/e2e/fixtures/) and [tests/e2e/helpers/](tests/e2e/helpers/).

The [justfile](justfile) defines the maintained commands:

| Command | Scope |
|---|---|
| `just test` | Fast Go/package tests, excluding E2E and integration suites |
| `just test-e2e-backend` | Backend functional E2E, after a frontend build, on embedded PostgreSQL |
| `just test-e2e-docker` | Agentgateway policy E2E; requires Docker |
| `just test-e2e-extproc` | ExtProc E2E |
| `just test-e2e-frontend` | Browser E2E against the built frontend, on embedded PostgreSQL |
| `just test-e2e` | Backend, Docker-tagged backend, ExtProc, and browser E2E; the agentgateway scenarios require Docker |
| `just test-e2e-performance` | Separate performance-labelled measurement |
| `just test-integration` | Default self-contained integration suites |
| `just test-integration-postgres` | Tagged suites that need only embedded PostgreSQL |
| `just test-integration-infra` | Tagged suites that also need Docker for the AWS emulator |
| `just test-integration-all` | All integration layers |
| `just postgres-prefetch` | Download embedded PostgreSQL into the local cache. The recipes above that start PostgreSQL run it first |

Current test totals and timings come from each run, not a historical scenario count.
The [E2E guide](tests/e2e/README.md) and [storage integration guide](tests/integration/storage/README.md) document harness boundaries and prerequisites.

#### 3.1.5. Tool Approval Domain

**Purpose**: Human-in-the-loop authorization for agent tool calls. When an AI agent attempts to invoke a tool that requires human-in-the-loop authorization, the system creates a pending approval record, presents it to the user, and blocks the tool call until the user approves or denies it.

**Domain Model**:
- **ToolApproval**: Aggregate root representing an approval record with lifecycle status (pending → approved/denied), persistence scope (once/session/permanent), consumption tracking, and an exact server-derived tool matcher with editable parameter constraints.
- **ApprovalService**: Core business logic (`internal/domain/approval/service.go`) — create, get, approve, deny, consume, list permanent, revoke, sync state. Enforces principal-matching, expiry checks, rate limiting, idempotency, and server-owned exact tool coverage.
- **Permanent denial**: Blocks the exact tool for one principal-agent pair until revocation, independent of arguments and session. PostgreSQL clears parameter constraints. ExtProc enforces existing denials with constrained parameters as tool-wide blocks, ahead of approved records.

**API Endpoints** (8 routes on end-user server):
```
POST   /api/approvals              # Create pending (ExtProc → Broker)
GET    /api/approvals              # Long-poll sync (ExtProc polling)
GET    /api/approvals/permanent    # List permanent (Consent UI)
GET    /api/approvals/{id}         # Get detail (Approval UI)
POST   /api/approvals/{id}/approve # Approve with persistence choice
POST   /api/approvals/{id}/deny    # Deny (optional permanent)
POST   /api/approvals/{id}/consume # Consume once-use approval
POST   /api/approvals/{id}/revoke  # Revoke permanent approval
```

**Storage**: PostgreSQL stores tool approvals and sync state in tables from migrations `008` and `009`. The arguments column uses `JSONB`.

**Rate Limiting**: Per (principal, agent) pair using `golang.org/x/time/rate` token bucket. Configured via `approvals.rate_limit.max_pending_per_pair` and `approvals.rate_limit.max_requests_per_minute`.

**Approval creation reads**: A narrow lookup by `(principal, agent_id, tool_name, arguments_hash)` lets existing pending approvals bypass rate limits before insertion. The service rechecks expiry after retrieval so an approval that expires during the lookup is not reused. The partial unique index and repository upsert remain the final concurrent deduplication guard. The separate pair-wide pending count enforces `max_pending_per_pair`; the index cannot replace it.

**Trace Context**: `POST /api/approvals` accepts an optional W3C `traceparent` header. The broker persists the validated remote context so later browser lifecycle spans can link to the originating tool call.

#### 3.1.6. Long-Poll Sync with PostgreSQL LISTEN/NOTIFY

**Purpose**: Enable real-time approval state synchronization between ExtProc gateway instances and the broker without polling overhead.

**Architecture** (see [ADR 014](adrs/014-long-poll-listen-notify.md)):

- **Long-Poll HTTP**: `GET /api/approvals` blocks using `select{}` on change channel, timeout timer, or client disconnect. Uses `If-None-Match` / `ETag` with monotonic version counter.
- **ApprovalSyncBroadcaster**: In-process fan-out with configurable coalesce window (default 1s). Subscribers register buffered channels; broadcast wakes all subscribers after coalesce delay.
- **ApprovalSyncSubscriber**: One goroutine per broker instance holds a dedicated `pgx.Conn` for `LISTEN approval_sync`. On notification receipt, triggers broadcaster.
- **Cross-Instance**: PostgreSQL `NOTIFY approval_sync` issued in the same transaction as `approval_sync_state.version` increment. All broker instances receive the notification and wake their local long-poll connections.
- **ExtProc snapshot ordering**: The cache retains the highest version from global and principal-filtered reads, including empty snapshots. Older responses cannot replace decisions or extend global freshness. Principal-filtered reads leave the global polling ETag unchanged.

**Components**:
```
internal/domain/approval/sync_broadcaster.go      # Subscribe/Unsubscribe/Broadcast with coalesce
internal/domain/approval/rate_limiter.go          # Per-pair token bucket rate limiting
internal/adapters/storage/postgres/
    approval_sync_subscriber.go                   # pgx LISTEN goroutine with reconnect
```

#### 3.1.4. Public API Documentation

**Purpose**: Comprehensive OpenAPI 3.0.3 documentation of all HTTP APIs exposed by the Identity Broker service.

**Architecture**: Dual-port HTTP server with clear separation between end-user and administrative APIs.

**API Specifications**:

- **[api/enduser/openapi.yaml](api/enduser/openapi.yaml)** - End-user server (Port 8000)
  - Canonical OpenAPI documentation for all end-user facing APIs
  - Endpoints: Health check, user info, consent management (agent delegations, service grants), and, whenever token exchange is configured, the AuthZEN delegation PDP (`GET /.well-known/authzen-configuration`, `POST /access/v1/evaluation`; [ADR 048](adrs/048-authzen-delegation-pip.md))
  - Authentication: Reverse-proxy pre-authentication (plain principal header or configured JWT) + session-based. AuthZEN discovery is public. Access Evaluation uses no browser session: the gateway sends a bearer client assertion and a signed subject JWT in the request body
  - Response envelope: Consistent `{"data": ...}` structure for resource endpoints
  - Error handling: Standardized error response format with code and message

- **[api/admin/openapi.yaml](api/admin/openapi.yaml)** - Admin server (Port 14000)
  - Canonical OpenAPI documentation for all administrative APIs
  - Admin API 4.4.0 endpoints: Health check, agent CRUD/reconciliation (including account links), agent self-grant (PUT/GET/DELETE), service CRUD, service-account CRUD/status, and operator-triggered session sweep
  - Authentication: Reverse-proxy pre-authentication (plain principal header or configured JWT); admin access controlled upstream
  - Security emphasis: Client secrets always redacted in responses (SR-003); service-account credentials never returned, only a credential summary
  - Referential integrity: 409 Conflict responses when deleting services with active grants or with service accounts
  - OAuth2 support: Service metadata for OIDC discovery

**Key Features**:

- **OpenAPI 3.0.3 Compliant**: Specifications follow OpenAPI 3.0.3 standard for interoperability
- **Zalando Guidelines Compliant**: APIs follow Zalando RESTful API and Event Guidelines (<https://opensource.zalando.com/restful-api-guidelines/>)
- **Pre-Implementation Design**: All APIs designed and documented before implementation (Constitution Principle X)
- **Examples Included**: Realistic examples for all endpoints covering success and error cases
- **User-Confirmed**: API specifications confirmed with users/stakeholders before implementation (Constitution Principle IV & X)

**Dual-Port Architecture**:

```
End-User Server (Port 8000):
  ├── GET /health
  ├── GET /api/me
  └── /api/consent/*
      ├── GET /agents
      ├── GET /agent/{agent-id}
      ├── POST /agent/{agent-id}/grants

Admin Server (Port 14000):
  ├── GET /health
  ├── /api/agents/*
  │   ├── POST / (create)
  │   ├── PUT /?external_id={value} (create/update/no-op)
  │   ├── GET / (list)
  │   ├── GET /{id}
  │   ├── PUT /{id}
  │   ├── DELETE /{id}
  │   └── PUT/GET/DELETE /{id}/self-grant (admin-only Agent Grant)
  ├── /api/services/*
  │   ├── POST / (create)
  │   ├── GET / (list)
  │   ├── GET /{id}
  │   ├── PUT /{id}
  │   └── DELETE /{id}
  └── POST /api/sessions/sweep (synchronous operator-triggered sweep)
```

**Admin browser boundary**: All admin `/api` routes validate the request Host
against the required `server.admin.public_url` authority before CORS handling.
Hostname comparison is case-insensitive, default HTTP/HTTPS ports are equivalent,
and forwarded Host headers are ignored. This blocks DNS-rebinding requests,
including same-origin reads. Reverse proxies must preserve the public Host.
Go's `http.CrossOriginProtection` rejects cross-origin mutations without trusted
origin exceptions. POST, PUT, and PATCH require `application/json` even without
a body; any other request carrying a body also requires JSON. Host/cross-origin
rejections return 403; media-type rejections return 415. `/health` is excluded.

**Agent external-ID reconciliation (feature 055, ADR 047)**:
A non-nil External ID is valid UTF-8 with 1–255 Unicode code points and no NUL,
and identifies at most one Agent by exact, case-sensitive
comparison; nil is allowed on any number of agents. UUIDs remain stable relationship keys, while
canonical IDs and client IDs retain their separate existing rules. Collection
`PUT /api/agents?external_id={value}` selects only by external ID, creates with `201` and a
UUID-addressed relative `Location`, or returns `200` on update/no-op. The domain applies one shared update-candidate policy
for ID-addressed updates and reconcile, validates permission-set service coverage (FR-019) on
every write path, and compares the effective definition before
writing; a replay preserves timestamps and emits no mutation audit. Client URIs are compared as a
set and presented byte-sorted on a copy. All Admin Agent responses keep whole-second UTC
RFC 3339 timestamps. Reconcile creation sets both stored times to the same current UTC instant;
a real update preserves CreatedAt and assigns current UTC time to UpdatedAt, as existing writes
do. Two changes within one second may display the same updated_at; it is not an ETag or a
concurrent revision guarantee. No-op preserves exact stored times without a write.

PostgreSQL enforces external-ID uniqueness with a partial unique index. Reconcile adds one indexed read to a normal write.
A no-op only reads. `GetByExternalID` returns one Agent or not-found. Any create conflict
triggers one reread for a lost create race, and an agent deleted before its update is created once;
different concurrent definitions remain last-writer-wins with coherent, atomic writes. Invalid selectors fail
closed. The new route inherits the existing admin proxy, Host, cross-origin and JSON boundaries.
Migration `047` uses atomic, bounded NOWAIT locking on the low-cardinality administrative registry,
blocks on duplicate/empty values without changing rows, and preserves UUIDs/grants through rollback.
See [ADR 047](adrs/047-unique-agent-external-id-reconcile.md) and the
[upgrade runbook](docs/operations/agent-external-id-uniqueness.md).

**Agent Grants and Account Links (issue #472)**:
`consent.AgentGrantService` owns one Agent Grant per target Agent in the existing consent
context. The admin handler parses input, resolves selection references and maps errors;
the service resolves the target through read-only `AgentGrantAgentReader`, owns unknown-agent,
duplicate-selection and future-expiry checks, and re-reads the resolved UUID under the lock.
The principal is fixed to the target UUID with agent kind, never the authenticated operator.
`agents.Service` owns account-link validation and atomic definition/link replacement on create,
update and External ID reconciliation. Omitted/null links clear the map; links survive grant
revocation. The account UUID must belong to its service. Account deletion uses
`ServiceAccountLinkChecker.IsLinked`, backed by `ServiceAccountLinkRepository` and the composite
`RESTRICT` FK, returning `409`/`ErrServiceAccountLinked` while linked, even without a grant.
This changes only account-delete link wording, not credential-source, cryptographic or
permit/result bindings.

Grant selections reuse `capability.AgentGrantSelection` and `EffectiveForAgent`. Mandatory
sets/capabilities are filled, optional membership must be explicit, and every selected set must
be nonempty. Saved capability IDs are an upper bound, not a dynamic all-capabilities selection.
Every replacement validates current inputs before detecting an order-independent membership/
expiry no-op, preserving saved arrays, response bytes, timestamps and revision. Responses use
saved UUIDs and expiry only, regardless of canonical preferences or referenced-name changes.
The optional `If-Match` is an incarnation-safe strong ETag over `(GrantID, Version)`. Save is
insert-only on observed absence or compares both revision components; unconditional races
re-read/revalidate up to three attempts, then return `412`, never silently upsert a new incarnation.

Every capability-model writer's locked checks use the **storage-backed `capability.Resolver`**:
agent create/update/reconciliation, permission-set writes, capability-group update/delete
validation and human/self-grant writes. Builder supplies `storage.Capabilities()`, not the
TTL-cached capability service, and current agents/sets are read from storage under
`CapabilityModelWriteLock`. Missing definitions fail closed before deriving views. Shared
declared-set/mandatory-set checks live in `capability/rules.go`; Agent Grant mandatory filling
precedes them, while omitted human mandatory selections retain their existing error.
Ordinary read/runtime consumers retain TTL caches. Human consent retains pre-lock session/
provider checks and bounded rechecking if fresh locked definitions differ; provider calls never
hold this lock.

`capability.ServiceView` over selected effective entries supplies mandatory-capability service
links and the uncapped union of scopes for advisory ceiling feedback. A mandatory Agent
ServiceRequirement alone adds no required link; optional granted capabilities may use unlinked
services. One `ServiceAccountCeilingReader.GetCeilings` SELECT reads all linked account IDs,
service IDs, kinds and ceilings in a common database snapshot, without credentials. Unsupported
kinds fail even for empty/unused scope sets. Current `jwt_bearer` containment is literal.
Ceiling updates take no capability lock and can tighten after this snapshot; this is neither
serializable grant/account commit coordination nor permanent authorization (and does not fix
#688's lock-session-loss gap). Otherwise-valid declaration, link, ceiling and scope changes are
not blocked merely because a saved grant becomes stale. No provider traffic or decryption
occurs in Agent Grant/link management.

The `AgentGrantService` dependency allow-list is closed: `AgentGrantRepository`, read-only
`AgentGrantAgentReader.Get/GetByCanonicalID`, the storage-backed permission-set lookup used by
`consent.Service.WithWriteLock`, storage-backed `capability.Resolver` (`CapabilityRepository.GetByIDs`),
`ServiceAccountCeilingReader`, `CapabilityModelWriteLock`, clock and logger only. It applies to
constructors/options, fields and service-owned helpers, including interface method sets.
Mutable `AgentRepository`, storage factories, human revokers, retained consent/approval/OAuth2
services, ledger publishers and unrestricted callbacks/interfaces are forbidden. Reviews check the
allow-list; the executable
[same-text isolation inventory](internal/adapters/storage/postgres/principal_kind_test.go)
enforces the principal-kind separation.

The principal-state boundary remains:

- Grants, third-party sessions, locked refresh and foreground/background refresh coalescing are
  kind-qualified. The only agent-kind session writer is `oauth2session.ServiceAccountSessionService`
  (Agent-Subject Token Exchange, below); refresh selects human sessions only.
- Local refresh-token sessions and issuance/rotation/revocation ports, authorization codes and
  sealed authorization continuations remain kind-less human-only state; Agent Grant CRUD
  invokes none of them.
- Approval CRUD/query/sync, pair rate limits, broadcasts, ExtProc approval cache/snapshot keys,
  remain human-only; subject-token approval authentication still rejects detected agent subjects.
  Permits, the permit cache and exchange-result identity carry agent subjects under their own
  binding (Subject Category, agent, scopes, Grant Revision).
- Principal-filtered ledger visibility and request principal/profile context remain human-only.
  Agent Grant audits are post-commit operational records, not owner-visible typed ledger events;
  the actor stays the operator, and no owner `principal` attribute is added.
- Capability, permission-set, service and key resolver caches use object IDs/URIs, not owner
  principals. A facility opened to agents extends this allow-list and inventory with
  kind-qualified storage, lookups, mutations, revocation, caches and wire identity where
  applicable, or tests a continuing prohibition.

**Request-time enforcement (D5)**: The agent-subject branch of token exchange and the
delegation check authorizes only the intersection of saved explicit membership, current
`EffectiveForAgent` eligibility, current links and current account ceilings, with expiry and
current mandatory conditions satisfied. Any mismatch, missing link, unsupported kind or
ceiling failure denies the requested access until repair: it never trims stale selections,
auto-fills newly mandatory capabilities or adds access from current declarations. Runtime
scope authority remains `servicescope.Cover`, including agent caps, never the uncapped
write-time projection. Human User Delegation keeps its human-kind path unchanged.
Self-Agent Issuance under `045-agent-subject-impersonation` remains independent and consumes
no Agent Grant ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md); Agent-Subject Token Exchange, below).

These boundaries follow [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md).
A1, D1–D5 and ADR1 were approved by mjungsbluth on 2026-12-11 in
[comment 7635141751](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7635141751).
The frozen proposal wording in the feature spec/plan does not defer the approved D5 obligation.

**Admin session sweep**: The builder wires `SessionSweepHandler` through `SessionSweepService` and the focused `UserSessionExpiryRepository`. `POST /api/sessions/sweep` runs synchronously on port 14000. The broker has no scheduler or distributed sweep lock. An external schedule calls this route, either the optional chart-managed CronJob (`sessionSweep.*`) or another operator job. The recommended path goes through the authenticated admin proxy, which supplies the operator principal. The chart CronJob only transports the request with operator-supplied headers, header files, or TLS client files; it adds no identity model. The request must carry the configured admin Host and `application/json` content type.

The optional `lookahead_duration` accepts a positive ISO 8601 duration in days, hours, minutes, or seconds. `dry_run` previews classifications without provider calls or writes. `page_size` accepts 1 through 1000. Omitted values use configuration defaults. Invalid JSON or unknown fields return 400. A missing operator principal or repository failure returns 500. A completed sweep returns 200 counts even when all candidates fail. The count invariant is `refreshed + skipped + failed = total_evaluated`.

Only this route clears the admin HTTP write deadline. The external caller controls the overall timeout. The sweep checks request cancellation between candidates. An admitted refresh uses its own bounded context to finish token persistence. The handler logs the operator in its aggregate audit; per-session refresh logs identify each session owner separately. See [the session-sweep runbook](docs/operations/session-sweep.md) for scheduling and recovery.

**Usage**:

- Import specifications into Swagger UI, Redoc, or other OpenAPI tooling
- Generate API client libraries for multiple languages via OpenAPI generators
- Validate API implementation compliance against documented spec
- Reference for integration testing and contract validation

#### 3.1.4.1. OAuth2 Server Modes (`proxy`, `local`, `hybrid`)

**Mode Selection**: The broker operates in one of three mutually exclusive modes, configured via `oauth2_authorization_server.mode`:

| Mode | Value | Behavior |
|------|-------|----------|
| Proxy (default) | `proxy` | Forwards authorization and token requests to an upstream authorization server. The broker still serves RFC 8414 metadata and a broker-hosted JWKS endpoint that republishes the upstream public keys. |
| Local | `local` | Acts as a standalone OAuth2 authorization server, minting its own JWT access tokens signed with managed asymmetric keys. Metadata and JWKS expose only broker-managed local keys. |
| Hybrid | `hybrid` | Combines proxy and local issuance. The builder wires both strategy sets at startup and dispatches per request based on the resolved agent `ClientType`. Metadata and JWKS expose the broker-hosted verification surface for both local and upstream tokens. |

**Published issuer and PDP**: Local and hybrid modes use the configured local issuer for RFC 8414 endpoints and broker-issued JWTs. AuthZEN uses `server.enduser.public_url` for its PDP, independent of the local issuer. Compose sets the local issuer to `http://localhost:3000` for loopback OAuth2 clients and keeps the container-reachable PDP at `http://aib.localhost:3000` ([20261125-155107-compose-local-oauth-issuer](adrs/20261125-155107-compose-local-oauth-issuer.md)). Production deployments use HTTPS for both identifiers.

**Proxy service-scope validation (Feature 055)**: Before upstream refresh, `oauth2.TokenOutcomeService`
uses the existing `TokenGrantResolution.AgentID` and shared `servicescope.Resolver` to check
broker-prefixed syntax, current service existence and eligibility. Invalid scopes return
`400 invalid_scope`; lookup failure returns `500 server_error`, without an upstream call.
Ordinary-only requests add no I/O. Valid scopes are stripped; session usability/grant coverage are
not checked and upstream response/rotation are unchanged. [ADR 20261107-143056-virtual-service-scopes-revision-1](adrs/20261107-143056-virtual-service-scopes-revision-1.md)
records this boundary and the known `.`/`..` canonical-ID limitation deferred to issue #446.

**Local service-scope refresh (Feature 055)**: Authorization checks every Virtual Service Scope before
a code is issued; afterwards a granted virtual scope is an ordinary granted scope string and nothing
else is persisted. A local refresh narrows only the new access token: the successor refresh token
keeps the original scope (RFC 6749 §6). Before rotation, `oauth2server.Provider` refuses widening and
re-resolves and evaluates only the virtual scopes the request's `scope` parameter names. A refresh
that names none performs no service check, because token exchange checks the service on every use.

**Strategy Pattern**: Handler behavior is fixed at startup by injected strategies rather than runtime mode checks:

- `OAuth2AuthorizeHandler` always exists; the builder injects `proxyProceedStrategy`, `localProceedStrategy`, or `hybridProceedStrategy` based on the selected mode.
- `OAuth2TokenHandler` always exists; the builder injects `proxyTokenGrantStrategy`, `localGrantStrategy`, or `hybridTokenGrantStrategy` based on the selected mode.
- When local issuance is part of the active mode (`local` or `hybrid`), the local strategies are backed by `internal/domain/oauth2server.Provider`, which contains all fosite-specific authorization-server logic.

**Client secret hashing**: Each confidential client authentication and credential generation runs one Argon2id hash, which allocates 64 MiB. The builder creates one `Argon2Hasher` for the token endpoint and the credential service, so they share one limit of `local.client_secret_hashing.max_concurrent` hashes (default 2). Further requests wait for a free slot and stop waiting when the request ends. This bounds peak memory. Throughput depends on CPU, not on this limit.

**Authorization code expiry**: Locally issued codes expire after 60 seconds. PostgreSQL repository lookups exclude expired records. `FositeStorage` checks the stored expiry before replay handling and hydrates the caller's session for `RandomCodeStrategy` to check again. Expired codes return `invalid_grant` without replay revocation. Unexpired, previously used codes retain replay protection.

**Authorization-code exchange reads**: The provider authenticates the client once and passes it through the request context to fosite's storage handler. Each code-session hydration still reads the code and checks its original client ID and agent ID; invalidation retains its atomic single-use update. No authorization-code record is cached across validation steps, so replay and expiry checks observe current state.

**OAuth2 record retention**: In local and hybrid modes, the builder starts `SessionCleanup` after successful application construction. It deletes expired authorization codes, PKCE sessions, and refresh-token sessions at startup and every minute. A repository error does not stop the remaining deletions or future sweeps. Application shutdown cancels the worker and waits for its current operation to finish. Expiry enforcement does not depend on cleanup success.

**Third-party session maintenance**: In every OAuth2 server mode, the builder creates `OAuth2SessionService`, its bounded background refresh pool, and the admin sweep handler. This work is separate from local/hybrid `SessionCleanup`. The broker does not start a session-sweep timer; the chart can render a CronJob that calls the sweep. When `token_refresh.health_metrics.enabled` is true, the builder also registers `SessionHealthMetrics` and unregisters it during shutdown before telemetry stops.

**Continuing consent for local refresh (Feature 049)**: Initial refresh issuance binds the active grant ID to the existing refresh row. Before rotation, Fosite storage verifies continuing consent and the grant identity. Legacy rows use UTC creation-time comparison for one rotation. Consent denial revokes the request chain and returns the existing `invalid_grant` response. Infrastructure errors leave the token unchanged.

If targeted revocation wins after the consent lookup, the provider returns canonical `invalid_grant` after Fosite rolls back rotation. A rollback error remains `server_error`.

Successor persistence uses `RefreshTokenSessionRepository.CreateSuccessor`. PostgreSQL requires the existing rotation transaction and retains its agent lock through successor insertion.

PostgreSQL rotation locks the agent `FOR KEY SHARE` before refresh rows. Targeted revocation locks the agent `FOR UPDATE` before one update of unused rows. Grant deletion, expired renewal, and credential deletion invoke targeted revocation. Grant and credential repositories do not join this transaction, so a revocation error cannot undo deletion. Old binaries retain their consent-check and lock-order deployment limits. Existing access tokens remain valid until `token_ttl` expires.

After grant deletion commits, consent emits one `consent.grant.revoked` event from the deleted grant snapshot. If refresh cleanup fails, consent adds `refresh_cleanup=failed` to the same event and returns the cleanup error. Successful refresh cleanup logs retain the request context. Migration 036 resets `lock_timeout` after both schema changes so later migrations do not inherit its five-second limit.

**Type Containment**: All [fosite](https://github.com/ory/fosite) OAuth2 server types are contained in `internal/domain/oauth2server/`. This package encapsulates the OAuth2 authorization server domain logic (authorization code storage, client authentication, token signing) and **never leaks fosite types** into ports, adapters/http, or app packages.

**Import Rules**:

- `internal/domain/oauth2server/` may import `internal/ports/` and `internal/domain/` packages.
- `internal/domain/oauth2server/` production code must **never** import adapter packages, and neither production code nor tests may import `internal/app/` or adapter packages. `depguard` enforces this boundary; [`internal/AGENTS.md`](internal/AGENTS.md#testing-conventions) records the scoped test exceptions of other domain packages.
- No other package in the codebase may import fosite types directly — all interaction flows through `oauth2server` domain interfaces. `depguard` enforces this rule.

**Public protocol endpoints** (served on the End-User server in all modes):

```
End-User Server (Port 8000):
  ├── GET  /.well-known/oauth-authorization-server                    (RFC 8414 discovery)
  ├── GET  /.well-known/oauth-client/{service-id}                     (anonymous CIMD metadata)
  ├── GET  /.well-known/oauth-client/{service-id}/jwks.json           (anonymous CIMD verification keys)
  ├── GET  /oauth2/jwks.json                                          (broker token-verification surface)
  ├── GET  /oauth2/authorize                                          (proxy, local, or hybrid proceed path)
  └── POST /oauth2/token                                              (proxy, local, hybrid, and token-exchange flows)
```

**Public JWK trust surfaces**: `/oauth2/jwks.json` publishes only mode-appropriate `token_signing` and upstream verification sources. It never publishes CIMD client-authentication keys. `/.well-known/oauth-client/{service-id}/jwks.json` publishes only public ES256 keys from `cimd_client_authentication` for a CIMD confidential service. A CIMD public service receives the uniform JSON `404` from that route, even if keys exist for other services. Neither JWK Set publishes unrelated keys, private material, or secrets.

**Upstream JWKS bootstrap policy**: In `proxy` and `hybrid` modes the upstream JWKS remains required by the public `/oauth2/jwks.json` publisher and multi-agent upstream-token verification. The builder resolves upstream OAuth2 metadata at startup for those surfaces, so proxy/hybrid mode does not start with an unknown upstream verifier configuration. If that metadata discovery fails, startup fails. RFC 8693 client-assertion validation instead uses the dedicated `token_exchange.client_assertion.issuer_uri` trust anchor: it defaults to the proxy upstream in `proxy` and `hybrid` modes and works independently in `proxy`, `local`, and `hybrid` modes. A configured anchor without an explicit `jwks_uri` is discovered at startup; discovery or verifier initialization failure prevents startup. An explicit `jwks_uri` supports IdPs without discovery. After startup, upstream JWKS refresh failures return HTTP 503 from `/oauth2/jwks.json`, and client-assertion or other verification-dependent flows fail closed until their required JWKS source recovers.

**Multi-issuer JWT validation**: Token exchange fetches the role-specific JWKS and verifies the signature once per credential, then applies issuer, audience, and time-claim validation for each permitted issuer. The client assertion retains its separate trust anchor; a failed signature never yields claims for authorization.

**Trust-anchor key sources (Feature 052, [ADR 040](adrs/040-trust-anchor-local-key-sets.md))**: Each trust anchor (the client-assertion anchor, every impersonation trusted issuer, and JWT pre-authentication on each of the end-user and admin servers) accepts at most one explicit Key Set Source: `jwks_uri` (remote), `jwks` (inline), or `jwks_file` (file). The sources are mutually exclusive with no precedence, and more than one fails startup. The domain package `internal/domain/trustanchor/` resolves the source before any discovery or adapter creation. A local source performs no discovery and no outbound request. A trust anchor with no explicit source keeps its existing behavior, including discovery and ADR 029 upstream reuse. A local key set is used only by the trust anchor that declares it. It is never published at `/oauth2/jwks.json` and never validates subject tokens. Impersonation entries share an adapter only when every source attribute matches. The ADR 029 self-trust check applies to every source.

**Resolution order for one trust anchor**: The builder rejects conflicting sources, refresh bounds with `jwks`, and `verification: none` with any key source. For `jwks_file`, it requires an absolute path, a configured Trust Directory, and a path inside that directory. It then selects the one declared source, or the existing discovery behavior when none is declared. A failed local source never falls back to discovery or to another source.

**Local key set validation**: `trustanchor.ParseLocalKeySet` applies the Local Key Set rules to inline and file documents. It rejects documents over 1 MiB, non-JWK-Set documents, empty sets, symmetric keys, private key material, algorithms outside the approved asymmetric set, missing or empty `kid` values, and duplicate `kid` values. A present `alg` must be approved; absent `alg` is allowed. Missing or empty `kid` reports `missing_kid` with `key at index <zero-based index> requires a non-empty kid`. An unapproved `alg` on a key without `kid` reports `unapproved_algorithm` first, using its index. Errors never quote document content. Remote JWKS acceptance and verifier configuration remain unchanged. `jwks.StaticAdapter` serves an inline set and is always healthy. `jwks.FileAdapter` serves a file set. Both implement `ports.JWKSPort`, so token exchange and impersonation validation do not change.

**Trust directory**: `security.trust_material_dir` has no default and is required by any `jwks_file`. At startup the broker resolves it with symbolic links and opens it once with `os.Root`. On startup and on every re-read, the cleaned `jwks_file` path must lie under the cleaned directory. The broker opens the relative name through the root, so a path that leaves the directory through `..` or a symbolic link is refused. The regular-file check and the read use the same file descriptor. Absolute symbolic links inside the directory are rejected; relative links (Kubernetes Secret, ConfigMap, and projected volumes) are accepted.

**File re-read and staleness**: A `FileAdapter` re-reads its file every `jwks_min_refresh` in a background goroutine. A valid re-read replaces the whole set. A failed re-read keeps the last valid set and reports degraded health. After `jwks_max_refresh` has elapsed since the last successful read, the trust anchor fails closed until a valid re-read succeeds. The file minimum defaults to 15 minutes. If the file maximum is unset or below the minimum, it defaults to `max(3 × jwks_min_refresh, 1 hour)`; an explicit maximum at least as large as the minimum is honored. Remote and implicit sources retain `max(jwks_min_refresh, 1 hour)`. JWT pre-authentication uses fixed 5- and 15-minute bounds. Inline sets never reload.

**Key-file health**: `GET /health` on the end-user server reports the optional component `trust_anchor_key_files` (`healthy` or `degraded`) when at least one trust anchor uses `jwks_file`, in any OAuth2 mode. It is `degraded` when the latest re-read of any key-set file failed, including after the staleness window. It merges with `upstream_jwks` and never changes the HTTP status or the top-level `status`. Inline sets never contribute. The admin server's `/health` is unchanged.

**Local issuance admin endpoints** (served only when local issuance is active: `local` or `hybrid`):

```
Admin Server (Port 14000):
  ├── /api/agents/{id}/client-credentials/*
  │   ├── POST   /                (generate broker-issued credentials)
  │   ├── GET    /                (get credential metadata)
  │   └── DELETE /                (revoke credentials)
  └── /api/oauth2-server/signing-keys/*
      ├── POST   /                (add signing key)
      ├── GET    /                (list active keys)
      ├── PUT    /{kid}/current   (promote key to current)
      └── DELETE /{kid}           (remove key)
```

**CIMD key administrative endpoints** (served in `proxy`, `local`, and `hybrid` modes):

```
Admin Server (Port 14000):
  └── /api/cimd-client-keys
      ├── POST   /                (generate an ES256 CIMD key)
      ├── GET    /                (list active CIMD keys)
      ├── PUT    /{kid}/current   (promote a CIMD key)
      └── DELETE /{kid}           (remove a non-signing CIMD key)
```

These routes use the existing administrative authentication boundary. They operate only on the `cimd_client_authentication` domain. Token-signing key routes remain unavailable in `proxy` mode.

#### 3.1.4.2. Request Security Context Propagation (Feature 033)

**Purpose**: Capture one immutable, request-scoped security context at the broker perimeter and propagate it through handlers, services, repositories, and audit logs without per-endpoint metadata plumbing.

**Scope**:

- Applies to both HTTP servers and to the ExtProc gRPC perimeter by log-semantics parity.
- Adds **no new endpoints** and **no request/response body schema changes**. The only HTTP contract change is the additive global W3C `traceresponse` response header.
- Adds **no persisted entities**, **no database schema changes**, and **no files under `migrations/`**.
- Backend-only feature: no files under `web/` or `tests/e2e/frontend/` are in scope.

**HTTP middleware ordering** (outermost → innermost):

1. `RecoveryMiddleware`
2. `TraceContextNormalizationMiddleware`
3. `otelchi` span middleware
4. `OptionalPrincipalMiddleware`
5. `SecurityContextMiddleware`
6. `LoggingMiddleware`
7. `ContextRecoveryMiddleware`
8. Route setup and handlers

This ordering is intentional. `TraceContextNormalizationMiddleware` collapses duplicate `traceparent` headers to the first value the configured propagator accepts, so `otelchi` can reuse the first valid inbound trace identifier instead of falling back to a fresh trace. `otelchi` then establishes the authoritative request trace before security-context capture. `OptionalPrincipalMiddleware` resolves the ordinary authenticated principal. `SecurityContextMiddleware` then builds the request-scoped forensic value object and writes the additive `traceresponse` header unless disabled by configuration. `LoggingMiddleware` and the inner recovery layer run after finalization so their records can carry the resolved `trace_id`, `actor`, and optional `calling_peer`.

**Trace correlation contract**:

- `SecurityContext.TraceID` is the single authority for request correlation.
- When a valid span exists, `SecurityContext.TraceID` equals the span trace ID.
- When tracing is disabled or no valid span exists, the broker mints a `crypto/rand` fallback trace ID.
- The global `traceresponse` header uses W3C form `00-<trace-id>-<child-id>-<flags>`, and its `<trace-id>` field matches the `trace_id` written to logs for that request.
- The response header is additive and non-breaking; it is enabled by default and suppressed only via `request_context.trace.response_enabled: false`.

**Token-exchange effective perimeter**:

`SecurityContextMiddleware` finalizes the `SecurityContext` immediately for ordinary HTTP requests, but defers every `POST /oauth2/token`: it cannot read `grant_type` to distinguish a delegated exchange from an ordinary grant without consuming the one-shot request body, so it installs a capture holder and leaves finalization to the request's effective perimeter:

- **Non-RFC 8693 grants** (`client_credentials`, `authorization_code`) finalize in `OAuth2TokenHandler` at the `/oauth2/token` seam, before the grant handler runs, so its context-aware `oauth2_server.token.issued` audit logs already carry `Actor` and `TraceID`. These requests have no distinct calling peer.
- **Delegated RFC 8693 token exchange** finalizes at the post-validation token-exchange seam (`tokenexchange.Exchange`), the only seam with a distinct authenticated peer. There the broker finalizes the immutable `SecurityContext` exactly once from the previously captured transport metadata, the validated subject-token principal as `Actor`, and `client_assertion.sub` as `CallingPeer`. Finalization precedes the privileged-client authorization decision, so a denied exchange whose tokens validated still carries `Actor`/`CallingPeer` on the failure audit path.

- **AuthZEN Access Evaluation** (`POST /access/v1/evaluation`, [ADR 048](adrs/048-authzen-delegation-pip.md)) also receives a deferred capture holder. The shared `tokenexchange.GrantResolver` finalizes the verified subject-token principal as `Actor` and the client-assertion subject as `CallingPeer` before the selected caller-policy decision, so permits and caller-policy denials carry both. Decode and missing-assertion failures finalize the request-principal or anonymous fallback through `FinalizeRequestSecurityContext` before the handler's audit event. A client assertion without a non-blank `sub` is rejected with 401 at client validation, before finalization, and uses the same fallback. The route's `FinalizedIdentityAuditMiddleware` logs the finalized `Actor`, so it agrees with the handler's audit event. Ordinary requests and `/oauth2/token` are unchanged.

A last-resort net in `LoggingMiddleware` finalizes any still-open holder after the handler returns, so perimeter access logs and early-error `/oauth2/token` responses still carry a finalized context. `CallingPeer` is omitted when unavailable or when it resolves to the same identity as `Actor`.

**Security and performance constraints**:

- **SR-001 / FR-011**: capture is always enabled; operators may only tune trusted-proxy behavior and response-header emission.
- **SR-002 / FR-003**: trace IDs reuse the distributed-tracing identifier when present and otherwise use a `crypto/rand` fallback.
- **SR-003 / FR-009**: the feature is fail-open for observability but does not change fail-closed authentication and authorization behavior.
- **SR-004 / FR-006**: security-relevant logs carry `trace_id`, `actor`, and optional `calling_peer`.
- **Session-service identity (NFR-001)**: The context handler adds request `actor` and optional `calling_peer` when present. On a sweep, `actor` is the operator, not the session owner. Per-session refresh logs include the owner `principal`; the aggregate audit records `operator_principal` without an owner.
- **SR-005 / FR-012**: credentials, cookies, authorization codes, and query strings are not copied into the security context or its logs.
- **Principal policy**: the Principal Policy Handler in `internal/adapters/telemetry` renders every principal in a log record. The broker chain is context handler → principal policy handler → sink fan-out; ExtProc wraps its stdout/OTel fan-out the same way, so every sink receives the same output. `SecurityContext.Actor` is an `id.Principal`.
- **SR-006 / FR-010**: forwarding headers are ignored unless trusted proxy mode is explicitly enabled; when enabled, the broker treats the right-most configured forwarded-header entry as authoritative.
- **Log-forging protection**: access and recovery middleware escape line-break characters and literal backslashes in logged methods, paths, client addresses, and panic messages. Escapes preserve distinct values for CR, LF, vertical tab, form feed, NEL, and Unicode line and paragraph separators. Ordinary values use an unchanged, allocation-free fast path. Requests and diagnostic stack traces remain unchanged.
- **SC-008**: the design budget is under 1 ms median per-request overhead with no additional heap allocations beyond one context value and one response header on the hot path.

#### 3.1.5. Encryption Vault for OAuth Tokens (Feature 012)

**Purpose**: Secure at-rest encryption of OAuth2 tokens using envelope encryption with AWS Encryption SDK, protecting tokens from unauthorized access while maintaining developer transparency.

**Architecture**: Port-adapter pattern implementing EncryptionPort interface with AWS KMS hierarchical keyring (production) and environment variable KEK injection (development).

**Core Components**:

- **EncryptionPort** (internal/ports/encryption.go): Domain interface defining Encrypt/Decrypt methods with encryption context parameter
- **AWSAdapter** (internal/adapters/encryption/aws/): AWS Encryption SDK implementation with:
  - Envelope encryption: DEK-per-token with KEK wrapping
  - Context binding: Service isolation via encryption context AAD
  - Support for AWS KMS ARN (production) and ${ENV_VAR} (development)
  - Memory protection via AWS SDK baseline
  - Hierarchical keyring with DynamoDB branch key caching (production)

**Encryption Model**:

```
Token Encryption Flow:
  1. Generate fresh DEK (Data Encryption Key) for this token
  2. Encrypt token plaintext with DEK using AESGCMSIV
  3. Bind encryption context (service_id) to DEK encryption as AAD
  4. Wrap DEK with KEK (from AWS KMS or environment)
  5. Bind same encryption context to KEK wrapping as AAD
  6. Return serialized envelope: [wrapped_DEK || ciphertext || auth_tag]

Token Decryption Flow:
  1. Extract wrapped DEK, ciphertext, auth_tag from envelope
  2. Provide encryption context (service_id) to decoder
  3. Unwrap DEK with KEK, verifying context matches (context mismatch = fail-closed)
  4. Decrypt ciphertext with DEK, verifying auth tag
  5. Verify context at both DEK and KEK layers
  6. Return plaintext token or error
```

**KEK Storage Mechanisms**:

1. **Production (AWS KMS backend)**:
   - KEK reference via AWS KMS customer-managed key ARN
   - Hierarchical keyring uses DynamoDB for branch key caching
   - Reduces KMS API calls while maintaining security
   - Configuration: `encryption.aws_kms.key_arn: "arn:aws:kms:region:account:key/key-id"`
   - No plaintext KEK in application memory (AWS SDK handles)

2. **Development (Memory backend)**:
   - KEK provided as base64-encoded AES-256 key (typically from environment variable)
   - Raw AES keyring (no AWS KMS dependency)
   - Configuration: `encryption.memory.raw_key: "${IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY}"`
   - Environment variable interpolation allows flexible key injection

Exactly one backend must be configured: `encryption.aws_kms` or `encryption.memory`.

**Service Integration**:

- **OAuth2SessionService**: Transparently encrypts tokens on CreateSession, decrypts on retrieval
- **UserSessionRepository**: Stores EncryptedAccessToken and EncryptedRefreshToken as BYTEA columns
- **Listing reads**: Consent delegations and session/consent requirements batch-load existing agents and providers by ID; missing records are omitted. Batch provider reads decrypt static confidential secrets and leave public and CIMD confidential providers unchanged. Consent connection status uses a narrow active-service-ID query instead of loading encrypted tokens per requirement. User-visible session summaries include expired sessions and derive refresh-token presence in PostgreSQL without selecting token ciphertext. PostgreSQL session repository reads and writes use configured read/write timeouts; refresh's row-lock transaction retains separate bounded acquisition and query phases.
- **Refresh concurrency**: Automatic refresh coalesces calls per `(principal_kind, principal, service_id)` (currently explicit human kind) with in-process `singleflight`. The session service loads provider metadata, without decrypting the client secret, before `UserSessionRefreshRepository.WithLockedSession`. It decrypts a stored client secret only inside that operation, after the locked session passes its invalidation, rejection, due and binding checks, and records the `service.thirdparty.secret_decrypted` audit after the operation ends. Under that operation, background, on-demand, and sweep refreshes re-read the current session and check whether it is still due. On-demand and background refreshes read the clock after they get the lock. The sweep keeps its fixed start threshold. PostgreSQL holds a row lock through the provider exchange and commits encrypted, rotated tokens before it releases the lock. The operation updates an existing row only, so deletion cannot recreate a session. Across replicas, a second refresh waits for the lock and skips its provider call if the first refresh renewed the token. Database acquisition, reads, and writes have separate configured timeouts.
- **Proactive refresh**: If token exchange serves a valid access token within `token_refresh.lookahead_duration`, it submits refresh work without waiting. A token with no expiry is never due. Each replica deduplicates in-flight submissions before acquiring a nonblocking pool slot. A full pool drops new work while the exchange still returns the valid token. Under the session lock, background work renews only the access token that its request observed. If the locked row holds a different encrypted access token, another request renewed it: that token is renewed only once it has expired, so it is not renewed twice while valid. A request never releases an expired token from a shared refresh: when the returned token expired after the refresh's locked check, the request evaluates the session once more, which renews it. If that token also expires before release, the request fails with the retryable `refreshed_token_expired` detail, not `session_changed`, because the session generation did not change. Expired tokens retain the synchronous on-demand path.
- **Refresh-token retention and rotation**: For a successful `grant_type=refresh_token` response, the broker follows [RFC 6749 §6](https://www.rfc-editor.org/rfc/rfc6749#section-6). If `refresh_token` is absent, it stores the new access token and retains the existing refresh token. If a new refresh token is present, it replaces the stored token and clears any recorded rejection. Omission does not imply revocation or extend the refresh token's lifetime.
- **Authorization-code reconnects**: This broker policy applies only to a new `grant_type=authorization_code` exchange, not a refresh-token grant. Reconnects replace both credentials under the refresh lock. If the response omits `refresh_token`, the broker accepts the new access token and clears the stored refresh token and any recorded rejection. This prevents combining credentials from different upstream accounts. The connection requires login again after the new access token expires. A subsequent reconnect with a new refresh token restores automatic refresh.
- **Callback precedence**: Authorize seals the observed session ID and private callback generation into JWE state. Initial callbacks use `CreateIfAbsent`, not the general-purpose upsert. Reconnects compare the sealed baseline under the refresh lock and advance `callback_id` only when replacing credentials. The first committed callback from a shared baseline wins; a later deliberate reconnect can replace it. Refresh preserves this generation, and a reconnect cannot recreate a deleted session. Migration `038` adds `callback_id` with an empty default for existing sessions. Session IDs and initiation timestamps retain their existing meaning.
- **Refresh rejection and reauthentication**: The broker never predicts a refresh token's lifetime. `UserSession.RefreshRejectedAt` records an observed HTTP 4xx `invalid_grant` (except 429) from the provider. It uses the legacy `refresh_token_expires_at` column, but the broker does not expose it as an expiry ([046-observed-refresh-token-rejection](adrs/046-observed-refresh-token-rejection.md)). `CanRefresh` is a stored refresh token without a recorded rejection or a Client-ID Invalidation. The domain owns `RequiresReauthentication`: a recorded rejection, a Client-ID Invalidation, or an expired access token without a stored refresh token. A recorded rejection or a Client-ID Invalidation blocks token issuance even if the stored access token is valid. A Client-ID Invalidation also blocks refresh and is checked first, before any decryption ([20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)). Both exclude the session from background and sweep refresh. PostgreSQL uses this rule for consent connection status and active-session queries. The session API exposes the result as `requires_reauthentication`, with `is_expired` as a deprecated alias. A successful reconnect or a rotated refresh token clears the rejection. Only a successful reconnect clears a Client-ID Invalidation, and a revert of the client ID does not.
- **Refresh retries and metadata**: Refresh retries complete HTTP 5xx and 429 error responses and pre-send dial failures, with at most three attempts. Backoff delays are 1s and 2s; `Retry-After` values above 10 seconds, including numeric overflow, stop retries. Dial retries require no sent request headers, including across redirects. Incomplete response bodies, timeouts, and ambiguous post-send failures are not retried. A lost response can lose a provider rotation; stored credentials remain unchanged, and a later provider rejection can require login. Retry waits retain the row lock and database connection within the bounded refresh context. Refresh accepts numeric or numeric-string `expires_in` and commits explicit token type and scope with the credentials. Omitted scope retains the stored scope; explicit empty scope clears it. Scope parsing uses the provider flavor's separator.
- **Refresh cancellation and audit**: Automatic refresh uses a bounded operation context that covers the upstream HTTP timeout and storage work. Caller cancellation stops that caller's wait without aborting a shared refresh that may already have rotated the provider token. Success audit events follow committed session persistence.
- **Session sweep**: `SessionSweepService` reads due sessions in bounded keyset pages through `UserSessionExpiryRepository`. It fixes one threshold at sweep start and orders rows by access-token expiry, then UUID. A `SessionExpiryCursor` stores the last raw row's pair. A per-invocation ID set prevents a row whose expiry moves forward from receiving a second outcome. This set uses O(unique candidates) memory; the page buffer remains bounded by `page_size`. A real sweep re-checks the current session under `WithLockedSession`. For a listed row with no usable refresh token, a read-only locked recheck skips deleted or already-renewed rows. It reports a still-unrefreshable row as failed without fetching provider credentials. If the user reauthorized after listing, the sweep releases the read-only lock and follows the normal locked refresh path. A terminal row can fail on every invocation until the user reauthorizes or ends the session. Normal refreshes commit encrypted new tokens or report per-session failures. A repository failure aborts the sweep. A dry run classifies listed snapshots without a row lock, provider call, or write.
- **Refresh configuration**: `token_refresh.lookahead_duration` defaults to `5m` and must be positive. `token_refresh.background_workers` defaults to 10 and accepts 1 through 20. This limit applies only to background work, not distinct on-demand sessions or concurrent sweeps. `token_refresh.sweep.default_page_size` defaults to 100 and accepts 1 through 1000. `token_refresh.health_metrics.enabled` defaults to `true`, and `token_refresh.health_metrics.query_timeout` defaults to `5s` and must be positive. Keep the lookahead shorter than the provider access-token lifetime to prevent a refresh attempt on every exchange.
- **Locked-session capacity**: The PostgreSQL adapter admits at most 20 `WithLockedSession` operations across all repository instances that share its 25-connection pool. Background, on-demand, sweep, and reconnect operations share this limit. Excess operations wait before acquiring a database connection. Admission and connection acquisition share the `storage.timeouts.write` budget and respect earlier caller cancellation. The slot remains occupied through commit or rollback and connection release. This leaves five pool connections outside locked-session work, even during provider outages. Other request traffic can still consume those connections.
- **Session telemetry and privacy**: The context handler preserves request `trace_id`, `actor`, and optional `calling_peer`. Per-session refresh success, failure, and saturation logs include the session owner's `principal`, session ID, and service ID without token material. `session.oauth2.sweep_aborted` and the aggregate sweep audit have no session owner; the audit uses `operator_principal`. `SessionTokensRefreshed` emits `session.oauth2.token_refreshed` only after commit, with `triggered_by` set to `on-demand`, `background`, or `sweep`. A background refresh starts a new root span linked to the triggering request span, not a child of that request.
- **Session metrics**: OpenTelemetry `Int64Counter` instruments `oauth2session.proactive_refresh.triggered`, `oauth2session.proactive_refresh.dropped`, and `oauth2session.proactive_refresh.failed` use `triggered_by=background`. Instruments `oauth2session.sweep.refreshed`, `oauth2session.sweep.skipped`, and `oauth2session.sweep.failed` use `triggered_by=sweep`. The triggered, refreshed, and failed counters also carry `service_id`, and both failed counters carry the failure's `failure_detail`. The skipped and dropped counters carry only `triggered_by`. `service_id` on the counters and the gauge is the service's canonical ID when one is set, otherwise its UUID. The counters look the canonical ID up once per service and sweep run, and once per background refresh in the worker, which therefore records the triggered counter. The gauge looks it up once per export cycle for the services in its snapshot. A failed lookup falls back to the UUID. A deduplicated or closed submission and a dry-run result do not increment these counters. No counter uses principal or session ID as an attribute. The sweep handler records `oauth2session.sweep.duration`, a histogram attributed by `outcome` and `dry_run`, next to its audit event; a request without an operator principal records nothing. The `oauth2session.sessions` observable gauge, attributed by `service_id`, `expiry`, and `refreshable`, comes from one `UserSessionHealthRepository.CountSessionsByExpiry` query per export cycle. The domain classifies each group into a Session Health State and zero-fills all eight `(expiry, refreshable)` combinations per service. A failed query exports no points for that cycle and logs a WARN with the storage error kind.
- **Session-expiry index**: Migration `037` creates the B-tree index `idx_user_sessions_access_token_expires_at` on `user_sessions(access_token_expires_at, id)` with `CREATE INDEX CONCURRENTLY`. The key order matches the expiry-then-UUID sweep cursor. DOWN uses `DROP INDEX CONCURRENTLY`. The separate migration image invokes `golang-migrate` directly. Both SQL files retain `-- migrate:no-transaction` as an informational comment, not an enforced directive. [ADR 039](adrs/039-concurrent-session-expiry-index.md) accepts this named non-atomic exception with direct execution. No preflight checks the SQL pair: a missing DOWN can go unnoticed until after UP. A failed build can leave an invalid index and a dirty `schema_migrations` version. Recovery inspects `pg_index.indisvalid`, both ordered keys, and the migration version before any change. After stopping competing migration Jobs, operators drop only a confirmed invalid index with schema-qualified `DROP INDEX CONCURRENTLY` outside a transaction. They use `migrate force 36` or `migrate force 37` only after reviewing actual schema state. Force changes metadata, not the index. See [the runbook](docs/operations/session-sweep.md).
- **Upstream provider HTTP**: The builder shares one transport cloned from Go's defaults across session refresh, authorization-code exchange, proxied token grants, and JWKS fetches. It allows 100 idle connections per host. The configured upstream timeout and optional OTel transport apply to these calls. After background workers stop, app shutdown closes the shared transport's idle connections.
- **Upstream response limits and retries**: The OAuth2 library already limits code-exchange responses to 1 MiB. The broker also rejects JWKS, refresh, and buffered proxy responses over 1 MiB. Unverified proxied responses stream unchanged. Authorization-code exchange and refresh retry transient failures, but not permanent OAuth errors.
- **ThirdpartyOAuth2ProviderService** (`internal/domain/thirdparty/`): Exclusively owns encryption and decryption of stored confidential provider `client_secret` values via the `Secret` value object. Filesystem, public, and CIMD services use an absent secret. No other layer touches `EncryptionPort` for provider secrets.
- **ServiceAccountService** (`internal/domain/thirdparty/service_account_service.go`): Owns the Service Account workflow of a third-party service ([20261125-154231-service-accounts-stored-jwt](adrs/20261125-154231-service-accounts-stored-jwt.md)). It checks a `signed_jwt` credential for form only with `jwx` (no verification), encrypts the format-discriminated credential document under the owning service's `service_id` context, derives status on read from the stated expiry, detects no-op updates, enforces the optional version precondition and `ServiceAccountLinkChecker.IsLinked` on delete (`409`/`ErrServiceAccountLinked` while any Agent links the account, backed by PostgreSQL `RESTRICT`), and writes one `service.service_account.*` audit record per committed write. It never decrypts in this release. `admin.ServiceAccountsHandler` parses input and maps results. The PostgreSQL adapter implements `ports.ServiceAccountRepository`. `ThirdpartyOAuth2ProviderService.Delete` refuses a service that holds service accounts.
- Protected-resource resolution leaves stored confidential secrets encrypted and filesystem/public/CIMD secrets absent. Token exchange uses only the provider ID and display name. Refresh retrieves the service through `ThirdpartyOAuth2ProviderService.Get()` and selects operation credentials in the session domain. Successful stored-secret decryption is logged at Info with structured fields.
- No manual encryption steps required in calling code - encryption is transparent

**Implemented credential sources and operation boundaries (`051-oauth2-secret-file-overrides`, unreleased)**:

**Approval, 2026-10-08**: The user explicitly selected “Accept ADR 038” and “Major contract bump to 2.0.0”. [ADR 041](adrs/041-oauth2-client-secret-file-overrides.md) is Accepted. Source selection, file acquisition, identity checks, and both-store persistence are implemented. Historical design approval and semantic-red evidence remain in the [quickstart](specs/051-oauth2-secret-file-overrides/quickstart.md#status-and-prerequisites). This feature is unreleased. No registry publication or live deployment occurred.

The registered service owns `credential_source: stored | filesystem`. Creation omission selects stored. Update omission preserves the source without changing unrelated PUT semantics. Stored mode ignores bindings. Public clients, CIMD confidential clients, and Google-flavor services reject filesystem selection and retain existing behavior without file access.

Filesystem mode requires a canonical ID and rejects either supplied inline credential field, including null or empty input. The service stores no file client ID or secret placeholder and uses `NewAbsentSecret()`. Administrative, consent, and session metadata operations never resolve files. Filesystem administrative responses omit both inline credentials and expose no paths or internal transition evidence.

**Administrative API approval and versioning (`051-oauth2-secret-file-overrides`)**:

Published release `v0.1.81` contains Admin API `1.0.0`. Its `Service` response requires `client_id`, so filesystem omission is a breaking contract change. Admin API `2.0.0` replaces that contract on the existing `/api/services` and `/api/services/{service-id}` routes. No versioned route, compatibility endpoint, shim, or alias is introduced. The OpenAPI contract version is separate from the broker release tag.

The approved contract appears in [`api/admin/openapi.yaml`](api/admin/openapi.yaml). OpenAPI 3.0 `oneOf`, `required`, and `not` schemas define the source-specific request and response shapes. List, get, create, and update responses always report the source. Stored responses always include the stored client ID and preserve applicable `REDACTED` secret output. Filesystem responses forbid both inline fields, including null values or a synthetic redaction placeholder.

Creation omission selects stored. Update omission preserves the current source. Explicit null, unknown selectors, and filesystem inline-field presence are invalid. Filesystem mode requires a valid canonical ID and rejects public, CIMD confidential, and Google-flavor services. Administrative inputs cannot supply credential-file paths or internal transition evidence.

PUT remains a full replacement with existing documented omission exceptions. Source transitions update the source, credentials, and irreversible transition evidence atomically. The reverse transition requires both explicit non-empty inline credentials, never imported file values. Existing error envelopes, ETags, protected-resource preconditions, methods, endpoints, and unrelated validation remain unchanged. End-user API and operational error contracts remain unchanged.

**Admin API 3.2.0** adds stored secret retention to manual service replacements under [20261202-083036-service-put-keeps-stored-client-secret](adrs/20261202-083036-service-put-keeps-stored-client-secret.md). The domain keeps the ciphertext only for eligible static confidential services with the same client ID, issuer, and resolved token endpoint. It writes that ciphertext with the version from the same read. Omission, null, and empty input request retention. A non-empty secret, including the literal `REDACTED`, retains its existing write behavior.

An OpenAPI request cannot inspect the previous service record. The domain enforces omitted-source updates, the resulting canonical ID, and stricter reverse-transition credentials against that record. Repository administrative consumers use the source-aware contract. External consumers must migrate as documented in the [Admin API 2.0.0 migration guide](docs/guides/manage-agents-and-services.md#migrate-administrative-consumers-to-admin-api-200). The Admin API version does not announce a broker release.

The relationships and ownership are:

| Concept | Owner and relationship |
|---|---|
| Credential source | The existing service model defines the source. `ThirdpartyOAuth2ProviderService` validates source changes and owns stored-secret encryption. |
| Transition evidence | The service owns internal `credential_source_transitioned`. Both stores persist it atomically with source and credential changes. |
| Filesystem credential binding | Operator configuration maps an exact, case-sensitive canonical ID to two absolute paths. Builder injects the immutable snapshot. A binding never selects a source. |
| Operation credentials | `OAuth2SessionService` selects required values through one shared path. `ports.CredentialFileReader` separates file I/O from domain rules. |
| Established Client ID | Every service kind records its Established Client ID on `UserSession.UpstreamClientID`: the client ID that the successful code exchange used. The JWE authorization context seals the full ID for shared-secret services and a SHA-256 digest for the other kinds. The session domain compares it before code exchange and refresh, and checks Client-ID Invalidation before token release ([20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)). |
| Credential-source error | The domain model owns the safe category. The file adapter translates OS errors. The session domain supplies binding and identity errors. |

The four operation boundaries are:

| Boundary | Filesystem action | Eligible stored action and identity rule |
|---|---|---|
| Authorization initiation | Call `ReadClientID(path string) (string, error)` once. Never access the secret path. | Select the stored client ID without file access. Both modes seal their effective identity in the existing JWE. |
| Code exchange | Call `ReadPair(clientIDPath, clientSecretPath string) (clientID, clientSecret string, err error)` once per broker-owned exchange attempt. | Select stored credentials without file access. Both modes compare the selected ID with the sealed initiating ID before provider authentication. |
| Token refresh | Call `ReadClientID` once and compare it with the Established Client ID before the refresh-token check; a difference or a missing identity persists a Client-ID Invalidation. Then call `ReadPair` once per logical refresh operation; safe HTTP retries reuse the validated pair. | Select stored credentials without file access. Both modes compare the selected ID with the established session ID before provider authentication. |
| Token release | Call `ReadClientID` once before any decryption. A read failure releases nothing and writes nothing. A difference or a missing Established Client ID persists a Client-ID Invalidation on that session. Never access the secret path. | No file access. A derived Client-ID Invalidation (Client Identity Epoch and change history) stops release before any decryption. |

`ReadPair` opens both current targets before either bounded read. After both reads, it revalidates both configured paths against their open descriptors with `os.SameFile`. A changed target produces `generation_changed`, no partial pair, and no acquisition retry. Both descriptors close before return on every path. The reader follows current symlink targets, rejects non-regular files without blocking, and enforces 65,536 bytes per file before whitespace removal. It trims surrounding whitespace and rejects empty results.

Pair coherence requires complete publication through fresh immutable targets. Providers never modify published targets or reuse retired targets during acquisition. Publication after validation can leave an in-flight operation using its validated pair. Later acquisitions use current targets. Identity checks and provider validity still apply. Credentials, descriptors, and last-known values never persist across operations.

New eligible authorizations in both modes capture `OAuth2StateTokenClaims.UpstreamClientID` as `upstream_client_id,omitempty`. Public, Google-flavor, and CIMD authorizations seal only the fixed-size digest `upstream_client_id_hash`, so long public client IDs stay within the state limit. Successful exchange records the client ID that it used as `UserSession.UpstreamClientID` for every kind, with the service's Client Identity Epoch ([20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)). Both stores preserve nullable session `upstream_client_id`, including locked refresh copies. Public session JSON excludes the field. File secrets and paths never persist. Client identity is not encryption AAD.

The internal transition marker starts false on creation and legacy backfill. An actual source change atomically sets it true with credential removal or replacement. It never resets. No-op selections and metadata updates preserve it. Source transitions never rewrite established identities. Mismatches stop before provider authentication and require a new connection. Matching identities can continue, subject to provider validity. An Admin update that changes the effective stored client ID, including a `filesystem` → `stored` transition, records a Client Identity Epoch change. From its commit on, sessions with another or no Established Client ID are client-ID invalidated. A `stored` → `filesystem` transition records nothing; detection at use then also invalidates sessions without an Established Client ID.

Legacy missing identity remains usable only for stored services whose transition marker is false. Filesystem mode or a prior transition produces `identity_missing`, including after returning to stored. The broker never infers legacy identity from current credentials. Excluded flows remain unchanged.

Missing bindings and unusable required files fail closed without stored or last-known fallback. Source errors remain distinct from provider rejection and retain existing generic client-facing responses. Credential-free events identify service UUID, operation, outcome, and a closed reason. Successful selection does not prove provider acceptance.

RFC 8693 distinguishes identity association failures from credential-file availability failures. Missing or mismatched required identities use `credential_identity_changed` and `reauth_required`. They return `invalid_grant` with the service-specific third-party authorization `error_uri` before provider authentication (ADR 044). Other source failures retain `credential_source_unavailable`, `infrastructure_error`, and no recovery URI. Provider-rejection audits occur once per operation, only for HTTP 401 or 4xx `invalid_client`/`unauthorized_client`, never 429/5xx.

Both stores preserve existing indexes, version checks, and atomic updates. PostgreSQL constraints represent absent filesystem credentials as SQL NULL. Existing migration 040 backfills stored/false service state and leaves legacy session identities NULL. Its guarded DOWN refuses filesystem rows, retained transition evidence, and other incompatible records. Compatible DOWN discards non-secret session identity associations.

Stored-secret encryption remains domain-owned. Session-token AAD remains exactly `service_id`. Public PKCE, confidential auth-style negotiation, CIMD trust domains, provider retry policy, refresh locking, and singleflight remain unchanged.

**Secret Value Object** (`internal/domain/model/secret.go`):

The `Secret` value object enforces encryption safety at the type level for provider credentials:

```
Create flow:
  Handler → ThirdpartyOAuth2ProviderEntity{Secret: NewPlaintextSecret(req.ClientSecret)}
  ThirdpartyOAuth2ProviderService.Create():
    → Secret.GetPlaintext() → encrypt via EncryptionPort → NewEncryptedSecret(ciphertext)
    → repo.Create(entity)  ← entity.Secret is now encrypted; plaintext is gone
  Repository adapter:
    → Secret.GetCiphertext() → store as BYTEA  ← fails if not encrypted first

Retrieval flow:
  Repository adapter → NewEncryptedSecret(row.SecretCiphertext)
  ThirdpartyOAuth2ProviderService.Get():
    → Secret.GetCiphertext() → decrypt via EncryptionPort → NewPlaintextSecret(plaintext)
    → return entity  ← plaintext available to caller only through service boundary
  Public service flow:
  Handler → ThirdpartyOAuth2ProviderEntity{Secret: NewAbsentSecret()}
  ThirdpartyOAuth2ProviderService.Create():
    → skip client-secret encryption → repo.Create(entity)  ← no credential is stored
  Repository adapter → NewAbsentSecret() when the stored credential is absent
  ThirdpartyOAuth2ProviderService.Get():
    → return entity  ← no credential is decrypted
```

**Mandatory Encryption**: Encryption is required in all environments. Builder returns a startup error if no encryption configuration is provided — there is no NoOp fallback. This is enforced in `internal/app/builder.go`.

**Security Properties**:

- **Context Binding**: Service-level isolation - tokens encrypted for service A cannot be used for service B (context verification at DEK and KEK layers)
- **Fail-Closed**: No plaintext fallback on encryption/decryption failure (errors propagate)
- **Authenticated Encryption**: AESGCMSIV provides both confidentiality and authenticity
- **Fresh DEK Per Token**: Unique DEK for each token prevents cross-token analysis
- **Audit Logging**: All operations logged with error_kind, service_id, and operation type

**Performance**:

- Local encryption/decryption: <5ms per operation
- AWS KMS operations: 50-200ms (depends on KMS latency + DynamoDB branch key caching)
- Session operations: <100ms typical (includes token encryption overhead)
- Branch key cache improves production performance by reducing KMS calls

**Testing**:

- E2E tests (24 scenarios) covering all acceptance criteria from spec
- Unit tests for adapter error handling, context verification, DEK uniqueness
- Integration tests with a LocalStack-compatible AWS emulator for KMS and real PostgreSQL storage
- Integration tests that cover KEK rotation and token decryption

**Encryption Architecture Pattern**:

The project follows **Domain Service Encryption** for all sensitive data encryption. This pattern maintains hexagonal architecture purity by placing encryption logic in the domain service layer rather than the storage adapter layer.

**Standard Pattern**:

- Encryption logic resides in domain service layer (business concern)
- Repository stores opaque encrypted bytes (infrastructure concern)
- Clean hexagonal architecture boundaries
- No encryption dependencies in storage adapters

**Data Flow**:

```
Service Layer (OAuth2SessionService):
  ↓ Encrypts tokens with EncryptionPort
  ↓ Creates domain entity with encrypted bytes
Repository Layer (UserSessionRepository):
  ↓ Stores encrypted bytes as BYTEA (opaque)
  ↓ Returns encrypted bytes on retrieval
Service Layer (OAuth2SessionService):
  ↓ Decrypts tokens with EncryptionPort
  ↓ Returns plaintext to caller
```

**Example Implementations**: UserSessionRepository + OAuth2SessionService (tokens); ThirdpartyOAuth2ProviderRepository + ThirdpartyOAuth2ProviderService (provider client_secret via `Secret` VO)

**See Also**:

- ADR 009: Envelope Encryption Design (cryptographic approach)
- ADR 012: Encryption Layer Separation (architectural pattern)

#### 3.1.x. Client ID Metadata Document (CIMD) Subsystem

**Purpose**: Allow AI agents to identify themselves via a publicly resolvable HTTPS URL as `client_id`. The broker fetches a JSON document from that URL, validates it, and presents its metadata on the consent screen. Enabled via `oauth2_authorization_server.cimd.enabled`.

**New Port**: `internal/ports/cimd.go` defines `CIMDFetcher` (outbound, infrastructure-side) and `ClientResolver` (strategy interface injected into `OAuth2AuthorizationService`).

**New Domain Packages**: `internal/domain/oauth2/cimd/` contains the document, cache, and CIMD service. `internal/domain/netpolicy/` contains the blocked-address policy shared by outbound security clients. `internal/domain/urivalidation/` validates CIMD client URLs and matches registered URI patterns.

**Authorization Flow with URL-based `client_id`**:

```
OAuth2 /authorize request
  ↓ ClientResolver.ResolveClient(client_id)
  ↓  ├─ URL detected → AgentClientResolver (cimdService != nil)
  ↓  │    ↓ Validate URL (scheme, path, no credentials, no dot-segments, no wildcard, no literal or encoded path separators)
  ↓  │    ↓ AgentRepository.GetByClientURI → exact URI, then whole-segment URI pattern
  ↓  │    ↓ CIMDService.Resolve(url, agent)
  ↓  │         ↓ Cache hit? → use cached document
  ↓  │         ↓ Cache miss → CIMDFetcher.Fetch (SSRF blocklist enforced at dial time)
  ↓  │         ↓ Validate: client_id match, redirect_uris present and permitted (FR-004a), auth_method safe
  ↓  │         ↓ Agent allowlist: every private-use redirect_uri must be in Agent.redirect_uris (hit or miss)
  ↓  │         ↓ Cache store on miss with HTTP-header-derived TTL (clamped to operator bounds)
  ↓  │    ↓ Return ClientResolution{Agent, CIMDDocument}

  ↓  └─ UUID detected → AgentClientResolver (opaque path, cimdService may be nil)
  ↓ HandleAuthorization: ALL agent modes create a JWE session token (cimd_metadata nil for non-CIMD)
  ↓ Redirect to consent with ?session_token= (JWE seals agent_id, principal, original_url, TTL)
  ↓ Consent handler decrypts and validates session token (expiry, principal, agent ID binding)
  ↓ User grants → grants endpoint consumes session → authorization code redirect
```

**CIMD Client URI Resolution**: `AgentRepository.GetByClientURI` looks for an exact URI before it evaluates patterns. A pattern uses `*` as a complete path segment. It matches one non-empty segment. The broker rejects literal `\`, encoded `/`, and encoded `\` in paths before matching. If patterns on different Agents match, the resolver logs the event. It then returns `invalid_client`.

**Security Properties**: SSRF blocked at TCP-connect time (TOCTOU-safe). The fetcher rejects non-global IP addresses, known private and special-purpose ranges, and IPv6 translation/tunnel prefixes that can reach IPv4 destinations. Authorization context never relays through browser URL as plain params (JWE session_token seals context server-side, SR-013/SR-014). All agent modes (local, proxy, CIMD) use session_token — no redirect_uri fallback.

**CIMD bypass configuration**: The configuration loader rejects `security.skip_cimd_ssrf_validation: true` unless `GO_ENV` is explicitly `development`. This check runs before application initialization, even when CIMD is disabled. The flag disables both the dial-time IP blocklist and TLS certificate verification for local CIMD mock testing. The startup configuration summary reports its effective value and source for configuration audits.

**Redirect URI Matching**: Both authorization flows use `urivalidation.IsRegisteredRedirectURI` (`internal/domain/urivalidation/redirect.go`). `RedirectURIClientKind` selects the registration source and matching policy. `ClientResolution` carries optional CIMD metadata. Its presence selects `RedirectURIClientCIMD`; its absence selects `RedirectURIClientOpaque`. `Agent.ClientType` separately controls mode eligibility. The resolver rejects CIMD Agents that use the opaque UUID lookup.

CIMD web callbacks match the fetched document's list exactly. Opaque callbacks match the Agent's `redirect_uris`, including bounded HTTPS host patterns. Exact web callbacks retain `MatchesRedirectURI` behavior. The matcher ignores ports for loopback web callbacks. It requires all other URI components to match exactly, except for the bounded host-pattern rule in ADR 048.

HTTPS wildcards match within subdomain labels only. They cannot cross label boundaries. The effective registrable domain, public suffix, scheme, port, path, and query remain literal. The broker redirects only to the concrete request URI. Fosite client wrappers expose concrete callbacks through `GetRedirectURIs()` and exclude Agent host patterns. That list supports Fosite's exact callback view. The domain matcher remains authoritative for opaque wildcard callbacks. The opaque wildcard authorization test covers this boundary. IDNA and PSL classification use bundled `golang.org/x/net` data without network lookups.

A private-use URI must pass `IsValidPrivateUseRedirectURI` and equal an entry in both the client list and the Agent's `redirect_uris` byte for byte. A CIMD document alone cannot enable a custom-scheme callback (ADR 042). A stored `*` in an HTTPS hostname gains wildcard meaning after deployment, so operators must audit existing Agent registrations.

**See Also**: [ADR 015: CIMD Fetcher Architecture](adrs/015-cimd-fetcher-architecture.md) defines the binding CIMD fetch policy. [ADR 040](adrs/040-protected-resource-discovery-and-dcr.md) changes only its package locations. That relocation leaves the timeout, response limit, and cache policy unchanged. [ADR 042](adrs/042-agent-allowlisted-private-use-redirect-uris.md) defines the private-use redirect exception and Agent allowlist.

#### 3.1.z. Outbound CIMD Client Authentication (Feature 046)

**Purpose**: Identify the broker as a hosted client of a third-party OAuth2 service, with or without token-endpoint authentication. CIMD confidential uses `private_key_jwt`; CIMD public explicitly uses `none`. This outbound feature does not change inbound CIMD client resolution.

**Service modes**: `client_registration` independently selects `static` (operator client identity) or `cimd` (broker-hosted client identifier URL). Token-endpoint authentication selects a shared secret, `none`, or a signed assertion. The four valid manual combinations and discovery-backed methods are:

| `client_registration` | `token_endpoint_auth_method` | Eligible service | Token endpoint credential |
|---|---|---|---|
| `static` | Omitted or `null` | Manual static confidential | Operator-supplied client ID and encrypted shared secret with automatic authentication-style detection |
| `static` | `none` | Manual static public | Operator client ID, no credential, PKCE S256 |
| `cimd` | `private_key_jwt` | Manual or discovered CIMD confidential | Broker-hosted HTTPS client ID URL and a fresh ES256 assertion |
| `cimd` | `none` | Manual CIMD public only | Broker-hosted HTTPS client ID URL, no credential, PKCE S256 |
| `static` | `client_secret_basic`, `client_secret_post`, or `none` | Discovery-backed DCR only | Provider-issued client ID and the discovered method; secrets are encrypted if present |

`private_key_jwt` remains recommended for CIMD because it authenticates the broker to the provider. CIMD public is an explicit per-service choice for providers that require `none`; the broker never infers it or selects it through protected-resource discovery. An omitted registration resolves to `cimd` only for `private_key_jwt` and to `static` otherwise. Requests with `static` plus `private_key_jwt`, or `cimd` plus an absent or null method, fail before provider traffic. Discovery-backed DCR pins its selected method without authentication-style probing. Manual confidential services retain their existing negotiated behavior.

**Key-domain boundary (ADR 037)**: Each signing-key record has a required `key_domain`. `token_signing` signs broker-issued access tokens. `cimd_client_authentication` signs outbound CIMD client assertions. The domains share encrypted storage and lifecycle mechanics, but each has separate selection, publication, and lifecycle operations. `kid` values are globally unique, and each domain has at most one active current key.

CIMD client-authentication keys use ES256 only. Their private material uses a CIMD branch-key namespace and an encryption context with one `kid` subject. The token issuer uses only `token_signing`. `/oauth2/jwks.json` uses `token_signing` and mode-appropriate upstream sources. It never uses `cimd_client_authentication`. Only CIMD confidential metadata, public JWK publication, and assertion signing depend on the CIMD key set. CIMD public metadata is keyless.

On create and update, the broker provisions a service-scoped branch key before it stores the service configuration. This includes CIMD services without shared secrets. The token vault encrypts their session tokens with the service ID as authenticated context. The broker-global CIMD assertion key uses a separate `kid` subject.

**Outbound client-authentication flow**:

```
Authorization-code exchange after PKCE, or token refresh
  ↓ Select the current usable CIMD client-authentication key
  ↓ Create a fresh ES256 client assertion with an advertised `kid`
  ↓ Send `client_id` and one JWT-bearer `client_assertion_type` / `client_assertion` pair to the configured token endpoint
  ↓ Store the resulting user session through the existing token vault
```

The assertion has `iss` and `sub` equal to the broker-hosted client ID URL. Its sole `aud` equals the configured token endpoint. It expires within five minutes and has a new `jti` for every attempt. Authorization-code exchange uses `AuthStyleInParams`, an empty client secret, and a fresh assertion pair inside the existing retry loop. Refresh uses the manual form-post path and adds a fresh assertion pair. No CIMD request sends a shared secret or HTTP Basic credential. A metadata, key, assertion, or provider-validation error fails the affected operation closed without an authentication downgrade.

CIMD token refresh emits a credential-free token-acquisition audit record with the service ID, operation `refresh`, and outcome `rejected` on failure, including response-drain read errors and responses over the 1 MiB limit. Other client modes do not emit CIMD token-acquisition events.

CIMD public token acquisition follows the existing public-client session audit path (`public_client: true`). Service lifecycle records say `CIMD public service`. The existing `CIMD metadata access` event covers public document serving without a second record for the same request.

**Broker-hosted Client ID Metadata Document**: The anonymous metadata route returns a seven-member confidential document only when a usable published CIMD key exists. Its keyless CIMD public variant has exactly `client_id`, one callback URI in `redirect_uris`, `grant_types` (`authorization_code`, `refresh_token`), `response_types` (`code`), and `token_endpoint_auth_method: none`. It omits `jwks_uri` and `token_endpoint_auth_signing_alg`. When `third_party_oauth2.client_name` is non-blank, both documents also carry it as `client_name`, which the MCP authorization specification requires; a blank name leaves the documents unchanged. Both successful documents use `200`, `application/json`, and `Cache-Control: public, max-age=300`. An unavailable document or public-mode JWK request returns the same JSON `404` without a redirect or partial data.

An advertised CIMD key can remain pending during its activation grace period. Confidential metadata and JWK routes require an effective signing key whose `kid` appears in the public JWK set. The set includes pending and retained prior keys. A pending-only set produces JSON `404` for confidential requests. It does not block CIMD public metadata.

The broker caches only the public CIMD JWK set for 45 seconds per process. Each read checks the database-backed key-set revision. A revision change rebuilds the set, so another replica sees a committed key removal on its next read. Concurrent rebuilds share one bounded operation. Revision or rebuild errors never return a stale set.

**SC-008 normal load**: For an eligible CIMD confidential service, ten concurrent clients send 100 anonymous requests to each metadata and CIMD JWK route after one warm-up request per route. Each request must return `200 OK`. The p95 retrieval latency for each route, including reading and closing the response body, must be less than one second. CIMD public JWK requests intentionally return `404` and are not part of that baseline.

**Client-ID continuity**: The broker persists the complete HTTPS client ID derived from `server.enduser.public_url` and the immutable service ID. Startup validates every persisted outbound CIMD identity, including CIMD public, before key bootstrap or route serving. Only CIMD confidential services trigger key bootstrap and published-key readiness. A changed public origin fails startup rather than rewriting an identity or returning metadata from a fallback location. Restore the prior origin for immediate recovery; any re-registration or identity migration is an explicit, separately approved operation.

PostgreSQL reads check stored client registration and authentication without repeating write-time discovery URL validation. An unsafe persisted discovery URL does not block service lists or startup. New writes validate that URL, and the guarded outbound client rejects unsafe destinations. Invalid stored client authentication reports the service ID. The startup check still rejects a CIMD client ID that differs from the configured public origin.

**Identity switches and rollout**: A full replacement keeps the URL between CIMD methods. Static-to-CIMD assigns the hosted URL; CIMD-to-static requires an operator client ID and ends metadata serving. Provider caches can retain an old document for 300 seconds, and a provider can reject old refresh tokens after the client ID changes. During rollout after migration 044, pre-upgrade replicas fail closed on CIMD confidential creates and CIMD identity rewrites. Retry those writes after all replicas upgrade. See ADR 044 for the guarded rollback procedure.

**See Also**: [ADR 037: CIMD Client-Authentication Key Domain](adrs/037-cimd-client-authentication-key-domain.md) and [ADR 044: Client Registration Independent of Authentication](adrs/044-client-registration-independent-of-authentication.md).

#### 3.1.z.1. Protected-Resource Discovery and Dynamic Client Registration (Feature 050)

**Boundary and ownership**: `ThirdpartyOAuth2ProviderService` owns discovery for the existing service aggregate. It validates source and metadata identities, selects an issuer and client method, sets the effective resource, encrypts DCR secrets, and changes status. The Admin handler parses requests and returns safe results. The domain uses the narrow `OAuthDiscoveryClient` port for the resource probe, bounded metadata reads, and one registration request. `internal/adapters/outboundhttp/` performs remote I/O. Builder wires the port and HTTP clients. No End-user API or consent UI changes.

**Source separation**: `discovery.resource_url` with `discovery.enable_discovery: true` names the protected resource to probe. It cannot coexist with `discovery.metadata_url`, manual endpoints, or caller-supplied credentials. Direct `discovery.metadata_url` names an administrator-selected authorization-server metadata endpoint. It retains its older transport and metadata fallback. Resource discovery follows remote-advertised metadata and issuer URLs through the guarded outbound client.

Manual and direct-metadata services keep their existing validation, client authentication, connection, renewal, and outbound transport behavior. They make no protected-resource discovery or DCR request. A manual service reports `not_applicable` discovery status. Account connections and token renewals do not re-discover or re-register a discovery-backed service.

**Outbound flow**:

1. The broker probes `discovery.resource_url` with one unauthenticated `GET`. It accepts exactly one `resource_metadata` value from a `401` Bearer or DPoP `WWW-Authenticate` challenge. Duplicate, malformed, unsupported, or non-`401` values fail without fallback. A failed fetch of a selected challenge URL also fails without fallback.
2. Without a challenge URL, the broker tries path-specific RFC 9728 metadata before root metadata. It tries root metadata only after a path-specific `404`. For `https://mcp.example.com/mcp`, these URLs are `https://mcp.example.com/.well-known/oauth-protected-resource/mcp` and `https://mcp.example.com/.well-known/oauth-protected-resource`. A root resource uses the root location. Another error or an invalid document stops discovery.
3. The metadata `resource` must equal the configured URL exactly. The issuer list must contain distinct public HTTPS URIs without user information, queries, or fragments. The broker selects a sole issuer automatically. If multiple issuers exist, an administrator must select an advertised `issuer_uri`. The selection error returns validated choices without contacting an issuer. The broker revalidates the choice against fresh metadata on retry.
4. For issuer `https://auth.example.com/tenant`, the broker tries `https://auth.example.com/.well-known/oauth-authorization-server/tenant`, then `https://auth.example.com/.well-known/openid-configuration/tenant`, then `https://auth.example.com/tenant/.well-known/openid-configuration`. For root issuer `https://auth.example.com`, it tries `https://auth.example.com/.well-known/oauth-authorization-server`, then `https://auth.example.com/.well-known/openid-configuration`. Only `404` advances to the next location. The first returned document must match the selected issuer and provide usable authorization and token endpoints. Invalid metadata or another error stops discovery.
5. If the issuer advertises CIMD, `private_key_jwt`, and ES256 and the broker has a usable key, the broker selects hosted CIMD. Hosted CIMD requires HTTPS `server.enduser.public_url`. If no usable key exists, an administrator can generate one through `POST /api/cimd-client-keys` before CIMD setup. If a selected CIMD identity becomes unavailable, setup fails without DCR fallback.
6. Otherwise, the broker prefers DCR `client_secret_basic`, then `client_secret_post`, then public `none` with PKCE S256. If metadata omits authentication methods, the RFC 8414 default is Basic only. A selected confidential registration failure never retries as public. If no method is compatible, creation fails without static credentials.
7. DCR sends the broker's actual callback and deployment-wide `third_party_oauth2.client_name` without an initial access token. This name identifies the broker or platform, never the service `display_name`. An absent or blank name stops DCR before registration, but startup, manual services, and hosted CIMD remain available. Hosted CIMD documents publish the same name as `client_name`. An empty client ID, incompatible callback or method, missing confidential secret, or non-zero `client_secret_expires_at` fails registration. The broker discards registration-management credentials. A public DCR client stores no secret.
8. The broker persists the source, selected issuer and endpoints, one client identity, and successful status together. An unchanged issuer and method retain the client identity on update. Every discovery-backed update retains `discovery.client_method` and the exact `token_endpoint_auth_method`. An issuer change requires explicit selection and zero user sessions. A change to the effective audience also requires zero user sessions, including expired sessions. If the new issuer cannot support the saved method, the update fails without downgrade or static fallback.

PostgreSQL locks the service row for final issuer and effective-audience changes and for session insertion. It counts all sessions, including expired sessions, before either service change commits. A session insert or upsert checks the issuer and effective audience from its original flow under the same lock. OAuth2 callback state seals both values. If the current service differs, the callback fails before token exchange. A change after exchange cannot store the stale session.

**Effective resource**: Discovery establishes the resource's identity and source URL, not token-exchange ownership. `authorization_params.resource` is the one effective RFC 8707 token audience. It defaults to the verified discovery URL. An administrator can supply a different absolute URI without a fragment. The broker records whether the audience is derived or pinned, even when explicit and discovered URLs have the same value. The response-only `discovery.authorization_param_resource_strategy` reports `derived`, `pinned`, or `null` outside resource discovery. A changed discovery URL changes a derived audience but preserves a pinned audience. An explicit replacement of `authorization_params` without `resource` restores the verified URL. Omission of the map preserves the existing source. If the effective audience changes while any user session exists, the update returns `409` with `resource_change_requires_no_sessions`. A discovery-backed rejection writes only failure status. A discovery-to-manual rejection makes no status write. An issuer change retains its existing conflict precedence.

Every discovery-backed authorization, code-exchange, and refresh request sends exactly one effective `resource`. A token endpoint URL cannot contain a `resource` query parameter. A provider rejection fails without a broader retry or replacement token.

**Protected-resource ownership**: The separate administrator-owned `protected_resources` set contains normalized routing URIs for RFC 8693 token exchange. Neither the configured discovery URL nor the RFC 8707 effective audience claims or changes these URIs. The strong service ETag versions active configuration and owned routing resources together.

**Client identity**: A DCR client is unique by `(issuer_uri, client_id)`, so separate issuers can issue the same ID. Manual client-ID uniqueness rules stay unchanged. The service encrypts a confidential DCR secret with the service-scoped encryption port and one `service_id` context subject. Successful discovery and its active configuration commit together. A failed create leaves no usable local service or credential.

**Failed-refresh isolation**: A failed discovery refresh writes only a safe failure code and completion time to a separate logical status resource stored on the service row. The write requires the same service version and a completion time strictly later than the last attempt and last success at stored microsecond precision. A successful completion must also be strictly later than the latest committed attempt at that precision. If two completions share a stored microsecond, the first committed outcome wins. The active issuer, endpoints, credential, audience, user sessions, last success, and ETag remain unchanged after failure. This status-only write has no ETag and does not increment the service version. A focused storage port exposes this write.

The authenticated Admin `GET /api/services/{service-id}/discovery-status` reads persisted state without decryption or provider traffic. It reports `ready` after a successful latest attempt and `failed` after a failed latest attempt. Manual services return `not_applicable` with null discovery fields. An unknown or deleted service returns `404`; a missing authenticated principal returns `401`. Connection and token-renewal errors do not change discovery status.

**Outbound security NFRs**: The existing shared upstream HTTP client continues to serve manual services, direct `metadata_url` discovery, proxy grants, and JWKS with its older transport and fallback behavior. A separate guarded client serves remotely advertised protected-resource discovery destinations, DCR, and discovery-backed code exchange and refresh. The older client is not guarded by this new transport. These clients do not share mutable transport policy. The guarded transport accepts public HTTPS destinations, disables redirects and proxies, and rejects blocked resolved IPs after DNS resolution but before TCP connect. It uses the shared policy in `internal/domain/netpolicy/`, also used by the CIMD fetcher in `internal/adapters/outboundhttp/`. No production configuration disables this dial-time SSRF boundary for the guarded client.

When tracing is enabled, the broker omits outbound spans for URLs with query parameters. This prevents OTel from exporting query values in `url.full`.

Discovery and registration send no service credentials, user tokens, cookies, or browser headers to metadata endpoints.

**Latency NFRs**: One fixed 10-second deadline covers an entire discovery and registration attempt. Each remote discovery or registration response has a fixed 256-KiB body limit. Discovery-backed token calls keep the configured upstream timeout and existing token-response limits. The CIMD fetcher keeps its own timeout, response limit, and cache. SC-006 requires at least 19 of 20 independent registrations to finish in less than five seconds. Each challenge, resource metadata, issuer metadata, and DCR response in that trial takes at most one second. Discovery-backed Admin create and update requests extend the HTTP response deadline beyond the outbound attempt. The extra time covers three configured storage reads, one failure-status write, and five seconds for the response. Other requests keep the 15-second server write timeout.

**Audit NFRs**: Discovery, registration, rejection, and refresh audit records contain the service ID, operation, outcome, and validated issuer or selected method when known. They also contain a safe failure code on failure. They contain no secrets, assertions, tokens, authorization codes, query strings, or raw remote response bodies.

**See Also**: [ADR 040: Protected Resource Discovery and Dynamic Client Registration](adrs/040-protected-resource-discovery-and-dcr.md), [feature specification](specs/050-oauth2-protected-resource-discovery/spec.md), and the canonical [Admin OpenAPI](api/admin/openapi.yaml).

#### Third-party token-exchange caller policy

[20261211-131810-opa-token-exchange-authorization](adrs/20261211-131810-opa-token-exchange-authorization.md)
defines a dedicated token-exchange OPA consumer independent of impersonation. The deployment selects
CEL (default, unchanged ordering), OPA, or a Combined Policy of both
([20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md)) for exchange,
AuthZEN evaluation and approval caller policy;
claim extraction and agent-subject detection remain CEL. No aggregate, persistence entity, typed
entity ID, domain event or migration is added. Existing focused readers load authoritative objects.

`tokenexchange.CallerPolicy` holds one optional Policy Stage before and one after resource resolution.
`cel` sets only the CEL stage before it, `opa` only the OPA stage after it, and `cel+opa` sets both.
Each stage keeps the position, the responses and the audit values of its engine. With `cel+opa`, a
CEL rejection or fault ends the request before resource resolution and without an OPA evaluation; an
OPA denial or fault never falls back to the CEL result. The policy decision record names the stage
that ran last.

Exchange and evaluation with an OPA stage follow this flow:

1. Validate subject and client credentials, finalize verified identity, classify the subject and
   extract the principal and agent ID. Failures, including an agent-subject detection failure,
   return before policy. With `cel+opa`, the CEL stage runs next and must allow.
2. Normalize the resource and resolve its Service. Unknown targets and repository faults return
   before the OPA stage. Credential-validated callers can distinguish resource registration; registration
   is not confidential to them.
3. Load Agent, check the evaluation agent anchor, resolve grant, coverage, capabilities and canonical
   IDs; for an agent subject, the Agent Grant, Account Link and Ceiling checks of the agent-subject
   branch. Hold the **first** post-Service failure unchanged and skip later resolution steps.
4. Project Grant Context eagerly through the one shared projector, then evaluate once on one pinned
   immutable revision. Service is always present; Agent is present when loaded; delegation members
   are all present or all absent. `subject_category` states the branch; an agent subject has no
   `principal` and its `grant` carries the Grant Revision `version`. CEL projects lazily after successful evaluation resolution only,
   never on ordinary CEL exchange, preserving its errors and canonical-ID query counts.
5. Deny hides the held failure; a fault returns the policy fault; only allow releases the original
   held error, diagnostic, consent URL and scope hint. Allow without failure continues to exchange
   session checks or returns the credential-free permit. It bypasses neither delegation nor session
   usability. Unauthorized callers can cause repository reads; no constant-time or rate guarantee
   is added.

OPA receives the actual endpoint's credential-stripped HTTP envelope, broker-set operation
(`exchange` or `evaluation`), verified claims and request maps, authoritative Service and current
Agent labels, and resolved delegation. The Service identifies the target even without delegation;
raw request resource values are informational only. Under unchanged state/revision, equal credentials,
resource and empty scope give equal `context`, not equal envelopes. Endpoint-aware policies may diverge
in either direction. Each decision authorizes only its operation: ExtProc requires both an unexpired
permit and successful identity-compatible exchange; neither allow overrides a deny or fault.

Each broker consumer owns its store, downloads, configuration and admitted revisions. A rejected
candidate retains that engine's last admitted revision. Managed engines start concurrently with
independent deadlines; end-user `/ready` requires all configured engines ready. Local bundles admit
before server binding or startup fails. Labels are snapshots of each request's existing object
lookups, separate from revision observation: there is no atomic label/policy snapshot or wall-clock
in-flight freshness guarantee. Existing ExtProc permits keep their original expiry (at most 60s)
after policy admission or label writes. Cache keys and ExchangeResultBinding do not gain admission
IDs, and issued tokens are not revoked.

Approval create/sync use the selected caller policy, every stage in order, with
`input.type: tool_approval` and no Service, Agent or delegation; sync has empty subject claims. Verified authentication precedes authorization,
state access and long-poll waiting. Deny stays 401 and faults stay 503. Consume remains human
subject-token-only with no caller-policy evaluation; ownership checks remain in the mutation service.

#### 3.1.y. User Impersonation Domain (Feature 037)

**Purpose**: Orchestrate the broker's user-impersonation capability on `POST /oauth2/token` so a privileged client can mint a broker-issued access token that represents a specified subject while explicitly attributing the acting party via the standard `act` claim. Because the issued token carries both `sub` and `act`, this is *delegation* in RFC 8693 §1.1 terms, not impersonation; the broker keeps **impersonation** as the operator-facing capability name but implements RFC 8693 delegation semantics for actor accountability. Human-category issuance separately requires the repo's user-consented `UserGrant` delegation before minting. Accepted [ADR 045](adrs/045-agent-subject-impersonation.md) adds signed self-agent issuance without delegation. Accepted [ADR `20261121-061324-opa-impersonation-authorization`](adrs/20261121-061324-opa-impersonation-authorization.md) lets each rule select a CEL predicate or an operator-managed OPA policy evaluated in one shared engine. Available only in `local` mode.

**Bounded Context**: `internal/domain/impersonation/` orchestrates credential validation, authorization, audience-target resolution, human consent checks, and local minting. It depends on ports: `ports.ImpersonationTokenIssuer` isolates the fosite signer, and `ports.ConsentChecker` isolates the consent evaluator. Browser authorization and the app verifier both use `consent.CheckConsent` with the already-resolved target agent. It resolves existing target agents through `ports.AgentRepository`; no new persistence exists. OPA rules evaluate through the consumer-neutral `ports.PolicySource`, implemented by the driven adapter `internal/adapters/policy/opa/`, which owns the one shared Impersonation OPA Engine and its broker-admitted Policy/Data Revisions; the domain supplies the admission function.

**Virtual Service Scopes** ([ADR 20261122-103452-virtual-service-scopes-revision-2](adrs/20261122-103452-virtual-service-scopes-revision-2.md)): broker-prefixed scopes bypass the target's `allowed_scopes` pre-check. After rule authorization and the human consent check, `internal/domain/servicescope` resolves and evaluates them against the grant selection that `ports.ConsentChecker` returns. Because that check already requires a usable session for every grant-included service, a covered service without one is a consent denial (`invalid_grant`), not `invalid_scope`; malformed, unknown, ineligible or unsatisfied scopes return `invalid_scope`, lookup failures and transient usability `server_error`, and agent subjects get `invalid_scope` for any virtual scope.

**Responsibility / Flow**:

```
POST /oauth2/token (grant_type=urn:ietf:params:oauth:grant-type:token-exchange)
  ↓ Activate: exactly one audience == <audience_prefix>/<canonical lower-case AgentID UUID or canonical_id>; resolve registered target
  ↓   bare suffix or suffix matching neither identifier form → invalid_request; missing target of either form → invalid_target; validate optional non-reserved scope against target AllowedScopes (`offline` and `offline_access` are always permitted); reject resource
  ↓ Walk oauth2_authorization_server.impersonation.rules in configured order, first-match:
  ↓   ├─ Validate signed client_assertion, actor, and subject against the rule's per-issuer JWKS
  ↓   │    (signature, algorithm allow-list, iss, per-role expected audience, exp, nbf)
  ↓   ├─ Extract privileged-client, actor-token issuer, actor, and subject identities (all mandatory)
  ↓   ├─ Classify: raw sub exactly equal to target UUID and (signed and verified, unverified on an OPA rule, or unverified with a CEL predicate of a cel or cel+opa rule binding subject_token.sub) → agent; otherwise human
  ↓   ├─ Gate on allowed_subject_categories (omitted → [human]); ineligible → next rule
  ↓   └─ Evaluate the rule's authorization: its CEL predicate (ADR-009 pattern), its OPA decision on the revision read once per request, or for cel+opa both in this order
  ↓        CEL false → next rule without an OPA decision; CEL error → terminal server_error; OPA allow → match; deny → next rule; invalid decision or evaluation failure → terminal server_error
  ↓ Human: extract optional email; shared consent evaluator checks active grant, current declared permission sets, usable included-service sessions, and mandatory service presence/session/scopes
  ↓   unmet → terminal 400 invalid_grant + body error_uri=<public-url>/agents/<target-UUID>, no WWW-Authenticate; repository failure → 500 server_error, no URI
  ↓ Agent: use target UUID as represented subject, skip email extraction and delegation; create no human state
  ↓ Mint through normal local access-token path: target agent_id + local CEL agent.*, sub=subject, act.iss=validated actor-token issuer, act.sub=actor, granted scope
  ↓ Local token_claims_expression alone emits aud (or omits it); RFC 8693 response returns non-empty granted scope; audit target and privileged client
```

**Invariants**:

- Signature validation is never optional for signed roles (client assertion, actor, subject).
- Impersonation keeps verified signed credentials in a request-local memo by role, token, and JWKS provider instance. The builder shares one provider for identical issuer and JWKS settings across rules; independently refreshed providers never share verification results, even when their configured URIs match. Each rule still enforces its own authorized signing roles, algorithm allow-list, audience policy, issuer, expiration, and not-before checks. No verification result is reused across requests, and the unsigned subject exception is unchanged.
- `actor == subject` is permitted and yields `act.sub == sub`; `act.iss` remains the validated actor-token issuer.
- The issued token uses normal local issuer, lifetime, signing-key, base claims, token-claims policy, and JWT `scope` claim. The target supplies minted `agent_id`, CEL `agent.*`, request `agent_id`, audit identity, and `AllowedScopes`: empty is unrestricted, listed values are exact, and reserved refresh-token scopes retain normal handling. A rejected scope returns credential-free `invalid_scope`; absent scope yields JWT `scope == ""` and no response field. The assertion supplies privileged-client authorization/audit identity only. `aud` remains policy-owned.
- An eligible human request mints only when the extracted subject (as `id.Principal`) and target pass the same consent criteria as local browser `/oauth2/authorize`. Missing, expired, or stale grants, unusable included-service sessions, and missing, unusable, or scope-deficient mandatory services require consent. Browser authorization redirects with sealed JWE state. Local impersonation instead returns terminal `400 invalid_grant` (RFC 6749 §5.2) with body `error_uri` at `<public URL>/agents/<target UUID>` and no `WWW-Authenticate` header. Repository failures return `500 server_error` without `error_uri` ([20261120-145501-human-impersonation-consent-status](adrs/20261120-145501-human-impersonation-consent-status.md)).
- Subject classification is independent of eligibility. Only a raw string `sub` byte-for-byte equal to the canonical target UUID is `agent`, and only when the subject is signed and verified or, for an unverified subject, when the rule's CEL predicate (type `cel` or `cel+opa`) binds `subject_token.sub` (ADR 045 decision 2a) or the rule uses type `opa`, whose policy is then the only control ([20261121-061324-opa-impersonation-authorization](adrs/20261121-061324-opa-impersonation-authorization.md)). No alias resolution, UUID normalization, principal-expression mapping, or request category input selects agent issuance. Signed exact equality on human-only/omitted rules is ineligible even with active same-text human delegation. On `cel` and `cel+opa` rules, unsigned subjects whose predicate does not bind `subject_token.sub` are always human. A signed (or predicate-bound or OPA-rule unverified) `sub` or extracted subject principal that is another registered agent's canonical UUID is a cross-agent request: ineligible on every rule, with no human delegation fallback or consent link (ADR 045 decision 2b).
- For eligible agents, all principal extractions and authorization must succeed, but the represented/minted subject is target-derived and need not equal the extracted principal. Only ADR 032 decisions 1 and 2 are superseded for agents. The mint input has `Email=nil`; email extraction is not evaluated. This removes credential-derived email input, not policy-owned output: existing CEL exposes `principal.email` as an empty string, and policy may still emit email. No mint-strategy or base-claims change is required.
- `impersonation_decision` adds credential-free `subject_category` after classification; `subject_identity` is the represented subject. Rule, target, privileged client, actor, issuer roles, outcome, and OAuth error retain their existing meanings. No tokens or wholesale claims are logged.
- Each rule selects one authorization type: `cel`, `opa` or `cel+opa` ([20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md)). A `cel+opa` rule matches only if its CEL predicate and then its OPA decision allow. Every rule with an OPA stage (`opa` or `cel+opa`) shares one engine configured under `impersonation.opa`, loading managed bundles through a restricted Policy Bootstrap or a local bundle directory read once at startup. A candidate revision compiles without nondeterministic built-ins other than `time.now_ns` and `io.jwt.decode_verify`, includes every configured bundle, and is admitted only when the decision rule of every rule with an OPA stage exists; rejected candidates and failed downloads keep the last admitted revision. A request reads one revision before the first rule and uses it for every OPA stage. The engine block is optional without an OPA stage, and a configured engine always starts, so it can be rolled out before any rule selects it. With managed bundles, the servers bind and serve `/health` at once; the end-user `/ready` reports `starting` until the first revision is admitted, and the broker exits if that takes longer than `startup_timeout`. A local bundle is read and admitted while the application is built, before the servers bind; a failure fails startup, and `startup_timeout` does not apply.
- `cel` and `cel+opa` rules keep the startup reference checks for unverified-subject and audience-absent roles and the `subject_token.sub`/`subject_token.email` binding controls. Only the CEL predicate satisfies them; a reference in the Rego policy does not. OPA rules (type `opa`) have no static reference or binding check: the operator's policy is the only control on the caller-asserted subject, email, and audience-absent token maps (Constitution I as amended in v5.2.0). Credential validation, category eligibility, cross-agent rejection, delegation, scope, and minting stay mandatory for both engines.
- Fail-closed on validation, extraction, predicate denial, delegation verification, or CEL timeout; no-match precedence is `access_denied` > `invalid_request` > `invalid_client`.
- Local-mode only; proxy and hybrid modes reject impersonation and never forward upstream.

**Reused Machinery**: the JWKS adapter (`internal/adapters/jwks`), the ADR-009 CEL evaluator pattern (`internal/domain/tokenexchange/cel_evaluator.go`), the signed-JWT validation pattern, and the local issuer's signing key + `token_claims_expression` principal context (`internal/domain/oauth2server`).

**Agent-subject third-party boundary (Feature 054)**: After validated principal extraction, but before authorization, resources, grants or sessions, third-party exchange and the delegation check evaluate `token_exchange.claim_extraction.agent_subject_expression`. Its default is `has(subject_token.sub) && has(subject_token.agent_id) && subject_token.sub == subject_token.agent_id`. A match takes the agent-subject branch described in Agent-Subject Token Exchange below, which reads agent-kind state only; subject-token approval authentication still rejects a match (`identity_resolution/subject_category_unsupported`). Evaluation errors/timeouts return `500 server_error` (`cel_evaluation_failed`); dynamic non-boolean results use `cel_configuration`. Compilation errors, static non-boolean/non-dynamic output types, and expressions that do not reference `subject_token.sub` fail startup. Detection failures never become false. Default detection also matches equal-claim legacy, mapped/unsigned human and trusted external tokens; they take the agent-subject branch and need an agent grant and an account link to receive anything.

A configured detector fully replaces the default and must reference `subject_token.sub` (ADR 045 decision 6, A12). Operators must retain broker agent-token matching, for example with the default as a disjunct. A non-matching override that references `sub` sends those tokens down the human path and removes same-text human-credential isolation; existing checks may read human grants/sessions and return consent errors. No unconditional exchange success is promised.

**Human-state observation boundary**: Under the existing ADR 011 provider pattern, child spans `tokenexchange.verify_agent_access` and `tokenexchange.get_valid_access_token` surround the corresponding read-capable consent/session calls, passing their child context and ending before error mapping. They add no credential attributes/events, SDK import, constructor parameter, telemetry port or test-only production API. Negative E2E evidence requires sampled request-correlated HTTP completion plus positive human controls that exercise the grant/session boundaries. Unchanged storage alone does not demonstrate zero reads.

**State and performance**: Reuses existing Agent, UserGrant and UserSession storage; no new entity, repository or migration. Agent issuance removes the delegation lookup. Classification is one string comparison per evaluated rule; third-party detection adds one startup-compiled CEL evaluation within the existing timeout. Existing latency budgets remain unchanged. The feature's implementation and verification status is recorded in its [quickstart](specs/054-agent-subject-impersonation/quickstart.md); these are the approved design invariants, not a declaration of completed delivery.

**See Also**: [032-impersonation-requires-user-delegation](adrs/032-impersonation-requires-user-delegation.md) — human delegation baseline; [045-agent-subject-impersonation](adrs/045-agent-subject-impersonation.md) — agent-only exemption; [046-observed-refresh-token-rejection](adrs/046-observed-refresh-token-rejection.md) — unusable provider sessions; [20261120-145501-human-impersonation-consent-status](adrs/20261120-145501-human-impersonation-consent-status.md) — narrow human consent and header supersession; [20261121-061324-opa-impersonation-authorization](adrs/20261121-061324-opa-impersonation-authorization.md) — OPA rule authorization; [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) — rules with both engines; specs `037-oauth2-user-impersonation`, `054-agent-subject-impersonation`, and `20261120-153502-opa-impersonation-authorization`.

#### 3.1.y.1. Agent-Subject Token Exchange (#473)

**Purpose**: Let an Agent that holds a broker token for itself obtain the token of the Service Account an administrator linked to it, under its own Agent Grant, through RFC 8693 exchange and the AuthZEN delegation check ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Branch**: `tokenexchange.GrantResolver.Resolve` classifies the subject with `CELEvaluator.ResolveSubject` after subject and client validation. Caller policy, resource resolution, agent loading and the `ExpectedAgentID` anchor run unchanged for both categories. A detection failure is a terminal server error. A subject that is not detected takes the human path byte for byte. A detected agent subject finalizes the request security context with the anonymous actor and the calling peer, and continues with the loaded Agent as owner (`PrincipalKind = agent`); the principal text is passed to the caller policy and then dropped, never a lookup key. Token exchange and the delegation check share this resolver, so they decide alike.

**Decision order** (binding; each denial is `access_denied` with one reason and no `error_uri` or `scope`):

1. Agent Grant read by Agent UUID: absent `grant_missing`, `valid_until` passed `grant_expired`.
Steps 2–4 read the Agent's declaration and its Account Links in one statement (`AgentDefinitionSnapshotReader`), so they check a declaration and follow a link committed together; an agent subject whose Agent is not registered, was removed meanwhile or is not found by the configured agent resolver is denied (`agent_missing`; the delegation check states `grant_missing`), never a server error.

2. `capability.AgentGrantStale` over the cached permission-set and capability definitions: `grant_stale` for every service.
3. Coverage with `servicescope.Cover` (agent cap included): the existing coverage details, or the effective scopes. An undeclared or missing set found here is `grant_stale`.
4. Account Links loaded for the agent: no link for the requested service `account_link_missing`; no other account is used.
5. The linked account read through `ServiceAccountCeilingReader` (no credential column): kind without grammar `account_kind_unsupported`, effective scopes outside the Ceiling `account_ceiling_exceeded`.
6. **Delegation check stops**: permit with `subject_category: agent`, no `subject`, the agent as `agent.id`, `grant.version`, freshness bounded by the grant expiry.
7. **Exchange only**: `oauth2session.ServiceAccountSessionService` reads the full account, re-reads the agent's link and checks that the account version is unchanged, repeats step 5 on it, denies an account that is not `ready` (`account_not_ready`), reuses the Service Account Session or obtains a token from the Token Source of the account's kind (re-reading the link under the session lock and never caching or handing out a version older than the cached one), and records Excess Access. The exchange then reads the agent grant, and the agent declaration with its links in one statement, again and returns the token only for the same Grant Revision that steps 2–4 still admit with the same effective scopes and the same linked account, checking expiry last; otherwise it denies with `grant_missing`, `account_link_missing`, `grant_expired`, a coverage detail or `grant_stale`.

Any read failure in steps 1–7 is a server error. An agent-subject denial is never retried as a human request.

**Invariants**:

- **Checks before any session**: steps 1–5 run on every exchange and every delegation check before a Service Account Session is considered; a cached token never substitutes for a check.
- **A Service Account Session is a cache**: it never grants access, and deleting one loses nothing. It is reused only when its account ID and version equal the account read for the request, its requested scopes equal the effective scopes and its token has not expired; otherwise it is replaced in place under `singleflight` (key starts with the kind and holds agent, service, account, version and scopes) and a transaction-scoped advisory lock over kind, agent and service.
- **Credential-free delegation check**: the delegation check never reads, decrypts or evaluates a credential, a credential summary or a status. An account whose stored JWT has expired is permitted by the check and refused by the exchange.
- **No principal for agents**: exchange and delegation-check records of an agent subject carry `agent_id`, `subject_category` and, once resolved, `service_account_id`, never `principal`; the request `actor` is anonymous.

**Principal-state inventory** (extends the boundary of Kind-qualified ownership above):

| Facility | Status for agents | Key or control |
|---|---|---|
| Agent Grant read at request time | opened | `AgentGrantRepository.Get` by Agent UUID |
| `user_sessions` of kind `agent` | opened, first production writer | `ServiceAccountSessionRepository`, `ServiceAccountSessionSweepRepository`; coalescing key starts with `agent\|<agent>\|<service>`; advisory lock includes the kind |
| Permit and permit cache | opened | `subject_category`, agent as `agent.id`, no subject, Grant Revision |
| Exchange result binding | opened | category, agent, scopes, Grant Revision; no principal |
| Gateway token cache | unchanged | keyed by subject token and resource |
| Tool approvals, rate limits, sync, gateway approval cache | human-only | approval endpoints reject agent-subject tokens; the gateway gate denies for lack of a principal |
| `refresh_token_sessions`, authorization codes, sealed continuations, Virtual Service Scopes | human-only | never read or written by the agent-subject branch or the sweep |
| Owner-visible domain-event ledger, request principal and profile context | human-only | agent-subject records carry no principal and are not typed domain events |

The dependency allow-list tests of `ServiceAccountSessionService` and of the resolver's agent-subject dependencies, and the reflection-backed same-text matrix over the new session ports, enforce this inventory.

**Sweep**: `SessionSweepService` adds a service-account pass after the human pass: it pages agent-kind sessions without token columns and removes one, with a conditional delete on `updated_at`, when the Agent Grant is missing or expired or the agent no longer links the session's account. A stale grant removes nothing. Background refresh and the refresh pass select human sessions only. The admin result reports `service_account_sessions_removed`.

**Gateway**: ExtProc passes `subject_category` into `input.context` from the permit (grant context enabled) or from the exchange response (disabled), never defaulted; answers an agent-subject denial with `403 access_denied` without consent link or challenge; binds agent result reuse to category, agent, scopes and Grant Revision; and lets the approval gate deny an agent for lack of a principal.

### 3.2. Envoy External Processor (ExtProc) Token Exchange Service

**Name**: extproc-token-exchange

**Purpose**: A standalone gRPC service performs RFC 8693 token exchange for gateway requests. Agentgateway validates the inbound JWT and supplies its raw token and configured resource URI as trusted `aib.tokenexchange` metadata. ExtProc replaces the downstream `Authorization` header after a successful exchange. Accepted [036-extproc-metadata-token-exchange-input.md](adrs/036-extproc-metadata-token-exchange-input.md) governs this boundary. The [exchanger](internal/extproc/server/exchanger.go) caches results and deduplicates concurrent refreshes.

**Architecture**: Hexagonal (ports and adapters)

**Components**:

#### 3.2.1. Domain Model

**Exchanger** (Port): Interface defining token exchange logic as a port. Implementations perform RFC 8693 token exchange and manage token caching independently of the gRPC protocol.

**TokenExchanger** (Adapter): Concrete implementation of Exchanger. Manages:

- In-memory token cache keyed by `(subjectToken, resourceURI)` struct
- Background client assertion refresh goroutine (startup + 80% TTL/30s threshold)
- Singleflight deduplication for concurrent exchange requests
- HTTP client for RFC 8693 token exchange requests

**Broker HTTP Transport**: ExtProc clones Go's default transport, preserving proxy and keep-alive behavior while enabling HTTP/2 with its configured TLS trust. Each client allows up to 100 idle and 100 total connections per host. New connections have a 1s TCP dial timeout and, for HTTPS, a 2s TLS handshake timeout. These are failure ceilings, not the <200ms typical cache-miss target. The separately configured `oauth2.exchange_timeout` defaults to 5s as an overall failure bound for token exchange and client-credentials grants.

**CachedToken**: The [cache entry](internal/extproc/server/exchanger.go) holds the token, broker-issued identity and permission metadata, expiry, and a separate stale deadline. It can instead hold a short-lived re-authentication error. The [ExtProc token-cache reference](docs/reference/extproc-token-cache.md) separates the implemented lifecycle from unresolved policy conflicts.

For positive `expires_in`, the fresh lifetime is `max(lifetime - max(10s, lifetime / 10), lifetime / 2)`, capped at `cache.max_ttl`.
Only absent or null expiry uses `cache.default_ttl`. Known nonpositive lifetime is not cached, including for outage fallback.
The broker serializes known subsecond lifetime as zero instead of omitting it.
Transient outages can serve a cached token until its reported lifetime plus five seconds, capped at `cache.max_ttl`.
This can exceed reported expiry. The fresh-cache margin does not guarantee validity in transit.

**ExchangeResultBinding** ([ADR 048 §10](adrs/048-authzen-delegation-pip.md#10-the-permit-governs-enabled-mode-token-reuse)): In enabled delegation mode, `Exchanger.ExchangeBound` validates the delivered result against the permit principal and agent UUID, sorted, de-duplicated scope set and parsed grant-update instant. Exchange `principal`/`agent_id` must match the permit before handle claim; mismatch or absence returns terminal API-7 503 without an identity-repair retry or approval creation. Every success, including a non-cacheable flight, has a fresh opaque identity and shared synchronized binding cell. First claim is atomic and cannot be overwritten. Compatible detached results remain usable; identical provider bytes do not make two installations the same result. Initial mismatch deletes only the observed identity, checks a preserved replacement once, then performs at most one extra exchange with stale fallback forbidden. An incompatible retry returns terminal 503 `service_unavailable` / `exchange result binding unavailable`, with no rebind, further retry, competing-result deletion or forwarding. Cache keys, lifetime bounds, disabled mode and the tokenless five-second cooldown are unchanged.

This is a result-reuse guarantee, not provider downscoping or exchange grant-version provenance. Concurrent evaluation/exchange grant reads can differ before the unbound first claim. A new handle may bind identical broader provider bytes to a narrowed permit; only provider-session re-authorization narrows those bytes. Grant update timestamps retain their RFC 3339 instant, including fractional seconds.

**TokenCacheKey**: Struct used as Go map key: `{subjectToken, resourceURI}`. Using struct keys prevents separator-injection attacks compared to string concatenation.

**Approval Cache**: An ExtProc-local `sync.RWMutex` cache of broker approval summaries. It is keyed by the verified `(principal, agent_id)` pair. `internal/domain/approval/toolpattern` provides single-pattern matching. `internal/extproc/approval/precedence.go` ranks matching candidates under ADR 035. An approval matches only calls whose argument names the user reviewed. A cache match requires a successful sync within `tool_approvals.max_staleness`, which defaults to 60s. The cache stores no permission sets.

**Approval Gate**: The request-path component that handles standalone `approval_required` MCP tool calls. It matches the cache, performs a targeted broker read on a miss, and creates an approval only after that read succeeds. It denies on every broker or identity error. For an assessed call, the gate runs in two steps around the assessment: it first finds an existing decision, and it creates a pending approval only if the system rules keep the call for a person. In the `auto_approve` mode, a call for which all conditions of an Automatic Approval hold proceeds without the gate's second step ([20261124-212043-decision-model-assessment](adrs/20261124-212043-decision-model-assessment.md)).

**Assessor** ([20261124-212043-decision-model-assessment](adrs/20261124-212043-decision-model-assessment.md)): `internal/extproc/assessment` keeps the tool definitions of observed `tools/list` responses, builds the Assessment Context, sends one decision request, validates the answers, and selects the outcome of an assessed call. It has no broker import and no dependency on the gRPC types. The policy asks for an assessment with `aib.assessment()`; ExtProc then stops the evaluation, looks for an existing human decision, assesses the call, and evaluates the policy again with the assessment. Tool definitions stay in the memory of the process, separate for each Definition Partition and target server. The feature is disabled by default.

**Long-Poll Syncer**: One background ExtProc goroutine that receives broker approval snapshots. It uses ETags, replaces returned pair state, and retries with bounded backoff.

**PermitResolver** (Port, [ADR 048](adrs/048-authzen-delegation-pip.md)): The fourth ExtProc port, implemented in `internal/extproc/grantcontext` without broker imports. When `grant_context.enabled`, startup discovers the broker's AuthZEN metadata from the expected PDP identifier and verifies it exactly. A failed discovery is retried with a capped backoff before ExtProc listens; a mismatch or an invalid advertised endpoint stops startup. The resolver calls `POST /access/v1/evaluation` with the client assertion and caches only permits, per `(subjectToken, resourceURI)` struct key, until `requestStart + min(max-age, max_staleness)`. That deadline is computed once and is never extended by hits or singleflight. Denials and errors are never cached, and the ADR 012 token-cache stale fallback never applies. The permit cache is independent of the token cache.

**Four policy gates on one request chain**:

| Gate | Service / Boundary | Question Answered | Inputs | Config Surface | Default |
|------|--------------------|-------------------|--------|----------------|---------|
| Broker Caller Policy | Broker exchange, AuthZEN evaluation and approval boundaries | May this verified intermediary perform this operation? | Verified claims/request; OPA adds actual endpoint envelope, Service, loaded Agent labels and resolved delegation on exchange/evaluation only | `token_exchange.authorization.{type,cel,opa}` | CEL expression defaults to `true`; OPA is opt-in with no CEL fallback; `cel+opa` requires an explicit CEL expression and both must allow |
| ExtProc OPA | `extproc-token-exchange` request path | May this proxied request or MCP tool call proceed? | `OPAInput` built from ExtProc metadata, headers, and optional request body | `authorization.*` in ExtProc config | Disabled |
| ExtProc approval gate | `extproc-token-exchange` request path | May this standalone MCP tool call proceed after OPA returns `approval_required`, or after the system rules keep an assessed call for a person? | OPA action, broker-issued `principal` and `agent_id`, invocation data, and cache or broker approval state | `tool_approvals.*` in ExtProc config | Disabled |
| Broker delegation (AuthZEN) | Broker `POST /access/v1/evaluation`, consumed by the ExtProc grant-context resolver | Does the verified user's current delegation to the agent cover this resource? | Subject token, client assertion, resource URI; the same resolution as token exchange steps 2–9a | Broker: none (on with token exchange). ExtProc: `grant_context.*` | ExtProc consumer disabled |

All four gates fail closed. In ExtProc a consent denial returns 403 with the consent URL; an exact broker `client_policy_denied` decision instead returns terminal 403 JSON `access_denied` / `privileged client authorization failed`, with `Cache-Control: no-store`, no consent link and no `WWW-Authenticate`. Neither denial is cached. Caller-policy denial takes precedence over concurrent exchange errors/results and stops local OPA, approval access, header mutation and forwarding. Apart from an agent denial, other responses without consent recovery remain errors. Resolution failures and expired permits return 503. ExtProc OPA further restricts requests; the approval gate runs only for standalone MCP calls after `approval_required`, and for assessed calls. An assessment is evidence for the ExtProc OPA gate, not a fifth gate: it cannot turn a denial into a different action, and a failed assessment never lets a call proceed.

**Body input construction**: In OPA mode, ExtProc decodes each body or JSON-RPC batch element once, preserving JSON numbers with `json.Number` and the original raw bytes for `attributes.request.http.body`. MCP fields and approval invocations use the decoded value. `InputBuilder` converts Envoy-compatible headers once per request; batch elements receive independent input documents. The authorizer converts each document to `ast.Value` before policy evaluation. Header-only requests retain their separate input path, and requests without OPA do not inspect bodies.

**MCP member ambiguity**: With OPA enabled, ExtProc rejects standalone requests and batch elements with repeated JSON-RPC envelope members, including case-folded variants of `jsonrpc`, `id`, `method`, and `params`. It also rejects repeated `params.name` and `params.arguments`, including case-folded variants, before policy or approval evaluation. Unique case-insensitive spellings of these members are normalized for policy input and approval correlation, while the forwarded body remains unchanged. This keeps decisions aligned with downstream struct decoders.

#### 3.2.2. gRPC Server

**Server**: Implements Envoy's `ExternalProcessorServer` interface with:

- **Process RPC**: Streaming bidirectional RPC handling all Envoy ExtProc phases (RequestHeaders, RequestBody, ResponseHeaders, ResponseBody, RequestTrailers, ResponseTrailers)
- **RequestHeaders Phase**: Validates exchange metadata and exchanges tokens before the request body is available
- **Other Phases**: Pass-through responses with phase-specific response types; OPA evaluates buffered request bodies after a successful headers-phase exchange
- **ImmediateResponse**: A non-transient broker exchange error with `error_uri` returns HTTP 403. The response has `WWW-Authenticate: Bearer error="insufficient_scope"` and the existing JSON-RPC `-32042` URL elicitation body (`id: null`). All protocols and OPA modes use this response. The challenge includes `error_description` and `error_uri` only when their bytes match RFC 6750 §3. Other exchange failures return 500, except expired assertions and open circuits, which return 503. Missing or invalid exchange metadata also returns 503. No failure mutates downstream `Authorization`.

#### 3.2.3. Request Processing

**RequestHeaders Processing**:

1. Read `subject_token` and `resource_uri` only from `aib.tokenexchange` metadata. Reject missing or invalid values without raw-header fallback.
2. With OPA enabled, validate protocol metadata and MCP transport. For body-bearing requests, exchange before buffering the body. For header-only requests, allow OPA to decide before exchange.
3. Call `Exchanger.Exchange()` with the validated metadata values.
4. On success, replace `Authorization` with `Bearer <exchanged token>`.
5. On a non-transient broker error with `error_uri`, return the 403 challenge from the request-headers phase. A client that supports MCP step-up can discover protected-resource metadata at `/.well-known/oauth-protected-resource/mcp` when the gateway serves that separate route.

**Enabled grant context** ([ADR 048](adrs/048-authzen-delegation-pip.md) supersedes ADR 028's ordering and input schema in this mode only):

- Body-bearing requests run exchange and grant resolution concurrently in the headers phase and wait for both. Precedence: consent or caller-policy denial (403; only consent denial carries `error_uri`), resolution error (503 `service_unavailable`), exchange error (existing handling), then validate the result binding before Authorization mutation or body buffering.
- Header-only requests resolve first, then evaluate OPA, then exchange and validate the result binding only on allow, using the exact permit evaluated.
- A body-path delegation denial also carries the service-scope `insufficient_scope` challenge (and `resource_metadata` when configured) when the concurrent exchange returns `access_denied` with the same consent URL and a valid `scope`; the denial body is unchanged and header-only denials carry no challenge ([ADR 20261122-103452-virtual-service-scopes-revision-2](adrs/20261122-103452-virtual-service-scopes-revision-2.md)).
- Immediately before every OPA evaluation that receives delegation input (header-only, body, and each batch element), ExtProc requires `now < Deadline`; otherwise it returns 503 without policy evaluation, forwarding or re-resolution. It checks the same original deadline again before final forwarding: after header-only exchange, before body/batch forwarding, and before the approval gate. A body the approval gate grants is forwarded without a further deadline check, so a consumed one-time approval is never lost. Expiry returns `503 service_unavailable` / `grant context unavailable`, without a header-only Authorization mutation or body forwarding.
- `input.context` gains `principal`, `agent`, `resource`, `grant`, `permission_sets` and `granted_capabilities` from the typed permit, and `granted_permission_sets` and `granted_permission_sets_available: true` are derived from the permit. `granted_capabilities` is a required permit member ([20261127-190555-capability-model](adrs/20261127-190555-capability-model.md)): a permit without a non-empty list of `{id, canonical_id}` references, unique by both and sorted by `canonical_id`, is malformed and fails closed with 503. Disabled-mode input never carries it, so the broker is upgraded before ExtProc. The approval gate uses the exchange response's principal and agent UUID under ADR `036-extproc-approval-cache-and-gate`, after verifying they match the permit. Identity mismatch or absence fails closed with terminal API-7 503. Disabled-mode input and approval identity are unchanged.

See [ADR 036](adrs/036-extproc-metadata-token-exchange-input.md) for the metadata trust boundary and [Feature 023](specs/023-extproc-mcp-elicitation/spec.md#user-story-1-amendment---http-403-re-authentication-challenge-2026-10-26) for the response contract.

#### 3.2.4. Configuration

**Configuration Subsystem**: Separate from broker config, uses `EXTPROC_` environment prefix.

**Deployment Boundary**: ExtProc is independently deployed and is not a workload of `charts/agentic-identity-broker/`. Its `EXTPROC_*` settings and YAML file MUST NOT be added to the broker chart's ConfigMap or Deployment. Any chart that later deploys ExtProc must give it a distinct workload and configuration path, as required by ADR 011 and Constitution Principle VII.

**Config Structure**:

- **GRPCConfig**: `bind`, `port`, `max_concurrent_streams`
- **OAuth2Config**: `issuer`, `token_endpoint`, `client_id`, `client_secret`, `client_credentials_endpoint`, `client_credentials_scopes`, `client_assertion_type`, `exchange_timeout`, `tls`
- **TLSConfig**: `allow_http` (fail-closed unless true), `insecure_skip_verify`, `ca_bundle_path`
- **CacheConfig**: `default_ttl`, `max_ttl`
- **LogConfig**: `level`, `format`
- **CircuitBreakerConfig**: `max_failures`, `reset_timeout`
- **MetricsConfig**: `enabled`, `export_interval`
- **LogsConfig**: `enabled`
- **TelemetryConfig**: `enabled`, `service_name`, `resource_attributes`, `traces` (enabled, sampling_rate, propagators), `metrics` (enabled, export_interval), `logs` (enabled), `exporter` (protocol, endpoint, insecure, headers, timeout, compression)
- **ToolApprovalsConfig**: `enabled`, `url`, `long_poll_timeout_seconds`, `approval_cache_idle_ttl`, `request_timeout`, and `max_staleness`
- **AssessmentConfig** (`authorization.assessment`): `mode`, `endpoint`, `model`, `credential_file`, `request_timeout`, `max_context_bytes`, `max_listing_bytes`, `organization`, and `questions`. `questions` is a YAML value only.
- **SessionsConfig**: `extraction.http_header` sets the agent-session header.

**Validation Rules**: `Validate()` has 19 numbered base and telemetry rules. It has nine authorization rules when authorization is enabled. It has eight tool-approval rules when `tool_approvals.enabled` is true. It validates the assessment keys when `authorization.assessment.mode` is not `disabled`. The session-header rule always applies. `Validate()` collects all errors and fails early.

1. grpc.port must be 1–65535
2. grpc.bind must not be empty
3. oauth2.token_endpoint must be a valid URL with http/https scheme
4. oauth2.issuer must be a valid URL with http/https scheme
5. oauth2.client_id must not be empty
6. oauth2.client_secret must not be empty after env var expansion
7. cache.default_ttl must be a positive duration
8. Token endpoint and issuer must use https:// unless `oauth2.tls.allow_http: true`
9. cache.max_ttl must be a positive duration
10. oauth2.exchange_timeout must be a positive duration
11. log.level must be one of debug, info, warn, error
12. log.format must be one of text, json
13. oauth2.client_assertion_type must be one of id_token, access_token
14. circuit_breaker.max_failures must be >= 1
15. circuit_breaker.reset_timeout must be a positive duration
16. telemetry.exporter.endpoint must not be empty when telemetry enabled
17. telemetry.exporter.protocol must be one of grpc, http, https
18. telemetry.traces.sampling_rate must be in range [0.0, 1.0]
19. telemetry.exporter.timeout must be a positive duration when telemetry enabled

**Configuration Loading**:

- Viper-based loader with EXTPROC_ prefix
- YAML file with `${VAR}` expansion for secret injection
- Example config: `examples/config/extproc-token-exchange.yaml`

#### 3.2.5. Security Features

**Exchange outcomes**: Accepted [036-extproc-metadata-token-exchange-input.md](adrs/036-extproc-metadata-token-exchange-input.md) defines rejection, re-authentication, and forwarding outcomes. The [exchanger](internal/extproc/server/exchanger.go) can return a cached token after a transient refresh failure. The [token-cache policy conflict](docs/reference/extproc-token-cache.md#unresolved-policy-conflict) remains unresolved.

**SSRF Mitigation**: `validateResourceURI()` enforces absolute URIs with http/https schemes only.

**Token Redaction**: Bearer tokens and exchanged tokens absent from all logs and error responses.

**Client Secret Protection**: client_secret stored in memory only (config), never logged (logged as `[REDACTED]`), redacted from error responses.

**Client Assertion Refresh**: [`TokenExchanger.maybeRefreshAssertion`](internal/extproc/server/exchanger.go) refreshes assertions when remaining lifetime falls below the larger of 20% of total lifetime and 30 seconds.

**Cache Expiry**: [`TokenExchanger.runEviction` and `TokenExchanger.evictExpired`](internal/extproc/server/exchanger.go) sweep every `max(cache.default_ttl / 2, 1s)`. Success entries remain through their stale deadline. Expiry does not guarantee immediate deletion, and no capacity eviction exists. See [retention, capacity, and cleanup](docs/reference/extproc-token-cache.md#retention-capacity-and-cleanup).

**TLS Enforcement**: Token endpoint and issuer must use https:// unless `oauth2.tls.allow_http: true` (development only).

**Decision endpoint trust boundary** ([20261124-212043-decision-model-assessment](adrs/20261124-212043-decision-model-assessment.md)): While assessment is enabled, ExtProc sends the tool name and the full arguments of each assessed call, the Tool Definition, and the Organization Context to the configured decision endpoint. It sends no principal, agent, session, subject token, exchanged token, or policy text. The endpoint must use HTTPS, except under the development setting above. ExtProc authenticates with the optional `credential_file`, does not follow redirects, sends one request without a second attempt, and accepts at most 256 KiB. Of the trace headers, it sends only `traceparent`. The response is untrusted evidence: ExtProc validates each answer, and a missing, refused, or invalid answer cannot give an Automatic Approval.

**Tool definition trust boundary**: The MCP server controls its `tools/list` response. ExtProc reads that response, does not change it, and treats each definition as a claim of the server. It limits the size of a listing and of one definition, keeps the definitions of one server and one Definition Partition apart from all others, and removes them after a listing that it cannot read. Definition text and call arguments go only into the `tool` and `call` sections of the context. They never go into a question, the framing text, a broker request, or a signal.

#### 3.2.6. Performance

The [exchanger](internal/extproc/server/exchanger.go) avoids broker calls for fresh cache hits and deduplicates concurrent refreshes through singleflight.
Its background sweep takes the cache write lock, so eviction can delay concurrent cache access.
This design does not establish a universal latency or throughput guarantee.
The [ExtProc specification](specs/015-extproc-token-exchange/spec.md#success-criteria-mandatory) defines startup criteria.
The [approval-sync specification](specs/026-extproc-approval-sync/spec.md#measurable-outcomes) defines gate latency and propagation targets.
Reported performance requires measurement under the relevant workload.

#### 3.2.7. Deployment

**Entry Point**: `cmd/extproc-token-exchange/main.go` with Cobra CLI

**Binary**: `extproc-token-exchange` (single Go binary, ~24MB)

**Containerization**: `build/docker/Dockerfile.extproc` for Docker Compose integration

**Lifecycle**:

- Load configuration (fail-fast on invalid)
- Initialize logger
- Initialize telemetry provider (if enabled; bounded by exporter timeout, interruptible by signal)
- Wire slog-to-OTel bridge (if telemetry + logs enabled)
- Create TokenExchanger (acquires client assertion; credential-free transport traces outbound HTTP)
- Create gRPC server
- Register ExternalProcessorServer
- Listen on configured bind/port
- Handle graceful shutdown on signal (GracefulStop → telemetry flush with 5s deadline)

#### 3.2.8. Testing

**E2E Test Suite** (separate from main broker tests): `tests/e2e/extproc/`

- 12 acceptance tests (1:1 mapping to spec scenarios)
- Ginkgo/Gomega BDD framework
- In-process bootstrap (gRPC server + mock OAuth2 servers)
- Comprehensive coverage: token exchange, caching, singleflight, URI validation, startup validation

**Unit Tests**: `internal/extproc/server/*_test.go`, `internal/extproc/config/*_test.go`

- 50+ tests covering all paths
- RFC 8693 request/response format validation
- Client assertion acquisition and refresh
- Cache TTL capping and eviction
- Error handling and security features
- Race detector clean

**Coverage**: 79.9% (server + config packages)

**Technologies**:

- Ginkgo v2 (BDD test framework)
- Gomega (assertion library)
- `google.golang.org/grpc` (gRPC framework)
- `github.com/envoyproxy/go-control-plane` (ExtProc protocol)
- `golang.org/x/sync/singleflight` (concurrent request deduplication)

#### 3.2.9. Dependencies

**Direct**: google.golang.org/grpc, github.com/envoyproxy/go-control-plane, golang.org/x/sync/singleflight, spf13/cobra, spf13/viper

**Testing**: github.com/onsi/ginkgo/v2, github.com/onsi/gomega, httptest (standard library)

**Caches**: ExtProc keeps its caches in process. It does not connect to PostgreSQL.

#### 3.2.10. Directory Structure

```
cmd/extproc-token-exchange/
├── main.go                    # Entry point
└── root.go                    # Cobra root command, gRPC server lifecycle

internal/extproc/
├── config/
│   ├── config.go              # Configuration types
│   ├── loader.go              # Viper loader + validation
│   ├── validate.go            # Validation rules
│   └── loader_test.go         # Config tests
└── server/
    ├── server.go              # ExtProc gRPC Process RPC
    ├── exchanger.go           # TokenExchanger with cache & singleflight
    ├── server_test.go         # Server unit tests
    └── exchanger_test.go      # Exchange unit tests
├── approval/
│   ├── cache.go              # Approval cache, scope filtering, reservation, eviction
│   ├── client.go             # Broker API client
│   ├── gate.go               # Request-path approval gate
│   └── syncer.go             # ETag long-poll lifecycle

tests/e2e/extproc/
├── extproc_suite_test.go      # Ginkgo suite runner
├── token_exchange_test.go     # 12 acceptance tests
├── bootstrap/
│   └── bootstrap.go           # Server setup + mock servers
├── helpers/
│   ├── grpc_helpers.go        # gRPC utilities
│   └── matchers.go            # Gomega matchers
└── fixtures/
    ├── tokens.go              # Test token fixtures
    └── configs.go             # Configuration fixtures

examples/config/
└── extproc-token-exchange.yaml # Documented example config
```

#### 3.2.11. Telemetry Support

ExtProc leverages the broker's shared OpenTelemetry infrastructure (ADR 011, ADR 027) for distributed tracing, metrics, and log correlation. The `cmd/extproc-token-exchange/` composition layer imports `internal/adapters/telemetry` to initialize and manage the OTel provider lifecycle. The ExtProc domain and gRPC server use the global OTel tracer and meter patterns; no changes to adapter constructors are required. See ADR 027 for the cross-boundary dependency rationale and implementation approach.

## 4. Data Stores

PostgreSQL stores broker application state in all environments. AWS KMS holds the root encryption key, not application records.

### 4.1. PostgreSQL application store

Name: Broker transactional store

Type: PostgreSQL, accessed through sqlx repositories

Purpose: Persists agents, services, encrypted service-account credentials, capability groups, permission sets, user grants, encrypted third-party sessions, hashed agent credentials, encrypted signing keys, authorization codes, and tool approvals. The runtime account has data permissions; the separate migration job has schema permissions.

Key tables: `agents`, `thirdparty_oauth2_services`, `service_accounts` (migration `050`; `ON DELETE RESTRICT` to its service), `capability_groups`, `capabilities`, `capability_service_scopes`, `permission_sets`, `permission_set_capabilities`, `agent_service_account_links` (migration `061`), `user_grants`, `user_sessions`, `client_credentials`, `signing_keys`, `authorization_codes`, `tool_approvals`, `approval_sync_state`.

Capability model (migrations `055`–`057`, [20261127-190555-capability-model](adrs/20261127-190555-capability-model.md)):

- `capability_groups` owns `capabilities` (`ON DELETE CASCADE`). A capability's `canonical_id` is required and globally unique. `capability_service_scopes` holds one row per service of a capability, with its scopes as JSONB, `ON DELETE CASCADE` to the capability and `ON DELETE RESTRICT` to the service.
- `permission_set_capabilities` replaces `permission_set_service_scopes`. It holds a set's ordered capability entries with their requirement type, `ON DELETE CASCADE` to the set and `ON DELETE RESTRICT` to the capability.
- `agents.permission_sets[]` JSONB elements may carry `capabilities[]` (`{capability_id, requirement_type}`). `user_grants.granted_permission_sets[]` elements carry `granted_capability_ids[]` in place of `included_service_ids`.
- The `user_grant_included_services` view derives each grant entry's included services from its granted capabilities. It is the only SQL form of that rule and stores nothing. It has no `DISTINCT`, so PostgreSQL can apply a reader's principal filter inside it; readers deduplicate the rows themselves.

Capability aggregate invariants:

| Change | Behavior |
|---|---|
| Delete a capability group, or omit a capability in a group `PUT` | `409` while a permission set includes, or an active grant holds, an affected capability; otherwise the group or capability is removed with its service scopes |
| Add or remove a service of an existing capability | `400`; only its scopes within each service may change |
| Update a permission set and drop a capability | `409` when an agent entry lists it or an agent's service requirement loses its last covering capability; allowed when only grants hold it, and exchange for those grants then fails closed with the missing-permission-set response |
| Update a permission set and make a capability mandatory | `409` when an agent entry marks it optional |
| Agents that declare a set change during the set update | `409` (serializable re-check of agent IDs and `updated_at`) |
| Delete a service | Blocked while any capability service scope references it (`RESTRICT`) |

`agents`, `thirdparty_oauth2_services`, `permission_sets`, `service_accounts`, `capability_groups`, and `capabilities` each carry `labels` and `annotations` columns: `JSONB NOT NULL DEFAULT '{}'`, constrained to JSON objects (migrations `051`, `052` and `058`, ADRs `20261127-130441-object-labels-annotations` and `20261211-142229-capability-object-metadata`). They hold Object Metadata and are read in the same row scans as the rest of each entity. No index covers them.

Client identity (migrations `062` and `063`, [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)):

- `thirdparty_oauth2_services.client_identity_epoch` (`BIGINT NOT NULL DEFAULT 0`) is the Client Identity Epoch. Only an Admin update that changes the effective stored client ID increments it.
- `service_client_identity_changes` is append-only: one row `(service_id, epoch, client_id, changed_at)` per such change, primary key `(service_id, epoch)`, `ON DELETE CASCADE` to the service. The same transaction writes it with the service row.
- `user_sessions.client_identity_epoch` (`NULL` reads as 0) records the epoch under which the session was established. `user_sessions.client_id_invalidated_at` records a Client-ID Invalidation detected at use or by migration `063`. Only a new callback generation writes either column back.
- Every session read derives the Client-ID Invalidation from the service's stored client ID and the history rows after the session's epoch, in the same statement. Usability predicates and the expiry queries exclude it; the health count reports it as not refreshable. No Admin write touches session rows, and no session read locks a service or history row.

### 4.1.1. Kind-qualified ownership and transitions

Atomic migrations `059_principal_kind`, `060_user_grant_version`,
`061_agent_service_account_links` and `064_service_account_sessions` extend the shared store:

| State | Identity and integrity |
|---|---|
| `user_grants` | Required `principal_kind` (`human`/`agent`, no default); unique `(principal_kind, principal, agent_id)`; agent kind checks `principal = agent_id::text`; `version >= 1` starts at 1 and committed row changes increment it for both kinds |
| `user_sessions` | Required kind with no default; unique `(principal_kind, principal, service_id)`; generated `principal_agent_id` for agent kind requires canonical UUID principal text and references `agents(id) ON DELETE CASCADE`; human rows have no agent-owner reference. Since `064`: `service_account_id`, `service_account_version` (≥ 1) and `requested_scopes` are required on agent rows and forbidden on human rows (`chk_user_sessions_service_account_source`); an agent row carries no refresh token; composite `(service_account_id, service_id)` FK to `service_accounts(id, service_id)` with `ON DELETE CASCADE`; partial index on `service_account_id` |
| `agent_service_account_links` | Primary key `(agent_id, service_id)`; Agent-owned, cascading on Agent deletion; composite `(service_account_id, service_id)` FK to `service_accounts(id, service_id)` with `ON DELETE RESTRICT` |

Existing grant/session rows migrate as human without changing content or ciphertext. Kind is
never inferred from UUID-shaped text. Human CRUD, ID lookups, queries, locked callbacks,
refresh/sweep/health paths explicitly filter human kind in storage and reject wrong-kind entity
writes. Agent Grant CRUD uses its separate fixed-kind port. Foreground/background coalescing
and locked owner lookups include kind; encryption AAD stays exactly `service_id`.
Agent-kind session rows are Service Account Sessions, written only through
`ServiceAccountSessionRepository` and removed through `ServiceAccountSessionSweepRepository`;
they keep the generated canonical-UUID owner/FK/cascade shape. Migration `064` deletes any
agent-kind session that predates it, because such a row has no source account. Its down
direction deletes service-account sessions and never changes a row's kind; nothing is lost,
because the next exchange obtains the token again. The new columns are nullable, so a
kind-aware broker of the previous release keeps working on schema `064` and the upgrade can
roll ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

[Focused storage ports](internal/ports/storage.go) avoid an all-purpose grant/session interface:

| Port | Methods / scope |
|---|---|
| `AgentGrantRepository` | 3: Get, revision-checked Save and Delete; agent-kind only |
| `AgentGrantAgentReader` | 2: Get/GetByCanonicalID; read-only Agent definitions |
| `AgentDefinitionSnapshotReader` | 1: GetWithServiceAccountLinks; one Agent's definition and account links in one statement, no client URIs |
| `ServiceAccountCeilingReader` | 1: common-snapshot GetCeilings; no credential columns |
| `ServiceAccountLinkRepository` | 1: IsLinked; independent of grant existence/expiry |
| `UserGrantRepository` / `UserGrantQueryRepository` | 6 lifecycle/ID / 5 principal-query methods; human-only |
| `UserSessionRepository` / `UserSessionQueryRepository` | 6 lifecycle/point-read / 4 listing methods; human-only |
| `ServiceAccountSessionRepository` | 2: FindByAgentAndService, WithLockedServiceAccountSession (advisory lock over kind, agent and service); agent-kind only |
| `ServiceAccountSessionSweepRepository` | 2: ListServiceAccountSessions (no token columns), DeleteUnchanged (conditional on `updated_at`); agent-kind only |
| `UserSessionRefreshRepository`, `UserSessionExpiryRepository`, `UserSessionHealthRepository` | Separate one-method human-only ports |
| `ServiceSessionReferenceCounter`, `PermissionSetGrantReferenceCounter`, `CapabilityGrantReferenceCounter` | Independently injected one-method **all-kind** protection counts; sessions include expired rows, grant counters retain their active-grant semantics |

Each new/narrowed interface has at most seven methods, without recombining wide interfaces by
embedding. Existing provider/permission-set protection SQL also counts all kinds. The reflection
inventory requires an executed same-text human/agent isolation matrix case for every human
port method, including query ports and callbacks; the protection counters are tested separately.

`(GrantID, Version)` is the authoritative stored Grant Revision; `updated_at` is timestamp
metadata, not a second authority. Agent permits and gateway exchange-result reuse bind to
both components, including the incarnation, under
[20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md). The partial supersession of
`048-authzen-delegation-pip` §10 by
[20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md)
is limited to that **agent-kind revision binding**. Current human Grant Context/wire
`updated_at` projections and every other principal/agent/scope identity check remain unchanged.

**Drained transition (approved D3; research R18)**: Drain requests and stop **all** old
kind-unaware brokers and broker jobs sharing the database before applying `059`–`061`.
Keep brokers stopped during migration; start only kind-aware, schema-compatible binaries
afterward. This is a planned availability interruption, not a rolling upgrade. Mixed-version
coexistence, including old read-only brokers, is unsupported. Failed old inserts do not isolate
old readers/deleters, and SQL does not enforce the operational drain.

Binary rollback retaining schema `061` requires a compatible kind-aware binary. Returning to
a kind-unaware release requires all brokers/jobs stopped, an agent-kind grant/session absence
preflight **before any down migration**, then `061`/`060`/guarded `059` down to verified `058`
before old binaries restart. `059` down holds `ACCESS EXCLUSIVE` locks on both ownership
tables from its agent-row guard through DDL/transaction end; it refuses either kind of
agent-owned row rather than merging identities. Do not bypass failed preflights/guards; retain
a compatible release or explicitly clean up agent-owned rows. Keep brokers stopped after any
partial down failure. `061` down loses saved account choices; links must be re-established
after re-upgrade. Transition validation procedures belong in the
[feature quickstart](specs/20261211-122920-agent-grants-account-links/quickstart.md#4-validate-the-upgrade-and-rollback-boundary),
not an additional operational runbook in `docs/`.

### 4.2. DynamoDB branch-key store

Name: AWS Encryption SDK branch-key store

Type: DynamoDB table keyed by `branch-key-id` and `type` (ADR 010)

Purpose: Stores branch-key records for the KMS hierarchical keyring. The broker caches active branch keys in memory and uses fresh data keys to encrypt individual values (ADR 009). This table does not store grants or user sessions.

### 4.3. Domain event ledger

The builder installs a ledger handler after the context and principal policy handlers when `domain_events.enabled` is true. It stores typed domain-event audit records after the mutation commits, outside the mutation transaction. The PostgreSQL adapter appends records and deletes them after the retention period. The builder runs retention in each enabled broker replica. The ledger is disabled by default.
Each retention run fixes its cutoff from the clock that assigns `recorded_at`. PostgreSQL retention uses the database clock.

The consent package declares `GrantRevoked` for `consent.grant.revoked`, the first stored event. Consent uses the same event whether refresh cleanup succeeds or fails. The ledger has one reader, the owner-scoped activity read. It has no UI and no SSF delivery.

**Owner-scoped read**: `internal/domain/activity` is the only consumer that reads the ledger. Its service answers `GET /api/me/activity` through the handler in `internal/adapters/http/handlers/activity` and reads through the port `DomainEventOwnerReader`. The service decides ownership, eligibility, and the attributes that leave the broker. The handler parses the request and writes the response.
An occurrence belongs to a user only when its stored principal is equal to the principal policy's rendering of the authenticated principal (`ports.PrincipalPolicy`). The comparison is exact and literal. An occurrence without a principal belongs to no user, and the actor gives no ownership.
An occurrence is eligible only when this build declares its event, the declaration marks the event owner-visible, and the event is a Supported Activity Event. Only eligible identifiers reach the storage query, so a hidden occurrence uses no page slot.
An Activity Entry holds only allowed, form-checked attributes. The stored attribute document never leaves the broker. A read looks up no name and records no domain event.
Activity is available only while `domain_events.enabled` is true and the principal policy is declared owner-matchable. Otherwise every authenticated request gets `404`, before query validation.

**Principal policy change** (ADR `20261216-071624-activity-owner-matching-and-pagination`): A ledger row holds no mark of the policy that rendered its principal. A value from one policy can equal the value of another person under a different policy. Replicas share the ledger, and an older replica reads every row under its own policy. A change of the principal policy therefore ships in two releases. Release 1 sets the declaration `principalPolicyOwnerMatchable` in `internal/adapters/telemetry` to `false` and changes nothing else. Activity is then unavailable for every user. Release 1 runs on every replica before release 2 changes the policy. A rollback to a build before release 1 is not permitted while the ledger holds a row that the new policy rendered.
The change that declares the new policy owner-matchable must first decide how rows from before the change are matched. A guard test fails when the policy changes a principal while the declaration is `true`. The test checks a table of principals only, so a reviewer of a policy change must apply this rule.

**Principal continuity** (ADR `20261216-071624-activity-owner-matching-and-pagination`): Owner matching assumes that a principal value identifies the same person while the ledger holds a row with that value. Grants and sessions depend on the same rule. The configured principal source gives the value: the pre-authentication header, or the JWT issuer and `claim_extraction.principal_expression`. Before an operator changes that source, the operator confirms that each value still identifies the same person. Otherwise, the operator deletes the stored data of each value that the new source can give to another person. The broker cannot detect such a change.

**Pagination convention** (ADR `20261216-071624-activity-owner-matching-and-pagination`): The activity read is the first paginated operation of the end-user API. Later paginated operations of that API use the same form: the query parameters `limit` and `cursor`, the entries under `data`, and an optional `next_cursor` that is present exactly when a further page exists. The cursor is opaque to clients. A limit out of range is rejected, not clamped. The order is keyset order, so a new entry does not shift later pages.

Consent reads the operator-defined names of the agent, granted permission sets, and included services in one read after grant deletion. It stores the names as Event References in the audit record. Missing objects and failed reads leave no reference. Later renames and deletions do not change stored names.

A process stop between commit and logging can lose the event without a failure metric. A timed-out append has an unknown outcome and can still commit. These are accepted limits, not transactional delivery guarantees.

Non-functional requirements remain in the [success criteria](specs/20261118-125900-domain-event-ledger/spec.md#success-criteria-mandatory), [configuration contract](specs/20261118-125900-domain-event-ledger/contracts/configuration.md), [storage and retention contract](specs/20261118-125900-domain-event-ledger/contracts/ports.md), and [observability contract](specs/20261118-125900-domain-event-ledger/contracts/observability.md).
[20261118-125900-domain-events-as-typed-log-records](adrs/20261118-125900-domain-events-as-typed-log-records.md) governs principal policy, post-commit persistence, and the accepted loss window.
[20261202-115313-domain-event-references](adrs/20261202-115313-domain-event-references.md) governs reference shape, limits, and consumer disclosure.

## 5. External Integrations / APIs

**API versioning**: OpenAPI `info.version` identifies each API contract separately from broker release tags. A confirmed breaking change increments the affected API's major version on the existing route unless an approved decision creates a new endpoint. The RFC 8693 `error_uri` remains an optional broker-selected action URI. Changing its target within the documented recovery purpose kept End-User API `1.0.0` at the time of [044-service-specific-session-recovery-url](adrs/044-service-specific-session-recovery-url.md). Admin API versioning is separate.

**End-User API 2.0.0 (issue #367)** replaces the published `1.2.0` contract on the existing `/oauth2/token` route. Human-category local impersonation now denies an active grant when browser consent prerequisites are not ready. Every human consent denial, including a missing or expired delegation that 1.x answered with `403 access_denied`, returns RFC 6749 `400 invalid_grant` with the consent `error_uri` and no `WWW-Authenticate` header. This changes a formerly successful issuance and an existing error code, so it is a breaking contract change, not an additive error. Existing 1.x clients must handle `invalid_grant` with `error_uri`, open the consent URI, and retry only after user action. Third-party token exchange and agent-subject issuance keep their established behavior. [20261120-145501-human-impersonation-consent-status](adrs/20261120-145501-human-impersonation-consent-status.md) records the approval and protocol boundary.

**End-User API 3.0.0 (issue #388)** replaces `2.5.0` on the existing routes. Two released behaviors change. A third-party token exchange for an unexpired, unrejected session after an Admin client-ID change returns `400 invalid_grant` with the service-page recovery `error_uri` and `scope` instead of the stored access token. `POST /api/third-party/{serviceId}/session/refresh` returns `409 refresh_unavailable` instead of `500 internal_error` on first detection of a changed client-ID file. No response shape or error code is added. Clients must handle `invalid_grant` with `error_uri` for sessions that worked before, and must treat `requires_reauthentication` as covering Client-ID Invalidation. [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md) records the decision, which the maintainer confirmed on 2026-12-12.

**End-User API 2.3.0 (issue #579)** is additive. The AuthZEN permit's `GrantContext` gains the required member `granted_capabilities`, one `{id, canonical_id}` reference per granted capability, de-duplicated and sorted by `canonical_id`. Every other member, the denial codes and the token-exchange response are unchanged ([20261127-190555-capability-model](adrs/20261127-190555-capability-model.md)).

**End-User API 2.4.0 (issues #525 and #526)** is additive. It adds `GET /api/me/activity`, the owner-scoped read of the domain event ledger, with the schemas `ActivityPage`, `ActivityEntry`, `GrantRevokedActivityAttributes`, and `EventReference`. The operation returns the signed-in user's `consent.grant.revoked` entries, newest first, in pages of at most 100. It returns `404` when activity is not offered and rejects every query parameter that it does not define. Existing operations and schemas are unchanged. The [ledger design](#43-domain-event-ledger) states the read rules and the pagination convention of the end-user API.

**End-User API 2.5.0 (issue #753)** is additive. Both hosted CIMD metadata variants gain `client_name`, which the MCP authorization specification requires. The broker sets it from `third_party_oauth2.client_name` and omits it when that is blank, so the schema marks it optional. Client IDs, callbacks, authentication methods and every other member are unchanged ([20261217-082004-cimd-document-client-name](adrs/20261217-082004-cimd-document-client-name.md)).

**End-User API 3.1.0 (issue #473)** adds `subject_category` to permits, delegation denials and third-party exchange responses; answers an agent-subject token in the delegation check with a permit or a denial instead of `400`; makes the permit's `subject` and the denial's `reason_user` optional, omitted only for agent subjects; adds `grant.version` to agent permits and the denial codes `grant_stale`, `account_link_missing`, `account_ceiling_exceeded` and `account_kind_unsupported`; and returns a linked service account's token for an agent-subject exchange, without `principal` and `scope`, with agent-subject refusals carrying `subject_category: agent` and no `error_uri` ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**End-User API 3.3.0 (issue #458)** adds the opt-in OPA caller-policy denial variant to AuthZEN HTTP 200 and OPA fault HTTP 503; existing permit/consent-denial schemas, CEL statuses, token wire format, approval statuses, Admin API and request shapes are unchanged. Approval create/sync authenticate with the dedicated client-assertion trust anchor before the selected CEL/OPA policy. The ExtProc terminal response is downstream, not a broker route. Supplied approval: [mjungsbluth, 2026-12-11T20:13:50Z](https://github.com/zalando-incubator/agentic-identity-broker/pull/726#issuecomment-7629785155), recorded in [20261211-131810-opa-token-exchange-authorization](adrs/20261211-131810-opa-token-exchange-authorization.md).

**End-User API 3.3.1** changes descriptions only. The text by policy type covers the type `cel+opa`, whose CEL stage answers as `cel` and whose OPA stage answers as `opa`. Paths, schemas, statuses and examples are unchanged. The user confirmed it on 2026-12-23; [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) records the decision.

**End-User API 3.4.0** is additive. Each approval sync summary gains the required member `reviewed_argument_names`, the sorted names of the arguments that the user reviewed. ExtProc uses it so that an approval does not cover a new argument. Requests, statuses and other schemas are unchanged. The user asked for this change on 2026-12-27; [20261227-072128-approval-covers-reviewed-arguments](adrs/20261227-072128-approval-covers-reviewed-arguments.md) records the decision.

**End-User API 2.1.0 (Feature 055)** adds the approved Feature 055 contract on top of `2.0.0`: virtual scopes, protected consent continuation, requested-service coverage and the additive service-session detail read. Changing the recovery `error_uri` target to the service page stays within its documented recovery purpose. [20261106-141214-service-session-recovery-return](adrs/20261106-141214-service-session-recovery-return.md) and [20261106-141214-virtual-service-scopes](adrs/20261106-141214-virtual-service-scopes.md) record those decisions.

The broker's external integrations have distinct owners:

| Integration | Contract and source |
|---|---|
| Third-party OAuth2 providers | Session authorization and token exchange in the [end-user API](api/enduser/openapi.yaml) |
| Upstream OAuth2 authorization server | Proxy and hybrid modes under [014-oauth2-server-mode.md](adrs/014-oauth2-server-mode.md) |
| JWKS endpoints | Key retrieval and caching under [008-token-exchange-jwks-adapter-pattern.md](adrs/008-token-exchange-jwks-adapter-pattern.md) |
| Client ID Metadata Documents | Metadata retrieval under [015-cimd-fetcher-architecture.md](adrs/015-cimd-fetcher-architecture.md) |
| AWS KMS and DynamoDB | Encryption resources under [010-cdk-encryption-infrastructure.md](adrs/010-cdk-encryption-infrastructure.md) |
| Gateway ExtProc protocol | Standalone gRPC processing under [011-extproc-standalone-binary.md](adrs/011-extproc-standalone-binary.md) |
| Open Policy Agent | Independent embedded broker consumers under [20261211-131810-opa-token-exchange-authorization](adrs/20261211-131810-opa-token-exchange-authorization.md) and standalone ExtProc authorization under [028-opa-extproc-authorization](adrs/028-opa-extproc-authorization.md) |
| OpenTelemetry collector | Configurable export under [011-opentelemetry-provider-pattern.md](adrs/011-opentelemetry-provider-pattern.md) |

The [end-user](api/enduser/openapi.yaml) and [admin](api/admin/openapi.yaml) OpenAPI files define public HTTP contracts.
The [constitution, Principles IV and X](.specify/memory/constitution.md) requires stakeholder approval before API changes.
Released breaking changes require a major version bump or a new endpoint, not an undocumented route change.

**Admin API 3.0.0 (feature 055, approved)** replaces released `2.1.0`
on the existing routes. Unique/non-empty external IDs introduce intentional `409 conflict` and
`400 validation failed` outcomes on existing writes; filtered GET keeps its array shape with
zero or one result. Shared URI ordering is also an approved contract change; timestamps keep
the whole-second presentation of 2.1.0. No versioned compatibility route is added, and the end-user and ExtProc contracts are
unchanged. Migration `047` and consumer adaptation precede deployment. The contract version is
not a broker release announcement. [ADR 047](adrs/047-unique-agent-external-id-reconcile.md) cites the
maintainer approval.

**Admin API 3.1.0 (issue #471)** is additive. It adds create, list, read, update, delete and
status for service accounts under `/api/services/{service-id}/service-accounts`, with strong
ETags of the stored version and an optional `If-Match`. The ETag versions the stored account,
not the derived `status`, which can change at credential expiry without a write. As with
discovery status, status and failure reason appear only on the service-account status resource,
which has no ETag; the account representation holds stored state only. `DELETE /api/services/{service-id}` gains one cause for its
existing `409`: a service that holds a service account. No existing request or successful
response changes, and the end-user and ExtProc contracts are unchanged. The maintainer confirms
the contract in the review of the PR that introduces it
([20261125-154231-service-accounts-stored-jwt.md](adrs/20261125-154231-service-accounts-stored-jwt.md)).

**Admin API 4.0.0 (issue #579)** replaces `3.3.0` on the existing routes without a compatibility
route. It adds `/api/capability-groups` with nested capabilities, replaces permission-set
`service_scopes` with required `capabilities[]` (responses keep `service_scopes` as a deprecated,
read-only field derived from the capabilities; writes ignore it), and adds the optional `capabilities[]` to agent permission-set entries. Permission-set
`metadata` is unchanged. Migrations `055`–`057` convert stored sets and
grants without broadening any grant
([20261127-190555-capability-model](adrs/20261127-190555-capability-model.md)).

**Admin API 4.1.0 (issue #730)** is additive. Capability groups and each of their capabilities
gain the optional `metadata` member. A group `POST` or `PUT` replaces every metadata value in
full, a capability's rejection message starts with `capabilities[<index>]: `, and a
capability-group body is limited to 512 KiB. Capability metadata
has no runtime effect and never appears in permission-set entries or the End-User API. Migration `058` adds the columns
([20261211-142229-capability-object-metadata](adrs/20261211-142229-capability-object-metadata.md)).

**Admin API 4.3.0 (issue #473)** is additive: the session sweep result gains `service_account_sessions_removed`, the service-account sessions removed because the agent grant is missing or expired or the account link changed.

**Admin API 4.2.0 (issue #472)** is additive: admin-only
`PUT/GET/DELETE /api/agents/{agent-id}/self-grant`, with `201` creation, `200` read/replacement,
`204` deletion, strong incarnation-safe ETags and optional `If-Match` (`400` malformed,
`412` stale). Responses render saved UUID selections only; canonical input references still
resolve. Agent reads/create/update/reconciliation gain the UUID-to-UUID `service_account_links`
map; omission/null clears links on replacement. Service-account deletion's `409` names Agent
links rather than grant bindings. End-user API and current human runtime/wire contracts remain
unchanged. See [the admin usage guide](docs/guides/manage-agents-and-services.md#grant-an-agent-capabilities-for-its-own-use)
and [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md).

## 6. Deployment & Infrastructure

The [broker Helm chart](charts/agentic-identity-broker/templates/deployment.yaml) deploys the broker, not ExtProc.
Its [migration job](charts/agentic-identity-broker/templates/job-migrate.yaml) uses a separate image when PostgreSQL migrations are enabled.
Accepted [009-separate-migration-docker-image.md](adrs/009-separate-migration-docker-image.md) defines this separation.

The container definitions are [Dockerfile](build/docker/Dockerfile), [Dockerfile.migrate](build/docker/Dockerfile.migrate), and [Dockerfile.extproc](build/docker/Dockerfile.extproc).
The [justfile](justfile) owns build recipes.
The [Compose configuration](docker-compose.yml) provides the local multi-service environment.
The [CDK stack](infra/cdk/stack.go) defines encryption resources, not a complete broker hosting platform.
Accepted [030-vendor-neutral-oidc-trust.md](adrs/030-vendor-neutral-oidc-trust.md) governs its OIDC trust configuration.

The [CI workflow](.github/workflows/ci.yml), [release workflow](.github/workflows/release.yml), and [delivery configuration](delivery.yaml) define automation.
The [telemetry configuration reference](docs/configuration.md) and [011-opentelemetry-provider-pattern.md](adrs/011-opentelemetry-provider-pattern.md) describe optional OpenTelemetry export.
The repository does not prescribe a universal monitoring backend.

Workload-identity verification must cover the [deployment guide](docs/deployment/kubernetes-irsa.md), [service-account template](charts/agentic-identity-broker/templates/serviceaccount.yaml), and [CDK trust policy](infra/cdk/stack.go).
Configuration alone does not prove that a deployed pod can assume the intended role.

## 7. Security Considerations

The [security assurance case](docs/resources/assurance-case.md) records the assets, attackers, trust boundaries, secure design controls, and weakness-to-verification mapping. [Security posture](docs/resources/security.md) gives the operator-facing summary.

- **Authentication:** The trusted proxy authenticates end users and injects `X-Remote-User`. It restricts port 14000 to administrators. The broker validates signed machine client assertions and subject tokens for token exchange.
- **Authorization:** Domain services check principal ownership and active delegation. Machine and browser approval endpoints have distinct authentication rules under ADR 018. Subject-token approval endpoints reject agent-subject tokens with `403 forbidden` through the same detector as third-party exchange (ADR 045 decision 6a).
- **Encryption:** Production uses AWS KMS and DynamoDB branch keys to encrypt secrets, sessions, and signing-key material before PostgreSQL storage. Failed encryption or decryption has no plaintext fallback. TLS termination and private backend connectivity are deployment responsibilities.
- **Outbound discovery:** The guarded client validates public HTTPS destinations, disables redirects and proxies, and blocks private resolved addresses before connection. It handles resource discovery, registration, and discovery-backed token calls. Direct `metadata_url` selects an administrator-provided authorization-server metadata endpoint and retains the older shared transport and fallback. The 10-second attempt deadline and 256-KiB response limit apply to resource discovery and registration. Audit events contain no credentials or raw remote bodies.
- **Verification:** The required `CI gate` runs E2E suites for consent, approval, OAuth2, and token exchange, plus dependency review on pull requests. CodeQL analyzes Go and JavaScript/TypeScript on pull requests. A separate scheduled security workflow runs gosec, govulncheck, and OSV-Scanner. Parser fuzzing is scheduled separately.

## 8. Development & Testing Environment

The [contributor guide](CONTRIBUTING.md) documents local startup and prerequisites.
The [justfile](justfile) defines commands and their dependencies, including the full `just verify` gate.
The [Go manifest](go.mod) and [frontend manifest](web/package.json) define test and quality-tool dependencies.
The [E2E guide](tests/e2e/README.md) explains acceptance suites.
The [storage integration guide](tests/integration/storage/README.md) distinguishes self-contained tests from PostgreSQL-backed tests.

## 9. Open Architecture Questions

These items require review or evidence, not approval by documentation cleanup:

- **JWT pre-authentication policy:** The [unsigned-subject exception](adrs/031-unverified-subject-unsigned-jwt.md) does not authorize unsigned end-user pre-authentication. [Constitution I](.specify/memory/constitution.md#i-security-first-development) governs signature verification.
- **Workload identity:** Deployment evidence must prove the [CDK-to-pod identity contract](docs/deployment/kubernetes-irsa.md), not only infrastructure configuration.
- **Frontend verification:** The [frontend suite instructions](tests/e2e/frontend/AGENTS.md) document development-test constraints. [Constitution XI](.specify/memory/constitution.md#xi-design-system-compliance--consistency) requires accessibility checks in the single light theme.

## 10. Architecture Decision Records (ADRs)

Full filenames identify decisions because ADR numbers are not unique.
New ADRs use a `YYYYMMDD-HHMMSS-<slug>.md` file name; existing `NNN-<slug>.md` ADRs keep their names.
New or changed references use the full file stem, prefix and slug together.
The status column reflects each linked file's decision status, not its implementation progress.
ADRs are never proposed: the pull request that adds an ADR is its proposal, and merging it accepts the ADR under [Constitution II](.specify/memory/constitution.md#ii-architecture-documentation--decision-records).
Partial supersessions and amendments apply only to the subjects named in those decisions.

| Decision file | Status | Scope or later decision |
|---|---|---|
| [002-configuration-libraries.md](adrs/002-configuration-libraries.md) | Accepted | Viper, Cobra, and godotenv |
| [003-chi-framework.md](adrs/003-chi-framework.md) | Accepted | HTTP routing |
| [004-dual-server-isolation.md](adrs/004-dual-server-isolation.md) | Accepted | Separate end-user and admin listeners |
| [004-storage-layer-architecture](adrs/004-storage-layer-architecture.md) | Accepted, partly superseded | Segregated storage ports and `sqlx`. Backend selection superseded by [20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md) |
| [005-spa-serving-pattern.md](adrs/005-spa-serving-pattern.md) | Accepted, partly superseded | Mount, build paths, and SPA configuration replaced by [035-root-mounted-spa.md](adrs/035-root-mounted-spa.md) |
| [006-frontend-stack.md](adrs/006-frontend-stack.md) | Accepted | Frontend stack decision. Current versions are in [web/package.json](web/package.json) |
| [007-e2e-testing-with-ginkgo](adrs/007-e2e-testing-with-ginkgo.md) | Accepted, partly superseded | Ginkgo acceptance tests. Database setup superseded by [20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md) |
| [008-encryption-context-optimization.md](adrs/008-encryption-context-optimization.md) | Accepted, amended | Single-subject context. Amendment adds `kid` for non-session assets |
| [008-token-exchange-jwks-adapter-pattern.md](adrs/008-token-exchange-jwks-adapter-pattern.md) | Accepted | JWKS retrieval and caching |
| [009-cel-for-authorization-policies.md](adrs/009-cel-for-authorization-policies.md) | Accepted, partly superseded | CEL authorization and claim extraction. The `opa` reservation for impersonation rules is superseded by [20261121-061324-opa-impersonation-authorization.md](adrs/20261121-061324-opa-impersonation-authorization.md) |
| [009-envelope-encryption-design.md](adrs/009-envelope-encryption-design.md) | Accepted, configuration clarified | Original configuration is historical. See its implementation note and the amendment in [008-encryption-context-optimization.md](adrs/008-encryption-context-optimization.md) |
| [009-separate-migration-docker-image.md](adrs/009-separate-migration-docker-image.md) | Accepted | Separate migration image |
| [010-cdk-encryption-infrastructure.md](adrs/010-cdk-encryption-infrastructure.md) | Accepted | Encryption infrastructure. OIDC trust clarified by [030-vendor-neutral-oidc-trust.md](adrs/030-vendor-neutral-oidc-trust.md) |
| [011-extproc-standalone-binary.md](adrs/011-extproc-standalone-binary.md) | Accepted | Separate ExtProc process and configuration |
| [011-opentelemetry-provider-pattern.md](adrs/011-opentelemetry-provider-pattern.md) | Accepted | Broker telemetry lifecycle |
| [012-encryption-layer-separation.md](adrs/012-encryption-layer-separation.md) | Accepted, partly superseded | Two-state `Secret` description replaced by [036-public-client-token-endpoint-auth.md](adrs/036-public-client-token-endpoint-auth.md) |
| [012-extproc-in-memory-token-cache.md](adrs/012-extproc-in-memory-token-cache.md) | Accepted | In-memory token cache, singleflight refresh, periodic eviction, and maximum TTL |
| [013-strongly-typed-entity-ids.md](adrs/013-strongly-typed-entity-ids.md) | Accepted | Typed entity identifiers |
| [014-long-poll-listen-notify.md](adrs/014-long-poll-listen-notify.md) | Accepted | Broker approval long polling and PostgreSQL notifications |
| [014-oauth2-server-mode.md](adrs/014-oauth2-server-mode.md) | Accepted | Proxy, local, and hybrid OAuth2 modes |
| [015-cimd-fetcher-architecture.md](adrs/015-cimd-fetcher-architecture.md) | Accepted | CIMD fetch boundary |
| [016-authorization-session-anti-spoofing.md](adrs/016-authorization-session-anti-spoofing.md) | Accepted, amended | Amendment extends sealed authorization sessions to all modes |
| [017-optional-agent-client-id.md](adrs/017-optional-agent-client-id.md) | Accepted | Optional agent client ID |
| [018-approval-endpoint-auth-boundaries.md](adrs/018-approval-endpoint-auth-boundaries.md) | Accepted | Browser and machine approval authentication |
| [027-extproc-telemetry-shared-dependency.md](adrs/027-extproc-telemetry-shared-dependency.md) | Accepted | ExtProc telemetry dependencies |
| [028-opa-extproc-authorization.md](adrs/028-opa-extproc-authorization.md) | Accepted, amended; partially superseded by ADR 048 | Amendment requires MCP `target_server_name`; ADR 048 §§4–5 supersedes ordering and input schema only with grant context enabled; `20261124-212043-decision-model-assessment` supersedes in part the processing flow and adds the policy function `aib.assessment()` |
| [029-token-exchange-client-assertion-trust-anchor.md](adrs/029-token-exchange-client-assertion-trust-anchor.md) | Accepted | Dedicated client-assertion trust anchor |
| [030-normalize-protected-resources.md](adrs/030-normalize-protected-resources.md) | Accepted | Normalized protected-resource children |
| [030-vendor-neutral-oidc-trust.md](adrs/030-vendor-neutral-oidc-trust.md) | Accepted | Parameterized OIDC trust |
| [031-unverified-subject-unsigned-jwt.md](adrs/031-unverified-subject-unsigned-jwt.md) | Accepted, partly superseded | Bounded local-impersonation subject exception under Constitution I. Controls 3 and 4 do not apply to OPA rules under [20261121-061324-opa-impersonation-authorization.md](adrs/20261121-061324-opa-impersonation-authorization.md) |
| [032-impersonation-requires-user-delegation.md](adrs/032-impersonation-requires-user-delegation.md) | Accepted, partly superseded | Human delegation required. Decisions 1–2 partly superseded by [045-agent-subject-impersonation.md](adrs/045-agent-subject-impersonation.md) for agent-category requests |
| [033-request-security-context-propagation.md](adrs/033-request-security-context-propagation.md) | Accepted, partly superseded | § 3 for agent subjects (anonymous actor) by [20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md). Request security context and audit identity |
| [034-audience-absent-impersonation-credentials.md](adrs/034-audience-absent-impersonation-credentials.md) | Accepted, partly superseded | Explicit absent-audience policy. Control 3 does not apply to OPA rules under [20261121-061324-opa-impersonation-authorization.md](adrs/20261121-061324-opa-impersonation-authorization.md) |
| [035-root-mounted-spa.md](adrs/035-root-mounted-spa.md) | Accepted | Partly supersedes [005-spa-serving-pattern.md](adrs/005-spa-serving-pattern.md) |
| [035-shared-tool-pattern-matching.md](adrs/035-shared-tool-pattern-matching.md) | Accepted | Shared matcher in [internal/domain/approval/toolpattern/](internal/domain/approval/toolpattern/) |
| [036-extproc-approval-cache-and-gate.md](adrs/036-extproc-approval-cache-and-gate.md) | Accepted | Approval snapshots, cache, and request gate; `20261124-212043-decision-model-assessment` supersedes in part the request gate |
| [036-extproc-metadata-token-exchange-input.md](adrs/036-extproc-metadata-token-exchange-input.md) | Accepted | Supersedes Feature 015 raw-input descriptions, not its standalone or cache decisions |
| [036-public-client-token-endpoint-auth.md](adrs/036-public-client-token-endpoint-auth.md) | Accepted, partly superseded | Explicit public clients and absent secrets. CIMD key domain extended by [037-cimd-client-authentication-key-domain.md](adrs/037-cimd-client-authentication-key-domain.md). Stored secret omission on PUT follows [20261202-083036-service-put-keeps-stored-client-secret](adrs/20261202-083036-service-put-keeps-stored-client-secret.md) |
| [037-cimd-client-authentication-key-domain.md](adrs/037-cimd-client-authentication-key-domain.md) | Accepted | Separate CIMD authentication keys |
| [037-consent-selection-oauth-redirect-state.md](adrs/037-consent-selection-oauth-redirect-state.md) | Accepted | Replaces the Feature 008 consent-selection transport |
| [038-proactive-token-refresh.md](adrs/038-proactive-token-refresh.md) | Accepted, partly superseded | Background refresh and synchronous session sweep. Terminal rejection consequence superseded by [046-observed-refresh-token-rejection.md](adrs/046-observed-refresh-token-rejection.md) |
| [039-concurrent-session-expiry-index.md](adrs/039-concurrent-session-expiry-index.md) | Accepted | Migration `037` non-atomic exception and recovery |
| [040-trust-anchor-local-key-sets.md](adrs/040-trust-anchor-local-key-sets.md) | Accepted | Inline and file key sources, trust directory, and health |
| [040-protected-resource-discovery-and-dcr.md](adrs/040-protected-resource-discovery-and-dcr.md) | Accepted | Discovery and DCR. Supersedes ADR 015 package locations and ADR 036 decision 2 for discovery-backed DCR |
| [041-oauth2-client-secret-file-overrides.md](adrs/041-oauth2-client-secret-file-overrides.md) | Accepted; superseded in part by [20261202-083036-service-put-keeps-stored-client-secret](adrs/20261202-083036-service-put-keeps-stored-client-secret.md) and [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md) | Stored and filesystem credential sources |
| [042-agent-allowlisted-private-use-redirect-uris.md](adrs/042-agent-allowlisted-private-use-redirect-uris.md) | Accepted | Agent-allowlisted private-use redirects with CIMD document validation |
| [043-inbound-cimd-private-key-jwt.md](adrs/043-inbound-cimd-private-key-jwt.md) | Accepted | CIMD assertion validation, replay protection, and refresh authentication strength |
| [044-service-specific-session-recovery-url.md](adrs/044-service-specific-session-recovery-url.md) | Accepted | Service-specific OAuth2 recovery URL with same-origin `/sessions` return URI |
| [044-client-registration-independent-of-authentication.md](adrs/044-client-registration-independent-of-authentication.md) | Accepted, partly superseded | Independent registration and authentication, keyless CIMD public clients, and guarded migration. The shared-secret-only scope of established-identity checks is superseded by [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md). D-C member list extended with `client_name` by [20261217-082004-cimd-document-client-name.md](adrs/20261217-082004-cimd-document-client-name.md) |
| [045-agent-subject-impersonation.md](adrs/045-agent-subject-impersonation.md) | Accepted, partly superseded | Self-agent issuance without human delegation. Partly supersedes ADR 032. Decision 2a's binding requirement does not apply to OPA rules under [20261121-061324-opa-impersonation-authorization.md](adrs/20261121-061324-opa-impersonation-authorization.md). Decision 6 superseded at third-party exchange and in the delegation check by [20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md): a detected agent subject takes the agent-subject branch |
| [046-observed-refresh-token-rejection.md](adrs/046-observed-refresh-token-rejection.md) | Accepted, partly superseded | Observed rejection replaces predicted refresh expiry. Partly supersedes `038-proactive-token-refresh`. The `RequiresReauthentication` and `CanRefresh` definitions are superseded by [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md) |
| [047-unique-agent-external-id-reconcile.md](adrs/047-unique-agent-external-id-reconcile.md) | Accepted | Unique Agent external IDs, domain reconciliation, atomic migration `047`, and Admin API `3.0.0` |
| [048-authzen-delegation-pip.md](adrs/048-authzen-delegation-pip.md) | Accepted, partly superseded | §1 Compose issuer split by [20261125-155107-compose-local-oauth-issuer.md](adrs/20261125-155107-compose-local-oauth-issuer.md); §§ 4–5 required permit member and sixth OPA input member `granted_capabilities` by [20261127-190555-capability-model.md](adrs/20261127-190555-capability-model.md); §10 agent-kind revision binding only by [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md), preserving current human and other identity/scope checks; §§ 1, 4–6 for agent subjects, and § 10 applied to them, by [20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md); §§ 1–2 caller-policy failures and CEL-only caller authorization for type `cel+opa` by [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md). AuthZEN discovery and Access Evaluation sharing exchange resolution, bounded permit freshness, the opt-in ExtProc grant-context resolver, and permit-bound token reuse |
| [048-wildcard-web-redirect-uris.md](adrs/048-wildcard-web-redirect-uris.md) | Accepted | Bounded HTTPS host wildcards for opaque Agent callbacks; CIMD and private-use callbacks remain exact-match |
| [20261106-141214-service-session-recovery-return.md](adrs/20261106-141214-service-session-recovery-return.md) | Accepted | Service-page recovery return (`/sessions/<identifier>`). Partly supersedes [044-service-specific-session-recovery-url.md](adrs/044-service-specific-session-recovery-url.md); rejected sessions follow [046-observed-refresh-token-rejection.md](adrs/046-observed-refresh-token-rejection.md) |
| [20261106-141214-virtual-service-scopes.md](adrs/20261106-141214-virtual-service-scopes.md) | Accepted | Virtual Service Scopes, shared usability and coverage in [internal/domain/servicescope/](internal/domain/servicescope/), and access-token-only refresh narrowing |
| [20261107-143056-virtual-service-scopes-revision-1.md](adrs/20261107-143056-virtual-service-scopes-revision-1.md) | Accepted | Revises [20261106-141214-virtual-service-scopes](adrs/20261106-141214-virtual-service-scopes.md): proxy-refresh syntax, existence and eligibility validation before forwarding; known dot-segment canonical-ID limitation |
| [20261122-103452-virtual-service-scopes-revision-2.md](adrs/20261122-103452-virtual-service-scopes-revision-2.md) | Accepted | Revises [20261106-141214-virtual-service-scopes](adrs/20261106-141214-virtual-service-scopes.md): optional `aib.tokenexchange.resource_metadata_url` challenge field, grant-context body-path denial challenge, local impersonation virtual-scope checks |
| [20261119-211813-service-icons-image-mode.md](adrs/20261119-211813-service-icons-image-mode.md) | Accepted | Exact service-owned SVG metadata, authenticated JSON, named upload checks, and browser image-mode isolation |
| [20261124-212043-decision-model-assessment.md](adrs/20261124-212043-decision-model-assessment.md) | Accepted | Decision model assessment in ExtProc: the policy asks for the assessment with the function `aib.assessment()`, tool definitions from `tools/list` responses, one outbound decision request, system conditions for automatic approval; supersedes in part `028-opa-extproc-authorization` and `036-extproc-approval-cache-and-gate` |
| [20261125-155107-compose-local-oauth-issuer.md](adrs/20261125-155107-compose-local-oauth-issuer.md) | Accepted | Compose loopback OAuth2 issuer with a separate container-reachable AuthZEN PDP; partly supersedes `048-authzen-delegation-pip` §1 |
| [20261125-154231-service-accounts-stored-jwt.md](adrs/20261125-154231-service-accounts-stored-jwt.md) | Accepted, partly superseded | Decision 8's final account-delete sentence replaced by Agent links under [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md); unrelated bindings unchanged. Service accounts on third-party services: repository port, stored-JWT posture (not a Constitution I exception), `service_id` encryption, derived status, optional `If-Match`, `RESTRICT` service deletion, migration `050`, Admin API `3.1.0` |
| [20261127-130441-object-labels-annotations.md](adrs/20261127-130441-object-labels-annotations.md) | Accepted | Admin-only labels and annotations on Agents, Services, Permission Sets, and Service Accounts: strict decoding, reserved prefix, write semantics, migrations `051` and `052`, and no runtime effect. Extends ADR `047-unique-agent-external-id-reconcile` |
| [20261202-083036-service-put-keeps-stored-client-secret.md](adrs/20261202-083036-service-put-keeps-stored-client-secret.md) | Accepted | Admin API `3.2.0` keeps an eligible stored client secret on PUT when the client ID, issuer, and resolved token endpoint stay the same. Partly supersedes `036-public-client-token-endpoint-auth` and `041-oauth2-client-secret-file-overrides` |
| [20261204-153127-agent-label-token-claims.md](adrs/20261204-153127-agent-label-token-claims.md) | Accepted | Agent labels in local token-claims CEL, including impersonation targets; current-request snapshot, unchanged Admin write controls and value-free audits; partially supersedes `20261127-130441-object-labels-annotations` |
| [20261127-190555-capability-model.md](adrs/20261127-190555-capability-model.md) | Accepted, partly superseded | Decision 5's cached-reader rule for every writer's locked checks superseded by [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md); runtime caches unchanged. "Capability groups carry none" (Decision § 9) superseded by [20261211-142229-capability-object-metadata.md](adrs/20261211-142229-capability-object-metadata.md). Capability groups and capabilities composing permission sets, agent-entry tightening, explicit granted capability IDs, fail-closed exchange, required permit and OPA member `granted_capabilities` (partly supersedes `048-authzen-delegation-pip` §§ 4–5), migration `055`, Admin API `4.0.0`, End-User API `2.3.0`, gateway-only enforcement controls |
| [20261118-125900-domain-events-as-typed-log-records.md](adrs/20261118-125900-domain-events-as-typed-log-records.md) | Accepted | Typed audit log records; policy-rendered post-commit ledger projection; append and retention only |
| [20261202-115313-domain-event-references.md](adrs/20261202-115313-domain-event-references.md) | Accepted | Canonical `references` list with display-name snapshots of related objects in typed audit records. Extends `20261118-125900-domain-events-as-typed-log-records` |
| [20261208-173703-agent-label-opa-impersonation.md](adrs/20261208-173703-agent-label-opa-impersonation.md) | Accepted | Current target Agent labels in OPA impersonation input; annotations and authorization CEL unchanged. Partly supersedes `20261204-153127-agent-label-token-claims`, `20261127-130441-object-labels-annotations`, and `20261121-061324-opa-impersonation-authorization` |
| [20261121-061324-opa-impersonation-authorization.md](adrs/20261121-061324-opa-impersonation-authorization.md) | Accepted, partly superseded | OPA selectable per impersonation rule in one shared engine with broker-admitted revisions. Partly supersedes ADRs 009, 031, 034, and 045 for OPA rules only. Decision 1 (exactly one engine block) is superseded for rules of type `cel+opa` by [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) |
| [20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md) | Accepted, partly superseded | PostgreSQL is the only broker storage backend. Backend HTTP and browser E2E suites clone migrated PostgreSQL databases. The PostgreSQL container for Go tests is superseded by [20261210-160625-embedded-postgres-test-servers](adrs/20261210-160625-embedded-postgres-test-servers.md). |
| [20261210-150016-agent-icons-image-mode](adrs/20261210-150016-agent-icons-image-mode.md) | Accepted | Agent SVG icons reuse the shared acceptance policy and image-only rendering boundary; omitted updates preserve artwork. Partly supersedes `20261127-130441-object-labels-annotations` on Agent PUT caps (1 MiB), public-member JSON type-error messages on Agent POST and ID-addressed PUT, and strict wire UTF-8/surrogate checks on `icon_svg`; `20261211-142229-capability-object-metadata` decision 5 only on sharing the cap with Agent writes (Capability Groups remain independently capped at 512 KiB); and `20261119-211813-service-icons-image-mode` only on its statement that existing agent images keep their present behavior, for `logoUrl` deprecation and removal of the CIMD remote-logo path. |
| [20261211-142229-capability-object-metadata.md](adrs/20261211-142229-capability-object-metadata.md) | Accepted | Labels and annotations on Capability Groups and Capabilities: per-capability strict decoding with indexed fixed messages, full replacement on group `POST` and `PUT`, 512 KiB body limit (independent of Agent writes under `20261210-150016-agent-icons-image-mode`), migration `058`, Admin API `4.1.0`, no runtime effect. Extends `20261127-130441-object-labels-annotations`; partly supersedes `20261127-190555-capability-model` |
| [20261210-160625-embedded-postgres-test-servers](adrs/20261210-160625-embedded-postgres-test-servers.md) | Accepted | Go tests start embedded PostgreSQL 17 from a prefetched local cache, without Docker, and fail when it cannot start. Partly supersedes `20261204-150000-postgres-only-storage` §4. |
| [20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md) | Accepted | Agent Grants, explicit principal kinds, Agent-owned Account Links, advisory ceiling checks and authoritative Grant Revision. Partly supersedes `20261125-154231-service-accounts-stored-jwt` account-delete checks, `20261127-190555-capability-model` locked definition readers and `048-authzen-delegation-pip` §10 agent-kind revision binding only; current human runtime/wire contracts remain unchanged. |
| [20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md) | Accepted, partly superseded | Client-ID Invalidation: Established Client ID for every kind, Client Identity Epoch and append-only change history, derived invalidation checked before release and refresh, file detection at use, migrations `062` and `063`, End-User API `3.0.0`, Admin API `4.2.1`. Partly supersedes `041-oauth2-client-secret-file-overrides`, `044-client-registration-independent-of-authentication` and `046-observed-refresh-token-rejection`. Its `force 58` migration `062` recovery command is superseded by [20261229-103613-migration-062-recovery-force-version](adrs/20261229-103613-migration-062-recovery-force-version.md) |
| [20261217-082004-cimd-document-client-name.md](adrs/20261217-082004-cimd-document-client-name.md) | Accepted | Hosted CIMD documents publish the deployment-wide `third_party_oauth2.client_name` as `client_name` when it is set. Partly supersedes `044-client-registration-independent-of-authentication` D-C |
| [20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md) | Accepted, partly superseded | Agent-subject branch of token exchange and the delegation check: request-time agent grant, staleness, coverage, Account Link and ceiling checks; denials without consent link; Token Source and stored-JWT hand-out through agent-kind Service Account Sessions (migration `064`); sweep pass; `subject_category`; gateway agent binding to the Grant Revision; End-User API `3.1.0`, Admin API `4.3.0`. Partly supersedes `045-agent-subject-impersonation` decision 6, `048-authzen-delegation-pip` §§ 1, 4–6 and `033-request-security-context-propagation` § 3 for agent subjects only. Decision 10 is superseded for a denial by the OPA stage of type `cel+opa` by [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) |
| [20261211-131810-opa-token-exchange-authorization](adrs/20261211-131810-opa-token-exchange-authorization.md) | Accepted, partly superseded | Independent token-exchange OPA consumer, service-first held failures, Service/Agent labels, AuthZEN caller-policy denial/fault and terminal ExtProc denial; approval caller authorization follows the selected engine. Partly supersedes `009-cel-for-authorization-policies`, `20261121-061324-opa-impersonation-authorization`, `048-authzen-delegation-pip`, `20261127-130441-object-labels-annotations`, `20261204-153127-agent-label-token-claims`, `20261208-173703-agent-label-opa-impersonation` and `20261218-132438-agent-subject-token-exchange` decision 10 within its stated scope. Decisions 1, 4 and 7 (one engine and one policy decision) are superseded for type `cel+opa` by [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) |
| [20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md) | Accepted | Type `cel+opa` for the token-exchange caller policy and for impersonation rules: CEL first, then OPA, both must allow; each stage keeps its position and responses; CEL binding controls apply. For this type only, partly supersedes `20261121-061324-opa-impersonation-authorization`, `20261211-131810-opa-token-exchange-authorization`, `048-authzen-delegation-pip` §§ 1–2 and `20261218-132438-agent-subject-token-exchange` decision 10. |
| [20261227-072128-approval-covers-reviewed-arguments](adrs/20261227-072128-approval-covers-reviewed-arguments.md) | Accepted | A stored approval covers only calls whose argument names the user reviewed; sync summary member `reviewed_argument_names` |
| [20261229-103613-migration-062-recovery-force-version](adrs/20261229-103613-migration-062-recovery-force-version.md) | Accepted | Corrects migration `062` `golang-migrate` recovery command from `force 58` to `force 61` (matching `061_agent_service_account_links`). Partly supersedes `20261212-221836-client-id-session-invalidation` Consequences → Deployment only |


## 11. Project Identification

Project Name: Agentic Identity Broker

Repository: [zalando-incubator/agentic-identity-broker](https://github.com/zalando-incubator/agentic-identity-broker), also linked from [README.md](README.md).

Maintainer contacts: [MAINTAINERS](MAINTAINERS).

## 12. Glossary / Acronyms

The terms that follow describe domain models and their relationships.

### Configuration Domain

**Configuration Schema**: The complete structure defining all valid configuration options including their types, default values, validation rules, and sensitivity level. Represented by the Config struct in code.

**Configuration Source**: A source of configuration data (defaults, .env files, YAML file, CLI flags) with associated precedence level and loading mechanism. Each source contributes values that may override lower-precedence sources.

**Environment Variable Reference**: A placeholder in configuration (using ${VAR_NAME} syntax) that references an environment variable for runtime substitution. Supports nested expansion with circular reference detection.

**Source Precedence**: The [configuration loader](internal/config/loader.go) normally applies defaults, YAML, explicit environment bindings, and bound CLI flags in increasing priority. Before YAML loading, `loadEnvFile` overwrites existing process environment values and calls Viper `Set` for each `.env` entry. Thus `.env` files can replace deployment-provided environment values, rather than merely fill missing values. Later `.env` files override earlier files, and explicitly changed CLI flags apply last.

**Sensitive Value**: Configuration value that should be redacted in logs and output. Identified by IDENTITY_BROKER_ prefix or keywords (password, secret, token, key, credential, auth).

**ConfigPort**: Hexagonal architecture port (interface) for accessing configuration. Domain logic depends on this interface, not concrete implementations.

**Configuration Adapter**: Implementation of ConfigPort using Viper/Cobra/godotenv. Located in internal/config/ directory.

### Encryption Domain

**Envelope Encryption**: A cryptographic pattern where data is encrypted with a Data Encryption Key (DEK), then the DEK is encrypted with a Key Encryption Key (KEK). This enables secure storage with only a single KMS call per session while protecting token material with symmetric encryption.

**DEK**: Data Encryption Key. A symmetric encryption key (AES-256) used to encrypt sensitive data like OAuth2 tokens. Generated randomly per session, never stored in plaintext, and always wrapped by the KEK before storage.

**KEK**: Key Encryption Key. A key used to encrypt/wrap the DEK. In AWS implementation, this is an AWS KMS customer-managed key (CMK) referenced by ARN. The KEK never leaves the secure boundary and is managed by AWS KMS.

**EncryptionContext**: Additional authenticated data (AAD) bound to ciphertext during encryption but not encrypted itself. Constrained to exactly one stable, non-secret subject key per ciphertext namespace. The approved single-subject keys are `service_id` for service-scoped secrets and `kid` for signing-key private material (ADR 008 amendment). Implemented as a `map[string]string` with exactly one approved subject key present.

**BranchKeySubject**: Domain value object in `internal/domain/encryption/` identifying the logical namespace that should map to a branch key. Wraps either a service subject (`service_id`) or a signing-key subject (`kid`) and produces the corresponding single-subject `EncryptionContext`.

**BranchKeySubjectKind**: Enum discriminating which `BranchKeySubject` variant is in use: `service` or `signing_key`. Used to keep branch-key routing explicit and to fail closed on ambiguous subjects.

**ContextKeyKID**: The `EncryptionContext` field name `kid`, used when encrypting broker signing-key private material. Mutually exclusive with `service_id`; contexts containing both or neither are invalid.

**EncryptionPort**: Hexagonal architecture interface for encryption operations. Abstracts the domain from specific encryption implementations (AWS KMS, envelope encryption, etc.), allowing testability and implementation flexibility while ensuring consistent encryption behavior.

**AAD**: Additional Authenticated Data. Data that is authenticated but not encrypted as part of AEAD (Authenticated Encryption with Associated Data) schemes. Used in encryption context to prevent cross-context token usage.

**AESGCMSIV**: AES in Galois/Counter Mode with Synthetic Initialization Vector. A misuse-resistant authenticated encryption mode that provides both confidentiality and authenticity. Used for DEK-based token encryption with deterministic nonce generation.

### Request Security Context

**SecurityContext**: Immutable request-scoped value object carrying the request Trace ID, Actor, optional CallingPeer, client IP, user agent, request method, request target, and receipt timestamp. Built exactly once at the perimeter, propagated through `context.Context`, never persisted, and never mutated after construction.

**Actor**: Authenticated identity on whose behalf the request is acting. Typed as `id.Principal`. Always populated on `SecurityContext`; when no authenticated identity is available, the broker uses the sentinel `anonymous`.

**Principal Policy Handler**: The single `slog.Handler` that renders principals in log records. It applies the principal policy to every attribute whose value is an `id.Principal` (including inside groups and `WithAttrs`), and to plain string values under the reserved keys `principal`, `operator_principal`, and `actor`. The current policy is identity. The trace exporter that `telemetry.NewProvider` builds applies the same policy to span attributes under keys that end in `.principal`. Metrics never carry a principal.

**CallingPeer**: Authenticated peer that directly wielded the request when it is distinct from `Actor` (for example, a validated token-exchange `client_assertion.sub`). Omitted when unavailable or equal to `Actor`.

**anonymous**: Sentinel actor value recorded for unauthenticated or degraded requests. It is a forensic label only and never grants access to protected routes.

**Trace ID**: Request correlation identifier stored on `SecurityContext.TraceID`. It is always a 32-character lower-case hex value, reused from the active span when possible and otherwise generated as a fallback. The `<trace-id>` field in the W3C `traceresponse` response header matches this value.

### Session Management Domain

**Principal**: The `id.Principal` owner identifier, interpreted only together with explicit Principal Kind for stored grant/session ownership; text alone is never an ownership key. Human identifiers may be email addresses, usernames or arbitrary IDs (at most 200 characters), including text identical to an agent UUID. An agent-kind owner uses its Agent UUID's canonical lowercase text. Request authentication and `principal.FromContext(ctx)` still identify the authenticated human/operator, never the target agent.

**Principal Kind**: Required persisted owner namespace, `human` or `agent`, with no empty/default value and no inference from principal text. It is not Subject Category (the impersonation classifier) or Service Account Kind (the credential-behavior discriminator).

**Kind-qualified Ownership**: The pair `(PrincipalKind, Principal)` identifying a grant or session owner. Grants are unique per `(PrincipalKind, Principal, AgentID)` and sessions per `(PrincipalKind, Principal, ServiceID)`; identical human and agent principal text never shares ownership. Existing rows migrate as human; repository contracts fix the kind rather than accepting caller-selected namespaces.

**Principal Extraction**: The process of reading a principal value from a configured HTTP header, validating it, and making it available throughout request processing. Implemented by RequirePrincipalMiddleware (rejects invalid) and OptionalPrincipalMiddleware (non-rejecting).

**Request Context**: Go context.Context object passed through an HTTP request and its downstream handlers, carrying request-scoped values including the authenticated principal. Context is created per-request and cancelled when the request completes. Principal is stored using an unexported context key type for type safety.

**RequirePrincipalMiddleware**: HTTP middleware that validates principal presence and validity, rejecting requests with missing/empty principals (401 Unauthorized) or oversized principals (400 Bad Request). Applied to protected routes requiring authentication. Located in internal/adapters/http/principal_middleware.go.

**OptionalPrincipalMiddleware**: HTTP middleware that extracts principals if present and valid, but never rejects requests. Applied globally to all routes, allowing downstream handlers to check for optional authentication. Located in internal/adapters/http/principal_middleware.go.

**Principal Header Name**: Configuration key specifying which HTTP header contains the principal value (e.g., "X-Remote-User", "X-Authenticated-User"). Configurable per server via servers.*.authentication.preauth.principal_header_name. Default: "X-Remote-User".

**PreAuthenticationConfig**: Configuration structure enabling pre-authentication mode where a trusted reverse proxy handles authentication and provides the principal via HTTP header. Supports future extension with JWT and other authentication methods. Located in internal/ports/config.go.

### Domain Model and Consent Management

**Canonical ID**: Case-sensitive administrative identifier for an Agent, ThirdpartyOAuth2Provider, PermissionSet, Capability Group or Capability. It is a 1–128-character URL-safe, non-UUID token, unique only within its resource type. It is optional except for a Capability, where it is required, globally unique across capabilities, and the runtime policy key that the AuthZEN permit and ExtProc OPA input carry. Canonical IDs are resolved at the administrative boundary and never replace UUID primary keys, foreign keys, JSONB references, or encryption contexts.

**External ID**: An optional opaque Agent identifier from an external governance system, such as a URN. Under approved ADR 047 it is non-empty when set and identifies at most one Agent by exact, case-sensitive equality. It is distinct from UUID, Canonical ID, Client ID, and Stable Identifier. Any number of Agents may have no External ID. All Agent writes and Admin filter/reconcile selectors accept 1–255 valid Unicode code points with no NUL and never select another identity namespace. Feature 055 supersedes feature 054's shared-ID behavior.

**Agent Reconciliation**: Reconcile is the canonical term for applying the desired definition of an Agent selected by its External ID, creating it when absent or updating it while preserving UUID identity. Upsert and create-or-update are aliases for this Agent operation, distinct from UserGrant upsert. The `ReconcileUnchanged` outcome means no-op/replay: the effective definition already matches, so no write or mutation audit occurs and stored timestamps are preserved.

**Object Metadata**: The immutable pair of a label map and an annotation map (`model.ObjectMetadata`) that each Agent, ThirdpartyOAuth2Service, PermissionSet, Service Account, Capability Group, and Capability carries (Capability Groups and Capabilities under ADR `20261211-142229-capability-object-metadata`). Operators write it only through the Admin API, as the `metadata` member. It is unrelated to the CIMD Client ID Metadata Document, RFC 8414 authorization-server metadata (`Discovery.MetadataURL`), and gateway metadata (`036-extproc-metadata-token-exchange-input`). Accepted ADR `20261204-153127-agent-label-token-claims` partially supersedes `20261127-130441-object-labels-annotations`: local token-claims CEL can explicitly select Agent labels through `agent.labels`, including for the resolved target in local-mode impersonation. It uses the current issuance request's loaded Agent snapshot; existing JWTs keep old claims until expiry. ADR `20261208-173703-agent-label-opa-impersonation` also permits OPA impersonation policies to read the same request's target labels at `context.agent.labels`, always an object with a defensive copy per evaluation. Admin writes before target lookup affect subsequent decisions without a separate label cache. ADR `20261211-131810-opa-token-exchange-authorization` additionally permits resolved Service and Agent labels in token-exchange OPA input for exchange/evaluation; Admin writers of both become policy authorities. Annotations, other entities' labels (including Capability Group/Capability metadata), authorization/extraction CEL, consent, approval input and public Grant Context remain excluded. End-User resource DTOs and telemetry do not expose metadata maps. Admin Agent writers are trusted to influence configured label-derived claims and OPA authorization; mutation audits remain value-free and cannot reconstruct historical label-derived decisions.

**Label**: An identifying, categorizing key/value pair in Object Metadata. The key is `[prefix/]name` in the Kubernetes qualified-name grammar, and the value is empty or a 1–63-character name. At most 64 per object. Keys and values are matched literally, so `Exposure` and `exposure` are distinct. A prefix of `agenticidentitybroker.dev`, or one ending in `.agenticidentitybroker.dev`, is reserved for the broker. Agent labels may be explicitly projected into locally minted token claims via `agent.labels` (ADR `20261204-153127-agent-label-token-claims`) and used by OPA impersonation policies through `context.agent.labels` (ADR `20261208-173703-agent-label-opa-impersonation`). Resolved Service and Agent labels are also available to token-exchange OPA under `20261211-131810-opa-token-exchange-authorization`; no claim or authorization effect is automatic.

**Annotation**: A non-identifying key/value pair in Object Metadata for tools and people. Keys follow the Label key rules. Values are any UTF-8 text without U+0000. All keys and values of one object total at most 65,536 decoded UTF-8 bytes.

**Stable Identifier**: The UUID primary key of a managed resource. It remains the `id` in every API representation and is the only identifier persisted in relationships; a canonical ID is optional metadata and a valid administrative input alias.

**Agent**: An AI agent registered in the identity broker system. Each agent has a unique client_id (the `ClientID` field — a short opaque identifier used in existing OAuth2/consent flows via `GetByClientID`; optional in the Admin API, and when omitted there is no auto-generation fallback per ADR 017, so `client_id` remains NULL), display name, description, and optional URLs for governance documentation and user interface. Agents may additionally register one or more **client_uris** (Client ID Metadata Document URLs per IETF draft-parecki-oauth-client-id-metadata-document) which provide an alternative resolution path via `GetByClientURI` for CIMD-aware clients. The `client_id` remains the canonical primary identifier when present; client_uris are supplementary discovery handles that resolve to the same Agent entity. Agents request delegated OAuth2 permissions from users through the consent flow. Optionally, agents may specify service requirements (mandatory and optional third-party services with required scopes).

**Opaque Agent Client**: An OAuth2 client resolved from a UUID-form request `client_id` without CIMD metadata. The broker gets its callbacks from the resolved Agent's `redirect_uris`. CIMD Agents use URL-form `client_id` values and do not resolve as opaque clients.

**Redirect URI Client Kind**: The callback policy selected from a `ClientResolution` object's optional CIMD metadata. `RedirectURIClientCIMD` uses document callbacks. `RedirectURIClientOpaque` uses Agent callbacks. `Agent.ClientType` separately controls client-mode eligibility.

**CIMD Client URI Pattern**: A pre-registered `client_uri` that contains `*` as a complete path segment. It identifies a controlled set of concrete CIMD URLs for one Agent. The pattern has a literal scheme, host, and port. `*` matches one non-empty path segment. It never matches an encoded or literal path separator. This grammar differs from the Agent Redirect URI Host Pattern, where `*` matches characters within a hostname label.

**ServiceRequirement**: A value object representing a single third-party OAuth2 service that an agent requires or can optionally use. Each requirement specifies: (1) service_id - which third-party service (UUID reference), (2) requirement_type - whether "mandatory" or "optional", and (3) either required_scopes - the per-agent OAuth2 scope ceiling (string array), or require_all_scopes - a boolean that consumes the full scope union from granted Permission Sets for that service. When require_all_scopes is true, required_scopes must be empty; when false, required_scopes defines the ceiling. Stored as JSONB in the agent's service_requirements column. Validates structure at domain layer and referential integrity at application layer.

**RequirementType**: Enum with two values: "mandatory" (agent cannot function without this service, authorization blocked until requirement satisfied) and "optional" (agent can use if available, authorization proceeds regardless). Case-sensitive, lowercase only. Controls authorization flow behavior - only mandatory requirements block authorization.

**Mandatory Service**: A third-party OAuth2 service marked with requirement_type="mandatory" in an agent's service requirements. Authorization flow validates that user has an active, non-expired OAuth2 session with all mandatory services and that session scopes are a superset of required_scopes (case-sensitive). If validation fails, user is redirected to consent screen to establish missing sessions before authorization continues.

**Optional Service**: A third-party OAuth2 service marked with requirement_type="optional" in an agent's service requirements. Displayed in consent UI with visual distinction (neutral badge vs trust-deep for mandatory). Does not block authorization while the user has not included it in their grant. Once the user includes it, it is required for that user: a missing or unusable session redirects authorization to the consent screen, where the user reconnects or deselects it ([Feature 019](specs/019-permission-sets/spec.md) FR-022). Allows agents to degrade gracefully when optional integrations are unavailable.

**ThirdpartyOAuth2Provider**: An operator-managed third-party OAuth2 service with scopes, a display name, and one client identity. Static confidential providers in stored mode retain a client ID and an encrypted `Secret` value object. Eligible filesystem mode stores neither credential and acquires the current pair for each exchange or refresh attempt. A discovery-backed service also owns its configured resource URL, issuer, effective resource, client bootstrap method, and discovery status. A confidential DCR secret uses the existing `Secret` value object. Public and hosted CIMD services have no shared secret. The Go entity is `model.ThirdpartyOAuth2ProviderEntity` in `internal/domain/model/`. `ThirdpartyOAuth2ProviderService` in `internal/domain/thirdparty/` exclusively owns client-secret encryption and decryption.

**SVG Icon**: Optional exact permitted SVG source with one shared acceptance policy and an image-only rendering boundary. Agent Icon and Service Icon are owner-specific uses, not independent assets.

**Agent Icon**: Optional SVG Icon owned by an Agent: absent or the exact permitted SVG source, never an empty string. It has no identity, repository, domain event, or lifecycle of its own and carries no authority. Delegation overview, Agent detail, and single-approval detail use the current Agent value, never a grant or approval snapshot. Agent copies isolate the source pointer. Rendering is supported only through URI-encoded `<img>` data images.

**Service Icon**: SVG Icon owned by a `ThirdpartyOAuth2Provider`; current service artwork for consent and session summaries, independent of user sessions and connection state, with no independent identity or lifecycle. Render only as URI-encoded `<img>` data images, not inline SVG or active documents.

**Shared icon trust boundary**: Under `20261119-211813-service-icons-image-mode` and `20261210-150016-agent-icons-image-mode`, operator-supplied Agent and Service SVG source remains untrusted even after validation. The shared policy accepts 1–65,536 decoded UTF-8 bytes, one SVG-namespace `svg` root, strict XML and the named-construct/DOCTYPE restrictions; it preserves exact source and never resolves or fetches references. Browser secure animated image mode, not exhaustive source analysis or parent CSP, prevents scripts, interaction, and external loads. Consumers must URI-encode source into a decorative `<img alt="">`, never inline markup, `object`, `embed`, `iframe`, or document delivery. Source is not certified safe outside image mode, and its byte bound is not a rendering-resource budget. Existing authenticated JSON and approval ownership checks govern receipt; no standalone image endpoint exists. Source never enters errors or telemetry. Artwork changes no identity, permissions, or controls; visible names remain authoritative, and absent/loading/failed images retain existing initials. Agent approval lists carry no artwork; legacy `logoUrl` and CIMD `logo_uri` are not Agent identity-block fallbacks. Icons are resource data, not runtime configuration.

**Provider Authorization Parameters**: Administrator-managed OAuth2 request parameters on a `ThirdpartyOAuth2Provider`, not end-user input. Other parameters keep their existing authorization-URL behavior. For a discovery-backed service, `authorization_params.resource` is the single effective RFC 8707 token audience on authorization, code exchange, and refresh. It does not claim ownership of a protected resource. The source of this value appears only in the response field `discovery.authorization_param_resource_strategy`.

**TokenEndpointAuthMethod**: A service's token-endpoint authentication method. Manual services accept omitted or `null` (negotiated confidential), `none` (public), or `private_key_jwt` (hosted CIMD). Discovery-backed DCR adds `client_secret_basic` and `client_secret_post` for confidential clients only. The selected DCR method stays fixed for code exchange and refresh. It does not use the manual confidential client's authentication-style probe.

**Public client**: A manual or DCR service with `token_endpoint_auth_method: none`. It stores no client credential. Authorization-code requests use PKCE S256. Its token requests send its client ID but no client credential.

**Static confidential client**: A manual service with an omitted or `null` authentication method. Stored mode retains an encrypted client credential. Eligible filesystem mode stores neither credential and acquires the current pair for each exchange or refresh attempt. Both modes use the existing upstream client-authentication negotiation.

**Configured discovery URL**: `discovery.resource_url` is the protected-resource identifier that an administrator supplies for an unauthenticated probe. It can derive the effective audience but does not itself claim an RFC 8693 routing resource. In contrast, `discovery.metadata_url` selects an authorization-server metadata endpoint directly and keeps the older transport and fallback.

**Protected Resource Metadata (PRM)**: An RFC 9728 document whose `resource` exactly matches the configured discovery URL. Its `authorization_servers` list identifies issuers that the resource accepts. The broker validates this claim before it contacts an issuer.

**Authorization Server Metadata**: An RFC 8414 or OpenID document for one selected issuer. Its `issuer` must match the resource-advertised issuer exactly. It supplies the authorization and token endpoints and the capabilities used to select a client method.

**Client bootstrap method**: The persisted `discovery.client_method`: `cimd` for a broker-hosted client identity or `dcr` for a dynamically registered identity. It is distinct from `token_endpoint_auth_method`, which identifies how the selected client authenticates to the token endpoint.

**DCR client identity**: The pair `(issuer_uri, client_id)` that identifies a dynamically registered client. Two issuers can issue the same client ID. A duplicate pair cannot replace another service or its credential. Manual client-ID uniqueness stays unchanged.

**Effective resource (token audience)**: The one persisted `authorization_params.resource` value that a discovery-backed service sends as its RFC 8707 token audience. It derives from the verified discovery URL unless an administrator pins it. `discovery.authorization_param_resource_strategy` reports `derived` or `pinned` even when both URLs match. It reports `null` outside resource discovery. This audience neither owns nor changes the `protected_resources` set, which routes RFC 8693 exchanges to the service.

**Discovery status**: The latest completed attempt and last successful configuration for one service. A failed refresh reports `failed` and retains the active configuration and last success. This separate logical status resource has no ETag. Its failure-only updates do not change the service version. A manual service returns `not_applicable` with null discovery fields.

**Broker client name**: The optional deployment-wide `third_party_oauth2.client_name` sent as DCR `client_name` and published as `client_name` in hosted CIMD documents. It identifies the broker or platform, not the service's `display_name`. An absent or blank value blocks DCR before registration but does not block startup, manual services, or hosted CIMD.

**Secret**: Immutable value object in `internal/domain/` with exclusive plaintext, encrypted, or absent state. `NewPlaintextSecret(value)`, `NewEncryptedSecret(ciphertext)`, and `NewAbsentSecret()` construct these states. The absent state represents a filesystem, public, or CIMD confidential service without a stored secret. `GetPlaintext()` fails on encrypted or absent state. `GetCiphertext()` fails on plaintext or absent state. `Redacted()` always returns `"REDACTED"`. The zero value remains plaintext-uninitialized, never absent. This prevents accidental plaintext persistence because `GetCiphertext()` errors until encryption occurs.

The next five entries describe the implemented, unreleased model from `051-oauth2-secret-file-overrides` under [ADR 041](adrs/041-oauth2-client-secret-file-overrides.md), accepted on 2026-10-08.

**Credential source**: The service-owned choice of `stored` or `filesystem` credentials. The third-party domain validates it, and both stores persist it. Internal `credential_source_transitioned` starts false on creation/backfill, becomes true atomically on an actual transition, and never resets. It prevents legacy missing-identity reuse after a source round trip. No-op selections and metadata updates preserve it. The administrative API never exposes the marker.

**Filesystem credential binding**: Operator configuration that associates one exact, case-sensitive service canonical ID with `client_id_file` and `client_secret_file` absolute paths. Builder supplies the immutable snapshot to the session domain. A binding never selects the service source or persists on the service. An absent binding stops a filesystem operation. Pair acquisition depends on fresh immutable targets and no retired-target reuse during acquisition.

**Operation credentials**: Normalized file values that the session domain obtains through `CredentialFileReader` for one operation. Initiation obtains only the client ID. Exchange and refresh obtain one coherent pair per attempt. The reader opens both descriptors before reads and revalidates both paths with `os.SameFile` after both reads. Target changes return `generation_changed` without partial values or acquisition retries. File secrets, descriptors, and last-known values never persist across operations.

**Established Client ID** (earlier: client-identity association): The non-secret client ID that obtained a UserSession's tokens (`UserSession.UpstreamClientID`, column `upstream_client_id`). Recorded for every service kind at authorization: the authorization JWE seals the full client ID for shared-secret services and a SHA-256 digest for public, Google-flavor, and CIMD services, and the callback compares it with the client ID of the code exchange. Code exchange and refresh compare it with the selected credentials, including after source transitions, and token release checks Client-ID Invalidation before any decryption. A mismatch requires a new connection. Missing legacy identity is usable only for never-transitioned stored services until a client-ID change. Only a new authorization callback replaces it; transitions never rewrite it, and it is neither public metadata nor encryption AAD ([20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)).

**Callback generation**: The private `callback_id` of a UserSession, which each reconnect that replaces the session's credentials advances. Refresh preserves it. A refresh or token release acts on a locked session only when its session ID and callback generation match the session that the request read; otherwise the user reconnected, and the request reports `session_changed` instead of acting on the new session.

**Client Identity Epoch**: Per-service counter that increases by one, with one append-only change-history row (the new stored client ID and its time), each time an Admin update changes the service's effective stored client ID. A session records the epoch under which it was established.

**Client-ID Invalidation**: UserSession state in which its Established Client ID is no longer current: derived from the Client Identity Epoch and change history after an Admin change, or recorded when the broker reads a different file client ID at use. It blocks release, refresh, and consent use until the user reconnects or terminates the session, and survives a revert of the client ID. One condition carries these names:

| Where | Name |
|---|---|
| Derived half on a session read | `UserSession.ClientIdentitySuperseded`, rule `storage.ClientIdentitySuperseded`, SQL `clientIdentitySupersededExpression` |
| Persisted half | `UserSession.ClientIDInvalidatedAt`, column `client_id_invalidated_at` |
| Either half | `UserSession.ClientIDInvalidated()` |
| Session error detail and `failure_detail` | `client_id_invalidated` (`ErrClientIDInvalidated`) |
| Token-exchange detail and broker exchange `detail` | `credential_identity_changed` |
| `session.oauth2.credential_source_failed` reason of the file comparison, and the credential-selection check | `identity_mismatch` (a different client ID) or `identity_missing` (none recorded) |

**Credential-source error**: A safe domain failure that stops mandatory-source use before provider authentication. The reader supplies file reasons. The session domain supplies binding and identity reasons. Closed reasons include `missing_binding`, `identity_missing`, `identity_mismatch`, and `generation_changed`. Errors expose no file contents, paths, or raw OS chains. They retain generic client-facing responses and remain distinct from provider rejection.

**OAuth Scope**: A specific permission defined by an OAuth2 provider (e.g., "repo", "user:email"). Each scope has a scope_value (the OAuth scope string) and a human-readable description. Scopes are defined per service and validated during grant creation.

**UserGrant (User Grant)**: The shared persisted delegation record for human or agent kind, storing explicit granted capability IDs per Permission Set, optional `ValidUntil`, and a Grant Revision. There is one row per `(PrincipalKind, Principal, AgentID)`. Human consent uses only human-kind records; an Agent Grant uses agent kind with `Principal = AgentID.String()`. Account links and credentials are not grant-owned. This shared record does not make human User Delegation or Resolved Grant agent-kind.

**Agent Grant**: The consent-context delegation to an agent acting as itself, persisted as an agent-kind UserGrant, not a new UUID entity, table or bounded context. **Self-grant** is only its admin-resource alias. `consent.AgentGrantService` owns its lifecycle and explicit granted-set selections; existing capability rules own effective eligibility and selection. Agent Grant administration does not feed Self-Agent Issuance under `045-agent-subject-impersonation`. The agent-subject branch of token exchange and the delegation check reads it by Agent UUID on every request and denies a missing, expired or stale grant without a consent link ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Account Link**: An Agent-owned reference `(service_id, service_account_id)`, at most one account per service, stored in `agent_service_account_links`. It selects the immutable account UUID, never copies its ceiling/credential or follows its renamable canonical name. The agents service validates service ownership, backed by a composite account/service foreign key with `RESTRICT` on account deletion; links cascade with their Agent and survive grant revocation. Use link, not binding, for this relationship.

**Grant Revision**: The authoritative persisted pair `(GrantID, Version)`, represented by `storage.GrantRevision`; the ID is nonzero and the `int64` version starts at 1 and increases on committed row changes. Delete/recreate uses a fresh GrantID, so the strong self-grant ETag `"<grant UUID>:<version>"` distinguishes incarnations. `UpdatedAt` remains timestamp metadata. Agent permits carry the version as `grant.version`, and the gateway binds the reuse of an agent's exchange result to this pair ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md), applying ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 7); current human Grant Context/wire `updated_at` projections and other principal/agent/scope checks remain unchanged.

**GrantRevoked**: Domain event representing a user's explicit deletion of their grant for an agent. Its audit record carries principal, agent_id, and grant_id. Grant deletion ends refresh authority even if session-row cleanup fails; `refresh_cleanup=failed` reports that cleanup failure, not continuing authorization.

**Delegated Token**: Component of a grant specifying which OAuth2 service and which scopes from that service are delegated to the agent. A single grant can contain multiple delegated tokens for different services. Format: {thirdparty_oauth2_service_id, scopes[]}.

**Grant Expiration**: The point at which a grant becomes inactive (valid_until < NOW()). Expired grants are filtered out when listing grants. Grants with valid_until=null never expire (indefinite grants). Users must specify future timestamps when creating grants.

**Consent Flow**: The process where a user reviews agent metadata and available OAuth2 services, then decides which permissions to grant. Implemented via GET /api/consent/agent/:agent-id (view info) and POST /api/consent/agent/:agent-id/grants (grant permissions). Authorization returns the user to this flow when the grant is missing or expired, or when a service included in the grant has no usable session.

**Scope Validation**: Business rule (FR-018) enforcing that all requested scopes in a grant must exist in the corresponding service's scope configuration. Invalid scopes are rejected with a 400 error listing which scopes are not defined.

**Cascade Delete**: When an agent is deleted, all user grants referencing that agent are automatically deleted (FR-020). This maintains referential integrity and prevents orphaned grants. Implemented at the repository layer.

**Capability Group**: Aggregate root that owns Capabilities (`internal/domain/capability`). It is the operator's catalogue unit, with a UUID, an optional Canonical ID, a name and a description, and has no runtime meaning: agents declare and users consent to Permission Sets, not groups. Deleting a group, or omitting a capability in a group `PUT`, is `409` while a Permission Set includes or an active UserGrant holds an affected capability.

**Capability**: Entity inside a Capability Group naming one thing an agent may do with one or more services. It has a UUID, a required globally unique Canonical ID that policies match, a name, a description, an operator `read_only` classification that the broker never verifies or acts on, and one or more Capability Service Scopes. Its canonical ID and its set of services are fixed at creation; only its name, description, `read_only` flag and scopes per service may change.

**Capability Service Scope**: Value object of a Capability pairing one `ThirdpartyOAuth2Service` with the OAuth2 scopes the capability needs on it. Scopes may be empty only for a service that defines none. Replaces the former permission-set `ServiceScope`. Cannot reference a deleted service (RESTRICT FK).

**Capability Entry**: Value object `{capability_id, requirement_type}` in a Permission Set or an AgentPermissionSetEntry. Each capability appears at most once per list.

**Effective Capability**: A capability an agent may receive through one declared Permission Set, with its requirement type: the agent entry's capability list, or every set entry when the agent entry lists none; mandatory when the set entry or the agent entry says mandatory. `capability.Effective` in `internal/domain/capability/rules.go` owns the rule, beside the other pure capability rules (included services, derived service view, service-requirement coverage).

**PermissionSet**: Admin-defined bundle of Capability Entries, with no upper bound. Has a stable UUID, an optional Canonical ID, a display name, description and Object Metadata. Its scopes on a service are the union of its capabilities' scopes. Deletion is blocked (409) if any agent or active grant references the set. An update is `409` when it would invalidate an AgentPermissionSetEntry or leave an agent's service requirement uncovered.

**AgentPermissionSetEntry**: One element of `Agent.PermissionSets` — pairs a `PermissionSetID` with a `RequirementType` ("mandatory" or "optional") and an optional `Capabilities` list of Capability Entries. The list selects a subset of the set's capabilities and may tighten optional to mandatory but never relax mandatory. Stored as JSONB in the `agents.permission_sets` column; ordering reflects declaration order and is preserved in storage.

**GrantedPermissionSetEntry**: One element of `UserGrant.GrantedPermissionSets`: a `PermissionSetID` and the explicit `GrantedCapabilityIDs` the user granted from it (JSON `granted_capability_ids`, at least one, unique). The entry's included services are derived from those capabilities. Exchange fails closed when a granted capability has left the set (`grant_permission_set_missing`) or is no longer an Effective Capability of the agent (`grant_permission_set_undeclared`).

**Service Protection**: Business rule preventing deletion of an OAuth2 service if any active grants reference it (returns 409 Conflict). Ensures grants don't reference non-existent services. Requires revocation of all referencing grants before service deletion.

**OAuth2Flavor**: Named enumeration on `ThirdpartyOAuth2Service` identifying the credential format and future token acquisition mechanism. Current values: `standard` (plain client secret string), `google` (Google service account JSON key). Designed for extension. Stored in the `oauth2_flavor` column of `thirdparty_oauth2_services`. Default: `standard`.

**ClientCredential**: The authentication material stored in the `client_secret` field of a confidential `ThirdpartyOAuth2Service`. Structure varies by `OAuth2Flavor`: a plain secret string for `standard`, a serialized Google service account JSON string for `google`. When present, the credential is always encrypted at rest. The API uses the field name `client_secret`.

**GoogleServiceAccountKey**: Structured value object representing the parsed contents of a Google service account JSON key file. Required fields: `type` (must be `"service_account"`), `private_key`, `client_email`, `token_uri`, `client_id`. Validated structurally; cryptographic format of the private key is not verified at configuration time. Parsed exclusively during request validation; not stored as a separate entity.

### AWS Encryption Vault Domain Model

**UserSession**: Kind-qualified aggregate of third-party OAuth2 state, with encrypted access/refresh tokens and expiration metadata, unique per `(PrincipalKind, Principal, ServiceID)`. Agent-kind rows are Service Account Sessions, written only by `oauth2session.ServiceAccountSessionService`; ownership is defined in Third-Party OAuth2 Session Management below. EncryptionPort encryption/decryption retains the `service_id`-only AAD; kind separates row identity, not ciphertext.

**EncryptionContext**: Domain value object containing metadata that cryptographically binds encrypted material to its usage context. Implemented as an immutable single-subject `map[string]string`: `service_id` for user-session tokens and other service-scoped secrets, `kid` for broker signing-key private material. Preserves ADR 008's minimal-context rule while keeping non-service assets semantically correct.

**BranchKeySubject**: Domain value object representing the single encryption subject used for branch-key routing. `service` subjects preserve existing service-backed branch-key identities; `signing_key` subjects give broker signing keys their own namespace.

**BranchKeySubjectKind**: Enum identifying whether a `BranchKeySubject` is service-scoped or signing-key-scoped. Used by branch-key ID generation and validation.

**ContextKeyKID**: The literal `kid` context key used for signing-key encryption contexts. Mutually exclusive with `service_id`.

**EncryptionPort**: Port interface defining the boundary between domain logic and encryption adapters. Provides Encrypt/Decrypt methods with context parameter, enabling the domain to remain independent of specific encryption implementations (AWS KMS, local encryption, etc.). Implementations perform envelope encryption with DEK-per-session pattern and context binding validation.

### Multi-Agent OAuth2 Client Delegation

**MultiAgentClientConfig**: Configuration value object enabling multiple agents to share one upstream OAuth2 client ID. Contains feature gate (`enabled`), `agent_id_param_name`, and `agent_id_claim_name`.

**resolveAgentIdByClientId**: CEL helper function (registered only when feature is disabled) that maps an upstream `client_id` claim value to the broker's internal `agent.id`. Safe because client_id uniqueness is enforced in disabled mode.

### Third-Party OAuth2 Session Management

**UserSession**: Kind-qualified stored OAuth2 state owning encrypted tokens, scopes and expiration metadata, unique per `(PrincipalKind, Principal, ServiceID)`. Human runtime paths read/write only human-kind rows. Agent kind requires the canonical UUID text of an existing Agent; database-generated `principal_agent_id` references that Agent with `ON DELETE CASCADE`, without reclassifying same-text human rows. Agent-kind rows are Service Account Sessions: they also carry `service_account_id`, `service_account_version` and `requested_scopes`, which human rows never carry, and no refresh token ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Refresh Rejection**: An observed terminal provider `invalid_grant` for a stored refresh token, recorded as `UserSession.RefreshRejectedAt`. The broker never predicts refresh-token expiry; a stored, not-rejected refresh token permits refresh attempts but does not guarantee acceptance.

**Requires Reauthentication**: A `UserSession` with a recorded refresh rejection, a Client-ID Invalidation, or an expired access token and no stored refresh token. The domain predicate controls token issuance, consent connection status, active-session reads, and the `requires_reauthentication` API field.

**Session Usability**: The verified ability of a `UserSession` to supply a service's effective provider scopes with matching established client identity now. [20261106-141214-virtual-service-scopes](adrs/20261106-141214-virtual-service-scopes.md) defines domain/log values `usable`, `missing`, `unusable_definitive`, and `unverifiable_transient`. Consent API baseline and candidate usability values map them to `usable`, `missing`, `unusable`, and `unavailable`, respectively; the HTTP adapter translates names, not decisions. Valid, scope-sufficient access remains usable without a refresh token, but a recorded refresh rejection ([046-observed-refresh-token-rejection](adrs/046-observed-refresh-token-rejection.md)) or a Client-ID Invalidation ([20261212-221836-client-id-session-invalidation](adrs/20261212-221836-client-id-session-invalidation.md)) makes the session definitively unusable; expired access requires a successful eligible refresh. Stored refreshability is only eligibility to attempt refresh, not verification of current usability. Unknown refresh-token expiry permits an attempt but does not guarantee success.

**Baseline Usability**: Session Usability for the Agent's configured required provider scopes, using an empty scope set for `require_all_scopes` or no explicit ServiceRequirement. Consent combines this baseline with the selected candidates' usability; it alone does not establish Grant Coverage or satisfaction.

**Candidate Usability**: Session Usability for one covering PermissionSet's effective provider-scope contribution, evaluated against the same verified snapshot as Baseline Usability. Fixed-scope requirements intersect the contribution with the configured ceiling; all-scopes or no explicit requirements use the full contribution. Consent requires every selected candidate to be usable; an unselected failing candidate does not block Save.

**Authorization Continuation**: The server-built post-Save authorize URL carrying the same `session_token` AuthorizationSessionClaims JWE without renewing its expiry. Authorize re-entry validates expiry, principal, Agent and the original request excluding only `session_token`, then re-resolves Service-Scope Bindings before issuance or upstream redirect. Empty/repeated or invalid authorization-session context fails closed with `access_denied` and audit reason `invalid_authorization_session`; this reason does not refer to a third-party UserSession. Consent agent-detail and grant submission also reject empty/repeated tokens rather than treating them as absent. One shared HTTP parser produces the parameter-level `model.ContinuationParameter` (the parsed `session_token` parameter, not the continuation itself) with absent, present or invalid input status; present means a token was parsed, not authenticated. The existing sealed-session validator still owns authentication, and the parsed value redacts the token when formatted or logged.

**Outcome Reason**: `servicescope.OutcomeReason`, the log projection returned by `Outcome.Reason()` for authorization and local refresh. It coarsens structural `CoverageFailure` into selection/coverage reasons, then projects verified `Usability`; it is neither the structural failure nor a new usability state. Constants cover `not_selected`, `required_scopes_uncovered`, `usable`, `missing`, `unusable_definitive` and `unverifiable_transient`. Transient-result handling shares its not-selected precedence: `servicescope.AnyTransient` considers only selected services, so an unselected service whose usability is unverifiable leads to focused consent or a `not_selected` refresh refusal, not `temporarily_unavailable` or `server_error`.

**Grant Coverage**: The grant-derived authorization of one ThirdpartyOAuth2Service for an Agent, computed by `servicescope.Cover` and shared by authorization, consent, local refresh and token exchange. It checks selected UserGrant entries against PermissionSet definitions and Agent service eligibility. `EffectiveScopes` is the union of provider scopes from selected permission sets that include the service, intersected with the ServiceRequirement's configured `required_scopes` ceiling for an explicit fixed-scope requirement. With `require_all_scopes` or no explicit requirements, it is the full selected union. `RequiredScopesCovered` reports whether that effective set contains all configured required scopes; `Failure` distinguishes structural, inclusion, definition, eligibility and empty-intersection denials. Configured required scopes are the Agent's ceiling/coverage requirement, not the selected union. Coverage does not establish Session Usability: requested-service satisfaction also requires verified usability for the effective scopes.

**Virtual Service Scope**: A broker-only scope `<server.enduser.public_url>/sessions/<canonical-id-or-UUID>` requesting a usable, grant-covered session for one ThirdpartyOAuth2Service. It never grants provider scopes, selects permission sets, or changes permanent Agent requirements. ADR 20261106-141214-virtual-service-scopes defines it; `internal/domain/servicescope/` owns its grammar, resolution, coverage and evaluation.

**Requested Service Set**: The deduplicated services named by the Virtual Service Scopes of an authorization request, or by those a refresh request names. It adds request-local requirements without changing the Agent's configuration.

**Service-Scope Binding**: The map from each requested Virtual Service Scope string to its resolved service UUID, sealed in the `session_token` Authorization Continuation. It pins service identity through consent re-entry: authorization fails closed when a scope no longer resolves to its bound UUID. It is never persisted on authorization codes or refresh tokens.

**Callback Generation**: The private `UserSession.CallbackID` identifying the last successful authorization-code credential write. OAuth2 state seals the generation observed when authorization starts. A reconnect compares and replaces it atomically; refresh preserves it. This distinguishes deliberate reconnects from callbacks competing for the same connection state without relying on clock ordering.

**Refresh Lookahead Window**: The interval before a `UserSession` access token expires. `token_refresh.lookahead_duration` sets its default length. Token exchange returns a still-valid token at once, then submits Proactive Refresh when the token is refreshable. Session Sweep uses this window unless `SweepRequest` overrides it. Tokens without an expiry never enter either path.

**Proactive Refresh**: Background refresh after token exchange serves a valid token inside the Refresh Lookahead Window. Each replica deduplicates submissions before it acquires one of its bounded pool slots. A full pool drops the work without delaying token exchange. The locked, update-only session operation protects persistence across replicas.

**Session Sweep**: A synchronous admin-triggered pass across due `UserSession` records, scheduled by an external operator. It reads bounded expiry-then-UUID keyset pages through `UserSessionExpiryRepository`, tracks evaluated IDs to avoid a second outcome when expiry changes, re-checks each row under the refresh lock, and returns a `SweepResult`. The broker has no sweep scheduler or distributed lock.

**SessionExpiryCursor**: The keyset position of a Session Sweep, containing an access-token expiry and a `UserSession` ID. A zero ID and zero expiry start the scan. An expiry without an ID is invalid. A cursor with an ID continues after its expiry-then-ID tuple, including a zero expiry. The read port returns rows in expiry-then-UUID order. The sweep advances this cursor from the last raw row of each page and separately tracks evaluated IDs.

**SweepRequest**: The input value object for a Session Sweep. It holds a lookahead duration, `dry_run`, and page size. Omitted lookahead and page size use the configured defaults. Validation occurs before the sweep evaluates sessions.

**SweepResult**: The result of a Session Sweep: `refreshed`, `skipped`, `failed`, `total_evaluated`, and `dry_run`. In dry-run mode, `refreshed` counts candidates that would be refreshed. Each candidate has one outcome, so `refreshed + skipped + failed = total_evaluated`.

**RefreshTrigger**: The origin of a session token refresh: `on-demand`, `background`, or `sweep`. It supplies the `triggered_by` value for `SessionTokensRefreshed`. The background and sweep metrics use only their respective fixed trigger values.

**SessionTokensRefreshed**: The structured `session.oauth2.token_refreshed` log event after a `UserSession` refresh commits. It records the session owner's `principal`, session ID, service ID, and `RefreshTrigger` without token material. The broker has no event bus.

**Session Health State**: The classification of a stored `UserSession` by access-token expiry (`valid` after the Refresh Lookahead Window, `expiring` within it, `expired` once passed, or `unknown` when not recorded) and by refresh-token usability (`refreshable` true or false). It is derived at query time and never stored.

**Session Health Snapshot**: Per-service counts of `UserSession` records in each Session Health State, computed by one grouped query in each metric export cycle and published as the `oauth2session.sessions` gauge. Every combination of expiry class and refreshability is reported for a service with sessions, with zero when empty. It is not retained between cycles.

**Session Sweep Schedule**: The optional chart-managed CronJob that calls the Session Sweep endpoint on a schedule with request credentials the operator supplies. The chart adds no identity model and the broker still runs no scheduler.

**OAuth2StateToken**: A JWE-encrypted ephemeral token that binds an OAuth2 callback to the initiating request. It contains principal, PKCE verifier, service ID, and redirect URI claims. For resource discovery, it also seals the issuer and effective RFC 8707 audience from the initiating service snapshot. A mismatch with the current service rejects the callback before token exchange. The state lasts 10 minutes (15 minutes at most). Authenticated encryption (A256GCMKW + A256GCM) detects changes.

**AuthorizationSessionToken**: A JWE-encrypted ephemeral token that binds a consent session to the initiating authorization request (ADR 016). Contains agent_id, principal, original authorize URL, and optional CIMD metadata snapshot. Short-lived (10 min TTL). Prevents consent screen spoofing by ensuring all displayed metadata originates from server-attested claims. Used for all authorization modes (local, proxy, CIMD).

**PKCE**: Proof Key for Code Exchange (RFC 7636). Security extension for OAuth2 that prevents authorization code interception attacks. Uses code_verifier (random 32-128 byte secret, base64url-encoded) and code_challenge (SHA256 hash of verifier). Mandatory for all OAuth2 flows with no bypass allowed.

**Upstream Client Authentication**: Four manual modes combine registration and token-endpoint authentication:

- **Static confidential services** leave `Endpoint.AuthStyle` at `AuthStyleAutoDetect` and keep existing client-secret negotiation.
- **Static public services** use an operator client ID, empty `ClientSecret`, and `AuthStyleInParams`. They send no client credential.
- **CIMD confidential services** use `private_key_jwt`, a broker-hosted client ID URL, and the broker-global `cimd_client_authentication` key set.
- **CIMD public services** use the hosted URL, empty `ClientSecret`, and `AuthStyleInParams`. They send no client credential or assertion and require no CIMD key.

For a CIMD confidential service, code exchange uses `AuthStyleInParams`, an empty `ClientSecret`, and one fresh JWT-bearer assertion pair inside the retry loop. Refresh uses the manual form post with one fresh assertion pair. The assertion uses ES256, an advertised `kid`, and the exact client ID URL for `iss` and `sub`. Its sole audience is the configured token endpoint. It expires within five minutes and has a new `jti` for every request attempt. The broker never sends a shared secret or HTTP Basic credential for this mode. A metadata, key, assertion, or provider-validation error fails closed without fallback to public or static authentication.

Every third-party authorization request uses PKCE with `code_challenge_method=S256`. This is unconditional for public and confidential clients. Every code exchange sends the flow-bound code verifier.

**Session Termination**: User-initiated action to delete their OAuth2 session with a third-party service. Removes encrypted tokens from storage and displays warning about affected agents before deletion. Idempotent operation (safe to terminate non-existent sessions).

**OAuth2SessionService**: Domain service that orchestrates OAuth2 authorization flows and session lifecycle. Handles PKCE generation, JWE state token management, authorization URL construction, callback processing, token exchange with retry logic, session encryption/storage, and termination with dependent agent warnings.

**Encryption Context**: Additional authenticated data (AAD) included in token encryption. Binds ciphertext to principal, service_id, session_id, and purpose ("oauth2_token"). Stored as JSONB in PostgreSQL. Used for auditing and prevents cross-context token usage (tokens encrypted for one session cannot be decrypted for another).

### Service Accounts

**Service Account**: A machine credential that a third-party service issued to software, registered with the broker by an administrator, attached to exactly one `ThirdpartyOAuth2Service` for its whole life and bounded by a Ceiling. Identified by a broker-generated `ServiceAccountID` and named by a `canonical_id` unique within its service; the name can be renamed, the ID and Kind cannot. Its credential is stored encrypted under the owning service's `service_id` context and never returned. A service may hold any number of accounts; a service that holds one cannot be deleted. Agents may explicitly reference it through Account Links; deletion is refused while linked. Its Kind owns ceiling-containment grammar (`jwt_bearer` uses literal scopes; unsupported kinds fail closed). Agent Grant writes use links and ceilings only for advisory validation, never decrypt credentials or call providers. At request time an agent subject reaches the service through its linked account: the agent-subject branch checks the link and the ceiling on every request, and the exchange hands out the stored JWT of a `ready` `jwt_bearer` account through a Service Account Session ([20261211-130600-agent-self-grants-and-service-account-links](adrs/20261211-130600-agent-self-grants-and-service-account-links.md), [20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Kind**: How a Service Account obtains tokens. It selects which Credential Formats are accepted and never changes after creation. The first kind is `jwt_bearer`.

**Credential Format**: The shape of a Service Account's secret within its Kind; the credential document is discriminated by it. The first format is `signed_jwt`: a JWT signed outside the broker, stored exactly as submitted, checked for form only (at most 16384 bytes, a compact JWS parsed by `jwx` without verification, `alg` not `none`, not expired when it states `exp`) and never verified. Its `use` is `access_token`.

**Ceiling**: The non-empty set of unique scope values that bounds what a Service Account may ever obtain. The administrator declares it; the broker never compares it with anything inside the stored credential.

**Narrowing**: Whether the broker can ask for less than the Ceiling when obtaining a token for a Service Account. A fact about Kind and Credential Format, derived and never settable; `none` for `jwt_bearer` with `signed_jwt`.

**Credential Summary**: The non-secret recognition data that every Service Account representation carries instead of the credential, computed on each write that carries a credential. For `signed_jwt`: `format`, `use`, the `iss`, `sub`, `kid` and `exp` read from the token without verification (each omitted when absent), and a `SHA256:` fingerprint of the exact stored token. Its values are for display and status only, never for an authorization decision. Status is derived on read: `failed` with `credential_expired` from the instant a stated `exp` has passed, otherwise `ready`.

**Service Account Session**: The agent-kind form of `UserSession`: the token the broker obtained for one Agent at one service from its linked Service Account, with the account, the account version and the effective scopes it was obtained for. One per (Agent, service); encrypted under the service's `service_id` context; never carries a refresh token; removed with its Agent, with its account, and by the operator's session sweep when the Agent Grant is missing or expired or the link changed. A cache, never an authority: every exchange re-runs the agent-subject checks first and reuses the session only for the same account, account version and effective scopes and an unexpired token ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Token Source**: How one Service Account Kind obtains a token for given effective scopes (`oauth2session.TokenSource`): it returns the access token, its type, its expiry when known and the scopes the token carries. The stored-JWT source for `jwt_bearer` decrypts the stored JWT under the service's context and returns it unchanged, with the account's credential expiry and the Ceiling as the scopes carried; it verifies, signs, calls and narrows nothing.

**Excess Access**: The sorted scopes a handed-out Service Account token carries beyond the effective scopes of the request, as its Token Source reports them; the stored-JWT source reports the Ceiling and never reads the token. The exchange succeeds and its audit record lists them as `excess_scopes`; the gateway policy enforces the finer line.

### RFC 8693 Token Exchange

**TokenExchangeRequest**: RFC 8693 token exchange request containing grant_type, subject_token, client_assertion, and resource parameters. Parsed from form-urlencoded POST body to /oauth2/token endpoint. Immutable value object after parsing.

**TokenExchangeResponse**: RFC 8693 compliant response containing access_token, token_type, issued_token_type, and optional expires_in. Returned as JSON from successful token exchange. Format enables clients to use the exchanged token with third-party services.

**Resolved Grant**: The read-only, authorized runtime resolution of a subject's delegation to an Agent for a normalized protected-resource URI: the agent, owning service, active grant, permission-set definitions and effective scopes. Its human form resolves a verified human principal's human-kind UserGrant. Its agent form resolves the Agent's own Agent Grant for an agent subject, carries the Subject Category `agent`, the linked Service Account read without credential columns and no principal ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)). `tokenexchange.GrantResolver` enforces the shared exchange and evaluation invariants; a Resolved Grant is not a new persisted entity or a provider session.

**Access Evaluation**: The AuthZEN operation that authenticates and authorizes a gateway caller, resolves a Resolved Grant and returns a Grant Decision. It issues no token, accesses no provider session and does not replace ExtProc's tool-call authorization.

**Grant Decision**: The outcome of an AuthZEN Access Evaluation: a permit carrying a Grant Context and a bounded freshness (`max-age` ≤ 60 s and ≤ the grant expiry), a consent denial carrying one of nine grant details and the consent URL, an agent-subject denial carrying its reason and no consent URL ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)), an OPA caller-policy denial with `client_policy_denied`, the detected `subject_category` and no consent or delegation information ([20261211-131810-opa-token-exchange-authorization](adrs/20261211-131810-opa-token-exchange-authorization.md)), or a request failure (400/401/403/500, and the OPA fault 503) that is never a decision. Only the exact caller-policy denial variant and an agent-subject denial permit absent consent recovery; other responses without consent recovery remain errors in ExtProc.

**Grant Context**: The credential-free projection of an authorized delegation, a human-kind UserGrant or, for an agent subject, the Agent Grant: subject category, verified human principal (human only), agent, resolved resource (`service_id` is the owning service UUID, `resource_uri` is the protected-resource identity) with effective scopes, grant version and expiry, granted permission sets with the services of their granted capabilities, and `granted_capabilities`, one `{id, canonical_id}` reference per granted capability, de-duplicated and sorted by `canonical_id`. Optional canonical IDs and the grant expiry are omitted when unset, never null; a capability's canonical ID is always present. Current human runtime/wire grant-version projections continue to use `updated_at`; the authoritative stored Grant Revision `(GrantID, Version)` does not change those contracts here. Every permit states `subject_category`. An agent permit projects the Agent Grant of an agent subject: no `subject`, the agent as `agent.id` and the Grant Revision version as `grant.version`, without changing the other principal/agent/scope identity checks ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)). The same projector supplies the resolved delegation members of token-exchange OPA input.

**Policy Consumer**: A broker component owning one OPA engine instance: impersonation or token exchange. Consumers share the adapter, never an engine, revision or configuration value.

**Policy Point**: A place where `authorization.type` selects the authorization: the Caller Policy, or one Impersonation Rule. Not a Policy Consumer, which owns an OPA engine, and not the AuthZEN Policy Decision Point.

**Policy Stage**: The evaluation of one engine at a Policy Point, with the result allow, deny or fault. A `cel` or `opa` policy has one stage; a Combined Policy has a CEL stage and then an OPA stage. Not the failure stage of a Diagnostic.

**Combined Policy**: Authorization of type `cel+opa` at one Policy Point: one CEL stage, then one OPA stage. Both must allow, and both must be configured ([20261223-081718-cel-opa-policy-type](adrs/20261223-081718-cel-opa-policy-type.md)).

**Token-Exchange OPA Engine**: The dedicated runtime under `token_exchange.authorization.opa`, used for third-party exchange, AuthZEN evaluation and approval caller authorization when the type has an OPA stage (`opa` or `cel+opa`).

**Caller Policy**: Authorization of a Privileged Client for exchange, evaluation and approval calls, selected as CEL Authorization, the dedicated token-exchange OPA decision, or a Combined Policy of both. Distinct from the impersonation Rule Authorization Type; it never replaces credential validation or delegation.

**Held Failure**: The first resolution failure after Service resolution, preserved unchanged and released only when the OPA stage of the Caller Policy allows. Denial/fault takes precedence; later resolution steps are skipped.

**Policy Decision Point (PDP) identifier**: The AuthZEN `policy_decision_point`, the broker's `server.enduser.public_url` without a trailing slash. A consumer compares it exactly with its expected value before sending credentials.

**ServiceRef**: Registered third-party service ID carried by exchange responses and errors. It contains no display name or credentials and is excluded from response JSON.

**Session Recovery URL**: Broker-built RFC 8693 `error_uri` for a recoverable `UserSession`. The resolved `ThirdpartyOAuth2Service` ID selects the authorization route; configured `PublicURL` supplies the origin and the encoded `/sessions/<identifier>` service-page return URI (ADR 20261106-141214-service-session-recovery-return). The route starts `OAuth2SessionService` authorization with PKCE. It is separate from the broker authorization server's `/oauth2/authorize` and from grant consent links.

**AuthorizationRef**: Scalar observation context for the registered agent and found user-agent grant evaluated by third-party token exchange. It holds IDs, the stored grant update time, and optional expiry by value, including on expired-grant errors. Responses exclude it from JSON; only broker logs and spans project it, never metric labels. It retains no credentials or grant pointer.

**Grant and Definition Lifecycle Audit**: A domain-owned structured operational log emitted after a committed grant, agent, or permission-set mutation. Committed grant metadata and atomic deletion outcomes identify the actual mutation. Unchanged consent and absent deletes do not emit success. Typed purpose-limited snapshots exclude credentials and profile text. The request-security logger supplies actor/trace context, distinct from grant ownership. `previous_observed_*` fields describe state read before a write, not a transactionally guaranteed predecessor.

As [LOGGING.md section 8](coding-standards/LOGGING.md#8-audit-records) requires, the record stays outside the mutation transaction. Each committed grant deletion produces one record with the typed definition `consent.GrantRevoked`. Failed refresh cleanup adds `refresh_cleanup=failed` to the record and returns the cleanup error.

**Domain Event**: A fact of domain significance, such as GrantRevoked, ApprovalApproved, or JWTValidationFailed. The term describes what happened, not how the broker reports or stores it. An audit record can report a domain event without adding it to the ledger.

**Domain Event Definition**: An immutable declaration of an event identifier and its authoritative owner-visibility permission, represented by `domainevent.Definition`. The service logs the definition under `event` to make the record eligible for the ledger. For example, the consent package declares `consent.GrantRevoked` once with identifier `consent.grant.revoked` and explicit owner visibility.

**Domain Event Occurrence**: One recorded instance of a domain event. `model.DomainEvent` is its ledger representation. The handler mints an `id.DomainEventID` (UUIDv7) to identify each occurrence separately from its event type.

**Event Reference**: An entry in the `references` attribute of a typed audit record. It identifies a related object by type and typed ID and records its operator-defined display name. It does not describe relationships between objects or grant access to the record. The End-User API schema `EventReference` is its wire form in an Activity Entry.

**Domain Event Ledger**: The post-commit projection of audit records that carry a typed Domain Event Definition. It adds no event bus, recorder API, or transactional guarantee. The `DomainEventAppender` and `DomainEventRetention` ports expose append and retention deletion. The `DomainEventOwnerReader` port exposes the owner-scoped read that serves activity. No port updates an occurrence. See the [ledger design](#43-domain-event-ledger) and [20261118-125900-domain-events-as-typed-log-records](adrs/20261118-125900-domain-events-as-typed-log-records.md).

**Activity Entry**: The owner-facing view of one Domain Event Occurrence: its ID, its event identifier, its event time, and the attributes that the Supported Activity Event allows. It exists only in a response of `GET /api/me/activity`.

**Supported Activity Event**: An event identifier together with the attributes that an Activity Entry can contain for it. `internal/domain/activity` owns the list. An entry of the list narrows what the Domain Event Definition permits and never widens it. The first and only one is `consent.grant.revoked`.

**Activity Cursor**: An opaque position in a user's activity, made from the event time and the ID of the last entry on a page. It holds no identity and no authorization.

**Owner-Matchable Principal Policy**: A principal policy that is declared deterministic and one-to-one, so that a stored principal identifies exactly one principal. The broker serves activity only under such a policy. The identity policy is the only one with this declaration. See the [ledger design](#43-domain-event-ledger) for the rule that applies to a policy change.

**Diagnostic**: Immutable token-exchange classification: outcome, failure stage/detail, recovery recommendation/target, and exchange kind. It contains no credentials or free-form errors.

**Session Operation Metadata**: Immutable classification at a session-operation origin, with bounded operation, detail, kind, dependency, HTTP status, and allowlisted OAuth code. Exchange diagnostics derive from this metadata, not error descriptions.

**ClientAssertion**: JWT authenticating the privileged client (API gateway or reverse proxy) making the token exchange request. Contains privileged client identifier in the `sub` claim. Validated against the external client-assertion trust anchor's JWKS, not against broker-minted credentials. Represents the privileged client's identity and authorization to perform token exchange.

**ClientAssertion Trust Anchor**: The external identity provider configured by `token_exchange.client_assertion.issuer_uri` whose issuer and JWKS validate privileged-client `ClientAssertion` JWTs. It may use an explicit `token_exchange.client_assertion.jwks_uri` when the IdP has no discovery endpoint. Alternatively, `token_exchange.client_assertion.jwks` (inline JWK Set) or `token_exchange.client_assertion.jwks_file` (file in the Trust Directory) supplies the keys with no discovery and no outbound request. At most one of `jwks_uri`, `jwks`, and `jwks_file` may be set (Key Set Source, ADR 040). It defaults to the proxy upstream in `proxy` and `hybrid` modes; `local` mode has no proxy upstream and therefore requires an explicit external issuer. The broker's own issuer is rejected as this anchor so broker-minted tokens can never authenticate as privileged-client assertions.

**SubjectToken**: JWT containing both user principal and agent identifier from the upstream OAuth2 server. Principal extracted via configurable CEL expression (default: sub claim). Agent identifier extracted via configurable CEL expression (default: azp claim). Identifies the end-user and agent on whose behalf token exchange is requested.

**ResourceURI**: URI identifying the target resource or third-party service for token exchange. Normalized (trailing slashes removed) before storage and lookup. Matched against service protected_resources to determine which third-party service to exchange tokens for. Example: "<https://api.github.com>" or "<https://github.com/api/v3>".

**Privileged Client**: The authenticated intermediary (API gateway or reverse proxy) across token exchange, AuthZEN evaluation and machine-facing approval calls. It authenticates with a verified client assertion; a subject token additionally identifies the user and agent for exchange, evaluation and approval creation.

**CEL Authorization**: The default Caller Policy implementation, evaluating a boolean expression over verified client-assertion and subject-token claims and request context. It defaults to `true` for validated callers. Dedicated token-exchange OPA is the alternative. In a Combined Policy, CEL Authorization is the first stage and its expression must be explicit; credential validation and CEL claim extraction remain independent.

**Protected Resources (Feature 035)**: An unordered set of normalized routing URIs owned by a `ThirdpartyOAuth2Provider` for RFC 8693 token exchange. It is separate from the RFC 8707 effective token audience at `authorization_params.resource`. Migration `027` replaces the provider's `TEXT[]` column and GIN index with `service_protected_resources`, whose `resource_uri` is a global primary key. One normalized URI belongs to at most one service. The strong service ETag versions active configuration and owned routing resources. A full-service update that supplies `protected_resources` must use the current ETag. Omission or `null` preserves the set. Single-resource add, remove, and rename operations are atomic deltas without `If-Match`. Failed discovery status writes do not change the ETag.

### RFC 8693 User Impersonation (Feature 037)

**Target Agent**: The existing registered `storage.Agent` selected from the canonical suffix of the routing `audience_prefix`. It supplies issued `agent_id`, local-token CEL `agent.*`, request `agent_id`, audit identity, and `AllowedScopes` policy for the optional impersonation scope request; an empty allow-list is unrestricted. It is not the privileged client.

**Impersonation Rule**: An ordered, self-contained configuration entry (`oauth2_authorization_server.impersonation.rules[]`) bundling per-role semantics keyed by role name (`client_assertion`, `actor`, `subject`) — each declaring its expected audience and CEL identity extraction — a non-empty list of trusted-issuer anchors that declare which roles they may sign (`signs_roles`), and exactly one authorization of type `cel` (a CEL predicate), `opa` (an OPA decision) or `cel+opa` (both, in this order). Rules are evaluated first-match; a rule matches only when every required credential validates against its issuers AND its authorization allows, otherwise evaluation falls through to the next rule. The same issuer identifier may appear across multiple rules. Represented by `ImpersonationRuleConfig` in `internal/ports/config.go`.

**Trusted Token Issuer**: An operator-configured external identity authority, scoped within a single rule, that specifies how its signing keys are trusted (`issuer_uri`; an optional key source, which is at most one of `jwks_uri`, an inline `jwks`, or a `jwks_file` in the Trust Directory; `jwks_min_refresh`/`jwks_max_refresh` bounds, which are not allowed with `jwks`), its explicit non-empty permitted signing-algorithm allow-list (`allowed_algorithms` — asymmetric only; `none` and `HS*` always rejected, CR-007), and which signed credential roles it is permitted to sign (`signs_roles`, CR-008). Identity extraction and expected audience are declared per role on the rule, not on the issuer. Within a rule each `issuer_uri` MUST be unique; the broker's local issuer is rejected for the `client_assertion` role. Represented by `TrustedTokenIssuerConfig` in `internal/ports/config.go`.

**Privileged Client Identity**: The non-empty identity extracted from a cryptographically validated client assertion. It is used only for rule authorization and audit; it is never presented to local issuance as a broker Agent.

**Actor Identity**: The non-empty identity extracted from the validated actor token via the selected rule's `actor` role `principal_expression`, represented with its validated issuer as the standardized `act.iss` and `act.sub` claims in a successful impersonated broker token.

**Subject Category**: `id.SubjectCategory`, `human` or `agent`. In impersonation it is the per-rule classification: `agent` only when the raw string `sub` exactly equals the audience-selected target UUID and the subject is signed and verified or, if unverified, the rule has type `opa` or its CEL predicate (type `cel` or `cel+opa`) binds `subject_token.sub`; a `sub` that is another registered agent's UUID is a rejected cross-agent request (ADR 045 decision 2b); otherwise `human`. Classification precedes and is independent of eligibility. At token exchange and in the delegation check it is the outcome of `agent_subject_expression` detection, and the wire member `subject_category` in permits, denials, exchange responses, gateway policy input and audit records states that outcome ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Allowed Subject Categories**: Per-rule eligibility list containing one or two distinct values from `human` and `agent`; omitted means `[human]`. A classified ineligible request falls through; a human delegation denial remains terminal.

**Agent-Subject Token**: An Impersonated Broker Token produced by Self-Agent Issuance: reserved `sub == agent_id == target UUID` and the existing `act`, without a category claim. Third-party exchange, the delegation check and subject-token approval authentication detect it with the boolean CEL detector `token_exchange.claim_extraction.agent_subject_expression` (default: guarded `sub == agent_id`; a replacement must reference `subject_token.sub`). Approval authentication rejects it before human state access; third-party exchange and the delegation check send it down the agent-subject branch, which reads agent-kind state only ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)). A non-matching replacement sends such tokens down the human path and removes that guarantee. This detector is unrelated to the issuance binding controls, which apply to CEL rules only.

**Rule Authorization Type**: The authorization one impersonation rule selects in `authorization.type`: `cel`, `opa` or `cel+opa`. "OPA rule" means a rule of type `opa`, which has no static binding controls. Distinct from the shared Impersonation OPA Engine runtime and the deployment-wide token-exchange Caller Policy selector.

**Impersonation OPA Engine**: One Policy Consumer, configured under `oauth2_authorization_server.impersonation.opa` and shared by every rule with an OPA stage (`opa` or `cel+opa`). It loads managed bundles through a Policy Bootstrap or a local bundle once at startup. The broker OPA adapter also implements the independent Token-Exchange OPA Engine; instances never share stores or revisions.

**Policy/Data Revision**: An immutable snapshot of all configured bundles, compiled modules and copied data belonging to one consumer engine, with broker `policy_admission_id` distinct from manifest `policy_label`. Admission requires every exact configured decision rule. Each request pins one revision; impersonation uses it for every rule with an OPA stage (`opa` or `cel+opa`). Consumers never share revisions.

**Policy Bootstrap**: The contained restricted configuration for either consumer's dedicated OPA engine (`opa.policy.config_file`), limited to `services`, `bundles`, `keys`, `labels` and `plugins.aib_bearer_token_file`; no OPA-native local-file references or decision logs.

**Self-Agent Issuance**: Agent-category impersonation under `045-agent-subject-impersonation`: an eligible, rule-authorized request whose agent-category subject `sub` equals the target UUID mints a token for the target agent itself, without human User Delegation. Issuance consumes no Agent Grant; administrative self-grant is a distinct consent-context resource, not an issuance prerequisite. The issued token can be exchanged for a linked Service Account's token, which the Agent Grant then governs ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)).

**Subject Identity**: For humans, the non-empty identity extracted from a validated signed subject token or an allowed unverified subject JWT via the selected rule's `subject` role `principal_expression`. It is represented as the `sub` claim and, byte-for-byte, as `id.Principal` for the mandatory `(principal, target agent)` user-delegation check. For eligible agents, the represented subject is the target UUID, even though principal extraction must still succeed. The impersonation audit `subject_identity` field records this represented identity. It may be accompanied by an optional `email` claim produced from the role's optional `email_expression`, fed through the existing local-token `principal` CEL context so `token_claims_expression` mints it unchanged.

**Impersonated Broker Token**: A locally issued token minted by the normal local access-token path, carrying target-derived `agent_id`, subject identity, protected `act.iss`/`act.sub`, optional email, granted JWT `scope`, and normal local-policy claims. The routing URI never forces `aud`; local token policy may emit it or omit it.

**User Delegation (UserGrant)**: The human-kind runtime form of the shared persisted UserGrant: an existing delegation from a human subject principal to a target agent, never an administrative Agent Grant. After rule authorization, impersonation evaluates this grant and its service sessions through `ports.ConsentChecker`. Eligible agent-category requests skip the evaluation under [045-agent-subject-impersonation](adrs/045-agent-subject-impersonation.md). Impersonation never creates or infers consent. An unmet condition returns `access_denied` with the target consent URI; missing and expired grants have the same protocol response.

**Consent Status**: A consent-domain decision for a resolved Agent and human Principal. It requires an active UserGrant with current Agent permission-set declarations, usable UserSessions for every included service, and mandatory service sessions with required scopes. Browser `/oauth2/authorize` uses it before a local authorization code. Local human impersonation uses it after rule authorization and before minting. A consent denial sends the user to the Agent's consent page; a repository failure returns `server_error` without a recovery signal.

### ExtProc (Envoy External Processor) Domain

**ExtProc**: Envoy's External Processor (ExtProc) gRPC protocol allowing a standalone microservice to intercept and modify HTTP requests/responses in real-time. The extproc-token-exchange service implements this protocol to transparently exchange OAuth2 tokens.

**agentgateway**: Envoy-based reverse proxy deployed alongside the identity broker and ExtProc service. Configures Envoy's ExtProc filter to delegate token exchange decisions to the extproc-token-exchange microservice. Routes requests from agents through the ExtProc filter before forwarding to upstream services.

**Exchanged Token**: OAuth2 access token obtained via RFC 8693 token exchange, scoped to a specific downstream service (resource URI). Replaces the original Bearer token in request headers. Used by agents to access third-party services without exposing their original credentials.

**ExchangeResultBinding**: The permit principal, agent UUID, sorted, de-duplicated resource scope set and grant update instant that atomically first claimed an exchange-result handle; for an agent subject, the subject category, agent UUID, scope set and Grant Revision `(GrantID, Version)` with no principal ([20261218-132438-agent-subject-token-exchange](adrs/20261218-132438-agent-subject-token-exchange.md)). Exchange response identities must match the permit before claim; mismatch fails closed. Shared result copies have one immutable binding; new installations have new identities even for identical credentials. It proves compatible local reuse, not provider scopes or broker exchange provenance, and is not IETF Token Binding (RFC 8471) proof of possession (ADR 048 §10).

**PermitResolver**: The ExtProc port and permit-cache implementation (`server.PermitResolver`, `grantcontext.PermitResolver`) that fetch fresh AuthZEN permits. Unlike the broker's `tokenexchange.GrantResolver`, it does not validate subject tokens or enforce UserGrant invariants. It maps the wire `subject.id` to the principal used by OPA; an agent permit has no `subject`, so no principal reaches the policy input and the agent is `agent.id`. Enabled mode checks it against the exchange-response approval identity under ADR 036; it does not replace that identity. It returns a distinct, uncached caller-policy denial while preserving consent-denial semantics.

**Singleflight Refresh**: Deduplication pattern preventing concurrent duplicate token exchange requests for identical (subjectToken, resourceURI) pairs. Uses `golang.org/x/sync/singleflight` to ensure exactly one exchange request completes while others wait for the result. Improves performance and reduces load on identity broker.

**Client Assertion**: JWT containing privileged client credentials (API gateway or reverse proxy) used to authenticate the token exchange request to the identity broker. ExtProc obtains it through the `client_credentials` grant at startup. The background goroutine refreshes it when remaining lifetime is less than the greater of 20% of total lifetime and 30 seconds.

**MCP Streamable HTTP**: Model Context Protocol transport mode allowing JSON-RPC communication over HTTP with streaming capabilities. Used by ExtProc to forward tool calls to MCP servers while maintaining transparent token exchange for authentication.

**Approval Identity**: The verified `principal` and canonical `agent_id` returned by the broker token-exchange response. ExtProc uses it as the only approval-cache key source.

**Approval Cache**: Per-process approval records returned by the broker. Records are matchable only when approved, in scope, unconsumed, and timestamped with `approved_at`. A match requires a successful broker sync within `tool_approvals.max_staleness`, which defaults to 60s.

**Long-Poll Syncer**: The ExtProc worker that refreshes approval records with the broker ETag protocol.

**Approval Gate**: The ExtProc component that applies human decisions to a standalone MCP tool call. It runs after OPA returns `approval_required`, and it finds an existing decision before each assessment. In the `auto_approve` mode, an assessed call that meets all conditions of an Automatic Approval proceeds without a pending approval.

**Decision Model**: An external model that returns typed answers with probabilities for typed questions about supplied content. It does not generate text. The term is different from the "four-valued decision model" of the policy result in `specs/026-extproc-approval-sync`.

**Organization Context**: The name, the description, and the internal domains of the organization that operates the deployment. The operator writes them one time in the ExtProc configuration. They are trusted context for each question.

**Question Set**: The typed Assessment Questions for each assessed call. The product supplies the default set, and a list in the configuration replaces the full set. The full set is valid, or ExtProc does not start.

**Assessment Question**: A named, typed question (`predicate` or `score`) with fixed text. A higher value shows more risk. It has no text for the approver.

**Tool Definition**: The data that an MCP server lists for one tool: name, description, input schema, and annotations. It is a claim of the server. ExtProc learns it from tool listings, and the broker does not store it.

**Definition Partition**: The local key under which ExtProc keeps the Tool Definitions of one listing: the principal, the agent UUID, and the resource URI of the token exchange, with the grant ID, the grant update time, the granted capability IDs, and the effective scopes of the permit, or else with a local identifier of the exchange result. For an agent subject, the Grant Revision replaces the principal and the grant update time. ExtProc keeps only its SHA-256 digest, and the digest never leaves ExtProc. It is not the `ExchangeResultBinding` and not an OAuth scope.

**Assessment Context**: The document that the Decision Model receives for one call: the Organization Context, the target server name, the Tool Definition, and the tool name and arguments of the call. ExtProc discards it after the call.

**Answer**: The validated result for one Assessment Question, with an answer status and its probabilities.

**Assessment**: The status and the Answers for one call, with the answering model. It is evidence for the policy. The approver does not see it.

**Assessment Function**: The policy function `aib.assessment()`. A policy calls it to ask for the Assessment of the call. It has no argument and always returns an Assessment with a status. ExtProc assesses a call only if the policy evaluation of that call calls the function.

**Automatic Approval**: The outcome in which an assessed call proceeds without a person. Invariant: an `allow` result of an evaluation that called the Assessment Function lets a call proceed without a person only if the mode is `auto_approve`, the status of the Assessment is `complete`, and no permanent denial applies in approval state that is fresh or that ExtProc read again before the forward. A policy cannot disable a condition. The outcome creates no approval record and changes none.

### OAuth2 Server Mode

**BrokerClientCredential**: OAuth2 client credentials generated by the broker and bound to exactly one Agent. Contains hashed client secret (Argon2id, PHC format). `client_id` equals the agent's UUID string — no separate field needed. One credential per agent enforced by UNIQUE on `client_credentials.client_id`. Lifecycle: generated on demand via Admin API, replaced atomically on rotation, cascade-deleted with agent. Source: [client_credential.go](internal/domain/storage/client_credential.go).

**CredentialService**: Domain service in `internal/domain/oauth2server/credential_service.go` that owns broker credential creation, rotation, and revocation. It checks agent existence and selects creation or replacement through repository ports. The builder injects it into the admin handler through `ClientCredentialManager`. The handler retains HTTP response formatting and existing success logs.

**StorageTransactionManager**: Shared context-based transaction contract in `internal/ports/storage.go`. Participating PostgreSQL repositories select the ambient transaction through `storageExecutor`.

**RefreshTokenSession**: An existing stored local refresh token, identified by its signature and Fosite request chain. Its nullable `grant_id` binds refresh authority to one user grant. Null legacy rows require an active grant created no later than the refresh row.

**SigningKey**: An asymmetric key pair scoped to a `key_domain`. `token_signing` keys support ES256 or RS256 and sign locally-issued JWT access tokens; `cimd_client_authentication` keys support ES256 only and sign outbound client assertions. Each domain has separate current-key and activation-grace state, while `kid` remains globally unique. Private material is PEM-encoded and encrypted via `EncryptionPort`; the corresponding public JWK is stored alongside it for publication without decryption. Migration 033 leaves existing public JWKs nullable; the first JWKS rebuild for an older token-signing key derives and backfills its public JWK once. Newly added current keys may wait behind an `activates_at` grace period so JWKS caches can learn them before they begin signing; if local or hybrid mode starts with no active token-signing key, `Builder` calls `SigningKeyService.EnsureInitialKey` to auto-generate one immediately. Keys remain in their public key set until explicitly soft-deleted via `removed_at`. Located in `internal/domain/storage/signing_key.go`.

**SigningKeySetVersion**: Database-backed, monotonically increasing revision of signing-key rows. Migration `033` updates it in the same transaction as each key mutation. Every broker JWKS request and broker-local token validation reads the revision before using the 45-second in-process JWKS cache and rechecks after a rebuild. A failed revision read fails closed. With a healthy shared database, a request that starts after the key removal commits rejects or omits that key on every replica. A JWKS error never serves a stale set. Requests already in flight are not covered. HTTP `max-age=300` only bounds compliant consumers of successful JWKS responses. Independent verifier caches and intermediaries have no broker-enforced revocation deadline. New current keys start their 600-second activation grace immediately before persistence. This leaves 270 seconds beyond one 300-second cache lifetime and a 30-second rebuild under healthy-service conditions.

The outbound CIMD public JWK cache uses the same revision and 45-second lifetime. It stays separate from the broker token-signing JWK cache. It does not cache decrypted CIMD private keys.

The public JWK is a verification trust anchor: write access to `signing_keys.public_jwk` must be protected as strictly as write access to signing keys, since substituting it could authorize tokens signed outside the broker without decrypting the stored private key.

Legacy JWKS rebuilds share work across requests but have their own 30-second deadline; canceling one request does not cancel a rebuild needed by other callers. If a legacy public key was derived but the backfill write fails, the broker logs a warning and publishes the derived key for that rebuild. A not-found result from concurrent key removal still prevents publication; malformed stored public JWKs are never replaced with decrypted material.

The conditional legacy public-JWK backfill reports whether this call wrote the trust anchor or another writer already set it. A structured event records `kid`, `outcome` (`written` or `already_set`), UTC `at`, and an RFC 7638 SHA-256 public-key thumbprint; for `already_set`, the fingerprint is read from the persisted key. No private material is logged.

**Token signing cache**: `SigningKeyService` caches the current signer's parsed private JWK, identified by `kid` and its published public key, for up to 45 seconds per process; a deadline timer clears idle entries. Repeated local-token issuance reuses it without decrypting or parsing the PEM again; simultaneous misses, including failed decryptions, share one in-flight load with a 30-second deadline, and each request can cancel its wait independently. Keys without persisted public material are never cached because their JWKS availability still depends on decrypting the private key on each request. Successful key generation, promotion, and deletion invalidate the local cache; loads still in progress when invalidation occurs are discarded and reselect the current key. Every mint still reads `GetCurrent` from the repository before using cached material, so a different replica's promotion or deletion changes key selection immediately rather than allowing an old signer to issue tokens against a newer JWKS. Failed lookups or decryptions do not fall back to cached material.

**SigningKeyBootstrapCoordinator**: Port in `internal/ports/oauth2server.go` that serializes `EnsureInitialKey` across broker replicas that share a database. PostgreSQL uses an advisory transaction lock. Callers must do all bootstrap work with the callback context from the coordinator.

**AuthorizationCode**: Ephemeral, single-use code issued by the authorization endpoint and exchanged for an access token. Stored as SHA-256 hash. Expires after 60 seconds. Invalidated atomically on first use via `UPDATE ... SET used_at WHERE used_at IS NULL`. PKCE (S256) always required. Located in `internal/domain/storage/authorization_code.go`.

**Agent Redirect URI Host Pattern**: An Agent-registered HTTPS callback URI whose hostname contains `*` in one or more subdomain labels. Each `*` matches zero or more characters within one hostname label. It never matches a dot. The registrable domain and public suffix remain literal. Scheme, port, path, and query must match exactly. This grammar applies only to Opaque Agent Clients, not CIMD callbacks. It is separate from the tool-name and parameter globs in [ADR 035](adrs/035-shared-tool-pattern-matching.md).

**PrivateUseRedirectURI**: A native-app redirect URI with a private-use scheme (RFC 8252 §7.1), such as `com.example.app:/oauth2redirect/example-provider` or `github-app://oauth/callback`. `urivalidation.IsValidPrivateUseRedirectURI` enforces R1–R6: a restricted ASCII character set, canonical form, no opaque URI or userinfo, a safe scheme, a valid single-slash path or lowercase authority, and no dot path segments. Only an Agent's `redirect_uris` can authorize it; a CIMD client also needs the URI in its document. Match it byte for byte (ADR 042).

**ClientID** (credential): String-typed identifier for broker-issued OAuth2 client credentials. Always equals the agent's UUID string. Globally unique. Bound to authorization codes for rotation safety. Located in `internal/domain/id/string_ids.go`.

**KeyID**: String-typed identifier for JWT signing keys (`kid` claim). UUID format, immutable after creation. Used in JWT headers to identify the signing key for token validation. Located in `internal/domain/id/string_ids.go`.

**OAuth2ServerProvider**: Domain service (`Provider` struct) in `internal/domain/oauth2server/provider.go` that wires fosite protocol handlers (AuthorizeExplicitGrantHandler, ClientCredentialsGrantHandler, pkce.Handler) with custom strategies (JWXAccessTokenStrategy, RandomCodeStrategy). Exposes domain-native methods (HandleClientCredentials, HandleAuthorize, HandleAuthorizationCodeExchange). Fosite types are contained within this package and never leak into ports or HTTP handlers.

**TokenClaimsExpression**: CEL expression evaluated at token issuance time to produce custom JWT claims. Has access to `agent`, `principal`, and `request` variables. Return type must be `map[string]dyn`. Base claim keys (iss, sub, iat, exp, jti, kid, agent_id, scope) are silently stripped from the result to prevent override. Compiled at startup — invalid expressions cause startup failure (fail-closed). Located in `internal/domain/oauth2server/token_claims_cel.go`.

**Domain Model Invariants**: (1) A unique constraint on `client_credentials.client_id` enforces one credential per agent. (2) Each `key_domain` has at most one active signing key with `is_current` set. The domain service checks this before the write. PostgreSQL checks this in atomic delete and promotion operations and with the partial unique index `idx_signing_keys_single_current_active_per_domain` from migration `034`. (3) Authorization codes expire after 60 seconds and permit one use. An atomic `MarkUsed` (`UPDATE` with `WHERE used_at IS NULL`) and an expiry check enforce these limits before token exchange.

**ModeStrategy**: Domain interface that determines whether a classified agent is permitted in the active OAuth server mode. Single method: `AcceptsClientType(ClientType) bool`. Three implementations wired by the builder at startup: `proxyModeStrategy` (accepts ProxyClient only), `localModeStrategy` (accepts CIMDClient and LocalClient), `hybridModeStrategy` (accepts all client types). Strategy is injected once at startup — no runtime mode checks in handlers. Located in `internal/domain/oauth2/mode_strategy.go`.

**OAuthServerMode**: Enumeration (`internal/domain/oauth2/servermode`) defining the three legal broker operating modes: `proxy` (all agents forwarded to an upstream OAuth2 server), `local` (all tokens minted locally by the broker), `hybrid` (both proxy and local agents coexist; dispatch per request based on `ClientType`). Stored as a string in config; typed as `servermode.Mode` to prevent unchecked string comparisons in handler and service code.

**ClientType**: Enum (`internal/domain/storage`) classifying an Agent at request time based on its registered identifiers. `ProxyClient` — has a `ClientID`; requests forwarded to upstream. `LocalClient` — no `ClientID` and no `ClientURIs`; tokens minted locally. `CIMDClient` — has `ClientURIs` but no `ClientID`; tokens minted locally after CIMD document fetch. `AmbiguousClient` — has both `ClientID` and `ClientURIs`; rejected as `invalid_client` during client resolution. Computed by `Agent.ClientType()` — never stored.

**ProxyModeConfig**: Configuration value object (`internal/ports/config.go`) carrying the upstream OAuth2 server coordinates required when `mode` is `proxy` or `hybrid`: `upstream_issuer_uri`, `upstream_authorize_endpoint`, `upstream_token_endpoint`, `upstream_timeout`, `upstream_jwks_min_refresh`, and `upstream_jwks_max_refresh`. The JWKS refresh bounds apply a floor and ceiling to the upstream JWKS cache cadence. All proxy fields are ignored (and must be empty) in `local` mode.

**LocalModeConfig**: Configuration value object (`internal/ports/config.go`) carrying local token issuance parameters required when `mode` is `local` or `hybrid`: `token_ttl`, `token_claims_expression`, and optional `issuer_uri`. `issuer_uri` overrides the JWT `iss` claim and the RFC 8414 endpoint base independently of `server.enduser.public_url`, enabling deployments behind CDNs or reverse proxies. Defaults to `server.enduser.public_url` when absent. All fields are ignored (and must be empty) in `proxy` mode.

**TokenGrantResolution**: Port-layer DTO (`internal/ports/oauth2.go`) returned by `OAuth2Service.ResolveForTokenGrant`. Carries `AgentID`, `ClientID` (nil for local/CIMD agents), and `ClientType` — the minimal scalar projection of `storage.Agent` that the token grant adapter layer needs. The domain entity itself (`storage.Agent`) is consumed by the service and never crosses the adapter boundary.

**TokenGrantStrategy**: Adapter-layer interface (`internal/adapters/http/enduser`) for processing OAuth2 token grant requests. Receives `*ports.TokenGrantResolution` rather than a domain entity. Three implementations: `proxyTokenGrantStrategy` (forwards to upstream, replaces broker UUID with upstream `client_id`), `localGrantStrategy` (delegates to fosite via `TokenMintingStrategy`), `hybridTokenGrantStrategy` (dispatches to proxy or local sub-strategy based on `resolution.ClientType`).

**TokenOutcomeService**: Domain service in `internal/domain/oauth2/token_outcome_service.go` that applies proxy client association and response-verification policy. `OAuth2TokenProxy` handles upstream HTTP through an adapter. The response port lets the domain request complete bytes for agent-ID verification without an HTTP dependency. The HTTP strategy owns tracing, header forwarding, response closure, and unchanged streaming when verification is disabled. `OAuth2TokenHandler` retains its existing resolution and dispatch interface.

**AuthorizationProceedStrategy**: Adapter-layer interface for the "proceed" branch of an authorization decision — invoked when a grant exists and the broker should advance the flow. `proxyProceedStrategy` issues a 302 to `decision.RedirectURL` (the upstream authorize URL). `localProceedStrategy` calls `AuthorizationCodeIssuer.IssueAuthorizationCode` and redirects with `code=` to the client's `redirect_uri`. `hybridProceedStrategy` dispatches to proxy or local based on `decision.ClientType`.

**Mode Strategy Pattern**: The mechanism by which `OAuthServerMode` drives the entire request-handling topology at startup time rather than via runtime branching. The builder selects and wires the appropriate `ModeStrategy` (domain, controls `AcceptsClientType`) and `AuthorizationProceedStrategy`/`TokenGrantStrategy` (adapters) based on the configured mode. For hybrid mode, both proxy and local strategies are created and wrapped in dispatching composites. Handlers and services never inspect the configured mode string — they receive pre-wired strategies.

### JWKS Aggregation Domain

**AggregatedKeySet**: The `jwk.Set` value returned by `JWKSPublisherService.PublishJWKS()` for `/oauth2/jwks.json`. It is assembled from mode-appropriate `token_signing` sources: local signing keys only (`local` mode), upstream keys republished verbatim (`proxy` mode), or both sets merged with kid-uniqueness enforcement (`hybrid` mode). The publisher does not persist a separate snapshot; upstream material comes from the cached `JWKSPort` adapter state, while local public keys come from `SigningKeyService`'s in-process cache. It never contains CIMD client-authentication keys or private key material.

**KeySource**: A conceptual origin of public JWK material used during `PublishJWKS()`, not a standalone interface in the current code. Two sources are used directly by the publisher service: the broker's local `SigningKeyManager` (local signing keys generated by the admin API) and the upstream JWKS adapter (`JWKSPort`) that fetches and caches the upstream authorization server's public keys. Only the sources relevant to the active `OAuthServerMode` are consulted at request time.

**Local JWKS refresh**: `SigningKeyService` caches the public key set for 45 seconds and deduplicates concurrent rebuilds with singleflight. Each request checks the shared key-set revision, rebuilding on a change and failing closed when that revision cannot be read. Successful generation, promotion, and deletion also invalidate the instance-local cache. The separate HTTP JWKS `Cache-Control` max-age remains 300 seconds, within the existing 600-second activation grace period.

**JWKSPublisher**: Domain service (`JWKSPublisherService` in `internal/domain/oauth2/jwks_publisher.go`) implementing the `JWKSPublisherPort` interface. On each request it reads the current mode-appropriate key sources, merges them, enforces kid-uniqueness across local and upstream keys, tracks upstream freshness, and returns `ErrUpstreamUnavailable` or `ErrKidConflict` sentinel errors when the verification surface is incomplete. Mapped to HTTP 503 at the handler layer.

### Trust Anchor Key Sets (Feature 052)

**Key Set Source**: The origin of one trust anchor's public verification keys: `remote` (explicit or discovered `jwks_uri`, or ADR 029 upstream reuse), `inline` (`jwks`), or `file` (`jwks_file`). Exactly one per trust anchor, immutable after startup, never shared with another trust anchor's verification. It is distinct from the JWKS Aggregation domain's **KeySource**, which describes inputs to the broker's *published* key set.

**Local Key Set**: A startup-validated JWK Set from an inline or file Key Set Source. It contains at least one public asymmetric key, a unique non-empty `kid` on every key, approved algorithms when `alg` is present, and at most 1 MiB of data. It is never published.

**Trust Directory**: The operator-designated directory (`security.trust_material_dir`) that is the only place from which the broker reads key-set files. It is absolute, resolves to an existing directory, and is not the filesystem root. The broker opens files beneath it through `os.Root`.

### Inbound Client ID Metadata Document (CIMD) Domain

**ClientIDMetadataDocument**: Immutable value object representing a parsed CIMD JSON document fetched from a client's registered HTTPS URL. At construction, `client_id` must match the fetch URL, `redirect_uris` must not be empty, `token_endpoint_auth_method` must not use a client secret, and `client_name` must not match the keyword blocklist. Each redirect URI must be same-origin HTTPS, loopback, or a structurally valid private-use URI. `ValidatePrivateUseRedirectURIs` checks private-use entries against the resolved Agent's `redirect_uris` on every resolution, including cache hits. Located in `internal/domain/oauth2/cimd/`.

**CIMDCacheEntry**: In-process (non-persisted) cache record keyed by the Client ID Metadata Document URL. Fields: URL (cache key), parsed Document, FetchedAt timestamp, ExpiresAt (computed from HTTP cache headers clamped to operator TTL bounds). Stored in a `sync.RWMutex`-protected map; expired entries are lazily evicted on next access. Located in `internal/domain/oauth2/cimd/`.

**ClientIDMetadataDocumentURL**: A validated HTTPS URL used as a concrete `client_id`. Invalid URLs cannot enter client resolution. The validator requires HTTPS, a non-empty path, no `.` or `..` path segments, no fragment, no userinfo, port 443 or absent, no wildcard, and no percent-encoded `/` or `\` in the path. Located in `internal/domain/urivalidation/`.

**SSRFBlocklist**: Immutable value object holding CIDR ranges blocked for outbound HTTPS fetches. The policy includes RFC 6890 special-purpose ranges and operator `extra_blocked_cidrs`. The outbound adapter checks resolved IP addresses through `net.Dialer.Control` before TCP connect. Located in `internal/domain/netpolicy/`.

**BrandPinMismatchDetected**: Domain audit event emitted as a structured log entry when a CIMD document's `client_name` differs from the registered Agent's `DisplayName`. Non-blocking — authorization proceeds, but the mismatch is recorded. Fields: AgentID, Agent.DisplayName, CIMD client_name.

**ClientResolver**: Strategy interface injected into `OAuth2AuthorizationService` that resolves a `client_id` from an authorization request to an Agent and optional CIMD metadata. One implementation — `AgentClientResolver` — serves both modes, selected by `cimdService` presence: when nil (CIMD disabled), URL-format client IDs are rejected with `invalid_client`; when set (CIMD enabled), URL-format client IDs are routed through CIMD fetch/validate/cache, non-URL IDs fall through to UUID lookup. Located in `internal/ports/cimd.go` (interface) and `internal/domain/oauth2/client_resolver.go`.

**CIMDFetcher**: Outbound `CIMDFetcher` port for Client ID Metadata Documents. The SSRF-hardened implementation lives in `internal/adapters/outboundhttp/fetcher.go`. It uses the shared `netpolicy.SSRFBlocklist` at dial time. It keeps the existing CIMD timeout, size limit, no-redirect rule, and cache behavior.

**ClientResolution**: DTO returned by `ClientResolver.ResolveClient()`. Contains the resolved `*storage.Agent` and an optional `*cimd.ClientIDMetadataDocument` (nil for opaque UUID client IDs). Used by `OAuth2AuthorizationService` to carry CIMD metadata into the consent session.

**OPAInput**: Map-based OPA document constructed by ExtProc for policy evaluation. Starts with the opa-envoy-plugin-compatible base document and adds top-level `type`, `mcp`, and `context` keys so policies can use both Envoy-compatible fields and protocol-specific ExtProc fields.

**OPADecision**: Result of OPA policy evaluation — a structured object with an action (`allow`, `deny`, or `approval_required`), an optional `reasons` array of strings, and an optional `approval_context` with the description and the risk level for the approver. An `allow` result keeps its `approval_context`, because the system rules can keep an assessed call for a person. ExtProc parses the configured decision document and includes deny reasons in the 403 response body. A stopped evaluation, in which the policy asked for an assessment, is not a decision.

**Authorizer**: Interface for evaluating authorization policies in ExtProc. Accepts an `OPAInput` document and returns an `OPADecision`. The production implementation wraps `rego.PreparedEvalQuery` or the OPA SDK depending on policy source. Authorization is disabled by constructing the server with `authorizer == nil`.

**ProtocolParser**: Conceptual stage implemented by `ParseMCPMessage` over already-decoded JSON-RPC messages; `InputBuilder` builds the body-bearing policy input, while `BuildOPAInputHeadersOnly` handles requests without a body.

### Outbound CIMD Client-Authentication Domain

**CIMD confidential service**: A third-party OAuth2 service with `client_registration: cimd` and `token_endpoint_auth_method: private_key_jwt`. It has a broker-hosted HTTPS client identifier URL and no shared secret. Its assertion depends on the CIMD client-authentication key set.

**Client registration**: The service setting `client_registration` selects who supplies its client ID. `static` uses an operator or DCR-issued ID. `cimd` uses a broker-hosted URL. Token-endpoint authentication remains a separate choice.

**Static public service**: A `static` service with `token_endpoint_auth_method: none`. It keeps its operator client ID and has no hosted document or client credential.

**CIMD public service**: A `cimd` service with `token_endpoint_auth_method: none`. It uses the hosted URL and PKCE S256 without a client credential or CIMD client-authentication key.

**CIMD client-authentication key**: A broker-global ES256 key in the `cimd_client_authentication` key domain. It signs outbound client assertions only. Its public JWK appears only through a CIMD service JWK route.

**Broker-hosted Client ID Metadata Document**: The public document at a CIMD service's client identifier URL. Both variants bind the broker URL, one callback, and the selected authentication method, and carry the broker client name when one is configured. The confidential variant also publishes `ES256` and a public JWK URL. The public variant omits both key members and needs no CIMD key. Neither variant contains private material, secrets, user data, or tokens.

**Client assertion**: An ephemeral ES256 JWT that authenticates the broker to one configured third-party token endpoint. It uses a CIMD client-authentication key. It is distinct from the RFC 8693 `ClientAssertion` that authenticates a privileged token-exchange client.

**Key domain**: A persisted purpose boundary for asymmetric broker keys. `token_signing` signs broker-issued access tokens. `cimd_client_authentication` signs outbound CIMD client assertions. `kid` remains globally unique across both domains.

### General Acronyms

**ADR**: Architecture Decision Record - Documents important architectural decisions and their rationale

**CLI**: Command-Line Interface

**YAML**: Yet Another Markup Language (configuration file format)

**TLS**: Transport Layer Security

**RBAC**: Role-Based Access Control

### JWT Pre-Authentication

At startup the application builder constructs an authenticator independently for each configured `server.enduser.authentication.jwt` and `server.admin.authentication.jwt`. Each HTTP server receives only its own authenticator and claim-extraction settings; shutdown closes both authenticator caches. For either server, an inline `jwks` or a `jwks_file` in the Trust Directory replaces the remote fetch: the builder creates a `jwks.StaticAdapter` or `jwks.FileAdapter` and injects it into the jwx authenticator as its key-set port, so the authenticator skips the remote cache and the startup fetch. It verifies with the same options as the remote path. A file set uses the fixed 5-minute re-read and 15-minute staleness window of the authenticator's remote cache. Each server is a separate trust anchor with its own adapter, never shared ([ADR 040](adrs/040-trust-anchor-local-key-sets.md)). The common optional-principal middleware never falls back to a plain principal header when JWT authentication is configured. Admin CIMD key mutations require an extracted operator principal before key generation.

`verification: none` trusts the identity-bearing header without a signature. Its trust boundary is the authenticated gateway or mesh: only it can reach the broker ports, and it must remove every inbound client-supplied copy of the JWT header before setting the verified user's claims. The bearer token used to authenticate at the gateway is not a broker operator principal. Without these deployment controls, a caller could forge an unsigned JWT and become an operator.

**PrincipalProfile**: Enriched user identity value object containing principal identifier, display name, email, and picture URL. Extracted from pre-authentication source (JWT or plain header). Request-scoped, immutable. Stored in request context via `principal.WithProfile()` alongside the string principal. Located in `internal/domain/principal/profile.go`.

**JWTAuthConfig**: Configuration value object defining JWT-based pre-authentication behavior: HTTP header name, verification mode (`jwks` or `none`), key source (at most one of `jwks_uri`, an inline `jwks`, or a `jwks_file` in the Trust Directory), audience/issuer constraints, and CEL claim extraction expressions. Validated at startup with mutual exclusivity rules (`verification: none` + any key source → startup error). `jwks` and `jwks_file` are accepted on both `server.enduser.authentication.jwt` and `server.admin.authentication.jwt`; each server is a separate trust anchor. Located in `internal/ports/config.go` as `JWTConfig`.

**JWTAuthenticator**: Port interface for JWT authentication in the pre-auth layer. Abstracts JWT parsing, signature verification (JWKS or none), temporal validation, and CEL-based claim extraction. Returns `AuthResult` containing extracted principal and optional profile attributes. Implemented by jwx adapter in `internal/adapters/jwtauth/`. Located in `internal/domain/jwtauth/authenticator.go`.

**JWTVerificationMode**: String enum (`"jwks"` or `"none"`) controlling JWT signature verification behavior. `"jwks"` (default) requires a key source (`jwks_uri`, `jwks`, or `jwks_file`) and validates cryptographic signatures against its key set. `"none"` accepts unsigned JWTs (alg: "none") for trusted upstream environments such as service meshes. Unsigned mode requires explicit opt-in and is mutually exclusive with every key source.

**JWTValidationFailed**: Domain event emitted when JWT pre-authentication fails. Contains failure reason (e.g., `invalid_signature`, `token_expired`, `audience_mismatch`), header name, and remote address. Logged as structured audit data for security monitoring per FR-020/SR-005. Not persisted — emitted as structured log entries.

### Tool Approval Domain

**ToolApproval**: Aggregate root representing a human-in-the-loop authorization record for a tool invocation. Contains tool name, arguments, principal, agent reference, lifecycle status, persistence scope, and `ToolPattern`/`ParamsPattern` for future calls. `ToolPattern` is server-derived from the exact tool name. `ParamsPattern` is the browser-editable scope. Located in `internal/domain/storage/tool_approval.go`. Identified by `ApprovalID` (typed UUID per ADR 013).

**ApprovalStatus**: Value object enum with three states: `pending` (awaiting user decision), `approved` (user authorized the tool call), `denied` (user rejected the tool call). State transitions are one-way: pending → approved or pending → denied.

**ApprovalPersistence**: Value object enum controlling how long an approval decision persists: `once` (single use, consumed after first match), `session` (valid for the agent session duration, scoped by `agent_session_id`), `permanent` (persists indefinitely, visible in consent management UI). Set by the user during approve/deny action.

**ToolPattern**: The server derives this exact matcher from the approval tool name with `toolpattern.EscapeLiteral`. Browser decisions cannot change it. Together with ParamsPattern it describes the future invocations covered by the decision.

**ParamsPattern**: A map from top-level argument names to glob strings for an approval decision. A reviewed argument that is absent from the map can have any value; a present key must match the canonical rendering of that argument value. An empty map permits any value of each reviewed argument.

**Reviewed Argument Names**: The names of all top-level arguments of the call that a person reviewed (`reviewed_argument_names` in the approval sync, from the stored arguments). An approval covers a call only if each argument name of the call is one of them. Thus, an argument that a server adds later needs a new approval ([20261227-072128-approval-covers-reviewed-arguments](adrs/20261227-072128-approval-covers-reviewed-arguments.md)). Not an input schema of the tool.

**Approval pattern authority**: `arguments_hash` is the exact identity used to de-duplicate pending approvals. `ToolPattern` is server-owned exact coverage, and `ParamsPattern` defines editable coverage consumed by ExtProc's approval matcher. `ComputeArgumentsHash` and `toolpattern.Canonical` intentionally serve different purposes and must not be unified.

**ApprovalSyncState**: Single-row entity tracking a monotonically increasing version counter. Incremented on every approval mutation. Used as the ETag source for the long-poll sync endpoint. Source: [025_create_approval_sync_state.up.sql](migrations/025_create_approval_sync_state.up.sql).

**ApprovalCreated**: Domain event emitted when ExtProc creates a new pending approval. Carries approval_id, principal, agent_id, tool_name, and captured W3C traceparent request context for span linking.

**ApprovalApproved**: Domain event emitted when a user approves a pending tool call. Carries approval_id, principal, persistence scope, and timestamp. Triggers sync version increment.

**ApprovalDenied**: Domain event emitted when a user denies a pending tool call. Carries approval_id, principal, optional persistence scope, and timestamp. Triggers sync version increment.

**ApprovalConsumed**: Domain event emitted when a once-persistence approval is consumed by ExtProc after use. Carries approval_id and timestamp. Triggers sync version increment.

**ApprovalExpired**: Domain event emitted lazily when an expired approval is first accessed. Carries approval_id and expiry timestamp. Emitted as OTel span linked to originating trace if present.
