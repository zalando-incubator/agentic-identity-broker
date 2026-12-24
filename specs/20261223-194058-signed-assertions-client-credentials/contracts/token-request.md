# Contract: Token requests to a provider

**Scope**: The outbound requests the broker sends to a provider's token endpoint for a service account, and how it reads the answer (FR-016 to FR-023, FR-027, SR-003, SR-007, SR-008). The provider in the E2E tests is a mock that verifies this contract.

A token request is made only inside an agent-subject exchange that passed every request-time check, and only when no reusable session exists. The delegation check makes none.

## 1. Common rules

| Rule | Value |
|---|---|
| Method and body | `POST`, `Content-Type: application/x-www-form-urlencoded`, `Accept: application/json` |
| Attempts | One. No retry, no backoff |
| Redirects | Not followed. A `3xx` answer is "provider response invalid" |
| Time bound | The broker's upstream timeout (`oauth2_authorization_server.proxy.upstream_timeout`; 30 s in local mode) |
| Transport | The broker's existing outbound settings: environment proxy, system trust, certificate verification. A `client_credentials` account on a discovery-backed service uses the guarded discovery client, and its token endpoint must be a public HTTPS URL; otherwise nothing is sent (`configuration`) |
| `scope` | The effective scopes of the request, sorted, unique, joined by one space. Absent when there are none. Never the ceiling |
| Destination | Only the token endpoint stored with the credential, or the token endpoint of the account's service. The latter passes the URL rule of [admin-api.md](admin-api.md) § 2 before every request; otherwise nothing is sent (`configuration`) |
| Service parameters | `client_credentials` only: the service's `authorization_params`, as the code exchange and the refresh send them, without the reserved names (such as `grant_type`, `scope` and `client_id`) and without `client_assertion` and `client_assertion_type`. A discovery-backed service sends exactly one effective `resource`; when it is missing or duplicated, nothing is sent (`configuration`) |

## 2. Requests per format

### `private_key` (RFC 7523 §2.1)

```http
POST <credential.token_endpoint>
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer
&assertion=<signed assertion>
&scope=<effective scopes>
```

Assertion: header `alg` (the key's algorithm), `typ: JWT`, `kid` = `key_id`. Claims: `iss`, `sub`, `aud` from the credential, `aud` as one string; `iat`; `exp = iat + 300`; `jti` (random UUID). No `scope` claim, no `nbf`.

### `google_service_account_json`

```http
POST <token_uri of the JSON>
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer
&assertion=<signed assertion>
```

Assertion: header `alg: RS256`, `typ: JWT`, `kid` = `private_key_id`. Claims: `iss` = `client_email`; `aud` = `token_uri`, as one string; `scope` = the effective scopes (absent when there are none); `iat`; `exp = iat + 300`; `jti`. No `sub`. No `scope` request parameter.

### `client_secret` (RFC 6749 §4.4)

```http
POST <token endpoint of the service>
Authorization: Basic <base64(urlencode(client_id) ":" urlencode(client_secret))>
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&scope=<effective scopes>
&<service parameters, § 1>
```

With `client_secret_post`: no `Authorization` header; `client_id` and `client_secret` are form parameters.

### `private_key_jwt`

```http
POST <token endpoint of the service>
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&scope=<effective scopes>
&client_id=<client_id>
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&client_assertion=<signed client assertion>
&<service parameters, § 1>
```

Client assertion: header `alg` (the key's algorithm), `typ: JWT`, `kid` = `key_id`. Claims: `iss` = `sub` = `client_id`; `aud` = one-element array with the service's token endpoint exactly as configured; `iat`; `exp = iat + 300`; `jti`. No secret and no `Authorization` header.

### `signed_jwt`

No request. The stored JWT is handed out as in Step 3.

## 3. Reading the answer

| Answer | Result |
|---|---|
| `2xx`, body at most 1 MiB, a JSON object with a non-empty `access_token` and `token_type` equal to `Bearer` (any case) | Success |
| Success with `expires_in` (number or numeric string) greater than zero | Expiry = request time + `expires_in` |
| Success without `expires_in` | No expiry: handed out without `expires_in`, never stored or reused by the broker |
| Success with `expires_in` of zero or less | Provider response invalid |
| Success with `scope` | Carried scopes = the stated scopes. A requested scope that is missing: provider response invalid. Additional scopes: success, listed as `excess_scopes` in the exchange's audit record |
| Success without `scope` | Carried scopes = the requested scopes |
| `refresh_token`, `id_token` and any other member | Dropped, never stored |
| `2xx` with a body that is too large, not JSON, without `access_token`, or with another `token_type` | Provider response invalid |
| `3xx` | Provider response invalid |
| `429`, `5xx`, no connection, timeout, or a connection that fails while the error body is read | Provider unavailable |
| `4xx` with `error` `invalid_client` or `unauthorized_client` | Provider rejected the client |
| Any other `4xx`, also with a body that is not JSON, states no `error` or exceeds 64 KiB | Provider rejected the request; no error code is recorded when none could be read |

From an error answer the broker keeps the HTTP status and the `error` code when it is one of `invalid_request`, `invalid_client`, `invalid_grant`, `unauthorized_client`, `unsupported_grant_type`, `invalid_scope`, `invalid_target`; any other code is recorded as `unknown`. `error_description`, `error_uri` and the body are never stored, logged or returned.

## 4. What the caller of the exchange sees

- **Success**: the Step 3 response, unchanged in shape: `access_token`, `token_type: Bearer`, `issued_token_type`, `expires_in` when the expiry is known, `granted_permission_sets`, `agent_id`, `subject_category: agent`.
- **Failure**: `500` with `{"error": "server_error", "error_description": "internal server error during token exchange"}` and `Cache-Control: no-store`. No token, no consent link, no denial code. Nothing is cached and an earlier token is not handed out in its place.

## 5. Secrets

The assertion, the client assertion, the client secret, the private key, the Google JSON and the provider's access token appear in no log record, span, metric, error message or audit record. An assertion is used for one request and is never stored or reused.
