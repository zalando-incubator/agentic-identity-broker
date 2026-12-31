package fixtures

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const agentGrantPlatformOrigin = "https://platform.example.com"

// AgentSelfGrantCast names the shared cast of the agent-grant example journeys.
type AgentSelfGrantCast struct {
	AgentID     id.AgentID
	PlatformID  id.ServiceID
	AccountID   id.ServiceAccountID
	GroupID     id.CapabilityGroupID
	ReaderID    id.PermissionSetID
	OperatorID  id.PermissionSetID
	ReadID      id.CapabilityID
	WriteID     id.CapabilityID
	DriveReadID id.CapabilityID
}

// AgentGrantAdmin sends requests through the suite's production admin server.
type AgentGrantAdmin interface {
	DirectRequest(method, path, principal string, headers map[string]string, body io.Reader) (*http.Response, error)
}

// SeedAgentSelfGrantCast creates independent fixtures through the Admin API, without a grant or link.
func SeedAgentSelfGrantCast(admin AgentGrantAdmin, principal string) (*AgentSelfGrantCast, error) {
	c := &AgentSelfGrantCast{}
	if err := seedAgentGrantObject(admin, principal, "/api/services", AgentGrantPlatformBody(), &struct {
		ID *id.ServiceID `json:"id"`
	}{&c.PlatformID}); err != nil {
		return nil, err
	}
	accountPath := "/api/services/" + c.PlatformID.String() + "/service-accounts"
	if err := seedAgentGrantObject(admin, principal, accountPath, ServiceAccountCreateBody("platform-triage", []string{"read", "write", "drive"}, ServiceAccountTokenT1()), &struct {
		ID *id.ServiceAccountID `json:"id"`
	}{&c.AccountID}); err != nil {
		return nil, err
	}
	group := CapabilityGroupBody{
		CanonicalID: "platform", Name: "Platform", Description: "Platform capabilities",
		Capabilities: []CapabilityBody{
			NewCapabilityBody("platform-read", "Read", "Read platform issues", true, c.PlatformID.String(), "read"),
			NewCapabilityBody("platform-write", "Write", "Write platform issues", false, c.PlatformID.String(), "write"),
			NewCapabilityBody("platform-drive-read", "Drive-read", "Read platform drive", true, c.PlatformID.String(), "drive.readonly"),
		},
	}
	var created CapabilityGroupResponseBody
	if err := seedAgentGrantObject(admin, principal, "/api/capability-groups", group, &created); err != nil {
		return nil, err
	}
	var err error
	c.GroupID, err = id.ParseCapabilityGroupID(created.ID)
	if err != nil {
		return nil, err
	}
	for _, capability := range created.Capabilities {
		capabilityID, err := id.ParseCapabilityID(capability.ID)
		if err != nil {
			return nil, err
		}
		switch capability.CanonicalID {
		case "platform-read":
			c.ReadID = capabilityID
		case "platform-write":
			c.WriteID = capabilityID
		case "platform-drive-read":
			c.DriveReadID = capabilityID
		}
	}
	if c.ReadID.IsZero() || c.WriteID.IsZero() || c.DriveReadID.IsZero() {
		return nil, fmt.Errorf("platform group response is missing shared capabilities")
	}
	reader := PermissionSetBody{CanonicalID: "reader", Name: "Reader", Description: "Read platform issues", Capabilities: []CapabilityEntryBody{Mandatory(c.ReadID.String())}}
	if err := seedAgentGrantObject(admin, principal, "/api/permission-sets", reader, &struct {
		ID *id.PermissionSetID `json:"id"`
	}{&c.ReaderID}); err != nil {
		return nil, err
	}
	operator := PermissionSetBody{CanonicalID: "operator", Name: "Operator", Description: "Operate platform issues", Capabilities: []CapabilityEntryBody{Mandatory(c.ReadID.String()), Optional(c.WriteID.String())}}
	if err := seedAgentGrantObject(admin, principal, "/api/permission-sets", operator, &struct {
		ID *id.PermissionSetID `json:"id"`
	}{&c.OperatorID}); err != nil {
		return nil, err
	}
	if err := seedAgentGrantObject(admin, principal, "/api/agents", c.AgentDefinition(nil), &struct {
		ID *id.AgentID `json:"id"`
	}{&c.AgentID}); err != nil {
		return nil, err
	}
	return c, nil
}

// AgentDefinition returns a replacement definition; nil links omit the link member.
func (c *AgentSelfGrantCast) AgentDefinition(links map[string]string) map[string]any {
	body := map[string]any{
		"display_name": "Triage bot", "description": "Triages platform issues", "external_id": "platform/triage-bot",
		"permission_sets": []AgentPermissionSetBody{
			{PermissionSetID: c.ReaderID.String(), RequirementType: "mandatory"},
			{PermissionSetID: c.OperatorID.String(), RequirementType: "optional"},
		},
	}
	if links != nil {
		body["service_account_links"] = links
	}
	return body
}

// AgentGrantPlatformBody disables discovery so shared-cast setup makes no provider request.
func AgentGrantPlatformBody() map[string]any {
	scopes := make([]map[string]string, 0, 4)
	for _, scope := range []string{"read", "write", "drive", "drive.readonly"} {
		scopes = append(scopes, map[string]string{"scope_value": scope, "description": "Platform " + scope})
	}
	return map[string]any{
		"canonical_id": "platform", "display_name": "Platform", "credential": map[string]any{"client_id": "platform-client", "token_endpoint_auth_method": "none"},
		"issuer_uri": agentGrantPlatformOrigin, "discovery": map[string]bool{"enable_discovery": false},
		"endpoints": map[string]string{"token_endpoint": agentGrantPlatformOrigin + "/token", "authorize_endpoint": agentGrantPlatformOrigin + "/authorize"},
		"scopes":    scopes,
	}
}

func seedAgentGrantObject(admin AgentGrantAdmin, principal, path string, body, target any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	response, err := admin.DirectRequest(http.MethodPost, path, principal, map[string]string{"Content-Type": "application/json"}, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusCreated {
		return fmt.Errorf("seed %s: expected 201, got %d", path, response.StatusCode)
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if len(envelope.Data) > 0 {
		raw = envelope.Data
	}
	return json.Unmarshal(raw, target)
}
