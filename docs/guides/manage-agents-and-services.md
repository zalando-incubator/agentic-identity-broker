---
title: "Manage agents and services"
description: Register third-party OAuth2 services, define capability groups and permission sets. Register agents and issue broker client credentials through the admin API on port 14000.
---

# Manage agents and services

This guide explains how an administrator creates the objects for delegation with the admin
API on port 14000. First, register a third-party service. Next, describe what an agent may do
with it as capabilities in a capability group, and compose permission sets from those
capabilities. Then register an agent that requests those sets. In local and hybrid server
modes, issue broker client credentials to the agent.

Create the objects in this order. A capability references services. A permission set
references capabilities. An agent references permission sets.

## What you need

- **Admin access through the proxy.** A trusted proxy in front of the admin port
  authenticates the caller, enforces administrator privilege, and sends the principal
  header. The default header is `X-Remote-User`. The broker accepts it only from a trusted
  source. Examples send the header directly to a local development stack. In production,
  the proxy sends the header.
- **The admin base URL.** Examples use `http://localhost:14000`. In production, use the
  internal admin endpoint behind the proxy. Do not use end-user port 8000.

Every request carries the principal header:

```bash
-H "X-Remote-User: admin@example.com"
```

## Register a third-party OAuth2 service

A third-party service is an external OAuth2 provider, such as GitHub, Google, or an internal
API. Create the service with `POST /api/services`.

The core fields:

- `display_name` — The human-readable name in the admin interface.
- `credential` — The client that the broker uses at the provider:
  - `credential_source` — `stored` or `filesystem`. The default is `stored`.
  - `client_registration` — `static` for an operator client ID or `cimd` for a broker-hosted client identifier URL. This is independent of `token_endpoint_auth_method`.
  - `token_endpoint_auth_method` — Omit it or send `null` for a shared secret. Use `none` for no client authentication or `private_key_jwt` for a signed assertion.
  - `client_id` / `client_secret` — The client of a stored shared-secret service. The broker encrypts the secret and never returns it.
- `issuer_uri` — The provider issuer. It must be an HTTPS URL.
- `discovery.enable_discovery` — When `true`, the broker gets provider endpoints from
  `{issuer_uri}/.well-known/oauth-authorization-server`. When `false`, provide
  `endpoints.token_endpoint` and `endpoints.authorize_endpoint`.
- `scopes` — Provider scopes. Each entry has `{scope_value, description}`. Omit the field or
  use an empty list when the provider has no OAuth2 scopes. The broker then omits `scope`
  from its upstream authorization request.
- `protected_resources` — Optional resource URIs for
  [token exchange](/docs/concepts/delegation-and-consent#using-a-delegation).
- `authorization_params` — Optional static provider parameters for upstream authorization
  requests. For Zalando Platform, use `{ "business_partner_id": "12345" }`. These values
  come from the administrator, not the browser. Omit the field during update to retain it.
  Use `{}` to clear it.

With endpoint discovery enabled:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "GitHub",
    "credential": {
      "client_id": "Iv1.1234567890abcdef",
      "client_secret": "ghp_secretkey1234567890abcdef"
    },
    "issuer_uri": "https://github.com",
    "discovery": { "enable_discovery": true },
    "scopes": [
      { "scope_value": "repo", "description": "Full control of private repositories" },
      { "scope_value": "read:org", "description": "Read organization membership" }
    ],
    "protected_resources": [ "https://api.github.com" ]
  }'
```

For a provider without discovery, set `enable_discovery` to `false` and pass the endpoints:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Corporate SSO",
    "credential": {
      "client_id": "corp-sso-client-123",
      "client_secret": "secret-value-never-exposed"
    },
    "issuer_uri": "https://sso.corp.example.com",
    "discovery": { "enable_discovery": false },
    "endpoints": {
      "token_endpoint": "https://sso.corp.example.com/oauth/token",
      "authorize_endpoint": "https://sso.corp.example.com/oauth/authorize"
    },
    "scopes": [
      { "scope_value": "profile", "description": "Basic user profile" }
    ]
  }'
```

For an IdP that does not accept scopes, omit `scopes` entirely:

```json
{
  "display_name": "Corporate session IdP",
  "credential": {
    "client_id": "corporate-session-client",
    "client_secret": "secret-value-never-exposed"
  },
  "issuer_uri": "https://idp.corp.example.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "token_endpoint": "https://idp.corp.example.com/oauth/token",
    "authorize_endpoint": "https://idp.corp.example.com/oauth/authorize"
  }
}
```

Add this service to a permission set with `"scopes": []`. A mandatory service still requires
a user session. It does not require a scope match.

The response contains a generated service `id` and a `credential` object. The object describes the credential and contains no secret. See [Read the credential of a service](#read-the-credential-of-a-service).

### Increment 2 (issue #264): Select client registration

| Client registration | Token endpoint method | Service mode |
| --- | --- | --- |
| `static` | Absent or `null` | Static confidential service |
| `static` | `none` | Static public service |
| `cimd` | `private_key_jwt` | CIMD confidential service |
| `cimd` | `none` | CIMD public service |

On create and in a credential write, an omitted `client_registration` resolves to `cimd` for `private_key_jwt` and `static` otherwise. The broker never infers CIMD public. **State `"client_registration": "cimd"` in every CIMD public credential.** Otherwise, the request resolves to static and fails because it has no operator `client_id`.

The broker rejects `static` with `private_key_jwt` and `cimd` with an absent or `null` method. It returns HTTP 400 before discovery or provider traffic. An explicit `null`, empty, or unknown `client_registration` also returns HTTP 400. Google services and filesystem credential services cannot use `cimd`; explicit `static` remains valid.

Read and list responses always report the registration. Existing `private_key_jwt` services classify as `cimd`; all other stored services classify as `static`. This classification does not change their client IDs, methods, or sessions.

Record the `id`. Permission sets reference it.

:::note
The broker prevents deletion of a service that a grant references. `DELETE
/api/services/{service-id}` returns **409 `conflict`**. Revoke or migrate dependent grants
before you delete the service.
:::

## Update a service

Two requests change a service. Each one leaves the part that the other owns unchanged.

| Request | Changes | `If-Match` |
| --- | --- | --- |
| `PUT /api/services/{service-id}` | The configuration: names, scopes, endpoints, resources, icon, and metadata | Required only when the body contains `protected_resources` |
| `PUT /api/services/{service-id}/credential` | The credential: source, registration, method, client ID, and secret | Always required |

Both requests change the `ETag` of the service.

### Change the configuration

Read the service, change the fields that you want, and send the result. You do not need the client secret.

```bash
curl --fail-with-body -sS -D headers.txt -o service.json \
  -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}"
ETAG=$(sed -n 's/^[Ee][Tt][Aa][Gg]: *//p' headers.txt | tr -d '\r')

jq '.display_name = "GitHub Production"' service.json |
  curl --fail-with-body -X PUT "http://localhost:14000/api/services/${SERVICE_ID}" \
    -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
    -H "If-Match: ${ETAG}" --data-binary @-
```

The body can contain the `credential` object from the read, or you can remove it. The broker compares the object with the stored credential and never applies it.

Omit `protected_resources` to keep the current set. If you include the field to replace the set, send the current `ETag` in `If-Match`. Omit `issuer_uri` or `oauth2_flavor` to keep the stored value.

For a service that uses [protected-resource discovery](#discover-a-protected-resource-with-hosted-cimd-or-dcr), remove three more members before you send the body:

```bash
jq '.display_name = "Files Production" | del(.endpoints, .discovery.client_method, .authorization_params)' service.json
```

The broker refuses `endpoints` and `discovery.client_method` in this request. If `authorization_params` is absent, the broker keeps the stored parameters. A read always shows `authorization_params.resource`, also when the broker derives it from `discovery.resource_url`. If you send that value back, you pin it, and it no longer follows a change of the resource URL.

The broker refuses these requests and changes nothing:

| Status | Cause |
| --- | --- |
| `400` | The body has `client_secret`, `client_id`, `credential_source`, `client_registration`, or `token_endpoint_auth_method` at the top level, or `credential.client_secret` |
| `409` | The `credential` object differs from the stored credential |
| `409` | The issuer or the token endpoint changes while an operator secret is in use |
| `409` | The canonical ID of a filesystem service changes |
| `409` | The flavor changes to or from `google` |
| `409` | `discovery.resource_url` is removed from a discovery-backed service, or added to a service with a stored operator secret |
| `412` | The service changed after you read it |

A `409` message that names a credential resource tells you to send a credential write. To move a service with a stored secret to protected-resource discovery, register a new service instead.

### Read the credential of a service

Every service response contains a `credential` object. You can also read it alone. The response has the same `ETag` as the service.

```bash
curl --fail-with-body -i -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}/credential"
```

```json
{
  "credential_source": "stored",
  "client_registration": "static",
  "token_endpoint_auth_method": null,
  "client_id": "Iv1.1234567890abcdef",
  "secret_stored": true,
  "managed_by": "operator",
  "changed_at": "2026-12-20T09:30:00Z"
}
```

- `secret_stored` tells you whether the broker stores a secret for this service.
- `managed_by` is `discovery` when protected-resource discovery selected or registered the client. Otherwise it is `operator`.
- `changed_at` is the time of the last credential change. It is `null` when the credential is older than Admin API 5.0.0.
- `client_id` is absent for a filesystem service.

### Rotate a client secret

State the complete credential, not only the member that changes. The broker keeps nothing that you omit, and `credential_source` is required. Use the service UUID in the path. A canonical ID returns `400`.

```bash
curl --fail-with-body -sS -D headers.txt -o /dev/null \
  -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}/credential"
ETAG=$(sed -n 's/^[Ee][Tt][Aa][Gg]: *//p' headers.txt | tr -d '\r')

jq -n '{credential_source: "stored", client_id: env.PROVIDER_CLIENT_ID, client_secret: env.PROVIDER_CLIENT_SECRET}' |
  curl --fail-with-body -X PUT "http://localhost:14000/api/services/${SERVICE_ID}/credential" \
    -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
    -H "If-Match: ${ETAG}" --data-binary @-
```

The response is the new credential object and a new `ETag`. A request without `If-Match` returns `428`. A request with an old `ETag` returns `412`; read the service again before you retry. Existing user sessions continue while the client ID stays the same.

If you registered a service with endpoint discovery while its issuer was unavailable, the service has no endpoints. The next credential write discovers and stores them.

### Move a service to another issuer or token endpoint

The issuer and the token endpoint decide where the broker sends the secret. To change either one, state the secret again and add the new destination:

```json
{
  "credential_source": "stored",
  "client_id": "corp-sso-client-123",
  "client_secret": "secret-value-never-exposed",
  "issuer_uri": "https://sso-new.corp.example.com",
  "endpoints": {
    "token_endpoint": "https://sso-new.corp.example.com/oauth/token",
    "authorize_endpoint": "https://sso-new.corp.example.com/oauth/authorize"
  }
}
```

The broker uses the `endpoints` that you state, also when the service uses endpoint discovery. If you omit `endpoints`, the broker discovers them from the issuer. This fails with `400` when the issuer changes and the service has a `discovery.metadata_url`, because that document describes the previous issuer.

If the service has a `discovery.metadata_url`, correct it with a [configuration write](#change-the-configuration) after the move. Until then, a configuration write that keeps the old URL returns `409`.

If the metadata of the issuer names another token endpoint than the one that you state, set `discovery.enable_discovery` to `false` with a configuration write. Until then, other configuration writes return `409`.

A static public service or a CIMD service has no operator secret. Change its issuer and endpoints with a configuration write.

### Convert a service to or from Google

To convert to Google, send `"credential_source": "stored"`, `"oauth2_flavor": "google"`, and the service account JSON as `client_secret`. The broker takes the client ID and the token endpoint from the JSON.

The broker keeps the current issuer if you do not send `issuer_uri`. The scheme and host of the issuer must equal those of `token_uri` in the JSON. If they differ, also send the new issuer:

```json
{
  "credential_source": "stored",
  "oauth2_flavor": "google",
  "issuer_uri": "https://oauth2.googleapis.com",
  "client_secret": "<service account JSON as a string>"
}
```

To convert from Google, state the target `oauth2_flavor`, the complete target credential, `issuer_uri`, and `endpoints`.

## Migrate administrative consumers to Admin API 5.0.0

Admin API `5.0.0` separates the credential from the update of a service and of a service account. It is a breaking change on the existing routes. There is no compatibility endpoint.

| Admin API 4.x | Admin API 5.0.0 |
| --- | --- |
| `client_secret: "REDACTED"` in a service response | Removed. Read `credential.secret_stored` |
| `client_id`, `credential_source`, `client_registration`, and `token_endpoint_auth_method` in a service response | The same names inside `credential` |
| The credential members at the top level of `POST /api/services` | The same names inside `credential` |
| `PUT /api/services/{service-id}` with `client_secret`, to rotate the secret | `PUT /api/services/{service-id}/credential` |
| `PUT /api/services/{service-id}` without `client_secret`, to keep the secret | `PUT /api/services/{service-id}`. No credential member is necessary |
| `PUT /api/services/{service-id}` that changes the source, registration, or authentication method | `PUT /api/services/{service-id}/credential` |
| `PUT /api/services/{service-id}` that changes the issuer or token endpoint of a service with a secret | `PUT /api/services/{service-id}/credential` with `issuer_uri`, `endpoints`, and the secret |
| `PUT /api/services/{service-id}` that removes `discovery.resource_url` and supplies a client | `PUT /api/services/{service-id}/credential` |
| `PUT /api/services/{service-id}` that renames a filesystem service | `PUT /api/services/{service-id}/credential` with `credential_source: "filesystem"` and `canonical_id` |
| `PUT /api/services/{service-id}` without `oauth2_flavor`, which selected a flavor again | The stored flavor is kept |
| `PUT .../service-accounts/{service-account-id}` with `credential` | `PUT .../service-accounts/{service-account-id}/credential` |

The broker never returns the text `REDACTED`. If you send it as a client secret, the broker answers `400`.

## Register and update a filesystem service

Filesystem mode supports standard and GitHub shared-secret authentication. Static public, CIMD confidential, CIMD public, and Google services retain stored mode.
The operator configures both paths in `third_party_oauth2.credential_files`, keyed by the exact, case-sensitive canonical ID.
See [credential file configuration](/docs/configuration#third-party-oauth2-credential-files) for configuration sources and publication rules.

Create the service without an inline client ID or secret. Do not send them as `null`:

```bash
cat > service-request.json <<'JSON'
{
  "canonical_id": "corporate-api",
  "display_name": "Corporate API",
  "credential": {"credential_source": "filesystem"},
  "issuer_uri": "https://idp.corp.example.com",
  "discovery": {"enable_discovery": false},
  "endpoints": {
    "authorize_endpoint": "https://idp.corp.example.com/oauth/authorize",
    "token_endpoint": "https://idp.corp.example.com/oauth/token"
  },
  "scopes": []
}
JSON
curl --fail-with-body -X POST http://localhost:14000/api/services \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  --data-binary @service-request.json
```

Registration and metadata operations read no files. Missing bindings or files fail only when authentication requires them.
The broker reads the current files for each exchange or refresh attempt. It never uses a stored credential instead.
For the returned UUID in `$SERVICE_ID`, inspect metadata without resolving credentials:

```bash
curl --fail-with-body -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}"
```

A [configuration write](#change-the-configuration) keeps the source. To switch from stored to filesystem, send a credential write. The broker removes the stored client ID and secret in the same step.

```bash
curl --fail-with-body -sS -D headers.txt -o /dev/null \
  -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}/credential"
ETAG=$(sed -n 's/^[Ee][Tt][Aa][Gg]: *//p' headers.txt | tr -d '\r')

curl --fail-with-body -X PUT "http://localhost:14000/api/services/${SERVICE_ID}/credential" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  -H "If-Match: ${ETAG}" \
  -d '{"credential_source": "filesystem"}'
```

The service must have a canonical ID. The canonical ID selects the credential files, so only a credential write can change it. To select another binding, add the new `canonical_id` to this request.

To return to stored, [state a client ID and a secret](#rotate-a-client-secret). The broker imports no value from the files.

A source transition never changes established client identities.
Matching recorded identities can continue. Different or missing identities require a new connection after a transition, including a return to stored.

## Change a service's client ID

Each user session records the client ID that obtained its tokens. When that client ID is no longer current, the session stops working, and the user must reconnect the service.

These changes stop the affected sessions:

- A credential write that changes the client ID that the broker stores for the service. This applies to every service kind. The sessions stop when the write is saved.
- A credential write from filesystem to stored credentials. Sessions whose client ID is not the new stored client ID stop when the write is saved.
- For a filesystem service, a client-ID file that contains a different value when the broker next uses the session.

A credential write from stored to filesystem credentials does not stop sessions when it is saved. The broker compares each session with the client-ID file when it next uses that session. A session whose client ID is in the file continues to work. Other sessions stop.

These changes keep sessions working:

- A secret rotation that keeps the client ID.
- A credential write that sends the same client ID again.
- A configuration write of a service with an operator client.

A revert does not restore a stopped session. If you change the client ID back to its earlier value, the user must still reconnect.

The broker checks a client-ID file only when it uses a session. If the file changes from `client-a` to `client-b` and back to `client-a` before the broker uses a session, that session continues to work. If the broker uses the session while the file contains `client-b`, the session stops. A later change back to `client-a` does not restore it.

The broker does not delete stopped sessions. A stopped session releases no token, and the broker sends no refresh request for it. The user can reconnect in one of these ways:

- On the Sessions page, the service shows **Login required**. Select **Login** to connect the service again.
- An agent that requests a token receives `400 invalid_grant` with an `error_uri`. Open that URL to connect the service again.

The user can also terminate the session and then connect the service again.

## Register a broker-hosted outbound CIMD confidential service

Use `private_key_jwt` when the broker must authenticate to the provider without a shared secret. This is **outbound CIMD client authentication**: the broker acts as the client of the third-party authorization server. It is separate from inbound CIMD client resolution for agents that authenticate to the broker.

Set `server.enduser.public_url` to the stable public HTTPS URL of the broker first.

Do not send `credential.client_id` or `credential.client_secret` in this request. The broker allocates the service ID. It then generates the Client ID Metadata URL.

Before registration, list the broker-global CIMD client-authentication keys:

```bash
curl http://localhost:14000/api/cimd-client-keys \
  -H "X-Remote-User: admin@example.com"
```

If `items` is empty, generate the first ES256 key with the Admin API:

```bash
curl -X POST http://localhost:14000/api/cimd-client-keys \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{"algorithm":"ES256"}'
```

The first key is usable immediately. If keys already exist, inspect `activates_at`
before registration. A later current key can await activation while the previous key
signs assertions. Do not generate another key merely because a key is pending.
See [Manage CIMD client-authentication keys](/docs/guides/operate-oauth2-server-modes#manage-cimd-client-authentication-keys)
for key rotation.

These CIMD keys sign outbound `private_key_jwt` assertions, not broker-issued access
tokens. The separate `third_party_oauth2.jwe_signing_key` seals OAuth state and does
not sign CIMD assertions.

Create the service after the CIMD key is usable:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Corporate SSO with CIMD",
    "credential": {
      "client_registration": "cimd",
      "token_endpoint_auth_method": "private_key_jwt"
    },
    "issuer_uri": "https://sso.corp.example.com",
    "discovery": { "enable_discovery": false },
    "endpoints": {
      "token_endpoint": "https://sso.corp.example.com/oauth/token",
      "authorize_endpoint": "https://sso.corp.example.com/oauth/authorize"
    },
    "scopes": [
      { "scope_value": "profile", "description": "Basic user profile" }
    ]
  }'
```

The `credential` object in the response contains `client_registration: "cimd"`, `token_endpoint_auth_method: "private_key_jwt"`, and a broker-generated `client_id`. Its `secret_stored` is `false`.

The provider retrieves the public metadata document from `client_id`. It retrieves the CIMD public JWK Set from `<client_id>/jwks.json`.

To convert the service, send a [credential write](#rotate-a-client-secret). For a static confidential client, state `client_registration: "static"`, an operator `client_id`, and a non-empty `client_secret`. For a CIMD public client, state `client_registration: "cimd"` and the method `none`, and omit the client ID and secret.

### Increment 2 (issue #264): Register a CIMD public service

Set `server.enduser.public_url` to a stable public HTTPS URL before registration. A CIMD public service needs no CIMD client-authentication key. Do not create one for this service.

Replace the sample issuer and endpoint URLs with the values for your ServiceNow instance before you send this request.
For a ServiceNow-style provider that accepts CIMD but requires `none`, create the service without a client ID or secret:

```bash
curl --fail-with-body -X POST http://localhost:14000/api/services \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  -d '{
    "display_name": "ServiceNow with CIMD",
    "credential": {
      "client_registration": "cimd",
      "token_endpoint_auth_method": "none"
    },
    "issuer_uri": "https://servicenow.example.com",
    "discovery": { "enable_discovery": false },
    "endpoints": {
      "authorize_endpoint": "https://servicenow.example.com/oauth_auth.do",
      "token_endpoint": "https://servicenow.example.com/oauth_token.do"
    },
    "scopes": []
  }'
```

Record the response `id` as `SERVICE_ID`. The `credential` object in the response reports `client_registration: "cimd"`, `token_endpoint_auth_method: "none"`, and a broker-hosted `client_id`. Its `secret_stored` is `false`.

Read the returned `client_id` from the service, then fetch its public document:

```bash
CLIENT_ID=$(curl --fail-with-body -sS -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}" | jq -r '.credential.client_id')
curl -i "${CLIENT_ID}"
curl -i "${CLIENT_ID}/jwks.json"
```

The first response is HTTP 200 with `Content-Type: application/json` and `Cache-Control: public, max-age=300`. Its JSON has exactly `client_id`, `redirect_uris`, `grant_types`, `response_types`, and `token_endpoint_auth_method: "none"`. The sole redirect URI is `<public_url>/api/third-party/<SERVICE_ID>/oauth2/callback`. The grant types are `authorization_code` and `refresh_token`; the response type is `code`. The document has no `jwks_uri` or `token_endpoint_auth_signing_alg`. The JWK request returns the normal JSON 404, even when the broker has CIMD keys for other services.

Add the service to a permission set and connect through the broker's normal user flow. Authorization uses the URL as `client_id` and PKCE S256. Code exchange sends `client_id`, `code`, and `code_verifier` without a secret, assertion, or Authorization header. Refresh sends `client_id` and `refresh_token` without client authentication. The broker stores the encrypted session and replacement tokens. A provider rejection fails closed; the broker does not retry with another method.

CIMD public and CIMD confidential can switch methods with a credential write while retaining the same client identifier URL. A switch to CIMD confidential requires a usable CIMD key. On a static-to-CIMD switch, the broker replaces the operator client ID with its URL. It removes any stored secret only after validation.

On a CIMD-to-static switch, supply an operator `client_id`. Static confidential also requires a non-empty secret. The old hosted document then returns `404`. If the provider rejects old refresh tokens after the identity change, the user reconnects. Providers can cache the previous document for up to 300 seconds.

For example, switch the ServiceNow-style service to CIMD confidential:

```bash
curl --fail-with-body -sS -D headers.txt -o /dev/null \
  -H 'X-Remote-User: admin@example.com' \
  "http://localhost:14000/api/services/${SERVICE_ID}/credential"
ETAG=$(sed -n 's/^[Ee][Tt][Aa][Gg]: *//p' headers.txt | tr -d '\r')

curl --fail-with-body -X PUT "http://localhost:14000/api/services/${SERVICE_ID}/credential" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  -H "If-Match: ${ETAG}" \
  -d '{
    "credential_source": "stored",
    "client_registration": "cimd",
    "token_endpoint_auth_method": "private_key_jwt"
  }'
```

During a rolling upgrade after migration 044, old broker pods fail closed on two writes: creating a `private_key_jwt` service and rewriting a CIMD service to an operator client ID. PostgreSQL rejects those writes. Retry them after all old pods leave service.

CAUTION: Before a database downgrade through migration 044, convert or delete every CIMD public service. The rollback refuses to reinterpret its hosted URL as a static public client ID. If the migration leaves a dirty state, run `migrate force 44` after the conversion or deletion. Then retry the rollback.

## Discover a protected resource with hosted CIMD or DCR

Protected-resource discovery starts at a public HTTPS resource URL. The broker
validates the resource metadata and selects one advertised authorization server.
Then it selects a hosted CIMD identity or registers a client with dynamic client
registration (DCR). This flow differs from direct authorization-server discovery
through `discovery.metadata_url`.

Both hosted CIMD and DCR require a stable public HTTPS `server.enduser.public_url`.
The provider reads the hosted CIMD document and public JWK Set at this URL.
DCR uses the URL to build its registered callback.

If the CIMD key set is empty, follow the key steps in
[Register a broker-hosted outbound CIMD confidential service](#register-a-broker-hosted-outbound-cimd-confidential-service)
before creation.

For either method, set `discovery.enable_discovery` to `true` and supply
`discovery.resource_url`. Omit `discovery.metadata_url`, `endpoints`, and `credential`.
The broker selects the client method. Do not supply manual endpoints or credentials as a
fallback in this request. A supplied `credential` returns HTTP 400 before discovery
traffic. Discovery never selects CIMD public.

### Create a discovery-backed service

If the resource advertises one issuer, omit `issuer_uri`. The broker selects that
issuer. Create the service through the local Admin API:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Example MCP",
    "discovery": {
      "enable_discovery": true,
      "resource_url": "https://mcp.example.com/mcp"
    }
  }'
```

If the broker has a usable CIMD key and the issuer advertises hosted CIMD,
`private_key_jwt`, and ES256, the broker selects CIMD before DCR.
A selected CIMD identity does not fall back to DCR on failure. The response includes
these fields, along with the other service fields:

```json
{
  "id": "6c84fb90-12c4-11e1-840d-7b25c5ee775a",
  "credential": {
    "credential_source": "stored",
    "client_registration": "cimd",
    "token_endpoint_auth_method": "private_key_jwt",
    "client_id": "https://broker.example.com/.well-known/oauth-client/6c84fb90-12c4-11e1-840d-7b25c5ee775a",
    "secret_stored": false,
    "managed_by": "discovery",
    "changed_at": "2026-12-20T09:30:00Z"
  },
  "issuer_uri": "https://auth.example.com/tenant",
  "discovery": {
    "enable_discovery": true,
    "resource_url": "https://mcp.example.com/mcp",
    "client_method": "cimd",
    "authorization_param_resource_strategy": "derived"
  },
  "authorization_params": { "resource": "https://mcp.example.com/mcp" }
}
```

Record the returned `id` for the permission set and status requests.

The broker derives `authorization_params.resource` from the verified resource URL
when you omit an override. It sends this one effective resource on authorization,
code exchange, and refresh.

If the issuer offers DCR but not compatible hosted CIMD, configure the optional
deployment-wide broker name before creation:

```yaml
third_party_oauth2:
  client_name: "Example Platform"
```

The broker sends this value as DCR `client_name`, not the service's `display_name`.
An absent or blank `third_party_oauth2.client_name` stops DCR before registration
with HTTP 400 and `message: client_name_unconfigured`. It does not prevent broker
startup, manual services, or hosted CIMD. The broker keeps any DCR client secret
encrypted and omits it from every Admin API response.

Hosted CIMD documents also carry this value as `client_name`. Authorization servers
that follow the MCP authorization specification require it and reject a CIMD
document without one, so set it before you create CIMD services. With no name set,
the documents omit `client_name`.

If a provider requires a different token audience, set
`authorization_params.resource` explicitly:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Files MCP",
    "discovery": {
      "enable_discovery": true,
      "resource_url": "https://files.example.com/mcp"
    },
    "authorization_params": { "resource": "https://files.example.com/api" }
  }'
```

Use a non-empty absolute URI without a fragment for this override. The response
includes these fields for a confidential DCR selection. `secret_stored` is `true`
because the broker stores the encrypted client secret:

```json
{
  "id": "880e8400-e29b-41d4-a716-446655440003",
  "display_name": "Files MCP",
  "credential": {
    "credential_source": "stored",
    "client_registration": "static",
    "token_endpoint_auth_method": "client_secret_basic",
    "client_id": "dcr-client-123",
    "secret_stored": true,
    "managed_by": "discovery",
    "changed_at": "2026-12-20T09:30:00Z"
  },
  "issuer_uri": "https://login.example.com",
  "discovery": {
    "enable_discovery": true,
    "resource_url": "https://files.example.com/mcp",
    "client_method": "dcr",
    "authorization_param_resource_strategy": "pinned"
  },
  "authorization_params": { "resource": "https://files.example.com/api" }
}
```

The broker prefers confidential DCR to public DCR. It uses the selected
`client_secret_basic` or `client_secret_post` method, or `none` for a public client.
Public DCR uses PKCE S256 without a shared secret. A rejected confidential
registration does not trigger a public retry.
The selected `discovery.client_method` determines registration reporting: hosted CIMD reports `cimd`, and DCR reports `static`.

`discovery.resource_url` identifies the resource for metadata validation.
`authorization_params.resource` is the effective token audience request. The
separate `protected_resources` list controls RFC 8693 token exchange. It does not
set this audience.

Create, read, list, and update responses include `discovery.authorization_param_resource_strategy`.
It is `derived` when the verified URL supplies the audience, or `pinned` when an administrator supplies `authorization_params.resource`.
The value is `pinned` even when the supplied audience equals the verified URL.
These response fragments show derived A, pinned A, and a manual service:

```json
{"discovery":{"resource_url":"https://files.example/mcp","authorization_param_resource_strategy":"derived"},"authorization_params":{"resource":"https://files.example/mcp"}}
```

```json
{"discovery":{"resource_url":"https://files.example/mcp","authorization_param_resource_strategy":"pinned"},"authorization_params":{"resource":"https://files.example/mcp"}}
```

```json
{"discovery":{"enable_discovery":false,"authorization_param_resource_strategy":null},"authorization_params":{}}
```

Manual and direct-`metadata_url` services report `null` for the strategy.
The strategy is response-only. Do not send it in a request or put it in the upstream `authorization_params` map.

### Select one issuer when the resource advertises several

If a resource advertises several issuers, a create request without `issuer_uri`
fails with HTTP 400.

Submit this request to see the validated choices:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Shared MCP",
    "discovery": {
      "enable_discovery": true,
      "resource_url": "https://shared.example.com/mcp"
    }
  }'
```

The authenticated error includes the validated `authorization_servers` list:

```json
{
  "error": "discovery failed",
  "message": "issuer_selection_required",
  "authorization_servers": [
    "https://login-a.example.com",
    "https://login-b.example.com"
  ]
}
```

Select exactly one URL from that list. Retry the create request with that exact `issuer_uri`:

```bash
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Shared MCP",
    "issuer_uri": "https://login-b.example.com",
    "discovery": {
      "enable_discovery": true,
      "resource_url": "https://shared.example.com/mcp"
    }
  }'
```

The broker validates resource metadata again on retry. It contacts only the
selected authorization server. A failed create stores no service, so it has no
discovery-status resource.

### Read status and refresh without replacing a working client

Read the stored discovery status through the authenticated Admin API:

```bash
curl http://localhost:14000/api/services/880e8400-e29b-41d4-a716-446655440003/discovery-status \
  -H "X-Remote-User: admin@example.com"
```

If the request has no operator principal, the broker returns HTTP 401 before it reads the service.

A successful setup returns `ready` with the active resource URL, issuer, client
method, attempt time, and success time. The read does not contact the provider:

```json
{
  "status": "ready",
  "resource_url": "https://files.example.com/mcp",
  "issuer_uri": "https://login.example.com",
  "client_method": "dcr",
  "last_attempt_at": "2026-10-06T10:00:00Z",
  "last_success_at": "2026-10-06T10:00:00Z",
  "failure_reason": null
}
```

Refresh discovery with `PUT /api/services/{service-id}`. Include the current
`display_name` and `discovery.resource_url`. Omit unchanged `authorization_params`
to retain both the parameter map and its derived or pinned source:

```bash
curl -X PUT http://localhost:14000/api/services/880e8400-e29b-41d4-a716-446655440003 \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Files MCP",
    "discovery": {
      "enable_discovery": true,
      "resource_url": "https://files.example.com/mcp"
    }
  }'
```

If no user sessions exist, a derived-audience refresh can update `authorization_params.resource`
from the new verified resource URL. An omitted `authorization_params` retains a pinned
audience instead. On a successful refresh with the same issuer, the broker updates
the endpoints but retains the client identity and exact token authentication method.

For example, a derived service can have both `discovery.resource_url` and
`authorization_params.resource` set to `https://files.example/mcp` (audience A).
To pin A without changing the audience, PUT `authorization_params.resource` with that same URI:

```json
{
  "display_name": "Files MCP",
  "discovery": { "enable_discovery": true, "resource_url": "https://files.example/mcp" },
  "authorization_params": { "resource": "https://files.example/mcp" }
}
```

The service response then reports `pinned` while the effective audience remains A.
To change only the verified resource URL to `https://files.example/new-mcp` (B), omit `authorization_params`:

```json
{
  "display_name": "Files MCP",
  "discovery": { "enable_discovery": true, "resource_url": "https://files.example/new-mcp" }
}
```

The effective audience remains A, and the response still reports `pinned`.
This URL change is allowed with user sessions because the effective audience does not change.
To restore derivation from B, PUT a map without `resource`, such as `"authorization_params": {}`.
That operation changes the effective audience. Terminate every user session for this service first, including expired sessions.

Use this order for an audience change:

1. Read the active service with `GET /api/services/{service-id}`. Record its effective audience and service ETag.
2. Terminate all user sessions for the service, including expired sessions.
3. PUT the new audience. Include `resource` to pin it, or supply a parameter map without `resource` to derive it.
4. Read the active service again. Compare its audience and source strategy with the intended values. Record its new ETag.

If sessions still exist, an audience-changing PUT returns HTTP 409:

```json
{"error":"conflict","message":"resource_change_requires_no_sessions"}
```

The broker checks for sessions before provider discovery and again when the update commits.
An issuer change with sessions returns `issuer_change_requires_no_sessions` first.
If you replace `protected_resources` in the PUT, send the current service ETag in `If-Match`.
The service ETag covers active configuration and owned protected resources.

If the refresh fails, the PUT can return a safe error such as:

```json
{
  "error": "discovery failed",
  "message": "authorization_server_metadata_invalid"
}
```

Read discovery status again with the GET request shown earlier. It can report
`failed` while retaining the last success:

```json
{
  "status": "failed",
  "resource_url": "https://files.example.com/mcp",
  "issuer_uri": "https://login.example.com",
  "client_method": "dcr",
  "last_attempt_at": "2026-10-06T11:00:00Z",
  "last_success_at": "2026-10-06T10:00:00Z",
  "failure_reason": "authorization_server_metadata_invalid"
}
```

When a discovery attempt fails, the PUT changes only the stored attempt time and safe failure reason.
It preserves the active issuer, client identity, credential, endpoints, effective audience,
owned protected resources, sessions, success time, and service ETag. An invalid request before discovery does not write status.
For an audience conflict, discovery status records `failure_reason: resource_change_requires_no_sessions`.
The discovery-status GET has no ETag. A failure-only status write does not change the service version.
A PUT that removes `discovery.resource_url` returns 409 without a discovery-status write.
To convert the service to manual configuration, send a [credential write](#rotate-a-client-secret)
with your own client.
An issuer change needs an explicit `issuer_uri` and no user sessions.
The failure reason is a safe code, not a provider response or secret.

The broker rejects a callback from the old issuer or audience before it exchanges the code.

Read the active service through the authenticated Admin API:

```bash
curl http://localhost:14000/api/services/880e8400-e29b-41d4-a716-446655440003 \
  -H "X-Remote-User: admin@example.com"
```

Compare its `credential.client_id`, endpoints, and `authorization_params.resource` with the
last successful response. Discovery and registration failures return safe codes
in `message`, not remote response bodies.

For a manual service, read the same authenticated status endpoint with its service
ID:

```bash
curl http://localhost:14000/api/services/770e8400-e29b-41d4-a716-446655440002/discovery-status \
  -H "X-Remote-User: admin@example.com"
```

It returns `not_applicable` with null discovery fields:

```json
{
  "status": "not_applicable",
  "resource_url": null,
  "issuer_uri": null,
  "client_method": null,
  "last_attempt_at": null,
  "last_success_at": null,
  "failure_reason": null
}
```

The status reports metadata and registration outcomes, not the audience of an
issued token. A provider can reject the requested `resource` during account
connection. The broker does not retry without it.

Confirm the issued token's suitability with the protected resource before use.

If a discovery create fails, the broker does not create a partial service or
switch to static credentials. A failed refresh keeps the existing discovery-backed
service. It does not convert the service to manual configuration.

For manual setup, follow [Register a third-party OAuth2 service](#register-a-third-party-oauth2-service).
Set `enable_discovery: false` and provide an HTTPS `issuer_uri`, manual endpoints,
and provider credentials. Do not include `discovery.resource_url` in this separate
request.

## Add a service account

A service account is a machine credential that a third-party service issued to software, for
example a JWT that your identity provider signed for one agent. You attach it to an existing
service, the same service that users already hold sessions with, and give it a scope ceiling:
the most the account may ever obtain. A service can hold any number of service accounts.

An agent uses a service account when the account is linked on the agent and the agent's own
grant covers the request (see
[Grant an agent capabilities for its own use](#grant-an-agent-capabilities-for-its-own-use)).
A service account never affects user requests.

The first kind is `jwt_bearer` with the credential format `signed_jwt`: a ready-signed JWT that
the broker stores and later hands out unchanged as an access token. The broker stores the JWT
encrypted and never shows it again. It does not verify the signature, the issuer or the
audience, and it does not contact the issuer. It checks only the form of the token:

- The token is at most 16384 bytes (16 KiB).
- The token is a signed compact JWS (three dot-separated parts) whose payload is a JWT claims
  set. The broker parses it with its JOSE library and refuses what the library refuses.
- The header states an `alg`, and it is not `none`.
- When the token states an `exp`, that time lies in the future. A token without `exp` is
  accepted.

Leading or trailing spaces are not trimmed, and a token with them, or with a line break
anywhere, is refused. The broker verifies no signature, so a token whose signature was cut short
can still be accepted; it then fails at the downstream service. Every refusal names
the failed rule and never repeats the token.

### Register a service account

```bash
curl -X POST http://localhost:14000/api/services/company-platform/service-accounts \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "canonical_id": "platform-triage-bot",
    "kind": "jwt_bearer",
    "scopes": ["read"],
    "credential": { "format": "signed_jwt", "use": "access_token", "jwt": "eyJ..." }
  }'
```

- `canonical_id` is your name for the account. It is unique within the service and follows the
  rules of other canonical IDs: 1–128 letters, digits, `.`, `_` or `-`, and not UUID-shaped.
- `scopes` is the ceiling: a non-empty list of unique scope values. The broker does not compare
  it with the token's own claims.
- `use` is optional and defaults to `access_token`, the only value offered.

The broker answers `201` with a `Location` header, a strong `ETag` (`"1"`) and the account. The
response has no `credential` member. Instead, `credential_summary` lets you recognise the token:
`format`, `use`, the `iss`, `sub`, `kid` and `exp` read from the token (each omitted when the
token does not state it), and a `fingerprint` such as `SHA256:fhbwk8g0…`. The fingerprint changes
whenever the stored token changes; equal tokens have equal fingerprints. These values are for
display and status only.

`narrowing` is `none`: the broker can hand out only what the stored token grants.

### List and read service accounts

```bash
curl http://localhost:14000/api/services/company-platform/service-accounts \
  -H "X-Remote-User: admin@example.com"

curl http://localhost:14000/api/services/company-platform/service-accounts/platform-triage-bot \
  -H "X-Remote-User: admin@example.com"
```

The list is a JSON array ordered by `canonical_id`. A single read returns the same representation
and the account's `ETag`. Address an account by its `id` or its `canonical_id` under its own
service; an account of another service is not found.

### Check whether an account is usable

```bash
curl http://localhost:14000/api/services/company-platform/service-accounts/platform-triage-bot/status \
  -H "X-Remote-User: admin@example.com"
```

```json
{ "status": "ready", "failure_reason": null, "credential_expires_at": "2026-12-31T00:00:00Z" }
```

Like the discovery-status read, the status read has no `ETag`: the status is worked out at the
time of the request. Account representations in create, read, update and list responses do not
include the status; read it here.

From the instant the stored token's `exp` passes, every status read reports
`"status": "failed"` with `"failure_reason": "credential_expired"`. The account stays failed until
you replace the token. The broker does not renew tokens or send reminders, so whoever issues the
token must replace it before it expires. An account whose token states no `exp` stays `ready`.

### Rotate the token

Send the new token to the `credential` resource of the account. Use UUIDs for the service and the account. `If-Match` is required and carries the current `ETag` of the account.

```bash
curl -X PUT "http://localhost:14000/api/services/${SERVICE_ID}/service-accounts/${SERVICE_ACCOUNT_ID}/credential" \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -H 'If-Match: "1"' \
  -d '{ "format": "signed_jwt", "jwt": "eyJ..." }'
```

The response is the new `credential_summary` and a new `ETag`. The account keeps its ID, its name, and its ceiling. The previous token is no longer stored. A `GET` on the same path returns the current summary.

If you send the stored token again while it is still valid, the broker answers `200` with the same `ETag`. Sending an expired stored token fails expiry validation and returns `400`. A request without `If-Match` returns `428`. A request with an old `ETag` returns `412`. A refused token leaves the account unchanged.

### Change the ceiling or rename

Use `PUT` on the account. It never changes the stored token. A request with a `credential` member returns `400`. `scopes` is required and replaces the ceiling. The other members are optional:

- `canonical_id` renames the account. The old name stops working at once and becomes free.
- `kind`, when sent, must be the account's kind. It cannot change.
- `metadata` replaces the account's labels and annotations. When you omit it, they are kept. See
  [Label and annotate admin objects](#label-and-annotate-admin-objects).
- `null` is not accepted for any member.

```bash
curl -X PUT http://localhost:14000/api/services/company-platform/service-accounts/platform-triage-bot \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -H 'If-Match: "2"' \
  -d '{ "scopes": ["read", "write"] }'
```

`If-Match` is optional here. With it, the broker answers `412` and changes nothing when the account
changed since you read it. Without it, the last writer wins. A request that changes nothing
answers `200` with the same `ETag`.

### Remove a service account

```bash
curl -X DELETE http://localhost:14000/api/services/company-platform/service-accounts/platform-triage-bot \
  -H "X-Remote-User: admin@example.com"
```

The broker answers `204` and erases the stored token. `If-Match` is optional and works as for a ceiling change.
Deletion returns `409` while any agent links the account, even without an active self-grant.
Remove that link from every agent first; revoking a self-grant does not remove links.
Renaming the account does not break UUID-based links.

A service that still holds a service account cannot be deleted: `DELETE /api/services/{service-id}`
answers `409` with `cannot delete service: N service account(s) are attached to it`. Remove the
accounts first. The broker never erases a stored token as a side effect of deleting a service.

## Define capability groups

A capability names one thing an agent may do, for example *view calendar events* or *create
calendar events*. It lists the scopes it needs on one or more services. A capability group is
your catalogue of related capabilities, for example everything for Google Calendar. Users never
see groups; they consent to permission sets, which include capabilities.

Create a group with `POST /api/capability-groups`. The fields:

- `name` and `description` — Required.
- `canonical_id` — Optional. A unique, readable identifier of the group that you can use in
  place of its UUID in paths.
- `capabilities` — One or more capabilities, each with:
  - `canonical_id` — Required and unique across all capabilities: 1–128 characters of letters,
    digits, `.`, `_` or `-`, not shaped like a UUID. Gateway policies match tools to this value,
    so choose a stable, descriptive name.
  - `name` and `description` — Required.
  - `read_only` — Required. Your classification of the capability. The broker stores and returns
    it, but does not check it against the scopes and does not act on it.
  - `service_scopes` — One or more `{service_id, scopes[]}` values, each service at most once.
    `service_id` is a service UUID or canonical ID. List the scopes the capability needs on that
    service. Use an empty list only when the service defines no scopes.

```bash
curl -X POST http://localhost:14000/api/capability-groups \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "canonical_id": "google-calendar",
    "name": "Google Calendar",
    "description": "Calendar access for assistants",
    "capabilities": [
      {
        "canonical_id": "google-calendar-view",
        "name": "View calendar events",
        "description": "Read events on your calendars",
        "read_only": true,
        "service_scopes": [
          { "service_id": "google-workspace",
            "scopes": [ "https://www.googleapis.com/auth/calendar.readonly" ] }
        ]
      },
      {
        "canonical_id": "google-calendar-edit",
        "name": "Create and change calendar events",
        "description": "Create, update and delete events on your calendars",
        "read_only": false,
        "service_scopes": [
          { "service_id": "google-workspace",
            "scopes": [ "https://www.googleapis.com/auth/calendar.events" ] }
        ]
      }
    ]
  }'
```

The response returns the group with an `id` for the group and for each capability.

To change a group, send the whole group with `PUT /api/capability-groups/{capability-group-id}`:

- Keep a capability by sending its `id`. You can change its name, description, `read_only` flag
  and scopes, but not its canonical ID or the set of services it needs: renaming it or adding or
  removing a service returns **400**. Policies match capabilities by canonical ID, so a rename
  would silently change what existing grants allow. To use another canonical ID or other
  services, create a new capability and move permission sets to it.
- Add a capability by sending it without an `id`.
- Remove a capability by leaving it out. This returns **409 `conflict`** while a permission set
  includes it or an active grant holds it.

`DELETE /api/capability-groups/{capability-group-id}` follows the same **409** rule for every
capability of the group.

A group and each of its capabilities can carry labels and annotations in `metadata`. A group
`PUT` replaces all of them: send a capability's `metadata` again to keep it. See
[Label and annotate admin objects](#label-and-annotate-admin-objects).

## Define permission sets

A permission set is a business-readable bundle of capabilities. Users consent to the set, not to
raw provider scope strings. Create a permission set with `POST /api/permission-sets`.

The fields:

- `name` — A unique, human-readable name with at most 255 characters.
- `description` — The access in words that users understand.
- `capabilities` — One or more `{capability_id, requirement_type}` values, each capability at
  most once. `capability_id` is a capability UUID or canonical ID. `requirement_type` is
  `mandatory` or `optional`. A set can include capabilities of several groups and services.

```bash
curl -X POST http://localhost:14000/api/permission-sets \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Google Calendar",
    "canonical_id": "google-calendar",
    "description": "View your calendar and add events",
    "capabilities": [
      { "capability_id": "google-calendar-view", "requirement_type": "mandatory" },
      { "capability_id": "google-calendar-edit", "requirement_type": "optional" }
    ]
  }'
```

The response contains the permission-set `id` (a UUID), `created_at`, and `updated_at`. Each
`capabilities` entry also carries the capability's `canonical_id`. An agent references the set's
`id` or canonical ID. On each service, the set's scopes are the union of its capabilities'
scopes. A change to `capabilities` applies to token exchanges for grants that reference the
set. Each broker replica caches permission sets, so any replica, including the one that served the
update, can use the previous entries for up to 60 seconds. Tokens that ExtProc has already cached
keep the previous scopes until their cache window ends.

`PUT /api/permission-sets/{permission-set-id}` returns **409 `conflict`** when the change would
make an agent that declares the set invalid:

- it removes a capability that the agent's entry lists;
- it makes mandatory a capability that the agent's entry marks optional;
- it leaves one of the agent's service requirements without a capability that needs the service;
- it leaves a set that the agent declares as mandatory without a capability that the user can
  grant the agent.

When an agent has service requirements, the user can grant it only capabilities whose services
are all among those requirements. Only those capabilities count in the checks above. Agent writes
apply the same checks and return **400** instead.

You can remove a capability that only grants hold. Those grants then stop working, and the user
is sent to the consent page to consent again.

You can make a capability mandatory when no agent's entry marks it optional. An agent whose entry
lists no capabilities then requires it. A user whose grant lacks it keeps token exchange with
the capabilities the grant holds. If the agent's service requirements exclude a service that
the capability needs, consent could not grant the capability, and authorization continues
without it. Otherwise the user's next authorization goes to the consent page. Consent then
requires the capability's services if the user grants the permission set that holds it. The
user can instead deselect that set when it is optional, as long as another permission set stays
granted.

## Migrate administrative consumers to Admin API 4.0.0

Admin API `4.0.0` replaces Admin API `3.3.0` on the existing routes, without a compatibility
endpoint. The end-user consent screen and grant requests do not change.

Update administrative consumers:

1. Create capability groups with `/api/capability-groups` before the permission sets that use
   them.
2. Send `capabilities` in permission-set requests; a request without it returns **400**. Read
   `capabilities` in responses. Responses still carry `service_scopes`, derived from the
   capabilities, but it is deprecated and read-only: the broker ignores it in requests.
3. Optionally send `capabilities` in an agent's permission-set entry to narrow or tighten it
   (see [Register an agent](#register-an-agent)). Responses echo the list only when one is
   stored.
4. Expect **409** when a permission-set update would make a declaring agent invalid, and when a
   capability that a set includes or an active grant holds would be removed.

The upgrade converts every permission set into a capability group of the same name. The group
takes the set's canonical ID unless a capability group you created already uses it. Each former
service scope becomes one capability with the same scopes and requirement type, `read_only:
false`, and a canonical ID of the form `<set>-<service>` built from the canonical IDs, or UUIDs, of
the set and service, or `cap-` followed by a hash when that is not a valid, unique canonical ID.
Existing grants keep exactly the access they had. Agents need no change.
The generated canonical IDs are permanent, because policies match capabilities by canonical ID.
To describe behaviors rather than services, create new capabilities with the canonical IDs you
want and move your permission sets to them. A grant that still holds a capability its set no
longer includes is denied until its user consents again.

Before you upgrade, follow the [capability-model upgrade runbook](../operations/capability-model-upgrade.md).
It covers the grants to revoke first, how to avoid errors from broker pods of the previous
version during the rollout, and rollback.

A gateway that uses grant context receives the new `granted_capabilities` permit member (see
[capability-based policy](/docs/guides/token-exchange-gateway#capability-based-policy)). The
runbook also gives the order in which to upgrade the broker and ExtProc.

## Register an agent

An agent is the AI agent that requests delegated access. Create one with `POST /api/agents`.

Before you upgrade to Admin API 3.0.0, follow the
[external-ID uniqueness runbook](../operations/agent-external-id-uniqueness.md).

The fields:

- `display_name` and `description` — Required values for the consent interface.
- `permission_sets` — At least one `{permission_set_id, requirement_type}` value is
  required. Mandatory sets stop authorization until a user grants them. Optional sets let
  an agent continue without the access. See
  [delegation and consent](/docs/concepts/delegation-and-consent#mandatory-vs-optional-requirements).
  An entry may also list `capabilities`, `{capability_id, requirement_type}` values, to use only
  some of the set's capabilities or to make an optional one mandatory for this agent. Omit the
  list to use every capability of the set as the set defines it; an empty list or `null` returns
  **400**. Every listed capability must be in the set, at most once, and an entry may not mark
  optional a capability the set marks mandatory; both return **400**.
- `service_account_links` — Optional map of service UUID to service-account UUID. Each account
  must belong to that service. Links choose accounts, not capabilities; there is no automatic
  choice, even when a service holds just one account. See
  [Grant an agent capabilities for its own use](#grant-an-agent-capabilities-for-its-own-use).
- `client_id` — Optional. Use it only for an agent that uses an upstream OAuth2 client ID.
  Omit it for agents identified in another way.
- `external_id` — Optional external governance identifier, such as a URN. In Admin API 3.0.0 a set value must be non-empty and unique across agents by exact, case-sensitive equality. Any number of agents may omit it or store null. Empty strings return `400 validation failed`; a value held by another agent returns `409 conflict`.
- `redirect_uris` — Optional. Register HTTPS, loopback HTTP (`localhost`, `127.0.0.1`, or `[::1]`), or native-app private-use callbacks such as `com.example.app:/oauth2redirect/example-provider` and `github-app://oauth/callback`. The broker stores accepted entries unchanged and in order. Private-use entries must be canonical, lowercase, unencoded, and free of fragments.
- `governance_url`, `user_documentation_url`, and `agent_interface_url` — Optional URLs for
  the consent interface.

```bash
curl -X POST http://localhost:14000/api/agents \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "Research Assistant",
    "external_id": "urn:example:ai-registry:agent:7f3a9c",
    "description": "AI assistant that reads repositories and datasets on your behalf",
    "governance_url": "https://example.com/agents/research-assistant/governance",
    "user_documentation_url": "https://example.com/docs/research-assistant",
    "permission_sets": [
      {
        "permission_set_id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
        "requirement_type": "mandatory"
      }
    ]
  }'
```

The response contains an agent with a system-generated `id` (a UUID). This `id` is the
agent canonical identifier. Use it as `client_id` on the broker `/oauth2/authorize`
endpoint. Do not use the optional upstream `client_id` field. The broker does not generate
an upstream `client_id`.

### Find agents by external ID

Filter the admin agent list by an external governance ID:

```bash
curl 'http://localhost:14000/api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c' \
  -H 'X-Remote-User: admin@example.com'
```

In Admin API 3.0.0 the response remains an array, containing zero or one agent. Set external IDs are unique.
The filter matches the complete value exactly and respects case. It does not search agent UUIDs or canonical IDs.
Percent-encode reserved characters such as `&`, `+`, and `;` in the value. An unencoded semicolon is invalid.
If `external_id` is empty, repeated, undecodable, or longer than 255 Unicode code points, the broker returns `400` with `error: invalid external_id`.
Omit the parameter to list every agent. Filtered responses also accept `Prefer: reference-id=canonical` for nested references.

### Reconcile one registry entry without a preliminary lookup

Admin API 3.0.0 adds `PUT /api/agents?external_id={value}`. Supply one selector with 1–255
Unicode code points, valid UTF-8, no NUL, and correct percent encoding. It selects only by external
ID, never UUID, canonical ID or client ID. Missing, empty, repeated, malformed, or unencoded
semicolon selectors return `400 invalid external_id` and change nothing.

Use the existing `AgentCreateRequest`, with required display name, description and nonempty valid
permission declarations. This example requires an existing permission set with canonical ID
`github-read` (or replace it with its UUID). The first call creates an Agent with `201`, a UUID
`id` and relative `Location: /api/agents/{uuid}`. Identical completed replays return `200` with the
same representation and timestamps; changing the definition updates the same UUID with `200`.

```bash
curl -i -X PUT 'http://localhost:14000/api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c' \
  -H 'X-Remote-User: admin@example.com' \
  -H 'Content-Type: application/json' \
  -H 'Prefer: reference-id=canonical' \
  -d '{
    "canonical_id": "research-assistant",
    "display_name": "Research Assistant",
    "description": "Helps with academic research",
    "permission_sets": [{"permission_set_id":"github-read","requirement_type":"mandatory"}],
    "client_uris": ["https://agent.example.com/z-client.json","https://agent.example.com/a-client.json"]
  }'
```

The response uses `github-read` for the nested reference and includes
`Preference-Applied: reference-id=canonical` and `Vary: Prefer`. The Agent identity and `Location`
remain UUID-addressed. Without the preference, nested references use UUIDs.

All Admin Agent responses (POST, both PUT forms, single GET and list/filter GET) present
`client_uris` in ascending Go string byte order. Thus this request returns `a-client.json` before
`z-client.json`; changing only their input order is a no-op. URI spelling, stored order, other
collections, and empty-field omission do not change.

All Admin Agent timestamps retain whole-second UTC RFC 3339 presentation. Reconcile creation
sets both stored timestamps to the same current instant. A real update preserves `created_at`
and sets `updated_at` to the current time, as existing write operations do. Two changes within
one second may both display `2026-10-30T09:00:00Z`; the changed definition, not the timestamp,
shows the update. Its identical replay and next GET preserve the full changed representation
without another write. The timestamp is not an ETag or concurrent-write ordering guarantee.

Collection PUT's replacement policy is not a general patch:

| Body field | Omitted on update | Explicit null | Supplied value |
| --- | --- | --- | --- |
| `client_id` | Preserve | `400 validation failed` | Replace under existing conflict rules |
| `canonical_id` | Preserve | Clear | Replace |
| `external_id` | Take selector | `400 invalid external_id` | Must equal selector |
| Three metadata URLs | Clear | Clear | Replace |
| `service_requirements`, `redirect_uris`, `allowed_scopes`, `client_uris` | Empty | Empty | Replace whole collection |
| `service_account_links` | Clear all links | Clear all links | Replace whole map; `{}` clears |
| `display_name`, `description`, `permission_sets` | Reject | Reject | Replace; references must be valid |
| `metadata` | Empty | `400 validation failed` | Replace both maps |
| `metadata.labels`, `metadata.annotations` | Empty | Empty | Replace that map |

For example, sending only the three required fields preserves existing client/canonical IDs but
clears metadata and optional collections; replaying it is then unchanged. Adding
`"canonical_id": null` clears the canonical ID. Sending `"client_id": null` instead rejects the
whole request; to clear a client ID use the existing ID-addressed PUT. An omitted external ID takes
the selector, but a different, empty or null body external ID returns `400 invalid external_id`.

Canonical-ID, configuration-dependent client-ID and client-URI conflicts return `409 conflict` on
both branches. Invalid definitions/references return `400 validation failed`. Failures leave
Agents and relationships unchanged. Actual updates never reassign grants. Identical concurrent
first calls yield one creation and the remaining existing-Agent responses. Different concurrent
definitions remain last-writer-wins; no bulk sync, delete-by-external-ID, or `If-Match` is added.

### Migrate agent consumers to Admin API 3.0.0

This approved breaking contract replaces released Admin API 2.1.0 on the existing routes, without
a compatibility endpoint. It does not change the end-user or ExtProc APIs or client-ID sharing
configuration. Update consumers to accept 400/409 uniqueness errors, zero-or-one filtered arrays,
byte-sorted client URIs. Timestamps retain whole-second presentation; do not assume each PUT
advances the displayed `updated_at`.

Migration 047 blocks the release if legacy duplicates or empty IDs remain. Use the
[runbook](../operations/agent-external-id-uniqueness.md) to inventory **every** affected UUID/value,
pause writers, assign distinct IDs or deliberately clear them through complete ID-addressed
PUTs, inspect dirty metadata, retry, and verify rollback/reapply. UUIDs, grants and all relationships
are preserved; neither migration nor broker chooses survivors or deletes data.

### Allow a native-app callback for a CIMD agent

Register the exact callback on the Agent before the CIMD client uses it:

```bash
curl -X POST http://localhost:14000/api/agents \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "GitHub Copilot",
    "description": "GitHub Copilot Desktop",
    "client_uris": ["https://github.com/copilot/desktop/client-metadata.json"],
    "redirect_uris": ["github-app://oauth/callback"],
    "permission_sets": [{
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "mandatory"
    }]
  }'
```

The fetched CIMD document must also list `github-app://oauth/callback`. Without the Agent entry, the broker rejects the whole document, including its web callbacks. The broker matches private-use callbacks character for character in both lists. Register the lowercase, unencoded URI shown in the document. Web callbacks for a CIMD client come from the document, not the Agent list.

## Grant an agent capabilities for its own use

Admin API **4.2.0** adds one self-grant per agent on the admin server. An administrator
selects capabilities and, separately, links service accounts on the agent definition.
Since End-User API **3.1.0**, these choices decide an agent's own token exchange: when the
agent calls with its own token, the broker hands out the linked account's stored JWT for the
resources its grant covers. Agents never obtain human approval. This resource is not Self-Agent
Issuance (local impersonation), which continues independently and consumes no grant. Human consent and the end-user API are unchanged, even for a human
whose principal text equals the agent UUID.

### Choose accounts with a complete agent definition

Use the stable **agent UUID** for routing. Link keys and values must be service and account
UUIDs, never canonical names; `Prefer: reference-id=canonical` does not change the link map.
Agent POST, ID-addressed PUT and External ID reconciliation all accept it.

**Every agent PUT is a full replacement, not a link patch.** Omitted or `null`
`service_account_links` clears every link, just like `{}`. Repeat every link you intend to keep,
along with the complete desired agent definition, including metadata and optional collections.
Update registry-sync clients to preserve the member before setting links they should retain.
Agent PUT has no `If-Match` protection; coordinate definition writers to avoid lost updates.

For this example, first create a Platform service with scopes `read` and `write`, a
`jwt_bearer` account with ceiling `[read, write]`, and two capabilities needing those scopes:
Read and Write. Define a Reader set with mandatory Read and an Operator set with optional
Write. Use the creation instructions above, with these names/scopes instead of the Google
examples. Record the **returned UUIDs**, replacing the sample values below. The account must
belong to Platform. Run the following in one Bash shell with `curl` and `jq` installed:

```bash
set -euo pipefail
ADMIN=http://localhost:14000
SERVICE_ID=880e8400-e29b-41d4-a716-446655440010
ACCOUNT_ID=990e8400-e29b-41d4-a716-446655440020
READER_SET_ID=770e8400-e29b-41d4-a716-446655440001
OPERATOR_SET_ID=770e8400-e29b-41d4-a716-446655440002
WRITE_CAPABILITY_ID=660e8400-e29b-41d4-a716-446655440002

jq -n --arg reader "$READER_SET_ID" --arg operator "$OPERATOR_SET_ID" '{
  canonical_id: "triage-bot",
  display_name: "Triage Bot",
  description: "Reads Platform data and optionally writes triage updates",
  permission_sets: [
    {permission_set_id: $reader, requirement_type: "mandatory"},
    {permission_set_id: $operator, requirement_type: "optional"}
  ],
  service_requirements: [], redirect_uris: [], allowed_scopes: [], client_uris: [],
  metadata: {}, service_account_links: {}
}' > agent-definition.json
curl --fail-with-body -sS -X POST "$ADMIN/api/agents" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  --data-binary @agent-definition.json > agent-created.json
AGENT_ID=$(jq -er '.id' agent-created.json)

jq --arg service "$SERVICE_ID" --arg account "$ACCOUNT_ID" \
  '.service_account_links[$service] = $account' agent-definition.json > agent-linked.json
curl --fail-with-body -sS -X PUT "$ADMIN/api/agents/$AGENT_ID" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  --data-binary @agent-linked.json
```

Creation returns `201`; the replacement returns `200` and echoes the link map. Keep
`agent-linked.json` as this new agent's complete desired definition. For an existing agent,
use its own complete definition instead; do not overwrite it with this minimal example or
copy a GET response's read-only fields into a request. Preserve all unrelated fields and links
when changing one account. Invalid/mismatched UUID links return `400` without a partial update.

### Save explicit optional selections

The broker adds all mandatory agent sets and all mandatory effective capabilities within each
granted set. Optional sets stay ungranted unless named. Within a selected set, omitted or empty
`granted_capability_ids` selects only mandatory capabilities, not all optional capabilities.
Every resulting set must be nonempty: if a mandatory set contains only optional capabilities,
explicitly select at least one, or the whole write returns `400` naming that set. The same rule
applies to an explicitly selected optional set. Undeclared sets, ineligible capabilities and
duplicate references also return `400` without changing the saved grant.

Select optional Operator/Write explicitly; Reader/Read is added automatically in this fixture:

```bash
jq -n --arg set "$OPERATOR_SET_ID" --arg cap "$WRITE_CAPABILITY_ID" '{
  granted_permission_sets: [{permission_set_id: $set, granted_capability_ids: [$cap]}]
}' > grant-request.json
curl --fail-with-body -sS -D grant-created.headers -o grant-created.json \
  -X PUT "$ADMIN/api/agents/$AGENT_ID/self-grant" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  --data-binary @grant-request.json
```

The first PUT returns `201`, a UUID-addressed `Location` and a strong `ETag`.
The body contains Reader/Read and Operator/Write as explicit saved UUID selections. Writes
accept UUID or canonical set/capability references, but responses always use saved UUIDs in
stored order. Later declaration expansion never adds capabilities to the saved grant.

`valid_until` is optional and, when provided, must be a future RFC 3339 timestamp.
Omission or `null` means indefinite and clears an earlier expiry on replacement. No-expiry
reads omit the field. Expired grants remain readable with their saved selection and expiry,
but an expired body cannot be resubmitted unchanged: choose a future expiry or remove it.

### Read, replace and revoke with the returned ETag

```bash
curl --fail-with-body -sS -D grant-read.headers -o grant-saved.json \
  -H 'X-Remote-User: admin@example.com' \
  "$ADMIN/api/agents/$AGENT_ID/self-grant"
ETAG=$(awk 'tolower($1) == "etag:" {sub(/^[^:]*:[ \t]*/, ""); sub(/\r$/, ""); print}' grant-read.headers)
test -n "$ETAG"
curl --fail-with-body -sS -D grant-replaced.headers -o grant-replaced.json \
  -X PUT "$ADMIN/api/agents/$AGENT_ID/self-grant" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  -H "If-Match: $ETAG" --data-binary @grant-saved.json
cmp grant-saved.json grant-replaced.json
REPLACED_ETAG=$(awk 'tolower($1) == "etag:" {sub(/^[^:]*:[ \t]*/, ""); sub(/\r$/, ""); print}' grant-replaced.headers)
test "$ETAG" = "$REPLACED_ETAG"
```

GET and replacement return `200`. While the definitions, links and ceilings still validate,
this read-to-write no-op keeps the same bytes and ETag, even after declaration or capability
ordering changes. Canonical-name renames do not change either. This resource ignores
`Prefer: reference-id=canonical`, returning neither `Preference-Applied` nor preference-related
`Vary`. Preserve the full opaque ETag, including quotes; never parse or construct it.

`If-Match` is optional for PUT and DELETE. Stale validators return `412` with no mutation;
weak or malformed validators return `400`. Supply one validator, not a list or `*`.
A valid precondition cannot override invalid input.
Without a precondition the last writer wins; contention can still return `412`, requiring a
fresh read and validation. Delete/recreate always changes the ETag, even for an identical body:
the old validator cannot replace or delete the new incarnation. Unknown agents and absent
grants return `404` on read/delete.

After the no-op above, revoke using the current validator:

```bash
curl --fail-with-body -sS -X DELETE "$ADMIN/api/agents/$AGENT_ID/self-grant" \
  -H 'X-Remote-User: admin@example.com' -H "If-Match: $ETAG"
```

Deletion returns `204`. It leaves account links, service accounts and all human grants,
sessions, refresh tokens and approvals untouched. To unlink Platform, remove only its entry
from this agent's complete desired definition and resubmit it:

```bash
jq --arg service "$SERVICE_ID" 'del(.service_account_links[$service])' \
  agent-linked.json > agent-unlinked.json
curl --fail-with-body -sS -X PUT "$ADMIN/api/agents/$AGENT_ID" \
  -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' \
  --data-binary @agent-unlinked.json
```

Account deletion remains `409` until every agent's link is removed, independently of grants.

### Understand the limits of write-time feedback

A mandatory capability within a granted set requires links for all of its services. An optional
granted capability may use an unlinked service; a mandatory Agent ServiceRequirement alone
does not require a link. For every linked service, the raw union of granted capability scopes
must fit the account ceiling, even if the agent's required scopes are narrower. `jwt_bearer`
uses literal scope containment: `drive` does not include `drive.readonly`, and colon-containing
scopes have no hierarchy. An unsupported linked account kind rejects the whole write with
`400` naming the service, even for an unused or scope-less service.

These are **advisory checks at write time**, not runtime authorization or permanent validity.
Valid declaration/link changes, link removal, ceiling tightening and permitted capability-scope
changes remain possible even when they make a saved grant stale. Reads retain saved choices;
rewrites revalidate them. No credential is decrypted or returned by self-grant/link management.

### What is enforced on every request

When an agent exchanges its own token, the broker checks the current state on every request,
never the result of an earlier write:

1. The grant exists and has not expired.
2. The grant still fits the agent's declaration; a declaration change that removes a granted
   set or capability makes it stale.
3. The grant covers the requested resource and its scopes.
4. The agent links an account at the resource's service.
5. The account is `ready`, of kind `jwt_bearer`, and its ceiling contains the requested scopes.

A failed check returns `403 access_denied` without a consent link, and the broker names the
reason (see [agent-subject denials](/docs/reference/token-exchange#agent-subject-denials)). The
AuthZEN delegation check applies steps 1–5 without decrypting the account, so it can permit an
agent whose stored JWT has expired; the exchange then refuses. A `signed_jwt` account cannot be
narrowed: the agent receives the stored JWT with every scope it carries. The broker does not read
those scopes; it treats the ceiling as what the token carries, so keep the ceiling in line with
the credential. The exchange audit record lists the ceiling's scopes beyond the request as
`excess_scopes`. Use the gateway's tool policy for the finer line.

The broker caches the token it obtained for an agent at a service and reuses it only for the
same account, credential version and scopes. Replacing the credential, linking another account
or changing the grant takes effect on the next exchange. A
[session sweep](../operations/session-sweep.md) removes cached tokens whose grant is missing or
expired or whose link changed, and reports them as `service_account_sessions_removed`.

A database rollback through migration **061 loses saved account choices**. Re-establish links
explicitly after re-upgrade; the broker never reconstructs them or chooses a default account.

## Label and annotate admin objects

Agents, services, permission sets, and service accounts have an optional `metadata` member since
Admin API 3.1.0. Capability groups and their capabilities have it since Admin API 4.1.0. Use
labels to categorize an object, for example by deployment or owning team. Use annotations for
notes that tools and people read, for example the GitOps revision that produced the object.

```bash
curl -X PUT 'http://localhost:14000/api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3Areview-bot' \
  -H 'X-Remote-User: admin@example.com' \
  -H 'Content-Type: application/json' \
  -d '{
    "display_name": "Review Bot",
    "description": "Reviews pull requests",
    "permission_sets": [{"permission_set_id":"github-read","requirement_type":"mandatory"}],
    "metadata": {
      "labels": {"deployment": "local", "team.example.com/owner": "platform"},
      "annotations": {"gitops.example.com/revision": "4f2c9e1"}
    }
  }'
```

Responses return `metadata` with its keys in ascending byte order. They omit an empty `labels` or
`annotations` map, and they omit `metadata` when both maps are empty.

### Rules

The broker checks keys and values exactly as you send them. It never trims, lowercases, or
otherwise changes them, so `Exposure` and `exposure` are two different keys. As in Kubernetes,
an annotation key may use uppercase letters in its prefix, such as `Example.com/owner`; the
broker stores it exactly as sent. A label key's prefix must be lowercase.

| Item | Rule |
| --- | --- |
| Key (labels and annotations) | `[prefix/]name`. The optional prefix is a lowercase DNS subdomain of at most 253 characters. The name has 1–63 letters, digits, `-`, `_`, or `.`, and starts and ends with a letter or digit |
| Reserved keys | A prefix of `agenticidentitybroker.dev`, or one that ends with `.agenticidentitybroker.dev`, is reserved for the broker. `example.agenticidentitybroker.dev.evil.com` is not reserved |
| Label value | Empty, or 1–63 characters with the same rules as a key name |
| Label count | At most 64 per object |
| Annotation value | Any text, including whitespace and line breaks, without the NUL character |
| Annotation size | All annotation keys and values of one object together use at most 65,536 bytes of UTF-8 |

`"metadata": null` is rejected. Send `{}` to clear metadata. A `null` `labels` or `annotations`
member means that map is empty, which is what Go clients send for an empty map. A `null` value
inside a map, a key repeated in one map, an unknown member inside `metadata`, a misspelled member
such as `Metadata`, and invalid UTF-8 are rejected.

Every rejection returns `400` with `error: validation failed` and a fixed message that names the
map and the rule, for example `metadata.labels contains a reserved key`. The message never repeats
your key or value. A rejected request changes nothing, even when it also carries other valid
changes.

### Writes per object

| Request `metadata` | Agent writes | Permission set and capability group writes | Service and service account create | Service and service account update |
| --- | --- | --- | --- | --- |
| Omitted | Cleared | Cleared | Empty | Kept |
| `{}` | Cleared | Cleared | Empty | Cleared |
| Sent | Both maps replaced; a missing map is empty | Same | Stored | Both maps replaced |
| `"metadata": null` | `400` | `400` | `400` | `400` |

In a capability group request, the group column applies to the group's own `metadata` and to the
`metadata` of each capability. A capability's rejection message starts with its position, for
example `capabilities[1]: metadata.labels contains an invalid key`.

The broker never merges keys: a sent `metadata` replaces both maps. A collection `PUT` that sends
the same labels and annotations in another key order is a no-op. It writes nothing and keeps
`updated_at`. A changed label or annotation is an update. A service or service account update
that changes metadata also changes its `ETag`. A service account update that sends the stored
metadata again, in any key order, and changes nothing else keeps the `ETag`. A metadata change
leaves a service account's stored token untouched.

```bash
curl -X PUT http://localhost:14000/api/services/company-platform/service-accounts/platform-triage-bot \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -H 'If-Match: "3"' \
  -d '{
    "scopes": ["read", "write"],
    "metadata": { "labels": { "environment": "staging" } }
  }'
```

The service account status read does not include `metadata`.

Agent `PUT` requests accept bodies up to 1 MiB, so they can carry the largest allowed annotations
and the largest allowed icon. Service account requests and capability group requests have separate
limits of 512 KiB each. In a capability group the limit covers the group and all its capabilities;
split a group whose metadata does not fit.

### What metadata does not do

Only the admin API writes labels and annotations. Local token-claims
configuration can explicitly map Agent labels into issued JWT claims using
`agent.labels`, including in local-mode impersonation. Admin Agent writers
therefore influence those configured claims. See [Agent labels in local token
claims](/docs/configuration#agent-labels-in-local-token-claims). Annotations and
other resources' labels, including capability group and capability labels, remain outside token
claims and policy input; metadata does not change
consent, rule authorization, or tool approvals. End-user resource responses and
screens do not expose the metadata maps, and permission-set capability entries do not carry
capability metadata. The broker does not add metadata to
logs, traces, or metrics. Do not put secrets in metadata: every admin API caller
can read it, and configured label-derived claims reach token recipients.

## Issue broker client credentials

In `local` or `hybrid` [server mode](/docs/guides/operate-oauth2-server-modes), the broker
issues agent credentials for the token endpoint. Generate one credential set for each agent
with `POST /api/agents/{agent-id}/client-credentials`. Use the agent UUID in the path.

```bash
curl -X POST http://localhost:14000/api/agents/550e8400-e29b-41d4-a716-446655440000/client-credentials \
  -H "Content-Type: application/json" \
  -H "X-Remote-User: admin@example.com"
```

The response returns:

```json
{
  "client_id": "550e8400-e29b-41d4-a716-446655440000",
  "client_secret": "brk_sec_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
  "created_at": "2025-12-19T10:30:00Z"
}
```

The response has this structure:

- `client_id` equals the agent UUID. Each agent has one credential set.
- `client_secret` starts with `brk_sec_`. The response shows it only once. Store it securely.
  You cannot read it again. `GET …/client-credentials` returns metadata only.
- A repeated `POST` rotates the credential. It returns `200`, a new secret, and
  `previous_invalidated_at`. Tokens from the previous secret remain valid until expiry.

## Provider-specific configuration hints

### Google

Google requires two `authorization_params` to support token refresh:

```json
"authorization_params": {
  "access_type": "offline",
  "prompt": "consent"
}
```

- **`access_type: offline`** — This parameter makes Google issue a refresh token with the
  access token. Without it, Google returns only a short-lived access token. The broker
  cannot refresh the session after that token expires.
- **`prompt: consent`** — This parameter shows the consent interface for every
  authorization. Google issues a refresh token only for the first consent grant for one
  user-client pair. If a user previously authorized the OAuth2 client, Google does not
  include a refresh token in later responses. `prompt: consent` requests a new refresh
  token.

If either parameter is absent, the broker stores no refresh token. After the access token expires, token exchange returns `invalid_grant`.
Its `error_uri` starts third-party OAuth for the resolved service, for example:
`https://broker.example.com/api/third-party/550e8400-e29b-41d4-a716-446655440000/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub`.
The broker uses its configured public URL and encodes the `/sessions/<identifier>` return URI, using the service's current canonical ID or its UUID when absent. The provider callback returns the user to that service page ([20261106-141214-service-session-recovery-return](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/adrs/20261106-141214-service-session-recovery-return.md)).

:::tip
After you add or change `authorization_params`, existing sessions do not change. A user
whose session has no refresh token must authenticate again to use the new parameters.
:::

## Related

- **[/api/admin](/api/admin)** — the full admin OpenAPI reference: every field, response
  schema, and error code.
- **[Delegation and consent](/docs/concepts/delegation-and-consent)** — how the objects you
  create here become grants and sessions.
- **[Operate OAuth2 server modes](/docs/guides/operate-oauth2-server-modes)** — when an agent
  needs broker client credentials, and how proxy, local, and hybrid modes differ.
