# Data Model: Decision Model Assessment

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Decisions**: [research.md](research.md)

The spec contains the entity diagram and the glossary terms. This document gives the fields, the
validation rules, and the location of each type. No type gets persistent storage. The broker has
no new type, and the feature adds no migration (DB-001).

## ExtProc types (`internal/extproc/assessment/`)

These types exist in memory only. They are not domain entities and need no typed identifier.

### Organization Context

The source is the ExtProc configuration: `authorization.assessment.organization` (D-17). ExtProc
reads it one time at startup.

| Field | Type | Rules |
|---|---|---|
| `name` | string | Required while assessment is enabled. Maximum 200 characters. |
| `description` | string | Required while assessment is enabled. Maximum 1,000 characters. |
| `internal_domains` | list of strings | Required while assessment is enabled. 1 to 50 entries. Each entry is a lowercase DNS name. An entry also covers its subdomains: for `example.com`, `eng.example.com` is inside, and `example.com.attacker.test` and `thirdparty.example.net` are outside. |

The configuration has no key for an individual server or tool. The operator cannot describe a
server, and cannot describe, correct, or replace a tool definition (FR-011, FR-013, FR-016).

### Question Set

The source is the ExtProc configuration: `authorization.assessment.questions` (D-17). The default
value of the key is the default question set of [spec.md](spec.md), Journey 1, step 2. ExtProc
reads the configuration one time at startup.

| Field | Type | Rules |
|---|---|---|
| `questions` | list of Assessment Question | 1 to 16 entries. Each name is unique. A list in the configuration replaces the full default list. |

The default question set obeys the rules of this document, and a test proves it (FR-028).

### Assessment Question

| Field | Type | Rules |
|---|---|---|
| `name` | string | Required. Pattern `^[a-z][a-z0-9_]{0,63}$`. |
| `type` | `predicate` or `score` | Required. |
| `instructions` | string | Required. Maximum 500 characters. No placeholder characters `{{` or `}}`. |
| `yes_when`, `no_when` | string | Required for `predicate`. Not permitted for `score`. Maximum 500 characters each. No placeholder characters `{{` or `}}`. |
| `levels` | list of `label` and `description` | Required for `score`. 2 to 10 entries. Not permitted for `predicate`. Each `label` has 1 to 120 characters. Each `description` has 1 to 500 characters. No placeholder characters `{{` or `}}`. |

A question has no text for the approver (FR-025).

### Tool Definition

The source is a `tools/list` result as the client sees it through the gateway (D-02).

| Field | Type | Rules |
|---|---|---|
| `partition` | local key | Part of the key. The SHA-256 digest of the canonical JSON of the principal, the agent UUID, and the resource URI of the token exchange on the stream of the listing, with the grant ID, the grant update time, the sorted granted capability IDs, and the sorted effective scopes of the permit if the grant context is enabled, or else with the local identifier of the exchange result (D-02). Required: a listing without a successful exchange is not stored. A call uses only a definition with the partition of its own exchange. The partition is not in the context, the policy input, or a signal. |
| `target_server_name` | string | From the gateway metadata. Part of the key. |
| `name` | string | Required. Maximum 255 characters. Part of the key. The name as the client sees it. On a route with two or more MCP targets, the gateway adds the target name as a prefix, for example `drive_drive.share_file` (D-02). |
| `description` | string | Optional. If the listing has none, the `tool` section of the context has no description. |
| `input_schema` | JSON object | Optional. The system keeps it as the server listed it and sends it without a selection or a change. The context and the listing use the wire name `inputSchema`. |
| `annotations` | JSON object | Optional. The system keeps the object as the server listed it. It adds no default hint value. |

The store keeps a maximum of 10,000 definitions. One definition has a maximum of 16 KiB of
canonical JSON. This limit is fixed, and `max_context_bytes` does not change it (FR-020). If the
store is full, it removes the definition with the oldest listing time. A larger definition
replaces the stored entry with a marker. The status of a call to that tool is then
`context_too_large`. A valid complete listing (no request cursor and no `nextCursor` in the
response) replaces the stored definitions of that target server in its partition, removing any
previously stored tool in that partition that the listing omits. A paginated listing (request cursor
or `nextCursor` present) adds or replaces only the tools on that page in its partition. A listing
that ExtProc cannot read removes all definitions of its target server in its partition (D-02). Each
partition keeps its own copy of a definition, and each copy counts toward the limit.

### Assessment Context

ExtProc builds this document for one call and discards it after the call (SR-007).

| Section | Fields |
|---|---|
| `organization` | `name`, `description`, `internal_domains` |
| `server` | `name` |
| `tool` | `name`, `description`, `inputSchema`, and `annotations`, as the server listed them |
| `call` | `name` and `arguments`, as the agent sent them |

Rules:

- The sections have the sequence of the table, and the fields of a section have the sequence of its row. The keys of each map inside a section are in sorted sequence. This is the output of the Go JSON encoder for a map (FR-022).
- `call.arguments` is the `arguments` object of the `tools/call` request. The system does not remove, select, or change an argument (FR-016). A call without arguments has an empty object.
- The full context has a maximum of `max_context_bytes`.
- A field of the `tool` section is absent if the listing does not have it (FR-012).

### Assessment and Answer

| Field | Type | Rules |
|---|---|---|
| `status` | enumeration | One value of D-04. The values `not_required`, `not_applicable`, and `disabled` occur without an assessment attempt. |
| `model` | string | The `model` value of the response. A valid value is non-empty, maximum 100 characters, and contains no control characters (D-04). Absent in the assessment object if no response arrived or if the response `model` value is invalid (`contracts/policy-assessment.md`, section 2). |
| `answers.<name>.status` | enumeration | `answered`, `refused`, `missing`, or `invalid`. Each question of the set has an entry after an assessment attempt and for the status `not_required`. Without a response, the value is `missing`. For the statuses `not_applicable` and `disabled`, `answers` is empty. |
| `answers.<name>.type` | `predicate` or `score` | The type of the question in the question set. Each entry has it, for each answer status. |
| `answers.<name>.probability` | number | Only for an answered `predicate`. Number from 0 to 1 inclusive (FR-030). |
| `answers.<name>.probabilities` | list of numbers | Only for an answered `score`. One value from 0 to 1 inclusive for each level in level-index order; the total differs from 1 by a maximum of 0.01 (FR-030, D-04). |
| `answers.<name>.score`, `answers.<name>.confidence` | optional finite number | Only for an answered `score`, and only when present (non-null) in the response. If present with a non-number or non-finite value, or if `confidence` is outside 0 to 1, the answer is `invalid`. Valid values pass through without a change. |

## Broker types

None. The existing `ToolApproval` keeps its fields. The create request carries the description
and the risk level of the policy result in the existing fields (FR-035, FR-038).

## State and lifetime

| Data | Lifetime |
|---|---|
| Organization Context, Question Set | From startup to stop of the ExtProc process |
| Tool Definition | From a listing to the next listing of that tool, to a valid complete listing of that server that omits it, to an unusable listing of that server, or to eviction from the full store |
| Assessment Context, Assessment, raw model response | One tool call |

The feature adds no state transition to `ToolApproval`.
