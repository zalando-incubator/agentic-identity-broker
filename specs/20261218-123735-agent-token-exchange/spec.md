# Feature Specification: Token exchange for agent-subject tokens

**Feature Branch**: `feat/473-agent-token-exchange`

**Created**: 2026-12-18

**Status**: Draft

**Input**: Issue [#473](https://github.com/zalando-incubator/agentic-identity-broker/issues/473) — "feat: machine branch in token exchange for agent-subject tokens". Step 3 of the design in [#478](https://github.com/zalando-incubator/agentic-identity-broker/issues/478), whose decisions are settled. It builds on the merged step 1 (#471, ADR `20261125-154231-service-accounts-stored-jwt`) and step 2 (#472, ADR `20261211-130600-agent-self-grants-and-service-account-links`). Where the merged step-2 contract differs from the wording of #473 or #478, the merged contract wins; each such place is marked **(merged contract)**. Issues #473 and #478 say "machine branch" and "machine session"; this specification says "agent-subject branch" and "Service Account Session" for the same things.

## Clarifications

### Session 2026-12-18

Every answer below comes from #478, #473 or a merged contract. The source is named with the answer.

- Q: Does the runtime ceiling check compare the raw scopes of the granted capabilities, or the effective scopes after the agent's own scope cap? → A: The effective scopes for the requested service, as resolved for a user grant, including the agent's cap. **(merged contract)** Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 6 and Consequences ("Runtime scope coverage still uses `servicescope.Cover`, including agent caps, not the uncapped write-time projection"). #478 says "the scopes its granted capabilities need there"; the merged rule is narrower and wins.
- Q: What makes an agent grant stale, and is a stale grant trimmed or denied? → A: A grant is stale when it names a permission set the agent no longer declares, names a capability that is no longer an effective capability of the agent's entry, misses a permission set that is now mandatory, or misses a capability that is now mandatory in a granted set. A stale grant is denied as a whole until an administrator rewrites it. The broker never trims a stale entry, never fills in a newly mandatory capability and never adds access from the current declaration. Source: #473 requirement 3; #478 "Agent grants mirror user consent"; **(merged contract)** ADR `20261211-130600-agent-self-grants-and-service-account-links` Consequences.
- Q: Is the account link and ceiling check made for the requested service only, or for every service the grant touches? → A: For the requested service only. A missing link or an exceeded ceiling at one service denies requests for that service. Staleness is a property of the whole grant and denies every request. Source: #473 requirement 2 ("finds the agent's service-account link for the service … and runs the ceiling check").
- Q: Which grant identity do gateway permits and gateway result reuse bind to for an agent? → A: The grant revision, the pair of grant ID and version. **(merged contract)** Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 7, which supersedes `048-authzen-delegation-pip` §10 for agent subjects. #473 says permit-bound reuse "works unchanged with principal = agent UUID"; the identity checks do stay, but the revision that is compared changes for agents.
- Q: Does the delegation check look at the service account's credential or status? → A: No. It stops after the ceiling check. An account whose stored JWT has expired is permitted by the check and refused by the exchange. Source: #473 requirement 4; #478 "The exchange decision".
- Q: What does a denial for an agent carry instead of a consent link? → A: Nothing. The exchange answers `access_denied` without `error_uri` and without `scope`. The delegation check answers `decision: false` with `reason_admin.code` and no `reason_user.consent_url`. Source: #473 requirements 1 and 4; #478 "The exchange decision".
- Q: Does a human request change? → A: No. A request that is not detected as an agent subject takes today's path unchanged, uses human-kind grants and sessions only, and never uses a service account. The only addition is the value `human` for `subject_category`. Source: #478 "What already exists" and worked case 6; ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 2.
- Q: Can an agent ever get a human approval? → A: No. Approval endpoints keep rejecting agent-subject tokens. Source: #478 "Decided or deferred" (2026-11-12); ADR `045-agent-subject-impersonation` decision 6a, which this feature keeps.
- Q: What lifetime does the exchange report for a stored JWT? → A: The remaining time until the `exp` the JWT states. When the JWT states none, the lifetime is unknown and `expires_in` is omitted. Source: #473 requirement 6; existing `TokenExchangeResponse.expires_in` contract.
- Q: When does a credential rotation, a changed link or a lowered ceiling take effect? → A: On the next exchange that reaches the broker. A gateway that still caches an earlier exchange result keeps it for the lifetime its token cache allows (ADR `012-extproc-in-memory-token-cache`). Source: #473 requirement 8 ("Rotation takes effect on the next exchange").
- Q: Which member name tells the gateway policy whether the subject is a human or an agent? → A: `subject_category`, with the values `human` and `agent`. Source: #473 requirement 10; #458 and #713 use the same name.
- Q: Is an expired agent grant handled like a missing one? → A: It is denied, with its own reason code and no consent link. **(merged contract)** Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` Consequences ("with expiry … satisfied"); #473 does not mention expiry.
- Q: Does the audit record of an agent request carry the agent UUID as a principal? → A: No. It carries `agent_id` and `subject_category`; no principal-keyed attribute holds the agent UUID, so the record is never attributed to a human with the same text. **(merged contract)** Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` decisions 2 and 9.
- Q: Which error does the exchange return when the linked account is not ready or the ceiling is exceeded? → A: A denial, `access_denied`, whose description names the condition so that an administrator knows to look at the service account; the audit record names the account. It is not a server error and not a re-authentication request. Source: #478 "The exchange decision" ("yields a denial that points administrators to the service account").
- Q: Does the broker keep a service-account session for a stored JWT, although the token never changes? → A: Yes. The exchange always goes through the service-account session of (agent, service), and proactive refresh leaves a stored-JWT session alone. Source: #473 requirements 5 and 10.
- Q: When is a service-account session's grant or link "gone" for the session sweep? → A: When the agent has no agent grant, when the grant has expired, or when the agent no longer links the account the session came from. A stale grant is repairable and does not remove the session; the session is not served meanwhile, because every exchange checks the grant first. Source: #473 requirement 10 ("drops machine sessions whose grant or link is gone"); counting an expired grant as gone is this spec's reading of that sentence.
- Q: Does a deleted agent grant remove the agent's service-account sessions at once? → A: No. Deleting the grant changes no session, as in step 2. The next exchange is denied because the grant is checked first, and the sweep removes the session. **(merged contract)** Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 3; #473 requirement 10.

### Maintainer answers 2026-12-18

The design does not decide these two points. The maintainer accepted the recommended answer for each in the specification session on 2026-12-18.

- Q: Where does `subject_category` come from on a header-only request when the gateway's grant context is disabled, given that the gateway evaluates its policy before the exchange there? → A: Nowhere: the member is absent from the policy input in that one case, as `granted_permission_sets` is unavailable there today. The gateway never defaults it, and the documentation tells policy authors to treat an absent value as unknown. The ordering of ADR `028-opa-extproc-authorization` does not change. Rejected alternative: exchange before policy on that path.
- Q: What does the gateway return to the agent when the broker denies the agent-subject path? → A: `403 access_denied` with the broker's reason in both gateway modes, with no consent link and no re-authentication challenge. Today's `500 token_exchange_failed` for a broker `access_denied` without `error_uri` no longer applies to agent-subject denials. Rejected alternative: keep today's mapping.
- Q: Does an agent-subject permit or exchange response carry the agent UUID as the principal? → A: No. The agent is named by `agent_id` (exchange) and `agent.id` (permit) with `subject_category: agent`; `principal` and `subject` are omitted. A gateway from the previous release then rejects an agent permit as invalid, and its approval gate denies for lack of a principal. #473 says "principal = agent UUID"; this answer replaces it. Rejected alternative: the agent UUID in `principal` and `subject.id`, which an older gateway would read as a human with the same text.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario maps 1:1 to one E2E test in `tests/e2e/` (gateway scenarios in `tests/e2e/extproc/`). "Self token" means a broker token whose subject is the agent itself. "The check" means the gateway's delegation check, `POST /access/v1/evaluation`.

### User Story 1 - An agent reaches a company-built MCP as itself (Priority: P1)

An agent that holds a self token calls a company-built MCP through the gateway. The broker hands the gateway the token that the company's own issuer signed for that agent and that an administrator registered as the agent's service account.

**Why this priority**: This is the first step of #478 that gives an agent any third-party access. Every other story protects or operates this path.

**Independent Test**: Give an agent a grant and a link to a ready stored-JWT account, obtain a self token, exchange it for the MCP's resource and compare the returned token with the stored one.

**Acceptance Scenarios**:

1. **Given** an agent with an agent grant that covers a service and a link to a ready stored-JWT account of that service whose ceiling covers the granted access, **When** the agent's self token from `client_credentials` is exchanged for a protected resource of that service, **Then** the response carries the account's stored JWT unchanged as the access token, a lifetime equal to the time left until the JWT's `exp`, the agent UUID as `agent_id`, no `principal`, `subject_category: agent` and the granted permission sets.
2. **Given** the same setup and an impersonation rule that lets a workload identity act as the agent, **When** the self token obtained through agent-subject impersonation is exchanged, **Then** the result equals scenario 1, and the audit record names the agent and the service account without any credential.
3. **Given** two agents linked to two different accounts on one service, each with its own grant, **When** each agent's self token is exchanged for the same resource, **Then** each receives the stored JWT of its own account and never the other's.
4. **Given** a human with a user grant for the agent and a session at the service, and the agent's own grant and link, **When** the human's token for that agent is exchanged, **Then** the human receives the token of the human's own session, `subject_category` is `human`, and no service account is read.
5. **Given** an agent whose granted access is `read` and whose linked account has the ceiling `read` and `write`, **When** the self token is exchanged, **Then** the agent receives the whole stored JWT and the audit record lists `write` as access handed out beyond the grant.
6. **Given** a linked account whose stored JWT states no `exp`, **When** the self token is exchanged, **Then** the stored JWT is returned and the response states no lifetime.

---

### User Story 2 - An agent without valid delegation is refused, with nobody asked to consent (Priority: P1)

An administrator can rely on the broker to refuse an agent whose grant, link or ceiling does not cover the request at the moment of the request, however the configuration got there. The refusal never offers a consent link, because nobody can consent for a machine.

**Why this priority**: Step 2 deliberately lets administrators tighten configuration under a saved grant. This story is the control that makes that safe.

**Independent Test**: Start from a working agent, apply one change at a time (delete the grant, lower the ceiling, remove the link, change the declaration), and observe that the exchange and the check both refuse without a consent link.

**Acceptance Scenarios**:

1. **Given** an agent with a link but no agent grant, **When** its self token is exchanged and when the check is asked, **Then** the exchange answers `access_denied` without `error_uri`, and the check answers `decision: false` with a reason code for a missing grant and no consent URL.
2. **Given** an agent whose granted capability was widened after the grant was written so that its effective access exceeds the linked account's ceiling, **When** its self token is exchanged and when the check is asked, **Then** both refuse with the ceiling reason and no consent link.
3. **Given** a working agent, **When** an administrator lowers the linked account's ceiling below the granted access and the self token is exchanged again, **Then** the lowering is accepted, the exchange and the check refuse with the ceiling reason, and no token is returned even though one was returned before.
4. **Given** an agent whose grant covers two services and who links an account for only one, **When** its self token is exchanged for the unlinked service, **Then** the exchange and the check refuse with the missing-link reason, no other account of that service is used even when it is the only one, and the linked service still works.
5. **Given** a working agent, **When** the agent's declaration drops a capability that the grant names and the self token is exchanged for any service, **Then** the exchange and the check refuse with the stale-grant reason and no consent link.
6. **Given** a working agent, **When** the agent's declaration gains a mandatory capability that the grant does not hold and the self token is exchanged, **Then** the exchange and the check refuse with the stale-grant reason.
7. **Given** an agent refused for a stale grant, **When** an administrator rewrites the grant against the current declaration, **Then** the next exchange and the next check succeed.
8. **Given** an agent grant whose `valid_until` has passed, **When** the self token is exchanged and when the check is asked, **Then** both refuse with the expired-grant reason and no consent link.

---

### User Story 3 - The gateway decides for agents as it does for users (Priority: P1)

A gateway operator writes one policy for humans and agents. The policy sees which capabilities were granted, as for users, and additionally whether the subject is a human or an agent. The gateway's delegation check and the exchange always agree.

**Why this priority**: The gateway's tool-level authorization is what tells MCPs apart and what enforces the finer line when a stored token cannot be narrowed.

**Independent Test**: Run the gateway with grant context enabled and with it disabled, send a tool call with an agent's self token and with a human's token, and inspect the policy decision and the forwarded credential.

**Acceptance Scenarios**:

1. **Given** a gateway with grant context enabled and a policy that allows a tool only for an agent subject holding a named capability, **When** an agent with that capability calls the tool with its self token, **Then** the policy input holds `subject_category: agent`, the agent UUID as `agent.id`, no `principal` and the granted capabilities, the call is forwarded with the stored JWT of the agent's account, and a call to a tool whose capability the agent lacks is refused by policy.
2. **Given** a gateway with grant context disabled and a policy on `subject_category` and the granted permission sets, **When** the same agent makes a body-bearing tool call, **Then** the policy input holds `subject_category: agent` and the granted permission sets from the exchange response, and the call is forwarded with the stored JWT; on a header-only request in this mode the policy input holds no `subject_category`.
3. **Given** an agent without a grant, **When** it calls a tool through the gateway with grant context enabled and with it disabled, **Then** in both modes the agent receives `403 access_denied` without a consent link or re-authentication challenge, and nothing is forwarded.
4. **Given** a human with a user grant and a session, **When** the human's token is used through the gateway in both modes, **Then** the policy input holds `subject_category: human`, every other member is as before, and the human's session token is forwarded.
5. **Given** an agent with a valid grant and link whose account's stored JWT has expired, **When** the agent calls a tool with grant context enabled, **Then** the check permits, the exchange refuses, nothing is forwarded and the agent receives a refusal.
6. **Given** a gateway with grant context enabled that has forwarded a call for an agent, **When** an administrator rewrites the agent's grant and the agent calls again after the permit's freshness has lapsed, **Then** the gateway does not reuse the exchange result bound to the earlier grant revision.
7. **Given** a gateway policy that requires human approval for a tool, **When** an agent with a valid grant calls that tool, **Then** the call is refused, no approval is created, and no token is forwarded.

---

### User Story 4 - Rotation, relinking and expiry take effect without leaving old tokens in use (Priority: P2)

An administrator rotates an account's stored JWT, points an agent at another account, or lets a stored JWT expire. The broker never serves a token that came from an earlier credential or from an account the agent no longer links, and never hands out an expired stored JWT.

**Why this priority**: The path works without it on day one, but a cached token that survives a rotation or a relink would defeat the administrator's control over blast radius.

**Independent Test**: Exchange once, change the account or the link, exchange again and compare the tokens; then let the stored JWT expire and exchange once more.

**Acceptance Scenarios**:

1. **Given** an agent that has exchanged its self token once, **When** an administrator replaces the account's stored JWT and the self token is exchanged again, **Then** the new JWT is returned and the earlier one is never returned again.
2. **Given** an agent that has exchanged its self token once, **When** an administrator links the agent to another account of the same service whose ceiling covers the grant and the self token is exchanged again, **Then** the other account's JWT is returned.
3. **Given** an agent that has exchanged its self token once, **When** the stored JWT's `exp` passes and the self token is exchanged again, **Then** the account's status is `failed`, the exchange refuses, the expired JWT is not returned, and after an administrator replaces the JWT the next exchange returns the new one.
4. **Given** service-account sessions for one agent whose grant was deleted, one agent whose link was removed and one agent that is unchanged, plus a human session that is due for refresh, **When** the operator runs the session sweep, **Then** the first two service-account sessions are removed, the unchanged stored-JWT session is left as it is, and the human session is refreshed as before.

---

### User Story 5 - The protections around agent tokens stay in place (Priority: P1)

A security reviewer can confirm that opening the agent-subject path removed exactly one rejection and nothing else: detection still fails closed, approvals still refuse agents, and a human and an agent whose identifiers have the same text never borrow each other's state.

**Why this priority**: The feature reverses a recent security decision. The parts of that decision that are kept need their own evidence.

**Independent Test**: Exercise approval endpoints with an agent's self token, break the detector, replace the detector with one that no longer matches, and set up a human whose principal text equals an agent UUID.

**Acceptance Scenarios**:

1. **Given** an agent with a valid grant and link, **When** its self token is presented to the approval endpoints, **Then** each answers `403` and no approval is read or written.
2. **Given** an agent-subject detector that fails to evaluate, **When** a self token is exchanged and when the check is asked, **Then** the exchange answers `server_error`, the check answers `500` and never a decision, and no grant, session or service account is read.
3. **Given** a configured detector that no longer matches broker self tokens, and an agent with a valid grant and link, **When** the self token is exchanged, **Then** the request takes the human path, the agent grant and the service account are not used, and the answer is today's human answer.
4. **Given** a human whose principal text equals an agent's UUID, with a human grant and a session at the service, and that agent with its own grant and link, **When** the agent's self token and the human's token are each exchanged, **Then** the agent receives its account's stored JWT, the human receives the human's session token, and neither request reads the other's grant or session.

### Edge Cases

- A request names a resource of a service that the agent's grant does not cover at all. The existing coverage reasons apply (`grant_service_omitted` and its siblings), without a consent URL.
- The linked account has a kind that this release cannot mint from. The request is refused with its own reason, as the grant write is refused in step 2. No empty or default result counts as success.
- The agent's effective scopes for a scope-less service are empty. The ceiling check passes vacuously, but a link is still required.
- Two requests for the same agent and service arrive at once with no service-account session. One token is obtained; both get the same result.
- The grant is rewritten between the check and the exchange. Each reads the grant once; the gateway's revision binding refuses to forward a result that belongs to a different revision than the permit.
- The account's ceiling is changed without a credential change, and still covers the grant. The request succeeds; whether the existing service-account session is reused is not observable for a stored JWT, because the token is the same.
- The agent's grant is rewritten with different access while a service-account session exists. The session was obtained for other access, so it is replaced.
- The agent is deleted. Its grant, links and service-account sessions go with it (step 2 schema), and its self tokens no longer resolve an agent.
- The account is rotated while an exchange for it is in flight. The exchange returns either the earlier or the new JWT; the next exchange returns the new one.
- A stored JWT that never expires is rotated. The earlier JWT stays valid at the MCP until its issuer revokes it; the broker stops handing it out.
- A gateway that caches exchanged tokens keeps an earlier token until its own cache lifetime ends, also after a rotation, a relink or a deleted grant when grant context is disabled. With grant context enabled, a deleted or stale grant stops requests within the permit freshness of at most 60 seconds.
- A gateway older than this feature receives a denial without a consent URL. It treats the response as invalid and fails closed.
- The self token carries a service-scope request (`…/sessions/<id>`). Nothing changes: such scopes require a user authorization and stay unavailable to self tokens.
- The stored JWT's own `sub`, `iss` or scopes disagree with the agent or the ceiling. The broker does not look: what it reads from a stored JWT is for display and status only.

## Concrete Example Journeys *(mandatory)*

All names, UUIDs, times and tokens are synthetic. The exchange and evaluation shapes are the existing ones in `api/enduser/openapi.yaml`; members marked *(new)* are proposed and are formalized in the OpenAPI contract before implementation. No UI changes, so no wireframes apply. Line breaks inside form bodies are for display only.

### Shared cast and setup

All times are 2026-12-18 UTC. Administrator Morgan has configured the following through the admin API of steps 1 and 2.

| Object | UUID | Definition |
| --- | --- | --- |
| Agent `triage-bot` | `550e8400-e29b-41d4-a716-446655440000` | Confidential client; declares Platform reader as mandatory |
| Agent `planner-bot` | `550e8400-e29b-41d4-a716-446655440001` | Declares Platform reader as mandatory and Platform operator as optional |
| Service `platform` | `880e8400-e29b-41d4-a716-446655440010` | Company platform, flat scopes `read`, `write`; protected resource `https://mcp.platform.example.com/issues` |
| Account `platform-triage-bot` | `990e8400-e29b-41d4-a716-446655440020` | Kind `jwt_bearer`, format `signed_jwt`, ceiling `[read]`, version 1 |
| Account `platform-planner-bot` | `990e8400-e29b-41d4-a716-446655440021` | Kind `jwt_bearer`, format `signed_jwt`, ceiling `[read, write]` |
| Permission set `platform-reader` | `770e8400-e29b-41d4-a716-446655440001` | Capability `platform-read` (`660e8400-e29b-41d4-a716-446655440001`, scopes `[read]`), mandatory |
| Permission set `platform-operator` | `770e8400-e29b-41d4-a716-446655440002` | Capabilities `platform-read` and `platform-write` (`660e8400-e29b-41d4-a716-446655440002`, scopes `[write]`) |
| Agent grant of `triage-bot` | `aa0e8400-e29b-41d4-a716-446655440030`, version 1 | Platform reader with `platform-read`; no expiry |
| Agent grant of `planner-bot` | `aa0e8400-e29b-41d4-a716-446655440031`, version 1 | Platform reader and Platform operator with both capabilities |

`triage-bot` links `platform` to `platform-triage-bot`; `planner-bot` links it to `platform-planner-bot` (`service_account_links` on each agent).

The stored JWT of `platform-triage-bot`, signed by the company identity provider and never verified by the broker (synthetic marker `eyJ…triage-v1`):

```json
{
  "header": { "alg": "ES256", "kid": "2026-11" },
  "payload": {
    "iss": "https://idp.example.com",
    "sub": "triage-bot",
    "aud": "https://mcp.platform.example.com",
    "scope": "read",
    "exp": 1800230400
  }
}
```

`exp` is 2027-01-18T00:00:00Z. The account of `planner-bot` holds `eyJ…planner-v1` with `sub: planner-bot` and `scope: read write`.

Relevant existing configuration. This feature adds no configuration key.

```yaml
# Broker (excerpt)
server:
  enduser:
    public_url: "https://broker.example.com"   # issuer of self tokens; AuthZEN decision point
oauth2_authorization_server:
  mode: "local"                                # the broker issues self tokens
token_exchange:
  claim_extraction:
    agent_subject_expression: ""               # empty selects the default detector (sub == agent_id);
                                               # a match now enters the agent-subject path instead of a rejection
```

```yaml
# Gateway ExtProc (excerpt)
authorization:
  enabled: true            # tool-level policy is evaluated
grant_context:
  enabled: true            # true: subject_category and capabilities come from the delegation check;
                           # false: subject_category and granted_permission_sets come from the exchange response
```

Morgan deploys one gateway policy bundle for humans and agents on the issues MCP. Only the `subject_category` condition is new; the rest uses the existing input and decision contract.

```rego
package aib.extproc.authz

import rego.v1

tool_capabilities := {
	"issues.list": "platform-read",
	"issues.triage_queue": "platform-read",
	"issues.close": "platform-write",
	"issues.delete": "platform-write",
}

# The high-volume triage queue is reserved for agents. On a header-only request with grant
# context disabled, subject_category is absent, so an unknown subject never matches.
agent_only_tools := {"issues.triage_queue"}

granted(capability) if {
	some entry in input.context.granted_capabilities
	entry.canonical_id == capability
}

tool := input.mcp.tool_name if input.type == "mcp_tool_call"

allow if {
	input.type == "mcp_method"
	input.mcp.method in {"initialize", "notifications/initialized", "ping", "tools/list"}
}

allow if {
	input.type == "mcp_headers_only"
	input.attributes.request.http.method == "GET"
}

allow if {
	not tool in agent_only_tools
	tool != "issues.delete"
	granted(tool_capabilities[tool])
}

allow if {
	tool in agent_only_tools
	input.context.subject_category == "agent"
	granted(tool_capabilities[tool])
}

# Written without a category condition: the gateway's approval gate refuses agent subjects.
needs_approval if {
	tool == "issues.delete"
	granted("platform-write")
}

result := {"action": "allow"} if {
	allow
} else := {
	"action": "approval_required",
	"approval_context": {"description": "Deleting an issue needs a human's approval", "risk_level": "high"},
} if {
	needs_approval
} else := {"action": "deny", "reasons": ["the grant does not allow this tool for this subject"]}
```

Human `alex@example.com` holds a user grant for `planner-bot` with Platform operator and both capabilities, and a session at `platform` whose provider token is `eyJ…alex-session`.

### Journey 1 — triage-bot calls the issues MCP as itself (User Stories 1 and 3; Scenarios 1.1, 1.3, 3.1)

**Step 1 — 10:00:00: triage-bot obtains a self token with its own broker secret.** This is today's `client_credentials` grant, unchanged.

Decoded self token (synthetic marker `eyJ…self-triage`):

```json
{
  "header": { "alg": "ES256", "kid": "3f1c2b4a-8d7e-4f60-9a1b-2c3d4e5f6a7b" },
  "payload": {
    "iss": "https://broker.example.com",
    "sub": "550e8400-e29b-41d4-a716-446655440000",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "iat": 1797588000,
    "exp": 1797591600
  }
}
```

`sub` equals `agent_id`, so the default detector recognises an agent subject.

**Step 2 — 10:00:05: triage-bot calls a tool on the issues MCP through the gateway.** The gateway asks the broker's delegation check and exchanges the token.

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer eyJ…gateway-assertion
Content-Type: application/json

{
  "subject": { "type": "urn:ietf:params:oauth:token-type:jwt", "id": "eyJ…self-triage" },
  "action": { "name": "urn:ietf:params:oauth:grant-type:token-exchange" },
  "resource": { "type": "protected_resource", "id": "https://mcp.platform.example.com/issues" }
}

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: private, max-age=60

{
  "decision": true,
  "context": {
    "subject_category": "agent",
    "agent": { "id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "triage-bot" },
    "resource": {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "canonical_id": "platform",
      "resource_uri": "https://mcp.platform.example.com/issues",
      "scopes": ["read"]
    },
    "grant": {
      "id": "aa0e8400-e29b-41d4-a716-446655440030",
      "version": 1,
      "updated_at": "2026-12-18T09:00:00Z"
    },
    "permission_sets": [
      {
        "id": "770e8400-e29b-41d4-a716-446655440001",
        "canonical_id": "platform-reader",
        "services": [
          { "id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform", "scopes": ["read"] }
        ]
      }
    ],
    "granted_capabilities": [
      { "id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read" }
    ]
  }
}
```

`subject_category` and `grant.version` are *(new)*. There is no `subject`: the agent is `agent.id`. The check read the grant, the link and the ceiling `[read]`; it did not read the account's credential or status.

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJ…self-triage
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=eyJ…gateway-assertion
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&resource=https://mcp.platform.example.com/issues

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "eyJ…triage-v1",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 2642395,
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
  },
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "subject_category": "agent"
}
```

`access_token` is the stored JWT byte for byte. `expires_in` is the time from 10:00:05 to the JWT's `exp`. `subject_category` is *(new)*. The broker made no outbound call and signed nothing.

**Step 3 — the gateway evaluates its policy and forwards the call.** The policy input's `context` holds, among the existing members:

```json
{
  "subject_category": "agent",
  "agent": { "id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "triage-bot" },
  "granted_capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read" }
  ]
}
```

The shared bundle allows `issues.list` and the agent-only `issues.triage_queue` for `platform-read`, and refuses `issues.close`, which needs `platform-write`, with `{"action": "deny", "reasons": ["the grant does not allow this tool for this subject"]}`. The MCP receives `Authorization: Bearer eyJ…triage-v1`, validates it against its own issuer as it does for every caller, and sees `sub: triage-bot`.

**Step 4 — 10:00:20: planner-bot makes the same call.** The same two exchanges return `eyJ…planner-v1`, `granted_capabilities` with `platform-read` and `platform-write`, and `resource.scopes` `["read", "write"]`. `issues.close` is allowed for planner-bot.

**Observable result**: each agent reaches the MCP with the token its own issuer signed for it. The MCP tells the agents apart by `sub`; the gateway tells their rights apart by capability. The broker's audit record of each exchange names the agent, `subject_category: agent` and the service account, and no credential.

### Journey 2 — a workload acts as triage-bot (User Story 1; Scenario 1.2)

**Step 1 — 10:05:00: a pipeline job with a workload identity obtains a self token through impersonation.** This is today's agent-subject impersonation under ADR `045-agent-subject-impersonation`, unchanged. Decoded token (synthetic marker `eyJ…self-triage-imp`):

```json
{
  "payload": {
    "iss": "https://broker.example.com",
    "sub": "550e8400-e29b-41d4-a716-446655440000",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "act": { "iss": "https://ci.example.com", "sub": "job:platform/triage" },
    "exp": 1797591900
  }
}
```

**Step 2 — 10:05:05: the gateway exchanges it.** The request and response equal Journey 1 step 2, with `eyJ…self-triage-imp` as the subject token and `eyJ…triage-v1` as the result.

**Observable result**: the workload reaches the MCP as triage-bot with triage-bot's account. The stored JWT is unchanged, so the MCP does not see the workload; the broker's audit trail does.

### Journey 3 — refusals with no consent link, and repair (User Story 2; Scenarios 2.1, 2.3, 2.4, 2.5, 2.7)

**Step 1 — 11:00:00: Morgan deletes triage-bot's agent grant.** The next exchange and the next check:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange&subject_token=eyJ…self-triage&...
&resource=https://mcp.platform.example.com/issues

HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{
  "error": "access_denied",
  "error_description": "the agent holds no grant for its own use",
  "subject_category": "agent"
}
```

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer eyJ…gateway-assertion
Content-Type: application/json

{ "subject": { "type": "urn:ietf:params:oauth:token-type:jwt", "id": "eyJ…self-triage" }, "action": { ... }, "resource": { ... } }

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "decision": false,
  "context": {
    "subject_category": "agent",
    "reason_admin": { "code": "grant_missing" }
  }
}
```

There is no `error_uri`, no `scope` and no `reason_user`; the error body states `subject_category: agent` *(new)*, which the gateway uses to answer `403`. A human in the same position still receives the consent link, as today.

**Step 2 — 11:05:00: Morgan writes the grant again (new grant `bb0e8400-e29b-41d4-a716-446655440032`, version 1).** Requests succeed as in Journey 1.

**Step 3 — 11:10:00: planner-bot's access outgrows its ceiling.** Morgan lowers the ceiling of `platform-planner-bot` to `[read]`. The admin API accepts it. planner-bot's next exchange answers `403 access_denied` with `error_description` "the granted access exceeds the ceiling of the linked service account"; the check answers `decision: false` with `reason_admin.code: account_ceiling_exceeded` *(new)*. Morgan restores the ceiling, and requests succeed again.

**Step 4 — 11:20:00: Morgan creates the capability `wiki-read` on a second service, `wiki`, adds it to Platform reader as optional, and rewrites triage-bot's grant to hold it.** The grant write is accepted without a link for `wiki`, because a write needs a link only for the services of a mandatory granted capability **(merged contract)**. An exchange for a `wiki` resource answers `403 access_denied`; the check answers `reason_admin.code: account_link_missing` *(new)*. `wiki` has exactly one service account; it is not used. Requests for `platform` keep succeeding.

**Step 5 — 11:30:00: Morgan tightens planner-bot's declaration so that Platform operator lists only `platform-read`.** The agent update succeeds and the saved grant still names `platform-write`. Every exchange for planner-bot, for any service, answers `403 access_denied`; the check answers `reason_admin.code: grant_stale` *(new)*.

**Step 6 — 11:35:00: Morgan rewrites planner-bot's grant.** The self-grant `PUT` of step 2 validates against the current declaration and stores version 2. The next exchange returns `eyJ…planner-v1` again, and the permit carries `grant.version: 2` with `granted_capabilities` holding `platform-read` only.

**Observable result**: every refusal names a reason an administrator can act on and never asks anyone to consent. Nothing was trimmed or repaired silently.

### Journey 4 — rotation, relink and expiry (User Story 4; Scenarios 4.1–4.3; also 3.5)

**Step 1 — 12:00:00: triage-bot exchanges and receives `eyJ…triage-v1`.** The broker keeps a service-account session for (triage-bot, platform) that records the account, the account version it came from and the access `[read]`.

**Step 2 — 12:10:00: Morgan rotates the credential of `platform-triage-bot` to `eyJ…triage-v2`** (existing service-account `PUT` with a new `credential`). The next exchange at 12:10:30 returns `eyJ…triage-v2`: the service-account session came from the earlier account version and is not reused.

**Step 3 — 12:20:00: Morgan links triage-bot to a second account, `platform-readonly` (`990e8400-e29b-41d4-a716-446655440022`, ceiling `[read]`, JWT `eyJ…readonly-v1`).** The next exchange returns `eyJ…readonly-v1`: the service-account session came from another account.

**Step 4 — the stored JWT of `platform-readonly` states an `exp` of 12:30:00.** At 12:30:05 the account's status resource shows `failed` with `credential_expired`. The check still answers `decision: true`, because it never reads the account's status. The exchange answers:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{
  "error": "access_denied",
  "error_description": "the linked service account is not ready",
  "subject_category": "agent"
}
```

The expired JWT is not returned although a service-account session still holds it. Through the gateway, triage-bot receives a refusal and nothing reaches the MCP.

**Step 5 — 12:40:00: Morgan replaces the credential.** The next exchange returns the new JWT.

**Observable result**: each administrative change shows in the very next exchange at the broker. No exchange returned a token from an earlier credential, another account or an expired JWT.

### Journey 5 — one policy bundle for a human and an agent (User Story 3; Scenarios 3.2, 3.4, 3.7)

The gateway runs the shared bundle from the setup.

**Step 1 — 13:00:00: Alex uses planner-bot, with grant context enabled.** Alex's token for planner-bot takes today's human path. The policy input's `context` holds, among the existing members:

```json
{
  "subject_category": "human",
  "principal": "alex@example.com",
  "agent": { "id": "550e8400-e29b-41d4-a716-446655440001", "canonical_id": "planner-bot" },
  "granted_capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read" },
    { "id": "660e8400-e29b-41d4-a716-446655440002", "canonical_id": "platform-write" }
  ]
}
```

Only `subject_category` is *(new)*. `issues.close` is allowed and the MCP receives `eyJ…alex-session`; no service account is read. `issues.triage_queue` is refused, because it is reserved for agents. `issues.delete` yields `approval_required`, and the gateway creates an approval for Alex as today.

**Step 2 — 13:05:00: planner-bot calls `issues.delete` with its self token.** The policy input holds `subject_category: agent`, no `principal` and both capabilities, so the bundle yields `approval_required`. The approval gate finds no principal and refuses:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json

{
  "error": "access_denied",
  "error_description": "approval identity unavailable"
}
```

No approval is created, and nothing is forwarded.

**Step 3 — 13:10:00: on a second gateway with `grant_context.enabled: false`, planner-bot calls `issues.triage_queue`.** The request has a body, so the gateway exchanges first, and the policy input's `context` holds, among the existing members:

```json
{
  "subject_category": "agent",
  "granted_permission_sets_available": true,
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"],
    "770e8400-e29b-41d4-a716-446655440002": ["880e8400-e29b-41d4-a716-446655440010"]
  }
}
```

This mode has no `granted_capabilities` and no `agent`, so this gateway runs a bundle that decides on permission sets, as today. Its agent-only rule changes only in what it reads:

```rego
allow if {
	tool in agent_only_tools
	input.context.subject_category == "agent"
	"880e8400-e29b-41d4-a716-446655440010" in input.context.granted_permission_sets["770e8400-e29b-41d4-a716-446655440001"]
}
```

The call is allowed, and the MCP receives `eyJ…planner-v1`. planner-bot's session stream is a header-only `GET` that reaches the policy before any exchange, so its input holds no `subject_category`; the stream rule does not read it and allows the stream.

**Observable result**: the same `subject_category` condition tells humans and agents apart in both gateway modes, and one bundle serves both categories. An agent never receives a human approval, whatever the policy says, and a policy never sees a category the gateway did not receive.

## Requirements *(mandatory)*

### Functional Requirements

**Decision record**

- **FR-001**: A new ADR, written with status Accepted, MUST supersede in part: decision 6 of `045-agent-subject-impersonation` for third-party exchange and for the delegation check; `048-authzen-delegation-pip` §§ 1, 4 and 6 for agent subjects (denial without a consent URL, a decision instead of `400`, a permit without `subject`, the agent ID as audit identity); and `033-request-security-context-propagation` § 3 for agent subjects (anonymous actor). It MUST state that it extends `036-extproc-approval-cache-and-gate`, whose rule denies approval for a request without a principal. It MUST keep decision 6a and these fail-closed properties: a detection failure stays a server error and is never "not an agent"; a configured detector that does not match removes the agent-subject path for those tokens and leaves the operator responsible; an agent without a grant is denied, now without a consent link. It MUST withdraw the non-goal "third-party service identities for agents" of that ADR.
- **FR-002**: The same ADR MUST extend the principal-state inventory of `20261211-130600-agent-self-grants-and-service-account-links` decision 2 for every facility this feature opens to agents (agent grant reads at runtime, agent-kind sessions, the permit, the exchange result binding), and MUST state the continuing prohibition for every facility it leaves human-only (approvals, refresh-token sessions, authorization codes, the owner-visible event ledger). **(merged contract)**

**Shared decision**

- **FR-003**: Detection of an agent subject MUST stay as it is today (`agent_subject_expression`, default and override). A detected agent subject MUST enter the agent-subject branch instead of being rejected. A subject that is not detected MUST take today's path unchanged.
- **FR-004**: The agent-subject branch MUST be part of the one grant resolution that token exchange and the delegation check share, so that both reach the same decision from the same rules for the same request. Subject and caller validation, the caller policy, resource resolution and agent resolution before the branch MUST stay unchanged.
- **FR-005**: The owner of all agent state in the agent-subject branch MUST be the registered agent resolved from the token, with principal kind `agent`. The branch MUST read agent-kind grants and sessions only, and the human path MUST read human-kind grants and sessions only, including when a human principal and an agent UUID have the same text. Kind MUST never be inferred from text. **(merged contract)**
- **FR-006**: The branch MUST look up the agent grant of the agent. A missing grant and a grant whose `valid_until` has passed MUST be denied, each with its own reason.
- **FR-007**: The branch MUST deny a stale grant as a whole, for every service: one that names a permission set the agent no longer declares, names a capability outside the current effective capabilities of the agent's entry, misses a currently mandatory permission set, or misses a currently mandatory capability of a granted set. It MUST NOT trim, fill or widen the saved selection. **(merged contract)**
- **FR-008**: For a grant that is not stale, the capabilities it holds, the permission sets and the effective scopes at the requested service MUST be resolved exactly as for a user grant, including the agent's service requirements and scope cap. The existing coverage denials apply with their existing reasons.
- **FR-009**: The branch MUST find the agent's account link for the requested service. Without a link the request MUST be denied. The broker MUST NOT use another account, including the only account of the service.
- **FR-010**: The branch MUST check that the effective scopes at the requested service are contained in the linked account's ceiling, under the scope grammar of the account's kind (literal set containment for `jwt_bearer`). An account whose kind has no grammar or no token source in this release MUST be denied with its own reason. This request-time check is the authoritative one; the check at grant-write time stays advisory. **(merged contract)**
- **FR-011**: Every denial of the agent-subject branch MUST carry no consent link: no `error_uri` and no `scope` on the exchange, no `reason_user.consent_url` on the delegation check. A denial MUST NOT be retried as a human request.

**Delegation check**

- **FR-012**: For an agent subject, the delegation check MUST stop after FR-010. It MUST NOT read, decrypt or evaluate the account's credential, credential summary or status.
- **FR-013**: A permit for an agent MUST carry no `subject`, the agent as `agent.id`, the granted capabilities and permission sets as for a user, the effective scopes, the grant revision (grant ID and version) and `subject_category: agent`. A permit for a human MUST carry `subject_category: human` and MUST otherwise stay as it is. The freshness rules of `048-authzen-delegation-pip` §3 apply unchanged, bounded by the agent grant's expiry.
- **FR-014**: A denial for an agent MUST be `decision: false` with a `reason_admin.code`, `subject_category: agent` and no `reason_user`. The reasons MUST distinguish at least: missing grant, expired grant, stale grant, missing account link, ceiling exceeded, unsupported account kind, and the existing coverage reasons. Request, credential, caller-policy and dependency failures MUST stay errors and never decisions. An agent subject MUST no longer be answered with `400`.

**Exchange**

- **FR-015**: After FR-010, the exchange MUST check the linked account's status. An account that is not `ready` MUST yield a denial that names the condition, and no token. A stored JWT whose `exp` has passed MUST never be returned, from the account or from a service-account session.
- **FR-016**: The exchange MUST then use the service-account session of (agent, service) when one exists and all of these hold: it came from the account the agent links now, it came from that account's current version (every credential change raises the version; so does a ceiling change or a rename), the access it was obtained for equals the effective scopes of this request, and its token has not expired. Otherwise it MUST obtain a token from the token source of the account's kind and replace the service-account session.
- **FR-017**: A token source MUST receive the account and the effective scopes, and return an access token, its type, its expiry when known and the access the token actually carries. The interface MUST be the one that later kinds (#474–#476) implement; this feature implements the stored-JWT source only.
- **FR-018**: The stored-JWT source MUST return the account's stored JWT unchanged as the access token, with the expiry taken from the `exp` the JWT states and none when it states none. It MUST make no outbound call, sign nothing, verify nothing and narrow nothing. It reports the account's ceiling as the access carried.
- **FR-019**: A successful agent-subject exchange MUST answer in the existing response shape: the token, its type and lifetime, the agent UUID as `agent_id` and no `principal`, the deprecated `granted_permission_sets` populated from the agent grant as for a user, and `subject_category: agent`. A human exchange MUST carry `subject_category: human` and MUST otherwise stay as it is.
- **FR-020**: When the access a token carries exceeds the effective scopes, the exchange MUST succeed and MUST record the excess scopes in the audit record of that exchange.

**Gateway**

- **FR-021**: `subject_category` MUST reach the gateway's policy input as `input.context.subject_category` in both modes: from the permit when grant context is enabled, and from the exchange response when it is disabled. The gateway MUST pass the value it received and MUST NOT default or derive it. Every existing input member MUST keep its shape. On a header-only request with grant context disabled, the policy runs before the exchange and the member MUST be absent.
- **FR-022**: When the broker denies the agent-subject path, the gateway MUST return `403 access_denied` with the broker's reason to the caller in both modes, without a consent link and without a re-authentication challenge, MUST forward nothing, and MUST NOT cache the denial beyond the existing exchange cooldown.
- **FR-023**: For an agent subject, the gateway's reuse of an exchange result MUST be bound to the permit's subject category, agent, effective scopes and grant revision (grant ID and version). The identity checks between permit and exchange response of `048-authzen-delegation-pip` §§9.1 and 10 MUST apply to `agent_id` and `subject_category`. Human bindings MUST stay as they are. **(merged contract)**
- **FR-024**: Scopes MUST stay flat per service. The gateway MUST tell MCPs of one service apart by permission set and capability, as for users: from the grant context when it is enabled, otherwise from `granted_permission_sets`.
- **FR-025**: The gateway's approval gate MUST keep failing closed for agent subjects: a policy outcome that requires approval ends in a refusal, and no approval is created. The gate's existing rule denies a request without a principal; no agent-specific check is added.

**Service-account sessions and refresh**

- **FR-026**: A service-account session MUST be a session record with principal kind `agent`, owned by the agent, one per (agent, service), stored encrypted under the service's context like a user session. It MUST record which account and which credential of that account it came from and the access it was obtained for. It MUST never appear in a human's session list and MUST be removed with its agent.
- **FR-027**: Concurrent requests for the same agent and service MUST obtain at most one token from the source at a time and MUST NOT serve a human's session to an agent or the reverse; coalescing and locking MUST include the principal kind. **(merged contract)**
- **FR-028**: Proactive refresh (ADR `038-proactive-token-refresh`) MUST leave service-account sessions alone: neither background refresh nor the sweep's refresh pass selects them. The session sweep removes a service-account session whose agent grant is missing or expired or whose agent no longer links the account it came from. Renewal of a service-account session is out of scope until an account kind can mint (#474). Refresh of human sessions MUST stay unchanged. A service-account session MUST never be refreshed with a provider refresh token.

**Audit and documentation**

- **FR-029**: The audit records of exchanges and delegation checks MUST gain `subject_category` for every subject and, for agent subjects, `service_account_id` once an account is resolved. Records for agent subjects MUST carry the agent as `agent_id` and MUST NOT carry the agent UUID under a principal attribute. Every agent-subject denial MUST be audited with its reason. No record contains a credential, and the credential fingerprint stays limited to service-account administration records. **(merged contract)**
- **FR-030**: The end-user documentation MUST explain to MCP authors: the token is the one their own issuer signed for the agent, so validation does not change; an MCP sees which agent called only when each agent has its own service account; the broker adds no permission sets and no workload attribution to the token; whether the agent identity travels beyond the MCP is between the MCP and the token's issuer; and a rotation reaches the MCP when the gateway next exchanges.
- **FR-031**: The gateway and token-exchange documentation MUST describe `subject_category`, the agent-subject denials and their reasons, the difference between the delegation check and the exchange for an account that is not ready, and that agents never obtain human approval. The statement in the administration guide that issue #473 must add request-time enforcement MUST be replaced by a description of that enforcement.

### Domain Model *(if applicable - document before API or database design)*

**Domain Entity Diagram**:

```mermaid
erDiagram
    Agent ||--o| AgentGrant : "holds for itself"
    Agent ||--o{ AccountLink : "declares"
    Agent ||--o{ ServiceAccountSession : "owns"
    Service ||--o{ ServiceAccount : "owns"
    ServiceAccount ||--o{ AccountLink : "selected by"
    ServiceAccount ||--o{ ServiceAccountSession : "source of"
    Service ||--o{ ServiceAccountSession : "token for"
    AgentGrant {
        uuid id PK
        uuid agent_id FK
        string principal_kind
        int version
        datetime valid_until
    }
    AccountLink {
        uuid agent_id FK
        uuid service_id FK
        uuid service_account_id FK
    }
    ServiceAccount {
        uuid id PK
        uuid service_id FK
        string kind
        string ceiling
        int version
    }
    ServiceAccountSession {
        uuid id PK
        uuid agent_id FK
        uuid service_id FK
        uuid service_account_id FK
        int service_account_version
        string requested_scopes
        datetime access_token_expires_at
    }
```

**Activity / Flow Diagram**:

```mermaid
flowchart TD
    A["Validate subject token, caller and resource"] --> B{Agent subject?}
    B -- "detection fails" --> X["server error"]
    B -- no --> H["Human path, unchanged"]
    B -- yes --> C{Agent grant present and not expired?}
    C -- no --> D1["Deny: no consent link"]
    C -- yes --> E{Grant stale?}
    E -- yes --> D1
    E -- no --> F{Service covered and account linked?}
    F -- no --> D1
    F -- yes --> G{Effective scopes within ceiling?}
    G -- no --> D2["Deny: ceiling"]
    G -- "yes, delegation check" --> P["Permit and stop"]
    G -- "yes, exchange" --> S{Account ready?}
    S -- no --> D3["Deny: account not ready"]
    S -- yes --> T{Service-account session reusable?}
    T -- yes --> R["Return token"]
    T -- no --> M["Obtain token from source and store session"]
    M --> R
```

**Entities**:

- **Agent Grant**: Existing (step 2). Read at request time for the first time by this feature. Its revision (ID and version) identifies what a permit and a reused exchange result belong to.
- **Service Account**: Existing (step 1). This feature reads its ceiling, kind and status at request time and decrypts its credential for hand-out.
- **Service Account Session**: The agent-kind form of the existing session record: the token the broker obtained for one agent at one service, with the account and account version it came from and the access it was obtained for. A cache, never an authority: every request re-checks grant, link and ceiling first.

**Aggregates**: No new aggregate. The agent owns its links; the agent grant owns its selections; the service owns its accounts. A service-account session references an agent, a service and an account and is removed with its agent.

**Value Objects**:

- **Subject Category**: `human` or `agent`. At token exchange and in the delegation check it is the outcome of `agent_subject_expression` detection. Now also carried in permits, exchange responses, gateway policy input and audit records.
- **Token Source**: The way a service-account kind obtains a token for given effective scopes. The stored-JWT source returns the stored token.
- **Excess Access**: The scopes a handed-out token carries beyond the effective scopes of the request.

**Domain Events**: No owner-visible ledger event is added. Exchange and delegation-check audit records gain members (FR-029).

Glossary changes in `ARCHITECTURE.md` and the shared agent guidance: add Service Account Session, Token Source and Excess Access; revise Agent-Subject Token, Subject Category, Agent Grant, UserSession, Grant Context, ExchangeResultBinding, Self-Agent Issuance, Service Account, Grant Decision, Grant Revision, Resolved Grant and PermitResolver, which today say that no runtime agent-subject access exists.

### Configuration Requirements *(if applicable - document before implementation)*

- **CFG-001**: This feature adds no broker and no gateway configuration key. The agent-subject path is in effect when token exchange is configured; an agent without an agent grant is denied, so the grant is the opt-in.
- **CFG-002**: The description of `token_exchange.claim_extraction.agent_subject_expression` in the configuration reference and the examples MUST change from "detected tokens are rejected" to "detected tokens take the agent-subject path", and MUST keep the warning that an override must keep matching broker self tokens.
- **CFG-003**: The description of the gateway's `grant_context.enabled` MUST state where `subject_category` comes from in each mode.

The effect of both keys is shown in "Shared cast and setup".

### API Requirements *(if applicable - design before database)*

Proposed changes are formalized in the OpenAPI documents and approved by the maintainer before implementation (Principles IV and X). Names below are proposals, except `subject_category`, which the design fixes.

- **API-001**: `POST /access/v1/evaluation`: an agent subject is answered with a permit or a denial instead of `400`. The description of the `400` response drops the agent-subject case.
- **API-002**: `GrantContext` gains `subject_category` (`human`, `agent`), present on every permit, and `grant.version` (integer, at least 1), present on agent permits. For an agent, `subject` is omitted. Human permits change only by `subject_category`.
- **API-003**: `AccessEvaluationDenial`: `reason_user` becomes optional and is omitted for agent subjects; `subject_category` is added. `reason_admin.code` gains `grant_stale`, `account_link_missing`, `account_ceiling_exceeded` and `account_kind_unsupported`; `grant_missing`, `grant_expired` and the coverage codes are reused.
- **API-004**: `TokenExchangeResponse` gains `subject_category`, and the error body of an agent-subject denial gains `subject_category: agent`; a human error body does not carry the member. The `403` examples of `POST /oauth2/token` replace the agent-subject rejection with the agent-subject denials, each without `error_uri` and `scope`: no grant, expired grant, stale grant, no account link, ceiling exceeded, unsupported account kind, account not ready.
- **API-005**: Examples for an agent permit, an agent denial and an agent-subject exchange are added, in agreement with the journeys above.
- **API-006**: The End-User API version is raised. The changes add members and change behaviour only for agent-subject tokens, which received no decision and no token before; whether that is a minor version is an approval item.
- **API-007**: The Admin API changes only if the session sweep summary needs a count of removed service-account sessions; if so, the member is additive. No other admin contract changes. In particular the self-grant representation gains no state member in this feature.

### Database Requirements *(if applicable)*

- **DB-001**: Service-account sessions use the existing session records with principal kind `agent` and the ownership shape that step 2 fixed (the owner is an existing agent, removed with it). **(merged contract)**
- **DB-002**: The session record gains what FR-016 needs to decide reuse: the service account the token came from, the version of that account, and the effective scopes the token was obtained for. Human sessions carry neither. A numbered, atomic up/down migration after `061` adds them; its down direction removes service-account sessions rather than turning them into human sessions.
- **DB-003**: Agent-kind session reads, writes, locks and deletions are added as agent-kind operations. Existing human-only operations keep their human-kind filter. The isolation test matrix of step 2 is extended to every new operation. **(merged contract)**
- **DB-004**: Migrations and every new repository operation are tested against PostgreSQL with the production migrations, in both directions.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Every step of the agent-subject branch fails closed. A dependency failure while reading the grant, the agent's declaration, the link, the account or the session is a server error, never a permit, never a fallback to a human path, a default account or a cached token.
- **SR-002**: The request-time checks of FR-006 to FR-010 run on every exchange and every delegation check, before any service-account session is considered. A cached token never substitutes for a check.
- **SR-003**: The stored JWT is decrypted only for hand-out in an exchange that passed every check, under the owning service's encryption context, with no plaintext fallback. The broker never verifies it, never makes an authorization decision from its claims, and never logs it or any part of it.
- **SR-004**: The delegation check never decrypts a credential and never reads an account's status (FR-012).
- **SR-005**: A token obtained for one agent is never served to another agent, and a token obtained from one account or credential is never served after the agent's link or the account's credential changed (FR-016, FR-026).
- **SR-006**: Approval endpoints keep rejecting agent-subject tokens before any approval is read or written, and a detection failure keeps answering unavailable (ADR `045-agent-subject-impersonation` decision 6a).
- **SR-007**: Human and agent state stay separate under identical identifier text in grants, sessions, coalescing keys, the gateway's result binding and audit attribution (FR-005, FR-023, FR-027, FR-029).
- **SR-008**: Every agent permit, exchange and denial is audited with the agent, the subject category, the reason on denial and, where resolved, the service account; excess access is recorded (FR-020, FR-029). Logging and telemetry follow `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`; no principal and no credential enters a metric.
- **SR-009**: No custom cryptography is added. The stored-JWT source uses the existing encryption port only.

### Key Entities *(include if feature involves data)*

- **Agent Grant**: What an administrator delegated to the agent for itself; read on every agent request.
- **Account Link**: Which service account the agent uses at a service; read on every agent request, never defaulted.
- **Service Account**: The machine credential with its ceiling, kind, version and derived status.
- **Service Account Session**: The token obtained for one agent at one service and where it came from.
- **Grant Context / permit**: The credential-free answer of the delegation check, now also for agents.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An agent with a grant, a link and a ready stored-JWT account reaches a company-built MCP through the gateway with a self token from either route, and the MCP receives exactly the registered token, in 100% of the covered journeys.
- **SC-002**: In every covered refusal (no grant, expired grant, stale grant, no link, ceiling exceeded after a lowering or a widening, account not ready), no token is returned and no response contains a consent link.
- **SC-003**: For every covered configuration, the delegation check and the exchange give the same answer, with one documented exception: an account that is not ready is refused by the exchange only.
- **SC-004**: After a rotation, a changed link or an expired stored JWT, zero exchanges return a token from the earlier credential, the earlier account or the expired JWT.
- **SC-005**: A gateway policy can distinguish human and agent subjects in both gateway modes with one policy bundle, and every human journey that worked before works unchanged.
- **SC-006**: In every same-text human and agent scenario, zero requests read the other identity's grant or session.
- **SC-007**: Agent-subject tokens are refused by the approval endpoints in 100% of the covered attempts, and a failing detector yields no permit and no token.
- **SC-008**: The end-user documentation answers each point of FR-030 (which token arrives, that validation does not change, when an MCP can tell agents apart, what the broker does not add, when a rotation arrives) without referring the reader to broker source code or `ARCHITECTURE.md`.
- **SC-009**: Adding the agent-subject path adds no outbound call to an exchange, and human exchanges take no additional lookup.

## Assumptions

- #471 (service accounts), #472 (agent grants and account links, merged as #725) and #579 (capability model) are merged. Their contracts are taken as merged: `service_account_links` on the agent, the self-grant resource with its `"<grant ID>:<version>"` validator, migrations `059`–`061`, account status `ready` or `failed` with `credential_expired` derived on read, and kind `jwt_bearer` with format `signed_jwt` and use `access_token` as the only credential.
- Self tokens come from the two existing routes, `client_credentials` and agent-subject impersonation. Neither route changes.
- Out of scope: the OPA decision in the shared grant resolution (#458, draft #726) and its agent case (#713); other account kinds and sources (#474–#476); keyless accounts (#477); renewal of service-account sessions; narrowing; a strict mode that refuses instead of handing out the ceiling; per-MCP scopes; a stored JWT used as an assertion; any human approval for agents; an administrator UI; a grant-state member on the self-grant resource (#478 mentions that the grant's state is visible in the admin API; the merged step-2 contract exposes none and #473 does not ask for one).
- #458 changes the same shared resolution, the delegation check's denial shape and the gateway's permit handling. This feature does not depend on it. Whichever merges second reconciles the two; both use the name `subject_category`.
- The gateway's token cache (ADR `012-extproc-in-memory-token-cache`) keeps its keys and lifetimes. The spec does not shorten it for agents; the bound is documented (FR-030).
- A deployment upgrades the broker and the gateway together or the gateway first. An older gateway with grant context enabled rejects an agent permit as invalid and forwards nothing. With grant context disabled it forwards an agent's request as its policy allows, without `principal` and `subject_category` in the policy input, and denies any approval.
- The names proposed in API-002 to API-004, the migration number and the End-User API version are approval items for planning.
