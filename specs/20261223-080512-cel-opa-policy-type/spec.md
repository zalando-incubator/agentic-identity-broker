# Feature Specification: Combined CEL and OPA policy type (`cel+opa`)

**Feature Branch**: `claude/charming-turing-aiwsm1` (based on `speckit/issue-458`)

**Created**: 2026-12-23

**Status**: Draft

**Input**: User description: "in all cases where we allow CEL and OPA as policy engines, allow a special "cel+opa" type that runs CEL first, then the OPA engine. The reason is that this allows a soft migration towards OPA while maintaining the existing rules. Even beyond migration, some basic rules are easier to express in CEL so this can simplify policies. Start off branch speckit/issue-458 which already has the OPA engine wired for the token exchange."

## Overview

An operator selects one policy engine today, `cel` or `opa`, in two places:

| Policy point | Setting | Operations it authorizes |
| --- | --- | --- |
| Token-exchange caller policy | `token_exchange.authorization.type` | Third-party token exchange, AuthZEN delegation check, approval create and approval sync |
| Impersonation rule | `oauth2_authorization_server.impersonation.rules[].authorization.type` | The impersonation requests that the rule matches |

This feature adds the value `cel+opa` to both. The CEL expression runs first. The OPA decision runs
only if the CEL expression allows. The policy allows a request only if **both** engines allow it.

In this document, the **CEL stage** and the **OPA stage** are the two parts of one `cel+opa` policy.

## Clarifications

### Session 2026-12-23

- Q: When a request tries several impersonation rules and none matches, which policy engine should its single audit record name? → A: The last engine that was evaluated for the rule that the record names. The choice of that rule does not change.
- Architecture review F1: "OPA rule" keeps its meaning, a rule of type `opa` without binding controls. FR-011 now says "rule with an OPA stage" for `opa` and `cel+opa`.
- Architecture review F3: FR-015 now follows the existing audit code. The revision attributes are absent or empty if the OPA stage did not read a revision.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Add OPA to token exchange and keep the CEL rules (Priority: P1)

As a platform operator with a CEL caller policy in production, I can add an OPA policy without
removing or rewriting the CEL expression. OPA can then restrict access further, but it can never
allow a request that the CEL expression rejects.

**Why this priority**: This is the migration path that motivates the feature. Today the change from
`cel` to `opa` replaces every existing rule in one step.

**Independent Test**: Start a broker with an existing CEL expression, change the type to `cel+opa`,
add an OPA policy, and send exchanges that each stage allows and denies.

**Acceptance Scenarios**:

1. **Given** `type: cel+opa`, a CEL expression and an OPA policy that both allow the caller, a covered delegation and a usable provider session, **When** the gateway exchanges the subject token, **Then** the exchange succeeds after one CEL evaluation and one OPA decision.
2. **Given** a CEL expression that rejects the caller and an OPA policy that would allow it, **When** the gateway exchanges, **Then** it receives the same `403 access_denied` response that `type: cel` returns, no OPA decision is made, and no service, agent or delegation lookup is made.
3. **Given** a CEL expression that allows the caller and an OPA policy that denies it, **When** the gateway exchanges, with and without a user grant, **Then** both responses are the same `403 access_denied` response that `type: opa` returns, without a consent link.
4. **Given** both stages allow and no user grant exists, **When** the gateway exchanges, **Then** it receives the existing missing-grant error with the consent link and no token.
5. **Given** a running `type: cel` deployment, **When** the operator changes only the type to `cel+opa` and adds an OPA policy that always allows, **Then** every request that CEL authorized or rejected before keeps its access outcome.

---

### User Story 2 - Apply both stages at every caller-policy endpoint (Priority: P1)

As a gateway operator, I get the combined policy on the delegation check and the approval endpoints
as well as on the exchange, so no endpoint applies only half of the policy.

**Why this priority**: The token-exchange caller policy protects four operations. If one operation
skipped a stage, the combined type would be a security gap.

**Independent Test**: With one `cel+opa` configuration, call the delegation check, approval create
and approval sync with callers that each stage allows and denies.

**Acceptance Scenarios**:

1. **Given** both stages allow and a covered delegation, **When** the gateway requests `POST /access/v1/evaluation`, **Then** it receives the existing permit.
2. **Given** the CEL stage rejects the caller, **When** the gateway requests the delegation check, **Then** it receives the existing `403 forbidden` error of `type: cel`, and no OPA decision is made.
3. **Given** the CEL stage allows and the OPA stage denies, **When** the gateway requests the delegation check, **Then** it receives the existing HTTP 200 `decision: false` response with `client_policy_denied` and no consent URL.
4. **Given** both stages allow `approval_create` and `approval_sync`, **When** the gateway creates an approval and then synchronizes approvals, **Then** both requests succeed; **and when** either stage denies, **Then** the request returns the existing `401 unauthorized` and no approval is created.

---

### User Story 3 - Combine both engines in an impersonation rule (Priority: P1)

As an operator of impersonation rules, I can select `cel+opa` on one rule at a time. The rule
matches only if its CEL predicate and its OPA decision both allow, and the CEL predicate keeps its
startup safety checks.

**Why this priority**: The request covers all cases where both engines are available, and
impersonation is the second case.

**Independent Test**: Configure two ordered rules, the first with `cel+opa`, and send impersonation
requests that each stage of the first rule allows and denies.

**Acceptance Scenarios**:

1. **Given** a `cel+opa` rule whose stages both allow and an existing user delegation, **When** the client requests impersonation, **Then** the broker issues the normal impersonated token.
2. **Given** a `cel+opa` rule whose CEL predicate is false, **When** the client requests impersonation, **Then** the rule does not match, no OPA decision is made for that rule, and the broker tries the next rule.
3. **Given** a `cel+opa` rule whose CEL predicate is true and whose OPA decision is deny, **When** the client requests impersonation, **Then** the rule does not match and the broker tries the next rule; without another matching rule the client receives the existing `403 access_denied`.
4. **Given** a `cel+opa` rule with an unsigned subject or a role without an audience, **When** the CEL predicate does not reference the corresponding token, **Then** the broker does not start and names the rule, as for a `cel` rule.
5. **Given** a `cel+opa` rule with an unsigned subject whose CEL predicate references `subject_token` but not `subject_token.email`, **When** both stages allow, **Then** the issued token does not contain the caller-asserted email.
6. **Given** a first rule with `cel`, a second with `cel+opa` and a third with `opa`, **When** requests match each rule in turn, **Then** each rule applies its own type, and the `cel+opa` and `opa` rules use the one shared impersonation OPA engine.

---

### User Story 4 - Fail closed and show which stage decided (Priority: P1)

As a security operator, I get an error instead of access when either stage cannot decide, and the
audit record shows which stage stopped the request.

**Why this priority**: Two engines add a failure mode. A fault in one stage must never let the other
stage decide alone.

**Independent Test**: Cause a runtime fault in each stage, separately, and inspect the response and
the audit record.

**Acceptance Scenarios**:

1. **Given** a CEL expression that fails at runtime or exceeds its timeout, **When** a request reaches either policy point, **Then** the request fails with the existing CEL fault response and no OPA decision is made.
2. **Given** a CEL stage that allows and an OPA stage that is undefined, malformed, failing or slower than its timeout, **When** a request reaches either policy point, **Then** the request fails with the existing OPA fault response, and the CEL result is not used as a fallback; an impersonation request does not continue to later rules.
3. **Given** requests that stop at the CEL stage, stop at the OPA stage, and pass both, **When** the operator reads the audit records, **Then** each record names the last engine that was evaluated, and only records of requests that reached the OPA stage identify a policy revision; **and when** an impersonation request tries several rules without a match, **Then** the engine and the revision belong to the rule that the record names.

---

### User Story 5 - Reject incomplete configuration at startup (Priority: P2)

As a broker operator, I cannot start a broker that claims to use both engines but has only one.

**Why this priority**: An incomplete combined policy is a silent loss of protection. The check
supports the P1 stories but adds no authorization behavior.

**Independent Test**: Start the broker with each invalid combination and inspect the startup error.

**Acceptance Scenarios**:

1. **Given** `type: cel+opa` without a nonempty CEL expression, or without the OPA configuration that `type: opa` requires, **When** the broker starts, **Then** startup fails and names the missing setting, at both policy points.
2. **Given** `type: cel` with OPA settings or `type: opa` with CEL settings, **When** the broker starts, **Then** startup still fails, as it does today.
3. **Given** an unsupported type such as `opa+cel` or `CEL+OPA`, **When** the broker starts, **Then** startup fails and the message lists `cel`, `opa` and `cel+opa`.
4. **Given** `type: cel+opa` and an OPA engine that has not admitted a policy, **When** the broker starts, **Then** readiness stays unavailable until admission, or startup fails after the existing startup timeout.
5. **Given** existing valid `cel` and `opa` configurations, **When** the broker starts without configuration changes, **Then** behavior is unchanged and `cel` stays the default for token exchange.

Each numbered scenario maps 1:1 to one E2E scenario in `tests/e2e/`. A scenario that names both
policy points or several variants checks each of them.

### Edge Cases

- **Unregistered resource**: The CEL stage runs before the broker resolves the resource, as with `cel`. A caller that CEL rejects gets the policy denial. A caller that CEL allows gets `invalid_target` before the OPA stage, as with `opa`.
- **Held failures**: An agent, grant or coverage failure after service resolution stays hidden until the OPA stage allows, as with `opa`.
- **Failure before the policy**: A failed credential check, identity extraction or subject classification ends the request before either stage.
- **Agent subjects**: At token exchange, both stages apply to an agent subject. A denial uses the existing agent-subject response of the engine that denied.
- **Trivial CEL expression**: `expression: "true"` is valid and must be written explicitly. An empty expression is never treated as `true`.
- **Timeouts**: Each stage has its own timeout. The longest policy time is the sum of both. Zero selects the default of the stage and never disables the timeout.
- **Policy update during a request**: One request uses one admitted OPA revision. The CEL expression changes only with a restart.
- **OPA revision unavailable at impersonation**: If any rule needs the OPA engine and no revision is admitted, the request fails before the first rule, as with `opa` today. The CEL stage does not change this.
- **Different meaning of a stage result**: The OPA stage cannot turn a CEL rejection into an allow. An operator who needs "either engine allows" at impersonation uses two rules.
- **Several impersonation rules without a match**: The one audit record describes one rule, selected as today: the first rule whose failure has the returned error code. If CEL rejects rule 1 and OPA denies rule 2, the record names rule 1 and `cel`, without a policy revision.
- **Approval consume**: This operation has no caller policy today and gets none.

## Concrete Example Journeys *(mandatory)*

**Shared cast**: Alice is `alice@example.com`. The gateway has the assertion subject
`system:serviceaccount:gateway:agentgateway`. Agent `550e8400-e29b-41d4-a716-446655440000` has the
canonical ID `inventory-assistant`, the external ID `inventory-agent` and the label
`application: inventory-api`. Service `880e8400-e29b-41d4-a716-446655440010` has the canonical ID
`company-platform`, the label `environment: production` and the resource
`https://mcp.platform.example.com/`. Alice has a valid grant that covers the service and a usable
provider session. All tokens are synthetic markers. This feature has no user interface, so
wireframes do not apply.

### Journey 1 — Migrate the token-exchange policy in three steps (User Story 1, Scenarios 1–5; User Story 5, Scenario 5)

**Step 1 — Before the migration: CEL only.** Only the authorization block is shown.

```yaml
token_exchange:
  authorization:
    type: cel
    cel:
      expression: 'client_assertion.sub == "system:serviceaccount:gateway:agentgateway"'
```

**Step 2 — The operator adds OPA and keeps the expression.**

```yaml
token_exchange:
  authorization:
    type: cel+opa          # both stages must allow
    cel:                   # stage 1: unchanged from step 1
      expression: 'client_assertion.sub == "system:serviceaccount:gateway:agentgateway"'
    opa:                   # stage 2: runs only if stage 1 allows
      policy:
        config_file: /etc/aib/opa/token-exchange-bootstrap.yaml
      package: aib.broker.token_exchange
      decision: result
```

The first bundle always allows (`default result := {"action": "allow"}`), so access does not change
(Scenario 1.5). The operator then publishes the governance rule. The policy does not repeat the
gateway check, because the CEL stage already enforces it:

```rego
package aib.broker.token_exchange

import rego.v1

default result := {"action": "deny"}

# Approval requests have no service or agent; the CEL stage already checked the gateway.
result := {"action": "allow"} if input.type == "tool_approval"

result := {"action": "allow"} if {
    input.type == "token_exchange"
    application := input.context.agent.labels.application
    data.cmdb.applications[application].status == "approved"
}
```

**Step 3 — The gateway exchanges Alice's token** while the governance data marks `inventory-api` as `approved`:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&resource=https%3A%2F%2Fmcp.platform.example.com%2F
&subject_token=SYNTHETIC_SUBJECT_JWT
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=SYNTHETIC_CLIENT_ASSERTION
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_OPAQUE_PROVIDER_TOKEN","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}
```

Line breaks in the form body are for display only.

**Step 4 — Another workload tries the same exchange.** Its assertion is valid, but its subject is
`system:serviceaccount:sandbox:test-client`. The CEL stage rejects it. OPA is not evaluated:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"token exchange is not authorized"}
```

**Step 5 — Governance blocks the application.** A new bundle sets `inventory-api` to `blocked`. The
gateway repeats step 3. The CEL stage allows and the OPA stage denies. The response is the same if
Alice's grant is missing:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

**Step 6 — Governance approves the application again, but Alice has revoked her grant.** Both
stages allow, so the existing consent recovery is visible:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"User authorization is insufficient. Please re-consent.","error_uri":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000","scope":"https://broker.example.com/sessions/company-platform"}
```

**Step 7 — Optional end of the migration.** The operator adds the gateway check to the Rego policy,
changes the type to `opa` and removes the `cel` block. An operator who prefers the simple check in
CEL stays on `cel+opa` permanently.

**Observable result**: The gateway check stays active during the whole migration. OPA only adds
restrictions.

### Journey 2 — Delegation check and approvals use both stages (User Story 2, Scenarios 1–4)

**Step 1 — The gateway checks the delegation** with the configuration and approved data of Journey 1:

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer SYNTHETIC_CLIENT_ASSERTION
Content-Type: application/json

{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"SYNTHETIC_SUBJECT_JWT"},"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},"resource":{"type":"protected_resource","id":"https://mcp.platform.example.com/"}}
```

Both stages allow, so the broker returns the existing permit: HTTP 200 with `"decision": true` and
the unchanged Grant Context.

**Step 2 — `test-client` sends the same request.** The CEL stage rejects it with the existing error:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{"error":"forbidden","message":"caller is not authorized for access evaluation"}
```

**Step 3 — The gateway repeats step 1 while the application is `blocked`.** The OPA stage denies with
the existing decision:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}
```

**Step 4 — Approvals.** The gateway creates and synchronizes approvals. The CEL stage checks the
gateway subject. The OPA stage receives `input.type: "tool_approval"` and allows. `test-client`
receives this response from the CEL stage, and a gateway that the OPA stage denies receives the same
one:

```http
HTTP/1.1 401 Unauthorized
Content-Type: application/json

{"error":"unauthorized","message":"client assertion not authorized"}
```

**Observable result**: All four caller-policy operations apply both stages, with response formats
that already exist.

### Journey 3 — Combine both engines in one impersonation rule (User Story 3, Scenarios 1–6; User Story 4, Scenarios 1–3)

**Cast additions**: Client `gateway-1` and actor `automation-worker` have signed credentials from
`https://identity.example.com`. Alice has delegated to the agent. The time is 2026-12-23T12:00:00Z.

**Step 1 — The operator changes the first rule from `cel` to `cel+opa`.** Roles and trusted issuers
do not change and are omitted.

```yaml
oauth2_authorization_server:
  impersonation:
    audience_prefix: https://broker.example.com/impersonate
    opa:                                   # the existing shared engine; required by cel+opa rules
      policy:
        config_file: /etc/aib/opa/impersonation-bootstrap.yaml
    rules:
      - name: governed-inventory
        authorization:
          type: cel+opa
          cel:
            expression: 'client_assertion.sub == "gateway-1" && actor_token.sub == "automation-worker"'
          opa:
            package: company.impersonation # only the governance lookup remains in Rego
            decision: result
```

**Step 2 — The client requests impersonation.**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonate%2F550e8400-e29b-41d4-a716-446655440000
&scope=read
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=SYNTHETIC_CLIENT_JWT
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=SYNTHETIC_ACTOR_JWT
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=SYNTHETIC_SUBJECT_JWT

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_BROKER_JWT","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600,"scope":"read"}
```

Relevant decoded content of `SYNTHETIC_BROKER_JWT`. The policy type does not change the token:

```json
{
  "header": {"alg": "RS256", "kid": "broker-test-key", "typ": "JWT"},
  "payload": {
    "iss": "https://broker.example.com",
    "sub": "alice@example.com",
    "iat": 1798027200,
    "exp": 1798030800,
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "act": {"iss": "https://identity.example.com", "sub": "automation-worker"},
    "scope": "read"
  }
}
```

**Step 3 — A stage denies.** If the actor is `other-worker`, the CEL predicate is false and OPA is not
evaluated for this rule. If governance marks `inventory-agent` as unapproved, OPA denies. In both
cases the broker tries the next rule. Without a matching rule, the client receives:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"token exchange is not authorized"}
```

**Step 4 — A stage fails.** The CEL predicate allows, but the OPA decision is undefined. The broker
stops and does not try later rules:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"server_error","error_description":"internal server error during token exchange"}
```

**Step 5 — The operator reads the audit records.** Relevant fields only:

| Request | `outcome` | `authorization_engine` | `policy_admission_id` |
| --- | --- | --- | --- |
| Step 2, both stages allow | `success` | `opa` | present |
| Step 3, actor `other-worker` | `access_denied` | `cel` | absent |
| Step 3, unapproved agent | `access_denied` | `opa` | present |
| Step 4, undefined decision | `server_error` | `opa` | present |

**Step 6 — The operator makes an unsafe change.** The operator sets `verification: none` for the
subject role and keeps the CEL predicate of step 1. The predicate does not reference
`subject_token`, so the broker does not start. The error names `governed-inventory` and the missing
reference, as for a `cel` rule.

**Observable result**: The rule matches only if both stages allow. The audit record shows which
stage decided.

### Journey 4 — Correct an incomplete configuration (User Story 5, Scenarios 1–4)

**Step 1 — The operator selects `cel+opa` but forgets the OPA policy source.**

```yaml
token_exchange:
  authorization:
    type: cel+opa
    cel:
      expression: 'client_assertion.sub == "system:serviceaccount:gateway:agentgateway"'
```

The broker exits before it serves requests. The error names `token_exchange.authorization.opa.policy`.

**Step 2 — The operator adds the policy source but writes `type: opa+cel`.** The broker exits. The error names
`token_exchange.authorization.type` and lists `cel`, `opa` and `cel+opa`.

**Step 3 — The operator corrects the type.** `GET /ready` reports `starting` until the engine admits
the first policy, and then succeeds.

**Observable result**: The broker never serves requests with only one of the two configured stages.

## Requirements *(mandatory)*

### Functional Requirements

**Combined decision**

- **FR-001**: Operators MUST be able to select `cel+opa` at each policy point that accepts both `cel` and `opa`: the token-exchange caller policy and each impersonation rule. `cel` and `opa` MUST keep their current behavior, and the token-exchange default MUST stay `cel`.
- **FR-002**: With `cel+opa`, the system MUST evaluate the CEL stage first and MUST evaluate the OPA stage only if the CEL stage allows. The policy MUST allow only if both stages allow.
- **FR-003**: A CEL rejection or CEL fault MUST be final for the policy: the system MUST NOT evaluate the OPA stage. An OPA denial or OPA fault MUST be final for the policy: the system MUST NOT use the CEL result as a fallback.
- **FR-004**: Each stage MUST use the input, the evaluation limits and the failure classification that its engine has when it is selected alone. The OPA input MUST NOT change, and MUST NOT contain the CEL result, because an OPA evaluation already implies that CEL allowed.

**Token-exchange caller policy**

- **FR-005**: The combined policy MUST apply to third-party token exchange, the AuthZEN delegation check, approval create and approval sync. Approval consume MUST stay without a caller policy.
- **FR-006**: For exchange and delegation check, the CEL stage MUST run at the point where `cel` runs today, before resource resolution. The OPA stage MUST run at the point where `opa` runs today, after the service is resolved and delegation resolution is attempted, with the same rule that hides held failures unless OPA allows.
- **FR-007**: Each stage MUST keep the external response of its engine. At exchange, a CEL rejection and an OPA denial are the existing `403 access_denied` responses. At the delegation check, a CEL rejection is the existing `403 forbidden` error, an OPA denial is the existing HTTP 200 `client_policy_denied` decision, and an OPA fault is the existing `503`. At the approval endpoints, a denial of either stage is the existing `401`, and a fault of either stage is the existing `503`. A CEL fault at exchange or delegation check is the existing `500 server_error`. No new response format or error code is added.
- **FR-008**: Agent subjects MUST pass both stages. A denial MUST use the existing agent-subject response of the engine that denied.

**Impersonation rules**

- **FR-009**: For a `cel+opa` rule, a CEL result of false or an OPA denial MUST mean that the rule does not match, so the system continues with the next rule. A fault in either stage MUST end the request, as it does today for each engine.
- **FR-010**: The startup checks and runtime bindings that protect caller-asserted values in `cel` rules MUST apply unchanged to the CEL predicate of a `cel+opa` rule: the required reference to an unsigned subject token, the required reference to the token of each role without an audience, the email binding, and the `sub` binding for agent classification. The relaxation for `opa` rules MUST NOT apply.
- **FR-011**: `cel+opa` rules MUST use the shared impersonation OPA engine. Every rule with an OPA stage (`opa` or `cel+opa`) MUST count for its required configuration, policy admission and readiness. All OPA stages of one request MUST use the same admitted revision.

**Operation**

- **FR-012**: At startup, the system MUST reject `cel+opa` without a nonempty CEL expression or without the OPA configuration that `opa` requires at that policy point. It MUST NOT supply a default CEL expression. The error MUST name the setting and MUST NOT contain policy content.
- **FR-013**: The system MUST continue to reject OPA settings with `cel`, CEL settings with `opa`, and every other type value. The type is case-sensitive, and `opa+cel` is not an alias.
- **FR-014**: OPA engine startup, admission, readiness and updates MUST behave for `cel+opa` as they do for `opa`.
- **FR-015**: Each audit record that names the authorization engine today MUST name the last engine that was evaluated: `opa` if the request reached the OPA stage, otherwise `cel`. This includes a request that CEL allowed but that ended before the OPA stage, for example with `invalid_target`. For impersonation, the engine and the policy revision MUST be those of the rule that the record names, not of another rule that the request tried; the selection of that rule MUST NOT change. The record MUST identify a policy revision only if the OPA stage read one; otherwise the revision attributes are absent or empty, as today. For a malformed query string that is found while the OPA input is built, the engine is `opa`; an impersonation record identifies the revision of the request, and a token-exchange record identifies none.
- **FR-016**: User documentation MUST describe the type, the evaluation order, the responses of each stage, the migration from `cel` through `cel+opa` to `opa`, and permanent use with simple checks in CEL. It MUST state that migration from `opa` to `cel+opa` on an impersonation rule adds the CEL startup checks of FR-010.

### Domain Model *(document before API or database design)*

```mermaid
flowchart TD
    A["Validated request"] --> B["CEL stage"]
    B -->|"rejects or fails"| C["Stop: CEL outcome, OPA not evaluated"]
    B -->|"allows"| D["OPA stage"]
    D -->|"denies or fails"| E["Stop: OPA outcome, no CEL fallback"]
    D -->|"allows"| F["Policy allows: remaining checks continue"]
```

**Value objects**:

- **Combined Policy**: The authorization of one policy point with type `cel+opa`. It consists of one CEL stage and one OPA stage in a fixed order. Invariant: both stages are configured.
- **Policy Point**: A place where `authorization.type` selects the authorization: the caller policy of token exchange, or one impersonation rule.
- **Policy Stage**: The evaluation of one engine at a policy point. Its result is allow, deny or fault. A `cel` or `opa` policy has one stage; a Combined Policy has a CEL stage and then an OPA stage.

**Existing terms that change**: *Rule Authorization Type* gains the value `cel+opa`. *Impersonation
Rule* no longer has "exactly one" of a CEL predicate and an OPA decision; it has one authorization
of one of three types.

No entity, aggregate, persisted data or domain event is added. The terms are added to the
`ARCHITECTURE.md` glossary.

### Configuration Requirements *(document before implementation)*

No setting is added. One value is added to two existing settings:

| Setting | Values | Required with `cel+opa` |
| --- | --- | --- |
| `token_exchange.authorization.type` | `cel` (default), `opa`, `cel+opa` | `cel.expression` and exactly one of `opa.policy.config_file` and `opa.policy.path` |
| `oauth2_authorization_server.impersonation.rules[].authorization.type` | `cel`, `opa`, `cel+opa` | `cel.expression` on the rule and the shared engine `impersonation.opa`; `opa.package` and `opa.decision` keep their defaults |

- **CFG-001**: All other settings below `cel` and `opa` MUST keep their names, defaults and ranges.
- **CFG-002**: `cel+opa` MUST work through each configuration source that supports the setting today.
- **CFG-003**: The Helm chart MUST accept `cel+opa` at both policy points and render both blocks. It MUST NOT add its default CEL expression `"true"` for `cel+opa`.
- **CFG-004**: `examples/config/` MUST contain a `cel+opa` example for each policy point, referenced in its README.

### API Requirements

- **API-001**: No endpoint, request format, response format or error code is added or changed.
- **API-002**: Descriptions in `api/enduser/openapi.yaml` and `docs/api/` that state behavior by policy type MUST include `cel+opa`.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Neither stage can widen the access that the other stage permits. An allow of both stages MUST NOT replace credential validation, delegation, coverage, session or subject-category checks.
- **SR-002**: A caller that the CEL stage rejects MUST NOT learn from the response whether a resource, agent or grant exists. A caller that the OPA stage denies MUST NOT learn agent or grant state from the response.
- **SR-003**: Audit records and other telemetry MUST NOT contain claims, policy input, the CEL expression or policy content. Existing redaction applies.
- **SR-004**: The feature MUST NOT extend the unsigned-subject exception of Constitution Principle I. The CEL predicate controls of that principle apply to `cel+opa` rules (FR-010).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An operator can add OPA to an existing CEL policy by changing one value and adding one configuration block, with zero edits to existing CEL expressions.
- **SC-002**: With an OPA policy that always allows, 100% of the access outcomes in the existing CEL acceptance journeys are unchanged after the switch to `cel+opa`.
- **SC-003**: Across all combinations of allow, deny and fault for the two stages, access is granted in exactly one combination: both allow.
- **SC-004**: 100% of requests that the CEL stage stops cause zero OPA decisions.
- **SC-005**: For every request that a policy stage denied or failed, an operator can identify the responsible engine from one audit record. A request that ends before any stage runs names no engine. For an impersonation request that tries several rules, this applies to the rule that the record names.
- **SC-006**: 100% of incomplete or contradictory configurations stop startup before the broker serves a request.
- **SC-007**: All existing acceptance journeys for `cel` and `opa` pass without changed expectations.

## Assumptions

- **Both must allow**: "Runs CEL first, then the OPA engine" means a logical AND. This is the only reading that keeps the existing CEL rules in force. An OR mode and a configurable order are out of scope.
- **OPA enforces**: The OPA stage is not a shadow or dry-run mode. An operator starts safely with a policy that always allows. A mode that only reports OPA denials can be a separate feature.
- **Stage-specific responses**: A caller can see from the existing responses which stage denied. The spec keeps this difference so that CEL callers see no change during migration. As a result, a gateway that uses the delegation check continues to treat a CEL rejection as it does today with `cel`; only an OPA denial gives the terminal policy denial.
- **CEL-only expressions**: Claim extraction, agent-subject detection and token claims have no engine choice, so they are out of scope.
- **ExtProc**: The standalone ExtProc service supports only OPA for its local policy, so it is out of scope.
- **Dependency**: The work depends on `speckit/issue-458`, which adds OPA to the token-exchange caller policy and is not merged into `main` at the time of writing. This feature merges after it.
- **Decision record**: `20261121-061324-opa-impersonation-authorization` and `20261211-131810-opa-token-exchange-authorization` permit exactly one engine per policy point. Planning must add an ADR that supersedes both in that part only.
- **No constitution change**: Principle I applies its predicate controls to "rules authorized by a CEL predicate", which includes `cel+opa` rules under FR-010.
