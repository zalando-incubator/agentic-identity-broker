# Agent Icon Contract

**Status**: Proposed. The approval items AP-01 and AP-02 in [plan.md](../plan.md) cover this contract. Implementation publishes it in `api/admin/openapi.yaml` and `api/enduser/openapi.yaml` before any behavior change. The schema fragments are in [openapi-fragments.yaml](openapi-fragments.yaml).

## Admin API (version 4.3.0 → 4.4.0)

These existing operations gain the optional member `icon_svg`:

| Operation | Request schema | Response |
| --- | --- | --- |
| `POST /api/agents` | `AgentCreateRequest` | `201` `Agent` |
| `PUT /api/agents?external_id=…` | `AgentCreateRequest` | `201` or `200` `Agent` |
| `PUT /api/agents/{agent-id}` | `AgentUpdateRequest` | `200` `Agent` |
| `GET /api/agents`, `GET /api/agents/{agent-id}` | — | `Agent` |

A request value is optional and nullable. A non-null value must satisfy the unchanged SVG Icon document policy. Proposed (AP-01/AP-02): each API defines an owner-neutral `IconSvg` base; Admin `AgentIconSvg` and the retained `ServiceIconSvg` schema name reference it with `allOf`. Preserve all existing service constraints and references; the three end-user Agent members reference `IconSvg` directly. Field policy:

| Operation | Omitted | `null` | Permitted string |
| --- | --- | --- | --- |
| Creation (`POST`, reconcile creation branch) | no icon | no icon | stored exactly |
| ID-addressed `PUT`, reconcile update branch | preserved | removed | replaced exactly |

The reconciliation field-policy table gains this row:

| Fields | Omitted | `null` | Value |
| --- | --- | --- | --- |
| `icon_svg` | preserved | removed | replaced |

The no-op comparison includes `icon_svg`. A replay that omits the member, repeats the same source, or removes an icon that is already absent writes nothing, records no mutation, and returns the unchanged `updated_at`. On the ID-addressed `PUT`, an omitted `icon_svg` is the third exception to full replacement, beside `canonical_id` and `client_id`. That `PUT` keeps setting `updated_at`.

`Agent` responses return the exact accepted source and omit the member when the icon is absent. A JSON number, object, array, empty string, whitespace-only string, URL, path, or data URI is invalid.

Errors use the existing envelope and never echo source:

| Cause | Status | Body |
| --- | --- | --- |
| Not a string or `null` | `400` | `{"error":"invalid request body","message":…}` (`icon_svg has an invalid JSON type` on `POST` and ID-addressed `PUT`; reconciliation keeps its fixed decode message) |
| Size or UTF-8 | `400` | `{"error":"validation failed","message":"icon_svg must contain 1 to 65536 UTF-8 bytes"}` |
| Not a well-formed SVG document, including URLs and paths | `400` | `{"error":"validation failed","message":"icon_svg must be a well-formed SVG document"}` |
| Named prohibited construct | `400` | `{"error":"validation failed","message":"icon_svg contains prohibited content"}` |

A failed request creates no Agent and changes none. Authentication, not-found, conflict, and selector errors are unchanged.

The request body caps of `PUT /api/agents/{agent-id}` and `PUT /api/agents?external_id=…` rise from 512 KiB to 1 MiB. A larger body returns the existing `400 invalid request body` with `request body exceeds limit or cannot be read`. `POST /api/agents` is unchanged. Capability Group writes retain their independent 512 KiB cap; they must not inherit the Agent cap increase.

### Example (reconcile replay that omits the icon)

```http
PUT /api/agents?external_id=registry%3Aresearch-assistant HTTP/1.1
Content-Type: application/json

{"display_name":"Research Assistant","description":"Helps with academic research","permission_sets":[{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}]}

HTTP/1.1 200 OK
Content-Type: application/json

{"id":"550e8400-e29b-41d4-a716-446655440000","canonical_id":null,"external_id":"registry:research-assistant","display_name":"Research Assistant","description":"Helps with academic research","permission_sets":[{"permission_set_id":"a1b2c3d4-e5f6-7890-abcd-ef1234567890","requirement_type":"mandatory"}],"icon_svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-08T11:05:00Z"}
```

## End-User API (version 3.1.0 → 3.2.0)

| Existing response | Schema | New member | Meaning |
| --- | --- | --- | --- |
| `GET /api/consent/agents` → `data[]` | `AgentDelegation` | `iconSvg` | Current icon of each listed Agent |
| `GET /api/consent/agents/{agent-id}` → `data.agent` | `AgentDetail` | `icon_svg` | Current icon of the Agent |
| `GET /api/approvals/{id}` → `data` | `ToolApprovalSingleDetail` | `agent_icon_svg` | Current icon of the requesting Agent |

Each value is the exact accepted source from the current Agent, not a snapshot. The server omits the member when the icon is absent. Clients accept an omitted or `null` member and replace earlier state instead of merging it.

### Canonical concept and wire aliases

| Canonical domain concept | End-User 3.2.0 wire alias | Read model |
| --- | --- | --- |
| Agent Icon (`Agent.IconSVG`) | `iconSvg` | `AgentDelegation` |
| Agent Icon (`Agent.IconSVG`) | `icon_svg` | `AgentDetail` |
| Agent Icon (`Agent.IconSVG`) | `agent_icon_svg` | `ToolApprovalSingleDetail` |

These are projections of one current Agent Icon, not three artwork sources. **Proposed (AP-02)**: align all three End-User projections on `agent_icon_svg` as part of the End-User API 4.0.0 `logoUrl` removal target. Publish this compatibility direction in 3.2.0 documentation; do not rename any member or implement 4.0.0 in this feature. Rationale: a major-version migration can consolidate names without changing the reviewed 3.2.0 contract. Main alternative: rename the new members uniformly now, changing the reviewed object-specific naming before release.

`ToolApprovalSingleDetail` uses `allOf` to extend the unchanged `ToolApprovalDetail` base with optional `agent_icon_svg`; only `GET /api/approvals/{id}` references it. `GET /api/approvals/pending` and `GET /api/approvals/permanent` keep the base schema and never include `agent_icon_svg`. If the Agent lookup fails on `GET /api/approvals/{id}`, the response keeps its existing behavior: it has no display name and no icon.

Authentication and authorization are unchanged. Unauthenticated requests receive the existing `401` and no icon bytes. A principal who does not own an approval receives the existing `403`. No standalone image endpoint, SVG document route, fetch proxy, or public asset exists.

**Proposed (AP-02)**: Retain `logoUrl` on `AgentDelegation` and `AgentDetail` for compatibility, but mark it deprecated in favor of `iconSvg` and `icon_svg`, respectively. The broker keeps it unpopulated throughout 3.x; it is not an alias or fallback for SVG source. Document removal in End-User API 4.0.0, not in this feature. `AgentDetail` is a mixed-casing compatibility object: new `icon_svg` follows current `data.agent` metadata such as `display_name`, while legacy documented `logoUrl` remains camelCase. Do not rename unrelated fields to fix the pre-existing schema/wire casing drift.

### CIMD information authority

**Proposed (AP-02)**: document `CIMDMetadata.logo_uri` (`cimd_metadata.logo_uri`) as client-asserted, informational metadata, never Agent identity artwork. Keep the member and its URI type, optionality, and existing value delivery unchanged, with no deprecation or removal in this feature. It cannot override operator SVG, supply an initial/loading/failed fallback, or drive the CIMD section's artwork. Rationale: retaining client information does not grant it identity authority. Main alternative: deprecate `logo_uri` for removal in 4.0.0; that unnecessarily removes informational metadata.

### Example (delegation overview)

```json
{"data":[{"agentId":"550e8400-e29b-41d4-a716-446655440000","displayName":"Research Assistant","iconSvg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>","activeGrantCount":1,"lastModifiedAt":"2026-12-08T10:00:00Z"}]}
```

### Example (approval detail excerpt)

```json
{"data":{"id":"0f6c1e2a-3b4d-4e5f-8a9b-0c1d2e3f4a5b","agent_id":"550e8400-e29b-41d4-a716-446655440000","agent_display_name":"Research Assistant","agent_icon_svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>","tool_name":"read_document","status":"pending"}}
```

## Browser contract

The rules of `20261119-211813-service-icons-image-mode` apply. The SPA renders only `<img alt="" src="data:image/svg+xml;charset=utf-8,…">` with URI-encoded exact source, through the shared source-keyed image component. It never inserts SVG as markup and never uses `object`, `embed`, `iframe`, or document delivery. In-scope surfaces:

| Surface | Fallback while loading, when absent, or after an error | Size |
| --- | --- | --- |
| `DelegationCard` (`/delegations`) | existing initial `Avatar` | `lg`, rounded |
| Agent header (`/agents/:agentId`) | existing initial tile | 80 px |
| `ApprovalRequestSummary` on `/approvals/:id` | existing initial `Avatar` | `sm`, rounded |

Each changed identity block uses only operator SVG or its initial; neither legacy `logoUrl` nor client-asserted `cimd_metadata.logo_uri` supplies a fallback. Remove the separate CIMD information section's legacy `agentLogoUrl` input and the `CIMDConsentSummary` remote-image branch. Keep its non-artwork information unchanged; display neither `logoUrl`, `logo_uri`, nor operator SVG there. This is part of the proposed AP-02 single-artwork-authority rule, not a fourth icon surface. The name stays visible text and the accessible identity. The image has empty alt text, is hidden from assistive technology, and has no focus target. The image state is keyed by source, so a changed source loads again after an earlier failure. Approval list cards on `/approvals` keep their initial, because list data has no icon.

## Required contract cases

- Admin: create, get, list, ID-addressed update, and reconcile round-trip the exact source. Cover omit, `null`, and value on every write path and branch. Include case-variant and duplicate keys. Cover replay no-ops with unchanged `updated_at` and no mutation log. Every rejected write class leaves the stored Agent unchanged and creates none. An Agent PUT body of exactly 1 MiB is decoded, and one byte more is refused. Capability Group writes still decode a valid 512 KiB body and refuse one byte more through their own cap.
- End-user: each of the three members is present after configuration, replaced after replacement, and omitted after removal. The OpenAPI single-detail response references `ToolApprovalSingleDetail`; lists retain `ToolApprovalDetail`. Both legacy `logoUrl` members are deprecated with their replacement and 4.0.0 removal target named, remain unpopulated, and are not removed in 3.2.0. Document the Agent Icon wire-alias table and the 4.0.0 alignment target without renaming any 3.2.0 member. `CIMDMetadata.logo_uri` is documented as client-asserted informational metadata, never Agent identity artwork; its type, optionality, delivery, and non-deprecated status remain unchanged. All three Agent members reference the neutral `IconSvg` schema; `ServiceIconSvg` retains the same effective constraints. Browser tests with conflicting CIMD `logo_uri` and legacy `logoUrl` verify SVG-or-initial on the three identity blocks, no remote logo fetch, and unchanged non-artwork CIMD section content after removal of its logo input/branch. Approval lists never contain `agent_icon_svg`. A `401` without a principal and a `403` for another principal's approval contain no icon bytes.
- Logs captured during accepted and rejected writes never contain an icon sentinel.
