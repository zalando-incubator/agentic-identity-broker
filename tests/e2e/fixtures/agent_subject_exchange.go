package fixtures

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// Values of the shared cast of specs/20261218-123735-agent-token-exchange/spec.md. All tokens are
// synthetic.
const (
	AgentSubjectPlatformResource = "https://mcp.platform.example.com/issues"
	AgentSubjectWikiResource     = "https://mcp.wiki.example.com/pages"
	AgentSubjectStoredJWTIssuer  = "https://idp.example.com"          // #nosec G101 -- synthetic JWT issuer URL, not a credential.
	AgentSubjectStoredJWTAud     = "https://mcp.platform.example.com" // #nosec G101 -- synthetic JWT audience URL, not a credential.
	AgentSubjectPlannerRedirect  = "https://planner.example.com/callback"
	AgentSubjectHumanPrincipal   = "alex@example.com"                      // The human of the shared cast.
	AgentSubjectHumanSession     = "SYNTHETIC_PROVIDER_TOKEN_ALEX_SESSION" // #nosec G101 -- synthetic provider token, not a credential.
	agentSubjectStoredJWTKeyID   = "2026-11"
	agentSubjectPlatformOrigin   = "https://platform.example.com"
	agentSubjectWikiOrigin       = "https://wiki.example.com"
)

// AgentSubjectExchangeCast names the objects of the shared cast, seeded through the Admin API.
// It holds the stored JWT of each account as submitted, so a test can compare it byte for byte.
type AgentSubjectExchangeCast struct {
	TriageID         id.AgentID
	PlannerID        id.AgentID
	PlatformID       id.ServiceID
	TriageAccountID  id.ServiceAccountID
	PlannerAccountID id.ServiceAccountID
	GroupID          id.CapabilityGroupID
	ReadID           id.CapabilityID
	WriteID          id.CapabilityID
	ReaderID         id.PermissionSetID
	OperatorID       id.PermissionSetID
	TriageJWT        string
	PlannerJWT       string
}

// AgentSubjectWiki names the second service of Journey 3 step 4: a capability wiki-read, optional
// in Platform reader, and the only account of the service, which no agent links.
type AgentSubjectWiki struct {
	ServiceID id.ServiceID
	AccountID id.ServiceAccountID
	GroupID   id.CapabilityGroupID
	ReadID    id.CapabilityID
	JWT       string
}

// AgentSubjectGrantEntry is one entry of an Admin API self-grant body.
type AgentSubjectGrantEntry struct {
	PermissionSetID      string   `json:"permission_set_id"`
	GrantedCapabilityIDs []string `json:"granted_capability_ids"`
}

// AgentSubjectGrantBody is an Admin API self-grant PUT body.
type AgentSubjectGrantBody struct {
	GrantedPermissionSets []AgentSubjectGrantEntry `json:"granted_permission_sets"`
	ValidUntil            *time.Time               `json:"valid_until,omitempty"`
}

// AgentSubjectStoredJWT signs a synthetic stored JWT with a fresh P-256 key that nothing in the
// broker trusts. The claims follow the cast: issuer idp.example.com, the platform MCP audience,
// and the given sub, scope and exp.
func AgentSubjectStoredJWT(sub, scope string, exp time.Time) string {
	claims := agentSubjectStoredClaims(sub, scope)
	claims["exp"] = exp.Unix()
	return SignedServiceAccountToken(agentSubjectStoredJWTKeyID, claims)
}

// AgentSubjectStoredJWTWithoutExp signs a synthetic stored JWT that states no exp.
func AgentSubjectStoredJWTWithoutExp(sub, scope string) string {
	return SignedServiceAccountToken(agentSubjectStoredJWTKeyID, agentSubjectStoredClaims(sub, scope))
}

func agentSubjectStoredClaims(sub, scope string) map[string]any {
	return map[string]any{
		"iss":   AgentSubjectStoredJWTIssuer,
		"sub":   sub,
		"aud":   AgentSubjectStoredJWTAud,
		"scope": scope,
		"iat":   time.Now().Unix(),
	}
}

// SeedAgentSubjectExchangeCast creates the shared cast through the Admin API: the platform
// service with its protected resource, the two accounts, the platform capability group, the two
// permission sets, triage-bot and planner-bot with their links, and both agent grants.
func SeedAgentSubjectExchangeCast(admin AgentGrantAdmin, principal string) (*AgentSubjectExchangeCast, error) {
	c := &AgentSubjectExchangeCast{
		TriageJWT:  AgentSubjectStoredJWT("triage-bot", "read", time.Now().Add(31*24*time.Hour)),
		PlannerJWT: AgentSubjectStoredJWT("planner-bot", "read write", time.Now().Add(31*24*time.Hour)),
	}
	if err := seedAgentGrantObject(admin, principal, "/api/services", agentSubjectServiceBody("platform", "Platform", agentSubjectPlatformOrigin, AgentSubjectPlatformResource, "read", "write"), &struct {
		ID *id.ServiceID `json:"id"`
	}{&c.PlatformID}); err != nil {
		return nil, err
	}
	var err error
	if c.TriageAccountID, err = SeedAgentSubjectAccount(admin, principal, c.PlatformID, "platform-triage-bot", []string{"read"}, c.TriageJWT); err != nil {
		return nil, err
	}
	if c.PlannerAccountID, err = SeedAgentSubjectAccount(admin, principal, c.PlatformID, "platform-planner-bot", []string{"read", "write"}, c.PlannerJWT); err != nil {
		return nil, err
	}
	var group CapabilityGroupResponseBody
	if err := seedAgentGrantObject(admin, principal, "/api/capability-groups", CapabilityGroupBody{
		CanonicalID: "platform", Name: "Platform", Description: "Company platform issues",
		Capabilities: []CapabilityBody{
			NewCapabilityBody("platform-read", "Read issues", "Read platform issues", true, c.PlatformID.String(), "read"),
			NewCapabilityBody("platform-write", "Write issues", "Change platform issues", false, c.PlatformID.String(), "write"),
		},
	}, &group); err != nil {
		return nil, err
	}
	if c.GroupID, err = id.ParseCapabilityGroupID(group.ID); err != nil {
		return nil, err
	}
	if c.ReadID, err = id.ParseCapabilityID(group.CapabilityID("platform-read")); err != nil {
		return nil, err
	}
	if c.WriteID, err = id.ParseCapabilityID(group.CapabilityID("platform-write")); err != nil {
		return nil, err
	}
	if err := seedAgentGrantObject(admin, principal, "/api/permission-sets", c.ReaderBody(), &struct {
		ID *id.PermissionSetID `json:"id"`
	}{&c.ReaderID}); err != nil {
		return nil, err
	}
	if err := seedAgentGrantObject(admin, principal, "/api/permission-sets", PermissionSetBody{
		CanonicalID: "platform-operator", Name: "Platform operator", Description: "Operate platform issues",
		Capabilities: []CapabilityEntryBody{Mandatory(c.ReadID.String()), Optional(c.WriteID.String())},
	}, &struct {
		ID *id.PermissionSetID `json:"id"`
	}{&c.OperatorID}); err != nil {
		return nil, err
	}
	if err := seedAgentGrantObject(admin, principal, "/api/agents", c.TriageDefinition(c.TriageLinks()), &struct {
		ID *id.AgentID `json:"id"`
	}{&c.TriageID}); err != nil {
		return nil, err
	}
	if err := seedAgentGrantObject(admin, principal, "/api/agents", c.PlannerDefinition(c.PlannerLinks()), &struct {
		ID *id.AgentID `json:"id"`
	}{&c.PlannerID}); err != nil {
		return nil, err
	}
	if err := PutAgentSubjectGrant(admin, principal, c.TriageID, c.TriageGrant()); err != nil {
		return nil, err
	}
	if err := PutAgentSubjectGrant(admin, principal, c.PlannerID, c.PlannerGrant()); err != nil {
		return nil, err
	}
	return c, nil
}

// SeedAgentSubjectAccount creates a jwt_bearer service account with a signed_jwt credential.
func SeedAgentSubjectAccount(admin AgentGrantAdmin, principal string, serviceID id.ServiceID, canonicalID string, ceiling []string, jwt string) (id.ServiceAccountID, error) {
	var accountID id.ServiceAccountID
	err := seedAgentGrantObject(admin, principal, "/api/services/"+serviceID.String()+"/service-accounts", ServiceAccountCreateBody(canonicalID, ceiling, jwt), &struct {
		ID *id.ServiceAccountID `json:"id"`
	}{&accountID})
	return accountID, err
}

// SeedAgentSubjectAgent creates an agent that declares Platform reader as mandatory and links
// the platform service to the given account.
func (c *AgentSubjectExchangeCast) SeedAgentSubjectAgent(admin AgentGrantAdmin, principal, name string, accountID id.ServiceAccountID) (id.AgentID, error) {
	definition := c.TriageDefinition(map[string]string{c.PlatformID.String(): accountID.String()})
	definition["display_name"] = name
	definition["external_id"] = "platform/" + name
	var agentID id.AgentID
	err := seedAgentGrantObject(admin, principal, "/api/agents", definition, &struct {
		ID *id.AgentID `json:"id"`
	}{&agentID})
	return agentID, err
}

// SeedWiki creates the wiki service of Journey 3 step 4 with its only account, the capability
// wiki-read, and adds wiki-read to Platform reader as optional. It changes no agent or grant.
func (c *AgentSubjectExchangeCast) SeedWiki(admin AgentGrantAdmin, principal string) (*AgentSubjectWiki, error) {
	w := &AgentSubjectWiki{JWT: AgentSubjectStoredJWT("wiki-reader", "read", time.Now().Add(31*24*time.Hour))}
	if err := seedAgentGrantObject(admin, principal, "/api/services", agentSubjectServiceBody("wiki", "Wiki", agentSubjectWikiOrigin, AgentSubjectWikiResource, "read"), &struct {
		ID *id.ServiceID `json:"id"`
	}{&w.ServiceID}); err != nil {
		return nil, err
	}
	var err error
	if w.AccountID, err = SeedAgentSubjectAccount(admin, principal, w.ServiceID, "wiki-only", []string{"read"}, w.JWT); err != nil {
		return nil, err
	}
	var group CapabilityGroupResponseBody
	if err := seedAgentGrantObject(admin, principal, "/api/capability-groups", CapabilityGroupBody{
		CanonicalID: "wiki", Name: "Wiki", Description: "Company wiki pages",
		Capabilities: []CapabilityBody{NewCapabilityBody("wiki-read", "Read pages", "Read wiki pages", true, w.ServiceID.String(), "read")},
	}, &group); err != nil {
		return nil, err
	}
	if w.GroupID, err = id.ParseCapabilityGroupID(group.ID); err != nil {
		return nil, err
	}
	if w.ReadID, err = id.ParseCapabilityID(group.CapabilityID("wiki-read")); err != nil {
		return nil, err
	}
	reader := c.ReaderBody()
	reader.Capabilities = append(reader.Capabilities, Optional(w.ReadID.String()))
	return w, agentSubjectAdminWrite(admin, principal, http.MethodPut, "/api/permission-sets/"+c.ReaderID.String(), reader)
}

// ReaderBody returns the Platform reader set: platform-read, mandatory.
func (c *AgentSubjectExchangeCast) ReaderBody() PermissionSetBody {
	return PermissionSetBody{
		CanonicalID: "platform-reader", Name: "Platform reader", Description: "Read platform issues",
		Capabilities: []CapabilityEntryBody{Mandatory(c.ReadID.String())},
	}
}

// PlatformGroupBody returns the platform capability group as a replacement that keeps both
// capability identities, with the given scopes for platform-read.
func (c *AgentSubjectExchangeCast) PlatformGroupBody(readScopes ...string) CapabilityGroupBody {
	read := NewCapabilityBody("platform-read", "Read issues", "Read platform issues", true, c.PlatformID.String(), readScopes...)
	read.ID = ptr.To(c.ReadID.String())
	write := NewCapabilityBody("platform-write", "Write issues", "Change platform issues", false, c.PlatformID.String(), "write")
	write.ID = ptr.To(c.WriteID.String())
	return CapabilityGroupBody{CanonicalID: "platform", Name: "Platform", Description: "Company platform issues", Capabilities: []CapabilityBody{read, write}}
}

// TriageLinks returns triage-bot's links: platform to platform-triage-bot.
func (c *AgentSubjectExchangeCast) TriageLinks() map[string]string {
	return map[string]string{c.PlatformID.String(): c.TriageAccountID.String()}
}

// PlannerLinks returns planner-bot's links: platform to platform-planner-bot.
func (c *AgentSubjectExchangeCast) PlannerLinks() map[string]string {
	return map[string]string{c.PlatformID.String(): c.PlannerAccountID.String()}
}

// TriageDefinition returns triage-bot's replacement definition: Platform reader, mandatory.
func (c *AgentSubjectExchangeCast) TriageDefinition(links map[string]string, extra ...AgentPermissionSetBody) map[string]any {
	return agentSubjectDefinition("Triage bot", "platform/triage-bot", links,
		append([]AgentPermissionSetBody{{PermissionSetID: c.ReaderID.String(), RequirementType: "mandatory"}}, extra...))
}

// PlannerDefinition returns planner-bot's replacement definition: Platform reader, mandatory, and
// Platform operator, optional, with the given operator capability entries (nil: every
// capability of the set). Its redirect URI lets a human authorize it.
func (c *AgentSubjectExchangeCast) PlannerDefinition(links map[string]string, operatorCapabilities ...CapabilityEntryBody) map[string]any {
	body := agentSubjectDefinition("Planner bot", "platform/planner-bot", links, []AgentPermissionSetBody{
		{PermissionSetID: c.ReaderID.String(), RequirementType: "mandatory"},
		{PermissionSetID: c.OperatorID.String(), RequirementType: "optional", Capabilities: operatorCapabilities},
	})
	body["redirect_uris"] = []string{AgentSubjectPlannerRedirect}
	return body
}

// TriageGrant returns triage-bot's agent grant: Platform reader with platform-read.
func (c *AgentSubjectExchangeCast) TriageGrant() AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{
		{PermissionSetID: c.ReaderID.String(), GrantedCapabilityIDs: []string{c.ReadID.String()}},
	}}
}

// PlannerGrant returns planner-bot's agent grant: Platform reader and Platform operator with
// both capabilities.
func (c *AgentSubjectExchangeCast) PlannerGrant() AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{
		{PermissionSetID: c.ReaderID.String(), GrantedCapabilityIDs: []string{c.ReadID.String()}},
		{PermissionSetID: c.OperatorID.String(), GrantedCapabilityIDs: []string{c.ReadID.String(), c.WriteID.String()}},
	}}
}

// PlannerReadOnlyGrant returns planner-bot's agent grant with Platform reader only.
func (c *AgentSubjectExchangeCast) PlannerReadOnlyGrant() AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{
		{PermissionSetID: c.ReaderID.String(), GrantedCapabilityIDs: []string{c.ReadID.String()}},
	}}
}

// HumanConsentBody returns alex's End-User consent for planner-bot: both platform sets.
func (c *AgentSubjectExchangeCast) HumanConsentBody() map[string]any {
	return map[string]any{"granted_permission_sets": map[string][]string{
		c.ReaderID.String():   {c.PlatformID.String()},
		c.OperatorID.String(): {c.PlatformID.String()},
	}}
}

// PutAgentSubjectGrant replaces an agent's self-grant without a precondition.
func PutAgentSubjectGrant(admin AgentGrantAdmin, principal string, agentID id.AgentID, grant AgentSubjectGrantBody) error {
	return agentSubjectAdminWrite(admin, principal, http.MethodPut, "/api/agents/"+agentID.String()+"/self-grant", grant)
}

func agentSubjectDefinition(name, externalID string, links map[string]string, sets []AgentPermissionSetBody) map[string]any {
	body := map[string]any{
		"display_name": name, "description": name + " of the platform team", "external_id": externalID,
		"permission_sets": sets,
	}
	if links != nil {
		body["service_account_links"] = links
	}
	return body
}

// agentSubjectServiceBody disables discovery so setup makes no provider request.
func agentSubjectServiceBody(canonicalID, name, origin, resource string, scopes ...string) map[string]any {
	scopeBodies := make([]map[string]string, 0, len(scopes))
	for _, scope := range scopes {
		scopeBodies = append(scopeBodies, map[string]string{"scope_value": scope, "description": name + " " + scope})
	}
	return map[string]any{
		"canonical_id": canonicalID, "display_name": name, "credential": map[string]any{"client_id": canonicalID + "-client", "token_endpoint_auth_method": "none"},
		"issuer_uri": origin, "discovery": map[string]bool{"enable_discovery": false},
		"endpoints":           map[string]string{"token_endpoint": origin + "/token", "authorize_endpoint": origin + "/authorize"},
		"scopes":              scopeBodies,
		"protected_resources": []string{resource},
	}
}

func agentSubjectAdminWrite(admin AgentGrantAdmin, principal, method, path string, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	response, err := admin.DirectRequest(method, path, principal, map[string]string{"Content-Type": "application/json"}, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(response.Body)
		return fmt.Errorf("%s %s: expected 200 or 201, got %d: %s", method, path, response.StatusCode, raw)
	}
	return nil
}
