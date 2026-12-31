---
title: "Token exchange"
description: "How the broker uses RFC 8693 for third-party token exchange and local user impersonation."
---

# Token exchange

The broker supports two distinct RFC 8693 flows on `POST /oauth2/token`:

| Flow | Activation | Result |
|---|---|---|
| Third-party token exchange | Standard exchange parameters, including `resource` | A provider credential held in the encrypted token vault. |
| User impersonation | One `audience` equal to `<impersonation.audience_prefix>/<canonical lower-case AgentID UUID or canonical_id>` in local mode | A locally issued broker token with an impersonated `sub`, target-derived UUID `agent_id`, and accountable `act.iss`/`act.sub`. |

This page explains third-party token exchange. User impersonation does not resolve a
third-party resource or return a provider credential. The target agent defines optional
scope policy. The routing audience does not control issued `aud`. See
[user impersonation](/docs/reference/token-exchange#user-impersonation) for its request,
response, error, and audit contract. See [Configuration](/docs/configuration) for its
operator configuration.

## Third-party token exchange

An agent that holds a third-party token has the problems that the broker prevents. The token
can have broad access. You cannot revoke it for one agent. It does not give useful audit
information. Token exchange keeps the provider credential in one controlled place. It
returns access for a request:

- The agent has only its broker-issued or upstream token. It never has a provider
  credential.
- Each exchange uses an active delegation. Revoking a grant stops future exchanges.
- Each exchange identifies a user, agent, and resource. This creates an audit record.

The broker implements this with **RFC 8693 OAuth2 Token Exchange** on its
`POST /oauth2/token` endpoint.

### The actors

An exchange involves four parties. Each party has a specific role:

- **The privileged gateway** exchanges the token for the agent. It authenticates to the
  broker with a signed `client_assertion` JWT. The broker validates this JWT against the
  upstream JWKS. Only a trusted gateway can request stored credentials. The assertion
  subject identifies the gateway in audit data.
- **The subject token** is the agent token in `subject_token`. The broker uses CEL
  expressions to get the **user** and **agent** identities. The default claims are `sub`
  and `azp`. Together, they identify the delegation.
- **The resource** is the target in `resource`. The broker normalizes it and compares it to
  third-party-service `protected_resources`. This identifies the provider token to return.
- **The broker** makes sure that the user has an active grant for the agent and service. It
  retrieves and refreshes the stored third-party token. It then returns the token.

`subject_token_type` must be `urn:ietf:params:oauth:token-type:access_token`. This is the
only accepted value.

### How an exchange flows

```mermaid
sequenceDiagram
    participant A as AI agent
    participant G as Privileged gateway
    participant B as Broker
    A->>G: Request to third-party resource<br/>(agent token as Bearer)
    G->>B: POST /oauth2/token (RFC 8693)<br/>client_assertion + subject_token + resource
    B->>B: Authenticate gateway (client_assertion vs upstream JWKS)
    B->>B: Extract principal and finalize security capture
    B->>B: Detect agent subject (match takes the agent-subject path; error fails closed)
    B->>B: Extract agent from subject_token (CEL)
    B->>B: Resolve service by resource → protected_resources
    B->>B: CEL policy: may this exchange happen?
    B->>B: Verify active grant (user delegated this agent + service)
    B->>B: Retrieve/refresh stored third-party token (decrypt)
    B-->>G: Third-party access token + granted_permission_sets
    G->>A: (continues the proxied call with the third-party token)
```

The response contains the third-party `access_token`, `token_type`, and `issued_token_type`.
It also contains the `granted_permission_sets` used for the exchange. The caller can see
the delegated access.

### Two policy gates, composed as fail-closed AND

An exchange has two independent policy gates. Both gates must allow the request:

- **Broker CEL — Can this exchange occur?** The token endpoint evaluates a Common
  Expression Language policy with gateway assertion claims and RFC 8693 request fields. By
  default, the expression is `true`. You can restrict eligible gateways, agents, and
  resources.
- **ExtProc OPA — Can this proxied request continue?** The
  [ExtProc gateway sidecar](/docs/guides/token-exchange-gateway) can use an optional Open
  Policy Agent gate. It evaluates the proxied request and relevant MCP tool calls. It allows
  or denies the request. This gate is disabled by default.

The two gates form a fail-closed AND condition. ExtProc OPA can restrict a call that broker
CEL allowed. Broker CEL can reject an exchange even when OPA allows the downstream call.
Neither gate can grant access that the other rejected. A rejected exchange returns an error.
The sidecar does not forward the original agent token.

## Agent-subject boundary

Local impersonation can issue a token for an agent acting for itself under a rule that explicitly permits agents. A signed subject must verify and have a raw `sub` equal to the audience-selected target UUID. An unsigned subject needs that equality and either a CEL predicate binding `subject_token.sub` or an OPA rule, whose policy is then the only control on which agents the client may represent. The token has reserved `sub == agent_id` and retains `act`; it has no category claim. Agent issuance creates no human grant or session. Human subjects instead require a browser-equivalent consent check. A human-only rule rejects an exact-target agent subject even if a human with the same identifier has a grant.

Third-party exchange evaluates `token_exchange.claim_extraction.agent_subject_expression` after validated principal extraction and security capture, before agent extraction, authorization or human grant/session/provider access. Its default is `has(subject_token.sub) && has(subject_token.agent_id) && subject_token.sub == subject_token.agent_id`. A match sends the request down the **agent-subject path**, which reads only the agent's own state:

1. The agent's grant (the self-grant an administrator saved) must exist, be unexpired and still fit the agent's declaration.
2. The grant must cover the requested resource and its scopes.
3. The agent must link a service account at the resource's service.
4. That account must be `ready`, and its ceiling must contain the requested scopes.

When all four hold, the broker returns a token of the account: the stored JWT unchanged, or a token that it obtains from the provider with the account's key or client credentials. If the provider refuses or cannot be reached, the exchange fails with `500 server_error`; that is a failure to repair, not a denial. Each step is checked on every request; a denial is `403 access_denied` with `subject_category: agent` and no consent `error_uri`, because nobody can consent for an agent. An administrator repairs the grant, the link or the account. Same-text human grants and sessions are never read, even when a human principal equals the agent UUID. Equal-claim legacy, mapped-principal, unsigned-subject and trusted external issuer tokens that match the detector take the same path and need an agent grant and a link to receive anything.

A configured expression fully replaces the default. Keep matching broker agent-subject tokens, for example by retaining the default as a disjunct. **A non-matching override that references `sub` (a detector without `subject_token.sub`, such as `false`, fails startup) sends those tokens down the human path and removes the protection against same-text human-credential access.** Existing checks can then read human grants/sessions and return consent errors; such a token never receives a service-account token. Detection errors/timeouts and dynamic non-boolean output instead fail closed with `500 server_error`, no `error_uri`, and no human-state access. They never become false.

See the [configuration reference](../configuration.md#agent-subject-detection-for-third-party-exchange), [detector example](../../examples/config/token-exchange.yaml) and [diagnostic reference](../reference/token-exchange.md#agent-subject-boundary).

## What an MCP receives for an agent

This section is for authors of MCP servers behind the gateway.

- **The token is the one your issuer issued.** The broker hands out either the account's stored JWT byte for byte, or the access token that the provider returned for the account. It does not re-sign, wrap or extend it, so your existing validation does not change. An assertion that the broker signs goes only to the provider's token endpoint. You never receive one.
- **Telling agents apart needs one account per agent.** The token carries whatever subject your issuer put into it. Two agents linked to the same service account present the same token. Register a separate service account for each agent you need to distinguish.
- **The broker adds nothing to the token.** It adds no permission sets, capabilities or workload attribution. The scopes of a stored JWT are the ones your issuer signed, which can exceed what the agent's grant covers. The broker never reads them: it treats the account's ceiling as what the token carries, records the ceiling's scopes beyond the request as excess access in its audit log, and relies on the gateway's tool policy for the finer line. Keep the ceiling in line with what your issuer signs.
- **A provider's token carries only what the request needs.** For an account with a key or client credentials, the broker asks for exactly the scopes that the agent's grant covers for the request. It records any further scopes that the provider states as excess access.
- **Identity beyond the MCP is between you and the issuer.** Whether the agent identity travels to further services is decided by the token's issuer and your use of it, not by the broker.
- **A rotation arrives on the next exchange.** When an administrator replaces the account's credential or links a different account, the broker hands out the new state on the gateway's next exchange. The gateway reuses an exchanged token for the same subject token until its cache entry lapses, at most `cache.max_ttl` (see [ExtProc token cache](/docs/reference/extproc-token-cache)). An expired or withdrawn grant stops the next exchange too; with grant context enabled the gateway also refuses within the permit's freshness of at most 60 seconds, even while a cached token is fresh.

## Related

- [Token exchange reference](/docs/reference/token-exchange) — the request and response
  fields in detail.
- [Token exchange at the gateway](/docs/guides/token-exchange-gateway) — deploy the sidecar
  that performs exchange transparently.
- [Agentgateway token-exchange policy](/docs/guides/agentgateway-token-exchange) — let
  agentgateway call the broker itself, without the sidecar.
- [OAuth2 server modes](/docs/concepts/oauth2-server-modes) — how the agent's subject token is
  issued in the first place.
- [Delegation and consent](/docs/concepts/delegation-and-consent) — the grant the broker
  verifies during every exchange.
