# Research: OPA authorization for token exchange

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Plan**: [plan.md](plan.md) | **ADR draft**: [adrs/20261211-131810-opa-token-exchange-authorization.md](adrs/20261211-131810-opa-token-exchange-authorization.md)

Each entry records the decision, its rationale and the main alternatives. Entries marked
**Proposed** are registered in [plan.md § Approval Items](plan.md#approval-items).

## R1 — Reuse the impersonation OPA adapter as a second instance

**Decision**: Instantiate the existing `internal/adapters/policy/opa` source a second time for token
exchange. Rename its port types from `Impersonation*` to consumer-neutral `Policy*` names
(`ports.PolicyInput`, `PolicyDecisionRef`, `PolicyRevision`, `PolicySource`, `PolicyAdmission`,
`PolicyAdmissionError`, `PolicyNotReadyError`) and pass a consumer descriptor that owns the span
name, instrument names, log event names and the decision-name attribute
([contracts/internal-contracts.md](contracts/internal-contracts.md)). The rename is a refactoring
commit with no behavior change before feature work.

**Rationale**: FR-002 and FR-004 require the same semantics (restricted bootstrap, containment,
token-file plugin, restricted capabilities, exact-rule admission, retained revision, local mode)
for both consumers and independent engines. A second instance inherits every tested control.

**Alternatives**: A broker-wide shared engine (rejected by FR-002/CFG-004 and the independence
requirement); a token-exchange copy of the adapter (duplicates security-critical code, violates
"extend, do not duplicate").

## R2 — Configuration shape and validation

**Decision**: Add `ports.TokenExchangeOPAConfig` under `AuthorizationConfig.OPA` (replacing
`OPAAuthorizationConfig`) with `Policy` (`config_file`, `path`), `StartupTimeout`, `Package`,
`Decision`, `EvaluationTimeout`. Defaults are applied at use, as for impersonation, so an empty
block stays empty. Validation lives in the domain (`tokenexchange.ValidateAuthorization`, replacing
`ValidateAuthorizationType`) and is called by `internal/config` and the builder:

- `type` is `""`/`cel` or `opa`; any other value fails.
- Under `opa`: `cel.expression` and `cel.evaluation_timeout` must be empty; exactly one of
  `policy.config_file`/`policy.path`, each absolute; `startup_timeout` 0 or `1s`–`5m`;
  `evaluation_timeout` 0 or `10ms`–`5s`; `package` dot-separated Rego identifiers without `data.`;
  `decision` one Rego identifier.
- Under `cel`: the `opa` block must be empty.
- A loader decode hook rejects every key under `token_exchange.authorization.opa` other than
  `policy`, `startup_timeout`, `package`, `decision`, `evaluation_timeout`, and every key under
  `opa.policy` other than `config_file`, `path`. `policy_url` and `policy_path` get a dedicated
  message: `token_exchange.authorization.opa.policy_url: removed placeholder; use opa.policy.config_file or opa.policy.path`.
  Errors name the key, never the value of a path or bootstrap.

**Proposed (API-CFG)**: Bind every new scalar setting and the selector through the existing
loader and Cobra command: `IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_` plus the uppercase,
underscore-separated relative key; CLI `--token_exchange.authorization.<relative-key>`.
Explicit flags override environment, which overrides file values and then use-time defaults.
The complete mapping and inactive-block rules are in `contracts/token-exchange-opa-config.yaml`
under `sources`. Task preparation corrected the earlier file/Helm-only choice: Constitution
Principle VII requires all three sources; impersonation's absent bindings establish no exception.
Helm gains `broker.tokenExchange.authorization.opa` and renders the `cel` block only for `type: cel`
(the chart default `cel.expression: "true"` would otherwise create a conflicting inactive block,
CFG-001).

**Rationale**: Mirrors `impersonation.ValidateOPAEngine` and the rule-key decode hook, so the
validation discipline is identical (CFG-002, CFG-003).

**Alternatives**: Ignore placeholder keys (rejected by CFG-002); Viper defaults (would populate an
inactive block, CFG-001); file/Helm only (contradicts Constitution Principle VII).

## R3 — Decision placement and held-back failures

**Decision**: `GrantResolver` gains a `CallerPolicy` strategy with a CEL and an OPA
implementation. The CEL implementation keeps today's ordering exactly. The OPA path:

1. Steps 2–5 unchanged: subject and client validation, `RequireCallingPeer`, agent-subject
   rejection, principal and agent-ID extraction. Failures return immediately.
2. Normalize and resolve the resource. `invalid_target` and `resource_repository_unavailable`
   return immediately (no Service yet).
3. Load the Agent, compare the AuthZEN agent anchor, verify the grant, resolve coverage,
   capabilities and the canonical service IDs of the Grant Context. The first failure is kept as
   `held` (its error, diagnostic, `error_uri` and scope hint unchanged) and later steps are skipped.
4. Build the input from the resolved values ([contracts/policy-input-decision.md](contracts/policy-input-decision.md)) and evaluate once on `source.Current()`.
5. Fault → `server_error` (`opa_decision_invalid` or `opa_evaluation_failed`, stage
   `client_authorization`); deny → `access_denied` "privileged client authorization failed"
   (`client_policy_denied`, no `error_uri`, no scope hint); allow → return `held` if set, else the
   `ResolvedGrant`.

The diagnostic observation of a deny or fault keeps the service reference and the authorization
reference observed so far (internal audit only; never in the response).

**Rationale**: FR-003, SR-002 and Journey 1 Steps 4–5. Holding the original error object preserves
its category, diagnostic and recovery behavior for allowed callers.

**Alternatives**: Evaluate before resolution (no service/agent/grant data); evaluate twice, before
and after resolution (two decisions, contradicts "evaluates once").

## R4 — Grant Context projection moves into resolution

**Decision**: The Grant Context projection (`AccessEvaluationService.project`, including the batch
canonical-ID lookup) moves into `GrantResolver` and runs for the OPA path before the decision; its
result is carried on `ResolvedGrant.GrantContext`. AuthZEN permits reuse that object, so the
permit and `context.{principal,resource,grant,permission_sets,granted_capabilities}` are built from
one projection. The CEL path keeps projecting in the evaluation service after resolution, so CEL
behavior and the canonical-ID read count are unchanged. A canonical-ID lookup failure is a held
failure (`resource_repository_unavailable`), and the five delegation members are then absent.

**Rationale**: FR-008 requires the Grant Context vocabulary; SC-002 requires equal context across
paths. One projection removes drift.

**Alternatives**: A second, policy-only projection (two code paths for one contract).

## R5 — Shared envelope builder

**Decision**: Move `RequestAttributes`, header/path/query/body parsing and the redaction lists from
`internal/domain/impersonation/policy_input.go` to a new domain package
`internal/domain/policyenvelope`, which returns the envelope map without `type` and `context`.
Impersonation and token exchange each add their own `type` and `context`. The shared Envoy vectors
under `tests/testdata/opa-envoy-input/` run against the moved builder. The token handler and the
AuthZEN handler pass `RequestAttributes` (method, path, raw query, protocol, content type,
headers, form for form bodies) into the domain request. A malformed query fails before policy with
the same `invalid_request` as impersonation.

**Rationale**: FR-005 requires the same envelope semantics without an ExtProc dependency; a shared
domain package keeps both consumers identical.

**Alternatives**: Copy the builder (drift); depend on `internal/extproc` (forbidden by FR-002/FR-005).

## R6 — AuthZEN outcomes (Proposed: API-EVAL-DENY, API-EVAL-FAULT)

**Decision**: Under OPA, a policy deny is HTTP 200 with a new response variant
`AccessEvaluationPolicyDenial` (`decision: false`, `context.reason_admin.code: client_policy_denied`,
no `reason_user`), `Cache-Control: no-store`. An `opa_decision_invalid` or `opa_evaluation_failed`
result is HTTP 503 with the existing `ErrorResponse` body `{"error":"server_error","message":"access evaluation failed"}`,
`Cache-Control: no-store`, the echoed `X-Request-ID`, and no `Retry-After`. Every other status,
including the CEL-path 403 caller denial, is unchanged. End-User API version `2.3.0` → `2.4.0`:
both responses appear only when an operator selects OPA, and the existing denial schema is not
modified ([contracts/openapi-enduser-delta.yaml](contracts/openapi-enduser-delta.yaml)).

**Rationale**: Spec FR-010, API-002–API-004. A separate schema variant leaves the existing
`AccessEvaluationDenial` (with required `reason_user`) intact for CEL clients. 503 matches the
resolution-failure status that gateways already apply. ExtProc maps any non-200 to 503 and a
denial without `consent_url` to `invalid_response` (503), so it fails closed without change.

**Alternatives**: Reuse `AccessEvaluationDenial` and relax `reason_user` to optional (changes the
existing schema for all clients); 500 for OPA faults (consistent with other dependency failures but
not with the requested resolution semantics); `3.0.0` versioning (overstates an opt-in addition).

## R7 — Approval-endpoint caller authorization (Proposed: D-APPROVAL)

**Decision**: The approval endpoints currently authorize the gateway with the token-exchange CEL
predicate (`approval_create`, `approval_sync` grant types in `internal/adapters/http/middleware/approval_auth.go`).
Under OPA they evaluate the same token-exchange decision with `input.type: "approval"`, the
approval request's envelope, and `context` = `client_assertion`, `subject_token` (`{}` for sync),
`request` (the existing CEL request map). A deny keeps the existing `401 unauthorized`
("client assertion not authorized"); a fault keeps the existing `503` approval error. The
middleware receives a domain `tokenexchange.CallerPolicy` instead of the raw CEL evaluator.

**Rationale**: CFG-001 forbids a CEL block under OPA, so approvals would otherwise have no caller
policy. One caller-policy owner per deployment; fail-closed behavior and response shapes are kept.

**Alternatives**: Keep a CEL predicate for approvals under a new key (new configuration surface,
two policy owners); trust-anchor-only authorization under OPA (weakens a control, Principle I);
refuse OPA when approvals are reachable (approvals are always mounted with token exchange, so OPA
would be unusable).

## R8 — Startup and readiness with two engines

**Decision**: `App.AwaitStartup` waits for the impersonation and token-exchange engines
concurrently (errgroup); each uses its own `startup_timeout`, and the first failure stops the other
engine and the broker. `App.EnduserReady` is true only when every configured engine has an
admitted revision. Local mode is admitted during `Build`. A configured token-exchange engine starts
only when `type: opa`.

**Rationale**: FR-011, Scenario 4.3. Mirrors `impersonation.Service.AwaitPolicyEngine`.

**Alternatives**: Sequential waits (a slow first engine consumes the second engine's budget).

## R9 — Telemetry per consumer (Proposed: API-DIAG)

**Decision**: Keep every impersonation name unchanged. The token-exchange instance uses span
`tokenexchange.token_exchange.opa_evaluate` with `token_exchange.authorization.action` and
`error.type`; metrics `tokenexchange.token_exchange_opa.revisions`, `.revision_age`,
`.bundle_downloads`, `.bundle_download_age`; log events `token_exchange.policy.revision_admitted`,
`.revision_rejected`, `.startup_failed`, `.local_mode`, `.bundle_download_failed`,
`.token_unavailable`. The diagnostics `opa_decision_invalid` and `opa_evaluation_failed` now also
occur for exchange kind `third_party`. The token-exchange decision audit adds
`authorization_engine`, `policy_label` and `policy_admission_id`
([contracts/observability.md](contracts/observability.md)).

**Rationale**: A rename or shared instrument with a consumer attribute would break existing
impersonation dashboards (`OPENTELEMETRY.md` § 5.2). Separate names keep alerts per policy owner.

**Alternatives**: One instrument set with a `consumer` attribute (breaking rename).

## R10 — Policy input projection details

**Decision**: See [contracts/policy-input-decision.md](contracts/policy-input-decision.md). The
`service` object copies `ObjectMetadata.Labels()` of the entity returned by
`FindByProtectedResource`; the `agent` object reuses the impersonation agent projection (moved to
`policyenvelope` as `AgentContext`). Each evaluation gets fresh maps. `subject_category` is the
constant `human` because agent-subject tokens are rejected before policy.

**Alternatives**: Read labels through a second repository call (extra read, race window).

## R11 — Parity and envelope divergence

**Decision**: Equal `context` is guaranteed for an exchange without `scope` and an evaluation with
the same credentials and resource, under unchanged state and revision. The envelope describes the
real endpoint and differs. Documentation tells authors to decide on `context` and treat the envelope
as informational. E2E Scenario 2.1 asserts parity without a test-only API: the bundle carries the
expected `context` document built from the fixture, and the policy allows only when
`input.context == data.expected.context`; both paths must then be allowed.

**Alternatives**: Synthesize a token-endpoint envelope for evaluation (misdescribes the request).

## R12 — Known downstream consequence: ExtProc denial parsing

**Decision**: No ExtProc change in this feature (spec Assumptions). ExtProc's grant-context
resolver requires `reason_user.consent_url` in a denial, so a policy denial becomes
`invalid_response` and fails closed with 503. Documented in the user guide; tasks request a
follow-up issue to recognize `client_policy_denied` in ExtProc.

**Alternatives**: Include a consent URL in policy denials (discloses agent consent location to a
denied caller and contradicts SR-002).
