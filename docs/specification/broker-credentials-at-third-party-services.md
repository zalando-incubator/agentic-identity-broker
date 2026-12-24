---
title: "Broker credentials at a third-party service"
description: Living specification of how the broker proves its own identity to an external OAuth2 provider, with a stored secret, as a public client, with a hosted Client ID Metadata Document, or with credentials from mounted files. Every example on this page is checked against tests.
---

# Broker credentials at a third-party service

When Alice connects her account at an external provider, the broker is the OAuth2 client of that
provider. The provider wants to know which client is asking. This page describes how an
administrator decides what the broker answers when it starts an authorization, exchanges a code,
or refreshes a token.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

An administrator, `admin@example.com`, registers each **ThirdpartyOAuth2Service** through the
admin API. Alice (`alice@example.com`) connects her account and later relies on the broker to
refresh her **UserSession**. A platform operator owns what the administrator cannot set through
the API: the key set that signs client assertions, and credential files mounted into the broker.

The exchanges below omit the header that carries the caller's identity. The provider in the
examples is a test double, so its host is `provider.example.test` or a local port.
What a provider is, its scopes, and its discovery belong to the page "Third-party service
registration". How agents authenticate to the broker belongs to "Client registration and
authentication".

## Three settings

A service carries three settings that together answer the provider's question.

| Setting | Values | What it decides |
|---|---|---|
| `client_registration` | `static`, `cimd` | Where the client ID comes from: the administrator, or a URL that the broker hosts |
| `token_endpoint_auth_method` | `null`, `none`, `private_key_jwt` | How the broker authenticates at the token endpoint. `null` means a client secret. |
| `credential_source` | [`stored`](assert:broker-credentials-at-third-party-services.secret.create "response.body.credential_source"), [`filesystem`](assert:broker-credentials-at-third-party-services.files.create "response.body.credential_source where request.method == 'POST' && request.path == '/api/services'") | Where a static client ID and secret live: in the broker's storage, or in mounted files |

An administrator who registers a service by hand can choose four pairs of the first two
settings. The sections below take them in turn.

| `client_registration` | `token_endpoint_auth_method` | The broker is |
|---|---|---|
| [`static`](assert:broker-credentials-at-third-party-services.secret.create "response.body.client_registration") | [`null`](assert:broker-credentials-at-third-party-services.secret.create "response.body.token_endpoint_auth_method == null") | A confidential client with a client secret |
| [`static`](assert:broker-credentials-at-third-party-services.public.create "response.body.client_registration") | [`none`](assert:broker-credentials-at-third-party-services.public.create "response.body.token_endpoint_auth_method") | A public client with PKCE and no secret |
| [`cimd`](assert:broker-credentials-at-third-party-services.cimd.create "response.body.client_registration") | [`private_key_jwt`](assert:broker-credentials-at-third-party-services.cimd.create "response.body.token_endpoint_auth_method") | A confidential client that signs assertions and publishes a metadata document |
| [`cimd`](assert:broker-credentials-at-third-party-services.cimd-public.create "response.body.client_registration where request.method == 'POST'") | [`none`](assert:broker-credentials-at-third-party-services.cimd-public.create "response.body.token_endpoint_auth_method where request.method == 'POST'") | A keyless public client that publishes a metadata document |

## A stored client secret

This is what the administrator gets by sending a client ID and a client secret and nothing else.
The broker never shows the secret again. The representation carries the word
[`REDACTED`](assert:broker-credentials-at-third-party-services.secret.create "response.body.client_secret") in its place: `example:broker-credentials-at-third-party-services.secret.create`

```http example="broker-credentials-at-third-party-services.secret.create"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "Public Client Test Service",
  "client_id": "public-client-id",
  "client_secret": "confidential-secret",
  "issuer_uri": "https://provider.example.test",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://provider.example.test/oauth/authorize",
    "token_endpoint": "https://provider.example.test/oauth/token"
  },
  "scopes": [{ "scope_value": "profile", "description": "Profile" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "credential_source": "stored",
  "client_registration": "static",
  "client_id": "public-client-id",
  "client_secret": "REDACTED",
  "token_endpoint_auth_method": null,
  "…": "…"
}
```

The response names all three settings, although the request named none of them.

When Alice connects, the broker sends the client ID and secret to the token endpoint in an
`Authorization: Basic` header. When it refreshes her token, it sends them in the form body
instead. `example:broker-credentials-at-third-party-services.secret.connect-and-refresh`

## A public client: PKCE and no secret

Some providers register the broker as a public client and issue no secret. The administrator
declares this with `token_endpoint_auth_method: "none"`. The representation then has
[no `client_secret` member](assert:broker-credentials-at-third-party-services.public.create "!('client_secret' in response.body)") at all: `example:broker-credentials-at-third-party-services.public.create`

```http example="broker-credentials-at-third-party-services.public.create"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "Public Client Test Service",
  "client_id": "public-client-id",
  "token_endpoint_auth_method": "none",
  "…": "…"
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440001",
  "canonical_id": null,
  "display_name": "Public Client Test Service",
  "credential_source": "stored",
  "client_registration": "static",
  "client_id": "public-client-id",
  "token_endpoint_auth_method": "none",
  "oauth2_flavor": "standard",
  "issuer_uri": "https://provider.example.test",
  "discovery": { "…": "…" },
  "endpoints": { "…": "…" },
  "scopes": [{ "scope_value": "profile", "description": "Profile" }],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

The members that the block shortens are the same as in the first example. This response is
otherwise complete, and it has no secret in it.

A public client that also sends a secret contradicts itself. The broker does not drop the secret
silently. It rejects the request and [stores nothing](assert:broker-credentials-at-third-party-services.public.secret-rejected "response.body.size() == 0 where request.method == 'GET'"): `example:broker-credentials-at-third-party-services.public.secret-rejected`

```http example="broker-credentials-at-third-party-services.public.secret-rejected"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "client_id": "public-client-id",
  "client_secret": "must-not-be-stored",
  "token_endpoint_auth_method": "none",
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "client_secret must not have a non-empty value when token_endpoint_auth_method is \"none\""
}
```

Without a secret, PKCE is what ties the code exchange to the authorization. When Alice starts to
connect, the broker sends her browser to the provider with an
[S256](assert:broker-credentials-at-third-party-services.public.connect "response.headers.location.split('code_challenge_method=')[1].split('&')[0]") code challenge:

```http example="broker-credentials-at-third-party-services.public.connect"
GET /api/third-party/550e8400-e29b-41d4-a716-446655440001/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fdone HTTP/1.1

HTTP/1.1 302 Found
Location: http://127.0.0.1:…/oauth/authorize?client_id=public-client-id&code_challenge=…&code_challenge_method=S256&redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fapi%2Fthird-party%2F550e8400-e29b-41d4-a716-446655440001%2Foauth2%2Fcallback&response_type=code&scope=read&state=…

<a href="…">Found</a>.
```

The token request that follows carries `client_id` and `code_verifier`. It carries no
`client_secret` and no `Authorization` header. `example:broker-credentials-at-third-party-services.public.connect`
A later refresh is equally free of credentials. `example:broker-credentials-at-third-party-services.secret.connect-and-refresh`

## A hosted Client ID Metadata Document

A provider that supports Client ID Metadata Documents (CIMD) needs no registration in advance. The
client ID is a URL, and the provider fetches a document from it. With `client_registration: "cimd"`
the broker hosts that document itself.

The confidential form authenticates with `private_key_jwt`. It needs a signing key first, and
the broker refuses the registration while none exists. `example:broker-credentials-at-third-party-services.cimd-public.no-key`
The platform operator therefore generates a key with `POST /api/cimd-client-keys`. The
administrator then registers the service without a client ID and without a secret. The broker assigns the client ID:
[its own public URL, the path `/.well-known/oauth-client/`, and the UUID of the service](assert:broker-credentials-at-third-party-services.cimd.create "response.body.client_id == 'https://broker.e2e.test/.well-known/oauth-client/' + response.body.id"): `example:broker-credentials-at-third-party-services.cimd.create`

```http example="broker-credentials-at-third-party-services.cimd.create"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "display_name": "cimd confidential service",
  "token_endpoint_auth_method": "private_key_jwt",
  "issuer_uri": "https://cimd-provider.example.test",
  "…": "…"
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440002",
  "credential_source": "stored",
  "client_registration": "cimd",
  "client_id": "https://broker.e2e.test/.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440002",
  "token_endpoint_auth_method": "private_key_jwt",
  "…": "…"
}
```

The request did not name `client_registration`. A `private_key_jwt` method implies
[`cimd`](assert:broker-credentials-at-third-party-services.combinations.omitted-registration "response.body.client_registration where request.method == 'POST' && request.body.token_endpoint_auth_method == 'private_key_jwt'"), and every other method implies
[`static`](assert:broker-credentials-at-third-party-services.combinations.omitted-registration "response.body.client_registration where request.method == 'POST' && request.path == '/api/services' && !('token_endpoint_auth_method' in request.body && request.body.token_endpoint_auth_method == 'private_key_jwt')"). `example:broker-credentials-at-third-party-services.combinations.omitted-registration`

Anyone can fetch the document, without authentication. This is the document of a service that
uses [`private_key_jwt`](assert:broker-credentials-at-third-party-services.cimd-public.switch-method "response.body.token_endpoint_auth_method"):

```http example="broker-credentials-at-third-party-services.cimd-public.switch-method"
GET /.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440003 HTTP/1.1

HTTP/1.1 200 OK
Cache-Control: public, max-age=300
Content-Type: application/json

{
  "client_id": "https://broker.e2e.test/.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440003",
  "redirect_uris": [
    "https://broker.e2e.test/api/third-party/550e8400-e29b-41d4-a716-446655440003/oauth2/callback"
  ],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "private_key_jwt",
  "token_endpoint_auth_signing_alg": "ES256",
  "jwks_uri": "https://broker.e2e.test/.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440003/jwks.json"
}
```

Without a configured client name, the document has [exactly these seven members](assert:broker-credentials-at-third-party-services.cimd.document "facts.document.size() == 7"). `example:broker-credentials-at-third-party-services.cimd.document`
The section "A name for the client" below describes the eighth.
Its `client_id` [equals the URL it was fetched from](assert:broker-credentials-at-third-party-services.cimd-public.switch-method "response.body.client_id.endsWith(request.path)"), which is how the provider knows the document
belongs to the client. The `jwks_uri` leads to the public halves of the signing keys. Each entry is an
[ES256](assert:broker-credentials-at-third-party-services.cimd.key-set "facts.key_algorithm") key on the [P-256](assert:broker-credentials-at-third-party-services.cimd.key-set "facts.key_curve") curve with a `kid`,
[marked for signatures](assert:broker-credentials-at-third-party-services.cimd.key-set "facts.key_use == 'sig'"), and has no private member. `example:broker-credentials-at-third-party-services.cimd.key-set`

At the token endpoint the broker sends its client ID URL and
[exactly one](assert:broker-credentials-at-third-party-services.cimd.assertion "facts.client_assertion_count == 1") signed client assertion
[of the JWT-bearer type](assert:broker-credentials-at-third-party-services.cimd.assertion "facts.jwt_bearer_assertion_type"), and no secret. The assertion is signed with ES256 and names its key. Its
issuer and its subject are the client ID URL, its only audience is the provider's token endpoint,
and it has a unique ID and a lifetime of at most five minutes. `example:broker-credentials-at-third-party-services.cimd.assertion`
The broker does the same in `proxy` mode, and sends nothing to the upstream authorization server
of that mode. `example:broker-credentials-at-third-party-services.cimd.proxy-mode`
If the provider rejects the assertion, the connection fails and no session is stored. The broker
does not try again with another method. `example:broker-credentials-at-third-party-services.cimd.assertion-rejected`

### A key set of its own

The keys that sign client assertions are not the keys that sign the broker's own tokens. The
operator manages them under `/api/cimd-client-keys` in every server mode, and generating,
promoting, or deleting one of them leaves the token-signing keys untouched. `example:broker-credentials-at-third-party-services.cimd.key-domain`
The two key sets share no key ID, and the broker's own key set at `/oauth2/jwks.json` never lists
a key that signs client assertions. `example:broker-credentials-at-third-party-services.cimd.key-set-separate`
Every key is an [ES256](assert:broker-credentials-at-third-party-services.cimd.es256-only "response.body.items.all(k, k.algorithm == 'ES256') where request.method == 'GET' && request.path == '/api/cimd-client-keys'") key. A request for another algorithm, such as [RS256](assert:broker-credentials-at-third-party-services.cimd.es256-only "request.body.algorithm where request.method == 'POST'"), receives
[`400`](assert:broker-credentials-at-third-party-services.cimd.es256-only "response.status where request.method == 'POST'") Bad Request and adds no key. `example:broker-credentials-at-third-party-services.cimd.es256-only`
The operator cannot delete the key that signs now, or the last key. The broker answers
[`409`](assert:broker-credentials-at-third-party-services.cimd.key-delete-guards "facts.delete_guard_status") Conflict with the error [`current_key`](assert:broker-credentials-at-third-party-services.cimd.key-delete-guards "facts.current_key_error") or [`last_key`](assert:broker-credentials-at-third-party-services.cimd.key-delete-guards "facts.last_key_error"), and the key stays. `example:broker-credentials-at-third-party-services.cimd.key-delete-guards`

Rotation is the operator's decision, and it has two steps so that a provider with a cached key
set keeps working:

1. Generate a new key. It appears in the published key set at once, while the previous key still
   signs. `example:broker-credentials-at-third-party-services.cimd.rotation.grace-key`
2. Promote it with `PUT /api/cimd-client-keys/` followed by the key ID and `/current`. The next
   assertion is signed with it. `example:broker-credentials-at-third-party-services.cimd.rotation.promote`

The `jwks_uri` in the document does not change during a rotation. `example:broker-credentials-at-third-party-services.cimd.rotation.stable-location`

A confidential CIMD service with no usable key is not a client at all. Its document and its key
set answer [`404`](assert:broker-credentials-at-third-party-services.cimd.rotation.no-usable-key "response.status where request.path.startsWith('/.well-known/oauth-client/')") Not Found,
and a refresh fails before any request reaches the provider. `example:broker-credentials-at-third-party-services.cimd.rotation.no-usable-key`
A broker that starts with such a service and no key generates the first key itself, and that key
signs at once. If the broker cannot publish a usable key, it does not start. `example:broker-credentials-at-third-party-services.cimd.startup`

## A keyless CIMD public client

The fourth pair combines the hosted document with a public client. The administrator sends
`client_registration: "cimd"` and `token_endpoint_auth_method: "none"`, again without a client ID
or secret. The broker assigns [the same kind of URL](assert:broker-credentials-at-third-party-services.cimd-public.create "response.body.client_id == 'https://broker.e2e.test/.well-known/oauth-client/' + response.body.id where request.path.startsWith('/api/services')") and shows
[no `client_secret`](assert:broker-credentials-at-third-party-services.cimd-public.create "!('client_secret' in response.body) where request.path.startsWith('/api/services')"). `example:broker-credentials-at-third-party-services.cimd-public.create`
This pair must be asked for by name. A request that says only `none` creates a [static](assert:broker-credentials-at-third-party-services.combinations.omitted-registration "response.body.client_registration where request.method == 'POST' && request.path == '/api/services' && !('client_registration' in request.body) && 'token_endpoint_auth_method' in request.body && request.body.token_endpoint_auth_method == 'none'") public
client. `example:broker-credentials-at-third-party-services.combinations.omitted-registration`

No key is involved: the broker creates and updates such a service while [its key set is empty](assert:broker-credentials-at-third-party-services.cimd-public.no-key "response.body.items.size() == 0 where request.path == '/api/cimd-client-keys'"). `example:broker-credentials-at-third-party-services.cimd-public.no-key`
The document says so by leaving out the two members about keys:

```http example="broker-credentials-at-third-party-services.cimd-public.switch-method"
GET /.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440003 HTTP/1.1

HTTP/1.1 200 OK
Cache-Control: public, max-age=300
Content-Type: application/json

{
  "client_id": "https://broker.e2e.test/.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440003",
  "redirect_uris": [
    "https://broker.e2e.test/api/third-party/550e8400-e29b-41d4-a716-446655440003/oauth2/callback"
  ],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "none"
}
```

The key set URL of such a service answers [`404`](assert:broker-credentials-at-third-party-services.cimd-public.no-key-set "response.status where request.path.endsWith('/jwks.json')") Not Found. `example:broker-credentials-at-third-party-services.cimd-public.no-key-set`
When Alice connects, the token request carries the client ID URL and the PKCE verifier, and no
assertion and no secret. `example:broker-credentials-at-third-party-services.cimd-public.connect`
A refresh is equally free of credentials. `example:broker-credentials-at-third-party-services.cimd-public.refresh`
Both work in `proxy`, `local`, and `hybrid` mode. `example:broker-credentials-at-third-party-services.cimd-public.all-modes`
A broker whose only CIMD services are public starts without a key and creates none. `example:broker-credentials-at-third-party-services.cimd-public.startup`

The two documents above come from one service. An administrator can move a CIMD service
between `none` and `private_key_jwt`, and its client ID URL stays the same. The move to
`private_key_jwt` is refused while no usable key exists. `example:broker-credentials-at-third-party-services.cimd-public.switch-method`

## A name for the client

Some providers accept a Client ID Metadata Document only when it names the client. The operator
sets one name for the whole broker in the configuration, as `third_party_oauth2.client_name`.
Both hosted documents then carry it as `client_name`. Here the name is `Example Platform`, and
the service is a keyless public client: `example:broker-credentials-at-third-party-services.cimd-public.client-name`

```http example="broker-credentials-at-third-party-services.cimd-public.client-name"
GET /.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440004 HTTP/1.1

HTTP/1.1 200 OK
Cache-Control: public, max-age=300
Content-Type: application/json

{
  "client_id": "https://broker.e2e.test/.well-known/oauth-client/550e8400-e29b-41d4-a716-446655440004",
  "client_name": "Example Platform",
  "redirect_uris": [
    "https://broker.e2e.test/api/third-party/550e8400-e29b-41d4-a716-446655440004/oauth2/callback"
  ],
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "token_endpoint_auth_method": "none"
}
```

The other members are the same as without a name. The document of a `private_key_jwt` service
gets the same member,
[`Example Platform`](assert:broker-credentials-at-third-party-services.cimd.client-name "facts.named_document.client_name"), and then has
[eight members](assert:broker-credentials-at-third-party-services.cimd.client-name "facts.named_document.size() == 8"). `example:broker-credentials-at-third-party-services.cimd.client-name`
A name that is only spaces or tabs counts as no name: both documents then have their members
without `client_name`. `example:broker-credentials-at-third-party-services.cimd.client-name-blank`

## Combinations the broker rejects

The two remaining pairs make no sense. A static client has no hosted key set to verify an
assertion against, and a hosted document must name a method. The broker rejects them on create
and on update, before it contacts the provider: `example:broker-credentials-at-third-party-services.combinations.rejected`

```http example="broker-credentials-at-third-party-services.combinations.rejected"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "client_registration": "static",
  "token_endpoint_auth_method": "private_key_jwt",
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "token_endpoint_auth_method private_key_jwt requires cimd client_registration"
}
```

The opposite mistake, `cimd` with no method, receives the message
[`client_registration cimd requires private_key_jwt or none`](assert:broker-credentials-at-third-party-services.combinations.rejected "response.body.message where (request.method == 'POST' || request.method == 'PUT') && request.body.client_registration == 'cimd'"). `example:broker-credentials-at-third-party-services.combinations.rejected`

Two kinds of service cannot use a hosted document. A service of the `google` flavor takes its
client ID from a credential document, and a service that reads its credentials from files has a
client ID that the broker does not control. Both reject [`cimd`](assert:broker-credentials-at-third-party-services.combinations.google-and-files "request.body.client_registration where response.status == 400") and accept an explicit [`static`](assert:broker-credentials-at-third-party-services.combinations.google-and-files "response.body.client_registration where response.status == 201"). `example:broker-credentials-at-third-party-services.combinations.google-and-files`

## Switching between modes

An update replaces the whole service, so a switch is a `PUT` that describes the new mode
completely. Three rules follow from that.

**The secret goes when it is no longer used.** Updating a confidential service to [`none`](assert:broker-credentials-at-third-party-services.switch.secret-removed "response.body.token_endpoint_auth_method where request.method == 'PUT'") [removes the stored secret](assert:broker-credentials-at-third-party-services.switch.secret-removed "!('client_secret' in response.body) where request.method == 'PUT'"). `example:broker-credentials-at-third-party-services.switch.secret-removed`
The way back needs a secret in the same request. Without one the broker answers
[`client_secret is required`](assert:broker-credentials-at-third-party-services.switch.secret-required "response.body.message where request.method == 'PUT'") and the service [stays public](assert:broker-credentials-at-third-party-services.switch.secret-required "response.body.token_endpoint_auth_method == 'none' where request.method == 'GET'"). `example:broker-credentials-at-third-party-services.switch.secret-required`

**Alice's session survives a switch that keeps the client ID.** Such a switch does not touch
stored sessions. Her encrypted tokens are the same before and after. The next refresh uses the mode in force at that moment: no secret
after the switch to public, the new secret after the switch back. `example:broker-credentials-at-third-party-services.switch.sessions-kept`

**The client ID changes only when the new mode is valid.** Moving a static confidential service to
CIMD replaces the administrator's client ID with the hosted URL and removes the secret. A request
that still carries the old secret is refused, and the service keeps its client ID and its secret.
Moving back to static needs a client ID from the administrator. After that the hosted document
answers [`404`](assert:broker-credentials-at-third-party-services.switch.registration "response.status where last") Not Found. `example:broker-credentials-at-third-party-services.switch.registration`

A new client ID ends the sessions of the old one. After a static service changes to CIMD, the
broker releases no token from a session that the administrator's client ID established, and the
user logs in again. `example:broker-credentials-at-third-party-services.switch.registration-sessions`
The page "Third-party service registration" has this rule for every update of a service.

## Credentials from mounted files

A stored secret changes only when an administrator sends a new one. Where a secret manager
rotates the client secret on a schedule, the operator instead mounts the client ID and the secret
as two files and binds them to the canonical ID of the service in the broker configuration: `example:broker-credentials-at-third-party-services.files.binding`

```yaml
third_party_oauth2:
  credential_files:
    filesystem-pair:
      client_id_file: /meta/credentials/client-id
      client_secret_file: /meta/credentials/client-secret
```

The operator can give the same map as JSON in the environment variable
`IDENTITY_BROKER_THIRD_PARTY_OAUTH2_CREDENTIAL_FILES` `example:broker-credentials-at-third-party-services.files.binding-environment`
or on the command line. `example:broker-credentials-at-third-party-services.files.binding-cli`
The sources do not merge. A command-line value replaces the whole map from the environment, and
that replaces the whole map from the file. `example:broker-credentials-at-third-party-services.files.binding-precedence`
The Helm chart writes the map from `broker.thirdPartyOauth2.credentialFiles` into the broker
configuration and keeps the operator's volume mounts. Without a value it writes no binding. `example:broker-credentials-at-third-party-services.files.helm`

The binding alone changes nothing. The administrator selects the source on the service, and sends
neither a client ID nor a secret: `example:broker-credentials-at-third-party-services.files.create`

```http example="broker-credentials-at-third-party-services.files.create"
POST /api/services HTTP/1.1
Content-Type: application/json

{
  "canonical_id": "filesystem-pair",
  "credential_source": "filesystem",
  "display_name": "Credential source service",
  "…": "…"
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440005",
  "canonical_id": "filesystem-pair",
  "display_name": "Credential source service",
  "credential_source": "filesystem",
  "client_registration": "static",
  "token_endpoint_auth_method": null,
  "…": "…"
}
```

The representation shows the source and neither credential,
[not even the client ID](assert:broker-credentials-at-third-party-services.files.create "!('client_id' in response.body) && !('client_secret' in response.body)"). The broker
reads the files when it needs them. When Alice starts to connect, the client ID in the redirect
to the provider is the content of the client ID file at that moment. `example:broker-credentials-at-third-party-services.files.create`
The broker removes spaces, tabs, and line breaks around the content of each file and keeps every
character inside it. `example:broker-credentials-at-third-party-services.files.trimmed`

### Rotation without a restart

The code exchange and every refresh read both files again. When the secret manager publishes a
new secret for the same client ID, the next connection and the next refresh of Alice's existing
session use it. Nobody restarts the broker or updates the service. `example:broker-credentials-at-third-party-services.files.rotation.secret`
A stored access token of Alice's session stays usable through such a rotation: a token exchange
returns it, and the provider is asked only when the token needs a refresh. `example:broker-credentials-at-third-party-services.files.client-id.same-identity`
A Kubernetes projected volume replaces both files at once by moving one symbolic link. The broker
follows the move: the provider receives the old pair before it and the new pair after it. `example:broker-credentials-at-third-party-services.files.rotation.generation-swap`

### A new client ID in the file

A new client ID is a different matter, because Alice's tokens were issued to the old client. Each
session records the client ID that established it. The broker does not watch the files. It reads
the client ID file again when it is about to use a session, before it releases or refreshes a
token.

Alice connected while the file held `synthetic-client-A`, and her access token has not expired.
The secret manager publishes a new pair with the client ID `synthetic-client-B`. The next token
exchange for Alice gets no token: `example:broker-credentials-at-third-party-services.files.client-id.detected`

```http example="broker-credentials-at-third-party-services.files.client-id.detected"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=http%3A%2F%2F127.0.0.1%3A…%2Fresource%2Ffile-crm

HTTP/1.1 400 Bad Request
Cache-Control: no-store

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "http://127.0.0.1:8000/api/third-party/550e8400-e29b-41d4-a716-446655440008/oauth2/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A8000%2Fsessions%2Ffile-crm",
  "scope": "http://127.0.0.1:8000/sessions/file-crm"
}
```

The broker sends nothing to the provider. It keeps the session and records on it that the client
ID changed. The log has the event `session.oauth2.credential_source_failed` with the operation
`token_release` and the reason `identity_mismatch`. The answer and the log name neither client ID
and no file path. `example:broker-credentials-at-third-party-services.files.client-id.detected`

The answer is the one that follows a client ID change through the admin API. The page
"Third-party sessions" describes it from Alice's side. These rules are particular to files:

- **The record stays.** The secret manager puts `synthetic-client-A` back. Alice's session still
  has [`requires_reauthentication: true`](assert:broker-credentials-at-third-party-services.files.client-id.recorded "response.body.data.sessions[0].requires_reauthentication where request.path == '/api/third-party/sessions'"), and the next token exchange is refused again. `example:broker-credentials-at-third-party-services.files.client-id.recorded`
- **A refresh finds the change too.** A manual refresh of the old session is answered with
  [`409`](assert:broker-credentials-at-third-party-services.files.rotation.client-id "response.status where request.path.endsWith('/session/refresh') && 'error' in response.body") Conflict and the error
  [`refresh_unavailable`](assert:broker-credentials-at-third-party-services.files.rotation.client-id "response.body.error where request.path.endsWith('/session/refresh') && 'error' in response.body"). A code that was requested under the old client ID is refused as well. The
  broker refuses both before it sends anything to the provider. `example:broker-credentials-at-third-party-services.files.rotation.client-id`
- **Alice connects again.** She follows the `error_uri`. The redirect to the provider carries
  [`synthetic-client-B`](assert:broker-credentials-at-third-party-services.files.client-id.reconnect "response.headers.location.split('client_id=')[1].split('&')[0] where request.path.endsWith('/oauth2/authorize') && request.target.contains('%2Fsessions%2Ffile-crm')"), the code exchange uses the new pair, and the next token exchange returns
  her new token. `example:broker-credentials-at-third-party-services.files.client-id.reconnect`
- **A file that the broker cannot read proves nothing.** When the client ID file is missing, the
  token exchange is answered with
  [`500`](assert:broker-credentials-at-third-party-services.files.client-id.unreadable "response.status where request.path == '/oauth2/token'") Internal Server Error, the error
  [`server_error`](assert:broker-credentials-at-third-party-services.files.client-id.unreadable "response.body.error where request.path == '/oauth2/token'"), and
  [no `error_uri`](assert:broker-credentials-at-third-party-services.files.client-id.unreadable "!('error_uri' in response.body) where request.path == '/oauth2/token'"). The broker releases no token, and it does not invalidate the session:
  Alice's list still shows
  [`requires_reauthentication: false`](assert:broker-credentials-at-third-party-services.files.client-id.unreadable "response.body.data.sessions[0].requires_reauthentication == false where request.path == '/api/third-party/sessions'"). `example:broker-credentials-at-third-party-services.files.client-id.unreadable`
- **A session without a recorded client ID.** The broker cannot compare such a session with the
  file. It treats the session as one of another client and invalidates it at its first use. `example:broker-credentials-at-third-party-services.files.client-id.unrecorded`

### No file, no fallback

A service that selects `filesystem` and has no binding cannot authenticate. The broker does not
fall back to anything. Starting a connection and refreshing a session both fail with
[`500`](assert:broker-credentials-at-third-party-services.files.unbound "response.status where request.path.startsWith('/api/third-party/')") Internal Server Error and the error
[`internal_error`](assert:broker-credentials-at-third-party-services.files.unbound "response.body.error where request.path.startsWith('/api/third-party/')"), and no request reaches the provider. `example:broker-credentials-at-third-party-services.files.unbound`

A bound file that the broker cannot use stops the operation that needs it in the same way, before
any request reaches the provider. That is a file that is missing, `example:broker-credentials-at-third-party-services.files.unusable.missing`
empty or only whitespace, `example:broker-credentials-at-third-party-services.files.unusable.empty`
unreadable for the broker, `example:broker-credentials-at-third-party-services.files.unusable.unreadable`
not a regular file, `example:broker-credentials-at-third-party-services.files.unusable.not-regular`
or larger than 65536 bytes. `example:broker-credentials-at-third-party-services.files.unusable.too-large`
A code exchange that needs such a file sends Alice back to
[`/sessions`](assert:broker-credentials-at-third-party-services.files.unusable.restored "response.headers.location.split('?')[0] where request.path.endsWith('/oauth2/callback') && response.headers.location.contains('error=')") with the error
[`callback_failed`](assert:broker-credentials-at-third-party-services.files.unusable.restored "response.headers.location.split('error=')[1].split('&')[0] where request.path.endsWith('/oauth2/callback') && response.headers.location.startsWith('/sessions')"). When the file is usable again, the next connection and the next refresh use
its current content. `example:broker-credentials-at-third-party-services.files.unusable.restored`

The log tells the operator which side failed. A file problem writes the event
`session.oauth2.credential_source_failed` with a reason such as `not_found`. When the provider
rejects a request, the broker writes `session.oauth2.credential_files_used` and no source
failure. `example:broker-credentials-at-third-party-services.files.events`

### What the source excludes

A `filesystem` service that also sends `client_id` or `client_secret`, even as `null` or an empty
string, is rejected with
[`inline credentials must be absent for filesystem credential_source`](assert:broker-credentials-at-third-party-services.files.inline-rejected "response.body.message where request.body.credential_source == 'filesystem' && !(!('client_id' in request.body) && !('client_secret' in request.body))"). `example:broker-credentials-at-third-party-services.files.inline-rejected`
Files hold a client ID and a secret, so only a static confidential service can select them. A
public client, a `private_key_jwt` service, and a `google` service reject `filesystem`. `example:broker-credentials-at-third-party-services.files.excluded-modes`

### Changing the source

Switching a stored service to [`filesystem`](assert:broker-credentials-at-third-party-services.files.switch-to-files "response.body.credential_source where request.method == 'PUT'") [removes the stored client ID and secret](assert:broker-credentials-at-third-party-services.files.switch-to-files "!('client_id' in response.body) && !('client_secret' in response.body) where request.method == 'PUT'") in the same
update. `example:broker-credentials-at-third-party-services.files.switch-to-files`
The way back never copies the file values into storage. The administrator must send the
credentials to store: `example:broker-credentials-at-third-party-services.files.switch-to-stored`

```http example="broker-credentials-at-third-party-services.files.switch-to-stored"
PUT /api/services/550e8400-e29b-41d4-a716-446655440007 HTTP/1.1
Content-Type: application/json

{
  "canonical_id": "metadata-source",
  "credential_source": "stored",
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "explicit client_id and client_secret are required when returning to stored credential_source"
}
```

In both directions, existing sessions follow the client ID rule from the rotation section: a
session continues only if the newly selected client ID equals the one it was established with. `example:broker-credentials-at-third-party-services.files.switch-to-files` `example:broker-credentials-at-third-party-services.files.switch-to-stored`

The update to `stored` applies the rule at once and for each session. Two users connected while
the file held `synthetic-client-A`. Carol connected after the file changed to
`synthetic-client-B`. The administrator then stores `synthetic-client-B`. The token exchanges
for the two users are refused with the link to log in again. Carol's token exchange still returns
her token, and her session has
[`requires_reauthentication: false`](assert:broker-credentials-at-third-party-services.files.switch-to-stored-sessions "response.body.data.sessions[0].requires_reauthentication == false where request.path == '/api/third-party/sessions'"). `example:broker-credentials-at-third-party-services.files.switch-to-stored-sessions`

## When discovery chooses

An administrator who registers a service from a protected-resource URL does not choose any of
this. The broker reads what the provider supports and picks the hosted `private_key_jwt` document
first and dynamic client registration otherwise. A request that tries to set
`client_registration` as well [is rejected](assert:broker-credentials-at-third-party-services.discovery.selection "response.status == 400 where request.method == 'POST' && request.path == '/api/services' && 'client_registration' in request.body"). The response reports the outcome:
[`cimd`](assert:broker-credentials-at-third-party-services.discovery.selection "response.body.client_registration where request.method == 'POST' && response.body.discovery.client_method == 'cimd'") for the hosted document,
[`static`](assert:broker-credentials-at-third-party-services.discovery.selection "response.body.client_registration where request.method == 'POST' && response.body.discovery.client_method == 'dcr'") for a dynamically registered client.
A dynamically registered client also reports the method that the provider registered, for example
[`client_secret_basic`](assert:broker-credentials-at-third-party-services.discovery.selection "response.body.token_endpoint_auth_method where request.method == 'POST' && response.body.discovery.client_method == 'dcr'"). `example:broker-credentials-at-third-party-services.discovery.selection`

A provider can offer dynamic registration for a confidential and for a public client. The broker
then registers the confidential one. `example:broker-credentials-at-third-party-services.discovery.confidential-first`
It registers a public client, with the method
[`none`](assert:broker-credentials-at-third-party-services.discovery.public-only "response.body.token_endpoint_auth_method where request.method == 'POST'") and PKCE, only when the provider offers
nothing else. `example:broker-credentials-at-third-party-services.discovery.public-only`

## Not yet on this page

- A confidential CIMD connection in `hybrid` mode. No scenario covers it.
- A client ID file that changes and changes back before the broker uses the session. No
  scenario covers it.
- Replicas whose mounted files differ for a time. No scenario covers it.
- A switch to `filesystem` and the moment at which the broker first compares a session with the
  file. The scenario proves only the later refusal.
- The administration screens for these settings. No scenario covers them.

## Sources

The behavior on this page was decided in `specs/042-thirdparty-public-pkce/spec.md`,
`specs/046-cimd-upstream-client/spec.md`, `specs/051-oauth2-secret-file-overrides/spec.md`,
`specs/050-oauth2-protected-resource-discovery/spec.md`, and
`specs/20261202-140239-client-id-session-invalidation/spec.md`, and in
`adrs/036-public-client-token-endpoint-auth.md`,
`adrs/037-cimd-client-authentication-key-domain.md`,
`adrs/041-oauth2-client-secret-file-overrides.md`,
`adrs/044-client-registration-independent-of-authentication.md`,
`adrs/20261212-221836-client-id-session-invalidation.md`, and
`adrs/20261217-082004-cimd-document-client-name.md`. The contracts are
`api/admin/openapi.yaml` and `api/enduser/openapi.yaml`. The scenarios are in
`tests/e2e/thirdparty_public_client_test.go`, `tests/e2e/thirdparty_client_registration_test.go`,
the `tests/e2e/thirdparty_cimd_*_test.go` files, the `tests/e2e/oauth2_secret_file_*_test.go`
files, and `tests/e2e/client_id_session_invalidation_test.go`. Unit tests under
`internal/domain/cimdclient/` prove the claims with a "unit test" badge.
