# Contract: Observability and Audit

**Standards**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md` (Principle XV) | **Spec**: SR-004, FR-012, FR-014 | **Research**: R13, R16

## Spans and metrics

Migration `062` drops the `user_grant_included_services` view, and the repository methods that read it go with it (plan.md R3). Their storage spans change:

| Span | Change | Kind, attributes and status |
|---|---|---|
| `storage.count_agents_by_principal_and_service.user_grant` | Removed with `UserGrantRepository.CountAgentsByPrincipalAndServiceID` | — |
| `storage.list_agents_by_principal_and_service.user_grant` | Removed with `UserGrantRepository.ListByPrincipalAndServiceID` | — |
| `storage.list_including_expired_by_principal.user_grant` | Added for `UserGrantRepository.ListIncludingExpiredByPrincipal`, which lists every grant of a principal, including expired ones, for session dependency warnings | Client span from `startStorageSpan`, like every other `user_grant` storage span |

Removing a span name breaks dashboards and alerts that select it (`coding-standards/OPENTELEMETRY.md` §§ 3.2 and 4.2). Operators who used the two removed spans to watch session dependency warnings select `storage.list_including_expired_by_principal.user_grant` instead. No metric, attribute or other span is added, changed or renamed. `docs/reference/telemetry.md` is regenerated with `just telemetry-doc` and committed.

## Audit log events

| Event | Change |
|---|---|
| `consent.grant.created`, `consent.grant.updated` | `granted_permission_sets` and `previous_observed_granted_permission_sets` serialize the stored entries, so an intent entry appears as `{"permission_set_id": "…", "intent": "full"}` or `"read_only"`. This records the intent as such (SR-004). No field is added |
| `consent.grant.revoked` | Same serialization |
| `agents.agent.created` | Gains `consent_granularity`, the stored Consent Granularity (R16) |
| `agents.agent.updated` | Gains `consent_granularity` and `previous_observed_consent_granularity` (R16). It remains the audit record of one operator change that widens intent grants (ADR in research R11) |
| `permissionset.permission_set.updated` | Unchanged. Its `capabilities` and `previous_observed_capabilities` fields are the audit record of the other authorizing act: a capability added to a set that an agent entry without a capability list uses (SR-004, US5.5) |

No event carries a token, a provider scope value or a credential. Principals appear only as `id.Principal` under `principal`.

## Diagnostics

An FR-012 failure uses the existing grant-authorization diagnostic: detail `grant_permission_set_missing` with `Diagnostic.WithCapability` set to the missing mandatory capability's UUID. The AuthZEN evaluation log record carries it as the existing `capability_id` attribute. Nothing new is added.

## Required tests

- Buffer-logger tests through `consent.NewService` assert that a Full selection logs `intent: "full"` with no `granted_capability_ids`, that an explicit selection equal to Full also logs `intent: "full"` (Q2), and that a Read-only selection logs `intent: "read_only"`.
- Buffer-logger tests through the `agents` service assert `consent_granularity` on `agents.agent.created` and both values on `agents.agent.updated`. The audit table in `docs/reference/token-exchange.md` lists the new fields.
- `TestLoggedPrincipalsAreTyped` stays green.
