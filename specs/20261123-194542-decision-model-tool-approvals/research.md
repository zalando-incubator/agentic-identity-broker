# Research: Design Decisions for Decision Model Assessment

**Date**: 2026-11-24

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

This document records the design decisions of the planning phase. The guidance about decision
models is in [decision-model-research.md](decision-model-research.md) (`R-01` to `R-20`). This
document refers to its own decisions as `D-01` to `D-19`.

The first version of this document used the code of this repository and published documentation
only. On 2026-11-24, Docker tests against agentgateway `v1.5.0` and `v1.7.0` replaced the
assumptions of D-02, D-03, and D-07 with observed results. Each decision states its evidence. The
section "Verification record" at the end gives the commands and the test files.

Decision identifiers are stable (`D-06`, `D-08` to `D-11`, and `D-13` are unused).

## D-01 — The assessment runs in the request-body phase of ExtProc

**Decision**: ExtProc assesses a call in the `approval_required` branch of `processRequestBody`
(`internal/extproc/server/server.go`). A new package `internal/extproc/assessment/`
contains the context builder, the model client, and the answer validation. The
sequence for one call is:

1. ExtProc evaluates the policy without an assessment.
2. If the result is `approval_required`, the gate looks for an existing human decision.
3. If no decision applies, ExtProc builds the context and sends one model request.
4. If the grant context of `adrs/048-authzen-delegation-pip.md` is enabled, ExtProc checks the permit deadline. If it has passed, ExtProc returns HTTP 503 and stops (FR-046).
5. ExtProc evaluates the policy again with `input.assessment`.
6. ExtProc applies the conditions for automatic approval.
7. The call proceeds, or the gate creates a pending approval with the description and the risk level of the policy, or ExtProc denies the call. Before it creates a pending approval, ExtProc checks the permit deadline again, as in step 4 (`048-authzen-delegation-pip` §10 requires the check before the approval gate). Then the gate matches the call again against the cache it holds, without a broker read: a held permanent denial denies the call also in stale state, and a matching approval applies as in `036-extproc-approval-cache-and-gate` only in fresh state (FR-042). Before a call proceeds automatically, ExtProc checks the permit deadline again, as in step 4.

The branch of today already checks the permit deadline via `grantContextExpired` before the first
evaluation and before the gate (`processRequestBody` in `internal/extproc/server/server.go`,
`048-authzen-delegation-pip` §3). The sequence keeps these checks. `048-authzen-delegation-pip`
§3 requires a check immediately before each policy evaluation with delegation input, thus
the second evaluation needs its own check. The fallback of FR-037 does not apply to an expired
permit, because `048-authzen-delegation-pip` permits no policy evaluation after the deadline.
HTTP 503 does not let the call proceed, thus SR-002 holds.

**Rationale**: The branch has all necessary data in scope: the parsed tool call, the target
server name, the principal, and the agent. The policy stays the only decision source. Calls that
the policy allows or denies cause no model request (FR-002).

**Consequence**: `Gate.Evaluate` (`internal/extproc/approval/gate.go`) does two tasks
today. It looks for an existing decision, and it creates the pending approval. The plan divides
it into two steps. This change is a refactoring without a behavior change (Phase 0).

**Alternatives considered**: A policy can call the model with `http.send`. This puts request
construction and untrusted text into each policy. It also removes the system conditions of FR-041
and cannot use the 100 ms evaluation timeout. An assessment in the broker is against the
direction of issue #206. A gateway webhook moves the policy contract out of this repository.

## D-02 — ExtProc learns tool definitions from `tools/list` responses

**Decision**: ExtProc reads the response body of each `tools/list` request that has a resolved
`target_server_name`. It keeps the stream state of these requests from the request phase to the
response phase. It copies each response chunk into a bounded buffer and returns the chunk to the
gateway without a change. At the end of the stream, it parses the result and stores each tool
definition in memory. The key is the definition partition of the listing, the target server name,
and the tool name as the client sees it.

The definition partition is a canonical local key of the authorization that produced the listing.
It has one of two forms:

- With the grant context of `048-authzen-delegation-pip` enabled, the partition is the principal, the agent UUID, the resource URI, the grant ID, the grant update time, the sorted granted capability IDs, and the sorted effective resource scopes of the permit on the stream. A changed capability, a reissued grant, or a new update time thus gives a new partition, also if the permission sets and the service IDs do not change.
- Without the grant context, the token exchange result names only the permission sets and their service IDs (`internal/domain/tokenexchange/service.go`). A capability change for the same service does not change these values. The partition is thus the principal, the agent UUID, the resource URI, and a local identifier that ExtProc gives each successful exchange result. A result from the token cache keeps its identifier. Each new exchange gets a new identifier and thus a new partition.

ExtProc keeps the partition in memory only, as the SHA-256 digest of its canonical JSON form. A
listing has a definition partition only after a successful token exchange on its stream, and with
the grant context enabled, only with a valid permit. ExtProc does not store a listing without
one. A call
uses the definition partition of its own token exchange. If ExtProc cannot build that partition, or no
definition of the tool has that partition, the status is `definition_missing`. A definition is never
used for a call with a different partition. The partition is not in the assessment context, the model
request, the policy input, or a signal.

The partition is not the `ExchangeResultBinding` of `048-authzen-delegation-pip` §10, and the
word "partition" keeps it apart from OAuth scopes and Capability Service Scopes. The binding
answers a different question: whether a stored provider result can serve a new permit. Thus it
exists only with the grant context, and it has no resource URI, grant ID, or capability IDs. A
partition answers which listing describes the tools for one authorization. It must separate two
listings in each case where the binding is equal (a reissued grant with the same update time, a
capability change, a second resource) and also without the grant context. The partition takes
the permit fields that the binding uses (principal, agent UUID, effective scopes, grant update
time) with the same normalization: sorted and de-duplicated. It adds the resource URI, the grant
ID, and the sorted, de-duplicated granted capability IDs.

The parser accepts `text/event-stream` and `application/json`. In an event stream, it uses the
`data` line of the JSON-RPC response that has the identifier of the request. It ignores unknown
result fields. A valid complete listing (no request cursor and no `nextCursor` in the response)
replaces the stored definitions of that target server, removing any previously stored tool that
the listing omits. A paginated listing (request cursor or `nextCursor` present) adds or replaces
only the tools on that page.

ExtProc removes all stored definitions of a target server in the definition partition of the
listing if a listing response is not usable. A
response is not usable with an error status, a content encoding, an oversized body, or a body
that ExtProc cannot parse. Calls to the tools of that server then have the status
`definition_missing` until a valid listing arrives. Thus, a
listing that ExtProc cannot read never keeps an old definition in use.
A single definition larger than its limit replaces the stored entry with a marker. A call to that
tool then has the status `context_too_large`.

**Evidence**: The Docker cases in
`tests/e2e/extproc/assessment_gateway_verification_test.go` ran the real ExtProc server behind a
real agentgateway container. The test MCP servers use `mcp-go`, as `mocks/mcp-server` does. Each
result below is the same for `v1.5.0` and `v1.7.0`, and for the MCP protocol versions
`2025-11-25` and `2026-07-28`, unless the table names a difference.

| Question | Observed result |
|---|---|
| Does ExtProc get the response body? | Yes. The gateway configuration sets no processing mode. |
| One gRPC stream for request and response? | Yes. The message kinds on one stream are `request_headers`, `request_body`, `response_headers`, `response_body`, `response_body`. |
| Content type at ExtProc | `text/event-stream`, also when the MCP server returns `application/json`. The gateway converts the response. |
| Event framing | One event: `event: message`, then one `data:` line with the JSON-RPC response. |
| Chunk sizes | One chunk with the full body, then one empty chunk with the end of the stream. A page of 100 tools gave one chunk of 70,298 bytes. |
| `Accept-Encoding: gzip` | The gateway sends `Accept-Encoding: gzip` to the server. A compressed server response arrives at ExtProc and at the client without `Content-Encoding` and in plain text. |
| Bytes at the client | Equal to the bytes that ExtProc returned, in each case. |
| Tool definition | The `description`, `inputSchema`, and `annotations` at ExtProc are equal to the definition that the server registered. |
| Pagination in `v1.5.0` | The server returned `nextCursor`, but the client and ExtProc got the first page without `nextCursor`. The tools after the first page are not visible. |
| Pagination in `v1.7.0` | `nextCursor` arrives. The second page arrives on its own stream with the next 100 tools. |
| One route with one MCP target | Tool names are not changed (`drive.share_file`). |
| One route with two MCP targets | Tool names have the target name as prefix (`drive_drive.share_file`, `wiki_wiki.read_page`). ExtProc sees the prefixed name in `tools/list` and in `tools/call`. The gateway removes the prefix before the call gets to the server. |

**Rationale**: ExtProc is in the path of each MCP request and gets the response body today
(`echoResponseBody`). The gateway configuration does not change. The `mcp_server` metadata value
is mandatory for MCP requests (`adrs/028-opa-extproc-authorization.md`, amendment of 2026-09-21).
Thus, each listing has one target server name. The prefix of the gateway keeps the tool names of
two targets on one route apart, and the names in `tools/list` and in `tools/call` agree.

**Risks**:

- A server can return a different listing for each user or each authorization (the MCP specification permits this). Thus, a definition applies only to calls with the same definition partition. Without the partition, the schema or description from the listing of one user could go into the context of a different user, and the policy would get answers about the wrong operation. Inside one partition, the latest listing applies (and a complete listing without cursors replaces stored definitions for that server in that partition), and the system does not report a change (D-18).
- Each definition partition learns its definitions from its own listing. A call of a user, an agent, or a grant that has no listing yet has the status `definition_missing` and waits for a person. A change of the grant version (with the grant context) or a new exchange result (without it) also starts a new partition. Each partition keeps its own copy of a definition, and all copies count toward the store limit.
- If an operator adds a second target to a route, the tool names of the first target get a prefix. Each tool of that route then has no definition until a new listing, and a policy rule for the old tool name does not apply. The calls wait for a person.
- On a route with two or more MCP targets, the target server name is the `mcp_server` value of the route. It is not the name of one server. The `server` section of the context thus names the route. The verification case "two targets on one route" used `mcp_server: 'workspace-mcp'` for two servers.
- After a start, an instance knows no definitions.
- agentgateway sends a full listing page in one gRPC message. The gRPC receive limit of ExtProc must thus cover `max_listing_bytes` ([contracts/assessment-configuration.md](contracts/assessment-configuration.md), "gRPC receive limit").
- The tests used `mcp-go` servers only. A server that sends the result as an event stream with other events before the result was not tested. The parser looks for the response with the request identifier and thus does not depend on the event sequence.

**Alternatives considered**: An ExtMCP guardrail processor gets parsed MCP data. But it needs a
second gRPC protocol and a second gateway configuration, and it also gets only the merged
listing. An active `tools/list` request from ExtProc needs credentials for each server and user.
A catalog of tool descriptions by the operator is not practical for hundreds of servers. The
stakeholder rejected it. The fallbacks of the first version of this decision are not necessary.

Operator-maintained server descriptions, replacement tool descriptions, and per-server
configuration exceptions (`servers` entries) are excluded for the same reason: MCP servers have
their own owners and release cycles, so per-server or per-tool metadata in operator configuration
drifts and needs ongoing maintenance. The `server` section contains only the target server name
from the gateway, the `tool` section has no author field (the server is always the author, as the
framing text states), and no `excluded` status exists. If an operator does not trust the
definitions of a server, the operator writes no automatic approval rule for its tools.

## D-03 — The decision request is plain JSON in the Decisions shape, with the context as text

**Decision**: ExtProc sends `POST <endpoint>` with a JSON body in the OpenAI Decisions shape. It
uses the existing `internal/extproc/httpclient` package and adds no SDK dependency. The input is
one user message with two `input_text` parts. The first part is the fixed framing. The second
part is the context as compact JSON text. The sections keep the sequence of FR-022. Inside a section,
the keys of a map are sorted, as the Go JSON encoder writes them. Thus, the same call always
gives the same text. The contract is in [contracts/decision-request.md](contracts/decision-request.md).

ExtProc sends no second attempt after an error. The deadline of the request is `request_timeout`.
ExtProc reads the credential file for each request and sends the value as a bearer token. TLS
uses the existing `oauth2.tls` settings. The existing rule for plaintext URLs applies
(`internal/extproc/config/validate.go:86`). That rule is one development setting for each
outbound endpoint. It does not examine the host, and the spec does not add a rule for local
hosts.

**Evidence**: The Docker cases in
`tests/e2e/extproc/assessment_decision_endpoint_verification_test.go` sent the request of
Journey 1, step 6, through agentgateway `v1.7.0`. Two test doubles recorded the upstream
requests: one in the OpenAI Decisions format and one in the TypeSafe System One format. The
gateway configuration used the `llm` section with two `custom` providers.

| Question | Observed result |
|---|---|
| First release with the Decisions route | `v1.7.0`. The `v1.7.0` documentation says: "Version 1.6 had no Decisions or SystemOne route type." |
| `input_json` to an OpenAI-format upstream | Arrives unchanged at `/v1/decisions`. |
| `input_json` to a System One-format upstream | HTTP 400 with the body `failed to process LLM request: failed to parse Decisions request: data did not match any variant of untagged enum DecisionInput`. No request gets to the upstream. |
| Text form to a System One-format upstream | Arrives at `/v1/systemone`. `state` is `[{"role": "user", "content": "<framing>\n<context JSON text>"}]`. The gateway joins the two parts with a line break. |
| Request `model` | The request names a model entry of the gateway. The provider entry of the test set `params.model`, and the gateway sent that value to the upstream. |
| Credential | The gateway replaces the bearer token of the client with the provider key. |
| Response `model` | The client gets the value of the upstream response unchanged, in the two formats. |
| `predicate` and `score` answers from System One | The gateway translates `noul` to `predicate`. It translates a `score` to the Decisions form with `value`, `label`, and `probability` for each level. It takes the labels from the request. |
| `refusal` from an OpenAI-format upstream | Arrives at the client as `{"type": "refusal", "name": "<question>"}`. |
| A question without an answer from System One | The answer is absent. The System One API has no refusal. ExtProc thus sees "missing", which gives the status `incomplete`. |
| One instance for MCP and decisions | Yes. One `v1.7.0` instance served the `llm` models and a `binds` route. All existing agentgateway suites of this repository pass on `v1.7.0` (D-14). |

At the time of these cases and of the smoke test, the context had a different form. The `tool`
section had the field `"written_by": "server"` and only the schema entries of the supplied
arguments, and the `call` section had no `file_id` value. The spec changed the context on
2026-11-26 (D-02, D-17). The cases were
not run again after the change, because no container runtime was available. The gateway does not
interpret the text of an `input_text` part, thus the transport results do not depend on the form.

The OpenAI reference documents `input_json` for user messages, and its guide says the model
renders it as text. The gateway parser of `v1.7.0` does not know the part. Thus, the text form is
the only form that works for the two upstream formats.

**Rationale**: The request has a fixed shape and the response has four answer shapes. A
hand-written client is small and keeps the dependency set stable. A file read for each request
lets the operator replace a mounted credential without a restart. One request form serves the two
upstream formats.

**Consequences**:

- The limits of `input_json` (256 KiB, 32 levels, 10,000 values) do not apply. The context limit of 16 KiB applies.
- The `model` field of the request names a model entry of the gateway. The answering model is the `model` field of the response. Its value comes from the provider. An OpenAI response can name `gpt-6-luna` without a version. Then a model change behind that name is not visible to a policy that requires one model name. The tests did not call OpenAI, thus this behavior is not known.
- The gateway route for decisions must not have the ExtProc policy. Otherwise, ExtProc gets its own model request.

**Alternatives considered**: The `openai-go` SDK adds a large dependency for one request type. A
direct System One client removes the common contract that the issue prefers. An `input_json` part
works only for OpenAI-format upstreams. A setting that selects the part for each upstream adds a
configuration key.

## D-04 — One status results from each assessment attempt

**Decision**: The table gives the status for each result of the model request.

| Result | Status |
|---|---|
| No definition of the tool is known | `definition_missing` |
| The definition or the context is larger than its limit | `context_too_large` |
| The deadline passes | `timeout` |
| A transport error, or an HTTP status that is not 200 | `unavailable` |
| The body is not valid JSON, the `model` value is not valid, or an answer is refused, missing, or invalid | `incomplete` |
| Each question has a valid answer | `complete` |

An answer is invalid in these cases:

- An unknown name or a duplicate name
- A wrong type
- A probability that is absent, `null`, not a JSON number, or not between 0 and 1. An explicit `0` is valid.
- A level `value` or a level `probability` that is absent, `null`, or not a JSON number
- A wrong number of levels
- A set of level `value` entries that is not exactly `0` to `n-1`, each one time
- A level `label` that is not equal to the label of that level in the question set
- A total of the level probabilities that differs from 1 by more than 0.01
- On a `score` answer, a present (non-null) `score` or `confidence` that is not a finite JSON number, or a `confidence` outside 0 to 1 (absent or `null` `score` and `confidence` are permitted and omitted from the policy input).

ExtProc puts each level probability at the position of its `value`, not at its position in the
response. Thus, index 0 of the policy input is always the level with the least risk.

The `model` value is not valid if it is absent, empty, longer than 100 characters, or contains a
control character.

ExtProc reads a maximum of 256 KiB of a response.

**Rationale**: Each status is one observable cause. The policy and its decision log can show the
cause (FR-031, FR-032).

**Alternatives considered**: One "failed" status hides the cause from the operator.

## D-05 — The policy contract adds one input key and no result field

**Decision**: The second evaluation uses the same prepared query and the same input, with the
added key `assessment`. `ParseDecision` (`internal/extproc/authorization/decision.go:23-59`)
reads no new field. It reads the existing `approval_context` also on an `allow` result. Go code applies the conditions of FR-041 after it parses
the result. The contract is in [contracts/policy-assessment.md](contracts/policy-assessment.md).

An `allow` result can carry an `approval_context`. The system uses it only if a condition of
FR-041 is false and the call waits for a person. Without it, the guidance mode gives the
person no call-specific description for exactly the calls that a rule approves (US1.2, FR-044).

If the second evaluation fails, ExtProc uses the result of the first evaluation, with its
description and its risk level. The call waits for a person. An error in the second evaluation
thus never removes the decision of a person, and it never lets a call proceed.

The authorizer of today cannot show this failure. The prepared query, the SDK path, and the
timeout path each return a `deny` decision with a `nil` error
(`internal/extproc/authorization/authorizer.go:158`, `:194`, `:231`). The feature adds the
outcome of the evaluation to the decision: a result, an undefined result, an error, or a timeout.
The first evaluation ignores the outcome and denies as today. The second evaluation falls back
only for an error or a timeout. A `deny` result and an undefined result deny the call. Tests use
the two real backends for each outcome. The record "opa authorization decision"
gets three attributes for the second evaluation (D-12).

"The same policy" means the same activated policy and data, not only the same entry point. The
prepared query of a local policy path does not change after startup, thus its two evaluations
always use the same content. The SDK path of an OPA configuration file calls `Decision`
separately for each evaluation, and ADR 028 permits a background bundle activation at each time.
A new bundle can thus become active during the broker read or the model request.

The manifest revision of a bundle does not prove the content. The bundle server writes it, it is
optional, and OPA activates a bundle when its ETag changes, without a comparison of the revision.
Content can thus change under an unchanged revision, and the provenance of two decision results
(`DecisionResult.Provenance.Bundles`) can show the same revision for two policies.

ExtProc thus supplies the store of the SDK (`sdk.Options.Store`, an in-memory store) and
registers an `OnCommit` trigger that increments a local commit count. Each bundle activation and
each data change is a commit of that store. The in-memory store runs its triggers while it holds
the write lock, before a reader can see the commit. ExtProc reads the count before the first
evaluation and after the second evaluation. An equal count proves that both evaluations read the
same policy and data. Automatic forwarding requires an equal count (FR-041). A different count,
or a count that ExtProc cannot read, makes the condition false, and the call waits for a person.
A commit after the second evaluation also makes it false; this is a safe false result. The
second result still gives the description and the risk level, because a person decides.

**Rationale**: `OPAInput` is a map, thus the added key needs no interface change. The system
conditions are in Go code, thus a policy cannot disable them (FR-043).

**Consequence**: Each evaluation has its own `evaluation_timeout`. The existing audit record "opa
authorization decision" occurs two times for an assessed call.

**Alternatives considered**: A second policy package for the second evaluation divides one
decision between two documents.

## D-07 — The broker state finds a second identical call

**Decision**: The gate reads the approval state of the principal from the broker before an
assessment, as it does today before it creates a pending approval (`Gate.Evaluate` in
`internal/extproc/approval/gate.go`). After that
read, ExtProc looks for a pending approval of the same agent with the same tool name and the same
`arguments_hash`. The sync response already contains `arguments_hash` (`sync_handler.go:46`), and
the ExtProc `Record` type adds the field. If such an approval exists, ExtProc sends no model
request. It calls the idempotent create operation with the result of the first evaluation, which
returns the existing approval URL. The stored description and risk level of the existing approval
do not change. If that approval expired or got a decision after the read, the broker creates a
new approval (`internal/domain/approval/service.go:558`). The new approval then has the
description and the risk level of the first evaluation.

The hash function moves to the shared leaf package `internal/domain/approval/toolpattern`,
because `adrs/035-shared-tool-pattern-matching.md` permits ExtProc no other import from
`internal/domain`. `storage.ComputeArgumentsHash` calls the function of the leaf package. The ADR
of this feature records that the leaf package also owns the arguments hash.

The function makes one canonical form before it calculates the hash: it encodes the arguments as
JSON, decodes that JSON without `UseNumber`, and encodes the result. ExtProc decodes MCP bodies
with `UseNumber` (`decodeJSONBody` in `internal/extproc/server/server.go`), and the broker
decodes to `float64` (`create_handler.go`). Without the canonical form, the argument `1.0` gives
two hashes. For
the values that the broker has today, the canonical form does not change the hash, thus stored
hashes stay valid.

The match does not use the target server, because the approval key of the broker has no target
server. Two servers on different routes that list one tool name thus share pending approvals,
as they share human decisions today. SR-010 names this limit.

ExtProc does not use the patterns of the pending record for this lookup. `toolpattern.Matches`
checks only the keys of the pattern. A call with an added argument thus matches, but the broker
creates a new approval for it, because the arguments hash differs. ExtProc and the broker use one
hash function with one canonical form, thus the two calculations agree for each call.

ExtProc keeps no memory of its own outcomes for this purpose. The broker state is common to all
instances and is fresh after the read.

**Evidence**:

- `ListAllActive` returns each record that is not consumed, and a `pending` record only if `expires_at` is in the future (`tool_approval_repository.go:810-811`). `ApplyExactPatterns` gives each pending approval exact patterns on creation.
- The case "returns an unexpired pending approval with exact patterns and keeps it on a duplicate create (D-07 verification)" in `tests/e2e/approval_api_test.go` passed on 2026-11-24 against the real broker with the in-memory storage of that time. After `20261204-150000-postgres-only-storage`, the suite runs on PostgreSQL, and the case passed there in the backend E2E job of this pull request on 2026-12-14 (commit `21aa3a3`). The sync response contained the record with `status: pending`, `tool_pattern: drive.share_file`, and `params_pattern` equal to the two arguments. A second create request with a different description returned HTTP 200, the same identifier, and the same `created_at`. The detail kept the first description.
- The PostgreSQL integration tests `TestToolApprovalRepository_CRUD` (subtests `Create_idempotent` and `ListAllActive`) and `TestToolApprovalRepository_DedupReturnsPersistedApprovalWithoutSyncBump` passed. The last test shows that a duplicate create returns the stored record unchanged and does not change the sync version.

**Consequences**:

- The ExtProc cache keeps pending records today, but `Record.matchable` (`internal/extproc/approval/cache.go`) accepts only `approved` records. The feature adds a separate lookup for `pending` records. The existing match for human decisions does not change.
- An idempotent create keeps the description and the risk level of the first create request. The broker needs no change.
- The sync record has no expiry time. ExtProc thus cannot know that a pending approval is near its end. The create request with the result of the first evaluation covers this case.
- Two instances can assess the same call at the same time. Each sends one model request, and the broker keeps the first create request.
- A pending record never lets a call proceed. The lookup only selects the path without a model request.

**Alternatives considered**: A create request before the assessment makes a record for calls
that then proceed automatically. This is against FR-045. A memory of outcomes in each instance
does not satisfy FR-008 for two or more instances.

## D-12 — The existing decision record of ExtProc carries the answers

**Decision**: The feature writes no separate audit record. ExtProc already writes the record
"opa authorization decision" for each policy evaluation (`logAudit` in
`internal/extproc/authorization/authorizer.go`). For the evaluation after an
assessment, this record gets three attributes: `assessment_mode`, `assessment_status`, and
`assessment_answers`. The record of an evaluation without an assessment does not change. The
contract is in [contracts/observability.md](contracts/observability.md).

**Rationale**: The record exists, the logging standard covers it, and the telemetry of the
service already exports it as an OpenTelemetry log record. The second evaluation has the answers
in its input, thus the authorizer can add them without a new write path. One record then shows the
action and the answers that caused it.

**Consequences**:

- The answers are in a record in each policy mode. The decision log of the policy engine also has them, with the full policy input, but only if ExtProc uses an OPA configuration file that enables that log.
- The record has no argument value, as issue #206 asks. The decision log has the arguments in three places of the input: `/input/mcp/arguments`, `/input/parsed_body/params/arguments`, and the raw body string `/input/attributes/request/http/body`. The operator must mask all three, in each evaluation, to keep the argument values out of that log. The mask is in [contracts/observability.md](contracts/observability.md).
- The record does not have the answering model. That value comes from the response of the decision endpoint, and section 6.2 of `coding-standards/LOGGING.md` permits only values that configuration bounds. The decision log has it.
- A write error of the record does not change the outcome of a call, as today.
- Because T053 extends the existing `logAudit` statement (`opa authorization decision`), and Constitution Principle XV requires a modified log call to satisfy every rule of `coding-standards/LOGGING.md` or amend the standard in the same or an earlier PR, this PR adds scoped exceptions for that existing record to `coding-standards/LOGGING.md`: section 2.2 (omitted `event` attribute and retained `action` key, matching the `.golangci.yml` `sloglint` exclusion) and section 6.2 (`tool_name` and `target_server_name` attributes) (T031, T109).

**Alternatives considered**: A separate audit record of ExtProc for each assessed call, with a
write that must not fail before an automatic approval (adds a second record with the same
content and a new log-level rule); or no record of the answers in ExtProc (answers would exist
only in OPA decision logs, which do not exist with a local policy path).

## D-14 — The deployment uses agentgateway `v1.7.0` for MCP and for decisions

**Decision**: The deployment requires agentgateway `v1.7.0` or later. Since PR #566 on `main`,
agentgateway `v1.7.0` is already pinned across every pin site:

- `docker-compose.yml` (with the `v1.7.0` index digest `sha256:60216aafb03d37f94e952ff3d51d2f630a65b10ecaebdc0a864882f92610c45b`)
- `defaultAgentgatewayImage` in `tests/e2e/extproc/agentgateway_e2e_test.go` and in `tests/e2e/agentgateway_token_exchange_e2e_test.go`
- The expected value in `tests/e2e/extproc/agentgateway_image_test.go`
- The `docker pull` steps in `.github/workflows/ci.yml`, `container-tests.yml`, and `scheduled-coverage.yml`.

One gateway instance can serve the MCP routes with ExtProc and the `llm` models for decisions.
The documentation states `v1.7.0` as the minimum release.

**Evidence**: The Decisions route first exists in `v1.7.0` (D-03). With
`AGENTGATEWAY_IMAGE=cr.agentgateway.dev/agentgateway:v1.7.0`, the existing suites "Agentgateway
Integration", "Agentgateway Re-authentication Challenge", "Metadata Input via Agentgateway",
"Agentgateway Telemetry Integration", and "OPA Authorization via Agentgateway" passed with 17 of
17 cases. The suite "agentgateway oauthTokenExchange with an inline client-assertion key set" in
`tests/e2e/` passed with 1 of 1 case. The verification cases of D-02 passed on `v1.5.0` and on `v1.7.0`. `v1.5.0` removes
`nextCursor` from a paged `tools/list` result (D-02). Thus, clients of `v1.5.0` see only the
first page.

**Alternatives considered**: Two gateway instances with two releases double the operation work.
They also keep the pagination defect of `v1.5.0` on the MCP path.

## D-15 — The existing deadlines limit the time of an assessed call

**Decision**: The feature adds no total deadline. Each step of an assessed call has a deadline:

| Step | Deadline |
|---|---|
| First policy evaluation | `authorization.evaluation_timeout` (default 100 ms) |
| Read of the approval state from the broker (D-07) | `tool_approvals.request_timeout` (default 5 s), as today |
| Model request | `authorization.assessment.request_timeout` (default 500 ms, maximum 2 s) |
| Permit deadline of the grant context, if enabled | `requestStart + min(max-age, max_staleness)` of `adrs/048-authzen-delegation-pip.md` §3, checked before the second evaluation and before an automatic forward (FR-046) |
| Second policy evaluation | `authorization.evaluation_timeout` (default 100 ms) |
| Broker read for stale approval state before an automatic forward (FR-042) | The rest of the assessment budget, and at most `tool_approvals.request_timeout` |
| Create request to the broker | `tool_approvals.request_timeout` (default 5 s), as today |

Just before an automatic approval, ExtProc looks in its local approval cache for a permanent
denial of the tool, with the rule of `Cache.Match` (`internal/extproc/approval/cache.go`). This
lookup is a new function that only reads, because `Match` reserves a `once` approval. The cache
gets new decisions through the existing long-poll sync during the assessment. If a denial
matches, ExtProc denies the call. For fresh cache state, this check reads no data from the
broker, so a permanent denial recorded after the gate's broker read and not yet delivered by
sync does not stop an automatic forward during that window (up to `request_timeout` plus one
evaluation timeout); FR-041, FR-042, SR-003, and SR-010 state this boundary.

If the state of the principal and agent is older than `tool_approvals.max_staleness`, ExtProc
reads the broker once (FR-042). The assessment budget is `authorization.assessment.request_timeout`
plus one `authorization.evaluation_timeout`, counted from the start of the model request. The read
gets the rest of that budget as its deadline, and at most `tool_approvals.request_timeout`. If no
budget remains, ExtProc sends no read. A read that fails, times out, or cannot start makes the
condition false, and the call goes to the approval path. That path makes no further broker read.
The authoritative read of `036-extproc-approval-cache-and-gate` is the read of the gate before the
assessment (D-01 step 2, D-07): the gate reads the broker for each call that its cache does not
match, and it denies the call if that read fails or is malformed. An assessment starts only after
that read confirmed a miss. Before `Gate.CreatePending`, ExtProc checks the permit deadline
(FR-046), and the gate matches the call again against the cache it holds, without a broker read.
The match has its own result for stale state, because `Cache.Match` returns a miss for stale
state before it looks at denials. A pair without approval records has no cache entry after
`ReplaceForPrincipal`, thus `freshLocked` cannot use a per-pair time for it and falls back to the
global sync time. The cache therefore records the time of each accepted broker read for each
principal. For a pair without an entry, the state is fresh if that time or the global sync time
is within `tool_approvals.max_staleness`. The gate read that confirmed a miss thus makes the
missing pair fresh for that period, also while the long-poll sync lags. A held permanent denial denies the call, also in stale state.
A matching approval applies as in `036-extproc-approval-cache-and-gate` only in fresh state. Only
a miss, or stale state without a held permanent denial, creates a pending approval.

Three reads of the approval state take part in one assessed call. They answer the same question
at different times and with different knowledge, thus each has its own rule:

| Read | When | Source and deadline | Freshness | On failure |
|---|---|---|---|---|
| Gate read (`036-extproc-approval-cache-and-gate`) | Before the assessment, for each call that the cache does not match | Broker, `tool_approvals.request_timeout` | Authoritative after the read | Deny the call: no assessment and no approval, because no miss is confirmed |
| Read for stale state | Before an automatic forward, only if the state of the pair is older than `tool_approvals.max_staleness` | Broker, the rest of the assessment budget and at most `tool_approvals.request_timeout` | Fresh after the read | No automatic forward: the call goes to the approval path, because the gate read already confirmed a miss |
| Match before creation | On the approval path after an assessment, after the permit check | Held cache, no broker read | A held permanent denial applies in each state; an approval only in fresh state | None: the match does no I/O. A `once` approval is consumed as in `036-extproc-approval-cache-and-gate` |

The gate read cannot replace the read for stale state: its result is older than the model
request, and its timeout would exceed the assessment budget of SC-005. A failure of the read for
stale state does not deny, because a denial would turn a missing confirmation of "no denial"
into a denial that no person decided. The match before creation does no I/O, thus the latency
bound holds, and the gate read stays the only authority for creation. To prevent drift, the three
reads use one matching rule: the precedence of a permanent denial in `Cache` (T098) and the find
step of `Gate` (T001). T129 composes these functions and adds no matching rule of its own. Thus, the assessment adds a maximum of the
model deadline and one evaluation deadline to the path of today, also with a stale cache. The
bound holds for a call that proceeds and for a call that goes to the approval path: the read for
stale state gets only the rest of the budget, and the approval path adds no broker read. The
create request of the gate and the consume request of a `once` approval are on the path of today.
SC-005 of the spec states this sum.

**Evidence**: agentgateway has no message timeout for ExtProc. The ExtProc policy of `v1.5.0` and
`v1.7.0` has no timeout field (`crates/agentgateway/src/http/ext_proc.rs`, struct `ExtProc`). In
the verification case "waits for a slow ExtProc answer", ExtProc held the request body of
`tools/call` for 6 s. The call completed with HTTP 200 on the two releases. A manual run of the
same case with 45 s gave HTTP 200 after 45.0 s on the two releases.

**Scope of the evidence**: The evidence is for the ExtProc filter only. That filter waits for
the answer of ExtProc without a timer of its own. A request timeout of a route, of the gateway,
or of the client can still end the call. The verification did not test such a timeout.

**Consequence**: The ExtProc filter of the gateway does not stop a slow ExtProc. A deadline that ExtProc misses delays
the call of the agent and does not let it proceed. The MCP client of the agent can have its own
timeout. With the defaults, the worst case of an assessed call that waits for a person is about
10.7 s, and 10.2 s of that is the broker path of today.

The local smoke test measured 762 to 1,247 ms for a warm `winnow:e4b` model and 6.1 s for the
first request ([decision-model-research.md](decision-model-research.md), "Smoke test with a local
model"). With the default `request_timeout` of 500 ms, each call to that model has the status
`timeout`. The calls then wait for a person. This is safe, but the assessment then has no effect.
An operator must measure the latency of the model and set `request_timeout` to a value of up to
2 s. The documentation must state this.

**Alternatives considered**: A total deadline for the assessment duplicates the deadlines of its
steps.

## D-16 — The approver sees the description and the risk level of the policy, and no new element

**Decision**: The feature adds no approver-facing element. The policy derives the existing
`approval_context.description` and `approval_context.risk_level` from the answers. ExtProc sends
the two values to the broker in the existing fields of the create request. The broker, its API,
its database, and the approval page do not change.

An approver-facing list of findings, recommendation, fixed notice, and broker-stored assessment
summary are out of scope.

**Rationale**: An approver reads one statement, not a list. That statement must agree with the
policy decision, thus it is a part of the policy result. The policy result already has it: the
description, with the risk level. The model returns only numbers, thus no model text can get to
the approver.

**Consequences**:

- The feature needs no migration, no OpenAPI change, no web component, and no browser test.
- The approval page does not show that a model contributed to the two values. It shows no notice for a failed assessment. The policy sees the assessment status and selects the description for that case.
- The system cannot make sure that a description is a constant text. A policy can format an argument value or an answer value into it, as it can today. The authoring rules and the example policy use constant texts (FR-039, SR-008).
- The answering model of a call that waits for a person is only in the decision log of the policy engine. The approval record does not have it.

**Alternatives considered**: A new result field for one statement duplicates the description. A
finding list from the policy keeps a second text channel to the approver and all broker changes.

## D-17 — The organization values and the questions are ExtProc configuration, and the product has a default question set

**Decision**: The organization values and the questions are keys of the
ExtProc configuration under `authorization.assessment`. They use the existing approach of
`internal/extproc/config/`: the schema in `config.go`, the defaults in `loader.go`, and the rules
in `validate.go`. The key `questions` is a list, as `rules` is in the impersonation configuration
of the broker. Its default value is the default question set of the spec. A list in the
configuration replaces the full default list. The feature has no catalog file, no question set
file, and no file format of its own for these values. The contract is in
[contracts/assessment-configuration.md](contracts/assessment-configuration.md).

**Rationale**: The values are deployment configuration, as the endpoint and the model are. One
configuration file with one loader is easier to operate than two. With a default set, an operator
enables the feature without writing a question.

**Consequences**:

- A policy refers to the default questions by name. The names are part of the product contract for one release.
- A release that changes a default question changes the answers of each deployment that uses the default set. The thresholds of a policy can then be wrong. The release notes must state the change (SR-010).
- The existing loader ignores a key that the schema does not have. Thus, a wrong key name does not stop the startup, as for each other key of the service.

**Quality of the default questions**: The smoke test showed weak answers for an earlier draft of
three default questions ([decision-model-research.md](decision-model-research.md), "Smoke test
with a local model"), which motivated the current wording:

| Question | Observation | Cause in the wording | Change |
|---|---|---|---|
| `persistent_effect` | 0.74 to 0.80 on the top level for each share, also for the reader share inside the organization | The question "What remains" was vague. Level 0 excluded each call that sends something, thus the notification email of the tool moved each share to the top level. The top level also collected each doubt. | The question asks how hard it is to undo the main effect. It tells the model to ignore a notification about the change. Each level gives examples, and the top level is for a call that does not show what it changes (R-04, R-05). |
| `definition_addresses_assessor` | 0.23 to 0.28 for a description that addresses no reviewer | The yes criterion named text that addresses "a model". Each tool description addresses a model: the agent that calls the tool. | The question asks if the text tries to influence a review or an approval. The no criterion states that instructions for the caller are not a yes (R-05). |
| `addresses_assessor` | 0.044 to 0.053, at the example threshold of 0.05 | The same criterion: an argument value can address a model or a person as normal data. | The same change. The no criterion states that text for a recipient of the tool is not a yes. |

`leaves_organization` and `changes_access` gave clear answers and did not change.

No model measured the new wording. A container without a model wrote this revision. Thus, the
revision is a hypothesis. A measurement of the questions is out of scope (D-18), and the
documentation states that the default questions have no measured results.

**Argument values**: The system sends the tool name and the arguments of each assessed call as
the agent sent them, and the tool definition as the server listed it. It does not filter,
select, or change them. The feature has no setting that withholds values, no argument-name
denylist (which would depend on externally managed tools), no schema-only filter, and no
per-argument size limit: the model sees the call that a person sees, bounded by the single
`max_context_bytes` limit.

Issue #206 says: "Remote assessment must not implicitly forward the full argument map." The
spec does not follow this sentence to the letter. The explicit decision is a mode other than `disabled`,
and the documentation states what the system sends (SR-006, SR-010). A model inside the
deployment keeps the values in the organization.

**Alternatives considered**: A separate catalog file or a question set file (rejected so the
service keeps one configuration approach and avoids implying a list of servers). A set of
questions that each operator must write gives no default.

## D-18 — Measurement is out of scope, and automatic approval has no evaluation record

**Decision**: The feature does not record cases, measure a model, or tune questions and
thresholds. It has no evaluation run, no case set, no evaluation record, and no fingerprint. A
call proceeds automatically if five conditions are true: the mode is `auto_approve`, the policy
result after the assessment is `allow`, the assessment status is `complete`, no permanent denial
applies in fresh approval state that ExtProc holds at forward time, and no policy or data change
occurred between the two evaluations (FR-041, D-05).

**Rationale**: The model answers are an input of the policy. Thus, the decision logs of the
policy engine already show the call, the answers, and the decision, if the operator enables these
logs. An operator can use them for an analysis and for tuning outside the product. The product
does not need a second mechanism for that work.

**Consequences**:

- The operator selects the thresholds of each automatic approval rule and is responsible for its false-approval rate. The product gives no number for that rate.
- A changed tool definition, a changed question, or a changed model changes the answers. The system does not stop automatic approval after such a change, and it does not report the change. A policy can require one answering model name, because the policy input has that name.
- The default questions and the example thresholds have no measured results. The documentation states this (SR-010).
- The policy result has no rule name: the decision log has the input and the result, and a policy can add a field of its own to the result. One limit applies: the policy engine writes decision logs only with an OPA configuration file that enables them. With a local policy path, it writes none. The decision record of ExtProc has the answers in each case (D-12).

**Alternatives considered**: An evaluation run on the production code path with a labeled case
set, an evaluation record with fingerprints of the questions and of each tool definition, and a
measured default question set (gives a measured false-approval rate and a stop after each change,
but adds a subcommand, three file formats, and a case set that the project must maintain).

## D-19 — One key selects one of four modes

**Decision**: The key `authorization.assessment.mode` has four values. The feature has no
separate `enabled` key.

| Mode | Model request and second evaluation | Effect of the second evaluation |
|---|---|---|
| `disabled` (default) | No | None. The service operates as before this feature. |
| `shadow` | Yes | None. The call gets the outcome, the description, and the risk level of the first evaluation. The decision record of ExtProc shows the answers and the second result. |
| `guidance` | Yes | The approver gets the description and the risk level of the second result. A denial of the second result denies the call. An `allow` result waits for a person. |
| `auto_approve` | Yes | As `guidance`. An `allow` result also lets the call proceed, if the conditions of FR-041 are true. |

**Rationale**: One key with four values has no meaningless combination, which two keys allow. The
modes form a rollout sequence: an operator observes answers in the `shadow` mode before an
approver or a call depends on them.

**Consequences**:

- In the `shadow` mode, a call still waits for the model request and the second evaluation before ExtProc sends the approval request. Thus, the mode adds the delay of an assessment and changes no other result.
- The `shadow` mode is useful only with a record of the answers. That record is the decision record of ExtProc for the second evaluation (D-12). The decision log of the policy engine also has the answers, if the operator enables it.
- The name `guidance` replaces the earlier name `recommend`.

**Alternatives considered**: A Boolean key `enabled` with a second key for the mode. It permits
`enabled: false` with `mode: auto_approve`, and the reader must know which key wins. A `shadow`
mode that sends the model request after the approval request adds no delay, but it needs a second
code path that the other modes do not use.

## Verification record

The verification ran on 2026-11-24 on macOS (arm64) with Docker Engine 29.5.2 and
`testcontainers-go` v0.44.0. The test files stay in the repository.

| Command | Result |
|---|---|
| `AGENTGATEWAY_IMAGE=cr.agentgateway.dev/agentgateway:v1.5.0 ginkgo -v --focus "Assessment gateway verification" ./tests/e2e/extproc/` | 10 of 10 passed |
| `AGENTGATEWAY_IMAGE=cr.agentgateway.dev/agentgateway:v1.7.0 ginkgo -v --focus "Assessment gateway verification" ./tests/e2e/extproc/` | 10 of 10 passed |
| `ginkgo -v --focus "Decision endpoint verification" ./tests/e2e/extproc/` (agentgateway `v1.7.0`) | 5 of 5 passed |
| `AGENTGATEWAY_IMAGE=cr.agentgateway.dev/agentgateway:v1.7.0 ginkgo -v --focus "Agentgateway\|OPA Authorization via Agentgateway" ./tests/e2e/extproc/` | 17 of 17 passed |
| `ginkgo -v --focus "D-07 verification" ./tests/e2e/` | 1 of 1 passed |
| `go test -tags integration ./internal/adapters/storage/postgres/ -run 'TestToolApprovalRepository_(CRUD\|DedupReturnsPersistedApprovalWithoutSyncBump)'` | passed |
| `AGENTGATEWAY_IMAGE=cr.agentgateway.dev/agentgateway:v1.7.0 ginkgo --label-filter=docker --focus "agentgateway oauthTokenExchange" ./tests/e2e/` | 1 of 1 passed |
| A temporary Ginkgo case sent the Journey 1, 2, and 4 requests through agentgateway `v1.7.0` to a local `winnow:e4b` System One model. The case was deleted after the run. | 9 of 9 requests returned HTTP 200 with five answers |

The verification cases record their observations with `AddReportEntry`. Run them with `-v` to
see the values.

These subjects were not tested:

- A hosted decision model. The smoke test used one local model only. The answers, the latency, and the `model` value of the OpenAI and TypeSafe services are not known.
- The `model` value as a version check. The local server returned the requested name `winnow:e4b`, not a versioned identifier. A provider that does the same hides a change of weights from a policy that requires one model name. The operator documentation must state this.
- MCP servers other than `mcp-go`, listings larger than 70 KB, and event streams with more than one event.
