package admin

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
)

// AgentGrantsHandler serves the agent grant of an agent at /api/agents/{agent-id}/self-grant.
// It parses input and maps results; every rule lives in consent.AgentGrantService.
type AgentGrantsHandler struct {
	grants *consent.AgentGrantService
	agents *agents.Service
	logger *slog.Logger
}

// NewAgentGrantsHandler creates the agent-grant handler.
func NewAgentGrantsHandler(grants *consent.AgentGrantService, agentService *agents.Service, logger *slog.Logger) *AgentGrantsHandler {
	if logger == nil {
		panic("admin.NewAgentGrantsHandler: logger must not be nil")
	}
	return &AgentGrantsHandler{grants: grants, agents: agentService, logger: logger}
}

// Get answers GET /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Get(w http.ResponseWriter, _ *http.Request) {
	h.writeError(w, http.StatusNotImplemented, "not implemented", "agent grants are not implemented")
}

// Put answers PUT /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Put(w http.ResponseWriter, _ *http.Request) {
	h.writeError(w, http.StatusNotImplemented, "not implemented", "agent grants are not implemented")
}

// Delete answers DELETE /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Delete(w http.ResponseWriter, _ *http.Request) {
	h.writeError(w, http.StatusNotImplemented, "not implemented", "agent grants are not implemented")
}

func (h *AgentGrantsHandler) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *AgentGrantsHandler) writeError(w http.ResponseWriter, status int, code, message string) {
	h.writeJSON(w, status, ErrorResponse{Error: code, Message: message})
}
