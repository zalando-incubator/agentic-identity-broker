# Observability Contract: Agent Grants and Service-Account Links

**Scope**: Broker admin operations for self-grants and agent links, plus the human-kind filtering of grant and session queries (issue #472). There is no ExtProc signal.

**Binding sources**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`, ADR `20261118-125900-domain-events-as-typed-log-records`, Constitution Principles I and XV, spec FR-018, SR-003, SR-004.

**Status**: Part of the design. It needs no amendment to a coding standard.

## 1. Audit records

`consent.AgentGrantService` writes them with `InfoContext` after the write commits. An unchanged replacement and a refused or failed operation write no record from this table. The identifiers are plain strings, not typed `domainevent` definitions, so the domain-event ledger does not store them and the end user never sees them (research R3, R13).

| `event` | Message | Written when |
|---|---|---|
| `consent.agent_grant.created` | `agent grant created` | `PUT` created the self-grant |
| `consent.agent_grant.updated` | `agent grant updated` | `PUT` changed the selection or expiry |
| `consent.agent_grant.revoked` | `agent grant revoked` | `DELETE` removed the self-grant |

| Key | Value | Events |
|---|---|---|
| `operator_principal` | `id.Principal` of the acting administrator | all |
| `agent_id` | `id.AgentID` | all |
| `grant_id` | `id.GrantID` | all |
| `granted_permission_sets` | The entries after the write (before it, for `revoked`), each with `permission_set_id` and `granted_capability_ids` | all |
| `valid_until` | RFC 3339 or absent | all |
| `version` | The stored version after the write (before it, for `revoked`) | all |
| `previous_observed_granted_permission_sets` | The entries before the write | `updated` |
| `previous_observed_valid_until` | The expiry before the write | `updated` |

The records carry **no `principal` key**. The self-grant's principal is the agent UUID, which `agent_id` already holds. A `principal` attribute would attribute the record to a human with the same text in any principal-keyed sink.

Agent audit records `agents.agent.created` and `agents.agent.updated` gain:

| Key | Value |
|---|---|
| `service_account_links` | Object from service UUID to service-account UUID after the write |
| `previous_observed_service_account_links` | The same before the write (`updated` only) |

A reconciliation replay that changes nothing writes no record, as today. `agents.agent.deleted` is unchanged; the self-grant and links it removes by cascade get no separate record.

`service.service_account.deleted` is unchanged. A delete refused because of a link writes no audit record. The existing write-failure diagnostic (`logWriteFailure`) records it at `Warn` with the storage error kind `conflict`.

Validation refusals of a self-grant write are logged once at `Warn` by the handler, with the constant message `agent grant write rejected` and key `reason`. The record includes `agent_id` only once the lifecycle service has resolved the target agent; selection-reference failures before that resolution omit it. Malformed request bodies and malformed `If-Match` headers return `400` without a rejection record. `reason` is a closed set: `undeclared_permission_set`, `ineligible_capability`, `duplicate_reference`, `unknown_reference`, `empty_permission_set`, `missing_account_link`, `unsupported_account_kind`, `ceiling_exceeded`, `invalid_expiry`, `version_mismatch`. The record has no `event` key, because it is a diagnostic.

## 2. Data rules

- No record contains a credential, a credential summary or a decrypted value (SR-003). Links and grants carry UUIDs only.
- Principals appear only as `id.Principal` under `operator_principal` (LOGGING.md § 5).
- Every test that adds a record asserts its exact key set, following `service_domain_event_test.go`. It also asserts that no `principal` key is present on `consent.agent_grant.*` records.

## 3. Spans

New repository methods start storage spans in the existing per-method pattern (`startStorageSpan`), with descriptions in `docs/reference/telemetry-descriptions.yaml`:

| Span | Method |
|---|---|
| `storage.get.agent_grant` | `AgentGrantRepository.Get` |
| `storage.save.agent_grant` | `AgentGrantRepository.Save` |
| `storage.delete.agent_grant` | `AgentGrantRepository.Delete` |
| `storage.is_linked.service_account_link` | `ServiceAccountLinkRepository.IsLinked` |
| `storage.get_ceilings.service_account` | `ServiceAccountCeilingReader.GetCeilings` (one credential-free batch/snapshot) |

The extracted one-method `ServiceSessionReferenceCounter`, `PermissionSetGrantReferenceCounter` and `CapabilityGrantReferenceCounter`, and split human core/query ports, keep existing query span names and descriptions; moving a method to a narrow port does not duplicate its signal. `AgentGrantAgentReader.Get` reuses the existing agent read span. Link reads and writes inside the agent repository's existing spans add no span. No span attribute, non-storage span or metric instrument is added. The `oauth2session.sessions` gauge keeps its attribute set and counts human-kind sessions only, which is every session before #473. `just telemetry-doc` regenerates `docs/reference/telemetry.md`.
