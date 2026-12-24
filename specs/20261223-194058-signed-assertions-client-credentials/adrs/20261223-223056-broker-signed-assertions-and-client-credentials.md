# Broker-Signed Assertions and the Client-Credentials Service-Account Kind

**Status**: Accepted
**Date**: 2026-12-23
**Feature**: `specs/20261223-194058-signed-assertions-client-credentials` (issue #475, step 5 of #478)
**Extends**: `20261125-154231-service-accounts-stored-jwt` (credential formats in the existing encrypted column, kinds enforced in the domain), `20261211-130600-agent-self-grants-and-service-account-links` (ceiling grammar per kind), `20261218-132438-agent-subject-token-exchange` (request-time checks, Token Source, service-account session).
**Supersedes in part**:

- `20261218-132438-agent-subject-token-exchange` decision 7, only its sentence that a source "verifies nothing, signs nothing, calls nothing and cannot narrow": that sentence now describes the stored-JWT format alone. A Token Source may sign an assertion, call a provider's token endpoint and ask for exactly the effective scopes. The interface, the registration by kind and the rule on excess scopes stay.
- `20261218-132438-agent-subject-token-exchange` decision 9, only its sentence "A service-account session is never renewed in this step": a session of an account that narrows by requested scope is renewed on demand. Background refresh, the sweep's refresh pass and the sweep's removal rules stay as decided, and a service-account session is still never refreshed with a provider refresh token.
- `20261125-154231-service-accounts-stored-jwt` decision 5: the credential summary is no longer one shape. It has one shape per credential format.
- `20261125-154231-service-accounts-stored-jwt` decision 6: three stored facts about the last token request are added beside the derived status, as that decision announced. `ready` and `failed` keep their rule.

Every other decision of these ADRs stays in force. The Google service-account JSON that spec 018 stores on a service of flavor `google` is not used by this decision.

## Context

Steps 1 to 3 of #478 let an agent reach a service as itself with a JWT that was signed outside the broker. The broker hands that token out whole and cannot narrow it. Providers such as Google issue a key, not a token: the holder signs a short assertion and exchanges it for an access token with the scopes it asks for (RFC 7523 §2.1). Other providers issue a machine client for the client-credentials grant (RFC 6749 §4.4). With both, one credential can serve agents with different access, when the broker asks the provider for exactly what each agent's grant covers.

## Decision

1. **Kinds and formats.** `jwt_bearer` accepts three credential formats: the unchanged `signed_jwt`, `private_key` and `google_service_account_json`. A second kind, `client_credentials`, accepts `client_secret` and `private_key_jwt`. `format` discriminates the credential, the encrypted document and the summary; `kind` selects the accepted formats and stays fixed after creation. An update may replace the credential with another format of the same kind. `use: assertion` for a stored JWT stays refused (#477).

2. **The broker signs only for a provider's token endpoint.** A signed assertion is made for one token request, is sent only to the token endpoint stored with the credential or to the token endpoint of the account's service, and is never stored, cached, logged or returned. The agent and the MCP receive the provider's access token. The broker stays no issuer for downstream services: it publishes no key for these assertions and nothing downstream verifies them. Signing an assertion verifies nothing and authenticates nobody to the broker; the signature rules of Principle I are untouched.

3. **Keys and algorithms.** A private key is one unencrypted PEM block of at most 16384 bytes in PKCS#8, PKCS#1 or SEC1 form: an RSA key of at least 2048 bits, which signs RS256, or an EC P-256 key, which signs ES256. The algorithm follows from the key; a stated algorithm that differs is refused. There is no negotiation and no `none`. A Google key file passes the checks of spec 018, must state `private_key_id`, and must hold an RSA key. Parsing and signing use Go `crypto/*` and `lestrrat-go/jwx/v4`. A credential that cannot sign is refused on the write, with a constant message per rule that never repeats submitted material or a library error.

4. **Assertion shape.** Every assertion carries `kid`, `iat`, `exp` five minutes after `iat`, and a random `jti`. `private_key`: issuer, subject and audience of the credential, `scope` as request parameter. `google_service_account_json`: the service-account e-mail as issuer, `token_uri` as audience, the effective scopes as `scope` claim, no subject; acting as a user through domain-wide delegation is not offered. `private_key_jwt`: the client ID as issuer and subject and the service's token endpoint as audience, as for the broker's existing client assertions. The request that presents an assertion is separate from how the assertion is produced, so that #477 can present a stored JWT through it.

5. **Requested scopes.** A token request asks for exactly the effective scopes of the agent-subject decision of step 3, sorted and unique, and for no scope when there are none. It never asks for the ceiling. The ceiling of both kinds is compared literally as a set, at the grant write and on every request. The broker never compares the ceiling with the credential and never asks a provider what a credential may obtain.

6. **Token request.** One `POST`, no retry, no redirect, bounded in time by the broker's upstream timeout and in size by the existing response limits. A success needs a non-empty `access_token` of type `Bearer`. A refresh token and every member the broker does not use are dropped. The scopes a token carries are those the response states, and otherwise the requested ones. Additional scopes are recorded as `excess_scopes` and do not fail the exchange. A response that lacks a requested scope, or states a lifetime of zero or less, is refused.

7. **Where the request runs.** The request runs where step 3 decision 6 calls the source: under the session lock, after the link is re-read. It therefore holds one locked-session slot and one connection for at most the upstream timeout. Requests for the same agent, service, account version and scopes share one acquisition. An unreachable provider thus holds at most one slot per agent and service at a time; the slots are shared with the refresh of user sessions.

8. **Failures.** A failed token request is a `server_error` of the exchange with the existing diagnostic details: `provider_unavailable` (no answer, `429`, `5xx`, and a failed signature with dependency `signing`), `provider_client_rejected` (`invalid_client`, `unauthorized_client`), `provider_rejected` (any other `4xx`), `provider_response_invalid`, `session_configuration` (no token endpoint on the service) and the existing decryption and storage details. It is never a denial, a permit, a fallback to another account or an earlier token. Nothing is cached. Only the provider's status and an allowlisted error code are recorded; its description and body are dropped. For an agent subject the recovery target of a rejected client, a rejected request and a missing token endpoint is `service_account`, with the action `fix_configuration`. A provider token that expires before the broker releases it is `refreshed_token_expired`; `account_not_ready` stays for an expired stored JWT. No denial code is added.

9. **Renewal on demand.** A session of an account that narrows by requested scope is reused only while its token expires more than 60 seconds from now. A token whose lifetime the provider did not state is handed out and never reused. An exchange that finds no reusable session obtains a new token and replaces the session. No background job requests tokens for agents: it would obtain provider tokens without the request-time checks having just passed. A stored-JWT session keeps the rule of step 3.

10. **Delegation check.** Unchanged: it stops after the ceiling check, reads no credential, signs nothing and calls no provider. An account whose provider is down or whose key is wrong is permitted by the check and fails at the exchange.

11. **Summaries and fingerprints.** The summary of a key format carries `SHA256:` and the unpadded base64 SHA-256 digest of the public key's DER `SubjectPublicKeyInfo`. A client secret has no fingerprint and no other derived value; a secret rotation is detected by comparing the submitted secret with the decrypted stored one in constant time, so that a repeated write still changes nothing. `narrowing` is derived from the format: `none` for `signed_jwt`, `scope` for every other format.

12. **Last token request.** Migration `066` adds three nullable columns to `service_accounts`: the time of the last successful token request and, when the most recent request failed, its time and class. They are written by their own conditional statements, which never change the account's version, ETag or last-change time, and are cleared when the credential is replaced. An outcome determined earlier never overwrites a later one. Recording is best effort and outside the session transaction. The facts appear only on the status resource and take part in no decision and no reuse rule. A failed token request never makes the account `failed`: a failed account is denied without a new attempt and could not recover by itself.

13. **Outbound connection.** Token requests use the broker's existing outbound settings. A token endpoint stored with a credential passes the URL rule of a service's token endpoint on the write, plus a host and no user information or fragment. As for a manually configured service, no address filter is applied to it. Plain HTTP is accepted for a loopback host, and for another host only under the existing `security.skip_thirdparty_https_validation`; certificate verification always applies to HTTPS.

14. **Wire contract.** Admin API `4.5.0`: kind `client_credentials`, four credential schemas, four summary schemas, `narrowing: scope`, `last_token_request` on the status resource. End-User API `3.3.2`: descriptions only.

15. **Logging.** `coding-standards/LOGGING.md` § 6.2 is amended in the same PR: a key fingerprint is permitted in `service.service_account.*` audit records. `subject` and `client_email` of a summary are logged through the principal policy.

## Consequences

- One Google key file or one machine client serves many agents. Each agent receives its own provider token with exactly the scopes its grant covers, and no agent receives another agent's token.
- The broker holds long-lived provider keys and secrets, encrypted under the owning service's context and decrypted only for a token request inside an exchange that passed every check, and for the secret comparison of decision 11.
- A rotated key or secret takes effect on the next exchange. Tokens the provider issued earlier stay valid at the provider until they expire; the broker stops handing them out.
- A provider that ignores the requested scope still hands out a broader token. The audit record states the excess; a strict mode that refuses is not offered.
- A provider outage fails agent requests whose token has run out, with a server error that names the provider. Tokens that are still valid keep being served.
- The provider's audit log shows the service account or client, not the agent. Which agent it was is in the broker's records.
- Rolling back migration `066` drops the three facts and changes no account. A broker of the previous version refuses accounts of the new kind and cannot decode the new formats; both fail closed.

## Alternatives considered

- **A background renewal pass**, as #478 sketches. Rejected: step 3 made the request-time checks the only authority, and a background request would obtain a token without them.
- **Derive `failed` from a failed token request.** Rejected: the account could not recover without an administrator, also after a short provider outage.
- **Hand out a token that lacks a requested scope.** Rejected: on the human path a session without the effective scopes is not usable either.
- **Refuse a token that carries more than was requested.** Deferred with the strict mode of #478.
- **`golang.org/x/oauth2` for the two grants.** Rejected: RS256 only, redirects followed, and no control over response bounds and failure classes.
- **Select the `client_credentials` shape by `token_endpoint_auth_method`**, as #478 writes. Rejected by the maintainer on 2026-12-23: the merged contract discriminates by `format`.
- **Obtain the token before taking the session lock.** Rejected: it would reopen the relink race that step 3 decision 6 closes.
- **Store the last-token-request facts through the account update.** Rejected: it would raise the version, change the ETag and replace every agent's session.
