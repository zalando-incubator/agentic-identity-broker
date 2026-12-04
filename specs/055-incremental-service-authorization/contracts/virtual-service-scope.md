# Contract: Virtual Service Scope

**Status**: Proposed. Approval items API-CONSENT, API-LOCAL-SCOPES, API-PROXY-REFRESH-VALIDATION,
DEC-001, DEC-005, ADR-SCOPES, and ADR-SCOPES-REV1 (see
[plan.md](../plan.md#approval-items)).

## Grammar

```text
virtual-service-scope = public-url "/sessions/" identifier
public-url            = server.enduser.public_url with trailing "/" removed (configuration only)
identifier            = uuid-lower / canonical-id
uuid-lower            = 8HEXLOWER "-" 4HEXLOWER "-" 4HEXLOWER "-" 4HEXLOWER "-" 12HEXLOWER
canonical-id          = 1*128( ALPHA / DIGIT / "." / "_" / "-" )   ; never UUID-shaped
```

Classification of one space-delimited scope token `s`:

| Condition | Kind | Result at authorization and refresh |
|---|---|---|
| `s` does not start with the exact string `<public-url>/sessions/` | Ordinary | Existing ordinary-scope rules apply (`allowed_scopes`, reserved refresh scopes). The value never selects a broker service. |
| `s` has the prefix, and the remainder is `uuid-lower` or `canonical-id` | Virtual | It resolves to a service (see Resolution). |
| `s` has the prefix, but the remainder is empty or contains `/`, `?`, `#`, `%`, or uppercase hex in a UUID shape | Malformed | `invalid_scope` |

Examples with `public_url: https://broker.example.com`:

| Token | Kind |
|---|---|
| `https://broker.example.com/sessions/github` | Virtual (canonical) |
| `https://broker.example.com/sessions/880e8400-e29b-41d4-a716-446655440010` | Virtual (UUID) |
| `https://broker.example.com/sessions/880E8400-E29B-41D4-A716-446655440010` | Malformed |
| `https://broker.example.com/sessions/github/` | Malformed |
| `https://broker.example.com/sessions/` | Malformed |
| `https://other.example.com/sessions/github` | Ordinary |
| `https://BROKER.example.com/sessions/github` | Ordinary |
| `repo` | Ordinary |

## Resolution

1. A UUID identifier is looked up by primary key. A canonical identifier is looked up by its
   **current** canonical ID. No historical aliases are kept (DEC-001).
2. The service must be eligible for the agent:
   - when the agent declares `service_requirements`, the service must appear in them;
   - otherwise, one of the agent's declared permission sets must cover the service.
3. An unknown or ineligible service returns `invalid_scope`. A repository failure returns
   `server_error`. Proxy refresh applies the grammar and steps 1–3 before forwarding, with no
   upstream call on failure ([End-User API §4](./enduser-api.md#4-post-oauth2token-proxy-refresh_token-dec-002-api-proxy-refresh-validation)).
4. Duplicate tokens for the same service form one Requested Service Set entry.
5. When the authorization continuation carries a Service-Scope Binding, the resolved UUID must
   equal the bound UUID. This applies independently at grant submission and protected authorize
   re-entry after Save. The post-Save URL carries the same JWE as `session_token`; the authorize
   endpoint uses its sealed original request/bindings, not fresh unbound browser data. A mismatch
   returns `invalid_scope` before code issuance or proxy redirect (FR-019). Bindings are not
   persisted: code exchange does not re-resolve granted scopes, and a refresh resolves the virtual
   scopes it names against current service identities.

## Emission

The broker emits a virtual scope in token-exchange error `scope` members and in documentation
examples. It uses `<public-url>/sessions/<canonical_id>` when the service has a canonical ID, and
`<public-url>/sessions/<uuid>` otherwise. The broker never emits the scope:

- in `/.well-known/oauth-authorization-server` `scopes_supported` (FR-014);
- in an upstream authorization or refresh request (FR-013);
- as a provider scope at the third-party authorization endpoint.

**Known limitation (DEC-005)**: Canonical-ID validation accepts the complete identifiers `.` and
`..`. The broker emits them unchanged, as for every canonical ID, but browsers and URL libraries
normalize `/sessions/.` and `/sessions/..`, so the scope, service page and recovery link of such a
service do not reliably name it. This feature adds no UUID fallback and does not change canonical-ID
validation. [Issue #446](https://github.com/zalando-incubator/agentic-identity-broker/issues/446)
restricts these identifiers. Until then, an operator gives such a service another canonical ID or
none; the UUID form always works.

## Granted scope and identity durability

- A granted virtual scope keeps the exact requested token. The broker does not rewrite it.
- The UUID form stays valid across canonical-ID renames.
- After authorize, a granted virtual scope is an ordinary scope string. A canonical-form scope
  resolves only while some service holds that canonical ID. After a rename, a local refresh that
  names the old canonical scope returns `invalid_scope` and does not consume the refresh token; the
  client obtains a fresh challenge and authorizes interactively again. A refresh that does not name
  it performs no service check.
- Refresh narrowing applies to the new access token's response/JWT scope only. The successor
  refresh token keeps the original scope (RFC 6749 §6), so a later refresh can request a
  narrowed-away scope again. Only scopes outside the original refresh-token scope are widening.
- Session usability checks the selected grant's effective provider-scope union with the same ceiling
  as exchange, not merely configured required scopes (research R4).
- Already-issued access tokens are not rewritten. They expire normally.
