---
title: Delegation and consent
description: The objects used by users and administrators. These objects are principals, agents, third-party services, permission sets, grants, and sessions. This page explains how users create, use, and revoke a delegation.
---

# Delegation and consent

This is the core broker model. The broker creates, honors, and revokes a relationship where
a user gives an agent specific permissions for specific services.

## The objects

```mermaid
flowchart TB
    Principal([Principal<br/>the user]) -- creates --> Grant
    Agent([Agent<br/>the AI agent]) -- named by --> Grant
    Grant[Grant] -- references --> PermSet[Permission sets]
    PermSet -- include --> Capability[Capabilities]
    Capability -- need scopes on --> Service[Third-party services]
    Principal -- authorizes --> Session[User session<br/>encrypted tokens]
    Session -- one per --> Service
```

### Principal

The principal is the authenticated user. The broker does not authenticate users. A trusted
proxy authenticates each request and sends the principal identifier in a header. The
principal is the subject of each grant and third-party session.

### Agent

An agent is an AI agent registered in the broker. Each agent has a system-generated UUID.
The UUID is the canonical identifier and the OAuth2 `client_id` at the authorization
endpoint. An agent also has a display name and description. It can include governance and
documentation URLs for the consent interface. An agent declares its required services and
permission sets. Each requirement is **mandatory** or **optional**.

An agent can identify itself with an HTTPS URL that points to a **Client ID Metadata
Document (CIMD)**. The broker fetches and validates this document. The consent interface
shows the resulting metadata. See
[OAuth2 server modes](/docs/concepts/oauth2-server-modes#inbound-cimd-client-resolution).

### Third-party service

A third-party service is an external OAuth2 provider, such as GitHub, Google, Databricks,
or an internal API. Its definition contains the provider client ID and encrypted client
secret. It contains the issuer, endpoints, and available scopes. It can also contain the
resource URIs for [token exchange](/docs/concepts/token-exchange). Administrators register
services through the [admin API](/docs/guides/manage-agents-and-services).

### Permission set

A permission set is an administrator-defined, human-readable bundle of capabilities. A
capability names one thing an agent may do, such as *read repositories*, through the scopes it
needs on one or more services. Administrators keep capabilities in capability groups. Users
consent to permission sets in business terms, not raw provider scopes. An agent marks each
referenced permission set as mandatory or optional, and can use only some of its capabilities.
A grant holds the capabilities of the permission sets the user granted, and gateway policies
can allow each tool only when the grant holds the capability it needs.

### Grant

The record of a principal delegating permission sets to an agent. Key properties:

- **At most one active grant per user and agent.** Updating a grant replaces its contents.
  There is one current answer to the question: "What has this user allowed this agent to
  do?"
- **Optional expiry.** A grant can contain `valid_until`. Omit it to make the grant
  indefinite. The broker does not honor expired grants.
- **Revocable at any time.** A user can withdraw specific permission sets or revoke the
  complete grant.

In the consent interface, a grant is called a **delegation**.

### User session

A user session is an authenticated OAuth2 session for one principal and one third-party
service. It contains encrypted access and refresh tokens, their expiry, and granted scopes.
There is one session for each user and service. Every agent with a delegation uses the same
session. Ending the session deletes its tokens and removes access from all dependent agents.
The broker shows the affected agents before it ends the session.

## Mandatory vs optional requirements

An agent can require some services or permission sets. Each declared requirement is one of
these types:

- **Mandatory** — the agent cannot work without it. The authorization flow stops until the
  user creates an active, unexpired session with the required scopes.
- **Optional** — the agent uses it when available. The authorization flow continues without
  it. The consent interface identifies these requirements.

An agent can state that it requires repository access but can also use calendar access. The
broker enforces this distinction during authorization.

## Creating a delegation

The consent flow is where a user turns a request for access into a grant.

```mermaid
sequenceDiagram
    participant U as User (in consent UI)
    participant B as Broker
    U->>B: Open agent's consent page
    B-->>U: Agent detail: requested services + permission sets,<br/>current session status per service
    U->>B: Select permission sets, optional expiry, submit
    B->>B: Validate scopes, upsert grant
    alt Started from an OAuth2 flow
        B-->>U: Redirect URL to resume the original flow
    else Standalone management
        B-->>U: Grant confirmed
    end
```

1. The user opens the agent consent page. The user can open it directly or through an agent
   authorization redirect.
2. The broker returns the requested services and permission sets. It identifies each as
   mandatory or optional. It also returns the user session status for each service.
3. The user selects the permission sets and can set an expiry. The user then submits the
   request.
4. The broker validates and stores the grant. If the flow began as an OAuth2 authorization
   request, the response contains a URL that resumes the flow. Otherwise, it confirms the
   grant.

During an authorization flow, the broker seals the consent context in a short-lived,
encrypted server-side token. The context identifies the agent and user. It also contains the
original request. The consent interface cannot use attacker-provided parameters.

If a mandatory service has no session, the broker starts the
[third-party authorization flow](/docs/concepts/architecture#how-a-delegated-request-flows).
The broker stores the resulting tokens in encrypted form before it completes the delegation.

## Choosing capabilities

An administrator decides, per agent, which consent screen users see. Some agents show the
per-service screen, where the user includes or excludes the services of each permission set.
Other agents show the capability screen described here. Both screens store the same kind of
grant.

On the capability screen, each permission set shows the capabilities the agent may request,
under their capability-group headings. Required capabilities are checked and locked. The
screen shows no service names or provider scopes in the permission sets. **Connect Your
Accounts** lists the services that the checked capabilities need, and approval waits only for
those.

- **Presets** — each set shows **Read-only** or **Full**. **Read-only** keeps the capabilities
  the administrator marked as read-only, plus the required ones. **Full** keeps every
  capability the agent may request. When the checked capabilities match neither, the set shows
  **Custom**.
- **Read-only mode** — one switch sets every included set to its Read-only preset. Switching it
  off restores Full. When the sets differ, the switch shows **Partly**. A required capability
  that can change data stays granted; the set shows **Keeps write access** and names it.
- **Optional sets** — switching an optional set off withholds all of its capabilities.

"Read-only" follows the administrator's label on each capability. The broker does not check
that label against provider scopes. The agent receives only the scopes of the granted
capabilities. Whether a tool call is blocked depends on the gateway policy that your
organization runs.

### Full and Read-only approval

Approving a set at **Full** means "everything this agent asks for in this set". If an
administrator later adds a capability that the agent may request in that set, the agent
receives it without a new approval. That can include capabilities that change data.
Administrator changes are recorded in the audit log.

Approving a set at **Read-only**, or with Read-only mode on, means "only what is labelled
read-only in this set". If an administrator later adds a read-only capability, the agent
receives it without a new approval. The agent never receives a capability that can change data
through a Read-only approval, even when every capability in the set was read-only when you
approved. If a required capability in the set can already change data when you approve, your
approval keeps exactly the capabilities you saw, as a fixed selection.

Any other selection is fixed: the agent never receives a capability you did not check. A
selection approved before this screen existed, or on the per-service screen, also stays fixed,
even if it included everything.

If an administrator makes a capability required that your approval lacks, the agent cannot use
any of this delegation until you approve again. This happens to a fixed selection without that
capability, and to a Read-only approval when the capability can change data. The consent screen
then shows that capability checked and locked.

If an approval adds a capability that needs a service you have not connected, the agent keeps
calling the services you did connect. Before the agent can sign you in again or act as you
locally, you connect the new service on the consent screen. The delegation shows that service
as **Not connected** with a **Login** action.

### Reviewing and changing a delegation

From **My Agent Delegations**, an agent with the capability screen opens its delegation
detail. It shows, per set, the granted capabilities by group, the preset, the capabilities
**Not granted**, the connected accounts and the validity. A fixed selection that matches Full
shows the note "Fixed at approval. New capabilities need your approval". A Read-only approval
shows the note "Read-only. New write capabilities need your approval". **Change
permissions** reopens the consent screen with your stored selection. An agent with the
per-service screen opens that screen directly.

## Using a delegation

After a grant and its sessions exist, an agent can request a third-party resource. The
broker uses [token exchange](/docs/concepts/token-exchange) to process the request. It makes
sure that the principal has an active grant for the agent and service. It then returns the
appropriate third-party token. An agent does not hold the provider credential. Each exchange
identifies a user, agent, and resource.

## Revoking a delegation

Users stay in control through two independent levers:

- **Revoke a grant** — withdraw one or more permission sets or capabilities from an agent. An
  empty grant removes all agent access.
- **Terminate a session** — delete the stored tokens for a third-party service. This affects
  each agent that uses the session. The broker lists these agents before it proceeds.

Administrators can delete an agent. This removes its grants. Administrators can also delete
a service when no grant references it. This prevents delegations that point to a missing
service.

## Related

- [OAuth2 server modes](/docs/concepts/oauth2-server-modes) — how authorization requests are
  handled.
- [Token exchange](/docs/concepts/token-exchange) — how a grant becomes a usable token.
- [Manage agents and services](/docs/guides/manage-agents-and-services) — the administrator
  workflow.
- [Glossary](/docs/concepts/glossary) — precise definitions of every term above.
