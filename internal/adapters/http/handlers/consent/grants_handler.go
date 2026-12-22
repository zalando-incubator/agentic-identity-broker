// Package consent provides HTTP handlers for consent management APIs.
package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/go-chi/chi/v5"
)

// GrantsHandler handles HTTP requests for user grants management.
// Implements FR-011 through FR-014 (grant CRUD operations).
type GrantsHandler struct {
	consentService        ConsentService
	sessionTokenValidator ports.SessionTokenValidator
	logger                *slog.Logger
}

// NewGrantsHandler creates a new grants handler.
func NewGrantsHandler(consentService ConsentService, logger *slog.Logger, sessionTokenValidator ports.SessionTokenValidator) *GrantsHandler {
	if logger == nil {
		panic("consent.NewGrantsHandler: logger must not be nil")
	}
	if sessionTokenValidator == nil {
		panic("GrantsHandler requires a non-nil SessionTokenValidator")
	}
	return &GrantsHandler{
		consentService:        consentService,
		sessionTokenValidator: sessionTokenValidator,
		logger:                logger,
	}
}

// DelegatedTokenRequest represents a delegated token in the request.
type DelegatedTokenRequest struct {
	ThirdpartyOAuth2ServiceID string   `json:"thirdparty_oauth2_service_id"`
	Scopes                    []string `json:"scopes"`
}

// GrantRequest represents the request body for creating/updating a grant. Each value of
// granted_permission_sets is an array of included service IDs or a CapabilitySelection object;
// one request uses one form.
type GrantRequest struct {
	ValidUntil            *time.Time                 `json:"valid_until,omitempty"`
	GrantedPermissionSets map[string]json.RawMessage `json:"granted_permission_sets"`
}

// CapabilitySelectionRequest is the object form of a permission-set selection: exactly one of
// intent (full or read_only) and granted_capability_ids. The members stay raw so that a member
// sent as null still counts as present.
type CapabilitySelectionRequest struct {
	Intent               json.RawMessage `json:"intent"`
	GrantedCapabilityIDs json.RawMessage `json:"granted_capability_ids"`
}

// CapabilitySelectionResponse is a granted set's capability selection: the stored intent, if
// any, and the capabilities it resolves to now.
type CapabilitySelectionResponse struct {
	Intent                string   `json:"intent,omitempty"`
	ResolvedCapabilityIDs []string `json:"resolved_capability_ids"`
}

// GrantResponse represents a user grant in the response.
type GrantResponse struct {
	ID                    string                                 `json:"id"`
	Principal             string                                 `json:"principal"`
	AgentID               string                                 `json:"agent_id"`
	ValidUntil            *time.Time                             `json:"valid_until,omitempty"`
	GrantedPermissionSets map[string][]string                    `json:"granted_permission_sets"`
	CapabilitySelections  map[string]CapabilitySelectionResponse `json:"capability_selections"`
	ReconsentRequired     bool                                   `json:"reconsent_required"`
	CreatedAt             string                                 `json:"created_at"`
	UpdatedAt             string                                 `json:"updated_at"`
}

// GetGrant handles GET /api/consent/agents/:agent-id/grants.
func (h *GrantsHandler) GetGrant(w http.ResponseWriter, r *http.Request) {
	principalValue, agentID, ok := h.extractPrincipalAndAgent(w, r)
	if !ok {
		return
	}

	grants, err := h.consentService.GetUserGrants(r.Context(), principalValue, agentID)
	if err != nil {
		if errors.Is(err, consent.ErrAgentNotFound) {
			h.logger.WarnContext(r.Context(), "agent not found", "agent_id", agentID, "principal", principalValue)
			h.writeError(r.Context(), w, http.StatusNotFound, "not found", "agent not found")
			return
		}

		h.logger.ErrorContext(r.Context(), "failed to get user grants", "agent_id", agentID, "principal", principalValue, "error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return
	}

	var response *GrantResponse
	if len(grants) > 0 {
		view, err := h.consentService.GrantView(r.Context(), grants[0])
		if err != nil {
			h.logger.ErrorContext(r.Context(), "failed to derive granted services", "agent_id", agentID, "principal", principalValue, "error", err)
			h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
			return
		}
		grantResponse := toGrantResponse(grants[0], view)
		response = &grantResponse
	}

	h.logger.InfoContext(r.Context(), "user grant retrieved", "agent_id", agentID, "principal", principalValue, "has_grant", response != nil)
	h.writeJSON(r.Context(), w, http.StatusOK, map[string]*GrantResponse{"data": response})
}

// CreateGrant handles POST /api/consent/agents/:agent-id/grants
// Creates or updates a grant (upsert semantics). For agents that declare
// permission sets, at least one PS must be included (FR-014).
//
// Response codes:
// - 201 Created: Grant created/updated
// - 400 Bad Request: Invalid request body or validation error
// - 401 Unauthorized: No principal in context
// - 404 Not Found: Agent doesn't exist
// - 500 Internal Server Error: Service error
func (h *GrantsHandler) CreateGrant(w http.ResponseWriter, r *http.Request) {
	principalValue, parsedAgentID, ok := h.extractPrincipalAndAgent(w, r)
	if !ok {
		return
	}
	agentID := parsedAgentID.String()

	// Parse request
	var req GrantRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.logger.WarnContext(r.Context(), "invalid request body",
			"error", err,
			"principal", principalValue,
			"agent_id", agentID)
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request", "request body must be valid JSON")
		return
	}

	// FR-029: Validate JWE session_token when present.
	sessionToken, parameterErr := sessionTokenParameter(r.URL.RawQuery)
	var sessionRedirectURI string
	var requestedServiceIDs []id.ServiceID
	var serviceScopeBindings map[string]id.ServiceID
	if sessionToken != "" || parameterErr != nil {
		var claims *ports.AuthorizationSession
		err := ports.ErrSessionInvalidToken
		if parameterErr == nil {
			claims, err = h.sessionTokenValidator.ValidateAuthorizationSessionToken(sessionToken, parsedAgentID, id.Principal(principalValue))
		}
		if err != nil {
			switch {
			case errors.Is(err, ports.ErrSessionExpired):
				logAuthorizationSessionRejected(r.Context(), h.logger, parsedAgentID, principalValue, reasonExpiredAuthorizationSession)
				h.writeError(r.Context(), w, http.StatusBadRequest, "session_expired", "authorization session has expired, please restart the authorization flow")
			case errors.Is(err, ports.ErrSessionAgentMismatch):
				logAuthorizationSessionRejected(r.Context(), h.logger, parsedAgentID, principalValue, reasonAgentMismatch)
				h.writeError(r.Context(), w, http.StatusBadRequest, "bad request", "authorization session does not match requested agent")
			case errors.Is(err, ports.ErrSessionPrincipalMismatch):
				logAuthorizationSessionRejected(r.Context(), h.logger, parsedAgentID, principalValue, reasonPrincipalMismatch)
				h.writeError(r.Context(), w, http.StatusForbidden, "forbidden", "authorization session does not belong to this user")
			case errors.Is(err, ports.ErrSessionInvalidToken):
				logAuthorizationSessionRejected(r.Context(), h.logger, parsedAgentID, principalValue, reasonInvalidAuthorizationSession)
				h.writeError(r.Context(), w, http.StatusBadRequest, "invalid_token", "authorization session token is invalid")
			default:
				h.logger.ErrorContext(r.Context(), "unexpected error validating authorization session token", "agent_id", agentID, "principal", principalValue, "error", err)
				h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
			}
			return
		}
		requestedServiceIDs, serviceScopeBindings = claims.RequestedServiceIDs, claims.ServiceScopeBindings
		sessionRedirectURI = claims.OriginalURL
		if sessionRedirectURI == "" {
			h.logger.ErrorContext(r.Context(), "authorization session token contains empty original_url",
				"agent_id", agentID, "principal", principalValue)
			h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
			return
		}
	}

	// Validate valid_until is in future
	if req.ValidUntil != nil && req.ValidUntil.Before(time.Now()) {
		h.logger.WarnContext(r.Context(), "valid_until is in the past",
			"valid_until", req.ValidUntil,
			"principal", principalValue,
			"agent_id", agentID)
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request", "valid_until must be in the future")
		return
	}

	// Parse permission set entries from map — sort for deterministic order
	entries, err := decodeSetSelections(req.GrantedPermissionSets)
	if err != nil {
		h.logger.WarnContext(r.Context(), "invalid permission set selection",
			"principal", principalValue,
			"agent_id", agentID)
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request", err.Error())
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].PermissionSetID.String() < entries[j].PermissionSetID.String()
	})

	// Create grant request
	grantReq := &consent.GrantRequest{
		Principal:             principalValue,
		AgentID:               parsedAgentID,
		ValidUntil:            req.ValidUntil,
		GrantedPermissionSets: entries,
		RequestedServiceIDs:   requestedServiceIDs,
		ServiceScopeBindings:  serviceScopeBindings,
	}

	handleGrantError := func(err error) {
		// Check for specific error types
		if errors.Is(err, consent.ErrAgentNotFound) {
			h.logger.WarnContext(r.Context(), "agent not found",
				"agent_id", agentID,
				"principal", principalValue)
			h.writeError(r.Context(), w, http.StatusNotFound, "agent not found", "")
			return
		}

		if errors.Is(err, consent.ErrInvalidScopes) {
			h.logger.WarnContext(r.Context(), "invalid scopes requested",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "invalid scopes", err.Error())
			return
		}

		if errors.Is(err, consent.ErrServiceNotFound) {
			h.logger.WarnContext(r.Context(), "service not found",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "service not found", err.Error())
			return
		}

		if errors.Is(err, consent.ErrMissingMandatoryPS) {
			h.logger.WarnContext(r.Context(), "missing mandatory permission set",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "missing mandatory permission set", err.Error())
			return
		}

		if errors.Is(err, consent.ErrInvalidCapabilitySelection) {
			h.logger.WarnContext(r.Context(), "invalid capability selection",
				"agent_id", agentID,
				"principal", principalValue)
			h.writeError(r.Context(), w, http.StatusBadRequest, "invalid capability selection",
				strings.TrimPrefix(err.Error(), consent.ErrInvalidCapabilitySelection.Error()+": "))
			return
		}

		if errors.Is(err, consent.ErrCapabilitySelectionConflict) {
			h.logger.WarnContext(r.Context(), "capability selection lacks a mandatory capability",
				"agent_id", agentID,
				"principal", principalValue)
			h.writeError(r.Context(), w, http.StatusConflict, "capability selection conflict",
				strings.TrimPrefix(err.Error(), consent.ErrCapabilitySelectionConflict.Error()+": "))
			return
		}

		if errors.Is(err, consent.ErrReadOnlyIntentConflict) {
			h.logger.WarnContext(r.Context(), "read-only intent conflicts with a mandatory write capability",
				"agent_id", agentID,
				"principal", principalValue)
			h.writeError(r.Context(), w, http.StatusConflict, "read-only intent conflict",
				strings.TrimPrefix(err.Error(), consent.ErrReadOnlyIntentConflict.Error()+": "))
			return
		}

		if errors.Is(err, consent.ErrInvalidServiceInclusion) {
			h.logger.WarnContext(r.Context(), "invalid service inclusion in grant",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "invalid service inclusion", err.Error())
			return
		}

		if errors.Is(err, consent.ErrUnconnectedServices) {
			h.logger.WarnContext(r.Context(), "grant submission includes services without active sessions",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "unconnected services", err.Error())
			return
		}

		if errors.Is(err, consent.ErrRequestedServiceNotSatisfied) {
			h.writeError(r.Context(), w, http.StatusBadRequest, "requested service not satisfied",
				strings.TrimPrefix(err.Error(), consent.ErrRequestedServiceNotSatisfied.Error()+": "))
			return
		}

		if errors.Is(err, consent.ErrGrantValidation) {
			h.logger.WarnContext(r.Context(), "grant validation failed",
				"agent_id", agentID,
				"principal", principalValue,
				"error", err)
			h.writeError(r.Context(), w, http.StatusBadRequest, "invalid request", err.Error())
			return
		}

		h.logger.ErrorContext(r.Context(), "failed to grant consent",
			"agent_id", agentID,
			"principal", principalValue,
			"error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
	}

	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	grant, view, err := h.consentService.GrantConsent(r.Context(), grantReq)
	if err != nil {
		handleGrantError(err)
		return
	}

	if grant == nil {
		h.logger.ErrorContext(r.Context(), "grant consent returned nil grant without error", "agent_id", agentID)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return
	}

	resp := map[string]interface{}{"data": toGrantResponse(grant, view)}
	if sessionRedirectURI != "" {
		// The protected continuation carries the same JWE; authorize re-entry revalidates it.
		separator := "?"
		if strings.Contains(sessionRedirectURI, "?") {
			separator = "&"
		}
		resp["redirect_url"] = sessionRedirectURI + separator + "session_token=" + url.QueryEscape(sessionToken)
	}
	h.writeJSON(r.Context(), w, http.StatusCreated, resp)
}

// RevokeGrant handles DELETE /api/consent/agents/{agent-id}/grants.
func (h *GrantsHandler) RevokeGrant(w http.ResponseWriter, r *http.Request) {
	principalValue, agentID, ok := h.extractPrincipalAndAgent(w, r)
	if !ok {
		return
	}

	httpmiddleware.FinalizeRequestSecurityContext(r.Context())
	if err := h.consentService.RevokeConsentForPrincipal(r.Context(), principalValue, agentID); err != nil {
		if errors.Is(err, consent.ErrGrantNotFound) {
			h.writeError(r.Context(), w, http.StatusNotFound, "not found", "no active grant exists for this agent")
			return
		}
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "an unexpected error occurred")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *GrantsHandler) extractPrincipalAndAgent(w http.ResponseWriter, r *http.Request) (id.Principal, id.AgentID, bool) {
	principalValue, ok := principal.FromContext(r.Context())
	if !ok || principalValue == "" {
		h.logger.WarnContext(r.Context(), "principal not found in context")
		h.writeError(r.Context(), w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return "", id.AgentID{}, false
	}

	rawAgentID := chi.URLParam(r, "agent-id")
	agentID, err := id.ParseAgentID(rawAgentID)
	if err != nil {
		h.logger.WarnContext(r.Context(), "invalid agent id format", "agent_id", rawAgentID)
		h.writeError(r.Context(), w, http.StatusBadRequest, "bad request", "agent ID must be a valid UUID")
		return "", id.AgentID{}, false
	}

	return id.Principal(principalValue), agentID, true
}

// toGrantResponse renders a UserGrant from the consent service's read model.
func toGrantResponse(grant *storage.UserGrant, view consent.GrantView) GrantResponse {
	psMap := make(map[string][]string, len(grant.GrantedPermissionSets))
	selections := make(map[string]CapabilitySelectionResponse, len(grant.GrantedPermissionSets))
	for _, entry := range grant.GrantedPermissionSets {
		services := view.IncludedServices[entry.PermissionSetID]
		svcIDs := make([]string, len(services))
		for i, svcID := range services {
			svcIDs[i] = svcID.String()
		}
		psMap[entry.PermissionSetID.String()] = svcIDs
		selection := view.CapabilitySelections[entry.PermissionSetID]
		capabilityIDs := make([]string, len(selection.ResolvedCapabilityIDs))
		for i, capabilityID := range selection.ResolvedCapabilityIDs {
			capabilityIDs[i] = capabilityID.String()
		}
		selections[entry.PermissionSetID.String()] = CapabilitySelectionResponse{Intent: string(selection.Intent), ResolvedCapabilityIDs: capabilityIDs}
	}

	return GrantResponse{
		ID:                    grant.ID.String(),
		Principal:             grant.Principal.String(),
		AgentID:               grant.AgentID.String(),
		ValidUntil:            grant.ValidUntil,
		GrantedPermissionSets: psMap,
		CapabilitySelections:  selections,
		ReconsentRequired:     view.ReconsentRequired,
		CreatedAt:             grant.CreatedAt.Format(time.RFC3339),
		UpdatedAt:             grant.UpdatedAt.Format(time.RFC3339),
	}
}

// decodeSetSelections decodes granted_permission_sets. Every value is an array of included
// service IDs or a CapabilitySelection object, and one request uses one form.
func decodeSetSelections(raw map[string]json.RawMessage) ([]consent.SetGrantRequest, error) {
	entries := make([]consent.SetGrantRequest, 0, len(raw))
	var objectForm, arrayForm bool
	for psStr, value := range raw {
		psID, err := id.ParsePermissionSetID(psStr)
		if err != nil {
			return nil, fmt.Errorf("permission set ID %q must be a valid UUID", psStr)
		}
		trimmed := bytes.TrimSpace(value)
		switch {
		case len(trimmed) > 0 && trimmed[0] == '[':
			arrayForm = true
			var svcStrs []string
			if err := json.Unmarshal(trimmed, &svcStrs); err != nil {
				return nil, fmt.Errorf("permission set %s: included services must be an array of service IDs", psStr)
			}
			svcIDs := make([]id.ServiceID, len(svcStrs))
			for i, svcStr := range svcStrs {
				svcID, err := id.ParseServiceID(svcStr)
				if err != nil {
					return nil, fmt.Errorf("service ID %q must be a valid UUID", svcStr)
				}
				svcIDs[i] = svcID
			}
			entries = append(entries, consent.SetGrantRequest{PermissionSetID: psID, IncludedServiceIDs: svcIDs})
		case len(trimmed) > 0 && trimmed[0] == '{':
			objectForm = true
			entry, err := decodeCapabilitySelection(psID, trimmed)
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry)
		default:
			return nil, fmt.Errorf("permission set %s: the selection must be an array of service IDs or a capability selection object", psStr)
		}
		if objectForm && arrayForm {
			return nil, errors.New("granted_permission_sets must not mix included-service arrays and capability selection objects")
		}
	}
	return entries, nil
}

func decodeCapabilitySelection(psID id.PermissionSetID, value []byte) (consent.SetGrantRequest, error) {
	var selection CapabilitySelectionRequest
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&selection); err != nil {
		return consent.SetGrantRequest{}, fmt.Errorf("permission set %s: the capability selection must hold only intent or granted_capability_ids", psID)
	}
	if (selection.Intent != nil) == (selection.GrantedCapabilityIDs != nil) {
		return consent.SetGrantRequest{}, fmt.Errorf("permission set %s: the capability selection must hold exactly one of intent and granted_capability_ids", psID)
	}
	if selection.Intent != nil {
		var intent storage.GrantIntent
		if err := json.Unmarshal(selection.Intent, &intent); err != nil || !intent.Valid() {
			return consent.SetGrantRequest{}, fmt.Errorf("permission set %s: intent must be full or read_only", psID)
		}
		return consent.SetGrantRequest{PermissionSetID: psID, Intent: intent}, nil
	}
	var values []string
	if err := json.Unmarshal(selection.GrantedCapabilityIDs, &values); err != nil || values == nil {
		return consent.SetGrantRequest{}, fmt.Errorf("permission set %s: granted_capability_ids must be an array", psID)
	}
	capabilityIDs := make([]id.CapabilityID, len(values))
	for i, value := range values {
		capabilityID, err := id.ParseCapabilityID(value)
		if err != nil {
			return consent.SetGrantRequest{}, fmt.Errorf("capability ID %q must be a valid UUID", value)
		}
		capabilityIDs[i] = capabilityID
	}
	return consent.SetGrantRequest{PermissionSetID: psID, CapabilityIDs: capabilityIDs}, nil
}

// writeJSON writes a JSON response.
func (h *GrantsHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data interface{}) {
	if err := writeBufferedJSON(w, statusCode, data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

// writeError writes an error response.
func (h *GrantsHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, error string, message string) {
	resp := ErrorResponse{
		Error:   error,
		Message: message,
	}
	h.writeJSON(ctx, w, statusCode, resp)
}
