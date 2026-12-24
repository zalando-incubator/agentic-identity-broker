# Observability contract: token-exchange OPA authorization

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Sign-off**: plan.md API-DIAG | **Research**: R9
| **Standards**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`

No signal contains a claim value, raw token, Agent or Service label key or value, decision member
other than the closed `action` set, bootstrap value, bundle-service URL or credential, or a new
principal attribute. The impersonation engine's span, metric and log names
(`specs/20261120-153502-opa-impersonation-authorization/contracts/observability.md`) are unchanged.
The adapter takes a consumer descriptor; the values below are the token-exchange descriptor.
This is the design for future signal implementation, not a declaration that these signals exist.
Reuse scope `tokenexchange` and the registered `token_exchange` attribute namespace
(`OPENTELEMETRY.md` §§ 2, 4.1); no new scope, namespace or coding-standard amendment is needed.

## Registry handoff

The descriptive registry is `docs/reference/telemetry-descriptions.yaml`. Its active mappings
must describe only emitted spans/keys: `tools/telemetrydoc` rejects unused entries. Add the new
span and two keys from the Spans section to `spans`/`attributes` when T049/T051 introduce their
emitters and regenerate `docs/reference/telemetry.md`. Describe the span as evaluation of the
third-party caller policy on one pinned OPA revision; describe the two keys using the bounded
outcomes and input types below. Extend `access_evaluation.decision` to cover caller-policy denial
without consent while preserving existing identifiers. Metric descriptions belong in
`metric.WithDescription`, not new YAML mappings; use the descriptions in the metric table below.
Existing shared `bundle` and `reason` descriptions apply to either configured OPA engine.
Do not rename, dual-emit or remove any existing impersonation signal or enum value.

## Diagnostics

`token_exchange.failure_stage = client_authorization`, exchange kind `third_party`, also used by
`access_evaluation` and approval authentication:

| Detail | When | Exchange | AuthZEN |
| --- | --- | --- | --- |
| `client_policy_denied` (existing) | OPA `deny` | `403 access_denied` | `200 decision:false` |
| `opa_decision_invalid` (existing value, new kind) | Invalid decision | `500 server_error` | `503` |
| `opa_evaluation_failed` (existing value, new kind) | Error, timeout, cancellation | `500 server_error` | `503` |

`caller_canceled` keeps its existing override for a canceled caller. A disconnected caller has
no HTTP-response guarantee; correlate cancellation with the incoming trace context, wait for the
OPA and request spans to end, and assert no issuance/permit audit or provider work. Do not log a
trace ID manually. Approval create/sync keep `401 unauthorized` on deny and
`503 service_unavailable` on invalid/error; approval consume does not evaluate caller policy.
The value descriptions in
`internal/domain/tokenexchange/diagnostic.go` drop "an impersonation rule's" so they cover both
consumers; `just telemetry-doc` regenerates `docs/reference/telemetry.md`.

## Span

| Name | Scope | Kind | When | Attributes | Status |
| --- | --- | --- | --- | --- | --- |
| `tokenexchange.token_exchange.opa_evaluate` | `tokenexchange` | Internal | Each token-exchange OPA decision (exchange, evaluation, approval) | `token_exchange.authorization.action` (`allow`, `deny`, `invalid`, `error`, `canceled`); `token_exchange.policy.input_type` (`token_exchange`, `approval`); `error.type` (`opa_decision_invalid`, `opa_evaluation_failed`, failures only) | `Error` with a constant description for `invalid` and `error`; unset otherwise |

`token_exchange.authorization.action` is the evaluation outcome, not arbitrary policy output:
`allow` continues (or releases a held failure), `deny` stops authorization, `invalid` covers all
unsupported/malformed results (including `approval_required`), `error` covers conversion/evaluation
errors and evaluation deadlines, and `canceled` means the caller context ended. Only `invalid`
and `error` set `error.type` and `codes.Error`; caller cancellation sets neither. Both exchange
and AuthZEN evaluation use input type `token_exchange`; only approval create/sync use `tool_approval`.
Use typed string constants with value doc comments for both bounded sets.

No decision-name, operation, rule, claim, principal, policy-label or admission-ID attribute is
added to this span: the engine has one decision. Bundle downloads keep the shared
`telemetryhttp` transport spans, without URL/header/body attributes. Preserve the existing
OPA-internal credential-client tracing limitation in `OPENTELEMETRY.md` § 3.1; do not add
credential-request instrumentation as part of this feature.

## Metrics

Exactly four new instruments, all scope `tokenexchange`, created once per engine instance;
constructor/callback-registration errors logged once at `Warn`, with `error_kind=instrument_creation`,
never the raw error. Instrument failure must not affect authorization or startup. Unregister gauge
callbacks on close. No new decision counter or latency histogram is introduced.

| Name | Kind | Unit | Attributes | Changes when | Description (`WithDescription`) |
| --- | --- | --- | --- | --- | --- |
| `tokenexchange.token_exchange_opa.revisions` | Counter (Int64) | `{revision}` | `outcome` (`admitted`, `rejected`); `reason` (`none`, `compile_failed`, `prohibited_builtin`, `decision_absent`, `snapshot_failed`, `bundles_incomplete`) | Each candidate admission/rejection, managed or local mode | Candidate token exchange policy revisions by outcome and reason |
| `tokenexchange.token_exchange_opa.revision_age` | Observable gauge (Float64) | `s` | none | Per export after the first admission | Seconds since the active token exchange policy revision was admitted |
| `tokenexchange.token_exchange_opa.bundle_downloads` | Counter (Int64) | `{download}` | `bundle` (configured bundle-name set); `outcome` (`success`, `failure`) | Each completed attempt reported by the OPA bundle-status listener, managed mode | Token exchange policy bundle download attempts by bundle and outcome |
| `tokenexchange.token_exchange_opa.bundle_download_age` | Observable gauge (Float64) | `s` | `bundle` (configured bundle-name set) | Per export after the bundle's first successful download, managed mode | Seconds since each token exchange policy bundle was last downloaded successfully |

`none` pairs only with `admitted`; all other revision reasons pair with `rejected`:
`compile_failed` is parse/compile failure, `prohibited_builtin` is a removed built-in,
`decision_absent` means the exact configured rule is absent (data/nested-only values do not count),
`snapshot_failed` means policy/data could not be read/prepared, and `bundles_incomplete` means
not every configured bundle is present. Preserve the adapter's initial-incomplete-bundle behavior:
wait for readiness without counting/logging a rejected candidate before the first admission.
`success` includes an unchanged download; `failure` retains the active revision. Ages grow through
rejection/download failure, reset only on admission/success respectively, and export no point
before their first qualifying event. Do not enforce an age-based authorization cutoff.

Attribute sets in the table are exhaustive. Bundle names are operator-configured, never caller
input; no principal, entity ID, policy label/admission ID, label key/value, URL, HTTP status,
error text, rule or input type is a metric dimension. Engine identity comes from distinct
instrument names, not an extra dimension. Recording must survive canceled request contexts
(`context.WithoutCancel(ctx)` where applicable).

## Log records

Same shapes and rate limits as impersonation, with token-exchange messages and events:

| Message | `event` | Level | Attributes |
| --- | --- | --- | --- |
| `token exchange policy revision admitted` | `token_exchange.policy.revision_admitted` | Info | `policy_label`, `policy_admission_id`, `bundle_count`, `duration_ms` |
| `token exchange policy revision rejected` | `token_exchange.policy.revision_rejected` | Warn | `policy_label`, `reason`, `error_kind`; `builtin` for `prohibited_builtin` |
| `token exchange policy not ready` | `token_exchange.policy.startup_failed` | Error | `reason` (`timeout`, `bootstrap_invalid`, `local_bundle_invalid`), `duration_ms` |
| `token exchange policy loaded from local bundle` | `token_exchange.policy.local_mode` | Info | `policy_label`, `file_count`, `updates` (`restart_only`); once at startup |
| `token exchange policy bundle download failed` | `token_exchange.policy.bundle_download_failed` | Warn | `bundle`, `error_kind` (`http_status`, `transport`, `invalid_bundle`); at most once per minute per bundle |
| `token exchange policy bundle token unavailable` | `token_exchange.policy.token_unavailable` | Warn | `reason` (`unreadable`, `file_too_large`, `empty`); at most once per minute per engine |

`rule_count` and `rule` are omitted (one decision). Rejection `reason` and `error_kind` use the
same non-`none` revision-reason set above; `builtin` is only a removed built-in name, never policy
source. Compile failures may identify the operator-controlled module path as `module`, as in the
existing adapter, never source text or native OPA errors. Startup `reason` is exactly `timeout`,
`bootstrap_invalid` or `local_bundle_invalid`; token-file `reason` is exactly the three values
in its row. Download `error_kind` distinguishes error HTTP status, failure before a response,
and downloaded-but-not-activated bundle. Never include the response status text/body or cause.
Startup errors name `token_exchange.authorization.opa.*` keys without supplied values.

`policy_label` is the sorted `<bundle>=<manifest revision>` list joined with `,` (empty revision
is `<bundle>=`). `policy_admission_id` identifies the immutable successful admission using the
broker process-instance UUID and increasing admission sequence, unique across engine instances;
reused/empty manifest labels must still yield distinct admission IDs. Rejected candidates have no
admission ID. Labels and admission IDs are log/audit-only, never trace or metric attributes.
Keep OPA SDK/console and decision logging disabled; only these purpose-limited records are emitted.
Use the injected logger and context methods wherever a context is available.

## Audit records

`token_exchange.token.exchanged`, `token_exchange.token.exchange_failed`,
`tokenexchange.access_evaluation.permitted`, `tokenexchange.access_evaluation.denied`, and
`tokenexchange.access_evaluation.failed` add, when the decision reached authorization:

| Attribute | Values |
| --- | --- |
| `authorization_engine` | `cel` or `opa` |
| `policy_label` | OPA only: the deciding revision's manifest-label string |
| `policy_admission_id` | OPA only: the deciding revision's broker admission identifier |

Omit all three fields before authorization, and omit OPA fields for CEL. Capture them from the
revision that actually decided, not a later `Current()` read, including deny, invalid/error and
allow-with-held-error paths. Engine/revision fields are internal audit attributes only, not public
responses, permits, tokens or metric dimensions, and do not make an event ledger-eligible.

A policy denial carries the observed typed `service_id`, and typed `agent_id`/`grant_id` when
resolved, in the internal audit only; omit unknown IDs rather than placeholders. Preserve existing
diagnostic attributes and principal handling. Use `id.Principal` under reserved log keys, never
copied claim-map strings, `.String()` or `string(p)`. The central handler owns principal rendering
and contextual `trace_id`, `actor` and `calling_peer`. Do not add a principal to lifecycle/debug
logs or the new OPA span; existing per-owner spans use only `id.Principal.SpanAttribute` under
reserved `.principal` keys. ExtProc remains exempt from importing domain IDs and uses reserved
keys through its shared policy pipeline. Approval authentication logs keep their current events. A create or sync caller-policy denial adds
one `approval.caller_policy.denied` record (`Warn`) and a fault one `approval.caller_policy.failed`
record (`Error`), with `operation`, `reason` (the diagnostic detail), the engine/revision fields
above, and for create the verified `principal` and `agent_id`. Allowed requests and consume add no
record.

## Credential boundaries

Tokens/assertions, OAuth secrets/codes/verifiers, Authorization/Proxy-Authorization,
Cookie/Set-Cookie and approval `x-client-assertion` values never reach any signal. Claim maps,
OPA input/envelopes, Agent/Service label keys/values, annotations, policy/data source, ignored
decision members (including `reasons`), bootstrap values, bundle-service URLs and credential-file
contents are equally prohibited in logs, spans (including events/status), metrics and error bodies.
The validated claims/labels used for policy evaluation do not authorize exporting them.
Log only bounded metadata, never wrapped/native OPA, HTTP, provider or file-error causes.
Redact sensitive input types via `LogValue`, `String` and `GoString`; never log full request/entity
structs. Formatting redaction does not permit serializing the input as a signal.

Preserve envelope exclusions from `contracts/policy-input-decision.md` § 1/§ 5: authorization,
proxy-authorization, cookie and pseudo-headers, plus approval `x-client-assertion`; form fields
`client_assertion`, `subject_token`, `actor_token`, `client_secret`, `refresh_token`, `code` and
`code_verifier`; non-form bodies are omitted. Malformed query failures must remain value-free.

## ExtProc caller-policy denial (Proposed API-EXTPROC)

Reuse existing denial signals and bounded values; no new instrument/span/event name:

- Resolver observation: `authorization_denied` / `grant_context_denied`, never
  `resolution_error` / `invalid_response`, for exact `PolicyDeniedError`.
- Server diagnostic: `client_authorization` / `grant_context_denied`, with the existing
  authorization-denied classification; the detail now includes caller-policy denials as well as
  consent denials. Existing `extproc.grant_context.denied` at Info can carry the allowlisted
  `grant_context.code: client_policy_denied` and the denial's `subject_category`; this is the
  only additional code value.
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
- Span tests assert the constant name, Internal kind, exact attribute sets and status codes
  (not status-description text), including no `error.type`/error status on allow/deny/cancellation.
  Use an in-memory recorder and restore/shut down providers; cancellation must correlate by trace
  ID to the request that was canceled, not any previously ended span (Story 3.3).
- Metric tests use `sdkmetric.ManualReader` to assert all four kinds/units, exact attribute sets,
  each outcome/reason, age omission/reset/growth, callback cleanup, download rate limits and
  fail-open instrument creation. Updating only token-exchange policy must not change impersonation
  revision observations or identifiers; account separately for its independent download polling.
- Audit tests assert event names, typed IDs and engine/revision field presence/absence across CEL,
  pre-authorization failure, allow/deny/fault/cancellation and held-error paths; concurrent swaps and
  equal/empty manifest labels must retain the deciding admission's metadata (Stories 4.1–4.2).
- Typed-principal safety: retain `TestLoggedPrincipalsAreTyped` and add captured-handler assertions
  that existing exchange/evaluation/approval principal attributes equal the central policy output,
  not a raw synthetic principal. For existing principal-bearing spans assert the same through the
  production span pipeline; forbid any principal attribute on the new OPA span or any metric.
  Exercise ExtProc reserved-key rendering without importing broker IDs. Capture all sinks and
  assert no credential/claim/label/extra-member marker or raw principal escapes, including
  lifecycle rejection/startup errors. No principal belongs in message/error/status text.
- Story 4.8's sentinel/formatting journey complements, not replaces, JSON/text `slog.Any`, nil
  pointer, typed-principal and exhaustive metric-attribute unit tests (T023/T047/T049). Story 3's
  invalid/error/timeout/cancellation and ignored-extra-member expectations use the action/input
  sets above; no signal implementation is introduced by this design reconciliation.
