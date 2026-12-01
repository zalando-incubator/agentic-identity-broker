package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// agentGrantMaxBodyBytes bounds a PUT body.
const agentGrantMaxBodyBytes = 64 << 10

// errInvalidAgentGrantBody marks a PUT body outside the request shape; it answers one fixed message.
var errInvalidAgentGrantBody = errors.New("invalid request body")

const invalidAgentGrantBody = "request body must be one JSON object of at most 64 KiB with known, unrepeated members and unrepeated service_account_bindings keys"

// agentGrantWorkflow is the part of consent.AgentGrantService the handler calls.
type agentGrantWorkflow interface {
	Get(ctx context.Context, agentID id.AgentID) (*storage.AgentGrant, error)
	Put(ctx context.Context, operator id.Principal, agentID id.AgentID, req consent.AgentGrantRequest, expectedVersion *int64) (*storage.AgentGrant, consent.AgentGrantOutcome, error)
	Delete(ctx context.Context, operator id.Principal, agentID id.AgentID, expectedVersion *int64) error
}

// agentIDResolver resolves an agent reference, a UUID or a canonical ID, as agents.Service does.
type agentIDResolver interface {
	ResolveID(ctx context.Context, value string) (id.AgentID, error)
}

// AgentGrantsHandler serves the agent grant of an agent at /api/agents/{agent-id}/self-grant.
// It parses input and maps results; every rule lives in consent.AgentGrantService.
type AgentGrantsHandler struct {
	grants agentGrantWorkflow
	agents agentIDResolver
	logger *slog.Logger
}

// NewAgentGrantsHandler creates the agent-grant handler. The builder passes
// *consent.AgentGrantService and *agents.Service.
func NewAgentGrantsHandler(grants agentGrantWorkflow, agentService agentIDResolver, logger *slog.Logger) *AgentGrantsHandler {
	if logger == nil {
		panic("admin.NewAgentGrantsHandler: logger must not be nil")
	}
	return &AgentGrantsHandler{grants: grants, agents: agentService, logger: logger}
}

// agentGrantRequestWire is the strict shape of a PUT body. Each member stays raw so that an
// absent member and a null member can be told apart.
type agentGrantRequestWire struct {
	PermissionSets         jsontext.Value `json:"permission_sets"`
	ServiceAccountBindings jsontext.Value `json:"service_account_bindings"`
	ValidUntil             jsontext.Value `json:"valid_until"`
}

// agentGrantResponse is the AgentGrant representation. encoding/json writes map keys in
// ascending byte order, which for lowercase UUID strings is ascending UUID order.
type agentGrantResponse struct {
	ID                     string              `json:"id"`
	AgentID                string              `json:"agent_id"`
	PermissionSets         []string            `json:"permission_sets"`
	GrantedPermissionSets  map[string][]string `json:"granted_permission_sets"`
	ServiceAccountBindings map[string]string   `json:"service_account_bindings"`
	ValidUntil             *string             `json:"valid_until"`
	CreatedAt              string              `json:"created_at"`
	UpdatedAt              string              `json:"updated_at"`
}

// Get answers GET /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Get(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.operator(w, r); !ok {
		return
	}
	agentID, ok := h.agent(w, r)
	if !ok {
		return
	}
	grant, err := h.grants.Get(r.Context(), agentID)
	if err != nil {
		if h.domainError(w, err) {
			h.logReadFailure(r.Context(), err, agentID)
		}
		return
	}
	h.writeGrant(w, http.StatusOK, grant)
}

// Put answers PUT /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Put(w http.ResponseWriter, r *http.Request) {
	operator, ok := h.operator(w, r)
	if !ok {
		return
	}
	agentID, ok := h.agent(w, r)
	if !ok {
		return
	}
	expectedVersion, ok := h.ifMatch(w, r)
	if !ok {
		return
	}
	request, err := decodeAgentGrantRequest(http.MaxBytesReader(w, r.Body, agentGrantMaxBodyBytes))
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid request body", invalidAgentGrantBody)
		return
	}
	grant, outcome, err := h.grants.Put(r.Context(), operator, agentID, request, expectedVersion)
	if err != nil {
		h.domainError(w, err)
		return
	}
	status := http.StatusOK
	if outcome == consent.AgentGrantCreated {
		status = http.StatusCreated
	}
	h.writeGrant(w, status, grant)
}

// Delete answers DELETE /api/agents/{agent-id}/self-grant.
func (h *AgentGrantsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	operator, ok := h.operator(w, r)
	if !ok {
		return
	}
	agentID, ok := h.agent(w, r)
	if !ok {
		return
	}
	expectedVersion, ok := h.ifMatch(w, r)
	if !ok {
		return
	}
	if err := h.grants.Delete(r.Context(), operator, agentID, expectedVersion); err != nil {
		h.domainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AgentGrantsHandler) operator(w http.ResponseWriter, r *http.Request) (id.Principal, bool) {
	operator, ok := operatorPrincipalFromContext(r.Context(), h.logger)
	if !ok {
		h.writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
	}
	return operator, ok
}

func (h *AgentGrantsHandler) agent(w http.ResponseWriter, r *http.Request) (id.AgentID, bool) {
	agentID, err := h.agents.ResolveID(r.Context(), chi.URLParam(r, "agent-id"))
	if err == nil {
		return agentID, true
	}
	if ports.IsNotFoundErr(err) {
		h.writeError(w, http.StatusNotFound, "agent not found", "agent not found")
		return id.AgentID{}, false
	}
	h.logReadFailure(r.Context(), err, id.AgentID{})
	h.writeError(w, http.StatusInternalServerError, "internal server error", "")
	return id.AgentID{}, false
}

func (h *AgentGrantsHandler) ifMatch(w http.ResponseWriter, r *http.Request) (*int64, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return nil, true
	}
	if len(values) == 1 {
		if version, err := parseStrongETag(values[0]); err == nil {
			return &version, true
		}
	}
	h.writeError(w, http.StatusBadRequest, "invalid If-Match", "If-Match must be one strong ETag")
	return nil, false
}

// decodeAgentGrantRequest reads one JSON object with encoding/json/v2, which refuses unknown
// members, repeated member names (also inside service_account_bindings), invalid UTF-8 and
// trailing data. Null members, non-UUID identifiers and a service named twice in different
// spellings are refused here too. Omitted members are empty, and no expiry.
func decodeAgentGrantRequest(body io.Reader) (consent.AgentGrantRequest, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
	}
	if jsontext.Value(bytes.TrimSpace(data)).Kind() != '{' {
		return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
	}
	var wire agentGrantRequestWire
	if err := jsonv2.Unmarshal(data, &wire, jsonv2.RejectUnknownMembers(true)); err != nil {
		return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
	}
	for _, member := range []jsontext.Value{wire.PermissionSets, wire.ServiceAccountBindings, wire.ValidUntil} {
		if member.Kind() == 'n' {
			return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
		}
	}
	request := consent.AgentGrantRequest{
		PermissionSetIDs: []id.PermissionSetID{},
		Bindings:         map[id.ServiceID]id.ServiceAccountID{},
	}
	if len(wire.PermissionSets) > 0 {
		var values []string
		if err := jsonv2.Unmarshal(wire.PermissionSets, &values); err != nil {
			return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
		}
		for _, value := range values {
			setID, err := id.ParsePermissionSetID(value)
			if err != nil {
				return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
			}
			request.PermissionSetIDs = append(request.PermissionSetIDs, setID)
		}
	}
	if len(wire.ServiceAccountBindings) > 0 {
		var values map[string]string
		if err := jsonv2.Unmarshal(wire.ServiceAccountBindings, &values); err != nil {
			return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
		}
		for key, value := range values {
			serviceID, err := id.ParseServiceID(key)
			if err != nil {
				return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
			}
			accountID, err := id.ParseServiceAccountID(value)
			if err != nil {
				return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
			}
			if _, repeated := request.Bindings[serviceID]; repeated {
				return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
			}
			request.Bindings[serviceID] = accountID
		}
	}
	if len(wire.ValidUntil) > 0 {
		var value string
		if err := jsonv2.Unmarshal(wire.ValidUntil, &value); err != nil {
			return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
		}
		validUntil, err := time.Parse(time.RFC3339, value)
		if err != nil {
			return consent.AgentGrantRequest{}, errInvalidAgentGrantBody
		}
		request.ValidUntil = &validUntil
	}
	return request, nil
}

// domainError maps a domain result to the error envelope and reports whether it answered 500.
// Messages are constants or the domain's validation messages. The domain logs write failures.
func (h *AgentGrantsHandler) domainError(w http.ResponseWriter, err error) (internal bool) {
	var validationErr *consent.AgentGrantValidationError
	switch {
	case errors.Is(err, consent.ErrAgentGrantAgentNotFound):
		h.writeError(w, http.StatusNotFound, "agent not found", "agent not found")
	case errors.Is(err, consent.ErrAgentGrantNotFound):
		h.writeError(w, http.StatusNotFound, "not found", "agent grant not found")
	case errors.Is(err, consent.ErrAgentGrantInvalid) && errors.As(err, &validationErr):
		h.writeError(w, http.StatusBadRequest, "validation failed", validationErr.Message)
	case errors.Is(err, consent.ErrAgentGrantPreconditionFailed):
		h.writeError(w, http.StatusPreconditionFailed, "precondition failed", "agent grant was changed or removed; read it again and retry")
	default:
		h.writeError(w, http.StatusInternalServerError, "internal server error", "")
		return true
	}
	return false
}

// logReadFailure logs a failed read by storage error kind only: a driver cause can carry
// stored values.
func (h *AgentGrantsHandler) logReadFailure(ctx context.Context, err error, agentID id.AgentID) {
	kind := storage.ErrorKindUnknown
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		kind = storageErr.Kind
	}
	args := []any{"error_kind", string(kind)}
	if !agentID.IsZero() {
		args = append(args, "agent_id", agentID)
	}
	h.logger.ErrorContext(ctx, "agent grant read failed", args...)
}

func toAgentGrantResponse(grant *storage.AgentGrant) agentGrantResponse {
	permissionSets := make([]string, 0, len(grant.Grant.GrantedPermissionSets))
	for _, setID := range grant.PermissionSetIDs() {
		permissionSets = append(permissionSets, setID.String())
	}
	granted := make(map[string][]string, len(grant.Grant.GrantedPermissionSets))
	for _, entry := range grant.Grant.GrantedPermissionSets {
		services := make([]string, 0, len(entry.IncludedServiceIDs))
		for _, serviceID := range entry.IncludedServiceIDs {
			services = append(services, serviceID.String())
		}
		slices.SortFunc(services, strings.Compare)
		granted[entry.PermissionSetID.String()] = services
	}
	bindings := make(map[string]string, len(grant.Bindings))
	for _, binding := range grant.Bindings {
		bindings[binding.ServiceID.String()] = binding.ServiceAccountID.String()
	}
	response := agentGrantResponse{
		ID:                     grant.Grant.ID.String(),
		AgentID:                grant.AgentID().String(),
		PermissionSets:         permissionSets,
		GrantedPermissionSets:  granted,
		ServiceAccountBindings: bindings,
		CreatedAt:              grant.Grant.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:              grant.Grant.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if grant.Grant.ValidUntil != nil {
		response.ValidUntil = new(grant.Grant.ValidUntil.UTC().Format(time.RFC3339))
	}
	return response
}

func (h *AgentGrantsHandler) writeGrant(w http.ResponseWriter, status int, grant *storage.AgentGrant) {
	w.Header().Set("ETag", strongETag(grant.Version))
	h.writeJSON(w, status, toAgentGrantResponse(grant))
}

func (h *AgentGrantsHandler) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *AgentGrantsHandler) writeError(w http.ResponseWriter, status int, code, message string) {
	h.writeJSON(w, status, ErrorResponse{Error: code, Message: message})
}
