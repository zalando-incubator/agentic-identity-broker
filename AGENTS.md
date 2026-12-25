# Agentic Identity Broker — Agent Context

> Read the relevant source and documents before you decide. Do not infer repository behavior from general knowledge.

## How to Use This File

Paths in this file are relative to the repository root. Read the nearest child `AGENTS.md` before you change an area.
Use the indexes to select relevant sources, not as a requirement to read every document.

Maintain shared instructions in the root or nearest child `AGENTS.md`.
Keep tool-specific instruction files limited to scope metadata and routes to those owners.
Read routed files before implementation or review. A route is not a substitute for its instructions.

## Documentation Scope

Use `docs/` only for end-user documentation. Explain what the product does and how to use it.
Do not add operational procedures, runbooks, or detailed implementation descriptions to `docs/`.
Do not use existing internal material in `docs/` as a precedent for new content.

## Docs Index (Retrieval Targets)

Read the source that governs the change. The summaries here do not replace the constitution, accepted ADRs, or API contracts.

### Architecture & Decisions

`ARCHITECTURE.md` | Source of truth for system design
`adrs/` | Architecture decisions and status (see the ADR index)
`.specify/memory/constitution.md` | Binding constitution — 15 principles governing all work
`CONTRIBUTING.md` | Setup, contribution process, and verification requirements
`docs/resources/assurance-case.md` | Threat model, trust boundaries, and security evidence

### Coding Standards

`coding-standards/LOGGING.md` | Structured logging: plumbing, record shape, levels, principals, permitted data. Read before you add or change a log call.
`coding-standards/OPENTELEMETRY.md` | Traces and metrics: plumbing, span names and status, attribute keys, instruments, permitted data. Read before you add or change a span or metric.
`.golangci.yml`, `tools/telemetrylint/` | Lint enforcement of both standards. Each standard's Lint Enforcement section lists which checklist items lint covers. The configuration also enables code-quality linters for production and test code, and `depguard` rules for the import boundaries in `internal/AGENTS.md`.
`tools/repolint/` | Analyzers for repository rules that are not part of a coding standard. `just check` runs them. Each message starts with the analyzer name, gives the correction, and ends with the source of the rule.

### Section-Specific Agent Context

`internal/AGENTS.md` | Backend hexagonal architecture, builder pattern, testing conventions
`internal/domain/AGENTS.md` | Domain layer rules, zero-infra imports, data models, error types
`internal/domain/id/AGENTS.md` | Strongly typed entity IDs, code generation, type catalogue
`internal/ports/AGENTS.md` | Port interface catalogue, ISP rules, error conventions
`internal/adapters/AGENTS.md` | Adapter map, cross-adapter ban, storage/encryption/HTTP details
`internal/extproc/AGENTS.md` | Standalone ExtProc token exchange service, config, architecture
`web/AGENTS.md` | React SPA, design system, API client, testing
`infra/AGENTS.md` | AWS CDK encryption stack, IRSA, environment parameterization
`tests/AGENTS.md` | E2E + integration test suite overview
`tests/e2e/AGENTS.md` | Ginkgo E2E rules, fixtures, dual-server pattern, anti-patterns
`tests/e2e/frontend/AGENTS.md` | Playwright browser tests, page objects
`tests/integration/AGENTS.md` | Self-contained and infrastructure-backed integration test guidance

### Runtime Entry Points

`cmd/agentic-identity-broker/` | Broker CLI, configuration, and dual-server startup
`cmd/extproc-token-exchange/` | ExtProc CLI, telemetry bridge, and gRPC startup

### API Contracts

`api/enduser/openapi.yaml` | End-user API: consent, OAuth2, sessions, and approvals
`api/admin/openapi.yaml` | Admin API: agents, self-grants/account links, services, resources, permission sets, and session sweep

### Specs (Feature Requirements)

`specs/<prefix>-<name>/spec.md` | Feature requirements + acceptance scenarios
`specs/<prefix>-<name>/plan.md` | Implementation approach
`specs/<prefix>-<name>/tasks.md` | Trackable task list
`.specify/templates/overrides/spec-template.md` | Spec template: required sections, including concrete example journeys (Principle XIV)
`.specify/examples/specification-by-example.md` | Worked example journey and Wireloom render command (Principle XIV)
`.specify/templates/overrides/tasks-template.md` | Tasks template: mandatory Phase 2 design and Phase N compliance tasks

New feature directories use a `YYYYMMDD-HHMMSS` timestamp prefix; older ones use a three-digit `NNN` prefix.
For feature work, read its `spec.md`, `plan.md`, and `tasks.md` before implementation.
Spec Kit selects `SPECIFY_FEATURE_DIRECTORY` first, then `.specify/feature.json`.
Check that this selection matches the task. Do not infer the feature from the branch name alone.
`.specify/scripts/bash/common.sh` defines this selection order.

### Encryption Deep Reference

`.agents/skills/aws-crypto-go/SKILL.md` | AWS Encryption SDK Go — patterns, rules
`.agents/skills/aws-crypto-go/reference.md` | API reference
`.agents/skills/aws-crypto-go/examples.md` | Code examples

### Design System (Frontend)

`web/src/design-system/docs/INDEX.md` | Complete design system documentation index
`web/src/design-system/docs/COMMON_MISTAKES.md` | Read before you work on a styled component
`web/src/design-system/docs/DECISION_TREES.md` | Which component to use when

### Operations & Guides

`docs/ENCRYPTION_INTEGRATION_GUIDE.md` | Encryption integration guide
`docs/STORAGE_EXTENSION_GUIDE.md` | Adding new storage entities
`docs/STORAGE_TROUBLESHOOTING.md` | Storage debugging
`docs/configuration.md` | Configuration reference
`docs/reference/telemetry.md` | Generated span, metric and attribute reference (`just telemetry-doc`)
`docs/reference/telemetry-descriptions.yaml` | Span and attribute descriptions for the telemetry reference
`docs/deployment/` | Deployment guides (Kubernetes, IRSA)
`docs/operations/` | Operations runbooks
`examples/config/` | Example configuration files
`charts/agentic-identity-broker/` | Helm deployment contract
`migrations/` | PostgreSQL schema migrations
`mocks/` | Standalone test services and OAuth2 clients
`configs/` | Development, test, production, and container configuration
`scripts/` | Development helpers and deployment checks
`justfile` | Maintained commands and their dependencies
`.github/workflows/` | CI, security, coverage, and release gates
`assets/docusaurus/` | Documentation-site source and build configuration

## Constitution (Binding) — 15 Principles

Treat `.specify/memory/constitution.md` as **BINDING**. Apply these principles:

1. **Security-First** — Fail closed. Do not bypass security controls. Only accepted ADR 031 permits unsigned subjects, with its full controls. For OPA-authorized rules under ADR `20261121-061324-opa-impersonation-authorization`, the subject-reference and email-binding controls do not apply; the operator's policy is the only control on the caller-asserted subject and email. This exception applies only to explicit unverified-subject rules in local-mode impersonation. Client assertions, actor tokens, and signed subjects still require signature verification.
2. **Merged ADRs are Binding** — ADRs are never "Proposed". The PR that adds an ADR is its proposal, and merging it accepts the ADR.
   Write every new ADR with status "Accepted". Use `ARCHITECTURE.md` as the source of truth. A merged ADR requires a
   superseding ADR for deviations.
3. **Library-First Security** — Do not use custom crypto. Use Go `crypto/*`, `golang.org/x/crypto`, or AWS Encryption SDK.
4. **OpenAPI Transparency** — Define APIs in `api/{enduser,admin}/openapi.yaml` before implementation.
5. **Domain-Driven Design** — Enforce ubiquitous language. Add new concepts to the `ARCHITECTURE.md` glossary.
6. **Hexagonal Architecture** — Domain services depend on ports, not adapters. Adapters implement ports. Prevent these violations:
   - **Port bypass**: Route handlers through domain services to ports. Do not route a handler to a port directly.
   - **Anemic domain**: Make services enforce invariants. Do not only proxy port calls.
   - **Domain logic leakage**: Put conditional logic beyond input parsing in domain services, not handlers.
   - **Domain packaging**: Make each new `domain/X/` a genuinely independent bounded context.
7. **Configuration-Driven** — Use `internal/ports/config.go` for broker configuration. ExtProc has its own schema under accepted ADR 011. Update configuration documentation and examples with each parameter change. Update Helm values and templates only for workloads that the chart deploys.
8. **TDD** — Use red-green-refactor. Write tests first. Make each test fail before implementation. Red-run evidence is not required.
9. **Persistence Consistency** — Define focused repository interfaces in `internal/ports/storage.go`. Implement them in the PostgreSQL adapter with `sqlx`. Test persistence against PostgreSQL with production migrations.
10. **API-First** — Design APIs before implementation. Get stakeholder agreement before changes.
11. **Design System Compliance** — Use shared semantic tokens and WCAG 2.1 AA in the single light theme; a dark theme is not required. Keep brand assets in the repository. Read the current visual direction in `web/src/design-system/docs/DESIGN_PRINCIPLES.md`. A change to that direction requires an ADR.
12. **DI via Builder** — Put broker dependency wiring in `internal/app/builder.go`. Do not instantiate services in routing.
13. **E2E Acceptance Tests** — Use a 1:1 specification-to-test mapping in `tests/e2e/`. Test a complete user journey. Do not test one endpoint segment.
14. **Specification by Example** — In each spec, add concrete user journeys and link them to the Given/When/Then scenarios. Where applicable, show configuration, RFC-style HTTP exchanges, Wireloom wireframes, and decoded JWT claims.
15. **Binding Coding Standards** — Follow every applicable standard in `coding-standards/`, including its review checklist and required tests, contracts, and registry entries. See Principle XV for scoped exceptions.

## Monorepo Structure

| Section | Technology | AGENTS.md |
|---|---|---|
| `internal/` | Go — domain services, ports, adapters, and app wiring | `internal/AGENTS.md` |
| `web/` | React + TypeScript + Vite + Tailwind | `web/AGENTS.md` |
| `infra/cdk/` | AWS CDK (Go) — KMS, DynamoDB, IAM | `infra/AGENTS.md` |
| `tests/` | Ginkgo/Gomega (e2e), Go testing (integration) | `tests/AGENTS.md` |
| `internal/extproc/` | Standalone gRPC ExtProc service | `internal/extproc/AGENTS.md` |

**Import rules**: Do not let the domain import adapters or app. Define contracts in ports.
Let driven adapters import ports and domain. HTTP routing receives handlers from app.
It can use routing middleware and configuration. Do not couple independent adapter subsystems.
Read `internal/adapters/AGENTS.md` for existing factory and shared-helper composition.

## ADR Decision Index

Read relevant ADRs before implementation. Every ADR on `main` is accepted and binding, except where a later ADR supersedes or deprecates it.
Check each file's superseding decisions.
Name new ADRs `YYYYMMDD-HHMMSS-<slug>.md` (UTC creation time). Existing `NNN-<slug>.md` ADRs keep their names.
In new or changed text, refer to an ADR by its full file stem: prefix and slug, never the prefix or number alone. ADR numbers are not unique.
ADRs are never "Proposed". Do not write a Proposed, Draft, or Pending status, and do not wait for a separate approval to mark an ADR Accepted.
Give a new ADR the status "Accepted" when you create it. The PR that introduces it is the proposal, and the merge into `main` accepts it.
If the PR closes without a merge, the ADR is rejected.
Before the branch merges into `main`, you can revise that ADR in the same PR.
The final ADR and code MUST agree before merge.
After that merge, a change or deviation requires a new superseding ADR.
See Principle II in `.specify/memory/constitution.md`.

| ADR | File | Decision |
|---|---|---|
| 002 | `adrs/002-configuration-libraries.md` | Viper + Cobra + godotenv config |
| 003 | `adrs/003-chi-framework.md` | chi v5 HTTP router |
| 004 | `adrs/004-dual-server-isolation.md` | errgroup dual-server :8000/:14000 |
| 004 | `adrs/004-storage-layer-architecture.md` | Hexagonal storage, segregated repository ports, and `sqlx`. `20261204-150000-postgres-only-storage` supersedes backend selection. |
| 005 | `adrs/005-spa-serving-pattern.md` | SPA serving, with mount and build paths superseded by ADR 035 |
| 006 | `adrs/006-frontend-stack.md` | React + Vite + Tailwind + Vitest |
| 007 | `adrs/007-e2e-testing-with-ginkgo.md` | Ginkgo v2 E2E tests. `20261204-150000-postgres-only-storage` supersedes the database setup. |
| 008 | `adrs/008-encryption-context-optimization.md` | Single-subject context: `service_id` or `kid`, as defined by its amendment |
| 008 | `adrs/008-token-exchange-jwks-adapter-pattern.md` | JWKS adapter with jwx jwk.Cache |
| 009 | `adrs/009-cel-for-authorization-policies.md` | cel-go for authorization + JWT claims |
| 009 | `adrs/009-envelope-encryption-design.md` | Three-layer envelope: KEK→BranchKey→DEK |
| 009 | `adrs/009-separate-migration-docker-image.md` | Separate migration Docker image |
| 010 | `adrs/010-cdk-encryption-infrastructure.md` | AWS CDK for encryption IaC |
| 011 | `adrs/011-extproc-standalone-binary.md` | ExtProc as standalone binary |
| 011 | `adrs/011-opentelemetry-provider-pattern.md` | OpenTelemetry provider pattern |
| 012 | `adrs/012-encryption-layer-separation.md` | Encryption layer separation |
| 012 | `adrs/012-extproc-in-memory-token-cache.md` | ExtProc in-memory token cache |
| 013 | `adrs/013-strongly-typed-entity-ids.md` | Typed entity IDs (`XxxID`) in `domain/id/` |
| 014 | `adrs/014-long-poll-listen-notify.md` | Long-poll approval sync via PostgreSQL LISTEN/NOTIFY |
| 014 | `adrs/014-oauth2-server-mode.md` | OAuth2 authorization server mode |
| 015 | `adrs/015-cimd-fetcher-architecture.md` | CIMD fetcher architecture |
| 016 | `adrs/016-authorization-session-anti-spoofing.md` | Authorization session anti-spoofing |
| 017 | `adrs/017-optional-agent-client-id.md` | Optional/nullable Agent client_id |
| 018 | `adrs/018-approval-endpoint-auth-boundaries.md` | Endpoint-specific approval authentication boundaries |
| 027 | `adrs/027-extproc-telemetry-shared-dependency.md` | ExtProc telemetry shared dependency |
| 028 | `adrs/028-opa-extproc-authorization.md` | OPA authorization in ExtProc via embedded SDK |
| 029 | `adrs/029-token-exchange-client-assertion-trust-anchor.md` | Dedicated client-assertion trust anchor |
| 030 | `adrs/030-normalize-protected-resources.md` | Normalized, globally unique protected-resource child records |
| 030 | `adrs/030-vendor-neutral-oidc-trust.md` | Vendor-neutral CDK OIDC trust configuration |
| 031 | `adrs/031-unverified-subject-unsigned-jwt.md` | Bounded unsigned-subject exception for local impersonation |
| 032 | `adrs/032-impersonation-requires-user-delegation.md` | User delegation required for OAuth2 impersonation |
| 033 | `adrs/033-request-security-context-propagation.md` | Request security context and audit identity. `20261218-132438-agent-subject-token-exchange` partly supersedes § 3 for agent subjects: anonymous actor. |
| 034 | `adrs/034-audience-absent-impersonation-credentials.md` | Explicit absent-audience policy for signed impersonation credentials |
| 035 | `adrs/035-root-mounted-spa.md` | Root-mounted SPA. `/consent` is not mounted |
| 035 | `adrs/035-shared-tool-pattern-matching.md` | Approval pattern grammar shared with ExtProc |
| 036 | `adrs/036-extproc-approval-cache-and-gate.md` | ExtProc approval cache, sync, and request gate |
| 036 | `adrs/036-extproc-metadata-token-exchange-input.md` | Token-exchange input from gateway metadata |
| 036 | `adrs/036-public-client-token-endpoint-auth.md` | Explicit public-client authentication, extended by CIMD ADR 037 |
| 037 | `adrs/037-cimd-client-authentication-key-domain.md` | Separate CIMD authentication keys and public JWK sets |
| 037 | `adrs/037-consent-selection-oauth-redirect-state.md` | Consent selection across OAuth redirects |
| 038 | `adrs/038-proactive-token-refresh.md` | Background token refresh and operator-driven synchronous session sweep |
| 039 | `adrs/039-concurrent-session-expiry-index.md` | Named non-atomic migration `037` exception with direct CLI and manual recovery |
| 040 | `adrs/040-trust-anchor-local-key-sets.md` | Inline and file-based key sets for trust anchors (trust directory, re-read, health) |
| 040 | `adrs/040-protected-resource-discovery-and-dcr.md` | Protected-resource discovery and DCR client selection |
| 041 | `adrs/041-oauth2-client-secret-file-overrides.md` | Explicit stored/filesystem credentials and established client identity |
| 042 | `adrs/042-agent-allowlisted-private-use-redirect-uris.md` | Private-use (custom-scheme) redirect URIs only when the Agent allowlists them; CIMD also needs the document entry |
| 043 | `adrs/043-inbound-cimd-private-key-jwt.md` | Inbound CIMD client assertion validation, replay protection, and refresh authentication strength |
| 044 | `adrs/044-service-specific-session-recovery-url.md` | Recoverable session `error_uri` starts resolved service OAuth2 with encoded same-origin `/sessions/<identifier>` return URI under `20261106-141214-service-session-recovery-return` (current canonical ID or UUID) |
| 044 | `adrs/044-client-registration-independent-of-authentication.md` | Independent static/CIMD registration and token-endpoint method, keyless CIMD public clients, guarded migrations |
| 045 | `adrs/045-agent-subject-impersonation.md` | Signed self-agent issuance without user delegation; target-derived subject; configurable third-party detection. `20261218-132438-agent-subject-token-exchange` partly supersedes decision 6: a detected agent subject takes the agent-subject branch at exchange and in the delegation check. |
| 046 | `adrs/046-observed-refresh-token-rejection.md` | Observed provider refresh rejection replaces predicted refresh expiry; `requires_reauthentication`; no schema change |
| 047 | `adrs/047-unique-agent-external-id-reconcile.md` | Unique Agent external IDs, collection PUT reconciliation, safe migration 047, and Admin API 3.0.0 |
| 048 | `adrs/048-authzen-delegation-pip.md` | AuthZEN delegation PDP sharing exchange resolution; opt-in ExtProc grant-context resolver with bounded permit freshness and identity-safe permit-bound result reuse; `granted_permission_sets` deprecation. `20261211-130600-agent-self-grants-and-service-account-links` partly supersedes §10 only for agent-kind `(GrantID, Version)` revision binding, which `20261218-132438-agent-subject-token-exchange` implements; current human bindings remain unchanged. `20261218-132438-agent-subject-token-exchange` partly supersedes §§ 1, 4–6 and applies § 10 for agent subjects only. |
| 048 | `adrs/048-wildcard-web-redirect-uris.md` | Bounded HTTPS host wildcards for opaque Agent redirect URIs; CIMD callbacks remain exact |
| 20261125-155107 | `adrs/20261125-155107-compose-local-oauth-issuer.md` | Compose uses a loopback OAuth2 issuer while AuthZEN keeps its container-reachable PDP; partly supersedes `048-authzen-delegation-pip` §1. |
| 20261125-154231 | `adrs/20261125-154231-service-accounts-stored-jwt.md` | Service accounts on third-party services: stored JWT checked for form only and never verified (not a Principle I exception), `service_id` encryption, derived status, optional `If-Match`, `RESTRICT` service deletion, migration `050` Decisions 5 and 6 are partly superseded by `20261223-223056-broker-signed-assertions-and-client-credentials`. |
| 20261127-130441 | `adrs/20261127-130441-object-labels-annotations.md` | Admin-only labels and annotations on Agents, Services, Permission Sets, and Service Accounts; strict `jsontext` decoding, reserved `agenticidentitybroker.dev` prefix, per-resource write semantics, migrations `051` and `052`, no runtime effect; extends `047-unique-agent-external-id-reconcile` |
| 20261202-083036 | `adrs/20261202-083036-service-put-keeps-stored-client-secret.md` | An eligible stored static confidential service keeps its encrypted client secret on PUT when the credential is absent and the client ID, issuer, and token endpoint stay the same. |
| 20261208-173703 | `adrs/20261208-173703-agent-label-opa-impersonation.md` | Current target Agent labels in OPA impersonation input; annotations and authorization CEL unchanged; partly supersedes `20261204-153127-agent-label-token-claims`, `20261127-130441-object-labels-annotations`, and `20261121-061324-opa-impersonation-authorization` |
| 20261204-153127 | `adrs/20261204-153127-agent-label-token-claims.md` | Agent labels in local token-claims CEL only, including impersonation targets; current-request snapshot, unchanged Admin writes/value-free audits; partially supersedes `20261127-130441-object-labels-annotations` |
| 20261127-190555 | `adrs/20261127-190555-capability-model.md` | Capability groups and capabilities compose permission sets; agent entries tighten; grants store capability IDs; fail-closed exchange; required permit/OPA member `granted_capabilities` (partly supersedes `048-authzen-delegation-pip` §§ 4–5); migration `055`; Admin API 4.0.0, End-User API 2.3.0 |
| 20261118-125900-domain-events-as-typed-log-records | `adrs/20261118-125900-domain-events-as-typed-log-records.md` | Typed audit records for selected domain events enter the ledger after commit |
| 20261202-115313 | `adrs/20261202-115313-domain-event-references.md` | Canonical `references` list with display-name snapshots of related objects in typed audit records. Extends `20261118-125900-domain-events-as-typed-log-records`. |
| 20261106-141214 | `adrs/20261106-141214-service-session-recovery-return.md` | Service-page recovery return (`/sessions/<identifier>`); rejected sessions follow ADR 046 (Feature 055) |
| 20261106-141214 | `adrs/20261106-141214-virtual-service-scopes.md` | Virtual service scopes, shared usability/coverage in `domain/servicescope/` and access-token-only refresh narrowing (Feature 055) |
| 20261107-143056 | `adrs/20261107-143056-virtual-service-scopes-revision-1.md` | Proxy refresh pre-forward syntax/existence/eligibility checks; dot-segment canonical-ID limitation deferred to #446 |
| 20261122-103452 | `adrs/20261122-103452-virtual-service-scopes-revision-2.md` | Optional `aib.tokenexchange.resource_metadata_url` challenge field; body-path grant-context denial adds the service-scope `insufficient_scope` challenge; local impersonation applies virtual-scope checks (agent subjects rejected) |
| 20261121-061324 | `adrs/20261121-061324-opa-impersonation-authorization.md` | OPA selectable per impersonation rule in one shared engine; broker-admitted revisions; restricted bootstrap and built-ins; no static binding checks on OPA rules; partly supersedes ADRs 009, 031, 034, 045 for OPA rules |
| 20261204-150000 | `adrs/20261204-150000-postgres-only-storage.md` | PostgreSQL is the only broker storage backend. Backend HTTP and browser E2E suites clone migrated PostgreSQL databases. `20261210-160625-embedded-postgres-test-servers` supersedes the PostgreSQL container for Go tests. |
| 20261210-150016-agent-icons-image-mode | `adrs/20261210-150016-agent-icons-image-mode.md` | Agent SVG icons reuse the shared acceptance policy and image-only rendering boundary; omitted updates preserve artwork. Partly supersedes `20261127-130441-object-labels-annotations` on Agent PUT caps (1 MiB), public-member JSON type-error messages on Agent POST and ID-addressed PUT, and strict wire UTF-8/surrogate checks on `icon_svg`; `20261211-142229-capability-object-metadata` decision 5 only on sharing the cap with Agent writes (Capability Groups remain independently capped at 512 KiB); and `20261119-211813-service-icons-image-mode` only on its statement that existing agent images keep their present behavior, for `logoUrl` deprecation and removal of the CIMD remote-logo path. |
| 20261211-142229 | `adrs/20261211-142229-capability-object-metadata.md` | Labels and annotations on Capability Groups and Capabilities: full replacement on group writes, `capabilities[<index>]:`-prefixed fixed messages, 512 KiB body limit (independent of the 1 MiB Agent cap under `20261210-150016-agent-icons-image-mode`), migration `058`, Admin API 4.1.0, no runtime effect; partly supersedes `20261127-190555-capability-model` |
| 20261210-160625 | `adrs/20261210-160625-embedded-postgres-test-servers.md` | Go tests start embedded PostgreSQL 17 through `tests/postgrestest` from a prefetched cache, without Docker; a start failure fails the test; `TEST_POSTGRES_RUN_AS` for `root` callers. Partly supersedes `20261204-150000-postgres-only-storage` §4. |
| 20261211-130600 | `adrs/20261211-130600-agent-self-grants-and-service-account-links.md` | Agent Grants, explicit principal kinds and Agent-owned Account Links; advisory ceiling checks and authoritative Grant Revision. Partly supersedes `20261125-154231-service-accounts-stored-jwt` account-delete checks, `20261127-190555-capability-model` locked definition readers and `048-authzen-delegation-pip` §10 agent-kind revision binding only; human runtime/wire contracts remain unchanged. |
| 20261211-131810 | `adrs/20261211-131810-opa-token-exchange-authorization.md` | Dedicated OPA engine for third-party token exchange, AuthZEN evaluation and approval caller authorization; service-first held failures, Service/Agent labels and terminal ExtProc caller-policy denial. Partly supersedes `009-cel-for-authorization-policies` (reserved OPA engine), `20261121-061324-opa-impersonation-authorization` decision 1 (third-party OPA exclusion and placeholders), `048-authzen-delegation-pip` §§ 1–2 and 4 (ordering, context-only parity and denial consumer), `20261127-130441-object-labels-annotations` (label runtime exclusion), `20261204-153127-agent-label-token-claims` decision 3 (Service labels and third-party OPA exclusion), `20261208-173703-agent-label-opa-impersonation` decision 1 (AuthZEN/approval exclusion), and `20261218-132438-agent-subject-token-exchange` decision 10 (OPA caller-policy denial of an agent subject), only within the new ADR's scope. |
| 20261212-221836 | `adrs/20261212-221836-client-id-session-invalidation.md` | Client-ID Invalidation: Established Client ID for every kind, Client Identity Epoch with append-only change history, derived check before release and refresh, persisted file detection at use, migrations `062`/`063` (quiesced rollback only), End-User API 3.0.0, Admin API 4.2.1; partly supersedes `041-oauth2-client-secret-file-overrides`, `044-client-registration-independent-of-authentication` and `046-observed-refresh-token-rejection` |
| 20261216-071624 | `adrs/20261216-071624-activity-owner-matching-and-pagination.md` | Activity read owner matching: exact match with the policy rendering, `OwnerMatchable` declaration; a principal policy change ships in two releases, the first only sets the declaration to `false`; operators keep each principal value bound to one person across a principal-source change; End-User API pagination convention (`limit`, `cursor`, `data`, `next_cursor`, keyset order, `400` for out-of-range or undefined parameters). Extends `20261118-125900-domain-events-as-typed-log-records` § 7. |
| 20261217-082004 | `adrs/20261217-082004-cimd-document-client-name.md` | Hosted CIMD documents publish the deployment-wide `third_party_oauth2.client_name` as `client_name` when it is set; End-User API 2.5.0; partly supersedes `044-client-registration-independent-of-authentication` D-C |
| 20261218-132438 | `adrs/20261218-132438-agent-subject-token-exchange.md` | Agent-subject branch in the shared grant resolution: agent grant, staleness, coverage, Account Link and ceiling checked on every request; denials without consent link; credential-free delegation check; Token Source and stored-JWT hand-out through an agent-kind Service Account Session (migration `064`); sweep pass; `subject_category`; gateway agent binding to the Grant Revision. End-User API 3.1.0, Admin API 4.3.0. Partly supersedes `045-agent-subject-impersonation` decision 6, `048-authzen-delegation-pip` §§ 1, 4–6 and `033-request-security-context-propagation` § 3 for agent subjects only. Decisions 5, 6, 7, 9 and 11 are partly superseded by `20261223-223056-broker-signed-assertions-and-client-credentials`. |
| 20261223-081718 | `adrs/20261223-081718-cel-opa-policy-type.md` | Type `cel+opa` for the token-exchange caller policy and for impersonation rules: CEL first, then OPA, both must allow; each stage keeps its position and responses; CEL binding controls apply. For this type only, partly supersedes the one-engine rule of `20261121-061324-opa-impersonation-authorization` and `20261211-131810-opa-token-exchange-authorization`, `048-authzen-delegation-pip` §§ 1–2, and decision 10 of `20261218-132438-agent-subject-token-exchange`; each stage follows the text of its engine. |
| 20261223-223056 | `adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md` | Broker-signed assertions for `jwt_bearer` (`private_key`, `google_service_account_json`) and kind `client_credentials` (`client_secret`, `private_key_jwt`); one bounded token request for exactly the effective scopes under the session lock; renewal on demand with a 60 s margin; last token request on the status (migration `066`); Admin API 4.5.0, End-User API 3.3.2. Partly supersedes `20261218-132438-agent-subject-token-exchange` decisions 5, 6, 7, 9 and 11 and `20261125-154231-service-accounts-stored-jwt` decisions 5 and 6. |

## Domain Glossary

Read `ARCHITECTURE.md` for the full glossary and relationships.

| Term | Definition |
|---|---|
| **Agent** | AI agent with optional client ID and client metadata document URLs. |
| **SVG Icon** | Optional exact permitted SVG source with one shared acceptance policy and an image-only rendering boundary; Agent Icon and Service Icon are owner-specific uses, with no independent asset identity. |
| **Agent Icon** | Optional SVG Icon owned by an Agent: absent or exact permitted source, never empty; no independent identity, repository, domain event, lifecycle, or authority. Delegation overview, Agent detail, and single-approval detail use the current Agent value, not grant/approval snapshots. Render only as URI-encoded `<img>` data images. |
| **Service Icon** | SVG Icon owned by a ThirdpartyOAuth2Service; current artwork for consent and session summaries, independent of user sessions and connection state, with no independent identity or lifecycle. Render only as URI-encoded `<img>` data images. |
| **External ID** | Optional nonempty, globally unique Agent governance identifier, matched literally; collection PUT reconciles by it without changing UUID identity. |
| **Agent Reconciliation** | Reconcile is the canonical term for applying an Agent definition by External ID while preserving UUID identity; upsert and create-or-update are aliases for this operation. The `ReconcileUnchanged` outcome means no-op/replay: no write or mutation audit, with stored timestamps preserved. |
| **Subject Category** | `id.SubjectCategory`. In impersonation: `agent` only for a raw `sub` exactly equal to the audience-selected target UUID that is signed and verified, or unverified on an OPA rule or with a CEL predicate (type `cel` or `cel+opa`) binding `subject_token.sub`; another registered agent's UUID is a rejected cross-agent request; otherwise `human`. At token exchange and in the delegation check: the outcome of `agent_subject_expression` detection, stated by the wire member `subject_category` in permits, denials, exchange responses, gateway policy input and audit records. |
| **Allowed Subject Categories** | Per-rule eligibility list; omission means `[human]`. Classification is independent of eligibility. |
| **Agent-Subject Token** | Impersonated broker token from self-agent issuance: reserved `sub == agent_id == target UUID`, no category claim. Detected by the boolean CEL detector `agent_subject_expression` (a replacement must reference `subject_token.sub`). Subject-token approval authentication rejects it before human-state access; third-party exchange and the delegation check send it down the agent-subject branch under `20261218-132438-agent-subject-token-exchange`, which reads agent-kind state only. The detector is unrelated to the issuance binding controls, which apply to CEL rules only. |
| **Impersonation Rule** | Ordered first-match rule with per-role validation and exactly one authorization of type `cel`, `opa` or `cel+opa` (`authorization.type`). |
| **Rule Authorization Type** | The authorization one impersonation rule selects in `authorization.type`: `cel`, `opa` or `cel+opa`. "OPA rule" means type `opa`, without static binding controls. Not the shared OPA runtime. |
| **Policy Point** | A place where `authorization.type` selects the authorization: the token-exchange caller policy, or one impersonation rule. Not the AuthZEN PDP. |
| **Policy Stage** | The evaluation of one engine at a policy point: allow, deny or fault. `cel` and `opa` have one stage. Not the failure stage of a diagnostic. |
| **Combined Policy** | Authorization of type `cel+opa` at one policy point: one CEL stage, then one OPA stage. Both must allow; CEL binding controls apply. |
| **Impersonation OPA Engine** | The one OPA runtime (`impersonation.opa`) shared by every rule with an OPA stage (`opa` or `cel+opa`): managed bundles through a Policy Bootstrap, or a local bundle directory read at startup. |
| **Policy/Data Revision** | Immutable admitted snapshot of every configured bundle, with a broker `policy_admission_id` distinct from manifest labels; admitted only if the decision rule of every rule with an OPA stage (`opa` or `cel+opa`) exists; one per request for all OPA stages. |
| **Policy Bootstrap** | Contained OPA bootstrap file limited to `services`, `bundles`, `keys`, `labels`, and the `aib_bearer_token_file` plugin; no OPA-native local-file references. |
| **ThirdpartyOAuth2Service** | External OAuth2 provider with credentials and scopes. |
| **Capability Group** | Aggregate root owning Capabilities; the operator's catalogue unit with no runtime meaning. |
| **Capability** | One thing an agent may do: required, globally unique canonical ID (the policy key), `read_only` classification, and Capability Service Scopes; canonical ID and services are fixed at creation. |
| **Capability Service Scope** | A Capability's `{service_id, scopes[]}`; scopes may be empty only for a scope-less service. Replaces the permission-set ServiceScope. |
| **Capability Entry** | `{capability_id, requirement_type}` in a Permission Set or an agent's permission-set entry. |
| **Effective Capability** | The agent entry's capability list, or every set entry when it lists none; mandatory if either entry says so. Owned by `capability.Effective`. |
| **PermissionSet** | Bundle of Capability Entries that agents declare and users consent to; scopes per service are the union of its capabilities' scopes. |
| **UserGrant** | Shared persisted delegation record, human or agent kind, storing explicit capability IDs per set, optional expiry and authoritative Grant Revision `(GrantID, Version)`. Unique per `(PrincipalKind, Principal, AgentID)`; human consent, User Delegation and Resolved Grant remain human-kind. Links and credentials are not grant-owned. |
| **Agent Grant** | Canonical consent-context delegation to an agent acting as itself; self-grant is only its admin-resource alias. Agent-kind UserGrant with `Principal = AgentID.String()`, owning selections but no links or credentials; no new UUID entity or bounded context. Read by Agent UUID on every agent-subject exchange and delegation check; a missing, expired or stale grant is denied without a consent link. |
| **Account Link** | Agent-owned service UUID → service-account UUID reference, at most one per service. Account must belong to that service; deletion is restricted while linked. Links cascade with the Agent, not with grant revocation. |
| **Grant Revision** | Authoritative stored `(GrantID, Version)` pair; version starts at 1 and committed row changes increment it; recreation gets a fresh GrantID. Agent permits carry the version as `grant.version`, and the gateway binds agent exchange-result reuse to the pair. `UpdatedAt` is metadata; current human runtime/wire `updated_at` projections remain unchanged. |
| **User Delegation (UserGrant)** | Human-kind runtime delegation from a human principal to a target Agent, evaluated with human sessions; never an administrative Agent Grant. |
| **Resolved Grant** | Authorized runtime resolution of a subject's delegation, Agent, resource, definitions and effective scopes; not a new persisted entity. Human form: a verified human principal's human-kind UserGrant. Agent form: the Agent Grant of an agent subject, with the linked Service Account read without credential columns and no principal. |
| **Self-Agent Issuance** | Rule-authorized agent-category impersonation under `045-agent-subject-impersonation`, minting for the target itself without human User Delegation; issuance consumes no Agent Grant. The issued token can be exchanged for a linked Service Account's token, which the Agent Grant governs. |
| **AuthorizationSessionClaims** | JWE-sealed authorization context with a 10-minute TTL. |
| **UserSession** | Kind-qualified third-party OAuth2 state with encrypted tokens, unique per `(PrincipalKind, Principal, ServiceID)`. Human rows are written by human paths; agent rows are Service Account Sessions, written only by `oauth2session.ServiceAccountSessionService`. Agent owners must be canonical existing Agent UUIDs with database-enforced cascade. Encryption AAD stays `service_id` only. |
| **Service Account Session** | Agent-kind UserSession: the token obtained for one Agent at one service from its linked Service Account, with `service_account_id`, `service_account_version` and `requested_scopes`, no refresh token. A cache, never an authority: reused only for the same account, version and effective scopes, after every agent-subject check. A stored JWT is reused until its stated expiry; a provider token only while it has more than 60 seconds left, and is then renewed on demand. A provider token without a stated lifetime is never stored. Removed by the session sweep when the grant is missing or expired or the link changed. |
| **Token Source** | How one Service Account Kind obtains a token for given effective scopes (`oauth2session.TokenSource`); it may sign an assertion, call the provider's token endpoint and ask for exactly the effective scopes, as the Credential Format decides. For `signed_jwt` it returns the stored JWT unchanged, with the account's credential expiry and the Ceiling as the scopes carried. |
| **Excess Access** | Scopes a handed-out Service Account token carries beyond the request's effective scopes, as its Token Source reports them (the Ceiling for a stored JWT, the response's `scope` for a provider token); recorded as `excess_scopes` in the exchange audit record, never a denial. |
| **Principal** | `id.Principal` owner identifier interpreted only together with explicit Principal Kind for stored grant/session ownership; text alone is never an ownership key. Request authentication still supplies the human/operator principal, never the target Agent. |
| **Principal Kind** | Required persisted namespace `human` or `agent`, never inferred from text or defaulted. Distinct from impersonation Subject Category and credential-behavior Service Account Kind. |
| **Kind-qualified Ownership** | `(PrincipalKind, Principal)` distinguishes grant/session owners even for identical strings. Agent-kind principal is canonical Agent UUID text; existing rows migrate as human. |
| **Secret** | Value object with exclusive plaintext, encrypted, or absent state. |
| **ServiceRequirement** | Agent requirement for a mandatory or optional service. |
| **BranchKey** | DynamoDB-cached key between a KMS KEK and an operation DEK. |
| **EncryptionContext** | AAD with exactly one subject key: `service_id` or `kid`. Never store secrets. |
| **ResourceURI** | Normalized protected-resource URI for RFC 8693 token exchange. |
| **CEL Expression** | Policy for privileged-client authorization and JWT claim extraction. |
| **ToolApproval** | Human-in-the-loop authorization for an agent tool call with pending, approved, or denied status. |
| **Key Set Source** | Origin of one trust anchor's public keys: `remote` (`jwks_uri`, discovery, or ADR 029 reuse), `inline` (`jwks`), or `file` (`jwks_file`). One per trust anchor. Not the JWKS publisher's `KeySource`. |
| **Local Key Set** | Validated JWK Set from an inline or file Key Set Source: public asymmetric keys only, unique `kid`, at most 1 MiB. Never published. |
| **Trust Directory** | Directory `security.trust_material_dir`, the only place the broker reads key-set files, opened through `os.Root`. |
| **Grant Decision** | AuthZEN evaluation outcome: permit with a Grant Context and ≤60 s freshness, consent denial with a grant detail and consent URL, agent-subject denial with its reason and no consent URL, or a request failure that is never a decision. |
| **Grant Context** | Credential-free projection of an authorized delegation: `subject_category`, human principal (human only), agent, resource/effective scopes, grant version/expiry, granted sets and required `granted_capabilities` (`{id, canonical_id}`, sorted by canonical ID). Unset canonical IDs are omitted. Human grant-version/wire projections retain `updated_at`. An agent permit has no `subject`, the agent as `agent.id` and the Grant Revision version as `grant.version`. |
| **ExchangeResultBinding** | Permit principal, agent UUID, sorted, de-duplicated resource scope set and grant update instant that atomically first claimed an exchange-result handle; for an agent subject, subject category, agent UUID, scope set and Grant Revision `(GrantID, Version)` with no principal. Exchange response identities must match the permit before claim; mismatch fails closed. Shared results cannot be rebound; new identities may carry identical provider bytes. This guarantees compatible reuse, not provider downscoping or exchange provenance, and is not IETF Token Binding proof of possession (ADR 048 §10). |
| **PermitResolver** | ExtProc port and permit-cache implementation (`server.PermitResolver`, `grantcontext.PermitResolver`), distinct from the broker's invariant-enforcing `tokenexchange.GrantResolver`. The permit's wire `subject.id` becomes the principal for OPA; an agent permit has no `subject`, so no principal reaches the policy input. Enabled mode checks it against the exchange-response approval identity under ADR 036; it does not replace that identity. |
| **PDP identifier** | AuthZEN `policy_decision_point`: the end-user public URL without a trailing slash, compared exactly by consumers before sending credentials. |
| **Object Metadata** | Immutable label and annotation maps on an Agent, Service, Permission Set, Service Account, Capability Group, or Capability; Admin API `metadata` writes only. Local token-claims CEL may select Agent labels through `agent.labels` under `20261204-153127-agent-label-token-claims`; OPA impersonation policies may read current target labels at `context.agent.labels` under `20261208-173703-agent-label-opa-impersonation`. Annotations, authorization/extraction CEL and other runtime uses remain excluded. Unrelated to CIMD documents, RFC 8414 metadata, and gateway metadata. |
| **Label** | Identifying key/value in Object Metadata: Kubernetes qualified-name key, empty or 1–63-character value, at most 64; matched literally; `agenticidentitybroker.dev` prefix reserved. |
| **Annotation** | Non-identifying key/value in Object Metadata: label key rules, UTF-8 value without U+0000, at most 65,536 decoded bytes per object. |
| **Refresh Rejection** | Observed terminal provider `invalid_grant` for a stored refresh token (`UserSession.RefreshRejectedAt`). The broker never predicts refresh-token expiry. |
| **Established Client ID** | The non-secret client ID that obtained a UserSession's tokens (`UpstreamClientID`); earlier called the client-identity association. Recorded for every service kind at authorization. Only a new authorization callback replaces it. |
| **Client Identity Epoch** | Per-service counter that increases by one, with one append-only change-history row (the new stored client ID and its time), each time an Admin update changes the service's effective stored client ID. A session records the epoch under which it was established. |
| **Client-ID Invalidation** | UserSession state in which its Established Client ID is no longer current: derived from the Client Identity Epoch and change history after an Admin change, or recorded when the broker reads a different file client ID at use. It blocks release, refresh, and consent use until the user reconnects or terminates the session, and survives a revert of the client ID. Code calls the derived half `ClientIdentitySuperseded`; diagnostics call it `client_id_invalidated` (session), `credential_identity_changed` (token exchange), and `identity_mismatch` or `identity_missing` (credential source). |
| **Service Account** | Provider-issued machine credential attached to one ThirdpartyOAuth2Service for life, with a Ceiling; ID and Kind fixed, `canonical_id` unique within the service and renamable. Stored encrypted under the service's `service_id` context, never returned; a service holding one cannot be deleted. Agent-owned links prevent account deletion; Kind governs advisory grant-write ceiling containment. Holds a stored JWT, a private key, a Google key file or a client registration. An agent subject reaches the service through its linked `ready` account under `20261218-132438-agent-subject-token-exchange`. |
| **Kind** | How a Service Account obtains tokens; selects the accepted Credential Formats; fixed after creation. `jwt_bearer`, or `client_credentials` for a client that a provider issued (a BrokerClientCredential is a client that the broker issues to an agent). |
| **Credential Format** | Shape of a Service Account secret within its Kind; discriminates the encrypted credential document. `jwt_bearer`: `signed_jwt` (signed outside the broker, checked for form only and never verified), `private_key`, `google_service_account_json`. `client_credentials`: `client_secret`, `private_key_jwt`. |
| **Ceiling** | Non-empty set of unique scopes bounding what a Service Account may ever obtain; never compared with the stored credential. |
| **Narrowing** | Whether the broker can ask for less than the Ceiling; derived from the Credential Format, never settable; `none` for `signed_jwt`, `scope` for every other format. |
| **Credential Summary** | Non-secret recognition data shown instead of a Service Account credential, one shape per Credential Format; key formats carry a Key Fingerprint, a stored JWT its unverified claims and a `SHA256:` fingerprint, a client secret no derived value. Display and status only, never authorization. |
| **Key Fingerprint** | `SHA256:` and the unpadded base64 SHA-256 digest of the public key (DER `SubjectPublicKeyInfo`) of a stored Service Account key; equal for equal keys. |
| **Signed Assertion** | JWT the broker signs with a Service Account's key for one token request at the provider's token endpoint; never stored, logged, reused or returned. The assertion of an Assertion Grant or the client assertion of `private_key_jwt`; never the externally signed `signed_jwt`. |
| **Assertion Grant** | The RFC 7523 §2.1 token request that presents an assertion; separate from how the assertion is produced. |
| **Last Token Request** | When the last token request with an account's current credential succeeded or failed, and why it failed; `last_token_request` on the status resource. Best-effort diagnosis, never part of a decision, the derived status or the ETag. |
| **Token Request Failure Class** | Why the last token request failed: `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `signing_failed`, `credential_unreadable` or `configuration`. |
| **Virtual Service Scope** | Broker-only `<public URL>/sessions/<canonical-id-or-UUID>` requesting a usable, grant-covered third-party session; never a provider scope or an implicit permission selection. |
| **Requested Service Set** | Deduplicated services named by the virtual scopes of an authorization or refresh request, without changing permanent Agent requirements. |
| **Service-Scope Binding** | Scope-string-to-service-UUID map sealed in the `session_token` continuation; pins service identity through consent re-entry. Never persisted on codes or refresh tokens. |
| **Session Usability** | Verified effective provider scopes and established client identity with valid or successfully refreshed access: usable, missing, definitively unusable (including a refresh rejection or a Client-ID Invalidation), or transiently unverifiable. Stored refreshability alone is not verification. |
| **Activity Entry** | Owner-facing view of one Domain Event Occurrence in a response of `GET /api/me/activity`: ID, event identifier, event time, and the attributes that the Supported Activity Event allows. Never the stored document. |
| **Supported Activity Event** | Event identifier with its allowed entry attributes, owned by `internal/domain/activity`; narrows the Domain Event Definition and never widens it. First and only: `consent.grant.revoked`. |
| **Activity Cursor** | Opaque position in a user's activity (event time and ID of the last entry of a page). Holds no identity and no authorization. |
| **Owner-Matchable Principal Policy** | Principal policy declared deterministic and one-to-one (`ports.PrincipalPolicy.OwnerMatchable`). Activity is served only under such a policy; a policy change ships in two releases, and the first only sets the declaration to false. |

## Development Workflow

Use `just` as the command runner. Run `just --list` for the full listing.

| Command | Purpose |
|---|---|
| `just check` | Non-mutating format, vet, and lint checks |
| `just fmt` | Apply Go formatting changes |
| `just telemetry-doc` | Regenerate `docs/reference/telemetry.md` from the code |
| `just build` | Build Go binary → `./bin/agentic-identity-broker` |
| `just test` | Fast Go/package tests (no E2E or integration suites) |
| `just verify` | Full gate: static checks, security scans, tests, integration, then E2E |
| `just build-all` | Backend + frontend build |
| `just test-e2e` | All backend, ExtProc, and frontend E2E suites |
| `just test-integration` | Default self-contained integration suites |
| `just test-integration-postgres` | Integration suites on embedded PostgreSQL (no Docker) |
| `just test-integration-infra` | Integration suites that also need the AWS emulator (Docker required) |
| `just test-integration-all` | All integration layers |
| `just openapi-validate` | Validate both OpenAPI 3.0.3 documents, including resolved references and examples |
| `just openapi-routes` | Compare the routes in `internal/adapters/http/routing/` with the operations of both OpenAPI documents (method and path) |
| `just postgres-prefetch` | Download embedded PostgreSQL for the tests; the PostgreSQL-backed recipes run it first |
| `just cdk-test` | CDK unit tests |
| `just render-wireframes <spec.md>` | Render Wireloom wireframes in a spec to SVG (after `just install-tools`) |

After Go, test, or infrastructure changes, run `just check`. Then run the smallest matching test command.
After a Go change under `internal/` or `cmd/`, run `just telemetry-doc` and commit `docs/reference/telemetry.md` if it changed.
The page also lists the files that start spans and create metrics, and the doc comments of value constants, so it can change without a telemetry change.
Do not rely only on editor diagnostics. Before a pull request, run the full gate from `CONTRIBUTING.md`.

## Code Style

Use these rules for all monorepo code (Go, TypeScript, CDK):

- **Minimize comments** — Write a comment only for context that code alone cannot convey.
- **Never restate code** — Do not write comments that add no information.
- **No debug artifacts** — Do not leave debug logging, commented-out code, TODO stubs, or future-implementation references.
- **Match surrounding style** — Keep naming, error handling, and file structure consistent with adjacent code.
- **Explicit over clever** — Make intent clear without tracing abstractions.
- **Extend, do not duplicate** — Use an existing mechanism (for example, JWE for ephemeral state). Do not introduce a competing one.
- **Explicit SQL columns** — List required result columns in SQL queries, including queries in migrations and tests. Do not use `SELECT *`, `table.*`, or `RETURNING *`. Wildcard projections hide data dependencies and couple readers to schema changes. `COUNT(*)` and `EXISTS (SELECT 1 ...)` are permitted. The `sqlprojection` analyzer in `tools/repolint/` enforces this rule for constant SQL statements in Go code.

- **Structured logging** — Follow `coding-standards/LOGGING.md`. Log principals only as `id.Principal`. Never log credentials.
- **OpenTelemetry** — Follow `coding-standards/OPENTELEMETRY.md`. Use constant span names. Set principals on spans only through `id.Principal.SpanAttribute`. Never put a principal in a metric or a credential in any signal.
- **No test-only production APIs** — Put test helpers in `_test.go` or `tests/`. Assert through production APIs.
- **Every test can fail** — Give each Go test and Ginkgo spec a reachable failure call. In the root Go module, `just check` enforces this with the `testcanfail` analyzer. Read `tests/AGENTS.md`, Every Test Can Fail.
- **Lint suppressions** — Correct a lint finding. If the code cannot avoid it, write `//nolint:<linter> // <reason>` on the same line. Do not add an exclusion to `.golangci.yml` for new code.

## Database Migrations

Use `NNN_description.{up,down}.sql` in `migrations/`. Test both directions against PostgreSQL with the production migrations.
Each migration must be atomic, as required by Constitution Principle IX. Non-atomic migrations require an accepted ADR exception.
`adrs/039-concurrent-session-expiry-index.md` permits concurrent index creation and removal only for migration `037`.
Keep its first-line `-- migrate:no-transaction` comment in both directions. The comment is informational, not enforced by the migration runners.
Migration `030` is historical, not an approved template for new non-atomic migrations.
Read `tests/integration/AGENTS.md` for migration tests.

## Active Technologies

Read `go.mod` and each module's manifest for exact versions.
The stack uses chi v5, sqlx, pgx v5, Ginkgo/Gomega, Viper/Cobra, CVA, OpenTelemetry (`otelhttp`, `otelslog`), and Envoy ExtProc.
PostgreSQL is the only broker storage backend.
