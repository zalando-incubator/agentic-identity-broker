package admin

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const maxServiceRequirementBody = 64 << 10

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

const (
	listRequirements  = "list"
	getRequirement    = "get"
	addRequirement    = "add"
	setRequirement    = "set"
	removeRequirement = "remove"
)

type requirementRejection string

const (
	requirementInvalidBody     requirementRejection = "invalid_body"
	requirementAgentNotFound   requirementRejection = "agent_not_found"
	requirementServiceNotFound requirementRejection = "service_not_found"
	requirementServiceMismatch requirementRejection = "service_mismatch"
	requirementExists          requirementRejection = "requirement_exists"
	requirementNotFound        requirementRejection = "requirement_not_found"
	requirementRuleViolation   requirementRejection = "rule_violation"
)

// requirementRequestError is a rejection with its response. message can contain request values, so
// it is never logged.
type requirementRequestError struct {
	status  int
	reason  requirementRejection
	code    string
	message string
}

func (e *requirementRequestError) Error() string { return string(e.reason) }

var (
	errRequirementAgent = &requirementRequestError{http.StatusNotFound, requirementAgentNotFound, "agent not found", "agent not found"}
	errPathService      = &requirementRequestError{http.StatusNotFound, requirementServiceNotFound, "service not found", "service not found"}
	errRequirementBody  = &requirementRequestError{http.StatusBadRequest, requirementInvalidBody, "invalid request body",
		"request body must be one JSON object of at most 64 KiB with valid member types"}
	errPathServiceMismatch = &requirementRequestError{http.StatusBadRequest, requirementServiceMismatch, "validation failed",
		"service_id must name the service in the path"}
	errBodyServiceRequired = &requirementRequestError{http.StatusBadRequest, requirementServiceNotFound, "validation failed", "service_id is required"}
)

func bodyServiceNotFound(reference string) error {
	return &requirementRequestError{http.StatusBadRequest, requirementServiceNotFound, "validation failed", "service " + reference + " not found"}
}

// serviceRequirementBody accepts null for every member. A null service_id on PUT and a null scope
// list are equal to omitted ones.
type serviceRequirementBody struct {
	ServiceID        *string  `json:"service_id"`
	RequirementType  string   `json:"requirement_type"`
	RequiredScopes   []string `json:"required_scopes"`
	RequireAllScopes bool     `json:"require_all_scopes"`
}

func (b *serviceRequirementBody) requirement(serviceID id.ServiceID) storage.ServiceRequirement {
	return storage.ServiceRequirement{
		ServiceID: serviceID, RequirementType: storage.RequirementType(b.RequirementType),
		RequiredScopes: b.RequiredScopes, RequireAllScopes: b.RequireAllScopes,
	}
}

type serviceRequirementSetResponse struct {
	Requirements []ServiceRequirementResponse `json:"service_requirements"`
}

type serviceRequirementChangeResponse struct {
	Requirement  ServiceRequirementResponse   `json:"service_requirement"`
	Requirements []ServiceRequirementResponse `json:"service_requirements"`
}

// List handles GET /api/agents/{agent-id}/service-requirements.
func (h *AgentServiceRequirementsHandler) List(w http.ResponseWriter, r *http.Request) {
	agentID, err := h.agent(r)
	if err != nil {
		h.fail(w, r, listRequirements, agentID, err)
		return
	}
	requirements, err := h.agents.ListServiceRequirements(r.Context(), agentID)
	if err != nil {
		h.fail(w, r, listRequirements, agentID, err)
		return
	}
	responses, err := h.present(r, requirements)
	if err != nil {
		h.fail(w, r, listRequirements, agentID, err)
		return
	}
	h.succeed(w, r, http.StatusOK, serviceRequirementSetResponse{responses})
}

// Get handles GET /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Get(w http.ResponseWriter, r *http.Request) {
	agentID, serviceID, err := h.target(r)
	if err != nil {
		h.fail(w, r, getRequirement, agentID, err)
		return
	}
	requirement, err := h.agents.GetServiceRequirement(r.Context(), agentID, serviceID)
	if err != nil {
		h.fail(w, r, getRequirement, agentID, err)
		return
	}
	responses, err := h.present(r, []storage.ServiceRequirement{*requirement})
	if err != nil {
		h.fail(w, r, getRequirement, agentID, err)
		return
	}
	h.succeed(w, r, http.StatusOK, responses[0])
}

// Add handles POST /api/agents/{agent-id}/service-requirements.
func (h *AgentServiceRequirementsHandler) Add(w http.ResponseWriter, r *http.Request) {
	body, err := decodeServiceRequirement(w, r)
	if err != nil {
		h.fail(w, r, addRequirement, id.AgentID{}, err)
		return
	}
	agentID, err := h.agent(r)
	if err != nil {
		h.fail(w, r, addRequirement, agentID, err)
		return
	}
	if body.ServiceID == nil || *body.ServiceID == "" {
		h.fail(w, r, addRequirement, agentID, errBodyServiceRequired)
		return
	}
	notFound := bodyServiceNotFound(*body.ServiceID)
	serviceID, err := h.service(r.Context(), *body.ServiceID, notFound)
	if err != nil {
		h.fail(w, r, addRequirement, agentID, err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.AddServiceRequirement(r.Context(), agentID, body.requirement(serviceID))
	if errors.Is(err, ports.ErrRequiredServiceNotFound) {
		err = notFound
	}
	h.changed(w, r, addRequirement, agentID, change, err)
}

// Set handles PUT /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Set(w http.ResponseWriter, r *http.Request) {
	body, err := decodeServiceRequirement(w, r)
	if err != nil {
		h.fail(w, r, setRequirement, id.AgentID{}, err)
		return
	}
	agentID, serviceID, err := h.target(r)
	if err == nil && body.ServiceID != nil {
		err = h.matchesPath(r.Context(), *body.ServiceID, serviceID)
	}
	if err != nil {
		h.fail(w, r, setRequirement, agentID, err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.SetServiceRequirement(r.Context(), agentID, body.requirement(serviceID))
	h.changed(w, r, setRequirement, agentID, change, err)
}

// Remove handles DELETE /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Remove(w http.ResponseWriter, r *http.Request) {
	agentID, serviceID, err := h.target(r)
	if err != nil {
		h.fail(w, r, removeRequirement, agentID, err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.RemoveServiceRequirement(r.Context(), agentID, serviceID)
	h.changed(w, r, removeRequirement, agentID, change, err)
}

func (h *AgentServiceRequirementsHandler) changed(w http.ResponseWriter, r *http.Request, operation string, agentID id.AgentID, change *agents.ServiceRequirementChange, err error) {
	if err != nil {
		h.fail(w, r, operation, agentID, err)
		return
	}
	responses, err := h.present(r, append([]storage.ServiceRequirement{change.Requirement}, change.Requirements...))
	if err != nil {
		h.fail(w, r, operation, agentID, err)
		return
	}
	status := http.StatusOK
	if change.Outcome == agents.ServiceRequirementAdded {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/agents/"+agentID.String()+"/service-requirements/"+change.Requirement.ServiceID.String())
	}
	h.succeed(w, r, status, serviceRequirementChangeResponse{responses[0], responses[1:]})
}

func decodeServiceRequirement(w http.ResponseWriter, r *http.Request) (*serviceRequirementBody, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxServiceRequirementBody))
	raw = bytes.TrimSpace(raw)
	if err != nil || len(raw) == 0 || raw[0] != '{' {
		return nil, errRequirementBody
	}
	var body serviceRequirementBody
	if err := jsonv2.Unmarshal(raw, &body); err != nil {
		return nil, errRequirementBody
	}
	return &body, nil
}

// agent resolves the agent in the path and reads it, because ResolveID accepts any UUID. The ID is
// zero unless the agent exists.
func (h *AgentServiceRequirementsHandler) agent(r *http.Request) (id.AgentID, error) {
	reference := chi.URLParam(r, "agent-id")
	if reference == "" {
		return id.AgentID{}, &requirementRequestError{http.StatusBadRequest, requirementAgentNotFound, "agent ID is required", ""}
	}
	agentID, err := h.agents.ResolveID(r.Context(), reference)
	if err == nil {
		_, err = h.agents.Get(r.Context(), agentID)
	}
	if ports.IsNotFoundErr(err) {
		return id.AgentID{}, errRequirementAgent
	}
	if err != nil {
		return id.AgentID{}, err
	}
	return agentID, nil
}

// target resolves the agent and then the service in the path, so that a missing agent is reported
// first.
func (h *AgentServiceRequirementsHandler) target(r *http.Request) (id.AgentID, id.ServiceID, error) {
	agentID, err := h.agent(r)
	if err != nil {
		return agentID, id.ServiceID{}, err
	}
	reference := chi.URLParam(r, "service-id")
	if reference == "" {
		return agentID, id.ServiceID{}, &requirementRequestError{http.StatusBadRequest, requirementServiceNotFound, "service ID is required", ""}
	}
	serviceID, err := h.service(r.Context(), reference, errPathService)
	return agentID, serviceID, err
}

func (h *AgentServiceRequirementsHandler) service(ctx context.Context, reference string, notFound error) (id.ServiceID, error) {
	serviceID, err := h.services.ResolveID(ctx, reference)
	if err == nil {
		_, err = h.services.GetWithoutSecret(ctx, serviceID)
	}
	if ports.IsNotFoundErr(err) {
		return id.ServiceID{}, notFound
	}
	return serviceID, err
}

func (h *AgentServiceRequirementsHandler) matchesPath(ctx context.Context, reference string, serviceID id.ServiceID) error {
	if reference == "" {
		return errPathServiceMismatch
	}
	named, err := h.services.ResolveID(ctx, reference)
	if ports.IsNotFoundErr(err) || err == nil && named != serviceID {
		return errPathServiceMismatch
	}
	return err
}

// present converts requirements in order, with canonical references when the request prefers them.
func (h *AgentServiceRequirementsHandler) present(r *http.Request, requirements []storage.ServiceRequirement) ([]ServiceRequirementResponse, error) {
	if len(requirements) == 0 {
		return []ServiceRequirementResponse{}, nil
	}
	serviceIDs := make([]id.ServiceID, len(requirements))
	for i, requirement := range requirements {
		serviceIDs[i] = requirement.ServiceID
	}
	entities, err := h.services.GetByIDsWithoutSecrets(r.Context(), serviceIDs)
	if err != nil {
		return nil, err
	}
	services := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(entities))
	for _, entity := range entities {
		services[entity.ID] = entity
	}
	responses := serviceRequirementResponses(requirements, services)
	if requestsCanonicalReferences(r.Header.Get("Prefer")) {
		for i, requirement := range requirements {
			if service := services[requirement.ServiceID]; service != nil && service.CanonicalID != nil {
				responses[i].ServiceID = *service.CanonicalID
			}
		}
	}
	return responses, nil
}

func (h *AgentServiceRequirementsHandler) succeed(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Add("Vary", "Prefer")
	if requestsCanonicalReferences(r.Header.Get("Prefer")) {
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	writeServiceRequirementJSON(w, status, body)
}

// fail answers a request that did not succeed. agentID is zero until the agent is resolved.
func (h *AgentServiceRequirementsHandler) fail(w http.ResponseWriter, r *http.Request, operation string, agentID id.AgentID, err error) {
	if rejection := requirementRejectionOf(err); rejection != nil {
		if operation != listRequirements && operation != getRequirement {
			fields := []any{"operation", operation, "reason", rejection.reason}
			if !agentID.IsZero() {
				fields = append(fields, "agent_id", agentID)
			}
			h.logger.WarnContext(r.Context(), "service requirement change rejected", fields...)
		}
		writeServiceRequirementJSON(w, rejection.status, ErrorResponse{Error: rejection.code, Message: rejection.message})
		return
	}
	kind := storage.ErrorKindUnknown
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		kind = storageErr.Kind
	} else if errors.Is(err, context.DeadlineExceeded) {
		kind = storage.ErrorKindTimeout
	}
	h.logger.ErrorContext(r.Context(), "service requirement request failed", "operation", operation, "error_kind", kind)
	status, code := http.StatusInternalServerError, "internal server error"
	if kind == storage.ErrorKindTimeout {
		status, code = http.StatusGatewayTimeout, "operation timed out"
	}
	writeServiceRequirementJSON(w, status, ErrorResponse{Error: code})
}

// requirementRejectionOf returns the response of a rejected request, or nil for a server failure.
func requirementRejectionOf(err error) *requirementRequestError {
	var rejection *requirementRequestError
	var storageErr *storage.StorageError
	switch {
	case errors.As(err, &rejection):
		return rejection
	case errors.Is(err, agents.ErrServiceRequirementExists):
		return &requirementRequestError{http.StatusConflict, requirementExists, "conflict", agents.ErrServiceRequirementExists.Error()}
	case errors.Is(err, agents.ErrServiceRequirementNotFound):
		return &requirementRequestError{http.StatusNotFound, requirementNotFound, "service requirement not found", agents.ErrServiceRequirementNotFound.Error()}
	case errors.Is(err, ports.ErrRequiredServiceNotFound):
		return errPathService
	case ports.IsNotFoundErr(err):
		return errRequirementAgent
	case errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindValidation:
		return &requirementRequestError{http.StatusBadRequest, requirementRuleViolation, "validation failed", storageErr.Message}
	default:
		return nil
	}
}

func writeServiceRequirementJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
