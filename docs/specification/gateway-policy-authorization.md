---
title: "Gateway policy authorization"
description: Living specification of how a platform operator allows or denies a request at the gateway, such as one MCP tool call, with an Open Policy Agent policy. Every example on this page is checked against tests.
---

# Gateway policy authorization

An agent reaches a tool server through a gateway. The **ExtProc** service sits in that gateway and
exchanges the agent's token for one that the tool server accepts. A platform operator can make
ExtProc ask a policy first: may this request go through at all? This page describes that policy
check in the order an operator meets it.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and names its type:
"e2e test" for an acceptance scenario, "integration test", or "unit test". `just living-docs` runs those tests and fails when the page and the gateway disagree.
The tests of this capability record outcomes, not HTTP exchanges, so this page has no compared
exchange blocks. The policy and the input document shown below are illustrations that the check
does not compare.
:::

## The cast

A platform operator runs the gateway in front of two MCP servers, `github-mcp` and
`salesforce-mcp`. The operator writes the policy in Rego, the language of Open Policy Agent (OPA).

Alice (`alice@example.com`) uses the agent *Research Assistant*. On the consent screen she granted
it the permission set `github-read`. The agent calls MCP tools such as `list_repositories`,
`create_issue`, and `delete_repository`.

## Turning the policy check on

Policy evaluation is off by default. The operator turns it on in the ExtProc configuration and
names one policy source: a local Rego file, or an OPA configuration file that lets OPA pull
policy bundles.

```yaml
authorization:
  enabled: true
  policy:
    path: "/etc/extproc/policy.rego"
    package: "aib.extproc.authz"
    decision: "result"
  default_decision: "deny"
  evaluation_timeout: 100ms
  max_body_size: 1048576
```

With a local Rego file, ExtProc compiles the policy when it starts and applies it to every
request. A read-only tool call is forwarded, and a destructive one is answered with [`403`](assert:gateway-policy-authorization.policy.allow-and-deny "facts.status") and
[the reason that the policy gave](assert:gateway-policy-authorization.policy.allow-and-deny "facts.body.contains('tool is destructive')"). `example:gateway-policy-authorization.policy.allow-and-deny`

ExtProc refuses to start with a policy that it cannot use. A Rego file with a syntax error stops
the start, and the error names the file. `example:gateway-policy-authorization.configuration.invalid-policy`
A path that does not exist also stops the start. `example:gateway-policy-authorization.configuration.missing-policy-file`
An operator therefore learns about a broken policy at deployment, not from the first denied
request.

The two sources exclude each other. A configuration that sets both `policy.path` and
`policy.config_file` fails validation. `example:gateway-policy-authorization.configuration.one-source`

### Policy bundles

With `policy.config_file`, OPA loads the policy as its own configuration says, for example from
a bundle. ExtProc then decides requests with the bundle's policy. `example:gateway-policy-authorization.configuration.opa-config-file`

A bundle server can be unreachable when ExtProc starts. ExtProc still starts, and OPA keeps
trying. Until the bundle arrives there is no policy, so every request gets [`403`](assert:gateway-policy-authorization.configuration.bundle-unavailable "facts.status"). When the bundle
loads, the same request is forwarded. `example:gateway-policy-authorization.configuration.bundle-unavailable`

### When the check is off

With `authorization.enabled: false`, ExtProc does not ask for the request body. It exchanges the
token in the headers phase and the request goes on, exactly as it does in a deployment that never
configured a policy. `example:gateway-policy-authorization.configuration.disabled` The page
"Gateway token exchange" describes that exchange.

## What the policy sees

For each request, ExtProc builds one input document and gives it to the policy. The policy reads
it as `input`. The document has four parts:

- The HTTP request, in the layout of the OPA Envoy plugin: `input.attributes.request.http` with
  method, path, headers, and the raw body, plus `input.parsed_body`.
- `input.type`, which tells the policy what kind of request this is.
- `input.mcp`, the MCP part.
- `input.context`, what the broker said about the grant: the grant of a user, or the grant of
  an agent that acts as itself.

The gateway tells ExtProc which protocol a route carries. ExtProc does not guess it from the
body. For the protocol `mcp`, the kind of request decides the shape of `input.mcp`:

| Request | `input.type` | What `input.mcp` holds |
|---|---|---|
| `tools/call` | `mcp_tool_call` | `tool_name`, `arguments`, `target_server_name`, and `session_id` when the request has one |
| Another method, such as `initialize` | `mcp_method` | `method`, `params`, `target_server_name` |
| No body, such as the `GET` that opens a stream | [`mcp_headers_only`](assert:gateway-policy-authorization.input.session-id-headers-only "facts.type") | `target_server_name`, and `session_id` when the request has one |

A policy can match on the tool name and on single arguments of a tool call. `example:gateway-policy-authorization.input.tool-call`
It can match on the method and its parameters for other MCP methods. `example:gateway-policy-authorization.input.method`
A request without a body is evaluated too, in the headers phase, and it carries the target server
name. `example:gateway-policy-authorization.input.headers-only`

`input.mcp.session_id` is the value of the request header `Mcp-Session-Id`. A tool call
[carries it](assert:gateway-policy-authorization.input.session-id-tool-call "facts.session_id == 'mcp-session'"), `example:gateway-policy-authorization.input.session-id-tool-call`
and [so does a request without a body](assert:gateway-policy-authorization.input.session-id-headers-only "facts.mcp.session_id == 'sess-abc123'"). `example:gateway-policy-authorization.input.session-id-headers-only`

For any other protocol, `input.type` is `unknown` and there is no MCP part. The policy can still
decide on the raw body in `input.attributes.request.http.body`. `example:gateway-policy-authorization.input.unknown-protocol`

This is the input for Alice's agent calling `create_issue` on `github-mcp`, shortened. It is an
illustration built from the test fixtures; the check does not compare it.

```json
{
  "attributes": {
    "request": {
      "http": {
        "method": "POST",
        "headers": { "authorization": "Bearer …" },
        "body": "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"create_issue\",\"arguments\":{\"title\":\"Bug\",\"repo\":\"acme/app\"}}}"
      }
    }
  },
  "type": "mcp_tool_call",
  "mcp": {
    "jsonrpc": "2.0",
    "method": "tools/call",
    "id": 1,
    "tool_name": "create_issue",
    "arguments": { "title": "Bug", "repo": "acme/app" },
    "target_server_name": "github-mcp"
  },
  "context": {
    "granted_permission_sets_available": true,
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440001": ["22222222-2222-2222-2222-222222222222"]
    }
  }
}
```

### One policy for several MCP servers

`input.mcp.target_server_name` is the name that the gateway gives the MCP server of the route. It
is not part of the MCP message. With it, one policy can hold different rules for different
servers. Under a policy that allows tool calls only on `github-mcp`, a call of
`list_repositories` on `github-mcp` is forwarded. `example:gateway-policy-authorization.target-server.allowed`
The same call on `salesforce-mcp` gets [`403`](assert:gateway-policy-authorization.target-server.denied "facts.status"). `example:gateway-policy-authorization.target-server.denied`

### What the user granted

When ExtProc exchanges the token, the broker also returns the user's `granted_permission_sets`:
for each permission set that the user granted to this agent, the third-party services that the
grant includes. ExtProc copies this into `input.context`, so that a policy can allow a tool only
when the user granted the matching permission set.

`input.context.granted_permission_sets_available` says whether the broker supplied that
information. A policy must check it first, because "the user granted nothing" and "the broker did
not say" are different facts. The test policy shows the three cases. With a grant that includes
the required service, the tool is allowed. With an empty grant, it is denied as
"[required permission set missing](assert:gateway-policy-authorization.permission-sets.policy "facts.empty_grant_reasons[0]")". Without the information, it is denied before the service check. `example:gateway-policy-authorization.permission-sets.policy`

Through the running service, a tool that the policy allows only with a grant for the service is
forwarded when the token exchange returned that grant. `example:gateway-policy-authorization.permission-sets.granted`
Through a real gateway, the same kind of tool is denied when the broker omits the grant. `example:gateway-policy-authorization.permission-sets.unavailable`

This policy is the test fixture behind several examples on this page. It is an illustration; the
check does not compare it.

```rego
package aib.extproc.authz

import rego.v1

default result := {"action": "deny", "reasons": ["tool is not permitted"]}

github_issues_service := "22222222-2222-2222-2222-222222222222"

granted(service_id) if {
	input.context.granted_permission_sets_available
	some permission_set_id
	service_id in input.context.granted_permission_sets[permission_set_id]
}

result := {"action": "allow"} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "list_repositories"
	granted(github_issues_service)
}

result := {"action": "approval_required", "approval_context": {"description": "Approval required for create_issue", "risk_level": "medium"}} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "create_issue"
	granted(github_issues_service)
}

result := {"action": "deny", "reasons": ["github-full permission set is required"]} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "delete_repository"
}

result := {"action": "ciba_required", "reasons": ["CIBA is deferred"]} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "elevated_action"
}
```

### Which capabilities the user granted

A permission set can bundle several capabilities, and a user can grant only some of them. A
policy that must know exactly what the agent may do needs the capabilities. ExtProc supplies
them when the operator turns on the **grant-context resolver**, which
[Delegation lookup](delegation-lookup.md) describes. ExtProc then asks the broker what the user
delegated before each policy decision. `input.context.granted_capabilities` lists each capability
that the grant holds one time, with its UUID and its canonical ID, in the order of the canonical
IDs.

A second cast shows this. Alice uses the agent *Workspace Assistant* to call tools of a Google
MCP server. An administrator defined four capabilities: `google-calendar-view`,
`google-calendar-edit`, `google-drive-view`, and `google-drive-share`. Alice's grant holds the
two calendar capabilities. For a call of `calendar_create_event`, the policy input contains
exactly this list. `example:gateway-policy-authorization.capabilities.mapped-tool`
The UUIDs here are synthetic, and the check does not compare the document.

```json
{
  "context": {
    "granted_capabilities": [
      {"id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit"},
      {"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view"}
    ]
  }
}
```

The sample policy `examples/policies/capability-tool-map.rego` maps each tool to the canonical
ID of one capability. It allows a tool call only when the grant holds that capability, and it
denies everything that no rule allows. This is a shortened extract; the check does not compare
it.

```rego
tool_capabilities := {
	"calendar_list_events": "google-calendar-view",
	"calendar_create_event": "google-calendar-edit",
	"drive_read_file": "google-drive-view",
	"drive_share_file": "google-drive-share",
}

granted_capability(canonical_id) if {
	some capability in input.context.granted_capabilities
	capability.canonical_id == canonical_id
}

allow contains {"action": "allow", "reason": "grant holds the tool's capability"} if {
	input.type == "mcp_tool_call"
	granted_capability(tool_capabilities[input.mcp.tool_name])
}

result := {"action": "allow"} if {
	count(allow) > 0
} else := {"action": "deny", "reasons": ["default deny: the grant does not hold the tool's capability"]}
```

With this policy and Alice's grant:

- `calendar_create_event` is mapped to `google-calendar-edit`, which the grant holds. The call
  is forwarded. `example:gateway-policy-authorization.capabilities.mapped-tool`
- `drive_share_file` is mapped to `google-drive-share`, which the grant does not hold. ExtProc
  answers the call itself with
  [`403`](assert:gateway-policy-authorization.capabilities.unheld-capability "facts.policy_denied_status") and
  [`access_denied`](assert:gateway-policy-authorization.capabilities.unheld-capability "facts.policy_denied_error").
  The call does not reach the MCP server. `example:gateway-policy-authorization.capabilities.unheld-capability`

Without the resolver, `input.context` has no `granted_capabilities` member. The sample policy
then finds no capability and denies each of its four tools with
[`403`](assert:gateway-policy-authorization.capabilities.resolver-off "facts.policy_denied_status"). `example:gateway-policy-authorization.capabilities.resolver-off`
An operator who deploys a policy like this one must turn the resolver on.

A policy that reads only `granted_permission_sets` does not depend on the resolver. Such a
policy gives the same decisions with the resolver on and with the resolver off: it allows a
tool whose permission set the user granted, and it denies a tool whose permission set the user
did not grant with
[`403`](assert:gateway-policy-authorization.capabilities.permission-sets-policy "facts.policy_denied_status"). `example:gateway-policy-authorization.capabilities.permission-sets-policy`

### Whether the subject is a user or an agent

An agent can call a tool for itself, without a user. The page "Gateway token exchange" shows
such a request. The broker then answers about the **Agent Grant**, which an administrator
wrote for the agent. `input.context.subject_category` tells the policy which case it has:
`human` for the agent of a user, and `agent` for an agent that acts as itself. ExtProc copies
the value from the broker's answer. It does not derive the value, and it sets no default.

A third cast shows this. The gateway stands in front of an issues MCP server of the service
*Platform*. An administrator defined the capabilities `platform-read` and `platform-write`.
The agent `triage-bot` holds an Agent Grant with `platform-read`. The agent `planner-bot` holds
an Agent Grant with both capabilities. Alex (`alex@example.com`) also uses `planner-bot` as a
user and granted it both capabilities.

The operator has one policy for users and agents. It maps each tool to one capability, and it
keeps the tool `issues.triage_queue` for agents. This is a shortened extract of the test
fixture; the check does not compare it.

```rego
tool_capabilities := {
	"issues.list": "platform-read",
	"issues.triage_queue": "platform-read",
	"issues.close": "platform-write",
	"issues.delete": "platform-write",
}

agent_only_tools := {"issues.triage_queue"}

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

needs_approval if {
	tool == "issues.delete"
	granted("platform-write")
}
```

**With the grant-context resolver**, the members come from the broker's permit for the Agent
Grant. `triage-bot` calls `issues.triage_queue`. The policy input has the `subject_category`
[`agent`](assert:gateway-policy-authorization.agent-subject.capability "facts.subject_category"),
the UUID of `triage-bot` as `agent.id`, and
[no `principal`](assert:gateway-policy-authorization.agent-subject.capability "facts.has_principal == false").
`granted_capabilities` has
[1](assert:gateway-policy-authorization.agent-subject.capability "facts.granted_capabilities.size()")
entry,
[`platform-read`](assert:gateway-policy-authorization.agent-subject.capability "facts.granted_capabilities[0].canonical_id").
The call is forwarded with the exchanged token. A call of `issues.close` needs
`platform-write`, which the Agent Grant does not hold. The policy denies it, and ExtProc
answers [`403`](assert:gateway-policy-authorization.agent-subject.capability "facts.refusal_status") with
[`access_denied`](assert:gateway-policy-authorization.agent-subject.capability "facts.refusal_error"),
the reason of the policy, and
[no `WWW-Authenticate` header](assert:gateway-policy-authorization.agent-subject.capability "facts.refusal_challenge == ''"). `example:gateway-policy-authorization.agent-subject.capability`

This is `input.context` for the first call, shortened. The UUIDs are synthetic, and the check
does not compare the document.

```json
{
  "context": {
    "subject_category": "agent",
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "triage-bot"},
    "grant": {"id": "aa0e8400-e29b-41d4-a716-446655440030", "updated_at": "2026-12-18T09:00:00Z"},
    "granted_capabilities": [
      {"id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read"}
    ]
  }
}
```

A scenario with a real broker shows that these members are those of the broker's permit. Its
policy allows a call only when four things are true: the `subject_category` is `agent`, there
is no `principal`, `agent.id` and `grant.id` are equal to two values that the test sends in
request headers, and the grant holds `platform-read`. With the UUID of `triage-bot` and the ID
of its Agent Grant in the headers, the call of `triage-bot` is forwarded, and the broker records
[1](assert:gateway-policy-authorization.agent-subject.broker-permit "facts.broker_exchanges") exchange. With the UUID of
`planner-bot` in the header, the same call gets
[`403`](assert:gateway-policy-authorization.agent-subject.broker-permit "facts.other_agent_status"). `example:gateway-policy-authorization.agent-subject.broker-permit`
The agent in the input is thus the agent of the permit, not an agent that a request names.

**Without the resolver**, the members come from the token exchange. For a tool call of
`planner-bot`, the policy input has the `subject_category`
[`agent`](assert:gateway-policy-authorization.agent-subject.resolver-off "facts.subject_category"),
[the availability flag](assert:gateway-policy-authorization.agent-subject.resolver-off "facts.granted_permission_sets_available == true"),
the `granted_permission_sets` of the Agent Grant, and no `principal`. A request without a body
is different. The policy runs before the exchange there, so the input has
[no `subject_category`](assert:gateway-policy-authorization.agent-subject.resolver-off "facts.header_only_has_subject_category == false"). `example:gateway-policy-authorization.agent-subject.resolver-off`
A rule that needs `subject_category == "agent"` does not match such a request. A policy must
not read a missing `subject_category` as `human`.

**A request of a user keeps every member that it had.** It only gains the `subject_category`
[`human`](assert:gateway-policy-authorization.agent-subject.human-unchanged "facts.subject_category").
With the resolver, the input for Alex has the `principal`
[`alex@example.com`](assert:gateway-policy-authorization.agent-subject.human-unchanged "facts.principal"),
the agent, and the grant. Without the resolver, it has
[3](assert:gateway-policy-authorization.agent-subject.human-unchanged "facts.resolver_off_members")
members: the availability flag, `granted_permission_sets`, and `subject_category`. In both
cases Alex's call of `issues.close` is forwarded with the token of Alex's own session. `example:gateway-policy-authorization.agent-subject.human-unchanged`

## What the policy answers

ExtProc reads one document from the policy, by default `result` in the package
`aib.extproc.authz`. Its `action` is one of four values.

| `action` | What the gateway does |
|---|---|
| `allow` | Forwards the request with the exchanged token. |
| `deny` | Answers [`403`](assert:gateway-policy-authorization.decisions.deny-body "facts.status"). The body carries [the policy's `reasons`](assert:gateway-policy-authorization.decisions.deny-body "facts.body.contains('tool is destructive')"). |
| `approval_required` | Asks the user to approve this tool call. |
| `ciba_required` | Answers [`403`](assert:gateway-policy-authorization.decisions.ciba-required "facts.status"). This action is not supported yet. |

Allow and deny are shown above. `example:gateway-policy-authorization.policy.allow-and-deny`
The body of a denial is JSON with the error code [`access_denied`](assert:gateway-policy-authorization.decisions.deny-body "facts.body.contains('access_denied')") and [the reasons of the policy](assert:gateway-policy-authorization.decisions.deny-body "facts.body.contains('tool is destructive')"). `example:gateway-policy-authorization.decisions.deny-body`

For `approval_required`, the gateway does not forward the call. It creates a pending
[**ToolApproval**](assert:gateway-policy-authorization.decisions.approval-required "facts.approvals_created == 1") at the broker and answers the agent itself. `example:gateway-policy-authorization.decisions.approval-required`
The page "Tool approvals" describes that answer and the rest of the flow. It needs the tool approval settings of ExtProc.

An approval needs a user who can give it. An agent that acts as itself has none. In the cast
of [Whether the subject is a user or an agent](#whether-the-subject-is-a-user-or-an-agent), the
policy answers `approval_required` for `issues.delete`. `planner-bot` calls that tool for
itself, and the policy input has the `subject_category`
[`agent`](assert:gateway-policy-authorization.agent-subject.no-approval "facts.subject_category").
ExtProc answers [`403`](assert:gateway-policy-authorization.agent-subject.no-approval "facts.refusal_status") with
[`access_denied`](assert:gateway-policy-authorization.agent-subject.no-approval "facts.refusal_error")
and [no `WWW-Authenticate` header](assert:gateway-policy-authorization.agent-subject.no-approval "facts.refusal_challenge == ''"),
creates
[0](assert:gateway-policy-authorization.agent-subject.no-approval "facts.approvals_created")
approvals, and forwards nothing. `example:gateway-policy-authorization.agent-subject.no-approval`
A rule that requires an approval therefore needs no condition on `subject_category`.
Without them, `approval_required` is denied with [`403`](assert:gateway-policy-authorization.decisions.approval-without-gate "facts.status") and the reason
"[approval_required is not yet supported](assert:gateway-policy-authorization.decisions.approval-without-gate "facts.body.contains('approval_required is not yet supported')")". `example:gateway-policy-authorization.decisions.approval-without-gate`

A policy can already return `ciba_required`, but the gateway denies it with [`403`](assert:gateway-policy-authorization.decisions.ciba-required "facts.status") and
[creates no approval](assert:gateway-policy-authorization.decisions.ciba-required "facts.approvals_created == 0"). `example:gateway-policy-authorization.decisions.ciba-required` The reason is
"[ciba_required is not yet supported](assert:gateway-policy-authorization.decisions.ciba-reason "facts.reasons[0]")", and ExtProc logs a warning that names the action. `example:gateway-policy-authorization.decisions.ciba-reason`

## When in doubt, the answer is no

The policy check never lets a request through because something went wrong.

- **No decision.** A policy that defines no `result` for a request [denies it](assert:gateway-policy-authorization.fail-closed.undefined-result "facts.action == 'deny'"). `example:gateway-policy-authorization.fail-closed.undefined-result`
  Through a real gateway, a tool that no rule of the policy mentions gets `403`. `example:gateway-policy-authorization.policy.default-deny`
- **Timeout.** An evaluation that takes longer than `evaluation_timeout` denies the request with
  [`403`](assert:gateway-policy-authorization.fail-closed.timeout "facts.status"), and the body says "[evaluation timeout](assert:gateway-policy-authorization.fail-closed.timeout "facts.body.contains('evaluation timeout')")". `example:gateway-policy-authorization.fail-closed.timeout`
- **No protocol.** When the gateway does not say which protocol the route carries, ExtProc
  answers [`403`](assert:gateway-policy-authorization.fail-closed.missing-protocol "facts.status"). It neither evaluates the policy nor exchanges the token. `example:gateway-policy-authorization.fail-closed.missing-protocol`
- **No server name.** An MCP request without the gateway's server name gets [`403`](assert:gateway-policy-authorization.fail-closed.missing-server-name "facts.status") in the headers
  phase, before the body is read. `example:gateway-policy-authorization.fail-closed.missing-server-name`

- **Body too large.** A body longer than `max_body_size` bytes gets [`403`](assert:gateway-policy-authorization.fail-closed.body-too-large "facts.status") with the error code
  [`request_too_large`](assert:gateway-policy-authorization.fail-closed.body-too-large "facts.body.contains('request_too_large')"). The policy is not evaluated. `example:gateway-policy-authorization.fail-closed.body-too-large`
- **Ambiguous message.** JSON lets a message repeat a member, or add one that differs only in
  upper and lower case, such as `arguments` and `Arguments`. The policy and the MCP server could
  then read different tool calls. Such a message gets [`403`](assert:gateway-policy-authorization.fail-closed.ambiguous-members "facts.status"), alone or in a batch, and the policy
  is [not evaluated](assert:gateway-policy-authorization.fail-closed.ambiguous-members "facts.policy_calls == 0"). `example:gateway-policy-authorization.fail-closed.ambiguous-members`

The rules about protocol and server name mean that a route which the operator forgot to
configure fails visibly. It cannot slip past a rule that is written for one server.

## Batch requests

An MCP body can be a JSON array of several JSON-RPC messages. ExtProc evaluates the policy [once for each message](assert:gateway-policy-authorization.batch.all-allowed "facts.evaluated_tool_names.size() == 2"), with that message's own tool name and body. When every message is allowed, the
whole batch is forwarded unchanged. `example:gateway-policy-authorization.batch.all-allowed`

When the policy denies any message, the whole batch gets one [`403`](assert:gateway-policy-authorization.batch.any-denied "facts.status"). Its body lists
[the reasons of every denied message](assert:gateway-policy-authorization.batch.any-denied "facts.body.contains('denied tool: delete_repo') && facts.body.contains('denied tool: drop_db')"). `example:gateway-policy-authorization.batch.any-denied`

A batch cannot ask the user for approval. When a message in a batch evaluates to
`approval_required`, the batch gets [`403`](assert:gateway-policy-authorization.batch.approval-required "facts.status") with a reason that tells the agent to send that tool
call as a [standalone](assert:gateway-policy-authorization.batch.approval-required "facts.body.contains('standalone')") request. [No approval is created](assert:gateway-policy-authorization.batch.approval-required "facts.approvals_created == 0"). `example:gateway-policy-authorization.batch.approval-required`

## The audit log

ExtProc writes one structured log entry, "opa authorization decision", for each evaluation. The
entry belongs to the trace of the request, so an operator can find it from the trace ID. `example:gateway-policy-authorization.audit.decision-log`
The entry has the fields `action`, `reasons`, `tool_name`, `method`, `protocol`,
`target_server_name`, `duration_ms`, and `result_code`.

The log entry and the trace span describe the decision, not the request. They carry the tool name
and the target server name. They do not carry request headers, the request body, or free text
from the request. `example:gateway-policy-authorization.audit.no-request-content`

## Not yet on this page

- The remaining fields of the input document: `parsed_path`, `parsed_query`, `truncated_body`,
  and `version`. No test reads them.
- The exact JSON of a `403` answer, the settings `policy.package` and `policy.decision` with
  other values than the defaults, and how OPA masks tokens in its own decision logs.
- Changing a local Rego file while ExtProc runs.
- The approval flow after `approval_required`: see "Tool approvals". The token exchange itself:
  see "Gateway token exchange".
- Two examples need Docker and a real gateway: the default deny for an unmatched tool and the
  denial when the broker omits the granted permission sets.
- For an agent that acts as itself: a request without a body when the grant-context resolver
  is on, and a broker answer with a `subject_category` that ExtProc does not know. Unit tests
  in `internal/extproc/server/agent_subject_test.go` and
  `internal/extproc/grantcontext/agent_subject_test.go` cover the second case; no scenario
  shows the answer that the gateway then gives.
- An answer from a broker version that sends no `subject_category`.

## Sources

The behavior on this page was decided in `specs/020-extproc-opa-authorization/spec.md`,
`specs/044-extproc-opa-mcp-target-server/spec.md`, `specs/026-extproc-approval-sync/spec.md`,
`specs/019-permission-sets/spec.md`, `specs/20261127-140720-capability-model/spec.md`,
User Story 3 of `specs/20261218-123735-agent-token-exchange/spec.md`,
`adrs/028-opa-extproc-authorization.md`, `adrs/20261127-190555-capability-model.md`, and
`adrs/20261218-132438-agent-subject-token-exchange.md`. The
configuration example is `examples/config/extproc-opa-authorization.yaml`. The scenarios are in
`tests/e2e/extproc/opa_authorization_test.go`, `tests/e2e/extproc/approval_sync_test.go`,
`tests/e2e/extproc/opa_agentgateway_e2e_test.go`,
`tests/e2e/capability_policy_journey_test.go`,
`tests/e2e/extproc/agent_subject_gateway_test.go`, and
`tests/e2e/agent_subject_gateway_journey_test.go`. The tests are in
`internal/extproc/server/server_test.go`, `internal/extproc/authorization/authorizer_test.go`,
`internal/extproc/authorization/input_builder_test.go`, and
`internal/extproc/authorization/authorizer_safety_test.go`. The policy fixtures are in
`tests/e2e/extproc/fixtures/policies/` and `tests/e2e/fixtures/policies/`. The sample policy is
`examples/policies/capability-tool-map.rego`.
