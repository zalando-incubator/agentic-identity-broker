# Implementation Plan: Token exchange for agent-subject tokens

**Branch**: `feat/473-agent-token-exchange` | **Date**: 2026-12-18 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261218-123735-agent-token-exchange/spec.md` (issue #473, step 3 of #478)

## Summary

An agent that holds a broker token for itself can exchange it for the token of the service account an administrator linked. The broker checks the agent's grant, declaration, link and ceiling on every request and never offers a consent link.

- **One branch**: `tokenexchange.GrantResolver` classifies the subject with the unchanged detector. A detected agent subject takes the agent-subject branch instead of the rejection of ADR `045-agent-subject-impersonation` decision 6. Token exchange and the delegation check share the resolver, so both decide alike. The human path does not change.
- **Request-time checks**: grant present and not expired, grant not stale (one pure rule in `capability/rules.go`), coverage with `servicescope.Cover`, link for the requested service, effective scopes within the linked account's ceiling. Each denial has one reason code and no consent link.
- **Delegation check**: stops after the ceiling check and reads the account through the credential-free ceiling reader. A permit carries `subject_category: agent`, the agent UUID as subject and the grant version.
- **Exchange**: a new `oauth2session.ServiceAccountSessionService` reads the full account, repeats the ceiling check on it, refuses an account that is not ready, reuses or replaces the service-account session, and obtains the token from a Token Source. The stored-JWT source returns the stored JWT unchanged.
- **Service-account session**: an agent-kind `user_sessions` row with the account, the account version and the scopes it was obtained for (migration `062`). The operator's session sweep removes service-account sessions whose grant or link is gone.
- **Gateway**: `subject_category` reaches the policy input in both modes; agent-subject denials become `403 access_denied`; for agents, result reuse is bound to the Grant Revision; approval is refused before the gate.
- **Contracts**: End-User API `2.5.0`, Admin API `4.3.0`, no configuration key, one new ADR that supersedes ADR `045-agent-subject-impersonation` decision 6 in part.

## Technical Context

- **Language/Version**: Go (version from `go.mod`).
- **Primary Dependencies**: chi v5, sqlx and pgx v5, `golang.org/x/sync/singleflight`, jwx, cel-go, `log/slog`, OpenTelemetry, Envoy ExtProc with the embedded OPA SDK. No new dependency.
- **Storage**: PostgreSQL. Migration `062_service_account_sessions` adds three nullable columns, two check constraints, one composite foreign key and one partial index to `user_sessions`. No new table.
- **Testing**: Go `testing` with testify; PostgreSQL repository and migration tests on embedded PostgreSQL (`tests/postgrestest`); the Ginkgo backend E2E suite (`tests/e2e/`); the ExtProc E2E suite (`tests/e2e/extproc/`, agentgateway scenarios need Docker).
- **Target Platform**: Linux containers: broker, migration image and the standalone ExtProc binary.
- **Project Type**: Go monorepo service. The React SPA is unchanged.
- **Performance Goals**: An agent-subject exchange makes no outbound call (SC-009). It adds at most these storage reads to the shared steps: grant, links, ceiling, full account, session; and one write when the session is replaced. A human exchange adds no lookup: agent reads do not load links, and the agent-subject dependencies are reached only after classification.
- **Constraints**: Fail closed at every step (SR-001). Checks before any cached token (SR-002). The stored JWT is decrypted only for hand-out and never logged (SR-003). The delegation check never touches credential data (SR-004). Kind is never inferred from text (SR-007). Atomic migration, explicit SQL columns, principals only as `id.Principal`, ExtProc does not import `internal/domain/id`.
- **Scale/Scope**: One agent grant per agent, at most one link and one service-account session per agent and service.

[research.md](research.md) records the design choices. Nothing is left as NEEDS CLARIFICATION.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: The spec's Domain Model and [data-model.md](data-model.md) document Service Account Session, the value objects (Subject Category, Agent-Subject Decision, Token Source, Excess Access), the binding decision order and the ports.
- [x] **Domain Concepts**: `ARCHITECTURE.md` and the root `AGENTS.md` gain four terms and revise eleven (data-model.md, Glossary changes), in Phase 2a.
- [x] **Entity IDs**: No new UUID-keyed entity. A service-account session reuses `SessionID`. `id.SubjectCategory` is a string value type and is documented in `internal/domain/id/AGENTS.md` (ADR `013-strongly-typed-entity-ids`).
- [x] **Configuration Design**: No key is added (CFG-001, research R21). The spec's "Shared cast and setup" shows the two existing keys whose meaning changes.
- [x] **Config Examples**: The comments on `agent_subject_expression` in `examples/config/` and the descriptions in `docs/configuration.md` change (CFG-002, CFG-003).
- [x] **Helm Deployment Contract**: No parameter of a chart-managed workload changes. ExtProc keeps its own configuration path under ADR `011-extproc-standalone-binary`; none of its keys change.
- [x] **API Design First**: [contracts/enduser-api.md](contracts/enduser-api.md) and [contracts/admin-api.md](contracts/admin-api.md) go into the OpenAPI documents in Phase 2c, before handlers. [contracts/gateway.md](contracts/gateway.md) is the gateway's contract.
- [x] **API Documentation**: `api/enduser/openapi.yaml` (`2.5.0`) and `api/admin/openapi.yaml` (`4.3.0`); rendered reference regenerated.
- [ ] **API Changes**: Need maintainer approval of A1–A3 (§ Approval Items) before implementation.
- [x] **Database Design**: [contracts/migration-062.md](contracts/migration-062.md), go-migrate naming, atomic. Needs approval item D1.
- [x] **E2E Acceptance Tests**: Every scenario 1.1–5.4 is written in Phase 2f, before implementation.
- [x] **E2E Test Mapping**: The table in § Testing Strategy maps one `It()` to each of the 29 scenarios.
- [x] **E2E Red Phase**: Assertions target real status codes, bodies, tokens, policy inputs and sweep counts. No `Skip`, `XIt` or `PIt`, and no red-phase comments. The Docker-backed gateway specs may have their first run in CI (Principle VIII).
- [x] **Frontend Playwright E2E**: Not applicable; no UI change.
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**: Detection fails closed. Every agent-subject step fails closed, with no fallback to a human path, a default account or a cached token. Agent-subject access needs an explicit grant and an explicit link; there is no switch that weakens a check. Approval endpoints keep rejecting agent subjects. Every permit, exchange and denial is audited.
- [x] **Architecture Docs**: `ARCHITECTURE.md` updates the token-exchange flow, the delegation check, the principal-state inventory, the storage section for `user_sessions`, the sweep, the ADR table, the glossary and both API versions.
- [x] **ADRs**: New ADR `20261218-132438-agent-subject-token-exchange`, status Accepted, drafted in [adrs/](adrs/20261218-132438-agent-subject-token-exchange.md) and moved to the repository's `adrs/` by the first task. It supersedes ADR `045-agent-subject-impersonation` decision 6 in part and records how ADRs `048-authzen-delegation-pip` and `033-request-security-context-propagation` apply to agent subjects (FR-001, FR-002). Needs approval item ADR1.
- [x] **Library-First Security**: No cryptography is added. The stored-JWT source uses `ports.EncryptionPort` only (SR-009).
- [x] **Zalando Guidelines**: snake_case members, additive changes, minor version increments, existing error envelopes.
- [x] **End-User Docs**: `docs/guides/token-exchange-gateway.md`, `docs/guides/agentgateway-token-exchange.md`, `docs/concepts/token-exchange.md`, `docs/concepts/delegation-and-consent.md`, `docs/concepts/glossary.md`, `docs/reference/token-exchange.md`, `docs/reference/extproc-token-cache.md`, `docs/guides/manage-agents-and-services.md` and `docs/configuration.md` (FR-030, FR-031). They describe use, not procedures or internals.
- [x] **Migration Testing**: Up, down, re-up and the constraint matrix of the migration contract.
- [x] **Hexagonal Architecture**: The decision is in `tokenexchange` and `capability`; token acquisition and the session are in `oauth2session`; storage is behind two new ports. Handlers only render the new members. Wiring is in `internal/app/builder.go`.
- [x] **Persistence Patterns**: `ServiceAccountSessionRepository` (2 methods) and `ServiceAccountSessionSweepRepository` (2 methods) in `internal/ports/storage.go`, PostgreSQL adapter with sqlx, `StorageError` wrapping, integration tests on embedded PostgreSQL. Existing human ports keep their signatures and filters.

**Gate result**: The design passes. Implementation waits for the approvals in § Approval Items (Principles IV and X).

### Post-design re-check

- [x] Phase 1 added no configuration key, chart value or UI change.
- [x] Every API change is additive or affects only agent-subject tokens; `reason_user` becomes optional only for responses that state `subject_category: agent`.
- [x] The migration stays atomic; ADR `039-concurrent-session-expiry-index` is not extended. Nullable columns keep the upgrade rolling (research R20).
- [x] One coding-standard amendment is needed and planned in the same PR: LOGGING.md § 8 for audit records of agent-subject requests (Principle XV, [contracts/observability.md](contracts/observability.md) § 6).
- [x] The observability contract lists every new log event, span, span attribute and the one new metric instrument.
- [x] No violation needs justification; Complexity Tracking is empty.

## Approval Items

| ID | Type | Decision | Details |
|---|---|---|---|
| A1 | API | End-User API `2.5.0` as a minor version: `subject_category` on permits, denials and third-party exchange responses; `grant.version` on agent permits; `reason_user` optional and absent for agents; reason codes `grant_stale`, `account_link_missing`, `account_ceiling_exceeded`, `account_kind_unsupported`; agent subjects answered with a decision instead of `400`; agent-subject exchange without `scope`; the `403` examples | [contracts/enduser-api.md](contracts/enduser-api.md) |
| A2 | API | The OAuth error body of an agent-subject denial carries `subject_category: agent`, so that the gateway can answer `403` for it and keep `500` for other denials without `error_uri`. Alternative: the gateway maps every such `access_denied` to `403`, which changes the answer for human caller-policy denials | [contracts/enduser-api.md](contracts/enduser-api.md) § 2.2, [research.md](research.md) R17 |
| A3 | API | Admin API `4.3.0`: `service_account_sessions_removed` on the session sweep result | [contracts/admin-api.md](contracts/admin-api.md) |
| D1 | Schema | Migration `062`: `service_account_id`, `service_account_version`, `requested_scopes` on `user_sessions`; required on agent rows, forbidden on human rows; no refresh token on agent rows; composite foreign key with cascade; up and down both delete agent-kind sessions | [contracts/migration-062.md](contracts/migration-062.md) |
| D2 | Decision | A service-account session records the account **version** as its credential revision, not the credential fingerprint. A ceiling change or rename then also replaces the session | [research.md](research.md) R9 |
| D3 | Decision | For an agent subject the audit records carry `agent_id` and no `principal`, and the request's `actor` is anonymous. This changes today's record of a rejected agent-subject request and amends LOGGING.md § 8 | [research.md](research.md) R15, [contracts/observability.md](contracts/observability.md) § 6 |
| D4 | Decision | The gateway refuses `approval_required` for an agent subject before it calls the approval gate, so a same-text human's cached approval can never match | [research.md](research.md) R18 |
| ADR1 | ADR | New ADR `20261218-132438-agent-subject-token-exchange` (Status: Accepted; merging the PR accepts it) | [adrs/20261218-132438-agent-subject-token-exchange.md](adrs/20261218-132438-agent-subject-token-exchange.md) |

The migration number `062`, the two API versions and the member names of API-002 to API-004 are the approval items the spec's Assumptions name; they are covered by A1, A3 and D1.

## Project Structure

### Documentation (this feature)

```text
specs/20261218-123735-agent-token-exchange/
├── spec.md
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── enduser-api.md
│   ├── admin-api.md
│   ├── gateway.md
│   ├── migration-062.md
│   └── observability.md
├── adrs/
│   └── 20261218-132438-agent-subject-token-exchange.md   # moved to adrs/ by the first task
├── checklists/
└── tasks.md             # created by /speckit-tasks
```

### Source code and documentation affected

```text
adrs/20261218-132438-agent-subject-token-exchange.md       # moved from the feature directory
ARCHITECTURE.md, AGENTS.md                                 # flow, inventory, glossary, ADR index, API versions
coding-standards/LOGGING.md                                # § 8 amendment
api/enduser/openapi.yaml                                   # 2.5.0
api/admin/openapi.yaml                                     # 4.3.0
migrations/062_service_account_sessions.{up,down}.sql

internal/domain/id/subject_category.go (new), AGENTS.md    # id.SubjectCategory
internal/domain/impersonation/subject_category.go          # alias of id.SubjectCategory
internal/domain/capability/rules.go                        # AgentGrantStale
internal/domain/storage/user_session.go                    # three fields, validation, Reusable
internal/domain/tokenexchange/
  human_subject.go                                         # ResolveSubject; ResolveHumanSubject kept for approvals
  grant_resolver.go, agent_subject_grant.go (new)                # branch, decision rules 5–9, LinkedAccount
  evaluation.go                                            # category, grant.version, agent-subject denial classification
  service.go, response.go                                  # agent-subject route, subject_category, ServiceAccountTokenProvider
  diagnostic.go, errors.go                                 # new details, recovery targets, category on AuthorizationRef
internal/domain/oauth2session/
  service_account_session.go (new)                                 # ServiceAccountSessionService
  token_source.go (new), stored_jwt_source.go (new)        # TokenSource, ServiceAccountToken, StoredJWTSource
  sweep.go                                                 # service-account pass, ServiceAccountSessionsRemoved
internal/ports/storage.go                                  # ServiceAccountSessionRepository, ServiceAccountSessionSweepRepository
internal/adapters/storage/postgres/
  service_account_session_repository.go (new), adapter.go
internal/adapters/storage/factory.go                       # accessors
internal/adapters/http/enduser/oauth2_token.go             # response member, error body member, descriptions, audit keys
internal/adapters/http/enduser/authzen_evaluation.go       # permit and denial rendering, audit keys
internal/adapters/http/handlers/admin/session_sweep_handler.go   # service_account_sessions_removed
internal/app/builder.go                                    # wiring

internal/extproc/authorization/input.go                    # ContextInput.SubjectCategory
internal/extproc/grantcontext/context.go, client.go        # permit and denial parsing, codes
internal/extproc/server/
  exchanger.go                                             # subject_category on the result and the cache entry
  exchange_result_binding.go, grant_context.go             # binding members, agent binding
  server.go                                                # agent-subject denial response, approval refusal, policy context

docs/guides/token-exchange-gateway.md, agentgateway-token-exchange.md, manage-agents-and-services.md
docs/concepts/token-exchange.md, delegation-and-consent.md, glossary.md
docs/reference/token-exchange.md, extproc-token-cache.md, telemetry-descriptions.yaml, telemetry.md
docs/configuration.md, examples/config/                    # description of agent_subject_expression

tests/integration/migrations/service_account_sessions_migration_test.go (new)
internal/adapters/storage/postgres/*_test.go               # repositories, principal_kind_test.go inventory
tests/e2e/agent_subject_exchange_test.go (new)             # User Story 1
tests/e2e/agent_subject_exchange_denial_test.go (new)      # User Story 2
tests/e2e/service_account_session_lifecycle_test.go (new)          # User Story 4
tests/e2e/agent_subject_exchange_isolation_test.go (new)   # User Story 5
tests/e2e/extproc/agent_subject_gateway_test.go (new)            # User Story 3
tests/e2e/fixtures/agent_subject_exchange.go (new), agent_self_grant.go, service_account.go, sessions.go
```

**Structure Decision**: The existing hexagonal monorepo layout. No new `domain/X/` package: the decision joins `tokenexchange` and `capability`, the session and the Token Source join `oauth2session`.

## Design and Implementation Approach

1. **Decision record first**: Move the ADR into `adrs/`, add its index row and the glossary changes (Phase 1 and 2a).
2. **Refactoring without behaviour change (Phase 0)**, each in its own commit with the existing tests unchanged:
   - `id.SubjectCategory` with `impersonation.SubjectCategory` as an alias.
   - `CELEvaluator.ResolveSubject` extracted; `ResolveHumanSubject` delegates to it and keeps its rejection.
3. **Contracts (Phase 2)**: OpenAPI `2.5.0` and `4.3.0`, the migration with its tests, the observability contract entries and the LOGGING.md amendment, then the E2E specs for all 29 scenarios.
4. **Scaffold (Phase 2.7)**: the two ports with adapter methods that return an unimplemented storage error, the `ServiceAccountSessionService` and `TokenSource` types, the new response and input members, and the wiring. The E2E specs compile and fail on their assertions.
5. **Foundation (Phase 2.5)**: session fields and validation, repositories with the isolation inventory, `AgentGrantStale`, the diagnostic vocabulary.
6. **User Story 1 and 2 (broker decision and exchange)**: decision rules 5–9 in the resolver with one test per rule; agent-subject denial classification and permit projection in the delegation check; `StoredJWTSource`; `ServiceAccountSessionService`; the agent-subject route in `TokenExchangeService`; handler rendering and audit keys. The two stories are implemented together, because the refusals are the same code as the permit.
7. **User Story 5 (kept protections)**: no production change is expected beyond steps 2 and 6. The work is the evidence: approval endpoints, failing and non-matching detector, same-text identities, the dependency allow-list test.
8. **User Story 3 (gateway)**: policy input member, permit and denial parsing, the response table, the binding, the approval refusal.
9. **User Story 4 (rotation, relink, expiry, sweep)**: reuse rules are part of step 6; this step adds the sweep's service-account pass, the admin result member and the metric.
10. **Documentation**: the end-user guides and references named above, `just telemetry-doc`.

Order of delivery follows the dependencies, not the priorities alone: User Story 5 is P1 but needs the agent-subject path to exist; User Story 3 needs the broker contract.

## Implementation Phase Overview

| Phase | Purpose | Applies |
|-------|---------|---------|
| **Phase 0** | Pre-implementation refactoring | **Include**: the two extractions of step 2 above, each a separate behaviour-preserving commit |
| **Phase 1** | Setup | Move the ADR; no dependency or tool change |
| **Phase 2** | Design preconditions | **MANDATORY**: 2a glossary, 2b configuration descriptions (no key, no Helm change), 2c OpenAPI, 2d migration and its tests, 2f E2E specs, 2g observability contract and LOGGING.md amendment. 2e skipped: no UI |
| **Phase 2.7** | Entity boilerplate | **Include**, in its own commits: ports, adapter stubs, service and source types, new members. No new handler or route |
| **Phase 2.5** | Foundational infrastructure | Session fields, repositories, staleness rule, diagnostics |
| **Phase 3** | User Stories 1 and 2: agent-subject exchange and refusals (P1) | |
| **Phase 4** | User Story 5: kept protections (P1) | |
| **Phase 5** | User Story 3: gateway (P1) | |
| **Phase 6** | User Story 4: rotation, relink, expiry, sweep (P2) | |
| **Phase N** | Constitution compliance verification | **MANDATORY** |

- [x] Phase 0 (refactoring): include — the subject-category type and the subject resolution are shared by code that must not change behaviour, so they are separated from the feature commits.
- [x] Phase 2.7 (entity boilerplate): include — two new ports with adapters and two new domain types let the E2E specs compile before any rule exists.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

- **Framework**: Ginkgo v2 and Gomega, following `tests/e2e/AGENTS.md`.
- **Broker suite** (`tests/e2e/`): production `app.Builder` through `bootstrap.NewAdminTestServer` and `bootstrap.NewEndUserTestServer` in local OAuth2 mode on a cloned, migrated PostgreSQL database. No Docker.
- **Gateway suite** (`tests/e2e/extproc/`): its own bootstrap with the production broker and ExtProc; agentgateway scenarios need Docker.
- **Spec references**: each file names its scenarios with `// Scenario X.Y from specs/20261218-123735-agent-token-exchange/spec.md`.

| Spec Scenario | E2E Test Location | Test Description |
|---|---|---|
| 1.1 | `tests/e2e/agent_subject_exchange_test.go` | `It("returns the linked account's stored JWT unchanged for a client_credentials self token")` |
| 1.2 | `tests/e2e/agent_subject_exchange_test.go` | `It("returns the same result for a self token from agent-subject impersonation and audits agent and account")` |
| 1.3 | `tests/e2e/agent_subject_exchange_test.go` | `It("gives each of two agents the stored JWT of its own account")` |
| 1.4 | `tests/e2e/agent_subject_exchange_test.go` | `It("gives a human the human's session token and reads no service account")` |
| 1.5 | `tests/e2e/agent_subject_exchange_test.go` | `It("hands out the whole stored JWT and audits the scopes beyond the grant")` |
| 1.6 | `tests/e2e/agent_subject_exchange_test.go` | `It("states no lifetime for a stored JWT without exp")` |
| 2.1 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses an agent without a grant on the exchange and the delegation check with no consent link")` |
| 2.2 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses when a widened capability exceeds the ceiling")` |
| 2.3 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("accepts a lowered ceiling and refuses the next exchange that worked before")` |
| 2.4 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses the unlinked service, uses no other account and keeps the linked service working")` |
| 2.5 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses every service when the declaration drops a granted capability")` |
| 2.6 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses when the declaration gains a mandatory capability the grant lacks")` |
| 2.7 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("succeeds again after an administrator rewrites the stale grant")` |
| 2.8 | `tests/e2e/agent_subject_exchange_denial_test.go` | `It("refuses an expired agent grant with its own reason and no consent link")` |
| 3.1 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("decides by subject category and capability with grant context enabled and forwards the stored JWT")` |
| 3.2 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("passes subject category from the exchange response with grant context disabled and none on a header-only request")` |
| 3.3 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("answers 403 access_denied without consent link or challenge for an agent without a grant in both modes")` |
| 3.4 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("keeps a human request unchanged apart from subject category human in both modes")` |
| 3.5 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("forwards nothing when the check permits and the exchange refuses an expired account")` |
| 3.6 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("does not reuse an exchange result bound to an earlier grant revision")` |
| 3.7 | `tests/e2e/extproc/agent_subject_gateway_test.go` | `It("refuses a tool that requires approval for an agent and creates no approval")` |
| 4.1 | `tests/e2e/service_account_session_lifecycle_test.go` | `It("returns the new JWT after a rotation and never the earlier one")` |
| 4.2 | `tests/e2e/service_account_session_lifecycle_test.go` | `It("returns the other account's JWT after the agent is relinked")` |
| 4.3 | `tests/e2e/service_account_session_lifecycle_test.go` | `It("refuses after the stored JWT expires and returns the replacement afterwards")` |
| 4.4 | `tests/e2e/service_account_session_lifecycle_test.go` | `It("removes service-account sessions without grant or link in the sweep, keeps the unchanged one and refreshes the human session")` |
| 5.1 | `tests/e2e/agent_subject_exchange_isolation_test.go` | `It("rejects a self token on the approval endpoints without reading or writing an approval")` |
| 5.2 | `tests/e2e/agent_subject_exchange_isolation_test.go` | `It("answers server_error and 500 when the detector fails and reads no grant, session or account")` |
| 5.3 | `tests/e2e/agent_subject_exchange_isolation_test.go` | `It("takes the human path when a configured detector does not match self tokens")` |
| 5.4 | `tests/e2e/agent_subject_exchange_isolation_test.go` | `It("keeps a same-text human and agent on their own grant, session and token")` |

**Red phase**: The specs are written in Phase 2f against the contracts. Phase 2.7 adds only compiling structure. The specs then fail on real expectations: today's `403` rejection where a token is expected, a missing `subject_category`, today's `400` from the delegation check, today's `500` from the gateway. No recorded red-run evidence is required.

**Test data**:

- **New fixture** `tests/e2e/fixtures/agent_subject_exchange.go`: the spec's cast (two agents, the `platform` service with its protected resource, the accounts, the two permission sets and capabilities, grants and links), seeded through the Admin API on top of the step-2 fixture `agent_self_grant.go`. It signs synthetic stored JWTs with a test key that nothing in the broker trusts, with a chosen `sub`, `scope` and `exp`.
- **Self tokens**: obtained from the production token endpoint, by `client_credentials` and by agent-subject impersonation, with the helpers of the existing client-credentials and impersonation specs.
- **Expiry scenarios (3.5, 4.3)**: a stored JWT whose `exp` is a few seconds ahead, and `Eventually` on the account's status resource before the second exchange. No test-only clock is added to production code.
- **Changed fixture** `fixtures/sessions.go`: `SeedAgentKindSession` sets the three new columns, because the schema now requires them.
- **Same-text identities (5.4)**: a human principal whose text is the agent's UUID, with a human grant and a provider session from the existing mock provider.

**Bootstrap**: no feature-specific bootstrap for the broker suite. Scenarios 5.2 and 5.3 start the server with a configured `agent_subject_expression`. The gateway suite needs a policy bundle that reads `input.context.subject_category`.

**Observing the absence of a read**: scenarios 1.4, 5.2 and 5.3 assert through outputs: the returned token, the response members, and the audit record captured from the server's logger, which has no `service_account_id`. Dependency-call absence is asserted in the unit tests of the resolver.

**Helpers**: one new matcher-free helper set in `tests/e2e/helpers/` for the exchange and delegation-check requests of the journeys; the existing audit-log capture is reused.

### Unit & Integration Tests

**Unit tests** (written first; each must be able to fail):

- **`capability`**: table-driven `AgentGrantStale` for the four conditions, missing definitions, omitted agent capability list, and a matching grant.
- **`tokenexchange` resolver**: one test per decision rule 5–9 with local port doubles, asserting the detail, no `error_uri`, no `scope`, and which dependencies were not called; a read failure at each step is a server error; a detection failure calls nothing after it; the agent owner is the loaded agent when `sub` differs from the agent ID; human tests unchanged.
- **`tokenexchange` evaluation**: agent permit projection (`subject.id`, `subject_category`, `grant.version`, freshness bounded by expiry), agent-subject denial classification with an empty consent URL, human denial still with its URL, no status `400` for an agent subject.
- **`tokenexchange` service**: agent-subject response members, no `scope`, `expires_in` present and omitted, fail-closed without a service-account token provider, error descriptions per condition.
- **`oauth2session.ServiceAccountSessionService`**: each reuse condition, replacement keeps the session ID, account gone, ceiling repeated on the full account, not ready, expired session never returned, unknown kind, excess scopes, coalescing of concurrent requests, key includes the kind, the account, its version and the scopes.
- **`oauth2session.StoredJWTSource`**: byte-for-byte return with the test encryption adapter, wrong context, unsupported format and use, not renewable.
- **`oauth2session` sweep**: the three removal reasons, stale grant keeps the session, dry run counts only, conditional delete lost to a concurrent replacement, a renewable fake source is renewed through the agent-subject decision, human pass unchanged.
- **`storage.UserSession`**: presence rule for the three fields per kind, no refresh token on an agent row, `Reusable`.
- **Dependency allow-list**: `ServiceAccountSessionService` and the resolver's agent-subject dependencies (research R16).
- **Handlers**: rendering of `subject_category`, `grant.version`, omitted `reason_user`, the error-body member, the sweep member; exact audit key sets, no `principal`, anonymous `actor`, no stored JWT in any record.
- **ExtProc**: `ContextInput` shape with and without the member in each mode; permit parsing (`grant.version` required for agents, invalid category); denial parsing without `reason_user` only for agents; response table of the gateway contract; binding equality for agent and human permits and category mismatch; approval refusal without a gate call; cached exchange result keeps the category.

**Integration tests**:

- Migration `062` per its contract, in `tests/integration/migrations/`.
- `ServiceAccountSessionRepository` and `ServiceAccountSessionSweepRepository` on embedded PostgreSQL: find, locked replace with insert and update, serialization of two concurrent replacements, listing order and paging without token columns, conditional delete, constraint violations mapped to `StorageError`.
- `principal_kind_test.go`: the reflection inventory includes both new ports; every method has an executed same-text human-row case; every human session method still ignores agent rows that now carry the new columns.

**Coverage goals**: 100% of the 29 acceptance scenarios; every decision rule and every reuse condition by a unit test; every new repository method by an integration test; every new log record by a key-set test.

**Every test can fail**: each new Go test and Ginkgo `It` has a reachable failure call (`tests/AGENTS.md`, Every Test Can Fail; `testcanfail` in `just check`). Interface conformance is a package-level `var _ Interface = Type{}` declaration.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| None | | |
