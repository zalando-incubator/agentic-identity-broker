# Contributing to Agentic Identity Broker

Thank you for contributing! This document provides guidelines for maintaining our governance principles and code quality standards.

## Quick Start

Install Go for [go.mod](go.mod), Node.js for [web/package.json](web/package.json), npm, and `just`.
The [justfile](justfile) defines the recipes in this guide and installs the test tools.
The frontend uses TypeScript 6.0.3 or a compatible 6.0.x release. Keep upgrades within
the `typescript-eslint` peer range; TypeScript 7 is not yet supported. TypeScript
path aliases use explicit `./src/` targets without the deprecated `baseUrl` option.
PostgreSQL-backed tests start embedded PostgreSQL and need no Docker. `just postgres-prefetch` downloads it once into the local cache, and the test recipes run it first.
When you run tests as `root`, set `TEST_POSTGRES_RUN_AS` to a non-root account name. See the [storage integration guide](tests/integration/storage/README.md).
The agentgateway and AWS emulator tests also need Docker.

1. Clone the repository:
   ```bash
   git clone https://github.com/zalando-incubator/agentic-identity-broker.git
   cd agentic-identity-broker
   ```
2. Install dependencies and tools:
   ```bash
   just deps
   just install-tools
   just web-install
   ```
3. Select the feature specification before implementation. Use the workflow in [Specification-Driven Development](#specification-driven-development).
4. Start the full local stack (PostgreSQL, migrations, broker, frontend, and mock providers) with persistent keys in `.env.compose`:
   ```bash
   just compose-up-detached
   ```
   To run the broker natively instead, start a local PostgreSQL container, apply migrations, and save development keys once in a private `.env.local` file (reuse the same file for as long as the database retains encrypted rows):
   ```bash
   docker run -d --name aib-local-postgres -p 5432:5432 \
     -e POSTGRES_USER=broker -e POSTGRES_PASSWORD=broker -e POSTGRES_DB=broker \
     "$(just postgres-image)"
   docker build -f build/docker/Dockerfile.migrate -t aib-migrate:local .
   docker run --rm --network host aib-migrate:local \
     -path /app/migrations -database "postgres://broker:broker@localhost:5432/broker?sslmode=disable" up
   (
     umask 077
     if [ ! -f .env.local ]; then
       cat > .env.local <<EOF
   IDENTITY_BROKER_STORAGE_POSTGRES_URL=postgres://broker:broker@localhost:5432/broker?sslmode=disable
   IDENTITY_BROKER_JWE_SIGNING_KEY=$(./scripts/generate-jwe-key.sh)
   IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY=$(./scripts/generate-jwe-key.sh)
   EOF
     fi
   )
   set -a && source .env.local && set +a
   just run
   ```
5. Start Vite in another terminal when running the broker natively:
   ```bash
   just web-dev
   ```

The [run recipe](justfile) builds and executes the broker binary using your exported PostgreSQL URL and keys.
The root [config.yaml](config.yaml) selects local development configuration and an upstream OAuth2 server on port 9001.
Vite requests port 3000 and proxies backend namespaces to port 8000 through [vite.config.ts](web/vite.config.ts).
OAuth2 journeys also need the configured providers. The [Compose guide](docs/docker-compose-setup.md) describes the multi-service environment.
This configuration trusts a proxy header and permits local HTTP providers. It is not a production deployment.
If you later switch to `just compose-up*` in the same shell, unset `IDENTITY_BROKER_JWE_SIGNING_KEY` and `IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY` first so they do not conflict with `.env.compose`.

For hot reload with Air, source the same `.env.local` file before running `just dev`:

```bash
set -a && source .env.local && set +a
just dev
```
The [Air configuration](.air.toml) runs [start-broker.sh](scripts/start-broker.sh), which also attempts to seed development data.
Do not run `just run` and `just dev` on the same ports.

## Governance Principles

All contributions must comply with our specification-driven development approach:

- **API-First**: Document all public APIs in OpenAPI and get user confirmation before implementation
- **Security-First**: Security controls enabled by default, never optional
- **Architecture**: Follow hexagonal architecture patterns and ADRs
- **Domain-Driven Design**: Clear ubiquitous language and domain isolation
- **Design System**: Frontend components use `/web/src/design-system/`
- **Database**: Schema changes use go-migrate naming conventions

Read the current [constitution](.specify/memory/constitution.md) for binding rules and its version history.
The [ADR index](ARCHITECTURE.md#10-architecture-decision-records-adrs) identifies decisions by full filename, status, and partial supersession.
ADRs are never "Proposed": give a new ADR the status "Accepted". The pull request that adds it is the proposal, and merging it accepts the ADR.

## Before Committing

Run the gates defined in the [justfile](justfile):
```bash
just check    # Non-mutating format, vet, and lint checks
just verify   # Security scanning plus test, integration, and E2E checks
```

`just check` does not change source files. Use `just fmt` to apply Go formatting fixes.
`just security` runs the focused gosec, govulncheck, and OSV-Scanner scans.
`just verify` includes static checks, security scans, Go and frontend tests, CDK and mock tests, both integration layers, and all E2E suites.

CI selects Go from `go.mod`. `just fmt` and `just fmt-check` use that toolchain's
`gofmt`, not a separate formatter found on `PATH`; `go vet` also ships with Go.
The pre-commit hook delegates formatting validation to `just fmt-check`.

Development tool versions are pinned in `justfile`. Keep the Ginkgo CLI pins in the
workflows and `justfile` aligned with the library version in `go.mod`.
`just install-tools` rebuilds golangci-lint with the repository-selected Go toolchain,
replacing cached binaries even when they have the correct release version.
Put the Go tool installation directory (`GOBIN`, or `$(go env GOPATH)/bin` by default) first on `PATH`.
`just lint` builds `bin/golangci-lint-custom` from `.custom-gcl.yml`, which adds the `telemetrylint`
plugin (`tools/telemetrylint`) for the coding standards and the `repolint` plugin (`tools/repolint`) for
other repository rules. It rebuilds the binary only when `.custom-gcl.yml`, a plugin module, or the Go version changes.
Plain `golangci-lint run` cannot load `.golangci.yml`, because the configuration enables these plugins.
Each plugin is a separate Go module. `just lint-plugin-test` runs the analyzer tests of each plugin in `.custom-gcl.yml`.
To add a plugin module, list it in `.custom-gcl.yml`, `.golangci.yml`, `.github/dependabot.yml`, and `scripts/security-scan.sh`.
The configuration also enables code-quality linters: `bodyclose`, `errorlint`, `exhaustive`, `forcetypeassert`,
`nilerr`, and `spancheck` for production code, and `testifylint` and `ginkgolinter` for test code.
`nolintlint` rejects a `//nolint` directive that does not name its linter or does not give its reason on the same line.
`depguard` enforces the hexagonal import boundaries with the rules in `.golangci.yml`.
`tools/lintrules/testdata` has a deliberate violation of each rule, and `just lint` fails when the lint accepts one.
`just lint` first runs `just openapi-validate`, which validates both OpenAPI 3.0.3 documents, including resolved references and examples.
It then runs `just openapi-routes`, which fails when a route in `internal/adapters/http/routing/` is not an operation of the
OpenAPI document of its server, or when an operation has no route. It compares the method and the path only.
The exception list in `tools/repolint/cmd/openapiroutes` permits only the probe routes and the SPA routes.
`just lint` also runs `just migration-rules`, which checks the files in `migrations/`: the names, both directions, unique numbers,
wildcard projections, and `CONCURRENTLY`. A new exception in `tools/repolint/migrations.go` needs an accepted ADR.
Security scanner versions are pinned in `scripts/security-scan.sh`.

The frontend and documentation-site manifests use npm overrides for transitive security fixes.
Commit the corresponding lockfile when changing an override. Verify both site builds and the
instrumented frontend build (`VITE_COVERAGE=1 npm run build --prefix web`). The frontend's
js-yaml 4 override removes the unpatched sprintf-js dependency from coverage tooling.

The root `osv-scanner.toml` is the source of truth for scanner exceptions. Read the current IDs,
reasons, and UTC expiry (`ignoreUntil`) there. At the time of writing, it excludes three go-jose v3
flaws until 2027-01-31 00:00 UTC: CBC-HMAC panics (GHSA-4w3g-jfj2-cw2q), RSA JWK parsing
(GHSA-mgcc-cww5-fp2q), and JSON parsing panics (GHSA-vvm8-gf78-28g4). GO-2026-6813 is the Go
vulnerability database's combined entry for the CBC-HMAC and JSON flaws, not a fourth flaw.
Reassess and remove it together with those two entries. go-jose v3 has no patched release and
arrives only through ory/fosite, whose HTTP request parsers the broker does not call. Reassess
these exceptions at expiry, when fosite moves to go-jose v4, or if that path starts accepting
untrusted input.

Both commands must pass before you open a pull request.

For agentic-workflow changes, run `gh aw compile <workflow>` and commit the generated `.lock.yml`.
The CI workflow-lint job validates all agentic workflows with `gh aw` and runs `actionlint` and `zizmor`.
The exceptions in `.github/actionlint.yaml` and `.github/zizmor.yml` apply only to specific workflow paths.

## Making Changes

### Repository Root

Root contains only files that a tool requires there or that GitHub/Zalando OSS renders. Variants go in a subdirectory.

### Specification-Driven Development

For new features, use the [Spec Kit templates](.specify/templates/) and the [constitution](.specify/memory/constitution.md).
These paths are naming patterns, not literal directories to copy:

1. Create `specs/YYYYMMDD-HHMMSS-feature-name/spec.md` with requirements.
2. Create `specs/YYYYMMDD-HHMMSS-feature-name/plan.md` with the design.
3. Create `specs/YYYYMMDD-HHMMSS-feature-name/tasks.md` with ordered tasks.
4. Obtain the required API and architecture approvals before implementation.
5. Implement the plan with red-green-refactor tests and acceptance-scenario traceability.
6. Update [ARCHITECTURE.md](ARCHITECTURE.md) when the design changes.

The [selection script](.specify/scripts/bash/common.sh) checks `SPECIFY_FEATURE_DIRECTORY` before [.specify/feature.json](.specify/feature.json).
Verify that the selected feature matches the task. Do not infer it only from the branch name.

### Architecture Review

Maintainers can request an automated architectural review of any open pull request from
this repository by commenting `/architecture-review`, optionally followed by a focus such
as `/architecture-review session lifecycle`. The workflow in
`.github/workflows/architecture-review-assisted.yml` checks the commenter's permission,
then runs `.github/workflows/architecture-review.md`: one lead agent briefs nine
sub-agents, one per analysis dimension (ubiquitous language, hexagonal compliance, ADR
compliance, data authority, coupling and cohesion, OTel parity, E2E test quality,
maintainability, and behavioral probing), and consolidates their findings into a single review comment with a
recommendation of **APPROVE**, **DISCUSS**, or **REQUEST CHANGES**. The review never
edits or pushes code. A new review folds the previous one.

On a Spec Kit draft PR, `/architecture-review` and the automatic review after
`/speckit-implement` go one step further. Each finding carries a remediation bucket:

- **auto**: the pipeline applies the fix in the same run, with a worker that cannot push
  changes under `api/`, `adrs/`, `migrations/`, or `specs/`, then reviews the result again.
- **proposed**: the fix changes a contract, an ADR, persisted data, or a design choice with a
  real alternative. The pipeline posts a **Spec Kit remediation proposal** comment with one
  checkbox per item and the recommended change. Tick the items to apply, then tick
  **Apply the selected items**; the pipeline applies them, pushes, and reviews again. The
  ticks are the sign-off for exactly those items.
- **question**: the reviewer needs knowledge only the author or a maintainer has. Answer with
  `/speckit-plan <decision>`.

The status comment links the latest review and proposal and names the next step. A new
review replaces the proposal, so items left unticked stay open until the next review.

Planning includes an architecture review of the planning artifacts: the feature's `spec.md`,
`plan.md`, `tasks.md`, design documents, and ADR or API contract drafts. It covers five of the
nine dimensions: ubiquitous language, hexagonal compliance, ADR compliance, data authority, and
coupling and cohesion. OTel parity, E2E test quality, maintainability, and the behavioral probe
judge an implementation and wait for the review after `/speckit-implement`. The plan review runs
once tasks exist, beside the analysis, and publishes no remediation proposal. Remediation applies
its findings together with the analysis findings. Where a finding has a real alternative,
remediation chooses the recommended option and, when the choice is consequential, records it as
Proposed, so it appears on the approval comment. The reanalysis then checks the result. Before
implementation, `/architecture-review [focus]` runs the plan review alone; its findings then only
advise, and `/speckit-plan <guidance>` applies them. A failed plan review does not block planning;
remediation then resolves the analysis findings alone, and the status comment notes the failure.

The automatic clarification answers its own questions so the specification stays complete, and
marks each answer Proposed. A **Spec Kit clarification** comment tables each question, the
recommended answer, and links to its alternatives in `spec.md`. React with 👍 to accept all
answers, then comment `/speckit-plan`, which refuses to start without that 👍 and records the
acceptance in the specification. To choose another answer, comment `/speckit-clarify <answer>`.

Spec Kit pull requests carry the `[spec-driven]` title prefix and describe the feature they
deliver. The pipeline rewrites its own block of the description on every run: a **Feature
stage** line (Specified › Planned › Implemented › Reviewed) and the **Maintainer commands**
of the current pipeline. It also removes the command list that older pull requests carry
from the specify agent. The phases push only to pull requests with that prefix, so the pipeline
renames a pull request that still carries the earlier `[Spec Kit]` prefix when its next phase
starts.

After `/speckit-implement`, the container tests run on the last commit that the pipeline
pushes. A failure starts a repair run, up to three per command. When the tests pass on that
commit after the implementation's architecture review and its automatic fixes, the pipeline
marks the pull request ready for review. It acts only on draft pull requests, so it then
ignores commands and test results there. Convert the pull request back to a draft to use the
pipeline again, for example to apply items of a remediation proposal.

The agentic workflows (Spec Kit, architecture review, conflict resolution, Repo Assist, Repo Ask, and the
grumpy reviewer) open their pull requests, push, comment, review, and react as the Agentic Workflows App, never as `github-actions[bot]` or a personal token. They need the App
described under [Opt-in conflict resolution](#opt-in-conflict-resolution) with Actions read/write
in addition to its other permissions, and they fail instead of falling back to `GITHUB_TOKEN`.

The workflows name no repository or App. They scope each App token to the repository they run in.
They trust the bot of the App that the Actions variable `AGENTIC_WORKFLOWS_APP_SLUG` names, and
`github-actions[bot]`, which authored the pipeline's PRs and comments before the App did.
A fork can run them with its own App: install that App on the fork only, then set
`AGENTIC_WORKFLOWS_APP_CLIENT_ID`, `AGENTIC_WORKFLOWS_APP_SLUG`, and `AGENTIC_WORKFLOWS_APP_PRIVATE_KEY`
there. Issue, comment, label, schedule, and workflow-run events run workflows from the default branch,
so a fork that iterates on them can make a separate branch its default and keep `main` an unchanged
mirror of upstream. A `/speckit-` command in a pull request review is the exception: it runs the
workflow file from the pull request's merge ref.

Each agent run stops at the AI credit budget that the Actions variable `GH_AW_DEFAULT_MAX_AI_CREDITS`
sets, 1000 when it is unset. A plan review or an implementation can exceed that, so a fork sets
the variable as well.

### Backend

Use the boundaries defined by [Constitution VI](.specify/memory/constitution.md#vi-hexagonal-architecture--clean-boundaries):

- **Domain:** [internal/domain/](internal/domain/) owns business invariants.
- **Ports:** [internal/ports/](internal/ports/) defines infrastructure contracts.
- **Adapters:** [internal/adapters/](internal/adapters/) implements HTTP, storage, and external-service boundaries.
- **Configuration:** [internal/config/](internal/config/) implements the broker loader.
- **Composition:** [internal/app/builder.go](internal/app/builder.go) wires broker dependencies under Constitution XII.

Follow the coding standards in [`coding-standards/`](coding-standards/), including [structured logging](coding-standards/LOGGING.md) and [OpenTelemetry](coding-standards/OPENTELEMETRY.md).

### Frontend

Use the [design system](web/src/design-system/docs/INDEX.md), as required by [Constitution XI](.specify/memory/constitution.md#xi-design-system-compliance--consistency).
Read its component guidance before choosing an import or variant.
The [Vite aliases](web/vite.config.ts) and [existing pages](web/src/pages/) show current import paths.
The constitution requires semantic tokens, self-hosted brand assets, and accessibility checks in the single light theme. A dark theme is not required.

### Tests

The [justfile](justfile) defines the following suite boundaries.
Go package tests generally live next to their sources. Frontend test locations follow [vitest.config.ts](web/vitest.config.ts).

- Fast Go/package tests: `just test`
- ExtProc unit tests with race detection: `just extproc-test`. These include checks that
  disabled local tracing neither creates child spans nor modifies inherited spans.
- Self-contained integration suites: `just test-integration`
- PostgreSQL-backed integration suites, without Docker: `just test-integration-postgres`
- Integration suites that also need Docker for the AWS emulator: `just test-integration-infra`
- All integration layers: `just test-integration-all`
- All E2E suites: `just test-e2e`
- Dedicated E2E performance measurement: `just test-e2e-performance` (manual; normal E2E commands exclude performance-labelled specs)
- Full verification gate, including security scanning: `just verify`
- Coverage for the fast Go/package suite: `just test-coverage`
- Coverage summary for fast Go/package tests: `just test-coverage-summary`
- Frontend coverage report: `just web-test-coverage`

Read the [E2E guide](tests/e2e/README.md) and [storage integration guide](tests/integration/storage/README.md) for prerequisites and cleanup limits.
Browser tests are implemented, not future work. `just test-e2e-frontend` builds and tests the production frontend bundle.
Use built mode until the development identities match.
The [Vite proxy](web/vite.config.ts) sends `dev@example.com`, but the consent tests seed sessions for `user@example.com`.
This mismatch can leave the approval button disabled. A single worker does not fix it.
Before development-mode tests, stop the broker started with `just run` to free port 8000.
Development mode also needs one worker because it uses that fixed port, while the recipe defaults to two workers.
See the [development-mode limitations](tests/e2e/README.md#frontend-e2e-testing).

The [Coverage workflow](https://github.com/zalando-incubator/agentic-identity-broker/actions/workflows/scheduled-coverage.yml) runs manually from the GitHub Actions UI and weekly on `main`. It sends coverage from the Go unit, integration, and functional backend, ExtProc, and frontend E2E suites, plus Vitest and instrumented Playwright browser runs, to [Coveralls](https://coveralls.io/github/zalando-incubator/agentic-identity-broker?branch=main). Go coverage measures `cmd/` and `internal/`; browser coverage measures `web/src/`. The separate performance measurement is excluded. The README badge shows the latest main-branch result.

To reproduce the frontend report locally after installing the test tools, run:

```bash
npm run test:coverage --prefix web
VITE_COVERAGE=1 E2E_WEB_COVERAGE_DIR="$PWD/web/coverage/browser" just test-e2e-frontend-coverage
E2E_WEB_COVERAGE_DIR="$PWD/web/coverage/browser" npm run coverage:merge --prefix web
```

The last command writes the combined browser and Vitest report to `web/coverage/lcov.info`. The Go E2E coverage recipes produce separate profiles; Coveralls merges them with the Go unit/integration profile across flagged uploads.

## Pull Request Process

### Before Opening a PR

1. Run `just check` and `just verify`, and ensure both pass
2. Update [ARCHITECTURE.md](ARCHITECTURE.md) if design changed
3. Write clear commit messages using [Conventional Commits](https://www.conventionalcommits.org/)

### Submitting a PR

1. Push your branch
2. Open a PR with:
   - Clear description of changes
   - Rationale for changes
   - Reference to related issues (`Closes #123`)
   - Testing approach

### Requirements

- ✅ One maintainer review required
- ✅ Static quality checks passing (`just check`)
- ✅ Full verification gate passing (`just verify`)
- ✅ Architecture changes require both maintainers

### Opt-in conflict resolution

Maintainers can add `auto-resolve-conflicts` to an open PR from this repository.
The latest person to apply the label must have write, maintain, or admin access.
The workflow does not run on fork PRs or PRs without merge conflicts.

For PRs targeting `main`, the workflow starts on a label or PR update, or when `main` moves.
For stacked PRs, a scheduled scan runs every ten minutes and merges the current parent branch into the child branch.
The workflow pushes one merge commit to the same PR only after its checks pass. It never merges the PR itself.
Changes to protected files, including workflow sources and dependencies, require a human review.
Remove the label to stop later runs. A blocked resolution leaves the remote branch unchanged and adds a PR comment.

Before enabling the label, make sure the App with the private key in the existing Actions secret
`AGENTIC_WORKFLOWS_APP_PRIVATE_KEY` is installed on this repository only.
Grant it Checks read plus Contents, Workflows, Pull requests, and Issues read/write permissions.
The existing Actions variable `AGENTIC_WORKFLOWS_APP_CLIENT_ID` must identify that same App,
and the Actions variable `AGENTIC_WORKFLOWS_APP_SLUG` must hold its slug, such as `zalando-incubator-agent-workflows`.
Without a valid slug, the Spec Kit and architecture review automation fails instead of trusting any bot.
Ticking items on a remediation proposal is the exception: without the slug, the edit starts no run and reports no error.
The App push starts ordinary PR CI, including for stacked PRs. Without these credentials, the router fails instead of pushing with `GITHUB_TOKEN`.

## Commit Guidelines

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat(scope): description

[optional body explaining why]

Closes #123
```

**Types**: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`

## Security

⚠️ **Never open public issues for security vulnerabilities!**

Disclose responsibly:
- Email maintainers with details
- Use GitHub Security Advisories
- Allow time for fix before disclosure

**Security guidelines**:
- Never commit secrets or API keys
- Validate input at system boundaries
- Enable security controls by default
- Escalate rather than bypass security issues

## Questions?

- **General**: Create a GitHub discussion
- **Bugs**: Open an issue with reproduction steps
- **Features**: Start a discussion first
- **Process**: Check [MAINTAINERS](MAINTAINERS) or [README](README.md)

## Resources

- [README](README.md) - Overview and quick start
- [ARCHITECTURE.md](ARCHITECTURE.md) - System design
- [Constitution](.specify/memory/constitution.md) - Binding governance and version history
- [MAINTAINERS](MAINTAINERS) - Maintainer information
- [Speckit](https://speckit.org/) - Specification-driven development

---

**Thank you for contributing!**
