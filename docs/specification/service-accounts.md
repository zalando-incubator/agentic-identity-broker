---
title: "Service accounts"
description: Living specification of how an administrator attaches a ready-signed JWT to a third-party service as a service account, recognises it, replaces it, lets an agent link it, and removes it. Every example on this page is checked against tests.
---

# Service accounts

A **Service Account** is a machine credential that a third-party service issued to software, not
to a person. An administrator registers it with the broker and attaches it to one third-party
service. This page describes what the broker checks, what it keeps, and what it shows afterwards,
in the order an administrator meets the behavior.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

A company runs an internal service, the *Company Platform*. The broker knows it as a third-party
service with the canonical ID `company-platform`. Users already hold sessions with it.

The company also runs a triage agent. The company's identity provider,
[`https://idp.example.com`](assert:service-accounts.register.create "response.body.credential_summary.iss"),
signed a JWT for that agent with the subject
[`triage-bot`](assert:service-accounts.register.create "response.body.credential_summary.sub") and the key ID
[`2026-11`](assert:service-accounts.register.create "response.body.credential_summary.kid"). The JWT is
valid for 30 days. The broker took no part in signing it and holds no key for it.

The platform administrator,
[`admin@example.com`](assert:service-accounts.register.create "request.headers['x-remote-user']"), wants the broker to keep this JWT for the
Company Platform, under a name, and with a limit on the scopes it may ever stand for. That limit
is the account's **Ceiling**.

## Registering a ready-signed JWT

The administrator sends the JWT to the service's account collection. The **Kind**
[`jwt_bearer`](assert:service-accounts.register.create "response.body.kind") and the **Credential Format**
[`signed_jwt`](assert:service-accounts.register.create "response.body.credential_summary.format") say what the credential is. The broker creates the
account and says where it lives: `example:service-accounts.register.create`

```http example="service-accounts.register.create"
POST /api/services/company-platform/service-accounts HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "platform-triage-bot",
  "kind": "jwt_bearer",
  "scopes": ["read"],
  "credential": {
    "format": "signed_jwt",
    "use": "access_token",
    "jwt": "…"
  }
}

HTTP/1.1 201 Created
Location: /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts/990e8400-e29b-41d4-a716-446655440011
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440011",
  "service_id": "880e8400-e29b-41d4-a716-446655440010",
  "canonical_id": "platform-triage-bot",
  "kind": "jwt_bearer",
  "scopes": ["read"],
  "narrowing": "none",
  "credential_summary": {
    "format": "signed_jwt",
    "use": "access_token",
    "iss": "https://idp.example.com",
    "sub": "triage-bot",
    "kid": "2026-11",
    "fingerprint": "SHA256:…",
    "…": "…"
  },
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

Four details are worth noticing:

- The request names the service as
  [`company-platform`](assert:service-accounts.register.create "request.path.split('/')[3]"). `Location` and `service_id` show the
  service's UUID. The account has a UUID of its own, and its name is unique within the service.
- The response does not contain the JWT, and neither does any later response. The broker shows a
  **Credential Summary** in its place.
- `narrowing` is [`none`](assert:service-accounts.register.create "response.body.narrowing"): the broker can only keep this JWT as it is. It cannot ask for less than
  the Ceiling. The administrator does not set this value.
- The response has [no status](assert:service-accounts.register.create "!('status' in response.body)"). The status is a separate resource, described below.

### What the summary shows

The summary lets an administrator recognise a credential without access to it. It repeats the
issuer (`iss`), the subject (`sub`), and the key ID (`kid`) that the JWT states. It also carries
`exp`, the expiry as the JWT states it, in seconds since 1970. The `fingerprint` is
[`SHA256:`](assert:service-accounts.register.create "response.body.credential_summary.fingerprint.substring(0, 7)")
followed by the base64 SHA-256 digest of the exact JWT. `example:service-accounts.register.create`
Two different JWTs have two different fingerprints, so an administrator who lists the accounts of
a service can tell which token each account holds. The list contains no credential. `example:service-accounts.register.list`

A member that the JWT does not state is absent from the summary. A JWT without `exp` is accepted,
and its summary
[has no `exp` member](assert:service-accounts.register.no-expiry "!('exp' in response.body.credential_summary) where request.method == 'POST'").
`example:service-accounts.register.no-expiry`

The administrator reads one account by its UUID or by its name. Both reads return the
representation that the list shows, with the header
[`ETag: "1"`](assert:service-accounts.register.read "'ETag: ' + response.headers.etag where request.path != '/api/services/company-platform/service-accounts'"). `example:service-accounts.register.read`

A service account can also carry labels and annotations in a `metadata` member. `example:service-accounts.metadata.labels`

### The broker checks the form, not the signature

The broker never verifies the signature of the JWT, and it has no key to do so. In every scenario
on this page a key that exists only inside the test signs the JWT, and the broker accepts it. `example:service-accounts.register.create`
This is deliberate. The broker never accepts the stored JWT as proof of anything: the values in
the summary are for display and for the account's status only. The rule that the broker verifies
the signature of client assertions, actor tokens, and signed subject tokens is unchanged; a stored
JWT is none of these.

### What is stored

The broker encrypts the JWT before it stores it. The stored bytes do not contain the JWT.
Decrypted for the service that owns the account, they contain the JWT as the administrator
submitted it. They cannot be decrypted for another service. `example:service-accounts.storage.encrypted`
When encryption fails, the broker stores nothing. There is no plaintext fallback. `example:service-accounts.storage.no-plaintext-fallback`
[Storage and encryption](storage-and-encryption.md) describes the keys.

### An account belongs to one service

The account collection exists only under a service that the broker knows. For an unknown service
UUID or name, create and list both answer
[`404`](assert:service-accounts.register.unknown-service "response.status where request.path != '/api/services/company-platform/service-accounts'") Not Found with the error
[`service not found`](assert:service-accounts.register.unknown-service "response.body.error where request.path != '/api/services/company-platform/service-accounts'"). `example:service-accounts.register.unknown-service`

A name is taken per service. A second account named `platform-triage-bot` on the Company
Platform gets `409 Conflict` with the message
`service account canonical_id already exists on this service`. The same name on another service
is accepted. `example:service-accounts.register.name-taken`

An account can only be addressed through its own service. An update that addresses the UUID of
an account of another service gets
[`404`](assert:service-accounts.change.other-service "response.status where request.method == 'PUT'") Not Found, and both accounts stay as they were. `example:service-accounts.change.other-service`

## Credentials that cannot work are refused

The broker does not verify the signature, but it refuses a credential that could never work.
Suppose the administrator pastes a JWT whose header says `"alg": "none"`: `example:service-accounts.refuse.unsigned`

```http example="service-accounts.refuse.unsigned"
POST /api/services/company-platform/service-accounts HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "platform-planner-bot",
  "kind": "jwt_bearer",
  "scopes": ["read", "write"],
  "credential": {"format": "signed_jwt", "use": "access_token", "jwt": "…"}
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "credential.jwt must be a signed compact JWS"
}
```

Nothing is stored: the service still has
[no accounts](assert:service-accounts.refuse.unsigned "response.body.size() == 0 where last"). A JWT whose header has no `alg` gets the
same answer. `example:service-accounts.refuse.unsigned`

Every refusal is
[`400`](assert:service-accounts.refuse.unsigned "response.status where request.method == 'POST'") Bad Request with the error
[`validation failed`](assert:service-accounts.refuse.unsigned "response.body.error where request.method == 'POST'"). The message names the rule:

| The credential | Message |
|---|---|
| Is not a compact JWS with a JSON header and JSON claims. A leading space or a trailing line break is enough. `example:service-accounts.refuse.malformed` | [`credential.jwt must be a compact JWS with valid JWT claims`](assert:service-accounts.refuse.malformed "response.body.message where request.method == 'POST'") |
| States an `exp` that is at or before the time of the request `example:service-accounts.refuse.expired` | [`credential.jwt is expired`](assert:service-accounts.refuse.expired "response.body.message where request.method == 'POST'") |
| Is longer than 16384 bytes `example:service-accounts.refuse.too-large` | [`credential.jwt must be at most 16384 bytes`](assert:service-accounts.refuse.too-large "response.body.message where request.method == 'POST'") |
| States a `use` other than `access_token` `example:service-accounts.refuse.unsupported` | [`credential.use must be access_token`](assert:service-accounts.refuse.unsupported "response.body.message where request.method == 'POST' && request.body.credential.use != 'access_token'") |
| States a `format` other than `signed_jwt` `example:service-accounts.refuse.unsupported` | [`credential.format must be signed_jwt`](assert:service-accounts.refuse.unsupported "response.body.message where request.method == 'POST' && request.body.credential.format != 'signed_jwt'") |

The rest of the request follows the same pattern. A `kind` other than `jwt_bearer` is refused
with
[`kind must be jwt_bearer`](assert:service-accounts.refuse.unsupported "response.body.message where request.method == 'POST' && request.body.kind != 'jwt_bearer'").
`example:service-accounts.refuse.unsupported` A request without a
credential, with an empty or missing Ceiling, or with a name that contains a space is refused
too. `example:service-accounts.refuse.incomplete`

A refusal never repeats the JWT or a part of it. The administrator learns which rule failed, and
the credential does not travel back in an error message. `example:service-accounts.refuse.no-echo`

## Is the account usable?

The status resource of an account answers this question. For the account from the first
example it says
[`ready`](assert:service-accounts.status.ready "response.body.status where request.path.endsWith('/status')"), with
[no failure reason](assert:service-accounts.status.ready "response.body.failure_reason == null where request.path.endsWith('/status')"), and with the expiry that the JWT states as
`credential_expires_at`. The status response has
[no `ETag` header](assert:service-accounts.status.ready "!('etag' in response.headers) where request.path.endsWith('/status')"). `example:service-accounts.status.ready`

The broker does not renew the JWT. When nobody replaces it in time, the status changes at the
stated expiry: `example:service-accounts.status.expired`

```http example="service-accounts.status.expired"
GET /api/services/company-platform/service-accounts/platform-triage-bot/status HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 200 OK

{
  "status": "failed",
  "failure_reason": "credential_expired",
  "credential_expires_at": "2026-12-31T09:00:00Z"
}
```

The account is still listed, with the same summary. Expiry changes what the status resource
says and nothing else. `example:service-accounts.status.expired`

An account whose JWT states no `exp` is
[`ready`](assert:service-accounts.status.no-expiry "response.body.status where last"), and its `credential_expires_at` is
[`null`](assert:service-accounts.status.no-expiry "response.body.credential_expires_at == null where last"). `example:service-accounts.status.no-expiry`

## Replacing the JWT

The identity provider issues a new JWT for the agent, signed with the key
[`2026-12`](assert:service-accounts.change.rotate "response.body.credential_summary.kid"). The
administrator sends it to the same account. This works in the same way for an account that is
still `ready` and for one that has already failed: `example:service-accounts.change.rotate`

```http example="service-accounts.change.rotate"
PUT /api/services/company-platform/service-accounts/platform-triage-bot HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "scopes": ["read"],
  "credential": {
    "format": "signed_jwt",
    "jwt": "…"
  }
}

HTTP/1.1 200 OK
ETag: "2"

{
  "id": "990e8400-e29b-41d4-a716-446655440011",
  "canonical_id": "platform-triage-bot",
  "credential_summary": {
    "use": "access_token",
    "sub": "triage-bot",
    "kid": "2026-12",
    "fingerprint": "SHA256:…",
    "…": "…"
  },
  "…": "…"
}
```

The account keeps its UUID and its name. The summary now shows the new key ID, the new expiry,
and the fingerprint of the new JWT. The request left out `use`, and the summary shows the
default, [`access_token`](assert:service-accounts.change.rotate "response.body.credential_summary.use"). An account that had failed because its JWT expired is
[`ready`](assert:service-accounts.status.recovers "response.body.status where last") again
after the replacement. `example:service-accounts.status.recovers`

A replacement goes through the same checks as a first registration. When it is refused, the
account keeps its JWT, its Ceiling, its summary, and its ETag. `example:service-accounts.change.invalid-credential`

## Changing the Ceiling or the name

An update without a credential keeps the stored JWT. Here the administrator widens the Ceiling: `example:service-accounts.change.ceiling`

```http example="service-accounts.change.ceiling"
PUT /api/services/company-platform/service-accounts/platform-triage-bot HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "scopes": ["write", "read"]
}

HTTP/1.1 200 OK
ETag: "2"

{
  "id": "990e8400-e29b-41d4-a716-446655440011",
  "canonical_id": "platform-triage-bot",
  "scopes": ["read", "write"],
  "credential_summary": {
    "kid": "2026-11",
    "fingerprint": "SHA256:…",
    "…": "…"
  },
  "…": "…"
}
```

The summary is the one from the registration. The broker returns the Ceiling in sorted order.
The JWT in this example carries a claim `scope` with the value
[`read`](assert:service-accounts.change.ceiling "jwt(request.body.credential.jwt).scope where request.method == 'POST'"), and the broker still accepts
[`write`](assert:service-accounts.change.ceiling "'write' in response.body.scopes") in the Ceiling: the administrator declares the Ceiling, and the broker does not
compare it with the JWT. `example:service-accounts.change.ceiling`

An update that states another `canonical_id` renames the account. The account keeps its UUID,
its summary, and its Ceiling. It answers under the new name, and the old name gets
[`404`](assert:service-accounts.change.rename "response.status where last") Not Found. `example:service-accounts.change.rename` A name that another account of the
same service holds is refused with `409 Conflict`, and neither account changes. `example:service-accounts.change.rename-taken`

### The ETag counts the changes

The ETag of an account starts at
[`"1"`](assert:service-accounts.change.ceiling "response.headers.etag where request.method == 'POST'"), and each change in the examples above raised it to
[`"2"`](assert:service-accounts.change.ceiling "response.headers.etag where request.method == 'PUT'"). An update that repeats the stored JWT and the stored Ceiling changes nothing: the answer
is [`200`](assert:service-accounts.change.no-change "response.status where request.method == 'PUT'") OK with the same representation and
the same ETag. `example:service-accounts.change.no-change`

Two administrators can work on the same account. One of them read the account at
[`"1"`](assert:service-accounts.remove.stale-if-match "response.headers.etag where request.method == 'POST'"). The
other has changed the Ceiling since then, so the account is at
[`"2"`](assert:service-accounts.remove.stale-if-match "response.headers.etag where request.method == 'PUT'"). The first now tries to
delete it and sends
[`If-Match: "1"`](assert:service-accounts.remove.stale-if-match "'If-Match: ' + request.headers['if-match'] where request.method == 'DELETE'"), the ETag that they read. The broker answers
[`412`](assert:service-accounts.remove.stale-if-match "response.status where request.method == 'DELETE'") Precondition Failed with the message
[`service account was changed; read it again and retry`](assert:service-accounts.remove.stale-if-match "response.body.message where request.method == 'DELETE'"),
and the account still exists at
[`"2"`](assert:service-accounts.remove.stale-if-match "response.headers.etag where last"). `example:service-accounts.remove.stale-if-match`

An update with a stale `If-Match` gets the same answer. `If-Match` is optional: with the current
ETag, or without the header, the broker carries out the update. `example:service-accounts.change.if-match`

## An agent links an account

An account does nothing by itself. An administrator chooses it for an agent in the agent's
definition: the member `service_account_links` names, for a service, the UUID of one account of
that service. [Agent registration](agent-registration.md#choosing-the-service-account) shows
this member and the checks on it. The broker never links an account by itself, also when a
service holds only one.

The scenarios of this section use another cast. The service is the *Platform*, its account is
`platform-triage`, and the agent *Triage bot* links that account.

A link holds the UUID of the account, not its name. The administrator renames the account to
[`platform-incident-triage`](assert:service-accounts.change.rename-linked "response.body.canonical_id where request.method == 'PUT' && request.path.contains('/service-accounts/')").
The old name gets
[`404`](assert:service-accounts.change.rename-linked "response.status where request.path.endsWith('/platform-triage')") Not Found,
and the agent's definition is the same as before: it shows the same link, and its `updated_at`
did not change. The broker writes no audit record for the agent. `example:service-accounts.change.rename-linked`

A link does not limit what the administrator can do with the account, with one exception:
a linked account cannot be deleted; see [Removing an account](#removing-an-account). A change
to the Ceiling of a linked account is always accepted. What that means for the capabilities
that the agent holds for itself is on
[Agent registration](agent-registration.md#later-changes-are-never-blocked).

## Removing an account

The administrator deletes the account by its name or its UUID: `example:service-accounts.remove.delete`

```http example="service-accounts.remove.delete"
DELETE /api/services/company-platform/service-accounts/platform-triage-bot HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 204 No Content
```

The service's list is
[empty](assert:service-accounts.remove.delete "response.body.size() == 0 where request.method == 'GET' && request.path.endsWith('/service-accounts')") afterwards, and a read of the account by its UUID answers
[`404`](assert:service-accounts.remove.delete "response.status where last") Not Found. `example:service-accounts.remove.delete` A second delete of the same account
also answers
[`404`](assert:service-accounts.remove.unknown "response.status where request.method == 'DELETE' && !request.path.endsWith('-bot')") Not Found. `example:service-accounts.remove.unknown`

An account that an agent links cannot be deleted. Two agents link the Platform's account
`platform-triage`, and the administrator tries to delete it: `example:service-accounts.remove.linked`

```http example="service-accounts.remove.linked"
DELETE /api/services/880e8400-e29b-41d4-a716-446655440020/service-accounts/990e8400-e29b-41d4-a716-446655440021 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "service account is linked by an agent"
}
```

The account stays. The link alone protects it: neither agent in this example has a self-grant.
After the administrator removes the link from one agent, the answer is still
[`409`](assert:service-accounts.remove.linked "response.status where request.method == 'DELETE' && response.body != ''") Conflict.
After the last link is gone, the deletion answers
[`204`](assert:service-accounts.remove.linked "response.status where request.method == 'DELETE' && response.body == ''") No Content,
and the service's list is
[empty](assert:service-accounts.remove.linked "response.body.size() == 0 where last"). `example:service-accounts.remove.linked`

The broker never erases a machine credential as a side effect. A service that holds an account
cannot be deleted. The answer is `409 Conflict` with the message
`cannot delete service: 1 service account(s) are attached to it`, and the service and its account
stay. After the administrator removes the last account, the service can be deleted. `example:service-accounts.remove.service-kept`

## Not yet on this page

- No test shows a token exchange, or any other request of an agent or a user, that uses a
  service account. The tests cover the inventory and the links: registering, reading, changing,
  and removing an account, and an agent's link to it. The page therefore does not say how an
  agent obtains the stored JWT. The decision
  `adrs/20261211-130600-agent-self-grants-and-service-account-links.md` leaves that to a later
  step.
- No scenario on a running broker shows a deletion of an account at the same moment as a write
  of a link to it.
- The audit record for each change to an account, the rule that the JWT never appears in a log,
  a span, or a metric, and the merging of concurrent updates without `If-Match` are covered by
  unit tests only and are not shown here.
- How the broker authenticates itself to a provider for user sessions is on
  [Broker credentials at a third-party service](broker-credentials-at-third-party-services.md).
  How an administrator describes the provider is on
  [Third-party service registration](third-party-service-registration.md).

## Sources

The behavior on this page was decided in
`specs/20261125-152113-service-accounts-stored-jwt/spec.md`,
`specs/20261127-093439-object-labels-annotations/spec.md`,
`specs/20261211-122920-agent-grants-account-links/spec.md`,
`adrs/20261125-154231-service-accounts-stored-jwt.md`, and
`adrs/20261211-130600-agent-self-grants-and-service-account-links.md`. The contract is
`api/admin/openapi.yaml`. The scenarios are in `tests/e2e/service_accounts_register_test.go`,
`tests/e2e/service_accounts_lifecycle_test.go`, `tests/e2e/object_metadata_test.go`, and
`tests/e2e/agent_service_account_links_test.go`. The
storage claims are proven by `tests/integration/service_account_encryption_test.go`.
