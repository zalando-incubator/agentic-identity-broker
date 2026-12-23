# Feature Specification: OPA authorization for token exchange

**Feature Branch**: `speckit/issue-458`

**Created**: 2026-12-11

**Status**: Draft

**Input**: Issue #458, “Add Open Policy Agent as policy engine in token exchange authorization”. The feature description is the issue title, a blank line, and the complete issue body supplied for this run. Issue comments are not requirement sources.

## Clarifications

### Session 2026-12-11 (planning)

Planning resolved these requirement gaps; each Proposed item is registered in `plan.md` § Approval Items and needs the maintainer's sign-off before implementation.

- Q: Which caller policy authorizes the approval endpoints, which today reuse the token-exchange CEL expression, when `type: opa` forbids a CEL block? → A, pending sign-off as approval item D-APPROVAL: The same token-exchange OPA decision, with `input.type: "tool_approval"`, the approval request's envelope and a `context` of client-assertion claims, subject-token claims (`{}` for sync) and the existing CEL request map; deny keeps the existing 401, faults keep the existing 503. Added Scenario 2.5, Journey 2 Step 5 and FR-014. Reason: without it, approvals would lose their caller policy under OPA (Principle I). Alternatives: a separate CEL predicate for approvals; trust-anchor-only approvals; refusing OPA while approvals are mounted (`research.md` R7).
- Q: Which body, headers and version does the AuthZEN 503 fault use (API-003)? → A, pending sign-off as approval item API-EVAL-FAULT: The existing `ErrorResponse` `{"error":"server_error","message":"access evaluation failed"}`, `Cache-Control: no-store`, echoed `X-Request-ID`, no `Retry-After`; End-User API `3.3.0`. The policy denial is a new response variant without `reason_user` (approval item API-EVAL-DENY), so the existing denial schema is unchanged (`research.md` R6).
- Q: Which environment variables and CLI flags carry the new keys? → A, pending sign-off within API-CFG: Each new scalar setting, including the authorization selector, uses the broker's existing `IDENTITY_BROKER_` uppercase/underscore environment naming and dotted CLI flag naming, with explicit flag > environment > file > use-time default precedence (`contracts/token-exchange-opa-config.yaml`, `sources`). Reason: task preparation corrected the earlier file/Helm-only design to satisfy Constitution Principle VII; existing impersonation omissions are not an exception. Alternative: file/Helm only, rejected because it would need a constitutional exception.
- Q: How do OPA signals stay distinguishable per consumer? → A, pending sign-off as approval item API-DIAG: Impersonation names are unchanged; token exchange gets its own span, metrics and log events (`contracts/observability.md`).

### Session 2026-12-11 (remediation)

- Q: Does zero disable an OPA deadline? → A, pending sign-off within API-CFG: No. Omitted and explicit zero durations select `30s` startup / `100ms` evaluation after source precedence; only positive values must satisfy the inclusive ranges. Apply equally to file, environment, CLI and programmatic configuration, preserving empty inactive blocks. Reason (I1): reconcile the raw-zero research rule with the published ranges; zero must never remove a deadline. Alternative: reject explicit zero, which would require presence-sensitive programmatic semantics.
- Q: Which resource value is authoritative for policy? → A, pending sign-off within API-INPUT: Add normalized `resource_uri` to always-present `context.service`; it and service UUID identify the resolved target even when delegation fails. Present `context.resource` must agree, and supplies effective scopes; raw `request.resource` remains informational for CEL compatibility. Reason (F5): remove target ambiguity when raw and normalized strings differ. Alternative: rename the raw member, breaking the CEL-equivalent request vocabulary.
- Q: Should ExtProc recognize caller-policy denial in this feature? → A, pending sign-off as D-EXTPROC/API-EXTPROC: Yes, narrowly recognize the exact `client_policy_denied` decision as a noncached terminal 403 without consent recovery, before exchange/resolution errors; keep other malformed no-consent responses as 503. Add Scenario 2.6 and extend Journey 2 Step 3; no follow-up issue is needed. Reason (F2): a supported policy denial must not be reported as a consumer outage. Alternatives: retain the misleading 503 and defer recognition; replace the requested AuthZEN decision with CEL-style 403.
- Requirement refinements (F1/F4): FR-008 requires one shared Grant Context projector with eager OPA/lazy CEL timing to avoid drift without changing CEL reads; FR-014 assigns approval validate → identity resolution → authorize to a domain service behind an Authorize-only interface, leaving middleware transport-only. These follow existing hexagonal patterns and preserve wire behavior.

### Session 2026-12-11 (architecture remediation)

- Requirement refinement (C1/I1): Journey 2 Step 5 now specifies chronological approval create/sync HTTP exchanges, including the existing credential-header split, success and denial; the API delta also replaces sync's CEL-only description. The approval projection explicitly removes create's X-Client-Assertion credential header as required by SR-003. Reason: make Scenario 2.5 reviewable and keep the documented selected-policy behavior consistent.
- Requirement refinement (F1): The ADR draft also partially supersedes `20261204-153127-agent-label-token-claims` decision 3 for Service and Agent labels in third-party exchange/AuthZEN OPA input. Reason: its remaining runtime exclusion binds this consumer too; no other metadata exposure changes.
- Q: May an authenticated but policy-denied caller distinguish registered from unregistered resources? → A, Proposed within D-ORDER: Yes. Keep `invalid_target` before OPA so every decision has an authoritative resolved Service; resource registration is not confidential to credential-validated callers, unlike human delegation state. Reason (F2): preserve Scenario 1.5 and service-based governance without synthetic absent-Service inputs. Alternative: hold unknown-target errors too and make Service optional.
- Requirement refinements (F3/F4/F5): The evaluation domain service classifies policy denial and OPA faults; the HTTP handler serializes decision kinds and domain status without diagnostic-code branching. Mark both renamed policy driven ports for `portbypass`. The approval domain authorizer also owns consume's existing subject-only authentication, with no caller policy or added lookup. Reason: preserve hexagonal ownership across every affected middleware operation and retain `018-approval-endpoint-auth-boundaries`.
- Q: When do changed labels or policies affect requests and cached permits? → A, Proposed as D-FRESHNESS: Labels use each current request's existing object lookups; one current admitted policy revision is pinned per decision, without an atomic label/policy snapshot across requests. Existing ExtProc permits may be reused until their original expiry (at most 60 seconds), even after a denying revision or label write. Reason (F6): preserve existing bounded cache freshness and binding, without claiming instant revocation. Alternatives: include admission IDs in permit cache keys/binding (a cross-service contract change); disable permit reuse.
- Q: Which decision is authoritative when evaluation and exchange differ? → A, Proposed as D-AUTHORITY and within API-INPUT: Each authorizes only its own operation; ExtProc requires both a valid permit and a successful compatible exchange, and either denial/fault is terminal. Add broker-set top-level `operation: exchange|evaluation` for `type: token_exchange`, never inferred from caller data; context-only policies retain parity. Reason (F7): make intentional divergence explicit without elevating one allow over the other denial. Alternative: restore evaluation-never-more-permissive-than-exchange by restricting policy expressiveness.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Apply organizational policy to exchanges (Priority: P1)

As a platform policy owner, I can authorize token exchange with existing Rego policies and bundled governance data, so only approved gateways and agents can access a resolved service. An allow never replaces credential verification, delegation, service coverage, or session checks.

**Why this priority**: This is the new authorization capability; it lets organizations use their governance catalogue without policy-time network calls.

**Independent Test**: Configure the token-exchange policy engine, register a service and agent, establish Alice's delegation and provider session, and request a token under allowing and denying governance data.

**Acceptance Scenarios**:

1. **Given** a trusted gateway, verified human subject, registered service, covered delegation, usable provider session, and a policy allowing the agent's approved application, **When** the gateway exchanges the subject token, **Then** the exchange succeeds after exactly one policy decision.
2. **Given** the same valid exchange setup but governance data denying the application, **When** the gateway exchanges, **Then** it receives `403 access_denied`, diagnostic `client_authorization/client_policy_denied`, and no consent link or provider token.
3. **Given** a valid human request to a registered service but no user grant, **When** the selected policy denies, **Then** the response is the same policy denial as Scenario 1.2, not a consent error.
4. **Given** the no-grant setup of Scenario 1.3, **When** the policy allows, **Then** the existing missing-grant error and consent link are returned; no token is issued.
5. **Given** valid credentials and an unregistered resource, **When** exchange is requested, **Then** `invalid_target` is returned before any policy decision.
6. **Given** a resolved service but an agent lookup or grant/coverage resolution failure, **When** policy denies, **Then** the failure is hidden behind the policy denial; when the scenario's policy is changed to allow and the request is repeated, the original failure is returned without provider access.

### User Story 2 - Get consistent delegation and exchange decisions (Priority: P1)

As a gateway operator, I can use the AuthZEN delegation check and token exchange with the same context-based policy, without one path bypassing the caller policy or leaking consent state.

**Why this priority**: A gateway needs both a delegation permit and a successful exchange. Inconsistent policy context would make deployment unreliable or disclose grant state.

**Independent Test**: Submit equivalent credentials, resource, and empty scope through both paths with a fixed admitted policy/data revision and unchanged broker state; compare context and policy outcomes.

**Acceptance Scenarios**:

1. **Given** an allowing context-only policy and covered delegation, **When** equivalent exchange and `POST /access/v1/evaluation` requests are made, **Then** each evaluates the policy once with equal `context`, exchange succeeds, and evaluation returns a permit with the existing Grant Context and freshness contract.
2. **Given** a denying context-only policy, **When** equivalent requests use either a present or missing grant, **Then** exchange returns policy denial and evaluation returns HTTP 200 `decision: false` with `context.reason_admin.code: client_policy_denied`, no `context.reason_user.consent_url`, and no permit context.
3. **Given** an allowing policy but no grant, **When** evaluation is requested, **Then** the existing grant denial and consent URL are returned, not a permit.
4. **Given** an otherwise allowing policy additionally requiring `operation == "exchange"` or `parsed_path == ["oauth2", "token"]`, **When** equivalent requests reach both endpoints, **Then** exchange can succeed but evaluation is denied; **and given** the reverse policy requiring `operation == "evaluation"`, **Then** evaluation can permit but exchange is denied. Neither allow overrides the other operation's denial or fault; ExtProc cannot forward in either variant, except that after an exchange fault the existing bounded stale fallback may serve a token from an earlier allowed exchange.
5. **Given** OPA is selected with a policy that allows the trusted gateway for `input.type == "tool_approval"`, **When** the gateway creates an approval with a valid subject token and then long-polls approval sync, **Then** both requests are authorized by that decision; **and when** the policy denies `tool_approval` input, **Then** both return the existing `401 unauthorized` and no approval is created.
6. **Given** ExtProc with grant context enabled and a broker OPA policy denying the caller, **When** complete header-only and body-bearing requests are made, with and without a grant and with concurrent exchange success/error, **Then** each returns terminal `403 access_denied` without consent/challenge, caches no denial, invokes no local policy or approval and forwards nothing upstream; malformed no-consent responses remain 503, and ordinary consent-denial/fault/disabled-mode behavior is preserved.

### User Story 3 - Fail closed on policy faults (Priority: P1)

As a security operator, I get an error rather than access or misleading consent advice when a policy is invalid or cannot finish.

**Why this priority**: Policy faults must not silently become successful authorization, fallback authorization, or consent recovery.

**Independent Test**: Run complete exchange and delegation-check journeys against invalid, failing, and slow policies, while retaining otherwise valid credentials and delegation.

**Acceptance Scenarios**:

1. **Given** a configured decision rule that is undefined for the request, or returns a non-object, missing/non-string action, multiple results, or an unknown action including `approval_required`, **When** either path evaluates it, **Then** exchange returns `500 server_error` with `client_authorization/opa_decision_invalid`, evaluation returns the requested 503 resolution failure, and neither issues a token, a permit, or a consent link.
2. **Given** a policy that raises an evaluation error or exceeds its configured evaluation timeout, **When** either path evaluates it, **Then** exchange returns `500 server_error` with `client_authorization/opa_evaluation_failed`, evaluation returns the requested 503 resolution failure, and neither falls back to CEL or accesses provider credentials.
3. **Given** an in-progress policy evaluation, **When** its request is canceled, **Then** it terminates without a token, permit, or fallback; internally it maps to the evaluation-failure server error. A disconnected caller has no HTTP response guarantee.
4. **Given** a policy returning `{"action":"allow","reasons":["synthetic-private-value"]}`, **When** a valid exchange completes, **Then** only `action` affects the result and the extra member is neither returned nor exported in telemetry.

### User Story 4 - Operate independent policy engines safely (Priority: P2)

As a broker operator, I can configure token-exchange policy independently of impersonation, retain existing CEL deployments, and reject unsafe configuration before serving traffic.

**Why this priority**: Independent policy ownership and predictable rollout make the new capability deployable without changing impersonation behavior.

**Independent Test**: Start a real broker with independently managed engines; publish valid and invalid bundle revisions and observe readiness and request outcomes.

**Acceptance Scenarios**:

1. **Given** different bundle services and decisions for token exchange and impersonation, **When** both engines admit their first revisions, **Then** readiness succeeds and each consumer uses only its own policy/data; a later token-exchange update does not change impersonation decisions.
2. **Given** a ready token-exchange engine and a replacement candidate lacking the exact configured decision rule, **When** the candidate is published, **Then** it is rejected and requests continue using the previous admitted revision; data-only values and nested-only rules do not satisfy admission.
3. **Given** managed mode and one configured engine that has not admitted a complete revision, **When** the servers start, **Then** liveness is available but readiness remains starting; if admission does not occur within that engine's startup timeout, startup fails.
4. **Given** an operator selects both or neither policy sources, a mixed CEL/OPA authorization block, an invalid decision reference or duration, or either legacy placeholder key, **When** the broker starts, **Then** it fails naming the offending key without exposing configuration content.
5. **Given** a restricted-bootstrap violation, escaping file reference, or policy using a prohibited built-in such as `http.send`, **When** the configuration or initial revision is loaded, **Then** startup cannot become ready; a bad later candidate retains the previous admitted revision instead.
6. **Given** a local bundle directory with a valid decision, **When** the broker starts and the directory is later edited, **Then** startup admits the local revision and running decisions do not change until restart; an invalid initial local bundle fails startup before serving requests.
7. **Given** an existing valid CEL-only deployment with no OPA block, **When** the broker starts and handles its existing exchange journeys, **Then** CEL remains the default and no token-exchange OPA engine starts.
8. **Given** synthetic credential markers and agent/service label markers in a valid request setup, **When** policy input is constructed and the exchange completes, **Then** the input obeys the closed contract below, credentials are excluded from the envelope, all three input formatting methods yield only `[REDACTED]`, and labels and sensitive input are absent from logs, spans, metrics, errors and decision logs.

Each numbered scenario must map 1:1 to a complete E2E scenario in `tests/e2e/`. Parameterized variants remain within their named scenario and must assert their individual outcomes. Unit and adapter tests additionally cover projection details, range boundaries, formatting, and revision consistency; they do not replace the complete journeys.

### Edge Cases

- Failed credential validation, identity extraction or agent-subject detection ends the request before policy. A detected agent subject reaches the policy with `subject_category: agent` under `20261218-132438-agent-subject-token-exchange`: its agent-grant, account-link and ceiling failures are held like human grant failures, and its delegation members carry no `principal` and add `grant.version`.
- A service is always present at decision time; an unavailable or missing agent is not fabricated. Agent failures after service resolution are held back.
- When grant or coverage fails, the five delegation-dependent context members are all absent, even if a partial grant was loaded. The extracted identity is still available in `context.request` and validated claims.
- Empty labels are `{}`. Missing optional identifiers and grant expiry are omitted rather than null or empty strings. Empty scopes and a resolved capability list are arrays, including `[]` where applicable.
- A bundle update racing with a request cannot mix policy and data revisions within that decision. A rejected update or download failure keeps the last admitted revision; no new maximum revision-age limit is introduced.
- A configured decision rule may exist but be undefined for a particular request: this is an invalid decision, not a deny. Examples must include a default decision.
- Evaluation always presents empty `context.request.scope`; parity with a nonempty-scope exchange is not promised. Envelope fields and broker-set `operation` differ between paths by design; equal-context policy-outcome parity assumes a context-only policy.
- Query data and noncredential form fields are informational caller data, not authoritative identity or target attributes. Malformed query handling remains fail closed as in impersonation.
- Omitted or explicit zero durations select use-time defaults (`30s` startup, `100ms` evaluation), never disable deadlines. Positive duration limits are inclusive: startup 1s–5m; evaluation 10ms–5s. Negative and nonzero immediately-outside values fail startup. Explicit `0s` overrides lower-priority source values before defaulting.

## Concrete Example Journeys *(mandatory)*

All tokens below are synthetic markers, not usable credentials. Tests supply valid signatures and verification settings. No UI or token-minting change is in scope, so wireframes and newly minted JWT output claims do not apply. The provider access token in Journey 1 is opaque, not a JWT.

**Shared cast and state**: Alice is `alice@example.com`; gateway assertion subject is `system:serviceaccount:gateway:agentgateway`. Agent `550e8400-e29b-41d4-a716-446655440000` has canonical ID `inventory-assistant`, external ID `inventory-agent`, and labels `application: inventory-api`, `team: logistics`. Service `880e8400-e29b-41d4-a716-446655440010` has canonical ID `company-platform`, labels `environment: production`, `data-classification: internal`, and resource `https://mcp.platform.example.com/`. At 2026-12-11T12:00:00Z, grant `990e8400-e29b-41d4-a716-446655440020` was last updated at 2026-12-01T09:00:00Z and is valid until 2027-03-01T00:00:00Z. Permission set `770e8400-e29b-41d4-a716-446655440001` (`platform-reader`) grants capability `9a7e0000-0000-4000-8000-000000000001` (`platform-read`), contributing effective scope `platform.read` for this service. The provider session holds a usable opaque token.

### Journey 1 — Permit an approved application, hide grant state from denied callers (Story 1, Scenarios 1.1–1.6; Story 4, Scenario 4.8)

**Step 1 — Configure token-exchange authorization.** The operator selects one dedicated engine and leaves impersonation independent. Other existing verification settings remain in force.

```yaml
token_exchange:
  authorization:
    type: opa
    opa:
      policy:
        config_file: /etc/aib/opa/token-exchange-bootstrap.yaml
      startup_timeout: 30s
      package: aib.broker.token_exchange
      decision: result
      evaluation_timeout: 100ms
```

The bootstrap loads a policy bundle and governance data. A representative data document contains `{"cmdb":{"applications":{"inventory-api":{"status":"approved"}}}}`. The policy uses the bundled data, never a request-time CMDB fetch:

```rego
package aib.broker.token_exchange

import rego.v1

default result := {"action": "deny"}

trusted_gateway if input.context.client_assertion.sub == "system:serviceaccount:gateway:agentgateway"

result := {"action": "allow"} if {
    trusted_gateway
    input.context.service.labels.environment != "production"
}

result := {"action": "allow"} if {
    trusted_gateway
    input.context.service.labels.environment == "production"
    app := data.cmdb.applications[input.context.agent.labels.application]
    app.status == "approved"
}
```

**Step 2 — Request an exchange.** `SYNTHETIC_SUBJECT_JWT` represents a verified token issued by `https://idp.example.com` with `sub: alice@example.com`, `azp: 550e8400-e29b-41d4-a716-446655440000`, and an accepted audience and unexpired lifetime. `SYNTHETIC_CLIENT_ASSERTION` represents a verified assertion from `https://k8s.example.com` with the gateway subject above and accepted audience `https://broker.example.com/oauth2/token`. Both pass the existing trust-anchor and claim checks. Empty requested scope uses the covered effective scope, not an unrestricted grant.

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange&resource=https%3A%2F%2Fmcp.platform.example.com%2F&subject_token=SYNTHETIC_SUBJECT_JWT&subject_token_type=urn:ietf:params:oauth:token-type:jwt&client_assertion=SYNTHETIC_CLIENT_ASSERTION&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
```

After verification, service resolution and grant/coverage resolution, the policy sees this input (representative HTTP protocol, headers and abbreviated claim maps):

```json
{
  "type": "token_exchange",
  "operation": "exchange",
  "version": {"ext_authz": "v3", "encoding": "protojson"},
  "attributes": {"request": {"http": {
    "method": "POST", "path": "/oauth2/token",
    "host": "broker.example.com", "scheme": "https", "protocol": "HTTP/1.1",
    "headers": {"content-type": "application/x-www-form-urlencoded"}
  }}},
  "parsed_path": ["oauth2", "token"],
  "parsed_query": {},
  "parsed_body": {
    "grant_type": ["urn:ietf:params:oauth:grant-type:token-exchange"],
    "resource": ["https://mcp.platform.example.com/"],
    "subject_token_type": ["urn:ietf:params:oauth:token-type:jwt"],
    "client_assertion_type": ["urn:ietf:params:oauth:client-assertion-type:jwt-bearer"]
  },
  "truncated_body": false,
  "context": {
    "client_assertion": {"iss": "https://k8s.example.com", "sub": "system:serviceaccount:gateway:agentgateway", "aud": "https://broker.example.com/oauth2/token"},
    "subject_token": {"iss": "https://idp.example.com", "sub": "alice@example.com", "azp": "550e8400-e29b-41d4-a716-446655440000"},
    "subject_category": "human",
    "request": {
      "resource": "https://mcp.platform.example.com/",
      "grant_type": "urn:ietf:params:oauth:grant-type:token-exchange",
      "scope": "", "principal": "alice@example.com",
      "agent_id": "550e8400-e29b-41d4-a716-446655440000"
    },
    "agent": {
      "id": "550e8400-e29b-41d4-a716-446655440000",
      "canonical_id": "inventory-assistant", "external_id": "inventory-agent",
      "labels": {"application": "inventory-api", "team": "logistics"}
    },
    "service": {
      "id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform",
      "resource_uri": "https://mcp.platform.example.com/",
      "labels": {"environment": "production", "data-classification": "internal"}
    },
    "principal": "alice@example.com",
    "resource": {
      "service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform",
      "resource_uri": "https://mcp.platform.example.com/", "scopes": ["platform.read"]
    },
    "grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-12-01T09:00:00Z", "valid_until": "2027-03-01T00:00:00Z"},
    "permission_sets": [{
      "id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-reader",
      "services": [{"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform", "scopes": ["platform.read"]}]
    }],
    "granted_capabilities": [{"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "platform-read"}]
  }
}
```

`context.service.{id,resource_uri}` is authoritative for the resolved target. When delegation is
present, `context.resource.{service_id,resource_uri}` must match it and `resource.scopes` is the
effective scope ceiling. Raw `context.request.resource` and envelope resource fields are not target
authorities, including when normalization changes spelling or delegation members are absent.

Claim maps above abbreviate ordinary time and audience claims only for readability; real input retains every validated claim with its existing CEL type and value. The subject's `azp` is a UUID because the current extraction configuration resolves the broker Agent UUID; a canonical-ID claim would require an explicit existing extraction mapping.

**Step 3 — Observe allow.** With approved governance data, the policy returns `{"action":"allow"}`. The broker still checks the usable provider session and returns its normal exchange response, including existing extensions (not reproduced here):

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_OPAQUE_PROVIDER_TOKEN","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}
```

**Step 4 — Revoke governance approval, then remove the grant.** A newly admitted bundle changes `inventory-api.status` to `blocked`. Repeating Step 2 yields the response below, both before and after Alice's grant is removed. Policy input after grant removal omits `principal`, `resource`, `grant`, `permission_sets`, and `granted_capabilities` together; `service`, loaded `agent`, and extracted `request.principal` remain.

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

The diagnostic is `client_authorization/client_policy_denied`; it is not an added response member. There is no `error_uri`.

**Step 5 — Restore governance approval without restoring consent.** The next admitted bundle allows the application again. Repeating Step 2 now exposes the existing missing-grant response rather than issuing a token:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"user has not granted permission for this agent to access the requested service","error_uri":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
```

**Observable result**: Only a policy-authorized caller can see the existing consent recovery. Unknown resources fail earlier with `invalid_target`, intentionally disclosing registration to credential-validated callers even when OPA would deny; unlike grant state, registration is not confidential under Proposed D-ORDER. Agent and grant/coverage failures after service resolution follow the same deny-before-disclosure rule.

### Journey 2 — Check delegation with the same policy (Story 2, Scenarios 2.1–2.6)

**Step 1 — Use Journey 1's approved bundle and restored grant.** The gateway sends the same synthetic tokens and resource with empty effective requested scope:

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer SYNTHETIC_CLIENT_ASSERTION
Content-Type: application/json

{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"SYNTHETIC_SUBJECT_JWT"},"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},"resource":{"type":"protected_resource","id":"https://mcp.platform.example.com/"}}
```

The broker sets `operation: evaluation`; the policy `context` equals Journey 1's exchange context for equivalent claims and unchanged state. The envelope instead has `path: /access/v1/evaluation`, `parsed_path: ["access","v1","evaluation"]`, JSON content type, and `parsed_body: null`, preserving impersonation's non-form-body semantics. It contains neither the bearer assertion nor the subject JWT in JSON `subject.id`.

**Step 2 — Receive the existing credential-free permit.** At the stated example time, grant expiry is more than 60 seconds away:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: private, max-age=60

{"decision":true,"context":{"subject":{"id":"alice@example.com"},"agent":{"id":"550e8400-e29b-41d4-a716-446655440000","canonical_id":"inventory-assistant"},"resource":{"service_id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"company-platform","resource_uri":"https://mcp.platform.example.com/","scopes":["platform.read"]},"grant":{"id":"990e8400-e29b-41d4-a716-446655440020","updated_at":"2026-12-01T09:00:00Z","valid_until":"2027-03-01T00:00:00Z"},"permission_sets":[{"id":"770e8400-e29b-41d4-a716-446655440001","canonical_id":"platform-reader","services":[{"id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"company-platform","scopes":["platform.read"]}]}],"granted_capabilities":[{"id":"9a7e0000-0000-4000-8000-000000000001","canonical_id":"platform-read"}]}}
```

The wire permit remains unchanged: the policy input's labels, external ID, claims, request and service projection are not new permit fields.

**Step 3 — Deny the application and repeat Step 1.** With blocked governance data, evaluation instead returns:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}
```

Removing the grant does not change that policy-denial response. **Scenario 2.6 — consume the denial
through ExtProc.** Enable the existing ExtProc `grant_context.enabled: true` and
`authorization.enabled: true` settings, with discovery pointing at `https://broker.example.com`.
The gateway supplies Journey 1's verified subject marker and resource URI through the existing
`aib.tokenexchange` metadata members `subject_token` and `resource_uri`, never by trusting raw
request headers as replacement metadata. A header-only client request is:

```http
GET / HTTP/1.1
Host: mcp.platform.example.com
Authorization: Bearer SYNTHETIC_SUBJECT_JWT
```

Repeat with a body-bearing tool request:

```http
POST / HTTP/1.1
Host: mcp.platform.example.com
Authorization: Bearer SYNTHETIC_SUBJECT_JWT
Content-Type: application/json

{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inventory.read","arguments":{}}}
```

ExtProc sends Journey 2 Step 1's broker evaluation request using its own client assertion.
It recognizes the exact no-`reason_user` policy denial on either path, returning:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

No `error_uri` or `WWW-Authenticate` is present. It never uses a concurrent exchange error to add
consent recovery, caches no denial, and performs no local OPA/approval/forwarding after it. Apart
from agent denials, other denials without consent recovery remain `invalid_response`/503; disabled
mode is unchanged.
Restoring approval while leaving the grant missing instead returns the existing denial:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"decision":false,"context":{"reason_admin":{"code":"grant_missing"},"reason_user":{"consent_url":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}}}
```

**Step 4 — Avoid endpoint-specific authorization.** A policy requiring the token endpoint's `parsed_path` denies this evaluation request, even if it allows exchange. Documentation must tell authors to decide on `context`, treating the envelope as informational. The broker sets top-level `operation: evaluation` here and `operation: exchange` on token exchange; policies need not infer it from paths. Each decision authorizes only its own operation. Neither is an override: the gateway requires both a valid permit and a successful compatible exchange. Test both divergence directions (exchange allow/evaluation deny and evaluation allow/exchange deny), with no forwarding for either denial/fault.

**Step 5 — Authorize approval calls with the same decision (Scenario 2.5).** The approval endpoints evaluate the token-exchange decision with `input.type: "tool_approval"` and `operation` `create` or `sync`. Their `context` holds only `client_assertion`, `subject_token` (empty for sync) and `request` (`grant_type` `approval_create` or `approval_sync`); there is no service, agent or delegation member. The example policy therefore needs an explicit branch:

```rego
result := {"action": "allow"} if {
    input.type == "tool_approval"
    trusted_gateway
}
```

**5a — Create a pending prompt.** Keep Journey 1's verification configuration and synthetic identities; the subject JWT identifies Alice and the Agent. Send the subject as the bearer token and the verified gateway assertion in `X-Client-Assertion` (not a second Authorization header). At 12:00:00Z the approval branch above allows:

```http
POST /api/approvals HTTP/1.1
Host: broker.example.com
Authorization: Bearer SYNTHETIC_SUBJECT_JWT
X-Client-Assertion: SYNTHETIC_CLIENT_ASSERTION
Content-Type: application/json

{"metadata":{"description":"Read inventory","tool_invocation_id":"inventory-call-1"},"tool_name":"inventory.read","arguments":{},"risk_level":"low"}
```

```http
HTTP/1.1 201 Created
Content-Type: application/json

{"data":{"id":"aa7e0000-0000-4000-8000-000000000001","status":"pending","approval_url":"https://broker.example.com/approvals/aa7e0000-0000-4000-8000-000000000001","created_at":"2026-12-11T12:00:00Z"}}
```

The domain authorizer validates both credentials and resolves the human identity before one `approval_create` policy call. The HTTP envelope omits both credential headers and the JSON body. Repeating the same pending invocation while allowed returns the existing `200` with the same record, not another prompt.

**5b — Synchronize as the gateway.** Next, request current state and then long-poll with its ETag. Sync authenticates the gateway assertion in Authorization and sends no subject JWT; the query principal is a filter, not an authenticated user:

```http
GET /api/approvals?principal=alice%40example.com HTTP/1.1
Host: broker.example.com
Authorization: Bearer SYNTHETIC_CLIENT_ASSERTION
X-Long-Poll-Timeout: 1
```

```http
HTTP/1.1 200 OK
Content-Type: application/json
ETag: "v42"

{"data":{"pairs":[{"principal":"alice@example.com","agent_id":"550e8400-e29b-41d4-a716-446655440000","approvals":[{"id":"aa7e0000-0000-4000-8000-000000000001","tool_name":"inventory.read","arguments_hash":"SYNTHETIC_ARGUMENTS_HASH","tool_pattern":"inventory.read","params_pattern":{},"status":"pending","consumed":false}],"granted_permission_sets":{}}]}}
```

The representative hash is a synthetic marker and `v42` is a sample sync version after creation; fixtures use the production-computed hash and ETag, not fixed counters. The existing compatibility permission-set map remains empty and is not the token-exchange policy's delegation context. Sync's `subject_token` is `{}` and `request.grant_type` is `approval_sync`.

```http
GET /api/approvals?principal=alice%40example.com HTTP/1.1
Host: broker.example.com
Authorization: Bearer SYNTHETIC_CLIENT_ASSERTION
If-None-Match: "v42"
X-Long-Poll-Timeout: 1
```

```http
HTTP/1.1 304 Not Modified
```

The second sync is authorized once before the wait and returns no body when the state stays unchanged.

**5c — Deny approval input without changing credentials.** Admit a revision removing the approval allow branch (retain default deny). Repeat 5a with `tool_invocation_id: inventory-call-2`, then repeat 5b's long-poll request with the previous ETag. Each request evaluates the current admitted revision once and immediately returns:

```http
HTTP/1.1 401 Unauthorized
Content-Type: application/json

{"error":"unauthorized","message":"client assertion not authorized"}
```

No new prompt is created, the earlier prompt is unchanged, and denied sync reveals neither state nor ETag and does not wait. Scenario 2.5 covers the full allow-create → allow-sync/long-poll → deny-create → deny-sync sequence. Consume remains subject-token-only with no caller-policy evaluation; browser approval decisions keep their existing principal boundary.

### Journey 3 — Diagnose a policy fault without fallback (Story 3, Scenarios 3.1–3.4)

**Step 1 — Keep valid credentials, grant and provider session.** The operator admits a rule that exists but returns `{"action":"approval_required"}` for Journey 1's request.

**Step 2 — Repeat the exchange request from Journey 1 Step 2.** The invalid action is not approval support or a deny; it produces:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"server_error","error_description":"internal server error during token exchange"}
```

The diagnostic is `client_authorization/opa_decision_invalid`. Undefined and malformed decision variants have the same outcome. A valid action with extra members ignores the extras rather than exporting them.

**Step 3 — Repeat the delegation request from Journey 2 Step 1.** The requested contract is a 503 resolution error, not HTTP 200 `decision: false`; no consent URL or permit is returned. Reuse the existing generic evaluation-failure body with the requested status, subject to the later API design/approval:

```http
HTTP/1.1 503 Service Unavailable
Content-Type: application/json
Cache-Control: no-store

{"error":"server_error","message":"access evaluation failed"}
```

**Step 4 — Exercise the deadline and cancellation.** A policy exceeding `evaluation_timeout: 100ms` produces the exchange 500 above and delegation resolution failure, now diagnosed `client_authorization/opa_evaluation_failed`. A strict evaluation error has the same mapping. Canceling an in-flight request ends evaluation and further work; a disconnected caller need not receive a response. None of these cases invokes CEL authorization or provider credential access.

### Journey 4 — Roll out independent engines (Story 4, Scenarios 4.1–4.7)

**Step 1 — Configure two independently owned bundle sources.** Add this existing impersonation engine block beside Journey 1's token-exchange configuration; existing impersonation rules and decision references are unchanged:

```yaml
oauth2_authorization_server:
  impersonation:
    opa:
      policy:
        config_file: /etc/aib/opa/impersonation-bootstrap.yaml
      startup_timeout: 30s
```

The token-exchange bootstrap points to its governance service; the impersonation bootstrap may point to a different service and different bundles.

**Step 2 — Start and admit both engines.** While one managed engine is still starting, `/health` remains available but `/ready` reports starting. Both must become ready; a timeout in either fails startup. A local `policy.path: /etc/aib/opa/token-exchange-bundle` can replace the token-exchange `policy.config_file`, never accompany it. Local contents are admitted before serving and changes require restart.

**Step 3 — Publish a bad replacement.** Remove `data.aib.broker.token_exchange.result` as an exact rule, leaving only data or nested rules. Token exchange keeps its previous admitted revision; impersonation remains unchanged. A valid replacement takes effect on subsequent requests with no mixed-revision decision. Managed-data freshness follows bundle polling, not a live CMDB call.

**Step 4 — Correct startup configuration rather than weakening checks.** Setting `token_exchange.authorization.opa.policy_url`, `token_exchange.authorization.opa.policy_path`, both source keys, out-of-range timeouts, or mixed engine blocks stops startup with the key name. A forbidden bootstrap key, escaping file reference or prohibited built-in is rejected. Returning to an existing valid CEL-only configuration starts no token-exchange OPA engine and preserves CEL behavior.

**Observable result**: Each policy owner can deploy independently; traffic never sees an uninitialized engine, and a bad update cannot replace the last admitted policy.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Operators MUST be able to select `token_exchange.authorization.type: opa`; `cel` MUST remain the default. OPA selection MUST use only the OPA decision for caller authorization, with no CEL fallback. `agent_subject_expression`, `principal_expression` and `agent_id_expression` MUST remain CEL identity/extraction controls, not OPA authorization.
- **FR-002**: Token exchange MUST have its own engine, configured only under `token_exchange.authorization.opa`. Impersonation's engine and configuration MUST remain independent and unchanged. Both MUST use the same existing broker OPA adapter semantics, not an ExtProc dependency or a broker-wide shared engine configuration.
- **FR-003**: The shared `GrantResolver` MUST own the OPA decision for both exchange and AuthZEN evaluation. For OPA requests it MUST validate tokens and extract identity, resolve resource to service, load the agent, and attempt grant/coverage resolution before evaluating once. An unknown resource MUST return `invalid_target` before policy; any resolution failure after the service is resolved MUST be held back. An OPA deny or fault takes precedence over that held-back failure; only allow releases the original failure or continues normal processing. An allow MUST NOT turn failed resolution into success.
- **FR-004**: One admitted immutable policy/data revision MUST be used for the request. A candidate MUST contain every configured bundle and the configured decision as an exact rule; `GetRulesExact` semantics exclude data-only values and nested-only rules. Rejection MUST retain the previous revision. The consumer-neutral policy-source contract MUST serve both consumers with separate source instances; the existing impersonation-named source, revision and input contracts MUST be generalized without changing impersonation behavior.
- **FR-005**: The envelope MUST preserve impersonation's existing `version`, HTTP metadata, path/query parsing, credential-header and form-field exclusions, non-form `parsed_body: null`, and `truncated_body: false`. It MUST describe the actual endpoint. The envelope builder MUST be shared in the broker domain without introducing an `internal/extproc` dependency. `type` MUST be `token_exchange`. A broker-set top-level `operation` MUST be `exchange` for token exchange or `evaluation` for AuthZEN, independent of caller headers, query, form or JSON; tool-approval input sets it to `create` or `sync` (FR-014), and impersonation input does not gain this member.
- **FR-006**: `context.client_assertion`, `context.subject_token` and `context.request` MUST be the current CEL-equivalent maps, preserving types and missing claims. `request` includes `resource`, `grant_type`, `scope`, extracted `principal` and extracted `agent_id`; evaluation's requested scope is empty. Neither operation's allow overrides the other's denial/fault: evaluation authorizes the delegation permit, exchange authorizes issuance, and ExtProc requires both an unexpired permit and successful identity-compatible exchange before forwarding. `context.subject_category` MUST be `human` in this feature.
- **FR-007**: `context.service` MUST always contain the resource-resolved service UUID, optional canonical ID, normalized resolved `resource_uri`, and a labels object; it MUST contain no annotations. Labels MUST use the existing current-request Service/Agent lookups, with no extra read or cache: writes completed before each lookup are visible; racing later writes may affect only a later request. Pin one current admitted policy revision per decision; no atomic snapshot across object lookups and revision admission or wall-clock in-flight freshness is promised. Existing ExtProc permits may remain reusable until their original expiry (at most 60 seconds), including after a denying revision or label write; no admission ID is added to the cache key or ExchangeResultBinding. The Service UUID and normalized URI MUST be the authoritative target, including without delegation; raw `context.request.resource` and envelope resource fields remain informational. `context.agent` MUST be present only when loaded, with its UUID, optional canonical ID and literal external ID, and a labels object as in impersonation. These are broker-resolved snapshots, never caller- or bundle-supplied identity/metadata overrides; empty labels MUST be `{}`.
- **FR-008**: `context.principal`, `context.resource`, `context.grant`, `context.permission_sets`, and `context.granted_capabilities` MUST appear together, and only after grant and coverage resolve. Their shapes and meanings MUST match the ExtProc Grant Context vocabulary in `specs/054-authzen-delegation-pip/contracts/extproc-grant-context.md` §4 and the capability-model addition. `principal` is the permit's `subject.id`; `resource.scopes` is the effective scope list. Optional canonical IDs and grant expiry MUST be omitted when unset; scope lists MUST always be arrays. Capability references MUST be `{id, canonical_id}`, de-duplicated across granted sets and sorted by canonical ID, always an array when present. No compatibility permission-set maps, availability flags, service account, actor token, subject-unverified flag, or other context members are added. One shared projector MUST build both CEL and OPA Grant Contexts, eagerly before OPA and lazily after CEL resolution for evaluation, without new CEL exchange reads. Present resource service ID/URI MUST match `context.service`; its scopes are the authoritative effective ceiling.
- **FR-009**: Only one object with `action: allow` or `action: deny` MUST be a valid decision, using the existing impersonation decision parser semantics. Other object members MUST be ignored and never logged or returned. Undefined, multiple, non-object, missing/non-string, or unknown actions MUST be invalid decisions, not denials.
- **FR-010**: OPA deny MUST produce exchange `403 access_denied` without consent link, diagnostic `client_authorization/client_policy_denied`. AuthZEN OPA deny MUST be HTTP 200 `decision: false`, `context.subject_category` (`human` or `agent`), `context.reason_admin.code: client_policy_denied`, with no consent URL. Invalid decisions MUST produce exchange `500 server_error` with `client_authorization/opa_decision_invalid`; evaluation faults, timeouts and cancellation MUST map internally to `500 server_error` with `client_authorization/opa_evaluation_failed`. For AuthZEN the two OPA fault categories MUST use the requested 503 resolution-error response, never a decision. A disconnected caller has no response-delivery guarantee.
- **FR-011**: End-user `/ready` MUST wait for all configured engines. A managed token-exchange engine MUST admit a complete revision and reach readiness within its startup timeout or startup MUST fail, while liveness can serve during initialization. Local mode MUST read and admit once during startup before serving; an invalid local bundle fails startup and edits require restart, preserving the existing local-mode lifecycle.
- **FR-012**: External governance data MUST enter only through bundles; freshness follows polling configuration. The restricted bootstrap subset, contained file access, rotating `aib_bearer_token_file` behavior, disabled decision logs and restricted built-ins MUST match impersonation. `http.send` and other prohibited nondeterministic built-ins remain disabled; existing `time.now_ns` and `io.jwt.decode_verify` exceptions are unchanged. No request-time external-data lookup or new revision-age policy is introduced.
- **FR-013**: User documentation MUST cover every configuration key/default/range, rejected legacy placeholders, the complete closed input with an example, a default-deny policy using `data.<bundle>` governance data, managed polling versus local restart freshness, and the context-only parity guidance and envelope-divergence warning. Existing valid CEL behavior and all mandatory non-policy controls MUST be preserved.
- **FR-014**: With `type: opa`, the approval endpoints' caller authorization MUST evaluate the token-exchange OPA decision with `input.type: "tool_approval"`, a broker-set `operation` of `create` or `sync`, and no CEL fallback. Their `context` MUST contain only `client_assertion`, `subject_token` (`{}` when the endpoint has no subject token) and the existing CEL `request` map. Deny MUST keep the existing 401 and faults the existing 503. A domain approval authorizer MUST own credential validation, verified security identity finalization, human-subject rejection and principal/agent-ID extraction. Create and sync MUST make exactly one selected-policy call. Under OPA, a query string that cannot be decoded MUST be rejected with 400 `invalid_request` (`malformed query string`) before evaluation, as on the token endpoint, and MUST NOT be audited as a policy denial. Its `approval_consume` operation MUST instead validate only the subject token and extract the human identity using the same subject-validation path as create; no client assertion or caller-policy evaluation is permitted, preserving `018-approval-endpoint-auth-boundaries`. Existing consume ownership enforcement and 401/403/503 outcomes remain unchanged. Middleware MUST only parse transport facts, call an Authorize-only interface and map typed outcomes. For create, the domain input projection MUST additionally remove `X-Client-Assertion` case-insensitively without changing the shared impersonation builder; neither approval credential header may enter policy. No Service, Agent or grant lookup is introduced. With `type: cel`, approval behavior and security controls are unchanged.
- **FR-015**: ExtProc with grant context enabled MUST recognize the exact AuthZEN `client_policy_denied` variant with a `subject_category` and without `reason_user` as a distinct caller-policy denial, not consent denial or resolution failure. Both request paths MUST return `403 access_denied`, description `privileged client authorization failed`, `Cache-Control: no-store`, no `error_uri` or `WWW-Authenticate`, before resolution/exchange errors and without caching, local policy, approvals, upstream forwarding or stale fallback. Apart from the agent denials of `20261218-132438-agent-subject-token-exchange`, other denials without consent recovery MUST remain `invalid_response`/503; existing consent-denial, permit and disabled-mode behavior MUST be preserved (Proposed D-EXTPROC/API-EXTPROC).

### Domain Model *(document before API or database design)*

```mermaid
classDiagram
    PolicySource "1" --> "1" PolicyRevision : active snapshot
    PolicyRevision --> PolicyDecision : evaluates request
    PolicyInput --> Agent : resolved when loaded
    PolicyInput --> Service : resolved target
    PolicyInput --> GrantContext : only after coverage
    GrantContext --> UserGrant : projects
    GrantContext --> Capability : granted references
```

```mermaid
flowchart TD
    A["Validate credentials and extract human identity"] --> B["Resolve resource to service"]
    B --> C["Load agent and resolve grant coverage; retain any failure"]
    C --> D["Evaluate one admitted revision once"]
    D --> E["Deny: policy denial without consent link"]
    D --> F["Fault: terminal resolution error"]
    D --> G["Allow: release held failure or continue"]
    G --> H["Exchange continues to session checks; evaluation returns permit"]
```

**Entities and aggregates**: Existing Agent, ThirdpartyOAuth2Service, UserGrant, PermissionSet, Capability Group and Capability remain authoritative. No new persisted aggregate or grant type is introduced. One Policy Source owns the admitted revision consistency boundary for its consumer, independently of the other engine.

**Value objects**: A Policy/Data Revision is an immutable admitted snapshot. Policy Input is a sensitive request-scoped projection, not a credential or persisted record. Policy Decision is allow or deny; an evaluation failure is not a decision. Grant Context retains its existing credential-free meaning and exists only after valid grant coverage. A held-back failure retains its original category, diagnostic and recovery behavior until policy permits disclosure.

**Domain events**: No new business mutation event is required. Existing authorization audits and policy lifecycle signals must remain credential-free and distinguish each consumer. New or changed telemetry design belongs to the subsequent plan and applicable coding-standard contracts.

The consumer-neutral policy terms and token-exchange decision boundary must be reconciled with `ARCHITECTURE.md` before implementation; this phase does not change that file.

### Configuration Requirements *(document before implementation)*

All new keys are below `token_exchange.authorization`; configuration MUST use the broker's existing configuration system. Each new scalar setting and the selector MUST support file, environment and CLI forms, with explicit flag > environment > file > use-time default precedence and matching chart-managed broker deployment values and templates. The complete mechanical mapping is in `contracts/token-exchange-opa-config.yaml` under `sources`; inactive blocks MUST remain empty when their flags and environment variables are unset. File containment, bootstrap validation and limits inherit the current impersonation engine contract, not unrestricted OPA configuration.

| Key relative to `token_exchange.authorization` | Default | Required behavior |
| --- | --- | --- |
| `type` | `cel` | Only `cel` or `opa` |
| `opa.policy.config_file` | Unset | Managed restricted bootstrap; exactly one policy source for OPA |
| `opa.policy.path` | Unset | Local bundle directory; exactly one policy source for OPA |
| `opa.startup_timeout` | `30s` | Omitted/zero selects default; positive inclusive range `1s`–`5m`; managed initialization deadline |
| `opa.package` | `aib.broker.token_exchange` | Dot-separated Rego identifiers, no `data.` prefix |
| `opa.decision` | `result` | One Rego identifier; exact rule admission |
| `opa.evaluation_timeout` | `100ms` | Omitted/zero selects default; positive inclusive range `10ms`–`5s`; never unbounded |

- **CFG-001**: `cel.*` MUST be absent or empty when type is OPA; `opa.*` MUST be absent or empty when type is CEL. Defaults MUST NOT accidentally create a conflicting inactive block. Because `cel.evaluation_timeout` is then zero, `token_exchange.claim_extraction.evaluation_timeout` (file, environment and CLI; zero uses `cel.evaluation_timeout`, then `100ms`; nonzero `10ms`–`5s`) MUST bound the CEL identity expressions in both modes.
- **CFG-002**: Former `opa.policy_url` and `opa.policy_path` placeholders MUST fail startup naming the full key, never be ignored or migrated implicitly. Invalid or unknown OPA settings MUST fail with the same validation discipline as impersonation.
- **CFG-003**: Paths MUST be absolute and use impersonation's per-directory containment. Bootstrap is restricted to its existing closed member allowlist, including the sole allowed token-file plugin; OPA-native file references and decision-log configuration remain forbidden. Bootstrap, token file and local bundle size/type limits MUST remain the existing engine limits.
- **CFG-004**: Impersonation's engine configuration and rule decision keys MUST NOT move, share values, or change defaults. No broker-wide engine configuration is added.

**Configuration documentation locations**: Extend `docs/configuration.md`, the token-exchange user reference and `examples/config/` with an entry in its README during implementation; reflect broker configuration in the Helm deployment contract. Journey 1 gives the minimal new configuration and Journey 4 shows independence.

### API Requirements *(design before implementation)*

- **API-001**: Keep the existing `POST /oauth2/token` and `POST /access/v1/evaluation` request formats and verification boundaries. No new endpoint, Admin API operation, permit metadata field, exchange response extension or database migration is required.
- **API-002**: Update `api/enduser/openapi.yaml` and rendered end-user API guidance before implementing the OPA denial/fault responses. The policy-denial example in Journey 2 deliberately extends the current denial enum and permits absence of consent recovery; it is not the existing CEL caller-denial 403 behavior.
- **API-003**: The requested OPA AuthZEN 503 fault mapping is an explicit contract addition: the current broker OpenAPI describes dependency/configuration errors as 500, while the existing gateway resolution failure is 503. Planning proposes the existing generic `ErrorResponse` body with status 503, `no-store`, the echoed `X-Request-ID` and End-User API `3.3.0`, preserving non-OPA behavior (`contracts/openapi-enduser-delta.yaml`, Approval Item API-EVAL-FAULT).
- **API-004**: Preserve existing permit shapes, grant-denial reasons, cache-control freshness and error behavior outside the OPA-specific changes. AuthZEN policy denial and faults MUST be `no-store`. No policy output other than the allowed action influences public responses.
- **API-006**: ExtProc's immediate policy-denial 403, body, omitted consent/challenge and cache behavior MUST match `contracts/openapi-enduser-delta.yaml` `x-extproc-policy-denial` before implementation; this is Proposed API-EXTPROC, not an already approved scope expansion.
- **API-005**: Consequential API/ADR changes require the pipeline's later maintainer approval before implementation. This specification records requested behavior, not an approval.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: JWT signature, issuer, audience and lifetime validation and the human-subject boundary MUST remain mandatory. No unsigned-subject exception is added to token exchange. Policy allow MUST NOT bypass grants, coverage, session usability or other existing checks.
- **SR-002**: Policy-authorized callers alone may see held-back agent/grant/coverage errors; OPA deny MUST NOT disclose whether a grant exists via a consent link or a different error category. This is response-content non-disclosure, not a new constant-time guarantee.
- **SR-003**: Never include raw JWTs, cookies or credential material in policy input. Remove `authorization`, `proxy-authorization`, `cookie` and pseudo-headers, and form fields `client_assertion`, `subject_token`, `actor_token`, `client_secret`, `refresh_token`, `code` and `code_verifier`; omit raw HTTP bodies. AuthZEN JSON subject credentials MUST NOT be projected into `parsed_body`.
- **SR-004**: The sensitive input type MUST render only `[REDACTED]` through `LogValue`, `String` and `GoString`, including nil and empty inputs. Input/claim maps, extra decision members, bootstrap content and agent/service label keys and values MUST never reach logs, spans, metrics, errors or OPA decision logs. Audit only permitted, typed metadata under the binding logging and telemetry standards.
- **SR-005**: Service and agent labels MUST come from their resolved broker objects, with no annotations or caller overrides and no new label persistence/cache. Admin writers influence any configured label-based authorization; documentation MUST explain that trust. Labels must not contain secrets and do not automatically become token claims.
- **SR-006**: Preserve fail-closed admission, evaluation deadlines and contained file access. Prohibited bootstrap settings and built-ins cannot be enabled as a workaround; no CEL fallback or policy-time networking is allowed.

### Key Entities

- **Agent**: Broker-resolved identity and governance labels for the agent whose delegation is being checked; optional until lookup succeeds.
- **Service**: Resource-resolved third-party OAuth2 service; its identity and labels are always present at OPA decision time.
- **UserGrant and Capability**: Existing delegation and capability references, producing effective scopes and the optional all-or-nothing delegation projection.
- **Policy Source and Policy/Data Revision**: Consumer-owned policy lifecycle and the immutable admitted data used for one request; not shared across consumers.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Every approved-application journey with valid credentials, covered delegation and a usable provider session succeeds; every policy-denied counterpart returns no token and no consent recovery, regardless of grant presence.
- **SC-002**: Equivalent requests with empty requested scope, unchanged broker state and the same policy/data revision have identical decision context and policy outcomes across exchange and delegation evaluation in 100% of context-only parity acceptance cases. Operation/envelope-aware divergence in either direction MUST NOT forward through ExtProc.
- **SC-003**: Every invalid, failing, timed-out or canceled policy case fails closed with zero tokens, permits, provider-credential access or fallback authorizations.
- **SC-004**: All invalid-configuration cases fail before readiness; a stalled managed engine cannot remain starting beyond its configured deadline (30 seconds by default). A rejected replacement changes zero decisions made under the last admitted revision.
- **SC-005**: Credential and label markers appear zero times in exported signals and errors, and sensitive input renders as `[REDACTED]` in all three supported formatting paths.
- **SC-006**: Existing valid CEL-only journeys and independently configured impersonation journeys retain their existing outcomes in every regression acceptance case.

## Assumptions

- The feature description's settled requirements are the scope baseline; no issue comments are incorporated. Users are broker/gateway operators and policy owners, not new browser personas.
- The impersonation OPA engine and the capability model are already available on the base branch. Capability input follows `adrs/20261127-190555-capability-model.md`; issue #579 (via #633/#634) is the prerequisite, not implementation work for this feature.
- Agent-category exchange, agent grants/binding, and `context.service_account` belong to #473/#713 and are excluded. This feature supplies every listed input member that exists without those extensions; `subject_category` remains `human`.
- Broker-wide engine configuration, request-time CMDB access, remote decision services, ExtProc changes beyond recognizing caller-policy denial, approval actions, new consent UI, new persistence, automatic token revocation on label updates and maximum bundle age enforcement are out of scope.
- Existing CEL-only ordering remains compatible; the service-first, held-failure policy input behavior is required for the new OPA path. Context parity assumes equivalent extracted identities, empty requested scope and unchanged underlying data, not a cross-request atomic snapshot guarantee.
- The issue requests architectural changes beyond current accepted decisions. Later planning must propose a superseding ADR covering the token-exchange CEL-only restriction in `009-cel-for-authorization-policies` and `20261121-061324-opa-impersonation-authorization`, caller-policy ordering/response changes in `048-authzen-delegation-pip`, and the service/agent label runtime exclusions in `20261127-130441-object-labels-annotations`, `20261204-153127-agent-label-token-claims` decision 3 and `20261208-173703-agent-label-opa-impersonation`. The supersession includes shared resolver step reordering, the replacement of unconditional “never more permissive” with context-only parity, and ExtProc denial recognition in `048-authzen-delegation-pip` §§1–2 and 4. Existing impersonation exceptions and unrelated consumers remain unchanged. Merged ADRs remain immutable; implementation updates only the new ADR and the root ADR index. Planning drafted this ADR as `adrs/20261211-131810-opa-token-exchange-authorization.md` in the feature directory; the maintainer's sign-off is required before implementation moves it to `adrs/`.
- Precise API error-body design, versioning and consumer-neutral code names are planning work constrained by the requirements above, not new product questions or permission to implement without approval.
