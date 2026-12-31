---
title: "Telemetry"
description: Spans, metrics and attributes that the broker and ExtProc emit through OpenTelemetry. Generated from the source code.
---

# Telemetry

This page lists every span, metric and attribute that the broker and ExtProc create through
the OpenTelemetry API. `tools/telemetrydoc` generates it from the source code, and a test
fails when the page is out of date. Do not edit it by hand. The span and attribute
descriptions are in `docs/reference/telemetry-descriptions.yaml`. After you change a span,
a metric or an attribute, run `just telemetry-doc`.

The page does not list:

- the HTTP server spans and metrics that `otelchi` creates for each inbound request;
- metrics that the OpenTelemetry SDK, the Go runtime or a library creates;
- span events and resource attributes;
- log records. `coding-standards/LOGGING.md` covers them.

A value list can show more values than one span or metric sets. An attribute with an
enumerated Go type lists every constant of the type. A variable or a parameter lists every
constant that the code can assign or pass to it. An attribute that the code sets on the span
in a context is listed under each span of this module that the context can hold. Rules for
adding telemetry are in `coding-standards/OPENTELEMETRY.md`.

## Spans

Error status: whether the span can end with status `Error`.

| Span | Kind | Scope | Error status | Description |
|---|---|---|---|---|
| [`approval.approve`](#approvalapprove) | Internal | `approval` | Yes | Transitions a pending approval to approved. |
| [`approval.consume`](#approvalconsume) | Internal | `approval` | Yes | Marks an approved approval with persistence `once` as consumed. |
| [`approval.created`](#approvalcreated) | Internal | `approval` | Yes | Creates a pending approval, or returns the existing one. |
| [`approval.deny`](#approvaldeny) | Internal | `approval` | Yes | Transitions a pending approval to denied. |
| [`approval.list_pending`](#approvallist_pending) | Internal | `approval` | Yes | Lists the pending approvals of a principal. |
| [`approval.list_permanent`](#approvallist_permanent) | Internal | `approval` | Yes | Lists the permanent approvals and denials of a principal. |
| [`approval.review`](#approvalreview) | Internal | `approval` | Yes | Retrieves an approval by ID for the approval view. |
| [`approval.revoke`](#approvalrevoke) | Internal | `approval` | Yes | Revokes a permanent approval or a permanent denial. It becomes denied, with no persistence. |
| [`approval.sync`](#approvalsync) | Internal | `approval` | Yes | Returns the sync version and the active approvals, grouped by principal and agent. |
| [`encryption.decrypt`](#encryptiondecrypt) | Client | `encryption` | Yes | Decrypts data with the AWS Encryption SDK, through the AWS KMS hierarchical keyring or, with a base64 key, a raw AES keyring. |
| [`encryption.encrypt`](#encryptionencrypt) | Client | `encryption` | Yes | Encrypts data with the AWS Encryption SDK, through the AWS KMS hierarchical keyring or, with a base64 key, a raw AES keyring. |
| [`extproc.approval.gate`](#extprocapprovalgate) | Internal | `extproc` | No | Decides whether a tool call proceeds, needs the user's approval first, or is denied. It does not wait for the approval. |
| [`extproc.assessment`](#extprocassessment) | Internal | `extproc` | Yes | Assesses one tool call with the decision model, evaluates the policy with the answers, and selects the outcome of the call. It starts only if the policy asks for the assessment and no decision or pending approval applies to the call. It ends before the approval gate runs and before ExtProc forwards the call. |
| [`extproc.client_assertion.refresh`](#extprocclient_assertionrefresh) | Internal | `extproc` | Yes | Obtains a new client assertion through the client credentials grant. |
| [`extproc.grant_context.evaluate`](#extprocgrant_contextevaluate) | Client | `extproc` | Yes | Calls the broker's AuthZEN access evaluation endpoint for the subject token and the requested resource. The resolver calls it on a cache miss, once for all concurrent requests for the same token and resource. Caller-policy and consent denials are authorization denials, never cached; only consent denials offer recovery. |
| [`extproc.grant_context.resolve`](#extprocgrant_contextresolve) | Internal | `extproc` | Yes | Returns the delegation permit for the subject token and the requested resource, from ExtProc's permit cache or from the broker. With `grant_context.enabled`, ExtProc resolves it once per request, in the headers phase, and uses it for every OPA decision of the request, including each message of an MCP batch. A permit that expires before a decision fails the request; ExtProc does not resolve it again. |
| [`extproc.opa.evaluate`](#extprocopaevaluate) | Internal | `extproc` | No | Evaluates the OPA policy for a request. |
| [`extproc.token_exchange`](#extproctoken_exchange) | Server | `extproc` | Yes | Handles the request headers of one gateway request in ExtProc. It validates the request metadata and gets an exchanged token from ExtProc's cache or from the broker. For a request with a body, the OPA decision on the body comes after the span ends. |
| [`http.request`](#httprequest) | Client | `telemetryhttp` | Yes | Outbound HTTP call through `telemetryhttp`. The span does not record URLs, headers, bodies or error messages. |
| [`jwks.fetch`](#jwksfetch) | Internal | `jwks` | Yes | Returns the JSON Web Key Set that the URL or file adapter holds, and fails when the set is stale. The URL adapter fetches the set on the first call. |
| [`oauth2.token_proxy`](#oauth2token_proxy) | Internal | `upstream` | Yes | Forwards a token request to the upstream authorization server and returns its response. |
| [`oauth2session.background_refresh`](#oauth2sessionbackground_refresh) | Internal | `oauth2session` | No | Third-party session refresh in the background. It is a new root span, with a link to the span of the request that triggered the refresh. |
| [`oauth2session.service_account_acquire`](#oauth2sessionservice_account_acquire) | Internal | `oauth2session` | Yes | Obtains a service-account token for the requests that share one acquisition and replaces the service-account session, unless a later account version is already cached. It is a new root span, with a link to the span of the request that started it, because it continues when that request stops waiting. |
| [`oauth2session.service_account_token`](#oauth2sessionservice_account_token) | Internal | `oauth2session` | Yes | Returns the token of the linked service account for an agent-subject exchange. Reads the account, repeats the ceiling check, refuses an account that is not ready, then reuses the service-account session or obtains a token from the account's token source and replaces the session. |
| [`storage.add_protected_resource.thirdparty_provider`](#storageadd_protected_resourcethirdparty_provider) | Client | `storage` | Yes | Adds a protected resource to a third-party service and increments the service version. A resource of another service is a `conflict`. |
| [`storage.append.domain_event`](#storageappenddomain_event) | Client | `storage` | Yes | Inserts a ledger row through the connection pool, outside the state-change transaction. |
| [`storage.approve.tool_approval`](#storageapprovetool_approval) | Client | `storage` | Yes | Transitions a pending tool approval to approved in PostgreSQL. |
| [`storage.commit_bootstrap.signing_key`](#storagecommit_bootstrapsigning_key) | Client | `storage` | Yes | Commits the signing key bootstrap transaction, which releases the advisory lock. |
| [`storage.commit_locked.service_account_session`](#storagecommit_lockedservice_account_session) | Client | `storage` | Yes | Stores the replacement of a locked service-account session, keeping its ID, and commits the transaction, which releases the advisory lock. |
| [`storage.commit_locked.user_session`](#storagecommit_lockeduser_session) | Client | `storage` | Yes | Writes the tokens of a locked session when the refresh changed them, and commits the transaction, which releases the row lock. |
| [`storage.consume.client_assertion_replay`](#storageconsumeclient_assertion_replay) | Client | `storage` | Yes | Records the `jti` of a client assertion, or reports a conflict when it is already recorded. |
| [`storage.consume.tool_approval`](#storageconsumetool_approval) | Client | `storage` | Yes | Marks an approved tool approval with persistence `once` as consumed in PostgreSQL. |
| [`storage.count.service_account`](#storagecountservice_account) | Client | `storage` | Yes | Counts the service accounts a third-party service holds. |
| [`storage.count_active.signing_key`](#storagecount_activesigning_key) | Client | `storage` | Yes | Counts the signing keys of a domain that are not removed. |
| [`storage.count_agents_by_principal_and_service.user_grant`](#storagecount_agents_by_principal_and_serviceuser_grant) | Client | `storage` | Yes | Counts the agents whose grants from a principal include a service, including expired grants. |
| [`storage.count_by_expiry.user_session`](#storagecount_by_expiryuser_session) | Client | `storage` | Yes | Counts the sessions by service, access token expiry and refresh token usability for the session health gauge. It runs at each metric export, in a new trace. |
| [`storage.count_by_service.permission_set`](#storagecount_by_servicepermission_set) | Client | `storage` | Yes | Counts the permission sets that include a capability that needs a service. |
| [`storage.count_by_service.user_session`](#storagecount_by_serviceuser_session) | Client | `storage` | Yes | Counts the sessions of a service. |
| [`storage.count_pending.tool_approval`](#storagecount_pendingtool_approval) | Client | `storage` | Yes | Counts the pending approvals of a principal and agent pair that are not expired. |
| [`storage.count_pending_by_agent.tool_approval`](#storagecount_pending_by_agenttool_approval) | Client | `storage` | Yes | Counts the pending approvals of each agent that are not expired, for the `approval.pending` gauge. It runs at each metric export, in a new trace. |
| [`storage.count_referencing_agents.permission_set`](#storagecount_referencing_agentspermission_set) | Client | `storage` | Yes | Counts the agents that reference a permission set. |
| [`storage.count_referencing_capability.user_grant`](#storagecount_referencing_capabilityuser_grant) | Client | `storage` | Yes | Counts the user grants that are not expired and hold a capability. |
| [`storage.count_referencing_permission_set.user_grant`](#storagecount_referencing_permission_setuser_grant) | Client | `storage` | Yes | Counts the user grants that are not expired and include a permission set. |
| [`storage.count_referencing_permission_sets.capability`](#storagecount_referencing_permission_setscapability) | Client | `storage` | Yes | Counts the permission sets that include a capability. |
| [`storage.create.agent`](#storagecreateagent) | Client | `storage` | Yes | Inserts an agent with its client URIs, after it checks that its permission sets and required services exist. |
| [`storage.create.authorization_code`](#storagecreateauthorization_code) | Client | `storage` | Yes | Inserts an authorization code. |
| [`storage.create.capability_group`](#storagecreatecapability_group) | Client | `storage` | Yes | Inserts a capability group with its capabilities and their service scopes in one transaction. A taken canonical ID is a `validation` error. |
| [`storage.create.client_credential`](#storagecreateclient_credential) | Client | `storage` | Yes | Inserts the client credential of an agent. |
| [`storage.create.permission_set`](#storagecreatepermission_set) | Client | `storage` | Yes | Inserts a permission set with its capability entries. |
| [`storage.create.pkce_session`](#storagecreatepkce_session) | Client | `storage` | Yes | Inserts a PKCE session. |
| [`storage.create.refresh_token_session`](#storagecreaterefresh_token_session) | Client | `storage` | Yes | Inserts a refresh token session. |
| [`storage.create.service_account`](#storagecreateservice_account) | Client | `storage` | Yes | Inserts a service account with its encrypted credential; a missing service is not found and a taken canonical ID is a conflict. |
| [`storage.create.signing_key`](#storagecreatesigning_key) | Client | `storage` | Yes | Inserts a signing key. |
| [`storage.create.thirdparty_provider`](#storagecreatethirdparty_provider) | Client | `storage` | Yes | Inserts a third-party service with its protected resources. |
| [`storage.create.tool_approval`](#storagecreatetool_approval) | Client | `storage` | Yes | Inserts a tool approval, or returns the existing pending duplicate. |
| [`storage.create.user_grant`](#storagecreateuser_grant) | Client | `storage` | Yes | Creates a user grant, or updates the grant of the same principal and agent. |
| [`storage.create.user_session`](#storagecreateuser_session) | Client | `storage` | Yes | Inserts the session of a principal and service, or replaces the existing one. A missing service is `not_found`, and a changed issuer or resource of the service is a `conflict`. |
| [`storage.create_current.signing_key`](#storagecreate_currentsigning_key) | Client | `storage` | Yes | Inserts a signing key as the current key of its domain and demotes the previous current key, in one transaction. |
| [`storage.create_if_absent.user_session`](#storagecreate_if_absentuser_session) | Client | `storage` | Yes | Inserts the session of a principal and service unless one exists. It reads an existing session in a `storage.find_by_principal_and_service.user_session` child span. |
| [`storage.create_successor.refresh_token_session`](#storagecreate_successorrefresh_token_session) | Client | `storage` | Yes | Inserts the refresh token session that replaces a used one, in a `storage.create.refresh_token_session` child span. It requires the token rotation transaction. |
| [`storage.current_time.domain_event`](#storagecurrent_timedomain_event) | Client | `storage` | Yes | Reads the PostgreSQL clock to compute a fixed cutoff for a retention run. |
| [`storage.delete.agent`](#storagedeleteagent) | Client | `storage` | Yes | Deletes an agent with its grants and client URIs. Deleting a missing agent succeeds. |
| [`storage.delete.agent_grant`](#storagedeleteagent_grant) | Client | `storage` | Yes | Deletes an agent self-grant, optionally matching its incarnation and version, and returns the erased state. |
| [`storage.delete.capability_group`](#storagedeletecapability_group) | Client | `storage` | Yes | Deletes a capability group with its capabilities unless a permission set includes or an active user grant holds one of them, in a serializable transaction that it tries up to three times. Deleting a missing group succeeds. |
| [`storage.delete.client_credential`](#storagedeleteclient_credential) | Client | `storage` | Yes | Deletes the client credential of an agent. |
| [`storage.delete.permission_set`](#storagedeletepermission_set) | Client | `storage` | Yes | Deletes a permission set that no agent and no active user grant references, in a serializable transaction that it tries up to three times. Deleting a missing permission set succeeds. |
| [`storage.delete.pkce_session`](#storagedeletepkce_session) | Client | `storage` | Yes | Deletes a PKCE session by its signature. |
| [`storage.delete.service_account`](#storagedeleteservice_account) | Client | `storage` | Yes | Deletes a service account and its credential, optionally only at an expected version. |
| [`storage.delete.signing_key`](#storagedeletesigning_key) | Client | `storage` | Yes | Removes a signing key of a domain. Removing the last active key, the current key or the key that signs now is a `conflict`. |
| [`storage.delete.thirdparty_provider`](#storagedeletethirdparty_provider) | Client | `storage` | Yes | Deletes a third-party service that no agent service requirement and no active user grant references. Deleting a missing service succeeds. |
| [`storage.delete.user_grant`](#storagedeleteuser_grant) | Client | `storage` | Yes | Deletes a user grant by ID. Deleting a missing grant succeeds. |
| [`storage.delete.user_session`](#storagedeleteuser_session) | Client | `storage` | Yes | Deletes a session by ID. |
| [`storage.delete_by_agent.user_grant`](#storagedelete_by_agentuser_grant) | Client | `storage` | Yes | Deletes the grants of an agent. |
| [`storage.delete_by_principal_and_agent.user_grant`](#storagedelete_by_principal_and_agentuser_grant) | Client | `storage` | Yes | Deletes the grant of a principal and agent pair and returns it. |
| [`storage.delete_by_principal_and_service.user_session`](#storagedelete_by_principal_and_serviceuser_session) | Client | `storage` | Yes | Deletes the session of a principal and service. |
| [`storage.delete_expired.authorization_code`](#storagedelete_expiredauthorization_code) | Client | `storage` | Yes | Deletes the expired authorization codes. |
| [`storage.delete_expired.client_assertion_replay`](#storagedelete_expiredclient_assertion_replay) | Client | `storage` | Yes | Deletes the expired client assertion replay records. |
| [`storage.delete_expired.pkce_session`](#storagedelete_expiredpkce_session) | Client | `storage` | Yes | Deletes the expired PKCE sessions. |
| [`storage.delete_expired.refresh_token_session`](#storagedelete_expiredrefresh_token_session) | Client | `storage` | Yes | Deletes the expired refresh token sessions. |
| [`storage.delete_recorded_before.domain_event`](#storagedelete_recorded_beforedomain_event) | Client | `storage` | Yes | Deletes one batch of ledger rows older than the retention cutoff, oldest first. |
| [`storage.delete_unchanged.service_account_session`](#storagedelete_unchangedservice_account_session) | Client | `storage` | Yes | Removes a service-account session for the session sweep, only if it has not changed since the sweep listed it. |
| [`storage.deny.tool_approval`](#storagedenytool_approval) | Client | `storage` | Yes | Transitions a pending tool approval to denied in PostgreSQL. |
| [`storage.exists_other_with_client_id.agent`](#storageexists_other_with_client_idagent) | Client | `storage` | Yes | Checks whether an agent other than the given one uses a `client_id`. |
| [`storage.find.authorization_code`](#storagefindauthorization_code) | Client | `storage` | Yes | Retrieves an authorization code that is not expired by its code hash. |
| [`storage.find.pkce_session`](#storagefindpkce_session) | Client | `storage` | Yes | Retrieves a PKCE session by its signature. |
| [`storage.find.refresh_token_session`](#storagefindrefresh_token_session) | Client | `storage` | Yes | Retrieves a refresh token session by its signature. |
| [`storage.find_by_agent_and_service.service_account_session`](#storagefind_by_agent_and_serviceservice_account_session) | Client | `storage` | Yes | Reads the service-account session of an agent and a service, with its encrypted token. |
| [`storage.find_by_principal_and_agent.user_grant`](#storagefind_by_principal_and_agentuser_grant) | Client | `storage` | Yes | Retrieves the grant of a principal and agent pair. |
| [`storage.find_by_principal_and_service.user_session`](#storagefind_by_principal_and_serviceuser_session) | Client | `storage` | Yes | Retrieves the session of a principal and service. A missing session is a success with no result. |
| [`storage.find_by_protected_resource.thirdparty_provider`](#storagefind_by_protected_resourcethirdparty_provider) | Client | `storage` | Yes | Retrieves the third-party service that lists a protected resource. An unregistered resource is `not_found`. |
| [`storage.find_pending.tool_approval`](#storagefind_pendingtool_approval) | Client | `storage` | Yes | Retrieves the pending approval that is not expired for a principal, agent, tool and arguments hash. |
| [`storage.get.agent`](#storagegetagent) | Client | `storage` | Yes | Retrieves an agent by ID from PostgreSQL. |
| [`storage.get.agent_grant`](#storagegetagent_grant) | Client | `storage` | Yes | Reads the saved agent self-grant, including expired grants, without accessing same-text human grants. |
| [`storage.get.capability_group`](#storagegetcapability_group) | Client | `storage` | Yes | Retrieves a capability group by ID, with its capabilities and their service scopes. |
| [`storage.get.client_credential`](#storagegetclient_credential) | Client | `storage` | Yes | Retrieves the client credential of an agent. |
| [`storage.get.permission_set`](#storagegetpermission_set) | Client | `storage` | Yes | Retrieves a permission set by ID, with its capability entries. |
| [`storage.get.service_account`](#storagegetservice_account) | Client | `storage` | Yes | Reads one service account of a service by its ID. |
| [`storage.get.signing_key`](#storagegetsigning_key) | Client | `storage` | Yes | Retrieves a signing key of a domain by its key ID, unless the key is removed. |
| [`storage.get.thirdparty_provider`](#storagegetthirdparty_provider) | Client | `storage` | Yes | Retrieves a third-party service by ID. |
| [`storage.get.tool_approval`](#storagegettool_approval) | Client | `storage` | Yes | Retrieves a tool approval by ID from PostgreSQL. |
| [`storage.get.user_grant`](#storagegetuser_grant) | Client | `storage` | Yes | Retrieves a user grant by ID. |
| [`storage.get.user_session`](#storagegetuser_session) | Client | `storage` | Yes | Retrieves a session by ID. |
| [`storage.get_by_canonical_id.agent`](#storageget_by_canonical_idagent) | Client | `storage` | Yes | Looks up the agent ID of a canonical ID, then retrieves the agent in a `storage.get.agent` child span. |
| [`storage.get_by_canonical_id.permission_set`](#storageget_by_canonical_idpermission_set) | Client | `storage` | Yes | Looks up the permission set ID of a canonical ID, then retrieves the permission set in a `storage.get.permission_set` child span. |
| [`storage.get_by_canonical_id.service_account`](#storageget_by_canonical_idservice_account) | Client | `storage` | Yes | Reads one service account of a service by its canonical ID. |
| [`storage.get_by_canonical_id.thirdparty_provider`](#storageget_by_canonical_idthirdparty_provider) | Client | `storage` | Yes | Looks up the service ID of a canonical ID, then retrieves the third-party service in a `storage.get.thirdparty_provider` child span. |
| [`storage.get_by_client_id.agent`](#storageget_by_client_idagent) | Client | `storage` | Yes | Retrieves the agent with a `client_id`. |
| [`storage.get_by_client_id.client_credential`](#storageget_by_client_idclient_credential) | Client | `storage` | Yes | Retrieves the client credential of the agent whose ID is the `client_id`, in a `storage.get.client_credential` child span. |
| [`storage.get_by_client_uri.agent`](#storageget_by_client_uriagent) | Client | `storage` | Yes | Retrieves the agent that registered a Client ID Metadata Document URL. When only a registered URL pattern matches, it retrieves that agent in a `storage.get.agent` child span. |
| [`storage.get_by_external_id.agent`](#storageget_by_external_idagent) | Client | `storage` | Yes | Retrieves the agent with an external ID. |
| [`storage.get_by_ids.agent`](#storageget_by_idsagent) | Client | `storage` | Yes | Retrieves the agents with the given IDs, with their client URIs. A missing ID is left out. |
| [`storage.get_by_ids.capability`](#storageget_by_idscapability) | Client | `storage` | Yes | Retrieves the capabilities with the given IDs, with their service scopes. A missing ID is left out. |
| [`storage.get_by_ids.permission_set`](#storageget_by_idspermission_set) | Client | `storage` | Yes | Retrieves the permission sets with the given IDs, with their capability entries. A missing ID is left out. |
| [`storage.get_by_ids.thirdparty_provider`](#storageget_by_idsthirdparty_provider) | Client | `storage` | Yes | Retrieves the third-party services with the given IDs. A missing ID is left out. |
| [`storage.get_canonical_ids.permission_set`](#storageget_canonical_idspermission_set) | Client | `storage` | Yes | Retrieves the canonical IDs of the given permission sets. |
| [`storage.get_canonical_ids.thirdparty_provider`](#storageget_canonical_idsthirdparty_provider) | Client | `storage` | Yes | Retrieves the canonical IDs of the given third-party services. The session health gauge calls it at each metric export after `storage.count_by_expiry.user_session`, in a separate trace. |
| [`storage.get_ceilings.service_account`](#storageget_ceilingsservice_account) | Client | `storage` | Yes | Reads only linked account identities, kinds and scope ceilings in one credential-free database snapshot. |
| [`storage.get_current.signing_key`](#storageget_currentsigning_key) | Client | `storage` | Yes | Retrieves the key of a domain to sign with. It is the current key once it activates, and the most recently activated key before that. |
| [`storage.get_key_set_version.signing_key`](#storageget_key_set_versionsigning_key) | Client | `storage` | Yes | Reads the version of the signing key set, which changes with every committed key change. |
| [`storage.get_references.domain_event`](#storageget_referencesdomain_event) | Client | `storage` | Yes | Reads current operator-defined display names for agents, permission sets, and third-party services in one query for typed audit records. Missing IDs are left out. |
| [`storage.get_version.approval_sync`](#storageget_versionapproval_sync) | Client | `storage` | Yes | Retrieves the current approval sync version. |
| [`storage.get_with_links.agent`](#storageget_with_linksagent) | Client | `storage` | Yes | Reads one agent's definition and its service account links in one statement, so agent-subject token exchange checks a declaration and links committed together. |
| [`storage.increment_version.approval_sync`](#storageincrement_versionapproval_sync) | Client | `storage` | Yes | Increments the approval sync version and issues `NOTIFY`. With the PostgreSQL approval repository, a trigger increments the version and this span is absent. |
| [`storage.is_linked.service_account_link`](#storageis_linkedservice_account_link) | Client | `storage` | Yes | Checks whether any agent links a service account, independently of saved grants. |
| [`storage.list.agent`](#storagelistagent) | Client | `storage` | Yes | Lists all agents with their client URIs. |
| [`storage.list.capability_group`](#storagelistcapability_group) | Client | `storage` | Yes | Lists all capability groups by name, with their capabilities and their service scopes. |
| [`storage.list.permission_set`](#storagelistpermission_set) | Client | `storage` | Yes | Lists all permission sets, or those that include a capability that needs one service. |
| [`storage.list.service_account`](#storagelistservice_account) | Client | `storage` | Yes | Lists the service accounts of a service in canonical ID byte order. |
| [`storage.list.service_account_session`](#storagelistservice_account_session) | Client | `storage` | Yes | Lists one page of service-account sessions in ID order for the session sweep, without their tokens. |
| [`storage.list.thirdparty_provider`](#storagelistthirdparty_provider) | Client | `storage` | Yes | Lists all third-party services. |
| [`storage.list.user_grants_by_principal`](#storagelistuser_grants_by_principal) | Client | `storage` | Yes | Retrieves the active grants of a principal across all agents. |
| [`storage.list_active.signing_key`](#storagelist_activesigning_key) | Client | `storage` | Yes | Lists the signing keys of a domain that are not removed. |
| [`storage.list_active.tool_approval`](#storagelist_activetool_approval) | Client | `storage` | Yes | Lists the approvals and denials that are not consumed. A pending approval must not be expired, and a session-scoped one must belong to an active agent session. |
| [`storage.list_active_by_principal.user_session`](#storagelist_active_by_principaluser_session) | Client | `storage` | Yes | Lists the sessions of a principal that do not require reauthentication. |
| [`storage.list_active_services_by_principal.user_session`](#storagelist_active_services_by_principaluser_session) | Client | `storage` | Yes | Lists the services of the sessions of a principal that do not require reauthentication. |
| [`storage.list_agents_by_principal_and_service.user_grant`](#storagelist_agents_by_principal_and_serviceuser_grant) | Client | `storage` | Yes | Lists the agents whose grants from a principal include a service, including expired grants. |
| [`storage.list_by_permission_set.agent`](#storagelist_by_permission_setagent) | Client | `storage` | Yes | Lists the agents that declare a permission set, for the check before a permission set update. |
| [`storage.list_by_principal.domain_event`](#storagelist_by_principaldomain_event) | Client | `storage` | Yes | Reads one page of the ledger rows of one principal for the listed event identifiers, newest first, through the connection pool. It serves the activity API. |
| [`storage.list_by_principal.user_session`](#storagelist_by_principaluser_session) | Client | `storage` | Yes | Lists the sessions of a principal, including those that require reauthentication. |
| [`storage.list_by_principal_and_agent.user_grant`](#storagelist_by_principal_and_agentuser_grant) | Client | `storage` | Yes | Lists the grants of a principal and agent pair, including expired ones. |
| [`storage.list_expiring.user_session`](#storagelist_expiringuser_session) | Client | `storage` | Yes | Lists one page of sessions for the session sweep, whose access token expires by a threshold and whose refresh token the provider has not rejected. |
| [`storage.list_permanent.tool_approval`](#storagelist_permanenttool_approval) | Client | `storage` | Yes | Lists the permanent approvals and denials of a principal. |
| [`storage.list_protected_resources.thirdparty_provider`](#storagelist_protected_resourcesthirdparty_provider) | Client | `storage` | Yes | Lists the protected resources of a third-party service, with the service version. |
| [`storage.list_summaries_by_principal.user_session`](#storagelist_summaries_by_principaluser_session) | Client | `storage` | Yes | Lists the sessions of a principal without their tokens. |
| [`storage.load_links.agent`](#storageload_linksagent) | Client | `storage` | Yes | Loads the service account links of the given agents in one query. Admin agent reads, agent updates and reconciliation, and Agent Grant writes call it; OAuth2 client lookups and other agent reads do not. |
| [`storage.lock.capability_model`](#storagelockcapability_model) | Client | `storage` | Yes | Takes the advisory lock that serializes agent, permission-set, capability and grant writes across replicas. The guarded write runs after the span ends. |
| [`storage.lock.service_account_session`](#storagelockservice_account_session) | Client | `storage` | Yes | Waits for a locked-session slot and a connection, begins a transaction, takes the advisory lock over kind, agent and service, and reads the current service-account session. The token source runs after the span ends. |
| [`storage.lock.user_session`](#storagelockuser_session) | Client | `storage` | Yes | Waits for a locked-session slot and a connection, begins a transaction and reads the session of a principal and service with a row lock. The token refresh runs after the span ends. |
| [`storage.lock_bootstrap.signing_key`](#storagelock_bootstrapsigning_key) | Client | `storage` | Yes | Takes the advisory lock that serializes signing key bootstrap across replicas. The bootstrap runs after the span ends. |
| [`storage.mark_used.authorization_code`](#storagemark_usedauthorization_code) | Client | `storage` | Yes | Marks an unused authorization code as used. |
| [`storage.mark_used.refresh_token_session`](#storagemark_usedrefresh_token_session) | Client | `storage` | Yes | Marks an unused refresh token session as used. |
| [`storage.record_discovery_failure.thirdparty_provider`](#storagerecord_discovery_failurethirdparty_provider) | Client | `storage` | Yes | Records a failed metadata discovery of a third-party service at an expected version. A stale attempt is a `conflict`. |
| [`storage.remove_protected_resource.thirdparty_provider`](#storageremove_protected_resourcethirdparty_provider) | Client | `storage` | Yes | Removes a protected resource from a third-party service and increments the service version. |
| [`storage.rename_protected_resource.thirdparty_provider`](#storagerename_protected_resourcethirdparty_provider) | Client | `storage` | Yes | Renames a protected resource of a third-party service and increments the service version. |
| [`storage.resolve_canonical_id.capability`](#storageresolve_canonical_idcapability) | Client | `storage` | Yes | Looks up the capability ID of a canonical ID. |
| [`storage.resolve_canonical_id.capability_group`](#storageresolve_canonical_idcapability_group) | Client | `storage` | Yes | Looks up the capability group ID of a canonical ID. |
| [`storage.revoke_by_agent.refresh_token_session`](#storagerevoke_by_agentrefresh_token_session) | Client | `storage` | Yes | Revokes the unused refresh token sessions of an agent. |
| [`storage.revoke_by_principal_and_agent.refresh_token_session`](#storagerevoke_by_principal_and_agentrefresh_token_session) | Client | `storage` | Yes | Revokes the unused refresh token sessions of a principal and agent pair. |
| [`storage.revoke_by_request.refresh_token_session`](#storagerevoke_by_requestrefresh_token_session) | Client | `storage` | Yes | Revokes the unused refresh token sessions of a token request. |
| [`storage.revoke_permanent.tool_approval`](#storagerevoke_permanenttool_approval) | Client | `storage` | Yes | Revokes a permanent approval or a permanent denial in PostgreSQL. It becomes denied, with no persistence. |
| [`storage.rotate.client_credential`](#storagerotateclient_credential) | Client | `storage` | Yes | Replaces the client credential of an agent in one transaction. |
| [`storage.save.agent_grant`](#storagesaveagent_grant) | Client | `storage` | Yes | Inserts an absent self-grant with a fresh identity or replaces the exact saved grant incarnation and version. |
| [`storage.set_current.signing_key`](#storageset_currentsigning_key) | Client | `storage` | Yes | Makes a signing key the current key of its domain from an activation time, and demotes the previous current key. |
| [`storage.set_public_jwk.signing_key`](#storageset_public_jwksigning_key) | Client | `storage` | Yes | Stores the public JWK of a signing key that has none. |
| [`storage.update.agent`](#storageupdateagent) | Client | `storage` | Yes | Updates an agent and replaces its client URIs, in a transaction that also checks that its permission sets and required services exist. |
| [`storage.update.capability_group`](#storageupdatecapability_group) | Client | `storage` | Yes | Replaces a capability group and its capabilities, in a serializable transaction that it tries up to three times. Removing a capability that a permission set includes or an active user grant holds is a `conflict`. |
| [`storage.update.permission_set`](#storageupdatepermission_set) | Client | `storage` | Yes | Updates a permission set and replaces its capability entries, in a serializable transaction that it tries up to three times. It first checks that the agents that declare the set are unchanged; a changed agent is a `conflict`. |
| [`storage.update.service_account`](#storageupdateservice_account) | Client | `storage` | Yes | Updates a service account and increments its version, optionally only at an expected version. |
| [`storage.update.thirdparty_provider`](#storageupdatethirdparty_provider) | Client | `storage` | Yes | Updates a third-party service, optionally only at an expected version. Changing the issuer or the resource of a service that has user sessions is a `conflict`. |
| [`storage.update.user_grant`](#storageupdateuser_grant) | Client | `storage` | Yes | Updates the validity and the granted permission sets of a user grant, in a transaction that also checks that the permission sets exist. |
| [`tokenexchange.access_evaluation`](#tokenexchangeaccess_evaluation) | Internal | `tokenexchange` | Yes | Answers an AuthZEN access evaluation request, such as one from ExtProc's grant context. It checks whether the user's grant lets the agent access the requested resource, and does not issue a token. |
| [`tokenexchange.exchange`](#tokenexchangeexchange) | Internal | `tokenexchange` | Yes | RFC 8693 token exchange request in the broker. |
| [`tokenexchange.get_valid_access_token`](#tokenexchangeget_valid_access_token) | Internal | `tokenexchange` | No | Returns the access token of the session. Refreshes it during the request when it has expired, and starts a background refresh when it expires within the refresh lookahead. |
| [`tokenexchange.impersonation`](#tokenexchangeimpersonation) | Internal | `tokenexchange` | Yes | RFC 8693 impersonation request in the broker. |
| [`tokenexchange.impersonation.opa_evaluate`](#tokenexchangeimpersonationopa_evaluate) | Internal | `tokenexchange` | Yes | Evaluates one impersonation rule's OPA decision on the policy revision the request read before its first rule. An explicit deny lets later rules run; an invalid decision, an error, a timeout or a cancellation stops the request. |
| [`tokenexchange.resolve_agent_grant`](#tokenexchangeresolve_agent_grant) | Internal | `tokenexchange` | Yes | Checks an agent subject's own grant, its staleness, the coverage of the requested service, the agent's account link and the linked account's ceiling, without reading a credential. |
| [`tokenexchange.token_exchange.opa_evaluate`](#tokenexchangetoken_exchangeopa_evaluate) | Internal | `tokenexchange` | Yes | Evaluates the third-party caller policy for exchange, AuthZEN evaluation or approval authentication on one pinned OPA revision. An allow continues authorization; a deny stops it; an invalid decision or evaluation failure fails closed. |
| [`tokenexchange.verify_agent_access`](#tokenexchangeverify_agent_access) | Internal | `tokenexchange` | Yes | Checks that the principal has an active grant for the agent. |

## Metrics

| Metric | Instrument | Unit | Scope | Description |
|---|---|---|---|---|
| [`approval.long_poll.connections`](#approvallong_pollconnections) | Int64UpDownCounter | `{connection}` | `approval` | Number of active long-poll connections |
| [`approval.pending`](#approvalpending) | Int64ObservableGauge | `{approval}` | `approval` | Pending, unexpired tool approvals by agent |
| [`domain_events.write.duration`](#domain_eventswriteduration) | Float64Histogram | `s` | `domain_events` | Duration of domain event ledger write attempts |
| [`domain_events.write_failures`](#domain_eventswrite_failures) | Int64Counter | `{event}` | `domain_events` | Failed domain event ledger write attempts |
| [`extproc.approval.decisions`](#extprocapprovaldecisions) | Int64Counter | `{decision}` | `extproc` | Approval gate decisions on tool calls, by outcome |
| [`extproc.approval.sync_age`](#extprocapprovalsync_age) | Int64ObservableGauge | `s` | `extproc` | Seconds since the last successful approval sync |
| [`extproc.assessment.listings`](#extprocassessmentlistings) | Int64Counter | `{listing}` | `extproc` | Observed tools/list responses, by use of the response |
| [`extproc.assessment.model_request_duration`](#extprocassessmentmodel_request_duration) | Float64Histogram | `s` | `extproc` | Duration of model requests to the decision endpoint in seconds, by assessment status |
| [`extproc.assessment.requests`](#extprocassessmentrequests) | Int64Counter | `{assessment}` | `extproc` | Assessed tool calls, by assessment status and selected outcome |
| [`extproc.assessment.tool_definitions`](#extprocassessmenttool_definitions) | Int64ObservableGauge | `{definition}` | `extproc` | Tool definitions that ExtProc keeps in memory |
| [`extproc.token_exchange.duration`](#extproctoken_exchangeduration) | Float64Histogram | `s` | `extproc` | Duration of token exchange requests in seconds |
| [`extproc.token_exchange.requests`](#extproctoken_exchangerequests) | Int64Counter | `{request}` | `extproc` | Total number of token exchange requests processed by ExtProc |
| [`oauth2session.proactive_refresh.dropped`](#oauth2sessionproactive_refreshdropped) | Int64Counter | `{refresh}` | `oauth2session` | Background session refreshes dropped because the pool is full |
| [`oauth2session.proactive_refresh.failed`](#oauth2sessionproactive_refreshfailed) | Int64Counter | `{refresh}` | `oauth2session` | Admitted background session refreshes that failed |
| [`oauth2session.proactive_refresh.triggered`](#oauth2sessionproactive_refreshtriggered) | Int64Counter | `{refresh}` | `oauth2session` | Background session refreshes admitted to the pool |
| [`oauth2session.sessions`](#oauth2sessionsessions) | Int64ObservableGauge | `{session}` | `oauth2session` | Stored third-party sessions by service, access-token expiry class and refreshability |
| [`oauth2session.sweep.duration`](#oauth2sessionsweepduration) | Float64Histogram | `s` | `oauth2session` | Duration of admin session sweep requests by outcome |
| [`oauth2session.sweep.failed`](#oauth2sessionsweepfailed) | Int64Counter | `{refresh}` | `oauth2session` | Admin sweep candidates that could not be refreshed |
| [`oauth2session.sweep.refreshed`](#oauth2sessionsweeprefreshed) | Int64Counter | `{refresh}` | `oauth2session` | Sessions refreshed and committed by an admin sweep |
| [`oauth2session.sweep.service_account_sessions_removed`](#oauth2sessionsweepservice_account_sessions_removed) | Int64Counter | `{session}` | `oauth2session` | Service-account sessions removed by an admin sweep |
| [`oauth2session.sweep.skipped`](#oauth2sessionsweepskipped) | Int64Counter | `{refresh}` | `oauth2session` | Admin sweep candidates skipped because they were already refreshed or deleted |
| [`tokenexchange.impersonation_opa.bundle_download_age`](#tokenexchangeimpersonation_opabundle_download_age) | Float64ObservableGauge | `s` | `tokenexchange` | Seconds since each impersonation policy bundle was last downloaded successfully |
| [`tokenexchange.impersonation_opa.bundle_downloads`](#tokenexchangeimpersonation_opabundle_downloads) | Int64Counter | `{download}` | `tokenexchange` | Impersonation policy bundle download attempts by bundle and outcome |
| [`tokenexchange.impersonation_opa.revision_age`](#tokenexchangeimpersonation_oparevision_age) | Float64ObservableGauge | `s` | `tokenexchange` | Seconds since the active impersonation policy revision was admitted |
| [`tokenexchange.impersonation_opa.revisions`](#tokenexchangeimpersonation_oparevisions) | Int64Counter | `{revision}` | `tokenexchange` | Candidate impersonation policy revisions by outcome and reason |
| [`tokenexchange.token_exchange_opa.bundle_download_age`](#tokenexchangetoken_exchange_opabundle_download_age) | Float64ObservableGauge | `s` | `tokenexchange` | Seconds since each token exchange policy bundle was last downloaded successfully |
| [`tokenexchange.token_exchange_opa.bundle_downloads`](#tokenexchangetoken_exchange_opabundle_downloads) | Int64Counter | `{download}` | `tokenexchange` | Token exchange policy bundle download attempts by bundle and outcome |
| [`tokenexchange.token_exchange_opa.revision_age`](#tokenexchangetoken_exchange_oparevision_age) | Float64ObservableGauge | `s` | `tokenexchange` | Seconds since the active token exchange policy revision was admitted |
| [`tokenexchange.token_exchange_opa.revisions`](#tokenexchangetoken_exchange_oparevisions) | Int64Counter | `{revision}` | `tokenexchange` | Candidate token exchange policy revisions by outcome and reason |

## Span attributes

### approval.approve

Transitions a pending approval to approved.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.id` | any `string` |
| `approval.persistence` | [`internal/domain/storage.ApprovalPersistence`](#internaldomainstorageapprovalpersistence) |
| `approval.principal` | any `string` |
| `approval.tool_name` | any `string` |
| `approval.tool_pattern` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.consume

Marks an approved approval with persistence `once` as consumed.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.agent_id` | any `string` |
| `approval.id` | any `string` |
| `approval.tool_name` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.created

Creates a pending approval, or returns the existing one.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.agent_id` | any `string` |
| `approval.id` | any `string` |
| `approval.is_new` | any `bool` |
| `approval.principal` | any `string` |
| `approval.tool_name` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.deny

Transitions a pending approval to denied.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.id` | any `string` |
| `approval.principal` | any `string` |
| `approval.tool_name` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.list_pending

Lists the pending approvals of a principal.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.count` | any `int` |
| `approval.principal` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.list_permanent

Lists the permanent approvals and denials of a principal.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.count` | any `int` |
| `approval.principal` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.review

Retrieves an approval by ID for the approval view.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.id` | any `string` |
| `approval.principal` | any `string` |
| `approval.status` | [`internal/domain/storage.ApprovalStatus`](#internaldomainstorageapprovalstatus) |
| `approval.tool_name` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.revoke

Revokes a permanent approval or a permanent denial. It becomes denied, with no persistence.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.agent_id` | any `string` |
| `approval.id` | any `string` |
| `approval.tool_name` | any `string` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### approval.sync

Returns the sync version and the active approvals, grouped by principal and agent.

Started in `internal/domain/approval/service.go`.

| Attribute | Values |
|---|---|
| `approval.pair_count` | any `int` |
| `approval.sync_version` | any `int64` |
| `error.type` | [`internal/domain/approval.spanErrorType`](#internaldomainapprovalspanerrortype) |

### encryption.decrypt

Decrypts data with the AWS Encryption SDK, through the AWS KMS hierarchical keyring or, with a base64 key, a raw AES keyring.

Started in `internal/adapters/encryption/aws/adapter.go`.

| Attribute | Values |
|---|---|
| `encryption.key_type` | `aws_kms` |
| `encryption.outcome` | `canceled` |
| `error.type` | [`internal/domain/encryption.ErrorKind`](#internaldomainencryptionerrorkind) |

### encryption.encrypt

Encrypts data with the AWS Encryption SDK, through the AWS KMS hierarchical keyring or, with a base64 key, a raw AES keyring.

Started in `internal/adapters/encryption/aws/adapter.go`.

| Attribute | Values |
|---|---|
| `encryption.key_type` | `aws_kms` |
| `encryption.outcome` | `canceled` |
| `error.type` | [`internal/domain/encryption.ErrorKind`](#internaldomainencryptionerrorkind) |

### extproc.approval.gate

Decides whether a tool call proceeds, needs the user's approval first, or is denied. It does not wait for the approval.

Started in `internal/extproc/approval/gate.go`.

| Attribute | Values |
|---|---|
| `approval.outcome` | `deny`, `elicit`, `proceed` |

### extproc.assessment

Assesses one tool call with the decision model, evaluates the policy with the answers, and selects the outcome of the call. It starts only if the policy asks for the assessment and no decision or pending approval applies to the call. It ends before the approval gate runs and before ExtProc forwards the call.

Started in `internal/extproc/assessment/assessor.go`.

| Attribute | Values |
|---|---|
| `assessment.outcome` | [`internal/extproc/assessment.Outcome`](#internalextprocassessmentoutcome) |
| `assessment.status` | [`internal/extproc/assessment.Status`](#internalextprocassessmentstatus) |
| `assessment.unavailable_reason` | [`internal/extproc/assessment.UnavailableReason`](#internalextprocassessmentunavailablereason) |
| `error.type` | `timeout`, [`internal/extproc/assessment.UnavailableReason`](#internalextprocassessmentunavailablereason) |

### extproc.client_assertion.refresh

Obtains a new client assertion through the client credentials grant.

Started in `internal/extproc/server/exchanger.go`.

| Attribute | Values |
|---|---|
| `error.type` | [`internal/extproc/server.ErrorKind`](#internalextprocservererrorkind) |
| `http.response.status_code` | any `int` |
| `token_exchange.dependency` | [`internal/extproc/server.Dependency`](#internalextprocserverdependency) |
| `token_exchange.exchange_kind` | [`internal/extproc/server.ExchangeKind`](#internalextprocserverexchangekind) |
| `token_exchange.failure_detail` | [`internal/extproc/server.FailureDetail`](#internalextprocserverfailuredetail) |
| `token_exchange.failure_stage` | [`internal/extproc/server.FailureStage`](#internalextprocserverfailurestage) |
| `token_exchange.oauth_error_code` | any `string` |
| `token_exchange.operation` | [`internal/extproc/server.Operation`](#internalextprocserveroperation) |
| `token_exchange.outcome` | [`internal/extproc/server.Outcome`](#internalextprocserveroutcome) |
| `token_exchange.recovery_action` | [`internal/extproc/server.RecoveryAction`](#internalextprocserverrecoveryaction) |
| `token_exchange.recovery_target` | [`internal/extproc/server.RecoveryTarget`](#internalextprocserverrecoverytarget) |

### extproc.grant_context.evaluate

Calls the broker's AuthZEN access evaluation endpoint for the subject token and the requested resource. The resolver calls it on a cache miss, once for all concurrent requests for the same token and resource. Caller-policy and consent denials are authorization denials, never cached; only consent denials offer recovery.

Started in `internal/extproc/grantcontext/client.go`.

| Attribute | Values |
|---|---|
| `error.type` | `unavailable`, any `string` |
| `token_exchange.failure_detail` | `caller_canceled`, `grant_context_denied`, `grant_context_unavailable`, `none` |
| `token_exchange.operation` | `grant_resolution` |
| `token_exchange.outcome` | `authorization_denied`, `canceled`, `infrastructure_error`, `success` |

### extproc.grant_context.resolve

Returns the delegation permit for the subject token and the requested resource, from ExtProc's permit cache or from the broker. With `grant_context.enabled`, ExtProc resolves it once per request, in the headers phase, and uses it for every OPA decision of the request, including each message of an MCP batch. A permit that expires before a decision fails the request; ExtProc does not resolve it again.

Started in `internal/extproc/grantcontext/resolver.go`.

| Attribute | Values |
|---|---|
| `error.type` | `unavailable`, any `string` |
| `grant_context.cache` | `hit`, `miss` |
| `token_exchange.failure_detail` | `caller_canceled`, `grant_context_denied`, `grant_context_unavailable`, `none` |
| `token_exchange.operation` | `grant_resolution` |
| `token_exchange.outcome` | `authorization_denied`, `canceled`, `infrastructure_error`, `success` |

### extproc.opa.evaluate

Evaluates the OPA policy for a request.

Started in `internal/extproc/authorization/authorizer.go`.

| Attribute | Values |
|---|---|
| `authorization.action` | `deny`, any `string` |
| `authorization.duration_ms` | any `int64` |
| `authorization.method` | any `string` |
| `authorization.protocol` | any `string` |
| `authorization.result_code` | `assessment_requested`, `error`, `ok`, `timeout`, `undefined`, `undefined_action`, `unsupported_action` |
| `authorization.target_server_name` | any `string` |
| `authorization.tool_name` | any `string` |

### extproc.token_exchange

Handles the request headers of one gateway request in ExtProc. It validates the request metadata and gets an exchanged token from ExtProc's cache or from the broker. For a request with a body, the OPA decision on the body comes after the span ends.

Started in `internal/extproc/server/server.go`.

| Attribute | Values |
|---|---|
| `error.type` | [`internal/extproc/server.ErrorKind`](#internalextprocservererrorkind) |
| `token_exchange.broker_status_code` | any `int` |
| `token_exchange.dependency` | [`internal/extproc/server.Dependency`](#internalextprocserverdependency) |
| `token_exchange.exchange_kind` | [`internal/extproc/server.ExchangeKind`](#internalextprocserverexchangekind) |
| `token_exchange.failure_detail` | [`internal/extproc/server.FailureDetail`](#internalextprocserverfailuredetail) |
| `token_exchange.failure_stage` | [`internal/extproc/server.FailureStage`](#internalextprocserverfailurestage) |
| `token_exchange.oauth_error_code` | any `string` |
| `token_exchange.operation` | [`internal/extproc/server.Operation`](#internalextprocserveroperation) |
| `token_exchange.outcome` | [`internal/extproc/server.Outcome`](#internalextprocserveroutcome) |
| `token_exchange.recovery_action` | [`internal/extproc/server.RecoveryAction`](#internalextprocserverrecoveryaction) |
| `token_exchange.recovery_target` | [`internal/extproc/server.RecoveryTarget`](#internalextprocserverrecoverytarget) |

### http.request

Outbound HTTP call through `telemetryhttp`. The span does not record URLs, headers, bodies or error messages.

Started in `internal/telemetryhttp/transport.go`.

| Attribute | Values |
|---|---|
| `error.type` | `network_error`, `response_close_failed`, `response_read_failed`, any `string` |
| `http.request.method` | any `string` |
| `http.response.status_code` | any `int` |

### jwks.fetch

Returns the JSON Web Key Set that the URL or file adapter holds, and fails when the set is stale. The URL adapter fetches the set on the first call.

Started in `internal/adapters/jwks/adapter.go`.

| Attribute | Values |
|---|---|
| `error.type` | `jwks_unavailable` |

### oauth2.token_proxy

Forwards a token request to the upstream authorization server and returns its response.

Started in `internal/adapters/http/enduser/token_grant_strategy.go`.

| Attribute | Values |
|---|---|
| `error.type` | `definitive`, `transient` |
| `http.request.method` | `POST` |
| `http.response.status_code` | `400`, `500`, any `int` |

### oauth2session.background_refresh

Third-party session refresh in the background. It is a new root span, with a link to the span of the request that triggered the refresh.

Started in `internal/domain/oauth2session/background_refresh.go`.

| Attribute | Values |
|---|---|
| `oauth2.refresh.outcome` | `failed`, `not_due`, `refreshed` |
| `oauth2.refresh.triggered_by` | `background` |

### oauth2session.service_account_acquire

Obtains a service-account token for the requests that share one acquisition and replaces the service-account session, unless a later account version is already cached. It is a new root span, with a link to the span of the request that started it, because it continues when that request stops waiting.

Started in `internal/domain/oauth2session/service_account_session.go`.

| Attribute | Values |
|---|---|
| `error.type` | any `string` |

### oauth2session.service_account_token

Returns the token of the linked service account for an agent-subject exchange. Reads the account, repeats the ceiling check, refuses an account that is not ready, then reuses the service-account session or obtains a token from the account's token source and replaces the session.

Started in `internal/domain/oauth2session/service_account_session.go`.

| Attribute | Values |
|---|---|
| `error.type` | any `string` |

### storage.add_protected_resource.thirdparty_provider

Adds a protected resource to a third-party service and increments the service version. A resource of another service is a `conflict`.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `AddProtectedResource` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.append.domain_event

Inserts a ledger row through the connection pool, outside the state-change transaction.

Started in `internal/adapters/storage/postgres/domain_event.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Append` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.approve.tool_approval

Transitions a pending tool approval to approved in PostgreSQL.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ApproveToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.commit_bootstrap.signing_key

Commits the signing key bootstrap transaction, which releases the advisory lock.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.WithBootstrapLock` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.commit_locked.service_account_session

Stores the replacement of a locked service-account session, keeping its ID, and commits the transaction, which releases the advisory lock.

Started in `internal/adapters/storage/postgres/service_account_session_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `WithLockedServiceAccountSession` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.commit_locked.user_session

Writes the tokens of a locked session when the refresh changed them, and commits the transaction, which releases the row lock.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `WithLockedSession` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.consume.client_assertion_replay

Records the `jti` of a client assertion, or reports a conflict when it is already recorded.

Started in `internal/adapters/storage/postgres/client_assertion_replay_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientAssertionReplayRepo.Consume` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.consume.tool_approval

Marks an approved tool approval with persistence `once` as consumed in PostgreSQL.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ConsumeToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count.service_account

Counts the service accounts a third-party service holds.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountByService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_active.signing_key

Counts the signing keys of a domain that are not removed.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.CountActiveInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_agents_by_principal_and_service.user_grant

Counts the agents whose grants from a principal include a service, including expired grants.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountAgentsByPrincipalAndServiceID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_by_expiry.user_session

Counts the sessions by service, access token expiry and refresh token usability for the session health gauge. It runs at each metric export, in a new trace.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountSessionsByExpiry` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_by_service.permission_set

Counts the permission sets that include a capability that needs a service.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountPermissionSetsForService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_by_service.user_session

Counts the sessions of a service.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountByService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_pending.tool_approval

Counts the pending approvals of a principal and agent pair that are not expired.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountPendingToolApprovals` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_pending_by_agent.tool_approval

Counts the pending approvals of each agent that are not expired, for the `approval.pending` gauge. It runs at each metric export, in a new trace.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountPendingToolApprovalsByAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_referencing_agents.permission_set

Counts the agents that reference a permission set.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountAgentsReferencingPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_referencing_capability.user_grant

Counts the user grants that are not expired and hold a capability.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountActiveGrantsReferencingCapability` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_referencing_permission_set.user_grant

Counts the user grants that are not expired and include a permission set.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountGrantsReferencingPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.count_referencing_permission_sets.capability

Counts the permission sets that include a capability.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CountPermissionSetsReferencingCapability` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.agent

Inserts an agent with its client URIs, after it checks that its permission sets and required services exist.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.authorization_code

Inserts an authorization code.

Started in `internal/adapters/storage/postgres/authorization_code_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `AuthorizationCodeRepo.Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.capability_group

Inserts a capability group with its capabilities and their service scopes in one transaction. A taken canonical ID is a `validation` error.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateCapabilityGroup` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.client_credential

Inserts the client credential of an agent.

Started in `internal/adapters/storage/postgres/client_credential_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientCredentialRepo.Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.permission_set

Inserts a permission set with its capability entries.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreatePermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.pkce_session

Inserts a PKCE session.

Started in `internal/adapters/storage/postgres/pkce_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `PKCESessionRepo.Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.refresh_token_session

Inserts a refresh token session.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.service_account

Inserts a service account with its encrypted credential; a missing service is not found and a taken canonical ID is a conflict.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.signing_key

Inserts a signing key.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.thirdparty_provider

Inserts a third-party service with its protected resources.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateThirdpartyOAuth2Provider` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.tool_approval

Inserts a tool approval, or returns the existing pending duplicate.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.user_grant

Creates a user grant, or updates the grant of the same principal and agent.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateUserGrant` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create.user_session

Inserts the session of a principal and service, or replaces the existing one. A missing service is `not_found`, and a changed issuer or resource of the service is a `conflict`.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Create` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create_current.signing_key

Inserts a signing key as the current key of its domain and demotes the previous current key, in one transaction.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.CreateAndSetCurrent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create_if_absent.user_session

Inserts the session of a principal and service unless one exists. It reads an existing session in a `storage.find_by_principal_and_service.user_session` child span.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CreateIfAbsent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.create_successor.refresh_token_session

Inserts the refresh token session that replaces a used one, in a `storage.create.refresh_token_session` child span. It requires the token rotation transaction.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.CreateSuccessor` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.current_time.domain_event

Reads the PostgreSQL clock to compute a fixed cutoff for a retention run.

Started in `internal/adapters/storage/postgres/domain_event.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `StorageTime` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.agent

Deletes an agent with its grants and client URIs. Deleting a missing agent succeeds.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.agent_grant

Deletes an agent self-grant, optionally matching its incarnation and version, and returns the erased state.

Started in `internal/adapters/storage/postgres/agent_grant_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Delete` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.capability_group

Deletes a capability group with its capabilities unless a permission set includes or an active user grant holds one of them, in a serializable transaction that it tries up to three times. Deleting a missing group succeeds.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteCapabilityGroup` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.client_credential

Deletes the client credential of an agent.

Started in `internal/adapters/storage/postgres/client_credential_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientCredentialRepo.Delete` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.permission_set

Deletes a permission set that no agent and no active user grant references, in a serializable transaction that it tries up to three times. Deleting a missing permission set succeeds.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeletePermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.pkce_session

Deletes a PKCE session by its signature.

Started in `internal/adapters/storage/postgres/pkce_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `PKCESessionRepo.Delete` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.service_account

Deletes a service account and its credential, optionally only at an expected version.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Delete` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.signing_key

Removes a signing key of a domain. Removing the last active key, the current key or the key that signs now is a `conflict`.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.DeleteInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.thirdparty_provider

Deletes a third-party service that no agent service requirement and no active user grant references. Deleting a missing service succeeds.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteThirdpartyOAuth2Provider` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.user_grant

Deletes a user grant by ID. Deleting a missing grant succeeds.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteUserGrant` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete.user_session

Deletes a session by ID.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Delete` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_by_agent.user_grant

Deletes the grants of an agent.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteGrantsByAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_by_principal_and_agent.user_grant

Deletes the grant of a principal and agent pair and returns it.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteByPrincipalAndAgentID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_by_principal_and_service.user_session

Deletes the session of a principal and service.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteByPrincipalAndService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_expired.authorization_code

Deletes the expired authorization codes.

Started in `internal/adapters/storage/postgres/authorization_code_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `AuthorizationCodeRepo.DeleteExpired` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_expired.client_assertion_replay

Deletes the expired client assertion replay records.

Started in `internal/adapters/storage/postgres/client_assertion_replay_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientAssertionReplayRepo.DeleteExpired` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_expired.pkce_session

Deletes the expired PKCE sessions.

Started in `internal/adapters/storage/postgres/pkce_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `PKCESessionRepo.DeleteExpired` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_expired.refresh_token_session

Deletes the expired refresh token sessions.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.DeleteExpired` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_recorded_before.domain_event

Deletes one batch of ledger rows older than the retention cutoff, oldest first.

Started in `internal/adapters/storage/postgres/domain_event.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteRecordedBefore` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.delete_unchanged.service_account_session

Removes a service-account session for the session sweep, only if it has not changed since the sweep listed it.

Started in `internal/adapters/storage/postgres/service_account_session_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DeleteUnchanged` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.deny.tool_approval

Transitions a pending tool approval to denied in PostgreSQL.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `DenyToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.exists_other_with_client_id.agent

Checks whether an agent other than the given one uses a `client_id`.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ExistsOtherWithClientID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find.authorization_code

Retrieves an authorization code that is not expired by its code hash.

Started in `internal/adapters/storage/postgres/authorization_code_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `AuthorizationCodeRepo.FindByCodeHash` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find.pkce_session

Retrieves a PKCE session by its signature.

Started in `internal/adapters/storage/postgres/pkce_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `PKCESessionRepo.FindBySignature` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find.refresh_token_session

Retrieves a refresh token session by its signature.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.FindBySignature` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find_by_agent_and_service.service_account_session

Reads the service-account session of an agent and a service, with its encrypted token.

Started in `internal/adapters/storage/postgres/service_account_session_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `FindByAgentAndService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find_by_principal_and_agent.user_grant

Retrieves the grant of a principal and agent pair.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `FindUserGrant` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find_by_principal_and_service.user_session

Retrieves the session of a principal and service. A missing session is a success with no result.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `FindByPrincipalAndService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find_by_protected_resource.thirdparty_provider

Retrieves the third-party service that lists a protected resource. An unregistered resource is `not_found`.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `FindByProtectedResource` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.find_pending.tool_approval

Retrieves the pending approval that is not expired for a principal, agent, tool and arguments hash.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `FindPendingToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.agent

Retrieves an agent by ID from PostgreSQL.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.agent_grant

Reads the saved agent self-grant, including expired grants, without accessing same-text human grants.

Started in `internal/adapters/storage/postgres/agent_grant_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Get` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.capability_group

Retrieves a capability group by ID, with its capabilities and their service scopes.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetCapabilityGroup` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.client_credential

Retrieves the client credential of an agent.

Started in `internal/adapters/storage/postgres/client_credential_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientCredentialRepo.GetByAgentID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.permission_set

Retrieves a permission set by ID, with its capability entries.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.service_account

Reads one service account of a service by its ID.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Get` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.signing_key

Retrieves a signing key of a domain by its key ID, unless the key is removed.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.GetByKIDInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.thirdparty_provider

Retrieves a third-party service by ID.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetThirdpartyOAuth2Provider` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.tool_approval

Retrieves a tool approval by ID from PostgreSQL.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.user_grant

Retrieves a user grant by ID.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetUserGrant` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get.user_session

Retrieves a session by ID.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Get` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_canonical_id.agent

Looks up the agent ID of a canonical ID, then retrieves the agent in a `storage.get.agent` child span.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentByCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_canonical_id.permission_set

Looks up the permission set ID of a canonical ID, then retrieves the permission set in a `storage.get.permission_set` child span.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetPermissionSetByCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_canonical_id.service_account

Reads one service account of a service by its canonical ID.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetByCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_canonical_id.thirdparty_provider

Looks up the service ID of a canonical ID, then retrieves the third-party service in a `storage.get.thirdparty_provider` child span.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetThirdpartyOAuth2ProviderByCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_client_id.agent

Retrieves the agent with a `client_id`.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentByClientID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_client_id.client_credential

Retrieves the client credential of the agent whose ID is the `client_id`, in a `storage.get.client_credential` child span.

Started in `internal/adapters/storage/postgres/client_credential_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientCredentialRepo.GetByClientID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_client_uri.agent

Retrieves the agent that registered a Client ID Metadata Document URL. When only a registered URL pattern matches, it retrieves that agent in a `storage.get.agent` child span.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentByClientURI` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_external_id.agent

Retrieves the agent with an external ID.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentByExternalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_ids.agent

Retrieves the agents with the given IDs, with their client URIs. A missing ID is left out.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentsByIDs` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_ids.capability

Retrieves the capabilities with the given IDs, with their service scopes. A missing ID is left out.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetCapabilitiesByIDs` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_ids.permission_set

Retrieves the permission sets with the given IDs, with their capability entries. A missing ID is left out.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetByIDsPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_by_ids.thirdparty_provider

Retrieves the third-party services with the given IDs. A missing ID is left out.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetThirdpartyOAuth2ProvidersByIDs` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_canonical_ids.permission_set

Retrieves the canonical IDs of the given permission sets.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetCanonicalIDsPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_canonical_ids.thirdparty_provider

Retrieves the canonical IDs of the given third-party services. The session health gauge calls it at each metric export after `storage.count_by_expiry.user_session`, in a separate trace.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetCanonicalIDsThirdpartyOAuth2Provider` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_ceilings.service_account

Reads only linked account identities, kinds and scope ceilings in one credential-free database snapshot.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetCeilings` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_current.signing_key

Retrieves the key of a domain to sign with. It is the current key once it activates, and the most recently activated key before that.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.GetCurrentInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_key_set_version.signing_key

Reads the version of the signing key set, which changes with every committed key change.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.KeySetVersion` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_references.domain_event

Reads current operator-defined display names for agents, permission sets, and third-party services in one query for typed audit records. Missing IDs are left out.

Started in `internal/adapters/storage/postgres/domain_event.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetReferences` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_version.approval_sync

Retrieves the current approval sync version.

Started in `internal/adapters/storage/postgres/approval_sync_state_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetApprovalSyncVersion` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.get_with_links.agent

Reads one agent's definition and its service account links in one statement, so agent-subject token exchange checks a declaration and links committed together.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `GetAgentWithServiceAccountLinks` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.increment_version.approval_sync

Increments the approval sync version and issues `NOTIFY`. With the PostgreSQL approval repository, a trigger increments the version and this span is absent.

Started in `internal/adapters/storage/postgres/approval_sync_state_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `IncrementApprovalSyncVersion` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.is_linked.service_account_link

Checks whether any agent links a service account, independently of saved grants.

Started in `internal/adapters/storage/postgres/service_account_link_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `IsLinked` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.agent

Lists all agents with their client URIs.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListAgents` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.capability_group

Lists all capability groups by name, with their capabilities and their service scopes.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListCapabilityGroups` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.permission_set

Lists all permission sets, or those that include a capability that needs one service.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListPermissionSets` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.service_account

Lists the service accounts of a service in canonical ID byte order.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListByService` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.service_account_session

Lists one page of service-account sessions in ID order for the session sweep, without their tokens.

Started in `internal/adapters/storage/postgres/service_account_session_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListServiceAccountSessions` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.thirdparty_provider

Lists all third-party services.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListThirdpartyOAuth2Providers` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list.user_grants_by_principal

Retrieves the active grants of a principal across all agents.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_active.signing_key

Lists the signing keys of a domain that are not removed.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.ListActiveInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_active.tool_approval

Lists the approvals and denials that are not consumed. A pending approval must not be expired, and a session-scoped one must belong to an active agent session.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListAllActiveToolApprovals` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_active_by_principal.user_session

Lists the sessions of a principal that do not require reauthentication.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListActiveByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_active_services_by_principal.user_session

Lists the services of the sessions of a principal that do not require reauthentication.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListActiveServiceIDsByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_agents_by_principal_and_service.user_grant

Lists the agents whose grants from a principal include a service, including expired grants.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListByPrincipalAndServiceID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_by_permission_set.agent

Lists the agents that declare a permission set, for the check before a permission set update.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListAgentsByPermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_by_principal.domain_event

Reads one page of the ledger rows of one principal for the listed event identifiers, newest first, through the connection pool. It serves the activity API.

Started in `internal/adapters/storage/postgres/domain_event.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_by_principal.user_session

Lists the sessions of a principal, including those that require reauthentication.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_by_principal_and_agent.user_grant

Lists the grants of a principal and agent pair, including expired ones.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListUserGrants` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_expiring.user_session

Lists one page of sessions for the session sweep, whose access token expires by a threshold and whose refresh token the provider has not rejected.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListExpiringSessions` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_permanent.tool_approval

Lists the permanent approvals and denials of a principal.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListPermanentToolApprovals` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_protected_resources.thirdparty_provider

Lists the protected resources of a third-party service, with the service version.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListProtectedResources` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.list_summaries_by_principal.user_session

Lists the sessions of a principal without their tokens.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ListSummariesByPrincipal` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.load_links.agent

Loads the service account links of the given agents in one query. Admin agent reads, agent updates and reconciliation, and Agent Grant writes call it; OAuth2 client lookups and other agent reads do not.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `LoadAgentServiceAccountLinks` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.lock.capability_model

Takes the advisory lock that serializes agent, permission-set, capability and grant writes across replicas. The guarded write runs after the span ends.

Started in `internal/adapters/storage/postgres/capability_model_lock.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `CapabilityModelLock.WithLock` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.lock.service_account_session

Waits for a locked-session slot and a connection, begins a transaction, takes the advisory lock over kind, agent and service, and reads the current service-account session. The token source runs after the span ends.

Started in `internal/adapters/storage/postgres/service_account_session_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `WithLockedServiceAccountSession` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.lock.user_session

Waits for a locked-session slot and a connection, begins a transaction and reads the session of a principal and service with a row lock. The token refresh runs after the span ends.

Started in `internal/adapters/storage/postgres/user_session.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `WithLockedSession` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.lock_bootstrap.signing_key

Takes the advisory lock that serializes signing key bootstrap across replicas. The bootstrap runs after the span ends.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.WithBootstrapLock` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.mark_used.authorization_code

Marks an unused authorization code as used.

Started in `internal/adapters/storage/postgres/authorization_code_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `AuthorizationCodeRepo.MarkUsed` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.mark_used.refresh_token_session

Marks an unused refresh token session as used.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.MarkUsed` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.record_discovery_failure.thirdparty_provider

Records a failed metadata discovery of a third-party service at an expected version. A stale attempt is a `conflict`.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RecordDiscoveryFailure` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.remove_protected_resource.thirdparty_provider

Removes a protected resource from a third-party service and increments the service version.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RemoveProtectedResource` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.rename_protected_resource.thirdparty_provider

Renames a protected resource of a third-party service and increments the service version.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RenameProtectedResource` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.resolve_canonical_id.capability

Looks up the capability ID of a canonical ID.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ResolveCapabilityCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.resolve_canonical_id.capability_group

Looks up the capability group ID of a canonical ID.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ResolveCapabilityGroupCanonicalID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.revoke_by_agent.refresh_token_session

Revokes the unused refresh token sessions of an agent.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.RevokeByAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.revoke_by_principal_and_agent.refresh_token_session

Revokes the unused refresh token sessions of a principal and agent pair.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.RevokeByPrincipalAndAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.revoke_by_request.refresh_token_session

Revokes the unused refresh token sessions of a token request.

Started in `internal/adapters/storage/postgres/refresh_token_session_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RefreshTokenSessionRepo.RevokeByRequestID` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.revoke_permanent.tool_approval

Revokes a permanent approval or a permanent denial in PostgreSQL. It becomes denied, with no persistence.

Started in `internal/adapters/storage/postgres/tool_approval_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `RevokePermanentToolApproval` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.rotate.client_credential

Replaces the client credential of an agent in one transaction.

Started in `internal/adapters/storage/postgres/client_credential_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `ClientCredentialRepo.Rotate` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.save.agent_grant

Inserts an absent self-grant with a fresh identity or replaces the exact saved grant incarnation and version.

Started in `internal/adapters/storage/postgres/agent_grant_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Save` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.set_current.signing_key

Makes a signing key the current key of its domain from an activation time, and demotes the previous current key.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.SetCurrentInDomain` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.set_public_jwk.signing_key

Stores the public JWK of a signing key that has none.

Started in `internal/adapters/storage/postgres/signing_key_repo.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `SigningKeyRepo.SetPublicJWK` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.agent

Updates an agent and replaces its client URIs, in a transaction that also checks that its permission sets and required services exist.

Started in `internal/adapters/storage/postgres/agent_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `UpdateAgent` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.capability_group

Replaces a capability group and its capabilities, in a serializable transaction that it tries up to three times. Removing a capability that a permission set includes or an active user grant holds is a `conflict`.

Started in `internal/adapters/storage/postgres/capability_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `UpdateCapabilityGroup` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.permission_set

Updates a permission set and replaces its capability entries, in a serializable transaction that it tries up to three times. It first checks that the agents that declare the set are unchanged; a changed agent is a `conflict`.

Started in `internal/adapters/storage/postgres/permission_set_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `UpdatePermissionSet` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.service_account

Updates a service account and increments its version, optionally only at an expected version.

Started in `internal/adapters/storage/postgres/service_account_repository.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `Update` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.thirdparty_provider

Updates a third-party service, optionally only at an expected version. Changing the issuer or the resource of a service that has user sessions is a `conflict`.

Started in `internal/adapters/storage/postgres/thirdparty_provider.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `UpdateThirdpartyOAuth2Provider` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### storage.update.user_grant

Updates the validity and the granted permission sets of a user grant, in a transaction that also checks that the permission sets exist.

Started in `internal/adapters/storage/postgres/user_grants.go`.

| Attribute | Values |
|---|---|
| `db.operation` | `UpdateUserGrant` |
| `db.system` | `postgresql` |
| `error.type` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |
| `storage.outcome` | `canceled`, [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### tokenexchange.access_evaluation

Answers an AuthZEN access evaluation request, such as one from ExtProc's grant context. It checks whether the user's grant lets the agent access the requested resource, and does not issue a token.

Started in `internal/adapters/http/enduser/authzen_evaluation.go`.

| Attribute | Values |
|---|---|
| `access_evaluation.decision` | `deny`, `error`, `permit` |
| `access_evaluation.max_age` | any `int` |
| `http.response.status_code` | any `int` |
| `token_exchange.agent.id` | any `string` |
| `token_exchange.failure_detail` | [`internal/domain/tokenexchange.FailureDetail`](#internaldomaintokenexchangefailuredetail) |
| `token_exchange.failure_stage` | [`internal/domain/tokenexchange.FailureStage`](#internaldomaintokenexchangefailurestage) |
| `token_exchange.grant.id` | any `string` |
| `token_exchange.grant.updated_at` | any `string` |
| `token_exchange.grant.version` | any `int64` |
| `token_exchange.operation` | `access_evaluation` |
| `token_exchange.outcome` | [`internal/domain/tokenexchange.Outcome`](#internaldomaintokenexchangeoutcome) |
| `token_exchange.recovery_action` | [`internal/domain/tokenexchange.RecoveryAction`](#internaldomaintokenexchangerecoveryaction) |
| `token_exchange.recovery_target` | [`internal/domain/tokenexchange.RecoveryTarget`](#internaldomaintokenexchangerecoverytarget) |
| `token_exchange.service.id` | any `string` |
| `token_exchange.service_account.id` | any `string` |
| `token_exchange.subject_category` | [`internal/domain/id.SubjectCategory`](#internaldomainidsubjectcategory) |

### tokenexchange.exchange

RFC 8693 token exchange request in the broker.

Started in `internal/adapters/http/enduser/oauth2_token.go`.

| Attribute | Values |
|---|---|
| `impersonation.target_agent_id` | any `string` |
| `token_exchange.agent.id` | any `string` |
| `token_exchange.exchange_kind` | [`internal/domain/tokenexchange.ExchangeKind`](#internaldomaintokenexchangeexchangekind) |
| `token_exchange.failure_detail` | [`internal/domain/tokenexchange.FailureDetail`](#internaldomaintokenexchangefailuredetail) |
| `token_exchange.failure_stage` | [`internal/domain/tokenexchange.FailureStage`](#internaldomaintokenexchangefailurestage) |
| `token_exchange.grant.id` | any `string` |
| `token_exchange.grant.updated_at` | any `string` |
| `token_exchange.grant.valid_until` | any `string` |
| `token_exchange.grant.version` | any `int64` |
| `token_exchange.outcome` | [`internal/domain/tokenexchange.Outcome`](#internaldomaintokenexchangeoutcome) |
| `token_exchange.recovery_action` | [`internal/domain/tokenexchange.RecoveryAction`](#internaldomaintokenexchangerecoveryaction) |
| `token_exchange.recovery_target` | [`internal/domain/tokenexchange.RecoveryTarget`](#internaldomaintokenexchangerecoverytarget) |
| `token_exchange.service.id` | any `string` |
| `token_exchange.service_account.id` | any `string` |
| `token_exchange.session.dependency` | [`internal/domain/oauth2session.Dependency`](#internaldomainoauth2sessiondependency) |
| `token_exchange.session.detail` | [`internal/domain/oauth2session.ErrorDetail`](#internaldomainoauth2sessionerrordetail) |
| `token_exchange.session.kind` | [`internal/domain/oauth2session.ErrorKind`](#internaldomainoauth2sessionerrorkind) |
| `token_exchange.session.oauth_code` | any `string` |
| `token_exchange.session.operation` | [`internal/domain/oauth2session.Operation`](#internaldomainoauth2sessionoperation) |
| `token_exchange.session.status_code` | any `int` |
| `token_exchange.subject_category` | [`internal/domain/id.SubjectCategory`](#internaldomainidsubjectcategory) |

### tokenexchange.get_valid_access_token

Returns the access token of the session. Refreshes it during the request when it has expired, and starts a background refresh when it expires within the refresh lookahead.

Started in `internal/domain/tokenexchange/service.go`.

No attributes.

### tokenexchange.impersonation

RFC 8693 impersonation request in the broker.

The `tokenexchange.exchange` span, renamed while it runs. It has the same attributes.

| Attribute | Values |
|---|---|
| `impersonation.target_agent_id` | any `string` |
| `token_exchange.agent.id` | any `string` |
| `token_exchange.exchange_kind` | [`internal/domain/tokenexchange.ExchangeKind`](#internaldomaintokenexchangeexchangekind) |
| `token_exchange.failure_detail` | [`internal/domain/tokenexchange.FailureDetail`](#internaldomaintokenexchangefailuredetail) |
| `token_exchange.failure_stage` | [`internal/domain/tokenexchange.FailureStage`](#internaldomaintokenexchangefailurestage) |
| `token_exchange.grant.id` | any `string` |
| `token_exchange.grant.updated_at` | any `string` |
| `token_exchange.grant.valid_until` | any `string` |
| `token_exchange.grant.version` | any `int64` |
| `token_exchange.outcome` | [`internal/domain/tokenexchange.Outcome`](#internaldomaintokenexchangeoutcome) |
| `token_exchange.recovery_action` | [`internal/domain/tokenexchange.RecoveryAction`](#internaldomaintokenexchangerecoveryaction) |
| `token_exchange.recovery_target` | [`internal/domain/tokenexchange.RecoveryTarget`](#internaldomaintokenexchangerecoverytarget) |
| `token_exchange.service.id` | any `string` |
| `token_exchange.service_account.id` | any `string` |
| `token_exchange.session.dependency` | [`internal/domain/oauth2session.Dependency`](#internaldomainoauth2sessiondependency) |
| `token_exchange.session.detail` | [`internal/domain/oauth2session.ErrorDetail`](#internaldomainoauth2sessionerrordetail) |
| `token_exchange.session.kind` | [`internal/domain/oauth2session.ErrorKind`](#internaldomainoauth2sessionerrorkind) |
| `token_exchange.session.oauth_code` | any `string` |
| `token_exchange.session.operation` | [`internal/domain/oauth2session.Operation`](#internaldomainoauth2sessionoperation) |
| `token_exchange.session.status_code` | any `int` |
| `token_exchange.subject_category` | [`internal/domain/id.SubjectCategory`](#internaldomainidsubjectcategory) |

### tokenexchange.impersonation.opa_evaluate

Evaluates one impersonation rule's OPA decision on the policy revision the request read before its first rule. An explicit deny lets later rules run; an invalid decision, an error, a timeout or a cancellation stops the request.

Started in `internal/adapters/policy/opa/revision.go`.

| Attribute | Values |
|---|---|
| `error.type` | [`internal/adapters/policy/opa.evaluationErrorType`](#internaladapterspolicyopaevaluationerrortype) |
| `impersonation.authorization.action` | [`internal/adapters/policy/opa.evaluationAction`](#internaladapterspolicyopaevaluationaction) |
| `impersonation.rule` | any `string` |

### tokenexchange.resolve_agent_grant

Checks an agent subject's own grant, its staleness, the coverage of the requested service, the agent's account link and the linked account's ceiling, without reading a credential.

Started in `internal/domain/tokenexchange/agent_subject_grant.go`.

| Attribute | Values |
|---|---|
| `error.type` | [`internal/domain/tokenexchange.FailureDetail`](#internaldomaintokenexchangefailuredetail) |

### tokenexchange.token_exchange.opa_evaluate

Evaluates the third-party caller policy for exchange, AuthZEN evaluation or approval authentication on one pinned OPA revision. An allow continues authorization; a deny stops it; an invalid decision or evaluation failure fails closed.

Started in `internal/adapters/policy/opa/revision.go`.

| Attribute | Values |
|---|---|
| `error.type` | [`internal/adapters/policy/opa.evaluationErrorType`](#internaladapterspolicyopaevaluationerrortype) |
| `token_exchange.authorization.action` | [`internal/adapters/policy/opa.evaluationAction`](#internaladapterspolicyopaevaluationaction) |
| `token_exchange.policy.input_type` | `token_exchange`, `tool_approval` |

### tokenexchange.verify_agent_access

Checks that the principal has an active grant for the agent.

Started in `internal/domain/tokenexchange/grant_resolver.go`.

| Attribute | Values |
|---|---|
| `error.type` | `grant_repository_unavailable` |

## Metric attributes

### approval.long_poll.connections

Created in `internal/adapters/http/handlers/approval/sync_handler.go`.

No attributes.

### approval.pending

Created in `internal/domain/approval/pending_metrics.go`.

| Attribute | Values |
|---|---|
| `agent_id` | any `string` |

### domain_events.write.duration

Created in `internal/adapters/telemetry/ledger_handler.go`.

| Attribute | Values |
|---|---|
| `outcome` | `failed`, `stored` |

### domain_events.write_failures

Created in `internal/adapters/telemetry/ledger_handler.go`.

| Attribute | Values |
|---|---|
| `error_kind` | [`internal/domain/storage.ErrorKind`](#internaldomainstorageerrorkind) |

### extproc.approval.decisions

Created in `internal/extproc/approval/gate.go`.

| Attribute | Values |
|---|---|
| `outcome` | `deny`, `elicit`, `proceed` |

### extproc.approval.sync_age

Created in `internal/extproc/approval/syncer.go`.

No attributes.

### extproc.assessment.listings

Created in `internal/extproc/assessment/telemetry.go`.

| Attribute | Values |
|---|---|
| `assessment.listing_result` | [`internal/extproc/assessment.ListingResult`](#internalextprocassessmentlistingresult) |

### extproc.assessment.model_request_duration

Created in `internal/extproc/assessment/telemetry.go`.

| Attribute | Values |
|---|---|
| `assessment.status` | [`internal/extproc/assessment.Status`](#internalextprocassessmentstatus) |

### extproc.assessment.requests

Created in `internal/extproc/assessment/telemetry.go`.

| Attribute | Values |
|---|---|
| `assessment.outcome` | [`internal/extproc/assessment.Outcome`](#internalextprocassessmentoutcome) |
| `assessment.status` | [`internal/extproc/assessment.Status`](#internalextprocassessmentstatus) |
| `assessment.unavailable_reason` | [`internal/extproc/assessment.UnavailableReason`](#internalextprocassessmentunavailablereason) |

### extproc.assessment.tool_definitions

Created in `internal/extproc/assessment/telemetry.go`.

No attributes.

### extproc.token_exchange.duration

Created in `internal/extproc/server/server.go`.

| Attribute | Values |
|---|---|
| `token_exchange.exchange_kind` | [`internal/extproc/server.ExchangeKind`](#internalextprocserverexchangekind) |
| `token_exchange.failure_detail` | [`internal/extproc/server.FailureDetail`](#internalextprocserverfailuredetail) |
| `token_exchange.failure_stage` | [`internal/extproc/server.FailureStage`](#internalextprocserverfailurestage) |
| `token_exchange.outcome` | [`internal/extproc/server.Outcome`](#internalextprocserveroutcome) |
| `token_exchange.recovery_action` | [`internal/extproc/server.RecoveryAction`](#internalextprocserverrecoveryaction) |
| `token_exchange.recovery_target` | [`internal/extproc/server.RecoveryTarget`](#internalextprocserverrecoverytarget) |

### extproc.token_exchange.requests

Created in `internal/extproc/server/server.go`.

| Attribute | Values |
|---|---|
| `token_exchange.exchange_kind` | [`internal/extproc/server.ExchangeKind`](#internalextprocserverexchangekind) |
| `token_exchange.failure_detail` | [`internal/extproc/server.FailureDetail`](#internalextprocserverfailuredetail) |
| `token_exchange.failure_stage` | [`internal/extproc/server.FailureStage`](#internalextprocserverfailurestage) |
| `token_exchange.outcome` | [`internal/extproc/server.Outcome`](#internalextprocserveroutcome) |
| `token_exchange.recovery_action` | [`internal/extproc/server.RecoveryAction`](#internalextprocserverrecoveryaction) |
| `token_exchange.recovery_target` | [`internal/extproc/server.RecoveryTarget`](#internalextprocserverrecoverytarget) |

### oauth2session.proactive_refresh.dropped

Created in `internal/domain/oauth2session/background_refresh.go`.

| Attribute | Values |
|---|---|
| `triggered_by` | `background` |

### oauth2session.proactive_refresh.failed

Created in `internal/domain/oauth2session/background_refresh.go`.

| Attribute | Values |
|---|---|
| `failure_detail` | [`internal/domain/oauth2session.ErrorDetail`](#internaldomainoauth2sessionerrordetail) |
| `service_id` | any `string` |
| `triggered_by` | `background` |

### oauth2session.proactive_refresh.triggered

Created in `internal/domain/oauth2session/background_refresh.go`.

| Attribute | Values |
|---|---|
| `service_id` | any `string` |
| `triggered_by` | `background` |

### oauth2session.sessions

Created in `internal/domain/oauth2session/health_metrics.go`.

| Attribute | Values |
|---|---|
| `expiry` | [`internal/domain/oauth2session.SessionHealthExpiry`](#internaldomainoauth2sessionsessionhealthexpiry) |
| `refreshable` | any `string` |
| `service_id` | any `string` |

### oauth2session.sweep.duration

Created in `internal/adapters/http/handlers/admin/session_sweep_handler.go`.

| Attribute | Values |
|---|---|
| `dry_run` | any `string` |
| `outcome` | `aborted`, `canceled`, `completed`, `rejected` |

### oauth2session.sweep.failed

Created in `internal/domain/oauth2session/sweep.go`.

| Attribute | Values |
|---|---|
| `failure_detail` | [`internal/domain/oauth2session.ErrorDetail`](#internaldomainoauth2sessionerrordetail) |
| `service_id` | any `string` |
| `triggered_by` | `sweep` |

### oauth2session.sweep.refreshed

Created in `internal/domain/oauth2session/sweep.go`.

| Attribute | Values |
|---|---|
| `service_id` | any `string` |
| `triggered_by` | `sweep` |

### oauth2session.sweep.service_account_sessions_removed

Created in `internal/domain/oauth2session/sweep.go`.

| Attribute | Values |
|---|---|
| `triggered_by` | `sweep` |

### oauth2session.sweep.skipped

Created in `internal/domain/oauth2session/sweep.go`.

| Attribute | Values |
|---|---|
| `triggered_by` | `sweep` |

### tokenexchange.impersonation_opa.bundle_download_age

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `bundle` | any `string` |

### tokenexchange.impersonation_opa.bundle_downloads

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `bundle` | any `string` |
| `outcome` | [`internal/adapters/policy/opa.downloadOutcome`](#internaladapterspolicyopadownloadoutcome) |

### tokenexchange.impersonation_opa.revision_age

Created in `internal/adapters/policy/opa/telemetry.go`.

No attributes.

### tokenexchange.impersonation_opa.revisions

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `outcome` | `admitted`, `rejected` |
| `reason` | `none`, [`internal/adapters/policy/opa.revisionReason`](#internaladapterspolicyoparevisionreason) |

### tokenexchange.token_exchange_opa.bundle_download_age

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `bundle` | any `string` |

### tokenexchange.token_exchange_opa.bundle_downloads

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `bundle` | any `string` |
| `outcome` | [`internal/adapters/policy/opa.downloadOutcome`](#internaladapterspolicyopadownloadoutcome) |

### tokenexchange.token_exchange_opa.revision_age

Created in `internal/adapters/policy/opa/telemetry.go`.

No attributes.

### tokenexchange.token_exchange_opa.revisions

Created in `internal/adapters/policy/opa/telemetry.go`.

| Attribute | Values |
|---|---|
| `outcome` | `admitted`, `rejected` |
| `reason` | `none`, [`internal/adapters/policy/opa.revisionReason`](#internaladapterspolicyoparevisionreason) |

## Attributes

| Attribute | Description |
|---|---|
| `access_evaluation.decision` | Decision that the broker returned. `deny` is a consent problem, such as a missing or expired grant, or a caller-policy denial without consent recovery. `error` is a failed request, with the status in `http.response.status_code`. |
| `access_evaluation.max_age` | Number of seconds for which the caller can reuse the permit, as in the `Cache-Control` response header. Set only on a permit. The broker caps it at 60 seconds and at the grant expiry. |
| `agent_id` | ID of the agent that requested the approvals. Operators bound the set, because only the Admin API registers agents and each approval references a registered agent. |
| `approval.agent_id` | ID of the agent that asked to call the tool. |
| `approval.count` | Number of approvals in the list that the call returns. |
| `approval.id` | ID of the tool approval. |
| `approval.is_new` | Whether the call created the approval. It is `false` when the call returned an existing approval for the same request. |
| `approval.outcome` | Decision of the approval gate: the call proceeds, needs the user's approval first (`elicit`), or is denied. `deny` also covers a failure of the gate or the broker. |
| `approval.pair_count` | Number of principal and agent pairs in the sync state. |
| `approval.persistence` | Persistence scope of the approval decision. |
| `approval.principal` | Principal that the approval belongs to. |
| `approval.status` | Lifecycle state of the tool approval. |
| `approval.sync_version` | Version of the approval sync state. A change to an approval increments it. |
| `approval.tool_name` | Name of the tool that the agent asked to call. |
| `approval.tool_pattern` | Tool pattern that the approval covers. |
| `assessment.listing_result` | Use of an observed `tools/list` response: ExtProc stored its tool definitions, or it did not and removed or kept the earlier ones. |
| `assessment.outcome` | Outcome that the system rules select for an assessed tool call, before the approval gate or the forward runs. A failure of the gate after that does not change it. |
| `assessment.status` | Result of the attempt to assess a tool call. Only `complete` has a valid answer for each question. |
| `assessment.unavailable_reason` | Why the decision model gave no response. It is present only if `assessment.status` is `unavailable`. |
| `authorization.action` | Action of the policy decision, such as `allow`, `deny` or `approval_required`. When `authorization.result_code` is `unsupported_action`, it is the action that the policy returned, and ExtProc denies the request. |
| `authorization.duration_ms` | Duration of the policy evaluation in milliseconds. |
| `authorization.method` | MCP method of the request, such as `tools/call`. A method that is not on the allowlist is `unknown`. |
| `authorization.protocol` | Protocol of the request: `mcp`, or `unknown`. |
| `authorization.result_code` | How the policy evaluation ended: `ok` when the policy returned a supported action, otherwise the reason why it did not. |
| `authorization.target_server_name` | Name of the MCP server that the request targets. |
| `authorization.tool_name` | Name of the MCP tool that the request calls. |
| `bundle` | Operator-configured bundle name from the OPA engine's bootstrap. Each engine's bundle-name set bounds this metric dimension; it is never a URL or caller input. |
| `db.operation` | Name of the storage operation, such as `GetAgent`. |
| `db.system` | Database that the storage call uses. |
| `dry_run` | Whether the sweep is a dry run. |
| `encryption.key_type` | Always `aws_kms`, also with a raw AES key. |
| `encryption.outcome` | `canceled` when the caller canceled the operation. Absent otherwise. The span status stays unset. |
| `error.type` | Class of the error. Set when the operation fails. |
| `error_kind` | Storage error category for a failed ledger write, such as `timeout` or `conflict`. |
| `expiry` | Access-token expiry class of the stored session. |
| `failure_detail` | Detail code of the failed refresh, such as `refresh_rejected`. The `session.oauth2.refresh_failed` log has the same code. |
| `grant_context.cache` | Whether the permit came from ExtProc's permit cache (`hit`) or from a broker evaluation (`miss`). A request that waits for the evaluation of another request is a `miss`. |
| `http.request.method` | HTTP method: an allowlisted method, `_OTHER` otherwise. |
| `http.response.status_code` | HTTP status code of the response. On `extproc.client_assertion.refresh`, it is set only from an error response of the token endpoint, and is `0` otherwise. On `tokenexchange.access_evaluation`, it is set only on an `error` decision. |
| `impersonation.authorization.action` | Outcome of the OPA decision. |
| `impersonation.rule` | Name of the impersonation rule whose OPA decision the span evaluates, from the configured rule names. |
| `impersonation.target_agent_id` | ID of the agent that the impersonation request names as its audience. |
| `oauth2.refresh.outcome` | Result of the background refresh: `refreshed` when it stored new tokens, `not_due` when no refresh was needed or the session no longer exists, `failed` otherwise. |
| `oauth2.refresh.triggered_by` | Always `background`, because a token exchange started the refresh. |
| `outcome` | Result of the operation that the metric records. Each metric has its own values. |
| `reason` | Candidate OPA revision classification: none for admission; compile_failed, prohibited_builtin, decision_absent, snapshot_failed or bundles_incomplete for rejection. The instrument identifies the engine; manifest labels and admission IDs are not metric dimensions. |
| `refreshable` | Whether the stored session can be refreshed. |
| `service_id` | Canonical ID of the service when one is set, otherwise its UUID. |
| `storage.outcome` | Result of a storage call that failed in a way the caller handles: `not_found`, `conflict`, `validation` or `canceled`. Absent on success. The span status stays unset. |
| `token_exchange.agent.id` | ID of the agent that the exchange or the access evaluation is for. Set on third-party exchanges and on access evaluations, after the broker resolves a registered agent. |
| `token_exchange.authorization.action` | Bounded outcome of the third-party caller policy evaluation (allow, deny, invalid, error or caller-canceled). Invalid decisions and evaluation failures fail closed; cancellation is not a span error. |
| `token_exchange.broker_status_code` | HTTP status code of the broker's response. Set when the broker answered with a status other than 200. |
| `token_exchange.dependency` | Dependency that the operation used: ExtProc itself (`local`), the broker, or the OAuth provider. |
| `token_exchange.exchange_kind` | Kind of exchange: a third-party service token or user impersonation. ExtProc always sets `unknown`. |
| `token_exchange.failure_detail` | Detail code of the failure. An unclassified failure has `internal_unclassified`. A successful metric observation and a successful `extproc.grant_context.*` span have `none`. |
| `token_exchange.failure_stage` | Step of the exchange that failed. A successful metric observation has `none`. |
| `token_exchange.grant.id` | ID of the user grant for the agent. Set on third-party exchanges and on access evaluations when the broker found the grant, also when it is expired. |
| `token_exchange.grant.updated_at` | Time of the last change to the grant, in UTC as RFC 3339. Set on third-party exchanges and on access evaluations. |
| `token_exchange.grant.valid_until` | Expiry time of the grant, in UTC as RFC 3339. Set on third-party exchanges, and absent when the grant does not expire. |
| `token_exchange.grant.version` | Version of the agent's own grant, which with the grant ID names its revision. Set on third-party exchanges and access evaluations of an agent subject, once the grant is read. |
| `token_exchange.oauth_error_code` | OAuth error code of the response that rejected the operation, such as `invalid_grant`. A missing code, or one that is not on the allowlist, is `unknown`. `extproc.client_assertion.refresh` also sets it on success, as `unknown`. |
| `token_exchange.operation` | ExtProc operation that failed. `extproc.client_assertion.refresh` also sets it on success, as `assertion_refresh`. The `extproc.grant_context.*` spans always set `grant_resolution`, and `tokenexchange.access_evaluation` always sets `access_evaluation`. |
| `token_exchange.outcome` | Result class of the exchange, the access evaluation or the grant context resolution, such as `success`, `authorization_denied` or `reauth_required`. |
| `token_exchange.policy.input_type` | Broker-selected policy input family. Token exchange and AuthZEN evaluation use `token_exchange`; approval create and sync use `tool_approval`. |
| `token_exchange.recovery_action` | Recommended way to repair the failure. It is a diagnostic hint, and no component acts on it. |
| `token_exchange.recovery_target` | What the recovery action applies to, such as the consent or the provider session. |
| `token_exchange.service.id` | UUID of the registered service. Unlike the metric attribute `service_id`, it is never the canonical ID. |
| `token_exchange.service_account.id` | UUID of the service account the agent links for the requested service. Set on third-party exchanges and access evaluations of an agent subject, once the link is resolved. |
| `token_exchange.session.dependency` | Dependency of the failed session operation, such as the provider or the session repository. |
| `token_exchange.session.detail` | Detail code of the failed session operation. |
| `token_exchange.session.kind` | Class of the session failure, such as a provider or an infrastructure failure. |
| `token_exchange.session.oauth_code` | OAuth error code that the provider returned. A code that is not on the allowlist is `unknown`, and the key is absent when the provider returned no code. |
| `token_exchange.session.operation` | Session operation that failed. |
| `token_exchange.session.status_code` | HTTP status code that the provider returned. Absent when the failure has none. |
| `token_exchange.subject_category` | Whether the subject token is a user's (`human`) or an agent's own (`agent`), as the agent-subject expression decided. Set on third-party exchanges and access evaluations once the subject is classified. |
| `triggered_by` | Source of the refresh: `background` when a token exchange found the access token close to expiry, `sweep` when the admin session sweep refreshed the session. |

## Attribute values

### internal/adapters/policy/opa.downloadOutcome

| Value | Meaning |
|---|---|
| `failure` | Set when the download failed; the active revision stays and ages. |
| `success` | Set when the bundle was downloaded or was unchanged. |

### internal/adapters/policy/opa.evaluationAction

| Value | Meaning |
|---|---|
| `allow` | Set when the decision allowed the request. |
| `canceled` | Set when the caller canceled the request during evaluation. |
| `deny` | Set when the decision explicitly denied the request; for impersonation, later rules still run. |
| `error` | Set when evaluation failed or timed out; the request failed with server_error. |
| `invalid` | Set when the decision was undefined, malformed, or an unsupported action; the request failed with server_error. |

### internal/adapters/policy/opa.evaluationErrorType

| Value | Meaning |
|---|---|
| `opa_decision_invalid` | Set when the decision was not exactly one allow or deny object. |
| `opa_evaluation_failed` | Set when evaluation raised an error or timed out. |

### internal/adapters/policy/opa.revisionReason

| Value | Meaning |
|---|---|
| `bundles_incomplete` | Set when the candidate does not contain every configured bundle. Before the first admission it is only the startup failure reason, not a rejected revision. |
| `compile_failed` | Set when a module does not parse or compile; fix the policy and publish a new revision. |
| `decision_absent` | Set when the decision rule of an OPA stage does not exist in the candidate; the log names the first failing rule. |
| `none` | Set on an admitted revision. |
| `prohibited_builtin` | Set when a module calls a removed nondeterministic built-in such as http.send, even in a rule no decision reaches. |
| `snapshot_failed` | Set when the candidate's policy or data cannot be read or prepared. |

### internal/domain/approval.spanErrorType

| Value | Meaning |
|---|---|
| `forbidden` | The approval belongs to another principal. |
| `gone` | The pending approval expired before the user decided. |
| `internal` | Any other failure. |
| `invalid_pattern` | The requested tool or argument pattern is malformed or does not cover the reviewed tool call. |
| `not_consumable` | The approval is not an approved approval with `once` persistence, the only kind that can be consumed. |
| `not_found` | The approval does not exist. |
| `not_pending` | The user already approved or denied the approval. |
| `not_revocable` | The approval is not permanent, the only kind that can be revoked. |
| `rate_limited` | The principal and agent pair reached the creation rate or the limit of pending approvals. |
| `storage` | A repository call failed. The storage span of the call records the cause. |

### internal/domain/encryption.ErrorKind

| Value | Meaning |
|---|---|
| `context_mismatch` | The encryption context provided for decryption does not match the context used during encryption. This prevents cross-service or cross-session token usage. |
| `decryption_failed` | The decryption operation failed. This could be due to corrupted ciphertext, key unavailability, or internal crypto errors. |
| `encryption_failed` | The encryption operation failed. This could be due to key unavailability, invalid plaintext, or internal crypto errors. |
| `integrity_violation` | The ciphertext integrity check failed. This suggests tampering, corruption, or using wrong decryption context. |
| `kek_unavailable` | The Key Encryption Key (KEK) cannot be used: its configuration or AWS KMS failed at startup, the adapter is not initialized, or an operation was canceled or ran past the DynamoDB timeout or the caller's deadline. |

### internal/domain/id.SubjectCategory

| Value | Meaning |
|---|---|
| `agent` | The subject token is an agent's own token, so the agent acts as itself. |
| `human` | The subject token speaks for a user. |

### internal/domain/oauth2session.Dependency

| Value | Meaning |
|---|---|
| `credential_source` | The service's credential files are not configured or could not be read, or the recorded client ID is missing or differs. |
| `encryption` | Encrypting or decrypting the session's tokens or the service's client secret failed. |
| `none` | The failure is not attributed to a dependency, as for most configuration errors, cancellations and unclassified failures. |
| `provider` | The provider's token endpoint failed, rejected the request or sent an invalid response. |
| `provider_repository` | The broker could not load the service registration, because storage failed or the service is missing. |
| `session_repository` | The failure concerns the stored session: storage failed, or the session is missing or has no refresh token. |
| `signing` | The broker had no usable key to sign the client assertion, or signing it failed. |

### internal/domain/oauth2session.ErrorDetail

| Value | Meaning |
|---|---|
| `access_token_expired` | The access token has expired and the session has no refresh token, so the user must reconnect to the service. |
| `caller_canceled` | The request was canceled, or its deadline passed, before the session operation finished. A refresh that other requests share keeps running and reports its own result. |
| `client_id_invalidated` | The service's client ID no longer matches the one that established the session, so the user must reconnect to the service. The session stays unusable even if the client ID changes back. |
| `configuration` | The service's OAuth2 registration is missing, invalid or incomplete, so fix the service configuration. |
| `credential_source_unavailable` | No credential files are configured for the service, the broker could not read them, or the recorded client ID is missing or differs from the configured one. A token exchange reports the client ID cases as `credential_identity_changed`. |
| `decryption_failed` | The broker could not decrypt the session's stored tokens or the service's client secret, so check the encryption keys. |
| `encryption_failed` | The broker could not encrypt new tokens from the provider before storing them, so check the encryption keys. Starting an authorization also logs it when the broker cannot encrypt the authorization state. |
| `internal_unclassified` | The broker could not classify the failure into any other detail. |
| `persistence_failed` | The broker could not save new tokens, or a recorded refresh rejection, to the session, so check the storage backend. The session sweep stops at this failure instead of counting it. |
| `provider_client_rejected` | The provider answered with a 4xx `invalid_client` or `unauthorized_client` error, so fix the client credentials or the client registration of the service. |
| `provider_rejected` | The provider's token endpoint refused the request with a 4xx error that is neither a client rejection nor a refresh `invalid_grant`. At the callback, this includes an authorization code that the provider no longer accepts. |
| `provider_response_invalid` | The provider answered a refresh with a success status but a malformed or oversized body, or one without an access token. |
| `provider_unavailable` | The provider's token endpoint was unreachable, timed out or answered 429 or 5xx, or signing the client assertion failed. The dependency is `signing` for the signing case. |
| `refresh_rejected` | The provider answered a refresh with a 4xx `invalid_grant` error, now or earlier, so the user must reconnect to the service. The broker records the rejection and stops refreshing the session until the user reconnects. |
| `refresh_unavailable` | A refresh was due or requested but the session has no refresh token, so the user must reconnect to the service; if the access token has already expired when a refresh is due, the detail is `access_token_expired` instead. |
| `refreshed_token_expired` | The access token of the unchanged session expired before the broker released it, twice in a row, so the broker released no token. It points to short provider token lifetimes or slow refreshes, not to a reconnect. A retry renews the token. |
| `repository_unavailable` | The broker could not read or lock the stored session, or read the service registration, so check the storage backend. The session sweep stops at this failure instead of counting it. |
| `session_changed` | The user reconnected to the service while the broker refreshed or checked the session, twice for a token release, so the broker used neither the old nor the new session. A retry uses the new session. It is not a storage failure. |
| `session_missing` | No session is stored for the user and the service, so the user must connect to the service. The background refresh and the session sweep skip such sessions instead of counting a failure. |

### internal/domain/oauth2session.ErrorKind

| Value | Meaning |
|---|---|
| `canceled` | The request was canceled, or its deadline passed, before the session operation finished. |
| `configuration` | The service's configuration is wrong, including a provider that rejects the broker's client, so fix the configuration. |
| `infrastructure` | A dependency failed: the provider was unavailable, or storage, encryption, signing or the credential files failed. |
| `internal` | The broker could not classify the failure. |
| `provider` | The provider rejected the request, including a rejected refresh token, or answered a refresh with an invalid response. |
| `session` | The stored session prevented the operation: none is stored, or a due refresh is impossible because the session has no refresh token, so the user must connect to the service; or the user reconnected during the operation, or the session's access token expired before release, so a retry can succeed. |

### internal/domain/oauth2session.Operation

| Value | Meaning |
|---|---|
| `code_exchange` | Connecting the user to the service failed, while starting the authorization or while exchanging the authorization code on the callback. Token exchanges never report it. |
| `refresh` | The broker could not renew the access token with the stored refresh token, or could not save the renewed tokens. |
| `scope_validation` | Reserved and currently unused; a token exchange reports missing session scopes as `session_scope_insufficient` in `token_exchange.failure_detail`. |
| `session_lookup` | The broker failed to read or decrypt the stored session of the user for the service, or found none. |
| `unknown` | The broker could not tell which session operation failed; it comes with the `internal_unclassified` detail. |

### internal/domain/oauth2session.SessionHealthExpiry

| Value | Meaning |
|---|---|
| `expired` | The access token has already expired. |
| `expiring` | The access token expires within the refresh lookahead. |
| `unknown` | No access-token expiry is recorded. |
| `valid` | The access token expires after now plus the refresh lookahead. |

### internal/domain/storage.ApprovalPersistence

| Value | Meaning |
|---|---|
| `once` | The approval covers one call to the tool with the approved arguments, and ExtProc consumes it when it lets that call through. |
| `permanent` | The decision covers matching tool calls until the user revokes it, and a permanent denial blocks the tool for any arguments. |
| `session` | The approval covers matching tool calls in the agent session it was requested in, while that session is active. |

### internal/domain/storage.ApprovalStatus

| Value | Meaning |
|---|---|
| `approved` | The user approved the tool call, and the approval lets matching calls through within its persistence scope. |
| `denied` | The user denied the tool call or revoked a permanent decision, and only a permanent denial keeps blocking the tool. |
| `pending` | The approval waits for the user's decision, and it expires if the user does not decide within `approvals.pending_ttl`. ExtProc answers the tool call with the approval URL at once, so the agent calls the tool again after the decision. |

### internal/domain/storage.ErrorKind

| Value | Meaning |
|---|---|
| `conflict` | The write conflicts with stored data: a unique value is already taken, the transaction failed to serialize, the stored version is newer, or a referenced row is missing or was deleted concurrently. Storage spans record it as `storage.outcome`, because the caller handles it. |
| `connection` | The database was not initialized, or a query, the start of a transaction or a commit failed in a way that the repository does not classify further, so check the database and its connections. Storage spans record it as `error.type`. |
| `not_found` | The requested row does not exist, an update or a delete matched no row, or a write referenced a row that does not exist. Storage spans record it as `storage.outcome`, because the caller handles it. |
| `timeout` | The operation passed its deadline, from `storage.timeouts.read`, `storage.timeouts.write` or the caller, or PostgreSQL canceled a statement after its statement timeout. Storage spans record it as `error.type`. |
| `unknown` | The repository could not classify the failure, such as a stored value that it could not decode, a row count that it could not read or a broken invariant. Storage spans also record it as `error.type` for an error that is not a storage error. |
| `validation` | The repository rejected the input, such as an empty ID, a nil entity, a value that it could not encode as JSON or a value that a check constraint refuses. Storage spans record it as `storage.outcome`, because the caller handles it. |

### internal/domain/tokenexchange.ExchangeKind

| Value | Meaning |
|---|---|
| `impersonation` | The `audience` parameter selected a target agent, so the broker mints its own token for the subject instead of returning a provider token. |
| `third_party` | The caller exchanged a subject token for the user's stored access token to a registered service. The broker also uses it when token exchange is not enabled. |

### internal/domain/tokenexchange.FailureDetail

| Value | Meaning |
|---|---|
| `access_token_expired` | The stored access token has expired and the session has no refresh token, so the user must reconnect the service. |
| `account_ceiling_exceeded` | The agent's effective scopes for the service are not within the linked service account's ceiling. |
| `account_decryption_failed` | The broker could not decrypt the linked service account's credential, so check the encryption keys. |
| `account_kind_unsupported` | The linked service account's kind cannot be used in this release. |
| `account_link_missing` | The agent links no service account for the requested service. |
| `account_not_ready` | The linked service account's status is not ready, for example because its stored JWT has expired. Only the exchange checks it. |
| `account_repository_unavailable` | The broker could not read the agent's account link or the linked service account. |
| `agent_invalid` | The agent ID from the token claims is not a valid agent UUID, or the client ID that it is resolved from matches several registered agents. |
| `agent_missing` | No registered agent matches the agent ID that the token claims resolve to, or that the impersonation `audience` names, in which case the caller may have named the wrong agent. |
| `agent_repository_unavailable` | Looking up the agent in storage failed for a reason other than the agent not existing. |
| `caller_canceled` | The request was canceled or its deadline passed before the broker finished it, usually because the caller disconnected. |
| `cel_configuration` | A configured CEL expression returned a value of the wrong type or an empty value, so check the expression and the token claims that it reads; impersonation reports such values as `cel_evaluation_failed` instead. A CEL expression that fails to compile stops the broker at startup. |
| `cel_evaluation_failed` | A CEL expression failed or timed out while it ran, such as when it reads a claim that the token lacks, or an impersonation expression returned a value that is not a string or an empty identity. |
| `client_expired` | The client assertion has expired, so the calling client must create a new one. |
| `client_invalid` | The client assertion failed validation, is not trusted or lacks a required subject, or an access evaluation request carried no bearer assertion. |
| `client_policy_denied` | The CEL authorization policy, or an impersonation rule's authorization predicate, denied the calling client. |
| `consent_included_session_missing` | A service selected in the user's grant has no stored session, so the user must connect it from the agent's consent page. |
| `consent_included_session_unusable` | A selected service's session needs reconnection before consent is ready. |
| `consent_mandatory_scope_insufficient` | An agent-required service's session lacks a required scope. |
| `consent_mandatory_session_missing` | An agent-required service has no stored session, even when the grant did not select that service. |
| `consent_mandatory_session_unusable` | An agent-required service's session needs reconnection. |
| `credential_identity_changed` | The service's configured client ID differs from the one that the session recorded, or the session recorded none, or an Admin update changed the service's client ID after the session was established (a Client-ID Invalidation, which a later change back does not undo), so the user must reconnect. |
| `credential_source_unavailable` | No credential files are configured for the service, or the broker could not read them during refresh. |
| `grant_empty` | The user's grant for the agent has no permission set entries. |
| `grant_expired` | The user's grant for the agent has passed its expiry time, so the user must renew it on the agent's consent page. |
| `grant_missing` | The user has not granted the agent access or has revoked the grant, so the user must consent on the agent's consent page. |
| `grant_permission_set_missing` | The grant references a permission set or capability that no longer exists, or a capability its permission set no longer includes, even one unrelated to the requested service. |
| `grant_permission_set_undeclared` | The grant references a permission set that the agent no longer declares, or holds a capability that the agent's entry for that set no longer declares. |
| `grant_repository_unavailable` | The broker could not read the user's grant, or the permission sets that it references, from storage. |
| `grant_scope_intersection_empty` | None of the scopes granted for the service is in the agent's required scopes for it, so check those required scopes. |
| `grant_service_definition_missing` | No longer emitted: a service included by a grant is always defined by one of its capabilities. It remains a recognized value so that existing consumers keep parsing it. |
| `grant_service_omitted` | None of the grant's permission set entries includes the requested service. |
| `grant_service_requirement_excluded` | The grant covers the requested service, but the agent declares service requirements that do not list it, so check those requirements. |
| `grant_stale` | The agent's own grant names a permission set or capability that the agent no longer declares, or misses one that is now mandatory, so an administrator must rewrite the grant. |
| `internal_unclassified` | The broker has no specific classification for the failure, and the failure stage shows where it happened. |
| `jwks_unavailable` | The broker could not fetch the signing keys that it needs to verify the subject token, an actor token or the client assertion. |
| `jwt_configuration` | The token validation settings, such as issuers, audience or clock skew, are invalid, which stops the broker at startup instead of failing a request. |
| `none` | The exchange or access evaluation succeeded, and broker spans and logs then leave out the failure detail. |
| `opa_decision_invalid` | An OPA decision was undefined for the request or was not exactly one allow or deny object during third-party caller authorization or impersonation. Give the policy a default decision. Impersonation does not try later rules. |
| `opa_evaluation_failed` | An OPA policy failed, raised a built-in error, or timed out during third-party caller authorization or impersonation. The request fails closed; impersonation does not try later rules. |
| `provider_client_rejected` | The provider answered the refresh with `invalid_client` or `unauthorized_client`, so fix the client credentials or registration of the service. |
| `provider_rejected` | The provider refused the refresh with a 4xx error that is neither a client rejection nor `invalid_grant`. |
| `provider_response_invalid` | The provider answered the refresh with a success status but a malformed or oversized body, or one without an access token. |
| `provider_unavailable` | The provider's token endpoint was unreachable, timed out or answered 429 or 5xx during refresh, or signing the client assertion failed. |
| `refresh_rejected` | The provider rejected the session's refresh token with `invalid_grant`, now or on an earlier refresh, so the user must reconnect the service. |
| `refresh_unavailable` | The broker had to renew the access token but found no usable refresh token, so the user must reconnect the service. |
| `refreshed_token_expired` | The access token of the unchanged session expired before the broker released it, twice in a row, so the broker returned no token. It points to short provider token lifetimes or slow refreshes, not to a reconnect. A retry renews the token. |
| `request_malformed` | A parameter or the request body was missing, repeated or invalid, repeated `resource` values differ, an impersonation asked for a scope that the target agent does not allow, or the `context.agent` of an access evaluation does not match the subject token. |
| `resource_ambiguous` | More than one registered service claims the requested resource; storage keeps each resource unique to one service, so the broker does not currently set it. |
| `resource_missing` | The third-party exchange request had no `resource` parameter. |
| `resource_repository_unavailable` | Looking up the service for the resource failed in storage, or an access evaluation could not load canonical service IDs. |
| `resource_unregistered` | No registered service lists the requested resource among its protected resources. |
| `response_write_failed` | The broker could not encode or fully write its response to the client. |
| `session_changed` | The user reconnected the service while the broker refreshed or checked the stored session, twice for a token release, so the broker returned no token from either session. A retry uses the new session. It is not a storage failure. |
| `session_configuration` | The service's OAuth2 registration is missing, invalid or incomplete for a refresh, or no key is configured to sign client assertions. |
| `session_decryption_failed` | The broker could not decrypt the session's stored tokens or the service's client secret, so check the encryption keys. |
| `session_encryption_failed` | The broker could not encrypt the tokens from a refresh before storing them, so check the encryption keys. |
| `session_missing` | The user has no stored session for the service, so the user must connect it through the `error_uri` of the `invalid_grant` response. |
| `session_persistence_failed` | The broker could not save refreshed tokens, or a recorded refresh rejection, to the session store. |
| `session_repository_unavailable` | The broker could not read or lock the stored session, or read the service registration for a refresh. |
| `session_scope_insufficient` | The user's stored session lacks scopes that the grant gives the agent for the service, so the user must reconnect the service, which helps only if the service registration requests those scopes. |
| `subject_category_ineligible` | An impersonation rule does not allow the subject's category, human or agent, or the subject is a different registered agent. |
| `subject_category_unsupported` | The agent-subject expression matched, so the subject token is an agent's own token, which the approval endpoints reject. |
| `subject_expired` | The subject token, or an impersonation actor token, has expired, so the caller needs a new one. |
| `subject_invalid` | The subject token, or an impersonation actor token, failed parsing or its signature, issuer, audience or claim checks. |

### internal/domain/tokenexchange.FailureStage

| Value | Meaning |
|---|---|
| `client_authorization` | The broker was evaluating the authorization policy for the calling client, or the subject categories that an impersonation rule allows. |
| `client_validation` | The broker was validating the client assertion that authenticates the calling client, including fetching its signing keys. |
| `exchange_routing` | The failure is not tied to one exchange step, such as when token exchange is not enabled or an impersonation token cannot be minted. The broker also uses it for an error that carries no stage. |
| `grant_authorization` | The broker was checking that the user's grant for the agent exists, has not expired and covers the requested service. |
| `identity_resolution` | The broker was deriving identities and the subject category from token claims with CEL, or looking up the agent. |
| `none` | The exchange or access evaluation succeeded, and broker spans and logs then leave out the failure stage. |
| `refresh` | The broker was renewing the session's access token with its refresh token, or found that it cannot. |
| `request_validation` | The broker was checking the request's parameters or body, such as the grant type, token types, resource or audience. |
| `resource_resolution` | The broker was looking up the registered service whose protected resources include the requested resource. An access evaluation also uses it while loading canonical service IDs. |
| `response_write` | The broker was encoding or writing its response to the client. |
| `scope_validation` | The broker was checking that the session's scopes cover the scopes that the grant gives the agent for the service. |
| `session_lookup` | The broker was reading and decrypting the user's stored session for the service. |
| `subject_validation` | The broker was validating the subject token, or an impersonation actor token, including fetching its signing keys. |

### internal/domain/tokenexchange.Outcome

| Value | Meaning |
|---|---|
| `authentication_failed` | The subject token, an impersonation actor token or the client assertion was invalid or expired. |
| `authorization_denied` | The credentials were valid, but the authorization policy, the subject category or the user's grant did not allow the exchange. |
| `canceled` | The request was canceled or its deadline passed before the broker finished it, usually because the caller disconnected. |
| `configuration_error` | The broker configuration or an agent or service registration prevents the exchange, so a retry fails the same way until an operator fixes it. |
| `infrastructure_error` | Storage, the signing key set, encryption, the provider, a CEL evaluation or the response write failed, the user reconnected the service during the exchange, or the failure is unclassified. |
| `invalid_request` | The request was malformed, had no resource, or named a resource that no service registers. |
| `reauth_required` | The user's stored session with the service is missing or unusable, so the broker answered `invalid_grant` with an `error_uri` to reconnect it. |
| `success` | The broker issued the requested token, or an access evaluation permitted the request. |

### internal/domain/tokenexchange.RecoveryAction

| Value | Meaning |
|---|---|
| `fix_configuration` | An operator must correct the broker configuration or an agent or service registration before the exchange can succeed. |
| `none` | The broker suggests no repair, as for a success, an invalid request, a policy or subject category denial, or a cancellation. |
| `reauthenticate` | A fresh credential is needed, which the recovery target names: a subject token, a client assertion or the user's session with the service. |
| `reconsent` | A grant check denied the request, so the user should review the grant on the consent page that the response links to, unless the failure detail points to the agent's service requirements. |
| `retry` | The failure is an infrastructure failure or unclassified, so a later request may succeed if its cause was temporary. |

### internal/domain/tokenexchange.RecoveryTarget

| Value | Meaning |
|---|---|
| `agent_delegation` | The agent's own grant, its declaration, its account link or the linked account's ceiling, which an administrator repairs for an agent subject; nobody can consent for an agent. |
| `broker_configuration` | The broker configuration or an agent or service registration, which an operator must fix. |
| `calling_client` | The calling client's client assertion, which the client must replace with a new, valid one. |
| `consent` | The user's grant for the agent, which the user manages on the agent's consent page; it goes with `reconsent`. |
| `none` | The recovery action has no target, which holds for `none` and `retry`. |
| `provider_session` | The user's stored session with the service, which the user reconnects through the `error_uri` of the `invalid_grant` response. |
| `service_account` | The linked service account itself, such as its expired stored credential, which an administrator replaces. |
| `subject_identity` | The subject token, or an impersonation actor token, which the caller must replace with a new, valid one. |

### internal/extproc/assessment.ListingResult

| Value | Meaning |
|---|---|
| `ignored` | That the request had no target server name or no authorization values to store definitions for. |
| `not_parsed` | That the response was an error, had a content encoding, or was not a valid listing. ExtProc removed the definitions of the server. |
| `stored` | That ExtProc stored the definitions of the response. |
| `too_large` | That the body was larger than max_listing_bytes. ExtProc removed the definitions of the server. |

### internal/extproc/assessment.Outcome

| Value | Meaning |
|---|---|
| `allowed` | That the call proceeds by an allow result that does not depend on the assessment. |
| `automatic_approval` | That the call proceeds without a person, because each condition for automatic approval is true. |
| `denied` | That the policy, a permanent denial, or an expired delegation permit stops the call. |
| `human_review` | That the call goes to the approval gate. |

### internal/extproc/assessment.Status

| Value | Meaning |
|---|---|
| `complete` | That each question has a valid answer. |
| `context_too_large` | That the tool definition or the context is larger than its limit. |
| `definition_missing` | That ExtProc knows no definition of the tool for this authorization. |
| `disabled` | That the evaluation gets no assessment in this mode. |
| `incomplete` | That the response is not valid, or that an answer is refused, missing, or invalid. |
| `not_applicable` | That the request is not a standalone MCP tool call. |
| `not_required` | That a decision or a pending approval applies to the call. |
| `timeout` | That the decision endpoint did not answer before the request timeout. |
| `unavailable` | That no usable response arrived, or that ExtProc sent no request. |

### internal/extproc/assessment.UnavailableReason

| Value | Meaning |
|---|---|
| `canceled` | That the caller canceled the tool call during the model request. It is not a failure of the decision endpoint. |
| `concurrency_limited` | That the largest number of model requests was in progress, so ExtProc sent no request. |
| `credential` | That the credential file was not readable, so ExtProc sent no request. |
| `endpoint` | That the exchange with the decision endpoint failed, or that the response was not usable. |

### internal/extproc/server.Dependency

| Value | Meaning |
|---|---|
| `broker` | The broker's token endpoint, which ExtProc calls for the token exchange behind its circuit breaker. |
| `local` | ExtProc itself, without an outbound call, such as its configuration or its expired client assertion; ExtProc also uses it for an unknown dependency. |
| `oauth_provider` | The OAuth provider that issues ExtProc's client assertion through the client credentials grant, not a provider behind the broker. |

### internal/extproc/server.ErrorKind

| Value | Meaning |
|---|---|
| `assertion_expired` | ExtProc's own client assertion had expired when an exchange needed it, so ExtProc answered 503 without calling the broker. |
| `caller_canceled` | The request was canceled, or its deadline passed, while ExtProc waited for the exchange; ExtProc sets no error status for it. |
| `circuit_open` | ExtProc's circuit breaker for the broker was open, or half-open with no free probe, so ExtProc answered 503 without calling the broker; failures inside ExtProc also count toward opening it. |
| `configuration` | ExtProc's own configuration is unusable, such as a client assertion type that it does not support or a token endpoint that it cannot build a request for. |
| `internal` | ExtProc could not classify the error; it is also the fallback for an unknown kind. |
| `invalid_response` | The broker or the OAuth provider answered with a body that ExtProc could not use, or the delegation permit carried an invalid grant timestamp. |
| `none` | Nothing failed; ExtProc never sets `error.type` to it. |
| `rejected` | The broker or the OAuth provider answered with a 4xx error, or ExtProc rejected the request's token-exchange metadata and answered 503. |
| `unavailable` | The broker or the OAuth provider was unreachable, timed out or answered 5xx or 429, or ExtProc had no usable grant context. |

### internal/extproc/server.ExchangeKind

| Value | Meaning |
|---|---|
| `impersonation` | A user impersonation exchange; ExtProc never sets it, because it cannot observe the broker's exchange kind. |
| `third_party` | A third-party service token exchange; ExtProc never sets it, because it cannot observe the broker's exchange kind. |
| `unknown` | ExtProc cannot observe which kind of exchange the broker performed; ExtProc always sets this value. |

### internal/extproc/server.FailureDetail

| Value | Meaning |
|---|---|
| `authorization_denied` | The broker, or the OAuth provider during refresh, answered `access_denied` without an `error_uri`, so ExtProc had no consent URL to return. |
| `broker_response_invalid` | The broker answered 200, but ExtProc could not read or parse the body, or the body had no access token. |
| `broker_unavailable` | ExtProc could not reach the broker in time, or the broker answered with a 5xx or 429 status or with `server_error` or `temporarily_unavailable`. |
| `caller_canceled` | The request was canceled, or its deadline passed, while ExtProc waited for the exchange or was sending its response. |
| `circuit_open` | ExtProc's circuit breaker for the broker was open, or half-open with no free probe, so ExtProc answered 503 without calling the broker; failures inside ExtProc, such as an expired client assertion, also count toward opening it. |
| `client_expired` | ExtProc's own client assertion had expired, so ExtProc answered 503 without calling the broker; look for failed `extproc.client_assertion.refresh` spans. |
| `client_invalid` | The broker or the OAuth provider answered `invalid_client` or `unauthorized_client`: it rejected ExtProc's client authentication, or ExtProc may not use that grant. |
| `configuration` | ExtProc's own configuration is unusable: it could not build the request to the broker, or the client assertion type is neither `id_token` nor `access_token`. |
| `consent_required` | The broker answered `access_denied` with an `error_uri`, and ExtProc returned that URL to the client in a 403 `insufficient_scope` challenge. |
| `credential_rejected` | The broker answered `invalid_grant` without an `error_uri`, which it does only when the subject token fails validation, or the OAuth provider did so during refresh. The client gets no sign-in URL. |
| `grant_context_denied` | The broker denied delegation or caller policy, and ExtProc answered 403 `access_denied`: a human consent denial carries the consent URL as `error_uri`; an agent-subject denial and a caller-policy denial carry none. |
| `grant_context_unavailable` | ExtProc had no usable delegation permit and answered 503: the broker evaluation failed or could not run, the request was canceled meanwhile, the permit expired or was invalid, or the exchange result did not match it. |
| `internal_unclassified` | ExtProc could not classify the failure, such as an unexpected error or an OAuth error code that it does not map to a detail. |
| `none` | Nothing failed; metrics of successful requests and successful `extproc.grant_context.*` spans carry it, while other successful spans and logs leave out the failure detail. |
| `policy_configuration` | Authorization is enabled but the gateway sent no protocol metadata, or no `mcp_server` metadata for an MCP request; ExtProc answered 403. |
| `policy_denied` | The OPA decision did not allow the request, also after a policy error, a timeout or an undefined result, so ExtProc answered 403 `access_denied`; `authorization.result_code` on `extproc.opa.evaluate` tells which, and for a request with a body only logs carry this detail. |
| `policy_evaluation_failed` | The authorizer returned an error instead of a decision; the OPA authorizer never does, because it reports errors, timeouts and undefined results as `policy_denied`. |
| `provider_response_invalid` | The OAuth provider answered the client assertion refresh with a response that ExtProc could not read or parse, or without the configured `id_token` or `access_token`. |
| `provider_unavailable` | ExtProc could not reach the OAuth provider in time to refresh its client assertion, or the provider answered 5xx, 429, `server_error` or `temporarily_unavailable`. |
| `reauth_required` | An OAuth error had the code `reauth_required` and no `error_uri`; the broker never sends this code, so it can only come from the OAuth provider during refresh. |
| `request_malformed` | ExtProc found the request's metadata, method or body malformed, or the broker or the OAuth provider answered `invalid_request`, `invalid_target`, `invalid_scope` or `unsupported_grant_type`. |
| `resource_missing` | The request's token-exchange metadata has no resource URI, or a blank one; check that the gateway sets it, because ExtProc answers 503. |
| `response_write_failed` | ExtProc could not send its response to the gateway on the processing stream; only logs carry it, since the span has already ended. |
| `session_reauth_required` | The broker answered `invalid_grant` with an `error_uri` because the user must reconnect the provider session, and ExtProc returned that URL to the client in a 403 `insufficient_scope` challenge. |
| `subject_invalid` | The broker, or the OAuth provider during refresh, answered `invalid_token`; the broker reports a rejected subject token as `invalid_grant`, which is `credential_rejected`. |

### internal/extproc/server.FailureStage

| Value | Meaning |
|---|---|
| `client_authorization` | ExtProc's own authorization step failed or denied the request: the OPA policy, the gateway metadata that it needs, or the grant context. |
| `exchange_routing` | The token exchange with the broker failed, including an open circuit breaker and a canceled wait; ExtProc also uses it for an unknown stage. |
| `none` | Nothing failed; metrics of successful requests carry it, while successful spans and logs leave out the failure stage. |
| `refresh` | ExtProc's own client assertion refresh failed, or an exchange found the assertion expired; it is not the broker's refresh of a provider session. |
| `request_validation` | ExtProc rejected the request itself: its token-exchange metadata, its HTTP method or its body was missing or malformed. |
| `response_write` | ExtProc could not send its response to the gateway; only logs carry it, since the span has already ended. |

### internal/extproc/server.Operation

| Value | Meaning |
|---|---|
| `assertion_refresh` | The refresh of ExtProc's own client assertion at the OAuth provider; an exchange that finds the assertion expired also reports it. |
| `configuration` | Building the token exchanger at startup; a failure stops ExtProc, so no span or metric carries this value. |
| `exchange` | The token exchange with the broker, including the wait for a shared exchange; ExtProc also uses it for an unknown operation. |

### internal/extproc/server.Outcome

| Value | Meaning |
|---|---|
| `authentication_failed` | The broker or the OAuth provider rejected a credential, or ExtProc's own client assertion had expired; the failure detail tells which. |
| `authorization_denied` | The OPA policy, the grant context, the broker or the OAuth provider refused access; the failure detail tells which, and whether ExtProc returned a consent URL. |
| `canceled` | The request was canceled, or its deadline passed, while ExtProc waited for the exchange or sent its response; ExtProc does not set the error status on the span. |
| `configuration_error` | ExtProc's configuration, or the metadata that the gateway sends for policy evaluation, is unusable; fix it, because a retry fails the same way. |
| `infrastructure_error` | A dependency or ExtProc itself failed, such as an unreachable broker, an open circuit breaker or an unavailable grant context; a retry may succeed. |
| `invalid_request` | ExtProc found the request's metadata, method or body malformed, or the broker or the OAuth provider rejected the request it received as invalid. |
| `reauth_required` | The broker answered `invalid_grant` with an `error_uri` for a new sign-in, or an OAuth error had the code `reauth_required`; the failure detail tells whether the client got the URL. |
| `success` | The checks and the exchange passed, or the client assertion was refreshed; a later policy decision on a request body does not change it. |

### internal/extproc/server.RecoveryAction

| Value | Meaning |
|---|---|
| `fix_configuration` | An operator should fix ExtProc's configuration or the gateway's metadata, or an administrator an agent's grant, account link or service account; ExtProc suggests it for `configuration`, `policy_configuration` and an agent `grant_context_denied`. |
| `none` | ExtProc suggests no recovery: the request succeeded or was canceled, or no listed action fits, as for rejected credentials and policy denials. |
| `reauthenticate` | The user should sign in again at the `error_uri` that ExtProc returned; ExtProc suggests it only for `session_reauth_required`. |
| `reconsent` | The user should grant consent again at the URL that ExtProc returned; ExtProc suggests it for `consent_required` and a human consent denial in `grant_context_denied`. |
| `retry` | The failure may be temporary and a later request may succeed; ExtProc suggests it for every `infrastructure_error` outcome. |

### internal/extproc/server.RecoveryTarget

| Value | Meaning |
|---|---|
| `consent` | The user's consent for the agent, which the user renews at the consent URL that ExtProc returned; it goes with `reconsent`. |
| `none` | The recovery action has no target, which holds for every action except `reconsent` and `reauthenticate`. |
| `provider_session` | The user's provider session that the broker holds, which the user renews at the returned `error_uri`; it goes with `reauthenticate`. |
