---
title: "Tool approvals"
description: Living specification of how a user approves or denies one tool call of an agent, once, for a session, or permanently, and how the gateway learns the decision. Every example on this page is checked against tests.
---

# Tool approvals

Some tool calls are too sensitive to run on a standing grant alone. For those calls a person
decides. This page describes that decision in the order Alice meets it: the request appears, she
reviews it, she approves or denies it, and later she can take a lasting decision back.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

Alice (`alice@example.com`) works with the agent *Code Assistant*. The agent calls tools on an
MCP server through a **gateway**. The gateway is the only party that sees each tool call. A
policy in the gateway gives one of three answers for a call: allow, deny, or `approval_required`.
How to write that policy is the subject of the page "Gateway policy authorization".

The broker keeps one **ToolApproval** for each decision that Alice is asked to make. A
ToolApproval is [`pending`](assert:tool-approvals.create.pending "response.body.data.status"), [`approved`](assert:tool-approvals.approve.once "response.body.data.status"), or [`denied`](assert:tool-approvals.deny.once "response.body.data.status"). It belongs to one user and one agent.

Three kinds of caller use the approval API, and each proves a different thing:

| Caller | Proof | What it may do |
|---|---|---|
| The gateway, for one user's tool call | Alice's subject token and the gateway's client assertion | Create a pending ToolApproval |
| The gateway, for itself | Its client assertion | Read the snapshot of all approvals |
| The gateway, after it used an approval | Alice's subject token | Consume a one-time approval |
| Alice's browser | The authenticated user | Read, approve, deny, revoke, and list her own approvals |

In the exchanges below, `X-Remote-User` carries the authenticated user. `Authorization` carries a
bearer token: the subject token, or on the snapshot call the client assertion. The evidence
recorder removes its value.

## The gateway asks for a decision

The Code Assistant calls [`create_pull_request`](assert:tool-approvals.create.pending "request.body.tool_name") for the repository [`acme/app`](assert:tool-approvals.create.pending "request.body.arguments.repo"). The policy answers
`approval_required`, and the gateway knows no approval that covers the call. The gateway asks the
broker for a pending ToolApproval: `example:tool-approvals.create.pending`

```http example="tool-approvals.create.pending"
POST /api/approvals HTTP/1.1
Authorization: …
X-Client-Assertion: …
Content-Type: application/json

{
  "metadata": {
    "mcp_session_id": "mcp-123",
    "agent_session_id": "sess-xyz",
    "tool_invocation_id": "inv-abc",
    "description": "Create a pull request in acme/app"
  },
  "tool_name": "create_pull_request",
  "arguments": {
    "repo": "acme/app",
    "title": "Fix bug"
  }
}

HTTP/1.1 201 Created

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "status": "pending",
    "approval_url": "http://localhost:8000/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "created_at": "2026-10-30T09:00:00Z"
  }
}
```

The body names no user and no agent. The broker takes both from the subject token, so a gateway
cannot ask in the name of a user whose token it does not hold. Without a subject token the broker
answers [`401`](assert:tool-approvals.create.subject-token-required "response.status"). `example:tool-approvals.create.subject-token-required` With a subject token but an
invalid client assertion it also answers [`401`](assert:tool-approvals.create.client-assertion-required "response.status"). `example:tool-approvals.create.client-assertion-required`

Agents retry. A second request for the same user, agent, tool, and arguments returns the same
pending ToolApproval, not a second one. `example:tool-approvals.create.idempotent`

The broker limits the new requests for one user and agent in two ways: how many it accepts in
one minute, and how many can be pending at the same time. Above a limit it creates nothing. A
retry of a pending request returns that request and does not count. `example:tool-approvals.limits.create`

### What the agent receives

The tool call does not reach the MCP server. The gateway answers the agent with a JSON-RPC error
with the code `-32042`. The error carries one URL: the `approval_url` of the pending
ToolApproval. `example:tool-approvals.gateway.elicitation` The agent shows that link to Alice.

The gateway never invents a link. If the broker cannot create the ToolApproval, the gateway
denies the call with [`403`](assert:tool-approvals.gateway.create-fails "facts.status"). `example:tool-approvals.gateway.create-fails` A policy answer of
`ciba_required` is [also denied](assert:tool-approvals.gateway.ciba-denied "facts.status == 403"), and [no ToolApproval is created](assert:tool-approvals.gateway.ciba-denied "facts.approvals_created == 0"). `example:tool-approvals.gateway.ciba-denied`
When the broker answers `429` because a limit is reached, the gateway [denies the call](assert:tool-approvals.gateway.rate-limited "facts.proceed == false") and tells
the agent to [retry shortly](assert:tool-approvals.gateway.rate-limited "facts.reason.endsWith('retry shortly')"). `example:tool-approvals.gateway.rate-limited`

A tool call inside a JSON-RPC batch gets no link either. The gateway denies the batch with [`403`](assert:tool-approvals.gateway.batch "facts.status"),
asks for a standalone call, and [creates no ToolApproval](assert:tool-approvals.gateway.batch "facts.approvals_created == 0"). `example:tool-approvals.gateway.batch`

## Alice reviews the request

The link opens the approval page. The page reads the ToolApproval as Alice: `example:tool-approvals.review.detail`

```http example="tool-approvals.review.detail"
GET /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b HTTP/1.1
X-Remote-User: alice@example.com

HTTP/1.1 200 OK

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "principal": "alice@example.com",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "agent_display_name": "Code Assistant",
    "mcp_session_id": "mcp-123",
    "agent_session_id": "sess-xyz",
    "tool_invocation_id": "inv-abc",
    "tool_name": "create_pull_request",
    "arguments": {
      "repo": "acme/app",
      "title": "Fix bug"
    },
    "tool_pattern": "create_pull_request",
    "params_pattern": {
      "repo": "acme/app",
      "title": "Fix bug"
    },
    "pattern_preview": "create_pull_request(repo=acme/app,title=Fix bug)",
    "description": "Create a pull request in acme/app",
    "risk_level": "critical",
    "status": "pending",
    "persistence": null,
    "consumed": false,
    "approval_url": "http://localhost:8000/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "created_at": "2026-10-30T09:00:00.000000000Z",
    "expires_at": "2026-10-30T09:10:00.000000000Z"
  }
}
```

Three details are worth noticing:

- `agent_display_name` comes from the agent's registration. Alice sees [a name](assert:tool-approvals.review.detail "response.body.data.agent_display_name == 'Code Assistant'"), not a UUID.
- `tool_pattern` and `params_pattern` say which later calls an approval of this request covers.
  A new request covers exactly the reviewed call.
- In this scenario the gateway sent the risk level [`dangerous`](assert:tool-approvals.review.detail "request.body.risk_level where request.method == 'POST'"). The broker stores it as
  [`critical`](assert:tool-approvals.review.detail "response.body.data.risk_level").

The page shows the agent, the description, the tool with each argument, the session identifiers,
and the risk. `example:tool-approvals.page.pending-review` The screenshots on this page come from
the browser suite, which uses the user `user@example.com` and an agent named *Test Agent Valid*.

![Approval page with a pending request, the tool arguments, and the three choices](../../tests/e2e/screenshots/approval_pending_review.png)

### Only the owner can decide, and only in time

Bob cannot approve a request that was made for Alice. The broker answers [`403`](assert:tool-approvals.approve.other-user "response.status where last") Forbidden with
the message "[you do not have access to this approval](assert:tool-approvals.approve.other-user "response.body.message where last")". `example:tool-approvals.approve.other-user`

A pending ToolApproval has an expiry time. In the detail above it is ten minutes after creation.
After that time the request is gone: `example:tool-approvals.review.expired`

```http example="tool-approvals.review.expired"
GET /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b HTTP/1.1
X-Remote-User: alice@example.com

HTTP/1.1 410 Gone

{
  "error": "gone",
  "message": "approval has expired"
}
```

The approval page then shows "Approval Expired" and offers no retry. `example:tool-approvals.page.expired`

![Approval page for an expired request](../../tests/e2e/screenshots/approval_expired_error.png)

For a link with an unknown ID, the page shows "Not Found". `example:tool-approvals.page.not-found`

![Approval page for an unknown approval ID](../../tests/e2e/screenshots/approval_not_found_error.png)

If the request was decided elsewhere while the page was open, a click on "Approve" shows
"Already Resolved". `example:tool-approvals.page.already-resolved`

## Alice approves

Alice chooses how long her approval lasts. The page calls this "Just this once", "For this
session", and "Always allow". The API calls it `persistence`:

```http example="tool-approvals.approve.once"
POST /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b/approve HTTP/1.1
X-Remote-User: alice@example.com
Content-Type: application/json

{
  "persistence": "once"
}

HTTP/1.1 200 OK

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "status": "approved",
    "persistence": "once",
    "approved_at": "2026-10-30T09:01:00Z"
  }
}
```

| `persistence` | What the gateway does with it |
|---|---|
| [`once`](assert:tool-approvals.approve.once "response.body.data.persistence") | It lets one matching call through. The next matching call needs a new decision. `example:tool-approvals.gateway.once-approval` |
| [`session`](assert:tool-approvals.approve.session "response.body.data.persistence where last") | It lets matching calls through in the agent session of the request. `example:tool-approvals.approve.session` `example:tool-approvals.gateway.session-approval` |
| [`permanent`](assert:tool-approvals.approve.permanent "response.body.data.persistence where last") | It lets matching calls through in any agent session, without asking the broker. `example:tool-approvals.approve.permanent` `example:tool-approvals.gateway.permanent-approval` |

A permanent approval has no end date, so the page warns Alice when she selects "Always allow". `example:tool-approvals.page.permanent-warning`

![Approval page with "Always allow" selected and the approval scope section](../../tests/e2e/screenshots/approval_permanent_warning.png)

### A lasting approval can cover more than the reviewed call

An approval for the exact arguments `repo=acme/app, title=Fix bug` would rarely match again. For
a session or permanent approval, Alice can therefore widen the arguments with a `params_pattern`.
The character `*` matches any text. Here she allows pull requests in every repository of `acme`,
with any title: `example:tool-approvals.scope.params-pattern`

```http example="tool-approvals.scope.params-pattern"
POST /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b/approve HTTP/1.1
X-Remote-User: alice@example.com
Content-Type: application/json

{
  "persistence": "permanent",
  "params_pattern": {
    "repo": "acme/*"
  }
}

HTTP/1.1 200 OK

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "status": "approved",
    "persistence": "permanent",
    "approved_at": "2026-10-30T09:01:00Z"
  }
}
```

An argument that the pattern does not name is not constrained. The rules are:

- Without `params_pattern`, the approval covers [exactly the reviewed arguments](assert:tool-approvals.scope.exact-default "response.body.data.params_pattern == response.body.data.arguments where last"). `example:tool-approvals.scope.exact-default`
- The pattern must cover the call that Alice reviewed. The pattern [`repo: other/*`](assert:tool-approvals.scope.non-covering "request.body.params_pattern.repo == 'other/*' where request.path.endsWith('/approve')") for a call to
  [`acme/app`](assert:tool-approvals.scope.non-covering "request.body.arguments.repo where request.path == '/api/approvals'") is rejected with [`422`](assert:tool-approvals.scope.non-covering "response.status where request.path.endsWith('/approve')") and [`invalid_pattern`](assert:tool-approvals.scope.non-covering "response.body.error where request.path.endsWith('/approve')"), and the request stays [pending](assert:tool-approvals.scope.non-covering "response.body.data.status where last"). `example:tool-approvals.scope.non-covering`
- Alice cannot widen the tool. A request with `tool_pattern` is rejected with [`400`](assert:tool-approvals.scope.tool-pattern-rejected "response.status where request.path.endsWith('/approve')"), and the
  request stays [pending](assert:tool-approvals.scope.tool-pattern-rejected "response.body.data.status where last"). `example:tool-approvals.scope.tool-pattern-rejected`
- A one-time approval cannot carry a pattern. `example:tool-approvals.scope.once-rejected`

On the approval page, Alice edits this under "Approval scope". The page shows a preview such as
`create_pull_request(repo=acme/*,title=Fix bug)` and stores what the preview says. `example:tool-approvals.page.parameter-scope`

### How a pattern is matched

The broker and the gateway match a call against a pattern with the same rules and the same test
vectors. `example:tool-approvals.match.vectors` `example:tool-approvals.gateway.match-vectors`

- A backslash makes the next character literal: `acme/\*` matches only the text `acme/*`.
- A call without an argument that the pattern names does not match.
- An argument value is compared as text. A string is taken as it is, the number `42` is `42`,
  `true` is `true`, and an object or array is its JSON text with sorted keys. `example:tool-approvals.match.canonical`

When several approvals match one call, the gateway uses the most specific one. An exact tool
name wins over a tool pattern with `*`. Next, the pattern that constrains more arguments wins,
and then the pattern with fewer `*`. Between equally specific approvals, the later decision wins. `example:tool-approvals.gateway.precedence`

## Alice denies

A denial needs no further choice: `example:tool-approvals.deny.once`

```http example="tool-approvals.deny.once"
POST /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b/deny HTTP/1.1
X-Remote-User: alice@example.com
Content-Type: application/json

{}

HTTP/1.1 200 OK

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "status": "denied",
    "denied_at": "2026-10-30T09:01:00Z"
  }
}
```

A plain denial answers this one request. If the agent tries the same call again, the gateway
receives a new [pending](assert:tool-approvals.deny.new-request "response.body.data.status where last") ToolApproval, and Alice is asked again. `example:tool-approvals.deny.new-request`
Alice can also deny with [`"persistence": "permanent"`](assert:tool-approvals.deny.permanent 'request.body.persistence == "permanent" where last'), and the broker records the denial as
[permanent](assert:tool-approvals.deny.permanent "response.body.data.persistence where last"). `example:tool-approvals.deny.permanent`

At the gateway, a permanent denial blocks the tool for that user and agent: with any arguments,
in any agent session, and even when an approval also matches. The gateway denies the call and
creates no ToolApproval. When the denial is gone from the snapshot, a call gets an approval link
again. `example:tool-approvals.gateway.permanent-denial` The denial does not reach another user,
another agent, or another tool, and a plain denial blocks nothing. `example:tool-approvals.gateway.denial-scope`

## A one-time approval is used once

When the gateway lets a call through on a [`once`](assert:tool-approvals.consume.once "response.body.data.persistence where request.path.endsWith('/approve')") approval, it tells the broker, with Alice's
subject token, that the approval is used. The broker marks it [consumed](assert:tool-approvals.consume.once "response.body.data.consumed where last"). `example:tool-approvals.consume.once`
Only the owner's subject token can do that: with Bob's token the broker answers [`403`](assert:tool-approvals.consume.owner "response.status where request.path.endsWith('/consume') && response.status != 200"). `example:tool-approvals.consume.owner`
A session or permanent approval cannot be consumed; the broker answers [`422`](assert:tool-approvals.consume.not-once "response.status where last"). `example:tool-approvals.consume.not-once`

The whole round trip with a real gateway looks like this: the first call returns the approval
link, the user approves once, the retried call reaches the MCP server, and the third call returns
a link again. `example:tool-approvals.gateway.one-time-journey` After the retried call, the
ToolApproval reads:

```http example="tool-approvals.gateway.one-time-journey"
GET /api/approvals/9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b HTTP/1.1

HTTP/1.1 200 OK

{
  "data": {
    "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
    "status": "approved",
    "persistence": "once",
    "consumed": true,
    "approved_at": "2026-10-30T09:01:00.000000000Z",
    "consumed_at": "2026-10-30T09:01:01.000000000Z",
    "…": "…"
  }
}
```

## Alice looks at her permanent decisions

The page "Tool Authorizations" lists Alice's pending requests and her permanent approvals. Each
permanent approval shows the agent, the tool, what the approval covers, and a "Revoke" action. `example:tool-approvals.authorizations.permanent-list`
Alice can also deny a pending request directly from this list. `example:tool-approvals.authorizations.deny-from-list`

![Tool Authorizations page with one permanent approval and its Revoke action](../../tests/e2e/screenshots/tool_authorizations_permanent_list.png)

The pending requests come from `GET /api/approvals/pending`, with the same fields as the detail
above. A decided request is [not in that list](assert:tool-approvals.pending.list "response.body.data.size() == 1 where last"). `example:tool-approvals.pending.list`
The list of permanent approvals comes from `GET /api/approvals/permanent`. `example:tool-approvals.permanent.list`
Alice revokes one with `POST /api/approvals/…/revoke`. The broker answers [`200`](assert:tool-approvals.permanent.revoke "response.status where last") OK, and the
ToolApproval is now [`denied`](assert:tool-approvals.permanent.revoke "response.body.data.status where last"). `example:tool-approvals.permanent.revoke`

With a real gateway, calls that passed on the permanent approval stop passing soon after the
revocation. `example:tool-approvals.gateway.revoke-journey`

## How the gateway learns about decisions

The gateway does not ask the broker on every tool call. It keeps a cache of approvals and reads
them from one endpoint. The answer is always a complete snapshot, grouped by user and agent. This
is the snapshot after the permanent approval with the pattern above: `example:tool-approvals.scope.params-pattern`

```http example="tool-approvals.scope.params-pattern"
GET /api/approvals?principal=alice@example.com HTTP/1.1
Authorization: …

HTTP/1.1 200 OK
ETag: "v…"

{
  "data": {
    "pairs": [
      {
        "principal": "alice@example.com",
        "agent_id": "550e8400-e29b-41d4-a716-446655440000",
        "approvals": [
          {
            "id": "9b2f6c1e-3a4d-4e5f-8a6b-7c8d9e0f1a2b",
            "tool_name": "create_pull_request",
            "arguments_hash": "…",
            "tool_pattern": "create_pull_request",
            "params_pattern": {
              "repo": "acme/*"
            },
            "status": "approved",
            "persistence": "permanent",
            "consumed": false,
            "approved_at": "2026-10-30T09:01:00.000000000Z"
          }
        ],
        "granted_permission_sets": {}
      }
    ]
  }
}
```

The snapshot holds what the gateway needs to match a call and nothing more: no arguments, no
description. The `ETag` is a version. The broker raises it on every change: here the creation was
version 2 and the approval is [version 3](assert:tool-approvals.scope.params-pattern "response.headers.etag.contains('v3')").

- The call needs the gateway's client assertion and no user. `example:tool-approvals.sync.snapshot`
  An invalid assertion gets [`401`](assert:tool-approvals.sync.client-assertion-required "response.status"). `example:tool-approvals.sync.client-assertion-required`
- The gateway sends the last version in `If-None-Match` and a wait time in `X-Long-Poll-Timeout`.
  The broker holds the request. If nothing changes in that time, it answers [`304`](assert:tool-approvals.sync.not-modified "facts.status") Not Modified. `example:tool-approvals.sync.not-modified`
- If Alice decides while the request waits, the broker answers at once with the new snapshot and
  a new `ETag`. `example:tool-approvals.sync.wake`
- Changes that follow each other within a short window wake a waiting request once, not once
  for each change. `example:tool-approvals.sync.coalesce`
- The gateway starts its first long-poll with the version it received at startup. `example:tool-approvals.gateway.long-poll-etag`

Because every answer is a full snapshot, the gateway replaces its cache with it. An approval that
is missing from the new snapshot is gone from the cache, so a revoked approval cannot survive
there. `example:tool-approvals.gateway.snapshot-replaces`

The long-poll can be a moment behind. Before the gateway creates a new pending ToolApproval, it
therefore reads the current approvals of that one user from the broker. `example:tool-approvals.gateway.read-before-create`

The gateway trusts its cache only for a limited time. If no answer from the broker arrived
within the configured maximum staleness, cached approvals no longer match. `example:tool-approvals.gateway.max-staleness`
The gateway then reads from the broker, and if that read fails, it denies the call. `example:tool-approvals.gateway.stale-cache`
The same applies at startup: the gateway starts when its first read fails, and it denies an
`approval_required` call while the broker stays unreachable. `example:tool-approvals.gateway.bootstrap-fails`

A session approval lives in the cache only while its agent session is active. After the
configured idle time without a call in that session, the gateway forgets the approval, and the
next call gets an approval link again. `example:tool-approvals.gateway.idle-session` `example:tool-approvals.gateway.idle-eviction`

## The Caller Policy guards the gateway's calls

A valid client assertion is not enough for the two calls that the gateway makes with it: the
creation of a ToolApproval and the read of the snapshot. The **Caller Policy** of token exchange
must also allow the gateway. The page
[Token exchange](token-exchange.md#a-policy-decides-which-gateways-may-exchange) describes this
policy, its three types, and the cast of the examples here: Alice (`alice@example.com`), the
agent `inventory-assistant`, and a gateway whose client assertion has the subject
`system:serviceaccount:gateway:agentgateway`.

The broker of the first example has the type `cel+opa`. The CEL Expression allows only this
gateway, and the Open Policy Agent (OPA) policy denies every request. The gateway asks for a
ToolApproval: `example:tool-approvals.caller-policy.both-stages`

```http example="tool-approvals.caller-policy.both-stages"
POST /api/approvals HTTP/1.1
Authorization: …
X-Client-Assertion: …
Content-Type: application/json

{
  "metadata": {
    "description": "Read inventory",
    "tool_invocation_id": "denied-by-opa"
  },
  "tool_name": "inventory.read",
  "arguments": {},
  "risk_level": "low"
}

HTTP/1.1 401 Unauthorized

{
  "error": "unauthorized",
  "message": "client assertion not authorized"
}
```

The read of the snapshot gets the same answer. An administrator then publishes a policy that
allows approval requests. A workload with a valid client assertion and the subject
`system:serviceaccount:sandbox:test-client` makes the two calls. The CEL Expression rejects it,
and both calls get the same
[`401`](assert:tool-approvals.caller-policy.both-stages "response.status where 'error' in response.body") with
[`unauthorized`](assert:tool-approvals.caller-policy.both-stages "response.body.error where 'error' in response.body"). The answer does not say which stage of the policy
rejected the call.

No rejected call creates a ToolApproval. The first snapshot that the gateway reads after the
new policy has
[0](assert:tool-approvals.caller-policy.both-stages "response.body.data.pairs.size() where response.status == 200 && response.headers.etag.contains('v1')")
pairs. The gateway then creates a ToolApproval and gets
[`201`](assert:tool-approvals.caller-policy.both-stages "response.status where request.method == 'POST' && !('error' in response.body)"), and the next snapshot holds this
ToolApproval and no other.

### What an OPA policy sees for these calls

An approval call names no service, and the broker reads no grant for it. The input of the OPA
policy has the `type` `tool_approval`, not `token_exchange`. Its `operation` is `create` or
`sync`. Its `context` has three members: `client_assertion`, `subject_token`, and `request`. For
the snapshot call, `subject_token` is empty. A policy therefore needs a rule for this type. The
policy of the scenario allows only this input, and the gateway creates a ToolApproval and reads
the snapshot. `example:tool-approvals.caller-policy.opa`

The administrator then publishes a policy that allows only the type `token_exchange`. The
creation and the read of the snapshot are refused with the error
[`unauthorized`](assert:tool-approvals.caller-policy.opa "response.body.error where request.path == '/api/approvals' && response.status == 401"). The read gets its answer at once, also when it
asks the broker to wait for a change. After the first policy is back, the snapshot and its
`ETag` are the same as before the denials. `example:tool-approvals.caller-policy.opa`

The Caller Policy does not guard the consumption of a one-time approval. That call proves
Alice's subject token and nothing about the gateway. With a policy that denies every request,
the gateway still consumes the ToolApproval that Alice approved, and the answer shows `consumed`
as
[`true`](assert:tool-approvals.caller-policy.opa "string(response.body.data.consumed) where last"). `example:tool-approvals.caller-policy.opa`

### A policy that cannot decide

When a stage of the policy fails, gives no usable answer, or needs too much time, the broker
does not treat this as a denial. The creation and the read of the snapshot get
[`503`](assert:tool-approvals.caller-policy.fault "response.status where request.path == '/api/approvals'") with the error
[`service_unavailable`](assert:tool-approvals.caller-policy.fault "response.body.error where request.path == '/api/approvals'"), and the broker creates nothing. `example:tool-approvals.caller-policy.fault`

## Not yet on this page

- The `429` answer of the broker itself when a creation limit is reached. Tests prove the limit
  inside the broker and the gateway's reaction to a `429`, not the HTTP answer.
- Permanent denials on the "Tool Authorizations" page.
- How several broker instances wake each other's waiting requests.
- What the gateway does when the broker's Caller Policy rejects its approval calls. The
  scenarios call the broker directly.

## Sources

The behavior on this page was decided in `specs/024-approval-api-ui/spec.md` and
`specs/026-extproc-approval-sync/spec.md`, with the `approval_required` decision from
`specs/020-extproc-opa-authorization/spec.md`. The binding decisions are
`adrs/018-approval-endpoint-auth-boundaries.md`, `adrs/035-shared-tool-pattern-matching.md`,
`adrs/036-extproc-approval-cache-and-gate.md`, and `adrs/014-long-poll-listen-notify.md`. The
Caller Policy of the gateway's calls comes from
`specs/20261211-123753-opa-token-exchange/spec.md` and
`specs/20261223-080512-cel-opa-policy-type/spec.md`, with
`adrs/20261211-131810-opa-token-exchange-authorization.md` and
`adrs/20261223-081718-cel-opa-policy-type.md`; its scenarios are in
`tests/e2e/opa_token_exchange_authorization_test.go` and `tests/e2e/cel_opa_policy_test.go`. The
contract is `api/enduser/openapi.yaml`. The scenarios are in `tests/e2e/approval_api_test.go`,
`tests/e2e/extproc_approval_journey_test.go`, `tests/e2e/extproc/approval_sync_test.go`,
`tests/e2e/frontend/approval_ui_test.go`, and `tests/e2e/frontend/tool_authorizations_test.go`.
Unit tests under `internal/domain/approval/` and `internal/extproc/approval/` prove the limits,
the matching rules, and the cache rules.
