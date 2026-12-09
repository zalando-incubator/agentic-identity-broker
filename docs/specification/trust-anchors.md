---
title: "Trust anchors"
description: Living specification of how a platform operator supplies the public keys that the broker trusts, from a URL, inline, or a file, and what happens when those keys change or are wrong. Every example on this page is checked against tests.
---

# Trust anchors

The broker accepts a signed token only when it can verify the signature with a public key that
the operator told it to trust. A **trust anchor** is one such authority together with its keys.
This page describes where a trust anchor's keys come from, how they change while the broker runs,
and what the broker does when the key configuration is wrong. The flows that use the keys are
described on other pages.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

A platform operator runs the broker and an **agent gateway** in front of the agents. The gateway
authenticates to the broker with a ClientAssertion: a JWT that it signs with a private key that it
holds locally. Its current key has the identifier `agentgateway-2026-10`. No web server publishes
the matching public key.

The broker already knows one agent, the *Research Assistant*, and the provider *GitHub*. The user
`user@example.com` has granted the agent access to GitHub and has a GitHub session.

The broker has a trust anchor in three places:

| Trust anchor | Configuration path | Verifies |
|---|---|---|
| Token-exchange client assertion | `token_exchange.client_assertion` | The gateway's ClientAssertion in token exchange and on machine-facing approval requests |
| Impersonation trusted issuer | `oauth2_authorization_server.impersonation.rules[].trusted_issuers[]` | The signed credentials of an impersonation request |
| JWT pre-authentication | `server.enduser.authentication.jwt` and `server.admin.authentication.jwt` | The identity JWT that a proxy or service mesh puts on each request |

Each trust anchor has one **Key Set Source**: `remote` (a `jwks_uri`, or a location that the
broker discovers from the issuer), `inline` (`jwks`), or `file` (`jwks_file`).

## Keys written into the configuration

The operator has the gateway's public key and nothing else. The operator writes it into the
broker configuration as a JWK Set. This is the `inline` Key Set Source.

```yaml
# Configuration, not a checked exchange.
token_exchange:
  client_assertion:
    issuer_uri: "https://gateway.example.com"
    jwks: |
      {"keys":[{"kty":"EC","crv":"P-256","kid":"agentgateway-2026-10","alg":"ES256","use":"sig","x":"<base64url x>","y":"<base64url y>"}]}
```

The broker starts and verifies a ClientAssertion
[without sending any request](assert:trust-anchors.inline.no-outbound-request "facts.issuer_requests == 0") to the issuer's
host. `example:trust-anchors.inline.no-outbound-request` The issuer does not have to publish
metadata or keys.

The operator can also give the key set in the environment variable
`IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS`. The broker takes a JSON document of
several lines from it without any change. `example:trust-anchors.inline.environment-variable`

A token exchange whose ClientAssertion the gateway signed with that key succeeds: `example:trust-anchors.inline.accept`

```http example="trust-anchors.inline.accept"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 200 OK
Cache-Control: no-store

{
  "access_token": "github-token-xyz",
  "token_type": "Bearer",
  "principal": "user@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "…": "…"
}
```

The same request with a ClientAssertion that another key signed [gives no token](assert:trust-anchors.inline.reject-unknown-key "!('access_token' in response.body)"). The other key
has the identifier `rogue-2026-10`, and the inline set does not contain it: `example:trust-anchors.inline.reject-unknown-key`

```http example="trust-anchors.inline.reject-unknown-key"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 401 Unauthorized
Cache-Control: no-store

{
  "error": "invalid_client",
  "error_description": "client authentication failed"
}
```

The same trust anchor authenticates the gateway when it creates a tool approval with the header
`X-Client-Assertion`. An assertion signed by the inline key is accepted there too. `example:trust-anchors.inline.approval-authentication`

### The inline keys serve this trust anchor only

In hybrid mode the operator can leave out `issuer_uri` and give only the inline key set. The
broker then expects the upstream issuer in the ClientAssertion, and it keeps two sets of keys
apart: `example:trust-anchors.inline.upstream-issuer`

- A ClientAssertion signed by the gateway's inline key is accepted.
- A ClientAssertion signed by the upstream issuer's own key is refused with [`invalid_client`](assert:trust-anchors.inline.upstream-issuer "response.body.error where response.status == 401").
- A subject token signed by the gateway's key is refused and
  [gives no token](assert:trust-anchors.inline.upstream-issuer "!('access_token' in response.body) where last"). Subject tokens still verify against
  the upstream issuer's keys.

### The source does not change the decision

Only the origin of the public keys differs between the sources. The acceptance suite sends the
same ClientAssertion to three brokers: one with a `jwks_uri`, one with `jwks`, and one with
`jwks_file`. A valid assertion gets
[`200`](assert:trust-anchors.source.parity "response.status where request.path == '/oauth2/token' && 'access_token' in response.body") OK
from all three, and a wrongly signed one gets the same
[`401`](assert:trust-anchors.source.parity "response.status where request.path == '/oauth2/token' && 'error' in response.body") Unauthorized
with [`invalid_client`](assert:trust-anchors.source.parity "response.body.error where request.path == '/oauth2/token' && 'error' in response.body") from all three. `example:trust-anchors.source.parity`

### Keys from a URL

A `remote` trust anchor does not need a `jwks_uri`. With only an `issuer_uri`, the broker finds
the key location in the metadata that the issuer publishes, and accepts a ClientAssertion that
the issuer's key signed. `example:trust-anchors.remote.discovery` A client-assertion trust anchor
that declares no source and no issuer uses the keys of the upstream issuer. In hybrid mode, a
ClientAssertion that the upstream issuer's key signed is then accepted. `example:trust-anchors.remote.upstream-keys`

The broker refreshes a remote key set in the background. When the refreshes fail, the key set
becomes `degraded`, and a later successful refresh makes it `healthy` again. `example:trust-anchors.remote.refresh-recovers` While it is in that state, the
broker gets no keys from it. `example:trust-anchors.remote.refresh-expired`

## Keys in a file

An inline key set is fixed until the broker restarts. An operator who rotates the gateway's key
keeps the JWK Set in a file instead, for example a file that the cluster mounts from a Secret.
This is the `file` Key Set Source. The broker reads key-set files from one place only, the
**Trust Directory**.

```yaml
# Configuration, not a checked exchange.
security:
  trust_material_dir: "/etc/agentic-identity-broker/trust"

token_exchange:
  client_assertion:
    issuer_uri: "https://gateway.example.com"
    jwks_file: "/etc/agentic-identity-broker/trust/agentgateway-jwks.json"
    jwks_min_refresh: "15m"
    jwks_max_refresh: "1h"
```

The broker starts, accepts a ClientAssertion signed by a key in the file, and refuses one signed
by a key that the file does not contain. `example:trust-anchors.file.verify` A Kubernetes volume
does not hold the file itself. It holds a relative symbolic link through `..data` to a directory
with a timestamp in its name. The broker follows that chain of links. `example:trust-anchors.file.kubernetes-layout`

### A replaced file takes effect without a restart

The gateway moves to a new key, `agentgateway-2027-01`. The operator updates the Secret, and the
cluster swaps the link to a new directory. The broker re-reads the file on its own. Soon after,
an assertion signed by the new key is accepted, and an assertion signed by the old key gets
[`401`](assert:trust-anchors.file.rotation "response.status where last") Unauthorized,
because the new file no longer lists the old key. The broker logs
[`trust anchor key set changed`](assert:trust-anchors.file.rotation "facts.changed_records[0].msg"). `example:trust-anchors.file.rotation`

`jwks_min_refresh` sets how often the broker re-reads the file. The scenario uses 200
milliseconds so that the change is visible within three seconds.

Without these settings, the broker re-reads a key-set file of the client-assertion trust anchor
or of a trusted issuer every
[15 minutes](assert:trust-anchors.file.default-refresh-bounds "facts.client_assertion_defaults.Min == 900000000000 && facts.impersonation_defaults.Min == 900000000000"),
and uses the last valid set for at most
[one hour](assert:trust-anchors.file.default-refresh-bounds "facts.client_assertion_defaults.Max == 3600000000000 && facts.impersonation_defaults.Max == 3600000000000").
With a longer `jwks_min_refresh`, the default maximum is
[three times that value](assert:trust-anchors.file.default-refresh-bounds "facts.two_hour_minimum_bounds.Max == 3.0 * facts.two_hour_minimum_bounds.Min") and at least one hour.
An explicit `jwks_max_refresh` applies when it is not below the minimum. JWT pre-authentication has no such
settings: its bounds are fixed at
[5 and 15 minutes](assert:trust-anchors.file.default-refresh-bounds "facts.jwt_preauth_bounds.Min == 300000000000 && facts.jwt_preauth_bounds.Max == 900000000000"). `example:trust-anchors.file.default-refresh-bounds`

### A bad file does not replace a good one

Suppose a deployment writes a truncated document into the file. The next re-read fails. The
broker keeps the last valid key set, so the gateway's token exchange still succeeds. It reports
the problem in the `components` of `GET /health` on the end-user server: `example:trust-anchors.file.failed-re-read`

```http example="trust-anchors.file.failed-re-read"
GET /health HTTP/1.1

HTTP/1.1 200 OK

{
  "status": "healthy",
  "components": {
    "trust_anchor_key_files": "degraded",
    "upstream_jwks": "healthy"
  },
  "…": "…"
}
```

The HTTP status and the top-level `status` do not change. An operator who wants an alert must
watch `components`.

The broker also logs
[`trust anchor key set re-read failed`](assert:trust-anchors.file.failed-re-read "facts.re_read_failures[0].msg").
The record names the trust anchor
([`token_exchange.client_assertion`](assert:trust-anchors.file.failed-re-read "facts.re_read_failures[0].trust_anchor")),
the source ([`file`](assert:trust-anchors.file.failed-re-read "facts.re_read_failures[0].key_source")),
the kind of error ([`not_a_jwk_set`](assert:trust-anchors.file.failed-re-read "facts.re_read_failures[0].error_kind")),
the time of the last successful read, and the time at which verification will stop. It does not
contain the file's contents.

The broker does not trust an old key set for ever. `jwks_max_refresh` is the longest time that
it uses the last valid set after the last successful read. The scenario sets two seconds. After
that, the trust anchor fails closed. The broker can no longer verify the gateway, so it answers
with a server error, not with a token:

```http example="trust-anchors.file.failed-re-read"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 500 Internal Server Error
Cache-Control: no-store

{
  "error": "server_error",
  "error_description": "internal server error during token exchange"
}
```

The broker logs
[`trust anchor key set expired`](assert:trust-anchors.file.failed-re-read "facts.expired_records[0].msg")
[once](assert:trust-anchors.file.failed-re-read "facts.expired_records.size() == 1"),
and health stays [`degraded`](assert:trust-anchors.file.failed-re-read "facts.health_after_expiry").
When the operator puts a valid file back, the next re-read applies it. The broker logs
[`trust anchor key set recovered`](assert:trust-anchors.file.failed-re-read "facts.recovered_records[0].msg"),
the gateway's exchange
[succeeds again](assert:trust-anchors.file.failed-re-read "response.status == 200 where last"), and `trust_anchor_key_files` returns to `healthy`.

### The Trust Directory is a hard boundary

A file path in the configuration could otherwise make the broker read any file that its process
can read, such as a credential. The broker therefore refuses to start in each of these cases:

- `jwks_file` is set and `security.trust_material_dir` is not. The error is
  [`token_exchange.client_assertion: jwks_file requires security.trust_material_dir to be set`](assert:trust-anchors.trust-directory.required "facts.startup_error"). `example:trust-anchors.trust-directory.required`
- The path leaves the Trust Directory through `..` segments, or through a relative symbolic link
  that points outside. The error names the path and the Trust Directory, for example
  [`jwks_file "…" is outside security.trust_material_dir "…"`](assert:trust-anchors.trust-directory.escape "facts.relative_link_error.startsWith('token_exchange.client_assertion: jwks_file ') && facts.relative_link_error.contains(' is outside security.trust_material_dir ')"). `example:trust-anchors.trust-directory.escape`
- The path is an absolute symbolic link, even when its target lies inside the Trust Directory.
  The broker follows relative links only. `example:trust-anchors.trust-directory.escape`
- The path does not exist
  ([`jwks_file "…" does not exist`](assert:trust-anchors.file.missing-path "facts.missing_file_error.startsWith('token_exchange.client_assertion: jwks_file ') && facts.missing_file_error.endsWith(' does not exist')")),
  or it is a directory
  ([`jwks_file "…" is not a regular file`](assert:trust-anchors.file.missing-path "facts.directory_error.startsWith('token_exchange.client_assertion: jwks_file ') && facts.directory_error.endsWith(' is not a regular file')")). `example:trust-anchors.file.missing-path`
- The path is relative. The error is
  [`jwks_file "trust/a.json" must be an absolute path`](assert:trust-anchors.trust-directory.relative-path "facts.relative_path_error.replace('token_exchange.client_assertion: ', '')"). `example:trust-anchors.trust-directory.relative-path`
- `security.trust_material_dir` is relative or is `/`. A Trust Directory of `/` would allow
  every file again. The error says that the setting must be an
  [`absolute path to an existing directory other than /`](assert:trust-anchors.trust-directory.relative-path "facts.relative_trust_directory_error.endsWith(' must be an absolute path to an existing directory other than /')"). `example:trust-anchors.trust-directory.root`

The broker does not open a path outside the Trust Directory to find out what it is. When
`jwks_file` names a named pipe outside the Trust Directory, startup fails with the same
["is outside" error](assert:trust-anchors.trust-directory.outside-not-opened "facts.startup_error.contains('is outside security.trust_material_dir')")
and does not wait for a writer on the pipe. `example:trust-anchors.trust-directory.outside-not-opened`

## A wrong key configuration stops startup

A key set is a trust decision. The broker does not start with a trust anchor that is ambiguous
or only partly valid. Every error starts with the configuration path of the trust anchor, so the
operator knows which setting to correct.

**One source for each trust anchor.** There is no order of precedence between the sources. A
trust anchor that sets `jwks_uri` and `jwks` together stops startup with
[`token_exchange.client_assertion: only one of jwks_uri, jwks, jwks_file may be set (found: jwks_uri, jwks)`](assert:trust-anchors.startup.one-source "facts.startup_error"). `example:trust-anchors.startup.one-source`

**A valid Local Key Set.** A **Local Key Set** is the JWK Set from an inline or file source. The
broker checks it before it serves any request. Each of these documents stops startup:

| The document | Error after `token_exchange.client_assertion.jwks: ` | Proof |
|---|---|---|
| Is one JWK, not a JWK Set | [`key set is not a valid JWK Set document`](assert:trust-anchors.startup.malformed-key-set "facts.bare_jwk_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.malformed-key-set` |
| Has no keys | [`key set contains no keys`](assert:trust-anchors.startup.malformed-key-set "facts.no_keys_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.malformed-key-set` |
| Is larger than 1 MiB | [`key set exceeds 1048576 bytes`](assert:trust-anchors.startup.malformed-key-set "facts.oversized_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.malformed-key-set` |
| Has a key with no `kid` or an empty `kid` | [`key at index 0 requires a non-empty kid`](assert:trust-anchors.startup.malformed-key-set "facts.missing_kid_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.malformed-key-set` |
| Uses one `kid` for two keys | [`key identifier "dup-1" appears more than once`](assert:trust-anchors.startup.duplicate-kid "facts.startup_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.duplicate-kid` |
| Contains a private key | [`key set contains private key material; only public keys are allowed`](assert:trust-anchors.startup.private-key "facts.startup_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.private-key` |
| Contains a symmetric key | [`key set contains a symmetric key; only public asymmetric keys are allowed`](assert:trust-anchors.startup.symmetric-key "facts.symmetric_key_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.symmetric-key` |
| Declares `HS256` as a key's `alg` | [`key "agentgateway-2026-10" declares an algorithm outside the approved asymmetric set`](assert:trust-anchors.startup.symmetric-key "facts.algorithm_error.replace('token_exchange.client_assertion.jwks: ', '')") | `example:trust-anchors.startup.symmetric-key` |

The same rules apply to a file. Its errors start with the path of the `jwks_file` setting.

An operator who pastes a private key by mistake must not find that key in an error message or
a log. Neither the error nor the logs contain any coordinate, modulus, or private value of the
rejected key. `example:trust-anchors.startup.private-key`

**No refresh bounds on an inline key set.** `jwks_min_refresh` or `jwks_max_refresh` next to
`jwks` stops startup, because an inline key set never refreshes. `example:trust-anchors.startup.inline-refresh-bounds`

**Never the broker's own issuer.** A client-assertion `issuer_uri` that equals the broker's own
issuer stops startup with
[`must be an external identity provider, not the broker's own issuer`](assert:trust-anchors.startup.own-issuer "facts.inline_source_error.contains('must be an external identity provider, not the broker\x27s own issuer')").
An inline or file key set
[does not lift that rule](assert:trust-anchors.startup.own-issuer "facts.file_source_error.contains('must be an external identity provider, not the broker\x27s own issuer')"). `example:trust-anchors.startup.own-issuer`

When the key set is valid, the broker logs
[`trust anchor key set loaded`](assert:trust-anchors.startup.loaded-log "facts.loaded_records[0].msg")
[once](assert:trust-anchors.startup.loaded-log "facts.loaded_records.size() == 1") for the trust anchor,
with the source ([`inline`](assert:trust-anchors.startup.loaded-log "facts.loaded_records[0].key_source")),
the number of keys, and the key identifiers. The log does not
contain the JWK Set or any key material. `example:trust-anchors.startup.loaded-log`

## The same sources for the other trust anchors

### Impersonation trusted issuers

An impersonation rule names the issuers that it trusts. Each trusted issuer is a trust anchor of
its own and takes `jwks` or `jwks_file` in the same way:

```yaml
# Configuration, not a checked exchange.
oauth2_authorization_server:
  impersonation:
    rules:
      - name: "agentgateway"
        trusted_issuers:
          - issuer_uri: "https://gateway.example.com"
            jwks_file: "/etc/agentic-identity-broker/trust/agentgateway-jwks.json"
            allowed_algorithms: ["ES256"]
            signs_roles: ["client_assertion", "actor"]
```

With an inline key set, the broker starts
[without contacting the issuer](assert:trust-anchors.impersonation.inline "facts.issuer_requests == 0")
and issues an impersonation token for credentials that the gateway's key signed. `example:trust-anchors.impersonation.inline`
With a key-set file, the result is the same. `example:trust-anchors.impersonation.file`

`allowed_algorithms` limits the signature algorithms of one trusted issuer. Suppose the key set
holds an ES256 key and an RS256 key, and the issuer allows only `ES256`. A credential signed with
the ES256 key gets a token. A credential signed with the RS256 key gets none, although its key is
in the set. `example:trust-anchors.impersonation.allowed-algorithms`

Two rules can trust the same issuer identifier with different inline keys. Each rule then
verifies only against its own keys. A credential signed with the key of rule B is accepted when
rule B authorizes the request. It is refused when only rule A would authorize the request,
because rule A does not hold that key. `example:trust-anchors.impersonation.per-rule-keys`

### JWT pre-authentication

A service mesh in front of the broker puts a signed identity JWT on each request. The operator
gives the mesh's public keys to the end-user server:

```yaml
# Configuration, not a checked exchange.
server:
  enduser:
    authentication:
      jwt:
        verification: jwks
        jwks_file: "/etc/agentic-identity-broker/trust/mesh-jwks.json"
```

A request whose JWT the mesh signed for the subject
[`user@example.com`](assert:trust-anchors.jwt.local-key-set "response.body.data.principal where response.status == 200") is authenticated as that
Principal. This holds for an inline key set and for a key-set file. `example:trust-anchors.jwt.local-key-set`

```http example="trust-anchors.jwt.local-key-set"
GET /api/me HTTP/1.1

HTTP/1.1 200 OK

{
  "data": {
    "principal": "user@example.com",
    "displayName": "user@example.com"
  }
}
```

The JWT travels in the `Authorization` header, which the evidence does not record. A JWT that an
unknown key signed is refused:

```http example="trust-anchors.jwt.local-key-set"
GET /api/me HTTP/1.1

HTTP/1.1 401 Unauthorized

{
  "error": "invalid JWT signature"
}
```

The admin server is a separate trust anchor with its own key set. When the admin server trusts
the key of an operator proxy and the end-user server trusts the mesh, an admin request with a JWT
from the operator proxy succeeds, and an admin request with a JWT from the mesh does not. `example:trust-anchors.jwt.per-server`

`verification: none` means that the broker does not check signatures. A key set next to it would
give a false sense of safety, so `jwks` or `jwks_file` with `verification: none` stops startup:
[`server.enduser.authentication.jwt: verification 'none' and jwks are mutually exclusive`](assert:trust-anchors.jwt.verification-none "facts.inline_source_error"). `example:trust-anchors.jwt.verification-none`

The opposite mistake stops startup too. `verification: jwks` with no `jwks_uri`, `jwks`, or
`jwks_file` has no keys to verify with. The error starts with
[`server.enduser.authentication.jwt: failed to create JWT authenticator`](assert:trust-anchors.jwt.no-key-source "facts.startup_error.startsWith('server.enduser.authentication.jwt: failed to create JWT authenticator')"). `example:trust-anchors.jwt.no-key-source`

## Not yet on this page

- A symbolic link that is retargeted to a file outside the Trust Directory after startup, and a
  file that the broker has no permission to read. No test changes a link under a running broker
  or removes the permission of a real file.
- The key sets of JWT pre-authentication and of impersonation trusted issuers from a URL, and
  the effect of a failed remote refresh on `GET /health` and on a token request. The remote
  refresh is proven only on the key-set component, below the acceptance level.
- The Helm chart can mount a Secret or ConfigMap into the Trust Directory. That is a deployment
  topic.
- Token exchange, impersonation, and end-user authentication themselves are described on their
  own pages.

## Sources

The behavior on this page was decided in `specs/052-inline-jwks-trust-anchors/spec.md` and
`adrs/040-trust-anchor-local-key-sets.md`. The places that use a trust anchor come from
`specs/013-token-exchange/spec.md`, `specs/016-jwt-preauth/spec.md`,
`specs/037-oauth2-user-impersonation/spec.md`, and
`adrs/029-token-exchange-client-assertion-trust-anchor.md`. The
settings are documented in `docs/configuration.md` and
`examples/config/trust-anchor-local-jwks.yaml`. The health component is part of
`api/enduser/openapi.yaml`. The scenarios are in `tests/e2e/trust_anchor_inline_jwks_test.go`,
`tests/e2e/trust_anchor_key_files_test.go`, `tests/e2e/trust_anchor_key_source_parity_test.go`,
`tests/e2e/impersonation_local_jwks_test.go`, and `tests/e2e/jwt_preauth_local_jwks_test.go`.
The remote source uses scenarios of `tests/e2e/local_token_exchange_e2e_test.go` and
`tests/e2e/hybrid_token_exchange_e2e_test.go`. The tests below the acceptance level are in
`internal/domain/trustanchor/source_test.go`, `internal/config/`, and
`internal/adapters/jwks/adapter_test.go`.
