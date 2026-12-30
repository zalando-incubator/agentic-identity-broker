# Observability Contract: Per-agent service requirements sub-resource

**Scope**: The five Admin API operations of [admin-api.md](admin-api.md). There is no ExtProc signal.

**Binding sources**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`, Constitution Principles I and XV, spec FR-019, FR-020, SR-003, SR-004. One scoped amendment to `coding-standards/LOGGING.md` is needed (section 1).

## 1. Audit record

Each accepted change that stores something writes exactly one existing record after the commit:

| Property | Value |
|---|---|
| Event, message, level | `agents.agent.updated`, `agent updated`, `Info` |
| Keys | `agent_id`, `permission_sets`, `service_requirements`, `service_account_links`, `previous_observed_service_account_links`, `previous_observed_permission_sets`, `previous_observed_service_requirements`, `previous_observed_updated_at` |
| Added by the context handler | `actor`, `trace_id`, `calling_peer` |

- The key set is the one that a full replacement writes. No key is added, and the record stays outside the domain event ledger.
- `previous_observed_*` values come from the read under the row lock. `service_requirements` is the stored set.
- `permission_sets` and `service_account_links` are equal to their `previous_observed_` values, because a targeted change does not touch them.
- Reads, rejections, and unchanged `PUT` requests do not write the record.

### Amendment to `coding-standards/LOGGING.md` section 8

Section 8 requires `principal` or `operator_principal` in each audit record. The existing `agents.agent.updated` record has neither, and its consumers and the allowlist in `tests/e2e/grant_diagnostics_test.go` depend on the exact key set (FR-019, FR-021). This feature changes the code that writes the record and adds a caller, so Principle XV applies. The implementation adds this exception after the rule:

> - Exception: `agents.agent.updated` has no `principal` or `operator_principal` key. Its key set predates this rule, and consumers depend on it. The `actor` that the context supplies identifies the administrator. Each caller must finalize the request security context before the write and log with that context. Do not use this exception for another event.

The pull request description of the implementation states the amendment and its rationale. The alternative, a new `operator_principal` key, was rejected: it would repeat the value of `actor`, change the record of the full replacement, and change an existing acceptance test (SC-007).

## 2. Rejection record

The handler writes one record for each `POST`, `PUT`, or `DELETE` that it answers with `400`, `404`, or `409`:

| Property | Value |
|---|---|
| Message, level | `service requirement change rejected`, `Warn` |
| `operation` | `add`, `set`, or `remove` |
| `reason` | `invalid_body`, `agent_not_found`, `service_not_found`, `service_mismatch`, `requirement_exists`, `requirement_not_found`, or `rule_violation` |
| `agent_id` | Typed ID, only after the agent was resolved |

- The record has no `event`, like the rejection record of the self-grant resource.
- It never contains a value from the request: no scope, requirement type, service reference, error message, or body.
- The existing request log contains the request path, and with it the references in the address. It does not change.
- Rejected reads write no record.

Server-side failures write one `Error` record, `service requirement request failed`, with `operation` (also `list` and `get`) and `error_kind`. A timeout is logged the same way and answered with `504`.

## 3. Spans

| Span | Covers | Description for `docs/reference/telemetry-descriptions.yaml` |
|---|---|---|
| `storage.lock.agent_service_requirements` | Row lock and read of the definition | Locks one agent against other writers and reads its definition before a change to one service requirement. |
| `storage.commit_locked.agent_service_requirements` | Service lock, update, and commit | Stores the changed service requirements of a locked agent. A change that stores nothing has no such span. |
| `storage.get_by_ids.thirdparty_provider` | Lookup of names and canonical IDs | Existing; no change |

- The two `agent_service_requirements` spans are new. Both use `startStorageSpan`: kind `Client`, `db.system`, `db.operation`, and `storage.outcome` or `error.type`.
- The rule checks run between the two spans, so their duration is not counted as storage time. `WithLockedServiceAccountSession` has the same structure.
- A missing agent or service is recorded as `storage.outcome`, not as an error.
- There is no new attribute key and no new metric.

Run `just telemetry-doc` and commit `docs/reference/telemetry.md`.

## 4. Tests

- The audit record has exactly the key set above, and `actor` is the administrator of the request. The before and after sets match each change in a sequence of add, set, and remove (scenario 6.1).
- Rejected, unchanged, and read requests write no `agents.agent.updated` record (scenario 6.2).
- For rejected requests with a unique scope name and a unique requirement type, no log record and no span attribute contains these values (scenario 6.2).
- The service's client secret appears in no response, log record, or span attribute.
- Unit tests assert the closed set of `reason` values and that `agent_id` is absent before the agent is resolved.
