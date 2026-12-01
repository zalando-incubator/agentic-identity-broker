package oauth2_sessions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
)

// Handler handles HTTP requests for OAuth2 sessions.
type Handler struct {
	service *oauth2session.OAuth2SessionService
	logger  *slog.Logger
}

// NewHandler creates a new handler.
func NewHandler(service *oauth2session.OAuth2SessionService, logger *slog.Logger) *Handler {
	return &Handler{
		service: service,
		logger:  logger,
	}
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"message": message,
	})
}

// ListSessions handles GET /api/third-party/sessions
func (h *Handler) ListSessions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Extract principal from context (set by middleware)
	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "unauthorized",
			"message": "principal not found in context",
		})
		return
	}

	// Fetch sessions from service
	summaries, err := h.service.ListUserSessions(ctx, id.Principal(principalValue))
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to list sessions", "principal", principalValue, "error", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "internal_error",
			"message": "failed to list sessions",
		})
		return
	}

	h.logger.InfoContext(ctx, "listed sessions", "principal", principalValue, "count", len(summaries))

	// Return response
	resp := map[string]interface{}{
		"data": map[string]interface{}{
			"sessions": summaries,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// InitiateFlow handles GET and POST /api/third-party/{serviceId}/oauth2/authorize.
// It initiates an OAuth2 authorization code flow with PKCE.
func (h *Handler) InitiateFlow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context in authorize request")
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "principal not found in context")
		return
	}

	serviceIDStr := chi.URLParam(r, "serviceId")
	safeServiceIDStr := strings.ReplaceAll(serviceIDStr, "\n", "")
	safeServiceIDStr = strings.ReplaceAll(safeServiceIDStr, "\r", "")
	if serviceIDStr == "" {
		h.logger.WarnContext(ctx, "missing service id in url path")
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "serviceId parameter required in path")
		return
	}

	parsedServiceID, err := id.ParseServiceID(serviceIDStr)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service id format in url path", "service_id", safeServiceIDStr)
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "serviceId must be a valid UUID")
		return
	}

	var redirectURI, consentStateID string
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			h.logger.WarnContext(ctx, "invalid oauth2 flow request", "service_id", safeServiceIDStr, "error", "invalid authorize request form")
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "invalid authorize request form")
			return
		}
		consentStateID = r.PostForm.Get("consent_state_id")
		if _, err := uuid.Parse(consentStateID); err != nil {
			h.logger.WarnContext(ctx, "invalid oauth2 flow request", "service_id", safeServiceIDStr, "error", "consent_state_id must be a UUID")
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "consent_state_id must be a UUID")
			return
		}
		redirectURI = r.PostForm.Get("redirect_uri")
	} else {
		redirectURI = r.URL.Query().Get("redirect_uri")
	}
	if redirectURI == "" {
		h.logger.WarnContext(ctx, "missing redirect_uri", "service_id", safeServiceIDStr)
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "redirect_uri is required")
		return
	}

	redirectURL, err := url.Parse(redirectURI)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid redirect_uri", "service_id", safeServiceIDStr, "redirect_uri", security.RedactURL(redirectURI), "reason", "invalid_redirect_uri")
		writeJSONError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri is not a valid URL")
		return
	}
	callbackURL, err := url.Parse(h.service.GetCallbackBaseURL())
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to parse callback base url", "callback_url", security.RedactURL(h.service.GetCallbackBaseURL()), "reason", "invalid_callback_base_url")
		writeJSONError(w, http.StatusInternalServerError, "server_error", "failed to validate redirect_uri")
		return
	}
	if redirectURL.Host != callbackURL.Host || redirectURL.Scheme != callbackURL.Scheme {
		h.logger.WarnContext(ctx, "redirect_uri origin mismatch",
			"redirect_host", redirectURL.Host,
			"configured_host", callbackURL.Host,
			"service_id", serviceIDStr)
		writeJSONError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri must be on the same origin as the configured public URL")
		return
	}
	redirectQuery := redirectURL.Query()
	redirectQuery.Del("consent_state")
	redirectQuery.Del("consent_state_id")
	redirectURL.RawQuery = redirectQuery.Encode()
	redirectURI = redirectURL.String()

	var result *oauth2session.InitiateFlowResult
	if consentStateID != "" {
		result, err = h.service.InitiateOAuth2FlowWithConsentState(
			ctx,
			id.Principal(principalValue),
			parsedServiceID,
			redirectURI,
			consentStateID,
		)
	} else {
		result, err = h.service.InitiateOAuth2Flow(ctx, id.Principal(principalValue), parsedServiceID, redirectURI)
	}
	if err != nil {
		if errors.Is(err, oauth2session.ErrStateTokenTooLarge) {
			writeJSONError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri produces an oversized OAuth2 state token")
			return
		}

		if errors.Is(err, oauth2session.ErrServiceNotFound) {
			h.logger.WarnContext(ctx, "service not found", "service_id", serviceIDStr)
			writeJSONError(w, http.StatusNotFound, "service_not_found", "third-party service not found")
			return
		}

		h.logSessionFailure(ctx, "failed to initiate oauth2 flow", principalValue, serviceIDStr, err)
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to initiate OAuth2 flow")
		return
	}

	h.logger.InfoContext(ctx, "oauth2 flow initiated",
		"principal", principalValue,
		"service_id", serviceIDStr,
		"auth_url_domain", extractDomain(result.AuthorizationURL))
	http.Redirect(w, r, result.AuthorizationURL, http.StatusFound) // #nosec G710 -- domain service builds this URL from the stored provider endpoint.
}

// extractDomain extracts domain from URL for logging
func extractDomain(urlStr string) string {
	if u, err := url.Parse(urlStr); err == nil {
		return u.Host
	}
	return "unknown"
}

// HandleCallback handles GET /api/third-party/{serviceId}/oauth2/callback
// Processes OAuth2 callback, exchanges code for tokens, stores encrypted session
func (h *Handler) HandleCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Extract principal from context (set by middleware)
	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context in callback")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "unauthorized",
			"message": "principal not found in context",
		})
		return
	}

	// Extract serviceId from URL path parameter
	serviceIDStr := chi.URLParam(r, "serviceId")
	if serviceIDStr == "" {
		h.logger.WarnContext(ctx, "missing service id in callback url path")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId parameter required in path",
		})
		return
	}

	parsedServiceID, err := id.ParseServiceID(serviceIDStr)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service id format in callback url path", "service_id", serviceIDStr)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId must be a valid UUID",
		})
		return
	}

	// Extract callback parameters from query
	query := r.URL.Query()
	callbackReq := &oauth2session.HandleCallbackRequest{
		ServiceID: parsedServiceID,
		Code:      query.Get("code"),
		State:     query.Get("state"),
		Error:     query.Get("error"),
	}

	// Validate that code and state are present
	if callbackReq.Error == "" && (callbackReq.Code == "" || callbackReq.State == "") {
		h.logger.WarnContext(ctx, "missing code or state in callback",
			"service_id", serviceIDStr,
			"has_code", callbackReq.Code != "",
			"has_state", callbackReq.State != "")

		redirectURL := "/sessions?error=invalid_callback&error_description=" +
			url.QueryEscape("Missing required OAuth2 parameters")
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}

	// Process the callback via service
	result, err := h.service.HandleCallback(ctx, id.Principal(principalValue), callbackReq)
	if err != nil {
		var authorizationError *oauth2session.AuthorizationCallbackError
		if errors.As(err, &authorizationError) {
			redirectURL := "/sessions?error=" + url.QueryEscape(authorizationError.Code()) +
				"&error_description=" + url.QueryEscape("Authorization failed - please try again")
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}
		// Check for specific error types
		if errors.Is(err, oauth2session.ErrPrincipalMismatch) {
			h.logger.ErrorContext(ctx, "principal mismatch in oauth2 callback",
				"service_id", serviceIDStr,
				"error", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "forbidden",
				"message": "principal mismatch",
			})
			return
		}

		// Check for service_id mismatch (cross-service attack attempt)
		if errors.Is(err, oauth2session.ErrServiceIDMismatch) {
			h.logger.ErrorContext(ctx, "service id mismatch in oauth2 callback",
				"service_id", serviceIDStr,
				"error", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "bad_request",
				"message": "service_id mismatch",
			})
			return
		}

		// Check for state token validation errors
		if errors.Is(err, oauth2session.ErrStateTokenExpired) {
			h.logger.WarnContext(ctx, "state token expired in callback",
				"service_id", serviceIDStr,
				"error", err)

			redirectURL := "/sessions?error=expired_token&error_description=" +
				url.QueryEscape("OAuth2 state token expired - please try again")
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}

		if errors.Is(err, oauth2session.ErrInvalidStateToken) {
			h.logger.WarnContext(ctx, "state token validation failed in callback",
				"service_id", serviceIDStr,
				"error", err)

			redirectURL := "/sessions?error=invalid_state&error_description=" +
				url.QueryEscape("OAuth2 state token invalid - please try again")
			http.Redirect(w, r, redirectURL, http.StatusFound)
			return
		}

		// Generic callback error - log and redirect
		h.logSessionFailure(ctx, "failed to handle oauth2 callback", principalValue, serviceIDStr, err)

		redirectURL := "/sessions?error=callback_failed&error_description=" +
			url.QueryEscape("Authorization failed - please try again")
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}

	h.logger.InfoContext(ctx, "oauth2 callback successful",
		"principal", principalValue,
		"service_id", serviceIDStr,
		"session_id", result.Session.ID)

	// Redirect to the original page that initiated the OAuth2 flow
	redirectURIStr := result.RedirectURI
	if redirectURIStr == "" {
		// Fallback to sessions page if redirectURI is not set (shouldn't happen)
		redirectURIStr = "/sessions"
	}

	// Parse redirect URI and add success parameters securely
	redirectURL, err := url.Parse(redirectURIStr)
	if err != nil {
		// If parsing fails, fall back to sessions page
		h.logger.ErrorContext(ctx, "failed to parse redirect uri",
			"service_id", serviceIDStr,
			"redirect_uri", security.RedactURL(redirectURIStr),
			"reason", "invalid_redirect_uri")
		http.Redirect(w, r, "/sessions", http.StatusFound)
		return
	}

	// Add success parameters to query
	redirectQuery := redirectURL.Query()
	redirectQuery.Set("success", "true")
	redirectQuery.Set("service_id", serviceIDStr)
	if result.ConsentStateID != "" {
		redirectQuery.Set("consent_state_id", result.ConsentStateID)
	}
	redirectURL.RawQuery = redirectQuery.Encode()

	http.Redirect(w, r, redirectURL.String(), http.StatusFound)
}

// GetSessionDetails handles GET /api/third-party/{serviceId}/session
// Returns session details including list of dependent agents.
func (h *Handler) GetSessionDetails(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Extract principal from context (set by middleware)
	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context in get session details request")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "unauthorized",
			"message": "principal not found in context",
		})
		return
	}

	// Extract serviceId from URL path parameter
	serviceIDStr := chi.URLParam(r, "serviceId")
	if serviceIDStr == "" {
		h.logger.WarnContext(ctx, "missing service id in url path")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId parameter required in path",
		})
		return
	}

	parsedServiceID, err := id.ParseServiceID(serviceIDStr)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service id format in url path", "service_id", serviceIDStr)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId must be a valid UUID",
		})
		return
	}

	// Fetch session details via service
	sessionWithAgents, err := h.service.GetSessionWithAgents(ctx, id.Principal(principalValue), parsedServiceID)
	if err != nil {
		// Check for specific error types
		if errors.Is(err, oauth2session.ErrSessionNotFound) {
			h.logger.WarnContext(ctx, "session not found", "service_id", serviceIDStr, "principal", principalValue)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "not_found",
				"message": "session not found",
			})
			return
		}

		if errors.Is(err, oauth2session.ErrUnauthorized) {
			h.logger.ErrorContext(ctx, "unauthorized access to session",
				"service_id", serviceIDStr,
				"principal", principalValue,
				"error", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "forbidden",
				"message": "you do not have access to this session",
			})
			return
		}

		// Generic error
		h.logger.ErrorContext(ctx, "failed to get session details",
			"principal", principalValue,
			"service_id", serviceIDStr,
			"error", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "internal_error",
			"message": "failed to retrieve session details",
		})
		return
	}

	h.logger.InfoContext(ctx, "retrieved session details",
		"principal", principalValue,
		"service_id", serviceIDStr,
		"dependent_agents", len(sessionWithAgents.DependentAgents))

	// Return response
	resp := map[string]interface{}{
		"data": map[string]interface{}{
			"session":               sessionWithAgents.Session,
			"dependent_agents":      sessionWithAgents.DependentAgents,
			"dependent_agent_count": len(sessionWithAgents.DependentAgents),
		},
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// TerminateSession handles DELETE /api/third-party/{serviceId}/session
// Deletes the session and its encrypted tokens.
func (h *Handler) TerminateSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context in terminate session request")
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "principal not found in context")
		return
	}

	serviceIDStr := chi.URLParam(r, "serviceId")
	if serviceIDStr == "" {
		h.logger.WarnContext(ctx, "missing service id in url path")
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "serviceId parameter required in path")
		return
	}

	parsedServiceID, err := id.ParseServiceID(serviceIDStr)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service id format in url path", "service_id", serviceIDStr)
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "serviceId must be a valid UUID")
		return
	}

	err = h.service.TerminateSession(ctx, id.Principal(principalValue), parsedServiceID)
	if err != nil {
		if errors.Is(err, oauth2session.ErrSessionNotFound) {
			h.logger.WarnContext(ctx, "session not found for termination", "service_id", serviceIDStr, "principal", principalValue)
			writeJSONError(w, http.StatusNotFound, "not_found", "session not found")
			return
		}

		if errors.Is(err, oauth2session.ErrUnauthorized) {
			h.logger.ErrorContext(ctx, "unauthorized termination attempt",
				"service_id", serviceIDStr,
				"principal", principalValue,
				"error", err)
			writeJSONError(w, http.StatusForbidden, "forbidden", "you do not have permission to terminate this session")
			return
		}

		h.logger.ErrorContext(ctx, "failed to terminate session",
			"principal", principalValue,
			"service_id", serviceIDStr,
			"error", err)
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to terminate session")
		return
	}

	h.logger.InfoContext(ctx, "session terminated successfully",
		"principal", principalValue,
		"service_id", serviceIDStr)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "session terminated successfully",
	})
}

// RefreshSession handles POST /api/third-party/{serviceId}/session/refresh
// Forces an OAuth2 access-token refresh using the stored refresh token.
func (h *Handler) RefreshSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	principalValue, ok := principal.FromContext(ctx)
	if !ok || principalValue == "" {
		h.logger.WarnContext(ctx, "principal not found in context in refresh session request")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "unauthorized",
			"message": "principal not found in context",
		})
		return
	}

	serviceIDStr := chi.URLParam(r, "serviceId")
	if serviceIDStr == "" {
		h.logger.WarnContext(ctx, "missing service id in refresh session request")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId parameter required in path",
		})
		return
	}

	parsedServiceID, err := id.ParseServiceID(serviceIDStr)
	if err != nil {
		h.logger.WarnContext(ctx, "invalid service id format in refresh session request", "service_id", serviceIDStr)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "invalid_request",
			"message": "serviceId must be a valid UUID",
		})
		return
	}

	summary, err := h.service.ForceRefreshSession(ctx, id.Principal(principalValue), parsedServiceID)
	if err != nil {
		var sourceError *model.CredentialSourceError
		switch {
		case errors.Is(err, oauth2session.ErrSessionNotFound):
			h.logger.WarnContext(ctx, "session not found for refresh", "service_id", serviceIDStr, "principal", principalValue)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "not_found",
				"message": "session not found",
			})
		case errors.Is(err, oauth2session.ErrRefreshRejected):
			writeJSONError(w, http.StatusConflict, "refresh_rejected", "refresh token rejected by provider; reauthentication required")
		case errors.As(err, &sourceError) && sourceError.Reason.IsIdentity():
			writeJSONError(w, http.StatusConflict, "refresh_unavailable", "service connection requires reauthentication")
		case errors.Is(err, oauth2session.ErrRefreshNotAvailable):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "refresh_unavailable",
				"message": "no valid refresh token available for this session",
			})
		case errors.Is(err, oauth2session.ErrRefreshFailed):
			h.logSessionFailure(ctx, "force refresh failed at upstream", principalValue, serviceIDStr, err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "refresh_failed",
				"message": "failed to refresh token with the third-party provider",
			})
		default:
			h.logSessionFailure(ctx, "failed to refresh session", principalValue, serviceIDStr, err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "internal_error",
				"message": "failed to refresh session",
			})
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": summary})
}

// RegisterRoutes registers all OAuth2 session routes with the router.
// Routes are relative to /api (e.g., "/third-party/sessions" becomes "/api/third-party/sessions")
func (h *Handler) RegisterRoutes(router chi.Router) {
	router.Get("/third-party/sessions", h.ListSessions)
	router.Get("/third-party/{serviceId}/oauth2/authorize", h.InitiateFlow)
	router.With(http.NewCrossOriginProtection().Handler).Post("/third-party/{serviceId}/oauth2/authorize", h.InitiateFlow)
	router.Get("/third-party/{serviceId}/oauth2/callback", h.HandleCallback)
	router.Get("/third-party/{serviceId}/session", h.GetSessionDetails)
	router.Delete("/third-party/{serviceId}/session", h.TerminateSession)
	router.Post("/third-party/{serviceId}/session/refresh", h.RefreshSession)
}

// logSessionFailure logs a session operation failure at the provider boundary as typed
// metadata. The wrapped cause can carry a provider URL with its query or a response body.
func (h *Handler) logSessionFailure(ctx context.Context, msg string, principalValue id.Principal, serviceID string, err error) {
	if errors.Is(err, model.ErrCredentialSourceUnavailable) {
		return
	}
	var operationErr *oauth2session.OperationError
	if errors.As(err, &operationErr) {
		h.logger.ErrorContext(ctx, msg, //nolint:sloglint // Each caller passes a constant message.
			"principal", principalValue,
			"service_id", serviceID,
			"failure", operationErr.Metadata())
		return
	}
	h.logger.ErrorContext(ctx, msg, //nolint:sloglint // Each caller passes a constant message.
		"principal", principalValue,
		"service_id", serviceID,
		"error_kind", security.ClassifyOutboundError(err))
}
