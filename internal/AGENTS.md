# Backend — Hexagonal Architecture (`internal/`)

> Read the source and nearest child `AGENTS.md` before you select types, interfaces, or patterns.

Paths are relative to the repository root unless a section states otherwise.

## Child AGENTS.md Index

`internal/domain/AGENTS.md` | Domain layer rules, data models, error types, zero-infra imports
`internal/domain/id/AGENTS.md` | Strongly typed entity IDs, code generation, type catalogue
`internal/ports/AGENTS.md` | Port interface catalogue (read `internal/ports/*.go` directly for contract)
`internal/adapters/AGENTS.md` | Adapter map, cross-adapter ban, storage/encryption/HTTP
`internal/extproc/AGENTS.md` | Standalone ExtProc service and its narrow shared-package exceptions

## Local Source Routes

Use the root `AGENTS.md` for the constitution, ADR index, API contracts, and feature selection.

| Path | Purpose |
|---|---|
| `internal/app/builder.go` | Broker construction order, shared services, and shutdown |
| `internal/app/handlers.go` | Handler groups passed to routing |
| `internal/config/loader.go` | Broker defaults, files, environment, and CLI flags |
| `internal/config/validator.go` | Broker startup validation |
| `docs/configuration.md` | Operator configuration contract |
| `examples/config/README.md` | Feature configuration examples |
| `charts/agentic-identity-broker/` | Broker workload configuration |
| `docs/reference/token-exchange.md` | Credential-free diagnostic attributes and classification |
| `tests/AGENTS.md` | Integration and acceptance test routes |

## Hexagonal Architecture Boundaries

Domain services depend on ports. Adapters implement ports. The app layer supplies their dependencies.

- **Domain** (`internal/domain/`) — Business logic without infrastructure imports, except the OpenTelemetry API packages (`coding-standards/OPENTELEMETRY.md` section 1). Do not import adapters or app.
- **Ports** (`internal/ports/`) — Interfaces, minimal boundary data types, and configuration contracts.
- **Driven adapters** (`internal/adapters/`) — Port implementations. Import ports and domain. Do not couple independent adapter subsystems.
- **HTTP routing** (`internal/adapters/http/routing/`) — Receives handlers from app.
  It can use routing middleware and configuration. Do not create services or adapters there.

Read `internal/adapters/AGENTS.md` for existing subsystem factories and shared helpers.

Before you add a cross-layer dependency, read the port contracts and applicable ADR.

Lint enforces these import boundaries. The `depguard` rules in `.golangci.yml` reject these imports:

- Domain code or a domain test imports `internal/adapters/`, `internal/app/`, or `internal/testutil/`, except as Testing Conventions permits.
- `internal/ports/` imports `internal/adapters/` or `internal/app/`.
- Production code in `cmd/` or `internal/` imports `internal/testutil/`.
- Production code in one adapter subsystem (`internal/adapters/<name>/`) imports a different subsystem.
- Production adapter code other than `internal/adapters/http/routing/` imports `internal/app/`.

Each adapter subsystem has its own `adapters-<name>` rule. Add one when you add a subsystem.
`tools/lintrules/testdata` holds a deliberate violation of each rule, and `just lint` fails when the lint accepts one.
`just lint` checks files included in the default Go build; files excluded by build tags are outside this lint pass.

Lint also enforces these rules in production code with `repolint` analyzers:

- `portbypass` (`tools/repolint/portbypass.go`) rejects a use of a marked driven port method in `internal/adapters/http/`: a call, a method value, or a method expression. Mark driven ports with `//repolint:drivenport` (currently each interface in `internal/ports/storage.go` and `internal/ports/thirdparty_provider.go`). Read `internal/ports/AGENTS.md`.
- `routingwiring` (`tools/repolint/routingwiring.go`) rejects construction in `internal/adapters/http/routing/`: a call or value of a constructor (`New`, or `New` followed by an uppercase letter or digit), a struct literal, or `new` of a struct type from another package under `internal/`. Routing middleware and `internal/ports` configuration are permitted.
- `builderwiring` (`tools/repolint/builderwiring.go`) checks that local and hybrid mode share one wiring of the local OAuth2 server in `internal/app/builder.go`. The file calls each of `oauth2server.NewSigningKeyService`, `oauth2server.NewClientAuthService`, `admin.NewClientCredentialsHandler`, and `admin.NewSigningKeysHandler` one time, and does not use one of them as a function value. The function `buildLocalProvider` does not reference the two service constructors. The analyzer counts constructor calls. It does not check which instance a consumer receives. The diagnostic for an absent constructor or an absent `buildLocalProvider` is at the package clause of `builder.go`.
- `handlercomment` (`tools/repolint/handlercomment.go`) rejects a comment of the form `handles <METHOD> <path>` that names a route that `internal/adapters/http/routing/` does not register. It reads the comments of routing and of the packages that routing imports. The diagnostic is at the first route setup function of routing and starts with the file and the line of the comment.

`just lint` also runs `just openapi-routes` (`tools/repolint/cmd/openapiroutes`). It compares the method and the path of each route in `internal/adapters/http/routing/` with the operations of the OpenAPI document of that server, in both directions.
It reads the routes from the source with the `routetable` analyzer (`tools/repolint/routetable.go`). It fails when a route setup function passes its router to a function outside routing, or uses `Handle`, `HandleFunc`, `Mount`, or a pattern that is not a constant, because it cannot read those routes.
The exception list permits only the probe routes, which the server registers, and the SPA routes. Do not add an API operation to it.

Domain logic in handlers and anemic domain services need judgment. Lint does not check them.

## Package Map

Paths in this map are relative to `internal/`.

```
domain/
  activity/        Owner-scoped activity entries from the domain event ledger: eligibility, projection, cursor
  agents/          Agent lifecycle and canonical-ID resolution
  approval/        Tool approval lifecycle, rate limiting, and sync
  canonical/       Canonical identifier validation
  cimdclient/      Outbound CIMD metadata, assertion signing, and key ownership
  config/          Configuration domain types and validation
  consent/         Agent delegation and grant management
  encryption/      Encryption errors and branch-key subject types
  id/              Strongly typed entity IDs
  impersonation/   Local-mode delegated token issuance with CEL or OPA rule authorization
  jwe/             Encrypted token service
  jwtauth/         JWT authentication and claim extraction
  model/           Shared domain entities and value objects
  jwtclaims/       JWT claim normalization for CEL
  keylifecycle/    Shared key lifecycle with separate trust domains
  oauth2/          OAuth2 authorization, CIMD, and JWKS publishing
  oauth2server/    Broker OAuth2 authorization-server logic
  oauth2session/   OAuth2 session lifecycle and token vault
  permissionset/   Permission-set lifecycle and resolution
  policyenvelope/  Shared credential-free HTTP envelope and Agent policy projection
  principal/       Principal context extraction
  security/        Request security context and audit identity
  server/          Server lifecycle configuration
  servicescope/    Virtual Service Scopes, requested services and shared grant coverage
  storage/         Domain data models and endpoint discovery
  thirdparty/      Third-party OAuth2 provider management
  tokenexchange/   RFC 8693 exchange, shared GrantResolver, AuthZEN evaluation, CEL/OPA caller policy, approval authorization
  trustanchor/     Trust-anchor key-source resolution and local key-set validation
  urivalidation/   Redirect and resource URI validation

ports/             Port contracts; read the `.go` files before editing
  cel.go            CELCompilerPort
  cimd.go           CIMD fetch and client-resolution contracts
  cimd_client.go    Outbound CIMD key, metadata, and assertion contracts
  config.go         ConfigPort and Config
  policy.go         Consumer-neutral PolicySource and immutable revisions
  encryption.go     EncryptionPort and branch-key contracts
  jwks.go           JWKSPort and JWKSHealthPort
  jwks_publisher.go JWKSPublisherPort and publisher health contracts
  oauth2.go         OAuth2Service
  oauth2_mode_config.go  Resolved proxy, local, and hybrid OAuth2 config
  oauth2_token_proxy.go  Upstream token request and response contracts
  oauth2server.go   Signing-key and credential contracts
  principal_policy.go  PrincipalPolicy
  server.go         HealthState
  storage.go        Repository and transaction contracts
  thirdparty_provider.go  ThirdpartyOAuth2ProviderRepository

adapters/
  outboundhttp/    SSRF-hardened CIMD HTTP fetcher and discovery client
  encryption/
    aws/           AWS KMS hierarchical keyring or base64 AES-256 mode
    branchkey/     BranchKeyIdProvider implementation
    noop/          Branch-key manager for the memory encryption backend
  http/
    enduser/       OAuth2 authorize, token, and metadata handlers
    handlers/      SPA plus admin, activity, approval, consent, and JWKS handlers
    middleware/    Authentication, CORS, CSRF, and audit middleware
    oauth2_sessions/  OAuth2 session management handlers
    routing/       Route registration only
    upstream/      Upstream OAuth2 proxy integration
  jwks/            JWKS fetcher, published-JWKS, static (inline), and file key-set adapters
  jwtauth/         JWT authenticator
  policy/opa/      Independent impersonation and token-exchange engines, broker-admitted policy revisions
  storage/
    factory.go     PostgreSQL storage adapter factory
    postgres/      PostgreSQL storage with sqlx and pgx v5
  telemetry/       OpenTelemetry provider and slog handlers (context, principal policy, fan-out)

app/
  builder.go       Builder pattern — all DI wiring
  handlers.go      AdminHandlers + EnduserHandlers struct definitions

config/            Broker configuration adapter
fscontain/         Contained file reads through os.Root, shared by the jwks and policy/opa adapters
telemetryhttp/     Credential-free outbound HTTP instrumentation
testutil/          Adapter-backed test helpers, not for domain tests (see Testing Conventions)
ptr/               Pointer helper
```

## Builder Pattern (DI Wiring)

`NewBuilder().With*().Build()` in `internal/app/builder.go` validates inputs and initializes telemetry before these phases:

1. **Encryption** — Create the required encryption adapter and branch-key manager.
2. **Domain services** — Create services from port contracts.
3. **Handlers** — Wire `AdminHandlers` and `EnduserHandlers` with the services.

**Rules**:

- Give routing pre-wired handler structs. Do not create services in routing.
- Add handlers to `internal/app/handlers.go`. Create them in `internal/app/builder.go`. Register their routes in `internal/adapters/http/routing/`.
- Construct the local OAuth2 server services and their admin handlers one time for local and hybrid mode, outside `buildLocalProvider`. Pass the signing key service to `buildLocalProvider`. The `builderwiring` analyzer checks the constructor calls.
- Make driven adapters depend on port interfaces, not concrete infrastructure. Give HTTP routing pre-wired handlers.

### Handler Structs

**AdminHandlers**: `Agents`, `Services`, `ProtectedResources`, `ServiceAccounts`, `PermissionSets`, `ClientCredentials`, `SigningKeys`, `CIMDClientKeys`, `SessionSweep`.

**EnduserHandlers**: consent, activity, session, OAuth2, JWKS, CIMD metadata, approval, and SPA handlers.

### Routing Signatures

The contracts are in `internal/adapters/http/routing/admin.go` and `internal/adapters/http/routing/enduser.go`.

```go
func SetupAdminRoutes(r chi.Router, h *app.AdminHandlers, cfg AdminRouteConfig)
func SetupEnduserRoutes(r chi.Router, h *app.EnduserHandlers, cfg EnduserRouteConfig)
```

## Logging

Read `coding-standards/LOGGING.md` before you add or change a log call. Use a `*Context` method, log principals as `id.Principal`, and never log credentials.

## Tracing and Metrics

Read `coding-standards/OPENTELEMETRY.md` before you add or change a span or metric. Get tracers and meters from the OTel globals, set span kind and error status, set principals on spans only through `id.Principal.SpanAttribute`, and never put a principal in a metric attribute or a credential in any attribute.

## Testing Conventions

- Use the root TDD requirements. Keep domain tests independent of infrastructure adapters.
  Use local port doubles. The tests of these domain packages have permitted exceptions, and lint rejects all others:

  | Domain package | Tests may import |
  |---|---|
  | `oauth2session/` | `adapters/credentialfile`, `testutil` |
  | `thirdparty/` | `testutil` |
  | `tokenexchange/` | `adapters/credentialfile` |

  These tests use the credential-file reader for its read failures and `testutil.NewTestEncryptionAdapter` for real AES-256-GCM encryption roundtrips.
  A local double would copy that behavior. Do not add another exception.
  When you replace an exception with local port doubles, remove it from this table and from the `domain-tests-<package>` rule in `.golangci.yml`.
- Put `_test.go` files beside the package. Use the existing package convention.
- **Assertions**: Use `testify`. Use `require` for fatal preconditions. Use `assert` for soft checks.
- **Failure path**: Each test needs a reachable failure call. Put a compile-time interface check in a package-level `var _ Interface = Type{}` declaration.
  The `testcanfail` analyzer enforces this rule; `tests/AGENTS.md`, Every Test Can Fail, states it.
- **Subtests**: Use `t.Run("description", ...)`. Use table-driven tests for validation and parameter sets.
- For adapter mocks, use the existing `testify/mock` helpers and expectation checks.
- For domain mocks, use the local port doubles. These use function fields or `testify/mock`, depending on the package.
- **HTTP**: Use `httptest.NewRecorder()` and `httptest.NewRequest()`. Use chi for URL parameters.

## Key Storage Types

These are domain models, not database records. Paths in these reference tables are relative to `internal/`.
Keep adapter records in adapter packages.

| Type | Location | Key Fields |
|---|---|---|
| `Agent` | `domain/storage/` | ID, ClientID, DisplayName, Description, ServiceRequirements |
| `ThirdpartyOAuth2ProviderEntity` | `domain/model/` | ID, DisplayName, ClientID, Secret, Scopes, ProtectedResources |
| `ServiceAccount` | `domain/model/` | ID, ServiceID, CanonicalID, Kind, Scopes (ceiling), encrypted Credential, Summary, CredentialExpiresAt, Version |
| `UserGrant` | `domain/storage/` | ID, principal, agent ID, permission sets, validity |
| `UserSession` | `domain/storage/` | ID, principal, service ID, encrypted tokens, expiry |

## Port Interfaces Quick Reference

| Port | Interface | File |
|---|---|---|
| Encryption | `EncryptionPort` | `ports/encryption.go` |
| Branch Key | `BranchKeyManager` (= `BranchKeyRepository`) | `ports/encryption.go` |
| Config | `ConfigPort` | `ports/config.go` |
| Storage | Repository and transaction interfaces | `ports/storage.go` |
| Provider Storage | `ThirdpartyOAuth2ProviderRepository` | `ports/thirdparty_provider.go` |
| JWKS | `JWKSPort`, `JWKSHealthPort`, `JWKSPublisherPort` | `ports/jwks*.go` |
| OAuth2 | `OAuth2Service`, `OAuth2ModeConfig` | `ports/oauth2*.go` |
| OAuth2 Server | Signing-key and credential contracts | `ports/oauth2server.go` |
| CEL | `CELCompilerPort` | `ports/cel.go` |
| Broker Policy | `PolicySource`, `PolicyRevision` | `ports/policy.go` |
| Outbound CIMD | Key lifecycle, readiness, metadata, and assertion interfaces | `ports/cimd_client.go` |
| Upstream Token Proxy | `OAuth2TokenProxy` | `ports/oauth2_token_proxy.go` |
| Principal Policy | `PrincipalPolicy` | `ports/principal_policy.go` |
