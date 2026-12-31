# Feature Specification: Decouple the Credential Lifecycle of Services and Service Accounts from Entity Updates

**Feature Branch**: `jb/serene-sagan-jafjhx`

**Created**: 2026-12-13

**Status**: Approved on 2026-12-23 by a core maintainer in pull request #737 (`adrs/20261223-153900-separate-credential-writes.md`, Confirmation)

**Input**: Issue #694, "Rework Admin API to decouple service credential lifecycle from PUT /api/services/{service-id}", and its scope comment that adds service accounts and asks for one symmetric rule.

> Rework Admin API to decouple service and service-account credential lifecycle from regular entity update.

Today one Admin API request both configures a third-party service and replaces its client secret. A routine update of an icon, a scope or a label runs through the write path for secrets. The read response shows `"client_secret": "REDACTED"`, and a write accepts that text as a new secret. Service accounts mix their ceiling and their stored JWT in the same way. This feature gives secret material its own write, so that a configuration update can never change a credential.

## Clarifications

### Session 2026-12-13

Answered from issue #694 and its scope comment.

- Q: Are service accounts in scope? → A: Yes, in the same Admin API major version, so that clients take one breaking change (#694 scope comment). Recorded in User Story 5, FR-019 to FR-023.
- Q: Is this a services-only correction? → A: No. The decision is one rule for every Admin API entity that holds secret material (#694 scope comment, "symmetric rule"). Recorded in FR-001 to FR-004.
- Q: Does the placeholder `"REDACTED"` stay in read responses? → A: No. Reads show non-secret credential metadata and no placeholder, and every write that can carry a secret refuses the literal `"REDACTED"` (#694, Proposed Direction 3). Recorded in FR-003, FR-004, FR-015.
- Q: Does a Google-flavor service still need its JSON key on each update? → A: No. Its configuration updates are decoupled from the key (#694, Proposed Direction 1). Recorded in FR-006, User Story 1 Scenario 2.
- Q: Is optimistic concurrency part of the feature? → A: Yes. The credential write supports `If-Match`, and a configuration write and a credential write cannot overwrite each other (#694, Proposed Direction 2). Recorded in FR-024 to FR-027.
- Q: Which invariants stay unchanged? → A: Encryption under the `service_id` context, established-identity tracking (`upstream_client_id`, `credential_source_transitioned`), and credential-free logs and telemetry (#694, Constraints). Recorded in SR-001 to SR-006.
- Q: Does the feature add ETag support to agents, capability groups or permission sets, or verify credentials against the provider? → A: No. Both are separate tickets (#694 scope comment; #695). Recorded in Out of Scope.

### Session 2026-12-13 (maintainer answers)

Issue #694 does not decide these points. The maintainer answered them on 2026-12-13.

- Q: What does a configuration write do when it changes the issuer or the resolved token endpoint of a service that holds a stored client secret? → A: It answers `409` and changes nothing. The credential write supplies the secret again and can name the new issuer and endpoints, so that both change in one atomic write. A stored secret never goes to a new destination unless the operator supplies it again. Recorded in FR-009, FR-013, User Story 2 Scenario 6, User Story 3 Scenario 7.
- Q: Do create requests still accept the first credential? → A: Yes. `POST /api/services` and `POST .../service-accounts` stay atomic, and a service or service account always holds a valid credential. There is no state without a credential and no `DELETE` on the credential resource. Recorded in FR-002, FR-016, Assumptions.
- Q: Where do in-place conversions go that change which secret material a service holds? → A: A conversion that needs operator secret material (to an operator-supplied client, to or from Google flavor) is made by the credential write. The configuration write answers `409` for such a conversion. A request to convert to a discovery-backed client keeps its present rules on the configuration write and is refused with `409` when the service holds a stored operator secret. Recorded in FR-010, FR-014, User Story 2 Scenarios 7, 8 and 11, User Story 3 Scenarios 8 to 9.

### Session 2026-12-14

- Q: Must every service credential write state the complete credential, or may a body that carries only a new `client_secret` rotate the secret and keep the rest? → A: Complete statement only. Every write states `credential_source`, the client ID where the mode has one, and a non-empty secret where the mode needs one. A body with only a secret answers `400`. Recorded in FR-011, User Story 3 Scenario 10, Edge Cases.
- Q: On `POST /api/services`, does the first credential move into a nested `credential` member, or stay as top-level members? → A: Nested. Create, the credential write and the read response use one credential shape, and top-level credential members are refused on every service write. Recorded in FR-033, FR-034, API-003, User Story 2 Scenario 9, User Story 3 Scenario 13, Journey 5.
- Q: Does a credential write require `If-Match`, or is the header optional? → A: Required, for services and for service accounts. A credential write without it answers `428` and changes nothing; a stale value answers `412`. Recorded in FR-024, User Story 6 Scenarios 1, 3 and 4, API-002, Edge Cases, Assumptions.
- Q: What does a read show so that an operator can recognise the client secret or Google key a service holds? → A: Whether a secret is stored and when the credential last changed, with the client ID. No digest or fingerprint of a client secret or Google key, and no other value read from a Google key. Recorded in FR-018, SR-005, User Story 4 Scenario 1.
- Q: What does a configuration write do when the read-only `credential` block echoed in its body differs from the stored credential state? → A: It answers `409`, names the credential resource and changes nothing. A block that equals the stored source, registration, authentication method and client ID is accepted and never applied. `secret_stored`, `managed_by` and `changed_at` are not compared. Recorded in FR-008, User Story 2 Scenario 10, User Story 6 Scenarios 2 and 6, Edge Cases.

### Session 2026-12-14 (analysis remediation)

The maintainer confirmed these points on 2026-12-14.

- Q: Does this feature add an in-place conversion from a manual service without a stored operator secret to a discovery-backed client? → A: No. The configuration write keeps its present rules for that request and adds only the `409` for a service that holds a stored operator secret. Recorded in FR-010, User Story 2 Scenario 7 (plan Review Item SPEC-DISCOVERY).
- Q: What does a configuration write do when it removes `discovery.resource_url` from a discovery-backed service? → A: It answers `409`, names the credential resource and changes nothing. Leaving discovery management needs an operator credential, and only the credential write accepts one. Recorded in FR-010 (c), FR-014, User Story 2 Scenario 11, Edge Cases (plan Review Item DEC-LEAVE-DISCOVERY).
- Q: Does a service write that repeats the stored state keep the ETag? → A: No. The broker does not compare a service configuration write or a service secret with the stored state, so each accepted service write increments the ETag. Only a refused request and a service-account write that changes nothing keep it. Recorded in FR-025, Edge Cases.

### Session 2026-12-16 (review of pull request #737)

The reviews of pull request #737 found these points. The answers below are proposals. The maintainer confirms or corrects each one with the plan's Review Items (named in brackets) before implementation.

- Q: The broker selects a filesystem service's credential files by its `canonical_id`, and the configuration write owns `canonical_id`. Can a rename switch the credential in effect? → A: No. A configuration write answers `409` when it changes the `canonical_id` of a filesystem service, and when it changes the Token Destination of a filesystem service, because the mounted secret is operator-supplied too. The credential write with source `filesystem` can state a new `canonical_id` and a new destination, so that the binding and the destination change in one atomic write with `changed_at` and an audit record. Recorded in FR-009, FR-013, FR-035, User Story 2 Scenario 12, User Story 3 Scenario 15, Edge Cases [FS-BINDING].
- Q: A configuration write that changes the issuer of a discovery-backed DCR service registers a new client. Does the feature keep that? → A: Yes, as the one stated exception to FR-006. The client was issued to the broker, not supplied by an operator. The new client ID, its secret and `changed_at` are committed in the same conditional statement as the configuration, and the ETag advances once. A refused or failed registration leaves the active configuration, previous client, `changed_at` and ETag unchanged while preserving the ADR 040 status-only discovery failure record. The write keeps the present `service.thirdparty.discovered_service_updated` record and writes no `credential_changed` record. Recorded in FR-006, FR-029, FR-036, DB-004, User Story 1 Scenario 7 [DEC-DCR-REREG].
- Q: The ETag holds only the version, and a canonical name can be given to a new entity that starts at version 1. Can a pending credential write with an old `If-Match` replace the credential of the new entity? → A: No. A credential write addresses the service, and the service account, by UUID. A canonical ID in the path of a credential write answers `400`. The read of the credential resource still accepts both. Recorded in FR-037, User Story 6 Scenario 7 [CRED-WRITE-UUID].
- Q: How does an operator leave Google flavor? → A: With one credential write that states the target `oauth2_flavor` and the complete target credential, and the `issuer_uri` and `endpoints` that the target uses, for every target mode. Flavor, destination and credential change together; a refused write leaves the Google configuration usable. Recorded in FR-013, FR-014, FR-017, User Story 3 Scenario 14 [GOOGLE-LEAVE].
- Q: What does a configuration write do with an omitted `oauth2_flavor`? → A: It keeps the stored flavor. It no longer infers the flavor from the token endpoint, so a Google-flavor service is not refused for an omitted flavor. Recorded in FR-005, User Story 1 Scenario 2 [FLAVOR-OMIT].
- Q: A new Google key can define another token endpoint on the same host. Is that endpoint stored with the key? → A: Yes. Each accepted credential write that carries a Google key stores the key-defined client ID and token endpoint in the same statement as the key, also when the request names no flavor and no endpoints, and preserves a valid explicit nonempty issuer (deriving the issuer from `token_uri` when empty). Recorded in FR-017, User Story 3 Scenario 2.

### Session 2026-12-30 (review of pull request #737)

The maintainer confirmed these answers.

- Q: A service has a stored `discovery.metadata_url`, and a credential write names a new issuer. Which endpoints receive the new secret? → A: The endpoints that the request states. They win over discovery. The stored metadata document describes the previous issuer, so a new `issuer_uri` without `endpoints` answers `400` for such a service. A configuration write corrects `metadata_url` afterwards. Recorded in FR-013, User Story 3 Scenario 16, Edge Cases.
- Q: A service was created while its issuer was unavailable, so it has no endpoints. Does a rotation fill them? → A: Yes. A credential write that states no destination runs endpoint discovery when discovery is enabled and no token endpoint is stored. When discovery fails, the write succeeds and the endpoints stay empty. Recorded in FR-017, User Story 3 Scenario 17.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Update a service's configuration without touching its credential (Priority: P1)

A platform operator changes the icon, scopes, labels or endpoints of many services with a script. For non-discovery services, the script reads each service, changes one member and sends the result back (sending the read `ETag` in `If-Match` when `protected_resources` is present); for discovery-backed services, it omits the read-only `endpoints` and `discovery.client_method` members as required by `040-protected-resource-discovery-and-dcr`. The operator does not have the client secrets at hand and must not need them. Whatever the script sends, each service keeps the credential it had (except the broker-issued DCR re-registration of FR-036).

**Why this priority**: This is the routine operation that damages production credentials today. It delivers the main value alone: configuration work stops being a risk to secrets.

**Independent Test**: Read a stored confidential service, change its icon in the response body, send the body back unchanged otherwise, and connect a user through the provider. The update succeeds and the provider still receives the original client ID and secret.

**Acceptance Scenarios**:

1. **Given** a stored static confidential service, **When** an operator reads it, changes `icon_svg` in the response body and sends that body as the configuration write (with the read `ETag` in `If-Match` when the response carries `protected_resources`), **Then** the broker answers `200`, the response reports the same credential metadata with the same `changed_at`, and the next token request to the provider uses the original client ID and secret.
2. **Given** a Google-flavor service, **When** an operator sends a configuration write that adds a scope and carries no JSON key and no `oauth2_flavor`, **Then** the broker answers `200`, the flavor stays `google`, and the next token request to the provider authenticates with the original key.
3. **Given** a filesystem service, **When** an operator sends a configuration write that changes `display_name`, **Then** the broker answers `200`, the credential source stays `filesystem`, and the broker reads no credential file for this request.
4. **Given** a CIMD public service, **When** an operator sends a configuration write that states no registration and no authentication method, **Then** the broker answers `200` and the service keeps registration `cimd`, method `none` and its hosted client identifier URL.
5. **Given** a discovery-backed service, **When** an operator sends a protected-resource refresh without a changed issuer, **Then** the broker answers `200` and keeps the discovery-selected client and its stored secret, as before this feature.
6. **Given** a stored static confidential service, **When** an operator sends a configuration write that replaces `metadata` labels only, **Then** the service ETag changes and the credential metadata, including `changed_at`, does not.
7. **Given** a discovery-backed service with a confidential DCR client and no user sessions, **When** an operator sends a configuration write that changes its issuer, **Then** the broker answers `200`, registers a new client, and reports the new client ID, `managed_by: discovery` and a new `changed_at`; the ETag changes once, and the next token request uses the new client. This is the one configuration write that changes a credential: the client was issued to the broker (FR-036).

---

### User Story 2 - A configuration write refuses credential material (Priority: P1)

An operator uses a tool written for the old contract, or pastes a secret into the wrong request. The broker refuses the request, says where credentials belong, and changes nothing. A mistake of this kind is visible at once and does no damage.

**Why this priority**: Without the refusal, an old client would either overwrite a secret or believe that it had rotated one. The refusal is the safety property of the feature.

**Independent Test**: Send configuration writes that carry `client_secret` with a real value, with `"REDACTED"`, with `null` and with an empty string. Each answers `400`, the service ETag is unchanged, and the provider still receives the original secret.

**Acceptance Scenarios**:

1. **Given** a stored static confidential service, **When** a configuration write carries a non-empty `client_secret`, **Then** the broker answers `400`, names the credential resource in the message, and the service, its credential and its ETag are unchanged.
2. **Given** the same service, **When** a configuration write carries `"client_secret": "REDACTED"`, **Then** the broker answers `400` and nothing changes.
3. **Given** the same service, **When** a configuration write carries `client_secret` as `null` or as an empty string, **Then** the broker answers `400` and nothing changes.
4. **Given** any service, **When** a configuration write carries a top-level `client_id`, `credential_source`, `client_registration` or `token_endpoint_auth_method`, **Then** the broker answers `400`, names the credential resource, and nothing changes.
5. **Given** any refused request above, **When** the operator reads the error, **Then** it names the refused member and does not contain the submitted value or any part of it.
6. **Given** a stored static confidential service, **When** a configuration write changes `issuer_uri` or results in a different resolved token endpoint, **Then** the broker answers `409` with the message `issuer_uri or token_endpoint change requires a credential write`, and the service, its credential and its ETag are unchanged.
7. **Given** a stored static confidential service, **When** a configuration write adds `discovery.resource_url` to convert it to a discovery-backed client, **Then** the broker answers `409` before any discovery traffic, and nothing changes.
8. **Given** a standard-flavor service, **When** a configuration write sets `oauth2_flavor` to `google`, or a Google-flavor service is set to another flavor, **Then** the broker answers `409`, names the credential resource, and nothing changes.
9. **Given** no service named *Atlas Files*, **When** a create request carries a top-level `client_id`, `client_secret`, `credential_source`, `client_registration` or `token_endpoint_auth_method`, **Then** the broker answers `400`, names the `credential` member, and creates no service.
10. **Given** a stored static confidential service, **When** a configuration write carries a `credential` block whose `token_endpoint_auth_method`, `credential_source`, `client_registration` or `client_id` differs from the stored state, **Then** the broker answers `409`, names the credential resource, and the service, its credential and its ETag are unchanged.
11. **Given** a discovery-backed service, **When** a configuration write removes `discovery.resource_url` to leave discovery management, **Then** the broker answers `409` with the message `leaving discovery management requires a credential write; use PUT /api/services/{service-id}/credential`, and the service, its discovery-selected client and its ETag are unchanged.
12. **Given** a filesystem service with canonical ID `files-a`, bound to one credential file pair, and a second binding `files-b`, **When** a configuration write changes `canonical_id` to `files-b` or to an unbound ID, or changes the token endpoint, **Then** the broker answers `409`, names the credential resource, reads no credential file, and the service, its ETag and the client ID and secret that the provider receives on the next token request are those of `files-a`. A configuration write that keeps the canonical ID and changes only `display_name` answers `200`.

---

### User Story 3 - Rotate or change a service credential through its own resource (Priority: P1)

The provider issues a new client secret, or the operator moves a service to mounted credential files, to a public client or to another client identity. The operator states the complete resulting credential in one request to the service's credential resource. The broker replaces the credential in one atomic step and leaves the configuration as it is.

**Why this priority**: Stories 1 and 2 remove the old way to rotate a secret. Without this story a secret could not be rotated at all.

**Independent Test**: Send a credential write with a new secret, then read the service. The configuration is unchanged, `changed_at` is new, the ETag is new, and the provider receives the new secret on the next token request.

**Acceptance Scenarios**:

1. **Given** a stored static confidential service, **When** an operator sends a credential write that states source `stored`, the same `client_id` and a new non-empty `client_secret`, **Then** the broker answers `200` with credential metadata and no secret, the ETag and `changed_at` change, every configuration member is unchanged, and the next token request to the provider uses the new secret, both for a new connection and for the refresh of a session that was established before the rotation.
2. **Given** a Google-flavor service, **When** an operator sends a credential write with a new JSON key whose `token_uri` names another path on the same host, and no flavor and no endpoints, **Then** the broker answers `200`, reports the client ID read from the new key, a read of the service shows the token endpoint of the new key, and the next token request goes to that endpoint and authenticates with the new key.
3. **Given** a stored static confidential service with a canonical ID, **When** an operator sends a credential write that states source `filesystem` and no inline member, **Then** the broker answers `200`, the stored client ID and secret are removed in the same step, and the response reports source `filesystem` with `secret_stored: false`.
4. **Given** a filesystem service, **When** an operator sends a credential write that states source `stored`, a `client_id` and a non-empty `client_secret`, **Then** the broker answers `200` and the service uses the stored credential; the same write without either member answers `400` and changes nothing.
5. **Given** a stored static confidential service, **When** an operator sends a credential write that states `token_endpoint_auth_method: none` and a `client_id`, **Then** the broker answers `200`, the stored secret is erased, and the response reports `secret_stored: false`.
6. **Given** a static service, **When** an operator sends a credential write that states registration `cimd` with method `private_key_jwt` or `none`, **Then** the broker answers `200`, assigns the hosted client identifier URL and removes a stored secret; the reverse write needs an operator `client_id`, and a non-empty `client_secret` for a confidential client.
7. **Given** a stored static confidential service whose provider moved its token endpoint, **When** an operator sends a credential write that carries the secret again and names the new `issuer_uri` and `endpoints`, **Then** the broker answers `200` and the new destination and the supplied secret take effect together; no state exists in which the previous secret is paired with the new destination.
8. **Given** a discovery-backed service, **When** an operator sends a credential write with an operator `client_id` and `client_secret`, **Then** the broker answers `200`, the service leaves discovery management and uses the operator client, and the session and audience preconditions of `040-protected-resource-discovery-and-dcr` apply as they do to a manual conversion today.
9. **Given** a standard-flavor service, **When** an operator sends a credential write that states `oauth2_flavor: google` and a JSON key, **Then** the broker answers `200` and the service is a Google-flavor service whose client ID comes from the key.
10. **Given** any service, **When** a credential write carries `"client_secret": "REDACTED"`, omits the secret where the stated mode needs one, or carries only a secret without `credential_source` and the client ID, **Then** the broker answers `400` and the stored credential, `changed_at` and ETag are unchanged.
11. **Given** any service, **When** a credential write states a combination that the registration and authentication rules do not allow (for example `static` with `private_key_jwt`, or `filesystem` with an inline member), **Then** the broker answers `400` and nothing changes.
12. **Given** an unknown service identifier, **When** an operator reads its credential resource (by unknown UUID or unknown canonical ID), or writes it by unknown UUID with a well-formed `If-Match`, **Then** the broker answers `404` with the API error envelope. (A canonical ID on the write answers `400` per FR-037.)
13. **Given** no service named *Atlas Files*, **When** an operator creates it with a `credential` member that states a stored confidential client with a client ID and a secret, **Then** the broker answers `201` with the `credential` block (`secret_stored: true`, `changed_at` at the time of the request) and no secret, and the next token request to the provider uses the supplied client ID and secret.
14. **Given** a Google-flavor service, **When** an operator sends a credential write that states `oauth2_flavor: standard`, source `stored`, a `client_id`, a non-empty `client_secret`, and a new `issuer_uri` and `endpoints`, **Then** the broker answers `200`, the flavor, destination and credential change together with one ETag change, the other configuration members are unchanged, and the next token request goes to the new endpoint with the new client; the same write without `endpoints` answers `400`, and the service stays a usable Google-flavor service.
15. **Given** a filesystem service with canonical ID `files-a`, **When** an operator sends a credential write that states source `filesystem` and `canonical_id: files-b`, **Then** the broker answers `200`, the service has canonical ID `files-b`, `changed_at` and the ETag change, and the next token request uses the file pair bound to `files-b`.
16. **Given** a stored static confidential service with endpoint discovery and a stored `discovery.metadata_url` of its present provider, **When** an operator sends a credential write that carries a secret and names the `issuer_uri` and `endpoints` of a new provider, **Then** the broker answers `200`, stores the stated endpoints, and the next token request sends the new secret to the new provider and none to the previous one; the same write without `endpoints` answers `400` and changes nothing; a later configuration write that names the metadata document of the new provider answers `200`.
17. **Given** a stored static confidential service with endpoint discovery that was created while its issuer was unavailable and has no endpoints, **When** the issuer is available and an operator sends a credential write that states source `stored`, the `client_id` and a new `client_secret` and no destination, **Then** the broker answers `200`, a read of the service shows the discovered endpoints, the other configuration members are unchanged, and the next token request uses the new secret.

---

### User Story 4 - Read credential state without a placeholder (Priority: P2)

An operator or an inventory job reads services to see how each one authenticates and when its secret last changed. The response says so in plain, non-secret terms. Nothing in it looks like a value that could be sent back as a secret.

**Why this priority**: The placeholder is what invites the read-modify-write mistake. Removing it also gives operators a way to confirm a rotation without a secret.

**Independent Test**: Read one service of each credential mode, alone and in the list. No response contains `client_secret` or the text `REDACTED`, and each contains a `credential` block that describes the mode.

**Acceptance Scenarios**:

1. **Given** a stored static confidential service, **When** an operator reads it, **Then** the response has no `client_secret` member and no `REDACTED` text, and its `credential` block reports source `stored`, registration `static`, the client ID, `secret_stored: true`, `managed_by: operator` and `changed_at`.
2. **Given** services of every credential mode, **When** an operator lists services, **Then** each entry carries the same `credential` block as its single read, and no entry contains secret material or a placeholder.
3. **Given** a filesystem service, **When** an operator reads it, **Then** the `credential` block reports source `filesystem` and `secret_stored: false`, and contains no client ID, file path or file value.
4. **Given** a discovery-backed DCR service, **When** an operator reads it, **Then** the `credential` block reports `managed_by: discovery` and the discovery-selected client ID and method, and no secret.
5. **Given** any service, **When** an operator reads its credential resource, **Then** the answer is the same `credential` block with the service's strong ETag.
6. **Given** a service whose credential was set before this feature (`changed_at` is `null`), **When** an operator reads it and a user connects through the broker without any operator action, **Then** `changed_at` is `null` and the provider authenticates the original client ID and secret; after the next credential write, `changed_at` states that write's time.

---

### User Story 5 - Service accounts follow the same rule (Priority: P2)

An administrator changes the ceiling, the name or the labels of a service account without the stored JWT at hand, and replaces the JWT through the account's credential resource when its issuer hands over a new one.

**Why this priority**: Service accounts have the same coupling as services. Delivering both in one major version means that clients change once.

**Independent Test**: Update an account's ceiling with a request that carries no credential; the fingerprint is unchanged. Send a new JWT to the account's credential resource; the fingerprint changes and the ceiling does not.

**Acceptance Scenarios**:

1. **Given** a `ready` service account, **When** an administrator sends a configuration write that changes `scopes`, `canonical_id` or `metadata`, **Then** the broker answers `200`, the change is applied, and `credential_summary` with its fingerprint is unchanged.
2. **Given** a service account, **When** a configuration write carries a `credential` member with any value, **Then** the broker answers `400`, names the account's credential resource, and the account and its ETag are unchanged.
3. **Given** a `ready` service account, **When** an administrator sends a valid new `signed_jwt` credential to the account's credential resource, **Then** the broker answers `200` with the new summary; the account keeps its ID, name, ceiling and metadata; its ETag changes; and the previous JWT is no longer stored.
4. **Given** a service account, **When** a credential write carries a JWT that breaks a rule of `20261125-154231-service-accounts-stored-jwt` (form, `alg`, size, expiry), **Then** the broker answers `400` and the stored credential, summary and ETag are unchanged.
5. **Given** a service account whose stored JWT still passes validation at request time, **When** a credential write repeats that JWT exactly, **Then** the broker answers `200` with the unchanged summary and the same ETag. (Repeating an expired stored JWT fails expiry validation and answers `400`.)
6. **Given** a service account, **When** an administrator reads its credential resource, **Then** the answer is the account's credential summary with the account's strong ETag, and no JWT.
7. **Given** an account whose status is `failed` because its JWT expired, **When** an administrator sends a valid new JWT to the credential resource, **Then** its status becomes `ready`.
8. **Given** an unknown account identifier on a service, **When** its credential resource is read (by unknown UUID or unknown canonical ID), or written by unknown service and account UUIDs with a well-formed `If-Match`, **Then** the broker answers `404` with the API error envelope. (A canonical ID on the write answers `400` per FR-037.)

---

### User Story 6 - Concurrent configuration and credential changes do not overwrite each other (Priority: P2)

One operator rotates a secret while a script updates labels on the same service. Both changes survive, or one of the two requests is refused whole and changes nothing. Neither restores what the other replaced.

**Why this priority**: The split is only safe if the two writes are independent under concurrency. This is an acceptance criterion of #694.

**Independent Test**: Read a service, rotate its secret, then send a configuration write built from the earlier read. The rotation is still in effect.

**Acceptance Scenarios**:

1. **Given** a service whose current ETag is `"8"`, **When** a credential write carries `If-Match: "7"`, **Then** the broker answers `412` and nothing changes; the same write without `If-Match` answers `428` and changes nothing; with `If-Match: "8"` it is carried out.
2. **Given** an operator read a service before a rotation of its secret that kept the mode and client ID, **When** the operator sends a configuration write built from that earlier read, with the earlier `credential` block, a changed `display_name`, no `protected_resources` and no `If-Match`, **Then** the broker answers `200`, the new display name and the rotated credential are both in effect, `changed_at` still states the rotation, and the next token request uses the rotated secret; the same body with `protected_resources` and the `If-Match` of the earlier read answers `412`, and nothing changes.
3. **Given** an operator read a service's credential before a configuration write changed its scopes, **When** the operator sends a credential write with the ETag of that earlier read, **Then** the broker answers `412`; after a new read, the same write with the current ETag stores the new credential and keeps the changed scopes.
4. **Given** a service account whose current ETag is `"3"`, **When** a credential write carries `If-Match: "2"`, **Then** the broker answers `412` and the account is unchanged; the same write without `If-Match` answers `428` and the account is unchanged.
5. **Given** a credential write that is refused for any reason, **When** the service or account is read, **Then** its credential, configuration and ETag equal the state before the request.
6. **Given** an operator read a service before a credential write changed it from a confidential to a public client, **When** the operator sends a configuration write built from that earlier read, **Then** the broker answers `409`, and the service stays a public client with its configuration unchanged.
7. **Given** an operator read service account `bot-a` (or a service) at version 1 by its canonical ID, and another operator then renamed it and created a new entity with the old canonical ID, which also has version 1, **When** the first operator sends a credential write with `If-Match` of version 1, **Then** a write addressed by the canonical ID answers `400` and changes nothing; a write addressed by the UUID of the entity that was read answers `412` and changes nothing, and the new entity keeps its credential; after a new read, the write with the current ETag succeeds.

---

### User Story 7 - Credential changes leave a credential-free audit trail (Priority: P3)

A security reviewer asks who changed a service's credential and when, and wants to see that routine configuration work did not.

**Why this priority**: The trail makes the separation checkable after the fact. It builds on the existing domain event ledger and blocks nothing else.

**Independent Test**: Rotate a secret, send a refused credential write and send a configuration write. The ledger shows one accepted credential change, one refusal and no credential change for the configuration write, and no record contains a secret.

**Acceptance Scenarios**:

1. **Given** an accepted credential write on a service, **When** the audit trail is read, **Then** it holds one record with the operator, the service, the operation and the previous and new non-secret credential metadata, and no secret, key or token.
2. **Given** a credential write refused by a credential validation rule (`400`) or a stored-state precondition (`409`), **When** the audit trail is read, **Then** it holds one `service.thirdparty.credential_rejected` record carrying the closed-set `reason` for the failed rule and no part of the submitted value. (Early HTTP refusals—`401`, `428`, `404`, `412`, malformed body, or non-UUID path—emit no credential rejection record.)
3. **Given** an accepted configuration write, **When** the audit trail is read, **Then** it holds no credential-change record for that request.

---

### Edge Cases

- **Echoed `credential` block in a configuration write**: a body built from a read response contains the read-only `credential` block. The broker never applies it. It compares the members `credential_source`, `client_registration`, `token_endpoint_auth_method` and `client_id` that the block states with the stored state; a difference answers `409`. `secret_stored`, `managed_by` and `changed_at` are not compared, so a body read before a rotation of the same client still succeeds. A secret member inside the block is refused with `400`.
- **The literal `REDACTED`**: refused as a service secret on create and on the credential write. The comparison is exact and case-sensitive; no other value is treated as a placeholder.
- **Discovery re-run finds a moved token endpoint**: a configuration write with discovery enabled that resolves a token endpoint different from the stored one, on a service with a stored operator secret, answers `409` like an explicit change. The operator sends a credential write that repeats the stored issuer without `endpoints`; the broker resolves the endpoints with the stored discovery settings and binds the supplied secret to the resolved destination.
- **Stored metadata document of the previous issuer**: after a credential write moved a service to a new issuer, its `discovery.metadata_url` still names the old document. A configuration write that keeps it answers `409`, because it resolves the old token endpoint. The operator corrects `metadata_url` with a configuration write.
- **Service without endpoints**: a service with endpoint discovery can be created while its issuer is unavailable and then has no endpoints. The next credential write fills them, also when it names no destination. A failed discovery does not refuse that write.
- **Destination change on a service without an operator secret**: public and CIMD services hold no operator secret, so a configuration write can change their issuer and endpoints as before. A filesystem service holds a mounted operator secret: its destination changes only by a credential write (FR-009, FR-013).
- **Filesystem binding key**: the broker selects a filesystem service's credential files by `canonical_id`. A configuration write that changes it answers `409`; a credential write with source `filesystem` and the new `canonical_id` rebinds the service in one step (FR-035).
- **Google flavor**: the client ID and the token endpoint come from the JSON key. A credential write with a new key stores both with the key, also when it names no flavor and no endpoints, and preserves an existing valid nonempty issuer (including a path-bearing issuer override), deriving the issuer from `token_uri` only when empty. The existing consistency check between the key's `token_uri` and a configured issuer stays.
- **Omitted `oauth2_flavor` on a configuration write**: the stored flavor stays. The flavor is not inferred from the token endpoint.
- **Leaving Google flavor**: one credential write states the target flavor, the complete target credential and the destination. Without a destination it answers `400`, and the Google configuration stays usable.
- **Discovery-backed secrets**: a DCR secret is issued to the broker, not supplied by an operator. Protected-resource refresh and issuer change keep the rules of `040-protected-resource-discovery-and-dcr`, including a new registration after an approved issuer change. A refresh that keeps the client leaves the client ID, the ciphertext and `changed_at` unchanged. A new registration stores the new client ID, its secret and `changed_at` with the configuration in one statement; a refused or failed registration leaves the active configuration, previous client, `changed_at` and ETag unchanged while preserving the ADR 040 status-only discovery failure write (FR-036).
- **Secret-only rotation body**: a credential write that carries only `client_secret` is refused with `400`. There is no short form that keeps the stored mode and client ID; the operator repeats them from the read response.
- **Identical service secret sent again**: the broker does not compare secrets. Each accepted service credential write that carries a secret counts as a change: new `changed_at`, new ETag, one audit record.
- **Identical service configuration sent again**: the broker does not compare a service configuration write with the stored configuration. Each accepted write increments the ETag and never changes `changed_at` of an operator-managed service. A service account keeps its ETag when a write changes nothing, as today.
- **Leaving discovery management**: a configuration write that removes `discovery.resource_url` from a discovery-backed service answers `409`. The operator sends a credential write with an operator credential; that write ends discovery management (User Story 3 Scenario 8).
- **Unknown entity and `If-Match`**: a credential write without `If-Match` answers `428` before the entity is looked up. A write to an unknown service or account answers `404` only when it carries a well-formed `If-Match`.
- **Source transition evidence**: a credential write that changes the source sets the internal transition marker exactly as the old full replacement did. A write that keeps the source, and every configuration write, preserves it.
- **Established identity**: a credential write that changes the client ID does not rewrite `upstream_client_id` on existing sessions. A mismatch still requires a new connection.
- **Filesystem target without a canonical ID**: a credential write to source `filesystem` on a service without a valid canonical ID answers `400` unless the same write states a valid `canonical_id`.
- **Credential write by canonical ID**: a credential write addresses the entity by UUID and answers `400` for a canonical ID in its path, so that a name given to a new entity cannot receive a write meant for the old one (FR-037).
- **Switch to CIMD confidential without a usable CIMD key**: refused with `409` and a `cimd_key_unavailable` rejection record (the key prerequisite and unchanged stored state stay as today; the status moves from the legacy `500` mapping to `409`).
- **Encryption unavailable**: a credential write fails with a server error and stores nothing. There is no plaintext fallback, and the previous credential stays.
- **Request that is both invalid and stale**: an invalid credential write answers `400` even when its `If-Match` is stale, as service accounts do today.
- **Credential write without `If-Match`**: answers `428` before the body is examined, so a secret in such a request is not processed. A rotation therefore starts with a read of the entity or of its credential resource.
- **Configuration write between read and rotation**: the entity has one ETag, so a configuration write after the operator's read makes the rotation answer `412`. The operator reads again and repeats it.
- **Old client after the upgrade**: a client of Admin API 4.x that sends a full service replacement with credential members receives `400` on every such request. It cannot change a credential by accident.

## Concrete Example Journeys *(mandatory)*

All journeys share one cast. **Operator**: `ops-admin@example.com`, authenticated by the trusted proxy in front of the admin server and forwarded as `X-Remote-User`. **Service A**: *GitHub Production* (`770e8400-e29b-41d4-a716-446655440002`, canonical ID `github-prod`), a stored static confidential service with client ID `Iv1.1234567890abcdef`; its secret was last written on 2026-12-01 at 09:00:00Z, and its ETag is `"7"`. **Service B**: *Company Platform* (`880e8400-e29b-41d4-a716-446655440020`, canonical ID `company-platform`) with one service account *platform-triage-bot* (`990e8400-e29b-41d4-a716-446655440031`, ceiling `[read]`, ETag `"2"`). Admin API host: `broker-admin.example.com`. All times are 2026-12-13 UTC. All IDs, secrets, tokens and fingerprints are synthetic. No broker configuration key changes any step, so no configuration block is shown.

### Journey 1 — Change an icon with a read-modify-write (User Story 1, Scenario 1; User Story 4, Scenario 1)

**Step 1 — 10:00:00: the operator reads Service A**

```http
GET /api/services/github-prod HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "7"

{
  "id": "770e8400-e29b-41d4-a716-446655440002",
  "canonical_id": "github-prod",
  "display_name": "GitHub Production",
  "oauth2_flavor": "github",
  "issuer_uri": "https://github.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://github.com/login/oauth/authorize",
    "token_endpoint": "https://github.com/login/oauth/access_token"
  },
  "scopes": [{ "scope_value": "repo", "description": "Full control of private repositories" }],
  "credential": {
    "credential_source": "stored",
    "client_registration": "static",
    "token_endpoint_auth_method": null,
    "client_id": "Iv1.1234567890abcdef",
    "secret_stored": true,
    "managed_by": "operator",
    "changed_at": "2026-12-01T09:00:00Z"
  },
  "created_at": "2025-12-19T10:30:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}
```

The response has no `client_secret` member. Before this feature it contained `"client_secret": "REDACTED"`. Service A has no `protected_resources`, so Step 2 omits `If-Match` (a service whose read body carries `protected_resources` sends `If-Match: "7"`).

**Step 2 — 10:00:05: the operator adds an icon and sends the body back**

```http
PUT /api/services/github-prod HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json

{
  "id": "770e8400-e29b-41d4-a716-446655440002",
  "canonical_id": "github-prod",
  "display_name": "GitHub Production",
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle fill=\"currentColor\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  "oauth2_flavor": "github",
  "issuer_uri": "https://github.com",
  "discovery": { "enable_discovery": false },
  "endpoints": { ... },
  "scopes": [ ... ],
  "credential": { ... },
  "created_at": "2025-12-19T10:30:00Z",
  "updated_at": "2026-12-01T09:00:00Z"
}

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "8"

{
  "id": "770e8400-e29b-41d4-a716-446655440002",
  "display_name": "GitHub Production",
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle fill=\"currentColor\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
  ...
  "credential": {
    "credential_source": "stored",
    "client_registration": "static",
    "token_endpoint_auth_method": null,
    "client_id": "Iv1.1234567890abcdef",
    "secret_stored": true,
    "managed_by": "operator",
    "changed_at": "2026-12-01T09:00:00Z"
  },
  "updated_at": "2026-12-13T10:00:05Z"
}
```

The `...` values repeat step 1 unchanged. The echoed `credential` block equals the stored state, so the broker accepts it; it does not apply the block, `id` or the timestamps.

**Observable result**: Service A shows the new icon and ETag `"8"`. `credential.changed_at` is still `2026-12-01T09:00:00Z`, and the next user who connects GitHub is authenticated with the original client ID and secret.

### Journey 2 — An old tool sends the placeholder; the operator then rotates the secret (User Story 2, Scenario 2; User Story 3, Scenario 1; User Story 6, Scenario 1)

Continues from Journey 1. Service A has ETag `"8"`.

**Step 1 — 11:00:00: a tool written for Admin API 4.x sends a full replacement**

```http
PUT /api/services/github-prod HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json

{
  "display_name": "GitHub Production",
  "client_id": "Iv1.1234567890abcdef",
  "client_secret": "REDACTED",
  "issuer_uri": "https://github.com",
  "discovery": { "enable_discovery": false },
  "endpoints": { ... },
  "scopes": [ ... ]
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "client_secret is not accepted here; use PUT /api/services/{service-id}/credential"
}
```

Under Admin API 4.x this request stored the text `REDACTED` as the client secret. Now nothing changes, and the ETag is still `"8"`.

**Step 2 — 11:05:00: the operator rotates the secret**

```http
PUT /api/services/770e8400-e29b-41d4-a716-446655440002/credential HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json
If-Match: "8"

{
  "credential_source": "stored",
  "client_registration": "static",
  "client_id": "Iv1.1234567890abcdef",
  "client_secret": "synthetic-secret-2026-12"
}

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "9"

{
  "credential_source": "stored",
  "client_registration": "static",
  "token_endpoint_auth_method": null,
  "client_id": "Iv1.1234567890abcdef",
  "secret_stored": true,
  "managed_by": "operator",
  "changed_at": "2026-12-13T11:05:00Z"
}
```

Variant (User Story 6, Scenario 1): the same request with `If-Match: "7"` answers `412 Precondition Failed` and changes nothing.

Variant (User Story 6, Scenario 7): the same request to `/api/services/github-prod/credential` answers `400` with `{"error": "validation failed", "message": "a credential write addresses the service by its UUID"}`, because a credential write does not accept a canonical ID in its path.

**Observable result**: The icon, scopes and endpoints of Service A are as Journey 1 left them. `changed_at` states the rotation, and the provider receives `synthetic-secret-2026-12` on the next token request.

### Journey 3 — The provider moves its token endpoint (User Story 2, Scenario 6; User Story 3, Scenario 7)

**Cast addition**: **Service C**: *Atlas Files* (`660e8400-e29b-41d4-a716-446655440005`, canonical ID `atlas-files`), a stored static confidential service with client ID `atlas-broker`, issuer `https://atlas.example.com`, token endpoint `https://atlas.example.com/token`, discovery disabled, ETag `"4"`. The provider now serves tokens at `https://login.atlas.example.com/token`.

**Step 1 — 14:00:00: the operator tries the change as configuration**

```http
PUT /api/services/atlas-files HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json

{
  "display_name": "Atlas Files",
  "issuer_uri": "https://atlas.example.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://atlas.example.com/authorize",
    "token_endpoint": "https://login.atlas.example.com/token"
  },
  "scopes": [{ "scope_value": "files.read", "description": "Read files" }]
}

HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "error": "conflict",
  "message": "issuer_uri or token_endpoint change requires a credential write"
}
```

The stored secret would otherwise be sent to a host for which the operator never supplied it. Nothing changes.

**Step 2 — 14:02:00: the operator supplies the secret again and names the new destination**

```http
PUT /api/services/660e8400-e29b-41d4-a716-446655440005/credential HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json
If-Match: "4"

{
  "credential_source": "stored",
  "client_registration": "static",
  "client_id": "atlas-broker",
  "client_secret": "synthetic-atlas-secret",
  "issuer_uri": "https://atlas.example.com",
  "endpoints": {
    "authorize_endpoint": "https://atlas.example.com/authorize",
    "token_endpoint": "https://login.atlas.example.com/token"
  }
}

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "5"

{
  "credential_source": "stored",
  "client_registration": "static",
  "token_endpoint_auth_method": null,
  "client_id": "atlas-broker",
  "secret_stored": true,
  "managed_by": "operator",
  "changed_at": "2026-12-13T14:02:00Z"
}
```

**Observable result**: A read of Service C shows token endpoint `https://login.atlas.example.com/token` and ETag `"5"`. Token requests go to the new endpoint with the secret from step 2. Display name, scopes and metadata are unchanged.

### Journey 4 — Change a service account's ceiling, then replace its JWT (User Story 5, Scenarios 1 to 3)

**Token T2**, the replacement that the company identity provider signed, marker `eyJ...T2`:

```json
// header
{ "alg": "ES256", "kid": "2026-12", "typ": "JWT" }
// claims
{
  "iss": "https://idp.example.com",
  "sub": "triage-bot",
  "aud": "https://platform.example.com",
  "scope": "read write",
  "iat": 1797120000,
  "exp": 1801353600
}
```

`exp` 1801353600 is 2027-01-31T00:00:00Z. The account currently stores token T1 (`kid` `2026-11`, fingerprint `SHA256:fhbwk8g0dDlEiuXzadc7Ytx+R1pSlxRBBNgzBxN+3UQ`).

**Step 1 — 15:00:00: the administrator widens the ceiling without the JWT**

```http
PUT /api/services/company-platform/service-accounts/platform-triage-bot HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json
If-Match: "2"

{ "scopes": ["read", "write"] }

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "3"

{
  "id": "990e8400-e29b-41d4-a716-446655440031",
  "service_id": "880e8400-e29b-41d4-a716-446655440020",
  "canonical_id": "platform-triage-bot",
  "kind": "jwt_bearer",
  "scopes": ["read", "write"],
  "narrowing": "none",
  "credential_summary": {
    "format": "signed_jwt",
    "use": "access_token",
    "iss": "https://idp.example.com",
    "sub": "triage-bot",
    "kid": "2026-11",
    "exp": 1798675200,
    "fingerprint": "SHA256:fhbwk8g0dDlEiuXzadc7Ytx+R1pSlxRBBNgzBxN+3UQ"
  },
  "created_at": "2026-11-25T10:00:00Z",
  "updated_at": "2026-12-13T15:00:00Z"
}
```

Variant (Scenario 2): the same request with a `credential` member answers `400` with
`{"error": "validation failed", "message": "credential is not accepted here; use PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential"}`.

**Step 2 — 15:10:00: the administrator replaces the JWT**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440020/service-accounts/990e8400-e29b-41d4-a716-446655440031/credential HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json
If-Match: "3"

{ "format": "signed_jwt", "use": "access_token", "jwt": "eyJ...T2" }

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "4"

{
  "format": "signed_jwt",
  "use": "access_token",
  "iss": "https://idp.example.com",
  "sub": "triage-bot",
  "kid": "2026-12",
  "exp": 1801353600,
  "fingerprint": "SHA256:Qm9ndXNGaW5nZXJwcmludEZvclRva2VuVDJTeW50aGV"
}
```

**Observable result**: The account keeps its ID, name and ceiling `[read, write]`. Its summary shows `kid` `2026-12` and the new fingerprint, its ETag is `"4"`, and token T1 is no longer stored.

### Journey 5 — Register a new service with its first credential (User Story 3, Scenario 13; User Story 2, Scenario 9)

**Step 1 — 16:00:00: the operator creates a service; the credential travels in its own member**

```http
POST /api/services HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: ops-admin@example.com
Content-Type: application/json

{
  "canonical_id": "linear-prod",
  "display_name": "Linear Production",
  "issuer_uri": "https://linear.example.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://linear.example.com/oauth/authorize",
    "token_endpoint": "https://linear.example.com/oauth/token"
  },
  "scopes": [{ "scope_value": "read", "description": "Read issues" }],
  "credential": {
    "client_id": "linear-broker",
    "client_secret": "synthetic-linear-secret"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "aa0e8400-e29b-41d4-a716-446655440006",
  "canonical_id": "linear-prod",
  "display_name": "Linear Production",
  "oauth2_flavor": "standard",
  ...
  "credential": {
    "credential_source": "stored",
    "client_registration": "static",
    "token_endpoint_auth_method": null,
    "client_id": "linear-broker",
    "secret_stored": true,
    "managed_by": "operator",
    "changed_at": "2026-12-13T16:00:00Z"
  },
  "created_at": "2026-12-13T16:00:00Z",
  "updated_at": "2026-12-13T16:00:00Z"
}
```

The omitted `credential_source` selects `stored`, and the omitted `client_registration` resolves to `static`, as on create today.

Variant (User Story 2, Scenario 9): the same request with `client_id` and `client_secret` at the top level, as Admin API 4.x expects, answers `400` with
`{"error": "validation failed", "message": "client_id is not accepted here; use the credential member"}` and creates no service.

**Observable result**: *Linear Production* exists with a stored credential that no response shows, and the first user who connects it is authenticated with `linear-broker` and the supplied secret.

## Requirements *(mandatory)*

### Functional Requirements

Requirement numbers are stable identifiers, not a reading order. FR-033 and FR-034 were added by the clarification of 2026-12-14 and stand with the create request. FR-035 to FR-037 were added by the review of pull request #737.

**The rule for every entity that holds secret material**

- **FR-001**: A configuration write of a service or a service account MUST NOT create, replace or erase operator-supplied secret material, whatever its body contains.
- **FR-002**: Operator-supplied secret material MUST be accepted in two places only: the create request of the entity, and the entity's credential resource.
- **FR-003**: A read of a service or a service account MUST return non-secret credential metadata only. It MUST NOT return secret material, a redaction placeholder, or a member named like a writable secret.
- **FR-004**: The rule in FR-001 to FR-003 MUST be recorded as one decision that applies to every Admin API entity that holds secret material, with services and service accounts as its first two applications.

**Service configuration write** (`PUT /api/services/{service-id}`)

- **FR-005**: The configuration write MUST own `display_name`, `canonical_id`, `icon_svg`, `oauth2_flavor` (between `standard` and `github`), `issuer_uri`, `discovery`, `endpoints`, `scopes`, `protected_resources`, `authorization_params` and `metadata`, with their existing validation and omission rules. An omitted `oauth2_flavor` MUST keep the stored flavor. For a filesystem service, `canonical_id` is also the binding key of FR-035.
- **FR-006**: The configuration write MUST keep the service's credential state as stored (source, registration, authentication method, client ID, secret material and transition marker) for every operator-managed credential mode, including Google flavor and filesystem, without any credential input. A discovery-backed service keeps its client except in the re-registration of FR-036.
- **FR-007**: The configuration write MUST answer `400` and change nothing when the body carries `client_secret` at the top level or inside the `credential` object with any value (a string, `"REDACTED"`, an empty string or `null`), or a top-level `client_id`, `credential_source`, `client_registration` or `token_endpoint_auth_method`. Operator-owned `metadata` keys keep normal metadata validation and are not refused. The message MUST name the credential resource and MUST NOT repeat the submitted value.
- **FR-008**: The configuration write MUST accept the read-only `credential` block of a read response in its body and MUST NOT apply it. When a `credential_source`, `client_registration`, `token_endpoint_auth_method` or `client_id` that the block states differs from the stored state, the write MUST answer `409`, name the credential resource and change nothing. It MUST NOT compare `secret_stored`, `managed_by` or `changed_at`.
- **FR-009**: The configuration write MUST answer `409` and change nothing when it would change `issuer_uri` or the resolved token endpoint of a service that holds an operator-supplied secret: a stored one, or the mounted one of a filesystem service. This includes a token endpoint that a discovery re-run resolves differently.
- **FR-010**: The configuration write MUST answer `409` and change nothing when it would (a) convert a service that holds a stored operator-supplied secret to a discovery-backed client, (b) change `oauth2_flavor` to or from `google`, or (c) remove `discovery.resource_url` from a discovery-backed service. For a service that holds no stored operator secret, a request to convert it to a discovery-backed client keeps its present rules; this feature adds no conversion.

**Service credential resource** (`/api/services/{service-id}/credential`)

- **FR-011**: The broker MUST offer a credential write that states the complete resulting credential of a service: source, registration, authentication method, client ID and secret material. Nothing is kept by omission: `credential_source` is required, a mode with an operator client ID requires it, and a mode that needs a secret requires a non-empty one in the request. A body that carries only a secret MUST answer `400` and change nothing.
- **FR-012**: The credential write MUST apply the existing combination rules without change: the four registration and authentication modes of `044-client-registration-independent-of-authentication`, the source rules and transition evidence of `041-oauth2-client-secret-file-overrides`, the CIMD key precondition, and Google key validation.
- **FR-013**: The credential write MUST accept optional `issuer_uri` and `endpoints` members in three cases: with a non-empty secret for a stored operator-supplied credential, with source `filesystem`, and with a change of `oauth2_flavor` away from `google` for every target mode. When they are present, the new destination and the stated credential MUST take effect in one atomic step. When `issuer_uri` is omitted and only `endpoints` is supplied, the stored `issuer_uri` is kept. Explicit `endpoints` MUST state both the token and the authorize endpoint, and MUST take effect as stated, without discovery. When `issuer_uri` is supplied without `endpoints`, a non-Google service that is not leaving Google flavor or discovery management MUST resolve them with its stored discovery settings when `discovery.enable_discovery` is true. A stored `discovery.metadata_url` MUST NOT resolve the endpoints of an issuer other than the stored one: a new `issuer_uri` without `endpoints` MUST then answer `400` (`destination_invalid`). In every other case where discovery is disabled or fails and `issuer_uri` is supplied without `endpoints`, the write MUST also answer `400` (`destination_invalid`) rather than pairing a new issuer with stale stored endpoints.
- **FR-014**: The credential write MUST perform the conversions that need operator secret material: from a discovery-backed client to an operator-supplied client, and to or from Google flavor. It MUST accept `oauth2_flavor` for a change to or from `google`, and MUST change the flavor, the destination and the credential together. The session and audience preconditions that apply to these conversions today MUST still apply.
- **FR-015**: The credential write and the service create request MUST answer `400` and store nothing when the secret is the literal `REDACTED`.
- **FR-016**: The credential resource MUST NOT offer a delete. A service always holds a valid stored credential mode; an operator who wants no stored secret selects a mode without one (public, CIMD or filesystem). For `filesystem`, a valid stored mode requires a valid `canonical_id` binding key and never reads credential files during the write (`041-oauth2-client-secret-file-overrides`); an unbound `canonical_id` without mounted files is accepted as a stored mode and fails closed at token acquisition.
- **FR-017**: An accepted credential write MUST change no configuration member, except the issuer and endpoints of FR-013, missing endpoints that discovery fills, `oauth2_flavor` in a conversion of FR-014, the `canonical_id` of FR-035, the discovery state that a conversion of FR-014 ends, and the client ID, token endpoint and (when empty) issuer that a Google key defines. Each write that carries a Google key MUST store the key-defined client ID and token endpoint in the same statement as the key, and MUST retain an existing valid nonempty issuer (deriving the issuer from `token_uri` only when empty). When a non-Google service has no stored token endpoint and `discovery.enable_discovery` is true, a credential write that names no destination MUST also run endpoint discovery for the stored issuer and store the discovered endpoints in the same statement; a failed discovery MUST NOT refuse the write. This rule does not apply to a write that ends discovery management.
- **FR-018**: A read of the credential resource and the `credential` block of every service response MUST report: source, registration, authentication method, client ID (absent for filesystem), whether secret material is stored, who manages the credential (`operator` or `discovery`), and the time the credential last changed (`null` when it was set before this feature). It MUST report nothing else about the secret.

**Service create** (`POST /api/services`)

- **FR-033**: The create request MUST take the first credential in a `credential` member with the shape of the credential write, without the destination and flavor members, which create states at the top level as before. The creation defaults stay: an omitted `credential_source` selects `stored`, and an omitted `client_registration` resolves from the authentication method. A protected-resource discovery create omits the `credential` member.
- **FR-034**: The create request MUST answer `400` and create nothing when it carries one of the five top-level members that FR-007 refuses: `client_secret`, `client_id`, `credential_source`, `client_registration` or `token_endpoint_auth_method`. The message MUST name the `credential` member.

**Bindings, discovery and addressing** (added by the review of pull request #737)

- **FR-035**: The configuration write MUST answer `409`, read no credential file and change nothing when it would change the `canonical_id` of a filesystem service, because the broker selects the credential files by that key. The credential write with source `filesystem` MUST accept an optional `canonical_id` and change the binding key, `changed_at` and the ETag in one atomic step.
- **FR-036**: A configuration write of a discovery-backed service MAY replace the broker-issued client when the rules of `040-protected-resource-discovery-and-dcr` register a new one. It MUST then store the new client ID, its encrypted secret and `changed_at` in the same conditional statement as the configuration, and increment the ETag once. A refresh that keeps the client MUST leave the client ID, the ciphertext and `changed_at` byte-identical. A refused or failed registration MUST leave the active configuration, previous client, `changed_at` and ETag unchanged while preserving the status-only discovery failure write of `040-protected-resource-discovery-and-dcr`.
- **FR-037**: A credential write MUST address the service, and for a service account also the account, by UUID. A canonical ID in the path of a credential write MUST answer `400` and change nothing. A read of a credential resource MUST accept a UUID or a canonical ID.

**Service accounts**

- **FR-019**: The service-account configuration write MUST own `canonical_id`, `scopes` and `metadata`, and MUST answer `400` and change nothing when the body carries a `credential` member.
- **FR-020**: The broker MUST offer a credential write at the account's credential resource that takes the credential document that create takes today, applies the same validation, and recomputes the summary, fingerprint and status.
- **FR-021**: A service-account credential write MUST leave the account's ID, name, kind, ceiling and metadata unchanged. A write that repeats the stored JWT MUST change nothing and keep the ETag.
- **FR-022**: A read of the account's credential resource MUST return the credential summary and the account's ETag.
- **FR-023**: Service-account create MUST still require the credential, and the account representation MUST keep `credential_summary`.

**Concurrency**

- **FR-024**: Each credential write, for a service and for a service account, MUST require `If-Match` with the entity's strong ETag. A request without it answers `428` and changes nothing. A weak or malformed value answers `400`. Once syntax and credential validation pass, a stale value answers `412` and changes nothing (an invalid and stale write answers `400`).
- **FR-025**: Each accepted credential write and each accepted configuration write MUST increment the entity's one ETag, with one exception: a service-account write that changes nothing (a valid repeated JWT under FR-021, or a configuration write equal to the stored account) MUST keep it. A refused request MUST keep it. A service write is not compared with the stored state, so each accepted service write increments it.
- **FR-026**: A configuration write MUST NOT restore an earlier credential, and a credential write MUST NOT restore earlier configuration, in any interleaving. A request that cannot be applied to the current state MUST be refused whole.
- **FR-027**: On a service configuration write, `If-Match` MUST be required when `protected_resources` is present; in Admin API `5.0.0`, that `428` precondition check runs immediately after refused-member detection (before service lookup and configuration validation). When `If-Match` is supplied on any service configuration write—including a `canonical_id` rename without `protected_resources`—it MUST be validated (`400` if weak or malformed) and enforced against the service's current version (`412` if stale). The existing `If-Match` rules of the service-account configuration write MUST stay as they are.

**Audit, contract and migration**

- **FR-028**: The broker MUST emit one credential-free `service.thirdparty.credential_changed` audit record for each accepted service credential write and one `service.thirdparty.credential_rejected` record (carrying the closed-set `reason`) for each write refused by a credential validation rule (`400`) or a stored-state precondition (`409`). Early HTTP refusals (`401`, `428`, `404`, `412`, malformed body, or non-UUID path) emit neither record. An accepted record MUST name the operation and the previous and new non-secret credential metadata. CIMD credential writes and rejections MUST also keep the CIMD lifecycle records required by `044-client-registration-independent-of-authentication`. Service-account credential writes MUST keep their existing records.
- **FR-029**: A configuration write MUST emit no credential-change record. A re-registration of FR-036 keeps the present `service.thirdparty.discovered_service_updated` record.
- **FR-030**: The Admin API MUST move to a new major version, `5.0.0`, on the existing routes, without a compatibility endpoint or alias.
- **FR-031**: The administrator guide MUST describe the new contract and how a client of Admin API 4.x migrates: for each removed request or response member, the member or resource that replaces it.
- **FR-032**: Credentials that exist before the upgrade MUST stay usable without operator action, and their mode MUST be reported unchanged.

### Domain Model

**Domain Entity Diagram**:

```mermaid
erDiagram
    ThirdpartyOAuth2Service {
        uuid id PK
        string canonical_id
        string display_name
        string issuer_uri
        string token_endpoint
        int version
    }
    ServiceCredential {
        string credential_source
        string client_registration
        string token_endpoint_auth_method
        string client_id
        bytes encrypted_secret
        string managed_by
        timestamp changed_at
    }
    ServiceAccount {
        uuid id PK
        uuid service_id FK
        string canonical_id
        string kind
        int version
    }
    ServiceAccountCredential {
        bytes encrypted_document
        string summary_fingerprint
    }
    ThirdpartyOAuth2Service ||--|| ServiceCredential : "holds"
    ThirdpartyOAuth2Service ||--o{ ServiceAccount : "has"
    ServiceAccount ||--|| ServiceAccountCredential : "holds"
```

**Activity / Flow Diagram**:

```mermaid
sequenceDiagram
    actor Operator
    participant AdminAPI as Admin API
    participant Service as Service aggregate
    participant Provider

    Operator->>AdminAPI: PUT /api/services/github-prod (configuration)
    AdminAPI->>Service: replace configuration, keep credential
    Service-->>AdminAPI: version 8, credential unchanged
    AdminAPI-->>Operator: 200, ETag "8"

    Operator->>AdminAPI: PUT /api/services/770e8400-e29b-41d4-a716-446655440002/credential, If-Match "8"
    AdminAPI->>Service: validate, encrypt, replace credential, keep configuration
    Service-->>AdminAPI: version 9, changed_at set
    AdminAPI-->>Operator: 200, credential metadata, ETag "9"

    Note over Service,Provider: later token request
    Service->>Provider: client ID and new secret
```

**Entities**:
- **ThirdpartyOAuth2Service**: unchanged identity. Its configuration and its credential now change through two separate writes that share one version.
- **ServiceAccount**: unchanged identity. Its ceiling, name and metadata change through the configuration write; its credential through the credential write.

**Aggregates**:
- **ThirdpartyOAuth2Service**: still the consistency boundary for its credential. Invariants: a service always has a valid credential state; a stored operator secret is paired only with the destination for which the operator supplied it; a configuration write never changes secret material.
- **ServiceAccount**: invariant unchanged: an account always holds one valid credential.

**Value Objects**:
- **Service Credential**: the client identity of a service at its provider and how it authenticates: source, registration, authentication method, client ID and secret material. Its secret material is the existing **ClientCredential**. Replaced whole by a credential write.
- **Credential Metadata**: the non-secret view of a Service Credential: every member except the secret, plus whether a secret is stored, who manages it and when it last changed. Unlike the service-account **Credential Summary**, it holds no fingerprint (SR-005).
- **Token Destination**: the issuer and resolved token endpoint to which a stored secret is sent.

**Domain Events**:
- **Service credential changed**: an accepted credential write; carries previous and new Credential Metadata.
- **Service credential write rejected**: a refused credential write; carries the failed rule.
- Service-account credential events are unchanged.

*New terms for the `ARCHITECTURE.md` glossary: Configuration Write, Credential Write, Service Credential, Credential Metadata, Token Destination.*

### API Requirements

- **API-001**: The contract MUST be defined in `api/admin/openapi.yaml` with `info.version` `5.0.0` before implementation. The End-User API does not change.
- **API-002**: New operations: `GET` and `PUT /api/services/{service-id}/credential`; `GET` and `PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential`. Each documents `200`, `400`, `401` where the sibling operations do, `404`, `409` where applicable, `412`, `428` on the writes, and `500`, with examples for every credential mode.
- **API-003**: Changed operations: service create as FR-033 and FR-034, with the creation defaults of `041-oauth2-client-secret-file-overrides` and `044-client-registration-independent-of-authentication`; service configuration write and `Service` response as FR-005 to FR-010 and FR-018; service-account configuration write as FR-019.
- **API-004**: The `Service` schema MUST state the read shape of FR-003 and FR-018: it removes `client_secret` and the four top-level credential members, and adds the read-only `credential` block. The text `REDACTED` MUST NOT appear in any example or enum.
- **API-005**: Member names and paths in this specification are the proposal for review. The stakeholder confirms the contract in writing before implementation (Principle X); the confirmation is recorded in the ADR.
- **API-006**: A new accepted ADR MUST record the rule of FR-001 to FR-004, the credential resources, the destination rule, the conversion rule and Google-flavor handling. It supersedes `20261202-083036-service-put-keeps-stored-client-secret`. It partly supersedes the full-replacement transitions of `041-oauth2-client-secret-file-overrides` and `044-client-registration-independent-of-authentication`, the manual conversion path of `040-protected-resource-discovery-and-dcr`, and the update semantics of `20261125-154231-service-accounts-stored-jwt`.
- **API-007**: `ARCHITECTURE.md` MUST record Admin API `5.0.0` in its versioning section and the new glossary terms.
- **API-008**: APIs MUST follow the Zalando RESTful API Guidelines; error responses keep the existing `{"error", "message"}` shape.

### Database Requirements

- **DB-001**: The time a service credential last changed MUST be stored. Existing rows MUST get no invented value; they report `null`.
- **DB-002**: Schema changes MUST be one atomic migration pair in `migrations/` with the next free number, tested in both directions against PostgreSQL with the production migrations.
- **DB-003**: The migration MUST NOT read, rewrite or re-encrypt stored secret material, and MUST NOT change `credential_source_transitioned` or session `upstream_client_id`.
- **DB-004**: PostgreSQL integration tests MUST show that a configuration write that keeps the client leaves the stored ciphertext bytes of a service and of a service account unchanged, and that a refused credential write leaves them unchanged. For a discovery-backed service they MUST also show that an unchanged issuer keeps the bytes, that an accepted re-registration commits the new client ID, ciphertext and `credential_changed_at` together, and that a refused or failed registration leaves the active configuration, client ID, ciphertext, `credential_changed_at` and version unchanged while preserving the ADR 040 status-only discovery failure columns (FR-036).

### Security Requirements

- **SR-001**: Secret material MUST stay encrypted under the owning service's `service_id` context (`008-encryption-context-optimization`, `012-encryption-layer-separation`). A configuration write MUST NOT decrypt or re-encrypt it.
- **SR-002**: Every refusal in this feature MUST fail closed: the previous credential and configuration stay in effect, and no partial change is stored.
- **SR-003**: A stored operator-supplied secret MUST NOT be sent to an issuer or token endpoint other than the one for which the operator supplied it.
- **SR-004**: No response, error message, log record, audit record, span or metric MUST contain secret material, a submitted secret, or a part of either (`coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`).
- **SR-005**: Credential Metadata for a shared client secret or a Google key MUST NOT contain a digest or fingerprint of the secret, and MUST NOT contain a value read from a Google key other than the client ID. A digest of a short secret permits offline guessing. An operator recognises a rotation from `changed_at` and the ETag. The service-account fingerprint of `20261125-154231-service-accounts-stored-jwt` is unchanged.
- **SR-006**: Established-identity tracking MUST behave as before: a credential write does not rewrite `upstream_client_id` on sessions, and a source change sets the transition marker once and for good.
- **SR-007**: Encryption MUST use the existing encryption port. There is no plaintext fallback.

### Key Entities

- **Service Credential**: how one third-party service identifies and authenticates itself at its provider. One per service; replaced whole.
- **Credential Metadata**: what an operator can see of a credential: its mode, its client ID, whether a secret is stored, who manages it, and when it last changed.
- **Service Account credential**: the stored JWT of one service account with its existing summary and fingerprint.
- **Token Destination**: the issuer and token endpoint a stored secret is bound to.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Across all acceptance scenarios except the FR-036 DCR issuer-change re-registration (US1.7), 100% of configuration updates leave the credential in effect: the provider accepts the same credential before and after each update. (US1.7 verifies that the provider receives the newly registered broker client.)
- **SC-002**: An operator changes an icon, a scope or a label on a service of any credential mode with one read and one write, and handles no secret in either (sending `If-Match` when replacing `protected_resources`, and omitting the read-only `endpoints` and `discovery.client_method` members for discovery-backed services).
- **SC-003**: No read response of a service or a service account contains secret material or the text `REDACTED`: 0 occurrences across every credential mode.
- **SC-004**: An operator rotates a service secret or a service-account JWT with one read and one write, and can confirm the rotation from the response to that write alone.
- **SC-005**: A script that updates the configuration of 50 services produces 0 credential changes and 0 credential audit records.
- **SC-006**: A request written for the previous contract that carries a secret or the placeholder changes 0 stored credentials and receives an error that names where credentials are written.
- **SC-007**: With a configuration write and a credential write racing on one entity, 0 runs end with a restored earlier credential or restored earlier configuration.
- **SC-008**: After the upgrade, 100% of existing usable services authenticate at their providers without operator action (verified by an upstream authentication journey on a pre-migration seeded service), and 100% of existing service accounts preserve their stored ciphertext, credential summary and derived status without operator action.

## Out of Scope

- Active verification of a credential against the provider before it is stored, secret versioning and rollback (#695). The credential write is the boundary to which that work attaches.
- ETag and `If-Match` support for agents, capability groups and permission sets (separate ticket, per the #694 scope comment).
- Agent client credentials, OAuth2 signing keys and CIMD client-authentication keys. They already follow the rule.
- A state without a credential, and a delete on a credential resource.
- Filesystem credential bindings (`third_party_oauth2.credential_files`) and every other configuration key. No configuration parameter changes.
- The end-user consent application. It does not use the Admin API, and no user interface changes.
- A compatibility mode for Admin API 4.x requests.

## Assumptions

- The symmetric rule protects operator-supplied secret material. A secret that a provider issues to the broker through dynamic client registration stays under the discovery rules of `040-protected-resource-discovery-and-dcr`.
- The credential resource is named `credential` (singular) on both entities, because each entity holds exactly one. The agent resource keeps its name `client-credentials`.
- A service's four non-secret credential members move into the read-only `credential` block, and are refused at the top level of a configuration write. This lets a body built from a new read response succeed, while a body built for the old contract fails with a clear message.
- The entity keeps one ETag; the credential has no ETag of its own. Because a credential write requires `If-Match`, and that ETag also changes with configuration writes, a rotation starts with a read. `If-Match` on configuration writes stays as it is today.
- The broker does not compare a submitted service secret with the stored one, so sending the same secret again counts as a change. Service accounts keep their existing no-change behaviour, because their fingerprint makes equality visible.
- Admin API `5.0.0` is a clean change on the existing routes, as were `2.0.0`, `3.0.0` and `4.0.0`. Repository consumers (tests, fixtures, scripts and guides) change in the same delivery; external consumers migrate with the guide of FR-031.
- A service account's `scopes` stay required on its configuration write, as today.
- The time of the last credential change is the only new stored value. No other schema change is expected; the plan confirms this.
