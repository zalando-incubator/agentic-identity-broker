# Separate Credential Writes from Configuration Writes

**Status**: Accepted
**Date**: 2026-12-23
**Feature**: `20261213-205021-decouple-credential-lifecycle` (issue #694)
**Supersedes**: `20261202-083036-service-put-keeps-stored-client-secret`
**Supersedes in part**: `041-oauth2-client-secret-file-overrides`, only the source transitions and filesystem canonical-ID changes by full-replacement `PUT`, and the requirement that every `filesystem`-to-`stored` transition carry an inline `client_secret`. A credential write leaving `filesystem` may select any valid `stored` mode by stating that mode's complete members (non-empty `client_id` and `client_secret` for static confidential; `client_id` for static public; no inline `client_id` or `client_secret` for CIMD, where the broker assigns the hosted URL), without importing from files. The credential sources, the file binding rules and the irreversible transition evidence stay in force.
**Supersedes in part**: `044-client-registration-independent-of-authentication`, only the mode transitions by full-replacement `PUT` (decision 7) and the acceptance of `client_registration` on that `PUT`. The four modes, their validation and the migration rules stay in force.
**Supersedes in part**: `040-protected-resource-discovery-and-dcr`, only the conversion of a discovery-backed service to a manual client by full-replacement `PUT`. Discovery, registration and refresh stay in force.
**Supersedes in part**: `20261125-154231-service-accounts-stored-jwt`, only the acceptance of a credential in the service-account update (decision 7). The storage, validation, summary and concurrency rules stay in force.

## Context

`PUT /api/services/{service-id}` replaced the configuration and the credential of a service in one request. An operator who changed an icon had to state the client secret again, or rely on the retention rule of `20261202-083036-service-put-keeps-stored-client-secret`. That rule has a long list of conditions, treats the redaction text `REDACTED` as a new secret, and does not cover Google flavor. A request that omitted a credential member could change the credential mode or erase the secret. The service-account update took the same shape: a credential in the body of an entity update.

A read returned `"REDACTED"` as the value of `client_secret`. A body built from a read therefore replaced the secret with that text.

## Decision

1. **One rule for every Admin API entity that holds secret material.** A *Configuration Write* (`PUT` on the entity) cannot create, replace or erase an operator-supplied secret, and refuses a body that carries one with `400`. A secret enters in two places only: the create request of the entity, and the entity's `credential` resource. A read returns non-secret metadata, without a secret and without a placeholder. The rule applies to services and service accounts now and to every later entity that holds secret material.
2. **Two credential resources.** `GET` and `PUT /api/services/{service-id}/credential`, and `GET` and `PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential`. A *Credential Write* states the complete resulting credential; nothing is kept by omission. Leaving `filesystem` for `stored` may select any valid `stored` mode directly by stating that mode's complete members (requiring non-empty `client_id` and `client_secret` for static confidential, and never importing from files). There is no `DELETE`: an entity always holds a valid credential mode. The operator principal is required on every credential write (`401`).
3. **Credential writes by UUID, with a required `If-Match`.** An absent header answers `428` before the body is read, a weak or malformed one `400`, a stale one `412`. A canonical ID in the path answers `400`. The ETag holds only the version, so a canonical ID that passed to a new entity at the same version would otherwise accept a write meant for the old one. Reads accept both identifiers. Each entity keeps one version and one ETag for both kinds of write.
4. **Read shape.** A service carries a `credential` block (`ServiceCredentialMetadata`): source, registration, authentication method, client ID, `secret_stored`, `managed_by` and `changed_at`. It is built without decryption and contains no digest of a secret. The five former top-level members are removed. A configuration write accepts this block as an echo: it compares the four identity members that the block states, never applies them, and answers `409` on a difference. The text `REDACTED` is never returned and is refused as a service secret.
5. **Token Destination.** For a service that holds an operator secret, stored or mounted, a configuration write that changes `issuer_uri` or the resolved token endpoint answers `409`. The credential write names the new destination—stating a secret when the target stored mode requires one, stating source `filesystem` without inline credentials for a mounted one, or leaving `google` for a secretless stored mode with the target issuer and endpoints—so both take effect in one statement. Stated endpoints take effect as stated, without discovery. An issuer without endpoints is resolved with the stored discovery settings, but a stored `discovery.metadata_url` never resolves an issuer other than the stored one: that write answers `400`. A write that leaves Google flavor or discovery management uses the stated endpoints. When discovery is enabled and no token endpoint is stored, a credential write that names no destination fills the endpoints by discovery for the stored issuer.
6. **Conversions.** A change to or from `oauth2_flavor: google`, and a change of a discovery-backed service to an operator client, are credential writes; a configuration write that tries either answers `409`. Adding `discovery.resource_url` to a service with a stored operator secret answers `409` before any outbound request. A manual service without a stored operator secret keeps the existing `client_method_changed` answer. An omitted `oauth2_flavor` keeps the stored flavor.
7. **Google flavor.** Each write that carries a key stores the client ID and the token endpoint that the key defines. A stored nonempty issuer is kept; an empty one is derived from `token_uri`. Leaving Google flavor states the target flavor, the complete credential, `issuer_uri` and `endpoints`.
8. **Filesystem binding key.** The broker selects a filesystem service's credential files by its `canonical_id`. A configuration write that changes it answers `409`. A credential write with source `filesystem` can state a new `canonical_id`. It reads no file; an unbound ID is a valid stored mode that fails closed at token acquisition.
9. **One exception: discovery re-registration.** A configuration write of a discovery-backed service can register a new client under `040-protected-resource-discovery-and-dcr`. The new client ID, its ciphertext and `credential_changed_at` are stored with the configuration in one statement, and the version increases once. The client was issued to the broker and not supplied by an operator, so no `credential_changed` record is written.
10. **Storage.** `ports.ThirdpartyOAuth2ProviderScopedWriter` has one statement per kind of write. The configuration statement names no credential column, so the guarantee of decision 1 does not depend on the caller. The full-row `Update` stays for discovery-backed configuration writes only. A nullable column `credential_changed_at` records the time of the last credential change; it is null for a credential from before the upgrade. Migration `066` adds it without a backfill, with the bounded lock retry of `062`.
11. **Client identity history.** A credential write that changes the effective stored client ID increments the Client Identity Epoch and appends the change row in the same transaction, as `20261212-221836-client-id-session-invalidation` requires. It changes no session row.
12. **Audit.** An accepted service credential write emits `service.thirdparty.credential_changed`; one that a credential rule or a stored-state rule refuses emits `service.thirdparty.credential_rejected`. Both are typed ledger events, name the operator principal, and hold member names and closed-set reasons, never a submitted value.

Admin API `5.0.0` publishes this contract on the existing routes without a compatibility endpoint.

## Confirmation

A core maintainer, @mjungsbluth, approved the design in [pull request #737](https://github.com/zalando-incubator/agentic-identity-broker/pull/737) on 2026-12-23 with the words "Design LGTM!". This approval covers the contract and the Review Items of `plan.md` as they were proposed. It is one answer for the design as a whole, not a separate answer to each item. The two items marked 2026-12-14 were answered on that date.

| Review Item | Decision | Date |
|---|---|---|
| API-CONTRACT | Paths, member names and status codes as in the contract delta | 2026-12-23 |
| API-OPERATOR | `401` without an operator principal on a service credential write; the read needs none | 2026-12-23 |
| API-ECHO | Members that the echoed block omits are not compared | 2026-12-23 |
| DEC-LEVEL | `client_secret` is refused at the top level and inside `credential`; `metadata` keys are not refused | 2026-12-23 |
| SPEC-DISCOVERY | A manual service without a stored operator secret keeps `client_method_changed` | 2026-12-14 |
| DEC-LEAVE-DISCOVERY | Removing `discovery.resource_url` in a configuration write answers `409` | 2026-12-14 |
| DEC-DCR-TIME | `changed_at` is set when discovery stores a new client | 2026-12-23 |
| DEC-AUDIT | Two typed ledger events; rejection record only for credential rules and stored-state rules; no `references` | 2026-12-23 |
| DB-059 | One nullable column, no backfill (migration `066`) | 2026-12-23 |
| ADR-NEW | This decision; one ADR superseded, four partly superseded | 2026-12-23 |
| TEST-RETENTION | The retention E2E suite moves to 5.0.0 requests and stays | 2026-12-23 |
| FS-BINDING | A rename or destination change of a filesystem service is a credential write | 2026-12-23 |
| DEC-DCR-REREG | Discovery re-registration stays the one exception, without a `credential_changed` record | 2026-12-23 |
| CRED-WRITE-UUID | Credential writes address both entities by UUID | 2026-12-23 |
| GOOGLE-LEAVE | One credential write states target flavor, credential and destination | 2026-12-23 |
| FLAVOR-OMIT | An omitted `oauth2_flavor` keeps the stored flavor | 2026-12-23 |

Three facts on `main` changed after the design was written and do not change the confirmed contract: the migration number (`066` instead of `059`), the Admin API version that this contract replaces (`4.4.0` instead of `4.1.0`), and decision 11.

## Consequences

- Routine updates need no secret. A stale or partial configuration write cannot damage a credential.
- Admin API clients must move credential members into `credential` on create, and rotate through the credential resource. The user guide has the migration table from 4.x.
- A secret rotation needs a read first, for the ETag and the UUID.
- Moving a token endpoint of a confidential service needs the secret again. This is intended: the operator confirms which destination receives it.
- A rollback to a release before this one keeps every credential usable. The previous release ignores the new column, and `066` DOWN drops it.

## Alternatives considered

- **Extend the retention rule.** Rejected: the outcome of an omission would still depend on stored state that the request does not show.
- **`PATCH` for the credential.** Rejected: partial statements bring back the omission rules.
- **A rotation action (`POST .../credential/rotations`).** Rejected: the resource holds one state, and a `PUT` of that state matches the read.
- **Copy the stored credential into a full-row write.** Rejected: the guarantee would depend on every caller, and a write that read the row before a rotation could restore the earlier secret.
- **An opaque ETag that binds UUID and version.** Rejected: it changes the ETag of every existing service write. A UUID path closes the same gap on the credential writes.
- **A compatibility endpoint for 4.x bodies.** Rejected: it would keep the ambiguous omission rules.
