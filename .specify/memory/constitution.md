# Agentic Identity Broker Constitution

## Core Principles

### I. Security-First Development

Security is NON-NEGOTIABLE and MUST NOT be bypassed or made optional in this codebase.

**Rules**:
- Security features MUST be enabled by default; disabling them MUST require explicit configuration
- Signature validation is NEVER optional—no code path shall skip cryptographic verification, except
  for the exact **Accepted ADR 031** exception: in local-mode OAuth2 user impersonation only, a
  subject credential accepted by a rule declaring `verification: none` MAY be an unsigned
  `alg:none` JWT carried under the RFC 8693 JWT token type. The exception NEVER applies to a
  client assertion, actor token, or a signed subject (a rule with `verification: jwks`). It
  requires all ADR 031 compensating controls: explicit per-rule opt-in; signature-verified client
  assertion and actor; for rules authorized by a CEL predicate, a startup-verified authorization
  predicate reference to `subject_token` and an unverified email minted only when the predicate
  binds `subject_token.email`; fail-closed evaluation and extraction; and credential-free
  structured audit events. Rules authorized by an OPA policy under Accepted ADR
  `20261121-061324-opa-impersonation-authorization` have no static predicate-reference or
  email-binding check; the operator's policy is the only control on the caller-asserted subject
  and email. The exception's scope (subject role only, local-mode impersonation, explicit
  `verification: none`) is unchanged.
- Encryption MUST NOT have accidental fallbacks to plaintext or weaker modes
- Security controls MUST fail closed: if verification fails, the operation MUST abort
- All security-critical operations MUST be auditable via structured logging that follows
  [coding-standards/LOGGING.md](../../coding-standards/LOGGING.md) (Principle XV)

**Rationale**: This project guarantees security for agentic platforms. A single bypass or default-off security control undermines the entire trust model and exposes downstream systems to compromise.

### II. Architecture Documentation & Decision Records

Architecture and major decisions MUST be documented, and Architecture Decision Records are BINDING.

**Rules**:
- [ARCHITECTURE.md](../../ARCHITECTURE.md) is the single source of truth for system architecture
- When features change or touch architecture, [ARCHITECTURE.md](../../ARCHITECTURE.md) MUST be updated in the same PR
- Non-functional requirements (performance, security, scalability) MUST be documented in [ARCHITECTURE.md](../../ARCHITECTURE.md)
- Major architectural decisions MUST be recorded in [adrs/](adrs/) directory as Architecture Decision Records
- New ADR files MUST follow the format `YYYYMMDD-HHMMSS-decision-title.md`, using the UTC creation
  time (e.g., `20261116-143022-hexagonal-architecture.md`). Existing ADRs keep their `NNN-` file
  names and MUST NOT be renamed
- New or changed references to an ADR MUST use its full file stem, prefix and slug together (e.g.,
  `20261116-143022-hexagonal-architecture` or `004-storage-layer-architecture`), never the prefix
  or number alone. Existing number-only references MAY remain until their text is next edited
- ADRs MUST include: Context, Decision, Consequences, Status (Accepted/Deprecated/Superseded)
- ADRs are never "Proposed". The PR that introduces an ADR is its proposal, and merging that PR
  into main accepts it. An ADR MUST have status "Accepted" from its first commit; a draft,
  proposed, or pending status is not permitted. Closing the PR without merging rejects the ADR.
  No separate approval step, status change, or prior merge is required
- Before its introducing branch merges into main, an ADR introduced on that branch MAY be
  revised in that same branch/PR without a superseding ADR; the final decision and
  implementation MUST agree before merge
- Once an ADR's introducing branch has merged into main, the ADR is accepted and BINDING: code
  MUST follow its decisions, and the ADR MUST NOT be amended in place or deviated from
  without a new superseding ADR
- A superseding ADR MAY be introduced in the same PR as the authorized change; that merge
  accepts both the superseding ADR and the change
- When an ADR establishes a pattern (e.g., interface design, library choice, architectural pattern), that pattern MUST be followed consistently across the codebase
- ADRs supersede ad-hoc implementation choices: if an ADR exists for a domain (e.g., ADR 004 for storage), implementers MUST follow it

**Rationale**: Agents and developers require rapid, accurate understanding of architectural
constraints to maintain consistency. Pull request review is the proposal and decision process,
so a merged ADR is never ambiguous about whether it binds. Protecting ADRs already merged into
main prevents architectural drift, while allowing revisions before an ADR's first merge keeps
its reviewed decision aligned with the implementation without needless supersession records.

**Example**: ADR 004 (Storage Layer Architecture) establishes interface segregation, sqlx for PostgreSQL, and specific error handling patterns. Any new storage-backed entity must follow these decisions, not introduce alternative approaches.

### III. Library-First Security Implementation

Cryptographic and security features MUST use battle-tested libraries, NEVER custom implementations.

**Rules**:
- Cryptography MUST be implemented via established libraries (e.g., Go crypto/*, golang.org/x/crypto)
- Custom cryptographic implementations are FORBIDDEN in this codebase
- Security primitives (signing, verification, encryption, key derivation) MUST delegate to vetted libraries
- If a security requirement cannot be satisfied with existing libraries, implementation MUST STOP and the constraint MUST be escalated for clarification

**Rationale**: Cryptographic implementations are notoriously error-prone. This project's security guarantees depend on correct cryptography; rolling our own introduces unacceptable risk.

### IV. API Documentation & OpenAPI Transparency

All APIs (end-user and administrative) MUST be documented in OpenAPI format before implementation,
and API contracts are binding commitments to consumers.

**Rules**:
- End-user APIs (Backend for Frontend, OAuth2 flows) MUST be documented in `/api/enduser/openapi.yaml`
- Administrative/system APIs MUST be documented in `/api/admin/openapi.yaml`
- All API documentation MUST use OpenAPI 3.0+ specification format
- API documentation MUST include: endpoint paths, HTTP methods, parameters, request/response bodies,
  error codes, examples, and authentication requirements
- End-user API documentation MUST also be rendered in [docs/api/](docs/api/) directory with examples for
  typical use cases and integration patterns
- **API changes MUST be confirmed by the user/stakeholder before implementation begins**
- API changes MUST NOT be made to fix bugs or address edge cases without explicit user/stakeholder confirmation
- Rationale: A bug in one system may be relied upon in another system. API changes must be conscious choices,
  not collateral damage
- User confirmation should be documented via PR review comments, issue discussions, or design documents
- Once an API is deployed/released, NEVER change its behavior without a major version bump or creating a new endpoint
- Deprecation warnings MUST be added to OpenAPI docs before removing endpoints
- When user requests API change during implementation, create ADR documenting the change with confirmation reference
- API versioning strategy MUST be documented in [ARCHITECTURE.md](../../ARCHITECTURE.md)
- All APIs MUST follow Zalando RESTful API and Event Guidelines
  (https://opensource.zalando.com/restful-api-guidelines/)
- API design decisions (e.g., naming conventions, error response format, pagination strategy) MUST be
  documented in [ARCHITECTURE.md](../../ARCHITECTURE.md) or via ADR

**Rationale**: APIs are contracts with consumers. Explicit OpenAPI documentation in designated locations
ensures clients can discover, understand, and implement integrations correctly. Designing APIs before
implementation ensures contracts are stable and well-thought-out. Requiring user confirmation for API changes
prevents silent breaking changes and establishes APIs as commitments. Following Zalando guidelines ensures
consistency with industry best practices for API design.

### V. Domain-Driven Design & Glossary Management

Domain concepts MUST be explicitly modeled, documented, and maintained in the glossary.

**Rules**:
- This project follows Domain-Driven Design (DDD) principles
- When the domain model is updated or new domain concepts are introduced, they MUST be added to [ARCHITECTURE.md](../../ARCHITECTURE.md)
- All domain terms MUST be added to the Glossary section in [ARCHITECTURE.md](../../ARCHITECTURE.md)
- Glossary entries MUST include: term name, definition, relationships to other domain concepts
- Ubiquitous language from the domain model MUST be used consistently in code, docs, and discussions

**Rationale**: Consistent domain language prevents ambiguity, reduces cognitive load, and ensures that code structure reflects the problem domain.

### VI. Hexagonal Architecture & Clean Boundaries

Backend architecture MUST use hexagonal architecture with clear port/adapter separation.

**Rules**:
- The backend (Go) follows hexagonal architecture (also known as ports and adapters)
- Domain logic MUST depend on ports (interfaces), NOT concrete implementations
- Adapters MUST implement ports: driving adapters (inbound, e.g., HTTP handlers) and driven adapters (outbound, e.g., database clients)
- This is NOT dogmatic: pragmatic deviations are allowed, but domain logic MUST remain insulated via interfaces
- The directory structure MUST be explained in [ARCHITECTURE.md](../../ARCHITECTURE.md)
- If directory structure is unclear or misleading, it MUST be clarified with the user and updated in [ARCHITECTURE.md](../../ARCHITECTURE.md)

**Rationale**: Hexagonal architecture enables testability, flexibility, and maintainability by decoupling domain logic from infrastructure concerns.

### VII. Configuration-Driven Design

All runtime configuration MUST use the configuration system owned by the deployable application; ad-hoc configuration is forbidden.

**Rules**:
- The identity broker MUST use the system-wide configuration port in [internal/ports/config.go](internal/ports/config.go).
- A standalone binary MAY use a separate configuration schema and environment prefix only when an accepted ADR documents the boundary and its rationale.
- All configuration settings MUST support files, environment variables, and CLI flags with clear precedence.
- Configuration structures MUST have startup validation in the configuration system that owns the deployable application.
- End-user documentation for feature-specific configuration MUST be added to [docs/configuration.md](docs/configuration.md).
- Feature-specific configuration examples MUST be added to [examples/config/](examples/config/) and referenced from [examples/config/README.md](examples/config/README.md).
- **When configuration parameters of a workload deployed by `charts/agentic-identity-broker/` are added, changed, or removed, the Helm chart MUST be updated**:
  - `values.yaml` MUST add parameters with defaults and `--` documentation comments matching the existing style.
  - ConfigMap/Secret templates under `charts/agentic-identity-broker/templates/` MUST pass the values to the workload.
  - `charts/agentic-identity-broker/README.md` (if present) MUST document parameter types, defaults, and descriptions.
- Parameters owned exclusively by a standalone binary that this chart does not deploy MUST NOT be inserted into the broker ConfigMap or Deployment. Their owning deployment artifact MUST provide them through that binary's documented configuration path.

**Rationale**: A deployable application needs one clear configuration contract. The broker chart is authoritative only for broker workloads it deploys; placing standalone-binary settings in it configures the wrong process and risks invalid startup configuration. Accepted ADRs document the independent configuration and deployment boundaries required for standalone binaries.

### VIII. Test-Driven Development & Automated Testing

Code quality and correctness MUST be ensured through Test-Driven Development (TDD) and automated tests, not manual validation.

**Rules**:
- **Tests MUST be written FIRST and MUST FAIL before implementation begins (red-green-refactor cycle)**
- New features MUST follow TDD: write test → verify test FAILS (red) → implement minimum code to pass (green) → refactor
- **"Starting red" means tests MUST compile AND fail semantically (for the right reasons)**:
  - Tests MUST compile successfully with no compilation errors
  - All expectations and assertions MUST compile and work correctly
  - Tests MUST fail semantically because the functionality under test is missing or incomplete
  - It is ACCEPTABLE (and often necessary) to implement minimal structure to make tests compile:
    - Extend structs with required fields
    - Implement empty methods on classes/interfaces that tests touch
    - Create interface definitions that tests depend on
    - Add minimal type definitions or stubs
  - The test should fail because the method returns wrong/empty values or doesn't implement logic, NOT because the method doesn't exist
  - **Skipping or marking tests as pending is FORBIDDEN in the red phase**: `XIt`, `PIt`,
    `XDescribe`, `PDescribe`, `XContext`, `PContext`, and `Skip()` calls MUST NOT appear in
    test files submitted as "red phase" — all tests MUST run and fail
  - **Tests MUST NOT contain comments marking them as "in the red phase"** (e.g., `// TODO: implement`,
    `// red phase`, `// will pass after implementation`). Tests are written once, turn green naturally
    as implementation progresses, and MUST NOT require cleanup of red-phase annotations later
- Red-green cycles are a working discipline, not a reporting obligation: red or green run output,
  logs, or CI links MUST NOT be required as evidence in task lists, PRs, or reviews. A suite that needs
  infrastructure the development environment lacks, such as containers, MAY skip the local red run;
  its first run MAY be in CI on the pushed commit, even when that commit includes the implementation
- **Skipping tests or checking for "not implemented" errors is NOT TDD**: tests must verify actual functionality, not error handling
- Tests MUST drive design: implementation decisions emerge from test requirements, not vice versa
- Tests MUST change as little as possible during implementation: major test changes indicate poorly derived tests
- Automated tests MUST cover happy paths, error cases, and edge cases
- Test files MUST use the Go standard library testing package or established testing frameworks (testify for assertions only)
- Table-driven tests MUST be used for validation logic and parameterized scenarios
- Bash scripts MUST NOT be used for code correctness validation; they are reserved for infrastructure tasks (CI/CD, deployment, system-level checks)
- Test coverage MUST be verifiable via `go test ./... -cover` for Go packages
- Tests MUST be maintainable, readable, and include clear assertions with meaningful failure messages
- Integration tests MUST test real behavior end-to-end (e.g., actual file I/O, database operations)
- Unit tests MUST isolate functionality via mocking/interfaces where appropriate
- See [task templates](./templates/tasks-template.md) for test organization patterns

**Rationale**: TDD ensures tests are independent verification of requirements, not retrofitted validation.
Tests failing first proves they detect absence of functionality - but failure must be semantic (tests compile
and run but functionality is missing), not syntactic (tests don't compile). Implementing minimal structure
(empty methods, stub types) to make tests compile is acceptable and necessary; this scaffolding allows tests
to compile while still failing semantically. Tests driving design means implementation emerges from requirements,
ensuring code does exactly what's needed. Minimal test changes during implementation proves tests were
well-designed from specs. Automated tests catch regressions early, document expected behavior, enable
refactoring with confidence, and scale better than manual validation. Bash-based validation is fragile
and unmaintainable; it MUST be reserved for infrastructure concerns (e.g., smoke tests in CI/CD) rather
than code correctness.

### IX. Persistence Pattern Consistency & Database Migration Management

All entities requiring persistence MUST follow established patterns, and ALL database schema changes
MUST be managed via migrations with comprehensive testing.

**Rules**:
- New entities requiring persistence MUST follow the PostgreSQL persistence patterns in [docs/STORAGE_EXTENSION_GUIDE.md](../../docs/STORAGE_EXTENSION_GUIDE.md) and [internal/adapters/AGENTS.md](../../internal/adapters/AGENTS.md)
- Storage interfaces MUST use small, focused interfaces following Interface Segregation Principle:
  - Separate repository interface per entity (e.g., `UserRepository`, `ProductRepository`)
  - Lifecycle operations in separate interface (`StorageLifecycle`)
  - Maximum 5-7 methods per repository interface
- Repository interfaces MUST be defined in [internal/ports/storage.go](internal/ports/storage.go)
- Adapters MUST implement all repository interfaces in the PostgreSQL adapter under `internal/adapters/storage/postgres/`
- PostgreSQL adapters MUST use sqlx library (not raw database/sql or ORM)
- All storage errors MUST be wrapped in domain `StorageError` type (never expose adapter-specific errors)
- Storage operations MUST respect configured timeouts (5s read, 10s write defaults)
- Adapter factory pattern MUST be used: return `*Adapter` struct with accessor methods
- Domain services MUST depend on specific repository interfaces, NOT concrete adapters
- All new repositories MUST include:
  - Unit tests for PostgreSQL adapter validation and helper logic where applicable, and focused port fakes in domain/HTTP unit tests
  - Integration tests for PostgreSQL adapter using embedded PostgreSQL via `tests/postgrestest`
  - Table-driven tests for validation logic
- **Database Schema Changes MUST be managed via migrations (not ad-hoc schema edits)**:
  - ALL schema changes MUST be in `/migrations/` directory using go-migrate naming conventions
  - Migration file format: `[NNN]_[description].up.sql` and `[NNN]_[description].down.sql` where NNN is sequential (001, 002, 003...)
  - Example: `004_create_sessions_table.up.sql`, `004_create_sessions_table.down.sql`
  - Migration files MUST include both UP (apply schema change) and DOWN (rollback) operations
  - Each migration MUST be atomic: either fully apply or fully rollback on failure
- **All migrations MUST be tested**:
  - PostgreSQL integration tests MUST verify each migration applies cleanly
  - Integration tests MUST verify rollback functionality (DOWN migrations)
  - Rollback tests MUST verify data integrity: migrations can be applied and rolled back repeatedly
    without data loss or corruption
  - Integration tests MUST run against a real PostgreSQL instance via `tests/postgrestest`
- **All PostgreSQL-backed repositories MUST be tested in integration tests**:
  - Every repository adapter (in `/internal/adapters/storage/postgres/`) MUST have integration tests
  - Integration tests MUST verify persistence behavior against real PostgreSQL
  - Integration tests MUST use the same migrations that production uses
  - Integration tests MUST validate error handling and edge cases (constraints, timeouts, etc.)
- See [004-storage-layer-architecture](adrs/004-storage-layer-architecture.md), [20261204-150000-postgres-only-storage](adrs/20261204-150000-postgres-only-storage.md), and [20261210-160625-embedded-postgres-test-servers](adrs/20261210-160625-embedded-postgres-test-servers.md) for binding architectural decisions

**Rationale**: The 004-persistence-layer feature established comprehensive, battle-tested persistence
patterns following Go best practices (small interfaces, Interface Segregation Principle, hexagonal
architecture). Requiring all entities to follow these patterns ensures consistency, maintainability,
and prevents ad-hoc persistence implementations that violate architectural principles. Database
migrations are a contract with production systems and must be auditable, reversible, and tested.
Using go-migrate naming conventions ensures consistency and prevents merge conflicts. Testing all
migrations and repositories in integration tests validates that schema and persistence layers work
correctly with real PostgreSQL.

**Example**: When adding a `Session` entity that needs persistence, the implementer must:
1. Define `SessionRepository` interface in `internal/ports/storage.go`
2. Create migration files: `004_create_sessions_table.up.sql` and `004_create_sessions_table.down.sql` (increment sequence number)
3. Write integration test to verify migration applies and rolls back cleanly
4. Implement methods in the PostgreSQL adapter (`internal/adapters/storage/postgres/`)
5. Add `Sessions() SessionRepository` accessor to Adapter struct
6. Use sqlx for PostgreSQL queries (not GORM or raw database/sql)
7. Wrap all errors in `domain.StorageError`
8. Write PostgreSQL adapter unit and integration tests following [docs/STORAGE_EXTENSION_GUIDE.md](../../docs/STORAGE_EXTENSION_GUIDE.md) and focused port fakes for domain and HTTP unit tests
9. Verify all repository methods work in integration tests against real PostgreSQL

### X. API-First Development

APIs MUST be designed and documented before implementation begins, and all API changes require
explicit user/stakeholder confirmation. API contracts are treated as commitments that cannot be
changed without confirmation, even to fix bugs.

**Rules**:
- API design MUST occur before implementation: OpenAPI spec created and reviewed with user/stakeholder FIRST
- Implementation MUST follow the confirmed OpenAPI specification exactly
- All API changes (additions, modifications, removals) MUST be confirmed by the user/stakeholder in writing
  before implementation begins
- **API changes for bug fixes are NOT exempt**: even corrections to API behavior require user confirmation
- Rationale: A bug in one system may be relied upon in another system. API changes must be conscious choices,
  not collateral damage
- User confirmation should be documented via PR review comments, issue discussions, or design documents
- Once an API is deployed/released, NEVER change its behavior without a major version bump or creating a new endpoint
- Deprecation warnings MUST be added to OpenAPI docs before removing endpoints
- When user requests API change during implementation, create ADR documenting the change with confirmation reference
- API versioning strategy MUST be documented in [ARCHITECTURE.md](../../ARCHITECTURE.md)

**Rationale**: Designing APIs before implementation ensures that system contracts are stable,
well-thought-out, and user-centric. Requiring user/stakeholder confirmation makes API changes explicit
and prevents accidental breaking changes. Treating API bugs as design issues (requiring confirmation to
change) rather than simple fixes establishes accountability for the API contract and prevents cascading
failures in dependent systems. Systems built on APIs assume behavior is intentional; changing API behavior
without confirmation breaks that trust.

### XI. Design System Compliance & Consistency

All frontend components MUST use the design system; universal patterns MUST be contributed back
to ensure consistency and accessibility without prescribing a specific aesthetic.

**Rules**:
- All frontend components MUST be built using the design system located at `web/src/design-system/`
- Documentation entrypoint is [web/src/design-system/docs/INDEX.md](../web/src/design-system/docs/INDEX.md)
- Before building new components, implementers MUST:
  - Review [DECISION_TREES.md](../web/src/design-system/docs/DECISION_TREES.md) for variant selection guidance
  - Reference [COMPONENT_PAIRING_GUIDE.md](../web/src/design-system/docs/COMPONENT_PAIRING_GUIDE.md) for composition patterns
  - Study [COMMON_MISTAKES.md](../web/src/design-system/docs/COMMON_MISTAKES.md) to avoid anti-patterns
- New application-specific components MUST use design system primitives (Button, Card, Badge, etc.) not custom implementations
- If a component is universally applicable (not app-specific), it MUST be added to the design system in `web/src/design-system/components/`
- All visual decisions (color, type, spacing, radius, motion, theme) MUST be expressed as semantic
  design tokens defined in one place under `web/src/design-system/tokens/`; components MUST NOT
  reference raw palette utilities
- The design system has a single light theme; a dark theme MUST NOT be required. Every component
  story MUST render and pass the accessibility addon in the light theme
- Brand assets (wordmark, mark, favicon, brand typeface) MUST be self-hosted from the repository;
  the frontend MUST NOT load fonts, scripts or images from third-party origins
- The current visual direction is documented in
  `web/src/design-system/docs/DESIGN_PRINCIPLES.md`; changing it requires an ADR
- All design system components MUST follow:
  - WCAG 2.1 AA accessibility standards (4.5:1 text contrast minimum, 3:1 UI component contrast minimum)
  - Semantic HTML with proper ARIA attributes for screen reader support
  - Tailwind CSS v4 with @theme directive for design tokens
  - Class Variance Authority (CVA) for component variants
- Component-specific styling MUST NOT bypass design tokens or introduce custom CSS that breaks visual consistency
- Storybook stories MUST be included for all new design system components with visual regression testing
- Color usage MUST follow semantic tokens defined in [TOKEN_GUIDE.md](../web/src/design-system/docs/TOKEN_GUIDE.md)

**Rationale**: Shared semantic tokens and reusable components keep the frontend consistent without
mandating a particular aesthetic. WCAG 2.1 AA checks and accessible Storybook stories protect
usability in the single supported theme. Self-hosted brand assets avoid third-party dependencies for visual
identity. ADR review makes changes to the documented visual direction explicit, while design-system
reuse prevents fragmented component behavior.

### XII. Dependency Injection & Component Wiring

All service instantiation and dependency wiring MUST occur via the Builder pattern in
[internal/app/builder.go](internal/app/builder.go). HTTP route registration MUST be exclusively
performed by routing functions in [internal/adapters/http/routing/admin.go](internal/adapters/http/routing/admin.go)
and [internal/adapters/http/routing/enduser.go](internal/adapters/http/routing/enduser.go); routing files
MUST NOT instantiate or wire services.

**Rules**:
- All service instantiation MUST use the Builder pattern (`internal/app/builder.go`)
- The Builder receives all dependencies (config, storage, logger, encryption, etc.) via `With*()` methods
- Services MUST be constructed in the `Build()` method respecting dependency ordering and initialization phases
- HTTP route registration MUST use dedicated routing functions: `SetupAdminRoutes()` and `SetupEnduserRoutes()`
- Routing functions MUST receive pre-wired handlers/services via parameter, NEVER instantiate them
- Routing functions MUST be in `internal/adapters/http/routing/` directory with naming convention `Setup*Routes()`
- Routing functions MUST only register routes and middleware, NOT create instances or perform wiring
- Services MUST be passed to routing functions as part of handler structs (e.g., `app.AdminHandlers`, `app.EnduserHandlers`)
- If a handler needs a service, it MUST be injected via the App builder, not created in routing or handlers
- All adapters (handlers, middleware, services) MUST depend on ports (interfaces), not concrete implementations
- Configuration passed to routing functions MUST be read-only; routing functions MUST NOT modify application state
- Routing functions MUST follow the pattern: receive router and pre-wired dependencies, register routes, return nothing

**Rationale**: Separating construction (Builder) from routing (dedicated routing functions) maintains
clean architectural boundaries, enables testability through dependency injection, prevents circular
dependencies, and makes the dependency graph explicit and auditable. The Builder pattern centralizes
wiring logic, making it easy to understand initialization order and dependencies at a glance. Routing
functions remain thin, focused solely on route registration, which prevents accidental coupling to
internal implementation details. This pattern follows hexagonal architecture principles (Principle VI):
domain logic (Builder) is isolated from infrastructure concerns (routing), and dependencies flow from
configuration/infrastructure toward domain logic, not vice versa. Establishing explicit rules prevents
architectural drift and ensures consistency across all HTTP route registration.

**Example**: When adding a new OAuth2 handler, the implementer must:
1. Create the handler in `internal/adapters/http/handlers/**/**`
2. Add the handler field to `app.EnduserHandlers` or the `app.AdminHandlers` struct
3. Instantiate the handler in `app.Builder.Build()` method with all necessary dependencies
4. Pass the pre-wired handler to `SetupEnduserRoutes()` or `SetupAdminRoutes()` as part of the handlers struct
5. Register routes in `SetupEnduserRoutes()` or `SetupAdminRoutes()` using the passed handler, WITHOUT creating new instances

### XIII. End-to-End Acceptance Testing & Spec Traceability

All features MUST have comprehensive end-to-end (E2E) acceptance tests where each scenario in spec.md
maps 1:1 to a test scenario in `tests/e2e/`. E2E tests MUST be written BEFORE implementation starts,
change minimally during implementation, and follow red-green development.

**Rules**:
- **Every acceptance scenario in `specs/[prefix-feature-name]/spec.md` MUST have a corresponding E2E test in `tests/e2e/`**
- E2E tests MUST be written BEFORE implementation begins (acceptance-test-driven development)
- **E2E tests MUST compile AND fail semantically initially (red phase)**. A container-backed suite
  without a local runtime MAY skip the local red run and first run in CI, as in Principle VIII:
  - E2E tests MUST compile successfully with no compilation errors
  - All test expectations and assertions MUST compile and work correctly
  - **"Failing semantically" requires detailed, realistic expectations—not placeholder assertions**:
    - Assertions MUST target actual system output (HTTP status codes, response bodies, rendered UI
      elements, page content) using concrete values (e.g.,
      `Expect(resp.StatusCode).To(Equal(200))`,
      `Expect(page.Locator(".consent-approve-btn")).To(BeVisible())`,
      `Expect(body).To(ContainSubstring("repo"))`)
    - Writing trivial always-fail placeholders (e.g., `Expect(true).To(BeFalse())`,
      `Expect(nil).NotTo(BeNil())`) does NOT constitute semantic failure — the failure MUST
      come from realistic assertions against the feature's actual expected behavior
    - Every `It()` block MUST contain at least one assertion that directly verifies the
      acceptance criterion described by that test scenario
  - **Skipping or marking tests as pending is FORBIDDEN**: `XIt`, `PIt`, `XDescribe`, `PDescribe`,
    `XContext`, `PContext`, and `Skip()` calls MUST NOT appear in E2E test files — all tests MUST
    run
  - **Tests MUST NOT contain comments marking them as "in the red phase"**: do not add annotations
    like `// TODO: implement`, `// red phase`, or `// will pass after implementation`. Tests are
    written once and turn green naturally without being touched again — red-phase comments create
    cleanup debt and are never reliably removed
  - E2E tests MUST fail semantically because the feature under test is missing or incomplete,
    not because of compilation errors or vacuous assertions
  - It is ACCEPTABLE to implement minimal structure to make E2E tests compile (empty handlers,
    stub routes, minimal types)
- E2E tests MUST change minimally during implementation: major changes indicate tests were derived from implementation, not specs
- E2E tests turn GREEN when implementation satisfies acceptance criteria (green phase)
- E2E tests MUST use Ginkgo/Gomega BDD framework following patterns in [tests/e2e/README.md](../../tests/e2e/README.md)
- Each `It()` block MUST map to exactly ONE acceptance scenario from spec.md
- Test organization MUST use hierarchical structure: `Describe` (feature) → `Context` (preconditions) → `It` (scenario)
- E2E tests MUST verify complete system integration via real HTTP server, production app initialization, and full request/response cycles
- E2E tests MUST use production bootstrap code (app.Builder, HTTP server, routing) via test wrappers in `tests/e2e/bootstrap/`
- Test data MUST use fixtures from `tests/e2e/fixtures/` (agents, grants, principals, config) NOT hardcoded values
- E2E tests MUST follow Given/When/Then structure mapping to BeforeEach (setup) / action / assertions
- Test file naming convention: `tests/e2e/[feature]_test.go` (e.g., `oauth2_authorize_test.go`)
- Each test file MUST include comment references to spec scenarios: `// Scenario X.Y from specs/[prefix-feature]/spec.md`
- E2E tests MUST be independent and isolated: fresh server and storage for each test via BeforeEach/AfterEach
- Common E2E test utilities (matchers, helpers, mock servers) MUST be in `tests/e2e/matchers/` and `tests/e2e/helpers/`
- E2E tests MUST NOT depend on test execution order or shared state between tests
- **Frontend UI changes MUST have Playwright E2E tests in `tests/e2e/frontend/`**: When any feature
  includes changes to the React consent UI, Playwright E2E tests MUST be added or amended in
  `tests/e2e/frontend/` using the existing Playwright harness and page objects in `tests/e2e/pages/`
- **Frontend Playwright E2E tests MUST capture screenshots**: For each meaningful UI state exercised
  by a frontend test, a screenshot MUST be saved to `tests/e2e/screenshots/` using descriptive
  filenames that document the UI state (e.g., `consent_page_with_github_scopes.png`,
  `revoke_dialog_open.png`). Screenshots serve as visual documentation and regression baselines
- See [tests/e2e/README.md](../../tests/e2e/README.md) for comprehensive E2E testing patterns, examples, and anti-patterns

**Rationale**: E2E tests validate complete system integration against user-facing acceptance criteria.
Requiring 1:1 mapping between spec scenarios and E2E tests ensures complete coverage, enables traceability
from requirements to validation, and establishes acceptance tests as the definition of "done". Writing E2E
tests before implementation (red-green development) ensures tests are independent verification of requirements,
not retrofitted validation. E2E tests must fail semantically — meaning detailed, realistic expectations are
written and those expectations fail because the feature is absent — not because of trivial always-fail
assertions or compilation errors. This distinction prevents agents from writing placeholder tests that
technically "fail" but provide no verification of actual behavior. Implementing minimal structure (empty
handlers, stub routes) to make E2E tests compile is acceptable and necessary. Frontend Playwright tests in
`tests/e2e/frontend/` extend this discipline to the React UI layer, using the existing harness and page
objects so tests can be written consistently. Screenshots in `tests/e2e/screenshots/` provide visual
documentation of UI states, making regressions immediately visible during review. Together, backend E2E
(Ginkgo/Gomega) and frontend E2E (Playwright) provide defense in depth covering the full stack.

**Example**: When implementing OAuth2 authorization endpoint:
1. Read acceptance scenarios from `specs/009-oauth2-auth-server/spec.md` (User Story 1)
2. Create `tests/e2e/oauth2_authorize_test.go` with one `It()` block per scenario
3. Implement minimal structure so E2E tests compile (empty handler stubs, basic routes)
4. Verify E2E tests compile AND fail semantically: assertions like `Expect(resp.StatusCode).To(Equal(302))`
   must be present and must fail (not placeholder `Expect(true).To(BeFalse())`)
5. Implement authorization endpoint incrementally
6. E2E tests turn GREEN as each scenario is satisfied
7. Minimal test changes during implementation (fixture adjustments only, not test logic)
8. Final E2E test file provides executable documentation of OAuth2 authorization behavior

**Frontend Example**: When adding a new consent UI button:
1. Add/amend test in `tests/e2e/frontend/consent_flow_test.go` using existing page objects
2. Assert concrete element visibility: `Expect(consentPage.ApproveButton()).To(BeVisible())`
3. Capture screenshot: `consentPage.Screenshot("consent_page_approve_button_visible.png")`
4. Verify test fails before button is implemented (semantic red phase)
5. Implement button, verify test turns green

### XIV. Specification by Example & Reviewable Journeys

Feature specifications MUST make intended behavior reviewable through concrete examples, not only
abstract requirements or Given/When/Then acceptance scenarios.

**Rules**:
- Every new or amended `specs/<feature>/spec.md` MUST include at least one chronological,
  end-to-end example user journey for each distinct user-facing flow. Show the actors, initial
  state, actions, and observable outcomes with consistent, representative sample values. Link
  each journey to its Given/When/Then acceptance scenarios; examples MUST NOT replace those
  scenarios or the 1:1 E2E test mapping required by Principle XIII.
- Where configuration affects the journey, the spec MUST include a minimal example configuration
  snippet with the relevant real key names and sample values, and show its effect on the outcome.
- Where HTTP interactions occur, the spec MUST show relevant RFC-style request and response pairs:
  method and target, applicable headers and request body, response status, applicable headers
  and response body. Parameters MAY be abbreviated with `...` only where their values are clear
  from context and immaterial to the behavior; security-critical inputs and observable outcomes
  MUST remain explicit. Examples MUST agree with the applicable OpenAPI contract.
- For UI changes, the spec MUST include an ordered wireframe sequence generated with
  [Wireloom](https://github.com/StardockCorp/Wireloom). Authors MUST follow its
  [agent authoring guide](https://github.com/StardockCorp/Wireloom/blob/main/AGENTS.md),
  retain editable `wireloom` source and rendered SVGs for review, label meaningful before/after
  states, and identify the user action connecting each state.
- When an example outputs a JWT, the spec MUST display its decoded claims alongside a synthetic
  token marker. Show the issuer, subject, audience, expiration, and behavior-driving claims
  where applicable, so a reviewer can assess the resulting authorization. Examples MUST NOT
  contain real tokens, credentials, or other secrets.

**Rationale**: Concrete journeys let reviewers follow a feature from its setup through actual
interactions and visible results. They expose gaps between requirements, API contracts, UI
states, and security claims before implementation without replacing testable acceptance scenarios.

### XV. Binding Coding Standards

The coding standards in [coding-standards/](../../coding-standards/) are BINDING for all code
within each standard's declared scope.

**Rules**:
- Every Markdown document in `coding-standards/` is a binding coding standard. The current
  standards are:
  - [LOGGING.md](../../coding-standards/LOGGING.md): structured log records
  - [OPENTELEMETRY.md](../../coding-standards/OPENTELEMETRY.md): OpenTelemetry traces and metrics
- Each standard MUST declare its scope and the binding sources it derives from. A standard binds
  only code within its declared scope.
- Imperative rules in a standard ("Use", "Do not", "must") carry MUST and MUST NOT force. Its
  review checklist is a set of mandatory conditions, not suggestions.
- Before adding or changing code within a standard's scope, implementers MUST read that standard.
- Every construct that a change adds or modifies within a standard's scope (for example, a log
  call, span, span attribute, or metric instrument) MUST follow every applicable rule of that
  standard and MUST satisfy its review checklist.
- Tests, contracts, and registry entries that a standard requires for the changed code are part
  of the change's required work. Examples: assertions that credentials are absent from logs and
  spans, assertions on a new metric's attribute set, and an observability contract entry for each
  new instrument.
- A change is not required to bring unmodified pre-existing code into compliance. Non-compliance
  found outside the change is an out-of-scope finding, handled under
  [Feature Scope & Deferred Findings](#feature-scope--deferred-findings).
- This constitution and Accepted ADRs take precedence over a coding standard. A standard MUST NOT
  contradict them. When a conflict is found, implementers MUST STOP and escalate. Before code that
  depends on the conflicting rule merges, the conflict MUST be resolved by correcting the standard
  or by an accepted superseding ADR (Principle II).
- Code MUST NOT deviate from a standard through a per-call-site exception, an inline
  justification, or a linter suppression. A required deviation MUST be made by amending the
  standard, in the same PR or an earlier one, with a scoped rule or exception and its rationale.
- Automated checks that enforce a standard MUST NOT be disabled, narrowed, or suppressed unless
  the standard is amended to document the change. Examples of such checks are the `forbidigo`
  rule in `.golangci.yml` and `TestLoggedPrincipalsAreTyped`. LOGGING.md section 7 documents the
  CodeQL `go/log-injection` exclusion this way.
- A coding standard MAY be amended in place by a PR; it does not need a superseding document.
  The PR description MUST state each change to the standard and its rationale. Code changed in
  that PR MUST follow the amended standard.
- When a standard requires a registry entry before use, such as a span attribute namespace in
  OPENTELEMETRY.md section 4.1, the PR that first uses the entry MUST add it.
- When a standard defines a rename as a breaking change (event identifiers, span names, metric
  names), the rename MUST follow that standard's changelog and compatibility rules.
- A new standard becomes binding when it merges into `coding-standards/`. It MUST declare its scope
  and related binding sources, include a review checklist, and be listed in the Coding Standards
  index of the root [AGENTS.md](../../AGENTS.md).

**Rationale**: Logs, traces, and metrics leave the broker's trust boundary and are retained by
external systems. One unsafe call site can leak a credential or a principal. Controls such as the
central principal policy protect data only if every call site uses them. The coding standards
specify how Principles I, VII, and XII apply to everyday code. If they are advisory, deadline
pressure erodes them. Binding force makes them enforceable in review. In-place amendment keeps
them current. Limiting compliance to changed code keeps feature scope intact.

**Example**: When a change adds a log record for a failed session refresh, the implementer must:
1. Read [LOGGING.md](../../coding-standards/LOGGING.md) before writing the call
2. Use `WarnContext` with the request `ctx`, a constant lowercase message, and an `event`
   attribute such as `session.oauth2.refresh_failed`
3. Log typed failure metadata, not the wrapped cause, because this is a credential boundary
4. Log the owner as `id.Principal` under the reserved `principal` key
5. Add a test that injects a buffer logger through the production constructor and asserts that
   the refresh token under test is absent from the output

## Development Requirements

### Feature Scope & Deferred Findings

Feature planning, tasks, implementation, and review MUST stay within the approved feature scope.
Work is in scope only when required by the feature's specification or acceptance scenarios, or
necessary to make the affected path functional, secure, and compliant with this constitution and
accepted ADRs. Required tests, integration, documentation, and deployment changes are in scope.

**Rules**:
- Each planned task MUST be traceable to an approved requirement, acceptance scenario, or binding
  constraint applicable to the feature. Planners and implementers MUST NOT add improvements merely
  because they are useful independently of the feature.
- Unrelated refactoring, code-smell fixes, speculative security hardening, telemetry cleanup, and
  Helm chart enhancements MUST NOT be bundled into a feature, even when discovered during its work.
- If a finding prevents safe or compliant delivery of the affected feature path, the minimum
  necessary correction MUST be made as part of the feature. If that cannot be done while meeting
  binding security or architectural rules, implementation MUST STOP and the conflict MUST be
  escalated; scope discipline MUST NOT be used to waive those rules.
- For actionable findings outside the feature's required work, including suspected security
  issues, refactoring opportunities, code smells, inconsistencies, and violations of accepted
  ADRs or prior specifications, implementers MUST describe the finding and ask the user whether
  to file a GitHub issue. They MUST NOT implement the unrelated change or create an issue without
  the user's affirmative decision. If affirmed, they MUST create the issue and record its link
  as future work in the feature's planning or implementation record, not as an implementation
  task for this feature.
- Expanding the approved feature scope requires explicit user approval and a corresponding
  specification and task update before implementation; it cannot override binding controls.

**Rationale**: Separating necessary work from independently worthwhile improvements prevents
feature drift and keeps reviews tied to approved outcomes. User-approved issues preserve
unrelated findings without silently enlarging the feature.

### Compliance Checklist

**PRECONDITIONS (must complete BEFORE implementation begins)**:

- [ ] Every planned task traces to the approved feature scope or an applicable binding constraint
- [ ] Domain model designed: all entities, aggregates, and value objects identified and documented
- [ ] Domain concepts added to [ARCHITECTURE.md](../../ARCHITECTURE.md) Glossary section
- [ ] Configuration requirements designed: example YAML snippets showing all new config options
- [ ] Configuration examples committed to [examples/config/](examples/config/) for reference
- [ ] **Helm deployment contract updated when configuration parameters of a chart-managed workload change; otherwise the standalone deployment owner and its accepted ADR boundary are documented (Principle VII)**
- [ ] APIs designed and documented in OpenAPI format (confirm with user/stakeholder per Principle X)
- [ ] Database schema designed (migration files and SQL documented, or confirm no DB changes)
- [ ] Frontend components designed: review [web/src/design-system/docs/INDEX.md](../web/src/design-system/docs/INDEX.md) and ensure design system can be used
- [ ] Universal components identified: plan to add them to design system in `web/src/design-system/components/` (if applicable)
- [ ] [IF TELEMETRY] New log events, spans, and metric instruments identified per the applicable
      standards in `coding-standards/`. Each new instrument is listed in the feature's
      `contracts/observability.md` (Principle XV)
- [ ] Spec contains linked example user journeys alongside Given/When/Then scenarios, with
      applicable configuration, HTTP exchanges, Wireloom UI sequences, and visible JWT claims
      (Principle XIV)
- [ ] **E2E acceptance tests written in `tests/e2e/` for all spec scenarios (Principle XIII)**
- [ ] **E2E tests have detailed realistic expectations, not placeholder assertions (Principle XIII)**
- [ ] **[IF FRONTEND] Playwright E2E tests added/amended in `tests/e2e/frontend/` for all UI changes (Principle XIII)**
- [ ] **[IF FRONTEND] Screenshots captured to `tests/e2e/screenshots/` for each UI state under test (Principle XIII)**

**Implementation Phase**:

- [ ] Unrelated findings are excluded from implementation; approved GitHub issues are linked as future work only
- [ ] Security controls are enabled by default and fail closed
- [ ] [ARCHITECTURE.md](../../ARCHITECTURE.md) reflects architectural changes (if any)
- [ ] Major decisions recorded in [adrs/](adrs/) with `YYYYMMDD-HHMMSS-` timestamp file names
- [ ] Code follows accepted ADRs already merged into main and final accepted ADRs introduced
      in this PR (especially ADR 004 for persistence)
- [ ] APIs implemented exactly as documented in OpenAPI specification
- [ ] End-user API documentation in [docs/api/](docs/api/) with examples (if applicable)
- [ ] Configuration implementation uses the configuration system owned by its deployable application; a standalone configuration path requires an accepted ADR
- [ ] **Helm chart updated for configuration changes to chart-managed workloads, or the standalone deployment boundary verified and documented (Principle VII)**
- [ ] Domain logic uses ports (interfaces) and adapters are separated
- [ ] No custom cryptography; security features use vetted libraries
- [ ] Structured logging present for security-critical operations, following
      `coding-standards/LOGGING.md` (Principles I, XV)
- [ ] Added or modified code follows every applicable standard in `coding-standards/` and
      satisfies its review checklist (Principle XV)
- [ ] Tests, contracts, and registry entries required by the applicable coding standards are
      present (Principle XV)
- [ ] No automated standard check is disabled or suppressed. Each deviation is covered by a scoped
      rule or exception in an amendment to the standard, with rationale (Principle XV)
- [ ] **Unit tests drive design: implementation emerges from test requirements (Principle VIII)**
- [ ] **Unit tests change minimally during implementation (Principle VIII)**
- [ ] Automated tests included (unit, integration, or both) with meaningful coverage
- [ ] No Bash scripts used for code correctness validation (only infrastructure tasks)
- [ ] New persistence entities follow the PostgreSQL persistence patterns in `docs/STORAGE_EXTENSION_GUIDE.md` (if applicable)
- [ ] All database schema changes in `/migrations/` with go-migrate naming conventions
- [ ] Migrations tested: verified apply cleanly, rollback works, can repeat without data loss
- [ ] All PostgreSQL-backed repositories tested in integration tests
- [ ] Frontend components use design system primitives and semantic tokens (if applicable)
- [ ] Universal components added to design system with Storybook stories (if applicable)
- [ ] No custom CSS bypassing design tokens or introducing inconsistent styling
- [ ] WCAG 2.1 AA accessibility verified: 4.5:1 text contrast, 3:1 UI component contrast (if applicable)
- [ ] All service instantiation uses Builder pattern in `internal/app/builder.go` (Principle XII)
- [ ] HTTP routes registered via `SetupAdminRoutes()` and `SetupEnduserRoutes()` functions (Principle XII)
- [ ] Routing functions receive pre-wired dependencies, do NOT instantiate services (Principle XII)
- [ ] All handlers and services depend on ports (interfaces), not concrete implementations (Principle XII)
- [ ] **E2E tests turn GREEN as implementation satisfies acceptance criteria (green phase - Principle XIII)**
- [ ] **E2E tests changed minimally during implementation (Principle XIII)**
- [ ] **All spec scenarios have passing E2E tests in `tests/e2e/` (Principle XIII)**
- [ ] **[IF FRONTEND] Playwright E2E tests in `tests/e2e/frontend/` pass and screenshots saved to
      `tests/e2e/screenshots/` (Principle XIII)**

### When Constraints Cannot Be Met

If Principle II requires deviation from an Accepted ADR whose introducing branch has already
merged into main:

1. STOP implementation immediately
2. Document why the accepted ADR pattern cannot be followed
3. Write a new ADR with status "Accepted" that describes the alternative approach and its
   rationale; its PR is the proposal
4. Mark the new ADR as superseding the previous ADR; do NOT amend the main-merged ADR in place
5. Do NOT implement the deviation without a superseding ADR, which MAY be introduced in the
   same PR as the authorized change; merging that PR accepts both

If Principle III (Library-First Security) cannot be satisfied:

1. STOP implementation immediately
2. Document the specific security requirement and why existing libraries are insufficient
3. Escalate to project maintainers for guidance
4. Do NOT proceed with custom cryptographic code without explicit approval

If Principle IV (API Documentation & OpenAPI Transparency) cannot be satisfied:

1. STOP implementation immediately
2. Document why API cannot be documented in OpenAPI or why user confirmation cannot be obtained
3. Escalate to project maintainers for guidance
4. Do NOT implement undocumented or unconfirmed APIs

If Principle VII (Configuration-Driven Design) cannot be satisfied:

1. STOP implementation immediately
2. Document the specific configuration requirement and why the unified system is insufficient
3. Escalate to project maintainers for guidance
4. Do NOT implement custom configuration without explicit approval

If Principle VIII (TDD & Automated Testing) cannot be satisfied:

1. Document the specific reason why TDD or automated testing is not feasible
2. Propose alternative validation approach (e.g., infrastructure-level testing)
3. Escalate to project maintainers for exception approval
4. Do NOT skip test-first development or use Bash scripts for code correctness validation without explicit justification

If Principle IX (Persistence Pattern Consistency & Database Migration Management) cannot be satisfied:

1. STOP implementation immediately
2. Document why the PostgreSQL persistence patterns or migration management cannot be followed
3. Propose alternative approach with technical justification
4. Create an ADR documenting the exception and rationale
5. Do NOT implement non-standard persistence patterns or schema changes without an accepted ADR

If Principle X (API-First Development) requires deviation:

1. STOP implementation immediately
2. Document why API cannot be designed before implementation or why confirmation cannot be obtained
3. Escalate to project maintainers for guidance
4. Do NOT implement APIs without design confirmation

If Principle XI (Design System Compliance & Consistency) cannot be satisfied:

1. STOP implementation immediately
2. Document why design system components cannot be used or why universal patterns cannot be contributed
3. Propose alternative approach with technical justification
4. Escalate to project maintainers for exception approval
5. Do NOT implement frontend components that bypass design system without explicit approval

If Principle XII (Dependency Injection & Component Wiring) cannot be satisfied:

1. STOP implementation immediately
2. Document why Builder pattern cannot be used or why routing functions cannot be thin adapters
3. Propose alternative DI approach with technical justification (e.g., service locator, factory pattern)
4. Create an ADR documenting the exception and alternative pattern
5. Do NOT implement service instantiation in routing functions or bypass Builder pattern without an accepted ADR

If Principle XIII (End-to-End Acceptance Testing & Spec Traceability) cannot be satisfied:

1. STOP implementation immediately
2. Document why E2E tests cannot be written for spec scenarios or why 1:1 mapping is not feasible
3. Propose alternative acceptance testing approach with technical justification
4. Escalate to project maintainers for exception approval
5. Do NOT implement features without E2E acceptance tests mapped to spec scenarios without explicit approval

If Principle XV (Binding Coding Standards) cannot be satisfied:

1. STOP implementation of the non-compliant code
2. Document the rule that cannot be followed and why
3. If the conflict is with this constitution or an Accepted ADR, escalate per Principle II.
   Otherwise, propose an amendment to the standard: a scoped rule or exception with rationale
4. Do NOT merge non-compliant code unless the standard is amended in the same PR or an earlier one

## Governance

### Amendment Procedure

1. Propose amendment via PR to [.specify/memory/constitution.md](.specify/memory/constitution.md)
2. Include rationale, impacted templates, and migration plan
3. Increment CONSTITUTION_VERSION per semantic versioning rules
4. Prepare or update a temporary Sync Impact Report describing the amendment for review; remove it before committing the amended constitution.
5. Propagate changes to dependent templates and documentation

### Versioning Policy

- **MAJOR**: Backward incompatible governance/principle removals or redefinitions
- **MINOR**: New principle/section added or materially expanded guidance
- **PATCH**: Clarifications, wording, typo fixes, non-semantic refinements

### Compliance Review

- All PRs MUST verify compliance with this constitution
- Reviewers MUST challenge complexity and request justification when principles are violated
- Reviewers MUST verify that changed work is required by the approved feature or an applicable
  binding constraint, and that unrelated findings are tracked only with user-approved issue links
- Reviewers MUST verify that code follows ADRs already merged into main and the final
  versions of ADRs introduced in the PR; deviations from main-merged ADRs MUST have a
  superseding ADR (Principle II)
- Reviewers MUST reject an ADR whose status is "Proposed" or another pre-acceptance state;
  approving the PR is the decision on its ADRs, and merging it accepts them (Principle II)
- Reviewers MUST verify persistence implementations follow the PostgreSQL persistence patterns in `docs/STORAGE_EXTENSION_GUIDE.md` (Principle IX)
- Reviewers MUST verify database migrations use go-migrate naming and are tested (Principle IX)
- Reviewers MUST verify API changes have user confirmation (Principle X)
- Reviewers MUST verify frontend components use design system and universal patterns are contributed (Principle XI)
- Reviewers MUST verify WCAG 2.1 AA accessibility compliance for frontend components (Principle XI)
- Reviewers MUST verify dependency injection uses Builder pattern and routing functions are thin (Principle XII)
- Reviewers MUST verify tests contain detailed expectations, not placeholder assertions, skips, or
  pending markers; reviewers MUST NOT require recorded red-run evidence (Principle VIII)
- Reviewers MUST follow the spec's example journeys and verify that applicable configuration,
  HTTP exchanges, Wireloom UI states, and output JWT claims match requirements and contracts
  without exposing real secrets (Principle XIV)
- Reviewers MUST verify that added or modified code follows each applicable standard in
  `coding-standards/` and satisfies its review checklist. Reviewers MUST also verify that the
  tests the standard requires exist and that each deviation is covered by a scoped rule or
  exception in an amendment to the standard, with rationale (Principle XV)
- Reviewers MUST verify E2E tests exist for all spec scenarios and changed minimally during implementation (Principle XIII)
- Reviewers MUST verify E2E tests contain detailed expectations, not trivial always-fail
  placeholders; reviewers MUST NOT require recorded red-run evidence (Principle XIII)
- Reviewers MUST verify Helm updates for chart-managed workload configuration, or the accepted ADR and documented standalone deployment boundary for separately deployed binaries (Principle VII)
- Reviewers MUST verify frontend UI changes have Playwright E2E tests in `tests/e2e/frontend/` and
  screenshots in `tests/e2e/screenshots/` (Principle XIII)
- Template files in [.specify/templates/](.specify/templates/) provide execution workflows that enforce these principles

### Task List Requirements

Every feature's `tasks.md` file MUST include these mandatory sections from [tasks-template.md](.specify/templates/tasks-template.md):

**MANDATORY SECTIONS** (cannot be omitted):
1. **Phase 2: Design Preconditions** - Constitution PRECONDITIONS implementation
   - Phase 2a: Domain Model & Glossary (Principles II, V)
   - Phase 2b: Configuration Design (Principle VII) — includes a Helm task for chart-managed workloads or standalone deployment-boundary verification
   - Phase 2c: API Design (Principles IV, X)
   - Phase 2d: Database Design (Principle IX)
   - Phase 2e: Frontend/Design System Review (Principle XI, if applicable)
   - Phase 2f: E2E Acceptance Test Design (Principles XIII, XIV) — includes review of concrete
     spec journeys and frontend Playwright tasks if UI changes
   - Phase 2g: Observability Design (Principle XV, if the feature adds or changes log events,
     spans, or metric instruments) — includes the observability contract for new instruments

2. **Phase N: Constitution Compliance Verification** - Constitution Implementation Phase checklist
   - Design Phase Verification tasks
   - Implementation Phase Verification tasks grouped by principle
   - All verification tasks with explicit principle references

**OPTIONAL PHASES** (include when applicable — omit when not needed):
- **Phase 0: Pre-implementation Refactoring** — include only when the approved feature requires
  significant changes to existing code (rename, restructure, extract interfaces, split files).
  MUST be committed separately from feature work: its own commit(s) with no behavior change,
  ahead of the feature commits in the same PR. A separate PR is not required. All existing tests
  MUST pass afterward.
- **Phase 2.7: Entity Boilerplate** — include when the feature introduces new domain entities
  requiring new ports, storage adapters, and HTTP handlers. Creates empty-but-compiling CRUD
  scaffolding (handlers returning 501, empty repository methods) as a separate PR before business
  logic. Enables focused, incremental code review: structural scaffold PR → business logic PRs.

**CUSTOMIZABLE SECTIONS** (adapt to feature):
- Phase 1: Setup (project-specific initialization)
- Phase 2.5: Foundational Infrastructure (feature-specific foundation)
- Phase 3+: User Stories (based on spec.md user stories)
- Feature-specific finishing work required for approved acceptance criteria (if applicable)

**Enforcement**:
- AI agents generating tasks.md MUST retain Phase 2 and Phase N sections verbatim (adapting only task descriptions to the specific feature)
- The tasks-template.md uses 🔒 emoji and [MANDATORY] markers to clearly distinguish mandatory from customizable sections
- Omitting mandatory sections violates this constitution and blocks feature completion
- Tasks MUST NOT include unrelated remediation or optional improvements; user-approved issue
  links MAY be recorded as future work, not as tasks for the current feature

**Version**: 5.2.1 | **Ratified**: 2025-12-14 | **Last Amended**: 2026-12-10
