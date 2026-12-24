# Ports Layer (`internal/ports/`)

Read the relevant port declarations before changes to consumers or implementations.
Paths in this file are relative to the repository root.

Ports define interfaces, boundary DTOs, and errors.
Existing DTO helpers provide construction, validation, configuration defaults, and error classification.
Keep business workflows and infrastructure implementations outside ports.

## Read Before Changes

| Area | Sources |
|---|---|
| Boundaries | `ARCHITECTURE.md`, `.specify/memory/constitution.md` (Principles II, IV, VI), `internal/AGENTS.md` |
| Entity and encryption ownership | `internal/domain/AGENTS.md`, `adrs/012-encryption-layer-separation.md` |
| OAuth2 library containment | `adrs/014-oauth2-server-mode.md` |
| CIMD key separation | `adrs/037-cimd-client-authentication-key-domain.md` |
| API-visible DTOs | `api/enduser/openapi.yaml`, `api/admin/openapi.yaml` |

For feature changes, read the relevant specification, plan, and tasks before changing a contract.

## Port Catalog

| File | Interface(s) | Purpose |
|---|---|---|
| `internal/ports/cel.go` | `CELCompilerPort`, `CELProgram` | CEL compilation and evaluation. DTOs: `CELAuthorizationContext`, `CELRequestContext`, `CELClaimExtractionContext` |
| `internal/ports/cimd.go` | `ClientResolver`, `CIMDFetcher` | CIMD client resolution and fetch contracts. DTOs: `CIMDMetadataDTO`, `CIMDFetchResult`, `ClientResolution`. Errors: `ClientIDError`, `SSRFBlockedError`, transient `CIMDUnavailableError` |
| `internal/ports/cimd_client.go` | `CIMDClientKeyService`, narrow capability interfaces | Dedicated CIMD keys, client assertions, metadata-safe service reads, and public metadata |
| `internal/ports/config.go` | `ConfigPort` | Configuration access, nested DTOs, defaults, validation, and mode resolution |
| `internal/ports/encryption.go` | `EncryptionPort`, `BranchKeyRepository`, `BranchKeyIdProvider` | Encryption and typed branch-key subjects |
| `internal/ports/policy.go` | `PolicySource`, `PolicyRevision` | Consumer-neutral contracts for independent impersonation and token-exchange OPA engines and immutable admitted revisions. DTOs: `PolicyInput` (renders only `[REDACTED]`), `PolicyDecisionRef`, `PolicyAdmission`; factory: `PolicySourceFactory`. Errors: `ErrPolicyDecisionInvalid`, `ErrPolicyEvaluationFailed`, `PolicyAdmissionError`, `PolicyNotReadyError` |
| `internal/ports/jwks.go` | `JWKSPort`, `JWKSHealthPort` | JWKS retrieval with embedded health reporting and the health-only interface |
| `internal/ports/jwks_publisher.go` | `JWKSPublisherPort`, `JWKSPublisherHealthPort` | Aggregated JWKS publication and health |
| `internal/ports/oauth2.go` | `OAuth2Service`, token and session interfaces | Authorization decisions, metadata, token issuance, and authorization sessions. DTOs include `AuthorizationRequest`, `AuthorizationDecision`, `MetadataResponse`, and `ClientCredentials` |
| `internal/ports/oauth2_mode_config.go` | `OAuth2ModeConfig` | Resolved proxy, local, and hybrid configuration |
| `internal/ports/oauth2_token_proxy.go` | `OAuth2TokenProxy`, `TokenProxyResponse`, `TokenOutcomeService` | Transport ownership and token-response policy |
| `internal/ports/oauth2server.go` | `SigningKeyManager`, `SigningKeyBootstrapCoordinator`, credential interfaces | Signing-key lifecycle, coordinated bootstrap, and broker credentials |
| `internal/ports/principal_policy.go` | `PrincipalPolicy` | How the broker renders a principal into log records and the ledger (`Render`), and whether that rendering is declared deterministic and one-to-one (`OwnerMatchable`). `internal/adapters/telemetry` implements it. The activity service serves a user their ledger rows only while `OwnerMatchable` is true. |
| `internal/ports/server.go` | `HealthState`, `ComponentHealth` | Server lifecycle: starting, healthy, shutting down, unhealthy. Component health: healthy or degraded |
| `internal/ports/storage.go` | Repository and transaction interfaces, including `ClientAssertionReplayRepository` | Entity persistence, approval sync, and session refresh. The replay repository atomically consumes `(client_id, jti)` and removes expired records. `ServiceAccountRepository` holds service-scoped service accounts with version preconditions. Sentinels: `ErrNotFound`, `ErrServiceAccountCanonicalIDConflict`, `ErrServiceAccountVersionMismatch` |
| `internal/ports/storage.go` | `AgentGrantRepository`, `AgentGrantReader`, `AgentGrantAgentReader` | Agent-kind grant lifecycle with `(GrantID, Version)` preconditions and read-only Agent definition resolution. Revision conflicts return `ErrAgentGrantVersionMismatch`. `AgentGrantReader` is the read-only part that the agent-subject branch and the session sweep use |
| `internal/ports/storage.go` | `ServiceAccountCeilingReader`, `ServiceAccountLinkRepository` | Read credential-free linked account ceilings in one snapshot and check whether any Agent links an account |
| `internal/ports/storage.go` | `AgentServiceAccountLinkLoader` | Fill Agent account links in one query. `AgentRepository` reads leave links unloaded; admin reads, agent updates and reconciliation, and the `AgentGrantAgentReader` adapter load them |
| `internal/ports/storage.go` | `AgentDefinitionSnapshotReader` | Read one Agent's definition and its account links in one statement, without client URIs; the agent-subject branch of token exchange checks the declaration and follows the link from one committed state |
| `internal/ports/storage.go` | `ServiceAccountSessionRepository`, `ServiceAccountSessionSweepRepository` | Agent-kind Service Account Sessions: read one session by agent and service, and replace it under a per-(agent, service) advisory lock that keeps the stored ID; list sessions without tokens in ID order and delete one only while its `updated_at` is unchanged. Written only by `oauth2session.ServiceAccountSessionService`; human-kind rows are never read or written |
| `internal/ports/storage.go` | `PermissionSetGrantReferenceCounter`, `CapabilityGrantReferenceCounter`, `ServiceSessionReferenceCounter` | Count active grants or sessions of every principal kind to protect permission-set, capability, and service deletion or identity changes |
| `internal/ports/storage.go` | `CapabilityModelWriteLock`, `WithCapabilityModelWriteLock` | Cross-replica lock for capability-model writes whose checks read other entities (agents, permission sets, capability groups, grants). A nil lock runs the write directly |
| `internal/ports/storage.go` | `DomainEventAppender`, `DomainEventRetention`, `DomainEventReferenceReader`, `DomainEventOwnerReader` | Append immutable domain events, delete expired rows, read operator-defined display names for event references in one read, and read the occurrences of one owner in ledger order (`ListByPrincipal`). `DomainEventOwnerReader` is the only ledger read port. No port updates an occurrence. |
| `internal/ports/thirdparty_provider.go` | Provider and canonical-ID repositories | Provider storage and protected-resource mutation results |
| `internal/ports/thirdparty_provider.go` | `ThirdpartyOAuth2ProviderScopedWriter` | Column-scoped writes of one service at an expected version: `UpdateConfiguration` never writes a credential column, `ReplaceCredential` never writes configuration that a credential write does not own (ADR `20261223-153900-separate-credential-writes`) |

## Rules

- **Interface scope**: Expose only operations that consumers need. Justify each new operation.
- **Driven ports**: Mark each driven port interface, such as a repository or the transaction manager, with the line `//repolint:drivenport` at the end of its doc comment.
  Each interface in `internal/ports/storage.go` and `internal/ports/thirdparty_provider.go` has the mark. Service contracts, such as `SigningKeyManager` or `OAuth2Service`, do not.
  The `portbypass` analyzer in `tools/repolint/portbypass.go` rejects a use of a marked interface's methods in `internal/adapters/http/`. It also rejects an unknown or misplaced `//repolint:` directive.
- **Business logic**: Keep workflows in domain services. Read existing DTO helpers before adding boundary validation or constructors.
- **New boundaries**: Record architectural decisions in an ADR, as required by Constitution Principle II.
- **DTOs**: Reuse the owning domain type unless the boundary needs a separate representation.
- **Library containment**: Do not expose fosite types in ports (ADR 014).
- **Encryption context**: Supply exactly one subject key: `service_id` for services or `kid` for token-signing and CIMD keys.
- **Context isolation**: Do not include secrets or both subject keys. Read `internal/domain/encryption/subject.go` for typed constructors.
- **Error conventions**: Read each method contract for its errors and absence behavior. Do not replace documented nil results with errors.
- **Error decisions**: Decide on an error with `errors.Is` or `errors.As` on a sentinel or a typed error. Never decide on the text of `Error()`.
  When callers must tell failures apart, give the port or service a sentinel or a typed error that wraps the cause.
  If only the message field of a dependency's typed error identifies a case, match the type with `errors.As` and the exact field value in one function.
  Test that function with the dependency itself, as `internal/adapters/encryption/aws/sdkerror.go` does.
  If a dependency has no typed error for a case, suppress the finding on that line with `//nolint:repolint // <reason>`.
  `just check` enforces this rule with the `errortext` analyzer in `tools/repolint/errortext.go`.
- **Not-found errors**: Use `IsNotFoundErr` for both `ports.ErrNotFound` and `storage.StorageError` with `ErrorKindNotFound`.
- **Encryption errors**: Use `encryption.EncryptionError` without key material or plaintext tokens.
- **Response ownership**: Close token-proxy response bodies through `TokenProxyResponse.CloseBody()` after use.
