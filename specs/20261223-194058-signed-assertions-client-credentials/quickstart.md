# Quickstart: Validate broker-signed assertions and client credentials

**Feature**: `specs/20261223-194058-signed-assertions-client-credentials` | **Spec**: [spec.md](spec.md) | **Contracts**: [admin-api.md](contracts/admin-api.md), [enduser-api.md](contracts/enduser-api.md), [token-request.md](contracts/token-request.md), [migration-066.md](contracts/migration-066.md), [observability.md](contracts/observability.md)

Every section uses embedded PostgreSQL and a mock token endpoint on loopback. No Docker and no real provider are needed.

## Prerequisites

```bash
just install-tools
just postgres-prefetch
```

## 1. Static checks and unit tests

```bash
just check
just openapi-validate
just test
```

Expected:

- Both OpenAPI documents validate at Admin API `4.5.0` and End-User API `3.3.2`, including one example per new validation rule.
- Key parsing tests pass for PKCS#8, PKCS#1 and SEC1 keys, and refuse RSA below 2048 bits, another curve than P-256, an encrypted PEM, two blocks, a public key, a certificate and an oversized input, each with its constant reason.
- The fingerprint of one key is equal across its PEM forms and differs between keys.
- Credential validation tests pass for every row of [admin-api.md](contracts/admin-api.md) § 5, and no message holds a submitted value.
- Assertion tests verify each signed assertion with the public key and compare header and claims with [token-request.md](contracts/token-request.md) § 2.
- Token-request tests cover every row of [token-request.md](contracts/token-request.md) § 3 against an `httptest` server.
- Session tests pass for the two reuse rules of [data-model.md](data-model.md), and the `signed_jwt` tests of Step 3 pass unchanged.
- Log tests assert the key sets of [observability.md](contracts/observability.md) and the absence of keys, secrets, assertions and provider text.

## 2. Migration and repositories

```bash
just test-integration-postgres
```

Expected:

- The tests of [migration-066.md](contracts/migration-066.md) § Tests pass in both directions.
- `ServiceAccountLastTokenRequestRepository` tests pass: a success clears the failure, a failure keeps the success time, a stale version writes nothing, and neither statement changes `version` or `updated_at`.
- `ServiceAccountRepository.Update` clears the three columns when the credential changes and keeps them otherwise.

## 3. Acceptance scenarios

```bash
just test-e2e-backend
```

To run only this feature's specs: `ginkgo -v --focus "Service-account token requests" ./tests/e2e/`.

Expected, with the objects that the journeys of the spec create:

| Journey | Check |
|---|---|
| 1 | The mock receives one JWT-bearer request per agent; each assertion verifies with the account's public key, is RS256 with the key ID, has no `sub` and carries that agent's scopes as `scope` claim. A second exchange inside the lifetime sends nothing; a token inside the 60 s margin is renewed |
| 2 | The mock receives an ES256 assertion with the stated issuer, subject and audience, and the scopes as `scope` parameter |
| 3 | The mock receives a client-credentials request with Basic authentication and `scope=invoices:read`; with `private_key_jwt` a client assertion and no secret |
| 4 | A rejected key gives `500 server_error`; the status resource shows `ready` with `failure_class: provider_rejected`; after the credential is replaced the next exchange succeeds and the failure is gone |
| 5 | A 1024-bit RSA key is refused with `400` and the message of the key rule; nothing is stored |

## 4. Journey 1 by hand

1. Start a local broker in local OAuth2 mode and a token endpoint you control on loopback.
2. Create a service and a `jwt_bearer` account with a synthetic Google key file whose `token_uri` names your endpoint (requests of Journey 1, steps 2 and 4).
3. Create the capability group, the permission set, the agent with its link, its credentials and its self-grant (requests of Journey 1, steps 3, 5 and 6).
4. Obtain a self token with `client_credentials` and send the exchange (requests of Journey 1, steps 7 and 8).
5. Read `GET …/service-accounts/{id}/status`: `last_token_request.succeeded_at` is set.

Do not use a real provider key for this.

## 5. Documentation and telemetry reference

```bash
just telemetry-doc
git diff --exit-code docs/reference/telemetry.md
```

Expected: no difference after the regenerated page is committed. The guide for service accounts describes the two kinds and five formats, and the Google Docs example follows Journey 1 with the provider facts of FR-034.

## 6. Full gate

```bash
just verify
```
