# Agent labels in local token claims

**Status**: Implemented design for issue #606
**Decision**: `20261204-153127-agent-label-token-claims`

## Requirements

- **FR-001**: Local token-claims CEL exposes the issuance Agent's labels as `agent.labels`, always a string map, empty when absent. Keys and values are literal, including empty values and stored reserved-prefix labels. Annotations and other entities' labels are not exposed.
- **FR-002**: The same projection applies to every locally minted access token, including hybrid local grants and local-mode impersonation with either subject verification mode and category. Impersonation uses the resolved target, not caller credential metadata. Authorization and extraction CEL remain unchanged.
- **FR-003**: Labels come from the current request's loaded Agent snapshot, with no separate cache or storage on authorization/refresh artifacts. Concurrent writes after lookup can miss that issuance. Previously issued JWTs are unchanged and expire under local `token_ttl`.
- **FR-004**: No claim is emitted automatically. Missing unguarded lookups fail closed; guarded optional lookups work. Reserved base claims remain protected.
- **FR-005**: Existing Admin write controls, validation and value-free mutation audits remain. Admin Agent writers can influence configured claims. Neither labels nor annotations gain telemetry fields. No API, persistence or UI changes are needed.

## User Story 1: Configure local label-derived claims

1. **US1.1**: **Given** a local client-credentials Agent and guarded label policy, **When** an operator sets `team=platform` through Admin PUT, requests a token, changes it to `research`, requests another token, clears labels and requests a third token, **Then** signature-verified JWTs carry the respective `team` values and then the fallback; the old token retains `platform`, annotations never appear, and base identities remain unchanged.
2. **US1.2**: **Given** an Agent without `team` and an unguarded label policy, **When** a valid client requests a token, **Then** the endpoint fails closed without an access token.

## User Story 2: Preserve impersonation trust while using target labels

Each scenario starts with Admin PUT setting the target's `team=platform`, a policy selecting that label, valid signed client and actor credentials, and rules permitting the subject. Credential claims deliberately contain a different `labels.team`.

1. **US2.1**: **Given** a signed human subject with active delegation, **When** impersonating, **Then** the signed JWT has `team=platform`, the human `sub`, target `agent_id`, and verified `act`.
2. **US2.2**: **Given** an explicitly unverified human subject bound by the predicate with active delegation, **When** impersonating, **Then** the same target-label and human identity rules hold.
3. **US2.3**: **Given** a signed exact-target agent subject on an agent-enabled rule, **When** impersonating, **Then** the signed JWT has `team=platform`, target UUID as `sub` and `agent_id`, verified `act`, and no fabricated human state.
4. **US2.4**: **Given** an explicitly unverified exact-target agent subject constrained by the predicate on an agent-enabled rule, **When** impersonating, **Then** the same target-label and agent identity rules hold without relaxing signed client/actor validation.

## Example journey

This configuration and exchange illustrate US1.1. All values and token markers are synthetic.

```yaml
oauth2_authorization_server:
  mode: local
  local:
    issuer_uri: https://broker.example.com
    token_ttl: 1h
    token_claims_expression: >-
      {"aud": "https://api.example.com", "team": "team" in agent.labels ? agent.labels["team"] : "unassigned"}
```

The operator reads the current Agent representation, then PUTs the complete desired definition (Agent PUT replaces omitted metadata):

```http
PUT /api/agents/11111111-1111-4111-8111-111111111111 HTTP/1.1
Host: admin.example.com
Content-Type: application/json

{"display_name":"Research Agent","description":"Research assistant","allowed_scopes":["read"],"metadata":{"labels":{"team":"platform"},"annotations":{"owner-note":"not a token claim"}}}

HTTP/1.1 200 OK
```

After provisioning broker client credentials, request a token:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&client_id=11111111-1111-4111-8111-111111111111&client_secret=SYNTHETIC_CLIENT_SECRET&scope=read

HTTP/1.1 200 OK
Content-Type: application/json

{"access_token":"SYNTHETIC_SIGNED_JWT","token_type":"Bearer","expires_in":3600,"scope":"read"}
```

Decoded JWT:

```json
{"iss":"https://broker.example.com","sub":"11111111-1111-4111-8111-111111111111","agent_id":"11111111-1111-4111-8111-111111111111","aud":"https://api.example.com","iat":1796396400,"exp":1796400000,"jti":"synthetic-unique-id","scope":"read","team":"platform"}
```

For US2.1–US2.4, use the same local claims policy and existing signed/unverified rule configuration in `examples/config/impersonation.yaml` or `examples/config/impersonation-agent-subject.yaml`. Send the RFC 8693 form to the same endpoint:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F11111111-1111-4111-8111-111111111111&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer&client_assertion=SYNTHETIC_SIGNED_CLIENT&actor_token_type=urn:ietf:params:oauth:token-type:jwt&actor_token=SYNTHETIC_SIGNED_ACTOR&subject_token_type=urn:ietf:params:oauth:token-type:jwt&subject_token=SYNTHETIC_SUBJECT

HTTP/1.1 200 OK
Content-Type: application/json

{"access_token":"SYNTHETIC_IMPERSONATED_JWT","token_type":"Bearer","issued_token_type":"urn:ietf:params:oauth:token-type:access_token"}
```

`SYNTHETIC_SUBJECT` is signed for US2.1/US2.3, or `alg:none` only under the explicitly configured unverified-subject rule for US2.2/US2.4. The authorization predicate must constrain the allowed subject, not merely compare it to the request target. Human cases require active delegation. The decoded output for a human is:

```json
{"iss":"https://broker.example.com","sub":"user-1","agent_id":"11111111-1111-4111-8111-111111111111","act":{"iss":"https://issuer.example.com","sub":"research-runner"},"aud":"https://api.example.com","iat":1796396400,"exp":1796400000,"jti":"synthetic-impersonation-id","scope":"","team":"platform"}
```

For agent-category scenarios the output differs only in `sub`, which equals the target UUID, and the unique token identifier. Annotations and credential-supplied labels are absent. No UI changes apply.
