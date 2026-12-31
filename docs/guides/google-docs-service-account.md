---
title: "Let agents work with Google Docs"
description: Register a Google service account with the broker, so that one agent reads company documents and another creates and edits them, each with its own limited token.
---

# Let agents work with Google Docs

This guide connects two agents to Google Docs through one Google service account. `report-reader`
answers questions about documents. `report-writer` also creates and edits documents in a Shared
Drive. No user signs in: the agents act for themselves, and each one receives a Google token that
carries only the scopes of its own grant.

## Know what Google allows

- **The service account sees only what is shared with it.** It can use documents that somebody
  shared with its e-mail address, and documents in a Shared Drive of which it is a member. To
  everything else it has no access.
- **It has no Drive storage of its own.** Everything an agent creates must be created in a Shared
  Drive.
- **It never acts for a user.** The broker does not offer domain-wide delegation.
- **Google's audit log names the service account, not the agent.** The broker's audit log records
  which agent received a token. Use one service account for each agent when Google's log must tell
  them apart.

## What you need

- Permission to create a service account, a key and a Shared Drive in Google.
- Access to the broker's Admin API, version 4.5.0 or later.
- A broker that issues the agents' credentials itself, in `local` or `hybrid` mode, see
  [Operate the OAuth2 server modes](/docs/guides/operate-oauth2-server-modes).
- An MCP server for Google Docs behind a gateway that exchanges tokens at the broker, see
  [Token exchange at the gateway](/docs/guides/token-exchange-gateway). This guide uses
  `https://mcp.example.com/docs`.
- `curl` and `jq` in one Bash shell.

## 1. Prepare the service account in Google

1. Enable the Google Drive API and the Google Docs API in your Google Cloud project.
2. Create a service account, for example `reporting@acme-prod.iam.gserviceaccount.com`. It needs no
   role in the project.
3. Create a JSON key for it and download the file as `reporting-key.json`.
4. Create a Shared Drive, for example `Reports`. Add the service account's e-mail address as
   **Content manager**.
5. Share each existing document that the agents must read with the same address as **Viewer**.

The key file is a long-lived secret. Delete your copy after step 4 of this guide.

## 2. Register Google as a service

`protected_resources` holds the address of your MCP server. The gateway asks for a token by this
address. The client ID and the authorize endpoint serve users who connect their own Google
accounts. The agents in this guide do not use them.

```bash
set -euo pipefail
ADMIN=http://localhost:14000
api() { curl --fail-with-body -sS -H 'X-Remote-User: admin@example.com' -H 'Content-Type: application/json' "$@"; }

SERVICE_ID=$(api -X POST "$ADMIN/api/services" -d '{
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
}' | jq -er .id)
```

If you already have a service for Google, use its ID. Add the scopes and the protected resource
to it.

## 3. Describe what agents may do

Create one capability to read and one to edit, and a permission set for each.

```bash
api -X POST "$ADMIN/api/capability-groups" -d '{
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
}'

api -X POST "$ADMIN/api/permission-sets" -d '{
  "canonical_id": "drive-reader",
  "name": "Drive reader",
  "description": "Read company documents",
  "capabilities": [{ "capability_id": "drive-read", "requirement_type": "mandatory" }]
}'

api -X POST "$ADMIN/api/permission-sets" -d '{
  "canonical_id": "docs-editor",
  "name": "Docs editor",
  "description": "Create and edit company documents",
  "capabilities": [{ "capability_id": "docs-edit", "requirement_type": "mandatory" }]
}'
```

## 4. Register the key file

`scopes` is the ceiling: the most that any agent can receive through this account. The broker
compares scopes literally. List `drive.readonly` beside `drive`, although Google's full Drive
scope includes it.

```bash
ACCOUNT_ID=$(jq -n --rawfile key reporting-key.json '{
  canonical_id: "drive-reporting",
  kind: "jwt_bearer",
  scopes: [
    "https://www.googleapis.com/auth/documents",
    "https://www.googleapis.com/auth/drive",
    "https://www.googleapis.com/auth/drive.readonly"
  ],
  credential: { format: "google_service_account_json", service_account_json: $key }
}' | api -X POST "$ADMIN/api/services/google-workspace/service-accounts" --data-binary @- | jq -er .id)
```

The answer shows the e-mail address, the key ID and a fingerprint of the public key. It never
contains the key. The broker does not contact Google at this point.

## 5. Create and link the agents

Both agents link the same service account. They differ in the permission sets that they declare.

```bash
api -X POST "$ADMIN/api/agents" -d "$(jq -n --arg service "$SERVICE_ID" --arg account "$ACCOUNT_ID" '{
  canonical_id: "report-reader",
  display_name: "Report reader",
  description: "Answers questions about reports",
  permission_sets: [{ permission_set_id: "drive-reader", requirement_type: "mandatory" }],
  service_account_links: { ($service): $account }
}')"

api -X POST "$ADMIN/api/agents" -d "$(jq -n --arg service "$SERVICE_ID" --arg account "$ACCOUNT_ID" '{
  canonical_id: "report-writer",
  display_name: "Report writer",
  description: "Writes reports",
  permission_sets: [
    { permission_set_id: "drive-reader", requirement_type: "mandatory" },
    { permission_set_id: "docs-editor", requirement_type: "optional" }
  ],
  service_account_links: { ($service): $account }
}')"

api -X POST "$ADMIN/api/agents/report-reader/client-credentials"
api -X POST "$ADMIN/api/agents/report-writer/client-credentials"
```

The last two answers contain the client ID and the client secret with which each agent signs in to
the broker. The secret is shown once.

## 6. Grant each agent its access

A link alone gives nothing. Without a grant, the broker denies every exchange. An empty body grants
the mandatory permission sets. The writer also receives the optional one.

```bash
api -X PUT "$ADMIN/api/agents/report-reader/self-grant" -d '{}'
api -X PUT "$ADMIN/api/agents/report-writer/self-grant" -d '{
  "granted_permission_sets": [{ "permission_set_id": "docs-editor" }]
}'
```

## 7. Try it

Each agent signs in to the broker with its client credentials and calls the MCP server through the
gateway with the token it receives. The gateway exchanges that token for the Google token:

| Agent | Scopes of its Google token |
|---|---|
| `report-reader` | `drive.readonly` |
| `report-writer` | `documents`, `drive` and `drive.readonly` |

1. Let `report-reader` read a document that you shared with the service account.
2. Let `report-writer` create a document **in the Shared Drive**. The tool must name the Shared
   Drive or a folder in it as the parent.
3. Let `report-reader` create a document. Google refuses, because the token permits only reading.

Then read the status of the account:

```bash
api "$ADMIN/api/services/google-workspace/service-accounts/drive-reporting/status"
```

`last_token_request.succeeded_at` shows when Google last issued a token.

## Solve problems

| What you see | Cause and repair |
|---|---|
| The exchange answers `403 access_denied` | The grant, the link or the ceiling does not cover the request. The description names which one. |
| The exchange answers `500 server_error`, and the status shows `provider_rejected` | Google refused the request. Check that the key and the service account still exist and are enabled, and that the scopes are spelled correctly. |
| The status shows `provider_unavailable` | The broker cannot reach `oauth2.googleapis.com`. Check its outbound network access. |
| Google answers `404` for a document | The document is not shared with the service account. |
| Google answers `403` when an agent creates a file | The file has no parent in a Shared Drive, or the service account is not a Content manager there. |

To replace the key, create a new one in Google and send it with `PUT` on the account, see
[Rotate the credential](/docs/guides/manage-agents-and-services#rotate-the-credential-change-the-ceiling-or-rename).
Then delete the old key in Google.
