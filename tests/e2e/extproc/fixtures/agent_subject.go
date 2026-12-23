package fixtures

import (
	"net/http"
	"strconv"
)

// Shared cast of specs/20261218-123735-agent-token-exchange/spec.md, as the broker states it in
// permits and exchange responses (api/enduser/openapi.yaml 3.1.0). All values are synthetic;
// ExtProc forwards subject tokens and exchanged tokens without parsing them.
const (
	AgentSubjectResource          = "https://mcp.platform.example.com/issues"
	AgentSubjectTriageID          = "550e8400-e29b-41d4-a716-446655440000"
	AgentSubjectPlannerID         = "550e8400-e29b-41d4-a716-446655440001"
	AgentSubjectUngrantedID       = "550e8400-e29b-41d4-a716-446655440009"
	AgentSubjectPlatformServiceID = "880e8400-e29b-41d4-a716-446655440010"
	AgentSubjectReaderSetID       = "770e8400-e29b-41d4-a716-446655440001"
	AgentSubjectOperatorSetID     = "770e8400-e29b-41d4-a716-446655440002"
	AgentSubjectReadCapabilityID  = "660e8400-e29b-41d4-a716-446655440001"
	AgentSubjectWriteCapabilityID = "660e8400-e29b-41d4-a716-446655440002"
	AgentSubjectTriageGrantID     = "aa0e8400-e29b-41d4-a716-446655440030"
	AgentSubjectPlannerGrantID    = "aa0e8400-e29b-41d4-a716-446655440031"
	AgentSubjectHumanGrantID      = "aa0e8400-e29b-41d4-a716-446655440040"
	AgentSubjectHuman             = "alex@example.com"
	AgentSubjectGrantUpdatedAt    = "2026-12-18T09:00:00Z"

	AgentSubjectTriageSelfToken    = "synthetic-self-token-triage"    // #nosec G101 -- synthetic subject token, not a credential.
	AgentSubjectPlannerSelfToken   = "synthetic-self-token-planner"   // #nosec G101 -- synthetic subject token, not a credential.
	AgentSubjectUngrantedSelfToken = "synthetic-self-token-ungranted" // #nosec G101 -- synthetic subject token, not a credential.
	AgentSubjectHumanToken         = "synthetic-human-token-alex"     // #nosec G101 -- synthetic subject token, not a credential.

	AgentSubjectTriageJWT    = "synthetic-stored-jwt-triage-v1"  // #nosec G101 -- synthetic stored JWT marker, not a credential.
	AgentSubjectPlannerJWT   = "synthetic-stored-jwt-planner-v1" // #nosec G101 -- synthetic stored JWT marker, not a credential.
	AgentSubjectHumanSession = "synthetic-provider-alex-session" // #nosec G101 -- synthetic provider token, not a credential.

	AgentSubjectPolicyDenial = "the grant does not allow this tool for this subject"
)

// AgentSubjectPermitReply returns the agent permit of Journey 1 step 2 for the agent with the
// given grant version and capabilities: read only for triage-bot, read and write for planner-bot.
func AgentSubjectPermitReply(agentID string, version, maxAge int) ContractReply {
	canonical, grantID, scopes, sets, capabilities := "triage-bot", AgentSubjectTriageGrantID, []string{"read"}, []any{readerSet("read")}, []any{readCapability()}
	if agentID == AgentSubjectPlannerID {
		canonical, grantID, scopes = "planner-bot", AgentSubjectPlannerGrantID, []string{"read", "write"}
		sets = []any{readerSet("read"), operatorSet("read", "write")}
		capabilities = []any{readCapability(), writeCapability()}
	}
	return ContractReply{Status: http.StatusOK, CacheControl: cacheControl(maxAge), Body: map[string]any{
		"decision": true,
		"context": map[string]any{
			"subject_category":     "agent",
			"agent":                map[string]any{"id": agentID, "canonical_id": canonical},
			"resource":             platformResource(scopes...),
			"grant":                map[string]any{"id": grantID, "version": version, "updated_at": AgentSubjectGrantUpdatedAt},
			"permission_sets":      sets,
			"granted_capabilities": capabilities,
		},
	}}
}

// AgentSubjectHumanPermitReply returns alex's permit for planner-bot with both capabilities.
func AgentSubjectHumanPermitReply() ContractReply {
	return ContractReply{Status: http.StatusOK, CacheControl: cacheControl(60), Body: map[string]any{
		"decision": true,
		"context": map[string]any{
			"subject_category":     "human",
			"subject":              map[string]any{"id": AgentSubjectHuman},
			"agent":                map[string]any{"id": AgentSubjectPlannerID, "canonical_id": "planner-bot"},
			"resource":             platformResource("read", "write"),
			"grant":                map[string]any{"id": AgentSubjectHumanGrantID, "updated_at": AgentSubjectGrantUpdatedAt},
			"permission_sets":      []any{readerSet("read"), operatorSet("read", "write")},
			"granted_capabilities": []any{readCapability(), writeCapability()},
		},
	}}
}

// AgentSubjectDenialReply returns an agent denial of the delegation check (example
// agent-denial-grant-missing).
func AgentSubjectDenialReply(code string) ContractReply {
	return ContractReply{Status: http.StatusOK, CacheControl: "no-store", Body: map[string]any{
		"decision": false,
		"context":  map[string]any{"subject_category": "agent", "reason_admin": map[string]any{"code": code}},
	}}
}

// AgentSubjectExchangeReply returns the agent-subject exchange of Journey 1 step 2.
func AgentSubjectExchangeReply(agentID, storedJWT string) ContractReply {
	return ContractReply{Status: http.StatusOK, Body: map[string]any{ // #nosec G101 -- broker-double reply carrying a fake test token, not a credential.
		"access_token":            storedJWT,
		"token_type":              "Bearer",
		"issued_token_type":       "urn:ietf:params:oauth:token-type:access_token",
		"expires_in":              2642395,
		"granted_permission_sets": AgentSubjectGrantedPermissionSets(agentID),
		"agent_id":                agentID,
		"subject_category":        "agent",
	}}
}

// AgentSubjectHumanExchangeReply returns alex's exchange for planner-bot.
func AgentSubjectHumanExchangeReply() ContractReply {
	return ContractReply{Status: http.StatusOK, Body: map[string]any{ // #nosec G101 -- broker-double reply carrying a fake test token, not a credential.
		"access_token":            AgentSubjectHumanSession,
		"token_type":              "Bearer",
		"issued_token_type":       "urn:ietf:params:oauth:token-type:access_token",
		"expires_in":              3600,
		"granted_permission_sets": AgentSubjectGrantedPermissionSets(AgentSubjectPlannerID),
		"principal":               AgentSubjectHuman,
		"agent_id":                AgentSubjectPlannerID,
		"subject_category":        "human",
	}}
}

// AgentSubjectRefusalReply returns an agent-subject exchange denial (contracts/enduser-api.md § 2.2).
func AgentSubjectRefusalReply(description string) ContractReply {
	return ContractReply{Status: http.StatusForbidden, Body: map[string]any{
		"error": "access_denied", "error_description": description, "subject_category": "agent",
	}}
}

// AgentSubjectGrantedPermissionSets returns the deprecated granted_permission_sets of an agent:
// Platform reader for triage-bot, both sets for planner-bot.
func AgentSubjectGrantedPermissionSets(agentID string) map[string]any {
	sets := map[string]any{AgentSubjectReaderSetID: []any{AgentSubjectPlatformServiceID}}
	if agentID == AgentSubjectPlannerID {
		sets[AgentSubjectOperatorSetID] = []any{AgentSubjectPlatformServiceID}
	}
	return sets
}

// ContractReply is one broker answer: a status, an optional Cache-Control value and a JSON body.
type ContractReply struct {
	Status       int
	CacheControl string
	Body         any
}

func cacheControl(maxAge int) string {
	return "private, max-age=" + strconv.Itoa(maxAge)
}

func platformResource(scopes ...string) map[string]any {
	return map[string]any{"service_id": AgentSubjectPlatformServiceID, "canonical_id": "platform", "resource_uri": AgentSubjectResource, "scopes": scopes}
}

func readerSet(scopes ...string) map[string]any {
	return permissionSet(AgentSubjectReaderSetID, "platform-reader", scopes...)
}

func operatorSet(scopes ...string) map[string]any {
	return permissionSet(AgentSubjectOperatorSetID, "platform-operator", scopes...)
}

func permissionSet(id, canonical string, scopes ...string) map[string]any {
	return map[string]any{"id": id, "canonical_id": canonical, "services": []any{
		map[string]any{"id": AgentSubjectPlatformServiceID, "canonical_id": "platform", "scopes": scopes},
	}}
}

func readCapability() map[string]any {
	return map[string]any{"id": AgentSubjectReadCapabilityID, "canonical_id": "platform-read"}
}

func writeCapability() map[string]any {
	return map[string]any{"id": AgentSubjectWriteCapabilityID, "canonical_id": "platform-write"}
}
