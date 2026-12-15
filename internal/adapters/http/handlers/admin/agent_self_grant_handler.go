package admin

import (
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
)

// AgentSelfGrantHandler is the administrative self-grant HTTP scaffold.
type AgentSelfGrantHandler struct {
	service *consent.AgentGrantService
}

func NewAgentSelfGrantHandler(service *consent.AgentGrantService) *AgentSelfGrantHandler {
	return &AgentSelfGrantHandler{service: service}
}

func (*AgentSelfGrantHandler) Get(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "agent self-grant is not implemented", http.StatusNotImplemented)
}

func (*AgentSelfGrantHandler) Replace(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "agent self-grant is not implemented", http.StatusNotImplemented)
}

func (*AgentSelfGrantHandler) Delete(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "agent self-grant is not implemented", http.StatusNotImplemented)
}
