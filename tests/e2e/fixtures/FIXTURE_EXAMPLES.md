# Example Fixture Outputs

This document shows actual outputs from fixture functions to demonstrate the test data they generate.

## Principal Fixtures

### DefaultPrincipal()

```go
principal := fixtures.DefaultPrincipal()
// Output:
// Principal {
//   Email: "user@example.com"
// }
// principal.String() = "user@example.com"
```

**Use Case**: Default test user for authenticated requests
```go
resp, err := server.AuthenticatedGET("/oauth2/authorize?...", principal, nil)
// X-Remote-User header = "user@example.com"
```

### AnotherPrincipal()

```go
principal := fixtures.AnotherPrincipal()
// Output:
// Principal {
//   Email: "another-user@example.com"
// }
// principal.String() = "another-user@example.com"
```

**Use Case**: Testing with different principals
```go
// Different users can have different grants
grant1 := fixtures.ActiveGrant(fixtures.DefaultPrincipal().String(), agentID, fixtures.PlaceholderServiceID, nil)
grant2 := fixtures.ActiveGrant(fixtures.AnotherPrincipal().String(), agentID, fixtures.PlaceholderServiceID, nil)
// user@example.com and another-user@example.com have different grants
```

### AdminPrincipal()

```go
principal := fixtures.AdminPrincipal()
// Output:
// Principal {
//   Email: "admin@example.com"
// }
// principal.String() = "admin@example.com"
```

**Use Case**: Testing with administrative user
```go
resp, err := server.AuthenticatedGET("/oauth2/authorize?...", principal, nil)
// X-Remote-User header = "admin@example.com"
```

## Agent Fixtures

### ValidAgent()

```go
agent := fixtures.ValidAgent()
// Output:
// Agent {
//   ID:          "550e8400-e29b-41d4-a716-446655440000"  // Generated UUID (fresh each call)
//   ClientID:    "test-client-valid"
//   DisplayName: "Test Agent Valid"
//   Description: "A valid test agent for E2E testing with all required fields"
//   CreatedAt:   2025-01-05T18:40:00Z
//   UpdatedAt:   2025-01-05T18:40:00Z
// }
```

**Domain Validation**: ✓ Passes (DisplayName and Description are required)

**Use Case**: Basic authorization flow test
```go
agent := fixtures.ValidAgent()
storage.Agents().Create(ctx, agent)
resp, _ := server.AuthenticatedGET(
    "/oauth2/authorize?client_id="+agent.ClientID+"&...",
    fixtures.DefaultPrincipal(),
    nil,
)
```

### AnotherAgent()

```go
agent := fixtures.AnotherAgent()
// Output:
// Agent {
//   ID:          "6610e501-f30c-42e5-b817-557766551111"  // Different UUID (fresh each call)
//   ClientID:    "test-client-another"
//   DisplayName: "Test Agent Another"
//   Description: "Another valid test agent for E2E testing with different client ID"
//   CreatedAt:   2025-01-05T18:40:00Z
//   UpdatedAt:   2025-01-05T18:40:00Z
// }
```

**Use Case**: Testing multiple agents
```go
agent1 := fixtures.ValidAgent()
agent2 := fixtures.AnotherAgent()
// Different ClientIDs for testing client routing
```

### AgentWithClientID("custom-client")

```go
agent := fixtures.AgentWithClientID("custom-client")
// Output:
// Agent {
//   ID:          "7721f612-g41d-53f6-c928-668877662222"  // Fresh UUID
//   ClientID:    "custom-client"
//   DisplayName: "Test Agent custom-client"
//   Description: "Test agent with custom client ID: custom-client"
//   CreatedAt:   2025-01-05T18:40:00Z
//   UpdatedAt:   2025-01-05T18:40:00Z
// }
```

**Use Case**: Testing with known client IDs
```go
agent := fixtures.AgentWithClientID("my-app-client-id")
// ClientID predictable for test assertions
```

### AgentWithURLs()

```go
agent := fixtures.AgentWithURLs()
// Output:
// Agent {
//   ID:                   "8832g723-h52e-64g7-d039-779988773333"
//   ClientID:             "test-client-with-urls"
//   DisplayName:          "Agent With URLs"
//   Description:          "Test agent with all URL fields populated for documentation and governance"
//   GovernanceURL:        &"https://governance.example.com/agent"
//   UserDocumentationURL: &"https://docs.example.com/user-guide"
//   AgentInterfaceURL:    &"https://agent.example.com"
//   CreatedAt:            2025-01-05T18:40:00Z
//   UpdatedAt:            2025-01-05T18:40:00Z
// }
```

**Domain Validation**: ✓ Passes (URLs validated as HTTP/HTTPS)

**Use Case**: Testing agent details display
```go
agent := fixtures.AgentWithURLs()
// URLs available for rendering in consent UI
```

## Grant Fixtures

Every grant fixture takes typed IDs: `agentID` is an `id.AgentID` and `serviceID` is an `id.ServiceID`.
The examples use these values:

```go
agentID := id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000")
serviceID := fixtures.PlaceholderServiceID // 00000000-0000-0000-0000-000000000002
```

A grant stores permission sets and capability IDs, not scopes. The fixtures ignore their `scopes` argument.
Each grant except `GrantWithMultipleServices` holds the placeholder permission set
(`fixtures.PlaceholderPermissionSetID`, `00000000-0000-0000-0000-000000000001`) with its capability for the placeholder
service and, if `serviceID` is another service, its capability for `serviceID`.
`fixtures.CapabilityIDFor(setID, serviceID)` returns these deterministic capability IDs.

The stored capability determines which scopes the grant covers. Seed it with `SeedPlaceholderGrantData` before you store the grant:

```go
Expect(fixtures.SeedPlaceholderGrantData(ctx, store, serviceID)).To(Succeed())
```

The capability for the placeholder service holds the scope `read`. The capability for any other covered service holds no
scopes. `SetCapabilityScopes` changes only a capability that exists. To cover another service with specific scopes, store
the service, seed its capability, and then set the scopes:

```go
other := fixtures.GitHubService()
Expect(store.Services().Create(ctx, other)).To(Succeed())
Expect(fixtures.SeedPlaceholderGrantData(ctx, store, other.ID)).To(Succeed())
Expect(fixtures.SetCapabilityScopes(ctx, store, fixtures.PlaceholderPermissionSetID, other.ID, []string{"repo", "user"})).To(Succeed())
```

### ActiveGrant(principal, agentID, serviceID, scopes)

```go
grant := fixtures.ActiveGrant("user@example.com", agentID, serviceID, []string{"read"})
// Output:
// UserGrant {
//   ID:         "9943b834-a63f-45b8-a140-880099884444"  // Fresh UUID
//   Principal:  "user@example.com"
//   AgentID:    "550e8400-e29b-41d4-a716-446655440000"
//   ValidUntil: &2025-01-05T19:40:00Z  // 1 hour from now
//   GrantedPermissionSets: [
//     {
//       PermissionSetID:      "00000000-0000-0000-0000-000000000001"
//       GrantedCapabilityIDs: ["b7216581-96aa-588b-8e96-a17bc45b05f5"]  // placeholder service, scope read
//     }
//   ]
//   CreatedAt:  2025-01-05T18:40:00Z
//   UpdatedAt:  2025-01-05T18:40:00Z
// }
// grant.IsActive() = true
```

With another service, the entry also holds the capability for that service:

```go
grant := fixtures.ActiveGrant("user@example.com", agentID, other.ID, nil)
// GrantedPermissionSets[0].GrantedCapabilityIDs:
//   [CapabilityIDFor(PlaceholderPermissionSetID, PlaceholderServiceID),  // read
//    CapabilityIDFor(PlaceholderPermissionSetID, other.ID)]              // repo and user, after SetCapabilityScopes
```

**Domain Validation**: ✓ Passes (ValidUntil is in the future)

**Use Case**: Testing successful authorization with grant
```go
agent := fixtures.ValidAgent()
Expect(fixtures.SeedPlaceholderGrantData(ctx, store)).To(Succeed())
Expect(store.Agents().Create(ctx, agent)).To(Succeed())
grant := fixtures.ActiveGrant(fixtures.DefaultPrincipal().String(), agent.ID, fixtures.PlaceholderServiceID, nil)
Expect(store.UserGrants().Create(ctx, grant)).To(Succeed())
```

### ExpiredGrant(principal, agentID, serviceID, scopes)

```go
grant := fixtures.ExpiredGrant("user@example.com", agentID, serviceID, nil)
// Same GrantedPermissionSets as ActiveGrant.
// ValidUntil: &2025-01-05T17:40:00Z  // 1 hour ago
// grant.IsActive() = false
```

**Use case**: Testing expired grant rejection. For a persisted E2E scenario, [create an active grant and backdate it](README.md#testing-grant-expiration).

### GrantExpiringIn(principal, agentID, serviceID, scopes, duration)

```go
grant := fixtures.GrantExpiringIn("user@example.com", agentID, serviceID, nil, 24*time.Hour)
// Same GrantedPermissionSets as ActiveGrant.
// ValidUntil: &2025-01-06T18:40:00Z  // 24 hours from now
// grant.IsActive() = true
```

**Use Case**: Testing custom expiration durations
```go
// Grant expiring in 30 seconds (test edge case)
grant := fixtures.GrantExpiringIn(principal, agentID, serviceID, nil, 30*time.Second)
```

### IndefiniteGrant(principal, agentID, serviceID, scopes)

```go
grant := fixtures.IndefiniteGrant("user@example.com", agentID, serviceID, nil)
// Same GrantedPermissionSets as ActiveGrant.
// ValidUntil: nil  // No expiration
// grant.IsActive() = true (always)
```

**Use Case**: Testing permanent grants. The grant never expires unless it is revoked.

### GrantWithService(principal, agentID, serviceID, scopes)

```go
grant := fixtures.GrantWithService("user@example.com", agentID, serviceID, nil)
// Same GrantedPermissionSets as ActiveGrant.
// ValidUntil: 30 days from now
```

### GrantWithMultipleServices(principal, agentID)

```go
grant := fixtures.GrantWithMultipleServices("user@example.com", agentID)
// Output:
// UserGrant {
//   ID:         "dd87a278-b07c-49d2-a584-cc44333dd888"  // Fresh UUID
//   Principal:  "user@example.com"
//   AgentID:    "550e8400-e29b-41d4-a716-446655440000"
//   ValidUntil: &2025-01-06T18:40:00Z  // 24 hours from now
//   GrantedPermissionSets: [
//     {
//       PermissionSetID:      "00000000-0000-0000-0000-000000000001"
//       GrantedCapabilityIDs: ["b7216581-96aa-588b-8e96-a17bc45b05f5"]  // service ...0002, scope read
//     },
//     {
//       PermissionSetID:      "00000000-0000-0000-0000-000000000003"
//       GrantedCapabilityIDs: ["5cdd1368-206e-5aad-a53e-70a3c787c1ad"]  // service ...0004, scope write
//     }
//   ]
//   CreatedAt:  2025-01-05T18:40:00Z
//   UpdatedAt:  2025-01-05T18:40:00Z
// }
```

**Use Case**: Testing a grant with two permission sets on two services. `SeedPlaceholderGrantData` seeds both sets and
both services.

## Configuration Fixtures

### DefaultOAuth2Config()

```go
config := fixtures.DefaultOAuth2Config()
// Output:
// Config {
//   Log: {
//     Level:  "info"
//     Format: "text"
//   }
//   Server: {
//     EndUser: {
//       Port:      8000
//       Bind:      "127.0.0.1"
//       PublicURL: "http://localhost:8000"
//       Authentication: {
//         Preauth: {
//           PrincipalHeaderName: "X-Remote-User"
//         }
//       }
//     }
//     Admin: {
//       Port:      14000
//       Bind:      "127.0.0.1"
//       PublicURL: "http://localhost:14000"
//     }
//     Shutdown: {
//       Timeout: 5 seconds
//     }
//   }
//   Storage: {
//     Backend: "postgres"
//     Postgres: {
//       ConnectionURL: "postgres://testuser:testpass@127.0.0.1:5432/testdb?sslmode=disable"
//     }
//     Timeouts: {
//       Read:  5 seconds
//       Write: 10 seconds
//     }
//   }
//   OAuth2AuthServer: {
//     UpstreamIssuerURI:         "http://127.0.0.1:19000"
//     UpstreamAuthorizeEndpoint: "http://127.0.0.1:19000/authorize"
//     UpstreamTokenEndpoint:     "http://127.0.0.1:19000/token"
//     SupportedResponseTypes:    ["code"]
//     SupportedGrantTypes:       ["authorization_code"]
//     UpstreamTimeout:           30 * time.Second
//     Mode:                      "proxy"
//   }
// }
```

**Use Case**: Basic E2E test setup. The [server bootstrap](../AGENTS.md#test-structure-pattern) replaces the fixture connection URL with the URL of the test's database clone.

### OAuth2ConfigWithUpstream("http://mock-upstream:8080")

```go
config := fixtures.OAuth2ConfigWithUpstream("http://mock-upstream:8080")
// Output: DefaultOAuth2Config() with overrides:
// OAuth2AuthServer: {
//   UpstreamIssuerURI:         "http://mock-upstream:8080"
//   UpstreamAuthorizeEndpoint: "http://mock-upstream:8080/authorize"
//   UpstreamTokenEndpoint:     "http://mock-upstream:8080/token"
//   // ... other fields same as DefaultOAuth2Config()
// }
```

**Use Case**: Testing with mock upstream server
```go
mockUpstream := helpers.NewMockUpstreamOAuth2Server()
config := fixtures.OAuth2ConfigWithUpstream(mockUpstream.Server.URL)
```

### OAuth2ConfigWithTimeout(60 * time.Second)

```go
config := fixtures.OAuth2ConfigWithTimeout(60 * time.Second)
// Output: DefaultOAuth2Config() with override:
// OAuth2AuthServer: {
//   UpstreamTimeout: 60 * time.Second
//   // ... other fields same as DefaultOAuth2Config()
// }
```

**Use Case**: Testing timeout behavior
```go
config := fixtures.OAuth2ConfigWithTimeout(2 * time.Second)
// Test upstream failures when response takes > 2 seconds
```

### OAuth2ConfigWithLogLevel("debug")

```go
config := fixtures.OAuth2ConfigWithLogLevel("debug")
// Output: DefaultOAuth2Config() with override:
// Log: {
//   Level:  "debug"
//   Format: "text"
//   // ... other fields same as DefaultOAuth2Config()
// }
```

**Use Case**: Debugging E2E test failures
```go
config := fixtures.OAuth2ConfigWithLogLevel("debug")
// Get detailed logging for debugging
```

### OAuth2ConfigWithPublicURL("https://broker.example.com")

```go
config := fixtures.OAuth2ConfigWithPublicURL("https://broker.example.com")
// Output: DefaultOAuth2Config() with override:
// Server: {
//   EndUser: {
//     PublicURL: "https://broker.example.com"
//     // ... other fields same as DefaultOAuth2Config()
//   }
// }
```

**Use Case**: Testing metadata discovery
```go
config := fixtures.OAuth2ConfigWithPublicURL("https://broker.example.com")
resp, _ := server.GET("/.well-known/oauth-authorization-server", nil)
// Metadata issuer should be "https://broker.example.com"
```

## Determinism vs Non-Determinism

### Deterministic (Same Output Every Time)

```go
// These always return the same values for same input:
p1 := fixtures.DefaultPrincipal()
p2 := fixtures.DefaultPrincipal()
p1.String() == p2.String()  // true: "user@example.com" == "user@example.com"

c1 := fixtures.DefaultOAuth2Config()
c2 := fixtures.DefaultOAuth2Config()
c1.Storage.Backend == c2.Storage.Backend  // true: "postgres" == "postgres"
```

### Non-Deterministic (Fresh UUIDs Each Time)

```go
// These generate different UUIDs each time:
agent1 := fixtures.ValidAgent()
agent2 := fixtures.ValidAgent()
agent1.ID == agent2.ID  // false: different UUIDs

grant1 := fixtures.ActiveGrant("user@example.com", agentID, fixtures.PlaceholderServiceID, nil)
grant2 := fixtures.ActiveGrant("user@example.com", agentID, fixtures.PlaceholderServiceID, nil)
grant1.ID == grant2.ID  // false: different UUIDs
```

## Summary

| Fixture | Type | Deterministic | Use Case |
|---------|------|---|---|
| DefaultPrincipal | Principal | Yes | Default test user |
| AnotherPrincipal | Principal | Yes | Alternative user |
| AdminPrincipal | Principal | Yes | Admin user |
| ValidAgent | Agent | No (UUID) | Basic agent |
| AnotherAgent | Agent | No (UUID) | Alternative agent |
| AgentWithClientID | Agent | No (UUID) | Known client ID |
| AgentWithURLs | Agent | No (UUID) | With documentation URLs |
| ActiveGrant | Grant | No (UUID) | Active permission |
| ExpiredGrant | Grant | No (UUID) | Expired permission |
| GrantExpiringIn | Grant | No (UUID) | Custom expiration |
| IndefiniteGrant | Grant | No (UUID) | Permanent permission |
| GrantWithMultipleServices | Grant | No (UUID) | Multiple OAuth2 services |
| GrantWithService | Grant | No (UUID) | Single service with custom scopes |
| DefaultOAuth2Config | Config | Yes | Default test config |
| OAuth2ConfigWithUpstream | Config | Yes | Custom upstream URL |
| OAuth2ConfigWithTimeout | Config | Yes | Custom timeout |
| OAuth2ConfigWithLogLevel | Config | Yes | Custom log level |
| OAuth2ConfigWithPublicURL | Config | Yes | Custom public URL |
