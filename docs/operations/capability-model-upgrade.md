---
title: Capability-model upgrade
description: Prepare grants, choose a rollout that avoids mixed-version errors, retry a migration that gives up on a lock, and roll back the capability-model migrations.
---

# Upgrade to the capability model

The capability-model release moves the Admin API to `4.0.0` and converts permission sets into
capability groups (see
[Migrate administrative consumers to Admin API 4.0.0](../guides/manage-agents-and-services.md#migrate-administrative-consumers-to-admin-api-400)).
Migrations `055` to `057` run in the Helm pre-upgrade Job:

- `055` adds the capability catalogue tables.
- `056` creates one capability group per permission set and one capability per former service
  scope, moves every permission set onto those capabilities, and drops
  `permission_set_service_scopes`.
- `057` rewrites every grant from included services to the capabilities those services
  grant.

Existing grants keep exactly the access they had: token exchange issues the same scopes as
before. Some users must consent again before their next authorization (step 1.4).
[ADR `20261127-190555-capability-model`](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/adrs/20261127-190555-capability-model.md)
records the decision.

## 1. Prepare

1. Back up the database and record the deployed broker and migration image versions.
2. Find grants that include a service their permission set no longer defines. Migration `056`
   stops and changes nothing while one exists. Run this read-only query against the broker
   database:

   ```sql
   SELECT ug.id AS grant_id, ug.agent_id,
          entry ->> 'permission_set_id' AS permission_set_id,
          included.service_id
   FROM user_grants ug
   CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
   CROSS JOIN LATERAL jsonb_array_elements_text(
       coalesce(entry -> 'included_service_ids', '[]'::jsonb)) AS included(service_id)
   WHERE NOT EXISTS (
       SELECT 1 FROM permission_set_service_scopes psss
       WHERE psss.permission_set_id = (entry ->> 'permission_set_id')::uuid
         AND psss.service_id = included.service_id::uuid);
   ```

3. Revoke every grant the query returns. Its user can consent again after the upgrade.
4. Find the users who must consent again. The previous version issues an authorization code for
   a grant that lacks a service its permission set marks mandatory. After the upgrade, the
   broker sends such a user to the consent page at their next authorization, and refuses local
   impersonation for them, until they consent to the missing service. Token exchange keeps
   working with the capabilities the grant holds. This applies only when the agent's service
   requirements allow that service, or the agent has none. Run this read-only query against the
   broker database to list them:

   ```sql
   SELECT ug.id AS grant_id, ug.agent_id,
          entry ->> 'permission_set_id' AS permission_set_id,
          psss.service_id AS missing_service_id
   FROM user_grants ug
   JOIN agents a ON a.id = ug.agent_id
   CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
   JOIN permission_set_service_scopes psss
     ON psss.permission_set_id = (entry ->> 'permission_set_id')::uuid
    AND psss.requirement_type = 'mandatory'
   WHERE (ug.valid_until IS NULL OR ug.valid_until > now())
     AND a.permission_sets @> jsonb_build_array(
           jsonb_build_object('permission_set_id', entry ->> 'permission_set_id'))
     AND NOT coalesce(entry -> 'included_service_ids', '[]'::jsonb) ? psss.service_id::text
     AND (coalesce(CASE WHEN jsonb_typeof(a.service_requirements) = 'array'
                        THEN jsonb_array_length(a.service_requirements) END, 0) = 0
          OR a.service_requirements @> jsonb_build_array(
               jsonb_build_object('service_id', psss.service_id::text)));
   ```

   Tell the owners of agents that authorize without a user present, such as local
   impersonation callers, that these users must consent again. To avoid it, make the service
   optional in the permission set before the upgrade.
5. Choose how to roll out. The migrations replace the permission-set and grant data that broker
   pods of the previous version read. Until the rollout replaces every old pod, old pods fail
   closed with a server error on requests that read permission sets or grants: permission-set
   calls, consent, authorization, and token exchange. Either upgrade in a low-traffic window, or scale the broker
   to zero replicas before the upgrade and back up after the migration Job completes.

## 2. Apply

Run the upgrade as usual (`helm upgrade`). The migration Job applies the migrations before any
new broker pod starts.

Migration `055` creates tables that reference `thirdparty_oauth2_services`, so it waits for
running writes to services without a time limit. Migrations `056` and `057` wait at most five
seconds for a lock that an old pod's request holds. If one gives up, it reports a lock timeout and
the Job fails. Scaling the broker to zero avoids these waits.

A migration that stops for another reason names the cause in the Job log. The guards of `056` and
`057` report the number of grants to revoke and never name a principal; revoke them as in step
1.2.

### Recover from a failed migration

A failed capability-model migration changes nothing, but `schema_migrations` still marks its
version as dirty, so the next upgrade fails with `Dirty database version`. Once the cause is gone,
for example when the old pod's request has finished or the grants are revoked:

1. Check that `SELECT version, dirty FROM schema_migrations;` returns the version that failed,
   marked dirty.
2. Check that the migration changed nothing. For `056`, this query returns `true`:

   ```sql
   SELECT to_regclass('permission_set_service_scopes') IS NOT NULL;
   ```

   For `057`, this query returns `true`:

   ```sql
   SELECT to_regclass('user_grant_included_services') IS NULL;
   ```

3. Force the previous version with the migration image, `migrate ... force 55` when `056` failed
   or `migrate ... force 56` when `057` failed, and run the upgrade again. `force` changes only
   the recorded version and applies no SQL.

If a check fails, do not force a version. The database is not in the state a failed migration
leaves it in; review the schema, or roll back by restoring the backup from step 1.1.

### Upgrade ExtProc after the broker

Upgrade ExtProc only after every broker pod runs the new version. In grant-context mode, the
broker's AuthZEN permit now carries the required member `granted_capabilities`. An ExtProc of
the previous version ignores it and keeps working. A new ExtProc rejects every permit without
it and returns `503`, so it fails closed while it talks to a broker of the previous version.
Deploy capability-based OPA policies, such as the sample tool map, together with the new
ExtProc.

## 3. Verify

1. The migration Job completed, and `schema_migrations` shows the new version as not dirty:

   ```sql
   SELECT version, dirty FROM schema_migrations;
   ```

2. Every permission set has a capability group of the same name, and every set lists capability
   entries:

   ```sql
   SELECT COUNT(*) FROM permission_sets ps
   WHERE NOT EXISTS (SELECT 1 FROM permission_set_capabilities psc WHERE psc.permission_set_id = ps.id);
   ```

   The query returns `0`.
3. `GET /api/capability-groups` lists the generated groups, and `GET /api/permission-sets` returns
   `capabilities` for each set.

## 4. Roll back

Roll back with the migration image to version `053`, for example `migrate ... goto 53`. Scale the
broker to zero first, and start a broker of the previous version only after the Job completes.

Rolling back restores `permission_set_service_scopes` with each set's services, scopes and
requirement types, and rewrites every grant back to its included services in the original
order. It deletes the capability groups and capabilities, including their names,
descriptions, `read_only` flags and canonical IDs; none of these affects what a grant allows.
Running the upgrade again generates canonical IDs from the set and service canonical IDs, with
new UUIDs. A capability created after the upgrade does not keep its canonical ID: for
example, a capability `calendar-read` in set `assistant` for service `google` comes back as
`assistant-google`. Before you roll back, record the canonical IDs that OPA policies and other
consumers reference, and update those references after you upgrade again.

The down migrations refuse, and change nothing, when a grant no longer fits the previous model:
it holds a capability its permission set no longer includes, or rolling back would grant it a
capability the user did not consent to. Revoke those grants first. They also refuse when the
capability data no longer fits the previous model: a capability that needs more or fewer than one
service, a capability that is in no permission set or in several, a permission set with two
capabilities for the same service or with none, or an agent entry that lists capabilities. Undo
those changes through the Admin API first. The error states which condition applies and how many
records it affects.

A refused down migration leaves `schema_migrations` at the version below it, marked dirty. After
you undo the changes, check that the migration changed nothing, force its own version, and roll
back again:

- `057` refused (version `56`, dirty): this query returns `true`; then run `migrate ... force 57`.

  ```sql
  SELECT to_regclass('user_grant_included_services') IS NOT NULL;
  ```

- `056` refused (version `55`, dirty): this query returns `true`; then run `migrate ... force 56`.

  ```sql
  SELECT to_regclass('permission_set_capabilities') IS NOT NULL;
  ```
