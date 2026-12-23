# Agent Icons in Browser Image Mode

**Status**: Accepted
**Date**: 2026-12-10
**Supersedes (in part)**: 20261127-130441-object-labels-annotations (512 KiB Agent PUT body cap; public-member JSON type-error messages on Agent POST and ID-addressed PUT; strict wire UTF-8 and surrogate validation on the matched `icon_svg` string); 20261211-142229-capability-object-metadata decision 5 (Capability Group cap shared with Agent writes; its 512 KiB value is retained); 20261119-211813-service-icons-image-mode (only the statement that existing agent images keep their present behavior)
**Extends**: 047-unique-agent-external-id-reconcile decision 2 (preserved omitted members)

## Context

Operators need recognizable Agent artwork on the delegation overview, the Agent detail header, and the tool-approval detail. These surfaces show an initial placeholder today. The end-user `logoUrl` members on `AgentDelegation` and `AgentDetail` exist in the contract, but the broker never populates them.

`20261119-211813-service-icons-image-mode` defines an SVG acceptance policy and an image-only rendering boundary for services. That decision covers only the third-party service. It does not cover Agents. The specification requires an explicit decision to reuse that policy for Agents (SR-001).

`20261127-130441-object-labels-annotations` sets a 512 KiB body cap for Agent ID-addressed `PUT` and collection `PUT`. The cap admits the largest annotation map when every byte is sent as a six-byte `\u00XX` escape (393,216 bytes). A maximum-size icon sent the same way needs another 393,216 bytes. A valid definition with both members at their limits does not fit in 512 KiB.

`20261211-142229-capability-object-metadata` decision 5 keeps the Capability Group request body at the 512 KiB cap that it shares with Agent writes. Raising the Agent cap must not raise the Capability Group cap with it.

The feature contract is `specs/20261208-105237-agent-icons/contracts/agent-icons.md`. The research record is `specs/20261208-105237-agent-icons/research.md`.

## Decision

### Ownership and persistence

The existing Agent aggregate owns an optional Agent Icon. Its value is absent or the exact accepted SVG source. It has no ID, repository, shared asset lifecycle, or grant or approval snapshot. PostgreSQL stores it in a nullable `agents.icon_svg` text column. An atomic migration adds the column with the check `icon_svg IS NULL OR octet_length(icon_svg) BETWEEN 1 AND 65536`. Every Agent read loads the column, so an update that preserves an omitted icon writes back the stored value.

### Acceptance policy

Agent icons use the document policy of `20261119-211813-service-icons-image-mode` without change: 1–65,536 decoded UTF-8 bytes, one SVG-namespace `svg` root, strict standard-library XML parsing, the named rejections, the DOCTYPE rules, and no resolver or fetch. Both aggregates call one domain validator. In both OpenAPI documents, owner-neutral `IconSvg` expresses this common policy. `AgentIconSvg` and the retained `ServiceIconSvg` schema name reference it with `allOf`, preserving service constraints and references; the three end-user Agent icon members reference `IconSvg` directly. The validator returns the same fixed messages, and the messages never contain source.

Validation runs in the Agent domain validation before any repository mutation (`Create`/`Update`). Required reads, including loading the stored Agent and `GetByExternalID` branch selection, may precede validation. A rejected icon on creation, ID-addressed update, or either reconciliation branch changes no Agent and creates none.

### Admin write semantics

Admin `AgentCreateRequest` and `AgentUpdateRequest` accept `icon_svg`. The `Agent` representation returns it.

| Operation | Omitted | `null` | Permitted string |
| --- | --- | --- | --- |
| `POST /api/agents`, creation branch of `PUT /api/agents?external_id=` | no icon | no icon | stored exactly |
| `PUT /api/agents/{agent-id}`, update branch of `PUT /api/agents?external_id=` | preserved | removed | replaced exactly |

The handler detects member presence with the same `encoding/json` key matching that sets the value. A body with differently cased or duplicate keys therefore cannot set the value without also counting as present. When the effective last matched `icon_svg` value is a JSON string, the handler also decodes that raw JSON string with `encoding/json/v2` so malformed wire UTF-8 bytes and unpaired UTF-16 surrogate escapes are rejected with the fixed `icon_svg` UTF-8 validation message rather than silently replaced with `U+FFFD`. Because the custom `AgentRequest` decoder wraps an internal field struct, `POST /api/agents` and ID-addressed `PUT /api/agents/{agent-id}` map `json.UnmarshalTypeError` to `<member> has an invalid JSON type` (or `request body must be a JSON object` for non-null, non-object JSON bodies) instead of leaking internal Go type names; syntax, read, and reconciliation decode errors are unchanged. Both narrow decoding adjustments partly supersede `20261127-130441-object-labels-annotations` for Agent writes. The reconciliation no-op comparison includes the icon. A replay with the same icon, an omitted icon, or a repeated removal of an absent icon writes nothing, records no mutation log, and keeps `updated_at`. Responses omit an absent icon. This is an additive policy for one member. It does not change the omission rules of other Agent members.

The Agent ID-addressed `PUT` and collection `PUT` body caps rise from 512 KiB to 1 MiB. A definition with a maximum annotation map and a maximum icon, both fully escaped, needs 786,432 bytes for these two members. This partly supersedes the 512 KiB Agent cap of `20261127-130441-object-labels-annotations`. Capability Group writes keep a separate `maxCapabilityGroupWriteBody = 512 << 10` instead of reusing `maxAgentWriteBody`; their 512 KiB cap must not rise as a side effect. This partly supersedes decision 5 of `20261211-142229-capability-object-metadata` only where it says that the Capability Group cap is shared with Agent writes; the Capability Group cap stays 512 KiB, and the rest of that decision is unchanged. Boundary tests decode a valid Capability Group body at 512 KiB and refuse one byte more, independently of the Agent 1 MiB boundary. The Service Account caps and the uncapped `POST /api/agents` read are unchanged.

### End-user projections

| Surface | Existing response | New member |
| --- | --- | --- |
| Delegation overview card | `GET /api/consent/agents`, `data[]` (`AgentDelegation`) | `iconSvg` |
| Agent detail header | `GET /api/consent/agents/{agent-id}`, `data.agent` | `icon_svg` |
| Tool-approval detail | `GET /api/approvals/{id}`, `data` | `agent_icon_svg` |

New names follow the current wire metadata. `AgentDetail` is a mixed-casing compatibility object: `icon_svg` follows `display_name` and `governance_url`, while the legacy documented `logoUrl` remains camelCase. Do not repair unrelated existing schema/wire casing drift. The value is the Agent's current source when the response is built. It is not a copy kept with a grant or approval. The approval list endpoints `GET /api/approvals/pending` and `GET /api/approvals/permanent` retain the unchanged `ToolApprovalDetail` schema. Only the single-detail response uses `ToolApprovalSingleDetail`, which extends that base with optional `agent_icon_svg`. This avoids repeating up to 64 KiB per listed approval for surfaces that the feature does not change. Existing principal authentication, approval ownership checks, and Agent lookup failure behavior apply unchanged. An Agent lookup failure on the approval detail gives no icon and keeps the existing name fallback.

The deprecated `logoUrl` members on `AgentDelegation` and `AgentDetail` remain unpopulated throughout End-User API 3.x and are scheduled for removal in 4.0.0, not this feature. The three SVG-source members are wire aliases of the single domain concept Agent Icon, not aliases of `logoUrl`. As part of the 4.0.0 removal target, align all three End-User projections on `agent_icon_svg`; publish this compatibility direction now, but implement no rename or removal in 3.2.0. `CIMDMetadata.logo_uri` remains client-asserted informational metadata, never Agent identity artwork, without deprecation or removal in this feature.

### Rendering boundary

The SPA renders Agent artwork only as `<img alt="" src="data:image/svg+xml;charset=utf-8,...">` with URI-encoded exact source. It uses the same image-state composition as service icons. It never inserts source as markup and never uses `object`, `embed`, `iframe`, or a document route. The image state is keyed by source, so a changed source gets a new load attempt after a failure. Each in-scope surface uses one rule: operator SVG or its existing initial placeholder while absent, loading, or failed. The legacy `logoUrl` members remain for compatibility but are deprecated in favor of `iconSvg`/`icon_svg`; they never supply the fallback. Client-asserted `cimd_metadata.logo_uri` never overrides or replaces operator artwork. Remove `agentLogoUrl` from `CIMDSection`, its `AgentGrantDetailPage` call, and the pass-through to `CIMDConsentSummary`; remove the summary's legacy remote-image branch. Keep its non-artwork information unchanged, with neither operator SVG nor client `logo_uri` artwork there. This closes the dormant path from deprecated `logoUrl` to remote artwork rather than relying on its current lack of server population. Removing the CIMD remote-logo path and deprecating `logoUrl` deliberately partly supersede only the statement in `20261119-211813-service-icons-image-mode` that existing agent images keep their present behavior. Service artwork, remote user avatars, the SVG acceptance policy, and built SPA security headers stay unchanged. The visible Agent name stays the accessible identity, and the image adds no focus target.

## Security analysis

Agent artwork has the same trust properties as service artwork. An authorized operator supplies untrusted bytes. The broker accepts only documents that pass the named-construct policy and never resolves references. Browser secure animated image mode, not source analysis, prevents scripts, interaction, and external loads. Acceptance tests in Chromium observe these properties on the three Agent surfaces.

The Agent detail endpoint returns Agent display data to any authenticated principal. The icon has the same exposure as the Agent name and description. The delegation overview contains only Agents with a grant of the principal. The approval detail requires the approval owner. Unauthenticated requests receive the existing `401` with no icon bytes. No public or shared image resource exists.

Icon source never enters logs, spans, metrics, mutation logs, domain-event references, or validation errors. The storage struct excludes the icon from its JSON encoding, so a generic serialization cannot copy it. The source limit is not a bound on browser rendering cost. Rendering-resource budgets remain out of scope, as for service icons.

## Consequences

There is no new dependency, configuration, feature flag, asset server, or builder wiring. Each Agent read carries up to 64 KiB more. Delegation lists repeat the source once for each listed Agent. Approval lists do not change size.

The Admin API minor version rises from 4.3.0 to 4.4.0 and the End-User API minor version rises from 3.1.0 to 3.2.0, with a new Agent icon changelog entry. End-User versions 2.3.0, 2.4.0, 2.5.0, 3.0.0, and 3.1.0 already describe granted capabilities, activity, the CIMD document client name, client-ID session invalidation, and agent-subject token exchange, so none of them can also identify the new icon contract. Admin API 4.2.0 and 4.3.0 likewise already identify agent self-grants with service-account links and service-account sessions in the session sweep. Version 3.0.0 was published before this feature and removed no logo member, so the removal target is the next major version, 4.0.0. Wire changes are additive or deprecations only; no logo member is removed before 4.0.0. The SPA removes its dormant CIMD remote-logo path.

A rollback migration drops the column and loses only Agent artwork.

## Alternatives

- **Clear on omission**: Most optional Agent members clear when omitted. Older writers would then erase artwork. The maintainer accepted preservation in the specification's clarification.
- **Icon on approval lists**: All approval surfaces would show artwork, but each list entry could carry 64 KiB. The specification limits the approval surface to the detail.
- **Repurpose `logoUrl`**: A remote URL would need external fetches and would not meet the SVG-document requirement.
- **Retain a `logoUrl` fallback branch**: It is never filled by the broker; deprecation and a single SVG-or-initial rule avoid competing artwork authorities without removing the wire member.
- **Full strict member decoding for `icon_svg` like `metadata`**: `20261127-130441-object-labels-annotations` keeps non-metadata members on `encoding/json` key matching. Consistent value/presence matching for the icon follows the service-icon pattern, including case-insensitive, last-wins duplicates, while still checking the effective matched `icon_svg` JSON string with `encoding/json/v2` so malformed wire UTF-8 and unpaired UTF-16 surrogates are rejected instead of rewritten to `U+FFFD`. Expanding strict duplicate-key decoding or moving all legacy identity presence flags would change unrelated field behavior; those checks remain unchanged (research R3).
- **Keep the 512 KiB Agent cap**: Valid definitions with large annotations and a large escaped icon would fail with a body-size error.
- **Raise Capability Group caps too**: Unrelated relaxation without an icon requirement; an independent constant preserves the existing 512 KiB protection.
- **Keep End-User API 2.3.0**: Would need an explicit versioning exception and would conflate the capability and icon contracts. Use 3.2.0 instead.
- **Remove `logoUrl` now**: Unnecessary breaking wire change; deprecate in 3.2.0 and set removal at 4.0.0.
- **Keep the dormant CIMD logo input**: Would preserve the earlier service-icons ADR's agent-image statement, but relies on `logoUrl` remaining unpopulated rather than enforcing one artwork authority. Remove the path and record the narrow partial supersession instead.
- **Rename all SVG-source members in 3.2.0**: Would align spelling immediately but disrupt the reviewed object-specific names. Keep the three wire aliases now and align them on `agent_icon_svg` with the 4.0.0 logo removal target.
- **Deprecate `CIMDMetadata.logo_uri`**: Unnecessary removal of client information. Retain it as informational, with no identity-artwork authority.
- **Use `ServiceIconSvg` as the shared base**: Avoids a new schema but gives the shared SVG Icon policy a service-owned name. Preserve that name as a compatibility wrapper around neutral `IconSvg`.

## References

Repository paths below are root-relative so the feature working copy and published ADR can be byte-identical.

- `adrs/20261119-211813-service-icons-image-mode.md`
- `adrs/20261127-130441-object-labels-annotations.md`
- `adrs/20261211-142229-capability-object-metadata.md`
- `adrs/047-unique-agent-external-id-reconcile.md`
- `adrs/20261204-150000-postgres-only-storage.md`
- [SVG secure animated mode](https://www.w3.org/TR/SVG2/conform.html#secure-animated-mode)
