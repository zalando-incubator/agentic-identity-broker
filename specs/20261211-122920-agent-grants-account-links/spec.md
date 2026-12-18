# Feature Specification: Agent grants and service-account links

**Feature Branch**: `speckit/issue-472`

**Created**: 2026-12-11

**Status**: Draft

**Input**: Issue #472 — “feat: agent grants and service-account links (an agent acting as itself)”. Requirements use the supplied issue title and body, including the 2026-12-11 revision. Parent design: [#478](https://github.com/zalando-incubator/agentic-identity-broker/issues/478), read as supporting feature data; issue comments and the closed, unmerged #584 are not requirements sources.

## Clarifications

### Session 2026-12-11

- Q: What should happen when a mandatory permission set has only optional effective capabilities and the administrator selects none? → A: (Accepted by mjungsbluth on 2026-12-11: https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7620922222) Reject the write until the administrator explicitly selects at least one effective capability from that set.
  - Rationale: Preserves the existing nonempty granted-set invariant without silently granting optional access. The same invariant applies to an explicitly selected optional set after mandatory filling; no optional capability is chosen automatically. This resolves FR-006 and makes empty-selection validation testable without changing existing human grant semantics.
  - Alternative: Store the mandatory set with an empty capability list; grants no access from that set but changes the shared granted-entry invariant and its consumers.
  - Alternative: Automatically select every effective capability in the mandatory set; keeps entries nonempty but grants optional access the administrator did not choose.

### Planning 2026-12-11

- Requirement change (Domain Events): Self-grant audit records are post-commit audit records with string event identifiers. They are not typed domain events of the owner-visible ledger, and they carry no `principal` attribute.
  - Reason: The self-grant's principal is the agent UUID's text. A ledger row or `principal` attribute would attribute the record to a human whose principal has the same text, which FR-016 and SR-001 forbid. The details are in [contracts/observability.md](contracts/observability.md).

### Remediation 2026-12-11

- Requirement change (FR-007, I1): A strong validator identifies both the grant incarnation and its version; delete/recreate never reuses a validator. Reason: a stale administrator must not mutate a different grant. Scenario 1.4 and Journey 1 include the recreated-grant case. Proposed API detail A1.
- Requirement clarification (FR-004, review F1): Eligibility includes the same service-requirement filter as human consent. Reason: self-grants must not select capabilities human consent considers outside the agent's allowed services. An omitted service-requirement list preserves the existing unrestricted behavior.
- Requirement clarification (FR-013, review F2): Write-time ceiling feedback uses the raw granted-capability scope union, even if an agent's required scopes would cap runtime access. Reason: retain the issue's whole-capability ceiling check; runtime `servicescope.Cover` remains authoritative in #473. This is an explicit distinction, not a second runtime coverage rule (choice awaiting sign-off; ADR1 has Status Accepted).
- Requirement clarification (DB-003, I2/U1): Current definitions bypass caches under write coordination, and all linked ceilings are checked from one shared snapshot; later tightening remains permitted. Reason: sequential independent reads could validate a combination that never existed. Proposed concurrency decision D2.
- Requirement change (DB-002, review F4 alternative): An agent-kind session must reference an existing owning Agent by its canonical UUID principal and cascade on owner deletion. Reason: permit production-schema isolation fixtures without ownerless machine state; no machine-session writer is enabled. Proposed schema decision D1.
- Terminology clarification (review F7): Agent Grant is the canonical term; self-grant names its admin resource. Principal Kind is stored owner identity, not impersonation Subject Category or Service Account Kind. Reason: prevent routing/authentication classification from being confused with storage ownership.

### Review remediation 2026-12-11

- Requirement change (DB-004, analysis U1; Proposed D3): Require a drained/stopped-broker upgrade across 059–061, with no kind-unaware/kind-aware coexistence. At schema 061 binary rollback requires a compatible kind-aware binary; restarting an old binary requires stopped-broker cleanup/preflight and full guarded schema rollback to 058. Reason: old inserts failing does not isolate old readers/deleters. This explicitly trades availability and rollback flexibility for same-text identity isolation.
- Design clarification (DB-002, review F3, retain-schema alternative; Proposed D1/ADR1): Retain canonical existing-Agent session ownership/FK/cascade now, and require #473 to inherit it or supersede it with an ADR/migration. Reason: DB-002/FR-016 require session isolation against the production schema; this is a deliberate future ownership commitment, not permission to enable a session writer.
- Design clarification (DB-003, review F2; choice awaiting sign-off, ADR1 has Status Accepted): Every capability-model writer's locked checks use storage-backed definitions; cached runtime/read-only resolution remains. Human pre-lock session/provider checks and bounded rechecking retain their behavior. Reason: a shared lock does not make cached invariant inputs current.
- Terminology clarification (review F5): Rename affected internal account-link checker, methods, fields and sentinel to link vocabulary without compatibility aliases. Reason: Account Link is the canonical domain term; internal Go names are not an external compatibility contract.
- Contract clarification (API-004, review F7): Clients treat returned ETags as opaque and copy them unchanged; composition/CAS/snapshot details belong to the design, not the public contract. Reason: preserve observable concurrency guarantees without committing clients to storage mechanisms.
### Plan direction 2026-12-11

- Requirement change (FR-014, SR-002, analysis I1; maintainer direction): A linked service account whose kind this release does not support refuses the whole grant write with `400` naming the service, checked for every linked account independently of the required scopes and the selection. Containment returns an error for such a kind instead of a missing-scope list. Reason: an empty missing-scope list for a scope-less service was indistinguishable from success; the database accepts any non-empty kind, so fail closed. Covered by the Proposed admin contract A1 (research R8).

### Strong-validator and review alignment 2026-12-11

- Requirement change (FR-005/FR-007/API-004, analysis I1; Proposed A1): Self-grant GET/PUT always return saved UUID references in stored order with deterministic encoding; ignore canonical-reference preferences and omit preference-applied/vary headers. Canonical input references remain accepted. Reason: canonical responses could change on a permission-set rename without a grant revision, invalidating a strong ETag. Main alternative: representation-aware validators tracking referenced names while preserving incarnation-safe CAS.
- Design decision (review F4; Proposed D4/ADR1): `(GrantID, Version)` is the authoritative persisted revision, not `updated_at`; #473 must bind agent permits/results to the pair. Existing human runtime/wire projections remain unchanged here. Reason: timestamps may collide within one clock tick. Main alternative: timestamp revision authority with that collision risk.
- Requirement alignment (DB-004, review F1): Reserve migrations 059–061 after accepted `058_capability_metadata`, target Admin API 4.2.0 after 4.1.0, and roll back only this feature to schema 058. Reason: preserve accepted ADR `20261211-142229-capability-object-metadata`; never resequence its released migration.
- Design confirmation (DB-002, review F5; Proposed D1/ADR1): Retain the canonical Agent session-owner FK/cascade now as the review's alternative. Reason: same-text session isolation must exercise production-shaped agent rows. #473 inherits this binding ownership constraint or needs a superseding ADR/migration; no agent session writer is enabled. Main alternative: human-only session CHECK and defer the generated owner column to #473.
- Terminology clarification (review F7): User Delegation (UserGrant) and Resolved Grant remain human-kind runtime concepts in this feature. Administrative self-grant does not change Self-Agent Issuance under `045-agent-subject-impersonation`. Reason: a shared persisted record does not enable its use by runtime consumers.

### Selection, ownership and review consistency 2026-12-11

- Requirement clarification (FR-007, U2): Effective no-op equality ignores permission-set and capability array order; after full validation and precondition checks, equal membership/expiry preserves the saved arrays, bytes, timestamps and revision. Reason: reordering unchanged declarations must not create a grant mutation or invalidate a saved-body replay.
- Requirement clarification (FR-012, F3 alternative): A mandatory ServiceRequirement alone does not require an account link; only a mandatory capability in a granted set does. Reason: preserve the issue's selected-capability rule and existing ServiceView semantics, without adding link prerequisites for optional or unselected capabilities. Alternative: independently require every mandatory service to be linked; not selected because it expands write restrictions.
- Requirement clarification (FR-015, F2; Proposed D5/ADR1): #473 must treat saved membership as an upper bound and authorize only its intersection with current EffectiveForAgent eligibility, links and ceilings, subject to expiry/current mandatory conditions; any mismatch denies requested access until repair rather than silently trimming or auto-filling. Reason: make stale-grant precedence explicit while preserving incident changes. Main alternative: defer precedence to #473's ADR; rejected because denial-until-repair would remain unspecified.
- Design clarification (D4, F1): ADR1 explicitly supersedes `048-authzen-delegation-pip` §10 for #473's agent-kind revision binding only. Reason: its timestamp-based binding conflicts with the pair mandated here; existing human bindings and all other identity/scope checks remain unchanged.
- Terminology clarification (F5): Label these post-commit signals Audit Records, not Domain Events, and require Principal/UserGrant/Grant Context glossary revisions plus Grant Revision in both architecture and shared agent guidance. Reason: persisted revision authority does not change current human wire projections.

### Architecture review remediation 2026-12-17

- Contract clarification (FR-018/SR-004, F1): Rejection diagnostics include `agent_id` only after the lifecycle service resolves the target agent; earlier selection-reference failures include only the closed rejection reason. Malformed bodies and malformed `If-Match` headers return `400` without a rejection record. Reason: [selected remediation proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7789645882).
- Requirement clarification (API-004/SC-002, F2): Unknown or invalid selection references return `unknown or invalid permission set reference <ref>` or `unknown or invalid capability reference <ref>`, naming the actual entity kind rather than a grant. Reason: [selected remediation proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7789645882).
- Design clarification (F4): Selection-reference syntax classification uses a type-neutral UUID parser, not `GrantID`; grant ETag parsing continues to use `GrantID`. Reason: [selected remediation proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7789645882), consistent with `013-strongly-typed-entity-ids`.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario is a separate future E2E scenario with a 1:1 mapping in `tests/e2e/`. These journeys finish at administrator-visible grant, agent, or isolation outcomes; successful machine token exchange belongs to #473.

### User Story 1 - Grant an agent capabilities for its own use (Priority: P1)

An administrator grants an agent access using the same permission sets and capabilities used for human delegation, without inventing a human identity or asking someone to consent for the machine.

**Why this priority**: This establishes who may delegate to a machine and exactly what was delegated, the central missing administrative capability.

**Independent Test**: Starting with an agent and suitable service-account links, create, read, replace, and delete its self-grant, observing explicit capability selections and expiry.

**Acceptance Scenarios**:

1. **Given** an agent declaring a mandatory set with a mandatory capability and an optional set with mandatory and optional capabilities, and links covering their services, **When** an administrator requests the optional set and one optional capability, **Then** the stored grant includes the mandatory set, its mandatory capability, and the selected optional set with both its mandatory capability and the requested capability.
2. **Given** an agent with a valid self-grant, **When** an administrator reads it with and without a canonical-reference preference, renames a referenced permission set's canonical ID, reorders unchanged agent permission-set declarations and the sets' capability entries, then reads and sends the saved UUID body unchanged with its ETag as a replacement, **Then** every response retains identical saved UUID bytes, ETag, selections and validity; explicitly requesting already-mandatory entries does not duplicate or expand them, and no preference-applied/vary header is returned.
3. **Given** an agent restricting a declared set to a subset of its capabilities, **When** an administrator requests an undeclared set or a capability outside that effective subset, **Then** the write is refused and the previous grant remains unchanged.
4. **Given** a self-grant and its strong ETag, **When** one administrator changes the grant and another attempts replacement or deletion with the earlier ETag, **Then** both stale operations fail without changing the new grant; after deletion and recreation, the previous incarnation's ETag also fails on both replacement and deletion, even when the new grant has identical contents and a version starting at 1. A replacement or deletion without `If-Match` is allowed under last-writer-wins semantics.
5. **Given** an agent with no grant, **When** an administrator creates a time-limited grant, reads it after its validity ends, and deletes it, **Then** the stored expiry remains inspectable until deletion and the grant is absent afterward; creating a grant without `valid_until` instead establishes indefinite validity.
6. **Given** a human caller without administrator access, **When** they attempt to create, read, replace, or delete an agent's self-grant through the user-facing server or the protected admin entry point, **Then** no operation exposes or modifies the self-grant.
7. **Given** a mandatory permission set with only optional effective capabilities, **When** an administrator writes a grant selecting none of them, **Then** the entire write fails with a validation error identifying that set and leaves any previous grant unchanged; explicitly selecting one eligible capability permits an otherwise-valid write containing that ID only for that set.
8. **Given** an optional permission set with only optional effective capabilities, **When** an administrator explicitly selects that set with no capability IDs, **Then** the entire write fails identifying that set without partial mutation; omitting the set leaves it ungranted, while explicitly selecting one eligible capability stores only that ID for the set.

### User Story 2 - Choose the service account on the agent (Priority: P1)

An administrator explicitly chooses which account an agent uses at each service. The choice is part of the agent definition, separate from the grant of capabilities.

**Why this priority**: Explicit account selection makes the credential's blast radius reviewable and prevents new service accounts from silently changing existing agents.

**Independent Test**: Create an agent with links, read it, change links by ordinary update and External ID reconciliation, then remove the final link and delete the formerly linked account.

**Acceptance Scenarios**:

1. **Given** two accounts on one service, **When** an administrator creates an agent with one service-to-account link and subsequently reads, updates, and reconciles that agent by External ID, **Then** each operation preserves the agent UUID and reflects precisely the links in the desired definition; a replay of an identical reconciliation is unchanged.
2. **Given** a service with exactly one account, **When** an agent is created without a link, **Then** no account is selected automatically; an explicit link to a missing account or an account belonging to another service is refused without a partial agent write.
3. **Given** an agent with a grant using a linked account, **When** an administrator changes the link to another existing account of that service with a smaller ceiling, or removes the link, **Then** the agent update succeeds and the grant's stored capability selections do not change.
4. **Given** an agent linked to an account even without an active self-grant, **When** an administrator tries to delete that account, **Then** deletion returns a conflict; after all referencing agents remove the link, deletion succeeds.
5. **Given** an agent linked to an account, **When** the account's canonical name changes, **Then** the agent still references the same account UUID and no grant rewrite is needed solely for the rename.

### User Story 3 - Catch unusable grants without blocking incident changes (Priority: P1)

An administrator receives useful feedback when writing a grant, but can always tighten an account ceiling or remove an agent link without first repairing grants.

**Why this priority**: Early validation prevents configuration mistakes while keeping emergency reductions of access possible.

**Independent Test**: Attempt grant writes with missing mandatory links and insufficient ceilings, repair the configuration, save successfully, then tighten the configuration and inspect the unchanged grant.

**Acceptance Scenarios**:

1. **Given** a granted set containing a mandatory capability that requires a service with no account link, **When** an administrator writes the grant, **Then** the write is refused with the affected service identified; adding its explicit link permits a valid rewrite.
2. **Given** a selected optional capability requiring an unlinked service and no mandatory capability requiring that service (including when the service has a mandatory Agent ServiceRequirement), **When** an administrator writes the grant, **Then** the write succeeds and preserves the capability selection without creating a link or selecting an account; that unlinked service cannot supply an agent token in #473.
3. **Given** linked flat-scope accounts, **When** any granted capability requires a scope missing from the corresponding account ceiling, **Then** the entire grant write fails naming the service, even if a provider might consider a listed scope broader; adding the exact missing scope permits the write.
4. **Given** a valid saved grant, **When** an administrator adds an optional capability to a set or broadens an agent declaration, **Then** reading the grant still returns the exact capability IDs saved earlier, not the new capability.
5. **Given** a saved grant, **When** the agent declaration drops a granted capability or introduces a new mandatory capability, **Then** the agent change succeeds and the saved grant is not automatically repaired; the administrator can explicitly rewrite it to the current declaration. Request-time denial until repair is #473's responsibility.
6. **Given** a saved grant whose access fits its account, **When** the ceiling is lowered or a granted capability's service scopes are widened beyond that ceiling, **Then** the permitted configuration change succeeds without silently rewriting the grant; a subsequent grant write is refused until links, ceiling, or selections are repaired. Request-time protection belongs to #473.

### User Story 4 - Keep human and agent identities separate (Priority: P1)

A human whose principal happens to be the text of an agent UUID keeps their own grants and sessions. Neither identity can read, overwrite, revoke, or borrow the other's state.

**Why this priority**: Reusing the existing records must not turn a textual identity collision into cross-principal access.

**Independent Test**: Use identical principal text for a human and an agent, exercise self-grant management and human consent/session management, and verify independent stored state and human-facing results.

**Acceptance Scenarios**:

1. **Given** an existing human grant whose principal text equals an agent UUID, **When** an administrator creates, replaces, and deletes that agent's self-grant, **Then** the human grant remains unchanged, and the two grants can coexist for the same target agent.
2. **Given** human-kind and agent-kind grant/session records sharing principal text and service or target identifiers, **When** the human lists grants, loads consent, lists sessions, or revokes their own grant/session, **Then** only human-kind records are visible or changed; no machine credential or agent grant is used.
3. **Given** grants and sessions created before principal kinds existed, **When** the system is upgraded and those records are accessed through existing human flows, **Then** every existing record remains human-kind regardless of its principal text and continues to resolve independently of new agent-kind records.

### Edge Cases

- Mandatory means mandatory within each granted set; an unselected optional set does not cause a missing-link failure solely because that set contains mandatory capabilities. A mandatory Agent ServiceRequirement alone does not require a link: an optional granted capability for that service may remain unlinked, and a service used only by an unselected optional set contributes no required link. ServiceRequirements still govern eligibility and runtime coverage, not this capability-derived link prerequisite.
- If an agent entry omits its capability list, start with every capability of that set, apply existing mandatory-tightening rules and the human-consent service-requirement filter. With explicit service requirements, a capability needing any service outside them is ineligible; without service requirements no such filter applies. The saved grant still holds explicit IDs, never a live “all capabilities” marker.
- A capability needing several services requires links for all of them when it is mandatory in a granted set. Optional capabilities may reference unlinked services; ceiling checks still apply to every service that is linked.
- The same capability granted through several sets contributes its scopes once to the per-service union; a larger ceiling does not add capabilities to the grant. For write feedback, selected scopes `[read, write]` still require an account ceiling covering both even when agent required scopes would cap runtime access to `[read]`.
- A scope-less service has an empty required scope set, so containment is vacuous, but a mandatory capability still requires an explicit link to it. Vacuous containment never applies to a linked account whose kind this release does not support: such a link refuses the grant write, naming the service.
- Flat scopes containing a colon remain literal strings. A spelling such as `issues:write` does not itself select an ordered permission grammar.
- Unknown references, duplicate selections, invalid UUIDs, malformed/weak ETags, and expiry values that are not valid future timestamps are validation failures, with no partial mutation. An expired grant remains administratively readable and deletable, but replaying its past expiry is not a valid new grant write.
- Grant deletion does not remove agent links or delete service accounts; account deletion remains protected by links even if the grant is expired or absent.
- Concurrent link creation and account deletion must not leave a dangling link; concurrent grant writes and capability/account changes must not commit a grant checked against an inconsistent combination of definitions.
- After mandatory filling, every granted set must contain at least one capability ID. A mandatory set with only optional effective capabilities requires an explicit selection, as does an explicitly selected optional set with no mandatory capabilities. Neither an empty stored entry nor automatic selection of optional capabilities is allowed.

## Concrete Example Journeys *(mandatory)*

All names, UUIDs, times, and ETags below are synthetic. ETags are opaque to clients: copy the complete returned value rather than parsing or constructing it. New members and self-grant exchanges are the proposed contract to be formalized in `api/admin/openapi.yaml` before implementation; existing agent, account, and error conventions are retained. No credentials or JWTs are produced by these administrative flows. No UI change is proposed, so no wireframe sequence applies.

### Shared cast and setup

Administrator Morgan is authenticated and authorized by the trusted admin proxy, which strips caller-supplied identity headers. Agent `triage-bot` has UUID `550e8400-e29b-41d4-a716-446655440000` and External ID `platform/triage-bot`. Human principal `550e8400-e29b-41d4-a716-446655440000` is a distinct, human-kind identity.

| Object | UUID | Definition |
| --- | --- | --- |
| Platform service | `880e8400-e29b-41d4-a716-446655440010` | Flat scopes `read`, `write`, `drive`, `drive.readonly` |
| Triage account | `990e8400-e29b-41d4-a716-446655440020` | Platform account `platform-triage`, kind `jwt_bearer`, ceiling `[read, write, drive]` |
| Reader set | `770e8400-e29b-41d4-a716-446655440001` | Mandatory for triage-bot; contains mandatory Read |
| Operator set | `770e8400-e29b-41d4-a716-446655440002` | Optional for triage-bot; contains mandatory Read and optional Write |
| Read capability | `660e8400-e29b-41d4-a716-446655440001` | Platform `[read]` |
| Write capability | `660e8400-e29b-41d4-a716-446655440002` | Platform `[write]` |

Relevant existing configuration excerpt, with unrelated required configuration omitted:

```yaml
server:
  admin:
    public_url: "https://admin.broker.example.com"
    authentication:
      preauth:
        principal_header_name: "X-Remote-User"
```

The configured admin authority is used in each `Host` header below; the trusted proxy supplies `X-Remote-User: morgan@example.com`. These settings do not grant administrator privilege: the proxy enforces that boundary. This feature introduces no new runtime setting.

### Journey 1 — Link the agent, grant, inspect, and revoke (Stories 1 and 2; Scenarios 1.1–1.5, 2.1, 2.4–2.5)

**Step 1 — 09:00: Morgan sets the agent's explicit account choice.** The agent already declares the Reader and Operator sets from the cast. An ordinary agent replacement includes the following full relevant definition; no grant field carries account links.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "display_name": "Triage bot",
  "description": "Triages platform issues",
  "external_id": "platform/triage-bot",
  "permission_sets": [
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory"},
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440002", "requirement_type": "optional"}
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440010": "990e8400-e29b-41d4-a716-446655440020"
  }
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "display_name": "Triage bot",
  "description": "Triages platform issues",
  "external_id": "platform/triage-bot",
  "permission_sets": [
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory"},
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440002", "requirement_type": "optional"}
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440010": "990e8400-e29b-41d4-a716-446655440020"
  },
  "created_at": "2026-12-11T08:00:00Z",
  "updated_at": "2026-12-11T09:00:00Z"
}
```

The same map is accepted on agent creation and External ID reconciliation. Renaming `platform-triage` does not affect the UUID link.

**Step 2 — 09:01: Morgan adds optional access until January.** Morgan requests only the optional Operator set and Write. Read and the mandatory Reader set are included automatically.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440002"]
    }
  ],
  "valid_until": "2027-01-11T09:01:00Z"
}

HTTP/1.1 201 Created
Location: /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant
Content-Type: application/json
ETag: "aa0e8400-e29b-41d4-a716-446655440030:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001"]
    },
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001", "660e8400-e29b-41d4-a716-446655440002"]
    }
  ],
  "valid_until": "2027-01-11T09:01:00Z"
}
```

**Step 3 — 09:02: Morgan reads the entire selection.**

```http
GET /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "aa0e8400-e29b-41d4-a716-446655440030:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001"]
    },
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001", "660e8400-e29b-41d4-a716-446655440002"]
    }
  ],
  "valid_until": "2027-01-11T09:01:00Z"
}
```

Repeating this GET with `Prefer: reference-id=canonical` returns identical UUID body bytes and the same ETag, with no `Preference-Applied` or preference-related `Vary`. Morgan renames the Reader set's canonical ID from `reader` to `platform-reader` using the existing permission-set update, keeping its UUID and capabilities. Another GET still returns exactly these bytes and ETag, including under that preference. Sending the original saved UUID body back with `If-Match: "aa0e8400-e29b-41d4-a716-446655440030:1"` returns those same bytes and ETag, without requiring the administrator to strip mandatory entries. Morgan then reorders the agent's declarations to Operator before Reader and each set's unchanged capability entries in reverse order. GET still returns the original saved bytes and ETag. Replaying that body with its ETag performs full validation, compares membership independent of order and returns those same saved arrays/bytes, timestamps and revision without a mutation audit. A later replacement choosing only Reader returns `200 OK`, a representation containing Reader/Read only, and a different strong ETag, shown as `"aa0e8400-e29b-41d4-a716-446655440030:2"`.

**Step 4 — 09:03: another administrator tries a stale deletion, then Morgan revokes the grant.**

```http
DELETE /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
If-Match: "aa0e8400-e29b-41d4-a716-446655440030:1"

HTTP/1.1 412 Precondition Failed
Content-Type: application/json

{"error": "precondition failed", "message": "self-grant version does not match"}
```

```http
DELETE /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
If-Match: "aa0e8400-e29b-41d4-a716-446655440030:2"

HTTP/1.1 204 No Content
```

**Recreation check — another administrator recreates the deleted grant.** The same valid body returns `201` and a new strong ETag, for example `"bb0e8400-e29b-41d4-a716-446655440031:1"`. Both PUT and DELETE carrying `If-Match: "aa0e8400-e29b-41d4-a716-446655440030:2"` now return `412` and leave this new grant unchanged. Morgan deletes the new grant with its new ETag before continuing.

**Step 5 — Morgan attempts account deletion.** It still returns `409 conflict` because the link is on the agent, not the deleted grant. Morgan replaces the agent definition from step 1 with `service_account_links: {}`, then deletes the now-unreferenced account.

```http
DELETE /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts/990e8400-e29b-41d4-a716-446655440020 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 204 No Content
```

**Observable result**: Morgan has managed capabilities independently of credential routing, detected an outdated write, and removed the grant, link, and account in a safe order.

### Journey 2 — Repair missing links, ceilings, and empty selections (Stories 1–3; Scenarios 1.7–1.8, 2.2, 3.1–3.3)

**Step 1 — Start again from the shared cast, but with no links and no grant.** Morgan requests a mandatory-only grant. `{}` is sufficient when every mandatory set already has at least one mandatory capability, as Reader does.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "validation failed", "message": "mandatory capability requires an account link for service 880e8400-e29b-41d4-a716-446655440010"}
```

Having only one Platform account makes no difference. Morgan adds its UUID link as in Journey 1. An unknown account or one belonging to a different service is rejected instead of being selected.

**Step 2 — Morgan requests a new optional Drive-read capability.** In this variant, the Operator set and the agent's effective list also contain optional capability `660e8400-e29b-41d4-a716-446655440003` requiring Platform scope `drive.readonly`. The linked account ceiling is still `[read, write, drive]`.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "granted_permission_sets": [
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440002", "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440003"]}
  ]
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "validation failed", "message": "granted scopes exceed account ceiling for service 880e8400-e29b-41d4-a716-446655440010"}
```

**Step 3 — Morgan adds the exact `drive.readonly` scope to that account's ceiling and repeats step 2.** The write succeeds and stores Reader/Read plus Operator/Read/Drive-read, with no expiry. `drive` alone did not contain `drive.readonly`. If Drive-read instead needed a second, unlinked service and was optional, its selection could be saved, but that service would supply no token in #473.

**Step 4 — In a separate variant, Morgan must choose optional capabilities explicitly.** Reader is still mandatory for triage-bot, but its only effective capability, Read, is now optional at both the set and agent levels. Operator is optional and its only effective capability, Write, is also optional at both levels. The Platform account link and ceiling cover both capabilities. No grant exists initially.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "validation failed", "message": "select at least one capability for permission set 770e8400-e29b-41d4-a716-446655440001"}
```

Morgan explicitly selects Reader/Read but also selects Operator with `granted_capability_ids: []`. That write likewise returns `400` naming Operator (`770e8400-e29b-41d4-a716-446655440002`), and still stores no grant. Omitting the optional Operator entry permits the following write; selecting Operator/Write explicitly would instead grant that capability too.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "granted_permission_sets": [
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001"]}
  ]
}

HTTP/1.1 201 Created
Location: /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant
Content-Type: application/json
ETag: "aa0e8400-e29b-41d4-a716-446655440030:1"

{
  "granted_permission_sets": [
    {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440001"]}
  ]
}
```

**Observable result**: Morgan sees which service or permission set needs repair. No rejected write leaves a partial grant or an implicit account link, and no optional capability is granted without an explicit selection.

### Journey 3 — Change configuration, then explicitly repair the grant (Stories 2 and 3; Scenarios 2.3, 3.4–3.6)

**Step 1 — Start with the grant from Journey 1 step 2.** Morgan adds optional capability `660e8400-e29b-41d4-a716-446655440003` to the Operator set. Reading the grant still returns only the saved Read and Write IDs.

**Step 2 — Morgan tightens triage-bot's Operator declaration to Read only, and changes its account link to another Platform account with ceiling `[read]`.** Both valid agent changes succeed; the saved Operator/Write selection remains visible, not silently revoked or replaced. Removing the link altogether is also accepted.

**Step 3 — Morgan tries to resend the old grant.** The write is refused because Write is no longer an effective capability of the agent. Morgan deliberately replaces the grant with `{"granted_permission_sets": []}` after restoring a valid Platform link. The successful result contains mandatory Reader/Read only and no expiry; the optional Operator set is gone. If a capability is newly mandatory, rewriting similarly adds its explicit ID after link and ceiling validation.

**Step 4 — In a separate continuation from the original grant, Morgan lowers the account ceiling to `[read]`.** This is accepted even while the grant contains Write. Reading the grant still shows Write; another write asking for it fails the ceiling check. Widening a granted capability's scopes beyond the ceiling has the same repair requirement.

**Observable result**: Saved capability membership never grows implicitly and never prevents incident-driven tightening. Once #473 supplies the machine path, it must deny stale or newly out-of-ceiling access until repair; this feature does not itself enable that path.

### Journey 4 — Preserve a same-text human identity (Story 4; Scenarios 4.1–4.3; also Scenario 1.6)

**Step 1 — Before upgrade, a human has principal text `550e8400-e29b-41d4-a716-446655440000`, a Reader grant to triage-bot, and a Platform user session.** The operator drains requests and stops every old broker and broker job before applying migrations 059–061, accepting a planned availability interruption. Only schema-compatible kind-aware brokers start afterward; mixed-version coexistence is unsupported. Upgrade classifies both existing records explicitly as human; it does not inspect their UUID-looking text to guess a kind. Rollback at schema 061 requires a compatible kind-aware binary; a kind-unaware release may restart only after all brokers stop, agent-row cleanup/preflight succeeds and guarded schema rollback reaches 058 (research R18).

**Step 2 — Morgan writes triage-bot's self-grant as in Journey 1.** A second grant now exists for principal kind agent and the same principal text and target UUID. Human consent and session screens continue to show only the original human grant/session. A user-side attempt at the admin-only self-grant route never accesses the agent grant.

**Step 3 — The human revokes their own grant and disconnects their Platform session through existing human flows.** The agent's grant is unchanged. Conversely, Morgan's deletion of the self-grant does not delete or alter any human grant or session. Agent-kind session fixtures likewise remain isolated from human list, lookup, and deletion operations; obtaining machine sessions is left to #473.

**Observable result**: State belongs to the combination of kind and principal, never to principal text alone; neither identity borrows the other's capabilities or credentials.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Administrators MUST be able to create or replace, read, and delete exactly one self-grant per agent. Only the admin access boundary exposes these operations; agent grants never appear in end-user grant listings or consent results.
- **FR-002**: The self-grant's principal MUST be the target agent's UUID with explicit principal kind `agent`; callers MUST NOT be able to choose another principal or kind through this endpoint. Agent Grant is a distinct domain entity in the consent context, persisted as a `UserGrant` record, not a second unrelated grant store.
- **FR-003**: A write MUST accept optional permission-set and capability selections and optional `valid_until`, then add every mandatory agent permission set and every mandatory effective capability within each granted set. Explicitly naming mandatory entries MUST have no additional effect. Unselected optional sets MUST stay ungranted.
- **FR-004**: A write MUST reject a permission set the agent does not declare or a capability outside that set's effective agent entry. Effective eligibility and mandatory-tightening MUST follow the existing capability model, including the omission-means-all declaration rule and the same explicit service-requirement exclusions as human consent.
- **FR-005**: Every successful grant write MUST resolve and store explicit capability IDs per granted permission set. Reads MUST expose the entire saved selection, including automatically added entries, in a body that can be resubmitted as a replacement while still valid against current definitions. Future edits MUST NOT automatically add capability IDs to an existing grant.
- **FR-006**: After FR-003's mandatory filling, every granted permission set MUST contain at least one effective capability ID. If a mandatory set has no mandatory effective capabilities, the administrator MUST explicitly select at least one eligible capability from it; otherwise the entire write MUST fail with `400`, identify that set, and leave the previous grant unchanged. The same validation MUST apply to an explicitly selected optional set whose resulting selection is empty. Omitting an optional set leaves it ungranted. The broker MUST NOT store empty granted-set entries or automatically choose optional capabilities.
- **FR-007**: Grants MUST carry strong ETags distinguishing both incarnation and version; a deleted/recreated grant MUST NOT reuse an earlier validator. `If-Match` MUST be optional for replacement and deletion, reject a stale value with `412` without mutation, and permit last-writer-wins operations when absent, following the existing service-account concurrency convention. Effective no-op replacements MUST compare set UUID membership and each set's capability UUID membership independently of array order, plus expiry as an instant (absent equals absent only), after full current-input validation and precondition checks. They MUST preserve the original saved arrays, response bytes, timestamps and version even after agent declarations or permission-set capability entries are reordered. Equal ETags MUST identify equal deterministic response bytes: render only saved UUID references, stored ordering and saved expiry; referenced canonical-ID renames MUST NOT change either.
- **FR-008**: A provided `valid_until` MUST be a future timestamp; absent or null means no expiry. Read MUST retain an expired grant's saved selection and expiry for administrator inspection until deletion or replacement. Expiry MUST never turn an agent grant into human consent.
- **FR-009**: Agent creation, replacement, and External ID reconciliation MUST support the service-to-service-account map as part of the agent definition, with at most one explicit account UUID per service. Agent reads MUST expose that map. An absent map in a desired definition means no links; `{}` clears links. Existing reconciliation identity and unchanged-replay guarantees MUST include this field.
- **FR-010**: A link MUST name an existing account belonging to the named service, by stable account UUID, never its renamable canonical name. No default, single-account fallback, or account creation is allowed. Valid link changes/removals MUST NOT be rejected solely because they invalidate a saved grant.
- **FR-011**: Account deletion MUST fail with `409` while any agent links to it, independently of grant existence or validity. Removing all links permits deletion under the account's existing rules. Renaming an account MUST NOT break links.
- **FR-012**: On each grant write, a mandatory capability within any granted set MUST have links for every service it needs. Missing links MUST reject the entire write and identify the affected service. A mandatory Agent ServiceRequirement alone MUST NOT add a required link; required links derive only from mandatory capabilities within granted sets. Unlinked services needed only by optional granted capabilities MUST NOT block the write or gain implicit links, even when their ServiceRequirement is mandatory.
- **FR-013**: For every linked service, the raw union of scopes needed there by the granted capabilities MUST be within the linked account's ceiling, without first capping that union by the agent's required scopes. A failed containment check MUST reject the whole write and identify the service, leaving the previous grant unchanged.
- **FR-014**: Containment MUST use the account kind's scope grammar. All currently supported stored-JWT scopes use literal set containment, with no provider hierarchy or prefix inference. Ordered `permission:level` containment belongs only to a kind that defines that grammar; #476 supplies that kind, including `write` containing `read`. This feature MUST NOT enable GitHub accounts or reinterpret colon-containing flat scopes as ordered permissions. A linked account whose kind has no grammar in this release MUST refuse the whole grant write, identifying the service, independently of the required scopes (including an empty set) and of whether its service is needed by the selection.
- **FR-015**: Valid agent declaration changes, valid link changes/removals, ceiling reductions, and otherwise-permitted capability scope changes MUST remain possible even if an existing grant becomes stale or exceeds the ceiling. Grant reads MUST retain saved selections, and rewrites MUST revalidate against current definitions. Copy-on-write fixes capability membership, not immutable snapshots of each capability's service scopes. **Proposed (D5/ADR1)**: #473 MUST authorize only the intersection of saved explicit membership, current `EffectiveForAgent` eligibility, current links and current account ceilings, with expiry and current mandatory conditions satisfied. Any mismatch, missing link, unsupported account kind or ceiling failure MUST deny requested access until repair, not silently trim stale selections, auto-fill newly mandatory capabilities or add access from current declarations. Runtime scope coverage MUST use `servicescope.Cover`, including agent caps, not the uncapped write-time projection. No machine runtime is enabled here.
- **FR-016**: Principal kind (`human` or `agent`) MUST be persisted and included in grant and session identity, uniqueness, all lookups, mutations, locks, and cache/coalescing keys that distinguish owners. Existing records MUST migrate as human. Kind MUST NEVER be inferred from principal text; human-facing operations MUST select human-kind state explicitly.
- **FR-017**: The grant representation and identity model MUST remain consumable by the shared grant resolution used by token exchange and AuthZEN evaluation and the existing capability-based gateway context, rather than introducing a competing capability model. This feature MUST NOT enable machine token exchange, machine session creation, new AuthZEN/OPA members, or approval authentication for agents; #473 and its approved superseding decision own those runtime changes.
- **FR-018**: Accepted grant and link mutations MUST be auditable with administrator attribution, affected agent, and credential-free references. Rejected operations MUST NOT leave partial grants, links, or dangling references. Security and ownership failures MUST fail closed, never retry as a human principal.

### Domain Model *(if applicable - document before API or database design)*

```mermaid
erDiagram
    Agent ||--o| AgentGrant : "holds for itself"
    Agent ||--o{ AccountLink : "declares"
    ServiceAccount ||--o{ AccountLink : "selected by"
    Service ||--o{ ServiceAccount : "owns"
    AgentGrant ||--o{ GrantedSetEntry : "stores explicitly"
    PermissionSet ||--o{ GrantedSetEntry : "referenced by"
    GrantedSetEntry }o--o{ Capability : "grants IDs of"
    AgentGrant {
        uuid agent_id
        string principal
        string principal_kind
        datetime valid_until
        string version
    }
    AccountLink {
        uuid service_id
        uuid service_account_id
    }
```

```mermaid
sequenceDiagram
    actor Administrator
    participant AgentDefinition
    participant Consent
    participant AccountCatalogue
    Administrator->>AgentDefinition: Set explicit service-account links
    AgentDefinition->>AccountCatalogue: Validate account ownership
    AgentDefinition-->>Administrator: Saved agent definition
    Administrator->>Consent: Replace self-grant selections
    Consent->>AgentDefinition: Read effective declarations and links
    Consent->>AccountCatalogue: Check mandatory links and scope ceilings
    alt Selections and ceilings are valid
        Consent-->>Administrator: Saved explicit capabilities and strong ETag
    else Missing link or invalid selection or ceiling
        Consent-->>Administrator: Validation failure with no grant write
    end
```

**Entities**:
- **Agent Grant**: Consent-context entity for an administrator's delegation to an agent acting as itself; exactly one per target agent, with agent-kind principal, explicit granted capability IDs per set, optional expiry, and stored version. Persisted in the shared UserGrant records; holds no account links.
- **Agent**: Owns permission-set declarations and account links as part of its desired definition; External ID reconciliation preserves its UUID.
- **Service Account**: Existing service-owned credential and declared ceiling, identified by immutable UUID; canonical name may change.
- **Permission Set / Capability**: Existing delegation unit and finer access unit. Set and agent entries determine effective eligibility and mandatory status.

**Aggregates**: Agent owns its account-link map. Agent Grant owns its explicit granted-set selections in the consent context. Service Account retains its existing credential lifecycle and service ownership; a grant references no credential and owns no account.

**Value Objects**: Principal kind; kind-qualified principal identity; service/account UUID pair; granted-set entry; scope ceiling containment result; strong grant version. An account link is a reference, not a copy of the account.

**Audit Records**: Self-grant creation/replacement and deletion; agent definition changes containing link changes. Audit records are written after commit under `coding-standards/LOGGING.md`. They are not owner-visible ledger events, and self-grant records carry no `principal` attribute (see Clarifications, Planning 2026-12-11). Names and fields are defined in [contracts/observability.md](contracts/observability.md).

The implementation must add Agent Grant, Account Link, and kind-qualified principal identity to the `ARCHITECTURE.md` glossary and update existing grant/session definitions before code changes.

### API Requirements *(if applicable - design before database)*

- **API-001**: Define `PUT/GET/DELETE /api/agents/{agent-id}/self-grant` on the admin server only. Resolve the principal and kind from the target agent, not caller-provided identity. Proposed request/response selection member: `granted_permission_sets`, containing `permission_set_id` and explicit `granted_capability_ids`, plus optional `valid_until`. Omission of selections means no optional selections; no-expiry reads omit `valid_until`. A selected set may omit `granted_capability_ids` or supply an empty list, leaving mandatory filling to FR-003; if that still yields no capabilities, FR-006 requires `400` identifying the permission set, with no partial mutation.
- **API-002**: Add `service_account_links` to agent create, update, reconciliation, and read representations: a map keyed by service UUID with account UUID values. It is not a self-grant member. Accept existing agent-definition fields under their unchanged rules. Link omission and clearing follow FR-009, not service-account update's partial-member rules.
- **API-003**: Formalize successful self-grant creation as `201`, replacement/read as `200`, deletion as `204`, absent agent/grant reads as `404`, invalid input as `400`, stale conditional mutation as `412`, and linked-account deletion as `409`. Use existing admin error envelopes and administrator-proxy authentication, Host, and browser request protections. Return no credential material.
- **API-004**: The admin contract MUST specify ETags, malformed and stale conditional requests, full read-to-write examples, validation messages identifying services, reference formats, and absence/null/empty semantics. Self-grant writes accept UUID/canonical input references, but GET/PUT responses MUST always use saved UUIDs in stored order with deterministic encoding, ignoring `Prefer: reference-id=canonical` and returning neither `Preference-Applied` nor preference-related `Vary`. Update the account-delete conflict description from grant bindings to agent links. No end-user API expansion is implied by storing principal kind.
- **API-005**: Before implementation, formalize these changes in `api/admin/openapi.yaml`, settle versioning and compatibility, and obtain maintainer approval for API and consequential decisions. This document proposes behavior; it does not record approval or amend an accepted ADR.

### Database Requirements *(if applicable)*

- **DB-001**: Persist agent grants in the existing grant records with explicit granted capability IDs. Persist account links with the agent definition, not on grants. A saved grant must not represent a dynamic “all capabilities” selection.
- **DB-002**: Add explicit principal kind to grant/session identity and every affected uniqueness and lookup constraint; migrate all existing grants and sessions to human-kind without reclassification or loss of their existing content. Agent-kind sessions MUST reference an existing owning Agent by canonical UUID principal and cascade on owner deletion; same-text human sessions MUST remain independent.
- **DB-003**: Maintain referential integrity for service-account links and account-deletion protection under concurrent requests. Grant write validation must use cache-bypassing current declarations/capabilities/links under existing capability-write coordination and one shared database snapshot of all relevant ceilings. Every writer under that shared lock MUST read current capability definitions from storage for its locked invariant checks; ordinary cached runtime/read paths and human pre-lock provider/session-check behavior remain unchanged. Tightening after that validation snapshot remains permitted; the check is not a permanent validity or serializable-commit guarantee.
- **DB-004**: Use atomic, numbered up/down production migrations and PostgreSQL integration tests for migration/repository behavior. Any rollback unable to preserve identity separation or explicit capability selections must fail rather than merge distinct identities or broaden access. Upgrade across 059–061 MUST drain and stop all old kind-unaware brokers/jobs before migration and admit only kind-aware schema-compatible binaries afterward, with a planned availability interruption and no mixed-version coexistence. A kind-unaware binary MUST NOT restart until stopped-broker cleanup/preflight and guarded full-schema rollback reach 058; binary rollback retaining schema 061 MUST remain kind-aware. Detailed schema design belongs to planning.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Only the trusted administrator access boundary may manage self-grants and links. End-user grant and session operations must never expose or mutate agent-kind records, including under same-text identity collisions.
- **SR-002**: Missing or invalid kind (principal kind or linked service-account kind), unresolved references, containment failures, or dependencies that cannot establish safe ownership must fail closed; no human-state or default-account fallback is permitted.
- **SR-003**: Self-grant and link management must never decrypt, return, or log service-account credentials. Existing credential encryption and verification rules remain unchanged.
- **SR-004**: Changes must retain audit attribution and comply with the applicable logging and telemetry standards. No new runtime metrics or public policy-input members are required by this feature.
- **SR-005**: Write-time convenience checks must not be presented as permanent authorization guarantees. #473 must validate current declarations, account links, ceilings, and grant validity at request time before enabling agent access; this feature preserves the current rejection of detected agent subjects at exchange and approval authentication.

### Key Entities *(include if feature involves data)*

**Agent Grant** is the canonical consent-context term answering “which capabilities has this agent been granted for itself?” **Self-grant** is its admin-resource alias. **Account Link** answers “which account does this agent use at this service?”; use link, not binding, for this relationship (affected internal checker/method/sentinel names use link vocabulary). **Principal** is the owner identifier interpreted with **Principal Kind**, which separates human and agent namespaces even for identical strings; request authentication still supplies the human/operator principal. Principal Kind is not **Subject Category**, the impersonation classifier, nor **Service Account Kind**, the credential-behavior discriminator. **UserGrant** is the shared persisted delegation record, human or agent kind; human consent is its human-kind form. **UserSession** is kind-qualified stored third-party state; only human sessions have production writers in this feature. These concepts extend Agent, Permission Set, Capability and Service Account, not their authentication or credential semantics.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An administrator can configure an agent's account choices and complete the grant/read/replace/revoke lifecycle without human consent, and every valid read-to-write round trip preserves exactly the saved capability selection and validity.
- **SC-002**: All covered invalid-selection, missing-mandatory-link, and ceiling-excess cases refuse the complete grant write, identify the affected set/capability or service, and leave the previous grant unchanged.
- **SC-003**: Across all declaration and permission-set expansion scenarios, zero capability IDs appear in an existing grant without an explicit grant write.
- **SC-004**: All same-text human/agent scenarios preserve separate grants and sessions, with zero agent records visible or mutable through human consent, grant, and session operations.
- **SC-005**: Every attempt to delete a linked account is refused, including links on agents without an active grant; after the last link is removed, an otherwise-valid deletion succeeds.
- **SC-006**: Administrators can remove links and lower ceilings in every covered incident-tightening scenario without first rewriting grants; every later grant write is checked against the new state.

## Assumptions

- #471 (service accounts) and #579 (capability model) are merged dependencies. This is step 2 of the design in #478; #473 owns enabling machine resolution, machine sessions, runtime staleness/ceiling denial, and subject-category policy context. #474–#477 add later credential kinds and keyless behavior; #713 owns further OPA service-account context.
- Permission sets remain the delegation unit. No approval workflow, administrator UI, new self-token issuance route, provider call, or token minting is included. Existing human consent flows retain their behavior except for explicit kind-qualified identity and filtering.
- Optional selections are replacement selections, not additive patches. Omitting `valid_until` clears a previous expiry; omitted or null expiry means indefinite, following existing grant semantics. Reads describe saved membership, not an automatically repaired current grant.
- Current kind `jwt_bearer` / format `signed_jwt` uses literal scopes. Ordered permission containment is a future account-kind rule, not permission to introduce #476's provider or grammar now.
- Empty optional capability selections mean only mandatory capabilities in that selected set. If mandatory filling produces an empty entry for any mandatory or explicitly selected optional set, FR-006 requires an explicit eligible capability selection rather than storing an empty entry or automatically widening access.
- Accepted decisions remain binding: `20261127-190555-capability-model`, `20261125-154231-service-accounts-stored-jwt`, `048-authzen-delegation-pip`, and `045-agent-subject-impersonation`. In particular, changing the detected-agent exchange rejection requires the superseding decision assigned to #473. Planning must identify any narrower decision needed for this feature's principal identity and link changes without editing merged ADRs in place.
- Proposed endpoint field names and examples are reviewable product contracts, not implementation authorization. The maintainer accepted the empty-selection rule in the clarification above. The API, schema and ADR items in the `## Approval Items` section of [plan.md](plan.md) need the maintainer's approval before implementation.
