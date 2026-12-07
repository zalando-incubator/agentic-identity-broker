# Feature Specification: Incremental Service Authorization

**Feature Branch**: `speckit/issue-299`

**Created**: 2026-10-29

**Status**: Draft — planned; consequential proposals await maintainer sign-off (see `plan.md` Approval Items); no implementation approval recorded

**Input**: [Issue #299](https://github.com/zalando-incubator/agentic-identity-broker/issues/299), “Incremental authorization: per-service virtual scopes for MCP step-up (fixes optional-service re-auth loop)”. The feature-description parameter is exactly the supplied issue title, a blank line, and the supplied issue body. Issue comments and referenced branches are not requirements sources for this draft.

## Clarifications

### Maintainer design change — 2026-12-03 (PR review)

The maintainer withdrew persisted Service-Scope Bindings in PR review. Rechecking every bound service on each local refresh failed the whole client connection when one provider session died, a canonical ID was renamed or a service left the agent, although token exchange already checks the service on every call. Persisting a narrowed successor scope also contradicted RFC 6749 §6. These decisions supersede the conflicting parts of the earlier clarifications below (API-LOCAL-SCOPES refresh retention, DEC-004 and U3).

- **DEC-004 withdrawn / FR-019, Database Requirements**: No migration adds `service_scope_bindings`; authorization codes and refresh-token sessions store no bindings, and `AuthorizationDecision`/`IssueAuthorizationCode` carry none. Code exchange does not re-resolve the services authorize checked. There is no assurance binding set.
- **Continuation bindings / FR-007, FR-011**: The JWE `session_token` continuation still seals `ServiceScopeBindings` (raw virtual scope → service UUID). Authorize re-entry rechecks that each scope still resolves to the same service. This is ephemeral sealed state, not persistence.
- **Authorize / FR-003, FR-020**: Every Virtual Service Scope is checked at authorization (resolution, eligibility, grant coverage, verified usability) before a code is issued. After authorize, granted virtual scopes are ordinary granted scope strings.
- **Refresh / FR-012, FR-020**: Narrowing applies to the new access token only; the successor refresh token keeps the original granted scope, so a later refresh can request a scope it previously narrowed away. Widening beyond the original refresh-token scope returns `invalid_scope` before rotation. A refresh checks only the virtual scopes its `scope` parameter names, against current identity, eligibility, grant coverage and usability: definitive failure returns `400 invalid_scope`, transient failure `500 server_error`, and neither consumes the refresh token. A refresh that names no virtual scope performs no service check. The log reason `binding_unresolved` is renamed `service_unresolved`; the event `oauth2_server.service.recheck_failed` remains.
- **Exchange error `scope` / FR-004**: The member is included only with `error_uri` on recoverable errors after resource resolution, and only when the agent may request the service (listed in its service requirements or, without requirements, covered by a declared permission set).

### Maintainer decisions — 2026-11-22

The maintainer decided these items directly in a working session, because the pipeline could not apply the [proposal for `c55a4582`](https://github.com/zalando-incubator/agentic-identity-broker/pull/323#issuecomment-7070667026) (AI quota exhausted). They supersede the open-question notes in the clarifications below.

- **F1 transient precedence / FR-003, SR-003**: "Not selected" takes precedence over transient usability. Only selected requested services can make authorization or local refresh fail with `temporarily_unavailable`/`server_error`; an unselected requested service whose session is unverifiable follows the not-selected path (focused consent on authorization, `400 invalid_scope` with reason `not_selected` on local refresh).
- **Consent layout / FR-009–FR-011**: The standalone requested-service banner is replaced by one request group per requested service inside Agent Permissions (States C and D). The group header names the agent and service, says "Turn on at least one of these permission sets to allow it.", shows live text status for login and selection, and offers Retry only while usability cannot be checked. Covering permission sets are nested under it with a visual connector, so cards carry no "covers requested" badge. Login stays in Connect Your Accounts (maintainer follow-up, 2026-11-24): that section always lists a requested service, marked "Asked for", with its usual Login, and the header points to it. The Save hint is one sentence naming exactly the unmet conditions.
- **Proposal P1 / SR-005**: The parsed continuation parameter type is registered as a `telemetrylint` credential type (`LOGGING.md` §6.4).
- **Proposal P2 / SR-005**: Consent agent-detail and grant submission also record expired and principal/Agent-mismatched authorization sessions as `consent.authorization_session.rejected`, with closed reasons `invalid_authorization_session`, `expired_authorization_session`, `agent_mismatch` and `principal_mismatch`, and unchanged HTTP status codes and bodies.
- **Proposal P3 / Glossary**: The parsed absent/present/invalid `session_token` input is `model.ContinuationParameter`; "Authorization Continuation" names only the post-Save continuation.
- **Impersonation / FR-002, FR-003, FR-020**: Local impersonation applies the virtual-scope rules (ADR-SCOPES-REV2, approved 2026-11-25).
- **Grant-context challenge / FR-005**: With ExtProc grant context enabled, body-path delegation denials attributed to a service carry the service-scope challenge (ADR-SCOPES-REV2, approved 2026-11-25).

### Selected architecture review remediation — 2026-11-21

The [maintainer-approved proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/323#issuecomment-7051938077) selects F2–F5 from the review of `c41ff8cd` only. These clarifications preserve FR-011 HTTP outcomes and do not decide F1 transient-usability precedence.

- **F2 / SR-005**: Consent agent-detail and grant submission emit one Warn `consent.authorization_session.rejected` security record for empty, repeated or invalid `session_token`, with typed principal, Agent ID and closed reason `invalid_authorization_session`; tokens remain absent from logs. *Reason*: the linked proposal requires consent-side audit parity.
- **F3 / FR-011**: The existing challenge → provider login → consent Save → code → exchange journey also checks `400 invalid_token` for empty and repeated continuation parameters on both consent steps, with the grant unchanged. *Reason*: the linked proposal requires running-broker coverage.
- **F4 / FR-011**: One HTTP helper parses absent, present and invalid continuation input; authorization receives a domain parsed result instead of an adapter-invalidity flag on its port DTO. Sealed-token authentication remains in the existing validator. *Reason*: the linked proposal chooses one parsing owner without changing trust boundaries.
- **F5 / SR-005**: `servicescope.OutcomeReason` is the explicit log projection returned by `Outcome.Reason()`, distinct from structural `CoverageFailure` and verified `Usability`, with constants for every emitted reason. *Reason*: the linked proposal requires unambiguous ubiquitous language.

### Selected architecture review remediation — 2026-11-20

The [maintainer-approved proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/323#issuecomment-7047148239) selects F2–F7 from the review of `f6f36421`. It does not resolve the separate unselected-service transient-usability question (F1).

- **F2–F3 / SR-005**: The observability contract includes continuation rejection and unverifiable requested-service usability. `servicescope.Outcome.Reason` owns selection/coverage/usability reasons; authorization and local refresh use `unverifiable_transient`. *Reason*: the linked proposal chooses one shared outcome vocabulary over parallel mappings.
- **F4 / SR-005**: Authorize-path scope rejection and resolution failure include the available typed principal. *Reason*: the linked proposal requires audit principal parity.
- **F5 / FR-011**: A running-broker acceptance journey covers tampered and repeated continuation tokens after provider login and Save, asserting `302 access_denied`, no code and preserved valid continuation. *Reason*: the linked proposal requires E2E coverage of the anti-spoofing branch.
- **F6 / FR-011**: Empty or repeated `session_token` query values are invalid on authorize, consent agent-detail and grant submission. Authorize returns `302 access_denied` after redirect validation; the consent APIs return `400 invalid_token` before mutation. Only absence denotes standalone consent management. *Reason*: the linked proposal chooses consistent cross-endpoint strictness.
- **F7 / SR-005, FR-009–FR-011**: The glossary defines Authorization Continuation, Baseline Usability and Candidate Usability; continuation denial uses `invalid_authorization_session`, explicitly identifying the AuthorizationSessionClaims JWE rather than a UserSession. *Reason*: the linked proposal chooses an unambiguous pre-merge reason name.

### Architecture review remediation — 2026-11-20

The [selected remediation proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/323#issuecomment-7040265475) covers F1, F2, F3, F4, F6 and F7 only. These corrections preserve the existing functional requirements and acceptance journeys:

- **F1 / SR-005**: Proxy-refresh refusal audits belong to `TokenOutcomeService.Proxy`, using the existing domain `scopeRejectionReason`; the HTTP adapter retains response mapping and span status, not a duplicate reason classifier or audit. *Reason*: the selected proposal keeps one domain owner for the taxonomy.
- **F2–F3 / FR-005–FR-006**: Recovery documentation and `initiateOAuth2Flow` describe `/sessions/<identifier>` (current canonical ID, UUID when absent), as specified by `20261106-141214-service-session-recovery-return`. Gateway examples carry the service `scope`; valid optional `resource_metadata` is supported, while `realm` is not supplied. *Reason*: the selected proposal aligns stale text with the existing approved recovery/challenge behavior.
- **F4, F6 / SR-005**: PostgreSQL successor creation uses `startStorageSpan`; the observability contract describes its storage span and the existing `oauth2.token_proxy` Internal span's refusal `error.type` values `definitive`/`transient` and `codes.Error` status, including 400 refusals. *Reason*: the selected proposal requires storage trace parity and an accurate telemetry contract.
- **F7 / FR-003, FR-008**: The architecture glossary distinguishes Grant Coverage, configured required-scope ceilings and effective selected scopes, and records the domain/log-to-consent-API usability mapping. Its ADR index includes the already accepted `20261107-143056-virtual-service-scopes-revision-1`. *Reason*: the selected proposal makes the shared domain vocabulary and existing revision discoverable.

Each clarification above is limited to the linked proposal; it does not decide the separate unselected-service transient-usability question (F5) or approve unrelated historical planning items.

### Session 2026-10-29

- Q: When a service canonical ID is renamed, must previously issued canonical-ID scopes keep resolving through aliases, or is only the UUID scope durable? → A: Only UUID scopes are durable (FR-019). **Proposed approval item DEC-001 (compatibility)**: no historical aliases in this release; clients obtain a fresh challenge and authorize the new canonical scope after a rename. Rationale: UUIDs already provide stable identity without adding alias ownership, retention and storage policy. Main alternative: preserve every old canonical ID as a reserved alias, expanding lifecycle and persistence scope. This resolves Q1 and replaces its open requirement; it does not authorize implementation.
- Q: Should broker-issued access tokens and token-response scope values include the granted virtual scopes or hide them? → A: Include them in both (FR-020). **Proposed approval item API-LOCAL-SCOPES**: granted token-response scopes and the signed local access-token `scope` claim agree; local refresh retains and rechecks the granted service set even when request `scope` is absent (*refresh retention superseded 2026-12-03: refresh checks only named virtual scopes*). Rationale: clients can observe completed step-up without an additional discovery contract. Main alternative: hide virtual scopes and introduce another way to communicate and retain service grants. This resolves Q2 and makes Journey 1 Step 8 the proposed contract, not an undecided example.
- Q: Does this release ship proxy refresh stripping plus recovery only, or also a post-upstream-response service-usability check that can refuse the refresh? → A: Strip and recover only (FR-021). **Proposed approval item DEC-002 (proxy assurance boundary)**: proxy refresh forwards the upstream outcome without a broker service-usability veto; proxy authorization and actual service exchange still enforce their service checks. Rationale: this preserves upstream refresh rotation and avoids discarding the only successor credential after an upstream success. Main alternative: add a post-response veto with a new approved error and a durable way to deliver or retain rotated upstream credentials. This resolves Q3; proxy refresh success is explicitly not evidence of usable broker-managed services.

The three answers supersede the original unanswered handoff in `checklists/requirements.md`. All related requirements, acceptance scenarios and examples below use these answers. No API or ADR is approved by this clarification. Consistency correction: Story 1 Scenario 4 now explicitly requires the user's chosen permission-set combination to cover the configured provider scopes, matching FR-010 and the example where Issue Triage alone lacks `user:email`; accepting any candidate alone would contradict the existing coverage invariant.

Additional **Proposed approval items carried into planning**: **API-EXCHANGE-CHALLENGE** covers the token-exchange error `scope` field and gateway challenge `scope`/optional `resource_metadata` propagation (FR-004–FR-005); **API-CONSENT** covers requested-service authorization and grant validation plus server-derived `requested_service_ids` (FR-002–FR-003, FR-007, FR-009–FR-012); **API-SESSION-DETAIL** covers the new authenticated detail read, both identifier forms and absent-session representation (API-001, FR-015–FR-016); **API-METADATA-CONFIG** covers optional owning-process metadata URL configuration with the key/default/validation to be designed (Configuration Requirements). These additions make step-up and recovery observable; their main alternative is keeping current contracts, which cannot provide the specified interaction. **DEC-003 (persistent unusability)** proposes persisting definitive provider rejection for consistent session consumers (FR-008, FR-018; Database Requirements), rather than leaving stored session usability unchanged and repeating login loops. **ADR-RECOVERY** requires a Proposed feature-local superseding ADR for ADR 044's fixed `/sessions` return and unchanged rejected-session clauses, retaining its other protections; the alternative is the existing generic landing page and unchanged stored-session behavior. Planning must register these items and DEC-001, API-LOCAL-SCOPES and DEC-002 in `plan.md`'s Approval Items with authoritative contract/decision references, including any schema change established by design. No plan, ADR draft or implementation is created in this clarification phase.

### Session 2026-10-29 (planning)

Planning resolved the items that clarification deferred to design. Each change below keeps the
requirements consistent with the designed contracts in `contracts/`. None of these choices is
approved yet. All of them are registered in `plan.md` Approval Items.

- **Session detail contract (API-SESSION-DETAIL, API-001)**: The existing
  `GET /api/third-party/{serviceId}/session` route is unchanged. It still accepts only a UUID and
  returns `404` when no session exists. The new route `GET /api/third-party/sessions/{service}` is
  additive. Journey 2's example uses the existing `dependent_agents` field name and its `AffectedAgent.agent_id` key, and adds the
  `scope_url` field to `service`. *Reason*: reuse the existing schema vocabulary and avoid a
  breaking behavior change. *Main alternative*: change the existing route to accept canonical IDs
  and return `200` with `session: null`.
- **Metadata URL configuration (API-METADATA-CONFIG)**: The challenge metadata URL is an optional
  ExtProc metadata field, `aib.tokenexchange.resource_metadata_url`. The operator sets it on each
  route in the Agentgateway `metadataContext`, beside `resource_uri`. An invalid value is omitted
  from the challenge. It does not fail the request. There is no ExtProc YAML key and no broker key.
  Journey 4 Step 1 and Configuration Requirements are updated. *Reason*: RFC 9728 metadata is
  specific to each resource, and ADR 036 makes route metadata the gateway-to-ExtProc trust
  boundary. *Main alternative*: a single global ExtProc configuration key.
- **Persistent unusability (DEC-003)**: The existing #271 marker already represents this state, so
  there is no schema change. Under the session row lock, `refresh_token_expires_at` is set to the
  rejection time. Database Requirements are updated. ADR-RECOVERY (ADR 045 draft) records the
  marker and retires ADR 044's stale "leaves the stored session unchanged" sentence.
- **Identity pinning schema (new approval item DEC-004; withdrawn 2026-12-03)**: FR-019 required
  pinning, and pinning needed persistence. Migration `046_add_service_scope_bindings` was to add a
  nullable `service_scope_bindings` JSONB column to `authorization_codes` and
  `refresh_token_sessions`. *Main alternative*: store only UUID-form scopes. The 2026-12-03 design
  change removes this persistence; see the clarification at the top.
- **Virtual scope architecture ADR (new approval item ADR-SCOPES)**: The constitution requires an
  ADR for a major architectural decision. The ADR 046 draft records the scope semantics, the single
  `servicescope` owner, local and proxy behavior, and the non-advertisement rule.
- **Granted scope form (API-LOCAL-SCOPES)**: A granted virtual scope keeps the exact form the
  client requested. Challenges emit the current canonical form. FR-020 is updated. *Reason*: if
  the broker rewrote the form, a later refresh that names the same scope would look like widening.
- **Consent coverage data (API-CONSENT)**: The consent detail also returns
  `requested_service_coverage`, which lists each candidate set's `supplied_required_scopes` and
  the verified `usability`. The UI can then apply FR-010 to the user's unsaved selection. Raw
  permission-set scopes stay unexposed. FR-009 is updated.
- **Transient verification outcomes (API-CONSENT, API-LOCAL-SCOPES)**: When usability cannot be
  verified, interactive authorization returns `temporarily_unavailable` and local refresh returns
  `server_error`. Neither rotates a token nor persists unusability. FR-008 is updated.
- **`client_credentials` (API-LOCAL-SCOPES)**: A virtual scope has no user session to check, so the
  `client_credentials` grant rejects it with `invalid_scope`. FR-002 is updated.

### Session 2026-11-07 (remediation — latest analysis)

- **Session detail example**: Journey 2 uses `dependent_agents[].agent_id`, retaining `service.id`.
  *Reason*: match the existing `AffectedAgent` schema, not introduce a contract change.
  *Main alternative*: add an `id` alias, which would create an unnecessary API addition.
- **Authorize continuation failures (API-CONSENT; Proposed)**: FR-011 and Journey 1 now specify
  `302` to the validated client callback with `access_denied` and `authorization session is invalid
  or expired` for forged, malformed, expired or request/principal/agent-mismatched JWE. Echo the
  request's `state`, not unverifiable sealed state. A valid JWE with reassigned scope binding instead
  returns `invalid_scope` and `requested service scope is not permitted`. *Reason*: make the
  existing fail-closed authorize behavior explicit and distinguish consent API errors.
  *Main alternative*: a direct consent-style HTTP error, inconsistent with validated OAuth redirects.
- **Historical browser-red evidence (DEC-006; Proposed)**: available history does not establish a
  compiling semantic-red run for US1 S4/US2 S2 before their feature behavior. The narrow proposed
  exception and retrospective sensitivity validation are in [validation-evidence.md](./validation-evidence.md).
  *Reason*: current green cannot prove a historical run. *Main alternative*: recover contemporaneous
  evidence. No waiver is granted; final compliance remains open. Each new behavior still requires
  its own test-first semantic-red evidence; this historical audit does not gate unrelated approved work.
- **Security-record completeness**: the observability contract now includes scope rejection,
  resolution/evaluation failure and the continuation redirect-error diagnostic. *Reason*: cover all
  feature-owned credential boundaries with bounded classifications rather than wrapped errors.
  *Main alternative*: retain incomplete telemetry coverage, contrary to Principles I and XV.

### Remediation — analysis U1, U2, U3 and I1

- **U1 — Effective provider scopes (API-CONSENT, API-LOCAL-SCOPES, ADR-SCOPES; Proposed)**:
  FR-003/FR-008–FR-010 now distinguish configured required-scope coverage from session usability
  for the selected permission-set union after exchange's ceiling rule. All-scopes and agents without
  explicit requirements use the full union even when configured `required_scopes` is empty.
  Consent returns candidate contribution usability so unsaved toggles can gate Save without exposing
  raw scopes. *Reason*: prevent a successful step-up/refresh followed by scope-insufficient exchange.
  *Main alternative*: check only configured scopes, which misses these two cases. The new candidate
  field is part of the Proposed API-CONSENT item, not an approved API.
- **U2 — Protected authorize re-entry (API-CONSENT, ADR-SCOPES; Proposed)**: FR-007/FR-011/FR-019
  require the post-Save `redirect_url` to carry the same JWE as `session_token`; authorization
  independently validates original request, expiry, user, agent and scope-to-UUID bindings before
  issuing a code or proxy redirect. Journey 1 Step 7 is corrected. *Reason*: Save-time validation
  alone does not cover canonical reassignment before re-entry. *Main alternative*: a plain original
  URL, which loses identity continuity. Reuse existing JWE protection rather than add a state store.
- **U3 — Durable refresh narrowing (API-LOCAL-SCOPES, DEC-004, ADR-SCOPES; superseded 2026-12-03 —
  narrowing now applies to the access token only and no bindings are retained)**:
  FR-012/FR-020 define response/JWT/successor `Scope` as the requested subset (or predecessor current
  `Scope` when omitted). All original bindings remain immutable for continuing-service checks, even
  when their scope is removed; they cannot restore removed privileges. *Reason*: distinguish the
  successor's grantable scopes from its assurance set. *Main alternative*: retain full successor
  `Scope`, which would restore dropped scopes on scope-less refresh. The existing JSONB design is
  sufficient; no extra column is proposed.
- **I1 — Mutually exclusive usability**: FR-008 explicitly permits valid, scope-sufficient,
  identity-matching access with absent/expired refresh and makes absent/expired refresh definitive
  only once access expires. *Reason*: match the existing valid-access edge case and actual calls.
  *Main alternative*: require refreshability even for valid access, causing unnecessary login.

### Session 2026-11-07 (planning — maintainer direction on reanalysis I2 and U4)

The maintainer's planning direction on PR #323 resolves the two open reanalysis findings. Both
changes are registered in `plan.md` Approval Items and remain Proposed until the maintainer's 👍 on
the pipeline's approval comment.

- **I2 — Proxy-refresh pre-forward validation (new approval item API-PROXY-REFRESH-VALIDATION;
  ADR-SCOPES-REV1; Proposed)**: FR-002 rejects malformed, unknown and ineligible broker service
  scopes, but FR-021 only specified stripping for proxy refresh. Before a proxy-mode refresh that
  carries any broker-prefixed scope is forwarded, the broker validates scope syntax, resolves the
  request's agent through the existing client-resolution path, and checks service existence and
  agent eligibility. Malformed, unknown and ineligible scopes return `400 invalid_scope` with
  `requested service scope is not permitted`; agent or service lookup failure returns
  `500 server_error`. Neither makes an upstream call. Ordinary-scope-only requests keep their
  existing path. There is no provider-usability check and no veto of upstream responses or rotation.
  FR-002, FR-021, Story 3 Scenario 3, Journey 3 and the edge cases are updated. *Reason*: satisfy
  FR-002 on every path without losing rotated upstream credentials. *Main alternative*: an explicit
  proxy-refresh exception to FR-002 that silently strips invalid broker scopes.
- **U4 — Dot-segment canonical IDs (new approval item DEC-005; ADR-SCOPES-REV1; Proposed)**:
  Existing canonical-ID validation accepts the complete identifiers `.` and `..`. Browsers and URL
  libraries normalize those path segments, so the service page, recovery link and emitted scope of
  such a service do not reliably name it. This feature accepts that as a known defect: it adds no
  UUID fallback for those two identifiers and does not change canonical-ID validation.
  [Issue #446](https://github.com/zalando-incubator/agentic-identity-broker/issues/446) restricts
  `.` and `..` as canonical IDs. The limitation is recorded in the Edge Cases, FR-001 and
  Assumptions. *Reason*: the root cause is canonical-ID validation, which also affects agents and
  needs its own migration and Admin API change. *Main alternative*: emit UUID scopes and
  recovery/page URLs for those two identifiers only, a per-identifier exception in this feature.
- **Reconciliation with merged ADR 046 and final numbering**: The definitive unusability state is
  ADR 046's observed rejection, `UserSession.RefreshRejectedAt` with `requires_reauthentication`,
  not the former `refresh_token_expires_at` marker. The ADR drafts became ADR 048 (recovery return)
  and ADR 20261106-141214-service-session-recovery-return (virtual scopes), and the bindings migration became `048_add_service_scope_bindings`
  (later withdrawn with DEC-004 on 2026-12-03),
  because ADR and migration numbers 045–047 were taken on the default branch. DEC-003, DEC-004 and
  Database Requirements use these values. *Reason*: merged ADR 046 is binding. No behavior beyond
  the approved items changes.

### Task-generation reconciliation — 2026-11-07

- **FR-008 / merged ADR 046**: Valid, scope-sufficient, identity-matching access remains usable without a refresh token only when no rejection is recorded. A recorded `RefreshRejectedAt` makes the service unusable immediately, including before access expiry; the broker never predicts refresh-token expiry. Updated the edge case, FR-008 and Journey 2's active-session wireframe. *Reason*: the accepted observed-rejection contract takes precedence over historical expiry wording. *Main alternative*: continue issuing from valid access after a known rejection, which ADR 046 forbids. This is binding-ADR reconciliation, not a new approval or exception.

### Planning — 2026-11-08 (maintainer direction on validation scope)

- **US3 S3 acceptance boundary**: The owning US3 S3 E2E covers only malformed, unknown and agent-ineligible broker service scopes (`400 invalid_scope`, no upstream call). The agent/service lookup-failure outcome (`500 server_error`, no upstream call; FR-002, Journey 3) is unchanged and is validated by domain and handler tests only. No E2E lookup-failure variant and no failure-injection seam in the production bootstrap is added. *Reason*: maintainer direction; the scenario text never included lookup failure, and a production-bootstrap injection seam would be a test-only production API. *Main alternative*: an E2E variant through a failing-repository seam, rejected for that reason.
- **Accessibility theme scope**: Validate WCAG 2.1 AA (text and UI contrast, keyboard operation, visible focus, screen-reader Save reasons) for this feature's pages in the existing light theme only. The default branch has no dark theme and this feature adds no design-system component, so Principle XI's both-theme story obligation does not arise; dark-theme support is a pre-existing gap outside this feature. Updated the Frontend/Design System Requirements. *Reason*: maintainer direction. *Main alternative*: build or validate a dark theme here, which would add scope beyond the issue.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Recover an optional-service tool call through focused consent (Priority: P1)

An MCP client learns which broker-managed service its current operation needs. It requests that service during interactive authorization instead of silently obtaining another unusable token. The user sees the requested service, chooses how to grant it, connects the account, and continues the original operation.

**Why this priority**: This breaks the optional-service reauthorization loop while preserving the user's control over delegated permissions.

**Independent Test**: Starting with an active grant and a rejected GitHub refresh token, complete one challenge → interactive authorization → focused consent → GitHub login → save → authorization → successful tool retry journey.

**Acceptance Scenarios**:

1. **Given** an agent configured to use optional GitHub and an active grant covering it, but a GitHub access token that has expired and whose refresh is definitively rejected, **When** its tool call triggers token exchange, **Then** the broker records that session as unusable, returns a recoverable error naming GitHub's virtual scope and recovery URL, and the gateway returns a 403 insufficient-scope challenge carrying both while retaining URL elicitation.
2. **Given** a valid refresh token originally granted only `openid offline_access`, **When** the client requests the union including GitHub's virtual scope through refresh, **Then** local issuance refuses widening with `invalid_scope`, leaves the refresh token valid, and an interactive request with that union leads to consent rather than another silent success.
3. **Given** a valid grant but no usable session for the requested GitHub service, **When** the client requests its virtual scope interactively, **Then** consent identifies GitHub as requested, names every covering permission set, preserves the existing selections and end date, and disables Save with a reason until both coverage and a usable session exist.
4. **Given** two optional permission sets cover GitHub and neither is selected, **When** the user chooses a set or combination of sets that includes GitHub and supplies all configured required provider scopes, logs in, and saves, **Then** no other optional set is automatically selected or locked, the original authorization resumes unchanged, and the retried tool call succeeds.
5. **Given** consent requests GitHub, **When** a client submits a grant without GitHub covered by a selected permission set, **Then** the broker rejects the submission without replacing the existing grant or completing authorization, even if a usable GitHub session exists.
6. **Given** a request includes multiple permitted service scopes with one service not covered or unusable, **When** authorization runs, **Then** all requested services are treated as required for that request, every unsatisfied service is explained, and authorization proceeds only after all are satisfied; the agent's permanent service requirements do not change.
7. **Given** an access token is expired but its provider refresh succeeds, **When** interactive authorization checks the requested service, **Then** it uses the refreshed session and continues without unnecessary login when grant coverage and effective provider scopes are satisfied. For `require_all_scopes` and agents without explicit requirements, a refreshed or already-valid token missing any selected permission-set scope instead requires repair; empty configured required scopes cannot make it usable.
8. **Given** Alice's grant does not select GitHub and GitHub usability cannot be verified (provider outage), **When** the client requests GitHub's virtual scope interactively, **Then** authorization redirects to focused consent rather than returning `temporarily_unavailable`; once the grant selects GitHub, the same outage returns `temporarily_unavailable` (FR-003, SR-003).

### User Story 2 - Repair the service by opening its scope link (Priority: P1)

A signed-in user opens the human-readable scope URL and manages that one service, without needing a step-up-capable client.

**Why this priority**: URL elicitation and manually followed recovery links must remain useful for existing clients.

**Independent Test**: Open the scope URL with no usable session, log in, return to that same page, inspect the active session, refresh it, and terminate it.

**Acceptance Scenarios**:

1. **Given** GitHub exists and Alice has no usable session, **When** she opens `/sessions/github` or its UUID equivalent after signing in, **Then** she sees the service identity, absent or unusable session state, her dependent/waiting agents, and Login; completing provider sign-in returns to that service page with the usable session displayed.
2. **Given** Alice has a usable GitHub session, **When** she opens its page, refreshes the session and then terminates it with the existing confirmation behavior, **Then** she sees its status, scopes, expiry and dependent agents, successful refresh updates the display, and termination returns the display to the no-session state without recreating the session.
3. **Given** a service-page link, **When** the visitor is unauthenticated or the service identifier is unknown, **Then** authentication is required before exposing user-specific information and an authenticated unknown-service visit shows the usual not-found page.
4. **Given** the agent's grant already covers GitHub but the session is missing, **When** Alice follows the existing recovery action link and completes GitHub sign-in, **Then** she returns to GitHub's session page and the next tool call succeeds without a new agent authorization.

### User Story 3 - Keep refresh and upstream authorization truthful (Priority: P1)

A user and client should not mistake a broker refresh for proof that an unusable requested service has become usable. Corporate identity providers must never receive broker-only service scopes.

**Why this priority**: Silent refresh is the loop's other entry point, and upstream isolation is essential for deployment compatibility.

**Independent Test**: Exercise local refresh with an already-granted virtual scope, and proxy authorization and refresh with mixed ordinary and virtual scopes.

**Acceptance Scenarios**:

1. **Given** a locally issued refresh token already carries GitHub's virtual scope and its grant remains active, **When** a refresh that names GitHub's virtual scope finds GitHub still covered and usable for the effective permission-set scopes, **Then** refresh succeeds; if a later refresh naming that scope finds GitHub unusable, including a valid token missing a permission-set scope under all-scopes/no-requirements configuration, it returns non-consuming `invalid_scope`. A refresh that names no virtual scope performs no service check. A successful narrowed refresh narrows only the new access token; the successor refresh token keeps the original scope, so a later refresh may request GitHub's scope again, subject to the same check.
2. **Given** a proxy-mode authorization request with ordinary scopes plus GitHub's virtual scope, **When** the broker verifies coverage and usability, **Then** it sends only the ordinary scopes upstream, retains the original request for consent continuation, and never modifies the upstream token's signed claims to add a virtual scope.
3. **Given** a proxy-mode refresh carrying GitHub's virtual scope and an unusable GitHub session, **When** it is forwarded, **Then** no broker-only scope reaches the upstream provider, the broker forwards the upstream outcome including any rotated refresh token without a post-response service-usability veto, and the next attempted GitHub exchange still fails with its service-specific challenge and recovery action until repaired. If the proxy refresh instead carries a malformed, unknown or agent-ineligible broker service scope, the broker returns `400 invalid_scope` before forwarding, makes no upstream call and leaves the upstream refresh token unconsumed.
4. **Given** a local authorization code obtained after GitHub step-up, **When** the code is exchanged, **Then** both the granted token-response `scope` and signed access-token `scope` claim include the granted GitHub virtual scope, a subsequent local refresh rechecks GitHub only when its `scope` parameter names GitHub's virtual scope, and existing PKCE, client authentication, code replay protection and grant revocation rules remain enforced.
5. **Given** a local refresh token granted GitHub's virtual scope whose grant no longer selects GitHub and whose usability cannot be verified, **When** it refreshes naming that scope, **Then** it receives `400 invalid_scope` (`not_selected`) without consuming the token; if GitHub is selected, the same outage returns `500 server_error` without consuming it (FR-003, FR-012, SR-003).

### User Story 4 - Integrate without leaking or over-granting scopes (Priority: P2)

Operators can explain and deploy the scope challenge without publishing a catalog of broker-managed services. Requests cannot use service scopes to escape an agent's configured services.

**Why this priority**: Safe deployment and predictable failure behavior make incremental authorization interoperable rather than a new source of silent failures.

**Independent Test**: Compare challenges with and without a configured protected-resource metadata URL, then request both current identifier forms and invalid or unauthorized service scopes.

**Acceptance Scenarios**:

1. **Given** a deployment publishes protected-resource metadata and configures its URL for challenges, **When** an exchange produces a service challenge, **Then** it includes that URL alongside the scope and recovery link; without that optional configuration, scope and link still work and the metadata parameter is omitted.
2. **Given** a service has canonical ID `github` and a UUID, **When** either virtual-scope form is requested, **Then** it resolves to the same service and the broker emits the current canonical form; after renaming to `github-production`, the UUID form still resolves, the old canonical form no longer resolves to that service, and a fresh challenge emits `/sessions/github-production`. A local refresh that names the old canonical scope returns `invalid_scope` without consuming an otherwise valid refresh token; interactive authorization with the new scope restores the journey. A service without a canonical ID emits its UUID form.
3. **Given** an unknown service, a service the agent is not configured to use, a malformed broker-session scope, or an external-origin lookalike, **When** authorization evaluates scopes, **Then** it does not treat the value as an authorized broker-managed service or grant access to that service; invalid broker-session scope requests fail with a scope error rather than proceeding silently.
4. **Given** an operator follows the incremental-authorization guide, **When** configuring a route's initial challenge for its required service, **Then** the guide shows the scope URL format, optional metadata discovery URL, both recovery paths, client-owned bounded retries, and local/proxy limitations; broker discovery metadata never advertises the virtual scopes.
5. **Given** a privileged client uses local impersonation for Alice and requests a virtual scope, **When** the scope is malformed, unknown, ineligible or not covered by Alice's grant, or the subject is an agent, **Then** the broker returns `invalid_scope` and mints nothing; when a covered service lacks a usable session, the human consent check (`20261120-145501-human-impersonation-consent-status`) already returns `invalid_grant` with the consent `error_uri` and mints nothing; a covered, usable service scope is minted in its requested form (FR-002, FR-003, FR-020; ADR-SCOPES-REV2).
6. **Given** ExtProc runs with the grant-context resolver and Alice's grant no longer covers the route's service, **When** a body-bearing tool call is denied, **Then** the unchanged 403 `access_denied` denial with the consent URL also carries the `insufficient_scope` challenge with the service's virtual scope; a header-only denial carries no challenge (FR-005; ADR-SCOPES-REV2).

### Edge Cases

- Duplicate canonical/UUID scopes for one service resolve to one requested service, not duplicate requirements or request groups.
- An optional service omitted from the requested scopes remains optional. Existing required-service checks still apply even if none is requested.
- A valid, effective-scope-sufficient and identity-matching access token is usable without a refresh token when no refresh rejection is recorded. A recorded rejection makes the session unusable even before access expiry (ADR 046). Expired access without eligible refresh is unusable; missing effective provider scopes or client-identity mismatch is unusable even with valid access. Refresh-token expiry is never predicted.
- A timeout, rate limit, or transient provider/server/storage failure must not be recorded as definitive provider revocation or permit authorization without a verified usable session.
- A refresh rejection recorded earlier must be visible to consent, session detail/listing, tool exchange and background maintenance. Successful deliberate re-login clears the unusable condition.
- Concurrent successful reconnect and an older failing refresh must not cause the new session to be marked unusable. Termination must not be undone by late refresh or callback work.
- Permission sets can cover the same service with different scope subsets. Coverage must include the service and the agent's configured required scopes; marking a set as a candidate must not imply that selecting it alone always suffices. Session usability additionally checks the effective selected union: intersect with configured required scopes for fixed-scope requirements, but use the full union for `require_all_scopes` or no explicit requirements. Live toggles combine candidate usability; an unselected failing candidate does not block Save.
- If no available selection can supply configured required scopes, consent explains the unsatisfied requirement and cannot save its way into a loop; operator configuration repair may be needed.
- Service removal or requirement changes during consent are revalidated before continuation. Forged, expired, wrong-agent or wrong-user authorization context cannot change the request's service requirements.
- A grant denial with an existing session needs consent, not simply another provider login. Opening a service page alone does not grant an agent permission.
- Ordinary external URL-valued scopes are not interpreted as broker service requests merely because their paths contain `/sessions/`; ordinary-scope validation still applies.
- Renaming or reusing a canonical ID cannot silently rebind an in-flight authorization context to a different service: authorize re-entry revalidates the sealed scope-to-UUID bindings and fails closed on a mismatch. After authorize, a granted virtual scope is an ordinary scope string; a refresh that names it is checked against the service that currently holds that identifier, and token exchange authorizes by resource and user grant, not by scope string. UUID scopes remain durable; historical canonical aliases are not retained. Already-issued signed access tokens are not rewritten by a rename.
- Proxy refresh may succeed while a broker-managed service is unusable. It must preserve the upstream outcome, including a rotated refresh token; only a subsequent service exchange or interactive authorization establishes the broker service's current usability. A proxy refresh with a malformed, unknown or ineligible broker service scope is rejected before forwarding; a lookup failure is a `server_error` with no upstream call.
- Known limitation (DEC-005): a service whose canonical ID is exactly `.` or `..` has a scope, service page and recovery link that browsers normalize to another path. This feature adds no fallback; [issue #446](https://github.com/zalando-incubator/agentic-identity-broker/issues/446) restricts those identifiers. Operators should give such a service another canonical ID or none, so the broker emits its UUID form.

### Client Support

Step-up was tested with these MCP clients. Claude Code 2.1.332 and GitHub Copilot CLI 1.0.114 complete step-up on the gateway's `insufficient_scope` challenge. The MCP TypeScript SDK v1 1.32.2 gives up with "403 after trying upscoping" and does not complete step-up.

## Concrete Example Journeys *(mandatory)*

All identifiers, user identities, tokens, authorization codes and provider hosts below are synthetic. Times are 2026-10-27 UTC. Long query/form lines can wrap for display only. New response fields and routes below are **proposed contract examples**, not claims that the current OpenAPI contract already implements them. Final contract design and approval belong to the subsequent planning and implementation gates.

**Shared cast**: Alice (`alice@example.com`), *Data Analysis Assistant* (`550e8400-e29b-41d4-a716-446655440000`), *GitHub Production* (`880e8400-e29b-41d4-a716-446655440010`, canonical ID `github`), mandatory *Identity Access* (`770e8400-e29b-41d4-a716-446655440002`), optional *GitHub Read Access* (`770e8400-e29b-41d4-a716-446655440001`, `repo user:email`), and optional *GitHub Issue Triage* (`770e8400-e29b-41d4-a716-446655440003`, `repo`). Corporate Identity is connected. Alice's existing grant includes Identity Access and GitHub Read Access. The agent's optional GitHub requirement needs `repo user:email`. Issue Triage is a covering candidate for the service, but alone lacks `user:email` for this agent.

### Journey 1 — Recover a failed GitHub tool (Story 1, Scenarios 1–7; Story 3, Scenarios 1 and 4)

**Step 1 — Initial configuration and session**

```yaml
server:
  enduser:
    public_url: "https://broker.example.com" # trusted origin for service scopes and recovery
oauth2_authorization_server:
  mode: "local" # broker issues the client's tokens
```

The configured optional GitHub requirement is `required_scopes: [repo, "user:email"]`. Alice's GitHub access token is expired; the provider has invalidated its stored refresh token. The agent holds `openid offline_access` and an otherwise valid broker refresh token.

**Step 2 — 09:30:00: exchange discovers unusable GitHub**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange&subject_token=SYNTHETIC_BROKER_TOKEN&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token&resource=https%3A%2F%2Fagentgateway.example.com%2Fmcp&client_assertion=SYNTHETIC_VALID_ASSERTION&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer

HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"invalid_grant","error_description":"User session is unavailable. Please re-authenticate.","error_uri":"https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub","scope":"https://broker.example.com/sessions/github"}
```

The assertion and subject credential must pass existing trust validation. The provider definitively rejects refresh before the broker records this session as unusable. Transient errors do not establish this state. The gateway's observable response to the original tool call is:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
WWW-Authenticate: Bearer error="insufficient_scope", error_description="User session is unavailable. Please re-authenticate.", error_uri="https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub", scope="https://broker.example.com/sessions/github", resource_metadata="https://agentgateway.example.com/.well-known/oauth-protected-resource/mcp"

{"jsonrpc":"2.0","id":null,"error":{"code":-32042,"message":"User session is unavailable. Please re-authenticate.","data":{"elicitations":[{"mode":"url","elicitationId":"6e2f0c9a-1b3d-4e5f-8a7b-9c0d1e2f3a4b","url":"https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub","message":"User session is unavailable. Please re-authenticate."}]}}}
```

The elicitation stays compatible; only the challenge gains the service scope and optional metadata URL. A missing grant instead retains a consent recovery action, with the same service scope indicating what must be covered.

**Step 3 — 09:30:01: refresh cannot widen permissions**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=SYNTHETIC_REFRESH_1&client_id=550e8400-e29b-41d4-a716-446655440000&scope=openid%20offline_access%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error":"invalid_scope","error_description":"scope https://broker.example.com/sessions/github requires interactive authorization"}
```

`SYNTHETIC_REFRESH_1` remains valid; there is no successful rotation on this rejected widening attempt.

**Step 4 — 09:30:02: the client requests interactive step-up**

```http
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&response_type=code&redirect_uri=https%3A%2F%2Fagent.example.com%2Fcallback&scope=openid%20offline_access%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub&state=af0ifjsldkj&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000?session_token=SYNTHETIC_JWE
```

The protected authorization context binds Alice, the agent, requested services and the original request. The consent response adds `requested_service_ids: ["880e8400-e29b-41d4-a716-446655440010"]`. Those IDs are server-derived, not trusted browser inputs.

**Step 5 — 09:30:10: consent calls out GitHub (State C)**

![State C: requested GitHub needs login](wireframes/consent-needs-login.svg)

<details><summary>Wireloom source — State C</summary>

```wireloom
window "Consent Management":
  header:
    text "Agentic Identity Broker" bold
  panel:
    text "Data Analysis Assistant" bold size=large
  section "End Date":
    checkbox "Specific end date" label-right
    text "Until revoked" muted
  section "Agent Permissions":
    slot "Data Analysis Assistant is asking for GitHub Production" accent=warning:
      text "Turn on at least one of these permission sets to allow it." size=small
      row:
        text "Not connected" size=small
        spacer
        icon name="check"
        text "Permission set on" size=small
      text "Log in to GitHub Production under Connect Your Accounts below." size=small
      slot "→ GitHub Read Access" accent=warning id="rail":
        toggle "GitHub Read Access" on
        text "repo, user:email" muted
      slot "→ GitHub Issue Triage" accent=warning:
        toggle "GitHub Issue Triage" off
        text "repo; does not cover user:email" muted
    slot "Identity Access":
      chip "Required"
      chip "Corporate Identity"
  section "Connect Your Accounts":
    slot "GitHub Production":
      chip "Asked for" accent=warning
      button "Login" primary
  row:
    button "Revoke All Access"
    spacer
    text "To save: log in to GitHub Production under Connect Your Accounts." size=small
    button "Save" disabled
annotation "Covering sets are grouped under the request;\nthe group stays amber until both checks pass" target="rail" position=left
```

</details>

Action: Alice keeps GitHub Read Access on and clicks **Login** for GitHub Production under Connect Your Accounts, where every service is connected; the request group adds no login control of its own. Her selections and original authorization context survive the provider round trip using the existing consent return behavior; no new state transport is prescribed here. Both status checks update live: the selection check follows every toggle, including turning the last covering set off, and the login check reads Connected after a successful provider login. If no covering set is on, Save stays disabled with “To save: turn on a permission set that allows GitHub Production.”; direct submission is also rejected. If no offered set covers the service, the group says “None of this agent's permission sets include GitHub Production, so you can't allow it here. An administrator can add one.”

**Step 6 — 09:30:15–09:30:44: provider login and return (State D)**

The existing third-party sign-in starts for service UUID `880e8400-e29b-41d4-a716-446655440010`, requests `repo user:email`, uses PKCE and protected state, and returns to the same consent request after successfully storing encrypted credentials. The virtual service scope is never a GitHub provider scope.

![State D: GitHub is connected and Save is enabled](wireframes/consent-ready.svg)

<details><summary>Wireloom source — State D</summary>

```wireloom
window "Consent Management":
  header:
    text "Agentic Identity Broker" bold
  panel:
    text "Data Analysis Assistant" bold size=large
  section "End Date":
    checkbox "Specific end date" label-right
    text "Until revoked" muted
  section "Agent Permissions":
    slot "Data Analysis Assistant is asking for GitHub Production" accent=success:
      text "Turn on at least one of these permission sets to allow it." size=small
      row:
        icon name="check"
        text "Connected" size=small
        spacer
        icon name="check"
        text "Permission set on" size=small
      slot "→ GitHub Read Access" accent=success:
        toggle "GitHub Read Access" on
      slot "→ GitHub Issue Triage" accent=success:
        toggle "GitHub Issue Triage" off
    slot "Identity Access":
      chip "Required"
      chip "Corporate Identity"
  row:
    button "Revoke All Access"
    spacer
    button "Save" primary
```

</details>

Action: Alice clicks **Save**. Connect Your Accounts is absent because every selected service is now connected.

**Step 7 — 09:30:45: save and continue the original request**

```http
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants?session_token=SYNTHETIC_JWE HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Content-Type: application/json

{"granted_permission_sets":{"770e8400-e29b-41d4-a716-446655440002":["880e8400-e29b-41d4-a716-446655440011"],"770e8400-e29b-41d4-a716-446655440001":["880e8400-e29b-41d4-a716-446655440010"]}}

HTTP/1.1 201 Created
Content-Type: application/json

{"data":{"id":"990e8400-e29b-41d4-a716-446655440020","principal":"alice@example.com","agent_id":"550e8400-e29b-41d4-a716-446655440000","granted_permission_sets":{"770e8400-e29b-41d4-a716-446655440002":["880e8400-e29b-41d4-a716-446655440011"],"770e8400-e29b-41d4-a716-446655440001":["880e8400-e29b-41d4-a716-446655440010"]},"created_at":"2026-10-26T09:00:00Z","updated_at":"2026-10-27T09:30:45Z"},"redirect_url":"/oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&response_type=code&redirect_uri=https%3A%2F%2Fagent.example.com%2Fcallback&scope=openid%20offline_access%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub&state=af0ifjsldkj&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256&session_token=SYNTHETIC_JWE"}
```

The browser follows that server-built URL unchanged. Authorization authenticates the same JWE's
original expiry, principal and agent, compares the request excluding only `session_token` with the
sealed original URL, and re-resolves the scopes against the original UUID bindings. Only then do
the now-satisfied checks produce `302 Location: https://agent.example.com/callback?code=SplxlOBeZQQYbYS6WxSbIA&state=af0ifjsldkj`.
The continuation token is not sent to the callback or upstream. If `github` is reassigned after
Save but before this request, the result is `error=invalid_scope` at the validated client redirect,
with the original `state`, no code and no upstream redirect; neither current grant coverage nor a
usable replacement service can substitute for the original binding. Its description is
`requested service scope is not permitted`. A forged, expired or request/principal/agent-mismatched
continuation instead produces this failure branch of the same request (API-CONSENT; Proposed):

```http
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&response_type=code&redirect_uri=https%3A%2F%2Fagent.example.com%2Fcallback&scope=openid%20offline_access%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub&state=af0ifjsldkj&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256&session_token=SYNTHETIC_FORGED_JWE HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://agent.example.com/callback?error=access_denied&error_description=authorization+session+is+invalid+or+expired&state=af0ifjsldkj
```

No code is issued, no upstream authorize request is made, and no continuation JWE reaches the
callback. If `state` is absent, it is omitted from the error redirect. Invalid/unregistered redirects
are rejected before this branch and never followed.

**Step 8 — 09:30:47: code exchange and tool retry**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code&code=SplxlOBeZQQYbYS6WxSbIA&redirect_uri=https%3A%2F%2Fagent.example.com%2Fcallback&client_id=550e8400-e29b-41d4-a716-446655440000&code_verifier=dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_LOCAL_JWT","token_type":"Bearer","expires_in":3600,"refresh_token":"SYNTHETIC_REFRESH_2","scope":"openid offline_access https://broker.example.com/sessions/github"}
```

The response above illustrates FR-020's **Proposed visible-scope contract**, resolved during clarification but still requiring maintainer sign-off. Corresponding decoded synthetic token:

```json
{
  "header": {"alg":"ES256","kid":"3f1c2b4a-8d7e-4f60-9a1b-2c3d4e5f6a7b"},
  "payload": {
    "iss":"https://broker.example.com",
    "sub":"alice@example.com",
    "iat":1793093447,
    "exp":1793097047,
    "jti":"b2c3d4e5-f6a7-4b8c-9d0e-1f2a3b4c5d6e",
    "agent_id":"550e8400-e29b-41d4-a716-446655440000",
    "scope":"openid offline_access https://broker.example.com/sessions/github"
  }
}
```

Audience is absent in this example because no audience-adding claims policy is configured; this feature does not change existing audience validation. `iat` is 09:30:47 and `exp` is 10:30:47. The next tool call obtains GitHub's fresh access token and succeeds. A later local refresh rechecks GitHub only if its `scope` parameter names GitHub's virtual scope; a definitive failure then returns `invalid_scope` rather than silently restarting the loop. A refresh that omits `scope` or names no virtual scope performs no service check; the next GitHub exchange checks the service and, if it has become unusable, returns Step 2's challenge.

**Step 9 — Narrowing and the next scope-less refresh (Story 3, Scenario 1 variant)**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=SYNTHETIC_REFRESH_2&client_id=550e8400-e29b-41d4-a716-446655440000&scope=openid%20offline_access

HTTP/1.1 200 OK
Content-Type: application/json

{"access_token":"SYNTHETIC_NARROW_JWT","token_type":"Bearer","expires_in":3600,"refresh_token":"SYNTHETIC_REFRESH_3","scope":"openid offline_access"}
```

Decoded synthetic JWT payload: `{"iss":"https://broker.example.com","sub":"alice@example.com","agent_id":"550e8400-e29b-41d4-a716-446655440000","scope":"openid offline_access","iat":1793093507,"exp":1793097107,"jti":"b2c3d4e5-f6a7-4b8c-9d0e-1f2a3b4c5d6f"}`.
Audience remains absent as in Step 8. Narrowing applies to this access token only: the successor
`SYNTHETIC_REFRESH_3` keeps the original scope `openid offline_access https://broker.example.com/sessions/github`
(RFC 6749 §6). This refresh names no virtual scope, so it performs no service check. A subsequent
scope-less refresh with `SYNTHETIC_REFRESH_3` returns the full original scope, also without a
service check. A refresh with `SYNTHETIC_REFRESH_3` that names GitHub's scope again is not widening;
it rechecks GitHub and, if GitHub has become unusable, returns `400 invalid_scope` without consuming
that token. Only a scope outside the original refresh-token scope is widening and requires
interactive authorization.

**Effective-scope variant (Story 1, Scenarios 4/7; Story 3, Scenario 1)**: Set the GitHub requirement
to `require_all_scopes: true` with empty `required_scopes`, or remove explicit service requirements
while keeping declared permission sets. A valid session containing only `repo` cannot satisfy
selected GitHub Read Access (`repo user:email`), even though configured required scopes are empty.
The baseline may be usable, but Read Access's candidate usability is `unusable` and Save is disabled.
Choosing only Issue Triage (`repo`) enables Save; selecting Read Access disables it again until
provider login supplies `user:email`. Direct submission and a local refresh that names GitHub's
scope apply that same effective union and fail closed before writes/rotation. A successful full-scope login then permits Save,
protected re-entry, issuance and a successful exchange. Candidate scope lists are not exposed.

**Observable result**: One service-focused consent interaction restores the tool call without changing optional permission selections behind Alice's back. Variant: when expired GitHub credentials refresh successfully at Step 4, existing coverage permits proceeding without this login screen. With multiple service requests, the same completion rule applies to every requested service.

### Journey 2 — Open the scope URL and manage GitHub (Story 2, Scenarios 1–4)

**Step 1 — 10:05:00: Alice opens `https://broker.example.com/sessions/github`**

Authentication is supplied by the existing end-user authentication boundary. An unauthenticated visitor must sign in before seeing Alice's data. An authenticated unknown-service URL displays not found. The page's proposed detail read can represent an existing service without a session:

```http
GET /api/third-party/sessions/github HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{"data":{"service":{"id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"github","display_name":"GitHub Production","description":"Repository access for delegated agents","scope_url":"https://broker.example.com/sessions/github"},"session":null,"dependent_agents":[{"agent_id":"550e8400-e29b-41d4-a716-446655440000","display_name":"Data Analysis Assistant"}]}}
```

![State A: GitHub has no active session](wireframes/session-needs-login.svg)

<details><summary>Wireloom source — State A</summary>

```wireloom
window "Third-Party Sessions":
  header:
    text "Agentic Identity Broker" bold
  breadcrumb:
    crumb "Third-Party Sessions"
    crumb "GitHub Production"
  panel:
    text "GitHub Production" bold size=large
    text "https://broker.example.com/sessions/github" muted size=small
    status "No active session" kind=warning
    text "1 agent is waiting: Data Analysis Assistant"
    button "Login" primary
```

</details>

**Step 2 — 10:05:08: Alice clicks Login**

```http
GET /api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://github.example.com/login/oauth/authorize?client_id=synthetic-github-client&scope=repo%20user%3Aemail&state=SYNTHETIC_PROVIDER_STATE&code_challenge=SYNTHETIC_PKCE_CHALLENGE&code_challenge_method=S256&redirect_uri=https%3A%2F%2Fbroker.example.com%2Fapi%2Fthird-party%2F880e8400-e29b-41d4-a716-446655440010%2Foauth2%2Fcallback
```

The existing protected state and PKCE callback exchange produce a stored encrypted session and return Alice to `/sessions/github`. The recovery action URL in Journey 1 Step 2 enters this same sign-in and return flow directly. Starting here rather than at consent never creates a grant by itself.

**Step 3 — 10:05:31: the returned page shows the session (State B)**

![State B: GitHub is active with session actions](wireframes/session-active.svg)

<details><summary>Wireloom source — State B</summary>

```wireloom
window "Third-Party Sessions":
  header:
    text "Agentic Identity Broker" bold
  breadcrumb:
    crumb "Third-Party Sessions"
    crumb "GitHub Production"
  panel:
    text "GitHub Production" bold size=large
    text "https://broker.example.com/sessions/github" muted size=small
    status "Active" kind=success
    chip "Encrypted"
    text "Established: Oct 27, 2026 10:05 UTC"
    text "Access token expires: Oct 27, 2026 11:05 UTC"
    text "Refresh rejection: not observed"
    text "Dependent agent: Data Analysis Assistant"
    row:
      chip "repo"
      chip "user:email"
    row:
      button "Refresh"
      button "Terminate" accent=danger
```

</details>

**Step 4 — Manage and optionally disconnect**: Refresh uses the existing session action and updates displayed expiry on success. Terminate uses the existing confirmation and removes the session; the page returns to State A. If a later definitive refresh rejection makes an existing session unusable, its status and Login prompt replace the active status rather than claiming that stored refresh credentials are necessarily usable.

**Observable result**: If Alice stops at State B and her grant already covers the service, the next tool call succeeds without another agent-side OAuth interaction. Canonical and UUID URLs reach the same service page.

### Journey 3 — Corporate SSO never receives broker scopes (Story 3, Scenarios 2–3)

**Step 1 — Proxy configuration**: Use Journey 1's public URL with `oauth2_authorization_server.mode: "proxy"`. Alice's grant and GitHub session are usable. The client sends Journey 1 Step 4's authorization request.

**Step 2 — The broker verifies GitHub, then redirects upstream**

```http
HTTP/1.1 302 Found
Location: https://idp.example.com/oauth2/authorize?client_id=upstream-client-42&response_type=code&redirect_uri=https%3A%2F%2Fagent.example.com%2Fcallback&scope=openid%20offline_access&state=af0ifjsldkj&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256
```

Ordinary scopes and existing state/PKCE/redirect handling remain intact. Missing GitHub would have led to focused consent before this redirect.

**Step 3 — Refresh while GitHub is unusable**: GitHub's refresh token is now definitively rejected. The client sends:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=SYNTHETIC_UPSTREAM_REFRESH_1&client_id=upstream-client-42&scope=openid%20offline_access%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub
```

The broker forwards the refresh through its existing proxy path with only the ordinary scopes:

```http
POST /oauth2/token HTTP/1.1
Host: idp.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=SYNTHETIC_UPSTREAM_REFRESH_1&client_id=upstream-client-42&scope=openid%20offline_access

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_UPSTREAM_OPAQUE_TOKEN_2","token_type":"Bearer","expires_in":3600,"refresh_token":"SYNTHETIC_UPSTREAM_REFRESH_2","scope":"openid offline_access"}
```

The same successful upstream response reaches the client, including `SYNTHETIC_UPSTREAM_REFRESH_2`. The broker does not run a post-response service-usability veto, fabricate a virtual-scope grant in the response or alter upstream signed claims. An upstream failure likewise retains its existing proxy handling; no new broker service-usability error is introduced for proxy refresh.

**Step 3a — Invalid broker scope on proxy refresh (Proposed, API-PROXY-REFRESH-VALIDATION)**: The client instead requests `scope=openid%20https%3A%2F%2Fbroker.example.com%2Fsessions%2Funknown`. Before forwarding, the broker validates the syntax, resolves the agent through its existing client-resolution path, and finds no such service:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"invalid_scope","error_description":"requested service scope is not permitted"}
```

The corporate identity provider receives no request, so `SYNTHETIC_UPSTREAM_REFRESH_1` stays valid. A malformed scope such as `https://broker.example.com/sessions/github/` or a service the agent is not configured to use gets the same response. If the agent or service lookup fails, the broker returns `500 server_error`, also without an upstream call. A request with only ordinary scopes keeps the existing proxy path.

**Step 4 — Tool retry and recovery**: The client retries the GitHub tool using its renewed upstream credential. The broker still refuses GitHub exchange with Journey 1 Step 2's service-specific error and the gateway preserves the challenge and URL elicitation. Alice follows Journey 2's login and return flow (or Journey 1's interactive step-up if coverage is missing); only then does the next GitHub tool call succeed. Client-owned bounded retries prevent a silent refresh loop.

**Observable result**: Zero broker virtual scopes reach the corporate identity provider on either authorization or refresh. Proxy refresh preserves upstream rotation but does not attest to service usability; local issuance's stronger refresh check is not claimed for proxy mode.

### Journey 4 — Operator deployment and invalid scope boundaries (Story 4, Scenarios 1–4)

**Step 1**: The operator publishes `https://agentgateway.example.com/.well-known/oauth-protected-resource/mcp` and sets the optional `resource_metadata_url` field in the Agentgateway route's ExtProc `metadataContext` (`aib.tokenexchange.resource_metadata_url: "'https://agentgateway.example.com/.well-known/oauth-protected-resource/mcp'"`), next to `resource_uri`. The deployment guide shows how a route requiring GitHub announces `https://broker.example.com/sessions/github` in its initial challenge.

**Step 2**: A missing GitHub session produces Journey 1 Step 2's challenge. In the variant without metadata publishing/configuration, only `resource_metadata` is absent; the scope and recovery link are unchanged. The broker's own discovery document does not list these virtual scopes.

**Step 3**: The client requests the UUID scope instead; GitHub resolves identically, but emitted challenges use `/sessions/github`. An operator then renames the canonical ID to `github-production`. The UUID scope still identifies the same service; `/sessions/github` no longer identifies it, while a new challenge and the service page use `/sessions/github-production`. An otherwise valid local refresh that names the old canonical scope returns `400 invalid_scope` without consuming its refresh token; the client completes interactive authorization with the new challenge scope. A refresh that does not name it performs no service check and returns the granted scope strings unchanged. Existing signed tokens are not rewritten. If an old canonical ID is assigned to another service, it cannot rebind the original authorization context to that service; a refresh that names it is checked against that other service, and exchange never authorizes by scope string. Requesting `/sessions/unknown` fails as an invalid broker service scope. An agent not configured for GitHub cannot gain GitHub by requesting either form. `https://other.example.com/sessions/github` is never treated as this broker's service scope and cannot trigger GitHub permission granting; it remains subject to ordinary scope rules.

**Observable result**: An operator can demonstrate both metadata variants, while malformed or unauthorized service requests never silently become grants. The guide distinguishes client retry limits from broker behavior; implementing an MCP client or gateway metadata hosting service is outside this feature.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Define a broker-only virtual scope per configured third-party service: the configured public origin plus `/sessions/{identifier}`. Emit the canonical ID when present, otherwise the UUID; accept both current identifier forms. Known limitation (DEC-005): the canonical IDs `.` and `..` are emitted unchanged and are not reliably addressable after browser path normalization; [issue #446](https://github.com/zalando-incubator/agentic-identity-broker/issues/446) restricts them.
- **FR-002**: Recognize virtual scopes only under the configured broker public origin and the service-session path. Reject malformed, unknown or agent-unconfigured broker service scopes without creating a grant or forwarding them upstream. This includes proxy refresh: before forwarding a refresh that carries a broker-prefixed scope, validate syntax, resolve the agent through the existing client-resolution path and check service existence and eligibility; reject with `400 invalid_scope` (`requested service scope is not permitted`), or `500 server_error` on lookup failure, with no upstream call (Proposed, API-PROXY-REFRESH-VALIDATION). Do not derive trusted origins from request Host or user input. The `client_credentials` grant rejects every virtual scope with `invalid_scope`. Local impersonation exempts broker-prefixed scopes from the Agent `allowed_scopes` pre-check and, after rule authorization and the human consent check (`20261120-145501-human-impersonation-consent-status`, which already denies a grant-included service without a usable session with `invalid_grant`), applies the same syntax, existence, eligibility, coverage and usability checks, returning `400 invalid_scope` (or `500 server_error` on lookup failure or transient usability) without consent redirection; it rejects every virtual scope for an agent subject (ADR-SCOPES-REV2, approved 2026-11-25).
- **FR-003**: A virtual scope means the authenticated user needs a usable session for that service, covered by their selected grant and the agent's configured required provider scopes. Usability requires the same effective provider scopes as exchange: selected permission-set union intersected with the required-scope ceiling for an explicit fixed-scope requirement, or the full union for `require_all_scopes` and agents without explicit requirements. Preserve exchange's structural/inclusion/definition and empty-intersection denials. It does not independently grant provider scopes or choose permission sets.
- **FR-004**: A missing/unusable service session or insufficient service grant during token exchange MUST include the resolved service's canonical virtual scope alongside the existing appropriate recovery action. The scope is included only when the agent may request the service (listed in its service requirements, or, without requirements, covered by one of its declared permission sets), so a client is never directed to a scope its authorization request would refuse. Nonrecoverable errors MUST NOT acquire misleading service recovery information.
- **FR-005**: The gateway MUST propagate the broker-provided service scope into its existing 403 `insufficient_scope` challenge, preserve its recovery URL and URL-elicitation body, and include a configured protected-resource metadata URL when available. With ExtProc grant context enabled, a body-path delegation denial MUST carry the same challenge header with the unchanged `access_denied` denial body when the concurrent exchange returns `access_denied` with the same consent URL and a valid service `scope`; header-only denials carry none (ADR-SCOPES-REV2, approved 2026-11-25).
- **FR-006**: Recoverable service-session action links MUST return the signed-in user to that service's session page after provider login rather than the generic list. Grant-denial recovery MUST still take the user to consent rather than falsely imply login grants permission.
- **FR-007**: Interactive authorization MUST enforce all requested services in addition to permanent required services, preserving the original request and authenticated scope-to-UUID bindings through consent submission and subsequent browser authorize re-entry, and not permanently changing the agent configuration. Re-entry MUST validate the sealed context independently before code issuance or proxy redirect.
- **FR-008**: Verify usability with the same outcome as a real service call: use a currently valid token or attempt eligible expired-token refresh; require effective provider scopes (FR-003) and existing client-identity checks. Valid access with sufficient effective scopes and matching identity remains usable without a refresh token only when no rejection is recorded; absent refresh disqualifies a session once access expires. The broker MUST NOT predict refresh-token expiry. An observed terminal HTTP 4xx `invalid_grant` (excluding 429) MUST record `RefreshRejectedAt` under the existing lock and persist unusability for all session consumers immediately, even before access expiry (ADR 046). Transient failures MUST NOT persist false revocation or allow silent authorization. Interactive authorization reports them as `temporarily_unavailable`, and local refresh reports them as `server_error` without rotating the token.
- **FR-009**: Consent MUST expose server-derived requested service IDs and, for each one, the configured required scopes, verified baseline usability and each candidate set's supplied required scopes and effective-contribution usability against the same verified session snapshot; it MUST show one request group per requested service inside Agent Permissions: a header naming the agent and service with the instruction to turn on at least one covering set and live text status for login and selection, and every covering permission set nested under the header with a visual connector, so no per-card "covers requested" badge is needed. A set covering several requested services appears under the first group and is named in the others. Login stays in Connect Your Accounts, which always lists a requested service and labels it "Asked for"; the header adds no login control. The selection check MUST follow the live, unsaved selection, including an empty one, and the Save hint names exactly the unmet conditions in one sentence. Existing optional toggles MUST remain editable and no optional set may be auto-selected or locked by step-up.
- **FR-010**: Save/Approve MUST remain disabled with an accessible reason until each requested service is selected within at least one covering permission set, configured required scope coverage is satisfied, and its session is usable for the live selection's effective scope union. The UI combines baseline usability and every selected candidate's contribution usability; unselected unusable candidates do not block Save. The broker MUST freshly enforce the same rule on submitted grants before changing the grant or continuing authorization.
- **FR-011**: Provider login MUST retain the user's consent selections and original authorization context, then resume the same consent request. Successful Save MUST return a server-built original authorize URL carrying that same JWE as `session_token`; re-entry uses the sealed original request/bindings. Empty or repeated `session_token` values MUST be rejected by authorize, consent agent-detail and grant submission; only absence denotes standalone consent management. The consent APIs return `400 invalid_token` before mutation. After redirect validation, empty/repeated values or forged/malformed/expired or request/principal/agent-mismatched context returns `302` to that callback with `access_denied` and `authorization session is invalid or expired`; valid context with mismatched scope-to-UUID binding returns `302 invalid_scope` with `requested service scope is not permitted`. Echo the request's original `state` (omit if absent), issue no code, make no upstream authorize request, and never forward the continuation token upstream or to the client callback. Step-up MUST NOT silently alter the existing grant's expiry or unrelated optional selections.
- **FR-012**: Local refresh MUST NOT widen beyond the original refresh-token scope; adding a virtual scope requires interactive authorization and returns `invalid_scope` before rotation, without consuming an otherwise valid refresh token. Narrowing applies to the new access token only; the successor refresh token keeps the original scope (RFC 6749 §6), so a later refresh may request a previously narrowed-away scope again. Local refresh MUST check each virtual scope its `scope` parameter names against current service identity, eligibility, grant coverage and usability, returning `400 invalid_scope` on definitive failure and `500 server_error` on transient failure, both without consuming the refresh token. A refresh that names no virtual scope performs no service check; token exchange checks the service on every call. Existing revoked-grant errors retain their existing handling.
- **FR-013**: Strip virtual scopes from upstream authorization and refresh requests in proxy flows, retaining ordinary scopes and current protocol protections. Never add broker claims to an upstream signed token. Hybrid flows follow the local or proxy behavior chosen for the agent, not a third policy.
- **FR-014**: Virtual scopes MUST NOT appear in the broker's published discovery scope catalog. Clients learn them from challenges or operator route configuration.
- **FR-015**: Signed-in users MUST be able to open `/sessions/{canonicalId-or-UUID}` for service identity, session status/scopes/expiry, dependent agents, Login when absent/unusable, and existing Refresh and Terminate actions when applicable. Unknown services show not found; no-session is not unknown-service.
- **FR-016**: Session-page Login and direct recovery MUST return to the same service page, use existing provider authentication, and never implicitly grant an agent permission. Agent lists MUST be restricted to the authenticated user's relationships, not other users' activity.
- **FR-017**: Document scope syntax, route initial challenges, optional gateway metadata publishing, bounded client retries, URL recovery compatibility, and local/proxy differences. Hosting gateway metadata and implementing client retry logic are not broker responsibilities in this feature.
- **FR-018**: Preserve existing refresh concurrency, rotation, reconnect precedence, and update-only termination guarantees when persisting unusability. An older refresh failure MUST NOT invalidate credentials established by a newer successful reconnect.

- **FR-019 (Proposed; DEC-001)**: Only service UUID scopes are durable across canonical-ID renames. Resolve only current canonical IDs and UUIDs; do not retain historical aliases. Emit the current canonical scope after rename. A local refresh that names a former canonical scope MUST return `invalid_scope` without consuming an otherwise valid refresh token; clients must obtain a fresh challenge and interactively authorize the new scope. Preserve the originally resolved service identity in the sealed authorization continuation so canonical-ID reuse cannot redirect an in-flight authorization to another service. After authorize, granted virtual scopes are ordinary scope strings and are not persisted with a service identity; a refresh that names one resolves it against current service identities. Already-issued signed access tokens retain their normal expiry and are not rewritten.
- **FR-020 (Proposed; API-LOCAL-SCOPES)**: Broker-issued local access-token `scope` claims and granted token-response `scope` values MUST include the granted virtual scopes consistently, in the exact form the client requested. Refresh response and JWT `scope` equal the requested subset, or the refresh token's full scope when `scope` is omitted; the successor refresh token keeps the original scope (FR-012). Proxy responses MUST NOT manufacture virtual scopes or change upstream signed claims. Local impersonation tokens carry granted virtual scopes; impersonation issues no authorization code or refresh token.
- **FR-021 (Proposed; DEC-002, API-PROXY-REFRESH-VALIDATION)**: This release's proxy refresh first rejects invalid broker service scopes before forwarding (FR-002), then strips the valid virtual scopes and forwards the upstream refresh outcome through the existing proxy handling, preserving any returned rotated refresh token. Pre-forward validation checks syntax, service existence and agent eligibility only, never provider-session usability. Ordinary-scope-only requests keep their existing path. It MUST NOT add a post-upstream-response service-usability veto. A successful proxy refresh is not proof of broker service coverage/usability; subsequent service exchange and interactive authorization retain their checks, challenges and recovery. No parity with local refresh assurance is promised.

### Domain Model *(if applicable - document before API or database design)*

```mermaid
erDiagram
    Agent ||--o{ ServiceRequirement : "configures"
    ThirdpartyOAuth2Service ||--o{ ServiceRequirement : "is referenced by"
    Agent ||--o{ UserGrant : "receives delegation"
    UserGrant }o--o{ PermissionSet : "selects service coverage from"
    PermissionSet }o--o{ ThirdpartyOAuth2Service : "covers scopes for"
    ThirdpartyOAuth2Service ||--o{ UserSession : "has per-user sessions"
    AuthorizationRequest }o--o{ ThirdpartyOAuth2Service : "requests temporarily"
```

```mermaid
sequenceDiagram
    participant Client as MCP client
    participant Gateway
    participant Broker
    actor Alice
    participant GitHub
    Client->>Gateway: Tool needs GitHub
    Gateway->>Broker: Exchange for resolved resource
    Broker-->>Gateway: Session/grant error with GitHub scope and action
    Gateway-->>Client: 403 insufficient_scope and URL elicitation
    Client->>Broker: Refresh with widened scope
    Broker-->>Client: Local invalid_scope, interactive required
    Client->>Broker: Authorize with union of scopes
    Broker-->>Alice: Consent with requested GitHub
    Alice->>GitHub: Login after choosing coverage
    GitHub-->>Broker: Provider callback
    Broker-->>Alice: Same consent request and selection
    Alice->>Broker: Save
    Broker-->>Client: Authorization continues
    Client->>Gateway: Retry bounded by client policy
    Gateway-->>Client: Tool result
```

**Entities and aggregates**:
- **Agent**: Owns service requirements; a request cannot add a service beyond this configured set.
- **ThirdpartyOAuth2Service**: Stable UUID with optional current canonical ID; only UUID scope URLs survive renames. No historical alias entity or alias lifecycle is introduced (FR-019).
- **UserGrant**: One user's delegation to one agent, including selected permission-set/service pairs and validity. Requested-service coverage is an additional submission invariant, not a new permanent mandatory requirement.
- **UserSession**: Existing principal/service session with encrypted credentials, provider scope and expiry. Definitive rejection changes usability; successful reconnect restores it. Storage representation is a design concern, not a new aggregate mandated by this specification.
- **Authorization request context**: Temporarily binds requested services to the existing principal, agent and original authorization request, including expiry.

**Value objects**: Virtual Service Scope (same-origin service URL), Requested Service Set (deduplicated resolved service identities), and Session Usability (verified ability to supply configured service access).

**Business-significant changes**: service session becomes unusable after definitive rejection; user reestablishes a usable session; user confirms coverage and resumes authorization. These are observable events, not a prescription for a new event system.

New domain terms require glossary additions during approved design; this specify phase does not modify `ARCHITECTURE.md`.

### Configuration Requirements *(if applicable - document before implementation)*

- Use existing `server.enduser.public_url` as the trusted scope/recovery origin and existing `oauth2_authorization_server.mode` for local/proxy selection, as shown in the journeys. No new broker mode or per-service virtual-scope configuration is proposed.
- Add an optional challenge protected-resource metadata URL as the ExtProc metadata field `aib.tokenexchange.resource_metadata_url`. The operator configures it on each Agentgateway route, as `contracts/extproc-challenge.md` §1 specifies. The URL must be an absolute `https` URL that is safe in a header. An invalid value is omitted from the challenge. There is no default value, no ExtProc YAML key and no broker key. It is not inserted into the broker chart.
- Update owning configuration documentation and examples for any added configuration, with defaults and precedence; update Helm only for changed chart-managed workload settings. The gateway metadata publishing requirement is optional in this draft (see Assumptions).

### API Requirements *(if applicable - design before database)*

- **API-001**: Propose the token-exchange error `scope` field, consent `requested_service_ids`, requested-service scope validation on authorization/refresh, and session-detail behavior for both identifiers with no session. The issue's proposed new read is `GET /api/third-party/sessions/{service}`; it is added alongside the unchanged UUID-only `GET /api/third-party/{serviceId}/session` (see `contracts/enduser-api.md`).
- **API-002**: Design complete request/response, authentication, validation and error examples in `api/enduser/openapi.yaml` before implementing. Publish matching end-user reference documentation. Apply project API/versioning rules; draft examples here do not constitute API approval or silently change versioning.
- **API-003**: Preserve successful ordinary authorization, current URL elicitation, error URI propagation, existing session actions, PKCE and grant-revocation behavior outside the proposed step-up changes. Do not add a broker-token-endpoint `WWW-Authenticate` response; the gateway owns that challenge.
- **API-004**: Proposed APIs, refresh behavior and ADR deviations require explicit maintainer approval at the pipeline's later approval gate. No admin API expansion is proposed by this draft.

### Database Requirements *(if applicable)*

- Persist definitive rejected-session usability so all broker replicas and background/session consumers agree, while preserving existing session identities, encrypted token storage and concurrency guarantees.
- Merged ADR 046's observed rejection, `UserSession.RefreshRejectedAt` with `requires_reauthentication`, represents this state (DEC-003). No `user_sessions` schema change is made.
- No schema change for virtual scopes. DEC-004's `service_scope_bindings` column on `authorization_codes` and `refresh_token_sessions` is withdrawn (2026-12-03); granted virtual scopes are stored only as ordinary scope strings, and scope-to-UUID bindings exist only in the sealed authorization continuation. Historical canonical-ID aliases and an alias table are outside this release's scope (FR-019).

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: A requested service never bypasses configured agent eligibility, grant validity, permission-set/service scope coverage, principal binding, service identity or token validation.
- **SR-002**: Use existing protected authorization context and vetted cryptographic mechanisms. Reject forged, expired, wrong-user and wrong-agent context; do not trust browser-supplied requested-service lists.
- **SR-003**: Interactive authorization, local service-scoped refresh and actual service exchange MUST fail closed if eligibility, service resolution, coverage or usability cannot be verified. Preserve unrelated user grants/sessions on failed input and distinguish transient inability to verify from definitive invalidation. Proxy refresh fails closed on service resolution and eligibility before forwarding, then strips broker-only scopes, but makes no broker service-usability assertion (FR-021); a successful upstream refresh never bypasses the later service checks. When a requested service is not selected, its unverifiable usability does not make the request fail with `temporarily_unavailable` or `server_error`; the not-selected outcome applies first.
- **SR-004**: Construct scope and recovery URLs from configured public origin and resolved service identity; preserve same-origin return-target validation and safe challenge serialization. Neither provider credentials nor arbitrary request values may become challenge headers.
- **SR-005**: Record authorization denials and definitive usability transitions with structured, credential-free audit information. Do not expose tokens, provider secrets, or another user's service/agent relationships in pages, errors or logs.

### Frontend/Design System Requirements *(if applicable - document before implementation)*

- Preserve the consent page structure: agent header, End Date, Agent Permissions, Connect Your Accounts, Revoke and Save/Approve. Group each requested service's covering permission sets under a request header inside Agent Permissions without changing optional-toggle ownership.
- Reuse the existing session card content, confirmation and actions for the service page. Explain no session, unusable session, not found, loading and retryable failure distinctly.
- Use the repository design system and semantic tokens; retain WCAG 2.1 AA, keyboard operation, screen-reader explanations of disabled submission, and the existing light theme. The application has no dark theme today; this feature adds no design-system component and does not introduce one. Mockup accents are explanatory, not permission to change the visual direction.
- Before implementation, review `web/src/design-system/docs/INDEX.md`, `COMMON_MISTAKES.md`, `DECISION_TREES.md` and `COMPONENT_PAIRING_GUIDE.md`. Application-specific request groups and detail composition do not require new universal components unless design demonstrates reuse.
- The ordered Wireloom source and generated SVG states above are specification assets. Future frontend acceptance tests must capture the corresponding meaningful UI states under the existing test conventions.

### Key Entities *(include if feature involves data)*

The domain model above defines Agent, ThirdpartyOAuth2Service, UserGrant, UserSession, permission-set coverage and request-local service requirements. Opening a scope link is service management, not a new grant entity or permission-set selection mechanism.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In the optional-service recovery acceptance journey, one successful focused consent interaction restores the failed operation on its first post-consent retry, with zero silent reauthorization loops.
- **SC-002**: In all consent coverage journeys, zero optional permission sets are auto-selected or newly locked; every requested service has an explanation and a visible unsatisfied-condition reason before submission can proceed.
- **SC-003**: Both identifier forms let a signed-in user recover a missing service session and reach that same service's active-session page after one successful provider sign-in, without navigating through the generic list.
- **SC-004**: Across local issuance journeys, every refresh that names a virtual scope either verifies that service's current coverage/usability or refuses success; no scope-widening attempt silently grants additional service access.
- **SC-005**: Across all proxy authorization and refresh journeys, zero broker-only scopes reach upstream identity providers and zero unauthorized services become granted through crafted service scopes.
- **SC-006**: Both deployment variants (with and without gateway metadata publishing) preserve an actionable service recovery link and service scope; an operator can follow the documented initial-challenge example without publishing broker service scopes in discovery.

## Assumptions

- The scope and step-up behavior described in the issue's MCP 2026-07-28 references is the intended interoperability target. This phase does not implement a client or infer additional requirements from external branch artifacts.
- Gateway metadata publishing is optional, as proposed in the issue's Operators section; when configured its URL is included in challenges. No mandatory publication requirement is added. A new consent Deny/Decline action is out of scope, as the issue explicitly proposes; users can leave the page and client-owned bounded retries terminate further attempts.
- Q1–Q3 are resolved in Clarifications and FR-019–FR-021: UUID-only rename durability, visible local virtual scopes, and proxy refresh stripping plus subsequent recovery without a post-response veto. These are Proposed choices awaiting maintainer sign-off, not approvals. Alias compatibility and stronger proxy refresh assurance are outside this release.
- Restricting the canonical IDs `.` and `..` is outside this release (DEC-005). [Issue #446](https://github.com/zalando-incubator/agentic-identity-broker/issues/446) owns that validation change, its migration check and its Admin API change.
- Scope changes, new APIs, persistent unusability and recovery return-page changes are consequential proposals. In particular, [Accepted ADR 044](../../adrs/044-service-specific-session-recovery-url.md) currently fixes the return to `/sessions` and says provider refresh rejection leaves the stored session unchanged. This feature changes both; [ADR 048](../../adrs/048-service-session-recovery-return.md) supersedes only those clauses. The merged accepted ADR 044 is not edited in place.
- Existing [ADR 016 authorization-context integrity](../../adrs/016-authorization-session-anti-spoofing.md), [ADR 014 local issuance](../../adrs/014-oauth2-server-mode.md), [ADR 035 root-mounted SPA](../../adrs/035-root-mounted-spa.md), [ADR 038 refresh concurrency](../../adrs/038-proactive-token-refresh.md) and current consent return behavior remain constraints. ADR 037's consent-selection decision is currently Proposed; this draft does not promote it to Accepted.
- Every numbered acceptance scenario must receive its own complete-journey acceptance test during implementation preparation, including resolved Story 3 Scenarios 3–4 and the Story 4 Scenario 2 rename/recovery variants. No implementation or tests are added in this phase.
