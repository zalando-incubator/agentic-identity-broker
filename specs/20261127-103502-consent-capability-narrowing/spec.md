# Feature Specification: Read-Only Mode and Capability-Level Consent

**Feature Branch**: `speckit/issue-580`

**Created**: 2026-11-27

**Status**: Draft

**Input**: [Issue #580 — Read-only mode and capability-level choice on the consent screen](https://github.com/zalando-incubator/agentic-identity-broker/issues/580), part 2 of 2 of [issue #285](https://github.com/zalando-incubator/agentic-identity-broker/issues/285). It depends on Feature 1, [Capability Model for Permission Sets](../20261127-140720-capability-model/spec.md).

Users can narrow what an agent may do on the consent screen. They can switch on one read-only switch or choose individual capabilities inside a permission set. They never see an OAuth2 service or scope.
The grant stores the user's choice, and the accounts to connect follow from it.
Feature 1's model then limits the effective scopes to the chosen capabilities' scopes and gives ExtProc policy a reference to each of them, with its UUID and canonical ID, so tools behind withheld capabilities are denied at the gateway.
After approval, users can review what they granted and withheld, and change it.
Operators choose this screen per agent with the agent's Consent Granularity. Agents keep today's per-service screen until they are defined with capability lists or are switched explicitly.

## Clarifications

### Session 2026-11-27

- Q: When Alice approves a permission set at **Full**, should the grant store "everything the agent's entry lists" as a standing choice, or a fixed list of the capability IDs she saw? → A: Intent (option B). A Full selection is stored as a per-set Full marker. Every time it is read, it resolves to the capabilities that the agent's entry lists then, so capabilities that an operator adds later, including ones that write, are granted without new consent. This adds a grant field to Feature 1's model and is the one stored preset. Read-only and Custom selections stay explicit capability IDs.
- Q: If the capabilities Alice checks match the Full preset exactly, but she got there by ticking boxes one by one rather than leaving the preset control at Full, is that set still stored as Full intent? → A: Yes (option A). Whenever an approved set's selection equals its Full preset, the broker stores Full intent, however the selection was reached. The request may carry the explicit IDs or a Full marker, and both are stored as intent.

### Session 2026-12-04

- Q: A grant made before this feature, under #579, stores explicit capability IDs that may happen to equal the agent's Full list. Should it stay a fixed list until Alice approves again, or become Full intent when this feature ships? → A: It stays fixed (option A). No migration converts it. The rebuilt consent screen shows **Full**, and approving there stores Full intent. Until then, the delegation detail shows **Full** with the note "Fixed at approval. New capabilities need your approval".
- Q: If an operator later makes a capability mandatory for an agent, or adds a new mandatory one, and Alice's stored grant is a fixed list that lacks it, what happens when the agent next uses that grant? → A: Fail closed (option A). Token exchange and permit resolution deny the grant with the same response and consent-page error URI as for a stale capability. Alice approves again with the new mandatory capability locked on. Full intent entries are unaffected, because they resolve to the current list (FR-011).
- Q: If Alice's Full intent grant picks up a newly added capability that needs a service she has never connected, what happens to the grant and to that service? → A: The grant stays valid, and the new service waits for a login (option A). Exchange for services she already connected works as before. Exchange for the new service fails with the existing missing-session response and its session-recovery `error_uri` (ADR `20261106-141214-service-session-recovery-return`). The delegation detail lists the service as "Not connected" with a Login action.

### Session 2026-12-05

- Q: Does the new consent screen always apply, or is it steered per agent? → A: Per agent. Each agent has a **Consent Granularity**, `services` or `capabilities`. `capabilities` shows this feature's screen. `services` keeps today's per-service consent screen. The end-user API accepts both grant forms, so both granularities share one grant model (FR-014, FR-016).
- Q: What is an agent's Consent Granularity when the operator does not set it? → A: It follows how the agent is defined. It is `capabilities` when at least one of the agent's permission-set entries lists capabilities, and `services` otherwise. An operator can set it explicitly. Existing agents get the same rule when the feature ships (FR-014, DB-002).
- Q: When an operator switches an agent from `capabilities` back to `services`, should the broker warn users or block the switch, given that approving again on the per-service screen can include capabilities a user withheld? → A: Neither. The switch is the operator's call, and the screen shows no warning.

### Session 2026-12-07 (architecture review, plan.md § Architecture review decisions)

- Q: When every capability a set offers is read-only or mandatory, Read-only and Full are the same list. Should Alice's Read-only approval of such a set follow a write capability the operator adds later, as Full intent would? → A: No. A Read-only approval is stored as **Read-only intent**, in the same `intent` attribute as Full intent (`full` or `read_only`). It follows read-only capabilities added later and never resolves to a write capability. This revises the 2026-11-27 answers: Full and Read-only approvals are both stored intents, and only Custom selections stay explicit IDs (FR-004).
- Q: What happens to a Read-only intent grant when the operator makes a write capability mandatory? → A: It fails closed, as an explicit grant does, until the user approves again (FR-012). When a write capability is already mandatory at approval, Read-only intent could not hold it: `{"intent": "read_only"}` returns `409 read-only intent conflict` with the grant unchanged, and the consent screen sends the Read-only preset as explicit IDs.
- Q: When a Full intent grant picks up a capability that needs a service Alice never connected, should OAuth2 authorize and local impersonation keep working? → A: No. They require her to connect the service first; authorize sends her to the consent page and local impersonation returns `consent_required`. Token exchange keeps deciding per service, as the 2026-12-04 answer states (FR-013).
- Q: Does a missing mandatory capability block only the set that lacks it? → A: No. It blocks the whole delegation until the user approves again (FR-012).

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/` (Constitution XIII).
Consent-screen scenarios also require Playwright coverage under `tests/e2e/frontend/`, with screenshots of each wireframed state.
Enforcement scenarios run in the ExtProc E2E suite against the embedded OPA engine.

The examples use the following cast, which [Concrete Example Journeys](#concrete-example-journeys-mandatory) defines in full.
The *Google Workspace* permission set includes eight optional capabilities in three groups:

- Calendar: *View events* (read-only), *Create and edit events*, and *Delete events*.
- Drive: *View and download files* (read-only), *Create and edit files*, and *Share files*.
- Chat: *Read messages* (read-only) and *Send messages*.

Agent *Workspace Assistant* lists all eight capabilities and makes *View events* mandatory. Because its entry lists capabilities, its Consent Granularity is `capabilities` by default.

### User Story 1 - Grant an Agent Read-Only Access with One Switch (Priority: P1)

Alice opens the consent screen for an agent. She wants the agent to look but not change anything.
She switches **Read-only mode** on, connects the accounts that the selection needs, and approves.
The agent can then use read-only tools. Tools that write are denied unless a capability that writes is mandatory, and the screen named that capability before Alice approved.

**Why this priority**: This is the most common narrowing a user wants. It must take one action and must not expose OAuth2 terms.

**Independent Test**: Seed the Workspace Assistant cast. Open the consent screen, switch Read-only mode on, and approve. Inspect the stored grant and the token-exchange result.

**Acceptance Scenarios**:

1. **US1.1 — First consent as loaded**: **Given** Alice has never consented to Workspace Assistant and has no Google session, **When** she opens the consent screen, **Then** she sees one row for *Google Workspace* with its preset control at **Full**, a collapsed details link, and no service or scope name on the permissions card. Connect Your Accounts lists only Google. **Approve & Delegate** stays disabled until Google is connected.
2. **US1.2 — Read-only mode unchecks optional writes**: **Given** Alice has connected Google, **When** she switches Read-only mode on, **Then** every optional capability that is not read-only is unchecked. *View events*, *View and download files*, and *Read messages* stay checked. The row's preset control shows **Read-only**. Approving stores Read-only intent, which resolves to exactly those three capability IDs.
3. **US1.3 — Mandatory write stays on and is named**: **Given** agent *Ops Copilot* includes the optional *Slack Notifications* set, whose only capability, *Post updates*, is mandatory and writes, **When** Alice switches Read-only mode on and keeps the set included, **Then** the Slack row shows **Keeps write access** and names *Post updates*. GitHub Repositories and Incident Timeline change to their read-only presets.
4. **US1.4 — Switching a set off withholds it entirely**: **Given** the state in US1.3, **When** Alice switches *Slack Notifications* off and approves, **Then** the grant has no entry for that set. Connect Your Accounts no longer asks for a Slack login. The grant has no effective Slack scopes, so the broker denies a Slack permit for it.
5. **US1.5 — Accounts follow the selection**: **Given** a set whose capabilities need two services, **When** Alice unchecks every capability that needs one of them, **Then** that service disappears from Connect Your Accounts. Approve no longer waits for that service's connection.
6. **US1.6 — A requested service marks the capabilities that allow it**: **Given** Alice approved Ops Copilot in Read-only mode with GitHub Production connected, **When** Ops Copilot asks for GitHub Production through a Virtual Service Scope and she lands on the consent screen, **Then** *GitHub Repositories* sits under "Ops Copilot is asking for GitHub Production" with its capability list open. *Read repositories* and *Write repositories* carry an **Asked for** badge, the group says **More capabilities needed**, and the reason under Save points to the marked capabilities without naming a scope. After she checks *Write repositories*, the group says **Allowed**, Save is enabled, and saving stores Full intent for the set.
7. **US1.7 — Logins without service requirements**: **Given** Workspace Assistant declares no service requirements, **When** Alice opens its consent screen, **Then** Connect Your Accounts can list Google, because the agent detail lists every service the offered capabilities need with its connection status and the scopes those capabilities need. The set's `required_service_ids` stays empty, because the agent declares no service requirement, so Read-only mode can still approve; the set's `read_only_preset` is its three read-only capabilities.
8. **US1.8 — A kept write capability is approved as a fixed list**: **Given** Workspace Assistant makes *Create and edit events* mandatory and Alice approved Google Workspace at its Read-only preset, which the screen sends as explicit capability IDs, **When** a client sends `{"intent": "read_only"}` for that set, **Then** the broker answers `409 read-only intent conflict` naming *Create and edit events*, and Alice's grant still holds the same explicit capabilities without an intent. Read-only intent never resolves to a write capability, so it cannot hold a mandatory one.
9. **US1.9 — A page opened before an operator change asks for a reload**: **Given** Alice opened Workspace Assistant with Google connected and switched Read-only mode on, **When** the operator makes *Create and edit events* mandatory before she approves, **Then** Approve & Delegate shows "This agent's permissions changed after you opened this page. Reload the page to review them, then save again." with a **Reload page** action and stores no grant. After the reload and Read-only mode again, Google Workspace shows **Keeps write access**, and approving stores the Read-only preset as explicit capability IDs.
10. **US1.10 — Read-only equal to Full with a mandatory write stays fixed**: **Given** Notifier's mandatory *Notifications* set offers only *Post updates*, which is mandatory and writes, so its Read-only and Full presets are the same list, **When** Alice approves it in Read-only mode, which the screen sends as explicit capability IDs, and the operator later adds the optional write capability *Delete messages* to the set, **Then** her grant still holds only *Post updates*, stored without an intent. An explicit selection equal to both presets never becomes Full intent (FR-004).

### User Story 2 - Choose Individual Capabilities Inside a Permission Set (Priority: P1)

Alice expands a permission set and chooses individual capabilities under their group headings.
The screen shows that her selection is custom, and the agent can do exactly what she checked.

**Why this priority**: Read-only mode can be too coarse. Per-capability choice gives users exact control with the same unit, so it does not add another concept.

**Independent Test**: Expand the Google Workspace row, check one capability that writes on top of the read-only preset, and approve. Verify the stored IDs, the effective scopes, and policy decisions for two tools.

**Acceptance Scenarios**:

1. **US2.1 — Group headings and locked mandatory entries**: **Given** the consent screen for Workspace Assistant, **When** Alice expands the Google Workspace row, **Then** she sees the headings Calendar, Drive and Chat, each with its capabilities as checkboxes. *View events* is checked, disabled, and marked required, because the agent's entry made it mandatory.
2. **US2.2 — Custom and Partly states**: **Given** Read-only mode is on, **When** Alice additionally checks *Create and edit events*, **Then** the row shows **Custom** and the global switch shows **Partly**. Approving stores four capability IDs: *View events*, *Create and edit events*, *View and download files*, and *Read messages*.
3. **US2.3 — Presets are derived, not stored**: **Given** Alice checks, in a custom selection, exactly the capabilities of the set's read-only preset, **When** the screen recomputes, **Then** the row shows **Read-only** instead of **Custom**. The stored grant is identical to one approved through the preset. Likewise, a hand-checked selection equal to the Full preset shows **Full** and is stored as Full intent (FR-004).
4. **US2.4 — Invalid selections are rejected**: **Given** a grant request that includes a capability that the set does not include or repeats a capability, **When** the broker receives it, **Then** the broker rejects it with `400 invalid capability selection` and an error response whose message names the offending entry. A request that omits a capability mandatory for the agent is rejected with `409 capability selection conflict`, naming the set and the capability, because it was built for an earlier definition of the agent. In both cases the previous grant remains unchanged.
5. **US2.5 — A custom selection opened before an operator change asks for a reload**: **Given** Alice opened Workspace Assistant with Google connected and unchecked *Delete events*, *Share files* and *Send messages*, **When** the operator makes *Delete events* mandatory before she approves, **Then** Approve & Delegate shows "This agent's permissions changed after you opened this page. Reload the page to review them, then save again." with a **Reload page** action and stores no grant. After the reload, *Delete events* is checked and locked, and approving with *Share files* and *Send messages* unchecked stores six explicit capability IDs, *Delete events* among them.

### User Story 3 - Withheld Capabilities Are Denied at the Gateway (Priority: P1)

The operator's policy maps tools to capabilities, as Feature 1 introduced. After Alice narrows her grant, the agent can call only the tools behind capabilities she granted, and the upstream token carries only their scopes.

**Why this priority**: Without enforcement, the choice on the consent screen is cosmetic.

**Independent Test**: Use the ExtProc E2E suite with Feature 1's sample policy. Exchange a token for Alice's custom grant from US2.2 and send two `tools/call` requests.

**Acceptance Scenarios**:

1. **US3.1 — Granted capability allows the tool**: **Given** Alice's grant from US2.2 and the sample policy, **When** the agent calls `calendar_create_event`, **Then** OPA receives `granted_capabilities` as four `{id, canonical_id}` references, sorted by canonical ID: `google-calendar-edit`, `google-calendar-view`, `google-chat-read`, and `google-drive-view`. The call is forwarded to the MCP target server.
2. **US3.2 — Withheld capability denies the tool**: **Given** the same grant, **When** the agent calls `drive_share_file`, **Then** ExtProc denies the call before it reaches the MCP target server. The response is the existing policy-denial response: `403` `access_denied` with the policy's reasons as `error_description`. It carries no consent-page error URI, because the grant is valid and the policy, not the delegation, denies the tool; only grant-context denials carry one.
3. **US3.3 — Scopes follow the selection**: **Given** the same grant, **When** the broker performs the token exchange for Google, **Then** the effective scopes are the Calendar write scope together with only the read scopes for Drive and Chat, capped by the agent's service-requirement scope ceiling. The user's session must cover them and the permit carries them. The exchange returns the user's provider access token as stored: the broker never downscopes it (`048-authzen-delegation-pip` § 10), so withheld capabilities are enforced by gateway policy (US3.1–US3.2).

### User Story 4 - Review and Change a Delegation (Priority: P2)

Alice reopens an agent from *My Agent Delegations*. She sees what the agent may do, grouped by capability group, and what she withheld.
**Change permissions** reopens the consent screen as she left it.

**Why this priority**: Users must be able to check and correct a delegation after approval. They should not need to remember which boxes they checked.

**Independent Test**: Approve the custom grant from US2.2. Open the delegation detail page, then choose Change permissions.

**Acceptance Scenarios**:

1. **US4.1 — Complete summary**: **Given** Alice approved the grant from US2.2, **When** she opens Workspace Assistant from My Agent Delegations, **Then** she sees, under *Google Workspace* marked **Custom**: Calendar "View events · Create and edit events", Drive "View and download files", and Chat "Read messages". A "Not granted" line lists *Delete events*, *Create and edit files*, *Share files*, and *Send messages*. Connected accounts appear in their own section.
2. **US4.2 — Change permissions restores the selection**: **Given** the same page, **When** Alice chooses Change permissions, **Then** the consent screen opens with the same four capabilities checked. It shows the Custom and Partly states, and *View events* stays locked.

### User Story 5 - A Grant Follows Later Changes to the Agent as Alice Chose (Priority: P2)

An operator changes an agent's entry after Alice consented, or changes a permission set that an agent entry without a capability list uses. A set that Alice approved at Full follows the change. A fixed selection does not widen, and a new mandatory capability that it lacks sends her back to the consent screen.

**Why this priority**: Full intent widens grants without the user acting (SR-004). These scenarios pin the widening and every fail-closed path that FR-011 to FR-013 define.

**Independent Test**: Approve Workspace Assistant at Full and at Read-only for two users, change the agent's entry through the Admin API, then exchange tokens and open the delegation detail for both.

**Acceptance Scenarios**:

1. **US5.1 — Full intent picks up an added capability**: **Given** Alice approved Google Workspace at Full, so the grant holds Full intent, **When** the operator adds *Manage spaces* (`google-chat-spaces`, `read_only: false`, scope `chat.spaces`) to the set and to Workspace Assistant's entry, **Then** the next token exchange for Google also requests `chat.spaces`, policy receives a `google-chat-spaces` reference, and Alice's grant, read through the end-user API, lists *Manage spaces* in the set's capability selection. Alice took no action (FR-011).
2. **US5.2 — A fixed list does not widen**: **Given** Bob's grant from Feature 1 explicitly holds the eight capability IDs, **When** he opens the delegation detail, **Then** it shows **Full** with the note "Fixed at approval. New capabilities need your approval". **When** the operator then adds *Manage spaces* as in US5.1, **Then** Bob's exchange requests no `chat.spaces`, policy receives no `google-chat-spaces` reference, and the delegation detail shows **Custom** with *Manage spaces* under "Not granted" (FR-004, FR-007).
3. **US5.3 — A missing mandatory capability fails closed**: **Given** Carol's Read-only grant, approved as Alice's is in US1.2, **When** the operator makes *Create and edit events* mandatory in Workspace Assistant's entry, **Then** token exchange for Google returns `403` `access_denied` with the consent-page `error_uri`, and OAuth2 authorize sends Carol to the consent page. Her Read-only intent never resolves to the write capability. The consent screen shows *Create and edit events* checked and locked, and after Carol approves, exchange succeeds again (FR-012).
4. **US5.4 — Full intent waits for a new login**: **Given** Alice's Full intent grant from US5.1, **When** the operator adds *Join meetings* (`zoom-meetings-join`), which needs service *Zoom*, to the set, the agent's entry and the agent's service requirements, **Then** exchange for Google still succeeds, exchange for Zoom returns `400` `invalid_grant` with the session-recovery `error_uri`, and the delegation detail lists Zoom as "Not connected" with a Login action (FR-013).
5. **US5.5 — Full intent follows a capability added to the set**: **Given** Alice approved *Incident Timeline* for Ops Copilot at Full, and Ops Copilot's entry for that set lists no capabilities, **When** the operator adds *Acknowledge incidents* (`pagerduty-incidents-ack`, `read_only: false`, PagerDuty scope `incidents.write`) to the *Incident Timeline* permission set, without changing Ops Copilot, **Then** the next token exchange for PagerDuty also requests `incidents.write`, policy receives a `pagerduty-incidents-ack` reference, and the `permissionset.permission_set.updated` audit record lists the added capability. Alice took no action (FR-011, SR-004).

### User Story 6 - Operators Choose the Consent Granularity per Agent (Priority: P2)

An operator decides, agent by agent, whether users see the per-service consent screen or this feature's capability screen.
An agent defined with capability lists gets the capability screen without extra configuration. Every other agent keeps the per-service screen until the operator switches it.

**Why this priority**: Read-only mode is only useful once an agent's permission sets mark capabilities as read-only. Operators need to roll the new screen out per agent instead of switching every agent at once.

**Independent Test**: Create one agent with capability lists and one without through the Admin API, then open both consent screens. Switch the second agent explicitly and open its screen again.

**Acceptance Scenarios**:

1. **US6.1 — Capability lists select the capability screen**: **Given** the operator creates Workspace Assistant, whose entry lists capabilities, without `consent_granularity`, **When** the Admin API responds and Alice opens its consent screen, **Then** the agent has `consent_granularity: capabilities`, and the screen shows the Read-only mode switch and the Google Workspace preset control (FR-014).
2. **US6.2 — No capability lists keep the per-service screen**: **Given** the operator creates agent *Docs Helper*, whose entries list no capabilities, without `consent_granularity`, **When** Alice opens its consent screen and later its card in My Agent Delegations, **Then** the agent has `consent_granularity: services`, the screen shows the per-service consent screen with no Read-only mode switch, and the card opens `/agents/{agent-id}` (FR-014, FR-016).
3. **US6.3 — An explicit granularity wins and an omitted one is derived again**: **Given** Docs Helper from US6.2, **When** the operator replaces it with `consent_granularity: capabilities`, **Then** its consent screen shows the capability screen. **When** the operator later replaces it without `consent_granularity`, **Then** it is `services` again (FR-014).
4. **US6.4 — A per-service approval never stores an intent**: **Given** Docs Helper in the `services` granularity, **When** Alice includes every service of a set and approves, **Then** the stored entry holds explicit capability IDs and no intent, and a capability that the operator adds to the set later is not granted (FR-015).
5. **US6.5 — Changing the granularity keeps grants valid**: **Given** Alice's grant from US6.4, **When** the operator switches Docs Helper to `capabilities`, **Then** token exchange behaves as before, and the capability screen rebuilds Alice's selection from the stored IDs (FR-016).
6. **US6.6 — A required service needs a mandatory set**: **Given** a Notifications set whose only capability posts to Slack, **When** the operator creates an agent that requires Slack and declares Notifications as optional, **Then** the Admin API returns `400 validation failed`, because consent could switch the set off while authorization still requires the Slack session, leaving the user without a Slack login. With Notifications mandatory, the agent is created. A permission-set update that leaves a mandatory service requirement to optional sets only returns `409`.

### Edge Cases

- **Operator adds a capability to the agent's entry, or to a set whose agent entry lists no capabilities, after Alice consented**: If Alice's entry for that set is stored as Full intent, the new capability is granted at the next token exchange, without new consent, even if it writes. Its scopes are requested, and policy receives its canonical ID. If it is stored as Read-only intent, only a new read-only capability is granted. If the entry holds explicit IDs (Custom), the new capability is not granted. A capability added to a shared set therefore reaches the intent grants of every agent whose entry for that set lists no capabilities. See FR-004, FR-011 and SR-004.
- **Operator removes a capability from the agent's entry or the set after Alice consented to Full or Read-only**: An intent entry resolves without it, and token exchange does not fail closed. An explicit-ID entry that references it fails closed, as Feature 1 specifies for stale IDs.
- **Operator makes a capability mandatory for the agent after Alice consented**: This covers tightening a listed capability to mandatory and adding a new mandatory one. A Full intent entry picks it up at the next read (FR-011), and so does a Read-only intent entry when it is read-only. An explicit-ID entry that lacks it, or a Read-only intent entry when it writes, fails closed at token exchange, permit resolution, OAuth2 authorize and local impersonation, with the consent-page error URI, for every service of the delegation. The rebuilt consent screen shows the capability checked and locked, and approving restores the grant (FR-012).
- **Full intent picks up a capability that needs a service Alice never connected**: The stored grant stays unchanged. Exchange for services she already connected works as before. Exchange for the new service fails with the existing missing-session response and its session-recovery `error_uri` (ADR `20261106-141214-service-session-recovery-return`). OAuth2 authorize sends her to the consent page and local impersonation returns `consent_required` until she connects it. The delegation detail lists that service as "Not connected" with a Login action (FR-007, FR-013).
- **A capability that is mandatory and writes, inside a mandatory set**: Read-only mode cannot remove it, and the set cannot be switched off. The row shows **Keeps write access**. The global switch still shows on, because the read-only preset includes mandatory capabilities, so the set is at its read-only preset (FR-002, FR-003, FR-005).
- **An intent entry resolves to no capability**: The operator removes, reclassifies or moves out of the service requirements every capability that a Full or Read-only intent entry resolves to, for example the only read-only capability of a set Alice approved as Read-only. The entry then grants nothing, and the grant stays valid: capabilities removed later drop out without failing closed (FR-011). Requests for the set's services fail as for any service the grant does not include.
- **Every optional capability of a set is unchecked**: The set's entry still contains its mandatory capabilities. An optional set with no mandatory capabilities and nothing checked counts as switched off and has no entry.
- **A capability needs two services**: Both services appear in Connect Your Accounts while the capability is checked.
- **A grant from before this feature**: Its stored capabilities, from Feature 1, rebuild the screen like any other grant. If they match neither preset, the row shows **Custom**. If they equal the Full preset, they stay explicit IDs and do not pick up capabilities added later. The row shows **Full**, and approving stores Full intent (FR-004). The delegation detail shows **Full** with the note "Fixed at approval. New capabilities need your approval" (FR-007).
- **A grant from the old screen where a mandatory capability forced an optional one on the same service**: Under Feature 1's FR-010, the old screen showed the service as required, so the optional capability was granted with it. On this feature's screen, the row shows **Full** or **Custom**, and Alice can uncheck the optional capability.
- **A capability the agent entry does not list**: It is not shown and cannot be granted for this agent.
- **A listed capability that needs a service outside the agent's service requirements**: It is not shown, is not part of the Full preset and cannot be granted. A Full intent entry picks it up once the operator adds the service to the agent's service requirements, as in US5.4 (FR-003, FR-011).
- **An agent upgraded from Feature 1**: The upgrade derives its Consent Granularity with the same rule as for a new agent. Feature 1's migration adds no capability lists to agent entries, so every agent that an operator has not since redefined with capability lists keeps the per-service screen (DB-002).
- **An operator replaces an agent without `consent_granularity`**: The granularity is derived again from the new definition, as other omitted optional fields are reset on replace. A granularity that was set explicitly does not survive a replace that omits it (FR-014).
- **An agent in the `services` granularity**: Its consent screen, its card in My Agent Delegations and its validation are today's. FR-001 to FR-007 do not apply to it, and an approval through it never stores Full intent (FR-015, FR-016).
- **An operator switches an agent from `capabilities` to `services`**: Stored grants keep working unchanged. The per-service screen shows each set's derived services. If the user approves there again, the grant is replaced by the per-service derivation of Feature 1's FR-010, which can include capabilities that the user withheld on the capability screen, because the per-service screen cannot show them. Until the user approves again, nothing widens (FR-016). The broker does not warn the user or block the switch. Choosing a granularity is the operator's responsibility (clarification 2026-12-05).
- **An optional set approved on the per-service screen with every service included**: The derived capabilities equal the Full preset but are stored as explicit IDs, so later additions are not granted. After a switch to `capabilities`, the delegation detail shows the "Fixed at approval" note (FR-007, FR-015).

## Concrete Example Journeys *(mandatory)*

All IDs, tokens and accounts are synthetic. Journeys 1–3 take place on 2026-11-27 and Journeys 4–5 on 2026-11-28, all times UTC.

**Cast** (used by every journey):

- User Alice, `alice@example.com`, asserted by the pre-authentication proxy as `X-Remote-User`. Her Google account is `alice@gmail.com`.
- Users Bob (`bob@example.com`) and Carol (`carol@example.com`) appear only in User Story 5 and Journey 4. Bob consented to Workspace Assistant before this feature shipped, and Carol approved it in read-only mode.
- Agent *Workspace Assistant* `550e8400-e29b-41d4-a716-446655440000` (canonical `workspace-assistant`). Its mandatory entry for *Google Workspace* lists all eight capabilities and tightens *View events* to mandatory.
- Agent *Ops Copilot* `550e8400-e29b-41d4-a716-446655440001`. It has entries for *GitHub Repositories* (mandatory), *Incident Timeline* (optional), and *Slack Notifications* (optional). Its entries list no capabilities, so the operator created it with `consent_granularity: capabilities` explicitly.
- Agent *Docs Helper* `550e8400-e29b-41d4-a716-446655440002` (canonical `docs-helper`). It has one optional entry for *Google Workspace* without a capability list, and appears only in User Story 6 and Journey 5.
- Service *Google* `880e8400-e29b-41d4-a716-446655440010` (canonical `google`).
- Permission set *Google Workspace* `770e8400-e29b-41d4-a716-446655440001` (canonical `google-workspace`), with all eight entries optional.
- The operator configured these capability groups and capabilities through Feature 1's Admin API 4.0.0 (`/api/capability-groups`):

| Group (canonical) | Capability | UUID | Canonical ID | `read_only` | Google scopes |
|---|---|---|---|---|---|
| Calendar (`google-calendar`) | View events | `9a7e0000-0000-4000-8000-000000000001` | `google-calendar-view` | true | `calendar.readonly` |
| | Create and edit events | `9a7e0000-0000-4000-8000-000000000002` | `google-calendar-edit` | false | `calendar.events` |
| | Delete events | `9a7e0000-0000-4000-8000-000000000003` | `google-calendar-delete` | false | `calendar.events` |
| Drive (`google-drive`) | View and download files | `9a7e0000-0000-4000-8000-000000000004` | `google-drive-view` | true | `drive.readonly` |
| | Create and edit files | `9a7e0000-0000-4000-8000-000000000005` | `google-drive-edit` | false | `drive.file` |
| | Share files | `9a7e0000-0000-4000-8000-000000000006` | `google-drive-share` | false | `drive` |
| Chat (`google-chat`) | Read messages | `9a7e0000-0000-4000-8000-000000000007` | `google-chat-read` | true | `chat.messages.readonly` |
| | Send messages | `9a7e0000-0000-4000-8000-000000000008` | `google-chat-send` | false | `chat.messages.create` |

Scope names abbreviate `https://www.googleapis.com/auth/<name>`. The ExtProc policy is Feature 1's sample, which maps `calendar_list_events` to `google-calendar-view`, `calendar_create_event` to `google-calendar-edit`, and `drive_share_file` to `google-drive-share`.

### Journey 1 — Alice approves Workspace Assistant in read-only mode (User Story 1, Scenarios US1.1–US1.2; User Story 3, Scenario US3.2)

**Step 1 — 09:30:00: Alice opens the consent screen (US1.1)**

![State A: one set at Full, Google login required](wireframes/state-a-as-loaded.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Workspace Assistant" bold size=large
    text "Schedules meetings and drafts documents from your files" muted
  section "Agent Permissions":
    row:
      text "Review what this agent may do on your behalf." size=small
      spacer
      toggle "Read-only mode" off label-right id="ro-mode"
    slot "Google Workspace" id="ps-row":
      text "Work with your calendar, files and chat" muted
      row:
        chip "Required"
        spacer
        segmented id="level":
          segment "Read-only"
          segment "Full" selected
      text "▸ Show what Full includes" size=small muted id="details"
  section "Connect Your Accounts":
    slot "Google" id="connect":
      row:
        text "Needed for everything selected above" muted size=small
        spacer
        button "Login" primary
  row align=right:
    button "Approve & Delegate" disabled id="approve"

annotation "One switch for the whole grant.\nOff: the agent gets what it asked for." target="ro-mode" position=right
annotation "One row per permission set.\nNo service or scope is named here." target="ps-row" position=left
annotation "Preset per set. Full = every capability\nthe agent's entry lists." target="level" position=right
annotation "Accounts to connect are derived from\nthe selected capabilities." target="connect" position=left
```

</details>

**Step 2 — 09:30:40: Alice connects Google, then switches Read-only mode on (US1.2)**

![State B: Read-only mode on, Google connected](wireframes/state-b-read-only.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Workspace Assistant" bold size=large
    text "Schedules meetings and drafts documents from your files" muted
  section "Agent Permissions":
    row:
      text "Review what this agent may do on your behalf." size=small
      spacer
      toggle "Read-only mode" on label-right id="ro-mode"
    slot "Google Workspace" accent=success:
      text "Work with your calendar, files and chat" muted
      row:
        chip "Required"
        spacer
        segmented id="level":
          segment "Read-only" selected
          segment "Full"
      text "▸ Show what Read-only includes" size=small muted
  section "Connect Your Accounts":
    slot "Google":
      row:
        text "Connected as alice@gmail.com" muted size=small
        spacer
        status "Connected" kind=success
  row align=right:
    button "Approve & Delegate" primary

annotation "Alice switched it on.\nOptional write capabilities are unchecked;\nmandatory ones stay." target="ro-mode" position=right
annotation "Follows the switch.\nAlice can still change a single set." target="level" position=right
```

</details>

**Step 3 — 09:31:05: Alice approves**. The request field names follow the end-user OpenAPI design (API-001). A Read-only selection is stored as explicit IDs (FR-004), so this journey shows the explicit-ID form.

```http
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": {
      "granted_capability_ids": [
        "9a7e0000-0000-4000-8000-000000000001",
        "9a7e0000-0000-4000-8000-000000000004",
        "9a7e0000-0000-4000-8000-000000000007"
      ]
    }
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "grant_id": "aa000000-0000-4000-8000-000000000001", "...": "..." }
```

**Step 4 — 09:40:00: the agent calls `drive_share_file` through the gateway (US3.2)**. The broker requested `calendar.readonly drive.readonly chat.messages.readonly` from Google. Policy receives, abbreviated:

```json
{
  "type": "mcp_tool_call",
  "mcp": { "tool_name": "drive_share_file" },
  "context": {
    "granted_capabilities": [
      { "id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view" },
      { "id": "9a7e0000-0000-4000-8000-000000000007", "canonical_id": "google-chat-read" },
      { "id": "9a7e0000-0000-4000-8000-000000000004", "canonical_id": "google-drive-view" }
    ]
  }
}
```

**Observable result**: No reference has the canonical ID `google-drive-share`, so the agent receives the existing ExtProc policy-denial response, and the call never reaches the Google MCP server. A `calendar_list_events` call is forwarded.

### Journey 2 — Alice adds one write capability to the read-only preset (User Story 2, Scenarios US2.1–US2.2; User Story 3, Scenarios US3.1, US3.3; User Story 4)

**Step 1 — 10:00:00: from State B, Alice expands the row and checks *Create and edit events***

![State C: custom selection inside one set](wireframes/state-c-custom.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Workspace Assistant" bold size=large
    text "Schedules meetings and drafts documents from your files" muted
  section "Agent Permissions":
    row:
      text "Review what this agent may do on your behalf." size=small
      spacer
      status "Partly" kind=warning id="partly"
      toggle "Read-only mode" off label-right id="ro-mode"
    slot "Google Workspace" accent=success:
      text "Work with your calendar, files and chat" muted
      row:
        chip "Required"
        spacer
        segmented:
          segment "Read-only"
          segment "Full"
        status "Custom" kind=warning id="custom"
      text "▾ Hide details" size=small muted
      text "Calendar" bold size=small
      checkbox "View events · required" checked disabled label-right id="cap-view-events"
      checkbox "Create and edit events" checked label-right
      checkbox "Delete events" label-right
      text "Drive" bold size=small
      checkbox "View and download files" checked label-right
      checkbox "Create and edit files" label-right
      checkbox "Share files" label-right id="cap-share"
      text "Chat" bold size=small
      checkbox "Read messages" checked label-right
      checkbox "Send messages" label-right id="cap-send"
  section "Connect Your Accounts":
    slot "Google":
      row:
        text "Connected as alice@gmail.com" muted size=small
        spacer
        status "Connected" kind=success
  row align=right:
    button "Approve & Delegate" primary

annotation "Mixed state: neither all read-only\nnor all full." target="partly" position=right
annotation "Shown when the selection matches\nneither preset." target="custom" position=right
annotation "Mandatory for this agent: locked on.\nThe set marks it optional; the agent's\nentry tightened it." target="cap-view-events" position=left
annotation "Headings are capability groups, an\nadmin-defined aggregate. Not a level\nthe user can toggle." target="cap-share" position=left
annotation "Unchecked optional capability.\nIts scopes are not granted and\nits tools are denied." target="cap-send" position=left
```

</details>

**Step 2 — 10:00:20: Alice approves**. The stored IDs end in `…0001`, `…0002`, `…0004`, and `…0007`. At exchange time the effective scopes are `calendar.readonly calendar.events drive.readonly chat.messages.readonly`, capped by the agent's Google service-requirement ceiling; the permit carries them, and the provider token keeps the session's scopes. Policy receives, sorted by canonical ID:

```json
"granted_capabilities": [
  { "id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit" },
  { "id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view" },
  { "id": "9a7e0000-0000-4000-8000-000000000007", "canonical_id": "google-chat-read" },
  { "id": "9a7e0000-0000-4000-8000-000000000004", "canonical_id": "google-drive-view" }
]
```

**Step 3 — 10:05:00: the agent calls `calendar_create_event`**. The call is allowed (US3.1). A later `drive_share_file` call is denied.

**Step 4 — 11:00:00: Alice opens the agent from My Agent Delegations (US4.1)**

![State E: delegation detail after approval](wireframes/state-e-delegation-detail.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    row:
      text "Workspace Assistant" bold size=large
      spacer
      status "Active" kind=success
    text "Granted on November 27, 2026 · no end date" muted size=small
  section "What this agent may do":
    slot "Google Workspace" accent=success:
      row:
        chip "Required"
        spacer
        status "Custom" kind=warning
      kv "Calendar" "View events · Create and edit events"
      kv "Drive" "View and download files"
      kv "Chat" "Read messages"
      text "Not granted: Delete events, Create and edit files, Share files, Send messages" muted size=small id="not-granted"
  section "Connected accounts":
    kv "Google" "alice@gmail.com · connected"
  row justify=between:
    button "Revoke All Access" accent=danger
    button "Change permissions" primary id="change"

annotation "Withheld capabilities are listed so the\nsummary is complete, not just flattering." target="not-granted" position=left
annotation "Reopens the consent screen with pills and\ncheckboxes rebuilt from the stored ids." target="change" position=right
```

</details>

**Observable result**: Choosing **Change permissions** reopens State C with the same checkboxes (US4.2).

### Journey 3 — Read-only mode across several sets with a mandatory write (User Story 1, Scenarios US1.3–US1.4)

**Cast additions**: In *Ops Copilot*, *GitHub Repositories* needs service *GitHub Production*, *Incident Timeline* needs *PagerDuty*, and *Slack Notifications* needs *Slack*. The read-only capabilities *Read repositories* (`9a7e0000-0000-4000-8000-000000000011`, `github-repo-read`) and *View incidents* (`9a7e0000-0000-4000-8000-000000000012`, `pagerduty-incidents-view`) are the read-only capabilities of the first two sets. The only capability of *Slack Notifications*, *Post updates* (`9a7e0000-0000-4000-8000-000000000013`, `slack-channels-post`, `read_only: false`), is mandatory in that set. Alice is connected to GitHub Production only.

**Step 1 — 12:00:00: Alice switches Read-only mode on and keeps all three sets included**

![State D: several sets, one keeps write access](wireframes/state-d-mandatory-write.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Ops Copilot" bold size=large
    text "Triages incidents across GitHub, PagerDuty and Slack" muted
  section "Agent Permissions":
    row:
      text "Review what this agent may do on your behalf." size=small
      spacer
      toggle "Read-only mode" on label-right id="ro-mode"
    slot "GitHub Repositories" accent=success:
      text "Read code, open and update issues and pull requests" muted
      row:
        chip "Required"
        spacer
        segmented:
          segment "Read-only" selected
          segment "Full"
    slot "Incident Timeline" accent=success:
      text "See incidents and acknowledge or resolve them" muted
      row:
        chip "Optional"
        toggle "Included" on label-right id="opt-on"
        spacer
        segmented:
          segment "Read-only" selected
          segment "Full"
    slot "Slack Notifications" accent=warning id="keeps-write":
      text "Post updates to incident channels" muted
      row:
        chip "Optional"
        toggle "Included" on label-right
        spacer
        status "Keeps write access" kind=warning id="keeps-badge"
      text "Post updates is required in this set. Switch the set off to withhold it." size=small muted
  section "Connect Your Accounts":
    slot "GitHub Production":
      row:
        text "Connected as alice" muted size=small
        spacer
        status "Connected" kind=success
    slot "PagerDuty":
      row:
        text "Needed for Incident Timeline" muted size=small
        spacer
        button "Login" primary
    slot "Slack" id="slack-login":
      row:
        text "Needed for Slack Notifications" muted size=small
        spacer
        button "Login" primary
  row align=right:
    button "Approve & Delegate" disabled

annotation "Read-only mode is on for the whole grant." target="ro-mode" position=right
annotation "Set-level include toggle stays.\nOff withholds the whole set, mandatory\ncapabilities included." target="opt-on" position=left
annotation "Its only capability is mandatory in the set\nand writes. Read-only mode leaves it on\nand says so." target="keeps-badge" position=right
annotation "Disappears if Alice switches\nSlack Notifications off." target="slack-login" position=left
```

</details>

**Step 2 — 12:00:30: Alice switches *Slack Notifications* off**. The Slack login slot disappears. She connects PagerDuty and approves.

**Observable result**: The grant has entries for GitHub Repositories and Incident Timeline only. Policy receives `"granted_capabilities": [{ "id": "9a7e0000-0000-4000-8000-000000000011", "canonical_id": "github-repo-read" }, { "id": "9a7e0000-0000-4000-8000-000000000012", "canonical_id": "pagerduty-incidents-view" }]`. The broker never requests Slack scopes for this grant.

### Journey 4 — An operator changes Workspace Assistant after Alice consented (User Story 5, Scenarios US5.1, US5.3, US5.4)

**Cast additions**: Capability *Manage spaces* `9a7e0000-0000-4000-8000-000000000009` (`google-chat-spaces`, group Chat, `read_only: false`, scope `chat.spaces`). Service *Zoom* `880e8400-e29b-41d4-a716-446655440011` (canonical `zoom`) and its capability *Join meetings* `9a7e0000-0000-4000-8000-000000000010` (`zoom-meetings-join`, group Meetings, `read_only: false`). Alice has never connected Zoom.

**Step 1 — 2026-11-28 09:00:00: Alice approves Google Workspace at Full**. The request carries the Full marker, and the broker stores Full intent (FR-004):

```http
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Content-Type: application/json

{ "granted_permission_sets": { "770e8400-e29b-41d4-a716-446655440001": { "intent": "full" } } }
```

**Step 2 — 10:00:00: the operator adds *Manage spaces* to the set and to the agent's entry** through the Admin API 4.0.0.

**Step 3 — 10:05:00: the agent exchanges a token for Google (US5.1)**. The effective scopes are `calendar.readonly calendar.events drive.readonly drive.file drive chat.messages.readonly chat.messages.create chat.spaces`, capped by the service-requirement ceiling. Policy receives nine references, including `{ "id": "9a7e0000-0000-4000-8000-000000000009", "canonical_id": "google-chat-spaces" }`. Alice did nothing.

**Step 4 — 11:00:00: the operator makes *Create and edit events* mandatory in the agent's entry (US5.3)**. Alice's Full intent entry already holds it. Carol's Read-only intent entry never resolves to a write capability, so it lacks it:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange&subject_token=eyJ...carol&...

HTTP/1.1 403 Forbidden
Content-Type: application/json

{
  "error": "access_denied",
  "error_description": "grant references a missing permission set; re-consent required",
  "error_uri": "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"
}
```

**Observable result**: Carol opens the `error_uri`, sees *Create and edit events* checked and locked, and approves. Her next exchange succeeds.

**Step 5 — 12:00:00: the operator adds *Join meetings* to the set, to Workspace Assistant's entry and to its service requirements for Zoom (US5.4)**. Alice's Full intent entry now resolves to ten capabilities. Her next exchange for Google succeeds as in Step 3. Her exchange for Zoom finds no session:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange&subject_token=eyJ...alice&resource=...zoom...&...

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "invalid_grant",
  "error_description": "provider session is missing or unusable; re-authentication required",
  "error_uri": "https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440011/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fzoom"
}
```

**Observable result**: Alice's grant is unchanged and needs no new consent. Her delegation detail lists Zoom as "Not connected" with a Login action. After she logs in through the `error_uri`, her Zoom exchange succeeds.

### Journey 5 — An operator creates agents in both consent granularitys (User Story 6, Scenarios US6.1–US6.3)

**Step 1 — 2026-11-28 12:00:00: the operator creates Docs Helper without a capability list or `consent_granularity` (US6.2)**. The Admin API 4.3.0 derives the granularity. Response abbreviated:

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
Content-Type: application/json

{
  "display_name": "Docs Helper",
  "description": "Summarises documents in your Drive",
  "canonical_id": "docs-helper",
  "permission_sets": [
    { "permission_set_id": "google-workspace", "requirement_type": "optional" }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440002",
  "display_name": "Docs Helper",
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "optional" }
  ],
  "consent_granularity": "services",
  "...": "..."
}
```

Alice's consent screen for Docs Helper is today's per-service screen, and its My Agent Delegations card opens `/agents/550e8400-e29b-41d4-a716-446655440002`.

**Step 2 — 12:10:00: the operator switches Docs Helper to the capability screen (US6.3)**. The `PUT /api/agents/550e8400-e29b-41d4-a716-446655440002` body repeats the definition from Step 1 and adds `"consent_granularity": "capabilities"`. The response echoes `"consent_granularity": "capabilities"`, and Alice's consent screen now shows the Read-only mode switch.

**Step 3 — 12:20:00: the operator replaces Docs Helper with the Step 1 body (US6.3)**. `consent_granularity` is omitted, so the broker derives `services` again.

For Workspace Assistant, whose entry lists capabilities, the same create request without `consent_granularity` returns `"consent_granularity": "capabilities"` (US6.1).

## Requirements *(mandatory)*

### Functional Requirements

**Consent screen**

FR-001 to FR-007 apply to agents whose Consent Granularity is `capabilities` (FR-016).

- **FR-001**: The permissions card MUST NOT show OAuth2 service names or scopes. It shows permission sets and, in the expanded row, capability names under group-name headings. It shows only the capabilities that the agent's entry lists. The one exception is the heading of a requested-service group, which names the service that the agent asked for through a Virtual Service Scope (plan decision D4). Inside that group, every capability that supplies a scope the request needs carries an **Asked for** badge, which names neither the service nor the scope. A covering set opens its capability list while the request is not allowed yet, and the group status and the reason under Save refer to the marked capabilities instead of scopes.
- **FR-002**: The consent screen MUST provide one global **Read-only mode** switch. Switching it on sets every included set to its read-only preset: it unchecks every optional capability that is not read-only and checks every read-only one. Switching it off restores each set's Full preset. Its displayed state is derived: on when every included set is exactly at its read-only preset, off when every included set is at its Full preset, and **Partly** otherwise.
- **FR-003**: Each included set MUST show a **Read-only / Full** preset control. The read-only preset is the read-only capabilities plus the mandatory ones. The Full preset is every capability that the agent's entry lists, except a capability that needs a service outside the agent's service requirements (plan decision D2). The control shows **Custom** when the selection matches neither preset. Optional sets keep today's include toggle, and switching a set off withholds all its capabilities, mandatory ones included.
- **FR-004**: On first consent, the capabilities in the agent entry's list MUST start checked, and mandatory ones MUST be locked on. When an approved set's selection equals its Full preset, the grant MUST store that set's entry as Full intent, not as explicit capability IDs. This holds whether the request carries the Full intent or the explicit IDs, and however the user reached the selection, except that explicit IDs equal to both the Full and the Read-only preset MUST stay explicit capability IDs, because they may be a Read-only approval that keeps a mandatory write capability (US1.10). A set approved at Read-only, through Read-only mode or its preset, MUST be stored as Read-only intent, even when the Read-only and Full presets are equal, unless a write capability is mandatory for the agent; then the Read-only preset MUST be stored as explicit capability IDs. Any other selection MUST be stored as explicit capability IDs. FR-015 is the one exception to storing a Full-equal selection as Full intent. No migration converts stored explicit-ID entries to an intent. They change only when the user approves again.
- **FR-005**: When a mandatory capability that writes remains granted under Read-only mode, its set's row MUST show **Keeps write access** and name that capability.
- **FR-006**: Connect Your Accounts MUST list exactly the services in the union of the selected capabilities' service scopes. Approve MUST require a connection only for those services.
- **FR-007**: The delegation detail page MUST summarise granted capabilities by group for each set, show the derived preset state, list withheld capabilities, and show connected accounts separately. An explicit-ID entry that equals the Full preset MUST show the **Full** preset with the note "Fixed at approval. New capabilities need your approval". Connected accounts MUST list every service that the granted capabilities need, including those that Full intent resolves to. A service without a connection MUST show "Not connected" with a Login action. **Change permissions** MUST rebuild the consent screen's selection from the stored grant. The page MUST show the delegation as **Expired** once its end date has passed, and as **Needs approval** when the grant authorizes nothing until the user approves again (a capability or set the agent no longer declares, a stale capability, or a newly mandatory capability), never as **Active**.

**Grant**

- **FR-008**: The end-user grant request MUST carry the per-set capability selection, as explicit capability IDs or an intent (Full or Read-only). The broker MUST store it as Feature 1's granted capabilities, with an intent where FR-004 requires it. The broker MUST reject, with `400` and no change, a grant that includes a capability outside the agent entry's list or one that needs a service outside the agent's service requirements, or repeats a capability. It MUST reject a capability-form selection that omits a capability mandatory for the agent with `409` and no change: the selection was built for an earlier definition of the agent, so the user must review the change before anything is stored. It MUST also reject a selection that leaves out every capability of the set that needs a service the agent's service requirements make mandatory, as the included-service form must include that service (FR-009); authorization requires a session for every mandatory service, so the capability screen must offer its login.
- **FR-009**: Feature 1's included-service request shape MUST remain accepted next to the new shape, for agents of either Consent Granularity, because the per-service consent screen of the `services` granularity sends it (FR-016). It keeps Feature 1's FR-010 meaning, including both rules: a service counts as required when a capability mandatory for the agent needs it, and including a service grants every listed capability whose services are all included.
- **FR-010**: The agent detail returned to the consent screen MUST expose, for each set, the capability entries that the agent may request, with group name, capability name, description, effective requirement, read-only flag, and the services each capability needs.
- **FR-011**: Every reader of a Full intent entry MUST resolve it to the capabilities that the agent's entry lists at the time of reading, within the agent's service requirements at that time (FR-003). Every reader of a Read-only intent entry MUST resolve it to those of them classified read-only, and never to a write capability. This covers token exchange, permit resolution, policy input, OAuth2 authorize, local impersonation, the delegation detail and the consent screen. An agent entry without a capability list resolves to every capability in the set, as Feature 1 specifies. Capabilities added later, to the agent's entry or, when the entry lists none, to the set, are therefore granted without new consent within the intent, and capabilities removed later drop out without failing closed.
- **FR-012**: Token exchange and permit resolution MUST fail closed when a resolved grant entry lacks a capability that is now mandatory for the agent: an explicit-ID entry, or a Read-only intent entry when the mandatory capability writes. The failure MUST cover the whole grant, including services that only other sets grant, until the user approves again. The response and consent-page error URI MUST be the same as Feature 1 uses for a stale capability, and OAuth2 authorize and local impersonation MUST treat the grant as needing consent. The broker MUST NOT add the missing capability to the grant on its own.
- **FR-013**: When an intent resolves to a capability that needs a service the user has not connected, the stored grant MUST stay unchanged, and token exchange MUST keep working for every other service. Token exchange for that service MUST fail with the existing missing-session response and session-recovery `error_uri` (ADR `20261106-141214-service-session-recovery-return`). OAuth2 authorize and local impersonation, which check every service the resolved grant includes, MUST require the user to connect that service first: authorize sends the user to the consent page and local impersonation returns `consent_required`.

**Consent Granularity**

- **FR-014**: Every agent MUST have a Consent Granularity, `services` or `capabilities`, which the Admin API exposes as `consent_granularity`. On create and on replace, an explicit value MUST be stored as given. An omitted value MUST be derived from the request: `capabilities` when at least one permission-set entry lists capabilities, and `services` otherwise. `null` and any other value MUST be rejected with `400`. The Consent Granularity is presentation-only (FR-016).
- **FR-015**: A grant request in the included-service form MUST NOT produce an intent. Its derived capabilities MUST be stored as explicit IDs, even when they equal the Full preset.
- **FR-016**: The Consent Granularity MUST select the consent screen only. `capabilities` shows this feature's screen and opens the delegation detail from My Agent Delegations. `services` shows today's per-service screen and opens it from My Agent Delegations. The end-user agent detail MUST expose the granularity. Changing it MUST NOT change any stored grant, token exchange or policy input, and the consent screen MUST rebuild an existing grant in either granularity from its stored capabilities.

### Domain Model

This feature adds no entity. It uses Feature 1's Capability, Capability Group, Capability Entry and granted capabilities. It adds an intent to Feature 1's granted permission set entry: an entry holds either an intent (Full or Read-only) or explicit capability IDs, never both.

**Value Objects**:

- **Capability Preset** (Read-only, Full, Custom): Derived per set from the read-only flags, the effective requirements and the selection. It is a screen state, never stored. Approving a set at the **Full preset** stores **Full intent** (FR-004), but the two stay distinct: the preset describes a selection, and the delegation detail can show the Full preset for an explicit entry that is not Full intent (FR-007).
- **Full intent**: The stored widening contract, distinct from the Full preset. A granted set entry's intent meaning "every capability that the agent's entry lists, within the agent's service requirements". It resolves at read time (FR-011).
- **Read-only intent**: The stored contract of a Read-only approval, distinct from the Read-only preset. A granted set entry's intent meaning "the read-only capabilities among those". It resolves at read time and never to a write capability (FR-011).
- **Read-only Mode state** (on, off, Partly): Derived across all included sets.
- **Consent Granularity** (`services`, `capabilities`): An agent attribute that selects the consent screen. It is derived from the agent's definition unless an operator sets it (FR-014). Despite its name, it only chooses the screen: it never changes how a grant is stored or what it means (FR-015, FR-016).

```mermaid
stateDiagram-v2
  [*] --> Full: first consent
  Full --> ReadOnly: preset control or global switch on
  ReadOnly --> Full: preset control or global switch off
  Full --> Custom: check or uncheck a capability
  ReadOnly --> Custom: check or uncheck a capability
  Custom --> ReadOnly: selection equals read-only preset
  Custom --> Full: selection equals Full preset
```

*New glossary terms for `ARCHITECTURE.md`: Read-only Mode, Capability Preset, Full intent, Consent Granularity, Offered Capability (the capabilities that consent offers for an agent's set: its effective capabilities within the agent's service requirements), Capability Selection (a user's per-set choice of capabilities, distinct from including a permission set and from the selection the SPA preserves across a login). Delegation is the user-facing name of a UserGrant (My Agent Delegations, the delegation detail).*

### API Requirements

- **API-001**: The end-user API (`api/enduser/openapi.yaml`) grant request and response MUST carry each set's capability selection (FR-008, FR-009). Agent detail MUST carry the data in FR-010. The grant response and the agent detail together MUST let the delegation detail show granted and withheld capabilities; no separate delegation-detail endpoint is added.
- **API-002**: The token-exchange response and the permit are unchanged from Feature 1. The permit carries the resolved capabilities of a Full intent entry and does not expose the marker. The Admin API moves from 4.0.0 to 4.3.0 only to add the optional agent member `consent_granularity` (FR-014), and the end-user agent detail exposes the same member (FR-016).
- **API-003**: All API changes MUST follow the Zalando RESTful API Guidelines and receive stakeholder approval before implementation (Constitution IV, X).

### Database Requirements

- **DB-001**: This feature MUST add the intent to stored grant entries in a new atomic `migrations/NNN_*.{up,down}.sql` pair after Feature 1's migrations `055`–`057`. The up migration MUST leave every existing entry as explicit capability IDs (FR-004). The down migration MUST fail, and change nothing, while any entry holds an intent, because explicit IDs cannot represent it without widening or narrowing the grant.
- **DB-002**: A separate atomic migration MUST store each agent's Consent Granularity as a required column restricted to `services` and `capabilities`. It MUST set existing agents with the rule of FR-014. Its down migration drops the column.

### Security Requirements

- **SR-001**: Unchecked optional capabilities MUST NOT be granted, so their scopes are not effective and policy denies their tools. The provider token is not downscoped (`048-authzen-delegation-pip` § 10).
- **SR-002**: The consent screen's claims, such as "Read-only mode", MUST NOT exceed what Feature 1's ADR states about the deployment controls behind gateway enforcement.
- **SR-003**: Every validation failure in FR-008 MUST fail closed. The broker MUST NOT widen a selection to "all capabilities" on bad data. Only a Full intent request or a capability-form selection equal to the Full preset at request time produces Full intent, and only a Read-only intent request produces Read-only intent. An included-service request never produces an intent (FR-015).
- **SR-004**: Full and Read-only intent let a grant widen without the user acting. This feature's ADR MUST record that exception to Feature 1's "no user gains access they did not grant" and name every operator change that is an authorizing act: a change to the agent's entry; a service requirement added or widened; for an agent entry without a capability list, a capability added to the permission set; and a capability reclassified as `read_only`, which widens Read-only intent. Each authorizing act MUST have an audit record that identifies the operator and the change (`agents.agent.updated`, `permissionset.permission_set.updated`, `capability.capability_group.updated`). Grant audit events MUST record Full intent as such.

### Frontend/Design System Requirements

- The `capabilities` screen uses new application-specific components next to `PermissionSetsList` and `PermissionSetCard` in `web/src/components/consent/`, plus the delegation detail view. Its cards show no service chips. Agents in the `services` granularity keep `PermissionSetsList` and `PermissionSetCard` unchanged (FR-016).
- The segmented preset control, the indeterminate (**Partly**) switch state and grouped checkboxes MUST use design-system primitives. A missing primitive, such as a segmented control, is a design-system contribution with Storybook stories.
- The design MUST meet WCAG 2.1 AA. The global switch exposes its mixed state to assistive technology (`aria-checked="mixed"` or an equivalent pattern). Locked mandatory checkboxes announce why they are locked. All controls are reachable by keyboard.

### Key Entities

- **Granted capabilities** (from Feature 1): Now chosen by the user instead of derived from included services. A granted set entry holds either explicit capability IDs or Full intent (FR-004, FR-011).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A user can restrict a multi-set agent to read-only access in one action: one switch, then Approve.
- **SC-002**: For agents in the `capabilities` granularity, no consent-screen permissions card shows an OAuth2 scope string, or a service name outside a requested-service group heading (FR-001). Each state in the E2E suite verifies this.
- **SC-003**: In the ExtProc E2E suite, every tool mapped to a capability that the user withheld is denied and every tool mapped to a granted capability is allowed (100% of mapped tools).
- **SC-004**: Every wireframed state (A–E) has a passing Playwright test and a screenshot.

## Assumptions

- Feature 1 has shipped: capabilities exist, grants store them, token exchange derives scopes from them, and policy receives `{id, canonical_id}` references to them in grant-context mode.
- Capability names and descriptions are operator-supplied plain text and are not localised by the broker.
- A grant's validity period, revocation and the session-token resumption flow are unchanged.
- "Writes" means `read_only: false`. The broker does not infer read-only status from scope names.
- Migrated capabilities from Feature 1 have `read_only: false`. Until operators remodel a legacy set, its read-only preset is its mandatory capabilities.
