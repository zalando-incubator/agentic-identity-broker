// Package tokenexchange provides domain types and services for RFC 8693 OAuth 2.0 Token Exchange.
package tokenexchange

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// TokenExchangeService orchestrates the RFC 8693 token exchange flow.
// It coordinates validation, authorization, and token retrieval across multiple components.
//
// The service implements the complete token exchange flow:
// 1. Validate token exchange request structure
// 2. Validate subject_token JWT signature and claims
// 3. Validate client_assertion JWT signature and claims
// 4. Extract user principal and agent client ID from tokens
// 5. Authorize privileged client via CEL expression evaluation
// 6. Lookup target service by resource URI
// 7. Verify user has granted agent access to service
// 8. Retrieve stored third-party tokens for user
// 9. Check whether the session requires reauthentication
// 10. Refresh expired access token if refresh token available
// 11. Return RFC 8693 compliant response
//
// Thread-safe: All methods are safe for concurrent use. The service maintains
// no mutable state, only dependency references.
type TokenExchangeService struct {
	capabilities capability.Resolver
	// jwtValidator validates JWT signatures and claims
	jwtValidator *JWTValidator

	// celEvaluator extracts claims and evaluates authorization policies
	celEvaluator *CELEvaluator

	// providerService provides service discovery by protected resources
	providerService *thirdparty.ThirdpartyOAuth2ProviderService

	// oauth2SessionService handles OAuth2 session lifecycle including token refresh
	oauth2SessionService *oauth2session.OAuth2SessionService

	// consentService verifies user has granted agent access
	consentService *consent.Service

	// permissionSetService resolves permission sets with caching (Phase 6 - US4)
	permissionSetService *permissionset.Service

	// agentRepository resolves agent client_id to internal UUID
	agentRepository ports.AgentRepository

	// config provides token exchange configuration
	config *ports.TokenExchangeConfig

	// agentSubject holds the agent-subject branch dependencies; serviceAccountTokens hands out
	// the linked account's token. Both fail closed when unset.
	agentSubject         agentSubjectReaders
	serviceAccountTokens ServiceAccountTokenProvider
}

// NewTokenExchangeService creates a new token exchange service.
// All dependencies are required and must not be nil.
//
// Parameters:
//   - jwtValidator: Validates JWT signatures and claims
//   - celEvaluator: Extracts claims and evaluates authorization policies
//   - providerService: Looks up services by protected resource
//   - oauth2SessionService: Handles OAuth2 session lifecycle including token refresh
//   - consentService: Verifies user grants and agent access
//   - permissionSetService: Resolves permission sets with caching (Phase 6 - US4)
//   - config: Token exchange configuration
//
// Returns error if any dependency is nil.
func NewTokenExchangeService(
	jwtValidator *JWTValidator,
	celEvaluator *CELEvaluator,
	providerService *thirdparty.ThirdpartyOAuth2ProviderService,
	oauth2SessionService *oauth2session.OAuth2SessionService,
	consentService *consent.Service,
	permissionSetService *permissionset.Service,
	agentRepository ports.AgentRepository,
	config *ports.TokenExchangeConfig,
) (*TokenExchangeService, error) {
	if jwtValidator == nil {
		return nil, fmt.Errorf("jwtValidator cannot be nil")
	}
	if celEvaluator == nil {
		return nil, fmt.Errorf("celEvaluator cannot be nil")
	}
	if providerService == nil {
		return nil, fmt.Errorf("providerService cannot be nil")
	}
	if oauth2SessionService == nil {
		return nil, fmt.Errorf("oauth2SessionService cannot be nil")
	}
	if consentService == nil {
		return nil, fmt.Errorf("consentService cannot be nil")
	}
	if permissionSetService == nil {
		return nil, fmt.Errorf("permissionSetService cannot be nil")
	}
	if agentRepository == nil {
		return nil, fmt.Errorf("agentRepository cannot be nil")
	}
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}
	if err := ValidateAuthorizationType(config.Authorization); err != nil {
		return nil, err
	}

	return &TokenExchangeService{
		jwtValidator:         jwtValidator,
		celEvaluator:         celEvaluator,
		providerService:      providerService,
		oauth2SessionService: oauth2SessionService,
		consentService:       consentService,
		permissionSetService: permissionSetService,
		agentRepository:      agentRepository,
		config:               config,
	}, nil
}

// ValidateAuthorizationType accepts only CEL for ordinary third-party exchange, which has no OPA
// engine; empty means the CEL default. OPA, in any letter case, is supported only on impersonation
// rules, and every other value fails rather than being ignored.
func ValidateAuthorizationType(cfg ports.AuthorizationConfig) error {
	switch {
	case cfg.Type == "" || cfg.Type == "cel":
		return nil
	case strings.EqualFold(cfg.Type, "opa"):
		return errors.New("token_exchange.authorization.type: OPA is supported only on impersonation rules")
	default:
		return errors.New(`token_exchange.authorization.type: must be "cel"`)
	}
}

// WithCapabilities sets the capability resolver that grant resolution uses. Grant coverage
// fails closed without it.
func (s *TokenExchangeService) WithCapabilities(capabilities capability.Resolver) *TokenExchangeService {
	s.capabilities = capabilities
	return s
}

// WithAgentSubject wires the agent-subject branch.
func (s *TokenExchangeService) WithAgentSubject(deps AgentSubjectDependencies) *TokenExchangeService {
	s.agentSubject = agentSubjectReaders{grants: deps.Grants, links: deps.Links, ceilings: deps.Ceilings, now: deps.Now}
	s.serviceAccountTokens = deps.Tokens
	return s
}

// GrantResolver returns the resolver for exchange steps 2–9a over this service's
// dependencies. It is stateless, so access evaluation and exchange resolve identically.
func (s *TokenExchangeService) GrantResolver() *GrantResolver {
	var consentBaseURL string
	if s.oauth2SessionService != nil {
		consentBaseURL = s.oauth2SessionService.GetCallbackBaseURL()
	}
	return &GrantResolver{
		jwtValidator:         s.jwtValidator,
		celEvaluator:         s.celEvaluator,
		providerService:      s.providerService,
		consentService:       s.consentService,
		permissionSetService: s.permissionSetService,
		capabilities:         s.capabilities,
		agentRepository:      s.agentRepository,
		agentSubject:         s.agentSubject,
		consentBaseURL:       consentBaseURL,
		serviceScope:         s.oauth2SessionService.ServiceScope,
	}
}

// Exchange processes a complete token exchange request.
// PHASE 5+: Full implementation deferred to Phase 5+.
// For Phase 4, resource-based service discovery is implemented in HTTP handler.
// This is the main orchestration method that will implement the full token exchange flow.
//
// Flow:
// 1. Validate request structure (grant_type, required parameters)
// 2. Validate subject_token JWT (signature, issuer, audience, expiration)
// 3. Validate client_assertion JWT (signature, issuer, audience, expiration)
// 4. Extract principal from subject_token via CEL
// 5. Extract agent_id from subject_token via CEL
// 6. Authorize privileged client via CEL expression evaluation
// 7. Normalize resource URI (remove trailing slashes)
// 8. Lookup service by resource URI
// 9. Verify user has granted agent access to service (BEFORE session check per T078)
// 10. Retrieve user's session and stored tokens for service
// 11. Check whether the session requires reauthentication (T076)
// 12. Refresh expired tokens if refresh_token available
// 13. Return RFC 8693 compliant response
//
// Per spec FR-048, token exchange endpoint detection happens in HTTP layer
// (checking grant_type parameter). This service assumes it's processing
// a token exchange request and will fail if given non-token-exchange requests.
//
// Error handling:
// - InvalidRequest: malformed request, missing required parameters
// - InvalidClient: invalid/missing client_assertion
// - InvalidGrant: invalid/expired subject_token, no session, or session requires reauthentication (T075, T076)
// - InvalidTarget: no service matches resource URI
// - AccessDenied: user has not granted agent access, or CEL authorization failed
// - ServerError: configuration/system errors
//
// Per SR-005 (Security Rule): Token values are never included in error messages
// or logs. Only metadata (issuer, audience) and request context.
//
// Per SR-058 (Audit Logging): Caller is responsible for logging token exchange
// success/failure with context (principal, service, agent). This method does not log.
//
// PHASE 8 NOTES (T075-T078):
// - T075: Return invalid_grant when no UserSession exists for principal+service
// - T076: Return invalid_grant when the provider rejected the refresh token or access expired without one
// - T077: Include service_id and re-auth hint in error_description
// - T078: CRITICAL - Grant check MUST occur BEFORE session check to prevent information leakage
func (s *TokenExchangeService) Exchange(ctx context.Context, req *TokenExchangeRequest) (_ *TokenExchangeResponse, err error) {
	var serviceRef ServiceRef
	var serviceScope string
	var authRef AuthorizationRef
	stage := StageRequestValidation
	defer func() {
		if err == nil {
			return
		}
		var tokenErr *TokenExchangeError
		if !errors.As(err, &tokenErr) {
			tokenErr = NewServerErrorWithCause("token exchange failed", err)
		}
		diagnostic := tokenErr.Diagnostic()
		if diagnostic.Detail() == DetailInternalUnclassified {
			diagnostic = NewDiagnostic(stage, DetailInternalUnclassified)
		}
		var sessionErr *oauth2session.OperationError
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) && !errors.As(err, &sessionErr) {
			diagnostic = NewDiagnostic(diagnostic.Stage(), DetailCallerCanceled)
		}
		if serviceScope != "" && tokenErr.ErrorURI() != "" {
			tokenErr = tokenErr.WithScope(serviceScope)
		}
		err = tokenErr.WithObservation(diagnostic, serviceRef, authRef)
	}()
	if ctx.Err() != nil {
		return nil, NewServerErrorWithCause("token exchange canceled", ctx.Err()).WithDiagnostic(NewDiagnostic(stage, DetailCallerCanceled))
	}

	// Step 1: Validate request structure
	if err := req.Validate(); err != nil {
		return nil, err
	}

	// Steps 2–9a: authoritative grant resolution shared with access evaluation.
	resolved, err := s.GrantResolver().Resolve(ctx, GrantResolutionRequest{
		SubjectToken:    req.SubjectToken,
		ClientAssertion: req.ClientAssertion,
		Resource:        req.Resource,
		GrantType:       req.GrantType,
		Scope:           req.Scope,
	})
	if err != nil {
		var tokenErr *TokenExchangeError
		if errors.As(err, &tokenErr) {
			stage = tokenErr.Diagnostic().Stage()
			serviceRef = tokenErr.Service()
			authRef = tokenErr.Authorization()
		}
		return nil, err
	}
	if resolved.SubjectCategory == id.SubjectCategoryAgent {
		serviceRef = ServiceRef{ID: resolved.Service.ID}
		authRef = agentAuthorizationRef(resolved.Agent.ID, agentSubjectObservation{grant: resolved.Grant, accountID: resolved.Account.ID})
		authRef.SubjectCategory = id.SubjectCategoryAgent
		stage = StageSessionLookup
		return s.exchangeAgentSubject(ctx, resolved, serviceRef, authRef)
	}
	principal, agent, service, grant := resolved.Principal, resolved.Agent, resolved.Service, resolved.Grant
	serviceRef = ServiceRef{ID: service.ID}
	serviceScope = s.oauth2SessionService.ServiceScope(service)
	authRef = authorizationRef(principal, agent.ID, grant)
	authRef.SubjectCategory = id.SubjectCategoryHuman
	serviceScopes := resolved.EffectiveScopes

	// Step 10: Get valid access token with session metadata (with transparent refresh if needed)
	// This single call handles:
	// - Fetching the session from storage
	// - Checking if access token is expired
	// - Automatically refreshing if refresh token is available
	// - Decrypting and returning valid token along with session metadata
	//
	// Per T075: invalid_grant if session doesn't exist
	// Per T076: invalid_grant if the session requires reauthentication
	stage = StageSessionLookup
	sessionCtx, sessionSpan := otel.Tracer("tokenexchange").Start(ctx, "tokenexchange.get_valid_access_token",
		trace.WithSpanKind(trace.SpanKindInternal))
	sessionObj, accessToken, err := s.oauth2SessionService.GetValidAccessToken(sessionCtx, principal, service.ID)
	sessionSpan.End()
	if err != nil {
		diagnostic := sessionDiagnostic(err)
		if diagnostic.Outcome() == OutcomeReauthRequired {
			return nil, NewInvalidGrantError("provider session is missing or unusable; re-authentication required").
				WithCause(err).WithErrorURI(s.oauth2SessionService.ServiceAuthorizeURL(service)).WithDiagnostic(diagnostic)
		}
		return nil, NewServerErrorWithCause("failed to get valid access token", err).WithDiagnostic(diagnostic)
	}

	// Step 11: Validate the session's scopes cover the effective scopes for the requested
	// service (FR-012, FR-013). Requires the session, so it runs after retrieval.
	stage = StageScopeValidation
	if len(serviceScopes) > 0 {
		sessionScopeSet := make(map[string]bool, len(sessionObj.Scope))
		for _, scope := range sessionObj.Scope {
			sessionScopeSet[scope] = true
		}
		var missingScopes []string
		for _, scope := range serviceScopes {
			if !sessionScopeSet[scope] {
				missingScopes = append(missingScopes, scope)
			}
		}
		if len(missingScopes) > 0 {
			return nil, NewInvalidGrantError("provider session does not cover required scopes; re-authentication required").
				WithErrorURI(s.oauth2SessionService.ServiceAuthorizeURL(service)).WithDiagnostic(NewDiagnostic(stage, DetailSessionScopeInsufficient))
		}
	}

	// Step 12: Build and return RFC 8693 response with permission set IDs (Phase 6 - US4)
	// Calculate expires_in from session's current access token expiration
	var expiresIn *int64
	if sessionObj.AccessTokenExpiresAt != nil {
		remaining := max(int64(0), int64(time.Until(*sessionObj.AccessTokenExpiresAt).Seconds()))
		expiresIn = &remaining
	}

	response := NewTokenExchangeResponseFull(
		accessToken,
		sessionObj.TokenType,
		AccessTokenType,
		"",
		strings.Join(sessionObj.Scope, " "),
		expiresIn,
	)

	// T051: Include granted_permission_sets in response (FR-012)
	response.GrantedPermissionSets = grantedPermissionSetMap(grant, resolved.Capabilities)
	response.Principal = principal
	response.AgentID = agent.ID.String()
	response.SubjectCategory = id.SubjectCategoryHuman
	response.Service = serviceRef
	response.Authorization = authRef

	return response, nil
}

// grantedPermissionSetMap is the deprecated granted_permission_sets member: each granted set with
// the services of its granted capabilities, or nil for a grant without entries.
func grantedPermissionSetMap(grant *storage.UserGrant, defs capability.Definitions) map[string][]string {
	if len(grant.GrantedPermissionSets) == 0 {
		return nil
	}
	psMap := make(map[string][]string, len(grant.GrantedPermissionSets))
	for _, entry := range grant.GrantedPermissionSets {
		included := capability.IncludedServices(entry.GrantedCapabilityIDs, defs)
		svcIDs := make([]string, len(included))
		for i, svcID := range included {
			svcIDs[i] = svcID.String()
		}
		psMap[entry.PermissionSetID.String()] = svcIDs
	}
	return psMap
}

// exchangeAgentSubject hands out the linked account's token for an agent subject that passed
// every decision rule. The response carries no principal and no scope.
func (s *TokenExchangeService) exchangeAgentSubject(ctx context.Context, resolved *ResolvedGrant, serviceRef ServiceRef, authRef AuthorizationRef) (*TokenExchangeResponse, error) {
	if s.serviceAccountTokens == nil {
		return nil, NewServerErrorWithCause(agentSubjectNotConfiguredAt, errors.New("service-account token provider is not wired")).
			WithDiagnostic(NewDiagnostic(StageSessionLookup, DetailInternalUnclassified))
	}
	result, err := s.serviceAccountTokens.ServiceAccountToken(ctx, oauth2session.ServiceAccountTokenRequest{
		AgentID:         resolved.Agent.ID,
		ServiceID:       resolved.Service.ID,
		AccountID:       resolved.Account.ID,
		EffectiveScopes: resolved.EffectiveScopes,
	})
	if err != nil {
		return nil, serviceAccountTokenError(err)
	}
	if err := s.requireUnchangedAgentGrant(ctx, resolved.Grant); err != nil {
		return nil, err
	}
	accessToken, err := result.Token.AccessToken.GetPlaintext()
	if err != nil || accessToken == "" {
		return nil, NewServerErrorWithCause("service-account token is unavailable", errors.New("token source returned no plaintext token")).
			WithDiagnostic(NewDiagnostic(StageSessionLookup, DetailInternalUnclassified))
	}
	var expiresIn *int64
	if result.Token.ExpiresAt != nil {
		// A stored JWT that expired after the session service checked it is never handed out.
		lifetime := result.Token.ExpiresAt.Sub(s.agentSubjectNow())
		if lifetime <= 0 {
			return nil, serviceAccountTokenError(oauth2session.ErrServiceAccountNotReady)
		}
		remaining := int64(lifetime.Seconds())
		expiresIn = &remaining
	}
	response := NewTokenExchangeResponseFull(accessToken, result.Token.TokenType, AccessTokenType, "", "", expiresIn)
	response.GrantedPermissionSets = grantedPermissionSetMap(resolved.Grant, resolved.Capabilities)
	response.AgentID = resolved.Agent.ID.String()
	response.SubjectCategory = id.SubjectCategoryAgent
	response.ExcessScopes = result.ExcessScopes
	response.Service = serviceRef
	response.Authorization = authRef
	return response, nil
}

// requireUnchangedAgentGrant reads the agent's grant again after the session service checked the
// link and read the credential. The same unexpired Grant Revision means the grant held the whole
// time, including while the link was checked, so a credential is never released on a grant and a
// link that did not hold together. A missing grant is a missing-grant denial; another revision is a
// stale-grant denial that a new request resolves against the current grant.
func (s *TokenExchangeService) requireUnchangedAgentGrant(ctx context.Context, checked *storage.UserGrant) error {
	if s.agentSubject.grants == nil || checked == nil {
		return NewServerErrorWithCause(agentSubjectNotConfiguredAt, errors.New("agent grant reader is not wired")).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailInternalUnclassified))
	}
	current, err := s.agentSubject.grants.Get(ctx, checked.AgentID)
	if errors.Is(err, ports.ErrNotFound) || (err == nil && current == nil) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailGrantMissing)
	}
	if err != nil {
		return NewServerErrorWithCause("failed to read the agent grant", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	if current.PrincipalKind != id.PrincipalKindAgent || current.AgentID != checked.AgentID ||
		current.ID != checked.ID || current.Version != checked.Version {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
	}
	if current.ExpiredAt(s.agentSubjectNow()) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantExpired, DetailGrantExpired)
	}
	return nil
}

// agentSubjectNow is the clock of the agent-subject branch.
func (s *TokenExchangeService) agentSubjectNow() time.Time {
	if s.agentSubject.now != nil {
		return s.agentSubject.now()
	}
	return time.Now()
}

// serviceAccountTokenError maps the exchange-time conditions of a service-account token to an
// agent-subject denial, and every other failure to a server error.
func serviceAccountTokenError(err error) *TokenExchangeError {
	switch {
	case errors.Is(err, oauth2session.ErrServiceAccountGone):
		return agentSubjectDenial(StageSessionLookup, agentDenialLinkMissing, DetailAccountLinkMissing).WithCause(err)
	case errors.Is(err, oauth2session.ErrServiceAccountCeilingExceeded):
		return agentSubjectDenial(StageSessionLookup, agentDenialCeilingExceeded, DetailAccountCeilingExceeded).WithCause(err)
	case errors.Is(err, oauth2session.ErrServiceAccountKindUnsupported):
		return agentSubjectDenial(StageSessionLookup, agentDenialKindUnsupported, DetailAccountKindUnsupported).WithCause(err)
	case errors.Is(err, oauth2session.ErrServiceAccountNotReady):
		return agentSubjectDenial(StageSessionLookup, agentDenialAccountNotReady, DetailAccountNotReady).WithCause(err)
	case errors.Is(err, oauth2session.ErrServiceAccountDecryption):
		return NewServerErrorWithCause("failed to read the service-account credential", err).
			WithDiagnostic(NewDiagnostic(StageSessionLookup, DetailAccountDecryptionFailed))
	case errors.Is(err, oauth2session.ErrServiceAccountUnavailable):
		return NewServerErrorWithCause("failed to read the linked service account", err).
			WithDiagnostic(NewDiagnostic(StageSessionLookup, DetailAccountRepositoryUnavailable))
	default:
		return NewServerErrorWithCause("failed to obtain the service-account token", err).WithDiagnostic(sessionDiagnostic(err))
	}
}
