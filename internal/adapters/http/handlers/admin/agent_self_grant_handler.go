package admin

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

type agentGrantLifecycle interface {
	Get(context.Context, string) (*consent.AgentGrantView, error)
	Replace(context.Context, string, []storage.GrantedPermissionSetEntry, *time.Time, *storage.GrantRevision) (*consent.AgentGrantView, bool, error)
	Delete(context.Context, string, *storage.GrantRevision) error
}

type agentGrantPermissionSetReferences interface {
	ResolveID(context.Context, string) (id.PermissionSetID, error)
}

type agentGrantCapabilityReferences interface {
	ResolveCapabilityID(context.Context, string) (id.CapabilityID, error)
}

// AgentSelfGrantHandler is the administrative self-grant HTTP scaffold.
type AgentSelfGrantHandler struct {
	service      agentGrantLifecycle
	sets         agentGrantPermissionSetReferences
	capabilities agentGrantCapabilityReferences
	logger       *slog.Logger
}

func NewAgentSelfGrantHandler(service agentGrantLifecycle) *AgentSelfGrantHandler {
	return &AgentSelfGrantHandler{service: service}
}

// WithReferences supplies domain reference resolution for request identifiers.
func (h *AgentSelfGrantHandler) WithReferences(sets agentGrantPermissionSetReferences, capabilities agentGrantCapabilityReferences) *AgentSelfGrantHandler {
	h.sets, h.capabilities = sets, capabilities
	return h
}

// WithLogger supplies the operational diagnostic logger.
func (h *AgentSelfGrantHandler) WithLogger(logger *slog.Logger) *AgentSelfGrantHandler {
	h.logger = logger
	return h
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
