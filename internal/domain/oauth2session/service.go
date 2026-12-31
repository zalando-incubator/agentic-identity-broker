// Package oauth2session manages OAuth2 authorization flows and session management.
//
// Encryption Integration:
//
// This service handles encryption and decryption of OAuth tokens using envelope encryption.
// Tokens are encrypted before storage and decrypted on retrieval using the EncryptionPort.
// The storage repository (UserSessionRepository) operates on opaque encrypted bytes and
// is unaware of encryption mechanics, maintaining hexagonal architecture purity.
//
// Key Methods:
// - storeSession(): Encrypts tokens before repository.Create()
// - DecryptAccessToken(): Decrypts access token for use
// - DecryptRefreshToken(): Decrypts refresh token for use
//
// Encryption Context:
// All encryption uses context binding: {"service_id": "<oauth2-service-id>"}
// This context is bound as Additional Authenticated Data (AAD) to prevent cross-service token reuse.
package oauth2session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	domjwe "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwe"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const maxProviderStateBytes = 6000

const maxTokenResponseBytes = 1 << 20

// AuthorizationCallbackError contains only a known RFC 6749 authorization error code.
// Remote error descriptions and unrecognized codes never leave the callback boundary.
type AuthorizationCallbackError struct {
	code string
}

func (e *AuthorizationCallbackError) Error() string {
	return "OAuth2 authorization failed: " + e.code
}

func (e *AuthorizationCallbackError) Code() string { return e.code }

func safeAuthorizationErrorCode(code string) string {
	switch code {
	case "invalid_request", "unauthorized_client", "access_denied", "unsupported_response_type",
		"invalid_scope", "server_error", "temporarily_unavailable":
		return code
	default:
		return "callback_failed"
	}
}

func addProviderAuthorizationParams(values url.Values, params map[string]string) {
	for name, value := range params {
		if !model.IsReservedAuthorizationParamName(name) {
			values.Set(name, value)
		}
	}
}

// discoveryResource returns the persisted resource only for protected-resource
// discovery. A malformed stored configuration must not produce an unbound token.
func discoveryResource(entity *model.ThirdpartyOAuth2ProviderEntity) (string, error) {
	if entity.Discovery.ResourceURL == nil {
		return "", nil
	}
	resource := entity.AuthorizationParams["resource"]
	if strings.TrimSpace(resource) == "" {
		return "", errors.New("discovery-backed service requires authorization_params.resource")
	}
	for name := range entity.AuthorizationParams {
		if name != "resource" && model.IsDiscoveryResourceParamName(name) {
			return "", errors.New("discovery-backed service has duplicate resource parameters")
		}
	}
	endpoint, err := url.Parse(entity.Endpoints.TokenEndpoint)
	if err != nil {
		return "", errors.New("discovery-backed token endpoint is invalid")
	}
	query, err := url.ParseQuery(endpoint.RawQuery)
	if err != nil {
		return "", errors.New("discovery-backed token endpoint query is invalid")
	}
	for name := range query {
		if model.IsDiscoveryResourceParamName(name) {
			return "", errors.New("discovery-backed token endpoint must not include resource")
		}
	}
	return resource, nil
}

// A DCR credential belongs to the persisted (service, issuer, client) identity.
// Reject incomplete or inconsistent stored identities before using the token client.
func validateDCRTokenIdentity(entity *model.ThirdpartyOAuth2ProviderEntity) error {
	if entity.Discovery.ClientMethod != model.ClientBootstrapDCR {
		return nil
	}
	if entity.ID.IsZero() || entity.Discovery.ResourceURL == nil || entity.ClientID.IsZero() {
		return errors.New("DCR token identity requires a service, resource, and registered client")
	}
	if err := model.ValidatePublicHTTPSURL(entity.IssuerURI); err != nil {
		return errors.New("DCR token identity requires a valid issuer")
	}
	issuer, _ := url.Parse(entity.IssuerURI)
	if issuer.RawQuery != "" || issuer.ForceQuery {
		return errors.New("DCR token identity requires an issuer without a query")
	}
	for name := range entity.AuthorizationParams {
		if model.IsReservedAuthorizationParamName(name) || strings.EqualFold(name, "client_assertion") || strings.EqualFold(name, "client_assertion_type") {
			return errors.New("DCR token identity has an invalid authorization parameter")
		}
	}
	tokenURL, err := url.Parse(entity.Endpoints.TokenEndpoint)
	if err != nil || tokenURL.User != nil {
		return errors.New("DCR token identity has an invalid token endpoint")
	}
	query, err := url.ParseQuery(tokenURL.RawQuery)
	if err != nil {
		return errors.New("DCR token identity has an invalid token endpoint query")
	}
	for name := range query {
		if model.IsReservedAuthorizationParamName(name) || strings.EqualFold(name, "client_assertion") || strings.EqualFold(name, "client_assertion_type") {
			return errors.New("DCR token identity has an invalid token endpoint query")
		}
	}
	switch entity.TokenEndpointAuthMethod {
	case model.TokenEndpointAuthMethodNone:
		if !entity.Secret.IsAbsent() {
			return errors.New("public DCR token identity must not contain a client secret")
		}
	case model.TokenEndpointAuthMethodClientSecretBasic, model.TokenEndpointAuthMethodClientSecretPost:
		if !entity.Secret.IsPlaintext() {
			return errors.New("confidential DCR token identity requires a decrypted client secret")
		}
	default:
		return errors.New("DCR token identity has an invalid authentication method")
	}
	return nil
}

func (s *OAuth2SessionService) tokenHTTPClient(entity *model.ThirdpartyOAuth2ProviderEntity) (*http.Client, error) {
	if err := validateDCRTokenIdentity(entity); err != nil {
		return nil, err
	}
	if entity.Discovery.ResourceURL == nil {
		return s.httpClient, nil
	}
	if _, err := discoveryResource(entity); err != nil {
		return nil, err
	}
	if err := model.ValidatePublicHTTPSURL(entity.Endpoints.TokenEndpoint); err != nil {
		return nil, errors.New("discovery-backed token endpoint is unsafe")
	}
	if s.discoveryTokenHTTPClient == nil {
		return nil, errors.New("discovery-backed token client is unavailable")
	}
	return s.discoveryTokenHTTPClient, nil
}

// OAuth2SessionService orchestrates OAuth2 authorization flows and session management.
// It retrieves decrypted stored credentials when needed and selects filesystem
// credentials only for the current authentication operation. Public and CIMD
// clients retain their secretless or signed-assertion authentication.
type OAuth2SessionService struct {
	providerService          *thirdparty.ThirdpartyOAuth2ProviderService // Domain service that handles encryption/decryption
	sessionRepo              ports.UserSessionRepository
	sessionQueries           ports.UserSessionQueryRepository
	refreshRepo              ports.UserSessionRefreshRepository
	refreshGroup             refreshFlights
	background               *backgroundRefresher
	grantRepo                ports.UserGrantQueryRepository // For dependent agents
	agentRepo                ports.AgentRepository          // For agent display names
	encryption               ports.EncryptionPort
	httpClient               *http.Client // For upstream OAuth2 token endpoint calls
	discoveryTokenHTTPClient *http.Client // Guarded client for protected-resource discovery token requests
	jweTokenService          *domjwe.TokenService
	cimdAssertionSigner      ports.CIMDClientAssertionSigner
	credentialFileReader     ports.CredentialFileReader
	config                   Config
	logger                   *slog.Logger
}

// Config holds configuration for the OAuth2 session service.
type Config struct {
	CallbackBaseURL          string        // e.g., "https://broker.example.com"
	StateTokenTTL            time.Duration // Default: 10 minutes
	PKCEVerifierLength       int           // Default: 32 bytes
	MaxRetries               int           // Default: 3
	RetryBaseDelay           time.Duration // Default: 1 second
	RefreshStorageTimeout    time.Duration // Budget for provider lookup and session storage operations
	RefreshLookahead         time.Duration // Access-token lookahead for exchange-time and sweep refresh.
	RefreshExchangeWait      time.Duration // Longest wait for an exchange-time refresh; 0 refreshes in the background.
	BackgroundRefreshWorkers int           // Maximum in-flight background refreshes per replica.
	SweepDefaultPageSize     int           // Default keyset page size for an admin sweep.
	SweepKeepAliveInterval   time.Duration // Keep-alive interval for sessions whose access token lived shorter than the lookahead.
	CredentialFiles          map[string]ports.CredentialFileBinding
}

// DefaultConfig returns configuration with sensible defaults.
func DefaultConfig() Config {
	return Config{
		StateTokenTTL:            10 * time.Minute,
		PKCEVerifierLength:       32,
		MaxRetries:               3,
		RetryBaseDelay:           time.Second,
		RefreshLookahead:         5 * time.Minute,
		RefreshExchangeWait:      4 * time.Second, // above the 3s back-off of three refresh attempts
		BackgroundRefreshWorkers: 10,
		SweepDefaultPageSize:     100,
		SweepKeepAliveInterval:   24 * time.Hour,
	}
}

// NewConfigFromPorts builds OAuth2SessionService Config from application-wide configuration.
// This ensures the service uses configuration from the application's ConfigPort instead of hardcoded defaults.
// Constitution Principle VII (Configuration-Driven Design) compliance.
func NewConfigFromPorts(portsCfg ports.ThirdPartyOAuth2Config, refreshCfg ports.TokenRefreshConfig, callbackBaseURL string) Config {
	cfg := DefaultConfig()
	cfg.CallbackBaseURL = strings.TrimRight(callbackBaseURL, "/")
	cfg.CredentialFiles = maps.Clone(portsCfg.CredentialFiles)

	if portsCfg.StateTokenTTL > 0 {
		cfg.StateTokenTTL = portsCfg.StateTokenTTL
	}
	if portsCfg.PKCEVerifierLength > 0 {
		cfg.PKCEVerifierLength = portsCfg.PKCEVerifierLength
	}
	if refreshCfg.LookaheadDuration > 0 {
		cfg.RefreshLookahead = refreshCfg.LookaheadDuration
	}
	// Zero is meaningful: it turns the wait off. The loader supplies the default.
	cfg.RefreshExchangeWait = max(refreshCfg.ExchangeWait, 0)
	if refreshCfg.BackgroundWorkers > 0 {
		cfg.BackgroundRefreshWorkers = refreshCfg.BackgroundWorkers
	}
	if refreshCfg.Sweep.DefaultPageSize > 0 {
		cfg.SweepDefaultPageSize = refreshCfg.Sweep.DefaultPageSize
	}
	if refreshCfg.Sweep.KeepAliveInterval > 0 {
		cfg.SweepKeepAliveInterval = refreshCfg.Sweep.KeepAliveInterval
	}

	return cfg
}

// NewOAuth2SessionService creates a new OAuth2SessionService.
// Requires a ThirdpartyOAuth2ProviderService that conditionally decrypts confidential client
// secrets. Public providers retain an absent Secret and require no client credential.
func NewOAuth2SessionService(
	providerService *thirdparty.ThirdpartyOAuth2ProviderService,
	sessionRepo ports.UserSessionRepository,
	sessionQueries ports.UserSessionQueryRepository,
	refreshRepo ports.UserSessionRefreshRepository,
	grantRepo ports.UserGrantQueryRepository,
	agentRepo ports.AgentRepository,
	encryption ports.EncryptionPort,
	httpClient *http.Client,
	jweTokenService *domjwe.TokenService,
	config Config,
	logger *slog.Logger,
) *OAuth2SessionService {
	if logger == nil {
		panic("oauth2session.NewOAuth2SessionService: logger must not be nil")
	}
	if config.StateTokenTTL == 0 {
		config.StateTokenTTL = 10 * time.Minute
	}
	if config.PKCEVerifierLength == 0 {
		config.PKCEVerifierLength = 32
	}
	if config.MaxRetries == 0 {
		config.MaxRetries = 3
	}
	if config.RetryBaseDelay == 0 {
		config.RetryBaseDelay = time.Second
	}
	if config.RefreshLookahead == 0 {
		config.RefreshLookahead = 5 * time.Minute
	}
	if config.BackgroundRefreshWorkers == 0 {
		config.BackgroundRefreshWorkers = 10
	}
	if config.SweepDefaultPageSize == 0 {
		config.SweepDefaultPageSize = 100
	}
	if config.SweepKeepAliveInterval == 0 {
		config.SweepKeepAliveInterval = 24 * time.Hour
	}
	config.CredentialFiles = maps.Clone(config.CredentialFiles)

	service := &OAuth2SessionService{
		providerService: providerService,
		sessionRepo:     sessionRepo,
		sessionQueries:  sessionQueries,
		refreshRepo:     refreshRepo,
		refreshGroup:    &singleflight.Group{},
		grantRepo:       grantRepo,
		agentRepo:       agentRepo,
		encryption:      encryption,
		httpClient:      httpClient,
		jweTokenService: jweTokenService,
		config:          config,
		logger:          logger,
	}
	service.background = newBackgroundRefresher(service, config.BackgroundRefreshWorkers)
	return service
}

// Close stops accepting background refreshes and waits for admitted work to finish.
func (s *OAuth2SessionService) Close(ctx context.Context) error {
	return s.background.Close(ctx)
}

// WithCIMDAssertionSigner injects the narrow signer used only by CIMD confidential services.
func (s *OAuth2SessionService) WithCIMDAssertionSigner(signer ports.CIMDClientAssertionSigner) *OAuth2SessionService {
	s.cimdAssertionSigner = signer
	return s
}

// WithDiscoveryTokenHTTPClient stores a separate client for protected-resource
// discovery token requests. Manual and direct-metadata flows use httpClient.
func (s *OAuth2SessionService) WithDiscoveryTokenHTTPClient(client *http.Client) *OAuth2SessionService {
	s.discoveryTokenHTTPClient = client
	return s
}

func (s *OAuth2SessionService) WithCredentialFileReader(reader ports.CredentialFileReader) *OAuth2SessionService {
	s.credentialFileReader = reader
	return s
}

func (s *OAuth2SessionService) auditCIMDTokenAcquisition(ctx context.Context, serviceID id.ServiceID, operation, outcome string) {
	s.logger.InfoContext(ctx, "cimd client token acquisition", "event", cimdTokenAcquisitionAuditEvent(operation, outcome), "service_id", serviceID, "operation", operation, "outcome", outcome)
}

func cimdTokenAcquisitionAuditEvent(operation, outcome string) string {
	switch {
	case operation == "code_exchange" && outcome == "success":
		return "session.oauth2.cimd_code_exchanged"
	case operation == "code_exchange":
		return "session.oauth2.cimd_code_exchange_rejected"
	case outcome == "success":
		return "session.oauth2.cimd_token_refreshed"
	default:
		return "session.oauth2.cimd_refresh_rejected"
	}
}

// GetCallbackBaseURL returns the configured callback base URL.
// This is used for validating OAuth2 redirect URIs and constructing callback endpoints.
// Constitution Principle VII: Configuration-Driven Design
func (s *OAuth2SessionService) GetCallbackBaseURL() string {
	return s.config.CallbackBaseURL
}

// ServiceAuthorizeURL starts provider authentication for a resolved service and
// returns the browser to session management after the callback.
func (s *OAuth2SessionService) ServiceAuthorizeURL(service *model.ThirdpartyOAuth2ProviderEntity) string {
	base := strings.TrimRight(s.config.CallbackBaseURL, "/")
	return base + "/api/third-party/" + service.ID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(s.ServiceScope(service))
}

// ServiceScope returns the service's current Virtual Service Scope, which is also its
// same-origin service page (ADR 20261106-141214-service-session-recovery-return, ADR 20261106-141214-virtual-service-scopes).
func (s *OAuth2SessionService) ServiceScope(service *model.ThirdpartyOAuth2ProviderEntity) string {
	return servicescope.Format(s.config.CallbackBaseURL, service.ID, service.CanonicalID)
}

// InitiateFlowResult contains the data needed to redirect user to authorization.
type InitiateFlowResult struct {
	AuthorizationURL string // Full URL to redirect user to
	StateToken       string // JWE-encrypted state token for storage/form hidden field
}

// HandleCallbackRequest contains parameters from the OAuth2 callback.
type HandleCallbackRequest struct {
	ServiceID id.ServiceID // From URL path
	Code      string       // Authorization code from query
	State     string       // JWE state token from query
	Error     string       // OAuth2 error code (optional)
	ErrorDesc string       // OAuth2 error description (optional)
}

// HandleCallbackResult contains the result of processing an OAuth2 callback.
type HandleCallbackResult struct {
	Session        *storage.UserSession
	RedirectURI    string // Original redirect_uri from state token claims
	ConsentStateID string
}

// AgentInfo represents an agent with display information.
type AgentInfo struct {
	ID          id.AgentID `json:"id"`           // Agent's unique identifier
	DisplayName string     `json:"display_name"` // Agent's display name for UI presentation
}

// SessionWithAgents represents a session with information about dependent agents.
type SessionWithAgents struct {
	Session         *storage.UserSessionDetails
	DependentAgents []AgentInfo // Agents that use this session with display names
}

// =============================================================================
// GROUP 1: Crypto Foundations
// =============================================================================

// CreateStateToken encrypts the state token claims into a JWE string.
func (s *OAuth2SessionService) CreateStateToken(claims *OAuth2StateTokenClaims) (string, error) {
	if err := claims.Validate(); err != nil {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			return "", err
		}
		return "", fmt.Errorf("invalid state token claims: %w", err)
	}

	token, err := s.jweTokenService.Encrypt(claims)
	if err != nil {
		return "", fmt.Errorf("failed to encrypt state token: %w", err)
	}

	return token, nil
}

// ValidateStateToken decrypts and validates a state token.
// The token must be a valid JWE compact serialization with A256GCMKW key wrapping
// and A256GCM content encryption. Any tampering with the token will cause decryption
// to fail due to GCM authentication tag verification.
func (s *OAuth2SessionService) ValidateStateToken(
	ctx context.Context,
	tokenString string,
	currentPrincipal id.Principal,
	expectedServiceID id.ServiceID,
) (*OAuth2StateTokenClaims, error) {
	// Input validation
	if tokenString == "" {
		return nil, fmt.Errorf("state token is empty: %w", ErrInvalidStateToken)
	}

	var claims OAuth2StateTokenClaims
	if err := s.jweTokenService.Decrypt(tokenString, &claims); err != nil {
		return nil, fmt.Errorf("failed to decrypt state token: %w", ErrInvalidStateToken)
	}

	// Validate claims structure
	if err := claims.Validate(); err != nil {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			return nil, errors.Join(ErrInvalidStateToken, err)
		}
		return nil, fmt.Errorf("invalid state token claims: %w", ErrInvalidStateToken)
	}

	// Check expiration
	if claims.IsExpired() {
		// Audit log: state token expired
		s.logger.WarnContext(ctx, "oauth2 state token expired",
			"event", "session.oauth2.state_expired",
			"principal", claims.Principal,
			"service_id", claims.ServiceID,
			"expired_at", claims.ExpiresAt.Unix(),
			"timestamp", time.Now().Unix())
		return nil, ErrStateTokenExpired
	}

	// Check principal match (CSRF protection)
	if claims.Principal != currentPrincipal {
		// Audit log: principal mismatch (CSRF attack detection)
		s.logger.ErrorContext(ctx, "oauth2 state validation failed",
			"event", "session.oauth2.state_validation_failed",
			"reason", "principal_mismatch",
			"expected_principal", currentPrincipal,
			"actual_principal", claims.Principal,
			"service_id", expectedServiceID,
			"timestamp", time.Now().Unix())
		return nil, ErrPrincipalMismatch
	}

	// Check service ID match
	if claims.ServiceID != expectedServiceID {
		s.logger.ErrorContext(ctx, "oauth2 state validation failed",
			"event", "session.oauth2.state_validation_failed",
			"reason", "service_id_mismatch",
			"expected_service_id", expectedServiceID,
			"actual_service_id", claims.ServiceID,
			"principal", currentPrincipal,
			"timestamp", time.Now().Unix())
		return nil, fmt.Errorf("state token validation failed: %w", ErrServiceIDMismatch)
	}

	return &claims, nil
}

// =============================================================================
// GROUP 2: OAuth2 Helpers
// =============================================================================

// buildOAuth2Config creates an operation-local config. Credentials are selected at
// initiation or immediately before each exchange attempt, not from this template.
func (s *OAuth2SessionService) buildOAuth2Config(
	entity *model.ThirdpartyOAuth2ProviderEntity,
	callbackURL string,
) (*oauth2.Config, error) {
	if err := entity.ValidateOutboundCredentials(); err != nil {
		return nil, fmt.Errorf("invalid outbound client authentication: %w", err)
	}
	// Extract scopes from entity
	scopes := make([]string, 0, len(entity.Scopes))
	for _, scope := range entity.Scopes {
		scopes = append(scopes, scope.ScopeValue)
	}

	config := &oauth2.Config{
		RedirectURL: callbackURL,
		Scopes:      scopes,
		Endpoint: oauth2.Endpoint{
			AuthURL:  entity.Endpoints.AuthorizeEndpoint,
			TokenURL: entity.Endpoints.TokenEndpoint,
		},
	}
	if entity.IsPublicClient() || entity.IsCIMDConfidentialClient() {
		config.Endpoint.AuthStyle = oauth2.AuthStyleInParams
		return config, nil
	}
	if entity.Discovery.ClientMethod == model.ClientBootstrapDCR {
		switch entity.TokenEndpointAuthMethod {
		case model.TokenEndpointAuthMethodClientSecretBasic:
			config.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
		case model.TokenEndpointAuthMethodClientSecretPost:
			config.Endpoint.AuthStyle = oauth2.AuthStyleInParams
		default:
			return nil, errors.New("DCR token identity has an invalid authentication method")
		}
	}

	return config, nil
}

// IsSafeOAuthErrorCode reports whether code is an allowlisted RFC 6749 §5.2 or
// RFC 8707 token-endpoint error code that can be propagated without provider-controlled text.
func IsSafeOAuthErrorCode(code string) bool {
	switch code {
	case "invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope", "invalid_target":
		return true
	default:
		return false
	}
}

func safeTokenExchangeError(err error) *OperationError {
	metadata := NewErrorMetadata(OperationCodeExchange, DetailProviderUnavailable)
	var retrieveErr *oauth2.RetrieveError
	if errors.As(err, &retrieveErr) {
		status := 0
		if retrieveErr.Response != nil {
			status = retrieveErr.Response.StatusCode
		}
		detail := DetailProviderRejected
		switch {
		case status == http.StatusTooManyRequests || status >= 500 && status <= 599:
			detail = DetailProviderUnavailable
		case status >= 400 && status <= 499 && (retrieveErr.ErrorCode == "invalid_client" || retrieveErr.ErrorCode == "unauthorized_client"):
			detail = DetailProviderClientRejected
		}
		metadata = NewErrorMetadata(OperationCodeExchange, detail).WithProviderResponse(status, retrieveErr.ErrorCode)
	}
	return NewOperationError(metadata, errors.Join(ErrTokenExchange, err))
}

func safeDiscoveredTokenExchangeError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return NewOperationError(safeTokenExchangeError(err).Metadata(), ErrTokenExchange)
}

func tokenExchangeErrorIsPermanent(err error) bool {
	var retrieveErr *oauth2.RetrieveError
	return errors.As(err, &retrieveErr) && IsSafeOAuthErrorCode(retrieveErr.ErrorCode)
}

func shouldRetryTokenExchange(err error) bool {
	var retrieveErr *oauth2.RetrieveError
	if errors.As(err, &retrieveErr) {
		if retrieveErr.ErrorCode == "invalid_grant" || retrieveErr.ErrorCode == "invalid_client" {
			return false
		}
		return retrieveErr.Response != nil &&
			retrieveErr.Response.StatusCode >= http.StatusInternalServerError && retrieveErr.Response.StatusCode < 600
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

// exchangeCodeWithRetry exchanges authorization code for tokens with exponential backoff retry.
func (s *OAuth2SessionService) exchangeCodeWithRetry(
	ctx context.Context,
	config *oauth2.Config,
	service *model.ThirdpartyOAuth2ProviderEntity,
	established *id.ClientID,
	establishedDigest string,
	code string,
	verifier string,
	authorizationParams map[string]string,
) (resultToken *oauth2.Token, usedClientID id.ClientID, resultErr error) {
	defer func() {
		if resultErr != nil && ctx.Err() != nil && ctx.Value(sharedRefreshContextKey{}) != true {
			resultErr = callerCanceledError(ctx, OperationCodeExchange, resultErr)
		}
	}()
	client, err := s.tokenHTTPClient(service)
	if err != nil {
		return nil, "", sessionOperationError(ctx, OperationCodeExchange, DetailConfiguration, errors.Join(ErrInvalidConfiguration, err))
	}
	var lastErr error = NewOperationError(NewErrorMetadata(OperationCodeExchange, DetailConfiguration), ErrInvalidConfiguration)
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)

	for attempt := range s.config.MaxRetries {
		// Try to exchange code for token
		params := url.Values{}
		addProviderAuthorizationParams(params, authorizationParams)
		if service.Discovery.ResourceURL != nil {
			params.Set("resource", service.AuthorizationParams["resource"])
		}
		opts := make([]oauth2.AuthCodeOption, 0, len(params)+3)
		opts = append(opts, oauth2.VerifierOption(verifier))
		for name, values := range params {
			opts = append(opts, oauth2.SetAuthURLParam(name, values[0]))
		}
		clientID, clientSecret, err := s.selectCredentials(ctx, service, credentialOperationExchange, established, establishedDigest)
		if err != nil {
			return nil, "", err
		}
		if service.IsCIMDConfidentialClient() {
			if s.cimdAssertionSigner == nil {
				return nil, "", NewOperationError(NewErrorMetadata(OperationCodeExchange, DetailConfiguration).WithDependency(DependencySigning), ports.ErrCIMDKeyUnavailable)
			}
			assertion, err := s.cimdAssertionSigner.SignClientAssertion(ctx, service.ClientID, service.Endpoints.TokenEndpoint)
			if err != nil {
				failure := sessionOperationError(ctx, OperationCodeExchange, DetailProviderUnavailable, errors.Join(ports.ErrCIMDKeyUnavailable, err))
				return nil, "", failure.WithMetadata(failure.Metadata().WithDependency(DependencySigning))
			}
			opts = append(opts,
				oauth2.SetAuthURLParam("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"),
				oauth2.SetAuthURLParam("client_assertion", assertion),
			)
		}
		config.ClientID = clientID.String()
		config.ClientSecret = clientSecret
		token, err := config.Exchange(ctx, code, opts...)
		if err == nil {
			return token, clientID, nil
		}
		if service.CredentialSource == model.CredentialSourceFilesystem && credentialProviderRejected(err) {
			s.auditCredentialProviderRejection(ctx, service.ID, credentialOperationExchange)
		}
		if service.Discovery.ResourceURL != nil {
			lastErr = safeDiscoveredTokenExchangeError(err)
		} else {
			lastErr = safeTokenExchangeError(err)
		}
		if (service.IsCIMDConfidentialClient() || service.Discovery.ClientMethod == model.ClientBootstrapDCR) && tokenExchangeErrorIsPermanent(err) {
			return nil, "", lastErr
		}

		if ctx.Err() != nil {
			return nil, "", sessionOperationError(ctx, OperationCodeExchange, DetailCallerCanceled, errors.Join(lastErr, ctx.Err()))
		}
		if attempt == s.config.MaxRetries-1 || !shouldRetryTokenExchange(err) {
			break
		}

		// Calculate exponential backoff delay
		delay := s.config.RetryBaseDelay * time.Duration(math.Pow(2, float64(attempt)))
		s.logger.WarnContext(ctx, "token exchange failed, retrying",
			"attempt", attempt+1,
			"delay", delay,
			"reason", "token_exchange_failed",
			"service_id", service.ID,
			"oauth2_session", sessionFailureMetadata(lastErr))

		// Sleep with context cancellation support
		select {
		case <-time.After(delay):
			// Continue to next retry
		case <-ctx.Done():
			return nil, "", sessionOperationError(ctx, OperationCodeExchange, DetailCallerCanceled, errors.Join(lastErr, ctx.Err()))
		}
	}

	return nil, "", lastErr
}

// =============================================================================
// GROUP 3: Service Methods
// =============================================================================

// InitiateOAuth2Flow starts the OAuth2 authorization code flow.
// Creates PKCE verifier/challenge, generates JWE state token, returns auth URL.
func (s *OAuth2SessionService) InitiateOAuth2Flow(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
	redirectURI string,
) (*InitiateFlowResult, error) {
	return s.initiateOAuth2Flow(ctx, principal, serviceID, redirectURI, "")
}

// InitiateOAuth2FlowWithConsentState starts an OAuth2 flow with a sealed
// current-tab consent-selection reference.
func (s *OAuth2SessionService) InitiateOAuth2FlowWithConsentState(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
	redirectURI string,
	consentStateID string,
) (*InitiateFlowResult, error) {
	return s.initiateOAuth2Flow(ctx, principal, serviceID, redirectURI, consentStateID)
}

func (s *OAuth2SessionService) initiateOAuth2Flow(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
	redirectURI string,
	consentStateID string,
) (*InitiateFlowResult, error) {
	s.logger.InfoContext(ctx, "initiating oauth2 flow", "principal", principal, "service_id", serviceID)
	if len(redirectURI) >= maxProviderStateBytes {
		return nil, ErrStateTokenTooLarge
	}

	// Fetch the service (with decrypted client secret via service manager)
	service, err := s.providerService.GetForTokenAcquisition(ctx, serviceID)
	if err != nil {
		failure := tokenAcquisitionError(ctx, OperationCodeExchange, err)
		s.logger.ErrorContext(ctx, "failed to fetch service for authorization", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	clientID, clientSecret, err := s.selectCredentials(ctx, service, credentialOperationInitiation, nil, "")
	if err != nil {
		return nil, err
	}

	previous, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, serviceID)
	if err != nil {
		return nil, sessionOperationError(ctx, OperationSessionLookup, DetailRepositoryUnavailable, err)
	}
	if service.Discovery.ResourceURL != nil {
		if _, err := s.tokenHTTPClient(service); err != nil {
			return nil, fmt.Errorf("failed to initiate discovery-backed OAuth2 flow: %w", err)
		}
	}
	if service.Discovery.ResourceURL != nil && service.IssuerURI == "" {
		return nil, ErrInvalidConfiguration
	}

	// Generate PKCE
	verifier := oauth2.GenerateVerifier()

	// Create state token claims
	now := time.Now()
	claims := &OAuth2StateTokenClaims{
		Principal:      principal,
		ServiceID:      serviceID,
		PKCEVerifier:   verifier,
		RedirectURI:    redirectURI,
		ConsentStateID: consentStateID,
		IssuedAt:       now,
		ExpiresAt:      now.Add(s.config.StateTokenTTL),
	}
	if service.Discovery.ResourceURL != nil {
		claims.IssuerURI = service.IssuerURI
		claims.Resource = service.AuthorizationParams["resource"]
	}
	if previous != nil {
		claims.SessionID = previous.ID
		claims.SessionCallbackID = previous.CallbackID
	}
	if credentialSourceEligible(service) {
		claims.UpstreamClientID = &clientID
	} else {
		claims.UpstreamClientIDHash = clientIDDigest(clientID)
	}

	// Encrypt state token
	stateToken, err := s.CreateStateToken(claims)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to create state token", "service_id", serviceID, "oauth2_session", NewErrorMetadata(OperationCodeExchange, DetailEncryptionFailed))
		return nil, fmt.Errorf("failed to create state token: %w", err)
	}
	if len(stateToken) >= maxProviderStateBytes {
		return nil, ErrStateTokenTooLarge
	}

	// Build OAuth2 config with callback URL
	callbackURL := s.config.CallbackBaseURL + "/api/third-party/" + serviceID.String() + "/oauth2/callback"
	cfg, err := s.buildOAuth2Config(service, callbackURL)
	if err != nil {
		failure := sessionOperationError(ctx, OperationCodeExchange, DetailConfiguration, errors.Join(ErrInvalidConfiguration, err))
		s.logger.ErrorContext(ctx, "failed to build oauth2 config", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	cfg.ClientID = clientID.String()
	cfg.ClientSecret = clientSecret

	// Generate authorization URL with PKCE
	authURL := cfg.AuthCodeURL(stateToken, oauth2.S256ChallengeOption(verifier))
	parsedURL, err := url.Parse(authURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse authorization URL: %w", err)
	}
	query := parsedURL.Query()
	if len(service.Scopes) == 0 {
		query.Del("scope")
	}
	addProviderAuthorizationParams(query, service.AuthorizationParams)
	if service.Discovery.ResourceURL != nil {
		for name := range query {
			if strings.EqualFold(name, "resource") {
				query.Del(name)
			}
		}
		query.Set("resource", service.AuthorizationParams["resource"])
	}
	parsedURL.RawQuery = query.Encode()
	authURL = parsedURL.String()

	// Audit log: OAuth2 flow initiated successfully
	s.logger.InfoContext(ctx, "oauth2 flow initiated",
		"event", "session.oauth2.flow_initiated",
		"principal", principal,
		"service_id", serviceID,
		"public_client", service.IsPublicClient(),
		"timestamp", now.Unix())

	return &InitiateFlowResult{
		AuthorizationURL: authURL,
		StateToken:       stateToken,
	}, nil
}

// createSession stores an authorization-code response under the refresh lock.
// Reconnects replace both credentials so tokens from different upstream accounts cannot be mixed.
func (s *OAuth2SessionService) createSession(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
	token *oauth2.Token,
	scope []string,
	claims *OAuth2StateTokenClaims,
	established *id.ClientID,
	clientIdentityEpoch int64,
) (*storage.UserSession, error) {
	// Bind ciphertext to the service so tokens cannot be decrypted under another service's context.
	encryptionContext := domainencryption.NewServiceBranchKeySubject(serviceID).EncryptionContext()

	encryptedAccess, err := s.encryption.Encrypt(ctx, []byte(token.AccessToken), encryptionContext)
	if err != nil {
		failure := sessionOperationError(ctx, OperationCodeExchange, DetailEncryptionFailed, errors.Join(ErrEncryptionFailed, err))
		s.logger.ErrorContext(ctx, "failed to encrypt access token", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}

	var encryptedRefresh []byte
	if token.RefreshToken != "" {
		encryptedRefresh, err = s.encryption.Encrypt(ctx, []byte(token.RefreshToken), encryptionContext)
		if err != nil {
			failure := sessionOperationError(ctx, OperationCodeExchange, DetailEncryptionFailed, errors.Join(ErrEncryptionFailed, err))
			s.logger.ErrorContext(ctx, "failed to encrypt refresh token", "service_id", serviceID, "oauth2_session", failure.Metadata())
			return nil, failure
		}
	}

	now := time.Now()
	var accessTokenExpiresAt *time.Time
	if !token.Expiry.IsZero() {
		expiry := token.Expiry
		accessTokenExpiresAt = &expiry
	}
	tokenType := token.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}

	session, err := s.refreshRepo.WithLockedSession(ctx, principal, serviceID, func(_ context.Context, current *storage.UserSession) (bool, error) {
		if current == nil || current.ID != claims.SessionID || current.CallbackID != claims.SessionCallbackID {
			return false, nil
		}
		current.CallbackID = uuid.NewString()
		current.UpstreamClientID = established
		current.ClientIdentityEpoch = clientIdentityEpoch
		current.ClientIDInvalidatedAt = nil
		current.EncryptedRefreshToken = encryptedRefresh
		current.RefreshRejectedAt = nil
		current.EncryptedAccessToken = encryptedAccess
		current.AccessTokenExpiresAt = accessTokenExpiresAt
		current.TokenType = tokenType
		current.Scope = scope
		current.EncryptionContext = storage.EncryptionContext{ServiceID: serviceID}
		current.UpdatedAt = now
		return true, nil
	})
	if err != nil {
		failure := sessionOperationError(ctx, OperationCodeExchange, DetailPersistenceFailed, err)
		s.logger.ErrorContext(ctx, "failed to update existing session", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	if session != nil {
		s.logger.InfoContext(ctx, "session updated", "session_id", session.ID, "principal", principal, "service_id", serviceID)
		return session, nil
	}
	if !claims.SessionID.IsZero() {
		return nil, ErrSessionNotFound
	}

	session = &storage.UserSession{
		ID:                    id.NewSessionID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             principal,
		ServiceID:             serviceID,
		CallbackID:            uuid.NewString(),
		ExpectedIssuerURI:     claims.IssuerURI,
		ExpectedResource:      claims.Resource,
		UpstreamClientID:      established,
		ClientIdentityEpoch:   clientIdentityEpoch,
		EncryptedAccessToken:  encryptedAccess,
		EncryptedRefreshToken: encryptedRefresh,
		TokenType:             tokenType,
		Scope:                 scope,
		AccessTokenExpiresAt:  accessTokenExpiresAt,
		EncryptionContext:     storage.EncryptionContext{ServiceID: serviceID},
		InitiatedAt:           now,
		CreatedAt:             now,
		UpdatedAt:             now,
	}

	// The unique key chooses the winner even when both callbacks observed no session.
	session, err = s.sessionRepo.CreateIfAbsent(ctx, session)
	if err != nil {
		failure := sessionOperationError(ctx, OperationCodeExchange, DetailPersistenceFailed, err)
		s.logger.ErrorContext(ctx, "failed to create session", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}

	s.logger.InfoContext(ctx, "session created", "session_id", session.ID, "principal", principal, "service_id", serviceID)
	return session, nil
}

// HandleCallback processes the OAuth2 callback, exchanges code for tokens, stores session.
func (s *OAuth2SessionService) HandleCallback(
	ctx context.Context,
	principal id.Principal,
	req *HandleCallbackRequest,
) (*HandleCallbackResult, error) {
	s.logger.DebugContext(ctx, "processing oauth2 callback", "service_id", req.ServiceID, "principal", principal)

	// Validate sealed state before processing any provider response, including errors.

	claims, err := s.ValidateStateToken(ctx, req.State, principal, req.ServiceID)
	if err != nil {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			failure := sessionOperationError(ctx, OperationCodeExchange, DetailCredentialSourceUnavailable, err)
			s.auditCredentialSourceFailure(ctx, req.ServiceID, credentialOperationExchange, failure)
			return nil, failure
		}
		s.logger.ErrorContext(ctx, "state token validation failed", "service_id", req.ServiceID, "oauth2_session", NewErrorMetadata(OperationCodeExchange, DetailConfiguration))
		return nil, fmt.Errorf("state token validation failed: %w", err)
	}

	if req.Error != "" {
		code := safeAuthorizationErrorCode(req.Error)
		s.logger.WarnContext(ctx, "oauth2 authorization failed", "service_id", req.ServiceID, "error", code)
		return nil, &AuthorizationCallbackError{code: code}
	}

	// Fetch the service (with decrypted client secret via service manager)
	service, err := s.providerService.GetForTokenAcquisition(ctx, req.ServiceID)
	if err != nil {
		failure := tokenAcquisitionError(ctx, OperationCodeExchange, err)
		s.logger.ErrorContext(ctx, "service not found during callback", "service_id", req.ServiceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	if service.Discovery.ClientMethod == model.ClientBootstrapDCR && service.ID != req.ServiceID {
		return nil, errors.New("DCR token identity does not match the requested service")
	}
	if (service.Discovery.ResourceURL != nil) != (claims.IssuerURI != "") ||
		(service.Discovery.ResourceURL != nil && (claims.IssuerURI != service.IssuerURI || claims.Resource != service.AuthorizationParams["resource"])) {
		s.logger.WarnContext(ctx, "oauth2 callback discovery state mismatch", "service_id", req.ServiceID, "reason", "issuer_or_resource_mismatch")
		return nil, ErrInvalidStateToken
	}

	// Build OAuth2 config
	callbackURL := s.config.CallbackBaseURL + "/api/third-party/" + req.ServiceID.String() + "/oauth2/callback"
	cfg, err := s.buildOAuth2Config(service, callbackURL)
	if err != nil {
		failure := sessionOperationError(ctx, OperationCodeExchange, DetailConfiguration, errors.Join(ErrInvalidConfiguration, err))
		s.logger.ErrorContext(ctx, "failed to build oauth2 config during callback", "service_id", req.ServiceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}

	// Exchange authorization code for tokens (with retry)
	s.logger.InfoContext(ctx, "exchanging authorization code for token", "service_id", req.ServiceID, "operation", OperationCodeExchange)
	token, exchangeClientID, err := s.exchangeCodeWithRetry(ctx, cfg, service, claims.UpstreamClientID, claims.UpstreamClientIDHash, req.Code, claims.PKCEVerifier, service.AuthorizationParams)
	if err != nil {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			return nil, err
		}
		if service.IsCIMDConfidentialClient() {
			s.auditCIMDTokenAcquisition(ctx, service.ID, "code_exchange", "rejected")
		}
		// Audit log: PKCE validation failure (token exchange failure typically indicates PKCE error)
		s.logger.ErrorContext(ctx, "oauth2 pkce validation failed",
			"event", "session.oauth2.pkce_validation_failed",
			"service_id", req.ServiceID,
			"public_client", service.IsPublicClient(),
			"reason", "token_exchange_failed",
			"oauth2_session", sessionFailureMetadata(err),
			"timestamp", time.Now().Unix())
		return nil, fmt.Errorf("failed to exchange authorization code: %w", err)
	}
	if service.IsCIMDConfidentialClient() {
		s.auditCIMDTokenAcquisition(ctx, service.ID, "code_exchange", "success")
	}

	// Extract scopes from token response or fall back to service scopes.
	// GitHub returns scopes as comma-separated; use the flavor's separator.
	scopes := make([]string, 0)
	if scopeVal := token.Extra("scope"); scopeVal != nil {
		if scopeStr, ok := scopeVal.(string); ok && scopeStr != "" {
			separator := service.Flavor.ScopeSeparator()
			for _, s := range strings.Split(scopeStr, separator) {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					scopes = append(scopes, trimmed)
				}
			}
		}
	}
	if len(scopes) == 0 {
		// Fall back to service scopes
		for _, scope := range service.Scopes {
			scopes = append(scopes, scope.ScopeValue)
		}
	}

	// Create and store session
	var established *id.ClientID
	if claims.UpstreamClientID != nil || claims.UpstreamClientIDHash != "" {
		established = &exchangeClientID
	}
	session, err := s.createSession(ctx, principal, req.ServiceID, token, scopes, claims, established, service.ClientIdentityEpoch)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to create session from token", "service_id", req.ServiceID, "oauth2_session", sessionFailureMetadata(err))
		return nil, fmt.Errorf("failed to create session: %w", err)
	}

	// Audit log: OAuth2 session established successfully
	s.logger.InfoContext(ctx, "oauth2 session established",
		"event", "session.oauth2.session_established",
		"principal", principal,
		"service_id", req.ServiceID,
		"public_client", service.IsPublicClient(),
		"session_id", session.ID,
		"timestamp", time.Now().Unix())

	return &HandleCallbackResult{
		Session:        session,
		RedirectURI:    claims.RedirectURI,
		ConsentStateID: claims.ConsentStateID,
	}, nil
}

// RefreshAccessToken calls the upstream OAuth2 service's token endpoint to refresh an expired access token.
//
// Per RFC 6749 Section 6, it posts grant_type=refresh_token using the provider's
// configured authentication method. Completed 5xx/429 errors and pre-send dial failures
// may be retried; ambiguous transport failures are not replayed. CIMD clients sign a
// new assertion for every attempt, and DCR clients use their pinned method.
// Selected credentials are reused across retries after validating the established identity.
// A nil identity is valid only for legacy, never-transitioned stored services or excluded client modes.
func (s *OAuth2SessionService) RefreshAccessToken(
	ctx context.Context,
	entity *model.ThirdpartyOAuth2ProviderEntity,
	refreshToken string,
	established *id.ClientID,
) (resultToken *oauth2.Token, resultErr error) {
	defer func() {
		if resultErr != nil && ctx.Err() != nil && ctx.Value(sharedRefreshContextKey{}) != true {
			resultErr = callerCanceledError(ctx, OperationRefresh, resultErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, sessionOperationError(ctx, OperationRefresh, DetailProviderUnavailable, err)
	}
	if entity == nil {
		return nil, sessionOperationError(ctx, OperationRefresh, DetailConfiguration, errors.New("service entity cannot be nil"))
	}

	isCIMDClient := entity.IsCIMDConfidentialClient()
	client, err := s.tokenHTTPClient(entity)
	if err != nil {
		if isCIMDClient {
			s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "rejected")
		}
		return nil, sessionOperationError(ctx, OperationRefresh, DetailConfiguration, errors.Join(ErrInvalidConfiguration, err))
	}
	if err := entity.ValidateOutboundCredentials(); err != nil {
		if isCIMDClient {
			s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "rejected")
		}
		return nil, sessionOperationError(ctx, OperationRefresh, DetailConfiguration, fmt.Errorf("%w: %w", ErrInvalidConfiguration, err))
	}
	if refreshToken == "" {
		if isCIMDClient {
			s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "rejected")
		}
		return nil, sessionOperationError(ctx, OperationRefresh, DetailRefreshUnavailable, ErrRefreshNotAvailable)
	}

	clientID, clientSecret, err := s.selectCredentials(ctx, entity, credentialOperationRefresh, established, "")
	if err != nil {
		if isCIMDClient {
			s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "rejected")
		}
		return nil, err
	}

	attempts := max(s.config.MaxRetries, 1)
	var lastErr error
	for attempt := range attempts {
		token, outcome, err := s.refreshOnce(ctx, entity, refreshToken, clientID, clientSecret, client)
		if err == nil {
			if isCIMDClient {
				s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "success")
			}
			s.logger.InfoContext(ctx, "access token refreshed", "service_id", entity.ID, "operation", OperationRefresh, "attempt", attempt+1)
			return token, nil
		}
		lastErr = err
		if !outcome.retryable || attempt == attempts-1 || ctx.Err() != nil {
			break
		}
		delay := s.config.RetryBaseDelay * time.Duration(1<<attempt)
		if outcome.retryAfter > maxRetryAfter {
			break
		}
		delay = max(delay, outcome.retryAfter)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			break
		}
		s.logger.WarnContext(ctx, "token refresh failed, retrying",
			"event", "session.oauth2.refresh_retry",
			"service_id", entity.ID,
			"attempt", attempt+1,
			"delay", delay,
			"oauth2_session", sessionFailureMetadata(err))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
		if ctx.Err() != nil {
			break
		}
	}
	if isCIMDClient {
		s.auditCIMDTokenAcquisition(ctx, entity.ID, "refresh", "rejected")
	}
	return nil, lastErr
}

// refreshAttemptOutcome tells the retry loop whether a failed attempt may be repeated.
type refreshAttemptOutcome struct {
	retryable  bool
	retryAfter time.Duration
}

var errDiscoveredRefresh = errors.New("upstream token refresh failed")

func safeDiscoveredRefreshError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errDiscoveredRefresh
}

// refreshOnce performs a single refresh request against the provider's token endpoint.
func (s *OAuth2SessionService) refreshOnce(
	ctx context.Context,
	entity *model.ThirdpartyOAuth2ProviderEntity,
	refreshToken string,
	clientID id.ClientID,
	clientSecret string,
	client *http.Client,
) (*oauth2.Token, refreshAttemptOutcome, error) {
	isCIMDClient := entity.IsCIMDConfidentialClient()
	isDCRBasic := entity.Discovery.ClientMethod == model.ClientBootstrapDCR && entity.TokenEndpointAuthMethod == model.TokenEndpointAuthMethodClientSecretBasic
	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)
	data.Set("client_id", clientID.String())
	if clientSecret != "" && !isDCRBasic {
		data.Set("client_secret", clientSecret)
	}
	if isDCRBasic {
		data.Del("client_id")
	}
	addProviderAuthorizationParams(data, entity.AuthorizationParams)
	if isCIMDClient {
		if s.cimdAssertionSigner == nil {
			return nil, refreshAttemptOutcome{}, NewOperationError(NewErrorMetadata(OperationRefresh, DetailConfiguration).WithDependency(DependencySigning), ports.ErrCIMDKeyUnavailable)
		}
		assertion, err := s.cimdAssertionSigner.SignClientAssertion(ctx, entity.ClientID, entity.Endpoints.TokenEndpoint)
		if err != nil {
			failure := sessionOperationError(ctx, OperationRefresh, DetailProviderUnavailable, errors.Join(ports.ErrCIMDKeyUnavailable, err))
			return nil, refreshAttemptOutcome{}, failure.WithMetadata(failure.Metadata().WithDependency(DependencySigning))
		}
		data.Set("client_assertion_type", "urn:ietf:params:oauth:client-assertion-type:jwt-bearer")
		data.Set("client_assertion", assertion)
	}

	var wroteHeaders atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { wroteHeaders.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, entity.Endpoints.TokenEndpoint, strings.NewReader(data.Encode()))
	if err != nil {
		if entity.Discovery.ResourceURL != nil {
			err = safeDiscoveredRefreshError(err)
		}
		return nil, refreshAttemptOutcome{}, sessionOperationError(ctx, OperationRefresh, DetailConfiguration, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if isDCRBasic {
		req.SetBasicAuth(url.QueryEscape(clientID.String()), url.QueryEscape(clientSecret))
	}

	resp, err := client.Do(req)
	if err != nil {
		// A dial failure is safe only before any request in the redirect chain was sent.
		var dialErr *net.OpError
		retryable := errors.As(err, &dialErr) && dialErr.Op == "dial" && !dialErr.Timeout() && !wroteHeaders.Load() && ctx.Err() == nil
		if entity.Discovery.ResourceURL != nil {
			err = safeDiscoveredRefreshError(err)
		}
		return nil, refreshAttemptOutcome{retryable: retryable}, sessionOperationError(ctx, OperationRefresh, DetailProviderUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		outcome := refreshAttemptOutcome{
			retryable:  resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 && resp.StatusCode <= 599,
			retryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now()),
		}
		failure, complete := thirdpartyRefreshError(resp, entity.Discovery.ResourceURL != nil)
		outcome.retryable = outcome.retryable && complete
		if entity.CredentialSource == model.CredentialSourceFilesystem && credentialProviderRejected(failure) {
			s.auditCredentialProviderRejection(ctx, entity.ID, credentialOperationRefresh)
		}
		return nil, outcome, failure
	}

	var tokenResp struct {
		AccessToken  string          `json:"access_token"`
		TokenType    string          `json:"token_type"`
		ExpiresIn    lifetimeSeconds `json:"expires_in"`
		RefreshToken string          `json:"refresh_token,omitempty"`
		Scope        *string         `json:"scope,omitempty"`
	}
	limited := &io.LimitedReader{R: resp.Body, N: maxTokenResponseBytes + 1}
	if err := json.NewDecoder(limited).Decode(&tokenResp); err != nil {
		if entity.Discovery.ResourceURL != nil {
			err = safeDiscoveredRefreshError(err)
		}
		return nil, refreshAttemptOutcome{}, refreshResponseError(ctx, resp.StatusCode, err)
	}
	if _, err := io.Copy(io.Discard, limited); err != nil {
		if entity.Discovery.ResourceURL != nil {
			err = safeDiscoveredRefreshError(err)
		}
		return nil, refreshAttemptOutcome{}, refreshResponseError(ctx, resp.StatusCode, err)
	}
	if limited.N == 0 {
		return nil, refreshAttemptOutcome{}, refreshResponseError(ctx, resp.StatusCode, fmt.Errorf("upstream token response exceeds %d byte limit", maxTokenResponseBytes))
	}
	if tokenResp.AccessToken == "" {
		return nil, refreshAttemptOutcome{}, refreshResponseError(ctx, resp.StatusCode, errors.New("upstream token response missing access_token"))
	}

	var expiry time.Time
	if tokenResp.ExpiresIn > 0 {
		expiry = time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	}
	extra := map[string]any{}
	if tokenResp.Scope != nil {
		extra["scope"] = *tokenResp.Scope
	}
	token := (&oauth2.Token{
		AccessToken:  tokenResp.AccessToken,
		TokenType:    tokenResp.TokenType,
		RefreshToken: tokenResp.RefreshToken,
		Expiry:       expiry,
	}).WithExtra(extra)
	return token, refreshAttemptOutcome{}, nil
}

const maxThirdpartyErrorBodyBytes = 64 << 10

// thirdpartyRefreshError keeps only the HTTP status and an allowlisted OAuth error code so that
// provider-controlled descriptions, URIs, headers, and bodies never leave this function.
func thirdpartyRefreshError(resp *http.Response, discovered bool) (error, bool) {
	retrieveErr := &oauth2.RetrieveError{
		Response: &http.Response{
			StatusCode: resp.StatusCode,
			Status:     fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode)),
		},
	}
	oauthCode := ""
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxThirdpartyErrorBodyBytes+1))
	if discovered && err != nil {
		err = safeDiscoveredRefreshError(err)
	}
	if err == nil && len(body) <= maxThirdpartyErrorBodyBytes {
		var payload struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &payload) == nil {
			oauthCode = payload.Error
			if IsSafeOAuthErrorCode(payload.Error) {
				retrieveErr.ErrorCode = payload.Error
			}
		}
	}
	detail := DetailProviderRejected
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 && resp.StatusCode <= 599:
		detail = DetailProviderUnavailable
	case err != nil:
		detail = DetailProviderUnavailable
	case resp.StatusCode >= 400 && resp.StatusCode <= 499 && retrieveErr.ErrorCode == "invalid_grant":
		detail = DetailRefreshRejected
	case resp.StatusCode >= 400 && resp.StatusCode <= 499 && (retrieveErr.ErrorCode == "invalid_client" || retrieveErr.ErrorCode == "unauthorized_client"):
		detail = DetailProviderClientRejected
	}
	metadata := NewErrorMetadata(OperationRefresh, detail).WithProviderResponse(resp.StatusCode, oauthCode)
	return NewOperationError(metadata, errors.Join(&RefreshRejectedError{StatusCode: resp.StatusCode, OAuthError: retrieveErr.ErrorCode}, retrieveErr, err)), err == nil && len(body) <= maxThirdpartyErrorBodyBytes
}

func (s *OAuth2SessionService) setSessionTokens(ctx context.Context, session *storage.UserSession, newToken *oauth2.Token, flavor model.OAuth2Flavor) error {
	// Build encryption context for this session - uses service_id only
	serviceSubject := domainencryption.NewServiceBranchKeySubject(session.ServiceID)
	encContext := serviceSubject.EncryptionContext()

	// Encrypt new access token
	encryptedAccess, err := s.encryption.Encrypt(ctx, []byte(newToken.AccessToken), encContext)
	if err != nil {
		return sessionOperationError(ctx, OperationRefresh, DetailEncryptionFailed, errors.Join(ErrEncryptionFailed, err))
	}

	// Update session with new access token
	session.EncryptedAccessToken = encryptedAccess

	// Update access token expiration time
	if !newToken.Expiry.IsZero() {
		session.AccessTokenExpiresAt = &newToken.Expiry
	} else {
		// If no expiry provided, assume token doesn't expire
		session.AccessTokenExpiresAt = nil
	}

	if newToken.RefreshToken != "" {
		encryptedRefresh, err := s.encryption.Encrypt(ctx, []byte(newToken.RefreshToken), encContext)
		if err != nil {
			return sessionOperationError(ctx, OperationRefresh, DetailEncryptionFailed, errors.Join(ErrEncryptionFailed, err))
		}
		session.EncryptedRefreshToken = encryptedRefresh
		session.RefreshRejectedAt = nil
	}
	if newToken.TokenType != "" {
		session.TokenType = newToken.TokenType
	}
	if scope, present := newToken.Extra("scope").(string); present {
		session.Scope = make([]string, 0)
		for value := range strings.SplitSeq(scope, flavor.ScopeSeparator()) {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				session.Scope = append(session.Scope, trimmed)
			}
		}
	}

	// Update timestamp
	session.UpdatedAt = time.Now()

	return nil
}

// DecryptAccessToken retrieves and decrypts the stored access token from a session.
//
// Parameters:
//   - ctx: Context for cancellation and timeout control
//   - principal: The user principal (for encryption context)
//   - session: The UserSession containing encrypted token
//
// Returns:
//   - string: The decrypted access token value
//   - error if decryption fails
//
// The encryption context uses service_id for verification.
func (s *OAuth2SessionService) DecryptAccessToken(
	ctx context.Context,
	session *storage.UserSession,
) (string, error) {
	if session == nil {
		return "", fmt.Errorf("session cannot be nil")
	}

	serviceSubject := domainencryption.NewServiceBranchKeySubject(session.ServiceID)
	encContext := serviceSubject.EncryptionContext()

	accessToken, err := s.encryption.Decrypt(ctx, session.EncryptedAccessToken, encContext)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt access token: %w", err)
	}

	return string(accessToken), nil
}

// DecryptRefreshToken retrieves and decrypts the stored refresh token from a session.
// Returns empty string (not error) if no refresh token stored.
func (s *OAuth2SessionService) DecryptRefreshToken(
	ctx context.Context,
	session *storage.UserSession,
) (string, error) {
	if session == nil {
		return "", fmt.Errorf("session cannot be nil")
	}

	// Return empty if no refresh token stored
	if len(session.EncryptedRefreshToken) == 0 {
		return "", nil
	}

	serviceSubject := domainencryption.NewServiceBranchKeySubject(session.ServiceID)
	encContext := serviceSubject.EncryptionContext()

	refreshToken, err := s.encryption.Decrypt(ctx, session.EncryptedRefreshToken, encContext)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt refresh token: %w", err)
	}

	return string(refreshToken), nil
}

// ListUserSessions returns all sessions for a principal with summary info.
func (s *OAuth2SessionService) ListUserSessions(
	ctx context.Context,
	principal id.Principal,
) ([]*storage.UserSessionSummary, error) {
	summaries, err := s.sessionQueries.ListSummariesByPrincipal(ctx, principal)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to list sessions", "principal", principal, "error", err)
		return nil, err
	}
	ids := make([]id.ServiceID, len(summaries))
	for i, summary := range summaries {
		ids[i] = summary.ServiceID
	}
	services, err := s.providerService.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to load session services: %w", err)
	}
	servicesByID := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(services))
	for _, service := range services {
		servicesByID[service.ID] = service
	}
	result := make([]*storage.UserSessionSummary, 0, len(summaries))
	for _, summary := range summaries {
		service := servicesByID[summary.ServiceID]
		if service == nil {
			s.logger.WarnContext(ctx, "service not found", "service_id", summary.ServiceID)
			continue
		}
		agentCount, err := s.grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, summary.ServiceID)
		if err != nil {
			s.logger.WarnContext(ctx, "failed to count agents", "service_id", summary.ServiceID, "error", err)
			agentCount = 0
		}
		summary.ServiceDisplayName = service.DisplayName
		summary.ServiceIconSVG = service.IconSVG
		summary.DependentAgentCount = agentCount
		result = append(result, summary)
	}
	return result, nil
}

// TerminateSession deletes a session and its encrypted tokens.
func (s *OAuth2SessionService) TerminateSession(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
) error {
	// Audit log: Session termination initiated
	s.logger.InfoContext(ctx, "oauth2 session termination initiated",
		"event", "session.oauth2.termination_initiated",
		"principal", principal,
		"service_id", serviceID,
		"timestamp", time.Now().Unix())

	// Step 1: Fetch session to verify ownership
	session, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, serviceID)
	if err != nil {
		// Audit log: Session not found
		s.logger.WarnContext(ctx, "oauth2 session termination failed",
			"event", "session.oauth2.session_not_found",
			"principal", principal,
			"service_id", serviceID,
			"reason", "session_not_found",
			"error", err.Error(),
			"timestamp", time.Now().Unix())
		return fmt.Errorf("session not found: %w", ErrSessionNotFound)
	}

	if session == nil {
		// Audit log: Session not found (nil case)
		s.logger.WarnContext(ctx, "oauth2 session termination failed",
			"event", "session.oauth2.session_not_found",
			"principal", principal,
			"service_id", serviceID,
			"reason", "session_not_found",
			"timestamp", time.Now().Unix())
		return ErrSessionNotFound
	}

	// Step 2: Verify principal ownership (authorization check)
	if session.Principal != principal {
		// Audit log: Unauthorized termination attempt (SECURITY INCIDENT)
		s.logger.ErrorContext(ctx, "oauth2 session termination failed",
			"event", "session.oauth2.termination_unauthorized",
			"principal", principal,
			"expected_principal", session.Principal,
			"service_id", serviceID,
			"session_id", session.ID,
			"reason", "principal_mismatch",
			"timestamp", time.Now().Unix())
		return fmt.Errorf("termination denied: %w", ErrUnauthorized)
	}

	// Step 3: Delete session from repository
	err = s.sessionRepo.DeleteByPrincipalAndService(ctx, principal, serviceID)
	if err != nil {
		// Audit log: Repository error during termination
		s.logger.ErrorContext(ctx, "oauth2 session termination failed",
			"event", "session.oauth2.termination_repository_error",
			"principal", principal,
			"service_id", serviceID,
			"session_id", session.ID,
			"reason", "repository_error",
			"error", err.Error(),
			"timestamp", time.Now().Unix())
		return fmt.Errorf("failed to delete session: %w", err)
	}

	// Audit log: Session terminated successfully
	s.logger.InfoContext(ctx, "oauth2 session terminated",
		"event", "session.oauth2.session_terminated",
		"principal", principal,
		"service_id", serviceID,
		"session_id", session.ID,
		"initiated_at", session.InitiatedAt,
		"timestamp", time.Now().Unix())

	return nil
}

// GetSessionWithAgents returns session details including list of dependent agents.
func (s *OAuth2SessionService) GetSessionWithAgents(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
) (*SessionWithAgents, error) {
	s.logger.DebugContext(ctx, "retrieving session with agents",
		"principal", principal,
		"service_id", serviceID)

	// Step 1: Fetch session to verify it exists and ownership
	session, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, serviceID)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to fetch session", "principal", principal, "service_id", serviceID, "error", err)
		return nil, fmt.Errorf("session details retrieval failed: %w", ErrSessionNotFound)
	}

	if session == nil {
		return nil, ErrSessionNotFound
	}

	// Step 2: Verify principal ownership (authorization)
	if session.Principal != principal {
		s.logger.ErrorContext(ctx, "principal mismatch in session agent lookup",
			"expected_principal", principal,
			"session_principal", session.Principal,
			"service_id", serviceID)
		return nil, fmt.Errorf("session details access denied: %w", ErrUnauthorized)
	}

	// Step 3: Query dependent agent IDs using grant repository
	// Get list of actual agent IDs that have delegated tokens for this service
	agentIDs, err := s.grantRepo.ListByPrincipalAndServiceID(ctx, principal, serviceID)
	if err != nil {
		s.logger.WarnContext(ctx, "failed to list dependent agent ids", "service_id", serviceID, "error", err)
		agentIDs = []id.AgentID{} // Return empty list on error
	}

	// Step 4: Fetch agent display names for each dependent agent
	dependentAgents := make([]AgentInfo, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		agent, err := s.agentRepo.Get(ctx, agentID)
		if err != nil {
			s.logger.WarnContext(ctx, "failed to fetch agent details", "agent_id", agentID, "error", err)
			// Fall back to using agent ID if agent not found
			dependentAgents = append(dependentAgents, AgentInfo{
				ID:          agentID,
				DisplayName: agentID.String(), // Use ID as fallback
			})
			continue
		}

		dependentAgents = append(dependentAgents, AgentInfo{
			ID:          agent.ID,
			DisplayName: agent.DisplayName,
		})
	}

	s.logger.DebugContext(ctx, "retrieved session with agents",
		"principal", principal,
		"service_id", serviceID,
		"dependent_agent_count", len(dependentAgents))

	var serviceDisplayName string
	var serviceIconSVG *string
	if service, err := s.providerService.Get(ctx, serviceID); err != nil {
		s.logger.WarnContext(ctx, "failed to load session service", "service_id", serviceID, "error", err)
	} else {
		serviceDisplayName = service.DisplayName
		serviceIconSVG = service.IconSVG
	}
	details := storage.NewUserSessionDetails(session, serviceDisplayName, len(dependentAgents))
	details.ServiceIconSVG = serviceIconSVG

	return &SessionWithAgents{
		Session:         details,
		DependentAgents: dependentAgents,
	}, nil
}

// GetValidAccessToken retrieves a valid, non-expired access token for a user at a service.
// This method transparently handles token refresh if the access token has expired but
// a valid refresh token is available.
//
// Usage pattern for callers:
//
//	session, token, err := s.GetValidAccessToken(ctx, principal, serviceID)
//	if err != nil {
//	    // Handle error (session not found, all tokens expired, etc)
//	}
//	// Use token - it's guaranteed valid and non-expired
//	// Use session - contains metadata like scope, token_type, expires_in
//
// Encapsulated logic:
// 1. Fetch session from repository
// 2. Read the service without decrypting its client secret
// 3. Refuse a Client-ID Invalidation before any decryption or provider request
// 4. Check if access token is expired; if so, refresh using the refresh token (if available)
// 5. Decrypt and return valid access token along with session metadata
//
// Error cases:
//   - ErrSessionNotFound: No session exists for principal+service (T075)
//   - ErrClientIDInvalidated: The session's established client ID is no longer current
//   - ErrReauthenticationRequired: Client-ID Invalidation, provider rejected the refresh token, or access expired without one (T076)
//   - ErrRefreshFailed: Upstream provider rejected refresh request
//   - OperationError preserves retrieval, decryption, and persistence causes with bounded metadata
//
// Token exchange uses this method: for an access token inside the lookahead it waits up to
// RefreshExchangeWait for the refresh (spec 029 FR-002). ServiceSessionSnapshot submits that
// refresh without waiting.
//
// Per SR-005 (Security Rule): Token values are never included in error messages.
// Only metadata (service, expiration times) is included.
func (s *OAuth2SessionService) GetValidAccessToken(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
) (*storage.UserSession, string, error) {
	return s.validAccessToken(ctx, principal, serviceID, true)
}

// validAccessToken implements GetValidAccessToken. waitForRefresh lets the caller wait for the
// refresh of an access token inside the lookahead; otherwise the refresh runs in the background.
func (s *OAuth2SessionService) validAccessToken(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
	waitForRefresh bool,
) (resultSession *storage.UserSession, resultToken string, resultErr error) {
	defer func() {
		if resultErr != nil && ctx.Err() != nil {
			resultErr = callerCanceledError(ctx, OperationSessionLookup, resultErr)
		}
	}()
	session, err := s.findSessionForRelease(ctx, principal, serviceID)
	if err != nil {
		return nil, "", err
	}
	service, err := s.providerService.GetWithoutSecret(ctx, serviceID)
	if err != nil {
		operation := OperationSessionLookup
		if !session.HasValidAccessToken() {
			operation = OperationRefresh
		}
		return nil, "", tokenAcquisitionError(ctx, operation, err)
	}
	return s.releaseAccessToken(ctx, principal, service, session, waitForRefresh, true)
}

// GetValidAccessTokenForService is GetValidAccessToken for a service entity that the caller
// already resolved, so the release reads no second service entity. A Client-ID Invalidation is
// checked before any decryption or provider request. Token exchange uses it, so it waits for the
// refresh of an access token inside the lookahead as GetValidAccessToken does.
func (s *OAuth2SessionService) GetValidAccessTokenForService(
	ctx context.Context,
	principal id.Principal,
	service *model.ThirdpartyOAuth2ProviderEntity,
) (resultSession *storage.UserSession, resultToken string, resultErr error) {
	defer func() {
		if resultErr != nil && ctx.Err() != nil {
			resultErr = callerCanceledError(ctx, OperationSessionLookup, resultErr)
		}
	}()
	if service == nil {
		return nil, "", sessionOperationError(ctx, OperationSessionLookup, DetailConfiguration, ErrInvalidConfiguration)
	}
	session, err := s.findSessionForRelease(ctx, principal, service.ID)
	if err != nil {
		return nil, "", err
	}
	return s.releaseAccessToken(ctx, principal, service, session, true, true)
}

// findSessionForRelease reads the session for a token release and returns a known Client-ID
// Invalidation before the caller reads the service, so a failed service read cannot hide it.
func (s *OAuth2SessionService) findSessionForRelease(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, sessionOperationError(ctx, OperationSessionLookup, DetailCallerCanceled, err)
	}
	session, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, serviceID)
	if err != nil {
		if ports.IsNotFoundErr(err) {
			return nil, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, errors.Join(ErrSessionNotFound, err))
		}
		return nil, sessionOperationError(ctx, OperationSessionLookup, DetailRepositoryUnavailable, err)
	}
	if session == nil {
		return nil, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, ErrSessionNotFound)
	}
	if session.ClientIDInvalidated() {
		return nil, clientIDInvalidatedError(ctx, OperationSessionLookup)
	}
	return session, nil
}

// releaseAccessToken releases the session's access token, refreshing it when it expired. A
// recipient of a shared refresh flight consumes the result only for the session it read; it
// re-evaluates the current session once when reevaluate is true. waitForRefresh lets the caller
// wait for the refresh of an access token inside the lookahead; otherwise that refresh runs in the
// background.
func (s *OAuth2SessionService) releaseAccessToken(
	ctx context.Context,
	principal id.Principal,
	service *model.ThirdpartyOAuth2ProviderEntity,
	session *storage.UserSession,
	waitForRefresh bool,
	reevaluate bool,
) (*storage.UserSession, string, error) {
	serviceID := service.ID
	if session.ClientIDInvalidated() {
		return nil, "", clientIDInvalidatedError(ctx, OperationSessionLookup)
	}
	if service.CredentialSource == model.CredentialSourceFilesystem {
		recheck, err := s.checkFileClientIdentityAtRelease(ctx, principal, service, session)
		if recheck != releaseRecheckNone {
			if !reevaluate {
				if recheck == releaseRecheckSession {
					return nil, "", sessionOperationError(ctx, OperationSessionLookup, DetailSessionChanged, ErrSessionChanged)
				}
				return nil, "", s.staleServiceStateError(ctx, OperationSessionLookup, serviceID, credentialOperationTokenRelease)
			}
			latest, err := s.findSessionForRelease(ctx, principal, serviceID)
			if err != nil {
				return nil, "", err
			}
			fresh, err := s.providerService.GetWithoutSecret(ctx, serviceID)
			if err != nil {
				return nil, "", tokenAcquisitionError(ctx, OperationSessionLookup, err)
			}
			return s.releaseAccessToken(ctx, principal, fresh, latest, waitForRefresh, false)
		}
		if err != nil {
			return nil, "", err
		}
	}
	if session.RefreshRejected() {
		return nil, "", refreshUnavailableError(ctx, session, nil)
	}
	if session.HasValidAccessToken() {
		accessToken, err := s.DecryptAccessToken(ctx, session)
		if err != nil {
			return nil, "", sessionOperationError(ctx, OperationSessionLookup, DetailDecryptionFailed, err)
		}
		if session.CanRefresh() && session.AccessTokenExpiresBy(time.Now().Add(s.config.RefreshLookahead)) {
			pending := s.background.submit(ctx, session, s.config.RefreshLookahead)
			if waitForRefresh && pending != nil && s.config.RefreshExchangeWait > 0 {
				return s.awaitExchangeRefresh(ctx, principal, service, session, accessToken, pending, reevaluate)
			}
		}
		return session, accessToken, nil
	}

	key := string(id.PrincipalKindHuman) + "|" + principal.String() + "|" + serviceID.String()
	if err := ctx.Err(); err != nil {
		return nil, "", sessionOperationError(ctx, OperationRefresh, DetailCallerCanceled, err)
	}
	resultCh := s.refreshGroup.DoChan(key, func() (any, error) {
		refreshCtx, cancel := s.refreshOperationContext(context.WithoutCancel(ctx))
		defer cancel()
		current, refreshed, provider, err := s.refreshDueSession(refreshCtx, generationOf(session), principal, serviceID, dueBy(dueNow), RefreshTriggerOnDemand)
		flight := refreshFlightResult{initiator: generationOf(session), session: current, refreshed: refreshed, trigger: RefreshTriggerOnDemand, client: clientInfoFromProvider(provider)}
		if err != nil {
			if !errors.Is(err, ErrSessionNotFound) {
				s.logRefreshFailure(refreshCtx, session.Principal, session.ID, serviceID, RefreshTriggerOnDemand, flight.client, err)
			}
			return flight, err
		}
		return flight, nil
	})
	select {
	case <-ctx.Done():
		return nil, "", sessionOperationError(ctx, OperationRefresh, DetailCallerCanceled, ctx.Err())
	case outcome := <-resultCh:
		if err := ctx.Err(); err != nil {
			return nil, "", sessionOperationError(ctx, OperationRefresh, DetailCallerCanceled, err)
		}
		flight := outcome.Val.(refreshFlightResult) //nolint:forcetypeassert // the flight function returns this type
		generation := generationOf(session)
		if flight.initiator != generation {
			// This request joined a refresh that started from another generation. Its result and
			// its error say nothing about this request's session, so this request evaluates its
			// own session once more.
			if !reevaluate {
				return nil, "", sessionChangedDuringRefreshError(ctx)
			}
			return s.releaseAccessToken(ctx, principal, service, session, waitForRefresh, false)
		}
		if outcome.Err != nil {
			if flight.trigger == RefreshTriggerBackground && !errors.Is(outcome.Err, ErrSessionNotFound) {
				s.logRefreshFailure(ctx, session.Principal, session.ID, serviceID, RefreshTriggerOnDemand, flight.client, outcome.Err)
			}
			return nil, "", outcome.Err
		}
		current := flight.session
		if !generation.matches(current) {
			// This request's own session was replaced before its refresh took the lock, and the
			// refresh wrote nothing. The replacement was not read or checked by this request, so
			// the request stops without acting on it.
			return nil, "", sessionChangedDuringRefreshError(ctx)
		}
		if current.ClientIDInvalidated() {
			return nil, "", clientIDInvalidatedError(ctx, OperationRefresh)
		}
		if current.RefreshRejected() {
			return nil, "", refreshUnavailableError(ctx, current, nil)
		}
		if !current.HasValidAccessToken() {
			// A refresh that found this token still valid under its lock returned it unchanged, and
			// the token expired before this request received it. This request evaluates the
			// returned session once more, which renews it under the same generation checks.
			if !reevaluate {
				return nil, "", sessionOperationError(ctx, OperationRefresh, DetailRefreshedTokenExpired, ErrRefreshedTokenExpired)
			}
			return s.releaseAccessToken(ctx, principal, service, current, waitForRefresh, false)
		}
		token, err := s.DecryptAccessToken(ctx, current)
		if err != nil {
			return nil, "", sessionOperationError(ctx, OperationRefresh, DetailDecryptionFailed, err)
		}
		return current, token, nil
	}
}

// awaitExchangeRefresh waits up to RefreshExchangeWait for an admitted refresh of an access token inside
// the lookahead. Some providers invalidate the previous access token when they issue a new one, so the
// caller should receive the new token rather than one that the refresh is about to invalidate (spec 029
// FR-002). It returns the current token when the wait runs out, and the refresh carries on, or when the
// refresh fails transiently. Any other failure returns its error, as for an exchange that finds an
// expired token: the session may be gone, or the provider may already have invalidated the current
// token. A result that is ready when the wait runs out wins. A token that expired during the wait is
// never returned: the exchange then waits for the refresh or returns its error.
//
// The result counts only for the session generation that this request read. A refresh that started
// from another generation, or that found the session replaced under its lock, says nothing about
// this request's session: the request returns its own token while that is valid, as it does without
// the wait.
func (s *OAuth2SessionService) awaitExchangeRefresh(ctx context.Context, principal id.Principal, service *model.ThirdpartyOAuth2ProviderEntity, session *storage.UserSession, accessToken string, pending *pendingRefresh, reevaluate bool) (*storage.UserSession, string, error) {
	timer := time.NewTimer(s.config.RefreshExchangeWait)
	defer timer.Stop()
	select {
	case <-pending.done:
	case <-timer.C:
		select {
		case <-pending.done:
		default:
			if session.HasValidAccessToken() {
				s.background.countWaitExpired(ctx, service)
				return session, accessToken, nil
			}
			select {
			case <-pending.done:
			case <-ctx.Done():
				return nil, "", sessionOperationError(ctx, OperationRefresh, DetailCallerCanceled, ctx.Err())
			}
		}
	case <-ctx.Done():
		return nil, "", sessionOperationError(ctx, OperationRefresh, DetailCallerCanceled, ctx.Err())
	}
	generation := generationOf(session)
	current := pending.flight.session
	if pending.flight.initiator != generation || (pending.err == nil && current != nil && !generation.matches(current)) {
		if session.HasValidAccessToken() {
			return session, accessToken, nil
		}
		if !reevaluate {
			return nil, "", sessionChangedDuringRefreshError(ctx)
		}
		return s.releaseAccessToken(ctx, principal, service, session, true, false)
	}
	if pending.err != nil {
		if transientRefreshFailure(pending.err) && session.HasValidAccessToken() {
			return session, accessToken, nil
		}
		return nil, "", pending.err
	}
	if current == nil {
		return nil, "", sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, ErrSessionNotFound)
	}
	if current.ClientIDInvalidated() {
		return nil, "", clientIDInvalidatedError(ctx, OperationRefresh)
	}
	if current.RefreshRejected() {
		return nil, "", refreshUnavailableError(ctx, current, nil)
	}
	if !current.HasValidAccessToken() {
		// The refresh found this token still valid under its lock and returned it unchanged, and
		// it expired before this request received it. The request evaluates the returned session
		// once more, which renews it.
		if !reevaluate {
			return nil, "", sessionOperationError(ctx, OperationRefresh, DetailRefreshedTokenExpired, ErrRefreshedTokenExpired)
		}
		return s.releaseAccessToken(ctx, principal, service, current, true, false)
	}
	token, err := s.DecryptAccessToken(ctx, current)
	if err != nil {
		return nil, "", sessionOperationError(ctx, OperationRefresh, DetailDecryptionFailed, err)
	}
	return current, token, nil
}

// transientRefreshFailure reports a refresh failure that leaves the current access token usable: the
// provider was unreachable, timed out, or answered 429 or 5xx, or the broker could not read or lock the
// session.
func transientRefreshFailure(err error) bool {
	switch sessionFailureMetadata(err).Detail() {
	case DetailProviderUnavailable, DetailRepositoryUnavailable:
		return true
	default:
		return false
	}
}

// ExchangeExpiresIn returns the expires_in that a token exchange reports for session at now (spec 029
// FR-016). It is the access token's remaining lifetime in whole seconds, minus the refresh lookahead
// when the session can refresh, so a caller that caches the token stops using it before an exchange
// can refresh it. It is nil when the access token has no expiry.
func (s *OAuth2SessionService) ExchangeExpiresIn(session *storage.UserSession, now time.Time) *int64 {
	if session == nil || session.AccessTokenExpiresAt == nil {
		return nil
	}
	remaining := session.AccessTokenExpiresAt.Sub(now)
	if session.CanRefresh() {
		remaining -= s.config.RefreshLookahead
	}
	seconds := max(int64(0), int64(remaining.Seconds()))
	return &seconds
}

// releaseRecheck tells a token release why it must evaluate the stored session again.
type releaseRecheck int

const (
	releaseRecheckNone releaseRecheck = iota
	// releaseRecheckSession means the user reconnected after the release read the session.
	releaseRecheckSession
	// releaseRecheckServiceState means the service's credential source changed.
	releaseRecheckServiceState
)

// checkFileClientIdentityAtRelease runs steps 3 and 4 of contracts/session-invalidation.md §2 at
// token release for a filesystem service. It persists a detected Client-ID Invalidation only when
// the post-lock read shows the compared callback generation and service state. When either
// changed, it writes nothing and tells the request to evaluate the stored session again.
func (s *OAuth2SessionService) checkFileClientIdentityAtRelease(ctx context.Context, principal id.Principal, service *model.ThirdpartyOAuth2ProviderEntity, compared *storage.UserSession) (releaseRecheck, error) {
	reason, err := s.compareFileClientID(service.CanonicalID, compared.UpstreamClientID)
	if err != nil {
		failure := sessionOperationError(ctx, OperationSessionLookup, DetailCredentialSourceUnavailable, err)
		s.auditCredentialSourceFailure(ctx, service.ID, credentialOperationTokenRelease, failure)
		return releaseRecheckNone, failure
	}
	if reason == "" {
		return releaseRecheckNone, nil
	}
	missing, alreadyInvalidated, written := false, false, false
	recheck := releaseRecheckNone
	_, err = s.refreshRepo.WithLockedSession(ctx, principal, service.ID, func(_ context.Context, current *storage.UserSession) (bool, error) {
		switch {
		case current == nil:
			missing = true
			return false, nil
		case current.ID != compared.ID || current.CallbackID != compared.CallbackID:
			recheck = releaseRecheckSession
			return false, nil
		case !lockedServiceMatches(current.LockedService, service):
			recheck = releaseRecheckServiceState
			return false, nil
		case current.ClientIDInvalidatedAt != nil:
			alreadyInvalidated = true
			return false, nil
		}
		markClientIDInvalidated(current)
		written = true
		return true, nil
	})
	if err != nil {
		detail := DetailRepositoryUnavailable
		if written {
			detail = DetailPersistenceFailed
		}
		return releaseRecheckNone, sessionRepositoryError(ctx, detail, err)
	}
	if missing {
		return releaseRecheckNone, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, ErrSessionNotFound)
	}
	if recheck != releaseRecheckNone {
		return recheck, nil
	}
	if alreadyInvalidated {
		// Another request committed and recorded this invalidation.
		return releaseRecheckNone, clientIDInvalidatedError(ctx, OperationSessionLookup)
	}
	return releaseRecheckNone, s.committedClientIDInvalidation(ctx, OperationSessionLookup, principal, compared.ID, service.ID, credentialOperationTokenRelease, reason)
}

// staleServiceStateError is the step 3 failure after a second service state change.
func (s *OAuth2SessionService) staleServiceStateError(ctx context.Context, operation Operation, serviceID id.ServiceID, credentialOperation string) error {
	failure := sessionOperationError(ctx, operation, DetailCredentialSourceUnavailable, model.NewCredentialSourceError(model.CredentialSourceReasonGenerationChanged))
	s.auditCredentialSourceFailure(ctx, serviceID, credentialOperation, failure)
	return failure
}

func markClientIDInvalidated(session *storage.UserSession) {
	now := time.Now()
	session.ClientIDInvalidatedAt = &now
	session.UpdatedAt = now
}

// refreshFlights shares one refresh per principal and service among concurrent callers.
type refreshFlights interface {
	Do(key string, fn func() (any, error)) (any, error, bool)
	DoChan(key string, fn func() (any, error)) <-chan singleflight.Result
}

// sessionGeneration is the session row and callback generation that a refresh started from.
// A refresh writes nothing and calls no provider when the locked row has another generation,
// so a request that began before a reconnect cannot refresh or invalidate the new session.
type sessionGeneration struct {
	id         id.SessionID
	callbackID string
}

func generationOf(session *storage.UserSession) sessionGeneration {
	return sessionGeneration{id: session.ID, callbackID: session.CallbackID}
}

func (g sessionGeneration) matches(session *storage.UserSession) bool {
	return session != nil && session.ID == g.id && session.CallbackID == g.callbackID
}

type refreshClientInfo struct {
	known  bool
	public bool
}

func clientInfoFromProvider(provider *model.ThirdpartyOAuth2ProviderEntity) refreshClientInfo {
	if provider == nil {
		return refreshClientInfo{}
	}
	return refreshClientInfo{known: true, public: provider.IsPublicClient()}
}

// refreshDue decides, on the latest row under the session lock, whether it still needs a refresh.
// It also returns the expiry threshold it judged against, which classifies an unrefreshable row.
type refreshDue func(current *storage.UserSession) (threshold time.Time, due bool)

// dueBy is due when the access token expires at or before threshold(current), read under the lock.
func dueBy(threshold func(current *storage.UserSession) time.Time) refreshDue {
	return func(current *storage.UserSession) (time.Time, bool) {
		by := threshold(current)
		return by, current.AccessTokenExpiresBy(by)
	}
}

// dueNow makes a session due when its access token has expired at the time of the locked read.
func dueNow(*storage.UserSession) time.Time { return time.Now() }

func (s *OAuth2SessionService) refreshDueSession(ctx context.Context, initiator sessionGeneration, principal id.Principal, serviceID id.ServiceID, due refreshDue, trigger RefreshTrigger) (*storage.UserSession, bool, *model.ThirdpartyOAuth2ProviderEntity, error) {
	return s.refreshLockedSession(ctx, initiator, principal, serviceID, due, trigger)
}

// A nil due forces renewal. Otherwise due runs on the locked row after the session lock is
// acquired, and that row must be due by it.
// A locked row of another generation than initiator is returned unchanged, without a provider
// request.
// For a filesystem service, steps 3 and 4 of contracts/session-invalidation.md §2 run under the
// lock before CanRefresh and before the pair read. A service state that changed after the
// provider read writes nothing and re-reads the provider once.
func (s *OAuth2SessionService) refreshLockedSession(ctx context.Context, initiator sessionGeneration, principal id.Principal, serviceID id.ServiceID, due refreshDue, trigger RefreshTrigger) (*storage.UserSession, bool, *model.ThirdpartyOAuth2ProviderEntity, error) {
	provider, providerErr := s.getRefreshProvider(ctx, serviceID)
	current, refreshed, staleService, err := s.refreshLockedSessionWith(ctx, initiator, principal, serviceID, due, trigger, provider, providerErr)
	if !staleService {
		return current, refreshed, provider, err
	}
	provider, providerErr = s.getRefreshProvider(ctx, serviceID)
	current, refreshed, staleService, err = s.refreshLockedSessionWith(ctx, initiator, principal, serviceID, due, trigger, provider, providerErr)
	if staleService {
		return nil, false, provider, s.staleServiceStateError(ctx, OperationRefresh, serviceID, credentialOperationRefresh)
	}
	return current, refreshed, provider, err
}

func (s *OAuth2SessionService) refreshLockedSessionWith(ctx context.Context, initiator sessionGeneration, principal id.Principal, serviceID id.ServiceID, due refreshDue, trigger RefreshTrigger, provider *model.ThirdpartyOAuth2ProviderEntity, providerErr error) (*storage.UserSession, bool, bool, error) {
	refreshed, staleService, secretDecrypted := false, false, false
	var rejected, sourceFailure error
	var invalidated model.CredentialSourceReason
	var invalidatedSession id.SessionID
	current, err := s.refreshRepo.WithLockedSession(ctx, principal, serviceID, func(ctx context.Context, current *storage.UserSession) (bool, error) {
		if current == nil {
			return false, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, ErrSessionNotFound)
		}
		if !initiator.matches(current) {
			return false, nil
		}
		if current.ClientIDInvalidated() {
			if trigger == RefreshTriggerBackground || trigger == RefreshTriggerSweep {
				return false, nil
			}
			return false, clientIDInvalidatedError(ctx, OperationRefresh)
		}
		if current.RefreshRejected() {
			if trigger == RefreshTriggerBackground || trigger == RefreshTriggerSweep {
				return false, nil
			}
			return false, refreshUnavailableError(ctx, current, nil)
		}
		var threshold *time.Time
		if due != nil {
			by, ok := due(current)
			if !ok {
				return false, nil
			}
			threshold = &by
		}
		if providerErr == nil && (effectiveCredentialSource(provider.CredentialSource) == model.CredentialSourceFilesystem ||
			(current.LockedService != nil && current.LockedService.CredentialSource == model.CredentialSourceFilesystem)) {
			if !lockedServiceMatches(current.LockedService, provider) {
				staleService = true
				return false, nil
			}
			if provider.CredentialSource == model.CredentialSourceFilesystem {
				reason, err := s.compareFileClientID(provider.CanonicalID, current.UpstreamClientID)
				if err != nil {
					sourceFailure = sessionOperationError(ctx, OperationRefresh, DetailCredentialSourceUnavailable, err)
					return false, sourceFailure
				}
				if reason != "" {
					markClientIDInvalidated(current)
					invalidated, invalidatedSession = reason, current.ID
					return true, nil
				}
			}
		}
		if !current.CanRefresh() {
			return false, refreshUnavailableError(ctx, current, threshold)
		}
		if providerErr != nil {
			return false, providerErr
		}
		// Decrypted only now, so an invalidated, rejected or not-due session never reaches the secret.
		withSecret, decrypted, err := s.refreshProviderSecret(ctx, provider)
		if err != nil {
			return false, err
		}
		secretDecrypted = decrypted
		if err := s.refreshSessionTokens(context.WithValue(ctx, lockedRefreshContextKey{}, true), current, withSecret); err != nil {
			if reason := fileIdentityReason(err); reason != "" && provider.CredentialSource == model.CredentialSourceFilesystem {
				// The pair read compared the locked row under the verified binding.
				markClientIDInvalidated(current)
				invalidated, invalidatedSession = reason, current.ID
				return true, nil
			}
			if errors.Is(err, model.ErrCredentialSourceUnavailable) {
				sourceFailure = err
				return false, err
			}
			if sessionFailureMetadata(err).Detail() != DetailRefreshRejected {
				return false, err
			}
			// invalid_grant means the stored refresh token can never succeed again (RFC 6749 §5.2).
			// Recording the rejection stops further issuance and upstream attempts until the user reconnects.
			rejectedAt := time.Now()
			current.RefreshRejectedAt = &rejectedAt
			current.UpdatedAt = rejectedAt
			rejected = err
			return true, nil
		}
		refreshed = true
		return true, nil
	})
	if secretDecrypted {
		s.providerService.RecordSecretDecrypted(ctx, serviceID)
	}
	if sourceFailure != nil {
		s.auditCredentialSourceFailure(ctx, serviceID, credentialOperationRefresh, sourceFailure)
	}
	if err != nil {
		detail := DetailRepositoryUnavailable
		if refreshed || rejected != nil || invalidated != "" {
			detail = DetailPersistenceFailed
		}
		return nil, false, false, sessionRepositoryError(ctx, detail, err)
	}
	if staleService {
		return nil, false, true, nil
	}
	if invalidated != "" {
		return nil, false, false, s.committedClientIDInvalidation(ctx, OperationRefresh, principal, invalidatedSession, serviceID, credentialOperationRefresh, invalidated)
	}
	if rejected != nil {
		return nil, false, false, rejected
	}
	if current == nil {
		return nil, false, false, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, ErrSessionNotFound)
	}
	if refreshed {
		s.logRefreshSuccess(ctx, current.Principal, current.ID, serviceID, trigger, provider)
	}
	return current, refreshed, false, nil
}

// sessionChangedDuringRefreshError reports a refresh whose starting session was replaced before
// the refresh took the session lock.
func sessionChangedDuringRefreshError(ctx context.Context) error {
	return sessionOperationError(ctx, OperationRefresh, DetailSessionChanged, ErrSessionChanged)
}

// clientIDInvalidatedError reports a Client-ID Invalidation. It joins ErrRefreshNotAvailable so
// forced refresh keeps its 409 refresh_unavailable mapping.
func clientIDInvalidatedError(ctx context.Context, operation Operation) error {
	return sessionOperationError(ctx, operation, DetailClientIDInvalidated, errors.Join(ErrClientIDInvalidated, ErrReauthenticationRequired, ErrRefreshNotAvailable))
}

func refreshUnavailableError(ctx context.Context, current *storage.UserSession, threshold *time.Time) error {
	if current.RefreshRejected() {
		return sessionOperationError(ctx, OperationRefresh, DetailRefreshRejected, errors.Join(ErrRefreshRejected, ErrReauthenticationRequired))
	}
	if threshold == nil {
		return sessionOperationError(ctx, OperationRefresh, DetailRefreshUnavailable, ErrRefreshNotAvailable)
	}
	detail := DetailRefreshUnavailable
	if current.AccessTokenExpiresAt != nil && !current.AccessTokenExpiresAt.After(time.Now()) {
		detail = DetailAccessTokenExpired
	}
	return sessionOperationError(ctx, OperationRefresh, detail, errors.Join(ErrReauthenticationRequired, ErrRefreshNotAvailable))
}

func (s *OAuth2SessionService) checkUnrefreshableSweepCandidate(ctx context.Context, initiator sessionGeneration, principal id.Principal, serviceID id.ServiceID, selection storage.SessionSweepSelection) (bool, error) {
	needsRefresh := false
	threshold := selection.Threshold
	var sourceFailure error
	var invalidated model.CredentialSourceReason
	var invalidatedSession id.SessionID
	current, err := s.refreshRepo.WithLockedSession(ctx, principal, serviceID, func(ctx context.Context, current *storage.UserSession) (bool, error) {
		if current == nil || !initiator.matches(current) || current.ClientIDInvalidated() || current.RefreshRejected() || !selection.Includes(current) {
			return false, nil
		}
		if !current.CanRefresh() {
			// Steps 3 and 4 use the binding of this post-lock read, so they need no provider read.
			if binding := current.LockedService; binding != nil && binding.CredentialSource == model.CredentialSourceFilesystem {
				reason, err := s.compareFileClientID(binding.CanonicalID, current.UpstreamClientID)
				if err != nil {
					sourceFailure = sessionOperationError(ctx, OperationRefresh, DetailCredentialSourceUnavailable, err)
					return false, sourceFailure
				}
				if reason != "" {
					markClientIDInvalidated(current)
					invalidated, invalidatedSession = reason, current.ID
					return true, nil
				}
			}
			return false, refreshUnavailableError(ctx, current, &threshold)
		}
		needsRefresh = true
		return false, nil
	})
	if sourceFailure != nil {
		s.auditCredentialSourceFailure(ctx, serviceID, credentialOperationRefresh, sourceFailure)
	}
	if err != nil {
		detail := DetailRepositoryUnavailable
		if invalidated != "" {
			detail = DetailPersistenceFailed
		}
		return false, sessionRepositoryError(ctx, detail, err)
	}
	if invalidated != "" {
		return false, s.committedClientIDInvalidation(ctx, OperationRefresh, principal, invalidatedSession, serviceID, credentialOperationRefresh, invalidated)
	}
	if current == nil {
		return false, nil
	}
	return needsRefresh, nil
}

func (s *OAuth2SessionService) refreshOperationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	upstreamTimeout := s.httpClient.Timeout
	if upstreamTimeout <= 0 {
		upstreamTimeout = 30 * time.Second
	}
	ctx = context.WithValue(ctx, sharedRefreshContextKey{}, true)
	return context.WithTimeout(ctx, upstreamTimeout+s.config.RefreshStorageTimeout+time.Minute)
}

// getRefreshProvider reads the service without decrypting its client secret. The locked refresh
// decrypts it with refreshProviderSecret only after the session passed its checks.
func (s *OAuth2SessionService) getRefreshProvider(ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	service, err := s.providerService.GetWithoutSecret(ctx, serviceID)
	if err != nil {
		failure := tokenAcquisitionError(ctx, OperationRefresh, err)
		s.logger.ErrorContext(ctx, "failed to fetch service for token refresh", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return nil, failure
	}
	if service.Discovery.ClientMethod == model.ClientBootstrapDCR && service.ID != serviceID {
		return nil, errors.New("DCR token identity does not match the requested service")
	}
	return service, nil
}

// refreshProviderSecret runs under the session lock, so the caller records a reported decryption
// after the session transaction ends.
func (s *OAuth2SessionService) refreshProviderSecret(ctx context.Context, provider *model.ThirdpartyOAuth2ProviderEntity) (*model.ThirdpartyOAuth2ProviderEntity, bool, error) {
	service, decrypted, err := s.providerService.DecryptTokenAcquisitionSecret(ctx, provider)
	if err != nil {
		failure := tokenAcquisitionError(ctx, OperationRefresh, err)
		s.logger.ErrorContext(ctx, "failed to fetch service for token refresh", "service_id", provider.ID, "oauth2_session", failure.Metadata())
		return nil, false, failure
	}
	return service, decrypted, nil
}

// refreshSessionTokens exchanges the stored refresh token and encrypts the result.
// The caller holds the session lock and persists the modified session atomically.
// Precondition: session.CanRefresh() is true.
func (s *OAuth2SessionService) refreshSessionTokens(ctx context.Context, session *storage.UserSession, service *model.ThirdpartyOAuth2ProviderEntity) error {
	serviceID := session.ServiceID
	if service.Discovery.ClientMethod == model.ClientBootstrapDCR && service.ID != serviceID {
		return errors.New("DCR token identity does not match the stored session")
	}

	refreshToken, err := s.DecryptRefreshToken(ctx, session)
	if err != nil {
		failure := sessionOperationError(ctx, OperationRefresh, DetailDecryptionFailed, err)
		s.logger.ErrorContext(ctx, "failed to decrypt refresh token", "service_id", serviceID, "oauth2_session", failure.Metadata())
		return failure
	}

	if refreshToken == "" {
		return sessionOperationError(ctx, OperationRefresh, DetailRefreshUnavailable, ErrRefreshNotAvailable)
	}

	newToken, err := s.RefreshAccessToken(ctx, service, refreshToken, session.UpstreamClientID)
	if err != nil {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			return err
		}
		return NewOperationError(sessionFailureMetadata(err), errors.Join(ErrRefreshFailed, err))
	}

	if newToken == nil {
		return sessionOperationError(ctx, OperationRefresh, DetailProviderResponseInvalid, errors.New("upstream provider returned nil token"))
	}

	if err := s.setSessionTokens(ctx, session, newToken, service.Flavor); err != nil {
		s.logger.ErrorContext(ctx, "failed to update session with refreshed tokens", "service_id", serviceID, "oauth2_session", sessionFailureMetadata(err))
		return err
	}

	return nil
}

func (s *OAuth2SessionService) logRefreshSuccess(ctx context.Context, principal id.Principal, sessionID id.SessionID, serviceID id.ServiceID, trigger RefreshTrigger, service *model.ThirdpartyOAuth2ProviderEntity) {
	s.logger.InfoContext(ctx, "oauth2 session refreshed",
		"event", "session.oauth2.token_refreshed",
		"session_id", sessionID.String(),
		"principal", principal,
		"service_id", serviceID.String(),
		"triggered_by", trigger,
		"public_client", service.IsPublicClient(),
		"reason", "token_refresh_succeeded",
		"timestamp", time.Now().Unix())
}

func (s *OAuth2SessionService) logRefreshFailure(ctx context.Context, principal id.Principal, sessionID id.SessionID, serviceID id.ServiceID, trigger RefreshTrigger, client refreshClientInfo, err error) {
	if errors.Is(err, model.ErrCredentialSourceUnavailable) || errors.Is(err, errClientIDInvalidationAudited) {
		return
	}
	attrs := []any{
		"event", "session.oauth2.refresh_failed",
		"session_id", sessionID.String(),
		"principal", principal,
		"service_id", serviceID.String(),
		"triggered_by", trigger,
		"oauth2_session", sessionFailureMetadata(err),
		"timestamp", time.Now().Unix(),
	}
	if client.known {
		attrs = append(attrs, "public_client", client.public)
	}
	level := slog.LevelError
	switch sessionFailureMetadata(err).Detail() {
	case DetailClientIDInvalidated, DetailSessionChanged:
		// A fail-closed denial and a reconnect race are not broker failures.
		level = slog.LevelWarn
	default:
	}
	s.logger.Log(ctx, level, "oauth2 session refresh failed", attrs...)
}

// GetSessionWithValidToken retrieves session metadata plus a valid access token.
// This is useful when the caller needs to build a response that includes session
// metadata (scope, token_type, expires_in, etc) along with the token itself.
//
// Internally uses GetValidAccessToken to ensure token is valid (with auto-refresh).
//
// Usage pattern for RFC 8693 token exchange response:
//
//	session, token, err := s.GetSessionWithValidToken(ctx, principal, serviceID)
//	if err != nil {
//	    // Handle error
//	}
//	// Build response using both:
//	response.AccessToken = token
//	response.Scope = strings.Join(session.Scope, " ")
//	response.ExpiresIn = calculateExpiresIn(session)
//
// Returns:
//   - session: Current session state (may have been updated by refresh)
//   - token: Valid, non-expired access token
//   - error: Same error cases as GetValidAccessToken
//
// Note: The session returned here may have been modified by refresh operation.
// The session's AccessTokenExpiresAt and UpdatedAt fields reflect the latest state.
func (s *OAuth2SessionService) GetSessionWithValidToken(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
) (*storage.UserSession, string, error) {
	// Step 1: Get valid token with session metadata (this handles all refresh logic transparently)
	// GetValidAccessToken now returns both the session and token in a single call,
	// eliminating the need for a separate repository fetch
	session, token, err := s.GetValidAccessToken(ctx, principal, serviceID)
	if err != nil {
		// Return error as-is; no additional wrapping needed
		return nil, "", err
	}

	return session, token, nil
}

// ForceRefreshSession unconditionally refreshes the access token for a user's
// session using the stored refresh token, even if the current access token is
// still valid. Returns the updated session summary.
func (s *OAuth2SessionService) ForceRefreshSession(
	ctx context.Context,
	principal id.Principal,
	serviceID id.ServiceID,
) (summary *storage.UserSessionSummary, resultErr error) {
	callerCtx := ctx
	defer func() {
		if resultErr != nil && callerCtx.Err() != nil {
			resultErr = callerCanceledError(callerCtx, OperationRefresh, resultErr)
		}
	}()
	ctx, cancel := s.refreshOperationContext(ctx)
	defer cancel()
	existing, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, serviceID)
	if ports.IsNotFoundErr(err) || existing == nil && err == nil {
		return nil, sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, errors.Join(ErrSessionNotFound, err))
	}
	if err != nil {
		return nil, sessionOperationError(ctx, OperationRefresh, DetailRepositoryUnavailable, err)
	}
	// The locked check stays authoritative; this one avoids the service read for a session that is
	// already invalidated.
	if existing.ClientIDInvalidated() {
		failure := clientIDInvalidatedError(ctx, OperationRefresh)
		s.logRefreshFailure(ctx, existing.Principal, existing.ID, serviceID, RefreshTriggerOnDemand, refreshClientInfo{}, failure)
		return nil, failure
	}
	initiator := generationOf(existing)
	session, refreshed, service, err := s.refreshLockedSession(ctx, initiator, principal, serviceID, nil, RefreshTriggerOnDemand)
	if err == nil && !refreshed && !initiator.matches(session) {
		err = sessionChangedDuringRefreshError(ctx)
	}
	if err != nil {
		if !errors.Is(err, ErrSessionNotFound) {
			s.logRefreshFailure(ctx, existing.Principal, existing.ID, serviceID, RefreshTriggerOnDemand, clientInfoFromProvider(service), err)
		}
		return nil, err
	}

	agentCount, err := s.grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, serviceID)
	if err != nil {
		s.logger.WarnContext(ctx, "failed to count agents after refresh", "service_id", serviceID, "oauth2_session", NewErrorMetadata(OperationRefresh, DetailRepositoryUnavailable).WithDependency(DependencySessionRepository))
		agentCount = 0
	}
	summary = storage.NewUserSessionSummary(session, service.DisplayName, agentCount)
	summary.ServiceIconSVG = service.IconSVG
	return summary, nil
}

type sharedRefreshContextKey struct{}

func sessionOperationError(ctx context.Context, operation Operation, detail ErrorDetail, cause error) *OperationError {
	if detail == DetailProviderResponseInvalid && (errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)) {
		detail = DetailProviderUnavailable
	}
	if ctx.Err() != nil && ctx.Value(sharedRefreshContextKey{}) != true {
		detail = DetailCallerCanceled
		cause = errors.Join(cause, ctx.Err())
	}
	return NewOperationError(NewErrorMetadata(operation, detail), cause)
}

func refreshResponseError(ctx context.Context, status int, cause error) *OperationError {
	failure := sessionOperationError(ctx, OperationRefresh, DetailProviderResponseInvalid, cause)
	return failure.WithMetadata(failure.Metadata().WithProviderResponse(status, ""))
}

func sessionFailureMetadata(err error) ErrorMetadata {
	var failure *OperationError
	if errors.As(err, &failure) {
		return failure.Metadata()
	}
	return NewErrorMetadata(OperationUnknown, DetailInternalUnclassified)
}

func callerCanceledError(ctx context.Context, fallback Operation, cause error) *OperationError {
	metadata := sessionFailureMetadata(cause)
	if metadata.Operation() == OperationUnknown {
		metadata.operation = fallback
	}
	metadata.detail, metadata.kind = DetailCallerCanceled, KindCanceled
	return NewOperationError(metadata, errors.Join(cause, ctx.Err()))
}

func sessionRepositoryError(ctx context.Context, detail ErrorDetail, err error) *OperationError {
	var failure *OperationError
	if errors.As(err, &failure) {
		return NewOperationError(failure.Metadata(), err)
	}
	if ports.IsNotFoundErr(err) {
		return sessionOperationError(ctx, OperationSessionLookup, DetailSessionMissing, errors.Join(ErrSessionNotFound, err))
	}
	return sessionOperationError(ctx, OperationRefresh, detail, err)
}

func tokenAcquisitionError(ctx context.Context, operation Operation, cause error) *OperationError {
	detail, dependency := DetailRepositoryUnavailable, DependencyProviderRepository
	if ports.IsNotFoundErr(cause) {
		detail = DetailConfiguration
		cause = errors.Join(ErrServiceNotFound, cause)
	}
	if errors.Is(cause, thirdparty.ErrProviderConfiguration) {
		detail = DetailConfiguration
	}
	if errors.Is(cause, thirdparty.ErrSecretDecryption) {
		detail, dependency = DetailDecryptionFailed, DependencyEncryption
	}
	failure := sessionOperationError(ctx, operation, detail, cause)
	if failure.Metadata().Detail() == DetailCallerCanceled {
		return failure
	}
	return failure.WithMetadata(failure.Metadata().WithDependency(dependency))
}

// ServiceSessionSnapshot verifies the principal's session for one service like
// GetValidAccessToken, so an expired access token is refreshed once under the existing
// single-flight and row locking. A provider invalid_grant persists unusability through the
// refresh-rejection marker, and a different client ID read from the service's credential file
// persists a Client-ID Invalidation; both, and a derived invalidation, are definitively unusable.
// Transient failures write nothing. It hands out no token, so it does not wait for the refresh of
// a token inside the lookahead (spec 029 FR-002).
func (s *OAuth2SessionService) ServiceSessionSnapshot(ctx context.Context, principal id.Principal, serviceID id.ServiceID) servicescope.SessionSnapshot {
	session, _, err := s.validAccessToken(ctx, principal, serviceID, false)
	if err != nil {
		return servicescope.SessionSnapshot{Usability: usabilityFromError(err)}
	}
	return servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: slices.Clone(session.Scope)}
}

// CheckServiceUsability reports whether the session can supply effectiveScopes now.
func (s *OAuth2SessionService) CheckServiceUsability(ctx context.Context, principal id.Principal, serviceID id.ServiceID, effectiveScopes []string) servicescope.Usability {
	return s.ServiceSessionSnapshot(ctx, principal, serviceID).For(effectiveScopes)
}

func usabilityFromError(err error) servicescope.Usability {
	var operationErr *OperationError
	if !errors.As(err, &operationErr) {
		return servicescope.UsabilityUnverifiableTransient
	}
	switch operationErr.Metadata().Detail() {
	case DetailSessionMissing:
		return servicescope.UsabilityMissing
	case DetailAccessTokenExpired, DetailRefreshUnavailable, DetailRefreshRejected, DetailClientIDInvalidated:
		return servicescope.UsabilityUnusableDefinitive
	case DetailCredentialSourceUnavailable:
		var sourceErr *model.CredentialSourceError
		if errors.As(err, &sourceErr) && (sourceErr.Reason == model.CredentialSourceReasonIdentityMismatch || sourceErr.Reason == model.CredentialSourceReasonIdentityMissing) {
			return servicescope.UsabilityUnusableDefinitive
		}
	default:
	}
	return servicescope.UsabilityUnverifiableTransient
}

// ServiceSessionDetail is the single-service session view behind a Virtual Service Scope page.
type ServiceSessionDetail struct {
	Service         *model.ThirdpartyOAuth2ProviderEntity
	ScopeURL        string
	Session         *storage.UserSession
	DependentAgents []AgentInfo
}

// GetServiceSessionDetail resolves a current canonical ID or lowercase UUID and returns the
// service, the principal's session (nil when none) and only the principal's dependent agents.
// It never refreshes provider tokens and never changes a grant. Unknown or malformed
// identifiers return ErrServiceNotFound.
func (s *OAuth2SessionService) GetServiceSessionDetail(ctx context.Context, principal id.Principal, identifier string) (*ServiceSessionDetail, error) {
	scope, kind := servicescope.Parse(servicescope.Format(s.config.CallbackBaseURL, id.ServiceID{}, &identifier), s.config.CallbackBaseURL)
	if identifier == "" || kind != servicescope.KindVirtual {
		return nil, ErrServiceNotFound
	}
	var (
		service *model.ThirdpartyOAuth2ProviderEntity
		err     error
	)
	if scope.Form == servicescope.FormUUID {
		serviceID, parseErr := id.ParseServiceID(scope.Identifier)
		if parseErr != nil {
			return nil, ErrServiceNotFound
		}
		service, err = s.providerService.Get(ctx, serviceID)
	} else {
		service, err = s.providerService.GetByCanonicalID(ctx, scope.Identifier)
	}
	if err != nil {
		if ports.IsNotFoundErr(err) {
			return nil, ErrServiceNotFound
		}
		return nil, fmt.Errorf("resolve service: %w", err)
	}
	if service == nil {
		return nil, ErrServiceNotFound
	}

	session, err := s.sessionRepo.FindByPrincipalAndService(ctx, principal, service.ID)
	if err != nil && !ports.IsNotFoundErr(err) {
		return nil, fmt.Errorf("find session: %w", err)
	}
	agentIDs, err := s.grantRepo.ListByPrincipalAndServiceID(ctx, principal, service.ID)
	if err != nil {
		return nil, fmt.Errorf("list dependent agents: %w", err)
	}
	dependentAgents := make([]AgentInfo, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		agent, err := s.agentRepo.Get(ctx, agentID)
		if err != nil {
			if ports.IsNotFoundErr(err) {
				continue
			}
			return nil, fmt.Errorf("get dependent agent: %w", err)
		}
		dependentAgents = append(dependentAgents, AgentInfo{ID: agent.ID, DisplayName: agent.DisplayName})
	}
	return &ServiceSessionDetail{
		Service:         service,
		ScopeURL:        s.ServiceScope(service),
		Session:         session,
		DependentAgents: dependentAgents,
	}, nil
}
