---
title: "Client registration and authentication"
description: Living specification of how an agent identifies itself to the broker, which redirect URIs the broker accepts, and how a client with a metadata document authenticates at the token endpoint. Every example on this page is checked against tests.
---

# Client registration and authentication

An **Agent** that asks the broker for a token must first say who it is. This page describes the
two ways an agent can identify itself, where the broker agrees to send the user back, and how the
agent proves its identity at the token endpoint.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

An administrator, `admin@example.com`, registers agents through the admin API. The *Research
Assistant* is one of them. The user in the examples is signed in as `user@example.com`.

The broker issues its own tokens here, so it runs in `local` or `hybrid` mode. The page
"Authorization server modes" describes the modes.

An agent identifies itself in one of two ways. The administrator decides which one when
registering the agent:

| The agent sends as `client_id` | The administrator registers | Redirect URIs come from | Token endpoint authentication |
|---|---|---|---|
| its agent UUID | the agent, and optionally credentials | the agent's `redirect_uris` | a client secret, or none with PKCE |
| the HTTPS URL of its **Client ID Metadata Document** (CIMD) | that URL, or a pattern for it, in the agent's `client_uris` | the document | none with PKCE, or a signed assertion |

The `client_id` of a request is always one of these two broker identities. An agent that is also
a client of an upstream authorization server still sends its UUID, not its upstream client ID. `example:client-registration-and-authentication.client-id.agent-uuid`

## Identify by agent UUID

### The broker issues the credentials

The administrator asks the broker for credentials for the Research Assistant. The request has no
body. The response shows the secret once: `example:client-registration-and-authentication.credentials.rotate`

```http example="client-registration-and-authentication.credentials.rotate"
POST /api/agents/550e8400-e29b-41d4-a716-446655440000/client-credentials HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

HTTP/1.1 201 Created

{
  "client_id": "550e8400-e29b-41d4-a716-446655440000",
  "client_secret": "…",
  "created_at": "2026-10-30T09:00:00Z"
}
```

The client ID is the agent's UUID. The broker [never shows the secret again](assert:client-registration-and-authentication.credentials.rotate "!('client_secret' in response.body) where request.method == 'GET'"): a later `GET` of the
same path returns only `client_id` and `created_at`.

The same call on an agent that already has credentials rotates them. It answers [`200`](assert:client-registration-and-authentication.credentials.rotate "response.status") OK with a
new secret and the time at which the broker invalidated the previous one:

```http example="client-registration-and-authentication.credentials.rotate"
POST /api/agents/550e8400-e29b-41d4-a716-446655440000/client-credentials HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

HTTP/1.1 200 OK

{
  "client_id": "550e8400-e29b-41d4-a716-446655440000",
  "client_secret": "…",
  "created_at": "2026-10-30T09:00:00Z",
  "previous_invalidated_at": "2026-10-31T14:00:00Z"
}
```

A web page could try to trigger a rotation in the administrator's browser. The broker refuses a
rotation request that comes from another origin or that does not declare a JSON body, and the
stored credential stays as it was. `example:client-registration-and-authentication.credentials.rotate`

### The administrator lists the redirect URIs

An agent's `redirect_uris` list says where the broker may send the user after authorization. The
broker accepts three kinds of entry:

- an `https` URI, such as `https://agent.example.com/callback`; its host can have `*` in one or
  more labels, as the next section describes;
- an `http` URI on a loopback host, such as `http://127.0.0.1/callback`;
- a URI with a private-use scheme, such as `com.example.app:/oauth2redirect/example-provider`,
  for a native app.

The broker stores the list as written and returns it in the same order. `example:client-registration-and-authentication.private-use.register`
It refuses any other kind of URI, such as `javascript://oauth/callback`, with [`400`](assert:client-registration-and-authentication.private-use.unsafe "response.status where request.path == '/api/agents'") and a message
that [names the position of the bad entry](assert:client-registration-and-authentication.private-use.unsafe "response.body.message.startsWith('redirect_uris[0] ') where request.path == '/api/agents'"), here `redirect_uris[0]`. It refuses in the same way a
private-use URI that is not in its plainest form: one with a fragment, an upper-case scheme, user
information, a `..` segment, or a percent-encoded character. `example:client-registration-and-authentication.private-use.unsafe`

### The broker compares the redirect URI of each request with the list

Three rules decide whether a requested `redirect_uri` is registered:

- **A loopback URI matches on any port.** A native app listens on a port that the operating
  system picks at run time. An agent registered with `http://localhost:3000/callback` can ask
  for `http://localhost:9999/callback`, and the broker [delivers the code there](assert:client-registration-and-authentication.redirect.loopback-uuid-agent "response.headers.location.startsWith('http://localhost:9999/callback?code=') where last"). `example:client-registration-and-authentication.redirect.loopback-uuid-agent`
- **An `https` entry with `*` in its host matches a family of hosts.** A preview deployment gets
  a new host name for each pull request. The administrator registers one pattern for all of
  them, such as `https://preview*.app-*.example.com/api/oidc/callback`.
- **Every other URI must match exactly.** For an agent registered with
  `com.example.app:/oauth2redirect/example-provider`, a different path, an upper-case scheme, a
  double slash, a trailing slash, and an added query are all refused. The broker answers [`400`](assert:client-registration-and-authentication.private-use.look-alike "response.status where request.path == '/oauth2/authorize'")
  with [`invalid_redirect_uri`](assert:client-registration-and-authentication.private-use.look-alike "response.body.error where request.path == '/oauth2/authorize'") itself. It does not redirect to an address that it does not trust. `example:client-registration-and-authentication.private-use.look-alike`

The Research Assistant has the pattern above. A preview asks for its own callback, and the user
grants the agent on the consent screen. The broker then delivers the code to the URI of the
request. It never builds the destination from the pattern: `example:client-registration-and-authentication.wildcard-redirect.preview-host`

```http example="client-registration-and-authentication.wildcard-redirect.preview-host"
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&code_challenge=…&code_challenge_method=S256&redirect_uri=https%3A%2F%2Fpreview-pr-123.app-test.example.com%2Fapi%2Foidc%2Fcallback&response_type=code&state=pr-123&session_token=… HTTP/1.1

HTTP/1.1 302 Found
Location: https://preview-pr-123.app-test.example.com/api/oidc/callback?code=…&state=pr-123

<a href="…">Found</a>.
```

A pattern is a narrow exception to exact matching. These rules bound it:

- **A `*` stands for characters inside one host label.** It can stand for no character:
  [`preview.app-test.example.com`](assert:client-registration-and-authentication.wildcard-redirect.empty-match "response.headers.location.startsWith('https://preview.app-test.example.com/api/oidc/callback?code=') where request.path == '/oauth2/authorize' && 'session_token' in request.query") also matches the pattern. `example:client-registration-and-authentication.wildcard-redirect.empty-match`
  It never stands for a dot, so `preview-pr-123.extra.app-test.example.com` [does not match](assert:client-registration-and-authentication.wildcard-redirect.one-label "facts.extra_label_matches == false"). `example:client-registration-and-authentication.wildcard-redirect.one-label`
- **Everything outside the host stays exact.** The broker answers [`400`](assert:client-registration-and-authentication.wildcard-redirect.scheme-and-path "response.status where request.query.state == 'out-of-scope'") with
  [`invalid_redirect_uri`](assert:client-registration-and-authentication.wildcard-redirect.scheme-and-path "response.body.error where request.query.state == 'out-of-scope'") and does not redirect when a request for a matching host uses `http` or
  the path `/other/callback`. `example:client-registration-and-authentication.wildcard-redirect.scheme-and-path`
  A port or a query that differs from the entry also [prevents a match](assert:client-registration-and-authentication.wildcard-redirect.one-label "facts.other_port_or_query_matches == false"). `example:client-registration-and-authentication.wildcard-redirect.one-label`
- **The registrable domain and the public suffix are literal.** A request for
  `preview-pr-123.app-test.example.net` is [refused in the same way](assert:client-registration-and-authentication.wildcard-redirect.other-domain "response.status == 400 && response.body.error == 'invalid_redirect_uri' where last"). `example:client-registration-and-authentication.wildcard-redirect.other-domain`
  The admin API does not accept a pattern that could reach another domain. It answers [`400`](assert:client-registration-and-authentication.wildcard-redirect.unsafe-pattern "response.status where request.path == '/api/agents' && request.body.redirect_uris[0] != 'https://preview*.app-*.example.com/api/oidc/callback'") with
  [`validation failed`](assert:client-registration-and-authentication.wildcard-redirect.unsafe-pattern "response.body.error where request.path == '/api/agents' && request.body.redirect_uris[0] != 'https://preview*.app-*.example.com/api/oidc/callback'") to `https://preview*.app-*.example.*/…`, `https://preview*.app-*.*.com/…`,
  and `https://*/…`. `example:client-registration-and-authentication.wildcard-redirect.unsafe-pattern`

## Identify by a metadata document URL

Some agents are distributed software that many companies install. Their vendor publishes one JSON
document at an HTTPS URL, and the agent sends that URL as its `client_id`. The broker reads the
document to learn the client's name and redirect URIs. The operator turns this on with
`oauth2_authorization_server.cimd.enabled: true`.

A URL alone does not make a client welcome. The administrator must first add the URL to the
`client_uris` of an agent. The agent then stands for that client: a grant refers to the agent's
UUID.

A client URI is an `https` URL with a path, or a pattern as described below. The admin API
answers [`400`](assert:client-registration-and-authentication.client-uris.admin-api-refusal "facts.status_malformed_client_uri") with [`validation failed`](assert:client-registration-and-authentication.client-uris.admin-api-refusal "facts.error_malformed_client_uri") to an agent whose `client_uris` has another kind of entry,
such as `not-a-valid-url` or an `http` URL. It answers [`409`](assert:client-registration-and-authentication.client-uris.admin-api-refusal "facts.status_held_client_uri") with [`conflict`](assert:client-registration-and-authentication.client-uris.admin-api-refusal "facts.error_held_client_uri") when the store
reports that another agent already holds the client URI. `example:client-registration-and-authentication.client-uris.admin-api-refusal`
The PostgreSQL store refuses such a duplicate and leaves the second agent as it was. `example:client-registration-and-authentication.client-uris.one-agent`

### A registered URL leads to the consent screen

The Research Assistant has the client URI `https://cimd-e2e.test.invalid/client`. The vendor
serves this document at that URL:

```json
{
  "client_id": "https://cimd-e2e.test.invalid/client",
  "client_name": "Test CIMD Agent",
  "redirect_uris": ["https://cimd-e2e.test.invalid/callback"]
}
```

The agent starts authorization with the URL. The broker finds the agent, fetches and checks the
document, and sends the user to the consent screen of that agent: `example:client-registration-and-authentication.cimd.authorize`

```http example="client-registration-and-authentication.cimd.authorize"
GET /oauth2/authorize?client_id=https://cimd-e2e.test.invalid/client&redirect_uri=https://cimd-e2e.test.invalid/callback&response_type=code&state=xyz HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: http://localhost:8000/agents/550e8400-e29b-41d4-a716-446655440000?session_token=…

<a href="…">Found</a>.
```

The `session_token` carries the authorization request in sealed form. The page "Consent and
delegation" describes what the screen shows for such a client.

### An unregistered URL is refused before any fetch

A URL that no agent lists is refused. The broker does not fetch anything for it, so a stranger
cannot make the broker call arbitrary hosts: `example:client-registration-and-authentication.cimd.unregistered-url`

```http example="client-registration-and-authentication.cimd.unregistered-url"
GET /oauth2/authorize?client_id=https://unregistered.example.com/client&redirect_uri=https://unregistered.example.com/cb&response_type=code&state=xyz HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 400 Bad Request

{
  "error": "invalid_client",
  "error_description": "Client not registered"
}
```

### One pattern can cover many hosted clients

Some vendors give each installation its own document URL. The administrator can register a
pattern in which `*` stands for exactly one path segment. Suppose the Research Assistant has the
client URI `https://cimd-wildcard.test.invalid/oauth/codex/*/client.json`. A concrete URL with
one segment in that place, such as `…/oauth/codex/dIwd44EtAHp-/client.json`, resolves to the
agent and [leads to its consent screen](assert:client-registration-and-authentication.wildcard.match "response.status == 302 && response.headers.location.contains('/agents/')"). `example:client-registration-and-authentication.wildcard.match`

Three rules keep a pattern from matching more than the administrator meant:

- `*` never spans two segments. `…/oauth/codex/tenant/nested/client.json` gets the same
  [`Client not registered`](assert:client-registration-and-authentication.wildcard.extra-segment "response.body.error_description") answer as an unknown URL. `example:client-registration-and-authentication.wildcard.extra-segment`
- An exact client URI wins over a pattern. When one agent lists the exact URL and another agent
  lists a pattern that matches it, the request resolves to the agent with the exact URL. `example:client-registration-and-authentication.wildcard.exact-first`
- The broker does not guess between agents. When the patterns of two different agents match the
  same URL, the request is refused with [`invalid_client`](assert:client-registration-and-authentication.wildcard.ambiguous "response.body.error"). `example:client-registration-and-authentication.wildcard.ambiguous`

A pattern is valid only when `*` is a whole path segment. The validation refuses `*` as part of a
segment (`codex-*`), in the host, and in the query. `example:client-registration-and-authentication.client-uris.pattern`

### The document must be consistent with the request

The broker refuses the client with [`invalid_client`](assert:client-registration-and-authentication.cimd.document-id-mismatch "response.body.error") when the `client_id` inside the document
differs from the URL that served it. `example:client-registration-and-authentication.cimd.document-id-mismatch`
It [also refuses](assert:client-registration-and-authentication.cimd.shared-secret-method "response.status == 400 && response.body.error == 'invalid_client'") a document that asks for a shared-secret method such as `client_secret_post`: a
client that anyone can install cannot keep a shared secret. `example:client-registration-and-authentication.cimd.shared-secret-method`

Four more faults make the broker reject the whole document with [`invalid_client`](assert:client-registration-and-authentication.cimd.empty-redirect-uris "response.body.error"):

- its `redirect_uris` list is empty; `example:client-registration-and-authentication.cimd.empty-redirect-uris`
- it [has a `client_secret` member](assert:client-registration-and-authentication.cimd.client-secret-member "response.status == 400 && response.body.error == 'invalid_client'"); `example:client-registration-and-authentication.cimd.client-secret-member`
- it [lists a redirect URI on another origin](assert:client-registration-and-authentication.cimd.cross-origin-redirect "response.status == 400 && response.body.error == 'invalid_client'") than the client URL, such as
  `https://other-domain.example.com/callback`; `example:client-registration-and-authentication.cimd.cross-origin-redirect`
- its `client_name` [is a reserved term](assert:client-registration-and-authentication.cimd.blocked-client-name "response.status == 400 && response.body.error == 'invalid_client'"), such as `admin`. `example:client-registration-and-authentication.cimd.blocked-client-name`

For a client with a metadata document, the redirect URIs come from the document. A requested
`redirect_uri` that the document does not list is refused with [`400`](assert:client-registration-and-authentication.cimd.redirect-not-in-document "response.status") and [`invalid_request`](assert:client-registration-and-authentication.cimd.redirect-not-in-document "response.body.error"), and
the broker does not redirect. `example:client-registration-and-authentication.cimd.redirect-not-in-document`

The loopback rule and the exact rule of the previous section apply here as well. The rule for a
`*` in the host does not:

- A document that lists `http://localhost:3000/callback` lets the client use
  [`http://localhost:9999/callback`](assert:client-registration-and-authentication.redirect.loopback-any-port "response.headers.location.startsWith('http://localhost:9999/callback?code=') where last"). `example:client-registration-and-authentication.redirect.loopback-any-port`
- Only the port is free. With `http://localhost/callback` in the document, the broker [refuses](assert:client-registration-and-authentication.redirect.loopback-path "response.status == 400 && response.body.error == 'invalid_request'")
  `http://localhost:52341/other`. `example:client-registration-and-authentication.redirect.loopback-path`
- A URI that is not loopback keeps its port. With `https://…:443/callback` in the document, the
  broker [refuses](assert:client-registration-and-authentication.redirect.https-exact-port "response.status == 400 && response.body.error == 'invalid_request'") the same host and path on port 9000. `example:client-registration-and-authentication.redirect.https-exact-port`
- A host pattern in the agent's `redirect_uris` does not widen the document. The broker refuses
  a preview callback that only the agent's pattern covers with [`invalid_request`](assert:client-registration-and-authentication.wildcard-redirect.cimd-stays-exact "response.body.error"). `example:client-registration-and-authentication.wildcard-redirect.cimd-stays-exact`
  A `*` in the host of a document entry [is not a pattern either](assert:client-registration-and-authentication.wildcard-redirect.client-kind "facts.document_wildcard_matches == false"). `example:client-registration-and-authentication.wildcard-redirect.client-kind`

### A private-use redirect URI needs two approvals

Any app on a device can claim a private-use scheme, so a remote document alone cannot authorize
one. The broker accepts a private-use `redirect_uri` for such a client only when the document
lists it and the administrator has also put the identical URI in the agent's `redirect_uris`. `example:client-registration-and-authentication.private-use.cimd-accepted`
The client can then complete the flow: the broker delivers the code to the private-use URI, and
the client exchanges it with its PKCE verifier and no credential. `example:client-registration-and-authentication.private-use.cimd-flow`

- When the document lists a private-use URI that the agent does not allow, the broker rejects the
  whole document. Even a request for the loopback URI of that document fails with
  [`invalid_client`](assert:client-registration-and-authentication.private-use.cimd-not-allow-listed "response.body.error where request.path == '/oauth2/authorize'"). `example:client-registration-and-authentication.private-use.cimd-not-allow-listed`
- When only the agent lists the URI and the document does not, the request fails with
  [`invalid_request`](assert:client-registration-and-authentication.private-use.cimd-not-in-document "response.body.error where request.path == '/oauth2/authorize'"), as for any redirect URI that is missing from the document. `example:client-registration-and-authentication.private-use.cimd-not-in-document`

## The broker protects itself when it fetches a document

Fetching a URL that a client supplies is a risk: the URL could point into the operator's own
network. Pre-registration is the first defense. The fetch itself has more.

The broker refuses to fetch from an address that is not public. Even when an administrator
registers such a URL on an agent, authorization fails: `example:client-registration-and-authentication.fetch.private-address`

```http example="client-registration-and-authentication.fetch.private-address"
GET /oauth2/authorize?client_id=https://10.0.0.1/client&redirect_uri=https://10.0.0.1/callback&response_type=code&state=xyz HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 400 Bad Request

{
  "error": "invalid_client",
  "error_description": "CIMD document validation failed"
}
```

[The answer is the same](assert:client-registration-and-authentication.fetch.loopback-address "response.status == 400 && response.body.error == 'invalid_client' && response.body.error_description == 'CIMD document validation failed'") for a loopback address such as `127.0.0.1` `example:client-registration-and-authentication.fetch.loopback-address`
[and for a link-local address](assert:client-registration-and-authentication.fetch.link-local-address "response.status == 400 && response.body.error == 'invalid_client' && response.body.error_description == 'CIMD document validation failed'") such as `169.254.169.254`, where cloud providers serve instance
metadata. `example:client-registration-and-authentication.fetch.link-local-address`
A `client_id` URL [with the scheme `http`](assert:client-registration-and-authentication.fetch.plain-http "response.status == 400 && response.body.error == 'invalid_client'") `example:client-registration-and-authentication.fetch.plain-http`
or with a dot segment, such as `https://example.com/./client`, is refused with [`invalid_client`](assert:client-registration-and-authentication.fetch.dot-segments "response.body.error"). `example:client-registration-and-authentication.fetch.dot-segments`

The fetch is also bounded in size and time:

- A document larger than `oauth2_authorization_server.cimd.max_response_bytes` gets the same
  [`invalid_client`](assert:client-registration-and-authentication.fetch.size-limit "response.body.error") answer. The scenario uses a limit of 5120 bytes. `example:client-registration-and-authentication.fetch.size-limit`
- A host that does not answer within `oauth2_authorization_server.cimd.fetch_timeout` makes the
  request fail with [`500`](assert:client-registration-and-authentication.fetch.timeout "response.status") and [`server_error`](assert:client-registration-and-authentication.fetch.timeout "response.body.error"): the fault is in a dependency, not in the client. `example:client-registration-and-authentication.fetch.timeout`

The broker keeps a valid document in a cache. A second authorization request for the same client
within the cache lifetime [does not fetch the document again](assert:client-registration-and-authentication.fetch.cache-hit "facts.fetches_after_second_request == 1"). `example:client-registration-and-authentication.fetch.cache-hit`
A failed fetch is not kept: when the document host answers with an error, the next request [tries again](assert:client-registration-and-authentication.fetch.failure-not-cached "facts.fetches_after_second_request == 2"). `example:client-registration-and-authentication.fetch.failure-not-cached`

The document host can ask for a cache lifetime with `Cache-Control: max-age`. A value above
`oauth2_authorization_server.cimd.cache.max_ttl` does not make the broker refuse the document:
the second request is [still served from the cache](assert:client-registration-and-authentication.fetch.cache-lifetime-clamped "facts.fetches_after_second_request == 1"). `example:client-registration-and-authentication.fetch.cache-lifetime-clamped`
When the lifetime ends, the next request fetches the document again. The scenario uses
`max-age=1` and a `min_ttl` of one second. `example:client-registration-and-authentication.fetch.cache-expiry`

## A client with a metadata document authenticates at the token endpoint

The document also says how the client authenticates when it exchanges a code or refreshes a
token. It names one of two methods in `token_endpoint_auth_method`. With client metadata
documents enabled, the broker's discovery metadata lists what it accepts: `example:client-registration-and-authentication.assertion.discovery`

```http example="client-registration-and-authentication.assertion.discovery"
GET /.well-known/oauth-authorization-server HTTP/1.1

HTTP/1.1 200 OK

{
  "token_endpoint_auth_methods_supported": ["none", "client_secret_post", "private_key_jwt"],
  "token_endpoint_auth_signing_alg_values_supported": ["RS256", "ES256"],
  "client_id_metadata_document_supported": true,
  "…": "…"
}
```

`client_secret_post` is for agents that identify by UUID. The other two are for clients with a
metadata document.

### `none`: a public client

A client whose document says `none` has no credential. PKCE protects its
code. It exchanges the code and later refreshes its token with its `client_id` alone. `example:client-registration-and-authentication.public-client.token`
Such a client must not send an assertion. The broker rejects a token request that carries one
with [`401`](assert:client-registration-and-authentication.assertion.public-client-sends-one "response.status where request.path == '/oauth2/token' && 'client_assertion' in request.body") and [`invalid_client`](assert:client-registration-and-authentication.assertion.public-client-sends-one "response.body.error where request.path == '/oauth2/token' && 'client_assertion' in request.body"), and the same code still works without it. `example:client-registration-and-authentication.assertion.public-client-sends-one`

### `private_key_jwt`: a signed assertion

A client that can keep a private key publishes the public key and declares the method in its
document:

```json
{
  "client_id": "https://private-key-jwt-e2e.test.invalid/client",
  "client_name": "Private Key JWT E2E Agent",
  "redirect_uris": ["https://private-key-jwt-e2e.test.invalid/callback"],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "private_key_jwt",
  "token_endpoint_auth_signing_alg": "RS256",
  "jwks_uri": "https://private-key-jwt-e2e.test.invalid/jwks.json"
}
```

With each token request the client sends a short-lived JWT that it signs with that key, in the
form fields `client_assertion` and `client_assertion_type`. The JWT names the client as issuer
and subject, names the broker's token endpoint as audience, and carries a key ID (`kid`) and a
unique ID (`jti`). The broker verifies it with the keys at `jwks_uri` and then issues tokens: `example:client-registration-and-authentication.assertion.code-exchange`

```http example="client-registration-and-authentication.assertion.code-exchange"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code
&client_id=https%3A%2F%2Fprivate-key-jwt-e2e.test.invalid%2Fclient
&code=…
&redirect_uri=https%3A%2F%2Fprivate-key-jwt-e2e.test.invalid%2Fcallback
&code_verifier=…
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…

HTTP/1.1 200 OK

{
  "access_token": "…",
  "token_type": "Bearer",
  "expires_in": 3600,
  "refresh_token": "…",
  "scope": "read offline_access"
}
```

A refresh needs a new assertion. `example:client-registration-and-authentication.assertion.refresh`

The declared method is a promise that the broker enforces:

- **No assertion, no token.** A code exchange or refresh without an assertion fails with [`401`](assert:client-registration-and-authentication.assertion.required "response.status")
  and [`invalid_client`](assert:client-registration-and-authentication.assertion.required "response.body.error"). `example:client-registration-and-authentication.assertion.required`
  The exchange after this list shows the refusal.
- **A wrong assertion fails without detail.** The answer is the same [`401`](assert:client-registration-and-authentication.assertion.invalid "response.status where request.path == '/oauth2/token' && 'error' in response.body") for a bad signature,
  a wrong issuer, subject, or audience, an expired assertion, a lifetime above five minutes, a
  missing `kid` or `jti`, an algorithm other than the declared one, and an unsigned JWT. The
  attempt does not use up the code: the client can repeat the request with a valid assertion. `example:client-registration-and-authentication.assertion.invalid`
- **The method cannot be downgraded.** When the document later changes to `none`, a refresh
  token that was issued to the authenticated client [still needs an assertion](assert:client-registration-and-authentication.assertion.document-downgrade "response.status == 401 && response.body.error == 'invalid_client' where last"). `example:client-registration-and-authentication.assertion.document-downgrade`
- **An assertion works once.** A second token request with the same assertion fails with [`401`](assert:client-registration-and-authentication.assertion.replay "response.status where last"). `example:client-registration-and-authentication.assertion.replay`
  This holds across broker replicas that share a PostgreSQL database: of two simultaneous uses,
  one succeeds. `example:client-registration-and-authentication.assertion.replay-two-brokers`

This is the code exchange without an assertion. The client of this scenario has the URL
`https://private-key-jwt-shared.test.invalid/client`:

```http example="client-registration-and-authentication.assertion.required"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code
&client_id=https%3A%2F%2Fprivate-key-jwt-shared.test.invalid%2Fclient
&code=…
&redirect_uri=https%3A%2F%2Fprivate-key-jwt-shared.test.invalid%2Fcallback
&code_verifier=…

HTTP/1.1 401 Unauthorized

{
  "error": "invalid_client",
  "error_description": "Client authentication failed"
}
```

A client can rotate its key without telling the broker. When an assertion names a `kid` that the
broker has not seen, the broker reads the key set again and accepts the new key. `example:client-registration-and-authentication.assertion.key-rotation`
A client cannot use this to make the broker call its host without limit: three token requests
with an unknown `kid` cause [at most two reads](assert:client-registration-and-authentication.key-set.unknown-kid-limit "facts.key_set_reads in [0, 1, 2]") of the key set. `example:client-registration-and-authentication.key-set.unknown-kid-limit`

The broker reads `jwks_uri` with the same care as the document. When the URI points to an
address that is not public, such as `https://10.0.0.1/jwks.json`, the token request fails with
[a server error](assert:client-registration-and-authentication.key-set.blocked-address "response.status == 500 && response.body.error == 'server_error' where last") and [no token](assert:client-registration-and-authentication.key-set.blocked-address "!('access_token' in response.body) where last"). `example:client-registration-and-authentication.key-set.blocked-address`
[The result is the same](assert:client-registration-and-authentication.key-set.fetch-failure "response.status == 500 && response.body.error == 'server_error' && !('access_token' in response.body) where last") when the key-set host redirects, sends an oversized body or malformed
JSON, or does not answer in time. `example:client-registration-and-authentication.key-set.fetch-failure`

The broker selects only strong signature keys. When the key set offers a 1024-bit RSA key, a
symmetric key, and the client's own key marked for encryption (`"use": "enc"`), a correctly
signed assertion is refused with [`401`](assert:client-registration-and-authentication.key-set.weak-keys "response.status where last"). `example:client-registration-and-authentication.key-set.weak-keys`

## Not yet on this page

- An acceptance scenario that registers `client_uris` through the admin API. Unit and
  integration tests prove the refusals above, but no scenario shows the exchange, and no test
  sends a malformed pattern or a held client URI through the admin API to a real store.
- The lower bound of the cache lifetime, `oauth2_authorization_server.cimd.cache.min_ttl`, and
  the exact lifetime that the broker applies when the document host asks for too much.
- An assertion that is signed with a weak key. The scenario proves only that the broker finds no
  usable key in a key set of weak, symmetric, and encryption keys.
- A host pattern that arrives through an update of an agent: the scenario sends unsafe patterns
  only when it creates an agent. Also a scenario for a pattern on an IP address or on a host
  with one label, and a test that a `*` outside an `https` host matches only itself.
- Allowed scopes, token contents, and refresh ("Token issuance and refresh"); the consent screen
  for a client with a metadata document ("Consent and delegation"); and how the broker
  identifies itself to a third-party provider, which is a different capability.

## Sources

The behavior on this page was decided in `specs/025-oauth2-server/spec.md`,
`specs/028-cimd-support/spec.md`, `specs/028b-portless-registration/spec.md`,
`specs/028c-cimd-wildcard-client-uris/spec.md`, `specs/051-private-key-jwt-auth/spec.md`,
`specs/055-wildcard-redirect-uri/spec.md`, and `specs/021-multi-agent-clientid/spec.md`, and in
`adrs/048-wildcard-web-redirect-uris.md`,
`adrs/042-agent-allowlisted-private-use-redirect-uris.md`,
`adrs/043-inbound-cimd-private-key-jwt.md`, and `adrs/015-cimd-fetcher-architecture.md`. The
contracts are `api/admin/openapi.yaml` and `api/enduser/openapi.yaml`.

The scenarios are in `tests/e2e/`: `oauth2_client_credentials_e2e_test.go`,
`oauth2_private_use_redirect_test.go`, `wildcard_redirect_uri_test.go`,
`portless_opaque_test.go`, `multi_agent_client_test.go`,
`cimd_authorization_test.go`, `cimd_wildcard_client_uri_test.go`, `cimd_redirect_uri_test.go`,
`cimd_private_use_redirect_test.go`, `cimd_ssrf_test.go`, `cimd_caching_test.go`, and the
`cimd_private_key_jwt_…_test.go` files. Four tests are outside the acceptance suite:
`internal/domain/urivalidation/cimd_pattern_test.go`,
`internal/domain/urivalidation/redirect_test.go`,
`internal/adapters/http/handlers/admin/agents_handler_test.go`, and
`internal/adapters/storage/postgres/agent_repository_test.go`.
