# ADR 20261211-131810: OPA Authorization for Third-Party Token Exchange

**Status**: Accepted
**Date**: 2026-12-11
**Feature**: `specs/20261211-123753-opa-token-exchange` (issue #458, PR #726)
**Supersedes (in part)**:
- [`009-cel-for-authorization-policies`](009-cel-for-authorization-policies.md): the reservation of `opa` for broker token-exchange authorization. CEL stays the default and the only engine for claim extraction and `agent_subject_expression`.
- [`20261121-061324-opa-impersonation-authorization`](20261121-061324-opa-impersonation-authorization.md), decision 1: "OPA is not available for third-party exchange" and the startup rejection of `token_exchange.authorization.type: opa`; decision 2's statement that reserved OPA declarations are retained (the two `token_exchange.authorization.opa` placeholders now fail startup). Its engine, revision, built-in, input-envelope and fail-closed decisions are reused unchanged.
- [`048-authzen-delegation-pip`](048-authzen-delegation-pip.md), § 1 (caller-policy failures are never decisions) and § 2 (caller authorization reuses ADR 009 CEL): for deployments that select OPA only. CEL deployments keep both sections unchanged.
- [`20261127-130441-object-labels-annotations`](20261127-130441-object-labels-annotations.md), "No runtime effect and no telemetry": for Service and Agent labels in the token-exchange OPA input only.
- [`20261208-173703-agent-label-opa-impersonation`](20261208-173703-agent-label-opa-impersonation.md), decision 1: "AuthZEN ... and approvals remain unchanged", for the token-exchange OPA input only.

## Context

Issue #458 asks for Open Policy Agent as a policy engine for ordinary (third-party) token exchange,
so that a platform can authorize gateways and agents against an organizational governance catalogue
with existing Rego policies. Today the caller policy is one CEL predicate
(`token_exchange.authorization.cel.expression`) that runs before the resource is resolved and sees
only the client-assertion claims, the subject-token claims and the request. The same predicate also
authorizes AuthZEN Access Evaluation (ADR `048-authzen-delegation-pip` § 2) and the machine-facing
approval endpoints.

ADR `20261121-061324-opa-impersonation-authorization` added an embedded OPA engine for
impersonation rules only, with broker-owned admitted revisions, a restricted bootstrap, no
policy-time networking and a fail-closed decision contract. It explicitly kept third-party exchange
CEL-only. Governance policies need the resolved Service, the resolved Agent and the user's
delegation, which CEL cannot see because it runs before those are resolved. Showing delegation
state to a policy, however, must not let a denied caller learn whether a grant exists.

## Decision

1. **Engine choice.** `token_exchange.authorization.type` is `cel` (default) or `opa`. Exactly one
   engine block is configured: `cel.*` is absent or empty under `opa`, and `opa.*` is absent or
   empty under `cel`. With `opa` the OPA decision is the only caller authorization; there is no CEL
   fallback. `claim_extraction.*`, including `agent_subject_expression`, stays CEL. The former
   placeholder keys `token_exchange.authorization.opa.policy_url` and `policy_path`, and every other
   unknown key under `opa`, fail startup and name the full key.
2. **A dedicated engine per consumer.** Token exchange owns its own engine, configured only under
   `token_exchange.authorization.opa` with `policy.config_file` or `policy.path`, `startup_timeout`
   (default `30s`, `1s`–`5m`), `package` (default `aib.broker.token_exchange`), `decision`
   (default `result`) and `evaluation_timeout` (default `100ms`, `10ms`–`5s`). Defaults apply at
   use. The impersonation engine and its keys are unchanged. Both engines are separate instances of
   the one existing broker OPA adapter: the same restricted bootstrap allowlist, `os.Root`
   containment, rotating `aib_bearer_token_file`, restricted capabilities (no `http.send`; only
   `time.now_ns` and `io.jwt.decode_verify` are kept among nondeterministic built-ins), disabled
   decision logs, exact-rule admission (`GetRulesExact` on `data.<package>.<decision>`), retention of
   the last admitted revision on rejection, no maximum revision age, and local-mode read-once
   semantics. They share no store, revision or bundle download. The adapter's ports and the input
   envelope builder are renamed to consumer-neutral names without changing impersonation behavior.
   ExtProc (ADR `028-opa-extproc-authorization`) is unchanged and is not a dependency.
3. **Startup and readiness.** `/ready` on the end-user server requires every configured engine to
   have admitted a complete revision. Each managed engine is awaited concurrently under its own
   `startup_timeout`; a timeout in either stops the broker. Liveness serves meanwhile. A local
   bundle is admitted while the application is built and a failure fails startup.
4. **One decision after resolution, failures held back.** `tokenexchange.GrantResolver` owns the
   decision for exchange and AuthZEN evaluation alike. For `opa` it validates the subject token and
   client assertion, resolves the human principal and agent ID, resolves the resource to a Service,
   then loads the Agent and attempts grant and coverage resolution, and evaluates the decision once,
   on one revision. Credential, identity-extraction and agent-subject failures, an unknown resource
   (`invalid_target`) and a resource-repository failure end the request before policy. Every failure
   after the Service is resolved (agent, agent anchor, grant, coverage, capability and canonical-ID
   lookups) is held back: `deny` returns the policy denial, a fault returns the fault, and only
   `allow` releases the held failure unchanged. An allow never turns a failed resolution into
   success and never bypasses session usability or any later exchange check. The CEL path keeps its
   current order.
5. **Closed input.** `input.type` is `token_exchange`. The envelope is the impersonation envelope
   (Envoy `version`, HTTP metadata of the actual endpoint, `parsed_path`, `parsed_query`, form-only
   `parsed_body` without credential fields, `truncated_body: false`, no credential headers).
   `context` holds the CEL-equivalent `client_assertion`, `subject_token` and `request` maps,
   `subject_category: "human"`, the always-present resolved `service` (`id`, optional
   `canonical_id`, `labels`), the `agent` when loaded (`id`, optional `canonical_id` and
   `external_id`, `labels`), and — only when grant and coverage resolved — `principal`, `resource`,
   `grant`, `permission_sets` and `granted_capabilities` in the Grant Context vocabulary of ADR
   `048-authzen-delegation-pip` and ADR `20261127-190555-capability-model`. No annotation, service
   account, actor token or compatibility member is added. Labels come from the resolved broker
   objects; Admin writers of Agents and Services become trusted inputs to label-based policy.
6. **Outcomes.** A valid decision is exactly one object whose `action` is `allow` or `deny`; other
   members are ignored and never exported. Exchange: `deny` is `403 access_denied` with diagnostic
   `client_authorization/client_policy_denied` and no `error_uri`; an undefined, malformed or
   unknown decision is `500 server_error` (`opa_decision_invalid`); an evaluation error, timeout or
   cancellation is `500 server_error` (`opa_evaluation_failed`). AuthZEN evaluation: `deny` is HTTP
   200 `decision: false` with `context.reason_admin.code: client_policy_denied` and no
   `reason_user`; both fault categories are HTTP 503 with the existing `ErrorResponse`
   (`server_error`, `access evaluation failed`). Every non-permit is `Cache-Control: no-store`.
7. **Approval endpoints follow the selected engine.** With `opa`, the caller authorization of the
   approval endpoints (`approval_create`, `approval_sync`) evaluates the same token-exchange decision
   instead of the CEL predicate, with `input.type: "approval"`, the approval request's envelope and
   a `context` of `client_assertion`, `subject_token` (empty for sync) and the existing CEL `request`
   map. No Service, Agent or delegation member is added. `deny` keeps the existing 401 and a fault
   keeps the existing 503. Policies must decide on `input.type`.
8. **Credential-free observability per consumer.** Impersonation span, metric and log names stay
   unchanged. The token-exchange engine emits its own span (`tokenexchange.token_exchange.opa_evaluate`),
   metrics (`tokenexchange.token_exchange_opa.*`) and lifecycle log events
   (`token_exchange.policy.*`). No claim, label, decision member other than `action`, bootstrap value
   or URL reaches a log, span, metric, error or OPA decision log. The sensitive input type renders
   only `[REDACTED]`.

## Consequences

### Positive

- Governance teams can authorize exchanges by Service and Agent labels, External ID and bundled
  catalogue data, without broker releases or policy-time network calls.
- Exchange and AuthZEN evaluation run the same decision on the same `context`, so a gateway sees
  consistent outcomes when it uses both, and a denied caller cannot probe delegation state.
- Impersonation and token-exchange policy owners deploy independently.

### Negative

- With `opa`, an exchange resolves the Service, Agent and grant before the caller is authorized.
  Unauthorized callers cause repository reads that CEL would have prevented. No constant-time or
  rate guarantee is added.
- AuthZEN evaluation under `opa` returns a third `decision: false` variant without `reason_user`.
  ExtProc's current resolver requires `reason_user.consent_url` and treats this variant as an
  `invalid_response`, so it fails closed with 503 under a misleading category until ExtProc learns
  the code (out of scope here).
- Policies that condition on the envelope (`parsed_path`, body) diverge between exchange and
  evaluation by design; only `context` is equivalent. Documentation tells authors to decide on
  `context`.
- A second engine doubles bundle memory and download traffic when both consumers load the same
  data. Sharing is deliberately not offered.
- Deployments that set the ignored placeholders `policy_url` or `policy_path` stop starting until
  the keys are removed.
- Approval-endpoint policies need an explicit `input.type == "approval"` branch; a token-exchange-only
  policy with a default deny denies approval calls.

### Risks

- A permissive policy (for example `default result := {"action": "allow"}`) authorizes every
  verified caller. Mitigation: documentation and examples use default deny and constrain the
  gateway subject.
- Label-based policy makes Admin Agent and Service writers policy authorities. Mitigation:
  documentation, as under ADR `20261208-173703-agent-label-opa-impersonation`.

## Alternatives Considered

- **Share the impersonation engine.** One store and download, but couples two policy owners'
  revisions and admission; rejected by the issue's independence requirement.
- **Evaluate OPA where CEL runs today (before resource resolution).** Preserves ordering but gives
  policies no Service, Agent or delegation data, which is the purpose of the feature.
- **Expose delegation-dependent errors to denied callers.** Simpler, but discloses grant state to
  unauthorized gateways.
- **AuthZEN faults as HTTP 500, like other dependency failures.** Rejected: the issue asks for the
  503 resolution-failure semantics that gateways already apply.
- **Approval endpoints keep a CEL predicate under `opa`.** Would require a CEL block under `opa`
  (contradicting decision 1) or a new key; rejected for one caller-policy owner per deployment.
- **Approval endpoints authorize by trust anchor only under `opa`.** Weakens an existing control;
  rejected under Principle I.

## References

- Feature: `specs/20261211-123753-opa-token-exchange/` (spec, plan, research, contracts).
- `009-cel-for-authorization-policies`, `028-opa-extproc-authorization`, `048-authzen-delegation-pip`,
  `20261121-061324-opa-impersonation-authorization`, `20261127-130441-object-labels-annotations`,
  `20261127-190555-capability-model`, `20261208-173703-agent-label-opa-impersonation`.
