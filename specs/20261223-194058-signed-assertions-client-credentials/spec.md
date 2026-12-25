# Feature Specification: Broker-signed assertions for `jwt_bearer` and the `client_credentials` service-account kind

**Feature Branch**: `feat/475-signed-assertions-client-credentials`

**Created**: 2026-12-23

**Status**: Draft

**Input**: GitHub issue #475, "jwt_bearer signing formats and client_credentials service-account kind", step 5 of the design in #478: "Spec 018 stores Google service-account JSON but defers the token flow, and the `jwt_bearer` kind so far only hands out a stored, ready-signed JWT (#471, #473). Add the formats in which the broker signs the assertion itself: RFC 7523 §2.1 minting with `scope` set to the agent's effective scopes, from the stored Google credential and from a generic private key. Add the `client_credentials` kind in the same change."

This feature builds on three merged steps and changes none of their decisions unless it says so:

- Step 1, service accounts (#471): `specs/20261125-152113-service-accounts-stored-jwt`, ADR `20261125-154231-service-accounts-stored-jwt`.
- Step 2, agent grants and account links (#472): `specs/20261211-122920-agent-grants-account-links`, ADR `20261211-130600-agent-self-grants-and-service-account-links`.
- Step 3, the agent-subject path in token exchange (#473): `specs/20261218-123735-agent-token-exchange`, ADR `20261218-132438-agent-subject-token-exchange`.

Text marked **(merged contract)** follows a merged ADR or API contract where it differs from the wording of #475 or #478.

## Clarifications

### Session 2026-12-23

Every answer below comes from #478, #475 or a merged contract. The source is named with the answer.

- Q: Where does the Google service-account JSON live that the broker signs from: on the third-party service (spec 018, flavor `google`) or on a service account? → A: On a service account, as the `jwt_bearer` credential with `format: google_service_account_json`. The credential that spec 018 stores on a service of flavor `google` is not read by this feature and stays unused for token requests. Source: #478 "Create payloads per kind" (the `drive-reporting` example); ADR `20261125-154231-service-accounts-stored-jwt` decision 4 ("Later formats (#475, #476) reuse the column with a new `format`"). #475 says "from the stored Google credential"; the credential meant is the one stored on the service account.
- Q: Which checks does a `google_service_account_json` credential pass on a write? → A: The checks of spec 018 (at most 32 KB, valid JSON, `type` is `service_account`, non-empty `client_email`, `private_key`, `token_uri` and `client_id`), and in addition the key checks of this feature: `private_key` parses as an RSA key of at least 2048 bits and `private_key_id` is non-empty. Source: #478 "Create payloads per kind" ("the Google JSON passes the spec 018 checks", "PEM parses to RSA of at least 2048 bits or EC P-256"); #475 ("signed RS256 or ES256 with `kid`"). Spec 018 FR-014 did not check the key because it never used it; this feature signs with it, so a key that cannot sign is refused on the write (Principle I).
- Q: To which token endpoint does each kind and format send its request? → A: `google_service_account_json`: the `token_uri` of the stored JSON, which is also the assertion's audience. `private_key`: the `token_endpoint` of the credential, with the credential's `audience` as the assertion's audience. `client_credentials`: the token endpoint of the service the account belongs to. Source: #478 "Create payloads per kind" (the `idp-automation` example; "For `client_credentials` the token endpoint comes from the service"); spec 018 FR-016.
- Q: Does a Google assertion name a user (`sub`)? → A: No. The assertion carries the service account as `iss` and no `sub`. Acting as a user through domain-wide delegation is not offered. Source: #478 "Google, GitHub and Linear" ("Acting as a particular user through Google's domain-wide delegation is deliberately not offered").
- Q: Which signature algorithms and key types are accepted? → A: RS256 with an RSA key of at least 2048 bits, and ES256 with an EC P-256 key. Nothing else. A Google credential always signs with RS256. Source: #475 Requirements; #478 "Create payloads per kind".
- Q: How long is a signed assertion valid, and is it stored? → A: At most one hour by requirement; the broker uses one fixed, short lifetime below that limit for every assertion. An assertion is made for one token request, is sent only to the token endpoint and is never stored, cached, logged or returned. Source: #475 Requirements ("lifetime at most one hour"); `coding-standards/LOGGING.md` (an assertion is a credential).
- Q: Which scopes does the broker ask for? → A: Exactly the effective scopes of the request, as the agent-subject decision of step 3 resolved them, including the agent's scope cap. It never asks for the ceiling and never for more than the ceiling. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decision 3 (c) and decision 7 ("A source receives the account and the effective scopes"); #478 "Minting follows the grant".
- Q: How are the new kinds' ceilings compared with the granted access? → A: Literally, as a set, for both `jwt_bearer` and `client_credentials`. A Google ceiling must list the read-only Drive scope as well as the full one. Source: #478 "Minting follows the grant" ("The comparison is literal for plain scopes … only GitHub App levels are ordered").
- Q: Can an administrator set whether an account narrows? → A: No. Narrowing is derived from kind and format: `none` for `signed_jwt`, by requested scope for the new formats. Source: #478 "Service accounts belong to services"; step 1 FR-003.
- Q: What happens when the provider returns a token that carries more than the broker asked for? → A: The exchange succeeds and the excess is recorded in the audit record of that exchange (`excess_scopes`), as for a stored JWT. The broker does not refuse. Source: #478 Trade-offs ("Least privilege at the token or at the gateway … A strict mode that refuses instead can be added later"); **(merged contract)** ADR `20261218-132438-agent-subject-token-exchange` decision 7.
- Q: When is a cached token reused, now that tokens differ per agent? → A: Under the rule of step 3, with the renewal margin of FR-025 for the new formats: same agent and service, same account, same account version, same effective scopes, token not expired. The scopes compared are the ones the token was requested for, not the ones the provider reported. One agent's token is never served to another agent. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decisions 6 and 8.
- Q: When does a rotated key or secret take effect? → A: On the next exchange that reaches the broker. Every credential change raises the account version, and a session from an earlier version is never reused. Tokens the provider issued earlier stay valid at the provider until they expire; the broker stops handing them out. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decision 6 and Consequences.
- Q: How does a failed token request reach the caller? → A: As a server error of the exchange with a diagnostic that names the failed dependency, never as a denial and never as a permit. The existing classes are reused: provider unavailable, provider rejected the client, provider rejected the request, provider response invalid, and signing, encryption or storage failed. Nothing is cached, and no earlier token is handed out in its place. Source: #475 Requirements ("mint failures classified as dependency errors"); step 3 SR-001.
- Q: Does the delegation check call the provider or read the key? → A: No. It stops after the ceiling check, as in step 3. An account whose provider is down or whose key is wrong is permitted by the check and fails at the exchange. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decision 5.
- Q: Does a broker-signed assertion make the broker an issuer for downstream services? → A: No. The assertion is presented only to the provider's token endpoint, signed with the key that the provider issued or registered for this account. The agent and the MCP receive the provider's access token, never the assertion. Source: #478 Trade-offs ("the broker signs no tokens for downstream services"; "Long-lived keys in the broker").
- Q: Is a stored JWT presented as an assertion (`use: assertion`) part of this feature? → A: No. `signed_jwt` and its `use` member are unchanged and `use: assertion` stays refused. The token request built here is shaped so that a later feature can supply the assertion from a stored JWT instead of signing one. Source: #475 Requirements; #478 "Decided or deferred".
- Q: May a credential rotation change the format within the kind, for example from `signed_jwt` to `private_key`? → A: Yes. Only `kind` is fixed after creation; a `PUT` carrying a credential replaces the stored credential, whatever its format within the kind, and narrowing is derived again. **(merged contract)** Source: ADR `20261125-154231-service-accounts-stored-jwt` decision 1 ("ID, service and `kind` never change"); step 1 FR-017.
- Q: Does the grant write of step 2 still refuse an agent linked to a `client_credentials` account? → A: No. Step 2 refuses a linked account "whose kind has no grammar in this release". This feature gives `client_credentials` the literal grammar, so the write-time check and the request-time check apply to it as to `jwt_bearer`. A kind that a later step adds stays refused until that step. Source: ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 6.
- Q: Does a broker-signed credential have a status other than `ready`? → A: Not from an expiry: a private key and a client secret state none, so `credential_expires_at` is `null` and the derived status is `ready`. Source: ADR `20261125-154231-service-accounts-stored-jwt` decision 6.
- Q: Is the refresh token of a provider response used? → A: No. A service-account session never holds a refresh token and is never refreshed with one. A refresh token in a token response is discarded. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decisions 8 and 9.

### Maintainer answers 2026-12-23

The design does not decide these five points. The maintainer accepted the recommended answer for each in the specification session on 2026-12-23.

- Q: Is a service-account token renewed on demand only, or also in the background? → A: On demand only. The exchange obtains a new token when the cached one has expired or expires within a fixed margin of 60 seconds. No background job requests tokens for agents: it would obtain provider tokens without the request-time checks having just passed, and step 3 made those checks the only authority. #478 says "re-minting in the background, the same mechanism that refreshes user sessions"; ADR `20261218-132438-agent-subject-token-exchange` decision 9 keeps background refresh on human sessions, and this answer follows it. Rejected alternative: a background renewal pass. Recorded in FR-025, User Story 5 Scenario 1.
- Q: Where does `scope` travel for the `private_key` format? → A: As the `scope` request parameter of RFC 7523 §2.1, with no `scope` claim in the assertion. Only `google_service_account_json` puts `scope` in the assertion, as Google requires. Recorded in FR-018.
- Q: How does a `client_credentials` account send its client secret? → A: In the `Authorization` header (`client_secret_basic`, the default) or in the request body (`client_secret_post`), as the credential's `token_endpoint_auth_method` states. Authentication with a key is the format `private_key_jwt` (see the next answer). Recorded in FR-007.
- Q: How does the API select the credential shape of a `client_credentials` account: by `kind`, as #478 writes, or by `format`, as the merged schema does? → A: By `format`, as the merged Admin API and the stored credential document do. Every credential and every credential summary carries `format`, and `kind` selects which formats are accepted. `client_credentials` accepts two formats: `client_secret` and `private_key_jwt`. **(merged contract)** #478 shows this credential without `format` and selects the key variant with `token_endpoint_auth_method: private_key_jwt`; the merged shape wins, so a request without `format` is refused. Answered by the maintainer on 2026-12-23 ("take the existing shape grounded in code"). Recorded in FR-002, FR-007, FR-011, API-002, API-003.
- Q: What happens when a token response states a `scope` that lacks a requested scope? → A: The token is refused: not handed out, not cached, and the exchange fails with the class "provider response invalid". This mirrors the human path, where a session without the effective provider scopes is not usable. Rejected alternative: hand the narrower token out. Recorded in FR-022, User Story 5 Scenario 7.
- Q: Does this feature show a failed token request on the account's status? → A: Yes. The status resource gains the class and time of the last failed token request and the time of the last successful one. The derived `status` stays `ready`: a failed request never makes the account `failed`, because a `failed` account is denied without a new attempt and could not recover by itself. Recording these facts does not change the account's version or ETag, and needs one migration. Recorded in FR-015, API-005, DB-002, User Story 5 Scenario 9.

## User Scenarios & Testing *(mandatory)*

Each acceptance scenario maps to one E2E test in `tests/e2e/` (Principle XIII). The provider is a mock token endpoint that records every request it receives and verifies assertions with the public key of the test key pair.

### User Story 1 - Two agents share one Google service account and each receives its own narrowed token (Priority: P1)

An administrator registers a Google service-account key file once, as a service account on the Google Workspace service, and links two agents to it. When an agent calls a Google-backed MCP as itself, the broker signs an assertion with the stored key, asks Google's token endpoint for exactly the scopes that agent's grant covers, and hands the agent the Google access token. A read-only agent and an editing agent share the key and never share a token.

**Why this priority**: Google is the first provider in #478 where one credential serves agents with different access. It is the reason the broker signs assertions at all.

**Independent Test**: Register one Google-format account, grant two agents different permission sets, exchange each agent's self token and inspect the requests the mock token endpoint received and the tokens returned.

**Acceptance Scenarios**:

1. **Given** a Google Workspace service, **When** an administrator creates a `jwt_bearer` account with a valid Google service-account JSON and a ceiling, **Then** the account is created, its summary shows the format, the service-account e-mail, the key ID and a key fingerprint, its narrowing is by requested scope, its status is `ready`, and no response contains the JSON or the key.
2. **Given** an agent whose grant covers the read-only Drive scope and which links that account, **When** its self token is exchanged for the Docs MCP, **Then** the token endpoint named in the JSON receives one RFC 7523 token request whose assertion verifies with the account's public key, is signed RS256 with the key ID in its header, names the service-account e-mail as issuer and the token endpoint as audience, is valid for at most one hour, carries no `sub`, and asks for exactly the read-only Drive scope; and the agent receives the access token and lifetime the endpoint returned.
3. **Given** a second agent whose grant covers Drive and Docs editing and which links the same account, **When** both agents' self tokens are exchanged, **Then** the endpoint receives one request per agent with that agent's scopes, each agent receives its own token, and neither token is ever returned to the other agent.
4. **Given** an agent that has exchanged its self token once, **When** it exchanges again while the token has more than the renewal margin left, **Then** the same token is returned and the token endpoint receives no second request.
5. **Given** an agent whose grant covers a scope that the account's ceiling does not list, **When** its self token is exchanged, **Then** the exchange is denied with `account_ceiling_exceeded`, the key is not read and the token endpoint receives nothing.

---

### User Story 2 - An agent obtains a token from a provider that accepts signed assertions (Priority: P1)

An administrator registers a private key that an identity provider trusts, with the issuer, subject, audience, algorithm and key ID the provider expects and the token endpoint to present it at. The broker signs an assertion per request and exchanges it under RFC 7523 for a token with the agent's effective scopes.

**Why this priority**: The generic format makes the signing path usable with any provider that implements RFC 7523, including the company identity provider, and it is the base that Google's format specializes.

**Independent Test**: Register a `private_key` account with an EC key and one with an RSA key, exchange a linked agent's self token and inspect the request at the mock token endpoint.

**Acceptance Scenarios**:

1. **Given** a `jwt_bearer` account with a `private_key` credential that states an EC P-256 key and `ES256`, **When** a linked agent's self token is exchanged, **Then** the credential's token endpoint receives one request with the JWT-bearer grant type, an assertion that verifies with the public key, is signed ES256 with the stated key ID and carries the stated issuer, subject and audience and a lifetime of at most one hour, and the effective scopes as `scope`; and the agent receives the returned token.
2. **Given** a `jwt_bearer` account with a `private_key` credential that states an RSA key of 2048 bits and `RS256`, **When** a linked agent's self token is exchanged, **Then** the assertion is signed RS256 and verifies with the public key, and the agent receives the returned token.
3. **Given** a `jwt_bearer` account that holds a stored `signed_jwt`, **When** an administrator replaces its credential with a `private_key` credential and a linked agent's self token is exchanged, **Then** the account keeps its ID and kind, its narrowing changes to by requested scope, the stored JWT is never returned again and the agent receives a token from the token endpoint.

---

### User Story 3 - An agent obtains a token through the client-credentials grant (Priority: P1)

An administrator registers a machine client that a provider issued, with its client ID and either a client secret or a private key for `private_key_jwt`. The broker requests a token with the client-credentials grant at the service's token endpoint, asking for the agent's effective scopes.

**Why this priority**: Client credentials are the most common machine credential. #475 delivers the kind in the same change because it shares the token request, the narrowing rule and the failure handling with the signing formats.

**Independent Test**: Register one `client_credentials` account per authentication variant, exchange a linked agent's self token and inspect the request at the mock token endpoint.

**Acceptance Scenarios**:

1. **Given** a `client_credentials` account with format `client_secret`, a client ID and a client secret, **When** a linked agent's self token is exchanged, **Then** the service's token endpoint receives one request with the client-credentials grant type, the account's client ID and secret as client authentication in the configured way, and the effective scopes as `scope`; and the agent receives the returned token.
2. **Given** a `client_credentials` account with format `private_key_jwt`, **When** a linked agent's self token is exchanged, **Then** the token endpoint receives a client-credentials request whose client assertion verifies with the account's public key, names the client ID as issuer and subject and carries the key ID, and no client secret is sent.
3. **Given** an agent that links a `client_credentials` account, **When** an administrator writes an agent grant whose access exceeds that account's ceiling, and then one within it, **Then** the first write is refused with the ceiling reason of step 2 and the second is accepted; no write is refused for an unsupported kind.
4. **Given** a created `client_credentials` account, **When** an administrator reads it, **Then** its summary shows the format and the client ID, the authentication method for `client_secret`, and the key ID and key fingerprint for `private_key_jwt`, its narrowing is by requested scope, and no response contains the secret or the key.

---

### User Story 4 - Unusable or unsafe credentials are refused when they are written (Priority: P1)

An administrator who pastes a weak key, a key that does not fit the stated algorithm, an incomplete Google key file or a mixed-up credential learns it from the write, with a message that names the failed rule and never repeats the secret. Nothing is stored.

**Why this priority**: The broker signs with these keys. A credential that cannot sign, or that weakens the signature, must not be stored and found out at the first agent request.

**Independent Test**: Submit each invalid credential to create and to update, and check the answer, the stored state and the logs.

**Acceptance Scenarios**:

1. **Given** a service, **When** an administrator submits a `private_key` credential whose key is an RSA key below 2048 bits, an EC key on another curve than P-256, an encrypted PEM, or text that is no private key, **Then** each write is refused with `400`, the message names the key rule, nothing is stored, and neither the response nor any log record contains the key or a part of it.
2. **Given** a service, **When** an administrator submits a `private_key` credential whose `algorithm` does not fit the key type, or that lacks `issuer`, `subject`, `audience`, `token_endpoint` or `key_id`, or whose `token_endpoint` is not an acceptable token endpoint URL, **Then** each write is refused with `400` and a message that names the member.
3. **Given** a service, **When** an administrator submits a `google_service_account_json` credential that fails a spec 018 check, lacks `private_key_id`, or holds a private key that is not an RSA key of at least 2048 bits, **Then** each write is refused with `400` and a message that names the rule, and nothing is stored.
4. **Given** a service, **When** an administrator submits a `client_credentials` credential with no `format`, with format `client_secret` and no secret, with format `private_key_jwt` and no key or no key ID, with a member of the other format, or with an unknown `token_endpoint_auth_method`, **Then** each write is refused with `400` and a message that names the rule.
5. **Given** a service, **When** an administrator submits a credential that does not belong to the stated kind (a `client_credentials` credential on `jwt_bearer` or the reverse), an update that states another kind than the account has, or a `signed_jwt` with `use: assertion`, **Then** each write is refused with `400` as in step 1 and the stored account is unchanged.
6. **Given** an account with a broker-signed credential and an agent that has exchanged once, **When** an administrator replaces the key and the agent exchanges again, **Then** the summary shows the new key ID and fingerprint, the token endpoint receives an assertion that verifies with the new public key only, and the token obtained with the earlier key is not returned again.

---

### User Story 5 - Expiry, provider behaviour and provider failures are handled without handing out a wrong token (Priority: P2)

Provider tokens live about an hour. The broker obtains a new one when the cached one runs out, records when a provider hands out more than was asked for, and tells a provider outage, a wrong credential and a wrong scope apart so that an operator knows where to look. A failure never produces a token and never a denial that blames the agent's grant.

**Why this priority**: The path works on the first request without it. Running it for longer than an hour, and operating it when a provider misbehaves, needs these rules.

**Independent Test**: Let the mock token endpoint issue short-lived tokens, broader scopes, error responses and malformed responses in turn, and check each exchange result, the audit record and the account's status.

**Acceptance Scenarios**:

1. **Given** an agent with a cached token that has expired or is within the renewal margin, **When** its self token is exchanged, **Then** the token endpoint receives a new request and the agent receives the new token with its lifetime.
2. **Given** a token endpoint that returns a token whose stated `scope` contains more than was requested, **When** an agent's self token is exchanged, **Then** the exchange succeeds, the token is returned, and the audit record of the exchange lists the additional scopes as `excess_scopes`.
3. **Given** a token endpoint that is unreachable, times out or answers `429` or `5xx`, **When** an agent's self token is exchanged, **Then** the exchange answers with a server error whose diagnostic is "provider unavailable", no token is returned or cached, an earlier token is not handed out in its place, and the next exchange after the endpoint recovers succeeds.
4. **Given** a token endpoint that rejects the client or the assertion (`invalid_client`, `unauthorized_client`), **When** an agent's self token is exchanged, **Then** the exchange answers with a server error whose diagnostic is "provider rejected the client", and the audit record names the service account and no credential.
5. **Given** a token endpoint that rejects the request for another reason (`invalid_scope`, `invalid_grant`), **When** an agent's self token is exchanged, **Then** the exchange answers with a server error whose diagnostic is "provider rejected the request", and the provider's error code is recorded without its free-text description.
6. **Given** a token endpoint that answers success with a malformed or oversized body, without an access token, or with a token type other than `Bearer`, **When** an agent's self token is exchanged, **Then** the exchange answers with a server error whose diagnostic is "provider response invalid" and nothing is cached.
7. **Given** a token endpoint that returns a token whose stated `scope` lacks a requested scope, **When** an agent's self token is exchanged, **Then** the token is not returned and not cached and the exchange answers with a server error whose diagnostic is "provider response invalid".
8. **Given** a token endpoint that is down and an agent with a valid grant, link and ceiling, **When** the gateway asks the delegation check, **Then** the check permits, makes no outbound call and reads no credential; only the exchange fails.
9. **Given** an account whose last token request failed, **When** an administrator reads the account's status, **Then** the status is `ready` and shows the class and time of the last failed request; after the next successful request it shows the time of the last success and no failure.

### Edge Cases

- The agent's effective scopes at a scope-less service are empty. The token request carries no `scope`; what the provider returns for that is handed out.
- The token response states no `scope`. RFC 6749 §5.1 then means the token carries what was requested; the broker records the requested scopes as carried and no excess.
- The token response states no lifetime. The token is handed out without `expires_in` and is not stored or reused for a later exchange, because the broker cannot know when it ends.
- The token response states a lifetime shorter than the renewal margin. The token is handed out once and the next exchange obtains a new one.
- The token response carries a refresh token. It is discarded and never stored.
- Two requests for the same agent and service arrive at once with no cached token. One token request is made; both receive the same token (step 3 FR-027).
- Two agents link the same account with identical access. Each has its own token and its own session; tokens are per agent, not per access level (#478 Trade-offs).
- The ceiling of an account is lowered below an agent's grant. The agent's next exchange is denied with `account_ceiling_exceeded`; a token obtained earlier stays valid at the provider until it expires, and the broker stops handing it out.
- The ceiling or name of an account changes while it still covers the grant. The account version rises, so the next exchange obtains a new token.
- A ceiling is declared wider than the provider allows for the credential. The provider rejects the request or returns less; the exchange fails and the status shows the failure. The broker never asks for more than the effective scopes.
- A ceiling is declared narrower than the provider would allow. Agents receive at most the ceiling; nothing fails.
- The key or secret is rotated while a token request is in flight. The request returns a token from the earlier or the new credential; the next exchange uses the new one (step 3 decision 6).
- The key is revoked at the provider and not replaced in the broker. Every token request fails as "provider rejected the request" (`invalid_grant`, as Google answers) or "provider rejected the client" (`invalid_client`), depending on the error code the provider returns, until an administrator replaces the credential; tokens issued earlier and still cached are handed out until they expire.
- The service of a `client_credentials` account has no usable token endpoint: it has none, or the endpoint fails the URL rule of FR-004, as an `http://` `token_uri` of a service of flavor `google` does. The exchange fails as a configuration failure; nothing is sent.
- An administrator changes the token endpoint or the authorization parameters of a service that has a `client_credentials` account. A token cached from the earlier endpoint is served until it reaches the renewal margin. Rotating the credential, or changing the account's name, ceiling or metadata, ends that at once.
- A grant is narrowed while a gateway request is in flight. The gateway can claim the token obtained for the earlier scopes under the new permit, as step 3 decision 11 accepts, until the next grant change or its cache bound. The broker itself never serves that token again.
- The broker's clock differs from the provider's. An assertion that the provider considers not yet valid or expired is rejected by the provider and reported as "provider rejected the request".
- An agent links a Google-format account on a service that also has the spec 018 flavor `google`. The service's own credential is not used; the account's is.
- A human subject requests the same resource. Nothing changes: service accounts are never used for a human (#478 case 6).
- The token endpoint redirects. The broker does not follow redirects with a credential-bearing request; the response is "provider response invalid".

## Concrete Example Journeys *(mandatory)*

Wire member names in this section that step 1 to step 3 did not define are proposals for API approval at planning (Principles IV and X).

### Cast

The cast names who acts and why. It creates nothing: every service, permission, account, agent and grant appears in the step where Morgan creates it, with the call that does so.

| Persona | Who they are | What they want |
| --- | --- | --- |
| **Morgan** | Platform administrator. Runs the broker and works with its Admin API | Give each agent exactly the access it needs, and find and repair failures without asking a developer |
| **Priya** | Google Workspace administrator. Never touches the broker | Share company documents with software under one identity that Priya controls |
| **Jonas** | Identity engineer. Runs the company identity provider and the billing login server | Issue keys and machine clients without handing out reusable tokens |
| **`report-reader`** | Agent that answers questions about reports | Read documents, never change them |
| **`report-writer`** | Agent that writes reports | Read documents and create new ones |
| **`onboarding-bot`** | Agent that welcomes new colleagues | Look people up in the company directory |
| **`invoice-bot`** | Agent that answers questions about invoices | Read invoices, never create them |

The agents call tools on MCP servers through the company's **gateway**, which asks the broker for a token on each agent's behalf.

**Conventions.** All times are 2026-12-23 UTC. All IDs, keys, secrets and tokens are synthetic. The admin proxy authenticates Morgan and sets `X-Remote-User`. `…` stands for members or values that do not matter for the step. Requests use canonical names where the Admin API accepts them; `service_account_links` accepts UUIDs only. This feature adds no configuration key. Token exchange is configured as in #473.

### Journey 1 — Google Docs: one service account, a reader and a writer (User Story 1, Scenarios 1.1–1.4; User Story 5, Scenarios 5.1 and 5.2)

This journey is also the worked example of the end-user documentation (FR-034).

**Step 1 — 09:00: in Google, Priya prepares the service account.** Priya creates `reporting@acme-prod.iam.gserviceaccount.com`, downloads its key file, creates the Shared Drive "Reports", adds the service account to it as Content manager, and shares the existing document "Q4 plan" with the service account as Viewer. The service account sees nothing else: a document that is neither shared with it nor in a Shared Drive it belongs to does not exist for it. It has no Drive storage of its own, so everything an agent creates must be created in the Shared Drive. Priya hands Morgan the key file:

```json
{
  "type": "service_account",
  "project_id": "acme-prod",
  "private_key_id": "4f2a9c1d7b3e",
  "private_key": "-----BEGIN PRIVATE KEY-----\n…synthetic RSA 2048…\n-----END PRIVATE KEY-----\n",
  "client_email": "reporting@acme-prod.iam.gserviceaccount.com",
  "client_id": "104857600000000000001",
  "token_uri": "https://oauth2.googleapis.com/token"
}
```

**Step 2 — 09:05: Morgan registers Google Workspace as a service.** `protected_resources` names the Docs MCP the company runs; the gateway later asks for a token by that address. `client_id` and the endpoints serve human users who connect their own accounts. The agents in this journey do not use them.

```http
POST /api/services HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "google-workspace",
  "display_name": "Google Workspace",
  "client_id": "broker-google-workspace-users",
  "token_endpoint_auth_method": "none",
  "issuer_uri": "https://accounts.google.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://accounts.google.com/o/oauth2/v2/auth",
    "token_endpoint": "https://oauth2.googleapis.com/token"
  },
  "scopes": [
    { "scope_value": "https://www.googleapis.com/auth/documents", "description": "Create and edit documents" },
    { "scope_value": "https://www.googleapis.com/auth/drive", "description": "Read and change all files" },
    { "scope_value": "https://www.googleapis.com/auth/drive.readonly", "description": "Read all files" }
  ],
  "protected_resources": ["https://mcp.example.com/docs"]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "880e8400-e29b-41d4-a716-446655440040", "canonical_id": "google-workspace", … }
```

**Step 3 — 09:07: Morgan describes what an agent may do there.** One capability reads, one edits. Each names the Google scopes it needs.

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "google-docs",
  "name": "Google Docs",
  "description": "Work with company documents",
  "capabilities": [
    {
      "canonical_id": "drive-read",
      "name": "Read documents",
      "description": "Read files in Google Drive",
      "read_only": true,
      "service_scopes": [
        { "service_id": "google-workspace", "scopes": ["https://www.googleapis.com/auth/drive.readonly"] }
      ]
    },
    {
      "canonical_id": "docs-edit",
      "name": "Create and edit documents",
      "description": "Create and change files and documents",
      "read_only": false,
      "service_scopes": [
        { "service_id": "google-workspace", "scopes": ["https://www.googleapis.com/auth/drive", "https://www.googleapis.com/auth/documents"] }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "440e8400-e29b-41d4-a716-446655440001",
  "canonical_id": "google-docs",
  "capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440011", "canonical_id": "drive-read", … },
    { "id": "660e8400-e29b-41d4-a716-446655440012", "canonical_id": "docs-edit", … }
  ],
  …
}
```

Morgan bundles each capability into a permission set that agents can declare:

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "drive-reader",
  "name": "Drive reader",
  "description": "Read company documents",
  "capabilities": [{ "capability_id": "drive-read", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440011", "canonical_id": "drive-reader", … }
```

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "docs-editor",
  "name": "Docs editor",
  "description": "Create and edit company documents",
  "capabilities": [{ "capability_id": "docs-edit", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440012", "canonical_id": "docs-editor", … }
```

**Step 4 — 09:10: Morgan registers Priya's key file as a service account.** `scopes` is the ceiling: the most that any agent can receive through this account.

```http
POST /api/services/google-workspace/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "drive-reporting",
  "kind": "jwt_bearer",
  "scopes": [
    "https://www.googleapis.com/auth/documents",
    "https://www.googleapis.com/auth/drive",
    "https://www.googleapis.com/auth/drive.readonly"
  ],
  "credential": {
    "format": "google_service_account_json",
    "service_account_json": "{ \"type\": \"service_account\", … }"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440050",
  "service_id": "880e8400-e29b-41d4-a716-446655440040",
  "canonical_id": "drive-reporting",
  "kind": "jwt_bearer",
  "scopes": [
    "https://www.googleapis.com/auth/documents",
    "https://www.googleapis.com/auth/drive",
    "https://www.googleapis.com/auth/drive.readonly"
  ],
  "narrowing": "scope",
  "credential_summary": {
    "format": "google_service_account_json",
    "client_email": "reporting@acme-prod.iam.gserviceaccount.com",
    "key_id": "4f2a9c1d7b3e",
    "token_endpoint": "https://oauth2.googleapis.com/token",
    "fingerprint": "SHA256:Zk3v…43 characters…"
  },
  "created_at": "2026-12-23T09:10:00Z",
  "updated_at": "2026-12-23T09:10:00Z"
}
```

The ceiling lists `drive.readonly` beside `drive`: the broker compares scopes literally and does not know that Google's full Drive scope includes the read-only one. `narrowing: scope` and the summary members are *(new)*. The fingerprint identifies the public key; the response never contains the JSON or the private key.

**Step 5 — 09:15: Morgan creates the two agents.** Both link the same service account. They differ in the permission sets they declare. The broker also issues each agent the credentials it signs in with.

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "report-reader",
  "display_name": "Report reader",
  "description": "Answers questions about reports",
  "permission_sets": [
    { "permission_set_id": "drive-reader", "requirement_type": "mandatory" }
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440040": "990e8400-e29b-41d4-a716-446655440050"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440010", "canonical_id": "report-reader", … }
```

```http
POST /api/agents/report-reader/client-credentials HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 201 Created
Content-Type: application/json

{ "client_id": "550e8400-e29b-41d4-a716-446655440010", "client_secret": "…synthetic…", … }
```

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "report-writer",
  "display_name": "Report writer",
  "description": "Writes reports",
  "permission_sets": [
    { "permission_set_id": "drive-reader", "requirement_type": "mandatory" },
    { "permission_set_id": "docs-editor", "requirement_type": "optional" }
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440040": "990e8400-e29b-41d4-a716-446655440050"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440011", "canonical_id": "report-writer", … }
```

```http
POST /api/agents/report-writer/client-credentials HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 201 Created
Content-Type: application/json

{ "client_id": "550e8400-e29b-41d4-a716-446655440011", "client_secret": "…synthetic…", … }
```

**Step 6 — 09:20: Morgan grants each agent its access.** A link alone gives nothing: without a grant, every exchange is denied. An empty body grants the mandatory permission sets, which is all that `report-reader` needs.

```http
PUT /api/agents/report-reader/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440010/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440040:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440011",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440011"]
    }
  ]
}
```

`report-writer` also receives the optional Docs editor set. The broker adds the mandatory one itself:

```http
PUT /api/agents/report-writer/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{ "granted_permission_sets": [{ "permission_set_id": "docs-editor" }] }

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440011/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440041:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440011",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440011"]
    },
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440012",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440012"]
    }
  ]
}
```

Both writes pass the ceiling check of #472: every granted scope is in the account's `scopes`.

**Step 7 — 10:00:00: `report-reader` signs in to the broker as itself.**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&client_id=550e8400-e29b-41d4-a716-446655440010
&client_secret=…synthetic…

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{ "access_token": "eyJ…self-reader", "expires_in": 3600, … }
```

The decoded self token says that the agent speaks for itself: `sub` equals `agent_id`.

```json
{
  "iss": "https://broker.example.com",
  "sub": "550e8400-e29b-41d4-a716-446655440010",
  "agent_id": "550e8400-e29b-41d4-a716-446655440010",
  "iat": 1798020000,
  "exp": 1798023600
}
```

**Step 8 — 10:00:05: `report-reader` calls `docs.get` on the Docs MCP through the gateway.** The gateway first asks the broker whether the agent may:

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer eyJ…gateway-assertion
Content-Type: application/json

{
  "subject": { "type": "urn:ietf:params:oauth:token-type:jwt", "id": "eyJ…self-reader" },
  "action": { "name": "urn:ietf:params:oauth:grant-type:token-exchange" },
  "resource": { "type": "protected_resource", "id": "https://mcp.example.com/docs" }
}

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: private, max-age=60

{
  "decision": true,
  "context": {
    "subject_category": "agent",
    "agent": { "id": "550e8400-e29b-41d4-a716-446655440010", "canonical_id": "report-reader" },
    "resource": {
      "service_id": "880e8400-e29b-41d4-a716-446655440040",
      "canonical_id": "google-workspace",
      "resource_uri": "https://mcp.example.com/docs",
      "scopes": ["https://www.googleapis.com/auth/drive.readonly"]
    },
    …
  }
}
```

This check reads no credential and does not call Google. The gateway then exchanges the self token:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJ…self-reader
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=eyJ…gateway-assertion
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&resource=https://mcp.example.com/docs
```

The broker finds no cached token for (`report-reader`, `google-workspace`), signs an assertion (synthetic marker `eyJ…assert-reader`) and sends it to the token endpoint of the key file:

```json
{
  "header": { "alg": "RS256", "typ": "JWT", "kid": "4f2a9c1d7b3e" },
  "payload": {
    "iss": "reporting@acme-prod.iam.gserviceaccount.com",
    "aud": "https://oauth2.googleapis.com/token",
    "scope": "https://www.googleapis.com/auth/drive.readonly",
    "iat": 1798020005,
    "exp": 1798020305,
    "jti": "0b9f6c1e-5d1a-4c61-9a57-3f2f0f4a8c11"
  }
}
```

There is no `sub`: the token is for the service account itself, never for a user. `exp` is five minutes after `iat`, well below the one-hour limit.

```http
POST /token HTTP/1.1
Host: oauth2.googleapis.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer
&assertion=eyJ…assert-reader

HTTP/1.1 200 OK
Content-Type: application/json

{ "access_token": "ya29.…reader-1", "token_type": "Bearer", "expires_in": 3599 }
```

The broker stores the token encrypted as the service-account session of (`report-reader`, `google-workspace`), obtained from account version 1 for the scope `drive.readonly`, and answers the gateway:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "ya29.…reader-1",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 3599,
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440011": ["880e8400-e29b-41d4-a716-446655440040"]
  },
  "agent_id": "550e8400-e29b-41d4-a716-446655440010",
  "subject_category": "agent"
}
```

The response shape is the one of #473, unchanged. The MCP reads "Q4 plan" with this token. A call that tries to edit the document fails at Google: the token is read-only.

**Step 9 — 10:00:20: `report-writer` calls `docs.create` through the gateway.** It signs in as in step 7 and the gateway makes the same two calls as in step 8, with this agent's own self token. The broker signs a second assertion whose `scope` is `https://www.googleapis.com/auth/documents https://www.googleapis.com/auth/drive https://www.googleapis.com/auth/drive.readonly` (the effective scopes of both granted sets) and returns `ya29.…writer-1`. The MCP creates the document inside the Shared Drive "Reports". Created outside a Shared Drive, the request would fail at Google with a storage-quota error, because the service account has no storage.

**Step 10 — 10:20:00: `report-reader` calls again.** The cached token has 39 minutes left. The broker returns `ya29.…reader-1` with `expires_in: 2404` and sends nothing to Google.

**Step 11 — 10:59:30: `report-reader` calls again.** The cached token has 34 seconds left, less than the renewal margin of 60 seconds. The broker signs a new assertion, receives `ya29.…reader-2` and replaces the session.

**Step 12 — a provider that ignores narrowing.** Had the token endpoint in step 8 answered with `"scope": "https://www.googleapis.com/auth/drive https://www.googleapis.com/auth/drive.readonly"`, the exchange would still succeed, and its audit record would carry `"excess_scopes": ["https://www.googleapis.com/auth/drive"]`.

**Observable result**: one key file serves two agents. Google issued a read-only token to `report-reader` and an editing token to `report-writer`; the broker's audit records name the agent, `subject_category: agent`, the service account `990e8400-e29b-41d4-a716-446655440050` and no credential. In Google's audit log both agents appear as `reporting@acme-prod.iam.gserviceaccount.com`; which agent it was is in the broker's records.

### Journey 2 — a signed assertion for the company identity provider (User Story 2, Scenario 2.1)

**Step 1 — 09:30: Jonas creates a key pair for the broker.** Jonas registers the public key at the identity provider under the client `svc-broker` with the key ID `2026-11`, allows it the scope `directory:read`, and hands Morgan the private key.

**Step 2 — 09:35: Morgan registers the company directory and what an agent may do there.**

```http
POST /api/services HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "directory",
  "display_name": "Company directory",
  "client_id": "broker-directory-users",
  "token_endpoint_auth_method": "none",
  "issuer_uri": "https://idp.example.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://idp.example.com/oauth2/authorize",
    "token_endpoint": "https://idp.example.com/oauth2/token"
  },
  "scopes": [
    { "scope_value": "directory:read", "description": "Look up colleagues" }
  ],
  "protected_resources": ["https://mcp.example.com/directory"]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "880e8400-e29b-41d4-a716-446655440042", "canonical_id": "directory", … }
```

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "directory",
  "name": "Company directory",
  "description": "Look up colleagues",
  "capabilities": [
    {
      "canonical_id": "directory-lookup",
      "name": "Look up colleagues",
      "description": "Read names, teams and offices",
      "read_only": true,
      "service_scopes": [
        { "service_id": "directory", "scopes": ["directory:read"] }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "440e8400-e29b-41d4-a716-446655440002",
  "canonical_id": "directory",
  "capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440014", "canonical_id": "directory-lookup", … }
  ],
  …
}
```

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "directory-reader",
  "name": "Directory reader",
  "description": "Look up colleagues",
  "capabilities": [{ "capability_id": "directory-lookup", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440014", "canonical_id": "directory-reader", … }
```

**Step 3 — 09:40: Morgan stores Jonas's private key as a service account.** The response identifies the key by its fingerprint *(new)* and never returns it.

```http
POST /api/services/directory/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "idp-automation",
  "kind": "jwt_bearer",
  "scopes": ["directory:read"],
  "credential": {
    "format": "private_key",
    "issuer": "svc-broker",
    "subject": "svc-broker",
    "audience": "https://idp.example.com/oauth2/token",
    "token_endpoint": "https://idp.example.com/oauth2/token",
    "algorithm": "ES256",
    "key_id": "2026-11",
    "private_key_pem": "-----BEGIN PRIVATE KEY-----…synthetic P-256…"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440052",
  "canonical_id": "idp-automation",
  "narrowing": "scope",
  "credential_summary": {
    "format": "private_key",
    "issuer": "svc-broker",
    "subject": "svc-broker",
    "audience": "https://idp.example.com/oauth2/token",
    "token_endpoint": "https://idp.example.com/oauth2/token",
    "algorithm": "ES256",
    "key_id": "2026-11",
    "fingerprint": "SHA256:Qm8x…43 characters…"
  },
  …
}
```

**Step 4 — 09:45: Morgan creates `onboarding-bot`, links the account and grants the access.**

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "onboarding-bot",
  "display_name": "Onboarding bot",
  "description": "Welcomes new colleagues",
  "permission_sets": [
    { "permission_set_id": "directory-reader", "requirement_type": "mandatory" }
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440042": "990e8400-e29b-41d4-a716-446655440052"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440013", "canonical_id": "onboarding-bot", … }
```

```http
POST /api/agents/onboarding-bot/client-credentials HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 201 Created
Content-Type: application/json

{ "client_id": "550e8400-e29b-41d4-a716-446655440013", "client_secret": "…synthetic…", … }
```

```http
PUT /api/agents/onboarding-bot/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440013/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440043:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440014",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440014"]
    }
  ]
}
```

**Step 5 — 10:00:05: `onboarding-bot` looks up a new colleague through the gateway.** The agent has signed in as in Journey 1, step 7, and the gateway's check permits as in step 8. The gateway exchanges the self token:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJ…self-onboarding
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=eyJ…gateway-assertion
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&resource=https://mcp.example.com/directory
```

The broker signs an assertion with Jonas's key:

```json
{
  "header": { "alg": "ES256", "typ": "JWT", "kid": "2026-11" },
  "payload": {
    "iss": "svc-broker",
    "sub": "svc-broker",
    "aud": "https://idp.example.com/oauth2/token",
    "iat": 1798020005,
    "exp": 1798020305,
    "jti": "7c1d2e3f-0a4b-4c5d-8e6f-112233445566"
  }
}
```

```http
POST /oauth2/token HTTP/1.1
Host: idp.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer
&assertion=eyJ…assert-directory
&scope=directory%3Aread

HTTP/1.1 200 OK
Content-Type: application/json

{ "access_token": "eyJ…directory-1", "token_type": "Bearer", "expires_in": 3600, "scope": "directory:read" }
```

`scope` travels as the request parameter of RFC 7523 §2.1 and not as a claim.

**Observable result**: `onboarding-bot` receives `eyJ…directory-1` with `expires_in: 3600`. The assertion never leaves the connection to the identity provider.

### Journey 3 — client credentials for the billing API (User Story 3, Scenarios 3.1 and 3.4)

**Step 1 — 09:20: Jonas issues a machine client.** Jonas creates the client `broker-billing` at the billing login server, allows it `invoices:read` and `invoices:write`, and hands Morgan its secret.

**Step 2 — 09:25: Morgan registers the billing API and what an agent may do there.** The broker requests tokens for a `client_credentials` account at this service's `token_endpoint`.

```http
POST /api/services HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "billing",
  "display_name": "Billing",
  "client_id": "broker-billing-users",
  "token_endpoint_auth_method": "none",
  "issuer_uri": "https://login.billing.example.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://login.billing.example.com/oauth2/authorize",
    "token_endpoint": "https://login.billing.example.com/oauth2/token"
  },
  "scopes": [
    { "scope_value": "invoices:read", "description": "Read invoices" },
    { "scope_value": "invoices:write", "description": "Create invoices" }
  ],
  "protected_resources": ["https://mcp.example.com/billing"]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "880e8400-e29b-41d4-a716-446655440041", "canonical_id": "billing", … }
```

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "billing",
  "name": "Billing",
  "description": "Work with invoices",
  "capabilities": [
    {
      "canonical_id": "invoice-read",
      "name": "Read invoices",
      "description": "Read invoices and their status",
      "read_only": true,
      "service_scopes": [
        { "service_id": "billing", "scopes": ["invoices:read"] }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "440e8400-e29b-41d4-a716-446655440003",
  "canonical_id": "billing",
  "capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440013", "canonical_id": "invoice-read", … }
  ],
  …
}
```

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "invoice-reader",
  "name": "Invoice reader",
  "description": "Read invoices",
  "capabilities": [{ "capability_id": "invoice-read", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440013", "canonical_id": "invoice-reader", … }
```

**Step 3 — 09:30: Morgan stores Jonas's machine client as a service account.**

```http
POST /api/services/billing/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "billing-m2m",
  "kind": "client_credentials",
  "scopes": ["invoices:read", "invoices:write"],
  "credential": { "format": "client_secret", "client_id": "broker-billing", "client_secret": "…synthetic…" }
}

HTTP/1.1 201 Created
Content-Type: application/json
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440051",
  "service_id": "880e8400-e29b-41d4-a716-446655440041",
  "canonical_id": "billing-m2m",
  "kind": "client_credentials",
  "scopes": ["invoices:read", "invoices:write"],
  "narrowing": "scope",
  "credential_summary": {
    "format": "client_secret",
    "client_id": "broker-billing",
    "token_endpoint_auth_method": "client_secret_basic"
  },
  "created_at": "2026-12-23T09:30:00Z",
  "updated_at": "2026-12-23T09:30:00Z"
}
```

A client secret has no fingerprint: a digest of a secret that people choose could be guessed offline. A later rotation shows in `updated_at` and the ETag.

**Step 4 — 09:35: Morgan creates `invoice-bot`, links the account and grants the access.**

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "invoice-bot",
  "display_name": "Invoice bot",
  "description": "Answers questions about invoices",
  "permission_sets": [
    { "permission_set_id": "invoice-reader", "requirement_type": "mandatory" }
  ],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440041": "990e8400-e29b-41d4-a716-446655440051"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440012", "canonical_id": "invoice-bot", … }
```

```http
POST /api/agents/invoice-bot/client-credentials HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 201 Created
Content-Type: application/json

{ "client_id": "550e8400-e29b-41d4-a716-446655440012", "client_secret": "…synthetic…", … }
```

```http
PUT /api/agents/invoice-bot/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440012/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440042:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440013",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440013"]
    }
  ]
}
```

**Step 5 — 10:05:00: `invoice-bot` looks up an invoice through the gateway.** The agent has signed in as in Journey 1, step 7, and the gateway's check permits as in step 8. The gateway exchanges the self token:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJ…self-invoice
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=eyJ…gateway-assertion
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&resource=https://mcp.example.com/billing
```

The broker requests a token at the service's token endpoint:

```http
POST /oauth2/token HTTP/1.1
Host: login.billing.example.com
Authorization: Basic …base64(broker-billing:secret)…
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&scope=invoices%3Aread

HTTP/1.1 200 OK
Content-Type: application/json

{ "access_token": "bil_…1", "token_type": "Bearer", "expires_in": 1800, "scope": "invoices:read" }
```

The account could obtain `invoices:write`; the broker asks for `invoices:read` only, because that is what the grant of `invoice-bot` covers.

**Observable result**: `invoice-bot` receives `bil_…1` with `expires_in: 1800`. With `"format": "private_key_jwt"`, `client_id`, `private_key_pem` and `key_id` as the credential, the same request carries `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer` and a `client_assertion` with `iss` and `sub` `broker-billing`, and no `Authorization` header.

### Journey 4 — a wrong key at the provider, seen and repaired (User Story 5, Scenarios 5.5, 5.8 and 5.9; User Story 4, Scenario 4.6)

This journey continues Journey 1 after its step 11: `report-reader` last received a token at 10:59:30.

**Step 1 — 11:00: Priya deletes key `4f2a9c1d7b3e` in Google** and does not tell Morgan. Tokens Google issued earlier stay valid until they expire.

**Step 2 — 12:05:00: `report-reader` signs in again and calls `docs.get`.** The Google token from 10:59:30 was valid for one hour and has expired. The gateway makes the same two calls as in Journey 1, step 8. The delegation check still permits: it reads the grant, the link and the ceiling only. For the exchange, the broker signs an assertion with the deleted key, and Google answers:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{ "error": "invalid_grant", "error_description": "Invalid JWT Signature." }
```

The broker answers the gateway with a server error. The description is the constant text of every server error of the token endpoint **(merged contract)** and names no provider text:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{ "error": "server_error", "error_description": "internal server error during token exchange" }
```

The broker's audit record of the exchange carries `subject_category: agent`, `agent_id`, `service_account_id: 990e8400-e29b-41d4-a716-446655440050`, the diagnostic detail `provider_rejected`, the dependency `provider`, the provider's error code `invalid_grant` and the recovery target `service_account`. It carries neither the assertion nor the provider's description. Nothing is cached.

**Step 3 — 12:06: Morgan reads the status.**

```http
GET /api/services/google-workspace/service-accounts/drive-reporting/status HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "status": "ready",
  "failure_reason": null,
  "credential_expires_at": null,
  "last_token_request": {
    "succeeded_at": "2026-12-23T10:59:30Z",
    "failed_at": "2026-12-23T12:05:00Z",
    "failure_class": "provider_rejected"
  }
}
```

**Step 4 — 12:15: Morgan gets a new key file from Priya and replaces the credential.** The account keeps its ID, links and ceiling.

```http
PUT /api/services/google-workspace/service-accounts/drive-reporting HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
If-Match: "1"
Content-Type: application/json

{
  "scopes": [
    "https://www.googleapis.com/auth/documents",
    "https://www.googleapis.com/auth/drive",
    "https://www.googleapis.com/auth/drive.readonly"
  ],
  "credential": {
    "format": "google_service_account_json",
    "service_account_json": "{ \"type\": \"service_account\", \"private_key_id\": \"9a7b5c3d1e0f\", … }"
  }
}

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "2"

{
  "id": "990e8400-e29b-41d4-a716-446655440050",
  "canonical_id": "drive-reporting",
  "narrowing": "scope",
  "credential_summary": {
    "format": "google_service_account_json",
    "client_email": "reporting@acme-prod.iam.gserviceaccount.com",
    "key_id": "9a7b5c3d1e0f",
    "token_endpoint": "https://oauth2.googleapis.com/token",
    "fingerprint": "SHA256:t7Wq…43 characters…"
  },
  …
}
```

**Step 5 — 12:15:30: `report-reader` calls `docs.get` again.** The broker signs with the new key: the assertion carries `kid: 9a7b5c3d1e0f`. Google issues `ya29.…reader-3`, and the call succeeds.

**Step 6 — 12:16: Morgan checks the status once more.** The failure is gone:

```http
GET /api/services/google-workspace/service-accounts/drive-reporting/status HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "status": "ready",
  "failure_reason": null,
  "credential_expires_at": null,
  "last_token_request": {
    "succeeded_at": "2026-12-23T12:15:30Z",
    "failed_at": null,
    "failure_class": null
  }
}
```

**Observable result**: the agent was never denied for its grant and never received a token from a failed request. Morgan saw which account failed and why, without reading logs, and repaired it with one write.

### Journey 5 — a weak key is refused on the write (User Story 4, Scenario 4.1)

This journey uses the service `directory` that Morgan registered in Journey 2, step 2.

**Step 1 — Morgan submits an old 1024-bit RSA key.**

```http
POST /api/services/directory/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "legacy-automation",
  "kind": "jwt_bearer",
  "scopes": ["directory:read"],
  "credential": {
    "format": "private_key",
    "issuer": "svc-legacy",
    "subject": "svc-legacy",
    "audience": "https://idp.example.com/oauth2/token",
    "token_endpoint": "https://idp.example.com/oauth2/token",
    "algorithm": "RS256",
    "key_id": "2019-01",
    "private_key_pem": "-----BEGIN RSA PRIVATE KEY-----…synthetic RSA 1024…"
  }
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{ "error": "validation failed", "message": "credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key" }
```

**Observable result**: nothing is stored, the response repeats no part of the key, and no log record contains it.

## Requirements *(mandatory)*

### Functional Requirements

**Decision record**

- **FR-001**: A new ADR, written with status Accepted, MUST record this feature's decisions and MUST supersede in part: ADR `20261218-132438-agent-subject-token-exchange` decision 5, only in that a failed token request is a further difference between the delegation check and the exchange, decision 6, only in the reuse condition of FR-025 for accounts that narrow by requested scope, decision 11, only in the reason for accepting a result claimed across Grant Revisions, decision 7, only in that a Token Source may now sign, call a token endpoint and narrow, and decision 9, only its sentence that a service-account session is never renewed; ADR `20261125-154231-service-accounts-stored-jwt` decision 5 (the summary is no longer one shape) and decision 6 (stored status facts beside the derived status). It MUST state that the broker signs assertions only for presentation at a provider's token endpoint and stays no issuer for downstream services, that every other decision of those ADRs stays in force, and that spec 018's service-level Google credential is not used.

**Kinds, formats and credential validation**

- **FR-002**: The `jwt_bearer` kind MUST accept three credential formats: the unchanged `signed_jwt`, and the new `private_key` and `google_service_account_json`. The broker MUST accept a second kind, `client_credentials`, with the formats `client_secret` and `private_key_jwt`. Every credential MUST carry `format`. `kind` selects which credentials are accepted; a credential that does not belong to the stated kind MUST be refused. `kind` stays fixed after creation.
- **FR-003**: The `signed_jwt` format and its `use` member MUST stay exactly as step 1 defined them. `use: assertion` MUST stay refused.
- **FR-004**: A `private_key` credential MUST carry `issuer`, `subject`, `audience`, `token_endpoint`, `algorithm`, `key_id` and `private_key_pem`, each non-empty. `algorithm` MUST be `RS256` or `ES256`. `token_endpoint` MUST satisfy the rules the broker applies to a service's token endpoint URL.
- **FR-005**: A private key, in any credential of this feature, MUST be one unencrypted PEM-encoded key that parses as an RSA key of at least 2048 bits or as an EC key on curve P-256. An RSA key signs with RS256 only and a P-256 key with ES256 only; a stated `algorithm` that does not fit the key MUST be refused. An encrypted PEM, several PEM blocks, a public key, a certificate and any other key type MUST be refused. A size limit MUST be checked before parsing.
- **FR-006**: A `google_service_account_json` credential MUST carry `service_account_json`. It MUST pass the checks of spec 018 (size at most 32 KB before parsing, valid JSON, `type` equal to `service_account`, non-empty `client_email`, `private_key`, `token_uri` and `client_id`), its `private_key` MUST satisfy FR-005 as an RSA key, its `private_key_id` MUST be non-empty, and its `token_uri` MUST satisfy the same URL rules as FR-004. Members of the JSON that this feature does not use are stored unchanged and never interpreted.
- **FR-007**: A `client_credentials` credential MUST carry `format` and `client_id`. Format `client_secret` MUST carry `client_secret` and MAY carry `token_endpoint_auth_method`, which accepts `client_secret_basic` (the default) and `client_secret_post`. Format `private_key_jwt` MUST carry `private_key_pem` (FR-005) and `key_id` and no secret. A credential without `format`, with a member of the other format, or with another `token_endpoint_auth_method` MUST be refused.
- **FR-008**: Every refused write MUST store nothing, MUST leave an existing account unchanged, and MUST answer with a constant message per failed rule that names the member and never contains the submitted key, secret, JSON, or a part of them. Errors of the parsing libraries MUST NOT be returned or logged.
- **FR-009**: An update that carries a credential MUST replace the stored credential in place, whatever its format within the account's kind, recompute the summary and the derived narrowing, and raise the account version, as in step 1. An update without a credential MUST keep it. **(merged contract)**
- **FR-010**: The ceiling of an account of either kind MUST stay a non-empty list of unique, non-empty scopes, compared literally as a set. The broker MUST NOT compare the ceiling with anything inside the credential and MUST NOT ask the provider what the credential may obtain.

**What the administrator sees**

- **FR-011**: No response MUST contain a private key, a client secret, the Google JSON or a signed assertion. Every representation of an account MUST carry a credential summary:
  - `private_key`: format, issuer, subject, audience, token endpoint, algorithm, key ID and key fingerprint;
  - `google_service_account_json`: format, service-account e-mail, key ID (`private_key_id`), token endpoint and key fingerprint;
  - `client_secret`: format, client ID and authentication method (`client_secret_basic` or `client_secret_post`);
  - `private_key_jwt`: format, client ID, key ID and key fingerprint.
- **FR-012**: A key fingerprint MUST be computed from the public key only, MUST change whenever the key changes, and MUST be equal for equal keys. A client secret MUST have no fingerprint and no other derived value in any representation.
- **FR-013**: `narrowing` MUST be derived and not settable: `none` for `signed_jwt`, and a value meaning "by requested scope" for `private_key`, `google_service_account_json` and `client_credentials`.
- **FR-014**: The derived status of an account whose credential states no expiry MUST be `ready`, with `credential_expires_at` `null`. A failed token request MUST NOT change the derived status.
- **FR-015**: The status resource MUST show, for an account that has requested tokens, the time of the last successful token request and, when the most recent request failed, its time and failure class (FR-027). A success MUST clear the failure. When requests for one account overlap, the most recent request is the one whose outcome the broker determined last; an outcome determined earlier MUST NOT overwrite a later one. The resource shows the last recorded outcome: a request that yielded a token which the broker could not store, or which expired before release, records nothing. Replacing the credential MUST clear both. Recording these facts MUST NOT change the account's version, ETag or last-change time and MUST NOT be audited as an administrative change. They MUST NOT take part in any authorization decision or in the reuse rule.

**Token requests**

- **FR-016**: The Token Source interface of step 3 MUST stay as merged: a source receives the account and the effective scopes and returns the access token, its type, its expiry when known and the scopes the token carries; sources are registered by kind. The `jwt_bearer` source MUST serve all three formats, with `signed_jwt` behaving exactly as today, and a `client_credentials` source MUST be added. **(merged contract)**
- **FR-017**: A token request MUST be made only inside an exchange that passed every request-time check of step 3 (grant, staleness, coverage, link, ceiling, account status), and only when no reusable session exists. The delegation check MUST make no token request and MUST NOT read or decrypt a credential.
- **FR-018**: For `private_key` and `google_service_account_json` the broker MUST sign one assertion per token request and present it with the JWT-bearer grant of RFC 7523 §2.1. The assertion MUST be signed RS256 or ES256 as the key requires, MUST carry the key ID in its header, MUST carry issue and expiry times with a lifetime of at most one hour, and MUST carry a unique identifier.
  - `private_key`: issuer, subject and audience are the credential's; the request goes to the credential's token endpoint; the effective scopes travel as the `scope` request parameter.
  - `google_service_account_json`: the issuer is the service-account e-mail, the audience is the JSON's `token_uri`, there is no subject, and the effective scopes travel as the `scope` claim of the assertion; the request goes to `token_uri`.
- **FR-019**: For `client_credentials` the broker MUST request a token with the client-credentials grant of RFC 6749 §4.4 at the token endpoint of the account's service, with the effective scopes as `scope`, authenticated with the account's client ID and its secret in the configured way, or with a `private_key_jwt` client assertion signed with the account's key that names the client ID as issuer and subject, carries the key ID, and follows the audience and lifetime rules of the broker's existing client assertions. Before it sends the request, the broker MUST apply the URL rule of FR-004 to the service's token endpoint. The request MUST carry the service's authorization parameters as the broker's code exchange and refresh do, and for a discovery-backed service exactly one effective `resource`; when that value is missing or duplicated, or the token endpoint of such a service is not a public HTTPS URL, nothing is sent and the request fails as a configuration failure.
- **FR-020**: The scopes requested MUST be exactly the effective scopes of the request, sorted and without duplicates. The broker MUST NOT request the ceiling, a superset, or a default scope. When the effective scopes are empty, the request MUST carry no scope.
- **FR-021**: The broker MUST accept a token response only when it is a success with a body of bounded size that parses and carries a non-empty access token of type `Bearer`. It MUST NOT follow a redirect. It MUST bound the time of the request. It MUST discard a refresh token and every other member it does not use.
- **FR-022**: The scopes a token carries MUST be taken from the response's `scope` when it states one and MUST otherwise be the requested scopes. Scopes carried beyond the effective scopes MUST NOT fail the exchange and MUST be recorded as `excess_scopes` in its audit record. A stated `scope` that lacks a requested scope MUST fail the request as "provider response invalid".
- **FR-023**: The token request built for the JWT-bearer grant MUST be separable from how its assertion is produced, so that a later feature can present a stored JWT (`use: assertion`, #477) through the same request. This feature MUST NOT offer that.

**Sessions, reuse and renewal**

- **FR-024**: A token obtained by this feature MUST, when the provider stated its lifetime, be kept as the service-account session of (agent, service) under the rules of step 3, except for the reuse condition of FR-025: one per agent and service, encrypted under the service's context, bound to the account, the account version and the effective scopes it was requested for, never holding a refresh token. Reuse MUST compare the scopes requested, not the scopes the provider reported. **(merged contract)**
- **FR-025**: Renewal MUST happen on demand: an exchange that finds the session's token expired, or expiring within a fixed margin of 60 seconds, MUST obtain a new token and replace the session. A token whose lifetime the provider did not state MUST NOT be stored or reused for a later exchange; an existing session is left as it is. Background refresh and the sweep's refresh pass MUST keep selecting human sessions only; the sweep's removal rules for service-account sessions stay as in step 3. A `signed_jwt` session keeps today's rule: reused until the stated `exp`, never renewed.
- **FR-026**: A failed token request MUST leave the existing session as it is and MUST cache nothing. An expired token MUST never be handed out because a renewal failed.

**Failures**

- **FR-027**: A failed token request MUST be answered as a server error of the exchange with a diagnostic, never as a denial, a permit, or a human-path answer. The classes MUST be the existing ones:
  - provider unavailable: the endpoint is unreachable, times out, or answers `429` or `5xx`;
  - provider rejected the client: `invalid_client` or `unauthorized_client`;
  - provider rejected the request: any other `4xx`, including `invalid_scope` and `invalid_grant`;
  - provider response invalid: FR-021 or FR-022 is not met;
  - signing failed, with the dependency `signing`;
  - the credential cannot be decrypted or decoded, and the session cannot be encrypted or stored, as in step 3;
  - configuration: the credential of a `jwt_bearer` account or the service of a `client_credentials` account has no usable token endpoint when the request is made, or a discovery-backed service has no usable `resource` (FR-019);
  - token expired before release: a token the provider issued ran out before the broker handed it out. The existing detail `refreshed_token_expired` is used. `account_not_ready` stays for an expired stored JWT only.

  When the provider rejects the client or the request, or the configuration class applies, the diagnostic of an agent subject MUST name the service account as the recovery target.
- **FR-028**: The denials of step 3 MUST keep their meaning and codes. No new denial code is added. A request that reaches a token request has passed every denial; `account_kind_unsupported` stays for kinds this release does not offer, and `account_not_ready` stays for an account whose derived status is not `ready`.
- **FR-029**: The error body of a failed token request MUST carry a constant description. The provider's error code MAY be recorded in the audit record and in the diagnostic; the provider's free-text description, the response body, the assertion, the key and the secret MUST NOT appear in any response, log record, span or metric.

**Grant writes**

- **FR-030**: The advisory ceiling check at agent-grant writes (step 2) and the authoritative one at request time (step 3) MUST treat `client_credentials` with the literal grammar, as `jwt_bearer`. A linked account of a kind this release does not offer MUST stay refused. **(merged contract)**

**Audit and observability**

- **FR-031**: Service-account administration records (create, credential rotation, ceiling change, rename, delete) MUST carry the new summaries, previous and new on a change, under the rules of step 1. The key fingerprint is permitted only where `coding-standards/LOGGING.md` permits the stored-JWT fingerprint today; the standard's permitted-data table MUST be amended in the same change for every new summary value that it does not yet cover, and a value without such an entry MUST stay out of log records.
- **FR-032**: The exchange record of an agent subject MUST keep the members of step 3 and MUST, on a failed token request, name the service account, the failure class, the dependency and the provider's error code when one was returned. A successful token request MUST be recorded as today's `session.service_account.obtained` record with the account kind. Spans and metrics for token requests MUST follow `coding-standards/OPENTELEMETRY.md`: constant span names, the failure class as `error.type`, no principal, no client ID, no e-mail address, no scope value and no credential in a metric.

**Documentation**

- **FR-033**: The end-user documentation MUST describe the two kinds and the five credential formats, what each summary shows, how narrowing by requested scope works and what `excess_scopes` means, how renewal works, the failure classes and what an administrator does for each, and that the broker signs assertions for the provider's token endpoint only. The configuration and API references MUST be updated with the contract.
- **FR-034**: The documentation MUST contain Google Docs as the worked example, following Journey 1, and MUST state these provider facts: the service account sees only documents shared with it or placed in a Shared Drive it is a member of; it has no Drive storage of its own, so everything an agent creates must be created in a Shared Drive; the ceiling must list each Google scope literally, including a read-only scope beside the full one; acting as a user through domain-wide delegation is not offered; and Google's own audit log shows the service account, not the agent.

### Domain Model *(if applicable - document before API or database design)*

**Domain Entity Diagram**:

```mermaid
erDiagram
    ThirdpartyOAuth2Service {
        uuid id PK
        string token_endpoint
    }
    ServiceAccount {
        uuid id PK
        uuid service_id FK
        string canonical_id
        string kind "jwt_bearer or client_credentials"
        string_array scopes "ceiling"
        bytes credential "encrypted document"
        json credential_summary
        int version
        timestamp last_token_success_at
        timestamp last_token_failure_at
        string last_token_failure_class
    }
    Agent {
        uuid id PK
    }
    AccountLink {
        uuid agent_id FK
        uuid service_id FK
        uuid service_account_id FK
    }
    ServiceAccountSession {
        uuid id PK
        uuid agent_id FK
        uuid service_id FK
        uuid service_account_id FK
        int service_account_version
        string_array requested_scopes
        string_array scope "carried"
        timestamp access_token_expires_at
    }
    ThirdpartyOAuth2Service ||--o{ ServiceAccount : "holds"
    Agent ||--o{ AccountLink : "names"
    AccountLink }o--|| ServiceAccount : "selects"
    Agent ||--o{ ServiceAccountSession : "owns"
    ServiceAccountSession }o--|| ServiceAccount : "obtained from"
```

No entity is added. `ServiceAccount` gains a kind, four credential formats and three status facts. `ServiceAccountSession` is unchanged.

**Activity / Flow Diagram** (exchange for an agent subject after the request-time checks of step 3 have passed):

```mermaid
sequenceDiagram
    participant Gateway
    participant Broker
    participant Provider as Provider token endpoint

    Gateway->>Broker: token exchange with the agent's self token
    Broker->>Broker: grant, staleness, coverage, link, ceiling, status
    alt reusable session
        Broker-->>Gateway: cached token
    else no session, changed account or scopes, or token near expiry
        Broker->>Broker: decrypt credential, sign assertion if the kind needs one
        Broker->>Provider: token request with the effective scopes
        alt success
            Provider-->>Broker: access token, lifetime, scope
            Broker->>Broker: store session, re-check grant and link
            Broker-->>Gateway: token, lifetime, subject_category agent
        else failure
            Provider-->>Broker: error or no answer
            Broker-->>Gateway: server error with failure class
        end
    end
```

**Entities**:
- **Service Account**: unchanged identity and lifecycle. New: kind `client_credentials`; formats `private_key` and `google_service_account_json` within `jwt_bearer`; formats `client_secret` and `private_key_jwt` within `client_credentials`.
- **Service Account Session**: unchanged. Now renewed on demand for the formats that narrow by requested scope.

**Aggregates**:
- **ThirdpartyOAuth2Service** stays the consistency boundary of its service accounts (step 1).

**Value Objects**:
- **Credential Format** (existing): gains `private_key`, `google_service_account_json`, `client_secret` and `private_key_jwt`.
- **Signed Assertion** (new): a JWT the broker signs with an account's private key for one token request: the assertion of an Assertion Grant or the client assertion of `private_key_jwt`. Never stored, logged or returned. A stored `signed_jwt` is signed outside the broker and is not a Signed Assertion.
- **Assertion Grant** (new): the RFC 7523 §2.1 token request that presents an assertion and asks for the effective scopes.
- **Key Fingerprint** (new): digest of an account's public key in the Credential Summary. Distinct from the stored-JWT fingerprint, which is a digest of the token.
- **Narrowing** (existing): gains the value "by requested scope".
- **Token Request Failure Class** (new term for existing values): why a token request failed, in the classes of FR-027.
- **Last Token Request** (new): when the last token request of an account succeeded or failed, and its failure class (FR-015). Not the derived status.

**Domain Events**:
- No new typed domain event. The existing administration records and the exchange record carry the new facts (FR-031, FR-032).

The glossary of `ARCHITECTURE.md` and `AGENTS.md` MUST gain the new terms and MUST update Kind, Credential Format, Narrowing, Credential Summary, Token Source, Excess Access, Service Account Session, Service Account, Client assertion and GoogleServiceAccountKey.

### Configuration Requirements *(if applicable - document before implementation)*

- **CFG-001**: This feature adds no broker and no gateway configuration key. Token requests use the outbound settings (timeouts, proxy, trust) of the broker's existing calls to provider token endpoints. The assertion lifetime and the renewal margin are fixed values, not settings.
- **CFG-002**: If planning finds that the existing outbound settings cannot serve these calls, any new key MUST be added to `internal/ports/config.go`, the configuration reference, the examples and the Helm chart in the same change (Principle VII), and is an approval item.

### API Requirements *(if applicable - design before database)*

Changes are formalized in `api/admin/openapi.yaml` and approved by the maintainer before implementation (Principles IV and X). Member names below are proposals unless #478 fixes them.

- **API-001**: `ServiceAccountRequest.kind` and `ServiceAccount.kind` gain `client_credentials`.
- **API-002**: The write-only credential stays one `oneOf` discriminated by `format`, as merged. It gains `private_key` and `google_service_account_json` for kind `jwt_bearer` (members fixed by #478), and `client_secret` and `private_key_jwt` for kind `client_credentials` (FR-007). A format that does not belong to the stated kind is refused. The two `client_credentials` format names are proposals. **(merged contract)**
- **API-003**: `CredentialSummary` stays discriminated by `format` and gains one shape per new format (FR-011). **(merged contract)**
- **API-004**: `narrowing` gains one value for "by requested scope"; proposed name `scope`.
- **API-005**: `ServiceAccountStatus` gains an optional object for the last token request (proposed: `last_token_request` with `succeeded_at`, `failed_at`, `failure_class`). `status` and `failure_reason` keep their values and meaning.
- **API-006**: The validation-error examples gain one example per new rule (FR-004 to FR-007). The messages `credential.format must be signed_jwt` and `kind must be jwt_bearer` change to name the accepted values.
- **API-007**: The request-body limit of service-account writes stays 512 KiB; the Google JSON limit is 32 KB and a PEM limit is fixed in the contract (proposed: 16384 bytes).
- **API-008**: The Admin API version is raised by a minor version (proposed `4.5.0`): every change adds members or enum values. The End-User API changes only if the description of exchange failures for agent subjects needs the token-request classes; no member is added there.
- **API-009**: The Admin API description table of kinds and formats, and the API documentation under `docs/api/`, are updated with examples that agree with the journeys above.

### Database Requirements *(if applicable)*

- **DB-001**: Credentials of the new shapes are stored in the existing encrypted credential column as a credential document discriminated inside the ciphertext, as ADR `20261125-154231-service-accounts-stored-jwt` decision 4 prepared. The summary column holds the new summaries. No migration is needed for kinds and formats: the set of kinds is enforced in the domain. **(merged contract)**
- **DB-002**: One numbered, atomic up/down migration after `065` adds the nullable facts of FR-015. Writing them MUST NOT touch the account's version or last-change time. Its down direction drops them and changes no account.
- **DB-003**: Service-account sessions need no schema change.
- **DB-004**: Every new or changed repository operation is tested against PostgreSQL with the production migrations, in both directions for a migration.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Every step fails closed. A failure to decrypt, parse, sign, send, receive or store is a server error of the exchange. It is never a permit, never a fallback to another account, another credential, an earlier token or the human path, and never an empty or default token.
- **SR-002**: Private keys, client secrets and the Google JSON are encrypted under the owning service's context with no plaintext fallback, decrypted only for a token request inside an exchange that passed every check, held in memory no longer than that operation needs, with one exception: an administrator's update that submits a `client_secret` credential with an otherwise equal summary decrypts the stored credential to compare the two secrets in constant time. They are never written to a log record, span, metric, error message, response or audit record, whole or in part.
- **SR-003**: A signed assertion and a provider access token are credentials under `coding-standards/LOGGING.md`. Neither appears in any signal. An assertion is sent only to the token endpoint it was made for, and is never reused, stored or returned to a caller. Token requests use TLS, and certificate verification cannot be switched off for them. Plain HTTP is possible only where the URL rule of FR-004 allows it: for a loopback host, and for another host only under the existing development setting `security.skip_thirdparty_https_validation`, which is off by default.
- **SR-004**: No custom cryptography (Principle III). Key parsing, signing and fingerprinting use Go `crypto/*` and the broker's existing JOSE library. Only RS256 with RSA of at least 2048 bits and ES256 with P-256 are offered; there is no algorithm negotiation and no `none`.
- **SR-005**: The broker never asks a provider for more than the effective scopes of the request, and those never exceed the ceiling, checked on every request before any credential is read.
- **SR-006**: A token obtained for one agent is never served to another agent, and a token obtained from one account version or for one scope set is never served by the broker for another (step 3 SR-005). The gateway's bounded race of step 3 decision 11 stays accepted.
- **SR-007**: Token endpoints are administrator-supplied. They pass the URL rules of FR-004 on the write, and the service endpoint of a `client_credentials` account passes them again before every request; requests to them do not follow redirects, are bounded in time and in response size, and send credentials only to the endpoint that was stored with or for the account.
- **SR-008**: Text a provider returns is untrusted. Only the provider's error code, checked against the registered OAuth error codes or truncated to a fixed length, may reach a log record; descriptions and bodies do not.
- **SR-009**: The delegation check never decrypts a credential, never signs and never calls a provider (step 3 SR-004).
- **SR-010**: Signature verification rules of Principle I are untouched: the broker verifies client assertions, actor tokens and signed subjects as before. Signing an assertion verifies nothing and authenticates nobody to the broker.
- **SR-011**: Every token request outcome and every administrative change is audited as FR-031 and FR-032 require. No principal and no credential enters a metric.

### Key Entities *(include if feature involves data)*

- **Service Account**: the machine credential with its kind, ceiling, version, summary and status; now also a private key, a Google key file or a client registration.
- **Credential Summary**: what an administrator sees instead of the secret; one shape per credential.
- **Service Account Session**: the provider token obtained for one agent at one service; now renewed on demand.
- **Token request**: the outbound call that turns a credential and the effective scopes into a provider token; not stored.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An administrator registers a Google service-account key file and links an agent in under 5 minutes, and the agent's first request through the gateway succeeds without any further setup in the broker.
- **SC-002**: In every exchange for a credential the broker signs or presents, the provider is asked for exactly the scopes the agent's grant covers at that service: 100% of recorded token requests in the acceptance tests.
- **SC-003**: Two agents that share one account never receive each other's token: 0 occurrences across all acceptance and concurrency tests.
- **SC-004**: An agent that calls continuously for 3 hours through a provider issuing one-hour tokens is never handed an expired token and causes no more than one token request per renewal.
- **SC-005**: 100% of invalid credentials in the validation scenarios are refused on the write, with a message that names the rule and with no secret material in any response or log record.
- **SC-006**: For each failure class, an operator can tell from the exchange's audit record alone which service account failed and whether to look at the provider, the credential or the broker; no failed token request yields a token or a consent link.
- **SC-007**: A scan of all log records, spans and metrics produced by the acceptance tests finds no private key, client secret, Google JSON, signed assertion or provider access token.
- **SC-008**: An administrator following the Google Docs example reaches a first successful read and a first successful create in a Shared Drive without consulting material outside the documentation.

## Assumptions

- The agent-subject path of step 3 is merged and in effect; this feature changes nothing before the Token Source is called and nothing in the response shape.
- A provider's token endpoint for the `client_credentials` kind is the token endpoint of the service the account is attached to, including one the broker learned through discovery.
- The assertion lifetime is a fixed five minutes, as for the broker's existing client assertions; the renewal margin is a fixed 60 seconds.
- The broker adds no backoff of its own after a failed token request. Concurrent requests share one attempt, and the gateway's existing exchange cooldown bounds repeated attempts.
- A PEM key may be in PKCS#8, PKCS#1 (RSA) or SEC1 (EC) form, as provider consoles issue them.
- The summary values `issuer`, `subject`, `audience`, `client_id` and `client_email` identify machines, not people. If a deployment puts a person's identifier there, the logging standard's rules for principals apply, and planning decides the rendering with the standard's owner.
- The E2E tests use a mock token endpoint reachable under the URL rules that test configuration allows for a service's token endpoint.
- Out of scope: `use: assertion` for a stored JWT and keyless accounts (#477); the one-time administrator sign-in (#474); GitHub Apps (#476); service-account context in the token-exchange policy (#713); the usable/stale status of agent grants in the admin API (#767), which reuses step 3's denial codes and gains none from this feature; a strict mode that refuses excess scopes; domain-wide delegation; background renewal; the admin UI.
