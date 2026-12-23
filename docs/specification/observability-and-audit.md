---
title: "Observability and audit"
description: Living specification of how a platform operator follows a request through the gateway filter and the broker, reads the system in aggregate, and answers afterwards who did what. Every example on this page is checked against tests.
---

# Observability and audit

A platform operator has three questions about the broker. Where did this one request go? How does
the system behave in aggregate? Who did what? Traces answer the first, metrics the second, and
logs with audit records the third. One **Trace ID** ties them together.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

Most evidence on this page is telemetry, not HTTP. Span names, metric names, log fields, and
configuration appear in plain code blocks and tables. They are illustrations taken from the
scenarios and from the binding standards. Only the blocks that show a request and a response are
compared.

## The cast

An agent calls a tool through a gateway. The gateway asks the **ExtProc** filter for a token, and
the filter asks the broker. The gateway authenticates to the broker as the client
`privileged-gateway-client` and acts for the user `user@example.com`. An administrator works on
the admin server as `admin@example.com`. The provider is *GitHub*.

The operator runs an OpenTelemetry collector and a log store.

## Telemetry is off until the operator turns it on

A broker with no telemetry configuration answers requests and records no request span. `example:observability-and-audit.telemetry.off-by-default`
The same holds for the filter: with its default configuration it exchanges tokens and exports
nothing. `example:observability-and-audit.extproc.off-by-default`

The operator turns telemetry on in configuration and names the collector (illustration, from the
configuration reference):

```yaml
telemetry:
  enabled: true
  service_name: agentic-identity-broker
  exporter:
    protocol: grpc              # grpc, http, or https
    endpoint: otel-collector:4317
```

The filter has the same `telemetry` block in its own configuration file.

The broker refuses a telemetry configuration that cannot work: an unknown protocol, a
`telemetry.traces.sampling_rate` outside 0 to 1, an empty service name, or a timeout of zero. `example:observability-and-audit.telemetry.invalid-configuration`
A propagator name that the broker does not know gets a warning that names it. `example:observability-and-audit.telemetry.unknown-propagator`

Every signal carries the resource attributes `service.name` and the operator's
`telemetry.resource_attributes`. The command line of the process is never among them, also when
the operator asks for it, because arguments can hold credentials. `example:observability-and-audit.telemetry.resource-attributes`

With `telemetry.logs.enabled`, log records also go to the collector over OTLP. A record written
inside a span arrives with the service name and with the Trace ID and span ID of that span. `example:observability-and-audit.telemetry.log-export`

### A dead collector does not stop the broker

Telemetry fails open. The broker starts when the collector cannot be reached, and it keeps
answering requests while every export fails. `example:observability-and-audit.telemetry.collector-unreachable`
The filter behaves the same way: token exchanges still reach the broker while the collector is
down. `example:observability-and-audit.extproc.collector-unreachable`

## One request, one trace

With tracing on, an inbound request produces a server span. The span name is the method and the
route, and the span carries the response status. `example:observability-and-audit.traces.request-span`
The broker runs two servers. A span from the admin server says so in the attribute
`net.host.name`, so the operator can tell the two apart in one backend. `example:observability-and-audit.traces.admin-server`

```text
GET /.well-known/oauth-authorization-server     http.status_code=200
GET /api/agents                                 http.status_code=200  net.host.name=admin
```

The health endpoint is not traced. `example:observability-and-audit.traces.health-not-traced`

Below the request span, the broker creates child spans for the calls that leave the process.
Their names are constants; values go in attributes. These names are illustrations from the
OpenTelemetry standard and the configuration reference:

| Span | Covers |
|---|---|
| `storage.get.agent`, `storage.create.user_grant`, … | One PostgreSQL repository call each |
| `encryption.encrypt`, `encryption.decrypt` | Envelope encryption |
| `jwks.fetch` | One fetch of a trust anchor's key set |
| `http.request` | One outbound HTTP call, for example to a provider |
| `oauth2session.background_refresh` | A refresh that outlives the request. It is a new root span linked to the request. |
| `extproc.token_exchange` | One request in the filter |

Each PostgreSQL repository call ends exactly one span with its constant name. A call that cannot
reach the database has the status `Error` and `error.type=connection`. `example:observability-and-audit.spans.storage`
An expected result is not an error: a missing row, a conflict, rejected input, or a call that the
caller canceled leaves the status unset and sets `storage.outcome`. No span holds the connection
string. `example:observability-and-audit.spans.storage-result`

A key-set fetch that fails ends `jwks.fetch` with the status [`Error`](assert:observability-and-audit.spans.key-fetch "facts.span_status == 1") and
[`error.type=jwks_unavailable`](assert:observability-and-audit.spans.key-fetch "'error.type=' + facts.error_type"), and with [no exception event](assert:observability-and-audit.spans.key-fetch "facts.span_events == null"). `example:observability-and-audit.spans.key-fetch`
An outbound call is a client span below the span that made it, and the receiver gets its
`traceparent`. The span has the method and the response status as attributes, and the error type when the call
fails. The URL, the
headers, and the bodies are not recorded. `example:observability-and-audit.spans.outbound-http`
The background refresh has no parent, has another Trace ID than the request, and links to the
request's span. `example:observability-and-audit.spans.background-refresh`

### The trace continues through the gateway filter

The gateway sends the W3C `traceparent` header to the filter. The filter's span
`extproc.token_exchange` [joins that trace](assert:observability-and-audit.extproc.trace-joined "facts.span_trace_id == '4bf92f3577b34da6a3ce929d0e0e4736'"); it does not start a new one. `example:observability-and-audit.extproc.trace-joined`

The filter then calls the broker and passes the trace on. The broker receives a `traceparent`
with [the same Trace ID](assert:observability-and-audit.extproc.trace-passed-on "facts.outbound_traceparent.startsWith('00-4bf92f3577b34da6a3ce929d0e0e4736-')"). Its parent is the filter's outbound call, which is a child of
`extproc.token_exchange`. `example:observability-and-audit.extproc.trace-passed-on`

```text
gateway span                         trace 4bf92f35…0e4736
└─ extproc.token_exchange            (server)
   └─ HTTP client span               (client)
      └─ POST /oauth2/token          (broker, server)
```

The broker's own span in this picture is an illustration: the filter scenarios run against a
stand-in for the broker.

The same holds with a real gateway container between the client and the filter. The client sends
a `traceparent`, the gateway adds its own span, and both the filter's span and the `traceparent`
that the broker stand-in receives have the client's Trace ID. `example:observability-and-audit.extproc.gateway-container`

## The Trace ID

Every request to the broker has a Trace ID. The broker returns it in the W3C `traceresponse`
response header, so a caller can quote it in a support ticket: `example:observability-and-audit.trace-id.traceresponse`

```http example="observability-and-audit.trace-id.traceresponse"
GET /api/me HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK
Traceresponse: 00-…-01

{
  "data": {
    "principal": "user@example.com",
    "displayName": "user@example.com"
  }
}
```

The value has [four fields](assert:observability-and-audit.trace-id.traceresponse "response.headers.traceresponse.split('-').size() == 4"): version, Trace ID, span ID, and flags. The second field is the Trace ID.

When the caller sends a valid `traceparent`, the broker [reuses its Trace ID](assert:observability-and-audit.trace-id.reused "response.headers.traceresponse.split('-')[1] == request.headers.traceparent.split('-')[1]"): `example:observability-and-audit.trace-id.reused`

```http example="observability-and-audit.trace-id.reused"
GET /api/me HTTP/1.1
X-Remote-User: user@example.com
Traceparent: 00-1234567890abcdef1234567890abcdef-1111111111111111-01

HTTP/1.1 200 OK
Traceresponse: 00-1234567890abcdef1234567890abcdef-…-01

{
  "…": "…"
}
```

When the caller sends none, the broker generates one: [32 lowercase hexadecimal characters](assert:observability-and-audit.trace-id.generated "response.headers.traceresponse.split('-')[1].matches('^[0-9a-f]+$') && response.headers.traceresponse.split('-')[1].size() == 32"). `example:observability-and-audit.trace-id.generated`

A rejected request has a Trace ID too. The operator can find the refusal in the logs from the
header alone: `example:observability-and-audit.trace-id.rejected-request`

```http example="observability-and-audit.trace-id.rejected-request"
GET /api/consent/agents HTTP/1.1

HTTP/1.1 401 Unauthorized
Traceresponse: 00-…-01

{
  "error": "missing or empty principal"
}
```

The option `request_context.trace.response_enabled` controls the header. It is on by default.

### Every log record of the request carries it

The broker writes structured logs. Every record that it writes while it handles a request has
the field `trace_id` with the request's Trace ID. A token exchange writes several records, and
all of them carry the same value. `example:observability-and-audit.trace-id.every-log-record`

The filter does the same. Its log records carry the Trace ID of the gateway's `traceparent`,
whether or not policy authorization is on. `example:observability-and-audit.extproc.log-trace-id`
So one search for a Trace ID returns the filter's records and the broker's records together.

## Who made the request

The broker builds a **request security context** when a request arrives and completes it when
authentication finishes. Code does not add these fields to a log call; they come from the
context. When `user@example.com` calls [`GET /api/me`](assert:observability-and-audit.context.actor "request.method + ' ' + request.path where request.path == '/api/me'"), the access log record carries
[the Trace ID](assert:observability-and-audit.context.actor "facts.access_log.trace_id == response.headers.traceresponse.split('-')[1] where request.path == '/api/me'"),
[the actor](assert:observability-and-audit.context.actor "facts.access_log.actor == 'user@example.com'"),
and [the client address](assert:observability-and-audit.context.actor "facts.access_log.client_ip != ''"), and [no calling peer](assert:observability-and-audit.context.actor "!('calling_peer' in facts.access_log)"). `example:observability-and-audit.context.actor`
The record looks like this (illustration):

```json
{
  "level": "INFO",
  "msg": "http request",
  "method": "GET",
  "path": "/api/me",
  "status": 200,
  "trace_id": "899e6c7bed862915478c5db23482e74f",
  "actor": "user@example.com",
  "client_ip": "10.0.0.5"
}
```

| Field | Meaning |
|---|---|
| `trace_id` | The request's Trace ID |
| `actor` | The authenticated **Principal** the request acts for, or `anonymous` |
| `calling_peer` | The authenticated client that sent the request, when it is not the actor. Absent otherwise. |
| `client_ip` | The network address of the caller |

The same scenario shows that the audit record of an OAuth2 authorization request carries
[the `trace_id` of its request](assert:observability-and-audit.context.actor "facts.authorize_audit_log.trace_id == response.headers.traceresponse.split('-')[1] where request.path == '/oauth2/authorize'") and
[the `actor`](assert:observability-and-audit.context.actor "facts.authorize_audit_log.actor == 'user@example.com'").

### Anonymous is a value, not a gap

A public endpoint needs no authentication. Its records still have an actor, and the value is the
literal [`anonymous`](assert:observability-and-audit.context.anonymous "facts.access_log.actor"). There is [no `calling_peer`](assert:observability-and-audit.context.anonymous "!('calling_peer' in facts.access_log)"). `example:observability-and-audit.context.anonymous`
The filter authenticates nobody itself, so its records also say [`actor=anonymous`](assert:observability-and-audit.extproc.anonymous-actor "'actor=' + facts.actor") and have
[no `calling_peer`](assert:observability-and-audit.extproc.anonymous-actor "!facts.has_calling_peer"). `example:observability-and-audit.extproc.anonymous-actor`

### The actor and the calling peer are two identities

In a token exchange, the gateway sends the request and the user is the subject. The broker keeps
them apart: `actor` is [`user@example.com`](assert:observability-and-audit.context.calling-peer "facts.actor") and `calling_peer` is [`privileged-gateway-client`](assert:observability-and-audit.context.calling-peer "facts.calling_peer"). `example:observability-and-audit.context.calling-peer`
An investigator can therefore tell "the user did this" from "this client did it for the user".

The context does not change on the way down. The domain service and the storage repository see
the same Trace ID, actor, calling peer, client address, user agent, method, and target as the
HTTP layer. `example:observability-and-audit.context.every-layer`

### The client address comes from the connection unless a proxy is trusted

By default the broker ignores forwarding headers. A caller that sends
[`X-Forwarded-For: 1.2.3.4`](assert:observability-and-audit.client-address.forged-header "'X-Forwarded-For: ' + request.headers['x-forwarded-for']")
[does not get `1.2.3.4` into the record](assert:observability-and-audit.client-address.forged-header "facts.access_log.client_ip != '1.2.3.4'"); the broker records the address of the connection. `example:observability-and-audit.client-address.forged-header`

Behind a load balancer the operator sets `request_context.trusted_proxy.enabled` to `true` and
names the header in `request_context.trusted_proxy.forwarded_header`. The broker then takes the right-most entry of the header, which is the one the proxy added. For
[`X-Forwarded-For: 9.9.9.9, 10.0.0.5`](assert:observability-and-audit.client-address.trusted-proxy "'X-Forwarded-For: ' + request.headers['x-forwarded-for']")
the record says [`client_ip=10.0.0.5`](assert:observability-and-audit.client-address.trusted-proxy "'client_ip=' + facts.access_log.client_ip"). `example:observability-and-audit.client-address.trusted-proxy`

## What is never recorded

Logs and the request security context hold no credentials. A token exchange sent with an
authorization code in the query string, an `Authorization` header, and a cookie leaves none of
the three values in any log record or in the context. The recorded target is [`/oauth2/token`](assert:observability-and-audit.secrets.not-recorded "facts.request_target"),
without the query. `example:observability-and-audit.secrets.not-recorded`

The input of an Open Policy Agent (OPA) policy holds more than a log may hold: the claims of
both tokens and the labels of the service and the agent. The scenario gives the agent and the
service labels with marker values and sends marker values as credentials. After a permitted
exchange, a denial, three policy faults, and a rejected bundle revision, no log record, span, or
metric of the broker holds a marker, a token, or the address of the bundle server. An input that
reaches a log call prints as a fixed placeholder, not as its content. `example:observability-and-audit.policy.input-not-recorded`

The binding logging standard forbids more than these scenarios check: tokens, client secrets, key
material, request bodies, and end-user profile data. See "Sources".

## Audit records

An audit record is a structured log record written after a change commits. Its field `event`
names what happened. The value is an identifier with three parts, such as `consent.grant.revoked`.
The log is operational evidence. For selected events the broker can also keep the record itself;
see "The domain event ledger" below.

When Alice grants the *Research Assistant* access, the broker writes one record per committed
write. The record names the event
([`consent.grant.created`](assert:observability-and-audit.audit.grant-records "facts.events['consent.grant.created'] == 1") or
[`consent.grant.updated`](assert:observability-and-audit.audit.grant-records "facts.events['consent.grant.updated'] == 1")), the
`principal`, the `agent_id`, the `grant_id`, the timestamps of the grant, and the granted
permission sets with the IDs of their granted capabilities. It does not contain the agent's display name or
description, or the permission set's description. Two concurrent first submissions produce
[one grant](assert:observability-and-audit.audit.grant-records "facts.stored_grants.size() == 1") and [two records](assert:observability-and-audit.audit.grant-records "facts.events.size() == 2 && facts.events.all(k, facts.events[k] == 1)"), one for each write. A later identical submission changes nothing and writes
[no record](assert:observability-and-audit.audit.grant-records "facts.records_after_later_submission.size() == 2"). `example:observability-and-audit.audit.grant-records`

A record written inside a request also gets `trace_id` and `actor` from the request security
context, as described above for the authorization audit record.

Changes by an administrator are recorded the same way. Creating or updating an agent or a
permission set writes one record: [`agents.agent.created`](assert:observability-and-audit.audit.definition-changes "facts.agent_created_events[0]"), [`agents.agent.updated`](assert:observability-and-audit.audit.definition-changes "facts.update_events[0]"),
[`permissionset.permission_set.created`](assert:observability-and-audit.audit.definition-changes "facts.permission_set_created_events[0]"), or [`permissionset.permission_set.updated`](assert:observability-and-audit.audit.definition-changes "facts.update_events[3]"). Updating a
capability group writes [`capability.capability_group.updated`](assert:observability-and-audit.audit.definition-changes "facts.update_events[2]"). The record has the ID and the
new definition: the permission sets and service requirements of an agent, the capability entries
of a permission set, or the capabilities of a group with their service scopes. For an update it
also has the values and `updated_at` that the broker saw before. Its `actor` is the administrator, or
`anonymous` when the request names nobody, and its `trace_id` is that of the request. A rejected
edit writes [no record](assert:observability-and-audit.audit.definition-changes "facts.records_after_rejected_edit == null"). `example:observability-and-audit.audit.definition-changes`

A deletion writes [`consent.grant.revoked`](assert:observability-and-audit.audit.deletions "facts.deletion_events[0]"), [`agents.agent.deleted`](assert:observability-and-audit.audit.deletions "facts.deletion_events[1]"), or
[`permissionset.permission_set.deleted`](assert:observability-and-audit.audit.deletions "facts.deletion_events[2]") [once](assert:observability-and-audit.audit.deletions "facts.deletion_events.size() == 3"), with the `actor` and the `trace_id` of the request. A
second delete of the same thing finds nothing and writes no record. `example:observability-and-audit.audit.deletions`

The revocation record describes the grant that is now gone: the `principal`, the `agent_id`, the
`grant_id`, `valid_until`, `updated_at`, the granted permission sets, and the time `revoked_at`.
It also has a list `references`. Each entry names one related object, which is
[the agent, a granted permission set, or an included service](assert:observability-and-audit.audit.deletions "facts.revocation_references.all(r, r.type in ['agent', 'permission_set', 'service']) && ['agent', 'permission_set', 'service'].all(t, facts.revocation_references.exists(r, r.type == t))"),
with [its `type`, its `id`, and the `display_name`](assert:observability-and-audit.audit.deletions "facts.revocation_references.all(r, 'type' in r && 'id' in r && 'display_name' in r)")
that it had at that moment. `example:observability-and-audit.audit.deletions`
The record looks like this (illustration, shortened):

```json
{
  "level": "INFO",
  "msg": "grant revoked",
  "event": "consent.grant.revoked",
  "principal": "user@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "grant_id": "990e8400-e29b-41d4-a716-446655440020",
  "references": [
    {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Research Assistant"},
    {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
    {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub"}
  ],
  "revoked_at": "2026-11-12T10:15:00.123Z",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "actor": "user@example.com"
}
```

Each generate, promote, and remove of a CIMD client-authentication key writes a record with
[only `event`, `key_id`, `operation`, and `outcome`](assert:observability-and-audit.audit.cimd-key-lifecycle "facts.lifecycle_records.all(r, r.all(k, k in ['time', 'level', 'msg', 'event', 'key_id', 'operation', 'outcome']))")
([`success`](assert:observability-and-audit.audit.cimd-key-lifecycle "facts.lifecycle_records[0].outcome") or [`rejected`](assert:observability-and-audit.audit.cimd-key-lifecycle "facts.lifecycle_records[4].outcome")). The event is, for example,
[`cimd.client_key.generated`](assert:observability-and-audit.audit.cimd-key-lifecycle "facts.lifecycle_records[0].event"), or
[`cimd.client_key.generate_rejected`](assert:observability-and-audit.audit.cimd-key-lifecycle "facts.lifecycle_records[4].event") for a refused
attempt. The record holds no key material. `example:observability-and-audit.audit.cimd-key-lifecycle`

The record of a token exchange names the stage of the **Caller Policy** that the broker asked last.
With a policy of the type `cel+opa`, the CEL Expression runs first and the OPA policy second;
see [Token exchange](token-exchange.md#a-policy-decides-which-gateways-may-exchange). The field
`authorization_engine` is
[`cel`](assert:observability-and-audit.audit.policy-engine "facts.stopped_by_cel.authorization_engine") when the expression rejects the caller, and also
[`cel`](assert:observability-and-audit.audit.policy-engine "facts.ended_before_opa.authorization_engine") when the expression allows and the exchange ends before the
broker asks the OPA policy, here with the `token_exchange.failure_detail`
[`resource_unregistered`](assert:observability-and-audit.audit.policy-engine "facts.ended_before_opa['token_exchange.failure_detail']"). These records have
[no `policy_label` and no `policy_admission_id`](assert:observability-and-audit.audit.policy-engine "['policy_label', 'policy_admission_id'].all(k, !(k in facts.stopped_by_cel) && !(k in facts.ended_before_opa))").
The field is
[`opa`](assert:observability-and-audit.audit.policy-engine "facts.stopped_by_opa.authorization_engine") when the OPA policy denies, and
[`opa`](assert:observability-and-audit.audit.policy-engine "facts.passed_both.authorization_engine") when both stages allow and the event is
[`token_exchange.token.exchanged`](assert:observability-and-audit.audit.policy-engine "facts.passed_both.event"). These records name the revision of the
policy bundle that decided: `policy_label` is
[`token-exchange=initial`](assert:observability-and-audit.audit.policy-engine "facts.stopped_by_opa.policy_label") for the denial and
[`token-exchange=approved`](assert:observability-and-audit.audit.policy-engine "facts.passed_both.policy_label") after a new revision, and each has a
[`policy_admission_id`](assert:observability-and-audit.audit.policy-engine "'policy_admission_id' in facts.stopped_by_opa && 'policy_admission_id' in facts.passed_both"). `example:observability-and-audit.audit.policy-engine`

The `impersonation.decision.recorded` audit event is on [Impersonation](impersonation.md). The
audit event for protected resources is on [Third-party service registration](third-party-service-registration.md).

### The domain event ledger

A log store keeps records only for some time, and it is not part of the broker. The **Domain
Event Ledger** is part of the broker's own storage; in PostgreSQL it is the table `domain_events`.
When the ledger is on, the broker stores there the audit record of each selected event. One event
is selected today: `consent.grant.revoked`.

The ledger is off by default. The operator turns it on and limits how long a row stays
(illustration, from the configuration reference, with the default values):

```yaml
domain_events:
  enabled: true        # default false
  write_timeout: 1s    # 100ms to 10s
  retention:
    period: 2160h      # 90 days; 24h to 8760h
    interval: 1h       # time between retention runs; 1s to 24h
    batch_size: 1000   # rows per delete statement; 1 to 10000
```

The broker refuses a value outside these ranges, also while the ledger is off. `example:observability-and-audit.ledger.configuration-bounds`

Alice revokes her grant for the *Research Assistant*, and the broker answers [`204`](assert:observability-and-audit.ledger.revocation-stored "response.status"). The ledger
then has [exactly one row](assert:observability-and-audit.ledger.revocation-stored "facts.stored_events.size() == 1"). The row has an ID, the event [`consent.grant.revoked`](assert:observability-and-audit.ledger.revocation-stored "facts.stored_events[0].Event"), the time of the
record, and the time of storage. Alice is its `principal` and its `actor`, and its `trace_id` is
the Trace ID of her request. Its `attributes` hold the `agent_id`, the `grant_id`, and the
`references` to the agent, the permission set, and the service. Creating the grant stored no row.
When an administrator later renames the agent and deletes it, the row does not change: it still
has the old name. `example:observability-and-audit.ledger.revocation-stored`

The row and the log record say the same. The broker stores the row only after the grant is gone,
and the `attributes` of the row equal the remaining fields of the log record. `example:observability-and-audit.ledger.same-as-audit-record`
The ledger gets `principal`, `actor`, and `operator_principal` as the central principal policy
renders them for the log. It never holds another form of these values. `example:observability-and-audit.ledger.principal-policy`

The ledger does not depend on the level of the log output. A broker whose log shows only errors
still stores a selected event that it logs at `Info`. `example:observability-and-audit.ledger.log-level`

Only a committed change gets a row. When Alice revokes the same grant again, the broker answers
[`404`](assert:observability-and-audit.ledger.second-revocation "response.status where last"), writes no audit record, and the ledger keeps its one row. `example:observability-and-audit.ledger.second-revocation`
With the ledger off, the revocation succeeds and the audit record is logged as before, and the
table gets no row. `example:observability-and-audit.ledger.disabled`

The broker writes the row after the change commits, in a separate write. A failure of that write
does not fail the request. When PostgreSQL rejects the insert, Alice still gets [`204`](assert:observability-and-audit.ledger.write-failure "response.status") and the
audit record is still logged. No row is stored. The broker writes one [`ERROR`](assert:observability-and-audit.ledger.write-failure "facts.failure_record.level") record with the
event [`domain_event.ledger.write_failed`](assert:observability-and-audit.ledger.write-failure "facts.failure_record.event"), the `failed_event`, the `error_kind`, and the Trace ID
of the request. It [adds one](assert:observability-and-audit.ledger.write-failure "facts.write_failures_added == 1") to the counter `domain_events.write_failures` and records
[one measurement](assert:observability-and-audit.ledger.write-failure "facts.failed_duration_measurements == 1") with `outcome=failed` in the histogram `domain_events.write.duration`. `example:observability-and-audit.ledger.write-failure`

A revocation can commit and still end in an error. The broker deletes the grant and then cannot
clean up the refresh sessions that belong to it. It answers [`500`](assert:observability-and-audit.ledger.cleanup-failure "response.status where !last"), and the grant stays deleted.
The ledger has [one row](assert:observability-and-audit.ledger.cleanup-failure "facts.stored_events.size() == 1") for the deletion, with `refresh_cleanup` set to [`failed`](assert:observability-and-audit.ledger.cleanup-failure "facts.stored_events[0].Attributes.refresh_cleanup") and the full
snapshot of the deleted grant: `valid_until`, `updated_at`, `granted_permission_sets`, and
`revoked_at`. A repeated request gets [`404`](assert:observability-and-audit.ledger.cleanup-failure "response.status where last") and adds no row. `example:observability-and-audit.ledger.cleanup-failure`

The ledger holds principals, so no row stays for ever. The broker deletes each row whose time of
storage is older than `domain_events.retention.period`. With a period of 24 hours, a row that was
stored two days ago is gone after the next run, and a fresh row stays. The broker writes no log
record for the deletion and counts nothing. `example:observability-and-audit.ledger.retention`
Retention runs only while the ledger is on. The first run is at start, and shutdown stops the
runs. A broker that starts with the ledger off leaves old rows in the table. `example:observability-and-audit.ledger.retention-follows-switch`

### A user reads their own activity

The ledger also has a reader: the user that an event belongs to. With the ledger on, a signed-in
user reads their own stored events with `GET /api/me/activity`. The request has no input that
selects a user. An event belongs to the user whose **Principal** is the stored `principal` of the
row.

In these scenarios the agent has the name *Test Agent Valid*, and the second user is
`another-user@example.com`.

Alice revokes her grant. The consent API then reports no grant for the agent. Her activity still
shows what happened: `example:observability-and-audit.activity.own-revocation`

```http example="observability-and-audit.activity.own-revocation"
GET /api/me/activity HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": {
        "agent_id": "550e8400-e29b-41d4-a716-446655440000",
        "grant_id": "990e8400-e29b-41d4-a716-446655440020",
        "granted_permission_sets": [
          {"permission_set_id": "00000000-0000-0000-0000-000000000001"}
        ],
        "references": [
          {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Test Agent Valid"},
          {"type": "permission_set", "id": "00000000-0000-0000-0000-000000000001", "display_name": "Default Test Permission Set"},
          {"type": "service", "id": "00000000-0000-0000-0000-000000000002", "display_name": "Test Service 00000000-0000-0000-0000-000000000002"}
        ]
      }
    }
  ]
}
```

The entry has the ID and the event time of the ledger row. A second read gives the same answer,
and a read adds no row to the ledger.

An entry is not the ledger row. It has [four members](assert:observability-and-audit.activity.documented-members "response.body.data[0].size() == 4 where request.method == 'GET'"): `id`, `event`, `occurred_at`, and
`attributes`. For a revocation the attributes are at most the [four](assert:observability-and-audit.activity.documented-members "response.body.data[0].attributes.size() == 4 where request.method == 'GET'") of the block above. The
response does not contain the `principal`, the `actor`, the `trace_id`, the time of storage, the
`valid_until`, `updated_at`, and `revoked_at` of the grant, or the IDs of the granted
capabilities. `example:observability-and-audit.activity.documented-members`

The names in `references` are those of the time of the event. After an administrator renames the
agent and deletes it, the entry still says [`Test Agent Valid`](assert:observability-and-audit.activity.recorded-name "response.body.data[0].attributes.references[0].display_name where last"), and the new name is not in
the response. `example:observability-and-audit.activity.recorded-name`

A user without stored events gets an empty list, not an error: `example:observability-and-audit.activity.no-events`

```http example="observability-and-audit.activity.no-events"
GET /api/me/activity HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "data": []
}
```

A request without an authenticated user gets [`401`](assert:observability-and-audit.activity.unauthenticated "response.status where !('x-remote-user' in request.headers)") and no event data. `example:observability-and-audit.activity.unauthenticated`

#### Nobody sees an event of another user

Alice and the second user each revoke a grant for the same agent. The second user reads
[one entry](assert:observability-and-audit.activity.own-events-only "response.body.data.size() == 1 where request.method == 'GET'"), their own. Neither the ID of Alice's event nor the ID of her grant is in the
response. `example:observability-and-audit.activity.own-events-only`
The second user cannot ask for the events of Alice. The request
[`GET /api/me/activity?principal=user%40example.com`](assert:observability-and-audit.activity.other-user-rejected "request.method + ' ' + request.target where last") gets [`400`](assert:observability-and-audit.activity.other-user-rejected "response.status where last") with the message
[`query parameter is not supported`](assert:observability-and-audit.activity.other-user-rejected "response.body.message where last"). `example:observability-and-audit.activity.other-user-rejected`

The comparison of principals is exact. A row without a principal belongs to nobody, and a row
whose principal differs from Alice's only in the case of one letter is not hers. With only these
two rows in the ledger, Alice reads [an empty list](assert:observability-and-audit.activity.exact-principal "response.body.data.size() == 0"). `example:observability-and-audit.activity.exact-principal`

One event is a supported activity event today: `consent.grant.revoked`. A row of Alice with
another event, here `consent.grant.created`, is not returned, and the response does not contain
its ID or its event name. `example:observability-and-audit.activity.unsupported-event`

#### Paging through a long history

The newest entry comes first. The query parameter `limit` sets the size of a page. A response has
`next_cursor` only when a further page exists. Alice has three revocations and asks for two: `example:observability-and-audit.activity.paging`

```http example="observability-and-audit.activity.paging"
GET /api/me/activity?limit=2 HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "data": [
    {
      "id": "01a23640-2f3a-7b12-8e30-e17c4055a098",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:25:00.123456Z",
      "…": "…"
    },
    {
      "id": "01a23640-2f3a-77d2-976d-8da7c5547dbf",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:20:00.123456Z",
      "…": "…"
    }
  ],
  "next_cursor": "…"
}
```

She sends the value of `next_cursor` as the query parameter `cursor`. The second page has
[one entry](assert:observability-and-audit.activity.paging "response.body.data.size() == 1 where 'cursor' in request.query"), the oldest, and [no `next_cursor`](assert:observability-and-audit.activity.paging "!('next_cursor' in response.body) where 'cursor' in request.query"). Each entry was returned one time.

A cursor is a place in the history, not a page number. Alice reads the first page and then
revokes another grant. The same cursor still returns the same second page; the new entry does not
move it. `example:observability-and-audit.activity.stable-page`

A cursor does not carry the identity of the reader. The revocations of Alice and the second user
alternate in time. Alice pages through hers one at a time and sees only her own. The second user
then sends a cursor that Alice got, and reads [two entries](assert:observability-and-audit.activity.cursor-of-another-user "response.body.data.size() == 2 where last"), both their own. `example:observability-and-audit.activity.cursor-of-another-user`

The broker rejects wrong paging input with `400`; it does not correct it. `?limit=101` and
`?limit=0` get the message [`limit must be between 1 and 100`](assert:observability-and-audit.activity.invalid-paging-input "response.body.message where request.target.endsWith('?limit=101') || request.target.endsWith('?limit=0')"). A cursor that the broker cannot
read, such as `?cursor=not-a-cursor`, gets [`cursor is not valid`](assert:observability-and-audit.activity.invalid-paging-input "response.body.message where request.target.endsWith('?cursor=not-a-cursor')"). An empty or repeated
parameter is rejected in the same way. `example:observability-and-audit.activity.invalid-paging-input`

#### Activity is unavailable while the ledger is off

With `domain_events.enabled` set to `false`, the broker serves no activity. This holds also when
the table still has a row of Alice from an earlier time: `example:observability-and-audit.activity.ledger-off`

```http example="observability-and-audit.activity.ledger-off"
GET /api/me/activity HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 404 Not Found
Cache-Control: no-store

{
  "error": "not found",
  "message": "activity is not available"
}
```

The answer contains no event data.

## The system in aggregate

Metrics have no user in them. No metric carries a principal, a session ID, or a grant ID.

The session-health gauge `oauth2session.sessions` counts stored **UserSession** records. Its only
attributes are [`service_id`, `expiry`, and `refreshable`](assert:observability-and-audit.metrics.session-health-attributes "facts.attribute_keys == ['expiry', 'refreshable', 'service_id']"). `example:observability-and-audit.metrics.session-health-attributes`

The gauge reads PostgreSQL once for each export. When that query fails, the gauge reports no
points and the broker logs the warning `session health query failed`; the next export has the
counts again. `example:observability-and-audit.metrics.health-query-failure`
With `token_refresh.health_metrics.enabled` set to `false`, the broker issues no query at all. `example:observability-and-audit.metrics.health-disabled`

Refresh outcomes are counted per service. A sweep that refreshes one session at GitHub and fails
on a session of another service adds [one](assert:observability-and-audit.metrics.refresh-outcomes "facts.sweep_refreshed.size() == 1 && facts.sweep_refreshed.all(k, facts.sweep_refreshed[k] == 1)")
to `oauth2session.sweep.refreshed` for the first and [one](assert:observability-and-audit.metrics.refresh-outcomes "facts.sweep_failed.size() == 1 && facts.sweep_failed.all(k, facts.sweep_failed[k] == 1)")
to `oauth2session.sweep.failed` for the second, with the reason as `failure_detail`. `example:observability-and-audit.metrics.refresh-outcomes`

| Instrument | Kind | Attributes |
|---|---|---|
| `oauth2session.sessions` | Gauge | `service_id`, `expiry` (`valid`, `expiring`, `expired`, `unknown`), `refreshable` |
| `oauth2session.sweep.refreshed`, `oauth2session.sweep.failed` | Counter | `triggered_by`, `service_id`, `failure_detail` on failures |
| `oauth2session.proactive_refresh.triggered`, `oauth2session.proactive_refresh.failed` | Counter | `triggered_by`, `service_id`, `failure_detail` on failures |
| `oauth2session.sweep.duration` | Histogram | `outcome`, `dry_run` |
| `domain_events.write_failures` | Counter | `error_kind` |
| `domain_events.write.duration` | Histogram | `outcome` |

What the sweep and the refresh do is on [Third-party sessions](third-party-sessions.md).

The filter counts every token exchange in `extproc.token_exchange.requests` and measures it in
`extproc.token_exchange.duration`. Both carry the same [six](assert:observability-and-audit.extproc.metrics "facts.metric_labels.size() == 6") `token_exchange.*` attributes as the
span below and no caller-supplied value. For a successful exchange the outcome is [`success`](assert:observability-and-audit.extproc.metrics "facts.metric_labels['token_exchange.outcome']") and
the failure and recovery attributes are [`none`](assert:observability-and-audit.extproc.metrics "['token_exchange.failure_stage', 'token_exchange.failure_detail', 'token_exchange.recovery_action', 'token_exchange.recovery_target'].all(k, facts.metric_labels[k] == 'none') ? 'none' : 'mixed'"). `example:observability-and-audit.extproc.metrics`

The filter also counts the decisions of its approval gate; see [Tool approvals](tool-approvals.md).

## A re-authentication challenge is not a failure

The filter can answer the gateway with an error for two different reasons, and the operator must
not page anyone for the first.

The user must reconnect an account. The broker refuses the exchange and names a recovery URL. The
filter answers [`403`](assert:observability-and-audit.extproc.reauth-challenge "facts.status") with a challenge. Its span has the outcome [`reauth_required`](assert:observability-and-audit.extproc.reauth-challenge "facts.outcome"), and the span
status [stays unset](assert:observability-and-audit.extproc.reauth-challenge "facts.span_status == 0"): `example:observability-and-audit.extproc.reauth-challenge`

```text
extproc.token_exchange     status=Unset
  token_exchange.outcome=reauth_required
  token_exchange.failure_stage=exchange_routing
```

The broker refuses the exchange and names no recovery URL. The filter answers [`500`](assert:observability-and-audit.extproc.broker-failure "facts.status"). The span
status is [`Error`](assert:observability-and-audit.extproc.broker-failure "facts.span_status == 1"), and the attributes say what the broker answered: `example:observability-and-audit.extproc.broker-failure`

```text
extproc.token_exchange     status=Error
  token_exchange.outcome=authentication_failed
  token_exchange.failure_stage=exchange_routing
  token_exchange.failure_detail=credential_rejected
  token_exchange.recovery_action=none
  token_exchange.broker_status_code=400
  token_exchange.oauth_error_code=invalid_grant
```

An alert on spans with status `Error`, or on `token_exchange.outcome`, therefore separates users
who must act from a system that is broken. The span never carries the requested resource URI.

## Not yet on this page

- Child spans for envelope encryption, and the success path of a key-set fetch. The table lists
  the names, but no test asserts them.
- HTTP request metrics and Go runtime metrics of the broker. No test reads them.
- The effect of the sampling rate and of each propagator, and exporter headers on the way to the
  collector. Tests cover only how these options are loaded and validated.
- Audit records for services, stored credentials, signing keys, and token issuance other than
  impersonation.
- Audit records for the creation and the deletion of a capability group.
- Other events in the ledger and in activity. Only `consent.grant.revoked` is selected.
- A screen that shows activity. The broker has none; activity is an API.
- Activity entries whose stored attributes or references have an unexpected form, and the order
  of entries with the same event time. Scenarios cover them; this page does not show them.
- Activity under a principal policy that changes principals. The decision makes activity
  unavailable then. Only unit tests cover it.
- The effect of retention on activity, and filters on activity. No scenario shows them.
- A ledger write that times out, and a broker that stops between the commit and the ledger write.
  The decision accepts that such a row can be missing. No scenario shows either case.
- Retention with more than one broker replica, and the time within which an expired row is
  deleted. Only integration and unit tests cover them.
- The limits of `references`: 64 entries, 255 bytes for each name, and the flag
  `references_truncated`. Only a unit test covers them.
- The latency that the ledger adds to a revocation. A separate measurement compares the two
  settings; it is not part of this check.
- Principals on spans. The standard reserves the rule; the mechanism does not exist yet.
- The span, the metrics, and the bundle log events of the OPA policy for token exchange.
  Scenarios in `tests/e2e/opa_token_exchange_authorization_test.go` assert the span
  `tokenexchange.token_exchange.opa_evaluate` and the events for an admitted and a rejected
  revision. `docs/reference/telemetry.md` lists the names.
- The `authorization_engine` field of the delegation lookup and of the approval calls.

## Sources

The behavior on this page was decided in `specs/017-opentelemetry-support/spec.md`,
`specs/027-extproc-otel/spec.md`, `specs/033-request-security-context/spec.md`, the metrics
part of `specs/053-session-auto-refresh/spec.md`, `specs/20261118-125900-domain-event-ledger/spec.md`, and
`specs/20261202-084134-activity-read-path/spec.md`. The audit records for capabilities come from
`specs/20261127-140720-capability-model/spec.md`. The policy fields of the token-exchange record
and the rule for the policy input come from `specs/20261211-123753-opa-token-exchange/spec.md`
and `specs/20261223-080512-cel-opa-policy-type/spec.md`, with
`adrs/20261211-131810-opa-token-exchange-authorization.md` and
`adrs/20261223-081718-cel-opa-policy-type.md`. The decisions are
`adrs/011-opentelemetry-provider-pattern.md`, `adrs/027-extproc-telemetry-shared-dependency.md`,
`adrs/20261118-125900-domain-events-as-typed-log-records.md`,
`adrs/20261202-115313-domain-event-references.md`,
`adrs/20261216-071624-activity-owner-matching-and-pagination.md`,
and `adrs/033-request-security-context-propagation.md`. The
binding standards are `coding-standards/OPENTELEMETRY.md` and `coding-standards/LOGGING.md`. The
options are in `docs/configuration.md`. The scenarios are in `tests/e2e/telemetry_test.go`,
`tests/e2e/request_security_context_test.go`, `tests/e2e/session_metrics_test.go`,
`tests/e2e/extproc/telemetry_test.go`, `tests/e2e/extproc/request_trace_context_test.go`,
`tests/e2e/extproc/agentgateway_otel_e2e_test.go`, `tests/e2e/grant_diagnostics_test.go`,
`tests/e2e/domain_event_ledger_test.go`, `tests/e2e/activity_read_path_test.go`,
`tests/e2e/opa_token_exchange_authorization_test.go`, `tests/e2e/cel_opa_policy_test.go`, and `tests/integration/grant_lifecycle_audit_test.go`.
The activity operation is in `api/enduser/openapi.yaml`.
The ledger and activity scenarios use the embedded PostgreSQL server of the suite. Unit tests under `internal/` prove the child
spans, the telemetry configuration, the key audit records, and the ledger's configuration,
principal policy, log level, and retention switch.
