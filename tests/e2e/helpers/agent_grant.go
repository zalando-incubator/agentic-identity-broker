package helpers

import (
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
)

// AgentGrant is the representation of an agent grant in the Admin API.
type AgentGrant struct {
	ID                     string              `json:"id"`
	AgentID                string              `json:"agent_id"`
	PermissionSets         []string            `json:"permission_sets"`
	GrantedPermissionSets  map[string][]string `json:"granted_permission_sets"`
	ServiceAccountBindings map[string]string   `json:"service_account_bindings"`
	ValidUntil             *string             `json:"valid_until"`
	CreatedAt              string              `json:"created_at"`
	UpdatedAt              string              `json:"updated_at"`
}

// ServiceAccountBoundConflict is the 409 body of a refused service-account delete.
type ServiceAccountBoundConflict struct {
	Error         string   `json:"error"`
	Message       string   `json:"message"`
	BoundByAgents []string `json:"bound_by_agents"`
}

// AgentGrant decodes the body as one agent grant.
func (c CapturedResponse) AgentGrant() (AgentGrant, error) {
	var grant AgentGrant
	err := strictDecode(c.Body, &grant)
	return grant, err
}

// BoundConflict decodes the body as the bound-account conflict.
func (c CapturedResponse) BoundConflict() (ServiceAccountBoundConflict, error) {
	var conflict ServiceAccountBoundConflict
	err := strictDecode(c.Body, &conflict)
	return conflict, err
}

// AgentGrantPath returns the agent-grant path under an agent identifier (UUID or canonical ID).
func AgentGrantPath(agentRef string) string {
	return "/api/agents/" + agentRef + "/self-grant"
}

// PutAgentGrant writes an agent grant; If-Match is sent only when ifMatch is not empty.
func PutAgentGrant(server *bootstrap.TestServer, principal, agentRef, ifMatch string, body any) (CapturedResponse, error) {
	return ServiceAccountRequest(server, http.MethodPut, AgentGrantPath(agentRef), principal, ifMatch, body)
}

// GetAgentGrant reads an agent grant.
func GetAgentGrant(server *bootstrap.TestServer, principal, agentRef string) (CapturedResponse, error) {
	return ServiceAccountRequest(server, http.MethodGet, AgentGrantPath(agentRef), principal, "", nil)
}

// DeleteAgentGrant deletes an agent grant; If-Match is sent only when ifMatch is not empty.
func DeleteAgentGrant(server *bootstrap.TestServer, principal, agentRef, ifMatch string) (CapturedResponse, error) {
	return ServiceAccountRequest(server, http.MethodDelete, AgentGrantPath(agentRef), principal, ifMatch, nil)
}
