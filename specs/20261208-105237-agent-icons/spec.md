# Feature Specification: Configurable Icons for Agents

**Feature Branch**: `speckit/issue-520`

**Created**: 2026-12-08

**Status**: Draft

**Input**: User description:

> Configurable Icons for Agents
>
> Operators must be able to set an optional svg document for each agent through the Admin API. The UI must show the icon beside the agent name instead of the default initial placeholder. If no icon is set or the image cannot load, the UI must show the existing fallback.

## Clarifications

### Session 2026-12-08

- Q: When an existing Agent definition omits the icon, should ID-addressed updates and External-ID reconciliation preserve or clear the stored artwork? → A: (Accepted by jbspeakr on 2026-12-08: https://github.com/zalando-incubator/agentic-identity-broker/pull/684#issuecomment-7515032750) Preserve the stored icon in both operations; omission on creation creates no icon, explicit null removes it, and an otherwise unchanged reconciliation remains a no-op, including on replay.
  - Rationale: Aligns with existing service-icon semantics in `20261119-211813-service-icons-image-mode`, avoids accidental artwork loss from older writers, and gives both Agent update paths one consistent policy. FR-003, Scenario 1.6, and Journey 1 now define omission and replay behavior; no unrelated Agent field policy changes.
  - Alternative: Clear the stored icon on omission in both operations, treating it like most optional Agent full-definition fields; older writers would remove configured artwork.
  - Alternative: Preserve on ID-addressed updates but clear on reconciliation, allowing reconciliation to own the full artwork state at the cost of different omission rules between write paths.

### Session 2026-12-10 (planning reconciliation)

- The journeys and API requirements now use the contract drafted in `contracts/agent-icons.md`. That contract waits for maintainer sign-off as approval items AP-01 and AP-02 in `plan.md`. The Admin member is `icon_svg`. The end-user members are `iconSvg` on delegation entries, `icon_svg` on the Agent detail `data.agent` object, and `agent_icon_svg` on the single-approval response. Each name follows the casing of its existing object.
  - Reason: API-001 required planning to fix the names and fixed errors. FR-005 limits the approval surface to the detail, so the approval list responses do not carry the icon.
- Journey 3 now shows the existing validator message `icon_svg must be a well-formed SVG document` instead of illustrative wording.
  - Reason: SR-002 requires the service-icon policy, and its fixed messages already name `icon_svg`.
- The Agent `PUT` body cap rises from 512 KiB to 1 MiB (approval item AP-05), so a definition with maximum metadata and a maximum escaped icon is accepted.
  - Reason: FR-001 requires every valid definition to be accepted on each write path. The earlier cap could not hold both maxima.

### Session 2026-12-10 (review reconciliation)

- The concrete write journeys retain one existing mandatory Permission Set (`a1b2c3d4-e5f6-7890-abcd-ef1234567890`) in every request and response. Reason: the unchanged Admin contract requires at least one entry; the invalid-icon journey must fail only for its artwork.
- The three in-scope identity blocks use operator SVG or their initial, never legacy `logoUrl` or client-asserted `cimd_metadata.logo_uri`. The CIMD information section retains its non-artwork information but loses its legacy remote-logo input/branch; it displays neither new SVG, `logoUrl`, nor `logo_uri`. Reason: one authoritative artwork source avoids client metadata overriding operator artwork; the legacy members remain in the API but are proposed for deprecation under AP-02.

### Session 2026-12-11 (planning reconciliation)

- The four successful Admin Agent responses in Journeys 1 and 2 now show `"canonical_id": null`, as in `contracts/agent-icons.md`. Reason: the existing Admin `Agent` representation always serializes `canonical_id`, as `null` when unset; API-002 requires accurate response examples. Runtime behavior does not change.

### Architecture review reconciliation

- Proposed (AP-02): target End-User API 3.2.0, retaining both deprecated, unpopulated `logoUrl` members throughout 3.x and documenting their removal in 4.0.0, not this feature. Reason: 2.3.0 already identifies the capability contract; adding Agent artwork needs its own minor version, and immediate logo removal would be breaking.
- Proposed (AP-05): raise only Agent PUT body caps to 1 MiB; Capability Group writes keep an independent 512 KiB cap. Reason: sharing the Agent constant must not relax an unrelated resource limit.
- Proposed (AP-02): remove the CIMD information section's legacy logo input and remote-image branch while retaining its non-artwork information. Reason: SVG or initial must be the only Agent artwork path; an unpopulated API member must not leave a dormant remote-logo path.
- Proposed (AP-01/AP-02): introduce the owner-neutral `IconSvg` contract base, preserving service constraints and schema names. Reason: Agent and Service artwork share the SVG Icon policy, not ownership.

### Architecture review reconciliation — artwork authority and language

- Proposed (AP-02): explicitly document `CIMDMetadata.logo_uri` as retained client-asserted informational metadata, never Agent identity artwork, with unchanged optional URI shape and delivery and no deprecation in this feature. Reason (review F4): keeping client information does not grant it artwork authority; the SVG-or-initial rule and removal of the CIMD remote-image branch still apply. Main alternative: deprecate it for 4.0.0 removal, unnecessarily discarding information.
- Proposed (AP-02): the three End-User SVG members are wire aliases of the single Agent Icon concept. Document alignment on `agent_icon_svg` with the End-User API 4.0.0 `logoUrl` removal target; keep `iconSvg`, `icon_svg`, and `agent_icon_svg` unchanged in 3.2.0 and implement no 4.0.0 work here. Reason (review F5): a major-version migration can consolidate language without changing this feature's reviewed wire names. Main alternative: rename the new members uniformly before 3.2.0, changing the object-specific contract now. API-002 and Assumptions record these documentation obligations without adding a new journey or acceptance scenario.
- ADR `20261210-150016-agent-icons-image-mode` records the narrow partial supersession of the `20261119-211813-service-icons-image-mode` statement that existing agent images keep their present behavior, for the proposed `logoUrl` deprecation and removal of the CIMD remote-logo path. Reason (review F3): the new Agent artwork behavior must explicitly account for the earlier statement. Service artwork, user avatars, acceptance policy, and SPA headers stay unchanged; no scenario or artwork surface is added.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Give an agent a recognizable icon (Priority: P1)

An operator assigns SVG artwork to an Agent through the Admin API. People reviewing that Agent's delegation or tool approval see its artwork beside its name instead of the existing initial placeholder.

**Why this priority**: This is the requested operator-to-user outcome: recognizable Agents without separately deploying image files.

**Independent Test**: Assign an icon to one Agent, retrieve its configuration, and open the delegation overview, Agent detail, and a tool-approval detail for that Agent. Verify that each existing Agent identity block shows the artwork beside the unchanged name, while another Agent remains unchanged.

**Acceptance Scenarios**:

1. **Given** an operator creating an Agent with a valid SVG document, **When** creation succeeds and the Agent is retrieved and listed, **Then** the same icon is associated with that Agent in each response and remains configured after a broker restart. *(Scenario 1.1)*
2. **Given** an existing Agent without an icon and a user entitled to view its delegation, **When** an operator sets its icon and the user loads fresh delegation overview and Agent detail data, **Then** both identity blocks display the icon beside the unchanged Agent name instead of the initial, without changing permissions or controls. *(Scenario 1.2)*
3. **Given** a tool approval for an Agent with an icon, **When** its authorized reviewer opens the approval detail, **Then** the requesting Agent's icon appears beside its name and the approval's status, arguments, and decision controls are unchanged. *(Scenario 1.3)*
4. **Given** two Agents with different icons, **When** an operator replaces only the first Agent's icon and users load fresh data, **Then** the first shows the replacement throughout the in-scope identity blocks and the second retains its own icon. *(Scenario 1.4)*
5. **Given** an Agent identified by External ID, **When** an operator reconciles its definition with an explicit icon and then replays that same definition, **Then** the Agent keeps its UUID and icon, and the replay preserves the existing reconciliation no-op behavior. *(Scenario 1.5)*
6. **Given** an Agent with a configured icon, **When** an operator submits an otherwise identical definition omitting the icon through an ID-addressed update and then through External-ID reconciliation and its replay, **Then** every response and subsequent read retains the exact icon, and both reconciliation calls perform no write or mutation audit and preserve stored timestamps; fresh user-facing data still shows the same artwork. *(Scenario 1.6)*

---

### User Story 2 - Recognize agents when artwork is absent or unavailable (Priority: P1)

Users can still identify and manage an Agent when it has no icon, when the operator removes its icon, or when the browser cannot display it.

**Why this priority**: Optional artwork must never obstruct delegation or approval decisions, including for all pre-existing Agents.

**Independent Test**: Open the same Agent with no configured icon, with a successful icon, with a failed image load, and after removal. Verify the existing fallback, visible name, and controls in each applicable state.

**Acceptance Scenarios**:

1. **Given** an Agent created without an icon through Admin creation or the creation branch of External-ID reconciliation (with the icon omitted or explicitly null), or an existing Agent never assigned one, **When** a user opens an in-scope identity block, **Then** it shows its existing initial fallback and name. *(Scenario 2.1)*
2. **Given** an Agent with a configured icon, **When** its image load fails, **Then** the identity block shows its existing fallback rather than a broken-image indicator, and the user can continue the page's normal actions. *(Scenario 2.2)*
3. **Given** an Agent whose icon previously failed to load, **When** an operator replaces it with a working icon and the user loads fresh data, **Then** the new artwork is displayed; the earlier image error does not permanently suppress it. *(Scenario 2.3)*
4. **Given** an Agent with a configured icon, **When** an operator explicitly removes it and the user loads fresh data, **Then** all in-scope identity blocks return to their existing fallback without stale artwork. *(Scenario 2.4)*

---

### User Story 3 - Manage artwork without changing the trust boundary (Priority: P2)

Operators receive clear refusals for invalid artwork, and users can view accepted artwork without giving that content authority over the page or their identity.

**Why this priority**: Operator-provided image content is untrusted; visual customization must not weaken the broker's existing security controls.

**Independent Test**: Submit invalid documents through each Agent write path, verify the stored Agent is unchanged, and view accepted artwork while observing page behavior and resource requests.

**Acceptance Scenarios**:

1. **Given** a valid Agent definition, **When** an operator submits an invalid, oversized, or prohibited icon through creation, ID-addressed update, or External-ID reconciliation, **Then** the request fails with a validation error that does not echo the artwork and neither creates an Agent nor changes any stored Agent properties. *(Scenario 3.1)*
2. **Given** an authorized user viewing accepted artwork that contains external references, **When** the icon is displayed, **Then** no artwork-driven external resource request, script execution, navigation, or interactive content occurs, and the visible Agent name remains available. *(Scenario 3.2)*
3. **Given** a caller without the existing authorization to receive an Agent's user-facing data, **When** the caller requests that data after an icon is configured, **Then** the existing authentication and authorization outcome remains unchanged and the response does not disclose the icon. *(Scenario 3.3)*

### Edge Cases

- An empty or whitespace-only document is invalid, not a request to remove artwork. Explicit removal is distinct from invalid input.
- URLs, filesystem paths, encoded data URIs, and non-string values are not SVG documents and are refused.
- A document at the accepted decoded-byte limit is eligible; one byte above it is refused. Escaped input is measured after decoding.
- A valid document can be blank, reference missing local artwork, or use browser-ignored geometry. Such content is not necessarily a load failure; no visual-quality or nonblank-image guarantee is added.
- A failed icon must not change another Agent's image state or prevent a later replacement from loading.
- Existing Agent names, including their current fallback rules, remain authoritative. Icons are decorative and never the only identification.
- Existing data caches may retain an earlier image until refreshed; this feature does not introduce live push or change cache lifetimes.
- Existing optional logo URL fields are not an alternative way to write the new SVG document. Their precedence is stated under Assumptions.
- Omitting the icon preserves stored artwork on ID-addressed updates and existing-Agent reconciliation; omission or null on creation leaves the icon absent. An otherwise identical reconciliation with an omitted icon, including its replay, is a no-op. Explicit null removes artwork; replaying that removal with no other effective change is also a reconciliation no-op.

## Concrete Example Journeys *(mandatory)*

All values are synthetic. **Mira** operates the Admin API behind its existing administrative access boundary. **Alice** (`alice@example.com`) uses the broker through the existing authenticated user boundary. Their Agent is **Research Assistant**, UUID `550e8400-e29b-41d4-a716-446655440000`. It already has the definition shown below, including one mandatory Permission Set, no icon, and no unrelated optional configuration or Object Metadata to preserve. The existing synthetic Permission Set `a1b2c3d4-e5f6-7890-abcd-ef1234567890` covers the Agent's required service scopes. Every write and corresponding Agent response below retains that same entry, satisfying the unchanged minimum-one-entry rule. Alice has an existing delegation and a pending tool approval for it.

The HTTP examples retain the existing Agent routes and required definition fields. `icon_svg` is an additive contract drafted in `contracts/agent-icons.md`. It is not an already-supported Agent field. The Admin and end-user contracts need maintainer approval (approval items AP-01 and AP-02 in `plan.md`) before implementation. JSON examples below are complete minimal representations for this example Agent; they do not prescribe how end-user projections are named. This feature adds no deployment configuration and does not issue tokens.

### Journey 1 — Mira sets artwork and Alice recognizes the Agent (User Story 1, Scenarios 1.1–1.6)

**Step 1 — Before customization:** Alice opens `/delegations` and sees the existing initial beside Research Assistant.

![State A: existing initial before customization](wireframes/journey-1-a-initial.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Delegations - before customization":
  header:
    text "Agent delegations" bold size=large
  panel:
    row:
      avatar "R" size=large
      text "Research Assistant" bold
    text "Manage this agent's delegated permissions" muted
    button "View details"
```

</details>

**Step 2 — Mira assigns a square icon:** She sends an otherwise valid Agent definition with explicit SVG source. No external image host or upload UI is needed.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>"
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>",
  "created_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-08T11:00:00Z"
}
```

The existing administrative access boundary applies to the request; this example introduces no new credential or user-controlled identity header. For creation (Scenario 1.1), the same definition with explicit source goes to existing `POST /api/agents` and returns `201 Created` with the newly assigned UUID; subsequent Admin get/list and a restart retain the source. For reconciliation (Scenario 1.5), the existing `PUT /api/agents?external_id=registry%3Aresearch-assistant` uses the same definition and existing selector rules. Repeating an identical definition returns `200 OK` without a mutation or timestamp change, under `047-unique-agent-external-id-reconcile`.

**Step 3 — Alice reloads the overview:** Fresh Agent data replaces State A with State B. The square placeholder below represents the uploaded artwork, not a new text label in the product.

![State B: configured artwork beside the Agent name](wireframes/journey-1-b-icon.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Delegations - after customization":
  header:
    text "Agent delegations" bold size=large
  panel:
    row:
      image label="Square SVG" width=48 height=48
      text "Research Assistant" bold
    text "Manage this agent's delegated permissions" muted
    button "View details"
```

</details>

**Step 4 — Alice selects View details:** The Agent detail header uses the same icon beside Research Assistant, with the same delegation controls and permission selections as before.

**Step 5 — Alice opens the pending tool approval:** Its requesting-Agent identity uses the same artwork; the request and its available decisions are unchanged.

![State C: configured artwork on an existing approval](wireframes/journey-1-c-approval.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Tool approval - configured icon":
  header:
    text "Review tool request" bold size=large
  panel:
    text "Requested by" muted
    row:
      image label="Square SVG" width=32 height=32
      text "Research Assistant" bold
    text "Read the selected research document"
    row:
      button "Deny"
      button "Approve" primary
```

</details>

**Step 6 — Mira replaces the square with a circle:** She repeats Step 2 with `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`. After fresh data, the same Agent shows the circle on all three surfaces. A separate Agent, Data Analyst, retains its own icon.

**Step 7 — Mira's older writer omits the icon (Scenario 1.6):** With the circle stored, Mira sends the otherwise identical definition without `icon_svg`:

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}]
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  "created_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-08T11:05:00Z"
}
```

The ID-addressed update retains its existing timestamp behavior; this feature adds no no-op guarantee to that operation. In a separate reconciliation variant, start with the same circle and timestamps, but with External ID `registry:research-assistant` already set on this Agent. Mira submits the same omitted-icon definition:

```http
PUT /api/agents?external_id=registry%3Aresearch-assistant HTTP/1.1
Host: admin.broker.example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}]
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "external_id": "registry:research-assistant",
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  "created_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-08T11:05:00Z"
}
```

Mira replays this reconciliation without an intervening change and receives the same representation and timestamps. Both reconciliation calls are no-ops with no write or mutation audit. Alice reloads all three identity surfaces and still sees the circle. If reconciliation instead creates a previously absent Agent, omission creates no icon (Scenario 2.1).

**Observable result**: Mira manages one Agent's artwork through its definition, and Alice recognizes that Agent across delegation and approval views. Older writers do not erase artwork by omitting the member. The icon neither changes Agent identity nor grants permissions.

### Journey 2 — Artwork fails, is replaced, and is removed (User Story 2, Scenarios 2.1–2.4)

**Step 1 — Alice opens Research Assistant's Agent detail:** Initially no icon is configured, so the existing R fallback is shown (the same state also applies to an Agent predating this feature).

**Step 2 — Mira sets the square using Journey 1, Step 2, and Alice reloads:** Normally the square appears. In the failure variant, the browser reports an image-load error and the identity block instead shows State D. No blocking dialog or new user action is required.

![State D: existing fallback after image failure](wireframes/journey-2-d-fallback.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Agent detail - image unavailable":
  header:
    row:
      avatar "R" size=large
      text "Research Assistant" bold size=large
  panel:
    text "Helps with academic research" muted
    text "Your delegated permissions"
    button "Save changes" primary
```

</details>

**Step 3 — Mira replaces the failed icon with the circle:** Alice reloads fresh data and sees the new artwork in place of R. A previous failure is not remembered for a different source.

**Step 4 — Mira explicitly removes the icon:** She submits the same full definition with `icon_svg: null`.

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": null
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "created_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-08T11:10:00Z"
}
```

**Step 5 — Alice reloads each in-scope view:** All return to the existing initial fallback (States A and D); no old square or circle remains after fresh data.

**Observable result**: Alice can identify and manage Research Assistant in every state, and Mira can undo customization without deleting the Agent.

### Journey 3 — Mira's invalid artwork is refused (User Story 3, Scenarios 3.1–3.3)

**Step 1 — Starting state:** Research Assistant has the valid square from Journey 1.

**Step 2 — Mira mistakenly submits a URL instead of a document:**

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],
  "icon_svg": "https://artwork.example.net/research.svg"
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "icon_svg must be a well-formed SVG document"
}
```

The message is the existing fixed validator message, which never contains source. The submitted URL is not fetched or echoed. Invalid input similarly fails creation and reconciliation without partial writes.

**Step 3 — Mira retrieves the Agent and Alice reloads:** The square and every other stored property remain unchanged; Alice still sees State B.

**Step 4 — Mira submits otherwise accepted artwork with an external visual reference:** Neither the broker nor Alice's image display fetches that reference. The artwork does not gain page interaction or script execution. A caller not entitled to Alice's Agent data still receives the existing refusal, without icon content; configuring artwork adds no public retrieval path.

**Observable result**: Artwork is optional display data, not a new source of page authority or a change to access controls.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Operators MUST be able to supply one optional SVG document for each Agent through the existing Admin create, ID-addressed update, and External-ID reconciliation operations. A document belongs only to its Agent; no shared asset catalogue is introduced.
- **FR-002**: Operators MUST be able to replace a configured icon and explicitly remove it. Creation without an icon MUST continue to succeed. Removing an icon MUST NOT remove the Agent or alter its permissions, grants, or approvals.
- **FR-003**: Omitting the icon member on an existing-Agent ID-addressed PUT or External-ID reconciliation MUST preserve the stored icon exactly. Omission or explicit null on creation, including reconciliation's creation branch, MUST create no icon. An otherwise identical reconciliation with an omitted member MUST be a no-op, including replay: no write or mutation audit, with stored timestamps preserved. Replaying explicit removal with no other effective change MUST likewise be a reconciliation no-op. ID-addressed updates retain their existing timestamp and mutation behavior. This additive icon policy MUST NOT change any other field's omission rules.
- **FR-004**: Accepted icon source MUST persist with the Agent and be returned unchanged on Admin create, update, reconcile, detail, and list representations. An absent icon MUST be omitted from response representations. Explicit null MUST mean removal on writes; clients MUST tolerate absent or null source on reads.
- **FR-005**: The UI MUST display successfully loaded configured artwork beside the Agent name instead of the existing initial placeholder in the delegation overview card, Agent grant/consent detail identity header, and requesting-Agent identity block on tool-approval detail. This feature MUST NOT add icons beside every textual Agent reference where no identity placeholder exists today.
- **FR-006**: Each in-scope identity block MUST retain its existing fallback when no icon is set or its image fails to load. Agent names and page actions MUST remain available regardless of image success. A changed source MUST get a new opportunity to load after a previous failure.
- **FR-007**: Fresh user-facing data MUST reflect the Agent's current configured icon, including replacement and removal; icons MUST NOT be copied as immutable grant or approval snapshots. Existing refresh and cache behavior remains unchanged.
- **FR-008**: Icon changes MUST leave Agent identifiers, client registration, permission selection, authentication, token claims, and authorization behavior unchanged. An otherwise identical reconciliation including the same explicit icon MUST remain a no-op under existing reconciliation rules.
- **FR-009**: Invalid artwork MUST be refused before any Agent creation or mutation; failures MUST leave the entire previous definition unchanged and return a fixed validation description without source content.

### Domain Model

```mermaid
erDiagram
    Agent ||--o| AgentIcon : "has optional artwork"
    Agent {
        uuid id
        string display_name
    }
    AgentIcon {
        string svg_document
    }
```

**Entities**: Agent retains its existing UUID and lifecycle.

**Aggregate**: Agent owns its optional icon. Updating artwork is an Agent definition change, not an independent asset lifecycle.

**Value Objects**: Agent Icon is absent or one accepted SVG document, with no identity of its own. It is presentation data, distinct from Object Metadata, CIMD metadata, and OAuth client identity.

**Domain Events**: Use the existing Agent mutation semantics; icon source must not enter audit records. No new business event is required by this specification. Planning must account for artwork in actual-change versus reconciliation no-op decisions and add the Agent Icon term to the architecture glossary before implementation.

### API Requirements

- **API-001**: Planning MUST define the additive Admin write/read member and necessary end-user projections in `api/admin/openapi.yaml` and `api/enduser/openapi.yaml` before implementation. `contracts/agent-icons.md` defines Admin `icon_svg`, the end-user members, omission semantics, and fixed errors. These need stakeholder approval (approval items AP-01 and AP-02 in `plan.md`) and are not approved by this document.
- **API-002**: API designs MUST document methods, paths, request/response examples, decoded size limits, validation failures, absence/removal rules, and the unchanged administrative and user access boundaries. End-user API documentation must include the supported use in `docs/api/`. Proposed under AP-02: document the three current Agent Icon wire aliases, their alignment on `agent_icon_svg` with the 4.0.0 `logoUrl` removal target (no rename in 3.2.0), and retained `CIMDMetadata.logo_uri` as client-asserted informational metadata, never Agent identity artwork, with unchanged shape/delivery and no deprecation.
- **API-003**: Existing Agent full-definition rules, canonical-ID resolution, External-ID uniqueness/reconciliation, timestamps, and unrelated field semantics MUST remain unchanged. The resolved icon omission policy is an additive field policy only.
- **API-004**: Artwork MUST be delivered only with appropriately authorized existing Agent data. No standalone image endpoint, SVG document navigation route, external fetch proxy, or public asset catalogue is introduced. APIs MUST follow the repository's existing Zalando RESTful API conventions.

### Database Requirements

- **DB-001**: Existing Agents MUST retain their identity and data, reading as having no icon until one is supplied.
- **DB-002**: If persistence requires schema changes, planning MUST provide atomic production migrations with both directions and PostgreSQL integration coverage for apply, rollback, and repeat application. Existing Agent storage and reconciliation remain the source of truth.

### Security Requirements

- **SR-001**: Operator-supplied SVG is untrusted. Agent icons MUST use the established service-icon acceptance and image-only safety boundary in `20261119-211813-service-icons-image-mode`; this feature does not authorize inline markup or active-document display. The policy's reuse for Agents must be explicit in the approved design.
- **SR-002**: Non-null documents MUST satisfy the existing service-icon document policy, including 1–65,536 decoded UTF-8 bytes, one well-formed SVG-namespace root, and its prohibited-content rules. Empty, whitespace-only, malformed, oversized, and prohibited documents MUST fail validation. Accepted source MUST not be silently rewritten.
- **SR-003**: Neither the broker nor rendered artwork MUST fetch external resources referenced by the document. Display MUST NOT execute artwork scripts, expose interactive content, or permit artwork-driven navigation. Existing page security headers and authorization checks MUST not be weakened.
- **SR-004**: Icon source MUST NOT appear in logs, traces, metrics, or validation errors. The source limit is not a guarantee of bounded browser rendering cost; resource-budget enforcement and a new SVG sanitizer are outside this feature.

### Frontend/Design System Requirements

- Use the existing design system and semantic tokens, preserving the single light theme and current visual direction. The feature changes Agent artwork, not page layout, branding, or controls.
- Keep the Agent name as visible text and the accessible identity. Artwork is decorative, must not add duplicate accessible names, and must not introduce keyboard focus targets. Existing interactions and WCAG 2.1 AA conformance must be retained.
- Preserve the existing placeholder's space, shape, and sizing conventions on each surface. Large or unusual intrinsic artwork dimensions must not displace names or controls.
- Before implementation, review the design-system index, decision trees, pairing guide, common mistakes, and current design principles. Reuse existing image and fallback mechanisms where they preserve these requirements.
- Each acceptance scenario must map 1:1 to an E2E scenario under `tests/e2e/`. UI scenarios require the existing Playwright harness and screenshots for meaningful artwork, fallback, replacement, and removal states, under Constitution Principles XIII and XIV.

### Key Entities

- **Agent**: Existing registered identity whose name and optional icon help users recognize the subject of delegation or approval decisions.
- **Agent Icon**: Optional operator-managed SVG artwork owned by one Agent, carrying no permissions or independent identity.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An operator can assign, replace, or remove an Agent's artwork with one successful definition write per action, without a separate image deployment.
- **SC-002**: All three in-scope identity surfaces display the correct Agent artwork after fresh data is loaded, with zero changes to displayed Agent names, permission selections, or decision controls.
- **SC-003**: In every absent-icon and image-load-failure acceptance case, users see the existing fallback and can complete the page's normal action without repairing artwork first.
- **SC-004**: Every invalid-artwork acceptance case preserves all previously stored Agent properties; no rejected creation leaves a new Agent behind.
- **SC-005**: Artwork replacement and removal remain effective after a restart and fresh data load, while other Agents retain their own artwork and identity.
- **SC-006**: All accepted-artwork security acceptance cases produce zero artwork-driven script executions, interactive navigation events, or external resource requests.

## Assumptions

- SVG document means source content submitted through the Admin API, not a URL, filesystem path, or client metadata document reference. Other image formats and an administrative upload UI are out of scope.
- The in-scope UI is the existing broker SPA. Existing initial-based identity blocks on delegation overview, Agent detail, and tool-approval detail are included; unrelated textual references, service icons, and user avatars are not redesigned.
- On the three in-scope identity blocks, operator `icon_svg` is the only artwork source: show the SVG when loaded, otherwise the existing initial. Legacy `logoUrl` remains API-compatible but is proposed for deprecation (AP-02), and neither it nor client-asserted `cimd_metadata.logo_uri` replaces operator artwork, including on absence or failure. The separate CIMD information section retains its non-artwork information but removes its legacy logo input and remote-image branch; it renders neither `logoUrl`, `logo_uri`, nor new SVG. Both legacy wire members remain unpopulated in 3.x and are proposed for removal only in 4.0.0. `CIMDMetadata.logo_uri` remains informational client metadata with unchanged shape and delivery, no deprecation, and no identity-artwork authority. The three current SVG wire aliases remain unchanged in 3.2.0; alignment on `agent_icon_svg` is proposed with the 4.0.0 logo removal target only. No new dependency on third-party image origins is introduced.
- No new deployment settings, feature flag, cache lifetime, image hosting service, or client-side artwork editor is needed.
- Artwork is not a verification badge or proof of Agent authenticity. Existing trusted names, identity resolution, delegation checks, and approval security remain authoritative.
- Binding references are `047-unique-agent-external-id-reconcile`, `20261127-130441-object-labels-annotations` (icons are not labels/annotations), and `20261119-211813-service-icons-image-mode` (existing artwork boundary). This specification grants no API or architecture approval.
- The omitted-member policy in FR-003 follows the accepted clarification above: preserve on both existing-Agent write paths, and no icon on either creation path.
