// Package admin provides HTTP handlers for administrative APIs.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/go-chi/chi/v5"
)

// ProviderScopeValidator resolves provider scope configuration.
type ProviderScopeValidator interface {
	Get(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
}

// PermissionSetsHandler handles HTTP requests for permission set CRUD operations.
type PermissionSetsHandler struct {
	svc                    *permissionset.Service
	providerScopeValidator ProviderScopeValidator
	capabilities           CapabilityReferences
	services               ServiceReferences
	logger                 *slog.Logger
}

// WithCapabilities sets the capability reference resolver.
func (h *PermissionSetsHandler) WithCapabilities(capabilities CapabilityReferences) *PermissionSetsHandler {
	h.capabilities = capabilities
	return h
}

// WithServices sets the service reference resolver that renders canonical service IDs in the
// deprecated service_scopes.
func (h *PermissionSetsHandler) WithServices(services ServiceReferences) *PermissionSetsHandler {
	h.services = services
	return h
}

// NewPermissionSetsHandler creates a new permission sets handler.
func NewPermissionSetsHandler(svc *permissionset.Service, providerScopeValidator ProviderScopeValidator, logger *slog.Logger) *PermissionSetsHandler {
	if logger == nil {
		panic("admin.NewPermissionSetsHandler: logger must not be nil")
	}
	return &PermissionSetsHandler{
		svc:                    svc,
		providerScopeValidator: providerScopeValidator,
		logger:                 logger,
	}
}

// CreatePermissionSetRequest represents the request body for creating/updating a permission set.
type CreatePermissionSetRequest struct {
	CanonicalID  *string                  `json:"canonical_id,omitempty"`
	Name         string                   `json:"name"`
	Description  string                   `json:"description"`
	Capabilities []CapabilityEntryRequest `json:"capabilities"`
}

// PermissionSetResponse represents the response body for permission set operations.
type PermissionSetResponse struct {
	ID            string                    `json:"id"`
	CanonicalID   *string                   `json:"canonical_id"`
	Name          string                    `json:"name"`
	Description   string                    `json:"description"`
	Capabilities  []CapabilityEntryResponse `json:"capabilities"`
	ServiceScopes []ServiceScopeResponse    `json:"service_scopes"`
	Metadata      *ObjectMetadataResponse   `json:"metadata,omitempty"`
	CreatedAt     string                    `json:"created_at"`
	UpdatedAt     string                    `json:"updated_at"`
}

// ServiceScopeResponse is one entry of the deprecated, read-only service_scopes: a service the
// set's capabilities need, derived by capability.SetServiceView.
type ServiceScopeResponse struct {
	ServiceID       string   `json:"service_id"`
	Scopes          []string `json:"scopes"`
	RequirementType string   `json:"requirement_type"`
}

// PermissionSetListResponse represents a list of permission sets.
type PermissionSetListResponse struct {
	Items []PermissionSetResponse `json:"items"`
}

// Create handles POST /api/permission-sets
func (h *PermissionSetsHandler) Create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.logger.WarnContext(ctx, "failed to read request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var req CreatePermissionSetRequest
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&req); err != nil {
		h.logger.WarnContext(ctx, "failed to decode request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	metadata, _, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}

	// Validate request
	if err := h.validateCreateRequest(ctx, &req); err != nil {
		h.logger.WarnContext(ctx, "validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	capabilities, err := convertCapabilityEntries(ctx, h.capabilities, req.Capabilities, "capabilities")
	if err != nil {
		var resolutionErr referenceResolutionError
		if errors.As(err, &resolutionErr) {
			h.handleStorageError(w, r, "Create", resolutionErr.err)
			return
		}
		h.logger.WarnContext(ctx, "invalid capability entries", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	// The response's references are resolved before the write, so that a failed lookup cannot
	// report an error for a committed change.
	refs, err := h.responseReferences(ctx, capabilities, false)
	if err != nil {
		h.handleStorageError(w, r, "Create", err)
		return
	}

	// Create permission set entity
	now := time.Now().UTC()
	ps := &storage.PermissionSet{
		ID:             id.NewPermissionSetID(),
		CanonicalID:    req.CanonicalID,
		Name:           req.Name,
		Description:    req.Description,
		Capabilities:   capabilities,
		ObjectMetadata: metadata,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	// Create in service
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.svc.Create(ctx, ps); err != nil {
		h.handleStorageError(w, r, "Create", err)
		return
	}

	resp := h.renderResponse(ps, false, refs)
	w.Header().Set("Location", fmt.Sprintf("/api/permission-sets/%s", ps.ID))
	h.writeJSON(ctx, w, http.StatusCreated, resp)
}

// Get handles GET /api/permission-sets/:id
func (h *PermissionSetsHandler) Get(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()
	psIDStr := chi.URLParam(r, "id")

	if psIDStr == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "permission set ID is required", "")
		return
	}

	psID, err := h.svc.ResolveID(ctx, psIDStr)
	if err != nil {
		h.handleStorageError(w, r, "Get", err)
		return
	}

	ps, err := h.svc.Get(ctx, psID)
	if err != nil {
		h.handleStorageError(w, r, "Get", err)
		return
	}

	canonical := requestsCanonicalReferences(r.Header.Get("Prefer"))
	resp, err := h.toResponse(ctx, ps, canonical)
	if err != nil {
		h.handleStorageError(w, r, "Get", err)
		return
	}
	if canonical {
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// List handles GET /api/permission-sets
func (h *PermissionSetsHandler) List(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()

	// Parse optional service_id filter
	serviceIDStr := r.URL.Query().Get("service_id")
	var serviceID id.ServiceID

	if serviceIDStr != "" {
		var (
			parsedServiceID id.ServiceID
			err             error
		)
		if resolver, ok := h.providerScopeValidator.(interface {
			ResolveID(context.Context, string) (id.ServiceID, error)
		}); ok {
			parsedServiceID, err = resolver.ResolveID(ctx, serviceIDStr)
		} else {
			parsedServiceID, err = id.ParseServiceID(serviceIDStr)
		}
		if err != nil {
			h.writeError(ctx, w, http.StatusBadRequest, "invalid service_id", err.Error())
			return
		}
		serviceID = parsedServiceID
	}

	permissionSets, err := h.svc.List(ctx, serviceID)
	if err != nil {
		h.handleStorageError(w, r, "List", err)
		return
	}

	canonical := requestsCanonicalReferences(r.Header.Get("Prefer"))
	items := make([]PermissionSetResponse, len(permissionSets))
	for i, ps := range permissionSets {
		item, err := h.toResponse(ctx, ps, canonical)
		if err != nil {
			h.handleStorageError(w, r, "List", err)
			return
		}
		items[i] = item
	}
	if canonical {
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}

	resp := PermissionSetListResponse{Items: items}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// Update handles PUT /api/permission-sets/:id
func (h *PermissionSetsHandler) Update(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	psIDStr := chi.URLParam(r, "id")

	if psIDStr == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "permission set ID is required", "")
		return
	}

	psID, err := h.svc.ResolveID(ctx, psIDStr)
	if err != nil {
		h.handleStorageError(w, r, "Update", err)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var req CreatePermissionSetRequest
	if err := json.Unmarshal(body, &req); err != nil {
		h.logger.WarnContext(ctx, "failed to decode request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawFields); err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	_, canonicalIDPresent := rawFields["canonical_id"]
	metadata, metadataPresent, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}

	// Validate request
	if err := h.validateCreateRequest(ctx, &req); err != nil {
		h.logger.WarnContext(ctx, "validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	capabilities, err := convertCapabilityEntries(ctx, h.capabilities, req.Capabilities, "capabilities")
	if err != nil {
		var resolutionErr referenceResolutionError
		if errors.As(err, &resolutionErr) {
			h.handleStorageError(w, r, "Update", resolutionErr.err)
			return
		}
		h.logger.WarnContext(ctx, "invalid capability entries", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	// The response's references are resolved before the write, so that a failed lookup cannot
	// report an error for a committed change.
	refs, err := h.responseReferences(ctx, capabilities, false)
	if err != nil {
		h.handleStorageError(w, r, "Update", err)
		return
	}

	// Get existing permission set to preserve created_at
	existing, err := h.svc.Get(ctx, psID)
	if err != nil {
		h.handleStorageError(w, r, "Get", err)
		return
	}

	// Update permission set entity
	ps := &storage.PermissionSet{
		CanonicalID:      req.CanonicalID,
		ClearCanonicalID: req.CanonicalID == nil && canonicalIDPresent,
		ID:               psID,
		Name:             req.Name,
		Description:      req.Description,
		Capabilities:     capabilities,
		ObjectMetadata:   metadata,
		CreatedAt:        existing.CreatedAt,
		// An omitted metadata keeps the stored value.
		ObjectMetadataProvided: metadataPresent,
		UpdatedAt:              time.Now().UTC(),
	}

	if !canonicalIDPresent {
		ps.CanonicalID = existing.CanonicalID
	}

	// Update in service
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.svc.Update(ctx, ps); err != nil {
		h.handleStorageError(w, r, "Update", err)
		return
	}

	h.writeJSON(ctx, w, http.StatusOK, h.renderResponse(ps, false, refs))
}

// Delete handles DELETE /api/permission-sets/:id
func (h *PermissionSetsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	psIDStr := chi.URLParam(r, "id")

	if psIDStr == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "permission set ID is required", "")
		return
	}

	psID, err := h.svc.ResolveID(ctx, psIDStr)
	if err != nil {
		h.handleStorageError(w, r, "Delete", err)
		return
	}

	// Delete from service. Both storage implementations are idempotent (missing ID
	// is a no-op), so NotFound never occurs in practice — treat it as success.
	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.svc.Delete(ctx, psID); err != nil {
		var storageErr *storage.StorageError
		if errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.handleStorageError(w, r, "Delete", err)
		return
	}

	// Return 204 No Content
	w.WriteHeader(http.StatusNoContent)
}

// validateCreateRequest validates the create permission set request.
func (h *PermissionSetsHandler) validateCreateRequest(_ context.Context, req *CreatePermissionSetRequest) error {
	if req.Name == "" {
		return errors.New("name is required")
	}
	if len(req.Name) > 255 {
		return errors.New("name must not exceed 255 characters")
	}
	if req.Description == "" {
		return errors.New("description is required")
	}
	if len(req.Capabilities) == 0 {
		return errors.New("capabilities must contain at least one entry")
	}

	return nil
}

// toResponse renders a permission set. Capability canonical IDs are always included; with
// canonical set, capability_id carries the canonical ID too.
func (h *PermissionSetsHandler) toResponse(ctx context.Context, ps *storage.PermissionSet, canonical bool) (PermissionSetResponse, error) {
	refs, err := h.responseReferences(ctx, ps.Capabilities, canonical)
	if err != nil {
		return PermissionSetResponse{}, err
	}
	return h.renderResponse(ps, canonical, refs), nil
}

// permissionSetReferences holds what rendering a permission set needs besides the set.
type permissionSetReferences struct {
	capabilityCanonicalIDs map[id.CapabilityID]string
	definitions            capability.Definitions
	serviceCanonicalIDs    map[id.ServiceID]string
}

// responseReferences resolves the capability canonical IDs and definitions of entries, and with
// canonical the canonical IDs of the services those capabilities need.
func (h *PermissionSetsHandler) responseReferences(ctx context.Context, entries []storage.CapabilityEntry, canonical bool) (permissionSetReferences, error) {
	refs := permissionSetReferences{definitions: capability.Definitions{}, serviceCanonicalIDs: map[id.ServiceID]string{}}
	ids := capabilityEntryIDs(entries)
	var err error
	if refs.capabilityCanonicalIDs, err = capabilityCanonicalIDs(ctx, h.capabilities, ids); err != nil {
		return permissionSetReferences{}, err
	}
	if h.capabilities != nil && len(ids) > 0 {
		if refs.definitions, err = h.capabilities.Definitions(ctx, ids); err != nil {
			return permissionSetReferences{}, err
		}
	}
	if canonical && h.services != nil {
		view := capability.SetServiceView(&storage.PermissionSet{Capabilities: entries}, refs.definitions)
		serviceIDs := make([]id.ServiceID, len(view))
		for i, service := range view {
			serviceIDs[i] = service.ServiceID
		}
		if len(serviceIDs) > 0 {
			if refs.serviceCanonicalIDs, err = h.services.CanonicalIDs(ctx, serviceIDs); err != nil {
				return permissionSetReferences{}, err
			}
		}
	}
	return refs, nil
}

// renderResponse renders ps with its resolved references.
func (h *PermissionSetsHandler) renderResponse(ps *storage.PermissionSet, canonical bool, refs permissionSetReferences) PermissionSetResponse {
	canonicalIDs := refs.capabilityCanonicalIDs
	resp := PermissionSetResponse{
		ID:          ps.ID.String(),
		CanonicalID: ps.CanonicalID,
		Name:        ps.Name,
		Description: ps.Description,
		Metadata:    objectMetadataResponse(ps.ObjectMetadata),
		CreatedAt:   ps.CreatedAt.Format(time.RFC3339),
		UpdatedAt:   ps.UpdatedAt.Format(time.RFC3339),
	}
	resp.Capabilities = make([]CapabilityEntryResponse, len(ps.Capabilities))
	for i, entry := range ps.Capabilities {
		capabilityID := entry.CapabilityID.String()
		if canonical && canonicalIDs[entry.CapabilityID] != "" {
			capabilityID = canonicalIDs[entry.CapabilityID]
		}
		resp.Capabilities[i] = CapabilityEntryResponse{
			CapabilityID:    capabilityID,
			CanonicalID:     canonicalIDs[entry.CapabilityID],
			RequirementType: string(entry.RequirementType),
		}
	}
	view := capability.SetServiceView(ps, refs.definitions)
	resp.ServiceScopes = make([]ServiceScopeResponse, len(view))
	for i, service := range view {
		serviceID := service.ServiceID.String()
		if canonical && refs.serviceCanonicalIDs[service.ServiceID] != "" {
			serviceID = refs.serviceCanonicalIDs[service.ServiceID]
		}
		resp.ServiceScopes[i] = ServiceScopeResponse{ServiceID: serviceID, Scopes: service.Scopes, RequirementType: string(service.RequirementType)}
	}
	return resp
}

// handleStorageError converts storage errors to HTTP responses.
func (h *PermissionSetsHandler) handleStorageError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var storageErr *storage.StorageError
	if !errors.As(err, &storageErr) {
		h.logger.ErrorContext(r.Context(), "unexpected error type", "operation", operation, "error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return
	}

	switch storageErr.Kind {
	case storage.ErrorKindNotFound:
		h.writeError(r.Context(), w, http.StatusNotFound, "permission set not found", storageErr.Message)
	case storage.ErrorKindConflict:
		h.writeError(r.Context(), w, http.StatusConflict, "conflict", storageErr.Message)
	case storage.ErrorKindValidation:
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", storageErr.Message)
	case storage.ErrorKindTimeout:
		h.writeError(r.Context(), w, http.StatusGatewayTimeout, "operation timed out", storageErr.Message)
	default:
		h.logger.ErrorContext(r.Context(), "storage operation failed", "operation", operation, "kind", storageErr.Kind, "error", storageErr)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
	}
}

// writeJSON writes a JSON response.
func (h *PermissionSetsHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

// writeError writes an error response.
func (h *PermissionSetsHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, error string, message string) {
	resp := ErrorResponse{
		Error:   error,
		Message: message,
	}
	h.writeJSON(ctx, w, statusCode, resp)
}

// requestMetadata reads the metadata member and whether the request sent it. A
// PUT that omits it keeps the stored metadata.
func (h *PermissionSetsHandler) requestMetadata(w http.ResponseWriter, r *http.Request, body []byte) (model.ObjectMetadata, bool, bool) {
	metadata, present, err := decodeRequestMetadata(body)
	if err != nil {
		h.logger.WarnContext(r.Context(), "metadata validation failed", "error", err)
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", err.Error())
		return model.ObjectMetadata{}, false, false
	}
	return metadata, present, true
}
