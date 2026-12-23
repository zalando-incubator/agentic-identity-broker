---
title: "Delegation lookup"
description: Living specification of how a gateway asks the broker what a user delegated to an agent, without receiving the user's provider token, so that its policy decides on current grants. Every example on this page is checked against tests.
---

# Delegation lookup

A gateway policy often needs one fact before it decides: what did this user delegate to this
agent? The broker answers that question with an **Access Evaluation**. The answer carries no
token of a third-party service. This page describes the question, the answers, and how the
**ExtProc** service can ask it before every policy decision.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
Most scenarios record the evaluation call as an outcome, not as an exchange. The JSON documents
without a request line, the configuration, and the policies below are illustrations built from
the test fixtures. The check compares only the blocks that show a request line.
:::

## The cast

Alice (`alice@example.com`) uses the agent *Data Assistant*. An administrator gave the agent the
canonical ID `data-assistant`. The agent reaches the service *Repository API* (`repo-api`) at the
protected resource `https://authzen.example.com/repos`.

Alice granted the agent two permission sets. `repo-reader` gives `read:repo` on Repository API.
A second set, which has no canonical ID, gives `read:repo` and `write:repo` on Repository API and
also includes a wiki service. The agent's ServiceRequirement for Repository API allows only
`read:repo`.

A gateway stands between the agent and the Repository API. It holds a ClientAssertion with the
subject `authzen-gateway`, and it receives Alice's subject token with each request. The policy
author writes the gateway's policy. The broker's public URL is `https://broker.example.com`.
How Alice grants permission sets is on [Consent and delegation](consent-and-delegation.md).

## Finding the evaluation endpoint

The gateway reads one public document, `GET /.well-known/authzen-configuration`. It names the
broker as a Policy Decision Point (PDP) and gives the address of the evaluation endpoint. Both
values come from the broker's public URL, `server.enduser.public_url`. `example:delegation-lookup.discovery.document`

```json
{
  "policy_decision_point": "https://broker.example.com",
  "access_evaluation_endpoint": "https://broker.example.com/access/v1/evaluation"
}
```

The broker has no switch for this capability. A broker without token exchange answers
[`404`](assert:delegation-lookup.discovery.requires-token-exchange "facts.discovery_status == facts.evaluation_status ? facts.discovery_status : 0") Not Found
on both paths. A broker with token exchange serves both. `example:delegation-lookup.discovery.requires-token-exchange`

The PDP identifier follows the public URL, not the OAuth2 issuer. A deployment can set
`oauth2_authorization_server.local.issuer_uri` to another address, as the local Docker Compose
setup does. The OAuth2 metadata then names that issuer, and this document still names the public
URL. `example:delegation-lookup.discovery.separate-issuer`

## Asking what Alice delegated

The gateway sends a `POST` to `/access/v1/evaluation` with its ClientAssertion as the bearer
credential. The JSON body names three things: the subject, which is Alice's signed subject token;
the action, which is always the token-exchange grant type; and the protected resource.

```json
{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://authzen.example.com/repos"}
}
```

The broker verifies both credentials and takes Alice and the agent from the subject token. The
Caller Policy that guards token exchange also guards this call, with the same grant type value.
A gateway that may exchange a token for a resource may also ask about it. `example:delegation-lookup.permit.context`
[The Caller Policy guards the lookup](#the-caller-policy-guards-the-lookup) shows this policy.

Alice's grant covers the resource, so the answer is
[`200`](assert:delegation-lookup.permit.context "facts.permit_status") OK with
[a permit](assert:delegation-lookup.permit.context "facts.permit_decision == true") and a **Grant Context**:

```json
{
  "decision": true,
  "context": {
    "subject_category": "human",
    "subject": {"id": "alice@example.com"},
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "data-assistant"},
    "resource": {"service_id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api",
      "resource_uri": "https://authzen.example.com/repos", "scopes": ["read:repo"]},
    "grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-10-30T09:00:00Z"},
    "permission_sets": [
      {"id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "repo-reader", "services": [
        {"id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api", "scopes": ["read:repo"]}
      ]},
      {"id": "770e8400-e29b-41d4-a716-446655440002", "services": [
        {"id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api", "scopes": ["read:repo", "write:repo"]},
        {"id": "660e8400-e29b-41d4-a716-446655440011", "scopes": []}
      ]}
    ],
    "granted_capabilities": [
      {"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "repo-reader-repo-api"},
      {"id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "repo-writer-repo-api"},
      {"id": "9a7e0000-0000-4000-8000-000000000003", "canonical_id": "repo-writer-wiki"}
    ]
  }
}
```

`granted_capabilities` names each capability that the grant holds, by UUID and canonical ID. A
capability always has a canonical ID.
[The capabilities that the grant holds](#the-capabilities-that-the-grant-holds) shows this member
with its scenarios.

Six details are worth noticing:

- `subject_category` is `human`, because the subject token is the token of a user's agent.
  [When the subject is an agent that acts as itself](#when-the-subject-is-an-agent-that-acts-as-itself)
  shows the other value.
- `subject.id` and `agent` are the verified principal and the agent of the subject token. The
  request can also carry `context.agent` with the agent's UUID. The answer is the same with a
  matching `context.agent`, without it, and without any `context`. `example:delegation-lookup.permit.context`
- `resource.scopes` is what the delegation is worth at this resource. The permission sets give
  `read:repo` and `write:repo`, but the agent's ServiceRequirement allows only
  [`read:repo`](assert:delegation-lookup.permit.effective-scopes "facts.resource_scopes.size() == 1 ? facts.resource_scopes[0] : ''").
  A token exchange for the same resource applies
  [the same limit](assert:delegation-lookup.permit.effective-scopes "response.body.scope == 'read:repo' where request.path == '/oauth2/token'"). `example:delegation-lookup.permit.effective-scopes`
- `canonical_id` appears where an administrator set one. Where none is set,
  [the member is absent](assert:delegation-lookup.permit.canonical-ids "!('canonical_id' in facts.set_without_canonical_id)").
  It is [never `null`](assert:delegation-lookup.permit.canonical-ids "!('canonical_id' in facts.service_without_canonical_id)"),
  and the UUID never stands in for it. A grant without an expiry has
  [no `valid_until`](assert:delegation-lookup.permit.canonical-ids "!('valid_until' in facts.grant)"). `example:delegation-lookup.permit.canonical-ids`
- When the gateway sends `X-Request-ID`, the broker echoes it on every answer on this page. No
  answer contains the subject token or the ClientAssertion. `example:delegation-lookup.permit.context`
- The request can carry members that the broker does not know, such as the `properties` objects
  of the AuthZEN standard or other `context` members. The broker ignores them. `example:delegation-lookup.request.unknown-members`

The broker finds the service for a resource as token exchange does. The same resource with a
trailing slash gives the same Grant Context, with `resource_uri` in its registered form. `example:delegation-lookup.permit.equivalent-resource`

### A permit is not a token

The lookup reads the grant and nothing else. Suppose Alice never connected her account at the
Repository API. The evaluation still permits, and the broker sends no request to the provider.
A token exchange for the same resource fails with
[`invalid_grant`](assert:delegation-lookup.permit.no-provider-session "response.body.error where request.path == '/oauth2/token'"),
because there is no UserSession. `example:delegation-lookup.permit.no-provider-session`
[Token exchange](token-exchange.md) describes how the gateway obtains Alice's provider token.

### How long a permit may be reused

`Cache-Control` on a permit tells the gateway how long it may reuse the answer. A grant without
an expiry gets
[`private, max-age=60`](assert:delegation-lookup.permit.context "'private, max-age=' + string(facts.max_age)"),
which is the longest time. `example:delegation-lookup.permit.context`
A grant that expires in 15 seconds gets a `max-age` of at most 15, and the permit shows the
moment in `grant.valid_until`. After that moment the answer is a denial. `example:delegation-lookup.permit.freshness`

### The capabilities that the grant holds

The examples about capabilities use a second cast. Alice uses the agent *Workspace Assistant*,
which reaches the service *Google* (`google`) at the protected resource
`https://mcp.example.com/google`. An administrator defined four capabilities on that service and
three permission sets:

| Permission set | Its capabilities |
|---|---|
| `google-calendar` | `google-calendar-view`, `google-calendar-edit` |
| `google-drive-reader` | `google-drive-view` |
| `google-workspace-reader` | `google-calendar-view`, `google-drive-view` |

The fourth capability, `google-drive-share`, is in no permission set.
[Permission sets](permission-sets.md) describes how an administrator defines capabilities and
permission sets.

Alice grants `google-workspace-reader` and `google-drive-reader`. Both include
`google-drive-view`. The permit shows
[2](assert:delegation-lookup.capabilities.listed-once "facts.permission_sets.size()") permission
sets, and `granted_capabilities` has
[2](assert:delegation-lookup.capabilities.listed-once "facts.granted_capabilities.size()")
entries:
[`google-calendar-view`](assert:delegation-lookup.capabilities.listed-once "facts.granted_capabilities[0].canonical_id")
and
[`google-drive-view`](assert:delegation-lookup.capabilities.listed-once "facts.granted_capabilities[1].canonical_id"). `example:delegation-lookup.capabilities.listed-once`

Three rules follow from this example:

- The member lists a capability one time, also when two granted permission sets include it.
- The entries are in the order of their canonical IDs.
- An entry has
  [2](assert:delegation-lookup.capabilities.listed-once "facts.granted_capabilities[0].size()")
  members, `id` and `canonical_id`. It does not say which permission set gave the capability.
  The `permission_sets` member still says what Alice granted, set by set.

A policy that maps each tool to one capability reads `granted_capabilities` and does not need
the names of the permission sets.

## When the delegation does not cover the request

Alice revokes her grant on the consent screen:

```http example="delegation-lookup.denial.revoked"
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: alice@example.com

HTTP/1.1 204 No Content
```

The gateway asks again. The answer is still
[`200`](assert:delegation-lookup.denial.revoked "facts.denial_status") OK, because the broker did answer the question.
The decision is now
[`false`](assert:delegation-lookup.denial.revoked "string(facts.denial.decision)"): `example:delegation-lookup.denial.revoked`

```json
{
  "decision": false,
  "context": {
    "subject_category": "human",
    "reason_admin": {"code": "grant_missing"},
    "reason_user": {"consent_url": "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
  }
}
```

`reason_admin.code` says why, for an operator. `reason_user.consent_url` is the agent's consent
page at the broker's public URL, where Alice can repair the delegation. A denial has no Grant
Context, and its
[`Cache-Control: no-store`](assert:delegation-lookup.denial.revoked "'Cache-Control: ' + facts.denial_cache_control") forbids reuse.

A user who never granted anything gets the same code,
[`grant_missing`](assert:delegation-lookup.denial.no-grant "facts.denial.context.reason_admin.code"). `example:delegation-lookup.denial.no-grant`
The code names the first thing that is wrong with the grant. A grant that includes the wiki
service but not the Repository API gives
[`grant_service_omitted`](assert:delegation-lookup.denial.service-omitted "facts.denial.context.reason_admin.code"). `example:delegation-lookup.denial.service-omitted`
An expired grant gives
[`grant_expired`](assert:delegation-lookup.permit.freshness "facts.denial.context.reason_admin.code"). `example:delegation-lookup.permit.freshness`

### When the grant holds a capability that is no longer offered

A grant stores the capabilities that Alice consented to. An administrator can change a
permission set or an agent after that. The grant can then hold a capability that its permission
set, or the agent's entry for that set, does not have. The broker does not answer with the
capabilities that are still correct. It denies, and Alice must consent again. Two examples with
the Workspace Assistant show this:

- Alice granted `google-calendar` with its two capabilities. The administrator then removes
  `google-calendar-edit` from the permission set. The code is
  [`grant_permission_set_missing`](assert:delegation-lookup.capabilities.left-set "facts.denial.context.reason_admin.code"). `example:delegation-lookup.capabilities.left-set`
- The agent's entry for `google-calendar` lists the two capabilities, and Alice granted them.
  The administrator then changes the entry so that it lists only `google-calendar-view`. The
  code is
  [`grant_permission_set_undeclared`](assert:delegation-lookup.capabilities.agent-undeclared "facts.denial.context.reason_admin.code"). `example:delegation-lookup.capabilities.agent-undeclared`

Each denial is a
[`200`](assert:delegation-lookup.capabilities.left-set "facts.denial_status") OK answer with the
decision
[`false`](assert:delegation-lookup.capabilities.left-set "string(facts.denial.decision)"), one of
these two codes, and the consent URL of the Workspace Assistant. The two codes have the names of
older rules about permission sets. They also apply to one capability of a permission set.

The other operations give the same result. A token exchange for the Google resource
[succeeded](assert:delegation-lookup.capabilities.left-set "response.status == 200 where request.path == '/oauth2/token' && !last")
before the change. After the change it answers
[`403`](assert:delegation-lookup.capabilities.left-set "response.status where last") with
[`access_denied`](assert:delegation-lookup.capabilities.left-set "response.body.error where last"),
and its `error_uri` is
[the consent URL of the denial](assert:delegation-lookup.capabilities.left-set "response.body.error_uri == facts.denial.context.reason_user.consent_url where last"). `example:delegation-lookup.capabilities.left-set`
ExtProc with the grant-context resolver answers a tool call with
[`403`](assert:delegation-lookup.capabilities.agent-undeclared "facts.denied_status") and
[`access_denied`](assert:delegation-lookup.capabilities.agent-undeclared "facts.denied_error"),
with the consent URL as `error_uri`, and forwards nothing. `example:delegation-lookup.capabilities.agent-undeclared`

## When the subject is an agent that acts as itself

The subject token can be the token of an agent that acts for itself: an **Agent-Subject
Token**, which names the agent as its own subject. No user is part of such a request. The
broker then answers about the **Agent Grant**, which an administrator wrote for the agent, and
about the **Service Account** that the agent links at the service.

This section has its own cast. The service *Platform* (`platform`) has the protected resource
`https://mcp.platform.example.com/issues`. The agent `planner-bot` links a service account of
Platform. An administrator has just rewritten its Agent Grant, so the grant has version 2. It
holds the capability `platform-read` through two permission sets. The gateway sends the same
request as for a user, with the agent's token as the subject:

```http example="delegation-lookup.agent-subject.permit"
POST /access/v1/evaluation HTTP/1.1
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/issues"}
}

HTTP/1.1 200 OK
Cache-Control: private, max-age=60

{
  "decision": true,
  "context": {
    "subject_category": "agent",
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440001"},
    "resource": {"service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform",
      "resource_uri": "https://mcp.platform.example.com/issues", "scopes": ["read"]},
    "grant": {"id": "aa0e8400-e29b-41d4-a716-446655440031", "version": 2, "updated_at": "2026-12-18T09:00:00Z"},
    "permission_sets": [
      {"id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-reader", "services": [
        {"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform", "scopes": ["read"]}
      ]},
      {"id": "770e8400-e29b-41d4-a716-446655440002", "canonical_id": "platform-operator", "services": [
        {"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform", "scopes": ["read"]}
      ]}
    ],
    "granted_capabilities": [
      {"id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read"}
    ]
  }
}
```

The permit differs from the permit for a user in three places: `example:delegation-lookup.agent-subject.permit`

- `subject_category` is
  [`agent`](assert:delegation-lookup.agent-subject.permit "response.body.context.subject_category").
- There is [no `subject`](assert:delegation-lookup.agent-subject.permit "!('subject' in response.body.context)").
  The agent is in `agent.id`, and no principal exists.
- `grant` has a `version`, here
  [2](assert:delegation-lookup.agent-subject.permit "response.body.context.grant.version") after the
  administrator's change. The ID and the version together are the **Grant Revision**.

The other members have the meaning that they have for a user.

The agent `triage-bot` links a service account too, but its Agent Grant was deleted. The
answer to the same question is a denial:

```http example="delegation-lookup.agent-subject.denial"
POST /access/v1/evaluation HTTP/1.1
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/issues"}
}

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "decision": false,
  "context": {
    "subject_category": "agent",
    "reason_admin": {"code": "grant_missing"}
  }
}
```

The denial has the code
[`grant_missing`](assert:delegation-lookup.agent-subject.denial "response.body.context.reason_admin.code"), as for a
user, and [no `reason_user`](assert:delegation-lookup.agent-subject.denial "!('reason_user' in response.body.context)").
Nobody can consent for an agent, so there is no consent URL. An administrator repairs the
grant. A token exchange for the same resource answers
[`403`](assert:delegation-lookup.agent-subject.denial "response.status where request.path == '/oauth2/token' && request.body.grant_type == 'urn:ietf:params:oauth:grant-type:token-exchange'") with
[`access_denied`](assert:delegation-lookup.agent-subject.denial "response.body.error where request.path == '/oauth2/token' && request.body.grant_type == 'urn:ietf:params:oauth:grant-type:token-exchange'")
and [no `error_uri`](assert:delegation-lookup.agent-subject.denial "!('error_uri' in response.body) where request.path == '/oauth2/token' && request.body.grant_type == 'urn:ietf:params:oauth:grant-type:token-exchange'").
The broker's audit record of the refused exchange has the same detail,
[`grant_missing`](assert:delegation-lookup.agent-subject.denial "facts.failure_detail"). `example:delegation-lookup.agent-subject.denial`

[Gateway policy authorization](gateway-policy-authorization.md) shows what a policy of ExtProc
sees for such an agent, and [Gateway token exchange](gateway-token-exchange.md) shows what
ExtProc answers and forwards.

## A denial is not a failure

A denial is an answer about Alice's grant or, with an OPA Caller Policy, about the gateway. When
the broker cannot answer, it does not send a decision at all. The status is not `200`, the body has an `error` member and no `decision`, and
`Cache-Control` is
[`no-store`](assert:delegation-lookup.failure.subject-token "facts.cache_control").

| The request | Status | `error` |
|---|---|---|
| The subject token has a bad signature `example:delegation-lookup.failure.subject-token` | [400](assert:delegation-lookup.failure.subject-token "facts.status") | [`invalid_request`](assert:delegation-lookup.failure.subject-token "facts.error") |
| The subject is a plain identity, not a signed token `example:delegation-lookup.failure.asserted-identity` | [400](assert:delegation-lookup.failure.asserted-identity "facts.status") | [`invalid_request`](assert:delegation-lookup.failure.asserted-identity "facts.error") |
| `context.agent` names another agent than the token `example:delegation-lookup.failure.agent-mismatch` | [400](assert:delegation-lookup.failure.agent-mismatch "facts.status") | [`invalid_request`](assert:delegation-lookup.failure.agent-mismatch "facts.error") |
| The resource is not registered `example:delegation-lookup.failure.unregistered-resource` | [400](assert:delegation-lookup.failure.unregistered-resource "facts.status") | [`invalid_request`](assert:delegation-lookup.failure.unregistered-resource "facts.error") |
| No ClientAssertion `example:delegation-lookup.failure.missing-assertion` | [401](assert:delegation-lookup.failure.missing-assertion "facts.status") | [`unauthorized`](assert:delegation-lookup.failure.missing-assertion "facts.error") |
| The ClientAssertion is expired or signed with an untrusted key `example:delegation-lookup.failure.untrusted-assertion` | [401](assert:delegation-lookup.failure.untrusted-assertion "facts.status") | [`unauthorized`](assert:delegation-lookup.failure.untrusted-assertion "facts.error") |
| The CEL Expression of the Caller Policy rejects this gateway `example:delegation-lookup.failure.caller-policy` | [403](assert:delegation-lookup.failure.caller-policy "facts.status") | [`forbidden`](assert:delegation-lookup.failure.caller-policy "facts.error") |
| The broker cannot read grants `example:delegation-lookup.failure.repository-outage` | 500 | `server_error` |

Two rules follow from this table. A gateway cannot name a user without proof: only a verified
subject token identifies Alice. And `context.agent` is a check, not a selector: when another
agent also holds a grant from Alice, the gateway cannot read that grant by naming the other
agent. `example:delegation-lookup.failure.agent-mismatch`
A [`401`](assert:delegation-lookup.failure.missing-assertion "facts.status") carries a
[`WWW-Authenticate: Bearer`](assert:delegation-lookup.failure.missing-assertion "'WWW-Authenticate: ' + facts.challenge")
challenge and reveals nothing about the grant. `example:delegation-lookup.failure.missing-assertion`

The [`403`](assert:delegation-lookup.failure.caller-policy "facts.status") comes from the Caller Policy that the two operations share. The same gateway gets
[`403`](assert:delegation-lookup.failure.caller-policy "response.status where request.path == '/oauth2/token'") with
[`access_denied`](assert:delegation-lookup.failure.caller-policy "response.body.error where request.path == '/oauth2/token'")
from a token exchange for the same resource. `example:delegation-lookup.failure.caller-policy`
The Caller Policy of this scenario is a CEL Expression. An OPA policy that denies the gateway
gives a decision, not this error; the next section shows it.

## The Caller Policy guards the lookup

The Caller Policy of token exchange decides which gateways may ask.
[Token exchange](token-exchange.md#a-policy-decides-which-gateways-may-exchange) describes its
three types, `cel`, `opa`, and `cel+opa`, with the settings and the policies of the scenarios.
The examples here use the cast of that section: Alice (`alice@example.com`), the agent
`inventory-assistant`, the service `company-platform` with the protected resource
`https://mcp.platform.example.com/`, and a gateway whose ClientAssertion has the subject
`system:serviceaccount:gateway:agentgateway`. The type decides which answer a rejected gateway
gets:

| The policy | A gateway that the policy rejects gets |
|---|---|
| A CEL Expression | The error [`forbidden`](assert:delegation-lookup.caller-policy.cel-opa-cel-rejects "response.body.error") with status [`403`](assert:delegation-lookup.caller-policy.cel-opa-cel-rejects "response.status"), and no decision |
| An OPA policy | A decision: [`200`](assert:delegation-lookup.caller-policy.opa-denied "response.status where request.path == '/access/v1/evaluation'") OK with the code [`client_policy_denied`](assert:delegation-lookup.caller-policy.opa-denied "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |

### An OPA policy sees the same delegation as for an exchange

With `type: opa`, the broker finds the service, the agent, and the grant first. It then asks the
policy one time for each request. The OPA policy of the scenario allows the gateway, and Alice's
grant covers the resource: `example:delegation-lookup.caller-policy.opa-permit`

```http example="delegation-lookup.caller-policy.opa-permit"
POST /access/v1/evaluation HTTP/1.1
Authorization: …
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/"}
}

HTTP/1.1 200 OK
Cache-Control: private, max-age=60

{
  "decision": true,
  "context": {
    "subject_category": "human",
    "subject": {"id": "alice@example.com"},
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "inventory-assistant"},
    "resource": {"service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform",
      "resource_uri": "https://mcp.platform.example.com", "scopes": ["platform.read"]},
    "grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-12-01T09:00:00Z",
      "valid_until": "2027-03-01T00:00:00Z"},
    "permission_sets": [
      {"id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-reader", "services": [
        {"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform", "scopes": ["platform.read"]}
      ]}
    ],
    "granted_capabilities": [
      {"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "platform-read"}
    ]
  }
}
```

The policy of this scenario allows only when the `context` of its input is exactly the document
that [Token exchange](token-exchange.md#what-the-policy-sees) shows. It gets that document for
the lookup and for an exchange of the same token and resource. The policy also sees the labels
of the service and the agent. The permit does not hold them. `example:delegation-lookup.caller-policy.opa-permit`

### A denial by the policy is a decision

Suppose the data of the policy gives the agent's application the status `blocked`. The policy
denies the gateway: `example:delegation-lookup.caller-policy.opa-denied`

```http example="delegation-lookup.caller-policy.opa-denied"
POST /access/v1/evaluation HTTP/1.1
Authorization: …
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/"}
}

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "decision": false,
  "context": {
    "subject_category": "human",
    "reason_admin": {"code": "client_policy_denied"}
  }
}
```

The denial has no `reason_user`, because Alice cannot repair it: her consent does not change the
policy. The scenario asks one time while Alice has a grant and one time after the grant is
deleted, and the answer is the same. A gateway that the policy denies cannot learn whether a
user has a grant. A token exchange for the same resource answers
[`403`](assert:delegation-lookup.caller-policy.opa-denied "response.status where request.path == '/oauth2/token'") with
[`access_denied`](assert:delegation-lookup.caller-policy.opa-denied "response.body.error where request.path == '/oauth2/token'").

An allow does not replace the grant. When the policy allows and Alice has no grant, the answer
is the denial of
[When the delegation does not cover the request](#when-the-delegation-does-not-cover-the-request):
the code [`grant_missing`](assert:delegation-lookup.caller-policy.opa-allowed-without-grant "response.body.context.reason_admin.code") and the consent URL
[`https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000`](assert:delegation-lookup.caller-policy.opa-allowed-without-grant "response.body.context.reason_user.consent_url"). `example:delegation-lookup.caller-policy.opa-allowed-without-grant`

### A policy that cannot decide gives no decision

The policy can give no result for a request, or a result that is not an object with the
`action` `allow` or `deny`. The broker then sends no decision: `example:delegation-lookup.caller-policy.opa-fault`

```http example="delegation-lookup.caller-policy.opa-fault"
POST /access/v1/evaluation HTTP/1.1
Authorization: …
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/"}
}

HTTP/1.1 503 Service Unavailable
Cache-Control: no-store

{
  "error": "server_error",
  "message": "access evaluation failed"
}
```

The status of the lookup is not the status of the token exchange, which answers
[`500`](assert:delegation-lookup.caller-policy.opa-fault "response.status where request.path == '/oauth2/token'") for the same fault.

### The policy can tell the lookup from the exchange

The `context` is the same for both operations, and the rest of the input is not. `operation` is
`evaluation` for the lookup and `exchange` for the token exchange, and the members that describe
the HTTP request name the endpoint. A policy that reads them can give two different answers.
The scenario shows both directions, and neither answer changes the other:

- A policy that allows only the token endpoint, or only the operation `exchange`, lets the
  exchange succeed. The lookup gets the denial of the Caller Policy.
- A policy that allows only the operation `evaluation` gives a permit to the lookup. The
  exchange is refused.
- A policy that allows one operation and gives no usable answer for the other fails only the
  other one. `example:delegation-lookup.caller-policy.operation`

A policy that decides on `context` alone gives both operations the same answer.

### With both stages, each stage keeps its answer

With `type: cel+opa`, the Caller Policy is a **Combined Policy** with two stages. The CEL
Expression runs first, and the OPA policy runs only when the expression allows. When both allow and Alice's grant covers the resource, the gateway gets the
permit, with the status
[`200`](assert:delegation-lookup.caller-policy.cel-opa-permit "response.status") and the decision
[`true`](assert:delegation-lookup.caller-policy.cel-opa-permit "string(response.body.decision)"). The broker asks the OPA policy one time. `example:delegation-lookup.caller-policy.cel-opa-permit`

A workload with the subject `system:serviceaccount:sandbox:test-client` has a valid
ClientAssertion, and the expression rejects it. The broker does not ask the OPA policy: `example:delegation-lookup.caller-policy.cel-opa-cel-rejects`

```http example="delegation-lookup.caller-policy.cel-opa-cel-rejects"
POST /access/v1/evaluation HTTP/1.1
Authorization: …
Content-Type: application/json

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://mcp.platform.example.com/"}
}

HTTP/1.1 403 Forbidden
Cache-Control: no-store

{
  "error": "forbidden",
  "message": "caller is not authorized for access evaluation"
}
```

When the expression allows the gateway and the OPA policy denies it, the answer is the decision
of the section before:
[`200`](assert:delegation-lookup.caller-policy.cel-opa-opa-denies "response.status") OK with the code
[`client_policy_denied`](assert:delegation-lookup.caller-policy.cel-opa-opa-denies "response.body.context.reason_admin.code") and
[no `reason_user`](assert:delegation-lookup.caller-policy.cel-opa-opa-denies "!('reason_user' in response.body.context)"), with and without a grant of Alice. `example:delegation-lookup.caller-policy.cel-opa-opa-denies`

A stage that cannot decide gives no decision, and the other stage does not decide alone:

- The expression fails or needs too much time. The answer is
  [`500`](assert:delegation-lookup.caller-policy.cel-opa-cel-fault "response.status where request.path == '/access/v1/evaluation'") with
  [`server_error`](assert:delegation-lookup.caller-policy.cel-opa-cel-fault "response.body.error where request.path == '/access/v1/evaluation'"), and the broker does not ask the OPA policy. `example:delegation-lookup.caller-policy.cel-opa-cel-fault`
- The expression allows, and the OPA policy gives no usable answer, fails, or is too slow. The
  answer is
  [`503`](assert:delegation-lookup.caller-policy.cel-opa-opa-fault "response.status where request.path == '/access/v1/evaluation'") with
  [`server_error`](assert:delegation-lookup.caller-policy.cel-opa-opa-fault "response.body.error where request.path == '/access/v1/evaluation'"). `example:delegation-lookup.caller-policy.cel-opa-opa-fault`

## ExtProc asks before every policy decision

ExtProc can supply the Grant Context to its policy by itself. This is the **grant-context
resolver**, and an operator turns it on. ExtProc then sends exactly the evaluation request shown
above, with its ClientAssertion as the bearer credential. `example:delegation-lookup.resolver.request`
What happens next depends on the request:

- A request with a body, such as an MCP tool call: ExtProc resolves the delegation and exchanges
  the token at the same time. Both must succeed before the policy runs. `example:delegation-lookup.resolver.body-path`
- A request without a body: ExtProc resolves the delegation, then runs the policy, and exchanges
  the token only when the policy allows. `example:delegation-lookup.resolver.header-only`

### What the policy sees

The policy finds the Grant Context directly in `input.context`, next to the members that
[Gateway policy authorization](gateway-policy-authorization.md) describes: `subject_category`,
`principal`, `agent`, `resource`, `grant`, `permission_sets`, and `granted_capabilities`. They have the shape shown in the permit above, except
that the permit's `subject.id` arrives as the string `principal`. There is no wrapper object and
no second availability flag. `granted_permission_sets` and `granted_permission_sets_available`
stay for existing policies, and their content now comes from the permit, not from the token
exchange. `example:delegation-lookup.resolver.body-path`

`granted_capabilities` arrives as the permit has it. Alice's grant for the Workspace Assistant
holds `google-calendar-view` and `google-calendar-edit`. The policy input has one entry with
`id` and `canonical_id` for each of them, and `google-calendar-edit` is first. `example:delegation-lookup.capabilities.policy-input`
[Gateway policy authorization](gateway-policy-authorization.md) shows a policy that decides with
this member.

The canonical IDs let one policy serve several deployments. This rule is a shortened extract of
the policy that the scenarios use. It names no UUID:

```rego
result := {"action": "allow"} if {
	c := input.context
	c.agent.canonical_id == "data-assistant"
	c.resource.canonical_id == "repo-api"
	some ps in c.permission_sets
	ps.canonical_id == "repo-reader"
	some svc in ps.services
	svc.id == c.resource.service_id
}
```

Two deployments with different UUIDs for the agent, the service, and the permission set get the
same decision from it, on both kinds of request. In a deployment where `repo-reader` has no
canonical ID, the rule does not match and
[the policy denies](assert:delegation-lookup.resolver.canonical-policy "facts.status_without_canonical_id == 403"). `example:delegation-lookup.resolver.canonical-policy`

### The delegation, the policy, and the token each have a say

A permit only informs the policy. Each of three checks can stop a request:

- **The delegation.** When the broker denies, ExtProc answers
  [`403`](assert:delegation-lookup.resolver.denial "facts.denied_status") with
  [`access_denied`](assert:delegation-lookup.resolver.denial "facts.denied_error") and the consent URL as `error_uri`. The policy does not run, and nothing reaches the tool server. `example:delegation-lookup.resolver.denial`
  A denial by the broker's Caller Policy has no consent URL.
  [Gateway token exchange](gateway-token-exchange.md#when-the-brokers-caller-policy-denies-the-gateway)
  shows what ExtProc answers then.
- **The policy.** The delegation covers the resource, but the policy denies the request. ExtProc
  answers [`403`](assert:delegation-lookup.resolver.policy-denies "facts.status") and
  [does not exchange a token](assert:delegation-lookup.resolver.policy-denies "facts.exchange_count == 0"). `example:delegation-lookup.resolver.policy-denies`
- **The token.** The delegation covers the resource, but Alice has no usable UserSession. The
  exchange fails, ExtProc forwards nothing, and it answers as it does for any failed exchange. `example:delegation-lookup.resolver.exchange-fails`

ExtProc also compares the two answers on a request with a body. The exchange names a principal
and an agent. When they differ from those of the permit, ExtProc answers
[`503`](assert:delegation-lookup.resolver.body-path "facts.mismatch_status") and forwards
nothing. `example:delegation-lookup.resolver.body-path`

### How fresh the policy input is

ExtProc keeps a permit for the time that the broker allows, and never longer than its own
setting `grant_context.max_staleness`. With a limit of two seconds, a 60-second permit is asked
for again after two seconds. A permit belongs to one subject token and one resource: another
token or another resource always causes a new evaluation. `example:delegation-lookup.resolver.cache-isolation`

This limit is independent of the exchanged token. Alice revokes her grant while ExtProc still
holds a valid token for her. When the permit's time is over, ExtProc asks the broker again, gets
the denial, and answers
[`403`](assert:delegation-lookup.resolver.revocation "facts.denied_status") with the consent URL. `example:delegation-lookup.resolver.revocation`

Three more rules keep the input honest:

- ExtProc never keeps a denial. When Alice consents again, the next request without a body
  passes at once. A request with a body can stay blocked for a few seconds more, because the
  token exchange has its own short wait after a refusal. `example:delegation-lookup.resolver.denial-not-cached`
- ExtProc never falls back to an old permit. When the permit's time is over and the broker does
  not answer, ExtProc returns
  [`503`](assert:delegation-lookup.resolver.broker-unavailable "facts.unavailable_status") with
  [`service_unavailable`](assert:delegation-lookup.resolver.broker-unavailable "facts.unavailable_body.error") and the description
  [`grant context unavailable`](assert:delegation-lookup.resolver.broker-unavailable "facts.unavailable_body.error_description"). The policy does not run. `example:delegation-lookup.resolver.broker-unavailable`
- A changed grant ends the reuse of an exchanged token. Alice narrows her grant and connects the
  Repository API again with `read:repo` only. On the first request after the permit's time is
  over, ExtProc exchanges once more and forwards the new token. When that exchange fails, it
  forwards no token at all. `example:delegation-lookup.resolver.narrowed-grant`

## Rolling out the resolver

The resolver is off unless the operator turns it on. An ExtProc without a `grant_context` block
makes [no discovery request and no evaluation request](assert:delegation-lookup.rollout.off-by-default "facts.authzen_requests == 0").
Its policy input has none of the
Grant Context members and keeps the permission sets from the token exchange. `example:delegation-lookup.rollout.off-by-default`

```yaml
authorization:
  enabled: true
grant_context:
  enabled: true
  policy_decision_point: ""   # empty: the origin of oauth2.token_endpoint
  request_timeout: 5s
  max_staleness: 60s
```

The values shown are the defaults, except `enabled`, which defaults to
[`false`](assert:delegation-lookup.rollout.defaults "facts.grant_context.Enabled"). `example:delegation-lookup.rollout.defaults`
The settings are checked only when the resolver is on. Both durations must be positive. The PDP
identifier must be an absolute `https` URL without user information, query, or fragment; plain
`http` needs `oauth2.tls.allow_http`. An identifier with a path, such as
[`https://example.com/broker`](assert:delegation-lookup.rollout.validation "facts.path_prefixed_pdp"), is kept as written. `example:delegation-lookup.rollout.validation`

At startup ExtProc must find the broker it expects, before it accepts a single request:

- The resolver needs the policy check. With `authorization.enabled: false`, ExtProc refuses to
  start, with the error
  [`grant_context.enabled requires authorization.enabled`](assert:delegation-lookup.rollout.requires-authorization "facts.startup_error.contains('grant_context.enabled requires authorization.enabled')").
  It does not listen and
  [sends nothing to the broker](assert:delegation-lookup.rollout.requires-authorization "facts.broker_requests == 0"). `example:delegation-lookup.rollout.requires-authorization`
- ExtProc reads the discovery document of the PDP identifier. Without a setting, that is the
  origin of its token endpoint. It then sends evaluations to the endpoint that the document
  names, [never to a guessed path](assert:delegation-lookup.rollout.default-target "facts.default_path_evaluations == 0"). `example:delegation-lookup.rollout.default-target`
- When the document is unavailable or invalid, ExtProc tries again and does not listen until
  discovery succeeds. The attempts carry
  [no credential](assert:delegation-lookup.rollout.discovery-retry "facts.credential_calls == 0"). `example:delegation-lookup.rollout.discovery-retry`
- When the document names another PDP than the expected one, ExtProc refuses to start. The error
  shows both values, and
  [no credential](assert:delegation-lookup.rollout.identifier-mismatch "facts.credential_calls == 0") reaches that service. `example:delegation-lookup.rollout.identifier-mismatch`

### Policies written for the exchange response keep working

The token exchange still returns
[`principal`](assert:delegation-lookup.rollout.exchange-fields "'principal' in response.body"),
[`agent_id`](assert:delegation-lookup.rollout.exchange-fields "'agent_id' in response.body"), and
[`granted_permission_sets`](assert:delegation-lookup.rollout.exchange-fields "'granted_permission_sets' in response.body").
The contract marks only `granted_permission_sets` as
[deprecated](assert:delegation-lookup.rollout.exchange-fields "facts.granted_permission_sets_schema.deprecated"). `example:delegation-lookup.rollout.exchange-fields`
A policy author who turns the resolver on can move a policy from `granted_permission_sets` to
`permission_sets` at any time, because the policy input has both.

## Not yet on this page

- For an agent that acts as itself, scenarios cover more denial codes: `grant_expired`,
  `grant_stale`, `account_link_missing`, and `account_ceiling_exceeded`. The page shows only
  `grant_missing`. The page "Token exchange" has the rules behind these codes.
- Three more denial codes and further request failures (an expired subject token, malformed JSON,
  wrong member types) have tests. The page shows only the cases above.
- A narrowed grant does not narrow a provider token that Alice has not renewed, and two
  simultaneous requests with different permits can end with one `503`. Scenarios cover both
  cases; the page leaves them out.
- ExtProc adds a `WWW-Authenticate` challenge to a denial on a request with a body, and both
  sides write audit records and telemetry. Scenarios cover them; the page leaves them out.
- A permit without `granted_capabilities`, or with an empty, unsorted, or repeated list, is not
  a valid permit for ExtProc. Unit tests in `internal/extproc/grantcontext/client_test.go` prove
  that ExtProc rejects such a permit and does not keep it. No test shows the answer that the
  gateway then gets.
- No scenario runs ExtProc against a PDP identifier with a path prefix. The page shows
  unit-test claims for it.
- An agent that acts as itself under an OPA Caller Policy. The decision gives such a denial the
  `subject_category` `agent`. No acceptance scenario shows it.
- A request that the gateway ends while the OPA policy runs, and a policy that raises an error
  or is too slow without a CEL Expression before it. Scenarios cover them; the page leaves
  them out.
- What ExtProc answers when the CEL Expression of the Caller Policy rejects its lookup.

## Sources

The behavior on this page was decided in `specs/054-authzen-delegation-pip/spec.md`,
`adrs/048-authzen-delegation-pip.md`, and `adrs/20261125-155107-compose-local-oauth-issuer.md`.
The `granted_capabilities` member and the denials for a capability that is no longer offered
come from `specs/20261127-140720-capability-model/spec.md` and
`adrs/20261127-190555-capability-model.md`.
The answers for an agent that acts as itself and the `subject_category` member come from
`specs/20261218-123735-agent-token-exchange/spec.md` and
`adrs/20261218-132438-agent-subject-token-exchange.md`.
The Caller Policy comes from `specs/20261211-123753-opa-token-exchange/spec.md` and
`specs/20261223-080512-cel-opa-policy-type/spec.md`, with
`adrs/20261211-131810-opa-token-exchange-authorization.md` and
`adrs/20261223-081718-cel-opa-policy-type.md`; its scenarios are in
`tests/e2e/opa_token_exchange_authorization_test.go` and `tests/e2e/cel_opa_policy_test.go`.
The contract is `api/enduser/openapi.yaml`. The settings are in `docs/configuration.md` and
`examples/config/extproc-grant-context.yaml`. The scenarios are in
`tests/e2e/authzen_delegation_*_test.go`, `tests/e2e/grant_context_journey_test.go`,
`tests/e2e/capability_policy_journey_test.go`, `tests/e2e/agent_subject_exchange_denial_test.go`, and
`tests/e2e/extproc/grant_context_startup_test.go`, with the policies
`tests/e2e/fixtures/policies/grant_context_canonical.rego` and
`tests/e2e/fixtures/policies/capability_input_capture.rego`. The unit tests are in
`internal/adapters/http/enduser/`, `internal/extproc/config/`, and `internal/extproc/grantcontext/`.
