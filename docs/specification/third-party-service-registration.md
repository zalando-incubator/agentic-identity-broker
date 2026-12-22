---
title: "Third-party service registration"
description: Living specification of how an administrator describes an external OAuth2 provider, its scopes, and the resources it protects. Every example on this page is checked against tests.
---

# Third-party service registration

An agent can act for a user at an external OAuth2 provider only after the broker knows that
provider. The broker stores each provider as a **ThirdpartyOAuth2Service**. This page describes
how an administrator registers a service and keeps it current, in the order an administrator
meets the behavior.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

A platform team operates the broker. An administrator of that team, `admin@example.com`, works
through the admin API. The team wants the *Research Assistant* agent to read repositories at
*GitHub* for users such as Alice.

Before that can happen, the broker needs four facts about GitHub:

- where GitHub's authorization and token endpoints are,
- which scopes GitHub offers, so that a capability can name them,
- which API addresses GitHub's tokens are good for, so that a token exchange for
  `https://api.github.com` finds this service,
- how the broker proves its own identity to GitHub.

The last fact has its own page, "Broker credentials at a third-party service". The examples here
use the simplest form, a client ID and a client secret that the broker stores.

Every request on this page carries the identity of an authenticated administrator. Most blocks
do not show that header.

## Registering a provider by hand

The administrator sends one description of GitHub: `example:third-party-service-registration.service.create`

```http example="third-party-service-registration.service.create"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "GitHub Test Service",
  "oauth2_flavor": "github",
  "client_id": "Iv1.1234567890abcdef",
  "client_secret": "…",
  "issuer_uri": "https://github.com",
  "discovery": {
    "enable_discovery": false
  },
  "endpoints": {
    "token_endpoint": "https://github.com/login/oauth/access_token",
    "authorize_endpoint": "https://github.com/login/oauth/authorize"
  },
  "scopes": [
    {
      "scope_value": "repo",
      "description": "Repository access"
    }
  ],
  "protected_resources": [
    "https://api.github.com"
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "660e8400-e29b-41d4-a716-446655440000",
  "display_name": "GitHub Test Service",
  "client_id": "Iv1.1234567890abcdef",
  "client_secret": "REDACTED",
  "oauth2_flavor": "github",
  "protected_resources": [
    "https://api.github.com"
  ],
  "…": "…"
}
```

Three details are worth noticing:

- The broker gives the service a UUID. Other records refer to the service by that UUID.
- The response never returns the secret. It shows the word [`REDACTED`](assert:third-party-service-registration.service.create "response.body.client_secret") in its place.
- `discovery.enable_discovery` is [`false`](assert:third-party-service-registration.service.create "response.body.discovery.enable_discovery"), so the broker uses the two endpoints exactly as given.

`GET /api/services/…` returns one service. `example:third-party-service-registration.service.read`
`GET /api/services` returns all services. `example:third-party-service-registration.service.list`
`DELETE /api/services/…` removes a service and answers [`204`](assert:third-party-service-registration.service.delete "facts.status_deleted") No Content.
When the store reports that other records still refer to the service, the answer is
[`409`](assert:third-party-service-registration.service.delete "facts.status_in_use") Conflict. `example:third-party-service-registration.service.delete`
The PostgreSQL store reports that for a service that an agent requires, that a capability needs, or
that has a user session, and it keeps the service. `example:third-party-service-registration.service.delete-in-use`

With `"enable_discovery": true` and no resource address, the broker reads the two endpoints from
the issuer's metadata at `/.well-known/oauth-authorization-server`. `example:third-party-service-registration.discovery.manual-well-known`
If the request names a `discovery.metadata_url`, the broker reads that address instead. The
service keeps the client ID and the secret that the administrator sent. `example:third-party-service-registration.discovery.manual-metadata-url`

## Changing the client ID

`PUT /api/services/…` replaces the whole description of a service. Most changes do not reach the
users. A new client ID does, because the provider issued the tokens of every **UserSession** of
the service to the previous client.

Here the service `acme-crm` has the client ID `synthetic-client-A`, and one user has a session
with an access token that is valid for one more hour. The administrator sends the description
again with another client ID and the secret of that client: `example:third-party-service-registration.client-id.change`

```http example="third-party-service-registration.client-id.change"
PUT /api/services/660e8400-e29b-41d4-a716-446655440030 HTTP/1.1
Content-Type: application/json

{
  "canonical_id": "acme-crm",
  "client_id": "synthetic-client-B",
  "client_secret": "…",
  "…": "…"
}

HTTP/1.1 200 OK
ETag: "2"
Content-Type: application/json

{
  "id": "660e8400-e29b-41d4-a716-446655440030",
  "canonical_id": "acme-crm",
  "client_id": "synthetic-client-B",
  "client_secret": "REDACTED",
  "…": "…"
}
```

The answer is the answer of any other update. From this moment the broker releases no token from
a session that the previous client ID established. The next token exchange for the user gets
[`400`](assert:third-party-service-registration.client-id.change "response.status where last") [`invalid_grant`](assert:third-party-service-registration.client-id.change "response.body.error where last") and
[an `error_uri`](assert:third-party-service-registration.client-id.change "'error_uri' in response.body where last") for a new login, although the stored access token has not expired. The broker
does not ask the provider. The page "Third-party sessions" shows what the user sees, how the
user reconnects, and that a change back to the old client ID does not restore the session.

- **Every kind of service.** The rule also holds for a public client that gets a new client ID,
  for a `google` service that gets a credential document with another client ID, and for a
  static service that changes to `client_registration: "cimd"`, where the broker replaces the
  client ID with its hosted address. `example:third-party-service-registration.client-id.every-kind`
- **Sessions without a recorded client ID.** A session can come from a release that did not
  record the client ID. A change of the client ID invalidates such a session too. `example:third-party-service-registration.client-id.unrecorded`
- **The same client ID.** An update that keeps the client ID keeps the sessions. The examples are
  a new secret for the same client, an icon, other scopes, labels and annotations, another
  display name, the same client ID sent again, and other protected resources. After each update
  the token exchange returns the stored token, and the provider is not asked. The session still has
  [`requires_reauthentication: false`](assert:third-party-service-registration.client-id.same-client-id "response.body.data.sessions[0].requires_reauthentication == false where request.path == '/api/third-party/sessions'"). `example:third-party-service-registration.client-id.same-client-id`
- **A refused update.** An update that the broker refuses changes no session. A new client ID
  together with an invalid icon gets
  [`400`](assert:third-party-service-registration.client-id.failed-update "response.status where request.method == 'PUT' && response.body.error == 'validation failed'") Bad Request. A new client ID with an `If-Match` header of an older version is
  refused too. The service keeps
  [`synthetic-client-A`](assert:third-party-service-registration.client-id.failed-update "response.body.client_id where request.method == 'GET' && request.path.startsWith('/api/services/')"), and the token exchange still returns the stored token. `example:third-party-service-registration.client-id.failed-update`

A service can also read its client ID from a mounted file. The page "Broker credentials at a
third-party service" describes a change of that file.

## The flavor says which dialect the provider speaks

Providers differ in details, for example in the form of the credential. The field `oauth2_flavor`
names the dialect. The broker accepts three values:
[`standard`, `google`, and `github`](assert:third-party-service-registration.flavor.unknown "response.body.message.endsWith('accepted values are: standard, google, github')").
Any other value, such as [`azure`](assert:third-party-service-registration.flavor.unknown "request.body.oauth2_flavor"), is refused with [`400`](assert:third-party-service-registration.flavor.unknown "response.status") Bad Request. `example:third-party-service-registration.flavor.unknown`

The administrator can leave the field out. The broker then chooses:

- A service whose token endpoint is at `github.com` becomes [`github`](assert:third-party-service-registration.flavor.github-detected "response.body.oauth2_flavor"). `example:third-party-service-registration.flavor.github-detected`
- Any other service becomes [`standard`](assert:third-party-service-registration.flavor.default-standard "response.body.oauth2_flavor"). `example:third-party-service-registration.flavor.default-standard`

The [`google`](assert:third-party-service-registration.flavor.google "response.body.oauth2_flavor") flavor changes what the credential is. The administrator sends a Google service
account key, a JSON document, in `client_secret` and sends no `client_id`. The broker takes the
client ID from that document, and it redacts the document in responses like any other
secret. `example:third-party-service-registration.flavor.google`
The broker checks the key before it stores anything. Each of these requests is refused with
[`400`](assert:third-party-service-registration.flavor.google-not-json "response.status") Bad Request:

- The value is not JSON. `example:third-party-service-registration.flavor.google-not-json`
- The `type` of the key is not
  [`service_account`](assert:third-party-service-registration.flavor.google-wrong-type "response.status == 400 && response.body.message.contains('service_account')"). `example:third-party-service-registration.flavor.google-wrong-type`
- [`client_id`](assert:third-party-service-registration.flavor.google-missing-field "response.body.message.contains('client_id')") or
  [`private_key`](assert:third-party-service-registration.flavor.google-missing-field "response.body.message.contains('private_key')") is empty.
  The message names the field. `example:third-party-service-registration.flavor.google-missing-field`
- The key is larger than 32 KB. `example:third-party-service-registration.flavor.google-size-limit`
- The host of `issuer_uri` differs from the host of the key's `token_uri`. `example:third-party-service-registration.flavor.google-issuer-host`

Without an `issuer_uri`, the token endpoint is the `token_uri` of the key. `example:third-party-service-registration.flavor.google-token-uri`

The credential must always fit the flavor. An update that changes a
[`standard`](assert:third-party-service-registration.flavor.change-revalidates "response.body.oauth2_flavor where request.method == 'POST'") service to
[`google`](assert:third-party-service-registration.flavor.change-revalidates "request.body.oauth2_flavor where request.method == 'PUT'") but carries a plain-text secret is refused with
[`400`](assert:third-party-service-registration.flavor.change-revalidates "response.status where request.method == 'PUT'") Bad Request. `example:third-party-service-registration.flavor.change-revalidates`

## Extra parameters that one provider needs

Some providers expect a request parameter that OAuth2 does not define. A commerce platform, for
example, wants a `business_partner_id` on every authorization request. The administrator stores
such parameters on the service as `authorization_params`. The broker returns them when the
service is created, read, and listed: `example:third-party-service-registration.authorization-params.returned`

```http example="third-party-service-registration.authorization-params.returned"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "Zalando Platform",
  "authorization_params": {
    "business_partner_id": "12345"
  },
  "…": "…"
}

HTTP/1.1 201 Created

{
  "authorization_params": {
    "business_partner_id": "12345"
  },
  "…": "…"
}
```

When Alice later connects her account, the broker adds
[`business_partner_id=12345`](assert:third-party-service-registration.authorization-params.sent-to-provider "response.headers.location.contains('business_partner_id=12345') where request.path.endsWith('/oauth2/authorize')")
to the redirect to the provider, to the code exchange, and to each token
refresh. `example:third-party-service-registration.authorization-params.sent-to-provider`
The value is administrator configuration, not user input. If Alice's browser sends
[`business_partner_id=untrusted`](assert:third-party-service-registration.authorization-params.browser-ignored "request.query.business_partner_id == 'untrusted' where request.path.endsWith('/oauth2/authorize')")
to the broker, the provider still receives
[`12345`](assert:third-party-service-registration.authorization-params.browser-ignored "response.headers.location.contains('business_partner_id=12345') where request.path.endsWith('/oauth2/authorize')"). `example:third-party-service-registration.authorization-params.browser-ignored`

A later update of the service has two ways to treat the parameters:

- An update that does not mention `authorization_params` keeps them. `example:third-party-service-registration.authorization-params.update-omits`
- An update that sends an empty object removes them. `example:third-party-service-registration.authorization-params.clear`

The broker builds some parameters itself, such as `state` and `client_id`. An administrator
cannot configure those names. A service that carries
[`"state": "unsafe"`](assert:third-party-service-registration.authorization-params.broker-owned "request.body.authorization_params.state == 'unsafe'") in its
`authorization_params` is refused with [`400`](assert:third-party-service-registration.authorization-params.broker-owned "response.status") Bad Request. `example:third-party-service-registration.authorization-params.broker-owned`

## The resources that a service protects

A gateway that holds Alice's token asks the broker for a token for an address, for example
`https://api.github.com`. The broker finds the service through its **Protected Resources**: a
set of normalized URIs that the service owns. A URI belongs to at most one service, because the
address alone must decide which provider's token the gateway receives.

The GitHub service in the examples below already exists and owns `https://api.github.com`.

### One resource at a time

The team puts a new API behind GitHub tokens. The administrator adds its address. The request
needs no client secret and no other field of the service: `example:third-party-service-registration.protected-resources.add`

```http example="third-party-service-registration.protected-resources.add"
POST /api/services/660e8400-e29b-41d4-a716-446655440000/protected-resources HTTP/1.1
Content-Type: application/json

{
  "resource_uri": "https://resources.example.test/post/"
}

HTTP/1.1 201 Created
ETag: "2"

{
  "resource": "https://resources.example.test/post",
  "protected_resources": [
    "https://api.github.com",
    "https://resources.example.test/post"
  ]
}
```

The broker stored the URI without its trailing slash. The answer carries the stored URI, the
complete set, and an `ETag` that changes with every change of the service.

The same step has more forms:

- The administrator can name the resource in the path instead, with
  `PUT /api/services/…/protected-resources/…` and the percent-encoded URI as the last segment.
  The other fields of the service stay as they were. `example:third-party-service-registration.protected-resources.add-by-uri`
- Adding a URI that the service already owns succeeds with
  [`200`](assert:third-party-service-registration.protected-resources.add-again "response.status") OK and changes nothing. `example:third-party-service-registration.protected-resources.add-again`
- `PATCH` on a resource with a body such as
  [`{"to": "https://resources.example.test/target/"}`](assert:third-party-service-registration.protected-resources.rename "request.method == 'PATCH' && request.body.to == 'https://resources.example.test/target/' && response.body.resource == 'https://resources.example.test/target'")
  replaces that URI with the new, normalized one. `example:third-party-service-registration.protected-resources.rename`
- `GET /api/services/…/protected-resources` returns the set and the current
  `ETag`. `example:third-party-service-registration.protected-resources.list`

A second service, *Google*, owns
[`https://shared.example.test/resource`](assert:third-party-service-registration.protected-resources.owned-elsewhere "'https://shared.example.test/resource' in response.body.protected_resources where request.method == 'GET' && response.body.display_name == 'Google'"). GitHub cannot claim the
same address. The request is refused with
[`409`](assert:third-party-service-registration.protected-resources.owned-elsewhere "response.status where request.method == 'PUT'") Conflict, and neither set changes. `example:third-party-service-registration.protected-resources.owned-elsewhere`

Each add, removal, and rename writes an audit event, also when the broker refuses the request.
The event holds the normalized URI, or `null` when the submitted value is not a valid URI. It
never holds the raw input. `example:third-party-service-registration.protected-resources.audit`

### Removing a resource takes effect at once

GitHub owns `https://resources.example.test/resolution`, and a gateway exchanges tokens for it
successfully. The administrator removes the resource with `DELETE` on its path. The answer is
[`200`](assert:third-party-service-registration.protected-resources.remove "response.status where request.method == 'DELETE'") OK with the remaining set. The next exchange for that address fails, although Alice's
grant and session are unchanged: `example:third-party-service-registration.protected-resources.remove`

```http example="third-party-service-registration.protected-resources.remove"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fresources.example.test%2Fresolution

HTTP/1.1 400 Bad Request

{
  "error": "invalid_target",
  "error_description": "token exchange target is invalid or unavailable"
}
```

### Replacing the whole set needs the current version

The full update of a service can also carry `protected_resources`. It then replaces the complete
set, so it could silently undo a resource that a colleague added a moment ago. The broker
therefore asks the administrator to prove which version was read. The administrator reads the
`ETag` of the set and sends it back in `If-Match`: `example:third-party-service-registration.protected-resources.replace-set`

```http example="third-party-service-registration.protected-resources.replace-set"
PUT /api/services/660e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Content-Type: application/json
If-Match: "1"

{
  "display_name": "GitHub OAuth2 Service Updated",
  "protected_resources": [
    "https://api.example.com/"
  ],
  "…": "…"
}

HTTP/1.1 200 OK
ETag: "2"

{
  "protected_resources": [
    "https://api.example.com"
  ],
  "…": "…"
}
```

Without `If-Match`, the same update is refused with
[`428`](assert:third-party-service-registration.protected-resources.replace-needs-if-match "facts.status_without_if_match") Precondition Required. With an outdated value it is refused with
[`412`](assert:third-party-service-registration.protected-resources.replace-needs-if-match "facts.status_stale_if_match") Precondition Failed. In both cases the service stays as
it was. `example:third-party-service-registration.protected-resources.replace-needs-if-match`

## Letting the broker find the provider from a resource

For some services the administrator knows only the address of the API, for example an MCP server
at
[`https://cimd-only.example.test/mcp`](assert:third-party-service-registration.discovery.create "request.body.discovery.resource_url"). Such a resource can say which authorization server
protects it. The administrator gives the broker the address and nothing else: `example:third-party-service-registration.discovery.create`

```http example="third-party-service-registration.discovery.create"
POST /api/services HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Example MCP",
  "discovery": {
    "enable_discovery": true,
    "resource_url": "https://cimd-only.example.test/mcp"
  }
}

HTTP/1.1 201 Created

{
  "id": "660e8400-e29b-41d4-a716-446655440002",
  "display_name": "Example MCP",
  "client_id": "https://broker.e2e.test/.well-known/oauth-client/660e8400-e29b-41d4-a716-446655440002",
  "issuer_uri": "https://cimd-issuer.example.test/tenant",
  "discovery": {
    "enable_discovery": true,
    "resource_url": "https://cimd-only.example.test/mcp",
    "client_method": "cimd",
    "authorization_param_resource_strategy": "derived"
  },
  "endpoints": {
    "token_endpoint": "https://cimd-issuer.example.test/tenant/token",
    "authorize_endpoint": "https://cimd-issuer.example.test/tenant/authorize"
  },
  "authorization_params": {
    "resource": "https://cimd-only.example.test/mcp"
  },
  "…": "…"
}
```

To build this answer the broker made [three requests](assert:third-party-service-registration.discovery.create "facts.provider_calls.size() == 3"): one to the resource itself, one for the
resource's metadata document, and one for the metadata of the issuer that the document names.
The scenario checks exactly this sequence. The result:

- `issuer_uri` and both endpoints come from the issuer's metadata.
- `authorization_params.resource` holds the verified address. The broker sends it to the provider
  as the audience of the tokens it requests.
- The broker also chose how to identify itself to this provider. Here it uses a client document
  that it hosts, and it registers no other client. `example:third-party-service-registration.discovery.client-selection`
  The page "Broker credentials at a third-party service" describes that choice.

The broker looks for metadata in a fixed order:

- For the resource: the address in the resource's `WWW-Authenticate` challenge, if there is
  one. `example:third-party-service-registration.discovery.order-challenge` Otherwise the well-known address that includes the
  path of the resource, before the one at the root of the host. `example:third-party-service-registration.discovery.order-path-first`
- For an issuer with a path such as `/tenant`:
  [`/.well-known/oauth-authorization-server/tenant`](assert:third-party-service-registration.discovery.order-issuer-metadata "facts.provider_calls[2].endsWith('.test/.well-known/oauth-authorization-server/tenant')"),
  then
  [`/.well-known/openid-configuration/tenant`](assert:third-party-service-registration.discovery.order-issuer-metadata "facts.provider_calls[3].endsWith('.test/.well-known/openid-configuration/tenant')"),
  then
  [`/tenant/.well-known/openid-configuration`](assert:third-party-service-registration.discovery.order-issuer-metadata "facts.provider_calls[4].endsWith('.test/tenant/.well-known/openid-configuration')"). `example:third-party-service-registration.discovery.order-issuer-metadata`

The administrator can choose another token audience by sending `authorization_params.resource`.
The broker stores it apart from `discovery.resource_url`. `example:third-party-service-registration.discovery.explicit-audience`
A later update that repeats discovery without it keeps it. `example:third-party-service-registration.discovery.audience-kept-on-refresh`
An audience that is not an absolute URI is refused with
[`400`](assert:third-party-service-registration.discovery.invalid-audience "response.status where request.method == 'POST'") Bad Request before the broker contacts anything. `example:third-party-service-registration.discovery.invalid-audience`

Tokens that users already hold were issued for the old audience. While a user is connected, an
update that would change the audience is therefore refused with
[`409`](assert:third-party-service-registration.discovery.audience-change-needs-no-sessions "response.status where request.method == 'PUT' && response.body.message == 'resource_change_requires_no_sessions'") Conflict and the message
[`resource_change_requires_no_sessions`](assert:third-party-service-registration.discovery.audience-change-needs-no-sessions "response.body.message where response.status == 409").
The service and the session stay as they
were. `example:third-party-service-registration.discovery.audience-change-needs-no-sessions`
A connection that a user started before the audience changed fails at the callback with
[`invalid_state`](assert:third-party-service-registration.discovery.old-audience-callback "response.headers.location.contains('error=invalid_state') where request.path.endsWith('/oauth2/callback') && response.headers.location.startsWith('/sessions?')"), and the broker does not exchange its code. `example:third-party-service-registration.discovery.old-audience-callback`

### When the resource names two issuers

The resource
[`https://shared.example.test/mcp`](assert:third-party-service-registration.discovery.issuer-selection "request.body.discovery.resource_url")
accepts tokens from two authorization servers. The
broker does not guess. It creates nothing and returns the choices: `example:third-party-service-registration.discovery.issuer-selection`

```http example="third-party-service-registration.discovery.issuer-selection"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "Protected MCP service",
  "discovery": {
    "enable_discovery": true,
    "resource_url": "https://shared.example.test/mcp"
  }
}

HTTP/1.1 400 Bad Request

{
  "error": "discovery failed",
  "message": "issuer_selection_required",
  "authorization_servers": [
    "https://login-a.example.test",
    "https://login-b.example.test"
  ]
}
```

The administrator repeats the request with
[`"issuer_uri": "https://login-b.example.test"`](assert:third-party-service-registration.discovery.issuer-selection "request.body.issuer_uri == 'https://login-b.example.test' && response.status == 201 where last"). The
broker then creates the service and contacts only that issuer.

### Discovery has no fallback

A service uses either discovery from a resource or values that the administrator supplies, never
a mix of the two. The reason is safety: if discovery fails, the broker must not quietly continue
with values that nobody verified.

- The resource publishes no metadata. The request fails with
  [`resource_metadata_not_found`](assert:third-party-service-registration.discovery.no-fallback "response.body.message where response.body.error == 'discovery failed'").
  Repeating it with manual endpoints added is
  [a validation error](assert:third-party-service-registration.discovery.no-fallback "response.body.error == 'validation failed' where request.method == 'POST' && response.body.error != 'discovery failed'"), and no service
  exists afterwards. `example:third-party-service-registration.discovery.no-fallback`
- A request that names both `discovery.resource_url` and `discovery.metadata_url` is rejected
  before the broker contacts anything. `example:third-party-service-registration.discovery.conflicting-sources`
- A resource address that leads to a loopback address is rejected with
  [`unsafe_destination`](assert:third-party-service-registration.discovery.unsafe-destination "response.body.message where request.method == 'POST'"), and
  the broker does not connect to it. `example:third-party-service-registration.discovery.unsafe-destination`

### Looking at the state of discovery

Each service has a discovery status that the administrator can read. Reading it needs
authentication and causes no request to the provider. `example:third-party-service-registration.discovery.status-ready`
A service that was registered by hand reports
[`not_applicable`](assert:third-party-service-registration.discovery.status-manual "response.body.status where request.path.endsWith('/discovery-status')"), and all other fields are
[`null`](assert:third-party-service-registration.discovery.status-manual "response.body.resource_url == null && response.body.issuer_uri == null && response.body.client_method == null && response.body.last_attempt_at == null && response.body.last_success_at == null && response.body.failure_reason == null where request.path.endsWith('/discovery-status')"). `example:third-party-service-registration.discovery.status-manual`

A full update of a discovered service repeats discovery. Suppose the service *Files MCP* works,
Alice is connected, and the issuer then publishes a broken metadata document. The update fails
with [`400`](assert:third-party-service-registration.discovery.failed-refresh "response.status where request.method == 'PUT'") Bad Request, and the status records the attempt: `example:third-party-service-registration.discovery.failed-refresh`

```http example="third-party-service-registration.discovery.failed-refresh"
GET /api/services/660e8400-e29b-41d4-a716-446655440004/discovery-status HTTP/1.1

HTTP/1.1 200 OK

{
  "status": "failed",
  "resource_url": "https://files.example.test/mcp",
  "issuer_uri": "https://login.example.test",
  "client_method": "dcr",
  "last_attempt_at": "2026-10-31T14:00:00.000000000Z",
  "last_success_at": "2026-10-30T09:00:00.000000000Z",
  "failure_reason": "authorization_server_metadata_invalid"
}
```

The failed update changed nothing else. The service, its `ETag`, and Alice's session are the same
as before, and Alice's token can still be refreshed.

## An icon for the service

The administrator can give a service a **Service Icon**: one SVG document in the field
`icon_svg`. The broker accepts no address of an image and fetches nothing. A URL, a path, or an
empty text is refused with `400 Bad Request`, and the service stays as it was. `example:third-party-service-registration.icons.not-a-document`

The service *Atlas Files* has an icon, and Alice is connected to it. The administrator sends the
full update again with new artwork: `example:third-party-service-registration.icons.replace`

```http example="third-party-service-registration.icons.replace"
PUT /api/services/660e8400-e29b-41d4-a716-446655440005 HTTP/1.1
Content-Type: application/json

{
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><title>Atlas replacement — cercle</title><circle fill=\"#16a34a\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  "…": "…"
}

HTTP/1.1 200 OK

{
  "id": "660e8400-e29b-41d4-a716-446655440005",
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><title>Atlas replacement — cercle</title><circle fill=\"#16a34a\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  "…": "…"
}
```

The broker returns the document exactly as sent. Only the icon and the update time of the service
changed; Alice's grant and session are the same. Her next consent data carries the document as
[`iconSvg`](assert:third-party-service-registration.icons.replace "response.body.data.services[0].iconSvg.contains('Atlas replacement') where request.path.startsWith('/api/consent/agents/') && !request.path.endsWith('/grants')"),
and her session data carries it as
[`service_icon_svg`](assert:third-party-service-registration.icons.replace "response.body.data.sessions[0].service_icon_svg.contains('Atlas replacement') where request.path == '/api/third-party/sessions'"):
a session shows the current icon
of its service. With the PostgreSQL store, the icon survives a restart of the broker. `example:third-party-service-registration.icons.kept-after-restart`
An update that does not mention `icon_svg` keeps the icon. An update that sends `null` removes
it, and the answers then have no icon field. `example:third-party-service-registration.icons.omit-keeps-null-clears`

An SVG document can carry a program, so the broker checks it. A document with a
[`script`](assert:third-party-service-registration.icons.protected "request.body.icon_svg.contains('script') && response.status == 400") element
is refused, and the message never repeats the document: `example:third-party-service-registration.icons.protected`

```http example="third-party-service-registration.icons.protected"
PUT /api/services/660e8400-e29b-41d4-a716-446655440005 HTTP/1.1
Content-Type: application/json

{
  "display_name": "Rejected service rename",
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\"><script>document.title='rejected-icon'</script></svg>",
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "icon_svg contains prohibited content"
}
```

The refusal covers the whole update: the broker did not store the new name either. The same holds
for a link element, a `foreignObject` element, an attribute whose name starts with `on`, a
`javascript:` address, an entity declaration, and a document that is not
well-formed. `example:third-party-service-registration.icons.active-content`
Upper case or a namespace prefix does not hide such a name. Gradients, masks, filters, styles,
text, and animation are allowed. `example:third-party-service-registration.icons.checks`
A document can have at most 65,536 bytes of UTF-8 text. `example:third-party-service-registration.icons.size-limit`
A request without a Principal for consent or session data gets
[`401`](assert:third-party-service-registration.icons.protected "facts.anonymous_status") Unauthorized and no SVG. `example:third-party-service-registration.icons.protected`

![Session cards of Cobalt Notes and Atlas Files, each with its icon before the name](../../tests/e2e/screenshots/service_icons_configured_original_visual_features_session_cards.png)

The consent and session screens show the icon beside the name of the service, only as an image.
The browser runs nothing in it and requests no file that it names. `example:third-party-service-registration.icons.shown-as-image`
A service without an icon keeps its initials or its name alone. `example:third-party-service-registration.icons.no-icon`
When the browser cannot draw an icon, the screens show the same fallback, and the controls still
work. `example:third-party-service-registration.icons.broken-image`

## Not yet on this page

- Two services that claim the same new protected resource at the same moment: exactly one must
  succeed. No test proves it.
- How the broker proves its identity to the provider: stored secret, public client, hosted client
  document, dynamic registration, and mounted files. See "Broker credentials at a third-party
  service".
- Canonical IDs of services. See "Resource identifiers".
- A client ID change that commits while a refresh or a login for a session of the service is in
  progress. Only unit and storage tests cover it.
- The guarantee that parallel changes to different protected resources of one service do not
  overwrite each other. No test makes such changes in parallel.
- The refusal to delete a service in use, seen through the admin API on a running broker. Only
  storage and handler tests prove the parts.
- How an open screen takes up a changed icon without a reload, and how the icon stays out of
  keyboard and screen-reader use. Browser scenarios cover both.
- The guarantee that no icon source reaches logs, traces, or metrics. Only a handler test looks
  at the logs.

## Sources

The behavior on this page was decided in `specs/006-domain-model-apis/spec.md`,
`specs/013-token-exchange/spec.md`, `specs/018-oauth2-provider-flavors/spec.md`,
`specs/034-provider-auth-params/spec.md`, `specs/035-protected-resource-subresources/spec.md`,
`specs/050-oauth2-protected-resource-discovery/spec.md`,
`specs/20261118-224349-configure-service-icons/spec.md`,
`specs/20261202-140239-client-id-session-invalidation/spec.md`,
`adrs/030-normalize-protected-resources.md`,
`adrs/040-protected-resource-discovery-and-dcr.md`,
`adrs/20261119-211813-service-icons-image-mode.md`, and
`adrs/20261212-221836-client-id-session-invalidation.md`. The contract is `api/admin/openapi.yaml`.
The scenarios are in `tests/e2e/oauth2_provider_flavor_test.go`,
`tests/e2e/oauth2_provider_github_flavor_test.go`,
`tests/e2e/provider_authorization_params_test.go`,
`tests/e2e/service_protected_resources_test.go`, `tests/e2e/token_exchange_test.go`,
`tests/e2e/thirdparty_protected_resource_discovery_test.go`,
`tests/e2e/thirdparty_protected_resource_dcr_test.go`,
`tests/e2e/thirdparty_protected_resource_rejection_test.go`,
`tests/e2e/thirdparty_protected_resource_status_test.go`,
`tests/e2e/service_icons_test.go`, `tests/e2e/client_id_session_invalidation_test.go`,
`tests/e2e/frontend/service_icons_test.go`, and
`tests/integration/service_credential_source_api_test.go`. Unit tests under
`internal/adapters/http/handlers/admin/`, `internal/adapters/storage/`,
`internal/domain/model/`, and `internal/domain/storage/` prove the claims that no scenario covers.
