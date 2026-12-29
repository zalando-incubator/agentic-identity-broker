// Package admin provides HTTP handlers for administrative APIs.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/go-chi/chi/v5"
)

// PermissionSetValidator resolves and validates permission-set references at the HTTP boundary.
type PermissionSetValidator interface {
	ValidateIDs(ctx context.Context, ids []id.PermissionSetID) error
	ResolveID(ctx context.Context, value string) (id.PermissionSetID, error)
	CanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error)
}

// AgentsHandler handles HTTP requests for agent CRUD operations.
type AgentsHandler struct {
	agentService    *agents.Service
	providerService *thirdparty.ThirdpartyOAuth2ProviderService
	psService       PermissionSetValidator
	capabilities    CapabilityReferences
	logger          *slog.Logger
}

// WithCapabilities sets the capability reference resolver for agent capability lists.
func (h *AgentsHandler) WithCapabilities(capabilities CapabilityReferences) *AgentsHandler {
	h.capabilities = capabilities
	return h
}

// NewAgentsHandler creates a new agents handler.
func NewAgentsHandler(agentService *agents.Service, providerService *thirdparty.ThirdpartyOAuth2ProviderService, psService PermissionSetValidator, logger *slog.Logger) *AgentsHandler {
	if logger == nil {
		panic("admin.NewAgentsHandler: logger must not be nil")
	}
	return &AgentsHandler{
		agentService:    agentService,
		providerService: providerService,
		psService:       psService,
		logger:          logger,
	}
}

// ServiceRequirementRequest represents a service requirement in the request.
type ServiceRequirementRequest struct {
	ServiceID        string   `json:"service_id"`
	RequirementType  string   `json:"requirement_type"`
	RequiredScopes   []string `json:"required_scopes"`
	RequireAllScopes bool     `json:"require_all_scopes,omitempty"`
}

// PermissionSetRequest represents a permission set declaration in the request.
type PermissionSetRequest struct {
	PermissionSetID string                   `json:"permission_set_id"`
	RequirementType string                   `json:"requirement_type"`
	Capabilities    []CapabilityEntryRequest `json:"capabilities,omitempty"`

	// capabilitiesNull records an explicit "capabilities": null, which would otherwise decode
	// like an omitted list and select every capability of the set.
	capabilitiesNull bool
}

// UnmarshalJSON decodes the entry and records an explicit null capability list.
func (p *PermissionSetRequest) UnmarshalJSON(data []byte) error {
	type plain PermissionSetRequest
	var decoded struct {
		plain
		Capabilities json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*p = PermissionSetRequest(decoded.plain)
	switch {
	case decoded.Capabilities == nil:
	case bytes.Equal(bytes.TrimSpace(decoded.Capabilities), []byte("null")):
		p.capabilitiesNull = true
	default:
		if err := json.Unmarshal(decoded.Capabilities, &p.Capabilities); err != nil {
			return err
		}
	}
	return nil
}

// AgentRequest represents the request body for creating/updating an agent.
type AgentRequest struct {
	CanonicalID          *string                     `json:"canonical_id,omitempty"`
	ClientID             *string                     `json:"client_id,omitempty"`
	ExternalID           *string                     `json:"external_id,omitempty"`
	DisplayName          string                      `json:"display_name"`
	Description          string                      `json:"description"`
	GovernanceURL        *string                     `json:"governance_url,omitempty"`
	UserDocumentationURL *string                     `json:"user_documentation_url,omitempty"`
	AgentInterfaceURL    *string                     `json:"agent_interface_url,omitempty"`
	ServiceAccountLinks  map[string]json.RawMessage  `json:"service_account_links"`
	ServiceRequirements  []ServiceRequirementRequest `json:"service_requirements,omitempty"`
	PermissionSets       []PermissionSetRequest      `json:"permission_sets,omitempty"`
	RedirectURIs         []string                    `json:"redirect_uris,omitempty"`
	AllowedScopes        []string                    `json:"allowed_scopes,omitempty"`
	ClientURIs           []string                    `json:"client_uris,omitempty"`
	IconSVG              *string                     `json:"icon_svg,omitempty"`

	iconSVGProvided bool
}

var errIconSVGInvalidUTF8 = errors.New("icon_svg must contain 1 to 65536 UTF-8 bytes")

// validateIconSVGWireUTF8 decodes the effective last case-insensitive icon_svg
// JSON string strictly so malformed raw UTF-8 and unpaired UTF-16 surrogates
// fail instead of being replaced with U+FFFD by encoding/json.
func validateIconSVGWireUTF8(data []byte) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true))
	token, err := decoder.ReadToken()
	if err != nil {
		return errIconSVGInvalidUTF8
	}
	if token.Kind() != '{' {
		return nil
	}
	var lastRaw jsontext.Value
	for decoder.PeekKind() != '}' {
		name, err := decoder.ReadToken()
		if err != nil {
			return errIconSVGInvalidUTF8
		}
		if strings.EqualFold(name.String(), "icon_svg") {
			value, err := decoder.ReadValue()
			if err != nil {
				return errIconSVGInvalidUTF8
			}
			lastRaw = value.Clone()
			continue
		}
		if err := decoder.SkipValue(); err != nil {
			return errIconSVGInvalidUTF8
		}
	}
	if len(lastRaw) == 0 {
		return nil
	}
	var strict string
	if err := jsonv2.Unmarshal(lastRaw, &strict); err != nil {
		return errIconSVGInvalidUTF8
	}
	return nil
}

// UnmarshalJSON decodes icon value and presence with the same JSON key matching.
func (req *AgentRequest) UnmarshalJSON(data []byte) error {
	type requestFields AgentRequest
	var decoded struct {
		requestFields
		IconSVG **string `json:"icon_svg"`
	}
	// Omission leaves a pointer to nil; explicit null clears the outer pointer.
	decoded.IconSVG = &decoded.requestFields.IconSVG
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*req = AgentRequest(decoded.requestFields)
	if decoded.IconSVG == nil {
		req.IconSVG = nil
		req.iconSVGProvided = true
	} else {
		req.IconSVG = *decoded.IconSVG
		req.iconSVGProvided = req.IconSVG != nil
	}
	if req.IconSVG != nil {
		if err := validateIconSVGWireUTF8(data); err != nil {
			return err
		}
	}
	return nil
}

// agentRequestDecodeMessage replaces type errors, which name the Go types that
// decode the request, with the offending request member. Syntax and read errors
// keep their messages.
func agentRequestDecodeMessage(err error) string {
	var typeErr *json.UnmarshalTypeError
	switch {
	case !errors.As(err, &typeErr):
		return err.Error()
	case typeErr.Field == "":
		return "request body must be a JSON object"
	default:
		return typeErr.Field + " has an invalid JSON type"
	}
}

func (req AgentRequest) toAgent(serviceReqs []storage.ServiceRequirement, permissionSets []storage.AgentPermissionSetEntry, links map[id.ServiceID]id.ServiceAccountID) *storage.Agent {
	return &storage.Agent{
		CanonicalID:          req.CanonicalID,
		ClientID:             clientIDFromRequest(req.ClientID),
		ExternalID:           convertExternalID(req.ExternalID),
		DisplayName:          req.DisplayName,
		Description:          req.Description,
		GovernanceURL:        req.GovernanceURL,
		UserDocumentationURL: req.UserDocumentationURL,
		AgentInterfaceURL:    req.AgentInterfaceURL,
		ServiceAccountLinks:  links,
		ServiceRequirements:  serviceReqs,
		PermissionSets:       permissionSets,
		RedirectURIs:         req.RedirectURIs,
		AllowedScopes:        req.AllowedScopes,
		ClientURIs:           req.ClientURIs,
		IconSVG:              req.IconSVG,
	}
}

// ServiceRequirementResponse represents a service requirement in the response.
type ServiceRequirementResponse struct {
	ServiceID        string   `json:"service_id"`
	ServiceName      string   `json:"service_name,omitempty"`
	RequirementType  string   `json:"requirement_type"`
	RequiredScopes   []string `json:"required_scopes"`
	RequireAllScopes bool     `json:"require_all_scopes,omitempty"`
}

// PermissionSetDeclarationResponse represents a permission set declaration in the response.
type PermissionSetDeclarationResponse struct {
	PermissionSetID string                         `json:"permission_set_id"`
	RequirementType string                         `json:"requirement_type"`
	Capabilities    []AgentCapabilityEntryResponse `json:"capabilities,omitempty"`
}

// AgentResponse represents the response body for agent operations.
type AgentResponse struct {
	ID                   string                             `json:"id"`
	CanonicalID          *string                            `json:"canonical_id"`
	ClientID             *string                            `json:"client_id,omitempty"`
	ExternalID           *string                            `json:"external_id,omitempty"`
	DisplayName          string                             `json:"display_name"`
	Description          string                             `json:"description"`
	GovernanceURL        *string                            `json:"governance_url,omitempty"`
	UserDocumentationURL *string                            `json:"user_documentation_url,omitempty"`
	AgentInterfaceURL    *string                            `json:"agent_interface_url,omitempty"`
	ServiceAccountLinks  map[string]string                  `json:"service_account_links"`
	ServiceRequirements  []ServiceRequirementResponse       `json:"service_requirements,omitempty"`
	PermissionSets       []PermissionSetDeclarationResponse `json:"permission_sets,omitempty"`
	RedirectURIs         []string                           `json:"redirect_uris,omitempty"`
	AllowedScopes        []string                           `json:"allowed_scopes,omitempty"`
	ClientURIs           []string                           `json:"client_uris,omitempty"`
	IconSVG              *string                            `json:"icon_svg,omitempty"`
	Metadata             *ObjectMetadataResponse            `json:"metadata,omitempty"`
	CreatedAt            string                             `json:"created_at"`
	UpdatedAt            string                             `json:"updated_at"`
}

// maxAgentWriteBody admits maximum metadata annotations and icon source, with
// every byte escaped as \u00XX, beside the other Agent fields.
const maxAgentWriteBody = 1 << 20

// ErrorResponse represents an error response.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

func (h *AgentsHandler) ReconcileAgent(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	selector, present, message := externalIDFromQuery(r.URL.RawQuery)
	if !present && message == "" {
		message = "external_id selector is required"
	}
	if message != "" {
		h.logger.WarnContext(r.Context(), "external_id selector validation failed", "error", errors.New(message))
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid external_id", message)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAgentWriteBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.logger.WarnContext(r.Context(), "failed to read request body", "error", errors.New("request body exceeds limit or cannot be read"))
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request body", "request body exceeds limit or cannot be read")
		return
	}
	var req AgentRequest
	if err := json.Unmarshal(body, &req); err != nil {
		if errors.Is(err, errIconSVGInvalidUTF8) {
			h.logger.WarnContext(r.Context(), "agent reconciliation validation failed", "error", errors.New("invalid agent definition"))
			h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", errIconSVGInvalidUTF8.Error())
			return
		}
		h.logger.WarnContext(r.Context(), "failed to decode request body", "error", errors.New("request body must be an AgentCreateRequest"))
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request body", "request body must be an AgentCreateRequest")
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		h.logger.WarnContext(r.Context(), "invalid request body", "error", errors.New("request body must be an object"))
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", "request body must be an object")
		return
	}
	if raw, ok := fields["client_id"]; ok && (bytes.Equal(raw, []byte("null")) || req.ClientID == nil || strings.TrimSpace(*req.ClientID) == "") {
		h.logger.WarnContext(r.Context(), "client_id validation failed", "error", errors.New("client_id must be a nonempty string when supplied"))
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", "client_id must be a nonempty string when supplied")
		return
	}
	ctx := r.Context()
	metadata, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}
	permissionSets, err := h.convertPermissionSetRequests(ctx, req.PermissionSets)
	if err != nil {
		h.writePermissionSetRequestError(w, r, "ReconcileAgent", err)
		return
	}
	serviceReqs, err := h.convertServiceRequirements(ctx, req.ServiceRequirements)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service requirements", "error", errors.New("invalid service requirements"))
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	if err := storage.ValidateClientURIsForWrite(req.ClientURIs); err != nil {
		h.logger.WarnContext(ctx, "client_uris validation failed", "error", errors.New("invalid client_uris"))
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	_, canonicalPresent := fields["canonical_id"]
	rawExternal, externalPresent := fields["external_id"]
	input := agents.ReconcileInput{CanonicalIDPresent: canonicalPresent, ExternalIDPresent: externalPresent, ExternalIDNull: externalPresent && bytes.Equal(rawExternal, []byte("null")), IconSVGPresent: req.iconSVGProvided}
	links, ok := h.requestServiceAccountLinks(w, r, req.ServiceAccountLinks)
	if !ok {
		return
	}
	desired := req.toAgent(serviceReqs, permissionSets, links)
	desired.ObjectMetadata = metadata
	httpmiddleware.FinalizeRequestSecurityContext(ctx)
	agent, outcome, err := h.agentService.ReconcileByExternalID(ctx, selector, desired, input)
	if err != nil {
		var storageErr *storage.StorageError
		if !errors.As(err, &storageErr) {
			h.logger.WarnContext(ctx, "agent reconciliation validation failed", "error", errors.New("invalid agent definition"))
			h.writeError(ctx, w, http.StatusBadRequest, "invalid request", err.Error())
			return
		}
		if storageErr.Kind == storage.ErrorKindValidation {
			h.logger.WarnContext(ctx, "agent reconciliation validation failed", "error", errors.New("invalid agent definition"))
		}
		h.handleDomainError(w, r, "ReconcileAgent", err)
		return
	}
	resp, err := h.toResponseWithServiceMap(agent, h.batchLoadServices(ctx, []*storage.Agent{agent}))
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to convert agent to response", "error", err)
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	if requestsCanonicalReferences(r.Header.Get("Prefer")) {
		if err := h.applyCanonicalReferences(ctx, []*storage.Agent{agent}, []*AgentResponse{&resp}); err != nil {
			h.handleDomainError(w, r, "ReconcileAgent", err)
			return
		}
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	status := http.StatusOK
	if outcome == agents.ReconcileCreated {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/agents/"+agent.ID.String())
	}
	h.writeJSON(ctx, w, status, resp)
}

// CreateAgent handles POST /api/agents
func (h *AgentsHandler) CreateAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.logger.WarnContext(ctx, "failed to read request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var req AgentRequest
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&req); err != nil {
		if errors.Is(err, errIconSVGInvalidUTF8) {
			h.writeError(ctx, w, http.StatusBadRequest, "validation failed", errIconSVGInvalidUTF8.Error())
			return
		}
		message := agentRequestDecodeMessage(err)
		h.logger.WarnContext(ctx, "failed to decode request body", "error", errors.New(message))
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", message)
		return
	}
	metadata, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}

	// Convert and validate permission sets (FR-006: fail fast before any repository calls)
	permissionSets, err := h.convertPermissionSetRequests(ctx, req.PermissionSets)
	if err != nil {
		h.writePermissionSetRequestError(w, r, "CreateAgent", err)
		return
	}

	serviceReqs, err := h.convertServiceRequirements(ctx, req.ServiceRequirements)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service requirements", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid service requirements", err.Error())
		return
	}

	if err := storage.ValidateClientURIsForWrite(req.ClientURIs); err != nil {
		h.logger.WarnContext(ctx, "client_uris validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	links, ok := h.requestServiceAccountLinks(w, r, req.ServiceAccountLinks)
	if !ok {
		return
	}
	now := time.Now().UTC()
	agent := req.toAgent(serviceReqs, permissionSets, links)
	agent.ObjectMetadata = metadata
	agent.CreatedAt = now
	agent.UpdatedAt = now

	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.agentService.Create(ctx, agent); err != nil {
		h.handleDomainError(w, r, "CreateAgent", err)
		return
	}

	serviceMap := h.batchLoadServices(ctx, []*storage.Agent{agent})
	resp, err := h.toResponseWithServiceMap(agent, serviceMap)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to convert agent to response", "error", err)
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	h.writeJSON(ctx, w, http.StatusCreated, resp)
}

// GetAgent handles GET /api/agents/:agent-id
func (h *AgentsHandler) GetAgent(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()
	agentID := chi.URLParam(r, "agent-id")

	if agentID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "agent ID is required", "")
		return
	}

	parsedAgentID, err := h.agentService.ResolveID(ctx, agentID)
	if err != nil {
		h.handleDomainError(w, r, "GetAgent", err)
		return
	}

	agent, err := h.agentService.GetWithServiceAccountLinks(ctx, parsedAgentID)
	if err != nil {
		h.handleDomainError(w, r, "GetAgent", err)
		return
	}

	serviceMap := h.batchLoadServices(ctx, []*storage.Agent{agent})
	resp, err := h.toResponseWithServiceMap(agent, serviceMap)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to convert agent to response", "error", err)
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	if requestsCanonicalReferences(r.Header.Get("Prefer")) {
		if err := h.applyCanonicalReferences(ctx, []*storage.Agent{agent}, []*AgentResponse{&resp}); err != nil {
			h.handleDomainError(w, r, "GetAgent", err)
			return
		}
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// UpdateAgent handles PUT /api/agents/:agent-id
func (h *AgentsHandler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agentID := chi.URLParam(r, "agent-id")

	if agentID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "agent ID is required", "")
		return
	}

	parsedAgentID, err := h.agentService.ResolveID(ctx, agentID)
	if err != nil {
		h.handleDomainError(w, r, "UpdateAgent", err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxAgentWriteBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", "request body exceeds limit or cannot be read")
		return
	}

	var req AgentRequest
	if err := json.Unmarshal(body, &req); err != nil {
		if errors.Is(err, errIconSVGInvalidUTF8) {
			h.writeError(ctx, w, http.StatusBadRequest, "validation failed", errIconSVGInvalidUTF8.Error())
			return
		}
		message := agentRequestDecodeMessage(err)
		h.logger.WarnContext(ctx, "failed to decode request body", "error", errors.New(message))
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", message)
		return
	}

	// Detect three-state client_id semantics: absent=preserve, null=clear, string=update.
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(body, &rawFields) // cannot fail: same bytes already parsed above
	rawClientID, clientIDPresent := rawFields["client_id"]
	clearClientID := clientIDPresent && bytes.Equal(rawClientID, []byte("null"))
	_, canonicalIDPresent := rawFields["canonical_id"]
	metadata, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}

	serviceReqs, err := h.convertServiceRequirements(ctx, req.ServiceRequirements)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service requirements", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid service requirements", err.Error())
		return
	}

	// Convert and validate permission sets
	permissionSets, err := h.convertPermissionSetRequests(ctx, req.PermissionSets)
	if err != nil {
		h.writePermissionSetRequestError(w, r, "UpdateAgent", err)
		return
	}

	// Enforce client URI cardinality on admin writes. Validate() (called by the storage
	// adapter on Update) skips cardinality to allow CIMD snapshot refreshes — so this
	// explicit check is required for admin mutations.
	if err := storage.ValidateClientURIsForWrite(req.ClientURIs); err != nil {
		h.logger.WarnContext(ctx, "client_uris validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	links, ok := h.requestServiceAccountLinks(w, r, req.ServiceAccountLinks)
	if !ok {
		return
	}
	agent := req.toAgent(serviceReqs, permissionSets, links)
	agent.ObjectMetadata = metadata
	agent.UpdatedAt = time.Now().UTC()

	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.agentService.Update(ctx, parsedAgentID, agent, agents.UpdateInput{ClearClientID: clearClientID, CanonicalIDPresent: canonicalIDPresent, IconSVGPresent: req.iconSVGProvided}); err != nil {
		h.handleDomainError(w, r, "UpdateAgent", err)
		return
	}

	serviceMap := h.batchLoadServices(ctx, []*storage.Agent{agent})
	resp, err := h.toResponseWithServiceMap(agent, serviceMap)
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to convert agent to response", "error", err)
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// DeleteAgent handles DELETE /api/agents/:agent-id
func (h *AgentsHandler) DeleteAgent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agentID := chi.URLParam(r, "agent-id")

	if agentID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "agent ID is required", "")
		return
	}

	parsedID, err := h.agentService.ResolveID(ctx, agentID)
	if err != nil {
		h.handleDomainError(w, r, "DeleteAgent", err)
		return
	}

	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.agentService.Delete(ctx, parsedID); err != nil {
		h.handleDomainError(w, r, "DeleteAgent", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// ListAgents handles GET /api/agents
func (h *AgentsHandler) ListAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()

	externalID, filtered, validationMessage := externalIDFromQuery(r.URL.RawQuery)
	if validationMessage != "" {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid external_id", validationMessage)
		return
	}

	var listedAgents []*storage.Agent
	var err error
	if filtered {
		listedAgents, err = h.agentService.ListByExternalID(ctx, externalID)
	} else {
		listedAgents, err = h.agentService.List(ctx)
	}
	if err != nil {
		var validation *storage.StorageError
		if filtered && errors.Is(err, agents.ErrInvalidExternalID) && errors.As(err, &validation) {
			h.writeError(ctx, w, http.StatusBadRequest, "invalid external_id", validation.Message)
			return
		}
		h.handleDomainError(w, r, "ListAgents", err)
		return
	}

	serviceMap := h.batchLoadServices(ctx, listedAgents)

	responses := make([]AgentResponse, len(listedAgents))
	for i, agent := range listedAgents {
		resp, err := h.toResponseWithServiceMap(agent, serviceMap)
		if err != nil {
			h.logger.ErrorContext(ctx, "failed to convert agent to response", "agent_id", agent.ID, "error", err)
			resp = AgentResponse{
				ID:          agent.ID.String(),
				CanonicalID: agent.CanonicalID,
				ClientID:    clientIDToString(agent.ClientID),
				DisplayName: agent.DisplayName,
				Description: agent.Description,
				IconSVG:     agent.IconSVG,
				CreatedAt:   agent.CreatedAt.UTC().Format(time.RFC3339),
				UpdatedAt:   agent.UpdatedAt.UTC().Format(time.RFC3339),
			}
		}
		responses[i] = resp
	}
	if requestsCanonicalReferences(r.Header.Get("Prefer")) {
		responsePointers := make([]*AgentResponse, len(responses))
		for i := range responses {
			responsePointers[i] = &responses[i]
		}
		if err := h.applyCanonicalReferences(ctx, listedAgents, responsePointers); err != nil {
			h.handleDomainError(w, r, "ListAgents", err)
			return
		}
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	h.writeJSON(ctx, w, http.StatusOK, responses)
}

func externalIDFromQuery(rawQuery string) (id.ExternalID, bool, string) {
	var externalID id.ExternalID
	found := false
	for pair := range strings.SplitSeq(rawQuery, "&") {
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil || key != "external_id" {
			continue
		}
		if found {
			return "", true, "external_id must appear at most once"
		}
		found = true
		if strings.ContainsRune(rawValue, ';') {
			return "", true, "external_id must percent-encode semicolons"
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return "", true, "external_id contains malformed percent-encoding"
		}
		externalID = id.ExternalID(value)
	}
	return externalID, found, ""
}

// batchLoadServices loads all unique services referenced by agents in a single batch.
func (h *AgentsHandler) batchLoadServices(ctx context.Context, agents []*storage.Agent) map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity {
	serviceIDs := make(map[id.ServiceID]bool)
	for _, agent := range agents {
		for _, sr := range agent.ServiceRequirements {
			serviceIDs[sr.ServiceID] = true
		}
	}

	serviceMap := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)
	for serviceID := range serviceIDs {
		service, err := h.providerService.Get(ctx, serviceID)
		if err != nil {
			h.logger.WarnContext(ctx, "failed to load service for batch", "service_id", serviceID, "error", err)
			continue
		}
		serviceMap[serviceID] = service
	}

	return serviceMap
}

// toResponseWithServiceMap converts an Agent entity to AgentResponse using a pre-loaded service map.
func (h *AgentsHandler) toResponseWithServiceMap(agent *storage.Agent, serviceMap map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity) (AgentResponse, error) {
	resp := AgentResponse{
		ID:                   agent.ID.String(),
		CanonicalID:          agent.CanonicalID,
		ClientID:             clientIDToString(agent.ClientID),
		ExternalID:           convertExternalIDToString(agent.ExternalID),
		DisplayName:          agent.DisplayName,
		Description:          agent.Description,
		GovernanceURL:        agent.GovernanceURL,
		UserDocumentationURL: agent.UserDocumentationURL,
		AgentInterfaceURL:    agent.AgentInterfaceURL,
		RedirectURIs:         agent.RedirectURIs,
		AllowedScopes:        agent.AllowedScopes,
		ClientURIs:           slices.Sorted(slices.Values(agent.ClientURIs)),
		IconSVG:              agent.IconSVG,
		ServiceAccountLinks:  make(map[string]string, len(agent.ServiceAccountLinks)),
		Metadata:             objectMetadataResponse(agent.ObjectMetadata),
		CreatedAt:            agent.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:            agent.UpdatedAt.UTC().Format(time.RFC3339),
	}

	for serviceID, accountID := range agent.ServiceAccountLinks {
		resp.ServiceAccountLinks[serviceID.String()] = accountID.String()
	}

	if len(agent.ServiceRequirements) > 0 {
		resp.ServiceRequirements = serviceRequirementResponses(agent.ServiceRequirements, serviceMap)
	}

	// Convert permission sets
	if len(agent.PermissionSets) > 0 {
		resp.PermissionSets = make([]PermissionSetDeclarationResponse, len(agent.PermissionSets))
		for i, ps := range agent.PermissionSets {
			resp.PermissionSets[i] = PermissionSetDeclarationResponse{
				PermissionSetID: ps.PermissionSetID.String(),
				RequirementType: ps.RequirementType.String(),
			}
			if ps.Capabilities != nil {
				resp.PermissionSets[i].Capabilities = make([]AgentCapabilityEntryResponse, len(ps.Capabilities))
				for j, entry := range ps.Capabilities {
					resp.PermissionSets[i].Capabilities[j] = AgentCapabilityEntryResponse{
						CapabilityID:    entry.CapabilityID.String(),
						RequirementType: entry.RequirementType.String(),
					}
				}
			}
		}
	}

	return resp, nil
}

// serviceRequirementResponses converts requirements in order. A service that is not in services
// has no name in the response.
func serviceRequirementResponses(requirements []storage.ServiceRequirement, services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity) []ServiceRequirementResponse {
	responses := make([]ServiceRequirementResponse, len(requirements))
	for i, requirement := range requirements {
		responses[i] = ServiceRequirementResponse{
			ServiceID:        requirement.ServiceID.String(),
			RequirementType:  requirement.RequirementType.String(),
			RequiredScopes:   requirement.RequiredScopes,
			RequireAllScopes: requirement.RequireAllScopes,
		}
		if service, ok := services[requirement.ServiceID]; ok {
			responses[i].ServiceName = service.DisplayName
		}
	}
	return responses
}

func (h *AgentsHandler) applyCanonicalReferences(ctx context.Context, agents []*storage.Agent, responses []*AgentResponse) error {
	serviceIDs := make([]id.ServiceID, 0)
	permissionSetIDs := make([]id.PermissionSetID, 0)
	capabilityIDs := make([]id.CapabilityID, 0)
	seenServices := make(map[id.ServiceID]struct{})
	seenPermissionSets := make(map[id.PermissionSetID]struct{})
	for _, agent := range agents {
		for _, requirement := range agent.ServiceRequirements {
			if _, seen := seenServices[requirement.ServiceID]; !seen {
				seenServices[requirement.ServiceID] = struct{}{}
				serviceIDs = append(serviceIDs, requirement.ServiceID)
			}
		}
		for _, permissionSet := range agent.PermissionSets {
			if _, seen := seenPermissionSets[permissionSet.PermissionSetID]; !seen {
				seenPermissionSets[permissionSet.PermissionSetID] = struct{}{}
				permissionSetIDs = append(permissionSetIDs, permissionSet.PermissionSetID)
			}
			for _, entry := range permissionSet.Capabilities {
				capabilityIDs = append(capabilityIDs, entry.CapabilityID)
			}
		}
	}
	capabilityCanonical, err := capabilityCanonicalIDs(ctx, h.capabilities, capabilityIDs)
	if err != nil {
		return err
	}
	serviceCanonicalIDs, err := h.providerService.CanonicalIDs(ctx, serviceIDs)
	if err != nil {
		return err
	}
	permissionSetCanonicalIDs := map[id.PermissionSetID]string{}
	if h.psService != nil {
		permissionSetCanonicalIDs, err = h.psService.CanonicalIDs(ctx, permissionSetIDs)
		if err != nil {
			return err
		}
	}
	for i, agent := range agents {
		for j, requirement := range agent.ServiceRequirements {
			if canonicalID, ok := serviceCanonicalIDs[requirement.ServiceID]; ok {
				responses[i].ServiceRequirements[j].ServiceID = canonicalID // #nosec G602 -- private helper receives one response per agent in the same order.
			}
		}
		for j, permissionSet := range agent.PermissionSets {
			if canonicalID, ok := permissionSetCanonicalIDs[permissionSet.PermissionSetID]; ok {
				responses[i].PermissionSets[j].PermissionSetID = canonicalID // #nosec G602 -- private helper receives one response per agent in the same order.
			}
			for k, entry := range permissionSet.Capabilities {
				if canonicalID, ok := capabilityCanonical[entry.CapabilityID]; ok {
					responses[i].PermissionSets[j].Capabilities[k].CapabilityID = canonicalID // #nosec G602 -- one response entry per stored capability entry.
				}
			}
		}
	}
	return nil
}

// convertServiceRequirements converts request DTOs to domain models.
func (h *AgentsHandler) convertServiceRequirements(ctx context.Context, reqSRs []ServiceRequirementRequest) ([]storage.ServiceRequirement, error) {
	if len(reqSRs) == 0 {
		return nil, nil
	}

	result := make([]storage.ServiceRequirement, len(reqSRs))
	for i, req := range reqSRs {
		parsedSvcID, err := h.providerService.ResolveID(ctx, req.ServiceID)
		if err != nil {
			return nil, fmt.Errorf("service_requirements[%d]: invalid service_id: %w", i, err)
		}

		reqType := storage.RequirementType(req.RequirementType)
		if !reqType.Valid() {
			return nil, fmt.Errorf("service_requirements[%d]: invalid requirement_type %q (must be 'mandatory' or 'optional')", i, req.RequirementType)
		}

		result[i] = storage.ServiceRequirement{
			ServiceID:        parsedSvcID,
			RequirementType:  reqType,
			RequiredScopes:   req.RequiredScopes,
			RequireAllScopes: req.RequireAllScopes,
		}
	}

	return result, nil
}

// convertPermissionSetRequests converts request DTOs to domain entries and validates all IDs exist.
// Both an omitted field (nil) and an explicit empty array are rejected per FR-006.
// Returns an error if any ID is invalid or not found.
func (h *AgentsHandler) convertPermissionSetRequests(ctx context.Context, reqs []PermissionSetRequest) ([]storage.AgentPermissionSetEntry, error) {
	if len(reqs) == 0 {
		return nil, fmt.Errorf("at least one permission set entry is required")
	}
	entries := make([]storage.AgentPermissionSetEntry, len(reqs))
	for i, ps := range reqs {
		var (
			psID id.PermissionSetID
			err  error
		)
		if h.psService != nil {
			psID, err = h.psService.ResolveID(ctx, ps.PermissionSetID)
		} else {
			psID, err = id.ParsePermissionSetID(ps.PermissionSetID)
		}
		if err != nil {
			return nil, fmt.Errorf("invalid permission_set_id at index %d: %s", i, err.Error())
		}
		rt := storage.RequirementType(ps.RequirementType)
		if !rt.Valid() {
			return nil, fmt.Errorf("invalid requirement_type at index %d: %s", i, ps.RequirementType)
		}
		entries[i] = storage.AgentPermissionSetEntry{
			PermissionSetID: psID,
			RequirementType: rt,
		}
		if ps.capabilitiesNull {
			return nil, fmt.Errorf("permission_sets[%d].capabilities must not be null; omit it to use every capability of the set", i)
		}
		if ps.Capabilities != nil {
			if len(ps.Capabilities) == 0 {
				return nil, fmt.Errorf("permission_sets[%d].capabilities must contain at least one entry when present", i)
			}
			capabilities, err := convertCapabilityEntries(ctx, h.capabilities, ps.Capabilities, fmt.Sprintf("permission_sets[%d].capabilities", i))
			if err != nil {
				return nil, err
			}
			entries[i].Capabilities = capabilities
		}
	}
	if h.psService != nil && len(entries) > 0 {
		ids := make([]id.PermissionSetID, len(entries))
		for i, e := range entries {
			ids[i] = e.PermissionSetID
		}
		if err := h.psService.ValidateIDs(ctx, ids); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// handleDomainError converts domain/storage errors to HTTP responses.
func (h *AgentsHandler) handleDomainError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		switch storageErr.Kind {
		case storage.ErrorKindNotFound:
			h.writeError(r.Context(), w, http.StatusNotFound, "agent not found", storageErr.Message)
		case storage.ErrorKindConflict:
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", storageErr.Message)
		case storage.ErrorKindValidation:
			code := "validation failed"
			if errors.Is(err, agents.ErrInvalidExternalID) {
				code = "invalid external_id"
			}
			h.writeError(r.Context(), w, http.StatusBadRequest, code, storageErr.Message)
		case storage.ErrorKindTimeout:
			h.writeError(r.Context(), w, http.StatusGatewayTimeout, "operation timed out", storageErr.Message)
		default:
			h.logger.ErrorContext(r.Context(), "storage operation failed", "operation", operation, "kind", storageErr.Kind, "error", storageErr)
			h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		}
		return
	}

	// Domain validation errors (fmt.Errorf wrapping validation)
	h.logger.ErrorContext(r.Context(), "operation failed", "operation", operation, "error", err)
	h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request", err.Error())
}

// writePermissionSetRequestError answers a request whose permission sets convertPermissionSetRequests
// rejected: 400 for invalid content, and the storage error's status, without its message, when a
// capability reference could not be resolved.
func (h *AgentsHandler) writePermissionSetRequestError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	ctx := r.Context()
	var resolutionErr referenceResolutionError
	if !errors.As(err, &resolutionErr) {
		h.logger.WarnContext(ctx, "permission set validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	kind := storage.ErrorKindUnknown
	var storageErr *storage.StorageError
	if errors.As(resolutionErr.err, &storageErr) {
		kind = storageErr.Kind
	}
	if kind == storage.ErrorKindTimeout {
		h.writeError(ctx, w, http.StatusGatewayTimeout, "operation timed out", "")
		return
	}
	h.logger.ErrorContext(ctx, "capability reference lookup failed", "operation", operation, "error_kind", string(kind))
	h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
}

// writeJSON writes a JSON response.
func (h *AgentsHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

// writeError writes an error response.
func (h *AgentsHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, error string, message string) {
	resp := ErrorResponse{
		Error:   error,
		Message: message,
	}
	h.writeJSON(ctx, w, statusCode, resp)
}

// convertExternalID converts *string to *id.ExternalID.
func convertExternalID(s *string) *id.ExternalID {
	if s == nil {
		return nil
	}
	eid := id.ExternalID(*s)
	return &eid
}

// convertExternalIDToString converts *id.ExternalID to *string.
func convertExternalIDToString(eid *id.ExternalID) *string {
	if eid == nil {
		return nil
	}
	s := string(*eid)
	return &s
}

func clientIDFromRequest(s *string) *id.ClientID {
	if s == nil {
		return nil
	}
	c := id.ClientID(*s)
	return &c
}

func clientIDToString(c *id.ClientID) *string {
	if c == nil {
		return nil
	}
	s := c.String()
	return &s
}

func (h *AgentsHandler) requestServiceAccountLinks(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage) (map[id.ServiceID]id.ServiceAccountID, bool) {
	links := make(map[id.ServiceID]id.ServiceAccountID, len(raw))
	for key, value := range raw {
		serviceID, serviceErr := id.ParseServiceID(key)
		var account string
		decodeErr := json.Unmarshal(value, &account)
		accountID, accountErr := id.ParseServiceAccountID(account)
		if serviceErr != nil || decodeErr != nil || accountErr != nil {
			h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", "service_account_links keys and values must be UUIDs")
			return nil, false
		}
		if _, duplicate := links[serviceID]; duplicate {
			h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", "service_account_links must contain at most one account per service")
			return nil, false
		}
		links[serviceID] = accountID
	}
	return links, true
}

// requestMetadata reads the metadata member. An omitted member is the empty
// value, which equals an empty object under every Agent write.
func (h *AgentsHandler) requestMetadata(w http.ResponseWriter, r *http.Request, body []byte) (model.ObjectMetadata, bool) {
	metadata, _, err := decodeRequestMetadata(body)
	if err != nil {
		h.logger.WarnContext(r.Context(), "metadata validation failed", "error", err)
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", err.Error())
		return model.ObjectMetadata{}, false
	}
	return metadata, true
}
