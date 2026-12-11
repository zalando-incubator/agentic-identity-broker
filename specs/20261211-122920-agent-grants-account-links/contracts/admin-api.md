# Contract: Admin API 4.2.0 — Agent Self-Grants and Service-Account Links

**Status**: Proposed; it needs maintainer approval (plan.md, approval item A1) before implementation. Implementation copies these fragments into `api/admin/openapi.yaml` before any handler code (Principles IV and X).

**Version**: `info.version` `4.1.0` → `4.2.0`. Every change is additive. The end-user API does not change.

## 1. `service_account_links` on agents

### Schema

```yaml
components:
  schemas:
    ServiceAccountLinks:
      type: object
      description: |
        The service account this agent uses at each service, chosen explicitly by an
        administrator. Keys are service UUIDs and values are service-account UUIDs of that
        service. At most one account per service. Canonical IDs are not accepted, and the
        broker never selects an account by itself. A link does not grant any capability; the
        agent's self-grant does. `Prefer: reference-id=canonical` does not change this map.
      additionalProperties:
        type: string
        format: uuid
      example:
        880e8400-e29b-41d4-a716-446655440010: 990e8400-e29b-41d4-a716-446655440020
```

Map-key UUID validation is specified in the description and enforced by request validation/tests, not by an unsupported Schema Object keyword. Keep the assembled Admin API in its existing OpenAPI 3.0.3 dialect and validate the complete document, including references and examples, after applying these fragments.

### Changes to existing schemas

| Schema | Change |
|---|---|
| `Agent` | Adds required `service_account_links` (`$ref: ServiceAccountLinks`). It is `{}` when the agent links no account. |
| `AgentCreateRequest` | Adds optional, nullable `service_account_links`. Omitted or `null` means no links. |
| `AgentUpdateRequest` (used by `PUT /api/agents/{agent-id}` and the External ID reconciliation `PUT /api/agents?external_id=`) | Adds optional, nullable `service_account_links`. It follows the full-replacement rule: omitted, `null` or `{}` clears every link. |

### Validation (create, update, reconciliation)

| Condition | Response |
|---|---|
| A key or value is not a UUID | `400 validation failed`, `service_account_links keys and values must be UUIDs` |
| The value names no account of the key's service, including an account of another service | `400 validation failed`, `service account 990e…0020 is not an account of service 880e…0010` |
| The links equal the stored links on reconciliation, with every other member unchanged | Existing unchanged-replay outcome: `200`, stored timestamps kept, no audit record |

These operation descriptions gain one sentence each:

- Agent `PUT`: "`service_account_links` follows the replacement rule: omitted or `null` clears it."
- Agent `POST` and reconciliation: "`service_account_links` sets the agent's explicit account choice per service."

## 2. Self-grant resource

### Path

```yaml
paths:
  /api/agents/{agent-id}/self-grant:
    parameters:
      - $ref: '#/components/parameters/AgentId'
    get:
      summary: Read the agent's self-grant
      description: |
        Returns the capabilities an administrator has granted the agent for its own use, exactly
        as saved, including the mandatory entries the broker added. An expired self-grant is
        still returned with its `valid_until` until it is replaced or deleted. The body can be
        sent back unchanged as a replacement while it is still valid against the current agent,
        permission-set, capability, link and ceiling definitions. Responses always use saved UUID
        references. `Prefer: reference-id=canonical` is not supported on this resource and is
        ignored; no `Preference-Applied` or preference-related `Vary` header is returned.
      operationId: getAgentSelfGrant
      tags: [Agents]
      responses:
        '200':
          description: The saved self-grant.
          headers:
            ETag:
              $ref: '#/components/headers/AgentSelfGrantETag'
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/AgentSelfGrant'
        '401':
          $ref: '#/components/responses/OperatorRequired'
        '404':
          description: The agent does not exist, or it has no self-grant.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ErrorResponse'
              examples:
                no_grant:
                  value: {error: not found, message: agent has no self-grant}
                no_agent:
                  value: {error: not found, message: agent not found}
        '500':
          $ref: '#/components/responses/InternalServerError'
    put:
      summary: Create or replace the agent's self-grant
      description: |
        Replaces the whole selection. The broker adds every permission set the agent declares as
        mandatory and every capability that is mandatory for the agent within each granted set.
        Naming those entries again has no further effect. An optional set is granted only when
        listed. Every granted set must end up with at least one capability; a set that would be
        empty must name at least one of its eligible capabilities. The broker never selects an
        optional capability by itself.

        The write is refused with `400`, and nothing changes, when:
        - a set is not declared by the agent, or a capability is not effective for the agent
          within that set (including human-consent service-requirement eligibility);
        - a set or a capability ID appears twice;
        - a granted set would hold no capability;
        - a capability that is mandatory in a granted set needs a service the agent has no
          `service_account_links` entry for;
        - a linked account has a kind that this release does not support, whether or not
          the granted capabilities need its service (the message names the service);
        - for a linked service, the scopes the granted capabilities need there are not all in
          the linked account's ceiling (literal comparison for `jwt_bearer`; all scopes needed by
          the selected capabilities are checked, even if the agent's required scopes are narrower);
        - `valid_until` is not after the time of the request.

        A capability that is optional for the agent may need an unlinked service; that service
        gets no link and the selection is still saved, even when its Agent ServiceRequirement is
        mandatory. Required links derive only from mandatory capabilities within granted sets.

        An omitted `granted_permission_sets` selects no optional set. An omitted or `null`
        `valid_until` means no expiry and clears a previous one.

        These checks report whether the selection fits the definitions at validation time;
        they do not guarantee continued validity. Later agent, link, ceiling or capability changes
        are never refused because they make a saved self-grant stale; the saved selection is not
        rewritten and stays readable.

        `If-Match` is optional. A stale value, or any value when no self-grant exists, answers
        `412` and nothing changes. Without it the last writer wins. An invalid request answers
        `400` even when `If-Match` is stale. A request that yields the saved selection and
        expiry writes nothing and answers `200` with the same ETag. Selection equality ignores
        set/capability array order: reordering unchanged declarations or set entries retains the
        original saved arrays, response bytes, timestamps and ETag after full validation. Expiry
        equality compares instants, with absence equal only to absence. Treat the ETag as opaque:
        deleting and recreating even an identical grant produces a new ETag, and conditional PUT
        and DELETE using the earlier ETag fail `412`. An unconditional replacement can also return
        `412` if contention prevents a safe write; nothing changes on that failure.

        The request body is at most 64 KiB. Unknown members are refused.
      operationId: putAgentSelfGrant
      tags: [Agents]
      parameters:
        - $ref: '#/components/parameters/AgentSelfGrantIfMatch'
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/AgentSelfGrantRequest'
            examples:
              optional_set_until_january:
                value:
                  granted_permission_sets:
                    - permission_set_id: 770e8400-e29b-41d4-a716-446655440002
                      granted_capability_ids: [660e8400-e29b-41d4-a716-446655440002]
                  valid_until: '2027-01-11T09:01:00Z'
              mandatory_only:
                value: {}
      responses:
        '200':
          description: The self-grant was replaced, or it was unchanged.
          headers:
            ETag:
              $ref: '#/components/headers/AgentSelfGrantETag'
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/AgentSelfGrant'
        '201':
          description: The self-grant was created.
          headers:
            Location:
              schema: {type: string}
              example: /api/agents/550e8400-e29b-41d4-a716-446655440000/self-grant
            ETag:
              $ref: '#/components/headers/AgentSelfGrantETag'
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/AgentSelfGrant'
        '400':
          $ref: '#/components/responses/AgentSelfGrantValidationError'
        '401':
          $ref: '#/components/responses/OperatorRequired'
        '404':
          $ref: '#/components/responses/NotFoundError'
        '412':
          $ref: '#/components/responses/AgentSelfGrantPreconditionFailed'
        '500':
          $ref: '#/components/responses/InternalServerError'
    delete:
      summary: Revoke the agent's self-grant
      description: |
        Deletes the self-grant. Account links on the agent and the service accounts are kept.
        No human grant, session, refresh token or approval changes, even when a human principal
        has the same text as the agent UUID. `If-Match` is optional, as on `PUT`.
      operationId: deleteAgentSelfGrant
      tags: [Agents]
      parameters:
        - $ref: '#/components/parameters/AgentSelfGrantIfMatch'
      responses:
        '204':
          description: The self-grant was deleted.
        '400':
          description: Malformed `If-Match`.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ErrorResponse'
        '401':
          $ref: '#/components/responses/OperatorRequired'
        '404':
          description: The agent does not exist, or it has no self-grant.
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/ErrorResponse'
        '412':
          $ref: '#/components/responses/AgentSelfGrantPreconditionFailed'
        '500':
          $ref: '#/components/responses/InternalServerError'
```

### Components

```yaml
components:
  parameters:
    AgentSelfGrantIfMatch:
      name: If-Match
      in: header
      required: false
      description: |
        The self-grant's current strong ETag. Optional. A stale value, or a value when no
        self-grant exists, answers `412`; a weak or malformed value answers `400`.
        Treat the value as opaque: copy the complete quoted ETag returned by GET or PUT without
        parsing or constructing it. Recreating the grant never reuses a validator. A previously
        issued ETag from a deleted grant is stale, not malformed.
        This parameter accepts one validator, not a list or `*`.
      schema:
        type: string
      example: '"aa0e8400-e29b-41d4-a716-446655440030:1"'
  headers:
    AgentSelfGrantETag:
      description: Opaque strong ETag. Changes with every committed change and every delete/recreate, even for an identical body. Unchanged replacements retain it. Clients must not parse or construct it.
      schema:
        type: string
      example: '"aa0e8400-e29b-41d4-a716-446655440030:1"'
  schemas:
    AgentSelfGrantEntry:
      type: object
      additionalProperties: false
      required: [permission_set_id]
      properties:
        permission_set_id:
          type: string
          description: Requests accept a UUID or canonical ID of a permission set the agent declares; responses always use the saved UUID, ignoring canonical-reference preferences.
        granted_capability_ids:
          type: array
          description: |
            UUIDs or canonical IDs of capabilities effective for the agent within this set. In a
            request, omitted or empty means only the set's mandatory capabilities. In a response
            it is the complete saved UUID list and never empty, ignoring canonical-reference preferences.
          items:
            type: string
          uniqueItems: true
    AgentSelfGrantRequest:
      type: object
      additionalProperties: false
      properties:
        granted_permission_sets:
          type: array
          items:
            $ref: '#/components/schemas/AgentSelfGrantEntry'
        valid_until:
          type: string
          format: date-time
          nullable: true
    AgentSelfGrant:
      type: object
      additionalProperties: false
      required: [granted_permission_sets]
      properties:
        granted_permission_sets:
          type: array
          description: Saved UUID entries in stored order, with capability UUIDs in stored order; never re-sorted or re-resolved against current declarations or canonical names.
          items:
            allOf:
              - $ref: '#/components/schemas/AgentSelfGrantEntry'
              - required: [granted_capability_ids]
        valid_until:
          type: string
          format: date-time
          description: Omitted when the self-grant has no expiry.
  responses:
    AgentSelfGrantValidationError:
      description: The self-grant was not written. The message names the affected permission set, capability or service.
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/ErrorResponse'
          examples:
            missing_link:
              value: {error: validation failed, message: mandatory capability requires an account link for service 880e8400-e29b-41d4-a716-446655440010}
            unsupported_account_kind:
              value: {error: validation failed, message: linked service account for service 880e8400-e29b-41d4-a716-446655440010 has an unsupported kind}
            ceiling:
              value: {error: validation failed, message: granted scopes exceed account ceiling for service 880e8400-e29b-41d4-a716-446655440010}
            empty_set:
              value: {error: validation failed, message: select at least one capability for permission set 770e8400-e29b-41d4-a716-446655440001}
            undeclared:
              value: {error: validation failed, message: permission set 770e8400-e29b-41d4-a716-446655440003 is not declared by the agent}
            not_effective:
              value: {error: validation failed, message: capability 660e8400-e29b-41d4-a716-446655440009 is not effective for the agent in permission set 770e8400-e29b-41d4-a716-446655440002}
            past_expiry:
              value: {error: validation failed, message: valid_until must be in the future}
    AgentSelfGrantPreconditionFailed:
      description: The supplied `If-Match` does not equal the current ETag (including when no self-grant exists), or contention prevented a safe unconditional replacement. Nothing changed.
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/ErrorResponse'
          example:
            error: precondition failed
            message: self-grant version does not match
```

### Strong-validator representation boundary (Proposed, A1; analysis I1)

GET and successful PUT serialize only saved UUID selections and saved expiry with the same deterministic encoding and stored array order. They do not include mutable canonical IDs, current declaration ordering or computed status. A canonical-reference preference yields the identical body and ETag, not another representation. Renaming a referenced permission set leaves both unchanged, and the UUID response still round-trips after that rename. Reordering unchanged agent declarations or set capability entries also retains the original saved arrays/bytes: after full validation and precondition checks, equal set UUID membership, per-set capability UUID membership and expiry instant is a no-op irrespective of array order. Input canonical references remain supported.

This keeps the incarnation/version ETag strong: two responses sharing it have identical representation bytes. The main alternative is representation-aware validators that incorporate every referenced-name change and retain incarnation-safe CAS; that adds dependency versioning without improving this saved-selection resource. Other admin resources keep their existing canonical-reference behavior.

## 3. Service-account deletion

`DELETE /api/services/{service-id}/service-accounts/{service-account-id}`:

- **Description**: replace "Removal is refused with `409` while an agent grant binds the account; no binding can exist before agent grants are delivered (#472)." with "Removal is refused with `409` while any agent's `service_account_links` names the account, whether or not that agent has a self-grant. Remove the link from every agent first."
- **`409` response**: the description becomes "An agent links the account". The example message becomes `service account is linked by an agent`.

## 4. Authentication and boundaries

- Every new operation is on the admin server (port 14000) only. It uses the existing pre-authenticated operator principal (`OperatorRequired` on `401`), the Host checks and the browser request protections of the admin API.
- The end-user server exposes no self-grant route. A request there for `/api/agents/{id}/self-grant` returns the end-user server's existing response for unknown routes (Scenario 1.6). No end-user grant, consent or session response ever contains an agent-kind record.
- No response contains credential material.

## 5. Mapping to the spec

| Spec | Contract |
|---|---|
| API-001, FR-001–FR-008 | § 2 |
| API-002, FR-009–FR-011 | § 1, § 3 |
| API-003 | status codes in § 2 and § 3 |
| API-004 | ETag, `If-Match`, examples, messages and absence semantics in §§ 1–3 |
| API-005 | version 4.2.0, approval item A1 |
