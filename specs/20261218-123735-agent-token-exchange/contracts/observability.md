# Observability Contract: Token exchange for agent-subject tokens

**Scope**: Broker token exchange, delegation check, service-account sessions and session sweep; gateway (ExtProc) exchange and policy path (issue #473).

**Binding sources**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`, `docs/reference/token-exchange.md`, ADR `033-request-security-context-propagation`, ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 9, Constitution Principles I and XV, spec FR-020, FR-029, SR-003, SR-008.

**Status**: Part of the design. It needs one amendment to LOGGING.md (§ 6 below, approval item D3 of [plan.md](../plan.md)).

## 1. Audit records (broker)

No new event identifier for exchange or delegation check. The existing records gain keys.

| `event` | Subject | Change |
|---|---|---|
| `token_exchange.token.exchanged` | any | gains `token_exchange.subject_category` |
| `token_exchange.token.exchange_failed` | any, once classified | gains `token_exchange.subject_category` |
| `tokenexchange.access_evaluation.permitted` / `.denied` / `.failed` | any, once classified | gains `subject_category` |

Keys for an agent subject:

| Key (exchange record) | Key (delegation-check record) | Value | Present |
|---|---|---|---|
| `token_exchange.subject_category` | `subject_category` | `agent` | always |
| `token_exchange.agent.id` | `agent_id` | agent UUID | once the agent is loaded (existing key) |
| `token_exchange.grant.id` | `grant_id` | grant UUID | once the grant is read (existing key) |
| `token_exchange.grant.version` | `grant_version` | integer | with the grant ID |
| `token_exchange.service_account.id` | `service_account_id` | account UUID | once the link is resolved; on the delegation check from step 9, on the exchange also on `account_not_ready` |
| `excess_scopes` | — | sorted list of scopes the token carries beyond the effective scopes | successful exchange with a non-empty excess only (FR-020) |
| `principal` | `principal` | — | **never** for an agent subject |

For a human subject the only change is the category key with value `human`; `principal` and every other key stay as they are, and no `service_account_id` appears.

Every agent-subject denial is one `…exchange_failed` or `…access_evaluation.denied` record with `token_exchange.failure_stage` and `token_exchange.failure_detail` (§ 3). The delegation-check record keeps its levels. The exchange record `token_exchange.token.exchange_failed` takes its level from the outcome: `Warn` for `authorization_denied` and for a rejected request, `Error` for an infrastructure or internal failure (LOGGING.md § 3). This also applies to a human subject.

**Actor**: for an agent subject the request security context is finalized with the anonymous actor and the calling peer. The `actor` key that the context handler adds to every record therefore never holds the agent UUID, and `calling_peer` is still present (research R15).

## 2. Service-account session records (broker)

Written by `ServiceAccountSessionService` and the sweep with `InfoContext`, after the write commits.

| `event` | Message | Written when | Keys |
|---|---|---|---|
| `session.service_account.obtained` | `service-account session obtained` | A token was obtained from a source and the session stored | `subject_category` (`agent`), `agent_id`, `service_id`, `service_account_id`, `session_id`, `service_account_kind`, `replaced` (bool), `triggered_by` (`on_demand`) |
| `session.service_account.removed` | `service-account session removed` | The sweep removed a session | `subject_category` (`agent`), `agent_id`, `service_id`, `service_account_id`, `session_id`, `reason` (`grant_missing`, `grant_expired`, `link_changed`), `triggered_by` (`sweep`) |

A reused session writes no record. A dry run writes no `removed` record. No record has a `principal` key.

## 3. Diagnostic vocabulary (`docs/reference/token-exchange.md`)

| Failure detail | Stage | Outcome | Recovery action | Recovery target |
|---|---|---|---|---|
| `grant_stale` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` *(new)* |
| `account_link_missing` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` |
| `account_ceiling_exceeded` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` |
| `account_kind_unsupported` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` |
| `account_not_ready` | `session_lookup` | `authorization_denied` | `fix_configuration` | `service_account` *(new)* |
| `account_repository_unavailable` | `grant_authorization` or `session_lookup` | `infrastructure_error` | `retry` | `none` |
| `account_decryption_failed` | `session_lookup` | `infrastructure_error` | `fix_configuration` | `broker_configuration` |

- For an agent subject, `grant_missing`, `grant_expired` and the coverage details keep their names and stage; their recovery is `fix_configuration` / `agent_delegation` instead of `reconsent` / `consent`. The classification function takes the subject category.
- Service-account session read, encryption and persistence failures reuse the existing `session_*` details.
- `subject_category_unsupported` remains, produced only by approval authentication.
- The exchange kind stays `third_party`.

## 4. Gateway (ExtProc)

| Signal | Change |
|---|---|
| `extproc.grant_context.denied` record | `grant_context.code` can hold the four new codes; gains `subject_category` when the denial states it |
| Exchange failure record for an agent-subject denial | Existing `logOperationError` keys; level `Warn`, as for the broker's record of the same denial (LOGGING.md § 3); message constant `token exchange denied for an agent subject`; gains `event` (`extproc.token_exchange.agent_subject_denied`) and `subject_category` |
| Approval denial for an agent | The gate's existing denial record; no new record |
| Policy decision records | unchanged |

ExtProc logs no principal for an agent subject and does not import `internal/domain/id`.

## 5. Spans, attributes and metrics

**Span attributes** (namespace `token_exchange`, already registered in OPENTELEMETRY.md § 4.1):

| Key | Value | Set on |
|---|---|---|
| `token_exchange.subject_category` | `human`, `agent` | broker exchange and delegation-check spans once classified |
| `token_exchange.grant.version` | integer | with `token_exchange.grant.id`, agent subjects |
| `token_exchange.service_account.id` | account UUID | agent subjects once resolved |

Scopes are not set on spans: the value set is unbounded.

**New spans**:

| Span | Kind | Started by |
|---|---|---|
| `tokenexchange.resolve_agent_grant` | internal | `GrantResolver`, steps 5–9 |
| `oauth2session.service_account_token` | internal | `ServiceAccountSessionService`, steps 11–13 |
| `oauth2session.service_account_acquire` | internal, new root linked to `oauth2session.service_account_token` | Shared acquisition of one flight (OPENTELEMETRY.md § 3.5); `error.type` on infrastructure failures |
| `storage.find_by_agent_and_service.service_account_session` | client | `ServiceAccountSessionRepository.FindByAgentAndService` |
| `storage.lock.service_account_session` | client | `ServiceAccountSessionRepository.WithLockedServiceAccountSession` |
| `storage.list.service_account_session` | client | `ServiceAccountSessionSweepRepository.ListServiceAccountSessions` |
| `storage.delete_unchanged.service_account_session` | client | `ServiceAccountSessionSweepRepository.DeleteUnchanged` |

Names follow the existing pattern `storage.<method>.<entity>`. If the locked replacement needs a second span for its commit, it is `storage.commit_locked.service_account_session`, as for `user_session`. Each gets a description in `docs/reference/telemetry-descriptions.yaml`, and `just telemetry-doc` regenerates `docs/reference/telemetry.md`.

**New metric instrument**:

| Instrument | Type | Unit | Attributes | Meaning |
|---|---|---|---|---|
| `oauth2session.sweep.service_account_sessions_removed` | Int64 counter | `{session}` | `triggered_by` = `sweep` | Service-account sessions removed by an admin sweep |

No existing instrument gains an attribute. No metric carries a principal, an agent ID or an account ID.

## 6. LOGGING.md amendment

§ 8 (Audit Records) currently requires `principal` or `operator_principal` on each audit record. It gains this rule:

> An audit record of a request whose subject is an agent identifies the subject with `agent_id` and `subject_category`. It has no `principal` key, because an agent UUID under a reserved principal key would be attributed to a person with the same text.

The PR description states this amendment and its rationale (Principle XV).

## 7. Data rules and required tests

- No record, span or metric contains a stored JWT, any part of one, a decrypted credential document or a credential fingerprint (SR-003, FR-029).
- Tests inject a buffer logger through the production constructors and assert, for an agent-subject exchange, an agent-subject denial, an agent permit and a sweep removal: the exact key set, the absence of `principal`, an `actor` that is not the agent UUID, and the absence of the stored JWT under test.
- A test asserts the attribute set of `oauth2session.sweep.service_account_sessions_removed`.
- A test asserts the level of the exchange record for an agent-subject denial (`Warn`) and for a dependency failure (`Error`).
- A human exchange test asserts that its record differs from today's only by the category key and, for a denial, by the level `Warn`.
