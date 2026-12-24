# Research: OPA authorization for token exchange

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Plan**: [plan.md](plan.md) | **ADR draft**: [adrs/20261211-131810-opa-token-exchange-authorization.md](adrs/20261211-131810-opa-token-exchange-authorization.md)

Each entry records the decision, its rationale and the main alternatives. Entries marked
**Proposed** are registered in [plan.md § Approval Items](plan.md#approval-items).

## R1 — Reuse the impersonation OPA adapter as a second instance

**Decision**: Instantiate the existing `internal/adapters/policy/opa` source a second time for token
exchange. Rename its port types from `Impersonation*` to consumer-neutral `Policy*` names
(`ports.PolicyInput`, `PolicyDecisionRef`, `PolicyRevision`, `PolicySource`, `PolicyAdmission`,
`PolicyAdmissionError`, `PolicyNotReadyError`). Move `PolicySourceFactory` beside those contracts in
`internal/ports/policy.go`, and extract the common raw engine validation to
`ports.ValidateOPAEngine` beside `OPAEngineConfig`; both consumers call it rather than importing
one another or duplicating the source/path/startup checks. Pass a consumer descriptor that owns the span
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

Omitted and explicit zero durations are equivalent in files, environment, CLI and programmatic
configuration: zero selects the use-time default (`30s` startup, `100ms` evaluation), never an
unbounded wait. Positive values must satisfy the inclusive ranges; negative and nonzero
out-of-range values fail. Source precedence applies before defaulting, so explicit `0s` overrides
a lower-priority nonzero value with the default. Inactive all-zero blocks remain empty.

**Rationale**: Extract `impersonation.ValidateOPAEngine` to the consumer-neutral
`ports.ValidateOPAEngine` and reuse it for both consumers with the existing rule-key decode hook;
token-exchange validation adds its decision-reference/evaluation checks. This keeps the common
validation discipline identical (CFG-002, CFG-003) without an impersonation dependency.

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
   capabilities and the canonical service IDs using the shared `projectGrantContext` function (R4). The first failure is kept as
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

**Proposed D-ORDER — resource-registration disclosure (F2)**: `invalid_target` precedes OPA,
so credential-validated callers can distinguish an unregistered resource from a registered one
even when policy would deny. Registration is accepted as nonconfidential to those callers; human
delegation and post-Service Agent state remain confidential. This is a deliberate trade-off from
CEL, which can deny before any resource lookup. Keeping it guarantees an authoritative Service
for every governance decision and preserves Scenario 1.5; it adds no anonymous registration probe.
The alternative is to hold unknown-target outcomes and admit optional-Service policy input,
expanding every policy's error-state contract. This trade-off requires sign-off, not just an
implementation ordering choice.

**Alternatives**: Evaluate before resolution (no service/agent/grant data); evaluate twice, before
and after resolution (two decisions, contradicts "evaluates once").

## R4 — One shared Grant Context projection with engine-specific timing

**Decision**: Extract `AccessEvaluationService.project`, including its batch canonical-ID lookup,
to one `projectGrantContext` function in `internal/domain/tokenexchange/grant_context.go`.
Both engine paths call that function, never separate projections. OPA calls it inside
`GrantResolver` before authorization and carries the result on `ResolvedGrant.GrantContext`;
AuthZEN reuses that object. CEL calls the same function lazily in `AccessEvaluationService`
after successful resolution; ordinary CEL exchange does not project. This preserves CEL ordering,
errors and canonical-ID read counts while policy and permit share the same projection semantics.
A canonical-ID lookup failure on OPA is held (`resource_repository_unavailable`), with all five
delegation members absent. Test equal successful CEL/OPA permit projections and the held-failure
matrix separately: ordering and caller-denial precedence intentionally differ (R3).

**Rationale**: FR-008 requires the Grant Context vocabulary; SC-002 requires equal context across
paths. One projection removes drift.

**Alternatives**: A second, policy-only projection (two code paths for one contract).

## R5 — Shared envelope builder

**Decision**: Move `RequestAttributes`, header/path/query/body parsing and the redaction lists from
`internal/domain/impersonation/policy_input.go` to a new domain package
`internal/domain/policyenvelope`, which returns the envelope map without `type` and `context`.
Impersonation and token exchange each add their own `type` and `context`; only token-exchange
inputs also add the broker-selected `operation` (`exchange` or `evaluation`). The shared Envoy vectors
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
including the CEL-path 403 caller denial, is unchanged. End-User API version `3.2.0` → `3.3.0`:
both responses appear only when an operator selects OPA, and the existing denial schema is not
modified ([contracts/openapi-enduser-delta.yaml](contracts/openapi-enduser-delta.yaml)).

**Rationale**: Spec FR-010, API-002–API-004. A separate schema variant leaves the existing
`AccessEvaluationDenial` (with required `reason_user`) intact for CEL clients. 503 matches the
resolution-failure status that gateways already apply. ExtProc recognition ships with this
feature as Proposed D-EXTPROC/API-EXTPROC (R12), so policy denial is not misclassified as an outage.

**Alternatives**: Reuse `AccessEvaluationDenial` and relax `reason_user` to optional (changes the
existing schema for all clients); 500 for OPA faults (consistent with other dependency failures but
not with the requested resolution semantics); `3.0.0` versioning (overstates an opt-in addition).

## R7 — Approval-endpoint caller authorization (Proposed: D-APPROVAL)

**Decision**: The approval endpoints currently authorize the gateway with the token-exchange CEL
predicate (`approval_create`, `approval_sync` grant types in `internal/adapters/http/middleware/approval_auth.go`).
Under OPA they evaluate the same token-exchange decision with `input.type: "tool_approval"`, the
approval request's envelope, and `context` = `client_assertion`, `subject_token` (`{}` for sync),
`request` (the existing CEL request map). A deny keeps the existing `401 unauthorized`
("client assertion not authorized"); a fault keeps the existing `503` approval error. The
middleware receives only a narrow domain `ApprovalAuthorizer.Authorize(ctx, ApprovalAuthorizationRequest)`
interface, not the raw CEL evaluator or caller-policy strategy. The domain approval authorizer owns
credential validation, security-context identity finalization, human-subject rejection for create,
principal/agent-ID extraction and the single selected-policy call. Sync validates the client
assertion but resolves no human subject. No Service, Agent or grant lookup is introduced.
The middleware only parses credential headers and transport facts, calls the authorizer and maps
its typed outcome to the existing HTTP status/context identity. Wire the domain service in the
builder; test validate → resolve identity → authorize ordering for CEL and OPA. The same domain
authorizer's `approval_consume` operation owns consume's existing subject-token-only validation
and human identity extraction, with no assertion or caller-policy call; ownership checks remain
in the approval mutation service. This preserves `018-approval-endpoint-auth-boundaries` decision 3
and makes the middleware transport-only for all three machine operations. Reject unknown operations
instead of falling through to subject-only authentication. Alternative: retain consume's workflow
in middleware and narrow the transport-only claim; rejected to avoid splitting subject validation.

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

## R11 — Parity, operation authority and freshness

**Proposed D-AUTHORITY**: Each decision is authoritative only for its operation: evaluation for
the delegation permit, exchange for issuance. Neither allow overrides the other's deny/fault.
ExtProc requires both an unexpired permit and a successful identity-compatible exchange before
its remaining controls and forwarding. Add broker-set top-level `operation: exchange|evaluation`
to `type: token_exchange` (`create|sync` for `type: tool_approval`), absent on impersonation. It cannot be supplied or overridden
by caller headers, form, query or JSON. Test both directions of divergence. R12's denial precedence
still applies if a concurrent exchange succeeds. Alternative: restore the unconditional evaluation-
never-more-permissive invariant; rejected because it cannot support arbitrary endpoint-aware
policies while faithfully describing actual requests. This consequential relaxation requires sign-off.

**Proposed D-FRESHNESS**: Read labels from each current request's existing object lookups; a write
completed before its lookup is visible, a later racing write may affect only a later request. Pin
one current admitted policy revision per decision; no atomic snapshot with the separate object
lookups or across requests and no in-flight wall-clock freshness is promised. ExtProc may reuse
an existing permit until its original expiry, at most 60 seconds, even after a denying policy revision
or label write. Keep cache keys and ExchangeResultBinding unchanged. No token revocation or extra
label cache is added. Rationale: preserve ADR `048-authzen-delegation-pip`'s bounded permit freshness
rather than implying immediate revocation. Alternatives: put admission IDs in cache keys/binding
(new cross-service contract); disable permit reuse (latency/availability change). This accepted
staleness window is proposed for maintainer sign-off.

**Decision**: Equal `context` is guaranteed for an exchange without `scope` and an evaluation with
the same credentials and resource, under unchanged state and revision. The envelope describes the
real endpoint and differs. Documentation tells authors to decide on `context` and treat the envelope
as informational. E2E Scenario 2.1 asserts parity without a test-only API: the bundle carries the
expected `context` document built from the fixture, and the policy allows only when
`input.context == data.expected.context`; both paths must then be allowed.

**Alternatives**: Synthesize a token-endpoint envelope for evaluation (misdescribes the request).

## R12 — ExtProc recognizes caller-policy denial (Proposed: D-EXTPROC, API-EXTPROC)

**Decision**: Include the minimal ExtProc consumer change in this feature. An exact
`decision:false`, `context.reason_admin.code:client_policy_denied` with no `reason_user` becomes
a distinct `grantcontext.PolicyDeniedError`, not a consent denial or `invalid_response`.
Do not cache it. Header-only and body-bearing paths return HTTP 403 with
`{"error":"access_denied","error_description":"privileged client authorization failed"}`,
`Cache-Control: no-store`, no `error_uri`, no `WWW-Authenticate` and no consent recovery, regardless
of the concurrent exchange result. It has the same precedence as existing delegation denial,
before resolution/exchange errors; no ExtProc OPA, approval lookup/consume, token mutation or
upstream forwarding follows. Grant-context-disabled mode is unchanged. Existing grant denials
still require an absolute consent URL; unknown/malformed no-consent denials still fail closed as
`invalid_response`/503. Keep permit freshness, result binding and stale-fallback rules unchanged.
Use existing bounded denial telemetry, specified in `contracts/observability.md`, without new
signal names or exporting response payloads.

**Rationale**: A supported broker policy outcome must not look like infrastructure failure to its
bundled consumer. This adds scope relative to the issue and changes ExtProc's external response,
so both D-EXTPROC and API-EXTPROC require sign-off. Grant Decision now has three decision outcomes:
permit, consent denial and caller-policy denial; request failures remain non-decisions.

**Alternatives**: Keep ExtProc unchanged and defer recognition (misleading 503 for expected deny);
return broker OPA caller denial as the existing CEL 403 (abandons the specified AuthZEN decision
variant); add a consent URL (discloses consent location to a denied caller, contradicting SR-002).
