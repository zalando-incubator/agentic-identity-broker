# Contract: `GET /api/me/activity`

**Feature**: `20261202-084134-activity-read-path` | API-001 to API-006, FR-001 to FR-022 | Research R10, R11

This is the proposed addition to `api/enduser/openapi.yaml`. It becomes the contract when the
maintainer confirms it (API-005). The implementation changes the OpenAPI file first and then
follows it exactly. `info.version` rises from `2.3.0` to `2.4.0`.

## Operation

```yaml
/api/me/activity:
  get:
    operationId: listMyActivity
    summary: List the current user's activity
    description: |
      Returns the authenticated user's activity, newest first, one bounded page at a time.

      The user comes from the authenticated request only. The operation has no input that
      selects a user.

      Activity is offered only while the domain event ledger is enabled
      (`domain_events.enabled`) and the principal policy is owner-matchable. Otherwise every
      authenticated request returns `404` (before query validation; authentication still runs
      first). A client uses this response to learn whether activity is offered.

      **Caching**: Every response that the activity handler writes (`200`, `404`, `500`, and
      the handler's `400`) has `Cache-Control: no-store`. A response is for one user and one
      moment. Do not store it in a shared cache.

      **Compatibility**:

      - An entry can gain optional members, and `attributes` can gain members. Ignore members
        that you do not know.
      - The operation can return event identifiers that you do not know. Show a generic entry
        or skip it. Do not fail.
      - A reference can have a `type` that you do not know. Ignore that reference.
      - An entry describes the past. It does not state whether a related object still exists,
        and it has no logo and no icon. A page is enough to show a timeline. Read the current
        state of a related object from that object's own operation, and only for an entry that
        the user opens or follows.
      - `next_cursor` is opaque. Do not read or build it. Discard it when you change any
        parameter other than `limit`. A later version can bind a cursor to its filter values.
      - The operation can gain query parameters. A version rejects query parameters that it
        does not define.
      - An entry has no outcome member in this version. The event identifier gives the meaning
        of `consent.grant.revoked`.
      - `occurred_at` is an instant. The operation does not group entries and takes no time
        zone.
    tags:
      - User
    parameters:
      - name: limit
        in: query
        required: false
        description: Maximum number of entries, written in decimal digits without a sign or leading zeros. Any other value or spelling is rejected.
        schema:
          type: integer
          minimum: 1
          maximum: 100
          default: 50
      - name: cursor
        in: query
        required: false
        description: The `next_cursor` of the previous page. Omit it for the newest entries.
        schema:
          type: string
          maxLength: 64
    responses:
      "200":
        description: One page of activity
        headers:
          Cache-Control:
            description: Always `no-store`. A page is for the authenticated user only.
            schema:
              type: string
              example: no-store
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ActivityPage"
      "400":
        description: |
          The request is not valid: `limit` is not an integer from 1 to 100 written in decimal
          without a sign or leading zeros, `cursor` is not a cursor of this operation, `limit` or
          `cursor` is repeated or empty, the request has a query parameter that this operation
          does not define, or the query string cannot be decoded. The shared authentication
          middleware can also return `400` with `{"error": "<reason>"}` (no `message`) before
          the handler runs (for example for an over-long principal).
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ErrorResponse"
      "401":
        description: |
          No authenticated user. Produced by the shared authentication middleware with
          `{"error": "<reason>"}` and no `message` member (for example
          `{"error": "missing or empty principal"}` in header mode).
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ErrorResponse"
            example:
              error: missing or empty principal
      "404":
        description: Activity is not offered by this deployment. Takes precedence over query validation (`400`) on authenticated requests.
        headers:
          Cache-Control:
            description: Always `no-store`, so that the answer does not outlive a change of the deployment.
            schema:
              type: string
              example: no-store
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ErrorResponse"
      "500":
        description: The read failed. The response holds no entry.
        headers:
          Cache-Control:
            description: Always `no-store`.
            schema:
              type: string
              example: no-store
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ErrorResponse"
            example:
              error: internal server error
              message: an unexpected error occurred
      "503":
        description: |
          Authentication dependency unavailable (for example the JWT key set cannot be reached).
          Produced by the shared authentication middleware with `{"error": "<reason>"}` and no
          `message` member.
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/ErrorResponse"
```

## Schemas

```yaml
ActivityPage:
  type: object
  required:
    - data
  properties:
    data:
      type: array
      maxItems: 100
      description: Entries ordered by `occurred_at` descending, then `id` descending.
      items:
        $ref: "#/components/schemas/ActivityEntry"
    next_cursor:
      type: string
      description: Present only when older entries exist. Opaque.

ActivityEntry:
  type: object
  required:
    - id
    - event
    - occurred_at
    - attributes
  properties:
    id:
      type: string
      format: uuid
      description: Stable identifier of the entry. Canonical lowercase UUID.
    event:
      type: string
      description: |
        Event identifier. This version returns `consent.grant.revoked`. Later versions add
        identifiers.
      example: consent.grant.revoked
    occurred_at:
      type: string
      format: date-time
      description: The instant of the event in UTC.
    attributes:
      type: object
      description: |
        Members depend on `event`. A member is absent when the broker did not record it or
        could not validate it. For `consent.grant.revoked`, see `GrantRevokedActivityAttributes`.
      additionalProperties: true

GrantRevokedActivityAttributes:
  type: object
  description: Attributes of a `consent.grant.revoked` entry. Every member is optional.
  properties:
    agent_id:
      type: string
      format: uuid
      description: The agent that lost access. Canonical lowercase UUID.
    grant_id:
      type: string
      format: uuid
      description: The revoked grant. The grant no longer exists. Canonical lowercase UUID.
    granted_permission_sets:
      type: array
      description: |
        The permission sets that the grant held when it was revoked. Later versions can add
        members to an element. The `service` references name the services that lost access.
      items:
        type: object
        required:
          - permission_set_id
        properties:
          permission_set_id:
            type: string
            format: uuid
            description: Canonical lowercase UUID.
    references:
      type: array
      maxItems: 64
      description: |
        Names of related objects as they were when the event happened. A later rename or
        deletion does not change them. Select a reference by `type` and `id`. The position has
        no meaning. An ID in this entry can have no reference.
      items:
        $ref: "#/components/schemas/ActivityReference"

ActivityReference:
  type: object
  required:
    - type
    - id
    - display_name
  properties:
    type:
      type: string
      description: The kind of object. Later versions add values.
      enum:
        - agent
        - permission_set
        - service
    id:
      type: string
      format: uuid
      description: Canonical lowercase UUID.
    display_name:
      type: string
      maxLength: 255
      description: Operator-defined name. Plain text. Never render it as markup.
```

`maxLength: 255` of `display_name` counts bytes in the broker's check. The OpenAPI description
states this.

## Examples

The OpenAPI file carries these examples, with the values of the [spec journeys](../spec.md#concrete-example-journeys-mandatory):

| Example | Source |
|---|---|
| `200` with one revocation and its references | Journey 1, Step 4 |
| `200` with a full page and `next_cursor` | Journey 2, Step 1 |
| `200` with an empty list | US1.3 |
| `200` for a cursor that another user received | Journey 2, Step 4 |
| `400` for a cursor that is not valid | Journey 2, Step 3 |
| `400` for a query parameter that is not defined | Journey 1, Step 6 |
| `404` when activity is not offered | Journey 4 |

## Error bodies

Handler-emitted error bodies (`{"error", "message"}`):

| Status | `error` | `message` | When |
|---|---|---|---|
| `400` | `bad request` | `limit must be between 1 and 100` | `limit` is not an integer from 1 to 100 in decimal without a sign or leading zeros, is empty, or is repeated |
| `400` | `bad request` | `cursor is not valid` | `cursor` cannot be read, is empty, or is repeated |
| `400` | `bad request` | `query parameter is not supported` | The request has a query parameter other than `limit` and `cursor`, or the query string cannot be decoded |
| `404` | `not found` | `activity is not available` | Activity is not offered (precedes query validation on authenticated requests) |
| `500` | `internal server error` | `an unexpected error occurred` | The read failed |

A direct call of the handler without a principal in the request context gives `401` with
`unauthorized` and `authentication required`, as the other end-user handlers do. The shared
authentication middleware answers first on the route, so a client never gets this body.

Shared authentication middleware error bodies (`RequirePrincipalMiddleware`, `{"error": "<reason>"}`, no `message` member; unchanged by API-003):

| Status | `error` | `message` | When |
|---|---|---|---|
| `401` | `<reason>` (e.g. `missing or empty principal`) | _(absent)_ | No authenticated user or invalid credentials |
| `400` | `<reason>` | _(absent)_ | Principal exceeds authentication middleware bounds |
| `503` | `<reason>` | _(absent)_ | Authentication dependency (JWT key set) unavailable |

A message does not repeat a value of the request. The message for a parameter that the operation
does not define, or for a query string that cannot be decoded, does not name that parameter or
quote the raw query (FR-021).

## Points for the maintainer's confirmation

1. `granted_permission_sets` has the form of the stored audit record: a list of objects. The
   consent operations use the same name for a map keyed by permission set ID. The entry keeps the
   stored form (research R11).
2. Each element of `granted_permission_sets` has `permission_set_id` only. The stored
   `granted_capability_ids` are not returned, because the end-user API shows no capability to a
   user. The stored `included_service_ids` of occurrences from before the capability model are
   not returned. The `service` references name the services (FR-011, research R5).
3. `attributes` is an open object in the schema, and the per-event schema documents its members.
   A `oneOf` with a discriminator on `event` is stricter but makes every new event a schema
   change for generated clients.
4. The operation is tagged `User`, beside `GET /api/me`.
5. A repeated or an empty `limit` or `cursor` gets the message of that parameter, not
   `query parameter is not supported` (FR-021, research R10).
6. Availability (`404`) precedes query validation (`400`) on authenticated requests; undecodable
   query strings get `400` with `query parameter is not supported`; and the shared authentication
   middleware responses (`401`, `400`, `503`, `{"error": "<reason>"}` with no `message`) are
   documented inline rather than through the unused `Unauthorized` example.
