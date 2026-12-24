---
title: "Storage and encryption at rest"
description: Living specification of how a platform operator chooses where the broker keeps its data, brings the database schema up to date, and keeps stored provider tokens and client secrets unreadable without the key. Every example on this page is checked against tests.
---

# Storage and encryption at rest

The broker holds data that an attacker wants: Alice's GitHub tokens and the client secret that
the broker uses at GitHub. This page describes where that data lives, how the database schema is
brought up to date, and why a copy of the database is useless without the key.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

This page shows no HTTP exchanges. Its tests look at stored data, at ciphertext, and at the
database schema. The PostgreSQL tests start an embedded PostgreSQL server and need no
container. Only the AWS emulator tests need Docker. Without Docker, their badges show "not run".

## The cast

A **platform operator** deploys the broker. The operator makes two choices in the configuration
and runs one step before each upgrade:

- the storage backend: where agents, grants, services, and sessions are kept;
- the encryption backend: where the key comes from that protects stored secrets;
- the schema migrations, which run before the broker starts.

Alice (`alice@example.com`) has connected her account at the provider *GitHub*. Her
**UserSession** holds an access token and a refresh token. GitHub is registered as a
**ThirdpartyOAuth2Service** with a client secret. The administrator `admin@example.com` manages
agents such as the *Research Assistant* through the admin API.

## The storage backend

PostgreSQL is the only storage backend. `storage.backend` has one valid value, `postgres`, which
is also the default. Any other value is a configuration error. `example:storage-and-encryption.backend.unknown`

The backend needs a connection URL (illustration):

```yaml
storage:
  backend: postgres
  postgres:
    connection_url: ${IDENTITY_BROKER_STORAGE_POSTGRES_URL}
  timeouts:
    read: 5s
    write: 10s
```

Against a database whose schema is up to date, the PostgreSQL backend initializes without an
error. `example:storage-and-encryption.backend.postgres`

When the configuration gives no timeouts, the PostgreSQL backend uses
[5](assert:storage-and-encryption.backend.timeout-defaults "facts.read_timeout / 1000000000.0") seconds for a read and
[10](assert:storage-and-encryption.backend.timeout-defaults "facts.write_timeout / 1000000000.0") seconds for a write. `example:storage-and-encryption.backend.timeout-defaults`

The backend keeps part of its connection pool free. At most
[20](assert:storage-and-encryption.backend.connection-reserve "facts.connections_in_use") token refreshes hold a database
connection at the same time. One more refresh waits without a connection, and it fails when the
deadline of its caller or the write timeout passes. Five connections stay available for other
work during that time. `example:storage-and-encryption.backend.connection-reserve`

### The database must be there at startup

The broker initializes its storage when it starts. When PostgreSQL does not answer at the
configured address, initialization returns an error and the backend is not usable. `example:storage-and-encryption.startup.database-unreachable`

The backend also looks for the table that records applied migrations. When that table is
missing, initialization stops with a message that tells the operator to run the migrations. No
test on this page proves this check yet.

## Schema migrations are a separate step

The broker does not change the database schema. Migrations are numbered SQL files with an "up"
and a "down" direction. The operator applies them with a separate migration image and a separate
database role before the new broker version starts. The page "Deployment" describes the Helm
Job that does this.

All migrations apply to an empty database. They also roll back to
[nothing](assert:storage-and-encryption.migrations.lifecycle "facts.version_after_rollback == 0") and apply again, and
[no step leaves the schema marked as dirty](assert:storage-and-encryption.migrations.lifecycle "facts.schema_dirty == false"). `example:storage-and-encryption.migrations.lifecycle`

Each migration is one transaction: it applies completely or not at all. One migration is an
approved exception. It builds the index for session expiry without a transaction, so that it does
not block writes to a live session table. It also applies, rolls back, and applies again with
the session rows intact. `example:storage-and-encryption.migrations.session-expiry-index`

A migration that only adds a column keeps the stored rows. Migration `065` adds the column for
the **Agent Icon** to the table of agents; see
[An icon for the agent](agent-registration.md#an-icon-for-the-agent). The agents and their client
metadata document URLs are identical before and after it, and no existing agent gets an icon.
The down migration removes the column:
[it is gone](assert:storage-and-encryption.migrations.agent-icon-column "facts.column_after_down == false") afterwards,
and every stored icon with it. The other data of the agents does not change. The migration then
applies again, and the schema version is
[65](assert:storage-and-encryption.migrations.agent-icon-column "facts.schema_version") and
[not dirty](assert:storage-and-encryption.migrations.agent-icon-column "facts.schema_dirty == false"). `example:storage-and-encryption.migrations.agent-icon-column`
The database itself refuses an empty icon and an icon of more than 65,536 bytes of UTF-8 text.
It does not examine whether the text is an SVG document; the broker does that before it stores
an icon. `example:storage-and-encryption.migrations.agent-icon-size`
When the up migration or the down migration fails at a later statement, the database keeps
nothing of its earlier statements. `example:storage-and-encryption.migrations.agent-icon-atomic`

### A migration that finds bad data stops and changes nothing

A migration can add a rule that old data breaks. The migration that makes each agent's
**External ID** unique is the example. Older broker versions accepted two agents with the same
External ID, and agents with an empty External ID.

Suppose two agents both carry `urn:example:ai-registry:agent:7f3a9c`. The operator runs the
migrations. The migration stops with the error
[`agent external_id uniqueness migration blocked`](assert:storage-and-encryption.migrations.external-id-atomic "facts.error_message.contains('agent external_id uniqueness migration blocked')")
and names the UUIDs of both agents. No agent, grant, or client URI has changed. The old index is
still there and the unique index is not. The migration tool records the schema version as
[47](assert:storage-and-encryption.migrations.external-id-atomic "facts.schema_version") and
[dirty](assert:storage-and-encryption.migrations.external-id-atomic "facts.schema_dirty"). The broker that was already running still serves both agents. `example:storage-and-encryption.migrations.external-id-blocked`

An agent with an empty External ID blocks the migration in the same way. The error reports the
duplicates and the empty values together. `example:storage-and-encryption.migrations.external-id-empty`

The check and the schema change are atomic at the database level. In every blocked case, the
rows of the agents and of everything that refers to them are identical before and after the
attempt. The error lists at most the first 100 duplicate groups and the first 100 agents with an
empty value. It gives a count of the rest. `example:storage-and-encryption.migrations.external-id-atomic`

The migration never picks a winner, merges agents, or deletes one. The operator decides:

1. Through the admin API of the running broker, `admin@example.com` gives one of the two agents
   a different External ID and removes the empty one. Each call addresses the agent by its UUID,
   so the agent and its grants stay as they are.
2. The operator confirms that the schema still matches the version before the migration, resets
   the recorded version to it, and runs the migrations again.

The second run succeeds and changes no row. From then on, an attempt to create another agent
with a taken External ID gets `409 Conflict`. `example:storage-and-encryption.migrations.external-id-remediated`

The migration can be rolled back and applied again. Agents, grants, and client URIs are the same
after each step. `example:storage-and-encryption.migrations.external-id-rollback`

The runbook `docs/operations/agent-external-id-uniqueness.md` gives the inventory queries and
the full procedure.

Other migrations refuse old data in the same way:

- The migration that moves protected resources into their own table stops on a value that is
  not in normalized form, such as `https://resource.example/path/`. `example:storage-and-encryption.migrations.protected-resource-noncanonical`
  It also stops when two services claim the same resource. `example:storage-and-encryption.migrations.protected-resource-collision`
  In both cases the
  [old column is still there](assert:storage-and-encryption.migrations.protected-resource-noncanonical "facts.old_column_count == '1'") and the
  [new table does not exist](assert:storage-and-encryption.migrations.protected-resource-collision "facts.new_table_count == '0'").
- The migration that validates the credential source stops on a service whose stored client
  secret is empty. The schema version is recorded as
  [41](assert:storage-and-encryption.migrations.credential-source-blocked "facts.schema_version") and
  [dirty](assert:storage-and-encryption.migrations.credential-source-blocked "facts.schema_dirty"), and schema and data are
  unchanged. After the operator removes that row and resets the version to 40, the migration
  [succeeds](assert:storage-and-encryption.migrations.credential-source-blocked "facts.schema_version_after_repair == 41 && facts.schema_dirty_after_repair == false"). `example:storage-and-encryption.migrations.credential-source-blocked`
- The migration that classifies client registrations stops on a service that authenticates
  with `private_key_jwt` but whose client ID is not the client metadata document URL that the
  broker hosts for it. The schema version is recorded as
  [45](assert:storage-and-encryption.migrations.client-registration-blocked "facts.schema_version") and
  [dirty](assert:storage-and-encryption.migrations.client-registration-blocked "facts.schema_dirty"), and the row keeps its
  [old classification](assert:storage-and-encryption.migrations.client-registration-blocked "facts.client_registration == 'static'"). `example:storage-and-encryption.migrations.client-registration-blocked`

### The upgrade to the capability model keeps what a grant allows

Three migrations change how the broker stores a **PermissionSet** and a **UserGrant**. Before
them, a permission set listed services with scopes, and a grant listed the services that the
user included. After them, a permission set lists **Capability Entries**, and a grant stores the
IDs of the granted capabilities. Migration `055` adds the tables for **Capability Groups** and
**Capabilities**. Migration `056` converts the permission sets, and migration `057` converts the
grants. The page "Permission sets" describes capabilities.

Suppose the old database holds the permission set *Ops Tools* with the canonical ID `ops-tools`.
It lists the service *GitHub Production* (`github-production`) with the scope `repo:read` as
mandatory. It lists the service *Slack* (`slack`) with the scope `chat:write` as optional. The
agent *Ops Copilot* declares the set. Alice consented with GitHub only. Bob consented with
GitHub and Slack. The operator applies the migrations and starts the new broker version.

The set becomes one capability group with the canonical ID
[`ops-tools`](assert:storage-and-encryption.migrations.capability-conversion "facts.group_canonical_id") and the name
[Ops Tools](assert:storage-and-encryption.migrations.capability-conversion "facts.group_name"). The group has one capability for each
service that the set listed, with the scopes of that service. The permission set keeps its UUID
and now has two capability entries:

- [`ops-tools-github-production`](assert:storage-and-encryption.migrations.capability-conversion "facts.github_capability") with the type
  [`mandatory`](assert:storage-and-encryption.migrations.capability-conversion "facts.github_requirement");
- [`ops-tools-slack`](assert:storage-and-encryption.migrations.capability-conversion "facts.slack_capability") with the type
  [`optional`](assert:storage-and-encryption.migrations.capability-conversion "facts.slack_requirement").

The agent still declares the set, and the administrator changes nothing. The consent screen
data for the agent shows GitHub as mandatory and Slack as optional, as before. `example:storage-and-encryption.migrations.capability-conversion`

A grant keeps its effective scopes. For Alice, the **Grant Context** for the GitHub resource
still has the scope
[`repo:read`](assert:storage-and-encryption.migrations.capability-grant-omitted-service "facts.github_resource.scopes[0]"). Her grant holds
the GitHub capability only. A token exchange for the Slack resource gets
[`403`](assert:storage-and-encryption.migrations.capability-grant-omitted-service "facts.omitted_service_status") with the error
[`access_denied`](assert:storage-and-encryption.migrations.capability-grant-omitted-service "facts.omitted_service_error"), because Alice
did not include Slack. The token exchange for Slack succeeds for Bob. `example:storage-and-encryption.migrations.capability-grant-omitted-service`

A test on the stored data shows the same result. It uses two permission sets that list
[3](assert:storage-and-encryption.migrations.capability-grant-scopes "facts.capabilities.size()") services together, and the migrations
make one capability for each. For each grant and service, the scopes are the same before and
after the migrations. The grant with GitHub only stores the one capability
[`ops-tools-github-production`](assert:storage-and-encryption.migrations.capability-grant-scopes "facts.grant_capabilities[0][1]"). The
time of the last change of each grant stays the same.
[No](assert:storage-and-encryption.migrations.capability-grant-scopes "facts.legacy_grant_entries == '0'") grant entry still lists
included services, and the old table of service scopes is
[gone](assert:storage-and-encryption.migrations.capability-grant-scopes "facts.old_table_exists == false"). `example:storage-and-encryption.migrations.capability-grant-scopes`

The consent request does not change for the user. After the upgrade, Alice consents again and
names the set with the services GitHub and Slack, as an old client does. The broker answers
[`201`](assert:storage-and-encryption.migrations.capability-consent-unchanged "facts.consent_status"), and the response does not mention
capabilities. The stored grant holds both capabilities. Token exchanges for GitHub and for Slack
then succeed with the scopes from before the upgrade. `example:storage-and-encryption.migrations.capability-consent-unchanged`

**The up migration stops on a grant that it cannot convert.** Suppose Carol's grant for the set
*Ops Tools* includes the service Jira, but the set does not list Jira. No capability can hold
that part of the grant. Migration `056` stops with an error that tells the operator to
[revoke those grants](assert:storage-and-encryption.migrations.capability-up-blocked "facts.error_message.split('details: pq: ')[1].contains('revoke those grants before upgrading')").
The error does not name Carol. The schema version is
recorded as [56](assert:storage-and-encryption.migrations.capability-up-blocked "facts.schema_version") and
[dirty](assert:storage-and-encryption.migrations.capability-up-blocked "facts.schema_dirty"). The old table of service scopes is
[still there](assert:storage-and-encryption.migrations.capability-up-blocked "facts.old_table_exists"), and the table of capability
entries [does not exist](assert:storage-and-encryption.migrations.capability-up-blocked "facts.new_table_exists == false"). After a reset
of the recorded version to [55](assert:storage-and-encryption.migrations.capability-up-blocked "facts.schema_version_after_reset"), the
stored grants are identical to the grants before the attempt. `example:storage-and-encryption.migrations.capability-up-blocked`

**The down migration refuses data that the old schema cannot hold.** After the upgrade, an
administrator can create data that has no old form. Suppose the administrator adds a second
GitHub capability with the scope `admin` to the set *Ops Tools*. An old grant that includes
GitHub would get this capability after a rollback, although the user did not grant it. The
down migration of `057` refuses with an error that says that capabilities
[would be gained by rolling back](assert:storage-and-encryption.migrations.capability-down-refused "facts.error_message.split('details: pq: ')[1].contains('would be gained by rolling back')").
The schema version is recorded as
[56](assert:storage-and-encryption.migrations.capability-down-refused "facts.schema_version where facts.error_message.split('details: pq: ')[1].contains('migration 057 down refused')") and
[dirty](assert:storage-and-encryption.migrations.capability-down-refused "facts.schema_dirty").

The down migrations refuse these cases in the same way:

- a grant that holds a capability that its permission set no longer has;
- a capability that needs
  [more or fewer than one service](assert:storage-and-encryption.migrations.capability-down-refused "facts.error_message.split('details: pq: ')[1].contains('need more or fewer than one service')");
- a capability that is in two permission sets;
- an agent whose permission-set entry lists capabilities;
- a permission set without capability entries.

The first case stops the down migration of `057`. The other cases stop the down migration of
`056`, and the schema version is then recorded as
[55](assert:storage-and-encryption.migrations.capability-down-refused "facts.schema_version where facts.error_message.split('details: pq: ')[1].contains('migration 056 down refused')")
and dirty. In each case the stored grants are identical before and after the attempt. The
capability tables are [still there](assert:storage-and-encryption.migrations.capability-down-refused "facts.capabilities_table_exists"),
and the old table of service scopes is not back. `example:storage-and-encryption.migrations.capability-down-refused`

The runbook `docs/operations/capability-model-upgrade.md` gives the checks before the upgrade
and the full procedure for a failed migration and for a rollback.

### The upgrade for agents that act for themselves keeps each grant with its user

Three migrations prepare the database for an agent that acts for itself; see
[An agent that acts for itself](agent-registration.md#an-agent-that-acts-for-itself). Migration
`059` adds an owner kind to each UserGrant and each UserSession: `human` for a user, `agent`
for an agent. Migration `060` gives each grant a version number. Migration `061` adds the table
of the links between agents and service accounts.

Before migration `059`, the **Principal** alone named the owner of a grant or a session. A
principal is text from the sign-in proxy, and it can be the same text as the UUID of an agent.
Suppose that this is so for Dana and the agent *Triage bot*. Dana holds a grant for the Triage
bot and a session at a service. Another user holds a grant and a session with an email address
as the principal.

Migration `059` gives
[every existing grant and session](assert:storage-and-encryption.migrations.principal-kind-existing-rows "facts.all_rows_human == 'true'")
the kind `human`, also Dana's. It does not read the text of the principal. The other columns of
the grants and sessions are identical before and after the migration. So are the stored
services, service accounts, capability groups, and capabilities. `example:storage-and-encryption.migrations.principal-kind-existing-rows`

After the migration, the database holds a grant and a session of the Triage bot beside Dana's.
The same principal text then has one row of each kind:
[`agent,human`](assert:storage-and-encryption.migrations.principal-kind-same-text "facts.kinds_of_same_text"). The database
refuses a second grant of the same kind for the same principal and agent, and a second session
of the same kind for the same principal and service. `example:storage-and-encryption.migrations.principal-kind-same-text`
A session of the kind `agent` belongs to its agent. When the Triage bot is deleted,
[0](assert:storage-and-encryption.migrations.principal-kind-agent-deleted "facts.agent_sessions_after_delete") of its sessions
remain, and Dana's
[1](assert:storage-and-encryption.migrations.principal-kind-agent-deleted "facts.user_sessions_after_delete") session stays. `example:storage-and-encryption.migrations.principal-kind-agent-deleted`

Migration `060` gives
[each existing grant](assert:storage-and-encryption.migrations.grant-version "facts.existing_grants_at_version_1 == 'true'")
the version 1, and a new grant starts at version
[1](assert:storage-and-encryption.migrations.grant-version "facts.new_grant_version"). The migration rolls back and applies
again. After the rollback, the grants and sessions are identical to their state before. `example:storage-and-encryption.migrations.grant-version`

A scenario on a running broker shows the result for Dana. Her grant and her session are put
into a database at schema version 58. The migrations run, and then the new broker version
starts. The stored grant and the stored session are equal to the rows from before the upgrade.
They have the kind `human`, and the grant has the version 1. Dana reads her grant, her
delegation overview, and her sessions through the end-user API as before. The administrator
then creates a self-grant for the Triage bot, and Dana still gets her own grant. She revokes it
and deletes her session. Her stored state is then empty, and a read of the self-grant still
answers [`200`](assert:storage-and-encryption.migrations.principal-kind-upgrade "response.status where last") OK. `example:storage-and-encryption.migrations.principal-kind-upgrade`
The page "Consent and delegation" shows
[what such a user sees](consent-and-delegation.md#an-agents-own-grant-is-not-a-users-grant).

**The down migration of `059` refuses while an agent owns a grant or a session.** The old
schema has no owner kind, so a rollback would turn the self-grant of an agent into the grant of
a user. Suppose one self-grant exists. The down migration stops with the error
[`migration 059 down aborted`](assert:storage-and-encryption.migrations.principal-kind-down-refused "facts.error_message.contains('migration 059 down aborted')"),
and the error counts the rows:
[`1 agent grant(s) and 0 agent session(s) exist`](assert:storage-and-encryption.migrations.principal-kind-down-refused "facts.error_message.split('aborted: ')[1].split(';')[0] where facts.error_message.contains('1 agent grant')").
One session of an agent stops it in the same way, with
[`0 agent grant(s) and 1 agent session(s) exist`](assert:storage-and-encryption.migrations.principal-kind-down-refused "facts.error_message.split('aborted: ')[1].split(';')[0] where facts.error_message.contains('1 agent session')").
The schema and the existing rows are identical before and after the attempt. After the operator
deletes the rows of the agent, the down migration succeeds. The old columns, constraints, and
indexes are back, and the existing rows are the same. The migration then applies again. `example:storage-and-encryption.migrations.principal-kind-down-refused`

The down migration locks both tables before it counts the rows. A self-grant that is written
at the same time has one of two results. If it commits first, the migration counts it and
stops. If the migration is first, the write waits and then fails, because the column for the
kind is gone. A self-grant thus never becomes the grant of a user. A down migration that does
not get its locks in time gives up and changes nothing. `example:storage-and-encryption.migrations.principal-kind-down-locks`

The down migration of `061` removes the table of links:
[it is gone](assert:storage-and-encryption.migrations.account-links-rollback "facts.links_table_after_down == false") afterwards.
When migration `061` is applied again, the table has
[0](assert:storage-and-encryption.migrations.account-links-rollback "facts.links_after_second_up") links. The choice of
accounts is lost, and the administrator must make it again. `example:storage-and-encryption.migrations.account-links-rollback`

For this reason, the operator checks for rows of agents before the first down migration. A
test shows the full way back from schema version 63 with all brokers stopped. While a self-grant
and a session of an agent exist, the check fails, and the down migration of `059` refuses. The
[1](assert:storage-and-encryption.migrations.principal-kind-rollback "facts.links_after_refusal") link that the test made is
still there. After the operator deletes the rows of the agent, the down migrations run one
after the other to version 58. The schema and the rows of the users are then the same as before
the upgrade. `example:storage-and-encryption.migrations.principal-kind-rollback`

The checklist `docs/operations/deployment-checklist.md` gives the steps of the upgrade and of
the rollback. It also describes the planned interruption that the upgrade needs.

### The upgrade for service-account sessions keeps the sessions of users

An agent that acts for itself reaches a service with the token of a **Service Account** that
it links. The broker keeps that token in a **Service Account Session**, which is a UserSession
of the kind `agent`. Migration `064` prepares the table of sessions for it. The migration adds
three columns: the service account that the token came from, the version of that account, and
the scopes that the token was obtained for.

Suppose the database at schema version 63 holds the service *Platform* with one service
account, and the agent *Session owner*. Two users have a session at Platform. One is Alice. The
principal of the other is the same text as the UUID of the agent.

Migration `064` does not change the sessions of users. Each column from before the migration
is identical afterwards, and
[no session of a user names a service account](assert:storage-and-encryption.migrations.service-account-sessions-user-rows "facts.user_sessions_without_account == 'true'"). `example:storage-and-encryption.migrations.service-account-sessions-user-rows`

A session of the kind `agent` from before the migration names no service account, so nothing
says where its token came from. The migration deletes such a session:
[0](assert:storage-and-encryption.migrations.service-account-sessions-earlier-agent-sessions "facts.agent_sessions_after_up")
sessions of the agent remain, and the sessions of the users stay. `example:storage-and-encryption.migrations.service-account-sessions-earlier-agent-sessions`

After the migration, the database refuses a session that has the wrong form: `example:storage-and-encryption.migrations.service-account-sessions-rules`

- A session of the kind `agent` must name a service account, a version of that account that is
  1 or more, and the scopes that the token was obtained for. The list of scopes can be empty.
  The database then stores the empty list
  [`{}`](assert:storage-and-encryption.migrations.service-account-sessions-rules "facts.empty_requested_scopes"), not a
  missing value.
- A session of the kind `agent` cannot hold a refresh token.
- The service account must belong to the service of the session.
- A session of a user cannot hold any of the three new values.

A Service Account Session does not outlive its source or its owner. When the service account
is deleted,
[0](assert:storage-and-encryption.migrations.service-account-sessions-account-deleted "facts.agent_sessions_after_account_delete")
sessions of the agent remain. `example:storage-and-encryption.migrations.service-account-sessions-account-deleted`
When the agent is deleted,
[0](assert:storage-and-encryption.migrations.service-account-sessions-agent-deleted "facts.agent_sessions_after_agent_delete")
of its sessions remain. The sessions of the two users stay in both cases, also the session
whose principal is the same text as the UUID of the agent. `example:storage-and-encryption.migrations.service-account-sessions-agent-deleted`

The down migration of `064` does not refuse, and it does not turn a Service Account Session
into the session of a user. It deletes the Service Account Sessions:
[0](assert:storage-and-encryption.migrations.service-account-sessions-rollback "facts.agent_sessions_after_down") remain. The
three columns are gone, and the schema and the sessions of the users are identical to their
state at version 63. `example:storage-and-encryption.migrations.service-account-sessions-rollback`
The migration then applies again, and the database accepts a Service
Account Session as before. `example:storage-and-encryption.migrations.service-account-sessions-reapply`

## Encryption at rest

### What is encrypted

The broker encrypts these values before it stores them:

- the access token and the refresh token of a **UserSession**;
- the client secret of a **ThirdpartyOAuth2Service**.

Encryption happens in the broker, not in the database. The storage backend receives ciphertext
only. A token that goes through encryption comes out as different bytes. `example:storage-and-encryption.encryption.ciphertext`

With the matching key and context, decryption returns the original token. `example:storage-and-encryption.encryption.round-trip`

When Alice connects her account, the **UserSession** that the broker stores does not hold the
tokens that the provider issued. The same holds after a refresh. The broker decrypts the stored
values to the issued tokens. `example:storage-and-encryption.encryption.session-tokens-stored`

PostgreSQL returns the token ciphertext of a stored session unchanged to a broker that connects
later, and the ciphertext still decrypts with the context of its service. `example:storage-and-encryption.encryption.session-ciphertext-postgres`

For a service with a client secret, the database column holds ciphertext, and the record that the
repository returns carries the secret in its encrypted state. `example:storage-and-encryption.encryption.client-secret-stored`

The secret stays encrypted while the broker only looks a service up. The broker decrypts it when
it reads the service for use. `example:storage-and-encryption.encryption.client-secret-round-trip`

The page "Broker credentials at a third-party service" describes credentials that live in
mounted files and are not stored at all. The page "Token issuance and refresh" describes the
broker's signing keys, which use the same encryption.

### One key per value, bound to its owner

The broker uses envelope encryption. Each encryption operation gets a new data key. The data key
encrypts the value. A key-encryption key then wraps the data key, and the wrapped data key is
stored with the ciphertext.

Because every operation uses a new data key, the same token encrypted twice for the same service
gives two different ciphertexts. Both decrypt to the same token. `example:storage-and-encryption.encryption.key-per-value`

Each ciphertext is bound to an **EncryptionContext**. For tokens and client secrets, the context
names the service that the value belongs to: `{"service_id": "…"}`. The context is not secret.
It is authenticated: decryption must present the same context.

A token that was encrypted for the context `{"service_id": "oauth2"}` does not decrypt with
`{"service_id": "invalid"}`. Decryption returns an error that
[names the context](assert:storage-and-encryption.encryption.context-mismatch "facts.error_message.contains('context')"), and it returns
no bytes. `example:storage-and-encryption.encryption.context-mismatch`

This stops an attacker who can write to the database from moving a ciphertext to another service.
A ciphertext for the service `oauth2` does not decrypt as a value of the service `github`. The
rightful service still decrypts it afterwards. `example:storage-and-encryption.encryption.cross-service`

### Where the key-encryption key comes from

The operator configures exactly one encryption backend. A configuration without one is
rejected. `example:storage-and-encryption.encryption.backend-required` A configuration with
both is rejected too. `example:storage-and-encryption.encryption.one-backend` The broker does
not start with a rejected configuration, so it never runs without a usable key.

**Production: AWS KMS.** The key-encryption key stays in AWS KMS (illustration):

```yaml
encryption:
  aws_kms:
    key_arn: ${IDENTITY_BROKER_ENCRYPTION_AWS_KMS_KEY_ARN}
    dynamodb_table_name: IdentityBrokerEncryptionBranchKeys
    branch_key_ttl: 1h
```

The broker does not call KMS for every token. Between the KMS key and the data keys sits a
**BranchKey**. A branch key is derived for one service, protected by the KMS key, and kept in a
DynamoDB table. The broker caches it for `branch_key_ttl`. The chain is: KMS key, then branch
key, then data key.

When an administrator registers a service, the broker asks for the branch key of that service
first. Only then does it encrypt the client secret and store the service. `example:storage-and-encryption.encryption.branch-key-first`
With AWS KMS, this request creates the branch key in the DynamoDB table, and the broker can then
encrypt and decrypt for the new service. `example:storage-and-encryption.encryption.kms-branch-key-create`
A second request for the same service returns the same branch key, and a ciphertext from before
it still decrypts. `example:storage-and-encryption.encryption.kms-branch-key-idempotent`

A ciphertext that the broker wrote before a rotation of the KMS key still decrypts after the
rotation. `example:storage-and-encryption.encryption.kms-key-rotation`

The context rule holds with this backend as well. A ciphertext for one service does not decrypt
with the context of another service. `example:storage-and-encryption.encryption.kms-context`

**Development and tests: a key in the configuration.** The operator supplies the key itself
(illustration):

```yaml
encryption:
  memory:
    raw_key: ${IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY}
```

The value is a base64-encoded AES-256 key: exactly 32 bytes. A 16-byte key is rejected. `example:storage-and-encryption.encryption.memory-key-length`

The key must stay the same across restarts. A broker that starts again with the same key
decrypts what the earlier process stored. `example:storage-and-encryption.encryption.restart-same-key`
A key that is lost makes every stored token and secret unreadable.

When the broker rejects a key, for example because it is empty, too short, or not base64, the
error message does not contain the key. `example:storage-and-encryption.encryption.key-not-in-errors`

### No plaintext fallback

The broker fails closed in both directions.

- On write: when encryption fails while an administrator registers a service, the call fails and
  nothing is stored. The broker does not store the plaintext secret instead. `example:storage-and-encryption.encryption.no-plaintext-fallback`
- On read: when decryption fails, the caller gets an error and no value, as the context examples
  above show.

## Not yet on this page

- The startup check for a database without applied migrations has no test, so the page states
  it without a badge. The same holds for the full startup of the broker against an unreachable
  database: the test covers the storage backend, not the process.
- The PostgreSQL test of the stored session tokens stores ciphertext that the test made itself. No test connects an account on a broker with
  PostgreSQL and then reads the token columns.
- AWS KMS: rotation of a branch key, decryption by a newly started broker after a rotation of
  the KMS key (the tested broker still has its branch key in the cache), a KMS outage at startup
  or at run time, and the IAM setup.
- The upgrade to the capability model: the canonical IDs that migration `056` generates when
  the usual form is taken or not valid, a migration that gives up because an old broker still
  holds a lock, a grant that migration `057` cannot convert, and the rollback of a database
  that has only converted data.
- The upgrade for agents that act for themselves: an old broker version on the new schema,
  and the schema version that the migration tool records when the down migration of `059`
  refuses. The tests run the refused down migration in a transaction of their own.
- The upgrade for service-account sessions: a migration `064` that does not get its lock in
  time, and an old broker version on the new schema. The tests of this migration put a Service
  Account Session into the database themselves. The pages "Service accounts" and "Third-party
  sessions" describe the sessions that a running broker makes.
- Post-quantum algorithms, the size of the connection pool, and a query that runs longer than
  the read or write timeout.
- The Helm migration Job and the migration image: see the page "Deployment".

## Sources

The behavior on this page was decided in `specs/004-persistence-layer/spec.md`,
`specs/012-aws-encryption-vault/spec.md`, and User Story 3 of
`specs/055-agent-external-id-upsert/spec.md`, User Story 2 of
`specs/20261127-140720-capability-model/spec.md`, User Story 4 of
`specs/20261211-122920-agent-grants-account-links/spec.md`, the database requirements of
`specs/20261218-123735-agent-token-exchange/spec.md`, the storage requirements of
`specs/20261208-105237-agent-icons/spec.md`, and in `adrs/004-storage-layer-architecture.md`, `adrs/20261204-150000-postgres-only-storage.md`,
`adrs/008-encryption-context-optimization.md`, `adrs/009-envelope-encryption-design.md`,
`adrs/009-separate-migration-docker-image.md`, `adrs/012-encryption-layer-separation.md`,
`adrs/039-concurrent-session-expiry-index.md`,
`adrs/047-unique-agent-external-id-reconcile.md`,
`adrs/20261127-190555-capability-model.md`,
`adrs/20261210-150016-agent-icons-image-mode.md`, and
`adrs/20261211-130600-agent-self-grants-and-service-account-links.md`, with
`adrs/20261218-132438-agent-subject-token-exchange.md` for migration `064`. The configuration contract is
`internal/ports/config.go`, described in `docs/configuration.md`.

The tests are in `tests/e2e/encryption_vault_raw_test.go`,
`tests/e2e/agent_external_id_upsert_test.go`, `tests/e2e/capability_model_upgrade_test.go`,
`tests/e2e/principal_kind_isolation_test.go`,
`tests/integration/storage/`,
`tests/integration/migrations/`, `tests/integration/infra/`,
`internal/config/encryption_test.go`, `internal/config/storage_test.go`,
`internal/adapters/encryption/aws/adapter_test.go`,
`internal/adapters/storage/postgres/`, `internal/domain/oauth2session/service_security_test.go`,
and `internal/domain/thirdparty/service_test.go`. The tests under `tests/integration/storage/infra/`,
`tests/integration/migrations/`, and `tests/integration/infra/` are compiled only with the build
tag `integration`.
