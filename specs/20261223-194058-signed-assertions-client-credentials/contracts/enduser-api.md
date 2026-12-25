# Contract: End-User API 3.3.2

**Target**: `api/enduser/openapi.yaml` (`3.3.1` → `3.3.2`). Descriptions and examples only; no member, parameter, status code or enum value changes (API-008). It needs approval item A2 of [plan.md](../plan.md).

## 1. Token exchange for an agent subject

The description of the agent-subject exchange changes in three places:

- **What is returned**: the access token of the linked service account. For a stored JWT this is the stored token, unchanged, as today. For every other credential it is the access token the provider issued for exactly the effective scopes of the request. The agent never receives an assertion, a key or a secret.
- **`expires_in`**: the remaining lifetime of that token; present when the provider or the stored JWT states one. The broker obtains a new token when the cached one has expired or expires within 60 seconds.
- **`server_error`**: a request that passed every check can fail with `500 server_error` when the broker cannot obtain the token from the provider. The answer carries no token, no `error_uri` and no `subject_category`. It is never an `access_denied`; a gateway treats it as a failure of the exchange, not as a refusal of the agent.

One example is added: the success response of Journey 1, step 8 (`expires_in: 3599`).

## 2. Delegation check

One sentence is added to the description of the difference between the check and the exchange: the check makes no call to a provider and reads no credential, so it permits when the provider is unreachable or rejects the account's credential; only the exchange fails.

## 3. Unchanged

Every schema, including the exchange response, the error body, the permit and the denial with their reason codes. No new denial code (FR-028).
