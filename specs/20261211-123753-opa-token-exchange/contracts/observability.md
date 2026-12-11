# Observability contract: token-exchange OPA authorization

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Sign-off**: plan.md API-DIAG | **Research**: R9
| **Standards**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`

No signal contains a claim value, raw token, Agent or Service label key or value, decision member
other than the closed `action` set, bootstrap value, bundle-service URL or credential, or a new
principal attribute. The impersonation engine's span, metric and log names
(`specs/20261120-153502-opa-impersonation-authorization/contracts/observability.md`) are unchanged.
The adapter takes a consumer descriptor; the values below are the token-exchange descriptor.

## Diagnostics

`token_exchange.failure_stage = client_authorization`, exchange kind `third_party`, also used by
`access_evaluation` and approval authentication:

| Detail | When | Exchange | AuthZEN |
| --- | --- | --- | --- |
| `client_policy_denied` (existing) | OPA `deny` | `403 access_denied` | `200 decision:false` |
| `opa_decision_invalid` (existing value, new kind) | Invalid decision | `500 server_error` | `503` |
| `opa_evaluation_failed` (existing value, new kind) | Error, timeout, cancellation | `500 server_error` | `503` |

`caller_canceled` keeps its existing override for a canceled caller. The value descriptions in
`internal/domain/tokenexchange/diagnostic.go` drop "an impersonation rule's" so they cover both
consumers; `just telemetry-doc` regenerates `docs/reference/telemetry.md`.

## Span

| Name | Scope | Kind | When | Attributes | Status |
| --- | --- | --- | --- | --- | --- |
| `tokenexchange.token_exchange.opa_evaluate` | `tokenexchange` | Internal | Each token-exchange OPA decision (exchange, evaluation, approval) | `token_exchange.authorization.action` (`allow`, `deny`, `invalid`, `error`, `canceled`); `token_exchange.policy.input_type` (`token_exchange`, `approval`); `error.type` (`opa_decision_invalid`, `opa_evaluation_failed`, failures only) | `Error` with a constant description for `invalid` and `error`; unset otherwise |

No decision-name attribute: the engine has one decision. Bundle downloads keep the shared
`telemetryhttp` transport spans.

## Metrics

All scope `tokenexchange`, created once per engine instance; constructor errors logged once at `Warn`.

| Name | Kind | Unit | Attributes | Changes when |
| --- | --- | --- | --- | --- |
| `tokenexchange.token_exchange_opa.revisions` | Counter | `{revision}` | `outcome` (`admitted`, `rejected`); `reason` (`none`, `compile_failed`, `prohibited_builtin`, `decision_absent`, `snapshot_failed`, `bundles_incomplete`) | Each candidate revision of the token-exchange engine |
| `tokenexchange.token_exchange_opa.revision_age` | Observable gauge (Float64) | `s` | none | Per export after the first admission |
| `tokenexchange.token_exchange_opa.bundle_downloads` | Counter | `{download}` | `bundle` (configured bundle names); `outcome` (`success`, `failure`) | Each completed download attempt, managed mode |
| `tokenexchange.token_exchange_opa.bundle_download_age` | Observable gauge (Float64) | `s` | `bundle` | Per export after the bundle's first success, managed mode |

## Log records

Same shapes and rate limits as impersonation, with token-exchange messages and events:

| Message | `event` | Level | Attributes |
| --- | --- | --- | --- |
| `token exchange policy revision admitted` | `token_exchange.policy.revision_admitted` | Info | `policy_label`, `policy_admission_id`, `bundle_count`, `duration_ms` |
| `token exchange policy revision rejected` | `token_exchange.policy.revision_rejected` | Warn | `policy_label`, `reason`, `error_kind`; `builtin` for `prohibited_builtin` |
| `token exchange policy not ready` | `token_exchange.policy.startup_failed` | Error | `reason` (`timeout`, `bootstrap_invalid`, `local_bundle_invalid`), `duration_ms` |
| `token exchange policy loaded from local bundle` | `token_exchange.policy.local_mode` | Info | `policy_label`, `file_count` |
| `token exchange policy bundle download failed` | `token_exchange.policy.bundle_download_failed` | Warn | `bundle`, `error_kind` |
| `token exchange policy bundle token unavailable` | `token_exchange.policy.token_unavailable` | Warn | `reason` |

`rule_count` and `rule` are omitted (one decision). Startup errors name
`token_exchange.authorization.opa.*` keys.

## Audit records

`token_exchange.token.exchanged`, `token_exchange.token.exchange_failed`, and the
`tokenexchange.access_evaluation.*` records add, when the decision reached authorization:

| Attribute | Values |
| --- | --- |
| `authorization_engine` | `cel` or `opa` |
| `policy_label` | OPA only: the deciding revision's manifest-label string |
| `policy_admission_id` | OPA only: the deciding revision's broker admission identifier |

A policy denial carries the observed `service_id`, and `agent_id`/`grant_id` when they were
resolved, in the internal audit only. Existing attributes keep their meaning. Approval
authentication logs keep their current events.

## ExtProc caller-policy denial (Proposed API-EXTPROC)

Reuse existing denial signals and bounded values; no new instrument/span/event name:

- Resolver observation: `authorization_denied` / `grant_context_denied`, never
  `resolution_error` / `invalid_response`, for exact `PolicyDeniedError`.
- Server diagnostic: `client_authorization` / `grant_context_denied`, with the existing
  authorization-denied classification; the detail now includes caller-policy denials as well as
  consent denials. Existing `extproc.grant_context.denied` at Info can carry the allowlisted
  `grant_context.code: client_policy_denied`; this is the only additional code value.
- Keep existing span/status and metric attribute sets; no new principal, credentials, labels,
  consent URL, response body or policy-input attributes. Ordinary consent denials and malformed
  response diagnostics remain unchanged. Update diagnostic descriptions and telemetry reference.
- Parser/resolver/server telemetry tests assert this classification on both request paths, no
  exported credential/label marker and no metric principal; no positive-cache entry for denial.

## Tests

- Redaction: value/pointer `%s`, `%v`, `%+v`, `%#v`, `slog.Any` and JSON/text handlers render
  `[REDACTED]` for nil, empty and populated inputs.
- Captured logs, spans, metrics and error bodies for allow, deny, invalid, error, timeout,
  rejection and startup failure contain no synthetic credential or label marker and no decision
  `reasons` member (SC-005).
- Span tests assert the constant name, attributes and status; metric tests assert outcomes and
  reasons per engine and that impersonation instruments do not change when only the token-exchange
  engine admits.
