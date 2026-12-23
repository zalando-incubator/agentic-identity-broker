// Package admin provides HTTP handlers for administrative APIs.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/canonical"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServicesHandler handles HTTP requests for third-party OAuth2 service CRUD operations.
type ServicesHandler struct {
	providerService *thirdparty.ThirdpartyOAuth2ProviderService
	config          *ports.Config
	logger          *slog.Logger
}

// NewServicesHandler creates a new services handler.
func NewServicesHandler(providerService *thirdparty.ThirdpartyOAuth2ProviderService, config *ports.Config, logger *slog.Logger) *ServicesHandler {
	if logger == nil {
		panic("admin.NewServicesHandler: logger must not be nil")
	}
	return &ServicesHandler{
		providerService: providerService,
		config:          config,
		logger:          logger,
	}
}

// ServiceRequest represents the request body for creating or updating a service. On create,
// Credential states the first credential. On update it repeats the credential block of a read.
type ServiceRequest struct {
	CanonicalID                *string                 `json:"canonical_id,omitempty"`
	DisplayName                string                  `json:"display_name"`
	IconSVG                    *string                 `json:"icon_svg,omitempty"`
	Credential                 json.RawMessage         `json:"credential,omitempty"`
	OAuth2Flavor               string                  `json:"oauth2_flavor,omitempty"`
	IssuerURI                  string                  `json:"issuer_uri"`
	Discovery                  DiscoveryConfigRequest  `json:"discovery"`
	Endpoints                  *OAuth2EndpointsRequest `json:"endpoints,omitempty"`
	Scopes                     []OAuthScopeRequest     `json:"scopes"`
	ProtectedResources         []string                `json:"protected_resources,omitempty"` // RFC 8693 resource URIs
	AuthorizationParams        map[string]string       `json:"authorization_params,omitempty"`
	refused                    refusedCredentialMembers
	clearCanonicalID           bool
	protectedResourcesProvided bool
	iconSVGProvided            bool
}

// UnmarshalJSON retains field presence so explicit null values are not omissions.
func (req *ServiceRequest) UnmarshalJSON(data []byte) error {
	type requestFields ServiceRequest
	type request struct {
		requestFields
		IconSVG **string `json:"icon_svg"`
	}
	var decoded request
	// Omission leaves a pointer to nil; explicit null clears the outer pointer.
	decoded.IconSVG = &decoded.requestFields.IconSVG
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields struct {
		refusedCredentialMembers
		CanonicalID                  json.RawMessage `json:"canonical_id"`
		ProtectedResources           json.RawMessage `json:"protected_resources"`
		ClientIDFile                 memberPresence  `json:"client_id_file"`
		ClientSecretFile             memberPresence  `json:"client_secret_file"`
		CredentialFiles              memberPresence  `json:"credential_files"`
		CredentialSourceTransitioned memberPresence  `json:"credential_source_transitioned"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.ClientIDFile || fields.ClientSecretFile || fields.CredentialFiles || fields.CredentialSourceTransitioned {
		return errors.New("credential file configuration and transition history are not service request fields")
	}
	*req = ServiceRequest(decoded.requestFields)
	req.refused = fields.refusedCredentialMembers
	req.clearCanonicalID = isJSONNull(fields.CanonicalID)
	req.protectedResourcesProvided = fields.ProtectedResources != nil && !isJSONNull(fields.ProtectedResources)
	if decoded.IconSVG == nil {
		req.IconSVG = nil
		req.iconSVGProvided = true
	} else {
		req.IconSVG = *decoded.IconSVG
		req.iconSVGProvided = req.IconSVG != nil
	}
	return nil
}

// DiscoveryConfigRequest represents the discovery configuration in requests.
type DiscoveryConfigRequest struct {
	EnableDiscovery bool    `json:"enable_discovery"`
	MetadataURL     *string `json:"metadata_url,omitempty"`
	ResourceURL     *string `json:"resource_url,omitempty"`
	ClientMethod    *string `json:"client_method,omitempty"` // Read-only; reject when supplied for resource discovery.
}

// OAuth2EndpointsRequest represents OAuth2 endpoints in requests.
type OAuth2EndpointsRequest struct {
	TokenEndpoint     string `json:"token_endpoint"`
	AuthorizeEndpoint string `json:"authorize_endpoint"`
}

// OAuthScopeRequest represents a scope in requests.
type OAuthScopeRequest struct {
	ScopeValue  string `json:"scope_value"`
	Description string `json:"description"`
}

// ServiceResponse represents the response body for service operations.
type ServiceResponse struct {
	ID                  string                    `json:"id"`
	CanonicalID         *string                   `json:"canonical_id"`
	DisplayName         string                    `json:"display_name"`
	IconSVG             *string                   `json:"icon_svg,omitempty"`
	Credential          ServiceCredentialResponse `json:"credential"`
	OAuth2Flavor        string                    `json:"oauth2_flavor"`
	IssuerURI           string                    `json:"issuer_uri"`
	Discovery           DiscoveryConfigResponse   `json:"discovery"`
	Endpoints           OAuth2EndpointsResponse   `json:"endpoints"`
	Scopes              []OAuthScopeResponse      `json:"scopes"`
	ProtectedResources  []string                  `json:"protected_resources,omitempty"` // RFC 8693 resource URIs
	AuthorizationParams map[string]string         `json:"authorization_params,omitempty"`
	Metadata            *ObjectMetadataResponse   `json:"metadata,omitempty"`
	CreatedAt           string                    `json:"created_at"`
	UpdatedAt           string                    `json:"updated_at"`
}

// DiscoveryConfigResponse represents the discovery configuration in responses.
type DiscoveryConfigResponse struct {
	EnableDiscovery                    bool    `json:"enable_discovery"`
	MetadataURL                        *string `json:"metadata_url,omitempty"`
	ResourceURL                        *string `json:"resource_url,omitempty"`
	ClientMethod                       *string `json:"client_method"`
	AuthorizationParamResourceStrategy *string `json:"authorization_param_resource_strategy"`
}

// OAuth2EndpointsResponse represents OAuth2 endpoints in responses.
type OAuth2EndpointsResponse struct {
	TokenEndpoint     string `json:"token_endpoint"`
	AuthorizeEndpoint string `json:"authorize_endpoint"`
}

// OAuthScopeResponse represents a scope in responses.
type OAuthScopeResponse struct {
	ScopeValue  string `json:"scope_value"`
	Description string `json:"description"`
}

// createClientAuthentication checks the first credential of a service before any discovery request.
func createClientAuthentication(req ServiceRequest, credential serviceCredentialMembers) (model.TokenEndpointAuthMethod, error) {
	if req.Discovery.ResourceURL != nil {
		switch {
		case req.Credential != nil:
			return "", errors.New("credential must be absent for protected-resource discovery")
		case req.Endpoints != nil:
			return "", errors.New("endpoints must be absent for protected-resource discovery")
		case req.Discovery.ClientMethod != nil:
			return "", errors.New("discovery.client_method must be selected by the broker")
		}
		return "", nil
	}
	if credential.CredentialSource.value == string(model.CredentialSourceFilesystem) && credential.ClientSecret.stated {
		return "", errors.New("inline credentials must be absent for filesystem credential_source")
	}
	if credential.TokenEndpointAuthMethod == nil {
		return "", nil
	}
	method := model.TokenEndpointAuthMethod(*credential.TokenEndpointAuthMethod)
	if method.IsAbsent() {
		return "", errors.New(`token_endpoint_auth_method: only "none" and "private_key_jwt" are accepted`)
	}
	if err := method.Validate(); err != nil {
		return "", err
	}
	if method.IsCIMDConfidential() {
		if credential.ClientID.value != "" {
			return "", errors.New(`client_id must be absent when token_endpoint_auth_method is "private_key_jwt"`)
		}
		if credential.ClientSecret.value != "" {
			return "", errors.New(`client_secret must be absent when token_endpoint_auth_method is "private_key_jwt"`)
		}
	}
	return method, nil
}

// setDiscoveryResponseDeadline leaves time to record a failed refresh after the outbound attempt.
func (h *ServicesHandler) setDiscoveryResponseDeadline(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Value(http.ServerContextKey) == nil {
		return true // A direct handler call has no server write deadline.
	}
	deadline := time.Now().Add(thirdparty.DiscoveryAttemptTimeout + 5*time.Second)
	if h.config != nil {
		read := h.config.Storage.Timeouts.Read
		deadline = deadline.Add(read).Add(read).Add(read).Add(h.config.Storage.Timeouts.Write)
	}
	if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil {
		h.logger.ErrorContext(r.Context(), "discovery response write deadline unavailable", "error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return false
	}
	return true
}

// CreateService handles POST /api/services
func (h *ServicesHandler) CreateService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.logger.WarnContext(ctx, "failed to read request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var req ServiceRequest
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&req); err != nil {
		h.logger.WarnContext(ctx, "failed to decode request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}

	if member := req.refused.first(); member != "" {
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", member+refusedOnCreate)
		return
	}
	var credential serviceCredentialMembers
	if err := decodeCredentialMember(req.Credential, true, &credential); err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	tokenEndpointAuthMethod, err := createClientAuthentication(req, credential)
	if err != nil {
		h.logger.WarnContext(ctx, "service validation failed", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}
	metadata, metadataProvided, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}

	skipHTTPSValidation := false
	if h.config != nil {
		skipHTTPSValidation = h.config.Security.SkipThirdpartyHTTPSValidation
	}

	// Parse and validate oauth2_flavor; default to "standard" when omitted,
	// or auto-detect "github" from token endpoint URL.
	flavor := model.OAuth2Flavor(req.OAuth2Flavor)
	if flavor == "" {
		var tokenEndpoint string
		if req.Endpoints != nil {
			tokenEndpoint = req.Endpoints.TokenEndpoint
		}
		flavor = model.InferOAuth2Flavor(tokenEndpoint)
	}

	// Build entity from request
	now := time.Now().UTC()
	serviceID := id.NewServiceID()
	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:                         serviceID,
		CanonicalID:                req.CanonicalID,
		DisplayName:                req.DisplayName,
		IconSVG:                    req.IconSVG,
		ClientID:                   id.ClientID(credential.ClientID.value),
		Secret:                     credential.secret(),
		CredentialSource:           model.CredentialSource(credential.CredentialSource.value),
		CredentialSourceProvided:   credential.CredentialSource.stated,
		ClientRegistration:         model.ClientRegistration(credential.ClientRegistration.value),
		ClientRegistrationProvided: credential.ClientRegistration.stated,
		ClientIDProvided:           credential.ClientID.stated,
		TokenEndpointAuthMethod:    tokenEndpointAuthMethod,
		Flavor:                     flavor,
		IssuerURI:                  req.IssuerURI,
		Discovery:                  model.DiscoveryConfig{EnableDiscovery: req.Discovery.EnableDiscovery, MetadataURL: req.Discovery.MetadataURL, ResourceURL: req.Discovery.ResourceURL},
		ProtectedResources:         req.ProtectedResources,
		AuthorizationParams:        req.AuthorizationParams,
		ObjectMetadata:             metadata,
		ObjectMetadataProvided:     metadataProvided,
		CreatedAt:                  now,
		UpdatedAt:                  now,
	}

	// Convert scopes
	entity.Scopes = make([]model.OAuthScope, len(req.Scopes))
	for i, scope := range req.Scopes {
		entity.Scopes[i] = model.OAuthScope{ScopeValue: scope.ScopeValue, Description: scope.Description}
	}

	if flavor != model.OAuth2FlavorGoogle && !req.Discovery.EnableDiscovery && req.Endpoints != nil {
		entity.Endpoints = model.OAuth2Endpoints{
			TokenEndpoint:     req.Endpoints.TokenEndpoint,
			AuthorizeEndpoint: req.Endpoints.AuthorizeEndpoint,
		}
	}

	if req.Discovery.ResourceURL != nil {
		if err := entity.ValidateDiscoveryRequest(); err != nil {
			h.writeDiscoveryRequestError(ctx, w, err)
			return
		}
	} else if err := entity.ValidateForCreate(skipHTTPSValidation); err != nil {
		h.logger.WarnContext(ctx, "service validation failed",
			"client_id", entity.ClientID,
			"error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	if flavor != model.OAuth2FlavorGoogle && req.Discovery.EnableDiscovery && req.Discovery.ResourceURL == nil {
		endpoints, err := storage.DiscoverOAuth2Endpoints(ctx, req.IssuerURI, req.Discovery.MetadataURL, skipHTTPSValidation)
		if err != nil {
			h.logger.WarnContext(ctx, "oauth2 endpoint discovery failed, falling back to manual endpoints",
				"issuer_uri", req.IssuerURI,
				"error", err)
			if req.Endpoints != nil {
				entity.Endpoints = model.OAuth2Endpoints{
					TokenEndpoint:     req.Endpoints.TokenEndpoint,
					AuthorizeEndpoint: req.Endpoints.AuthorizeEndpoint,
				}
			}
		} else {
			entity.Endpoints = model.OAuth2Endpoints{
				TokenEndpoint:     endpoints.TokenEndpoint,
				AuthorizeEndpoint: endpoints.AuthorizeEndpoint,
			}
		}

		if err := entity.ValidateForCreate(skipHTTPSValidation); err != nil {
			h.logger.WarnContext(ctx, "service validation failed",
				"client_id", entity.ClientID,
				"error", err)
			h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
			return
		}
	}

	entity.NormalizeProtectedResources()
	if req.Discovery.ResourceURL == nil {
		if err := entity.ValidateProtectedResources(); err != nil {
			h.logger.WarnContext(ctx, "protected_resources validation failed",
				"service_id", entity.ID,
				"error", err)
			h.writeError(ctx, w, http.StatusBadRequest, "validation failed", err.Error())
			return
		}
	}

	if req.Discovery.ResourceURL != nil && !h.setDiscoveryResponseDeadline(w, r) {
		return
	}

	// Create service (branch key provisioning and encryption handled by domain service)
	if err := h.providerService.Create(ctx, entity); err != nil {
		h.handleServiceMutationError(w, r, "CreateService", err, req.Discovery.ResourceURL != nil)
		return
	}

	resp := h.toResponse(entity)
	h.writeJSON(ctx, w, http.StatusCreated, resp)
}

// GetService handles GET /api/services/{service-id}
func (h *ServicesHandler) GetService(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()
	serviceID := chi.URLParam(r, "service-id")

	if serviceID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "service ID is required", "")
		return
	}

	parsedSvcID, err := h.providerService.ResolveID(ctx, serviceID)
	if err != nil {
		h.handleStorageError(w, r, "GetService", err)
		return
	}

	entity, err := h.providerService.Describe(ctx, parsedSvcID)
	if err != nil {
		h.handleStorageError(w, r, "GetService", err)
		return
	}

	w.Header().Set("ETag", strongETag(entity.Version))
	resp := h.toResponse(entity)
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

// GetDiscoveryStatus reads committed state without contacting the provider.
func (h *ServicesHandler) GetDiscoveryStatus(w http.ResponseWriter, r *http.Request) {
	if subject, ok := principal.FromContext(r.Context()); !ok || subject == "" {
		h.writeError(r.Context(), w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	serviceID := chi.URLParam(r, "service-id")
	if serviceID == "" {
		h.writeError(r.Context(), w, http.StatusBadRequest, "invalid service ID", "service ID is required")
		return
	}
	if _, err := id.ParseServiceID(serviceID); err != nil {
		if canonical.Validate(&serviceID) != nil {
			h.writeError(r.Context(), w, http.StatusBadRequest, "invalid service ID", "service ID is invalid")
			return
		}
	}
	parsedID, err := h.providerService.ResolveID(r.Context(), serviceID)
	if err != nil {
		h.handleStorageError(w, r, "GetDiscoveryStatus", err)
		return
	}
	status, err := h.providerService.GetDiscoveryStatus(r.Context(), parsedID)
	if err != nil {
		h.handleStorageError(w, r, "GetDiscoveryStatus", err)
		return
	}
	h.writeJSON(r.Context(), w, http.StatusOK, struct {
		Status        string     `json:"status"`
		ResourceURL   *string    `json:"resource_url"`
		IssuerURI     *string    `json:"issuer_uri"`
		ClientMethod  *string    `json:"client_method"`
		LastAttemptAt *time.Time `json:"last_attempt_at"`
		LastSuccessAt *time.Time `json:"last_success_at"`
		FailureReason *string    `json:"failure_reason"`
	}{status.Status, status.ResourceURL, status.IssuerURI, status.ClientMethod, status.LastAttemptAt, status.LastSuccessAt, status.FailureReason})
}

// UpdateService handles PUT /api/services/{service-id}
func (h *ServicesHandler) UpdateService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	serviceID := chi.URLParam(r, "service-id")

	if serviceID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "service ID is required", "")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var req ServiceRequest
	if err := json.Unmarshal(body, &req); err != nil {
		h.logger.WarnContext(ctx, "failed to decode request body", "error", err)
		h.writeError(ctx, w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}
	var echo serviceCredentialEchoRequest
	echoErr := decodeCredentialMember(req.Credential, false, &echo)
	member := req.refused.first()
	if member == "" && bool(echo.ClientSecret) {
		member = "credential.client_secret"
	}
	if member != "" {
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", member+refusedOnUpdate)
		return
	}
	if echoErr != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", echoErr.Error())
		return
	}
	expectedVersion, err := parseIfMatch(r)
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid If-Match", err.Error())
		return
	}
	if req.protectedResourcesProvided && expectedVersion == nil {
		h.writeError(ctx, w, http.StatusPreconditionRequired, "precondition required", "If-Match with a strong ETag is required when replacing protected_resources")
		return
	}
	metadata, metadataProvided, ok := h.requestMetadata(w, r, body)
	if !ok {
		return
	}
	if req.Discovery.ResourceURL != nil && !h.setDiscoveryResponseDeadline(w, r) {
		return
	}
	parsedSvcID, err := h.providerService.ResolveID(ctx, serviceID)
	if err != nil {
		h.handleStorageError(w, r, "UpdateService", err)
		return
	}

	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:                     parsedSvcID,
		CanonicalID:            req.CanonicalID,
		ClearCanonicalID:       req.clearCanonicalID,
		DisplayName:            req.DisplayName,
		IconSVG:                req.IconSVG,
		IconSVGProvided:        req.iconSVGProvided,
		Flavor:                 model.OAuth2Flavor(req.OAuth2Flavor),
		IssuerURI:              req.IssuerURI,
		Discovery:              model.DiscoveryConfig{EnableDiscovery: req.Discovery.EnableDiscovery, MetadataURL: req.Discovery.MetadataURL, ResourceURL: req.Discovery.ResourceURL},
		Scopes:                 make([]model.OAuthScope, len(req.Scopes)),
		ProtectedResources:     req.ProtectedResources,
		AuthorizationParams:    req.AuthorizationParams,
		ObjectMetadata:         metadata,
		ObjectMetadataProvided: metadataProvided,
		UpdatedAt:              time.Now().UTC(),
	}
	for i, scope := range req.Scopes {
		entity.Scopes[i] = model.OAuthScope{ScopeValue: scope.ScopeValue, Description: scope.Description}
	}
	if req.Endpoints != nil {
		entity.Endpoints = model.OAuth2Endpoints{TokenEndpoint: req.Endpoints.TokenEndpoint, AuthorizeEndpoint: req.Endpoints.AuthorizeEndpoint}
	}
	if req.Discovery.ResourceURL != nil && req.Discovery.ClientMethod != nil {
		entity.Discovery.ClientMethod = model.ClientBootstrapMethod(*req.Discovery.ClientMethod)
	}

	if err := h.providerService.UpdateConfiguration(ctx, entity, echo.toDomain(), expectedVersion); err != nil {
		if message, refused := configurationConflictMessage(err); refused {
			h.writeError(ctx, w, http.StatusConflict, "conflict", message)
			return
		}
		var storageErr *storage.StorageError
		if expectedVersion != nil && errors.Is(err, storage.ErrProviderVersionStale) && errors.As(err, &storageErr) {
			h.writeError(ctx, w, http.StatusPreconditionFailed, "precondition failed", storageErr.Message)
			return
		}
		h.handleServiceMutationError(w, r, "UpdateService", err, req.Discovery.ResourceURL != nil)
		return
	}

	if req.Discovery.ResourceURL == nil {
		h.logger.InfoContext(ctx, "oauth2 service updated",
			"service_id", entity.ID,
			"client_id", entity.ClientID)
	}

	resp := h.toResponse(entity)
	w.Header().Set("ETag", strongETag(entity.Version))
	h.writeJSON(ctx, w, http.StatusOK, resp)
}

func parseStrongETag(value string) (int64, error) {
	if len(value) < 3 || strings.HasPrefix(value, "W/") || value[0] != '"' || value[len(value)-1] != '"' {
		return 0, errors.New("strong ETag required")
	}
	version, err := strconv.ParseInt(value[1:len(value)-1], 10, 64)
	if err != nil || version < 1 {
		return 0, errors.New("invalid ETag")
	}
	return version, nil
}

func strongETag(version int64) string {
	return `"` + strconv.FormatInt(version, 10) + `"`
}

func isJSONNull(value json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(value), []byte("null"))
}

// DeleteService handles DELETE /api/services/:service-id
func (h *ServicesHandler) DeleteService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	serviceID := chi.URLParam(r, "service-id")

	if serviceID == "" {
		h.writeError(ctx, w, http.StatusBadRequest, "service ID is required", "")
		return
	}

	// Delete via domain service
	parsedSvcID, err := h.providerService.ResolveID(ctx, serviceID)
	if err != nil {
		h.handleStorageError(w, r, "DeleteService", err)
		return
	}

	if err := h.providerService.Delete(ctx, parsedSvcID); err != nil {
		// Special handling for conflict errors (grants exist); use errors.As for wrapped errors
		var conflictErr *storage.StorageError
		if errors.As(err, &conflictErr) && conflictErr.Kind == storage.ErrorKindConflict {
			message := conflictErr.Message
			h.logger.WarnContext(ctx, "service deletion blocked due to existing grants",
				"service_id", serviceID,
				"error", message)
			h.writeError(ctx, w, http.StatusConflict, "conflict", message)
			return
		}

		h.handleStorageError(w, r, "DeleteService", err)
		return
	}

	h.logger.InfoContext(ctx, "oauth2 service deleted", "service_id", serviceID)

	// Return 204 No Content
	w.WriteHeader(http.StatusNoContent)
}

// ListServices handles GET /api/services
func (h *ServicesHandler) ListServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Prefer")
	ctx := r.Context()

	entities, err := h.providerService.DescribeAll(ctx)
	if err != nil {
		h.handleStorageError(w, r, "ListServices", err)
		return
	}

	responses := make([]ServiceResponse, len(entities))
	for i, entity := range entities {
		responses[i] = h.toResponse(entity)
	}

	h.writeJSON(ctx, w, http.StatusOK, responses)
}

// toResponse converts a ThirdpartyOAuth2ProviderEntity to ServiceResponse.
func (h *ServicesHandler) toResponse(entity *model.ThirdpartyOAuth2ProviderEntity) ServiceResponse {
	scopes := make([]OAuthScopeResponse, len(entity.Scopes))
	for i, scope := range entity.Scopes {
		scopes[i] = OAuthScopeResponse{
			ScopeValue:  scope.ScopeValue,
			Description: scope.Description,
		}
	}

	// Normalize flavor: if empty, use default.
	flavor := entity.Flavor
	if flavor == "" {
		flavor = model.DefaultOAuth2Flavor
	}
	response := ServiceResponse{
		ID:           entity.ID.String(),
		CanonicalID:  entity.CanonicalID,
		DisplayName:  entity.DisplayName,
		IconSVG:      entity.IconSVG,
		Metadata:     objectMetadataResponse(entity.ObjectMetadata),
		Credential:   toServiceCredentialResponse(entity.CredentialMetadata()),
		OAuth2Flavor: flavor.String(),
		IssuerURI:    entity.IssuerURI,
		Discovery: DiscoveryConfigResponse{
			EnableDiscovery: entity.Discovery.EnableDiscovery,
			MetadataURL:     entity.Discovery.MetadataURL,
			ResourceURL:     entity.Discovery.ResourceURL,
		},
		Endpoints: OAuth2EndpointsResponse{
			TokenEndpoint:     entity.Endpoints.TokenEndpoint,
			AuthorizeEndpoint: entity.Endpoints.AuthorizeEndpoint,
		},
		Scopes:              scopes,
		ProtectedResources:  entity.ProtectedResources,
		AuthorizationParams: entity.AuthorizationParams,
		CreatedAt:           entity.CreatedAt.Format(time.RFC3339),
		UpdatedAt:           entity.UpdatedAt.Format(time.RFC3339),
	}
	if entity.Discovery.ClientMethod != "" {
		clientMethod := string(entity.Discovery.ClientMethod)
		response.Discovery.ClientMethod = &clientMethod
	}
	if entity.Discovery.ResourceURL != nil {
		strategy := "derived"
		if entity.ResourceExplicit {
			strategy = "pinned"
		}
		response.Discovery.AuthorizationParamResourceStrategy = &strategy
	}

	return response
}

func (h *ServicesHandler) writeDiscoveryRequestError(ctx context.Context, w http.ResponseWriter, err error) {
	if errors.Is(err, model.ErrUnsafeDiscoveryResourceURL) {
		h.writeDiscoveryError(ctx, w, &thirdparty.DiscoveryError{Code: "unsafe_destination"})
		return
	}
	message := err.Error()
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		message = storageErr.Message
	}
	h.writeError(ctx, w, http.StatusBadRequest, "validation failed", message)
}

// handleServiceMutationError keeps remote discovery and registration errors out of handler logs.
func (h *ServicesHandler) handleServiceMutationError(w http.ResponseWriter, r *http.Request, operation string, err error, resourceDiscovery bool) {
	if !resourceDiscovery {
		h.handleStorageError(w, r, operation, err)
		return
	}
	if errors.Is(r.Context().Err(), context.Canceled) {
		return
	}
	var discoveryErr *thirdparty.DiscoveryError
	if errors.As(err, &discoveryErr) {
		h.writeDiscoveryError(r.Context(), w, discoveryErr)
		return
	}
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindConflict {
		if errors.Is(storageErr, storage.ErrDuplicateDCRClientIdentity) {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", "duplicate_client_identity")
			return
		}
		if errors.Is(storageErr, storage.ErrIssuerChangeHasSessions) {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", "issuer_change_requires_no_sessions")
			return
		}
		if errors.Is(storageErr, storage.ErrResourceChangeHasSessions) {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", "resource_change_requires_no_sessions")
			return
		}
		if errors.Is(storageErr, storage.ErrProtectedResourceOwned) {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", "protected resource URI already configured for another service")
			return
		}
		h.writeError(r.Context(), w, http.StatusConflict, "conflict", "service conflict")
		return
	}
	if storageErr != nil && storageErr.Kind == storage.ErrorKindNotFound {
		h.writeError(r.Context(), w, http.StatusNotFound, "service not found", storageErr.Message)
		return
	}
	if storageErr != nil && storageErr.Kind == storage.ErrorKindValidation {
		h.writeDiscoveryRequestError(r.Context(), w, storageErr)
		return
	}
	failureClass := "internal_failure"
	if storageErr != nil {
		failureClass = "storage_" + string(storageErr.Kind)
	}
	h.logger.ErrorContext(r.Context(), "discovery service mutation failed", "operation", operation, "failure_class", failureClass)
	h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
}

// handleStorageError converts storage errors to HTTP responses.
func (h *ServicesHandler) handleStorageError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	var discoveryErr *thirdparty.DiscoveryError
	if errors.As(err, &discoveryErr) {
		h.writeDiscoveryError(r.Context(), w, discoveryErr)
		return
	}
	var storageErr *storage.StorageError
	if !errors.As(err, &storageErr) {
		h.logger.ErrorContext(r.Context(), "unexpected error type", "operation", operation, "error", err)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
		return
	}
	if errors.Is(storageErr, storage.ErrResourceChangeHasSessions) {
		h.writeError(r.Context(), w, http.StatusConflict, "conflict", "resource_change_requires_no_sessions")
		return
	}
	if errors.Is(storageErr, storage.ErrProtectedResourceOwned) {
		h.writeError(r.Context(), w, http.StatusConflict, "conflict", "protected resource URI already configured for another service")
		return
	}

	switch storageErr.Kind {
	case storage.ErrorKindNotFound:
		h.writeError(r.Context(), w, http.StatusNotFound, "service not found", storageErr.Message)
	case storage.ErrorKindConflict:
		message := storageErr.Message
		if strings.Contains(message, "grants reference it") {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", message)
		} else {
			h.writeError(r.Context(), w, http.StatusConflict, "conflict", storageErr.Message)
		}
	case storage.ErrorKindValidation:
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", storageErr.Message)
	case storage.ErrorKindTimeout:
		h.writeError(r.Context(), w, http.StatusGatewayTimeout, "operation timed out", storageErr.Message)
	default:
		h.logger.ErrorContext(r.Context(), "storage operation failed", "operation", operation, "kind", storageErr.Kind, "error", storageErr)
		h.writeError(r.Context(), w, http.StatusInternalServerError, "internal server error", "")
	}
}

// writeDiscoveryError returns only approved failure codes, never remote response text.
func (h *ServicesHandler) writeDiscoveryError(ctx context.Context, w http.ResponseWriter, discoveryErr *thirdparty.DiscoveryError) {
	status, category := http.StatusBadRequest, "discovery failed"
	switch discoveryErr.Code {
	case "resource_metadata_not_found", "resource_metadata_unavailable", "resource_metadata_invalid",
		"resource_mismatch", "authorization_server_missing", "issuer_selection_required",
		"issuer_not_advertised", "authorization_server_metadata_not_found",
		"authorization_server_metadata_unavailable", "authorization_server_metadata_invalid",
		"issuer_mismatch", "unsafe_destination", "response_too_large":
	case "no_compatible_client_method", "cimd_unavailable", "client_registration_rejected",
		"client_name_unconfigured", "client_registration_invalid", "client_method_changed":
		category = "client registration failed"
	case "timeout":
		status = http.StatusGatewayTimeout
	case "duplicate_client_identity", "issuer_change_requires_no_sessions", "resource_change_requires_no_sessions":
		status, category = http.StatusConflict, "conflict"
	default:
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
		return
	}

	if discoveryErr.Code == "issuer_selection_required" {
		if len(discoveryErr.AuthorizationServers) < 2 {
			h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
			return
		}
		seen := make(map[string]struct{}, len(discoveryErr.AuthorizationServers))
		for _, issuer := range discoveryErr.AuthorizationServers {
			parsed, err := url.Parse(issuer)
			if err != nil || model.ValidatePublicHTTPSURL(issuer) != nil || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(issuer, "#") {
				h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
				return
			}
			if _, exists := seen[issuer]; exists {
				h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
				return
			}
			seen[issuer] = struct{}{}
		}
		h.writeJSON(ctx, w, status, struct {
			Error                string   `json:"error"`
			Message              string   `json:"message"`
			AuthorizationServers []string `json:"authorization_servers"`
		}{category, discoveryErr.Code, discoveryErr.AuthorizationServers})
		return
	}

	h.writeError(ctx, w, status, category, discoveryErr.Code)
}

// writeJSON writes a JSON response.
func (h *ServicesHandler) writeJSON(ctx context.Context, w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.ErrorContext(ctx, "failed to encode response", "error", err)
	}
}

// writeError writes an error response.
func (h *ServicesHandler) writeError(ctx context.Context, w http.ResponseWriter, statusCode int, error string, message string) {
	resp := ErrorResponse{
		Error:   error,
		Message: message,
	}
	h.writeJSON(ctx, w, statusCode, resp)
}

// requestMetadata reads the metadata member and its presence. A Service
// update that omits it keeps the stored value.
func (h *ServicesHandler) requestMetadata(w http.ResponseWriter, r *http.Request, body []byte) (model.ObjectMetadata, bool, bool) {
	metadata, present, err := decodeRequestMetadata(body)
	if err != nil {
		h.logger.WarnContext(r.Context(), "metadata validation failed", "error", err)
		h.writeError(r.Context(), w, http.StatusBadRequest, "validation failed", err.Error())
		return model.ObjectMetadata{}, false, false
	}
	return metadata, present, true
}
