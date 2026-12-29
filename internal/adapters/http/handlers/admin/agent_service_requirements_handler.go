package admin

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

type agentServiceRequirements interface {
	ResolveID(context.Context, string) (id.AgentID, error)
	Get(context.Context, id.AgentID) (*storage.Agent, error)
	ListServiceRequirements(context.Context, id.AgentID) ([]storage.ServiceRequirement, error)
	GetServiceRequirement(context.Context, id.AgentID, id.ServiceID) (*storage.ServiceRequirement, error)
	AddServiceRequirement(context.Context, id.AgentID, storage.ServiceRequirement) (*agents.ServiceRequirementChange, error)
	SetServiceRequirement(context.Context, id.AgentID, storage.ServiceRequirement) (*agents.ServiceRequirementChange, error)
	RemoveServiceRequirement(context.Context, id.AgentID, id.ServiceID) (*agents.ServiceRequirementChange, error)
}

type requiredServices interface {
	ResolveID(context.Context, string) (id.ServiceID, error)
	GetWithoutSecret(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
	GetByIDsWithoutSecrets(context.Context, []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error)
}

// AgentServiceRequirementsHandler exposes the service requirements of one agent, one service at a
// time.
type AgentServiceRequirementsHandler struct {
	agents   agentServiceRequirements
	services requiredServices
	logger   *slog.Logger
}

func NewAgentServiceRequirementsHandler(agents agentServiceRequirements, services requiredServices, logger *slog.Logger) *AgentServiceRequirementsHandler {
	return &AgentServiceRequirementsHandler{agents: agents, services: services, logger: logger}
}

func (h *AgentServiceRequirementsHandler) List(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}

func (h *AgentServiceRequirementsHandler) Get(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}

func (h *AgentServiceRequirementsHandler) Add(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}

func (h *AgentServiceRequirementsHandler) Set(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}

func (h *AgentServiceRequirementsHandler) Remove(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNotImplemented)
}
