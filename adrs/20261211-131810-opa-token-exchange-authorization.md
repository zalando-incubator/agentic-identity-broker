# ADR 20261211-131810: OPA Authorization for Third-Party Token Exchange

**Status**: Accepted
**Date**: 2026-12-11
**Feature**: [`specs/20261211-123753-opa-token-exchange`](../specs/20261211-123753-opa-token-exchange/) (issue #458, PR #726)
**Supersedes (in part)**:
- [`009-cel-for-authorization-policies`](009-cel-for-authorization-policies.md): the reservation of `opa` for broker token-exchange authorization. CEL stays the default and the only engine for claim extraction and `agent_subject_expression`.
- [`20261121-061324-opa-impersonation-authorization`](20261121-061324-opa-impersonation-authorization.md), decision 1: "OPA is not available for third-party exchange" and the startup rejection of `token_exchange.authorization.type: opa`; decision 1's statement that reserved OPA declarations are retained (the two `token_exchange.authorization.opa` placeholders now fail startup). Its engine, revision, built-in, input-envelope and fail-closed decisions are reused unchanged.
- [`048-authzen-delegation-pip`](048-authzen-delegation-pip.md), §§ 1–2: for OPA deployments, replace the shared resolver's caller-before-resource steps with decision 4's service-first/held-failure order and replace the CEL-only caller authorization. The § 2 invariant that evaluation is “never more permissive” than exchange becomes context-only parity for equivalent empty-scope requests; actual endpoint envelopes can diverge (decision 5). Caller-policy denial becomes a decision, not a 403 request failure. § 4: ExtProc additionally recognizes that denial without consent recovery and returns decision 6's terminal 403; existing consent-denial/error precedence extends to this variant. CEL ordering and responses, permit freshness, token binding, stale-fallback and disabled-mode semantics are unchanged. The agent-subject changes that [`20261218-132438-agent-subject-token-exchange`](20261218-132438-agent-subject-token-exchange.md) makes to §§ 1 and 4 apply alongside these: an agent subject passes through the same service-first order and the same caller-policy denial.
- [`20261218-132438-agent-subject-token-exchange`](20261218-132438-agent-subject-token-exchange.md), decision 10, for OPA deployments only: an agent subject's caller-policy denial at the delegation check is the decision 6 variant with `subject_category: agent`, and ExtProc with grant context enabled answers it with the terminal 403, not `503`. Its exchange-body marker `subject_category: agent` and its CEL behaviour are unchanged.
- [`20261127-130441-object-labels-annotations`](20261127-130441-object-labels-annotations.md), "No runtime effect and no telemetry": for Service and Agent labels in the token-exchange OPA input only.
- [`20261204-153127-agent-label-token-claims`](20261204-153127-agent-label-token-claims.md), decision 3: the exclusion of Service labels and the unchanged third-party exchange/AuthZEN OPA behavior, for Service and Agent labels in this token-exchange OPA input only. Annotations, other entities' labels, claims/extraction CEL and unrelated consumers remain unchanged.
- [`20261208-173703-agent-label-opa-impersonation`](20261208-173703-agent-label-opa-impersonation.md), decision 1: "AuthZEN ... and approvals remain unchanged", for the token-exchange OPA input only.

## Supplied Approval

The implementation session supplied approval by **mjungsbluth** at **2026-12-11T20:13:50Z**:
[PR #726 approval comment](https://github.com/zalando-incubator/agentic-identity-broker/pull/726#issuecomment-7629785155).
It covers all 14 `context.previous.approvals` items listed in the feature plan's
[Approval Items](../specs/20261211-123753-opa-token-exchange/plan.md#approval-items):
`ADR-TXOPA`, `API-CFG`, `API-LEGACY`, `API-INPUT`, `API-EVAL-DENY`, `API-EVAL-FAULT`,
`API-TOKEN-DOC`, `API-DIAG`, `D-APPROVAL`, `D-ORDER`, `D-FRESHNESS`, `D-AUTHORITY`,
`D-EXTPROC` and `API-EXTPROC`. This records the supplied approval, not a PR merge.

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
   fallback. `claim_extraction.*`, including `agent_subject_expression`, stays CEL. Its timeout is
   `claim_extraction.evaluation_timeout` (zero uses `cel.evaluation_timeout`, then `100ms`; nonzero
   `10ms`–`5s`), so the identity expressions stay configurable while `cel.*` is empty. The former
   placeholder keys `token_exchange.authorization.opa.policy_url` and `policy_path`, and every other
   unknown key under `opa`, fail startup and name the full key. This includes environment variables
   named `IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_*` that map to no supported key; the
   error names the variable, never its value.
2. **A dedicated engine per consumer.** Token exchange owns its own engine, configured only under
   `token_exchange.authorization.opa` with `policy.config_file` or `policy.path`, `startup_timeout`
   (default `30s`, `1s`–`5m`), `package` (default `aib.broker.token_exchange`), `decision`
   (default `result`) and `evaluation_timeout` (default `100ms`, `10ms`–`5s`). Defaults apply at
   use; omitted and explicit zero durations select those defaults, never disable deadlines.
   Negative or nonzero out-of-range durations fail in every configuration source.
   The impersonation engine and its keys are unchanged. Both engines are separate instances of
   the one existing broker OPA adapter: the same restricted bootstrap allowlist, `os.Root`
   containment, rotating `aib_bearer_token_file`, restricted capabilities (no `http.send`; only
   `time.now_ns` and `io.jwt.decode_verify` are kept among nondeterministic built-ins), disabled
   decision logs, exact-rule admission (`GetRulesExact` on `data.<package>.<decision>`), retention of
   the last admitted revision on rejection, no maximum revision age, and local-mode read-once
   semantics. They share no store, revision or bundle download. The adapter's ports and the input
   envelope builder are renamed to consumer-neutral names without changing impersonation behavior.
   ExtProc's OPA runtime (ADR `028-opa-extproc-authorization`) is unchanged and is not a broker
   dependency. Only its AuthZEN denial consumer changes (decision 6).
3. **Startup and readiness.** `/ready` on the end-user server requires every configured engine to
   have admitted a complete revision. Each managed engine is awaited concurrently under its own
   `startup_timeout`; a timeout in either stops the broker. Liveness serves meanwhile. A local
   bundle is admitted while the application is built and a failure fails startup.
4. **One decision after resolution, failures held back.** `tokenexchange.GrantResolver` owns the
   decision for exchange and AuthZEN evaluation alike. For `opa` it validates the subject token and
   client assertion, classifies the subject and extracts the principal and agent ID, resolves the
   resource to a Service, then loads the Agent and attempts grant and coverage resolution, and
   evaluates the decision once, on one revision. A detected agent subject takes the agent-subject
   branch of [`20261218-132438-agent-subject-token-exchange`](20261218-132438-agent-subject-token-exchange.md):
   its Agent Grant, Account Link and Ceiling checks are resolution steps like the human grant and
   coverage steps, so their failures are held back the same way. Credential, identity-extraction
   and agent-subject detection failures, an unknown resource
   (`invalid_target`) and a resource-repository failure end the request before policy. Every failure
   after the Service is resolved (agent, agent anchor, grant, coverage, capability and canonical-ID
   lookups) is held back: `deny` returns the policy denial, a fault returns the fault, and only
   `allow` releases the held failure unchanged. An allow never turns a failed resolution into
   success and never bypasses session usability or any later exchange check. The CEL path keeps its
   current order. Both paths use one `projectGrantContext` function: eager before OPA, lazy
   after successful CEL resolution in Access Evaluation, never ordinary CEL exchange. This
   preserves CEL errors and canonical-ID query counts. Tests require successful projection parity
   and the full held-failure/outcome matrix; no separate policy-only projection is allowed.
   Returning `invalid_target` before OPA deliberately lets credential-validated callers distinguish
   registered from unregistered resources, unlike CEL's caller-before-resource ordering. Registration
   is not confidential to those callers; human delegation and post-Service Agent state remain
   hidden on deny. This trade-off preserves always-present authoritative Service input and Scenario
   1.5; the alternative is to hold unknown targets too and make Service optional for every policy.
5. **Closed input.** `input.type` is `token_exchange`. The envelope is the impersonation envelope
   (Envoy `version`, HTTP metadata of the actual endpoint, `parsed_path`, `parsed_query`, form-only
   `parsed_body` without credential fields, `truncated_body: false`, no credential headers).
   A broker-set top-level `operation` is `exchange` or `evaluation`, never sourced from caller
   headers, query, form or JSON. Tool-approval input sets it to `create` or `sync` (decision 7);
   impersonation input does not gain it.
   `context` holds the CEL-equivalent `client_assertion`, `subject_token` and `request` maps,
   `subject_category` (`human`, or `agent` for a detected agent subject), the always-present resolved `service` (`id`, optional
   `canonical_id`, normalized `resource_uri`, `labels`), the `agent` when loaded (`id`, optional `canonical_id` and
   `external_id`, `labels`), and — only when grant and coverage resolved — `principal` (human
   subjects only), `resource`, `grant` (with the Grant Revision `version` for an agent subject),
   `permission_sets` and `granted_capabilities` in the Grant Context vocabulary of ADR
   `048-authzen-delegation-pip` and ADR `20261127-190555-capability-model`. No annotation, service
   account, actor token, compatibility member or Capability Group/Capability Object Metadata is
   added; capability metadata keeps `20261211-142229-capability-object-metadata` § 7. Labels come from the resolved broker
   objects; Admin writers of Agents and Services become trusted inputs to label-based policy.
   `context.service.{id,resource_uri}` authoritatively identifies the resolved target, including
   when delegation is absent. When present, `context.resource.{service_id,resource_uri}` must
   match it and `resource.scopes` is the effective scope ceiling. Raw `request.resource` and
   envelope resource values are informational only, never target authorities. Context-only parity
   applies under unchanged state/revision and equal credentials/resource/empty scope; policies
   using actual endpoint envelopes can intentionally differ, replacing the prior unconditional
   “never more permissive” invariant. Each decision authorizes only its operation: evaluation
   authorizes the delegation permit and exchange authorizes issuance; neither allow overrides
   the other's deny/fault. ExtProc needs both an unexpired permit and a successful identity-compatible
   exchange plus remaining controls before forwarding. Test both divergence directions, not only
   exchange-allow/evaluation-deny. Restoring unconditional parity would restrict endpoint-aware
   policies and is rejected in favor of explicit operation authority.
   Labels use the current request's existing object lookup snapshots: writes completed before each
   lookup are visible; racing later writes may affect only later requests. One current admitted
   policy revision is pinned per decision, with no atomic snapshot across object lookups/admission
   or across requests and no in-flight wall-clock freshness promise. Existing ExtProc permits may
   be reused until their original expiry (at most 60 seconds), even after a denying revision or label
   write. Retain cache keys and ExchangeResultBinding without admission IDs; adding IDs or disabling
   reuse would change the established consumer contract. No separate label cache or issued-token
   revocation is introduced. This bounded staleness is intentional, not instantaneous revocation.
   An exchange fault (`500 server_error`, decision 6) is indistinguishable from a broker outage to
   ExtProc, so ADR 048's stale fallback may still serve a cached token previously issued under an
   allow, within that result's existing stale window and with an unexpired permit. An explicit
   deny is a `403` without `error_uri`; ExtProc removes the cached token on it, as on every
   authoritative broker denial under `20261218-132438-agent-subject-token-exchange`, so a later
   fault cannot fall back to it. Only a request already waiting on an earlier failed exchange keeps
   that fallback's fixed deadline, the in-flight cache limit that ADR accepts. No new fault signal
   is added for ExtProc.
6. **Outcomes.** A valid decision is exactly one object whose `action` is `allow` or `deny`; other
   members are ignored and never exported. Exchange: `deny` is `403 access_denied` with diagnostic
   `client_authorization/client_policy_denied` and no `error_uri`; an undefined, malformed or
   unknown decision is `500 server_error` (`opa_decision_invalid`); an evaluation error, timeout or
   cancellation is `500 server_error` (`opa_evaluation_failed`). AuthZEN evaluation: `deny` is HTTP
   200 `decision: false` with the detected `context.subject_category` and
   `context.reason_admin.code: client_policy_denied`, and no `reason_user`; both fault categories are HTTP 503 with the existing `ErrorResponse`
   (`server_error`, `access evaluation failed`). Every non-permit is `Cache-Control: no-store`.
   Grant Decision has three outcomes: permit, consent denial and caller-policy denial; request
   failures remain non-decisions. ExtProc recognizes the exact `client_policy_denied` variant,
   with a `subject_category` and without `reason_user`, as a distinct, uncached
   `PolicyDeniedError`. On header-only and
   body-bearing paths it returns terminal HTTP 403
   `{"error":"access_denied","error_description":"privileged client authorization failed"}`
   with `Cache-Control: no-store`, no `error_uri` or `WWW-Authenticate`. This denial takes the
   existing delegation-denial precedence over resolution/exchange errors, never borrows a
   concurrent exchange consent link, and stops local OPA, approval access and forwarding.
   An agent denial of `20261218-132438-agent-subject-token-exchange` keeps its own handling;
   every other variant without consent recovery still yields `invalid_response`/503. Ordinary
   consent-denial validation, permit caching/freshness/binding and disabled mode stay unchanged.
   **Agent subjects.** Under `opa`, an agent subject's caller-policy denial follows this decision
   and the response shapes above, not the CEL path described in decision 10 of
   `20261218-132438-agent-subject-token-exchange`: the delegation check answers `200 decision:
   false` with `subject_category: agent`, and ExtProc with grant context enabled answers it with
   the terminal 403 above instead of `503`. The exchange body keeps that ADR's
   `subject_category: agent` marker. With `cel` that ADR applies unchanged.
7. **Approval endpoints follow the selected engine.** With `opa`, the caller authorization of the
   approval endpoints (`approval_create`, `approval_sync`) evaluates the same token-exchange decision
   instead of the CEL predicate, with `input.type: "tool_approval"`, a broker-set `operation` of
   `create` or `sync`, the approval request's envelope and
   a `context` of `client_assertion`, `subject_token` (empty for sync) and the existing CEL `request`
   map. No Service, Agent or delegation member is added. `deny` keeps the existing 401 and a fault
   keeps the existing 503. Policies must decide on `input.type`. A domain approval authorizer
   owns validate → finalize verified security identity → reject agent subjects for create →
   extract principal/agent ID → authorize; sync validates only its client assertion. Middleware
   receives an Authorize-only interface and only parses transport facts and maps typed outcomes.
   The same authorizer owns `approval_consume`: subject-token-only human validation/extraction,
   no client assertion or caller-policy call; ownership remains in the approval mutation service.
   Existing consume 401/403/503 outcomes and `018-approval-endpoint-auth-boundaries` decision 3
   remain unchanged; an unknown operation fails closed, never defaults to consume.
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
  consistent outcomes for context-only policies; operation-aware policies may differ, and a denied
  caller cannot probe delegation state. Neither allow overrides the other operation's denial.
- Impersonation and token-exchange policy owners deploy independently.

### Negative

- With `opa`, an exchange resolves the Service, Agent and grant before the caller is authorized.
  Unauthorized callers cause repository reads that CEL would have prevented. No constant-time or
  rate guarantee is added. Credential-validated callers also learn resource registration before OPA;
  that accepted disclosure does not include grant state.
- AuthZEN evaluation under `opa` adds a third decision outcome, caller-policy denial without
  `reason_user`. ExtProc recognition ships in this feature: policy denial becomes a nonrecoverable
  403 rather than an invalid-response 503. This expands scope and its external contract, requires
  sign-off, and requires coordinated broker/consumer rollout; older consumers still fail closed.
- Policies that condition on the envelope (`parsed_path`, body) diverge between exchange and
  evaluation by design; only `context` is equivalent. Documentation tells authors to decide on
  `context`.
- A cached ExtProc permit can outlive a newly denying policy revision or label write by its remaining
  lifetime, at most 60 seconds; admission is not immediate revocation of cached permits or tokens.
- A second engine doubles bundle memory and download traffic when both consumers load the same
  data. Sharing is deliberately not offered.
- Deployments that set the ignored placeholders `policy_url` or `policy_path` stop starting until
  the keys are removed.
- Approval-endpoint policies need an explicit `input.type == "tool_approval"` branch; a token-exchange-only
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
- **Keep ExtProc unchanged and defer denial recognition.** Fails closed but presents routine
  authorization denial as infrastructure failure; rejected in favor of a coordinated consumer change.
- **Return the existing CEL-style 403 from OPA AuthZEN.** Avoids a consumer change but abandons
  the requested policy-denial decision variant.
- **Edit old ADRs to add supersession back-references.** Rejected: merged ADRs remain immutable.
  This ADR records every superseded clause; the root `AGENTS.md` index and `ARCHITECTURE.md`
  link the new decision at implementation.
- **Approval endpoints keep a CEL predicate under `opa`.** Would require a CEL block under `opa`
  (contradicting decision 1) or a new key; rejected for one caller-policy owner per deployment.
- **Approval endpoints authorize by trust anchor only under `opa`.** Weakens an existing control;
  rejected under Principle I.

## References

- Feature: [`specs/20261211-123753-opa-token-exchange/`](../specs/20261211-123753-opa-token-exchange/) (spec, plan, research, contracts).
- `009-cel-for-authorization-policies`, `028-opa-extproc-authorization`, `048-authzen-delegation-pip`,
  `20261121-061324-opa-impersonation-authorization`, `20261127-130441-object-labels-annotations`,
  `20261127-190555-capability-model`, `20261204-153127-agent-label-token-claims`,
  `20261208-173703-agent-label-opa-impersonation`,
  `20261211-142229-capability-object-metadata` (not superseded).
