# Contract: Observability and Audit

**Standards**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md` (Principle XV) | **Spec**: SR-004, Domain Events | **Research**: R15

## Spans and metrics

- **Storage spans**: Every new repository method starts a storage span that follows the existing per-repository-method pattern (`storage.<operation>.<entity>`, client kind, the existing `db.*`, `error.type` and `storage.outcome` attributes): `storage.create.capability_group`, `storage.get.capability_group`, `storage.list.capability_group`, `storage.update.capability_group`, `storage.delete.capability_group`, `storage.get_by_ids.capability`, `storage.count_referencing_permission_sets.capability`, `storage.resolve_canonical_id.capability_group`, `storage.resolve_canonical_id.capability`, `storage.get_canonical_ids.capability`, `storage.count_referencing_capability.user_grant` and `storage.list_by_permission_set.agent`. Each has a description in `docs/reference/telemetry-descriptions.yaml`. The descriptions of the changed permission-set spans say capability entries instead of service scopes, and `storage.update.permission_set` now runs in a serializable transaction with the agent-reference re-check, tried up to three times.
- **Nothing else**: The feature adds no non-storage span, no span attribute key and no metric instrument, and renames none. The OPENTELEMETRY.md registry and the observability contracts of features 054 and earlier are otherwise unchanged.
- **Reference page**: After each Go change, `just telemetry-doc` runs, and the regenerated `docs/reference/telemetry.md` is committed.

## Audit log events

All events below are Info-level records with a constant lowercase message and an `event` attribute, as the existing `permissionset.permission_set.*` and `consent.grant.*` events use. Capability IDs, group IDs and canonical IDs are configuration identifiers, not credentials. No event carries a token, scope value from a provider response, or credential.

| Event | Emitted by | Fields |
|---|---|---|
| `capability.capability_group.created` | `capability.Service.Create` | `operator_principal` (`id.Principal`, `anonymous` without one), `capability_group_id`, `canonical_id` (if set), `capabilities` (list of `{id, canonical_id, read_only, service_scopes}`) |
| `capability.capability_group.updated` | `capability.Service.Update` | As created, plus `previous_observed_capabilities`, `previous_observed_updated_at` |
| `capability.capability_group.deleted` | `capability.Service.Delete` | `operator_principal`, `capability_group_id`, `canonical_id` (if set) |
| `permissionset.permission_set.created` / `.updated` (changed) | `permissionset.Service` | `operator_principal` (all three events, also `.deleted`); `capabilities` (entries) replaces `service_scopes`; `.updated` has `previous_observed_capabilities` in place of `previous_observed_service_scopes` |
| `agents.agent.created` / `.updated` (changed) | `agents.Service` | `permission_sets` entries now include `capabilities` when set |
| `consent.grant.created` / `.updated` / `.revoked` (changed) | `consent.Service` | `granted_permission_sets` entries carry `granted_capability_ids` instead of `included_service_ids`; `principal` stays `id.Principal` |

## Diagnostic logs

When exchange or evaluation fails closed because of a stale or undeclared capability (research R7), the existing grant-authorization diagnostic is used. That covers the stage and the detail `grant_permission_set_missing` or `grant_permission_set_undeclared`. The domain diagnostic carries the UUID of the first offending capability (`Diagnostic.WithCapability`). The AuthZEN evaluation log record in `internal/adapters/http/enduser/authzen_evaluation.go` is the only log record of that diagnostic, and it gains one attribute: `capability_id`, that UUID. The `/oauth2/token` path records the diagnostic only on its span, which gains no attribute, so it carries no `capability_id`. Principals appear only as `id.Principal`, under the reserved `principal` key.

## Required tests

- **Buffer-logger tests**: Tests inject a buffer logger through the production constructors (`capability.NewService`, `consent.NewService`) and assert the event names and field sets above.
- **Credential absence**: Grant-event tests assert that no `subject_token` or provider token appears.
- **Typed principals**: The existing `TestLoggedPrincipalsAreTyped` stays green.
