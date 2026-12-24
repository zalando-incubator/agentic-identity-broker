# Adapters — `internal/adapters/`

All repository paths in this file are relative to the repository root.
Read `internal/AGENTS.md` and the relevant interfaces in `internal/ports/` before changes.
Use `ARCHITECTURE.md` and `.specify/memory/constitution.md` for architecture and security requirements.

## Boundaries

- Keep domain behavior behind ports. Do not expose SQL models or AWS SDK types through ports.
- Do not couple independent adapters, such as encryption and storage.
- Compose PostgreSQL repositories in `internal/adapters/storage/factory.go`.
- Keep shared encryption helpers in `internal/adapters/encryption/branchkey/`.
- Keep HTTP route registration separate from service construction.
- Pass pre-wired handlers from `internal/app/handlers.go` through the routing functions.
- Construct their services in `internal/app/builder.go`.

Factories and helpers within one adapter subsystem already import their implementation packages.
HTTP routing also imports app handler structs, HTTP middleware, and read-only configuration.
These composition paths do not permit dependencies between unrelated adapters.

Lint enforces these boundaries for production code. The `adapters-<name>` `depguard` rules in `.golangci.yml` reject an import of a different adapter subsystem.
The `adapters-app` rule rejects an import of `internal/app/` outside `internal/adapters/http/routing/`.
The `portbypass` and `routingwiring` analyzers enforce the HTTP handler and routing rules. Read `internal/AGENTS.md`, Hexagonal Architecture Boundaries.
When you add a subsystem under `internal/adapters/`, add its `adapters-<name>` rule and its negation in `adapters-unlisted`.
Read `internal/AGENTS.md` for the full list of import boundaries.

## Encryption

| Path | Purpose |
|---|---|
| `internal/adapters/encryption/aws/` | AWS Encryption SDK implementation for KMS and base64 AES-256 key modes |
| `internal/adapters/encryption/branchkey/` | Typed branch-key identifiers |
| `internal/adapters/encryption/noop/` | No-op branch-key manager, not plaintext encryption |

Read `.agents/skills/aws-crypto-go/SKILL.md` before encryption changes.
Apply the repository-specific context rules instead of the skill's generic context example.

- Use `RequireEncryptRequireDecrypt`.
- Keep exactly one non-secret context subject: `service_id` for service assets or `kid` for token-signing and CIMD client-authentication key material.
- Reject missing or multiple subjects. Do not add secrets, purpose fields, or `key_domain` to the context.
- Keep encryption in domain services. Storage adapters store opaque ciphertext.
- Do not add a plaintext fallback.

Sources: `adrs/008-encryption-context-optimization.md` (including its amendment),
`adrs/009-envelope-encryption-design.md`, `adrs/012-encryption-layer-separation.md`,
and `adrs/037-cimd-client-authentication-key-domain.md`.
Use `docs/ENCRYPTION_INTEGRATION_GUIDE.md` for integration details.

## HTTP

`adrs/004-dual-server-isolation.md` defines separate end-user (`:8000`) and admin (`:14000`) servers with atomic startup.

| Path | Purpose |
|---|---|
| `internal/adapters/http/routing/admin.go` | Admin route registration |
| `internal/adapters/http/routing/enduser.go` | End-user, approval, OAuth2, and SPA routes |
| `internal/adapters/http/handlers/admin/` | Agents, services, protected resources, service accounts, permission sets, credentials, and key management |
| `internal/adapters/http/handlers/activity/` | `GET /api/me/activity`: query parsing and the response form. Ownership, eligibility, availability, and attributes are rules of `internal/domain/activity`, not of the handler |
| `internal/adapters/http/handlers/approval/` | Approval creation, lifecycle, synchronization, and lists |
| `internal/adapters/http/handlers/consent/` | User info, agent delegation, details, and grants |
| `internal/adapters/http/enduser/` | OAuth2 authorization, token, and metadata handlers |
| `internal/adapters/http/handlers/enduser/` | Broker JWKS handler |
| `internal/adapters/http/oauth2_sessions/` | Session initiation, callback, and termination |
| `internal/adapters/http/middleware/` | Authentication, CORS, CSRF, and audit controls |
| `internal/adapters/http/upstream/` | Upstream OAuth2 proxy |

Parse requests, call domain services, and map results to HTTP responses.
Read `api/admin/openapi.yaml` or `api/enduser/openapi.yaml` before endpoint changes.
Preserve the endpoint-specific approval authentication in `adrs/018-approval-endpoint-auth-boundaries.md`:

| Endpoint | Authentication |
|---|---|
| `POST /api/approvals` | Subject token plus client assertion |
| `GET /api/approvals` | Client assertion |
| `POST /api/approvals/{id}/consume` | Subject token |
| Browser detail, lists, approve, deny, and revoke | Acting-user principal |

Keep approval synchronization as full snapshots, not deltas.
Read `adrs/014-long-poll-listen-notify.md` for ETags and PostgreSQL wake-up behavior.
For approval-sync changes, read `specs/026-extproc-approval-sync/spec.md`, `specs/026-extproc-approval-sync/plan.md`, and `specs/026-extproc-approval-sync/tasks.md`.
Use `specs/026-extproc-approval-sync/contracts/broker-approval-client.md` and `docs/api/approval-endpoints.md` for the machine-client contract.

## JWKS

`httprc` resources refresh upstream data in the background. The adapter implements `ports.JWKSPort`.
`internal/adapters/jwks/published_adapter.go` provides the broker aggregated JWKS to in-process consumers.

Trust anchors can use a local key set instead of a remote `jwks_uri` (`adrs/040-trust-anchor-local-key-sets.md`).
The domain validates each local document with `trustanchor.ParseLocalKeySet`.

| Type | Purpose |
|---|---|
| `StaticAdapter` | Implements `ports.JWKSPort`. Serves one validated inline (`jwks`) set for the process lifetime. No network, no refresh. `HealthState()` is always `healthy`. |
| `FileAdapter` | Implements `ports.JWKSPort`. Reads a `jwks_file` at construction. A failure fails startup. Re-reads it every `jwks_min_refresh`. A valid re-read replaces the set. A failed re-read keeps the last valid set and reports `degraded`. After `jwks_max_refresh` since the last success, `GetKeySet` fails closed. `Shutdown` stops the loop. |
| `TrustDirectory` | Wraps `os.Root` over `security.trust_material_dir`. Opens paths relative to the directory. Rejects `..` and symbolic links that leave it. Rejects absolute symbolic links even when the target is inside. The caller checks the regular file on the opened descriptor. |

The containment is shared through `internal/fscontain`, which `jwks` and `policy/opa` both use without importing each other.

The builder creates these adapters and injects them.
`internal/adapters/jwtauth/` receives a `ports.JWKSPort` through its config and never imports `internal/adapters/jwks/`.
Errors and logs never include document content or key material.

## Outbound HTTP

The SSRF-hardened fetcher in `internal/adapters/outboundhttp/` implements `ports.CIMDFetcher`.
The builder creates separate fetcher instances for client documents and client key sets.
Each instance has independent accepted media types, timeout, and response-size limits.

## Other Adapters

| Path | Purpose and source |
|---|---|
| `internal/adapters/jwks/` | Upstream refresh through `httprc`. `internal/adapters/jwks/published_adapter.go` serves the broker JWKS to in-process consumers |
| `internal/adapters/jwtauth/` | Configurable end-user JWT authenticator |
| `internal/adapters/policy/opa/` | Implements `ports.PolicySource` for independent impersonation and token-exchange OPA engine instances. Builds broker-admitted revisions with restricted built-ins, validates the closed bootstrap allowlist, loads local bundle directories, and provides the `aib_bearer_token_file` credential plugin. Read `adrs/20261121-061324-opa-impersonation-authorization.md` and `adrs/20261211-131810-opa-token-exchange-authorization.md`. Imports no other adapter and nothing from `internal/extproc` |
| `internal/adapters/outboundhttp/` | CIMD HTTP fetcher. Read `adrs/015-cimd-fetcher-architecture.md` for SSRF and redirect controls |
| `internal/adapters/telemetry/` | OpenTelemetry providers, context-aware logging, and the principal policy with its owner-matchable declaration (`ports.PrincipalPolicy`). A change of the policy ships in two releases: the first only sets `principalPolicyOwnerMatchable` to `false`, the second changes the policy (ADR `20261216-071624-activity-owner-matching-and-pagination`) |
| `internal/adapters/storage/factory.go` | Constructs the PostgreSQL adapter and returns the repository composite |
| `internal/adapters/storage/postgres/` | PostgreSQL repositories with `sqlx` and `pgx` |

Keep token-signing and CIMD client-authentication keys on separate public JWKS surfaces.
Read `adrs/037-cimd-client-authentication-key-domain.md` before key publication or persistence changes.
Do not generalize the unsigned-subject exception to end-user authentication.
Its complete scope is in `adrs/031-unverified-subject-unsigned-jwt.md` and Constitution Principle I.

For storage changes, read `adrs/004-storage-layer-architecture.md`, `adrs/20261204-150000-postgres-only-storage.md`, and `internal/ports/storage.go`.
Use `docs/STORAGE_EXTENSION_GUIDE.md` to find existing patterns.
List SQL result columns explicitly. Do not use `SELECT *`, `table.*`, or `RETURNING *` in storage adapters.
Lint enforces this rule. The `sqlprojection` analyzer (`tools/repolint/sqlprojection.go`) rejects a wildcard projection in a constant SQL statement, also one built from concatenated constants, in production and test code.
Additive schema changes must not break record scans.
Put schema changes in `migrations/` with go-migrate names.
Use `docs/STORAGE_TROUBLESHOOTING.md` for operational faults.

Domain-event append, retention, and reference reads live in `internal/adapters/storage/postgres/domain_event.go`.
The provider repository also implements `ports.ThirdpartyOAuth2ProviderScopedWriter`. Its configuration statement names no credential column. Add a new service column to exactly one of its two statements.
Read `specs/20261118-125900-domain-event-ledger/contracts/ports.md` and `adrs/20261202-115313-domain-event-references.md` before changes.
All PostgreSQL methods use the connection pool, not a transaction from context. Keep `DomainEventAppender` and `DomainEventRetention` write-only. `DomainEventOwnerReader` is the only ledger read: it returns the occurrences of one stored principal and has no method that reads across principals. `DomainEventReferenceReader` is read-only over catalog tables. No adapter method updates an occurrence.
Use explicit-column SQL for test assertions. Store rendered principal values unchanged, and add no principal attributes to storage spans.

## Tests

Use nearby `_test.go` files for the local package convention.
Both same-package and external-package tests exist.
Use `testify/mock` where the package uses it, and `httptest` for HTTP behavior.
Keep infrastructure-dependent coverage in `_integration_test.go` files.
Cover repository contracts against PostgreSQL with production migrations. Use focused port fakes for HTTP and domain unit tests.
