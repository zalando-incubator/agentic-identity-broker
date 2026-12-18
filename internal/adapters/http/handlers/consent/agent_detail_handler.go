// Package consent provides HTTP handlers for consent management APIs.
package consent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/go-chi/chi/v5"
)

// ServiceRequirementForUser represents a service requirement enriched with user session status.
// This is used in the consent screen to display which services the agent requires and user's connection status.
type ServiceRequirementForUser struct {
	ServiceID        string                 `json:"serviceId"`
	ServiceName      string                 `json:"serviceName"`
	IconSVG          *string                `json:"iconSvg,omitempty"`
	RequirementType  string                 `json:"requirementType"` // "mandatory" or "optional"
	RequiredScopes   []ScopeWithDescription `json:"requiredScopes"`
	ConnectionStatus string                 `json:"connectionStatus"` // "connected" or "not_connected"
}

// ScopeWithDescription represents an OAuth2 scope with its description.
type ScopeWithDescription struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// errSessionExpired is returned by resolveSessionContext when the JWE session token
// TTL has elapsed. Callers return "session_expired" so the frontend can restart the
// /oauth2/authorize flow.
var errSessionExpired = errors.New("authorization session expired")

// errInvalidToken is returned by resolveSessionContext when the JWE session token
// cannot be decrypted or unmarshalled (tampered, wrong key, truncated). Distinct from
// errSessionExpired to allow callers to log at appropriate severity.
var errInvalidToken = errors.New("authorization session token invalid")

var (
	errSessionAgentMismatch     = errors.New("authorization session does not match requested agent")
	errSessionPrincipalMismatch = errors.New("authorization session does not belong to this user")
)

// errInternalSession is returned by resolveSessionContext when session validation fails
// due to a server-side misconfiguration or invariant violation (not a bad client token).
var errInternalSession = errors.New("internal session validation error")

// AgentDetailHandler handles HTTP requests for retrieving detailed agent information.
// Implements User Story 2: Review Agent-Specific Grants (GET /api/consent/agents/{agent-id}).
// Phase 6 extension: Includes service requirements with user connection status.
type AgentDetailHandler struct {
	consentService        ConsentService
	sessionTokenValidator ports.SessionTokenValidator
	logger                *slog.Logger
}

// NewAgentDetailHandler creates a new agent detail handler.
func NewAgentDetailHandler(consentService ConsentService, logger *slog.Logger, sessionTokenValidator ports.SessionTokenValidator) *AgentDetailHandler {
	if logger == nil {
		panic("consent.NewAgentDetailHandler: logger must not be nil")
	}
	if sessionTokenValidator == nil {
		panic("AgentDetailHandler requires a non-nil SessionTokenValidator")
	}
	return &AgentDetailHandler{
		consentService:        consentService,
		sessionTokenValidator: sessionTokenValidator,
		logger:                logger,
	}
}

// CIMDMetadataResponse is included in the agent detail response when the authorization
// request originated from a CIMD-based client_id.
type CIMDMetadataResponse struct {
	ClientIDURL     string   `json:"client_id_url"`
	RedirectURI     string   `json:"redirect_uri"`
	VerifiedDomain  string   `json:"verified_domain"`
	RequestedScopes []string `json:"requested_scopes"`
	LogoURI         string   `json:"logo_uri,omitempty"`
}

// GetAgentDetailResponse represents the response for GET /api/consent/agents/{id}.
type GetAgentDetailResponse struct {
	Data AgentDetailData `json:"data"`
}

// AgentDetailData contains the unified agent detail response: display fields,
// services with connection status, permission sets, and active session IDs.
type AgentDetailData struct {
	Agent               AgentMetadata                  `json:"agent"`
	ConsentGranularity  string                         `json:"consent_granularity"`
	Services            []ServiceRequirementForUser    `json:"services"`
	PermissionSets      []PermissionSetWithRequirement `json:"permission_sets"`
	ActiveSessionIDs    []string                       `json:"active_session_service_ids"`
	ServiceRequirements []ServiceRequirementInfo       `json:"service_requirements"`
	CIMDMetadata        *CIMDMetadataResponse          `json:"cimd_metadata,omitempty"`
	// RequestedServiceIDs and RequestedServiceCoverage are derived from the sealed session
	// token and are always present ([] without one).
	RequestedServiceIDs      []string                   `json:"requested_service_ids"`
	RequestedServiceCoverage []RequestedServiceCoverage `json:"requested_service_coverage"`
}

// RequestedServiceCoverage explains one requested service's coverage and session usability.
type RequestedServiceCoverage struct {
	ServiceID              string                  `json:"service_id"`
	DisplayName            string                  `json:"display_name"`
	IconSVG                *string                 `json:"icon_svg,omitempty"`
	RequiredScopes         []string                `json:"required_scopes"`
	Usability              string                  `json:"usability"`
	CoveringPermissionSets []CoveringPermissionSet `json:"covering_permission_sets"`
}

// CoveringPermissionSet is a declared permission set that covers a requested service.
type CoveringPermissionSet struct {
	PermissionSetID        string               `json:"permission_set_id"`
	SuppliedRequiredScopes []string             `json:"supplied_required_scopes"`
	Usability              string               `json:"usability"`
	CoveringCapabilities   []CoveringCapability `json:"covering_capabilities"`
}

// publicUsability maps domain usability onto the API enum.
func publicUsability(usability servicescope.Usability) string {
	switch usability {
	case servicescope.UsabilityUsable:
		return "usable"
	case servicescope.UsabilityMissing:
		return "missing"
	case servicescope.UsabilityUnverifiableTransient:
		return "unavailable"
	default:
		return "unusable"
	}
}

func toRequestedServiceCoverage(outcomes []consent.RequestedServiceStatus) []RequestedServiceCoverage {
	coverage := make([]RequestedServiceCoverage, len(outcomes))
	for i, outcome := range outcomes {
		candidates := make([]CoveringPermissionSet, len(outcome.Candidates))
		for j, candidate := range outcome.Candidates {
			supplied := candidate.SuppliedRequiredScopes
			if supplied == nil {
				supplied = []string{}
			}
			covering := make([]CoveringCapability, len(candidate.Capabilities))
			for k, capability := range candidate.Capabilities {
				scopes := capability.SuppliedRequiredScopes
				if scopes == nil {
					scopes = []string{}
				}
				covering[k] = CoveringCapability{CapabilityID: capability.CapabilityID.String(), SuppliedRequiredScopes: scopes}
			}
			candidates[j] = CoveringPermissionSet{
				PermissionSetID:        candidate.PermissionSetID.String(),
				SuppliedRequiredScopes: supplied,
				Usability:              publicUsability(candidate.Usability),
				CoveringCapabilities:   covering,
			}
		}
		required := outcome.RequiredScopes
		if required == nil {
			required = []string{}
		}
		coverage[i] = RequestedServiceCoverage{
			ServiceID:              outcome.ServiceID.String(),
			DisplayName:            outcome.DisplayName,
			IconSVG:                outcome.IconSVG,
			RequiredScopes:         required,
			Usability:              publicUsability(outcome.Baseline),
			CoveringPermissionSets: candidates,
		}
	}
	return coverage
}

// CoveringCapability is one capability of a covering set that needs the requested service, with
// the agent-required scopes it supplies.
type CoveringCapability struct {
	CapabilityID           string   `json:"capability_id"`
	SuppliedRequiredScopes []string `json:"supplied_required_scopes"`
}

// AgentMetadata is the agent metadata portion of the unified response.
type AgentMetadata struct {
	ID                   string   `json:"agentId"`
	ClientID             string   `json:"client_id,omitempty"`
	ClientURIs           []string `json:"client_uris,omitempty"`
	DisplayName          string   `json:"display_name"`
	Description          string   `json:"description"`
	GovernanceURL        *string  `json:"governance_url,omitempty"`
	UserDocumentationURL *string  `json:"user_documentation_url,omitempty"`
	AgentInterfaceURL    *string  `json:"agent_interface_url,omitempty"`
	CreatedAt            string   `json:"created_at"`
	UpdatedAt            string   `json:"updated_at"`
}

// ServiceScopeInfo represents one service within a permission set.
type ServiceScopeInfo struct {
	ServiceID       string `json:"service_id"`
	RequirementType string `json:"requirement_type"`
}

// PermissionSetWithRequirement represents a permission set with its requirement type.
type PermissionSetWithRequirement struct {
	PermissionSet struct {
		ID            string             `json:"id"`
		Name          string             `json:"name"`
		Description   string             `json:"description"`
		ServiceScopes []ServiceScopeInfo `json:"service_scopes"`
	} `json:"permission_set"`
	RequirementType string                    `json:"requirement_type"`
	Capabilities    []CapabilityOfferResponse `json:"capabilities"`
	// ReadOnlyPreset and RequiredServiceIDs let the consent screen apply the broker's preset and
	// selection rules instead of copies of them.
	ReadOnlyPreset     []string `json:"read_only_preset"`
	RequiredServiceIDs []string `json:"required_service_ids"`
}

// CapabilityOfferResponse is one capability the agent may request in a permission set.
type CapabilityOfferResponse struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Description     string                 `json:"description"`
	ReadOnly        bool                   `json:"read_only"`
	RequirementType string                 `json:"requirement_type"`
	Group           CapabilityGroupSummary `json:"group"`
	ServiceIDs      []string               `json:"service_ids"`
}

// CapabilityGroupSummary names the group a capability belongs to.
type CapabilityGroupSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ServiceRequirementInfo represents a service requirement entry for the consent screen.
type ServiceRequirementInfo struct {
	ServiceID       string `json:"service_id"`
	RequirementType string `json:"requirement_type"`
}

// GetAgentDetail handles GET /api/consent/agents/{id}
// Returns detailed information about an agent and its required services with user session status.
// Only returns services that are configured as requirements for the agent (not all system services).
//
// Response codes:
// - 200 OK: Returns agent details and services with connection status
// - 400 Bad Request: Invalid agent ID format
// - 401 Unauthorized: Principal not found in context
// - 404 Not Found: Agent doesn't exist
// - 500 Internal Server Error: Service error
func (h *AgentDetailHandler) GetAgentDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agentID := chi.URLParam(r, "agent-id")

	if agentID == "" {
		h.logger.WarnContext(ctx, "agent id is missing in request")
		h.writeError(ctx, w, http.StatusBadRequest, "bad request", "agent ID is required")
		return
	}

	userID, ok := getPrincipalFromContext(ctx)
	if !ok {
		h.logger.WarnContext(ctx, "principal not found in context")
		h.writeError(ctx, w, http.StatusUnauthorized, "unauthorized", "principal required")
		return
	}

	parsedAgentID, parseErr := id.ParseAgentID(agentID)
	if parseErr != nil {
		h.logger.WarnContext(ctx, "invalid agent id format", "agent_id", agentID, "error", parseErr)
		h.writeError(ctx, w, http.StatusBadRequest, "bad request", "invalid agent ID format")
		return
	}

	userPrincipal := id.Principal(userID)

	detail, err := h.consentService.GetAgentConsentDetail(ctx, parsedAgentID, userPrincipal)
	if err != nil {
		if errors.Is(err, consent.ErrAgentNotFound) {
			h.logger.WarnContext(ctx, "agent not found", "agent_id", agentID)
			h.writeError(ctx, w, http.StatusNotFound, "not found", "agent not found")
			return
		}
		if errors.Is(err, consent.ErrMissingMandatoryPS) {
			h.logger.WarnContext(ctx, "agent permission-set configuration is missing", "agent_id", agentID, "error", err)
			h.writeError(ctx, w, http.StatusBadRequest, "missing mandatory permission set", err.Error())
			return
		}
		h.logger.ErrorContext(ctx, "failed to get agent consent detail", "agent_id", agentID, "error", err)
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}

	services := toServiceRequirementForUser(detail.ServiceRequirements)
	sortServiceRequirements(services)

	cimdMeta, requestedServiceIDs, err := h.resolveSessionContext(r, parsedAgentID)
	if err != nil {
		if errors.Is(err, errSessionExpired) {
			logAuthorizationSessionRejected(ctx, h.logger, parsedAgentID, userPrincipal, reasonExpiredAuthorizationSession)
			h.writeError(ctx, w, http.StatusBadRequest, "session_expired", "authorization session has expired, please restart the authorization flow")
			return
		}
		if errors.Is(err, errInvalidToken) {
			logAuthorizationSessionRejected(ctx, h.logger, parsedAgentID, userPrincipal, reasonInvalidAuthorizationSession)
			h.writeError(ctx, w, http.StatusBadRequest, "invalid_token", "authorization session token is invalid")
			return
		}
		if errors.Is(err, errSessionAgentMismatch) || errors.Is(err, errSessionPrincipalMismatch) {
			reason := reasonAgentMismatch
			if errors.Is(err, errSessionPrincipalMismatch) {
				reason = reasonPrincipalMismatch
			}
			logAuthorizationSessionRejected(ctx, h.logger, parsedAgentID, userPrincipal, reason)
			h.writeError(ctx, w, http.StatusBadRequest, "bad request", "invalid authorization session")
			return
		}
		if errors.Is(err, errInternalSession) {
			h.logger.ErrorContext(ctx, "internal session validation error", "agent_id", agentID, "error", err)
			h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
			return
		}
		h.logger.WarnContext(ctx, "authorization session error", "agent_id", agentID, "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "bad request", "invalid authorization session")
		return
	}

	outcomes := []consent.RequestedServiceStatus{}
	if len(requestedServiceIDs) > 0 {
		outcomes, err = h.consentService.RequestedServiceCoverage(ctx, userPrincipal, parsedAgentID, requestedServiceIDs)
		if err != nil {
			h.logger.ErrorContext(ctx, "failed to evaluate requested services", "agent_id", agentID, "error", err)
			h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
			return
		}
	}

	response := GetAgentDetailResponse{
		Data: h.buildResponse(ctx, detail, services, cimdMeta),
	}
	response.Data.RequestedServiceIDs = make([]string, len(requestedServiceIDs))
	for i, serviceID := range requestedServiceIDs {
		response.Data.RequestedServiceIDs[i] = serviceID.String()
	}
	response.Data.RequestedServiceCoverage = toRequestedServiceCoverage(outcomes)

	h.logger.InfoContext(ctx, "agent detail retrieved",
		"agent_id", agentID,
		"user_id", userID,
		"services_count", len(services))

	h.writeJSON(ctx, w, http.StatusOK, response)
}

func (h *AgentDetailHandler) buildResponse(ctx context.Context, detail *consent.AgentConsentDetail, services []ServiceRequirementForUser, cimdMeta *CIMDMetadataResponse) AgentDetailData {
	agent := detail.Agent
	agentResp := AgentMetadata{
		ID:                   agent.ID.String(),
		DisplayName:          agent.DisplayName,
		Description:          agent.Description,
		GovernanceURL:        agent.GovernanceURL,
		UserDocumentationURL: agent.UserDocumentationURL,
		AgentInterfaceURL:    agent.AgentInterfaceURL,
		CreatedAt:            agent.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:            agent.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if agent.ClientID != nil {
		agentResp.ClientID = agent.ClientID.String()
	}
	if len(agent.ClientURIs) > 0 {
		agentResp.ClientURIs = agent.ClientURIs
	}

	permissionSets := make([]PermissionSetWithRequirement, 0, len(detail.ResolvedPermissionSets))
	for _, entry := range detail.ResolvedPermissionSets {
		if entry.PermissionSet == nil {
			h.logger.WarnContext(ctx, "resolved permission set entry has no permission set, omitting")
			continue
		}
		serviceScopes := make([]ServiceScopeInfo, 0, len(entry.Services))
		for _, ss := range entry.Services {
			serviceScopes = append(serviceScopes, ServiceScopeInfo{
				ServiceID:       ss.ServiceID.String(),
				RequirementType: string(ss.RequirementType),
			})
		}
		item := PermissionSetWithRequirement{
			RequirementType:    string(entry.RequirementType),
			ReadOnlyPreset:     make([]string, len(entry.ReadOnlyPreset)),
			RequiredServiceIDs: make([]string, len(entry.RequiredServiceIDs)),
		}
		for i, capabilityID := range entry.ReadOnlyPreset {
			item.ReadOnlyPreset[i] = capabilityID.String()
		}
		for i, serviceID := range entry.RequiredServiceIDs {
			item.RequiredServiceIDs[i] = serviceID.String()
		}
		item.PermissionSet.ID = entry.PermissionSet.ID.String()
		item.PermissionSet.Name = entry.PermissionSet.Name
		item.PermissionSet.Description = entry.PermissionSet.Description
		item.PermissionSet.ServiceScopes = serviceScopes
		item.Capabilities = make([]CapabilityOfferResponse, len(entry.Capabilities))
		for i, offer := range entry.Capabilities {
			serviceIDs := make([]string, len(offer.ServiceIDs))
			for j, serviceID := range offer.ServiceIDs {
				serviceIDs[j] = serviceID.String()
			}
			item.Capabilities[i] = CapabilityOfferResponse{
				ID: offer.ID.String(), Name: offer.Name, Description: offer.Description, ReadOnly: offer.ReadOnly,
				RequirementType: string(offer.RequirementType),
				Group:           CapabilityGroupSummary{ID: offer.GroupID.String(), Name: offer.GroupName},
				ServiceIDs:      serviceIDs,
			}
		}
		permissionSets = append(permissionSets, item)
	}

	activeSessionIDs := make([]string, len(detail.ActiveSessionServiceIDs))
	for i, sid := range detail.ActiveSessionServiceIDs {
		activeSessionIDs[i] = sid.String()
	}

	serviceReqs := make([]ServiceRequirementInfo, len(agent.ServiceRequirements))
	for i, sr := range agent.ServiceRequirements {
		serviceReqs[i] = ServiceRequirementInfo{
			ServiceID:       sr.ServiceID.String(),
			RequirementType: string(sr.RequirementType),
		}
	}
	if len(serviceReqs) == 0 {
		for _, requirement := range detail.ServiceRequirements {
			serviceReqs = append(serviceReqs, ServiceRequirementInfo{
				ServiceID:       requirement.ServiceID.String(),
				RequirementType: string(requirement.RequirementType),
			})
		}
	}

	return AgentDetailData{
		Agent:               agentResp,
		ConsentGranularity:  string(agent.ConsentGranularity),
		Services:            services,
		PermissionSets:      permissionSets,
		ActiveSessionIDs:    activeSessionIDs,
		ServiceRequirements: serviceReqs,
		CIMDMetadata:        cimdMeta,
	}
}

func toServiceRequirementForUser(reqs []consent.ServiceRequirementStatus) []ServiceRequirementForUser {
	result := make([]ServiceRequirementForUser, len(reqs))
	for i, req := range reqs {
		scopes := make([]ScopeWithDescription, len(req.RequiredScopes))
		for j, s := range req.RequiredScopes {
			scopes[j] = ScopeWithDescription{Name: s.Name, Description: s.Description}
		}
		connStatus := "not_connected"
		if req.IsConnected {
			connStatus = "connected"
		}
		result[i] = ServiceRequirementForUser{
			ServiceID:        req.ServiceID.String(),
			ServiceName:      req.DisplayName,
			IconSVG:          req.IconSVG,
			RequirementType:  string(req.RequirementType),
			RequiredScopes:   scopes,
			ConnectionStatus: connStatus,
		}
	}
	return result
}

// writeJSON writes a JSON response.
func (h *AgentDetailHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data any) {
	if err := writeBufferedJSON(w, statusCode, data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

// writeError writes an error response.
func (h *AgentDetailHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, error string, message string) {
	resp := ErrorResponse{
		Error:   error,
		Message: message,
	}
	h.writeJSON(ctx, w, statusCode, resp)
}

// getPrincipalFromContext extracts the principal from the request context.
func getPrincipalFromContext(ctx context.Context) (id.Principal, bool) {
	return principal.FromContext(ctx)
}

// sortServiceRequirements sorts service requirements with mandatory services first, then optional.
func sortServiceRequirements(services []ServiceRequirementForUser) {
	for i := range len(services) {
		for j := i + 1; j < len(services); j++ {
			if services[i].RequirementType == "optional" && services[j].RequirementType == "mandatory" {
				services[i], services[j] = services[j], services[i]
			}
		}
	}
}

// resolveSessionContext decodes the session_token (when present) and returns CIMD display
// metadata extracted from the claims. The session_token itself is passed opaquely to the
// grants endpoint; authorization-resumption state (original_url, PKCE, state) stays server-side.
// CIMD agents require session_token — falling back to query params would reopen the
// metadata-spoofing surface. Non-CIMD/opaque flows do not use session tokens.
func (h *AgentDetailHandler) resolveSessionContext(r *http.Request, agentID id.AgentID) (*CIMDMetadataResponse, []id.ServiceID, error) {
	var requested []id.ServiceID
	sessionToken, err := sessionTokenParameter(r.URL.RawQuery)
	if err != nil {
		return nil, requested, err
	}
	if sessionToken == "" {
		return nil, requested, nil
	}

	userID, ok := getPrincipalFromContext(r.Context())
	if !ok {
		return nil, requested, fmt.Errorf("%w: principal not found in context", errInternalSession)
	}
	claims, err := h.sessionTokenValidator.ValidateAuthorizationSessionToken(sessionToken, agentID, id.Principal(userID))
	if err != nil {
		switch {
		case errors.Is(err, ports.ErrSessionExpired):
			return nil, requested, errSessionExpired
		case errors.Is(err, ports.ErrSessionAgentMismatch):
			return nil, requested, errSessionAgentMismatch
		case errors.Is(err, ports.ErrSessionPrincipalMismatch):
			return nil, requested, errSessionPrincipalMismatch
		case errors.Is(err, ports.ErrSessionInvalidToken):
			return nil, requested, errInvalidToken
		default:
			return nil, requested, fmt.Errorf("%w: unexpected error: %v", errInternalSession, err)
		}
	}

	requested = claims.RequestedServiceIDs

	if claims.CIMDMetadata == nil {
		return nil, requested, nil
	}

	u, err := url.Parse(claims.CIMDMetadata.ClientID)
	if err != nil {
		return nil, requested, fmt.Errorf("%w: invalid client_id in sealed session token", errInternalSession)
	}

	orig, err := url.Parse(claims.OriginalURL)
	if err != nil {
		return nil, requested, fmt.Errorf("%w: invalid original_url in sealed session token", errInternalSession)
	}
	q := orig.Query()

	requestedScopes := strings.Fields(q.Get("scope"))
	if len(requestedScopes) == 0 {
		requestedScopes = []string{}
	}

	return &CIMDMetadataResponse{
		ClientIDURL:     claims.CIMDMetadata.ClientID,
		RedirectURI:     q.Get("redirect_uri"),
		VerifiedDomain:  u.Hostname(),
		RequestedScopes: requestedScopes,
		LogoURI:         claims.CIMDMetadata.LogoURI,
	}, requested, nil
}
