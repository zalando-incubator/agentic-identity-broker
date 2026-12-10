# Data Model: Configurable Icons for Agents

## Agent (existing aggregate root)

| Field | Type | Change |
| --- | --- | --- |
| `ID` | `id.AgentID` | unchanged |
| `DisplayName` | `string` | unchanged; remains the accessible identity |
| … | … | all other members unchanged |
| `IconSVG` | `*string` (`json:"-" db:"icon_svg"`) | **new**; nil means absent |

`storage.Agent.Copy()` copies the `IconSVG` target into a new pointer. Domain code never writes back through a pointer that it shares with a stored Agent.

## Agent Icon (value object)

Absent, or one accepted SVG document stored exactly as received.

**Invariants** (enforced by `model.ValidateIconSVG` in `storage.Agent.validateFields`):

- 1–65,536 bytes of valid UTF-8, measured after JSON decoding.
- Exactly one root element: `svg` in the `http://www.w3.org/2000/svg` namespace. Strict XML. No trailing content outside the root other than whitespace.
- The named rejections and DOCTYPE rules of `20261119-211813-service-icons-image-mode` apply.
- An empty or whitespace-only string is invalid. Only `null` removes the icon.

The icon has no identity, no repository, and no lifecycle apart from its Agent. It is not Object Metadata, CIMD metadata, or OAuth client identity. It grants nothing.

## Write transitions

| Current | Request member | Operation | Result |
| --- | --- | --- | --- |
| — | omitted or `null` | create (POST, reconcile creation branch) | absent |
| — | valid string | create | stored exactly |
| any | invalid string | any | `400 validation failed`; no Agent created or changed |
| absent or S | omitted | ID-addressed PUT, reconcile update branch | unchanged |
| absent or S | `null` | ID-addressed PUT, reconcile update branch | absent |
| absent or S | valid string T | ID-addressed PUT, reconcile update branch | T |

Reconciliation no-op: if the effective candidate equals the stored Agent, including the icon, the operation writes nothing, logs no mutation, and keeps `updated_at` (`sameDefinition`). Examples are an omitted icon, the same icon, or `null` when no icon is stored. ID-addressed PUT keeps its existing behavior: it always writes and sets `updated_at`.

## PostgreSQL

Migration `054_agent_icon_svg`:

```sql
-- up
ALTER TABLE agents
    ADD COLUMN icon_svg TEXT,
    ADD CONSTRAINT chk_agents_icon_svg
        CHECK (icon_svg IS NULL OR octet_length(icon_svg) BETWEEN 1 AND 65536);
-- down
ALTER TABLE agents
    DROP CONSTRAINT chk_agents_icon_svg,
    DROP COLUMN icon_svg;
```

Existing rows read as absent. The migration does no backfill, sets no default, and rewrites no timestamps. The rollback loses only icons. The application validator stays the authority for content. The check constraint only guards the stored shape.

## Read models (current values, no snapshots)

| Read model | Package | Member | Source |
| --- | --- | --- | --- |
| `AgentDelegation` | `internal/domain/consent` | `IconSVG *string` → `iconSvg` | Agent from the existing `GetByIDs` batch |
| `AgentMetadata` | `internal/adapters/http/handlers/consent` | `IconSVG *string` → `icon_svg` | Agent loaded for detail |
| `ApprovalDetail` | `internal/domain/approval` | `AgentIconSVG *string` → `agent_icon_svg` | Agent loaded by `enrichApproval` (detail only) |

Grants (`UserGrant`) and approvals (`ToolApproval`) store no icon.

## Relationships

```mermaid
erDiagram
    Agent ||--o| AgentIcon : "owns optional"
    Agent ||--o{ UserGrant : "delegated through"
    Agent ||--o{ ToolApproval : "requests"
    AgentIcon {
        string svg_source "1..65536 UTF-8 bytes"
    }
```

## Glossary entry (for `ARCHITECTURE.md` and the root `AGENTS.md` glossary)

**Agent Icon**: Optional visual value owned by an Agent: absent, or the exact permitted SVG source, never an empty string. It has no identity or lifecycle of its own and carries no authority. Delegation, Agent detail, and approval detail responses use the current Agent value, never a grant or approval snapshot. It renders only as a URI-encoded `<img>` data image.
