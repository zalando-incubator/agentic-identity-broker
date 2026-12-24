---
title: "Consent and delegation"
description: Living specification of how a user lets an agent act for her, sees what she allowed, and takes it back. Every example on this page is checked against tests.
---

# Consent and delegation

An agent can act for a user only after the user said yes. This page describes how Alice gives
that consent, what the broker records, how she reviews it later, and how she takes it back.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

Alice (`alice@example.com`) wants the agent *Research Assistant* to read her repositories on the
provider *GitHub*. An administrator has registered the agent and has given it the permission set
`github-read` as mandatory and a calendar permission set as optional.

Alice reaches the broker through the company's sign-in proxy. The proxy tells the broker who she
is, and the broker calls that identity the **Principal**. A **UserGrant** is the record of what a
principal allowed one agent to do. A **UserSession** is Alice's connection to one provider, with
its stored tokens.

The exchanges and screenshots on this page come from test scenarios, so they keep the names of
the test data. Alice appears as
[`user@example.com`](assert:consent-and-delegation.authorize.sends-to-consent "request.headers['x-remote-user']"). The agent and the permission sets carry
fixture names such as "Consent Screen Test Agent", "Mandatory PS", and "Code Access".

## An authorization request leads to the consent screen

The agent starts an OAuth2 authorization request. Alice has no grant for this agent yet, so the
broker does not continue the flow. It sends her browser to the consent screen for the agent: `example:consent-and-delegation.authorize.sends-to-consent`

```http example="consent-and-delegation.authorize.sends-to-consent"
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb&response_type=code&state=state123 HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: http://localhost:8000/agents/550e8400-e29b-41d4-a716-446655440000?session_token=…

<a href="…">Found</a>.
```

The consent URL names the agent and carries one parameter,
[`session_token`](assert:consent-and-delegation.authorize.sends-to-consent "response.headers.location.split('?')[1].startsWith('session_token=') && response.headers.location.split('&').size() == 1"). It
[does not repeat the agent's `redirect_uri`](assert:consent-and-delegation.authorize.sends-to-consent "!response.headers.location.contains('redirect_uri')") or any other part of the request. The token is sealed: the browser
can pass it on but cannot read or change it. Inside are the **AuthorizationSessionClaims**: the
agent, the principal, the original request URL, and an expiry ten minutes after issue. `example:consent-and-delegation.session-token.claims`

The reason is trust in what the screen shows. If the request details travelled as plain URL
parameters, an attacker could build a consent link with a false name or a false return address.
With a sealed token, everything the screen shows about the request comes from the broker itself.

### The token works for one user, one agent, and ten minutes

The token is bound to Alice. Another user who gets hold of her consent link cannot open the
request with it: `example:consent-and-delegation.session-token.other-user`

```http example="consent-and-delegation.session-token.other-user"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000?session_token=… HTTP/1.1
X-Remote-User: another-user@example.com

HTTP/1.1 400 Bad Request

{
  "error": "bad request",
  "message": "invalid authorization session"
}
```

The other user cannot approve with it either. The broker refuses that attempt with
[`403`](assert:consent-and-delegation.session-token.other-user-save "response.status") Forbidden. `example:consent-and-delegation.session-token.other-user-save`

The token is also bound to the agent. A token that was issued for one agent is refused on the
consent screen of another, with the message
[`authorization session does not match requested agent`](assert:consent-and-delegation.session-token.other-agent "response.body.message"). `example:consent-and-delegation.session-token.other-agent`

If Alice leaves the consent screen open for more than ten minutes and then approves, the broker
stores nothing and answers
[`400`](assert:consent-and-delegation.session-token.expired "response.status") Bad Request with the error
[`session_expired`](assert:consent-and-delegation.session-token.expired "response.body.error"). She has to start
the request again from the agent. `example:consent-and-delegation.session-token.expired`

## What the consent screen shows

The screen asks the broker what the agent wants. The answer lists the agent, its permission
sets in the order the administrator declared them, and the providers they need: `example:consent-and-delegation.consent-screen.permission-sets`

```http example="consent-and-delegation.consent-screen.permission-sets"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "agent": {
      "agentId": "550e8400-e29b-41d4-a716-446655440000",
      "display_name": "Consent Screen Test Agent",
      "description": "Agent for consent screen tests",
      "…": "…"
    },
    "permission_sets": [
      {
        "permission_set": {
          "id": "770e8400-e29b-41d4-a716-446655440001",
          "name": "Mandatory PS",
          "description": "Required permissions",
          "service_scopes": [
            {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "optional"}
          ]
        },
        "requirement_type": "mandatory"
      },
      {
        "permission_set": {
          "id": "770e8400-e29b-41d4-a716-446655440002",
          "name": "Optional PS",
          "description": "Optional permissions",
          "service_scopes": [
            {"service_id": "880e8400-e29b-41d4-a716-446655440011", "requirement_type": "optional"}
          ]
        },
        "requirement_type": "optional"
      }
    ],
    "active_session_service_ids": [],
    "service_requirements": [
      {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "mandatory"},
      {"service_id": "880e8400-e29b-41d4-a716-446655440011", "requirement_type": "optional"}
    ],
    "…": "…"
  }
}
```

A permission set reaches Alice as a name and a description, not as a list of OAuth2 scopes.
`service_requirements` says which provider connections the agent needs and which of them are
mandatory. `active_session_service_ids` is
[empty](assert:consent-and-delegation.consent-screen.permission-sets "response.body.data.active_session_service_ids.size() == 0") here because Alice has connected no provider
yet. After she connects GitHub, the GitHub service ID
[appears in that list](assert:consent-and-delegation.consent-screen.connected-providers "response.body.data.active_session_service_ids.size() == 1 where request.path.startsWith('/api/consent/agents/')"). `example:consent-and-delegation.consent-screen.connected-providers`

The screen turns this answer into four parts: the agent, the end date, the permission sets, and
the accounts to connect.

![Consent screen for an agent with one required and one optional permission set. GitHub is not connected, and the Approve and Delegate button is disabled.](../../tests/e2e/screenshots/consent_permission_sets_approve_button_disabled.png)

A mandatory permission set has the badge "Required" and no switch. Alice cannot approve the
agent without it. `example:consent-and-delegation.screen.mandatory-locked` An optional
permission set has a switch that starts in the off position. When Alice turns it on, its
providers join the list of accounts to connect. When she turns it off, they leave the list
again. `example:consent-and-delegation.screen.optional-adds-providers`

![The same screen after Alice turned on the optional permission set. Google and Microsoft now appear under Connect Your Accounts.](../../tests/e2e/screenshots/consent_permission_sets_after_optional_toggle_on.png)

A permission set can cover more than one provider. A provider that the agent always needs is
marked "required". A provider that is optional for the agent has its own switch inside the card,
so Alice can keep the permission set and leave that provider out. `example:consent-and-delegation.screen.provider-switch`
A capability of a permission set can also be mandatory. The provider that it needs is then
marked "required" and has no switch once Alice turned the permission set on. `example:consent-and-delegation.screen.provider-locked-by-set`

![A required permission set with two providers. GitHub is marked required, and Slack has its own switch.](../../tests/e2e/screenshots/consent_permission_sets_mixed_sr_per_service_toggles.png)

Under "End Date", Alice can leave the grant open-ended or pick a date in the future. `example:consent-and-delegation.screen.end-date`

### Approve waits for the provider connections

A grant is of no use while the agent cannot reach a provider that Alice included. The button
"Approve & Delegate" therefore stays disabled while a required provider is not connected. `example:consent-and-delegation.screen.approve-disabled`
Each missing provider has a "Login" button. Connecting a provider account is described on the
page "Third-party sessions".

A provider that Alice has already connected is not listed for another login. `example:consent-and-delegation.screen.existing-grant`
Once every provider that her selection needs is connected, she can approve. `example:consent-and-delegation.screen.approve`

### An agent that identifies itself with a metadata document

Some agents are not known by a UUID. They present a URL that points to a client metadata
document. For such a request the sealed token also carries what the broker verified about the
client, and the consent answer returns it as
[`cimd_metadata`](assert:consent-and-delegation.consent-screen.cimd-client "'cimd_metadata' in response.body.data"): `example:consent-and-delegation.consent-screen.cimd-client`

```http example="consent-and-delegation.consent-screen.cimd-client"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000?session_token=… HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "cimd_metadata": {
      "client_id_url": "https://agent.example.com/client",
      "redirect_uri": "https://agent.example.com/callback",
      "verified_domain": "agent.example.com",
      "requested_scopes": ["repo"]
    },
    "…": "…"
  }
}
```

The screen shows the domain of that URL as "Verified domain", so that Alice can see who is
asking. `example:consent-and-delegation.screen.cimd-domain-badge` When the request would
return to an address on her own computer, the screen adds a warning that asks her to make sure
she started the request herself. `example:consent-and-delegation.screen.cimd-localhost-warning`

![Consent screen for a metadata-document client, with the verified domain, the warning about a redirect to the local machine, and the collapsed Advanced Details.](../../tests/e2e/screenshots/cimd_cs003_localhost_warning.png)

Under the domain, one sentence names the agent and says what it wants to access. `example:consent-and-delegation.screen.cimd-summary`
"Advanced Details" is collapsed at first. When Alice opens it, she sees the client ID URL, the
redirect URI, and the requested scopes. `example:consent-and-delegation.screen.cimd-advanced-details`

![The same kind of request with Advanced Details open: client ID, redirect URI, and requested scopes.](../../tests/e2e/screenshots/cimd_cs004_advanced_details_expanded.png)

## What a grant records

Alice has connected GitHub and Google, kept the mandatory permission set, and turned on the
optional one. She approves. The screen sends her choice: each chosen permission set, and under
it the providers she included. `example:consent-and-delegation.grant.record`

```http example="consent-and-delegation.grant.record"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: user@example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"],
    "770e8400-e29b-41d4-a716-446655440002": ["880e8400-e29b-41d4-a716-446655440011"]
  }
}

HTTP/1.1 201 Created

{
  "data": {
    "id": "990e8400-e29b-41d4-a716-446655440020",
    "principal": "user@example.com",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"],
      "770e8400-e29b-41d4-a716-446655440002": ["880e8400-e29b-41d4-a716-446655440011"]
    },
    "created_at": "2026-10-30T09:00:00Z",
    "updated_at": "2026-10-30T09:00:00Z"
  }
}
```

The UserGrant holds the principal, the agent, and the chosen permission sets. For each set the
broker stores the capabilities whose providers Alice included; the API shows them as providers.
"From included providers to stored capabilities" below gives the rule. It holds no tokens. The grant has
[no `valid_until` member](assert:consent-and-delegation.grant.record "!('valid_until' in response.body.data)") here, because Alice set no
end date. When she sets one, the request carries it as `valid_until`, and so does the grant in
the answer. `example:consent-and-delegation.grant.end-date` An end date in the past is refused with
[`400`](assert:consent-and-delegation.grant.end-date-in-past "facts.status") Bad Request and the message
[`valid_until must be in the future`](assert:consent-and-delegation.grant.end-date-in-past "facts.message"). `example:consent-and-delegation.grant.end-date-in-past`

There is one UserGrant for each pair of user and agent. When Alice approves the same agent
again with only the mandatory permission set, the broker answers with the same grant `id`, and
the new choice replaces the old one. `example:consent-and-delegation.grant.one-per-user-and-agent`

The broker checks the choice on its side too. A request that leaves out the mandatory
permission sets is refused, whatever the screen allowed: `example:consent-and-delegation.grant.mandatory-required`

```http example="consent-and-delegation.grant.mandatory-required"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: user@example.com
Content-Type: application/json

{
  "granted_permission_sets": {}
}

HTTP/1.1 400 Bad Request

{
  "error": "missing mandatory permission set",
  "message": "missing mandatory permission set: at least one permission set must be granted for agents that use permission sets"
}
```

The broker checks the provider connections too. A choice that includes a provider without an
active UserSession fails the check, and the error names that provider. `example:consent-and-delegation.grant.unconnected-provider`
The answer is
[`400`](assert:consent-and-delegation.grant.unconnected-provider-refused "facts.status") Bad Request with the error
[`unconnected services`](assert:consent-and-delegation.grant.unconnected-provider-refused "facts.error"). `example:consent-and-delegation.grant.unconnected-provider-refused`

### From included providers to stored capabilities

Alice chooses permission sets and providers. The administrator built each permission set from
capabilities, and a capability names the providers that it needs; see the page "Permission
sets". The consent API does not show capabilities to Alice. The broker works them out from her
choice.

The examples in this section and the related one under "When consent is asked again" come from
other scenarios. There Alice is `alice@example.com`, the agent is "Workspace Assistant", and
the providers are "Google" and "Slack". Alice has connected both.

The permission set "Google Calendar" has two capabilities, "View events" and "Create and edit
events". Both need only Google. For the Workspace Assistant, the administrator made "View events"
mandatory and "Create and edit events" optional. The agent's own requirement for Google is
optional. The consent answer still shows Google as
[`mandatory`](assert:consent-and-delegation.capabilities.required-provider "response.body.data.permission_sets[0].permission_set.service_scopes[0].requirement_type where request.method == 'GET'") inside the permission set, because a capability that is mandatory for the
agent needs it: `example:consent-and-delegation.capabilities.required-provider`

```http example="consent-and-delegation.capabilities.required-provider"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
X-Remote-User: alice@example.com

HTTP/1.1 200 OK

{
  "data": {
    "permission_sets": [
      {
        "permission_set": {
          "id": "770e8400-e29b-41d4-a716-446655440001",
          "name": "Google Calendar",
          "description": "Work with your calendar",
          "service_scopes": [
            {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "mandatory"}
          ]
        },
        "requirement_type": "mandatory"
      }
    ],
    "service_requirements": [
      {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "optional"}
    ],
    "…": "…"
  }
}
```

Alice approves with Google included:

```http example="consent-and-delegation.capabilities.required-provider"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: alice@example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
  }
}

HTTP/1.1 201 Created

{
  "data": {
    "id": "990e8400-e29b-41d4-a716-446655440020",
    "principal": "alice@example.com",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
    },
    "created_at": "2026-10-30T09:00:00Z",
    "updated_at": "2026-10-30T09:00:00Z"
  }
}
```

The broker stores every capability of the set whose providers are all included. Here the grant
holds both capabilities. Alice cannot include Google for "View events" and leave out "Create and
edit events": the optional capability is granted together with the provider that the mandatory
one needs. `example:consent-and-delegation.capabilities.required-provider`

A provider that Alice includes must give the agent at least one capability. In the next example,
the optional permission set "Team chat" has one capability, "Post to channel", which needs
Google and Slack. Alice includes only Slack. Slack alone completes no capability, so the broker
answers
[`400`](assert:consent-and-delegation.capabilities.provider-without-capability "response.status where !last && request.path.endsWith('/grants')") Bad Request and stores no grant: `example:consent-and-delegation.capabilities.provider-without-capability`

```http example="consent-and-delegation.capabilities.provider-without-capability"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: alice@example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440011"]
  }
}

HTTP/1.1 400 Bad Request

{
  "error": "invalid service inclusion",
  "message": "invalid service inclusion: permission set 770e8400-e29b-41d4-a716-446655440001: an included service yields no capability"
}
```

When she includes Google and Slack, the answer is
[`201`](assert:consent-and-delegation.capabilities.provider-without-capability "response.status where last") Created, and the grant holds "Post to channel". `example:consent-and-delegation.capabilities.provider-without-capability`

## Back to the agent

Alice came from an authorization request, so the screen sends the `session_token` along when
she approves. The broker stores the grant, opens the token, and returns the original request
URL as
[`redirect_url`](assert:consent-and-delegation.grant.return-to-agent "response.body.redirect_url.startsWith('/oauth2/authorize?client_id=') where request.path.endsWith('/grants')"). It adds the same `session_token` to that URL as the
[last parameter](assert:consent-and-delegation.grant.return-to-agent "response.body.redirect_url.split('&session_token=').size() == 2 && !response.body.redirect_url.split('&session_token=')[1].contains('&') && response.body.redirect_url.endsWith(request.query.session_token) where request.path.endsWith('/grants')"): `example:consent-and-delegation.grant.return-to-agent`

```http example="consent-and-delegation.grant.return-to-agent"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants?session_token=… HTTP/1.1
X-Remote-User: user@example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
  }
}

HTTP/1.1 201 Created

{
  "data": {
    "id": "990e8400-e29b-41d4-a716-446655440020",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "…": "…"
  },
  "redirect_url": "/oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb&response_type=code&state=originalstate456&code_challenge=…&code_challenge_method=S256&session_token=…"
}
```

The URL is the agent's request as it first arrived, with its
[`state`](assert:consent-and-delegation.grant.return-to-agent "response.body.redirect_url.contains('&state=originalstate456&') where request.path.endsWith('/grants')") and its PKCE challenge,
followed by the token. The browser follows it unchanged. The token lets the broker check the
returning request on its own: it must still be the request that the broker sealed, for the same
user and the same agent, within the same ten minutes. The check at the time of approval is not
enough, because the request could change between the approval and the return. A returning request
with a changed token, or with the token twice, goes back to the agent with the error
[`access_denied`](assert:consent-and-delegation.one-more-service.altered-return "response.headers.location.split('error=')[1].split('&')[0] where request.path == '/oauth2/authorize' && response.headers.location.contains('error=')") and
[without a code](assert:consent-and-delegation.one-more-service.altered-return "!response.headers.location.contains('code=') where request.path == '/oauth2/authorize' && response.headers.location.contains('error=')"). The unchanged URL still works afterwards. `example:consent-and-delegation.one-more-service.altered-return`

This time the grant exists, so the broker completes the request. In this example the broker is
its own authorization server and returns Alice to the agent with a code. The broker
[keeps the token to itself](assert:consent-and-delegation.grant.return-to-agent "!response.headers.location.contains('session_token') where last"); the agent's callback receives only the code and the
[`state`](assert:consent-and-delegation.grant.return-to-agent "response.headers.location.contains('state=originalstate456') where last"):

```http example="consent-and-delegation.grant.return-to-agent"
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb&response_type=code&state=originalstate456&code_challenge=…&code_challenge_method=S256&session_token=… HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: https://client.example.com/cb?code=…&state=originalstate456

<a href="…">Found</a>.
```

Alice can also open the consent screen on her own, without any request from the agent. Then
there is no token and nowhere to return to, and the answer has
[no `redirect_url`](assert:consent-and-delegation.grant.without-authorization-request "!('redirect_url' in response.body) where request.path.endsWith('/grants')"). `example:consent-and-delegation.grant.without-authorization-request`
Only a missing `session_token` has this meaning. An empty one, or two of them, is refused on the
consent screen and at approval with
[`400`](assert:consent-and-delegation.one-more-service.journey "response.status where request.path.startsWith('/api/consent/') && (request.target.endsWith('session_token=') || request.target.split('session_token=').size() == 3)") Bad Request and the error
[`invalid_token`](assert:consent-and-delegation.one-more-service.journey "response.body.error where request.path.startsWith('/api/consent/') && (request.target.endsWith('session_token=') || request.target.split('session_token=').size() == 3)"). `example:consent-and-delegation.one-more-service.journey`

## Seeing what she allowed

The page "My Agent Delegations" lists the agents that hold a grant from Alice. Each card shows
the agent and a "Revoke" action. `example:consent-and-delegation.screen.overview`

The list has one entry for each agent, in the order of the agent names. A grant that has passed
its end date is not in it, and neither are the grants of other users. `example:consent-and-delegation.delegations.list`
The screen reads the list with `GET /api/consent/agents`. Each entry has the agent's name and,
where Alice set one, the end date. `example:consent-and-delegation.delegations.api`

![Overview with one delegated agent. The card shows the agent name, "1 service", and a Revoke button.](../../tests/e2e/screenshots/revoke_action_overview_page.png)

A card opens the same screen that Alice used for consent. Because a grant exists, the screen now
offers "Save" for changes and "Revoke All Access". `example:consent-and-delegation.screen.existing-grant`
For an agent without a grant, the screen has no revoke button. `example:consent-and-delegation.screen.no-grant-no-revoke`

![Agent screen with an existing grant: the Revoke All Access button on the left and the Save button on the right.](../../tests/e2e/screenshots/consent_permission_sets_save_button_enabled.png)

## Taking it back

Alice decides that the Research Assistant should no longer act for her. Both revoke actions
first ask for confirmation. The dialog names the agent and says that her connected providers
remain active. `example:consent-and-delegation.screen.revoke-dialog` If she cancels, nothing
changes. `example:consent-and-delegation.screen.revoke-cancel`

![Confirmation dialog. It says that all permissions for the agent will be removed and that connected services remain active.](../../tests/e2e/screenshots/revoke_dialog_content.png)

Revoking deletes the UserGrant. It is not kept in a "revoked" state. Afterwards Alice has
[no grant](assert:consent-and-delegation.revoke.grant-deleted "response.body.data == null where request.method == 'GET'") for the agent: `example:consent-and-delegation.revoke.grant-deleted`

```http example="consent-and-delegation.revoke.grant-deleted"
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 204 No Content
```

```http example="consent-and-delegation.revoke.grant-deleted"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": null
}
```

The effect is immediate. A token exchange that the agent made for Alice a moment before the
revocation
[succeeded](assert:consent-and-delegation.revoke.token-exchange-refused "response.status == 200 where request.path == '/oauth2/token' && !last"). The same exchange right after it is refused with
[`403`](assert:consent-and-delegation.revoke.token-exchange-refused "response.status where last") Forbidden. `example:consent-and-delegation.revoke.token-exchange-refused`

Alice can revoke only her own grant. When another user sends the same request for the same
agent, the broker answers
[`404`](assert:consent-and-delegation.revoke.other-user "response.status") Not Found, as if no grant existed. The answer does not reveal
that Alice has one. `example:consent-and-delegation.revoke.other-user`

## When consent is asked again

A grant that no longer covers the agent's request sends Alice back to the consent screen at the
next authorization request.

- **The grant has passed its end date.** The broker treats it as if it did not exist. `example:consent-and-delegation.reconsent.expired-grant`
- **The grant was revoked.** It is deleted, so the next request is like the first one on this
  page.
- **A provider that the grant includes is no longer connected.** The broker asks again even if
  that provider belongs to an optional permission set, because Alice included it. `example:consent-and-delegation.reconsent.missing-provider-session`
  She can reconnect the provider, or she can save the grant without it. After that, the request
  goes through. `example:consent-and-delegation.reconsent.deselect-provider`
- **An administrator made a capability mandatory.** Alice included only Google for the
  mandatory permission set "Team tools", so her grant holds "View events" and not "Post to
  channel", which needs Slack. Both were optional. Then the administrator changes the permission
  set and makes "Post to channel" mandatory. The next authorization request no longer continues.
  It goes to the
  [consent screen of the agent](assert:consent-and-delegation.reconsent.capability-made-mandatory "response.headers.location.split('?')[0].endsWith('/agents/' + request.query.client_id) where request.path == '/oauth2/authorize' && response.headers.location.contains('session_token=')"), and the consent answer shows Slack as
  [`mandatory`](assert:consent-and-delegation.reconsent.capability-made-mandatory "response.body.data.permission_sets[0].permission_set.service_scopes[1].requirement_type where request.method == 'GET' && request.path.startsWith('/api/consent/agents/')"). The grant itself is not changed. Until Alice consents again, a token exchange
  for Google still succeeds with
  [`200`](assert:consent-and-delegation.reconsent.capability-made-mandatory "response.status where request.path == '/oauth2/token'") OK, with what the grant holds. When she approves with Slack included, the grant holds
  both capabilities. `example:consent-and-delegation.reconsent.capability-made-mandatory`
- **The request asks for a provider that the grant does not include, or that is not usable.**
  The next section describes this case.

## Asking for one more service

Alice's grant can be valid while the agent still cannot use one provider: she never included
it, or her connection to it is gone. The agent learns this from a failed token exchange. The
answer names the provider by its **Virtual Service Scope**, an address of the form
`<public URL>/sessions/<service identifier>`; see the page "Token exchange". In the examples,
the agent is "Data Analysis Assistant" and the provider is "GitHub Production", with the scope
[`http://localhost:8000/sessions/github`](assert:consent-and-delegation.one-more-service.focused-consent "request.query.scope.split(' ')[2] where request.path == '/oauth2/authorize'").

A refresh happens without Alice, and only Alice can include a provider. A refresh that adds
the scope is therefore refused with
[`invalid_scope`](assert:consent-and-delegation.one-more-service.refresh-cannot-add "response.body.error where request.body.grant_type == 'refresh_token' && response.status == 400"), and
[the refresh token stays valid](assert:consent-and-delegation.one-more-service.refresh-cannot-add "response.status == 200 where request.body.grant_type == 'refresh_token' && !('scope' in request.body)"). `example:consent-and-delegation.one-more-service.refresh-cannot-add`
The agent sends a new authorization request with the scope added. If the grant includes GitHub
and the connection is usable, the broker returns a code at once. `example:consent-and-delegation.one-more-service.already-usable`
Otherwise Alice comes to the consent screen, and the consent answer says what the agent asked for: `example:consent-and-delegation.one-more-service.focused-consent`

```http example="consent-and-delegation.one-more-service.focused-consent"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000?session_token=… HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "requested_service_ids": ["880e8400-e29b-41d4-a716-446655440010"],
    "requested_service_coverage": [{
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "display_name": "GitHub Production",
      "required_scopes": ["repo", "user:email"],
      "usability": "missing",
      "covering_permission_sets": [
        {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "supplied_required_scopes": ["repo", "user:email"], "usability": "missing"},
        {"permission_set_id": "770e8400-e29b-41d4-a716-446655440003", "supplied_required_scopes": ["repo"], "usability": "missing"}
      ]
    }],
    "…": "…"
  }
}
```

`usability` is
[`missing`](assert:consent-and-delegation.one-more-service.focused-consent "response.body.data.requested_service_coverage[0].usability")
because Alice has no GitHub session. `covering_permission_sets` lists
[each permission set](assert:consent-and-delegation.one-more-service.focused-consent "response.body.data.requested_service_coverage[0].covering_permission_sets.size() == 2") that includes GitHub, with the needed provider scopes that it supplies. The second one
[does not supply `user:email`](assert:consent-and-delegation.one-more-service.focused-consent "!('user:email' in response.body.data.requested_service_coverage[0].covering_permission_sets[1].supplied_required_scopes)"), so it is not enough alone.

The screen shows one group for the requested provider, with these permission sets under it. It
turns on none of them for Alice. GitHub appears under "Connect Your Accounts" with the mark
"Asked for", and one sentence next to "Save" says what is still missing. `example:consent-and-delegation.one-more-service.screen`

![Consent screen with the group "Data Analysis Assistant is asking for GitHub Production". Both GitHub permission sets are on, GitHub is not connected, and Save is disabled.](../../tests/e2e/screenshots/consent_requested_service_needs_login.png)

The broker applies the same rule when Alice saves. A choice that includes GitHub while it is
not connected is refused with
[`400`](assert:consent-and-delegation.one-more-service.focused-consent "response.status where request.method == 'POST'") Bad Request and the error
[`requested service not satisfied`](assert:consent-and-delegation.one-more-service.focused-consent "response.body.error where request.method == 'POST'"). `example:consent-and-delegation.one-more-service.focused-consent`
So is a choice that leaves GitHub out, even when it is connected. `example:consent-and-delegation.one-more-service.uncovered-choice`
The grant stays as it was. When the request asks for two providers, both must be satisfied. The
scopes apply to this request only; the agent's registered requirements do not change. `example:consent-and-delegation.one-more-service.every-requested-service`

Alice keeps "GitHub Read Access" and logs in to GitHub. The login returns her to the same
consent URL with the same `session_token`. She saves, and the request continues as in "Back to
the agent". The agent's new token
[lists the Virtual Service Scope](assert:consent-and-delegation.one-more-service.journey "jwt(response.body.access_token).scope.contains('http://localhost:8000/sessions/github')") in its `scope`, and the token
exchange that failed before
[now succeeds](assert:consent-and-delegation.one-more-service.journey "response.status == 200 where last"). `example:consent-and-delegation.one-more-service.journey`

Some limits apply:

- The broker accepts the scope only for a provider that exists and that the agent is registered
  to use. Any other scope under `/sessions/` returns to the agent with
  [`invalid_scope`](assert:consent-and-delegation.one-more-service.crafted-scopes "response.headers.location.split('error=')[1].split('&')[0] where request.path == '/oauth2/authorize' && response.headers.location.contains('error=')"). `example:consent-and-delegation.one-more-service.crafted-scopes`
- The identifier is the provider's canonical ID or its UUID. The sealed token records which
  provider the scope meant. If the canonical ID changes or moves to another provider before
  Alice returns, the request fails with
  [`invalid_scope`](assert:consent-and-delegation.one-more-service.identifier-forms "response.headers.location.split('error=')[1].split('&')[0] where request.path == '/oauth2/authorize' && response.headers.location.contains('error=')"). `example:consent-and-delegation.one-more-service.identifier-forms`
- When the broker cannot reach GitHub to check a connection that the grant includes, it returns
  to the agent with
  [`temporarily_unavailable`](assert:consent-and-delegation.one-more-service.provider-unavailable "response.headers.location.split('error=')[1].split('&')[0] where request.path == '/oauth2/authorize' && response.headers.location.contains('error=')"). `example:consent-and-delegation.one-more-service.provider-unavailable`
- A later refresh that names the scope is checked again. If GitHub is no longer included or
  usable, the answer is
  [`invalid_scope`](assert:consent-and-delegation.one-more-service.refresh-recheck "response.body.error where request.body.grant_type == 'refresh_token' && response.status == 400"),
  and the refresh token stays valid. `example:consent-and-delegation.one-more-service.refresh-recheck`
- The broker's discovery document
  [does not list these scopes](assert:consent-and-delegation.one-more-service.not-advertised "!response.body.scopes_supported.exists(s, s.contains('/sessions/')) where request.path == '/.well-known/oauth-authorization-server'"). `example:consent-and-delegation.one-more-service.not-advertised` When
  a company identity provider issues the agent's tokens, the broker
  [does not send them to it](assert:consent-and-delegation.one-more-service.upstream-identity-provider "!response.headers.location.contains('sessions') where request.path == '/oauth2/authorize' && response.headers.location.contains('/oauth/authorize?')"). `example:consent-and-delegation.one-more-service.upstream-identity-provider`

Alice can also open the scope address in her browser. It is the page of that provider, where she
can reconnect it; see "Third-party sessions". The page "Gateway token exchange" shows how the
scope reaches the agent in a gateway challenge.

## An agent's own grant is not a user's grant

An administrator can let an agent act for itself, with a **self-grant** and a **Service
Account**; see [An agent that acts for itself](agent-registration.md#an-agent-that-acts-for-itself).
The broker keeps this apart from what users allowed. For each grant and each session, the broker
records whether a user or an agent owns it. It does not read the owner from the text of the
**Principal**.

The examples use the hardest case. The sign-in proxy identifies Dana with an opaque ID, and that
ID is the same text as the UUID of the agent *Triage bot*:
`550e8400-e29b-41d4-a716-446655440000`. Dana holds a UserGrant for the Triage bot with the
permission set "Reader". She has a UserSession at the service *Platform* with the scope `read`.
The administrator has linked the Triage bot to the service account `platform-triage`. The test
data also holds a **Service Account Session** at the Platform, which is a session that the agent
owns, with the scopes `read` and `machine-only`.

### The administrator's changes do not reach the user

The Triage bot first gets a refresh token for Dana through an authorization request. Then the
administrator creates the self-grant of the Triage bot, replaces it, and deletes it. The broker
answers
[`201`](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.status where request.path.endsWith('/self-grant') && 'location' in response.headers") Created,
[`200`](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && !('location' in response.headers)") OK, and
[`204`](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.status where request.method == 'DELETE'") No Content.
After each of the three calls, Dana's stored grant, her stored session, and her stored refresh
tokens are identical to their state before the call. While the self-grant exists, Dana reads her
grant and gets her own, with the selection that she made: `example:consent-and-delegation.agent-identity.self-grant-leaves-user`

```http example="consent-and-delegation.agent-identity.self-grant-leaves-user"
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: 550e8400-e29b-41d4-a716-446655440000

HTTP/1.1 200 OK

{
  "data": {
    "id": "bb0e8400-e29b-41d4-a716-446655440001",
    "principal": "550e8400-e29b-41d4-a716-446655440000",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
    },
    "created_at": "2026-12-11T08:00:00Z",
    "updated_at": "2026-12-11T08:00:00Z"
  }
}
```

The two grants exist at the same time, for the same agent and with the same text as owner. Her
delegation overview still counts
[1](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.body.data[0].activeGrantCount where request.path == '/api/consent/agents'") grant
for the Triage bot. The domain event ledger, which the page "Observability and audit" describes,
has [0](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "facts.ledger_events.size()") rows at the end of the scenario. The work on
the self-grant is not an event of Dana. `example:consent-and-delegation.agent-identity.self-grant-leaves-user`

After the deletion, a read of the self-grant answers
[`404`](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.status where request.method == 'GET' && request.path.endsWith('/self-grant')") Not Found.
The session that the agent owns is still stored, because the deletion removes the self-grant
only. The operator's session sweep removes such a session later; see
[Service accounts](service-accounts.md#the-session-sweep-removes-what-an-agent-can-no-longer-use). Dana's refresh token still works: the token endpoint answers
[`200`](assert:consent-and-delegation.agent-identity.self-grant-leaves-user "response.status where last") and gives a new refresh token. `example:consent-and-delegation.agent-identity.self-grant-leaves-user`

### What the user sees and can change

The self-grant exists again. Dana opens her delegation overview: `example:consent-and-delegation.agent-identity.user-flows`

```http example="consent-and-delegation.agent-identity.user-flows"
GET /api/consent/agents HTTP/1.1
X-Remote-User: 550e8400-e29b-41d4-a716-446655440000

HTTP/1.1 200 OK

{
  "data": [
    {
      "agentId": "550e8400-e29b-41d4-a716-446655440000",
      "displayName": "Triage bot",
      "activeGrantCount": 1,
      "lastModifiedAt": "2026-12-11T08:00:00Z"
    }
  ]
}
```

The entry is for Dana's own grant. The self-grant adds no entry and does not change the count.
Her list of sessions has one session at the Platform, with
[`read`](assert:consent-and-delegation.agent-identity.user-flows "response.body.data.sessions[0].scope[0] where request.path == '/api/third-party/sessions' && response.body.data.sessions.size() == 1") as its
[only scope](assert:consent-and-delegation.agent-identity.user-flows "response.body.data.sessions[0].scope.size() == 1 where request.path == '/api/third-party/sessions' && response.body.data.sessions.size() == 1").
The session of the agent and its scope `machine-only` are not in the answers to Dana, and
neither is the credential of the service account. The page "Third-party sessions" describes the
list of sessions. `example:consent-and-delegation.agent-identity.user-flows`

Dana cannot reach the self-grant. Its address exists on the admin API only. On the end-user API,
a read, a write, and a delete of it each get
[`404`](assert:consent-and-delegation.agent-identity.user-flows "response.status where request.path.endsWith('/self-grant') && request.headers['x-remote-user'] != 'admin@example.com'") Not Found,
and nothing changes. `example:consent-and-delegation.agent-identity.user-flows`

Dana revokes her grant, and the broker answers
[`204`](assert:consent-and-delegation.agent-identity.user-flows "response.status where request.method == 'DELETE' && request.path.endsWith('/grants')") No Content.
The revocation has its usual effects for Dana. Her overview is empty. The refresh token that the
Triage bot holds for her is refused with
[`400`](assert:consent-and-delegation.agent-identity.user-flows "response.status where request.path == '/oauth2/token' && request.body.grant_type == 'refresh_token'") Bad Request
and the error
[`invalid_grant`](assert:consent-and-delegation.agent-identity.user-flows "response.body.error where request.path == '/oauth2/token' && request.body.grant_type == 'refresh_token'"),
and [0](assert:consent-and-delegation.agent-identity.user-flows "facts.usable_refresh_tokens") of her refresh tokens for the agent are still
usable. The domain event ledger has the event
[`consent.grant.revoked`](assert:consent-and-delegation.agent-identity.user-flows "facts.ledger_event") for her. The self-grant and the
session of the agent are identical to their state before. The same holds when Dana gives
consent again, with or without an end date. `example:consent-and-delegation.agent-identity.user-flows`

Dana then deletes her session at the Platform, and the broker answers
[`200`](assert:consent-and-delegation.agent-identity.user-flows "response.status where request.method == 'DELETE' && request.path.endsWith('/session')") OK.
Her list of sessions is empty, although the agent still has a session there. Now she tries to
give consent again: `example:consent-and-delegation.agent-identity.user-flows`

```http example="consent-and-delegation.agent-identity.user-flows"
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: 550e8400-e29b-41d4-a716-446655440000
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["880e8400-e29b-41d4-a716-446655440010"]
  }
}

HTTP/1.1 400 Bad Request

{
  "error": "unconnected services",
  "message": "unconnected services: services without active sessions: [880e8400-e29b-41d4-a716-446655440010]"
}
```

The broker refuses, because Dana has no session at the Platform. The session of the agent does
not count for her, so a user cannot make a grant from a connection that belongs to the agent.
At the end, the administrator reads the self-grant. It has the content from before Dana's
changes, and its `ETag` still has the version
[`1`](assert:consent-and-delegation.agent-identity.user-flows "response.headers.etag.split(':')[1].substring(0, 1) where request.method == 'GET' && request.path.endsWith('/self-grant') && response.status == 200"). `example:consent-and-delegation.agent-identity.user-flows`

### A token exchange keeps them apart

A gateway can exchange the token of a user's agent, and the token of an agent that acts for
itself; see [Token exchange](token-exchange.md#an-agent-that-acts-for-itself). Another
scenario shows both for equal texts. A user's Principal is the same text as the UUID of the
Triage bot. This user gave the agent *Planner bot* a UserGrant and has a UserSession at the
Platform. The Triage bot has a self-grant and a linked service account.

- The gateway exchanges the Triage bot's own token. The answer holds the stored JWT of the
  agent's service account, the `subject_category`
  [`agent`](assert:consent-and-delegation.agent-identity.exchange "response.body.subject_category where 'agent_id' in response.body && !('principal' in response.body)"), and no `principal`. It does not hold the
  token of the user's session.
- The gateway exchanges the user's token for the Planner bot. The answer holds the token of the
  user's UserSession and the `subject_category`
  [`human`](assert:consent-and-delegation.agent-identity.exchange "response.body.subject_category where 'principal' in response.body").

The audit record of each exchange names its own grant, and the record for the user names no
service account. `example:consent-and-delegation.agent-identity.exchange`

## Not yet on this page

- No browser scenario confirms a revocation. The page shows the dialog and the API call, but not
  the screen after the grant is gone. No test checks that a UserSession still exists after a
  revocation; the page reports only what the dialog says.
- No test sends an authorization request after a revocation.
- No scenario shows the logo of a metadata-document client or the client name from its document.
  The sentence on the screen is checked only for the agent's name.
- For a returning request, only a changed and a doubled token are tested on a running broker,
  not an expired or empty token or the token of another user.
- No browser scenario shows a requested provider that no permission set includes, or the
  "Retry" action while the broker cannot check a connection. No scenario covers hybrid mode.
- A user whose principal is the same text as the UUID of an agent: no browser scenario shows
  the screens of such a user, and no scenario on this page shows a tool approval for such a
  user. In the first two scenarios of that section, the session that the agent owns comes from
  test data, not from a token exchange.
- Tool approvals and the definition of permission sets have their own pages.

## Sources

The behavior on this page was decided in `specs/006-domain-model-apis/spec.md`,
`specs/007-consent-frontend/spec.md`, `specs/011-agent-permission-requirements/spec.md`,
`specs/019-permission-sets/spec.md`, `specs/022-revoke-agent-consent/spec.md`,
`specs/031-unified-session-token/spec.md`, and, for parts of it, `specs/009-oauth2-auth-server/spec.md`,
and `specs/028-cimd-support/spec.md`. Asking for one more service and the token on the return URL
were decided in `specs/055-incremental-service-authorization/spec.md`. What a grant stores for
each permission set, and consent after a capability became mandatory, were decided in
`specs/20261127-140720-capability-model/spec.md` and `adrs/20261127-190555-capability-model.md`.
That a user's grants and sessions stay apart from an agent's own was decided in User Story 4 of
`specs/20261211-122920-agent-grants-account-links/spec.md` and in
`adrs/20261211-130600-agent-self-grants-and-service-account-links.md`. The same rule for a
token exchange was decided in User Story 5 of
`specs/20261218-123735-agent-token-exchange/spec.md` and in
`adrs/20261218-132438-agent-subject-token-exchange.md`.
The other decisions are in
`adrs/016-authorization-session-anti-spoofing.md`, `adrs/035-root-mounted-spa.md`,
`adrs/20261106-141214-virtual-service-scopes.md` with
`adrs/20261107-143056-virtual-service-scopes-revision-1.md` and
`adrs/20261122-103452-virtual-service-scopes-revision-2.md`, and
`adrs/20261106-141214-service-session-recovery-return.md`. The contract is
`api/enduser/openapi.yaml`.

The API scenarios are in `tests/e2e/unified_session_token_test.go`,
`tests/e2e/session_token_consumption_test.go`, `tests/e2e/permission_sets_test.go`,
`tests/e2e/revoke_grant_test.go`, `tests/e2e/cimd_consent_test.go`,
`tests/e2e/oauth2_authorize_test.go`, `tests/e2e/incremental_authorization_test.go`,
`tests/e2e/incremental_authorization_proxy_test.go`,
`tests/e2e/incremental_authorization_docs_test.go`, `tests/e2e/capability_consent_test.go`,
`tests/e2e/capability_policy_journey_test.go`, `tests/e2e/principal_kind_isolation_test.go`, and
`tests/e2e/agent_subject_exchange_isolation_test.go`. The browser scenarios are in
`tests/e2e/frontend/consent_flow_test.go`, `tests/e2e/frontend/permission_sets_frontend_test.go`,
`tests/e2e/frontend/revoke_grant_flow_test.go`, `tests/e2e/frontend/cimd_consent_test.go`, and
`tests/e2e/frontend/incremental_authorization_test.go`.
The unit tests are in `internal/domain/consent/service_test.go` and
`internal/adapters/http/handlers/consent/`.
