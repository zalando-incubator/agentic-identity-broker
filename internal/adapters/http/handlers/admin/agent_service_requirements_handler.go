package admin

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const maxServiceRequirementBody = 64 << 10

// agentServiceRequirements resolves the references itself, the agent before a service.
type agentServiceRequirements interface {
	ListServiceRequirements(ctx context.Context, agentRef string) ([]storage.ServiceRequirement, error)
	GetServiceRequirement(ctx context.Context, agentRef, serviceRef string) (*storage.ServiceRequirement, error)
	AddServiceRequirement(ctx context.Context, agentRef, serviceRef string, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error)
	SetServiceRequirement(ctx context.Context, agentRef, serviceRef string, bodyServiceRef *string, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error)
	RemoveServiceRequirement(ctx context.Context, agentRef, serviceRef string) (*agents.ServiceRequirementChange, error)
}

type requiredServices interface {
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
	errAgentReference   = &requirementRequestError{http.StatusBadRequest, requirementAgentNotFound, "agent ID is required", ""}
	errServiceReference = &requirementRequestError{http.StatusBadRequest, requirementServiceNotFound, "service ID is required", ""}
	errRequirementAgent = &requirementRequestError{http.StatusNotFound, requirementAgentNotFound, "agent not found", "agent not found"}
	errPathService      = &requirementRequestError{http.StatusNotFound, requirementServiceNotFound, "service not found", "service not found"}
	errRequirementBody  = &requirementRequestError{http.StatusBadRequest, requirementInvalidBody, "invalid request body",
		"request body must be one JSON object of at most 64 KiB with valid member types"}
)

// bodyServiceNotFound is the rejection of a POST whose body names no existing service.
func bodyServiceNotFound(reference string) *requirementRequestError {
	message := "service_id is required"
	if reference != "" {
		message = "service " + reference + " not found"
	}
	return &requirementRequestError{http.StatusBadRequest, requirementServiceNotFound, "validation failed", message}
}

// nonNull rejects an explicit null, which decodes into the zero value of a plain Go type.
type nonNull[T any] struct{ value T }

func (n *nonNull[T]) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if decoder.PeekKind() == 'n' {
		return errRequirementBody
	}
	return jsonv2.UnmarshalDecode(decoder, &n.value)
}

// serviceRequirementMembers holds the JSON members that POST and PUT share. A null scope list is
// equal to an omitted one.
type serviceRequirementMembers struct {
	RequirementType  nonNull[string]   `json:"requirement_type"`
	RequiredScopes   []nonNull[string] `json:"required_scopes"`
	RequireAllScopes nonNull[bool]     `json:"require_all_scopes"`
}

type serviceRequirementAddBody struct {
	ServiceID nonNull[string] `json:"service_id"`
	serviceRequirementMembers
}

// serviceRequirementSetBody accepts a null service_id, which is equal to an omitted one.
type serviceRequirementSetBody struct {
	ServiceID *string `json:"service_id"`
	serviceRequirementMembers
}

// requirement has no service ID. The domain resolves the reference.
func (b *serviceRequirementMembers) requirement() storage.ServiceRequirement {
	var scopes []string
	for _, scope := range b.RequiredScopes {
		scopes = append(scopes, scope.value)
	}
	return storage.ServiceRequirement{
		RequirementType:  storage.RequirementType(b.RequirementType.value),
		RequiredScopes:   scopes,
		RequireAllScopes: b.RequireAllScopes.value,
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
	agentRef, _, err := references(r)
	if err != nil {
		h.fail(w, r, listRequirements, err)
		return
	}
	requirements, err := h.agents.ListServiceRequirements(r.Context(), agentRef)
	if err != nil {
		h.fail(w, r, listRequirements, err)
		return
	}
	responses, err := h.present(r, requirements)
	if err != nil {
		h.fail(w, r, listRequirements, err)
		return
	}
	h.succeed(w, r, http.StatusOK, serviceRequirementSetResponse{responses})
}

// Get handles GET /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Get(w http.ResponseWriter, r *http.Request) {
	agentRef, serviceRef, err := references(r)
	if err != nil {
		h.fail(w, r, getRequirement, err)
		return
	}
	requirement, err := h.agents.GetServiceRequirement(r.Context(), agentRef, serviceRef)
	if err != nil {
		h.fail(w, r, getRequirement, err)
		return
	}
	responses, err := h.present(r, []storage.ServiceRequirement{*requirement})
	if err != nil {
		h.fail(w, r, getRequirement, err)
		return
	}
	h.succeed(w, r, http.StatusOK, responses[0])
}

// Add handles POST /api/agents/{agent-id}/service-requirements.
func (h *AgentServiceRequirementsHandler) Add(w http.ResponseWriter, r *http.Request) {
	var body serviceRequirementAddBody
	if err := decodeServiceRequirement(w, r, &body); err != nil {
		h.fail(w, r, addRequirement, err)
		return
	}
	agentRef, _, err := references(r)
	if err != nil {
		h.fail(w, r, addRequirement, err)
		return
	}
	serviceRef := body.ServiceID.value
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.AddServiceRequirement(r.Context(), agentRef, serviceRef, body.requirement())
	if errors.Is(err, ports.ErrRequiredServiceNotFound) {
		h.reject(w, r, addRequirement, bodyServiceNotFound(serviceRef), err)
		return
	}
	h.changed(w, r, addRequirement, change, err)
}

// Set handles PUT /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Set(w http.ResponseWriter, r *http.Request) {
	var body serviceRequirementSetBody
	if err := decodeServiceRequirement(w, r, &body); err != nil {
		h.fail(w, r, setRequirement, err)
		return
	}
	agentRef, serviceRef, err := references(r)
	if err != nil {
		h.fail(w, r, setRequirement, err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.SetServiceRequirement(r.Context(), agentRef, serviceRef, body.ServiceID, body.requirement())
	h.changed(w, r, setRequirement, change, err)
}

// Remove handles DELETE /api/agents/{agent-id}/service-requirements/{service-id}.
func (h *AgentServiceRequirementsHandler) Remove(w http.ResponseWriter, r *http.Request) {
	agentRef, serviceRef, err := references(r)
	if err != nil {
		h.fail(w, r, removeRequirement, err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	change, err := h.agents.RemoveServiceRequirement(r.Context(), agentRef, serviceRef)
	h.changed(w, r, removeRequirement, change, err)
}

func (h *AgentServiceRequirementsHandler) changed(w http.ResponseWriter, r *http.Request, operation string, change *agents.ServiceRequirementChange, err error) {
	if err != nil {
		h.fail(w, r, operation, err)
		return
	}
	responses, err := h.present(r, append([]storage.ServiceRequirement{change.Requirement}, change.Requirements...))
	if err != nil {
		h.fail(w, r, operation, err)
		return
	}
	status := http.StatusOK
	if change.Outcome == agents.ServiceRequirementAdded {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/agents/"+change.AgentID.String()+"/service-requirements/"+change.Requirement.ServiceID.String())
	}
	h.succeed(w, r, status, serviceRequirementChangeResponse{responses[0], responses[1:]})
}

// references returns the agent and, for the paths that have one, the service that the address names.
func references(r *http.Request) (agentRef, serviceRef string, err error) {
	agentRef, serviceRef = chi.URLParam(r, "agent-id"), chi.URLParam(r, "service-id")
	if agentRef == "" {
		return "", "", errAgentReference
	}
	if serviceRef == "" && slices.Contains(chi.RouteContext(r.Context()).URLParams.Keys, "service-id") {
		return "", "", errServiceReference
	}
	return agentRef, serviceRef, nil
}

// decodeServiceRequirement decodes the request body into body, a pointer to one of the body types.
func decodeServiceRequirement(w http.ResponseWriter, r *http.Request, body any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxServiceRequirementBody))
	if err != nil || jsontext.Value(raw).Kind() != '{' {
		return errRequirementBody
	}
	if err := jsonv2.Unmarshal(raw, body); err != nil {
		return errRequirementBody
	}
	return nil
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
	for i := range responses {
		if len(responses[i].RequiredScopes) == 0 {
			responses[i].RequiredScopes = nil
		}
	}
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

// reject answers a request that a check refused. The record names the agent only when cause says that
// the domain resolved it.
func (h *AgentServiceRequirementsHandler) reject(w http.ResponseWriter, r *http.Request, operation string, rejection *requirementRequestError, cause error) {
	if operation != listRequirements && operation != getRequirement {
		fields := []any{"operation", operation, "reason", rejection.reason}
		var refused *agents.ServiceRequirementError
		if errors.As(cause, &refused) {
			fields = append(fields, "agent_id", refused.AgentID)
		}
		h.logger.WarnContext(r.Context(), "service requirement change rejected", fields...)
	}
	writeServiceRequirementJSON(w, rejection.status, ErrorResponse{Error: rejection.code, Message: rejection.message})
}

// fail answers a request that did not succeed.
func (h *AgentServiceRequirementsHandler) fail(w http.ResponseWriter, r *http.Request, operation string, err error) {
	if rejection := requirementRejectionOf(err); rejection != nil {
		h.reject(w, r, operation, rejection, err)
		return
	}
	kind := storage.ErrorKindUnknown
	var storageErr *storage.StorageError
	// Some repositories report a deadline as a connection failure, so its cause decides first.
	if errors.Is(err, context.DeadlineExceeded) {
		kind = storage.ErrorKindTimeout
	} else if errors.As(err, &storageErr) {
		kind = storageErr.Kind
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
	case errors.Is(err, agents.ErrServiceReferenceMismatch):
		return &requirementRequestError{http.StatusBadRequest, requirementServiceMismatch, "validation failed", agents.ErrServiceReferenceMismatch.Error()}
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
