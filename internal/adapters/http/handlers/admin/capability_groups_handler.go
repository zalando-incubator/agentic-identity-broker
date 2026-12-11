package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// ServiceReferences resolves service references at the HTTP boundary.
type ServiceReferences interface {
	ResolveID(ctx context.Context, value string) (id.ServiceID, error)
	CanonicalIDs(ctx context.Context, ids []id.ServiceID) (map[id.ServiceID]string, error)
}

// CapabilityGroupsHandler handles the Admin API capability-group resources.
type CapabilityGroupsHandler struct {
	svc      *capability.Service
	services ServiceReferences
	logger   *slog.Logger
}

// NewCapabilityGroupsHandler creates a capability-groups handler.
func NewCapabilityGroupsHandler(svc *capability.Service, services ServiceReferences, logger *slog.Logger) *CapabilityGroupsHandler {
	if svc == nil || services == nil || logger == nil {
		panic("admin.NewCapabilityGroupsHandler: dependencies must not be nil")
	}
	return &CapabilityGroupsHandler{svc: svc, services: services, logger: logger}
}

// CapabilityServiceScopeRequest is one service of a capability with its scopes.
type CapabilityServiceScopeRequest struct {
	ServiceID string   `json:"service_id"`
	Scopes    []string `json:"scopes"`
}

// CapabilityRequest is one capability of a group request. ID is set on PUT to keep a stored
// capability's identity.
type CapabilityRequest struct {
	ID            *string                         `json:"id,omitempty"`
	CanonicalID   string                          `json:"canonical_id"`
	Name          string                          `json:"name"`
	Description   string                          `json:"description"`
	ReadOnly      *bool                           `json:"read_only"`
	ServiceScopes []CapabilityServiceScopeRequest `json:"service_scopes"`

	// metadata is decoded strictly from the capability's own metadata member.
	metadata        model.ObjectMetadata
	metadataPresent bool
}

// CapabilityGroupRequest is the POST and full-replacement PUT body.
type CapabilityGroupRequest struct {
	CanonicalID  *string             `json:"canonical_id,omitempty"`
	Name         string              `json:"name"`
	Description  string              `json:"description"`
	Capabilities []CapabilityRequest `json:"capabilities"`

	// metadata is decoded strictly from the top-level metadata member.
	metadata        model.ObjectMetadata
	metadataPresent bool
}

// CapabilityResponse is one capability of a group response.
type CapabilityResponse struct {
	ID            string                          `json:"id"`
	CanonicalID   string                          `json:"canonical_id"`
	Name          string                          `json:"name"`
	Description   string                          `json:"description"`
	ReadOnly      bool                            `json:"read_only"`
	ServiceScopes []CapabilityServiceScopeRequest `json:"service_scopes"`
	Metadata      *ObjectMetadataResponse         `json:"metadata,omitempty"`
}

// CapabilityGroupResponse is a capability group in a response.
type CapabilityGroupResponse struct {
	ID           string                  `json:"id"`
	CanonicalID  *string                 `json:"canonical_id"`
	Name         string                  `json:"name"`
	Description  string                  `json:"description"`
	Capabilities []CapabilityResponse    `json:"capabilities"`
	Metadata     *ObjectMetadataResponse `json:"metadata,omitempty"`
	CreatedAt    string                  `json:"created_at"`
	UpdatedAt    string                  `json:"updated_at"`
}

// CapabilityGroupListResponse lists capability groups.
type CapabilityGroupListResponse struct {
	Items []CapabilityGroupResponse `json:"items"`
}

// List handles GET /api/capability-groups.
func (h *CapabilityGroupsHandler) List(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()
	groups, err := h.svc.List(ctx)
	if err != nil {
		h.handleError(w, r, "List", err)
		return
	}
	canonical := requestsCanonicalReferences(r.Header.Get("Prefer"))
	items := make([]CapabilityGroupResponse, len(groups))
	for i, group := range groups {
		if items[i], err = h.toResponse(ctx, group, canonical); err != nil {
			h.handleError(w, r, "List", err)
			return
		}
	}
	if canonical {
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	h.writeJSON(ctx, w, http.StatusOK, CapabilityGroupListResponse{Items: items})
}

// Create handles POST /api/capability-groups.
func (h *CapabilityGroupsHandler) Create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	req, ok := h.decode(w, r)
	if !ok {
		return
	}
	group, err := h.toDomain(ctx, req, false)
	if err != nil {
		h.writeRequestError(w, r, "Create", err)
		return
	}
	group.ID = id.NewCapabilityGroupID()
	httpmiddleware.FinalizeRequestSecurityContext(ctx)
	if err := h.svc.Create(ctx, group); err != nil {
		h.handleError(w, r, "Create", err)
		return
	}
	resp, err := h.toResponse(ctx, group, false)
	if err != nil {
		h.handleError(w, r, "Create", err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/api/capability-groups/%s", group.ID))
	h.writeJSON(ctx, w, http.StatusCreated, resp)
}

// Get handles GET /api/capability-groups/{capability-group-id}.
func (h *CapabilityGroupsHandler) Get(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()
	groupID, err := h.svc.ResolveGroupID(ctx, chi.URLParam(r, "capability-group-id"))
	if err != nil {
		h.handleError(w, r, "Get", err)
		return
	}
	group, err := h.svc.Get(ctx, groupID)
	if err != nil {
		h.handleError(w, r, "Get", err)
		return
	}
	canonical := requestsCanonicalReferences(r.Header.Get("Prefer"))
	resp, err := h.toResponse(ctx, group, canonical)
	if err != nil {
		h.handleError(w, r, "Get", err)
		return
	}
	if canonical {
		w.Header().Set("Preference-Applied", "reference-id=canonical")
	}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// Update handles PUT /api/capability-groups/{capability-group-id} (full replacement).
func (h *CapabilityGroupsHandler) Update(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	groupID, err := h.svc.ResolveGroupID(ctx, chi.URLParam(r, "capability-group-id"))
	if err != nil {
		h.handleError(w, r, "Update", err)
		return
	}
	req, ok := h.decode(w, r)
	if !ok {
		return
	}
	group, err := h.toDomain(ctx, req, true)
	if err != nil {
		h.writeRequestError(w, r, "Update", err)
		return
	}
	group.ID = groupID
	for i := range group.Capabilities {
		group.Capabilities[i].GroupID = groupID
	}
	httpmiddleware.FinalizeRequestSecurityContext(ctx)
	if err := h.svc.Update(ctx, group); err != nil {
		h.handleError(w, r, "Update", err)
		return
	}
	resp, err := h.toResponse(ctx, group, false)
	if err != nil {
		h.handleError(w, r, "Update", err)
		return
	}
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// Delete handles DELETE /api/capability-groups/{capability-group-id}.
func (h *CapabilityGroupsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	groupID, err := h.svc.ResolveGroupID(ctx, chi.URLParam(r, "capability-group-id"))
	if err != nil {
		h.handleError(w, r, "Delete", err)
		return
	}
	httpmiddleware.FinalizeRequestSecurityContext(ctx)
	if err := h.svc.Delete(ctx, groupID); err != nil {
		h.handleError(w, r, "Delete", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxCapabilityGroupWriteBody bounds a group write. Every capability carries its own metadata, so
// a group needs more room than the single-object 512 KiB cap.
const maxCapabilityGroupWriteBody = 2 << 20

var errCapabilitiesNotArray = errors.New("capabilities must be an array of objects")

func (h *CapabilityGroupsHandler) decode(w http.ResponseWriter, r *http.Request) (*CapabilityGroupRequest, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCapabilityGroupWriteBody))
	if err != nil {
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request body", "request body exceeds limit or cannot be read")
		return nil, false
	}
	var req CapabilityGroupRequest
	if err := json.Unmarshal(body, &req); err != nil {
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request body", err.Error())
		return nil, false
	}
	if err := decodeCapabilityGroupMetadata(body, &req); err != nil {
		h.logger.WarnContext(r.Context(), "metadata validation failed", "error", err)
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", err.Error())
		return nil, false
	}
	return &req, true
}

// decodeCapabilityGroupMetadata reads the group's metadata member, then each capability's, in
// request order, with whether each was sent. An omitted member is empty on create; an update
// keeps the stored value of the group or of a capability kept by id. The raw capability list is
// decoded with the same rules as req, so its elements pair with req.Capabilities by index.
func decodeCapabilityGroupMetadata(body []byte, req *CapabilityGroupRequest) error {
	metadata, present, err := decodeRequestMetadata(body)
	if err != nil {
		return err
	}
	req.metadata = metadata
	req.metadataPresent = present
	var raw struct {
		Capabilities []json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || len(raw.Capabilities) != len(req.Capabilities) {
		return errCapabilitiesNotArray
	}
	for i, element := range raw.Capabilities {
		metadata, present, err := decodeRequestMetadata(element)
		if err != nil {
			return fmt.Errorf("capabilities[%d]: %w", i, err)
		}
		req.Capabilities[i].metadata = metadata
		req.Capabilities[i].metadataPresent = present
	}
	return nil
}

func (h *CapabilityGroupsHandler) toDomain(ctx context.Context, req *CapabilityGroupRequest, allowIDs bool) (*storage.CapabilityGroup, error) {
	if len(req.Capabilities) == 0 {
		return nil, errors.New("capabilities must contain at least one entry")
	}
	group := &storage.CapabilityGroup{
		CanonicalID:            req.CanonicalID,
		Name:                   req.Name,
		Description:            req.Description,
		Capabilities:           make([]storage.Capability, len(req.Capabilities)),
		ObjectMetadata:         req.metadata,
		ObjectMetadataProvided: req.metadataPresent,
	}
	for i, capabilityReq := range req.Capabilities {
		if capabilityReq.ReadOnly == nil {
			return nil, fmt.Errorf("capabilities[%d]: read_only is required", i)
		}
		capability := storage.Capability{
			CanonicalID:            capabilityReq.CanonicalID,
			Name:                   capabilityReq.Name,
			Description:            capabilityReq.Description,
			ReadOnly:               *capabilityReq.ReadOnly,
			ServiceScopes:          make([]storage.CapabilityServiceScope, len(capabilityReq.ServiceScopes)),
			ObjectMetadata:         capabilityReq.metadata,
			ObjectMetadataProvided: capabilityReq.metadataPresent,
		}
		if capabilityReq.ID != nil {
			if !allowIDs {
				return nil, fmt.Errorf("capabilities[%d]: id must not be set on create", i)
			}
			parsed, err := id.ParseCapabilityID(*capabilityReq.ID)
			if err != nil {
				return nil, fmt.Errorf("capabilities[%d]: id must be a UUID", i)
			}
			// The zero UUID would read as "no id" below and create a new capability.
			if parsed.IsZero() {
				return nil, fmt.Errorf("capabilities[%d]: id does not belong to this capability group", i)
			}
			capability.ID = parsed
		}
		for j, scope := range capabilityReq.ServiceScopes {
			if scope.ServiceID == "" {
				return nil, fmt.Errorf("capabilities[%d].service_scopes[%d]: service_id is required", i, j)
			}
			serviceID, err := h.services.ResolveID(ctx, scope.ServiceID)
			if err != nil {
				if !unknownReference(err) {
					return nil, referenceResolutionError{err: err}
				}
				return nil, fmt.Errorf("capabilities[%d].service_scopes[%d]: unknown service_id %q", i, j, scope.ServiceID)
			}
			capability.ServiceScopes[j] = storage.CapabilityServiceScope{ServiceID: serviceID, Scopes: scope.Scopes}
		}
		group.Capabilities[i] = capability
	}
	return group, nil
}

// writeRequestError answers a request that toDomain rejected: 400 for invalid content, and the
// storage error's status when a service reference could not be resolved.
func (h *CapabilityGroupsHandler) writeRequestError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var resolutionErr referenceResolutionError
	if errors.As(err, &resolutionErr) {
		h.handleError(w, r, operation, resolutionErr.err)
		return
	}
	h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", err.Error())
}

func (h *CapabilityGroupsHandler) toResponse(ctx context.Context, group *storage.CapabilityGroup, canonical bool) (CapabilityGroupResponse, error) {
	serviceCanonical := map[id.ServiceID]string{}
	if canonical {
		var serviceIDs []id.ServiceID
		for _, capability := range group.Capabilities {
			serviceIDs = append(serviceIDs, capability.ServiceIDs()...)
		}
		var err error
		if serviceCanonical, err = h.services.CanonicalIDs(ctx, serviceIDs); err != nil {
			return CapabilityGroupResponse{}, err
		}
	}
	resp := CapabilityGroupResponse{
		ID:           group.ID.String(),
		CanonicalID:  group.CanonicalID,
		Name:         group.Name,
		Description:  group.Description,
		Capabilities: make([]CapabilityResponse, len(group.Capabilities)),
		Metadata:     objectMetadataResponse(group.ObjectMetadata),
		CreatedAt:    group.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:    group.UpdatedAt.UTC().Format(time.RFC3339),
	}
	for i, capability := range group.Capabilities {
		scopes := make([]CapabilityServiceScopeRequest, len(capability.ServiceScopes))
		for j, scope := range capability.ServiceScopes {
			serviceID := scope.ServiceID.String()
			if canonicalID, ok := serviceCanonical[scope.ServiceID]; ok && canonicalID != "" {
				serviceID = canonicalID
			}
			values := scope.Scopes
			if values == nil {
				values = []string{}
			}
			scopes[j] = CapabilityServiceScopeRequest{ServiceID: serviceID, Scopes: values}
		}
		resp.Capabilities[i] = CapabilityResponse{
			ID:            capability.ID.String(),
			CanonicalID:   capability.CanonicalID,
			Name:          capability.Name,
			Description:   capability.Description,
			ReadOnly:      capability.ReadOnly,
			ServiceScopes: scopes,
			Metadata:      objectMetadataResponse(capability.ObjectMetadata),
		}
	}
	return resp, nil
}

func (h *CapabilityGroupsHandler) handleError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var storageErr *storage.StorageError
	if !errors.As(err, &storageErr) {
		h.logger.ErrorContext(r.Context(), "unexpected error type", "operation", operation, "error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	switch storageErr.Kind {
	case storage.ErrorKindNotFound:
		h.writeError(r.Context(), w, http.StatusNotFound, "capability group not found", storageErr.Message)
	case storage.ErrorKindConflict:
		h.writeError(r.Context(), w, http.StatusConflict, "conflict", storageErr.Message)
	case storage.ErrorKindValidation:
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", storageErr.Message)
	case storage.ErrorKindTimeout:
		h.writeError(r.Context(), w, http.StatusGatewayTimeout, "operation timed out", storageErr.Message)
	default:
		h.logger.ErrorContext(r.Context(), "storage operation failed", "operation", operation, "error_kind", string(storageErr.Kind), "error", storageErr)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
	}
}

func (h *CapabilityGroupsHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

func (h *CapabilityGroupsHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, message, detail string) {
	h.writeJSON(ctx, w, statusCode, ErrorResponse{Error: message, Message: detail})
}
