// Package app provides application-layer wiring and orchestration.
package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/telemetryhttp"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/contrib/propagators/b3"
	"go.opentelemetry.io/contrib/propagators/ot"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"
	awsencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/aws"
	encryptionnoop "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/enduser"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/activity"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/consent"
	enduserHandlers "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/enduser"
	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/oauth2_sessions"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/jwks"
	jwtauthadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/jwtauth"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/outboundhttp"
	policyopa "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/policy/opa"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	postgresstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	domainactivity "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/activity"
	agentsservice "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	domainapproval "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/cimdclient"
	consentservice "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent/retention"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/impersonation"
	domjwe "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwe"
	domjwtauth "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwtauth"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	oauth2service "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2"
	domaincimd "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2/cimd"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2/servermode"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2/sessiontoken"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	domstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/trustanchor"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Storage exposes the persistence repositories and transaction manager required to wire App.
// *storage.Adapter implements this interface for production PostgreSQL storage.
type Storage interface {
	ports.StorageTransactionManager
	Close(ctx context.Context) error
	HealthCheck(ctx context.Context) error
	Users() ports.UserRepository
	Agents() ports.AgentRepository
	AgentGrantAgents() ports.AgentGrantAgentReader
	AgentServiceAccountLinks() ports.AgentServiceAccountLinkLoader
	AgentDefinitions() ports.AgentDefinitionSnapshotReader
	AgentGrants() ports.AgentGrantRepository
	ServiceAccountLinks() ports.ServiceAccountLinkRepository
	Services() ports.ThirdpartyOAuth2ProviderRepository
	DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
	ServiceAccounts() ports.ServiceAccountRepository
	ServiceAccountCeilings() ports.ServiceAccountCeilingReader
	ServiceAccountLastTokenRequests() ports.ServiceAccountLastTokenRequestRepository
	ServiceAccountSessions() ports.ServiceAccountSessionRepository
	ServiceAccountSessionSweep() ports.ServiceAccountSessionSweepRepository
	UserGrants() ports.UserGrantRepository
	UserSessions() ports.UserSessionRepository
	UserGrantQueries() ports.UserGrantQueryRepository
	UserSessionQueries() ports.UserSessionQueryRepository
	ServiceSessionReferences() ports.ServiceSessionReferenceCounter
	PermissionSetGrantReferences() ports.PermissionSetGrantReferenceCounter
	CapabilityGrantReferences() ports.CapabilityGrantReferenceCounter
	SessionRefresh() ports.UserSessionRefreshRepository
	SessionExpiry() ports.UserSessionExpiryRepository
	SessionHealth() ports.UserSessionHealthRepository
	ToolApprovals() ports.ToolApprovalRepository
	ToolApprovalQueries() ports.ToolApprovalQueryRepository
	ToolApprovalMetrics() ports.ToolApprovalMetricsRepository
	ApprovalSyncState() ports.ApprovalSyncStateRepository
	PermissionSets() ports.PermissionSetRepository
	CapabilityGroups() ports.CapabilityGroupRepository
	Capabilities() ports.CapabilityRepository
	AgentPermissionSetReferences() ports.AgentPermissionSetReferenceRepository
	CapabilityModelWriteLock() ports.CapabilityModelWriteLock
	BrokerCredentials() ports.ClientCredentialRepository
	SigningKeys() ports.SigningKeyRepository
	SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator
	AuthorizationCodes() ports.AuthorizationCodeRepository
	RefreshTokenSessions() ports.RefreshTokenSessionRepository
	PKCESessions() ports.PKCESessionRepository
	ClientAssertionReplays() ports.ClientAssertionReplayRepository
	DomainEvents() ports.DomainEventAppender
	DomainEventRetention() ports.DomainEventRetention
	DomainEventReferences() ports.DomainEventReferenceReader
	DomainEventOwners() ports.DomainEventOwnerReader
}

var _ Storage = (*storage.Adapter)(nil)

// App represents a fully-wired application with all services and handlers initialized.
// This is returned by Builder.Build() after dependency injection.
type App struct {
	// Configuration
	Config *ports.Config

	// Repositories
	Storage          Storage
	BranchKeyManager ports.BranchKeyManager

	// Domain services
	ConsentService         *consentservice.Service
	ProviderService        *thirdparty.ThirdpartyOAuth2ProviderService
	PermissionSetService   *permissionset.Service
	CapabilityService      *capability.Service
	OAuth2SessionService   *oauth2session.OAuth2SessionService
	OAuth2Service          ports.OAuth2Service
	TokenExchangeService   *tokenexchange.TokenExchangeService
	ApprovalService        *domainapproval.Service
	ApprovalSyncSubscriber *postgresstorage.ApprovalSyncSubscriber
	SessionTokenService    *sessiontoken.Service
	// CIMD compile-time contracts are wired once the outbound key domain is implemented.
	CIMDKeyService       ports.CIMDClientKeyService
	CIMDKeyReadiness     ports.CIMDClientKeyReadiness
	CIMDAssertionSigner  ports.CIMDClientAssertionSigner
	CIMDMetadataProvider ports.CIMDClientMetadataProvider

	// JWT pre-authentication is independent for each server (nil when not configured).
	EnduserJWTAuthenticator      domjwtauth.JWTAuthenticator
	AdminJWTAuthenticator        domjwtauth.JWTAuthenticator
	ApprovalRequestAuthenticator *httpmiddleware.ApprovalRequestAuthenticator

	// Handler groups for routing
	AdminHandlers   *AdminHandlers
	EnduserHandlers *EnduserHandlers

	// Logger
	Logger *slog.Logger

	upstreamTransport *http.Transport
	guardedTransport  *http.Transport

	jwksPublisherHealth ports.JWKSPublisherHealthPort
	keyFileHealth       []ports.JWKSHealthPort

	policyEngines []policyEngineLifecycle

	// Shutdown must be called on graceful shutdown to release background resources
	// (e.g. permission-set eviction and OAuth2 expired-record cleanup).
	Shutdown func(context.Context) error
}

type policyEngineLifecycle struct {
	await func(context.Context) error
	ready func() bool
	close func(context.Context) error
}

func (a *App) addPolicyEngine(engine policyEngineLifecycle) {
	var once sync.Once
	var closeErr error
	closeEngine := engine.close
	engine.close = func(ctx context.Context) error {
		once.Do(func() { closeErr = closeEngine(ctx) })
		return closeErr
	}
	a.policyEngines = append(a.policyEngines, engine)
	a.chainShutdown(engine.close)
}

// AwaitStartup awaits every configured engine concurrently. Each engine owns its startup deadline;
// any failure cancels the other waits and closes all engines before startup fails.
func (a *App) AwaitStartup(ctx context.Context) error {
	if a == nil {
		return nil
	}
	group, waitCtx := errgroup.WithContext(ctx)
	for _, engine := range a.policyEngines {
		group.Go(func() error { return engine.await(waitCtx) })
	}
	if err := group.Wait(); err != nil {
		var closeErr error
		for _, engine := range a.policyEngines {
			closeErr = errors.Join(closeErr, engine.close(context.WithoutCancel(ctx)))
		}
		return errors.Join(err, closeErr)
	}
	return nil
}

// EnduserReady requires an admitted revision from every configured policy engine.
func (a *App) EnduserReady() bool {
	if a != nil {
		for _, engine := range a.policyEngines {
			if !engine.ready() {
				return false
			}
		}
	}
	return true
}

// EnduserHealthComponents returns optional component-level health for the public /health endpoint.
func (a *App) EnduserHealthComponents() map[string]string {
	if a == nil {
		return nil
	}
	components := map[string]string{}
	if a.jwksPublisherHealth != nil {
		components["upstream_jwks"] = string(a.jwksPublisherHealth.HealthState())
	}
	a.addKeyFileHealth(components)
	if len(components) == 0 {
		return nil
	}
	return components
}

// addKeyFileHealth contributes trust_anchor_key_files when a trust anchor uses jwks_file. It is
// degraded while the latest re-read of any key-set file has failed.
func (a *App) addKeyFileHealth(components map[string]string) {
	if len(a.keyFileHealth) == 0 {
		return
	}
	state := ports.ComponentHealthHealthy
	for _, file := range a.keyFileHealth {
		if file.HealthState() == ports.ComponentHealthDegraded {
			state = ports.ComponentHealthDegraded
			break
		}
	}
	components["trust_anchor_key_files"] = string(state)
}

// newImpersonationPolicyFactory builds the shared impersonation OPA engine on demand; NewService
// calls it only when a rule selects OPA.
func (b *Builder) newImpersonationPolicyFactory() ports.PolicySourceFactory {
	return func(cfg ports.OPAEngineConfig, decisions []ports.PolicyDecisionRef,
		admit ports.PolicyAdmission,
	) (ports.PolicySource, error) {
		return policyopa.NewPolicySource(cfg, decisions, admit, policyopa.ImpersonationConsumer, b.logger)
	}
}

// chainShutdown runs stop before the previously registered shutdown.
func (a *App) chainShutdown(stop func(context.Context) error) {
	prev := a.Shutdown
	a.Shutdown = func(ctx context.Context) error {
		stopErr := stop(ctx)
		if prev == nil {
			return stopErr
		}
		return errors.Join(stopErr, prev(ctx))
	}
}

// Builder is a chainable builder for constructing App instances.
// Following the builder pattern for flexible configuration and clear intent.
//
// Example usage:
//
//	app, err := NewBuilder().
//		WithConfig(cfg).
//		WithStorage(storageAdapter).
//		WithLogger(logger).
//		Build()
type Builder struct {
	config                   *ports.Config
	storage                  Storage
	logger                   *slog.Logger
	staticWebResourcesPath   string
	tracerProvider           *sdktrace.TracerProvider   // Optional: custom TracerProvider for testing
	cimdFetcher              ports.CIMDFetcher          // Optional: overrides auto-created CIMD fetcher for testing
	cimdKeySetFetcher        ports.CIMDFetcher          // Optional: overrides auto-created CIMD key-set fetcher for testing
	oauthDiscoveryClient     ports.OAuthDiscoveryClient // Optional: outbound discovery adapter for E2E
	discoveryTokenHTTPClient *http.Client               // Optional: discovery-backed token requests only
	jwksPublisher            ports.JWKSPublisherPort    // Optional: overrides JWKS publisher for testing
}

// NewBuilder creates a new application builder.
func NewBuilder() *Builder {
	return &Builder{
		staticWebResourcesPath: "web/dist",
	}
}

// WithConfig sets the application configuration for the builder.
func (b *Builder) WithConfig(cfg *ports.Config) *Builder {
	b.config = cfg
	return b
}

// WithStorage sets the storage adapter for the builder.
func (b *Builder) WithStorage(storage Storage) *Builder {
	b.storage = storage
	return b
}

// WithLogger sets the logger for the builder.
func (b *Builder) WithLogger(logger *slog.Logger) *Builder {
	b.logger = logger
	return b
}

func (b *Builder) WithStaticWebResourcesPath(path string) *Builder {
	b.staticWebResourcesPath = path
	return b
}

// WithTracerProvider sets a custom TracerProvider for testing.
// When set, this provider is registered as the global provider instead of
// the one created by NewProvider().
func (b *Builder) WithTracerProvider(tp *sdktrace.TracerProvider) *Builder {
	b.tracerProvider = tp
	return b
}

// WithCIMDFetcher injects a custom CIMDFetcher, bypassing the production fetcher
// created from CIMDConfig. Intended for testing — allows injecting an HTTP client
// that trusts test TLS certificates (e.g., from httptest.NewTLSServer).
// Only effective when cimd.enabled is true.
func (b *Builder) WithCIMDFetcher(f ports.CIMDFetcher) *Builder {
	b.cimdFetcher = f
	return b
}

// WithCIMDKeySetFetcher injects a custom CIMD key-set fetcher for testing.
func (b *Builder) WithCIMDKeySetFetcher(f ports.CIMDFetcher) *Builder {
	b.cimdKeySetFetcher = f
	return b
}

// WithOAuthDiscoveryClient injects the outbound client used for protected-resource
// discovery. Production constructs a guarded client when this option is absent.
func (b *Builder) WithOAuthDiscoveryClient(client ports.OAuthDiscoveryClient) *Builder {
	b.oauthDiscoveryClient = client
	return b
}

// WithDiscoveryTokenHTTPClient injects a client reserved for discovery-backed
// code exchange and refresh. Manual services keep the shared upstream client.
func (b *Builder) WithDiscoveryTokenHTTPClient(client *http.Client) *Builder {
	b.discoveryTokenHTTPClient = client
	return b
}

// WithJWKSPublisher injects a pre-built JWKS publisher for the public /oauth2/jwks.json
// endpoint. Intended for testing only. When no other upstream-verification consumer
// (token exchange or multi-agent verification) is active, this bypasses the builder's
// upstream metadata discovery for JWKS publishing.
func (b *Builder) WithJWKSPublisher(p ports.JWKSPublisherPort) *Builder {
	b.jwksPublisher = p
	return b
}

// oauthResolved holds values extracted from a resolved OAuth2ModeConfig for use
// throughout the builder. Populated once via extractOAuthValues, consumed many times.
type oauthResolved struct {
	upstreamIssuerURI         string
	upstreamAuthorizeEndpoint string
	upstreamTokenEndpoint     string
	upstreamTimeout           time.Duration
	jwksMinRefresh            time.Duration
	jwksMaxRefresh            time.Duration
	localIssuerURI            string
	localTokenTTL             time.Duration
	localRefreshTokenTTL      time.Duration
	localClaimsExpression     string
	responseTypes             []string
	grantTypes                []string
	supportedScopes           []string
	multiAgentClient          ports.MultiAgentClientConfig
	cimdConfig                ports.CIMDConfig
	cimdEnabled               bool
}

func extractOAuthValues(cfg ports.OAuth2ModeConfig, publicURL string) oauthResolved {
	// Keep the 30s upstream default even for local mode: the builder always constructs
	// an outbound HTTP client for upstream OAuth2 and JWKS-related calls elsewhere.
	r := oauthResolved{upstreamTimeout: 30 * time.Second, localIssuerURI: publicURL}
	switch c := cfg.(type) {
	case *ports.ProxyOAuth2Config:
		r.upstreamIssuerURI = c.UpstreamIssuerURI
		r.upstreamAuthorizeEndpoint = c.UpstreamAuthorizeEndpoint
		r.upstreamTokenEndpoint = c.UpstreamTokenEndpoint
		r.upstreamTimeout = c.UpstreamTimeout
		r.jwksMinRefresh = c.JWKSMinRefresh()
		r.jwksMaxRefresh = c.JWKSMaxRefresh()
		r.responseTypes = c.SupportedResponseTypes
		r.grantTypes = c.SupportedGrantTypes
		r.supportedScopes = c.SupportedScopes
		r.multiAgentClient = c.MultiAgentClient
	case *ports.LocalOAuth2Config:
		if c.IssuerURI != "" {
			r.localIssuerURI = c.IssuerURI
		}
		r.localTokenTTL = c.TokenTTL
		r.localRefreshTokenTTL = c.RefreshTokenTTL
		r.localClaimsExpression = c.TokenClaimsExpression
		r.responseTypes = c.SupportedResponseTypes
		r.grantTypes = c.SupportedGrantTypes
		r.supportedScopes = c.SupportedScopes
		r.cimdConfig = c.CIMD
		r.cimdEnabled = c.CIMD.Enabled
	case *ports.HybridOAuth2Config:
		r.upstreamIssuerURI = c.Proxy.UpstreamIssuerURI
		r.upstreamAuthorizeEndpoint = c.Proxy.UpstreamAuthorizeEndpoint
		r.upstreamTokenEndpoint = c.Proxy.UpstreamTokenEndpoint
		r.upstreamTimeout = c.Proxy.UpstreamTimeout
		r.jwksMinRefresh = c.Proxy.JWKSMinRefresh()
		r.jwksMaxRefresh = c.Proxy.JWKSMaxRefresh()
		r.responseTypes = c.ResponseTypes()
		r.grantTypes = c.GrantTypes()
		r.supportedScopes = c.Local.SupportedScopes
		r.multiAgentClient = c.Proxy.MultiAgentClient
		if c.Local.IssuerURI != "" {
			r.localIssuerURI = c.Local.IssuerURI
		}
		r.localTokenTTL = c.Local.TokenTTL
		r.localRefreshTokenTTL = c.Local.RefreshTokenTTL
		r.localClaimsExpression = c.Local.TokenClaimsExpression
		r.cimdConfig = c.Local.CIMD
		r.cimdEnabled = c.Local.CIMD.Enabled
	default:
		panic(fmt.Sprintf("BUG: unhandled OAuth2ModeConfig type %T — update extractOAuthValues", cfg))
	}
	return r
}

func modeStrategyFor(mode servermode.Mode) oauth2service.ModeStrategy {
	switch mode {
	case servermode.Proxy:
		return oauth2service.NewProxyModeStrategy()
	case servermode.Local:
		return oauth2service.NewLocalModeStrategy()
	case servermode.Hybrid:
		return oauth2service.NewHybridModeStrategy()
	default:
		panic(fmt.Sprintf("BUG: unhandled servermode.Mode %q — update modeStrategyFor", mode))
	}
}

var newSigningKeyStartupContext = func(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), timeout)
}

// Build constructs the App with all wired dependencies.
// Returns error if required dependencies are missing or initialization fails.
//
// Dependencies are created in this order:
// 1. Validate inputs (Config, Storage, Logger required)
// 2. Create domain services (ConsentService, OAuth2Service, OAuth2SessionService)
// 3. Create handler instances (AdminHandlers, EnduserHandlers)
// 4. Return fully-wired App
func (b *Builder) Build() (_ *App, buildErr error) {
	// Validate required dependencies
	if b.config == nil {
		return nil, fmt.Errorf("configuration is required")
	}
	if b.storage == nil {
		return nil, fmt.Errorf("storage adapter is required")
	}
	if b.logger == nil {
		return nil, fmt.Errorf("logger is required")
	}
	if b.config.DomainEvents.Enabled {
		if b.storage.DomainEvents() == nil {
			return nil, fmt.Errorf("domain event appender is required when the ledger is enabled")
		}
		if b.storage.DomainEventRetention() == nil {
			return nil, fmt.Errorf("domain event retention repository is required when the ledger is enabled")
		}
	}

	oauthCfg, err := b.config.OAuth2AuthServer.Resolve()
	if err != nil {
		return nil, fmt.Errorf("oauth2_authorization_server configuration invalid: %w", err)
	}
	ov := extractOAuthValues(oauthCfg, b.config.Server.EndUser.PublicURL)

	app := &App{
		Config:  b.config,
		Storage: b.storage,
		Logger:  b.logger,
	}
	defer func() {
		if buildErr != nil {
			buildErr = abortBuild(app, buildErr)
		}
	}()

	if err := tokenexchange.ValidateAuthorization(b.config.TokenExchange.Authorization); err != nil {
		return nil, err
	}

	// T029: Initialize telemetry provider
	// Per ADR-011: OTel provider wired at app layer, no port interface needed.
	// When b.tracerProvider is set (test override), register it globally and wrap
	// it in a shutdown function. Otherwise, initialize the full OTel provider from config.
	if b.tracerProvider != nil {
		// Test override: register the provided TracerProvider globally
		otel.SetTracerProvider(b.tracerProvider)
		// Set default propagators for test environment — must match the production
		// default set (tracecontext, ottrace, b3multi, baggage) to ensure span connectivity.
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			ot.OT{},
			b3.New(b3.WithInjectEncoding(b3.B3MultipleHeader)),
			propagation.Baggage{},
		))
		app.Shutdown = func(ctx context.Context) error {
			return b.tracerProvider.Shutdown(ctx)
		}
	} else {
		// Production path: initialize full provider from config.
		// Use a bounded context for initialization to avoid blocking indefinitely if the
		// OTLP endpoint is unreachable at startup. The exporter timeout is a reasonable bound;
		// per-export retries are handled by the OTel SDK independently of this context.
		initCtx, initCancel := context.WithTimeout(context.Background(), b.config.Telemetry.Exporter.Timeout)
		defer initCancel()
		shutdownTelemetry, telErr := telemetry.NewProvider(initCtx, b.config.Telemetry, b.logger)
		if telErr != nil {
			return nil, fmt.Errorf("failed to initialize telemetry: %w", telErr)
		}
		app.Shutdown = shutdownTelemetry
	}

	baseHandler := b.logger.Handler()
	if b.config.Telemetry.Enabled && b.config.Telemetry.Logs.Enabled {
		otelHandler := otelslog.NewHandler(b.config.Telemetry.ServiceName,
			otelslog.WithLoggerProvider(otel.GetLoggerProvider()))
		baseHandler = telemetry.NewMultiHandler(baseHandler, otelHandler)
	}
	if b.config.DomainEvents.Enabled {
		fallback := telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(baseHandler))
		ledger := telemetry.NewLedgerHandler(b.storage.DomainEvents(), fallback, b.config.DomainEvents.WriteTimeout)
		baseHandler = telemetry.NewMultiHandler(baseHandler, ledger)
	}
	b.logger = slog.New(telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(baseHandler)))
	app.Logger = b.logger

	// Phase 1: Initialize encryption adapter (must happen before domain services).
	// Encryption is mandatory — no fallback. Config must specify memory or aws_kms backend.
	// Constitution Principle VII: Configuration-Driven Design.
	if b.config.Encryption.AWSKMS == nil && b.config.Encryption.Memory == nil {
		return nil, fmt.Errorf("encryption configuration required: set encryption.memory.raw_key or encryption.aws_kms in configuration (no fallback)")
	}

	encryptor, branchKeyManager, err := awsencryption.NewEncryptionAdapter(&b.config.Encryption, b.logger)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize encryption adapter: %w", err)
	}

	if b.config.Encryption.AWSKMS != nil {
		b.logger.Info("aws kms encryption adapter initialized",
			"dynamodb_table", b.config.Encryption.AWSKMS.DynamoDBTableName,
			"dynamodb_region", b.config.Encryption.AWSKMS.DynamoDBRegion,
			"branch_key_ttl", b.config.Encryption.AWSKMS.BranchKeyTTL,
			"dynamodb_timeout", b.config.Encryption.AWSKMS.DynamoDBTimeout,
			"branch_key_manager_wired", branchKeyManager != nil)
	} else {
		b.logger.Info("memory encryption adapter initialized")
	}

	if branchKeyManager != nil {
		app.BranchKeyManager = branchKeyManager
	} else {
		app.BranchKeyManager = &encryptionnoop.BranchKeyManager{}
	}

	// Decode and import JWE signing key — required for both OAuth2SessionService and OAuth2Service
	// (CIMD consent flows). Fail fast here before constructing any domain services.
	keyBytes, err := base64.StdEncoding.DecodeString(b.config.ThirdPartyOAuth2.JWESigningKey)
	if err != nil {
		return nil, fmt.Errorf("failed to decode JWE signing key: %w", err)
	}
	jweKey, err := jwk.Import[jwk.Key](keyBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to import JWE signing key: %w", err)
	}
	jweTokenService := domjwe.New(jweKey)
	sessionTokenSvc := sessiontoken.NewService(jweTokenService)
	app.SessionTokenService = sessionTokenSvc

	// Phase 2: Create domain services
	// Constitution Principle VI: domain depends on ports (repository interfaces), not adapters

	// Create PermissionSetService early so it can be wired into ProviderService, ConsentService, and AgentsHandler.
	if b.storage.PermissionSets() != nil {
		app.PermissionSetService = permissionset.NewPermissionSetService(
			b.storage.PermissionSets(),
			b.storage.PermissionSetGrantReferences(),
			b.logger,
		)
		// Stop the background eviction goroutine on graceful shutdown.
		prevShutdown := app.Shutdown
		ps := app.PermissionSetService
		app.Shutdown = func(ctx context.Context) error {
			ps.Close()
			if prevShutdown != nil {
				return prevShutdown(ctx)
			}
			return nil
		}
	}

	// Create ThirdpartyOAuth2ProviderService (handles encryption, decryption, and branch key provisioning).
	// This consolidated domain service replaces the previous ServiceManager + AuthProvider split.
	// encryptor is guaranteed to be initialized from Phase 1.
	if b.storage.Services() != nil {
		if b.storage.DiscoveryStatusWriter() == nil {
			return nil, errors.New("discovery status writer is required for service storage")
		}
		app.ProviderService = thirdparty.NewThirdpartyOAuth2ProviderService(
			b.storage.Services(),
			encryptor,
			app.BranchKeyManager,
			b.storage.PermissionSets(),
			b.config.Security.SkipThirdpartyHTTPSValidation,
			b.logger,
		).WithCIMDPublicURL(b.config.Server.EndUser.PublicURL).
			WithDCRClientName(b.config.ThirdPartyOAuth2.ClientName).
			WithUserSessions(b.storage.ServiceSessionReferences()).
			WithDiscoveryStatusWriter(b.storage.DiscoveryStatusWriter()).
			WithServiceAccounts(b.storage.ServiceAccounts())
	}

	// Runtime readers share the capability cache; coordinated writers validate against storage.
	if app.ProviderService != nil && app.PermissionSetService != nil {
		app.CapabilityService = capability.NewService(
			b.storage.CapabilityGroups(),
			b.storage.Capabilities(),
			b.storage.CapabilityGrantReferences(),
			app.ProviderService,
			b.logger,
		).WithWriteLock(b.storage.CapabilityModelWriteLock())
		app.PermissionSetService.WithCapabilities(b.storage.Capabilities(), b.storage.AgentPermissionSetReferences()).
			WithWriteLock(b.storage.CapabilityModelWriteLock())
	}

	// Construct outbound CIMD key dependencies before the OAuth server-mode split.
	// They are mode-independent because the broker uses them to authenticate to third-party services.
	cimdKeyService := cimdclient.NewKeyService(
		b.storage.SigningKeys(),
		b.storage.SigningKeyBootstrapCoordinator(),
		encryptor,
		app.BranchKeyManager,
		b.logger,
	)
	app.CIMDKeyService = cimdKeyService
	app.CIMDKeyReadiness = cimdKeyService
	app.CIMDAssertionSigner = cimdclient.NewAssertionSigner(cimdKeyService)
	app.CIMDMetadataProvider = cimdclient.NewMetadataService(app.ProviderService, cimdKeyService, cimdKeyService, b.config.Server.EndUser.PublicURL).
		WithClientName(b.config.ThirdPartyOAuth2.ClientName)
	if app.ProviderService != nil {
		app.ProviderService.WithCIMDKeyReadiness(cimdKeyService)
	}

	if app.ProviderService != nil {
		requiresClientKey, err := app.ProviderService.VerifyCIMDServiceIdentities(context.Background())
		if err != nil {
			return nil, fmt.Errorf("validate persisted CIMD service identities: %w", err)
		}
		if requiresClientKey {
			if _, _, err := cimdKeyService.EnsureInitialKey(context.Background()); err != nil {
				return nil, fmt.Errorf("initialize CIMD client-authentication key: %w", err)
			}
			if err := cimdKeyService.RequireUsablePublishedKey(context.Background()); err != nil {
				return nil, fmt.Errorf("verify CIMD client-authentication key publication: %w", err)
			}
		}
	}

	// Create consent service if repositories available.
	// ConsentService depends on ProviderService (not raw repository) so all service access
	// goes through the domain service layer including encryption/decryption.
	if b.storage.Agents() != nil && app.ProviderService != nil && b.storage.UserGrants() != nil {
		if b.storage.UserSessions() == nil {
			return nil, fmt.Errorf("UserSessionRepository must be available: FR-020 enforcement requires session data")
		}
		if app.PermissionSetService == nil {
			return nil, fmt.Errorf("PermissionSetService must be available for ConsentService")
		}
		if b.storage.DomainEventReferences() == nil {
			return nil, fmt.Errorf("DomainEventReferenceReader must be available for ConsentService")
		}
		app.ConsentService = consentservice.NewService(
			b.storage.Agents(),
			app.ProviderService,
			b.storage.UserGrants(),
			b.storage.UserGrantQueries(),
			b.storage.UserSessions(),
			b.storage.UserSessionQueries(),
			b.storage.RefreshTokenSessions(),
			app.PermissionSetService,
			b.logger,
		).WithEventReferenceReader(b.storage.DomainEventReferences()).
			WithCapabilities(app.CapabilityService).
			WithCurrentCapabilities(b.storage.Capabilities()).
			WithWriteLock(b.storage.CapabilityModelWriteLock(), b.storage.PermissionSets())
	}

	var authorizationService *oauth2service.AuthorizationService

	// The external client-assertion trust anchor defaults to the proxy upstream in
	// proxy and hybrid modes. Local mode has no upstream and requires it explicitly.
	clientAssertionIssuerURI := b.config.TokenExchange.ClientAssertion.IssuerURI
	if clientAssertionIssuerURI == "" {
		clientAssertionIssuerURI = ov.upstreamIssuerURI
	}
	switch oauthCfg.(type) {
	case *ports.LocalOAuth2Config, *ports.HybridOAuth2Config:
		if clientAssertionIssuerURI != "" && normalizedIssuerURI(clientAssertionIssuerURI) == normalizedIssuerURI(ov.localIssuerURI) {
			return nil, fmt.Errorf("token_exchange.client_assertion.issuer_uri must be an external identity provider, not the broker's own issuer (%q); broker-minted tokens must never be accepted as privileged-client assertions", ov.localIssuerURI)
		}
	}

	// Resolve every trust anchor's key source before any discovery, key fetch, or file read,
	// so a misconfigured trust anchor causes no I/O (ADR 040).
	trustAnchors, err := b.resolveTrustAnchorSources()
	if err != nil {
		return nil, err
	}
	if err := trustanchor.RequireClientAssertionIssuer(clientAssertionIssuerURI,
		trustAnchors.clientAssertion.source.Kind != trustanchor.SourceImplicit); err != nil {
		return nil, err
	}
	var trustDir *jwks.TrustDirectory
	if trustAnchors.usesFile {
		trustDir, err = jwks.OpenTrustDirectory(b.config.Security.TrustMaterialDir)
		if err != nil {
			return nil, err
		}
		app.chainShutdown(func(context.Context) error { return trustDir.Close() })
	}

	approvalAuthRequested := b.config.TokenExchange.ClaimExtraction.AgentSubjectExpression != "" ||
		b.config.TokenExchange.ClaimExtraction.PrincipalExpression != "" ||
		b.config.TokenExchange.ClaimExtraction.AgentIDExpression != "" ||
		b.config.TokenExchange.Authorization.CEL.Expression != "" ||
		b.config.TokenExchange.Authorization.UsesOPA()
	if approvalAuthRequested && clientAssertionIssuerURI == "" {
		return nil, fmt.Errorf("token exchange / approval authentication is configured (token_exchange.claim_extraction or authorization) but no client-assertion trust anchor is set: set token_exchange.client_assertion.issuer_uri (required in local mode; defaults to oauth2_authorization_server.proxy.upstream_issuer_uri in proxy/hybrid mode)")
	}
	tokenExchangeEnabled := clientAssertionIssuerURI != "" &&
		b.config.TokenExchange.ClaimExtraction.PrincipalExpression != "" &&
		(b.config.TokenExchange.Authorization.CEL.Expression != "" ||
			b.config.TokenExchange.Authorization.UsesOPA())
	approvalAuthEnabled := clientAssertionIssuerURI != "" && approvalAuthRequested

	// Create OAuth2 service — mode-specific config drives all decisions.
	var clientResolver ports.ClientResolver
	var clientAssertionVerifier *oauth2server.ClientAssertionVerifier
	{
		oauth2Config := &oauth2service.OAuth2Config{
			UpstreamAuthorizeEndpoint: ov.upstreamAuthorizeEndpoint,
			UpstreamTokenEndpoint:     ov.upstreamTokenEndpoint,
			PublicURL:                 b.config.Server.EndUser.PublicURL,
			IssuerURI:                 ov.localIssuerURI,
			SupportedResponseTypes:    ov.responseTypes,
			SupportedGrantTypes:       ov.grantTypes,
			SupportedScopes:           ov.supportedScopes,
			MultiAgentClient:          ov.multiAgentClient,
			CIMDEnabled:               ov.cimdEnabled,
			ModeStrategy:              modeStrategyFor(oauthCfg.ServerMode()),
			TokenExchangeEnabled:      tokenExchangeEnabled,
		}

		if ov.cimdEnabled {
			activeFetcher := b.cimdFetcher
			if activeFetcher == nil {
				var concreteFetcher *outboundhttp.Fetcher
				var fetchErr error
				if b.config.Security.SkipCIMDSSRFValidation {
					b.logger.Warn("cimd ssrf validation disabled; dev and test only, never use in production")
					concreteFetcher, fetchErr = outboundhttp.NewFetcherInsecure(
						ov.cimdConfig.FetchTimeout,
						int64(ov.cimdConfig.MaxResponseBytes),
					)
				} else {
					concreteFetcher, fetchErr = outboundhttp.NewFetcher(
						ov.cimdConfig.FetchTimeout,
						int64(ov.cimdConfig.MaxResponseBytes),
						ov.cimdConfig.SSRF.ExtraBlockedCIDRs,
					)
				}
				if fetchErr != nil {
					return nil, fmt.Errorf("failed to create CIMD fetcher: %w", fetchErr)
				}
				if b.config.Telemetry.Enabled && b.config.Telemetry.Traces.Enabled {
					concreteFetcher.WrapTransport(telemetryhttp.NewTransport)
				}
				activeFetcher = concreteFetcher
			}
			cimdCache, cacheErr := domaincimd.NewCIMDCache(ov.cimdConfig.Cache.MinTTL, ov.cimdConfig.Cache.MaxTTL, ov.cimdConfig.Cache.MaxEntries)
			if cacheErr != nil {
				return nil, fmt.Errorf("failed to create CIMD cache: %w", cacheErr)
			}
			cimdSvc := domaincimd.NewService(activeFetcher, cimdCache, ov.cimdConfig.ClientNameBlocklist, b.logger)
			clientResolver = oauth2service.NewAgentClientResolverWithCIMD(b.storage.Agents(), cimdSvc, b.logger)
			keySetFetcher := b.cimdKeySetFetcher
			if keySetFetcher == nil {
				var concreteFetcher *outboundhttp.Fetcher
				var fetchErr error
				acceptedTypes := outboundhttp.WithAcceptedContentTypes("application/json", "application/jwk-set+json")
				if b.config.Security.SkipCIMDSSRFValidation {
					concreteFetcher, fetchErr = outboundhttp.NewFetcherInsecure(
						ov.cimdConfig.ClientAuthentication.KeySetFetchTimeout,
						int64(ov.cimdConfig.ClientAuthentication.KeySetMaxBytes),
						acceptedTypes,
					)
				} else {
					concreteFetcher, fetchErr = outboundhttp.NewFetcher(
						ov.cimdConfig.ClientAuthentication.KeySetFetchTimeout,
						int64(ov.cimdConfig.ClientAuthentication.KeySetMaxBytes),
						ov.cimdConfig.SSRF.ExtraBlockedCIDRs,
						acceptedTypes,
					)
				}
				if fetchErr != nil {
					return nil, fmt.Errorf("failed to create CIMD key-set fetcher: %w", fetchErr)
				}
				if b.config.Telemetry.Enabled && b.config.Telemetry.Traces.Enabled {
					concreteFetcher.WrapTransport(telemetryhttp.NewTransport)
				}
				keySetFetcher = concreteFetcher
			}
			keySetService := domaincimd.NewClientKeySetService(keySetFetcher, ov.cimdConfig.ClientAuthentication, nil, b.logger)
			clientAssertionVerifier = oauth2server.NewClientAssertionVerifier(
				keySetService,
				b.storage.ClientAssertionReplays(),
				[]string{ov.localIssuerURI, ov.localIssuerURI + "/oauth2/token"},
				nil,
				b.logger,
			)
			b.logger.Info("cimd client resolution enabled",
				"fetch_timeout", ov.cimdConfig.FetchTimeout,
				"max_response_bytes", ov.cimdConfig.MaxResponseBytes,
			)
		} else {
			clientResolver = oauth2service.NewAgentClientResolver(b.storage.Agents(), b.logger)
		}

		authorizationService = oauth2service.NewAuthorizationService(
			b.storage.UserGrantQueries(),
			b.storage.UserSessions(),
			clientResolver,
			oauth2Config,
			b.logger,
			sessionTokenSvc,
		).WithCapabilities(app.CapabilityService, app.PermissionSetService)
		app.OAuth2Service = authorizationService
	}

	// OAuth2SessionService is always created because JWESigningKey is mandatory.
	// Unlike ConsentService and OAuth2Service (which are conditionally created based on
	// storage availability and config), OAuth2SessionService requires the JWESigningKey
	// which is marked as REQUIRED in config validation (internal/config/validator.go).
	// The application will fail to start if JWESigningKey is not provided, so we can
	// safely create OAuth2SessionService unconditionally here.
	//
	// Note: OAuth2SessionService requires a providerService for decrypting client secrets.
	// If services repository is not available, providerService will be nil and OAuth2SessionService
	// will fail to fetch services. This is acceptable since the application is non-functional
	// without the services repository anyway.

	// Build service configuration from application config
	// Constitution Principle VII: Configuration-Driven Design
	cfg := oauth2session.NewConfigFromPorts(b.config.ThirdPartyOAuth2, b.config.TokenRefresh, b.config.Server.EndUser.PublicURL)
	readTimeout := b.config.Storage.Timeouts.Read
	if readTimeout <= 0 {
		readTimeout = 5 * time.Second
	}
	writeTimeout := b.config.Storage.Timeouts.Write
	if writeTimeout <= 0 {
		writeTimeout = 10 * time.Second
	}
	cfg.RefreshStorageTimeout = 2*readTimeout + 2*writeTimeout

	transport := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // http.DefaultTransport is an *http.Transport, and this program does not replace it
	transport.MaxIdleConnsPerHost = 100
	app.upstreamTransport = transport
	upstreamClient := &http.Client{Transport: transport, Timeout: ov.upstreamTimeout}

	// Propagate traces without recording provider URLs, headers, bodies or error strings.
	if b.config.Telemetry.Enabled && b.config.Telemetry.Traces.Enabled {
		upstreamClient.Transport = telemetryhttp.NewTransport(transport)
	}

	// Protected-resource discovery and its token requests share one separate,
	// proxy-free transport. The shared upstream client above remains unchanged.
	discoveryClient := b.oauthDiscoveryClient
	discoveryTokenClient := b.discoveryTokenHTTPClient
	var guardedTransport *http.Transport
	if discoveryClient == nil || discoveryTokenClient == nil {
		var err error
		guardedTransport, err = outboundhttp.NewGuardedTransport(ov.cimdConfig.SSRF.ExtraBlockedCIDRs)
		if err != nil {
			return nil, fmt.Errorf("create guarded discovery transport: %w", err)
		}
		var guardedRoundTripper http.RoundTripper = guardedTransport
		if b.config.Telemetry.Enabled && b.config.Telemetry.Traces.Enabled {
			guardedRoundTripper = telemetryhttp.NewTransport(guardedTransport)
		}
		noRedirects := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		if discoveryClient == nil {
			discoveryClient = outboundhttp.NewDiscoveryClientWithClient(&http.Client{
				Transport: guardedRoundTripper, CheckRedirect: noRedirects,
			})
		}
		if discoveryTokenClient == nil {
			discoveryTokenClient = &http.Client{
				Transport: guardedRoundTripper, Timeout: ov.upstreamTimeout, CheckRedirect: noRedirects,
			}
		}
	}
	app.guardedTransport = guardedTransport
	if app.ProviderService != nil {
		app.ProviderService.WithOAuthDiscoveryClient(discoveryClient)
	}

	app.OAuth2SessionService = oauth2session.NewOAuth2SessionService(
		app.ProviderService,
		b.storage.UserSessions(),
		b.storage.UserSessionQueries(),
		b.storage.SessionRefresh(),
		b.storage.UserGrantQueries(),
		b.storage.Agents(),
		encryptor,
		upstreamClient,
		jweTokenService,
		cfg,
		b.logger,
	).WithCIMDAssertionSigner(app.CIMDAssertionSigner).
		WithDiscoveryTokenHTTPClient(discoveryTokenClient).
		WithCredentialFileReader(credentialfile.New())

	// Virtual Service Scopes (ADR 20261106-141214-virtual-service-scopes) share one resolver and evaluator across authorization,
	// local issuance, impersonation and consent.
	var serviceScopes *servicescope.Resolver
	var serviceScopeEvaluator *servicescope.Evaluator
	if app.ProviderService != nil && app.PermissionSetService != nil && app.CapabilityService != nil {
		serviceScopes = servicescope.NewResolver(app.ProviderService, app.PermissionSetService, app.CapabilityService, b.config.Server.EndUser.PublicURL)
		serviceScopeEvaluator = servicescope.NewEvaluator(app.PermissionSetService, app.CapabilityService, app.OAuth2SessionService)
		if authorizationService != nil {
			authorizationService.WithRequestedServices(serviceScopes, serviceScopeEvaluator)
		}
		if app.ConsentService != nil {
			app.ConsentService.WithRequestedServices(serviceScopes, serviceScopeEvaluator)
		}
	}

	// Create agent domain service (used by admin handlers and CEL resolver)
	agentService := agentsservice.NewService(
		b.storage.Agents(),
		app.ProviderService,
		b.logger,
		ov.multiAgentClient.Enabled,
		b.storage.PermissionSets(),
	).WithCapabilities(b.storage.Capabilities()).
		WithServiceAccounts(b.storage.ServiceAccounts()).
		WithServiceAccountLinks(b.storage.AgentServiceAccountLinks()).
		WithWriteLock(b.storage.CapabilityModelWriteLock())

	// Shared upstream JWKS adapter is required when token exchange, approval authentication,
	// multi-agent verification, or proxy/hybrid JWKS publishing needs upstream keys.
	var sharedUpstreamJWKS *jwks.Adapter
	if ov.upstreamIssuerURI != "" && (b.jwksPublisher == nil || tokenExchangeEnabled || approvalAuthEnabled || ov.multiAgentClient.Enabled) {
		discoveryCtx, discoveryCancel := context.WithTimeout(context.Background(), ov.upstreamTimeout)
		discovered, err := domstorage.DiscoverOAuth2Endpoints(
			discoveryCtx,
			ov.upstreamIssuerURI,
			nil,
			b.config.Security.SkipThirdpartyHTTPSValidation,
		)
		discoveryCancel()
		if err != nil {
			return nil, fmt.Errorf("failed to discover OAuth2 server metadata: %w", err)
		}
		if discovered.JWKsURI == "" {
			return nil, fmt.Errorf("OAuth2 server metadata did not include a jwks_uri")
		}

		sharedUpstreamJWKS, err = jwks.NewJWKSAdapter(
			discovered.JWKsURI,
			upstreamClient,
			ov.jwksMinRefresh,
			ov.jwksMaxRefresh,
			b.logger,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create upstream JWKS adapter: %w", err)
		}

		// Chain shutdown once — callers that receive the shared adapter must not re-chain.
		prevShutdown := app.Shutdown
		shared := sharedUpstreamJWKS
		app.Shutdown = func(ctx context.Context) error {
			var prevErr error
			if prevShutdown != nil {
				prevErr = prevShutdown(ctx)
			}
			return errors.Join(shared.Shutdown(ctx), prevErr)
		}
	}

	var clientAssertionJWKS tokenexchange.JWKSProvider
	clientAssertionConfig := b.config.TokenExchange.ClientAssertion
	clientAssertionConfigUnset := clientAssertionConfig.IssuerURI == "" &&
		clientAssertionConfig.JWKSURI == "" &&
		clientAssertionConfig.JWKS == "" &&
		clientAssertionConfig.JWKSFile == "" &&
		clientAssertionConfig.JWKSMinRefresh == 0 &&
		clientAssertionConfig.JWKSMaxRefresh == 0
	switch {
	case clientAssertionIssuerURI == "":
		// Token exchange and approval authentication are disabled.
	case trustAnchors.clientAssertion.local():
		// A local key set skips discovery. In proxy and hybrid modes without issuer_uri, the
		// upstream issuer stays the expected issuer while only the local keys verify assertions.
		adapter, err := b.localKeySetAdapter(app, trustDir, trustAnchors.clientAssertion)
		if err != nil {
			return nil, err
		}
		clientAssertionJWKS = adapter
	case clientAssertionConfigUnset:
		if sharedUpstreamJWKS != nil {
			clientAssertionJWKS = sharedUpstreamJWKS
		}
	default:
		clientAssertionJWKSURI := clientAssertionConfig.JWKSURI
		if clientAssertionJWKSURI == "" {
			discoveryCtx, discoveryCancel := context.WithTimeout(context.Background(), ov.upstreamTimeout)
			discovered, err := domstorage.DiscoverOAuth2Endpoints(
				discoveryCtx,
				clientAssertionIssuerURI,
				nil,
				b.config.Security.SkipThirdpartyHTTPSValidation,
			)
			discoveryCancel()
			if err != nil {
				return nil, fmt.Errorf("failed to discover token_exchange client-assertion issuer metadata: %w", err)
			}
			if discovered.JWKsURI == "" {
				return nil, fmt.Errorf("token_exchange client-assertion issuer metadata did not include a jwks_uri")
			}
			clientAssertionJWKSURI = discovered.JWKsURI
		}
		clientAssertionJWKSMinRefresh := clientAssertionConfig.JWKSMinRefresh
		if clientAssertionJWKSMinRefresh == 0 {
			clientAssertionJWKSMinRefresh = 15 * time.Minute
		}
		clientAssertionJWKSMaxRefresh := clientAssertionConfig.JWKSMaxRefresh
		if clientAssertionJWKSMaxRefresh == 0 || clientAssertionJWKSMaxRefresh < clientAssertionJWKSMinRefresh {
			if clientAssertionJWKSMinRefresh > time.Hour {
				clientAssertionJWKSMaxRefresh = clientAssertionJWKSMinRefresh
			} else {
				clientAssertionJWKSMaxRefresh = time.Hour
			}
		}
		adapter, err := jwks.NewJWKSAdapter(
			clientAssertionJWKSURI,
			upstreamClient,
			clientAssertionJWKSMinRefresh,
			clientAssertionJWKSMaxRefresh,
			b.logger,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create client-assertion JWKS adapter: %w", err)
		}
		prevShutdown := app.Shutdown
		app.Shutdown = func(ctx context.Context) error {
			var prevErr error
			if prevShutdown != nil {
				prevErr = prevShutdown(ctx)
			}
			return errors.Join(adapter.Shutdown(ctx), prevErr)
		}
		clientAssertionJWKS = adapter
	}

	for _, server := range [...]struct {
		name          string
		config        *ports.JWTConfig
		authenticator *domjwtauth.JWTAuthenticator
	}{
		{"enduser", b.config.Server.EndUser.Authentication.JWT, &app.EnduserJWTAuthenticator},
		{"admin", b.config.Server.Admin.Authentication.JWT, &app.AdminJWTAuthenticator},
	} {
		jwtCfg := server.config
		if jwtCfg == nil {
			continue
		}
		celEval, err := domjwtauth.NewCELEvaluator(domjwtauth.CELEvaluatorConfig{
			PrincipalExpression:   jwtCfg.ClaimExtraction.PrincipalExpression,
			DisplayNameExpression: jwtCfg.ClaimExtraction.DisplayNameExpression,
			EmailExpression:       jwtCfg.ClaimExtraction.EmailExpression,
			PictureURLExpression:  jwtCfg.ClaimExtraction.PictureURLExpression,
		}, b.logger)
		if err != nil {
			return nil, fmt.Errorf("server.%s.authentication.jwt: failed to create CEL evaluator: %w", server.name, err)
		}

		var keySet ports.JWKSPort
		if source := trustAnchors.jwt[server.name]; source.local() {
			keySet, err = b.localKeySetAdapter(app, trustDir, source)
			if err != nil {
				return nil, err
			}
		}

		jwtAuthenticator, err := jwtauthadapter.NewJWXAuthenticator(jwtauthadapter.JWXAuthenticatorConfig{
			JWTConfig:    jwtCfg,
			CELEvaluator: celEval,
			HTTPClient:   &http.Client{Timeout: 10 * time.Second},
			Logger:       b.logger,
			KeySet:       keySet,
		})
		if err != nil {
			return nil, fmt.Errorf("server.%s.authentication.jwt: failed to create JWT authenticator: %w", server.name, err)
		}

		*server.authenticator = jwtAuthenticator
		prevShutdown := app.Shutdown
		app.Shutdown = func(ctx context.Context) error {
			var prevErr error
			if prevShutdown != nil {
				prevErr = prevShutdown(ctx)
			}
			return errors.Join(jwtAuthenticator.Shutdown(ctx), prevErr)
		}
		b.logger.Info("jwt pre-authentication enabled",
			"server", server.name,
			"header_name", jwtCfg.HeaderName,
			"verification", jwtCfg.Verification,
			"has_audience", jwtCfg.ExpectedAudience != "",
			"has_issuer", jwtCfg.ExpectedIssuer != "",
		)
	}

	// Phase 3: Create handler instances

	// Approval service
	approvalRateLimiter := domainapproval.NewApprovalRateLimiter(
		b.config.Approvals.RateLimit.MaxPendingPerPair,
		b.config.Approvals.RateLimit.MaxRequestsPerMinute,
	)
	approvalBroadcaster := domainapproval.NewApprovalSyncBroadcaster(b.config.Approvals.SyncCoalesceWindow)
	app.ApprovalService = domainapproval.NewService(
		b.storage.ToolApprovals(),
		b.storage.ToolApprovalQueries(),
		b.storage.ToolApprovalMetrics(),
		b.storage.ApprovalSyncState(),
		b.storage.Agents(),
		approvalRateLimiter,
		approvalBroadcaster,
		b.config.Approvals.PendingTTL,
		b.config.Server.EndUser.PublicURL,
		b.logger,
	)

	// Wire PostgreSQL approval sync subscriber (cross-instance long-poll wake-up)
	app.ApprovalSyncSubscriber = postgresstorage.NewApprovalSyncSubscriber(
		b.config.Storage.Postgres.ConnectionURL,
		approvalBroadcaster,
		b.logger,
	)
	// Assert PermissionSetService is available — FR-006 and FR-019 require it.
	// PostgreSQL storage always wires PermissionSets(), so nil means a wiring bug.
	if app.PermissionSetService == nil {
		return nil, fmt.Errorf("permission set service is required: ensure storage.PermissionSets() is wired")
	}

	// Admin handlers
	agentGrantService := consentservice.NewAgentGrantService(b.storage.AgentGrants(), b.storage.AgentGrantAgents(), b.logger).
		WithDefinitions(b.storage.PermissionSets(), b.storage.Capabilities(), b.storage.ServiceAccountCeilings(), b.storage.CapabilityModelWriteLock()).
		WithClock(time.Now)
	app.AdminHandlers = &AdminHandlers{
		AgentSelfGrant:     admin.NewAgentSelfGrantHandler(agentGrantService, b.logger).WithReferences(app.PermissionSetService, app.CapabilityService),
		Agents:             admin.NewAgentsHandler(agentService, app.ProviderService, app.PermissionSetService, b.logger).WithCapabilities(app.CapabilityService),
		Services:           admin.NewServicesHandler(app.ProviderService, b.config, b.logger),
		ProtectedResources: admin.NewProtectedResourcesHandler(app.ProviderService, b.logger),
		ServiceAccounts: admin.NewServiceAccountsHandler(
			thirdparty.NewServiceAccountService(b.storage.ServiceAccounts(), encryptor, b.storage.Services(), b.storage.ServiceAccountLinks(), time.Now, b.logger).
				WithInsecureTokenEndpoints(b.config.Security.SkipThirdpartyHTTPSValidation),
			app.ProviderService, b.logger),
		PermissionSets:   admin.NewPermissionSetsHandler(app.PermissionSetService, app.ProviderService, b.logger).WithCapabilities(app.CapabilityService).WithServices(app.ProviderService),
		CapabilityGroups: admin.NewCapabilityGroupsHandler(app.CapabilityService, app.ProviderService, b.logger),
		CIMDClientKeys:   admin.NewCIMDClientKeysHandler(app.CIMDKeyService, b.logger),
	}
	app.AdminHandlers.SessionSweep = admin.NewSessionSweepHandler(
		oauth2session.NewSessionSweepService(b.storage.SessionExpiry(), app.OAuth2SessionService, b.logger).
			WithServiceAccountSessions(b.storage.ServiceAccountSessionSweep(), b.storage.AgentGrants(),
				b.storage.AgentServiceAccountLinks(), time.Now), b.logger)

	agentDetailHandler := consent.NewAgentDetailHandler(app.ConsentService, b.logger, app.SessionTokenService)

	// T040: Build OAuth2TokenHandler — fail-fast if multi-agent verifier construction fails.
	// Config validation makes this error unreachable in practice, but structural fail-closed
	// guarantees (SR-001) are not conditional on upstream validation alone.
	var multiAgentVerifier ports.MultiAgentVerifier
	if ov.multiAgentClient.Enabled {
		verifier, err := oauth2service.NewMultiAgentTokenVerifier(
			ov.multiAgentClient.AgentIDClaimName,
			sharedUpstreamJWKS,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create multi-agent token verifier: %w", err)
		}
		multiAgentVerifier = verifier
	}
	var grantHandler enduser.TokenGrantStrategy
	var proceedHandler enduser.AuthorizationProceedStrategy
	var jwksHandler *enduserHandlers.JWKSHandler
	var jwksPublisherHealth ports.JWKSPublisherHealthPort
	var jwksPublisher ports.JWKSPublisherPort

	signingKeyRepo := b.storage.SigningKeys()
	signingKeyBootstrapCoordinator := b.storage.SigningKeyBootstrapCoordinator()
	if signingKeyBootstrapCoordinator == nil {
		return nil, fmt.Errorf("signing key bootstrap coordinator is required")
	}

	localIssuerURI := ov.localIssuerURI

	// buildLocalProvider constructs the local token issuance infrastructure.
	// Used in both "local" and "hybrid" modes.
	buildLocalProvider := func(signingKeyService *oauth2server.SigningKeyService, secretHasher *oauth2server.Argon2Hasher, tokenTTL time.Duration, claimsExpr string, bootstrapTimeout time.Duration) (*oauth2server.Provider, error) {
		provider, err := oauth2server.NewProvider(
			b.storage.AuthorizationCodes(),
			b.storage.RefreshTokenSessions(),
			b.storage.PKCESessions(),
			b.storage.BrokerCredentials(),
			clientResolver,
			secretHasher,
			signingKeyService,
			localIssuerURI,
			tokenTTL,
			ov.localRefreshTokenTTL,
			claimsExpr,
			app.ConsentService,
			clientAssertionVerifier,
			b.logger,
			b.storage,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create OAuth2 server provider: %w", err)
		}
		if serviceScopes != nil {
			provider.WithServiceScopes(serviceScopes, serviceScopeEvaluator)
		}

		startupCtx, cancel := newSigningKeyStartupContext(bootstrapTimeout)
		defer cancel()
		if key, created, err := signingKeyService.EnsureInitialKey(startupCtx, "ES256"); err != nil {
			return nil, fmt.Errorf("failed to ensure initial signing key: %w", err)
		} else if created {
			b.logger.Info("auto-generated initial signing key", "kid", key.KID, "algorithm", key.Algorithm)
		}

		readinessCtx, readinessCancel := newSigningKeyStartupContext(bootstrapTimeout)
		defer readinessCancel()
		if _, err := signingKeyService.GetCurrent(readinessCtx); err != nil {
			var storageErr *domstorage.StorageError
			if errors.As(err, &storageErr) && storageErr.Kind == domstorage.ErrorKindNotFound {
				// Keep startup non-fatal here so the broker can continue serving JWKS while a
				// grace-period key warms downstream caches before it starts signing tokens.
				b.logger.Warn("no currently-active signing key available — local token issuance is unavailable until a key activates or is promoted",
					"hint", "wait for activates_at or PUT /api/oauth2-server/signing-keys/{kid}/current")
				return provider, nil
			}
			return nil, fmt.Errorf("failed to check current signing key: %w", err)
		}
		return provider, nil
	}

	// wireLocalAdminHandlers constructs the local-mode admin services and handlers.
	// Used in both "local" and "hybrid" modes.
	wireLocalAdminHandlers := func(secretHasher *oauth2server.Argon2Hasher) *oauth2server.SigningKeyService {
		signingKeyService := oauth2server.NewSigningKeyService(signingKeyRepo, signingKeyBootstrapCoordinator, encryptor, app.BranchKeyManager, b.logger)
		clientAuthService := oauth2server.NewClientAuthService(b.storage.BrokerCredentials(), clientResolver, secretHasher, b.logger)
		credentialService := oauth2server.NewCredentialService(b.storage.Agents(), b.storage.BrokerCredentials(), b.storage.RefreshTokenSessions(), clientAuthService, b.logger)
		app.AdminHandlers.ClientCredentials = admin.NewClientCredentialsHandler(credentialService, agentService, b.logger)
		app.AdminHandlers.SigningKeys = admin.NewSigningKeysHandler(signingKeyService, b.logger)
		return signingKeyService
	}

	// buildProxyStrategies constructs the proxy path strategies.
	// Used in both "proxy" and "hybrid" modes.
	buildProxyStrategies := func(upstreamTokenEndpoint string) (enduser.TokenGrantStrategy, enduser.AuthorizationProceedStrategy) {
		transport := enduser.NewOAuth2TokenProxy(upstreamTokenEndpoint, upstreamClient)
		outcomes := oauth2service.NewTokenOutcomeService(transport, multiAgentVerifier, b.logger).
			WithServiceScopeStripping(b.config.Server.EndUser.PublicURL).
			WithServiceScopeValidation(b.storage.Agents(), serviceScopes)
		grant := enduser.NewProxyTokenGrantStrategy(upstreamTokenEndpoint, outcomes, b.logger)
		proceed := enduser.NewProxyProceedStrategy()
		return grant, proceed
	}

	// impersonationIssuer is the local token issuer used to mint impersonated broker tokens.
	// It is set only in local mode; impersonation is rejected outside local mode at config time.
	var impersonationIssuer ports.ImpersonationTokenIssuer

	switch cfg := oauthCfg.(type) {
	case *ports.LocalOAuth2Config:
		// One hasher for token requests and credential generation, so they share the limit.
		secretHasher := oauth2server.NewArgon2Hasher(cfg.ClientSecretHashing.MaxConcurrent)
		signingKeyService := wireLocalAdminHandlers(secretHasher)
		provider, err := buildLocalProvider(signingKeyService, secretHasher, cfg.TokenTTL, cfg.TokenClaimsExpression, cfg.SigningKeys.BootstrapTimeout)
		if err != nil {
			return nil, err
		}
		impersonationIssuer = provider
		grantHandler = enduser.NewLocalGrantStrategy(newLocalMintingStrategy(provider), b.logger)
		proceedHandler = enduser.NewLocalProceedStrategy(newLocalCodeIssuer(provider), b.logger)
		b.logger.Info("oauth2 server mode local: local token minting enabled",
			"issuer_uri", localIssuerURI,
			"token_ttl", cfg.TokenTTL,
		)
		publisher := ports.JWKSPublisherPort(oauth2service.NewLocalJWKSPublisher(signingKeyService, b.logger))
		if b.jwksPublisher != nil {
			publisher = b.jwksPublisher
		}
		jwksPublisher = publisher
		jwksHandler = enduserHandlers.NewJWKSHandler(publisher, b.logger)
	case *ports.HybridOAuth2Config:
		secretHasher := oauth2server.NewArgon2Hasher(cfg.Local.ClientSecretHashing.MaxConcurrent)
		signingKeyService := wireLocalAdminHandlers(secretHasher)
		provider, err := buildLocalProvider(signingKeyService, secretHasher, cfg.Local.TokenTTL, cfg.Local.TokenClaimsExpression, cfg.Local.SigningKeys.BootstrapTimeout)
		if err != nil {
			return nil, err
		}
		proxyGrant, proxyProceed := buildProxyStrategies(cfg.Proxy.UpstreamTokenEndpoint)
		localGrant := enduser.NewLocalGrantStrategy(newLocalMintingStrategy(provider), b.logger)
		localProceed := enduser.NewLocalProceedStrategy(newLocalCodeIssuer(provider), b.logger)

		grantHandler = enduser.NewHybridTokenGrantStrategy(proxyGrant, localGrant, b.logger)
		proceedHandler = enduser.NewHybridProceedStrategy(proxyProceed, localProceed, b.logger)
		b.logger.Info("oauth2 server mode hybrid: proxy and local token minting enabled",
			"issuer_uri", localIssuerURI,
			"token_ttl", cfg.Local.TokenTTL,
		)
		var hybridPublisher ports.JWKSPublisherPort
		if b.jwksPublisher != nil {
			hybridPublisher = b.jwksPublisher
		} else {
			if sharedUpstreamJWKS == nil {
				return nil, fmt.Errorf("upstream JWKS adapter not initialized")
			}
			svc := oauth2service.NewHybridJWKSPublisher(signingKeyService, sharedUpstreamJWKS, b.logger)
			// T046: Check for kid conflicts at startup; log error but allow startup to continue.
			kidCtx, kidCancel := context.WithTimeout(context.Background(), ov.upstreamTimeout)
			_, kidErr := svc.PublishJWKS(kidCtx)
			kidCancel()
			if errors.Is(kidErr, ports.ErrKidConflict) {
				b.logger.Error("startup kid conflict in hybrid jwks aggregation; /oauth2/jwks.json returns 500 until resolved", "error", kidErr)
			} else if kidErr != nil {
				b.logger.Warn("startup upstream jwks probe failed; /oauth2/jwks.json returns 503 until upstream recovers", "error", kidErr)
			}
			hybridPublisher = svc
		}
		if healthPublisher, ok := hybridPublisher.(ports.JWKSPublisherHealthPort); ok {
			jwksPublisherHealth = healthPublisher
		}
		jwksPublisher = hybridPublisher
		jwksHandler = enduserHandlers.NewJWKSHandler(hybridPublisher, b.logger)
	case *ports.ProxyOAuth2Config:
		grantHandler, proceedHandler = buildProxyStrategies(cfg.UpstreamTokenEndpoint)
		var proxyPublisher ports.JWKSPublisherPort
		if b.jwksPublisher != nil {
			proxyPublisher = b.jwksPublisher
		} else {
			if sharedUpstreamJWKS == nil {
				return nil, fmt.Errorf("upstream JWKS adapter not initialized")
			}
			proxyPublisher = oauth2service.NewProxyJWKSPublisher(sharedUpstreamJWKS, b.logger)
		}
		if healthPublisher, ok := proxyPublisher.(ports.JWKSPublisherHealthPort); ok {
			jwksPublisherHealth = healthPublisher
		}
		jwksPublisher = proxyPublisher
		jwksHandler = enduserHandlers.NewJWKSHandler(proxyPublisher, b.logger)
	default:
		panic(fmt.Sprintf("BUG: unhandled OAuth2ModeConfig type %T — update strategy switch", oauthCfg))
	}

	// Build the impersonation service (local mode only). Config validation already rejected
	// impersonation outside local mode and validated the static rule shape (CR-001..CR-008).
	var impersonationService enduser.ImpersonationService
	if impCfg := b.config.OAuth2AuthServer.Impersonation; impCfg != nil {
		if impersonationIssuer == nil {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation requires local mode with a local token issuer")
		}
		if app.ConsentService == nil {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation requires user delegation verification, but ConsentService is unavailable")
		}
		consentBaseURL := strings.TrimRight(b.config.Server.EndUser.PublicURL, "/")
		if consentBaseURL == "" {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation requires server.enduser.public_url for consent error_uri")
		}
		// CR-004: the broker's own issuer must never sign the client_assertion role.
		normalizedLocalIssuer := normalizedIssuerURI(ov.localIssuerURI)
		for i, rule := range impCfg.Rules {
			for j, issuer := range rule.TrustedIssuers {
				for _, role := range issuer.SignsRoles {
					if ports.CredentialRole(role) == ports.CredentialRoleClientAssertion &&
						normalizedIssuerURI(issuer.IssuerURI) == normalizedLocalIssuer {
						return nil, fmt.Errorf("oauth2_authorization_server.impersonation.rules[%d].trusted_issuers[%d].issuer_uri must be an external identity provider, not the broker's own issuer (%q); broker-minted tokens must never be accepted as privileged-client assertions", i, j, ov.localIssuerURI)
					}
				}
			}
		}

		localProviders := map[impersonationSourceKey]tokenexchange.JWKSProvider{}
		for i, rule := range impCfg.Rules {
			for j, issuer := range rule.TrustedIssuers {
				source := trustAnchors.impersonation[impersonationIssuerPath(i, j)]
				key := impersonationSourceKeyOf(issuer)
				if _, shared := localProviders[key]; shared || !source.local() {
					continue
				}
				adapter, err := b.localKeySetAdapter(app, trustDir, source)
				if err != nil {
					return nil, err
				}
				localProviders[key] = adapter
			}
		}

		svc, err := impersonation.NewService(impCfg, b.newImpersonationJWKSFactory(upstreamClient, localProviders), b.storage.Agents(), impersonationIssuer, 0, b.logger, newImpersonationConsentChecker(app.ConsentService), consentBaseURL, b.newImpersonationPolicyFactory(), b.config.Server.EndUser.PublicURL)
		if err != nil {
			return nil, fmt.Errorf("failed to build impersonation service: %w", err)
		}
		if serviceScopes != nil {
			svc.WithServiceScopes(serviceScopes, serviceScopeEvaluator)
		}
		app.addPolicyEngine(policyEngineLifecycle{
			await: svc.AwaitPolicyEngine,
			ready: svc.PolicyEngineReady,
			close: svc.Close,
		})
		impersonationService = svc
		b.logger.Info("oauth2 impersonation enabled", "audience_prefix", impCfg.AudiencePrefix, "rules", len(impCfg.Rules))
	}

	app.ApprovalRequestAuthenticator = httpmiddleware.NewApprovalRequestAuthenticatorWithAuthorizer(nil)

	var approvalJWTValidator *tokenexchange.JWTValidator
	var approvalCELEvaluator *tokenexchange.CELEvaluator
	var callerPolicy *tokenexchange.CallerPolicy
	if approvalAuthEnabled {
		if jwksPublisher == nil {
			return nil, fmt.Errorf("approval authentication requires JWKS publisher, but none was wired")
		}
		if clientAssertionJWKS == nil {
			return nil, fmt.Errorf("approval authentication requires a client-assertion JWKS trust anchor, but none was initialized")
		}

		celConfig := tokenexchange.CELEvaluatorConfig{
			AgentSubjectExpression:  b.config.TokenExchange.ClaimExtraction.AgentSubjectExpression,
			PrincipalExpression:     b.config.TokenExchange.ClaimExtraction.PrincipalExpression,
			AgentIDExpression:       b.config.TokenExchange.ClaimExtraction.AgentIDExpression,
			AuthorizationExpression: b.config.TokenExchange.Authorization.CEL.Expression,
			EvaluationTimeout:       b.config.TokenExchange.Authorization.CEL.EvaluationTimeout,
			ExtractionTimeout:       b.config.TokenExchange.ClaimExtraction.EvaluationTimeout,
		}
		if !ov.multiAgentClient.Enabled {
			celConfig.ResolveAgentIDByClientID = newTokenExchangeAgentIDResolver(agentService, b.config.Storage.Timeouts.Read)
		}

		var err error
		approvalCELEvaluator, err = tokenexchange.NewCELEvaluator(celConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to create CEL evaluator for approval authentication: %w", err)
		}

		subjectTokenJWKSAdapter, err := jwks.NewPublishedAdapter(jwksPublisher)
		if err != nil {
			return nil, fmt.Errorf("failed to create published JWKS adapter for approval subject tokens: %w", err)
		}

		var subjectTokenIssuers []string
		switch oauthCfg.(type) {
		case *ports.LocalOAuth2Config:
			subjectTokenIssuers = []string{localIssuerURI}
		case *ports.HybridOAuth2Config:
			subjectTokenIssuers = []string{ov.upstreamIssuerURI, localIssuerURI}
		default:
			subjectTokenIssuers = []string{ov.upstreamIssuerURI}
		}

		brokerAudience := b.config.TokenExchange.ExpectedAudience
		if brokerAudience == "" {
			brokerAudience = tokenexchange.DefaultBrokerAudience
		}
		clientAssertionAudience := b.config.TokenExchange.ClientAssertion.ExpectedAudience
		if clientAssertionAudience == "" {
			clientAssertionAudience = brokerAudience
		}

		approvalJWTValidator, err = tokenexchange.NewJWTValidatorWithPolicies(
			tokenexchange.JWTValidationPolicy{
				JWKSProvider:     subjectTokenJWKSAdapter,
				ExpectedIssuers:  subjectTokenIssuers,
				ExpectedAudience: brokerAudience,
			},
			tokenexchange.JWTValidationPolicy{
				JWKSProvider:     clientAssertionJWKS,
				ExpectedIssuers:  []string{clientAssertionIssuerURI},
				ExpectedAudience: clientAssertionAudience,
			},
			brokerAudience,
			tokenexchange.DefaultClockSkewTolerance,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create JWT validator for approval authentication: %w", err)
		}
		var celStage, opaStage tokenexchange.CallerPolicyStage
		if b.config.TokenExchange.Authorization.UsesCEL() {
			celStage = tokenexchange.NewCELCallerPolicy(approvalCELEvaluator)
		}
		if b.config.TokenExchange.Authorization.UsesOPA() {
			policy, err := tokenexchange.NewOPACallerPolicy(b.config.TokenExchange.Authorization.OPA,
				func(cfg ports.OPAEngineConfig, decisions []ports.PolicyDecisionRef, admit ports.PolicyAdmission) (ports.PolicySource, error) {
					return policyopa.NewPolicySource(cfg, decisions, admit, policyopa.TokenExchangeConsumer, b.logger)
				}, b.config.Server.EndUser.PublicURL)
			if err != nil {
				return nil, fmt.Errorf("failed to create token exchange caller policy: %w", err)
			}
			app.addPolicyEngine(policyEngineLifecycle{await: policy.AwaitReady, ready: policy.Ready, close: policy.Close})
			opaStage = policy
		}
		callerPolicy, err = tokenexchange.NewCallerPolicy(b.config.TokenExchange.Authorization, celStage, opaStage)
		if err != nil {
			return nil, fmt.Errorf("failed to create token exchange caller policy: %w", err)
		}
		approvalAuthorizer := tokenexchange.NewApprovalAuthorizationService(approvalJWTValidator, approvalCELEvaluator, callerPolicy, b.logger)
		app.ApprovalRequestAuthenticator = httpmiddleware.NewApprovalRequestAuthenticatorWithAuthorizer(approvalAuthorizer)
	}

	var authzenConfiguration *enduser.AuthZENConfigurationHandler
	var authzenEvaluation *enduser.AuthZENEvaluationHandler
	if tokenExchangeEnabled {
		if app.ConsentService == nil {
			return nil, fmt.Errorf("token exchange service requires consent service, but storage repositories (Agents, Services, UserGrants) are not available")
		}

		tokenExchangeService, err := tokenexchange.NewTokenExchangeService(
			approvalJWTValidator,
			approvalCELEvaluator,
			app.ProviderService,
			app.OAuth2SessionService,
			app.ConsentService,
			app.PermissionSetService,
			b.storage.Agents(),
			&b.config.TokenExchange,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create token exchange service: %w", err)
		}
		tokenExchangeService.WithCapabilities(app.CapabilityService)
		// A token request carries a credential, so its client never follows a redirect.
		tokenRequestClient := &http.Client{
			Transport: upstreamClient.Transport, Timeout: upstreamClient.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		jwtBearerSource, err := oauth2session.NewJWTBearerSource(encryptor, tokenRequestClient, b.config.Security.SkipThirdpartyHTTPSValidation, time.Now)
		if err != nil {
			return nil, fmt.Errorf("failed to create JWT-bearer source: %w", err)
		}
		clientCredentialsSource, err := oauth2session.NewClientCredentialsSource(encryptor, b.storage.Services(), tokenRequestClient, discoveryTokenClient,
			b.config.Security.SkipThirdpartyHTTPSValidation, time.Now)
		if err != nil {
			return nil, fmt.Errorf("failed to create client-credentials source: %w", err)
		}
		serviceAccountSessions, err := oauth2session.NewServiceAccountSessionService(
			b.storage.ServiceAccountSessions(),
			b.storage.ServiceAccounts(),
			b.storage.AgentServiceAccountLinks(),
			encryptor,
			map[model.ServiceAccountKind]oauth2session.TokenSource{
				model.ServiceAccountKindJWTBearer:         jwtBearerSource,
				model.ServiceAccountKindClientCredentials: clientCredentialsSource,
			},
			b.storage.ServiceAccountLastTokenRequests(),
			time.Now,
			b.logger,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create service-account session service: %w", err)
		}
		tokenExchangeService.WithAgentSubject(tokenexchange.AgentSubjectDependencies{
			Grants:      b.storage.AgentGrants(),
			Definitions: b.storage.AgentDefinitions(),
			Ceilings:    b.storage.ServiceAccountCeilings(),
			Tokens:      serviceAccountSessions,
			Now:         time.Now,
		})
		tokenExchangeService.WithCallerPolicy(callerPolicy, app.ProviderService)
		app.TokenExchangeService = tokenExchangeService

		accessEvaluationService, err := tokenexchange.NewAccessEvaluationService(tokenExchangeService.GrantResolver(), app.ProviderService)
		if err != nil {
			return nil, fmt.Errorf("failed to create access evaluation service: %w", err)
		}
		authzenConfiguration = enduser.NewAuthZENConfigurationHandler(b.config.Server.EndUser.PublicURL)
		authzenEvaluation = &enduser.AuthZENEvaluationHandler{Evaluator: accessEvaluationService, Logger: b.logger}
	}

	app.jwksPublisherHealth = jwksPublisherHealth

	oauth2MetadataHandler := &enduser.OAuth2MetadataHandler{
		Service: app.OAuth2Service,
	}

	activityHandler, err := b.newActivityHandler(telemetry.PrincipalPolicy())
	if err != nil {
		return nil, err
	}

	app.EnduserHandlers = &EnduserHandlers{
		UserInfo:       consent.NewUserInfoHandler(b.logger),
		Activity:       activityHandler,
		Agents:         consent.NewAgentsHandler(app.ConsentService, b.logger),
		AgentDetail:    agentDetailHandler,
		Grants:         consent.NewGrantsHandler(app.ConsentService, b.logger, app.SessionTokenService),
		OAuth2Sessions: oauth2_sessions.NewHandler(app.OAuth2SessionService, b.logger),
		OAuth2Authorize: &enduser.OAuth2AuthorizeHandler{
			Service:        app.OAuth2Service,
			Logger:         b.logger,
			ProceedHandler: proceedHandler,
		},
		OAuth2Token: &enduser.OAuth2TokenHandler{
			TokenExchange: app.TokenExchangeService,
			OAuth2Service: app.OAuth2Service,
			Logger:        b.logger,
			GrantHandler:  grantHandler,
			Impersonation: impersonationService,
		},
		OAuth2Metadata:       oauth2MetadataHandler,
		AuthZENConfiguration: authzenConfiguration,
		AuthZENEvaluation:    authzenEvaluation,
		ApprovalCreate:       approval.NewCreateHandler(app.ApprovalService),
		ApprovalGet:          approval.NewGetHandler(app.ApprovalService),
		ApprovalApprove:      approval.NewApproveHandler(app.ApprovalService),
		ApprovalScopePreview: approval.NewScopePreviewHandler(app.ApprovalService),
		ApprovalDeny:         approval.NewDenyHandler(app.ApprovalService),
		ApprovalConsume:      approval.NewConsumeHandler(app.ApprovalService),
		ApprovalRevoke:       approval.NewRevokeHandler(app.ApprovalService),
		ApprovalSync:         approval.NewSyncHandler(app.ApprovalService, b.logger),
		ApprovalPermanent:    approval.NewPermanentHandler(app.ApprovalService),
		ApprovalPending:      approval.NewPendingHandler(app.ApprovalService),
		CIMDMetadata:         enduserHandlers.NewCIMDMetadataHandler(app.CIMDMetadataProvider, b.logger),
		JWKS:                 jwksHandler,
		SPA:                  handlers.NewSPAHandler(b.staticWebResourcesPath, b.logger),
	}

	var healthMetrics *oauth2session.SessionHealthMetrics
	if b.config.TokenRefresh.HealthMetrics.Enabled {
		healthMetrics, err = oauth2session.NewSessionHealthMetrics(b.storage.SessionHealth(), app.ProviderService,
			b.config.TokenRefresh.LookaheadDuration, b.config.TokenRefresh.HealthMetrics.QueryTimeout, b.logger)
		if err != nil {
			return nil, fmt.Errorf("failed to create session health metrics: %w", err)
		}
	}
	var ledgerRetention *retention.Service
	if b.config.DomainEvents.Enabled {
		ledgerRetention, err = retention.NewService(b.storage.DomainEventRetention(), b.config.DomainEvents.Retention, b.logger)
		if err != nil {
			return nil, fmt.Errorf("failed to create domain event retention: %w", err)
		}
	}

	// Drain admitted refreshes while telemetry and the upstream transport are still live.
	prevSessionShutdown := app.Shutdown
	app.Shutdown = func(ctx context.Context) error {
		refreshErr := app.OAuth2SessionService.Close(ctx)
		if prevSessionShutdown != nil {
			return errors.Join(refreshErr, prevSessionShutdown(ctx))
		}
		return refreshErr
	}

	if healthMetrics != nil {
		prevHealthShutdown := app.Shutdown
		app.Shutdown = func(ctx context.Context) error {
			return errors.Join(healthMetrics.Close(), prevHealthShutdown(ctx))
		}
	}
	pendingApprovalMetrics := domainapproval.NewPendingMetrics(b.storage.ToolApprovalMetrics(), b.logger)
	app.chainShutdown(func(context.Context) error { return pendingApprovalMetrics.Close() })

	// Start maintenance only after all fallible construction has completed.
	if ledgerRetention != nil {
		retentionCtx, cancelRetention := context.WithCancel(context.Background())
		retentionDone := make(chan struct{})
		go func() {
			defer close(retentionDone)
			ledgerRetention.Run(retentionCtx)
		}()
		app.chainShutdown(func(context.Context) error {
			cancelRetention()
			<-retentionDone
			return nil
		})
	}

	switch oauthCfg.(type) {
	case *ports.LocalOAuth2Config, *ports.HybridOAuth2Config:
		cleanup := oauth2server.NewSessionCleanup(
			b.storage.AuthorizationCodes(),
			b.storage.PKCESessions(),
			b.storage.RefreshTokenSessions(),
			b.storage.ClientAssertionReplays(),
			b.logger,
		)
		cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
		cleanupDone := make(chan struct{})
		go func() {
			defer close(cleanupDone)
			cleanup.Run(cleanupCtx)
		}()
		prevShutdown := app.Shutdown
		app.Shutdown = func(ctx context.Context) error {
			cancelCleanup()
			<-cleanupDone
			if prevShutdown != nil {
				return prevShutdown(ctx)
			}
			return nil
		}
	}

	// Keep the transport open until background workers have stopped.
	prevShutdown := app.Shutdown
	app.Shutdown = func(ctx context.Context) error {
		err := prevShutdown(ctx)
		app.upstreamTransport.CloseIdleConnections()
		if app.guardedTransport != nil {
			app.guardedTransport.CloseIdleConnections()
		}
		discoveryTokenClient.CloseIdleConnections()
		return err
	}

	return app, nil
}

func normalizedIssuerURI(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}

	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")

	return parsed.String()
}

func newTokenExchangeAgentIDResolver(agentService *agentsservice.Service, timeout time.Duration) func(string) (string, error) {
	return func(rawIdentifier string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		agent, err := agentService.ResolveUniqueByClientID(ctx, id.ClientID(rawIdentifier))
		if err == nil {
			return agent.ID.String(), nil
		}
		if !ports.IsNotFoundErr(err) {
			detail := tokenexchange.DetailAgentRepositoryUnavailable
			if errors.Is(err, agentsservice.ErrAmbiguousClientID) {
				detail = tokenexchange.DetailAgentInvalid
			}
			return "", tokenexchange.NewServerErrorWithCause("agent identifier resolution failed", err).
				WithDiagnostic(tokenexchange.NewDiagnostic(tokenexchange.StageIdentityResolution, detail))
		}

		parsedAgentID, parseErr := id.ParseAgentID(rawIdentifier)
		if parseErr != nil {
			return "", tokenexchange.NewServerErrorWithCause("no agent configured for the subject identity", errors.Join(err, parseErr)).
				WithDiagnostic(tokenexchange.NewDiagnostic(tokenexchange.StageIdentityResolution, tokenexchange.DetailAgentMissing))
		}

		agent, err = agentService.Get(ctx, parsedAgentID)
		if err != nil {
			detail := tokenexchange.DetailAgentRepositoryUnavailable
			if ports.IsNotFoundErr(err) {
				detail = tokenexchange.DetailAgentMissing
			}
			return "", tokenexchange.NewServerErrorWithCause("agent identifier lookup failed", err).
				WithDiagnostic(tokenexchange.NewDiagnostic(tokenexchange.StageIdentityResolution, detail))
		}

		return agent.ID.String(), nil
	}
}

// impersonationDiscoveryTimeout bounds JWKS discovery for an impersonation trusted issuer whose
// jwks_uri is not set explicitly.
const impersonationDiscoveryTimeout = 30 * time.Second

// impersonationSourceKey identifies a trusted issuer's key source. Trusted issuers share a provider
// only when every element matches, so issuers with the same issuer_uri but different key sources
// verify only against their own keys (FR-017).
type impersonationSourceKey struct {
	issuerURI, jwksURI, jwks, jwksFile string
	minRefresh, maxRefresh             time.Duration
}

func impersonationSourceKeyOf(issuer ports.TrustedTokenIssuerConfig) impersonationSourceKey {
	return impersonationSourceKey{
		issuerURI:  issuer.IssuerURI,
		jwksURI:    issuer.JWKSURI,
		jwks:       issuer.JWKS,
		jwksFile:   issuer.JWKSFile,
		minRefresh: issuer.JWKSMinRefresh,
		maxRefresh: issuer.JWKSMaxRefresh,
	}
}

func impersonationIssuerPath(rule, issuer int) string {
	return fmt.Sprintf("oauth2_authorization_server.impersonation.rules[%d].trusted_issuers[%d]", rule, issuer)
}

// newActivityHandler builds the activity read path over the principal policy that renders the
// stored principals.
func (b *Builder) newActivityHandler(policy ports.PrincipalPolicy) (*activity.ListHandler, error) {
	service, err := domainactivity.NewService(
		b.storage.DomainEventOwners(), policy, domainevent.Definitions(), b.config.DomainEvents.Enabled)
	if err != nil {
		return nil, fmt.Errorf("failed to create activity service: %w", err)
	}
	if b.config.DomainEvents.Enabled && !policy.OwnerMatchable() {
		b.logger.WarnContext(context.Background(), "activity is unavailable",
			"event", "activity.read.disabled",
			"reason", "principal_policy")
	}
	return activity.NewListHandler(service, b.logger), nil
}

// newImpersonationJWKSFactory returns the prebuilt provider of a local key source, and otherwise
// shares a cached remote JWKS provider across rules with the same issuer and JWKS settings,
// discovering the JWKS URI when it is not configured.
func (b *Builder) newImpersonationJWKSFactory(
	httpClient *http.Client,
	local map[impersonationSourceKey]tokenexchange.JWKSProvider,
) impersonation.JWKSProviderFactory {
	providers := make(map[impersonationSourceKey]tokenexchange.JWKSProvider)
	return func(issuer ports.TrustedTokenIssuerConfig) (tokenexchange.JWKSProvider, error) {
		key := impersonationSourceKeyOf(issuer)
		if provider, ok := local[key]; ok {
			return provider, nil
		}
		if provider, ok := providers[key]; ok {
			return provider, nil
		}
		jwksURI := issuer.JWKSURI
		if jwksURI == "" {
			discoveryCtx, cancel := context.WithTimeout(context.Background(), impersonationDiscoveryTimeout)
			discovered, err := domstorage.DiscoverOAuth2Endpoints(discoveryCtx, issuer.IssuerURI, nil, b.config.Security.SkipThirdpartyHTTPSValidation)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("failed to discover JWKS for issuer %q: %w", issuer.IssuerURI, err)
			}
			jwksURI = discovered.JWKsURI
		}
		minRefresh := issuer.JWKSMinRefresh
		if minRefresh == 0 {
			minRefresh = 15 * time.Minute
		}
		maxRefresh := issuer.JWKSMaxRefresh
		if maxRefresh == 0 || maxRefresh < minRefresh {
			if minRefresh > time.Hour {
				maxRefresh = minRefresh
			} else {
				maxRefresh = time.Hour
			}
		}
		adapter, err := jwks.NewJWKSAdapter(jwksURI, httpClient, minRefresh, maxRefresh, b.logger)
		if err != nil {
			return nil, err
		}
		providers[key] = adapter
		return adapter, nil
	}
}

// trustAnchorSource is one trust anchor's resolved key source; an inline key set is already
// validated.
type trustAnchorSource struct {
	anchor trustanchor.AnchorRef
	source trustanchor.KeySetSource
	inline trustanchor.LocalKeySet
}

func (s trustAnchorSource) local() bool {
	return s.source.Kind == trustanchor.SourceInline || s.source.Kind == trustanchor.SourceFile
}

// trustAnchorSources holds the resolved key source of every trust anchor. JWT pre-authentication
// sources are keyed by server name, impersonation sources by configuration path.
type trustAnchorSources struct {
	clientAssertion trustAnchorSource
	jwt             map[string]trustAnchorSource
	impersonation   map[string]trustAnchorSource
	usesFile        bool
}

// resolveTrustAnchorSources applies the key-source rules to every trust anchor and validates every
// inline key set. It performs no I/O.
func (b *Builder) resolveTrustAnchorSources() (trustAnchorSources, error) {
	sources := trustAnchorSources{
		jwt:           map[string]trustAnchorSource{},
		impersonation: map[string]trustAnchorSource{},
	}
	resolve := func(anchor trustanchor.AnchorRef, in trustanchor.SourceInput) (trustAnchorSource, error) {
		in.TrustDirectory = b.config.Security.TrustMaterialDir
		source, err := trustanchor.ResolveKeySetSource(anchor, in)
		if err != nil {
			return trustAnchorSource{}, err
		}
		resolved := trustAnchorSource{anchor: anchor, source: source}
		switch source.Kind {
		case trustanchor.SourceInline:
			resolved.inline, err = trustanchor.ParseLocalKeySet(source.Document)
			if err != nil {
				return trustAnchorSource{}, trustanchor.At(anchor.ConfigPath+".jwks", err)
			}
		case trustanchor.SourceFile:
			sources.usesFile = true
		case trustanchor.SourceImplicit, trustanchor.SourceRemote:
		}
		return resolved, nil
	}

	clientAssertion := b.config.TokenExchange.ClientAssertion
	var err error
	sources.clientAssertion, err = resolve(
		trustanchor.AnchorRef{Kind: trustanchor.AnchorClientAssertion, ConfigPath: "token_exchange.client_assertion"},
		trustanchor.SourceInput{
			JWKSURI:    clientAssertion.JWKSURI,
			JWKS:       clientAssertion.JWKS,
			JWKSFile:   clientAssertion.JWKSFile,
			MinRefresh: clientAssertion.JWKSMinRefresh,
			MaxRefresh: clientAssertion.JWKSMaxRefresh,
		})
	if err != nil {
		return trustAnchorSources{}, err
	}

	for _, server := range [...]struct {
		name   string
		config *ports.JWTConfig
	}{
		{"enduser", b.config.Server.EndUser.Authentication.JWT},
		{"admin", b.config.Server.Admin.Authentication.JWT},
	} {
		if server.config == nil {
			continue
		}
		source, err := resolve(
			trustanchor.AnchorRef{Kind: trustanchor.AnchorJWTPreauth, ConfigPath: "server." + server.name + ".authentication.jwt"},
			trustanchor.SourceInput{
				JWKSURI:              server.config.JWKSURI,
				JWKS:                 server.config.JWKS,
				JWKSFile:             server.config.JWKSFile,
				VerificationDisabled: server.config.Verification == "none",
			})
		if err != nil {
			return trustAnchorSources{}, err
		}
		sources.jwt[server.name] = source
	}

	if impCfg := b.config.OAuth2AuthServer.Impersonation; impCfg != nil {
		for i, rule := range impCfg.Rules {
			for j, issuer := range rule.TrustedIssuers {
				path := impersonationIssuerPath(i, j)
				source, err := resolve(
					trustanchor.AnchorRef{Kind: trustanchor.AnchorImpersonationIssuer, ConfigPath: path},
					trustanchor.SourceInput{
						JWKSURI:    issuer.JWKSURI,
						JWKS:       issuer.JWKS,
						JWKSFile:   issuer.JWKSFile,
						MinRefresh: issuer.JWKSMinRefresh,
						MaxRefresh: issuer.JWKSMaxRefresh,
					})
				if err != nil {
					return trustAnchorSources{}, err
				}
				sources.impersonation[path] = source
			}
		}
	}
	return sources, nil
}

// localKeySetAdapter creates the static or file adapter of a local key source, registers its
// shutdown and health, and logs the loaded key set without key material (FR-018).
func (b *Builder) localKeySetAdapter(app *App, trustDir *jwks.TrustDirectory, resolved trustAnchorSource) (ports.JWKSPort, error) {
	attrs := []any{"trust_anchor", resolved.anchor.ConfigPath, "key_source", string(resolved.source.Kind)}
	var adapter ports.JWKSPort
	var set trustanchor.LocalKeySet
	switch resolved.source.Kind {
	case trustanchor.SourceInline:
		adapter, set = jwks.NewStaticAdapter(resolved.inline), resolved.inline
	case trustanchor.SourceFile:
		file, err := jwks.NewFileAdapter(trustDir, resolved.source.Path, resolved.source.Refresh, resolved.anchor.ConfigPath, b.logger)
		if err != nil {
			return nil, err
		}
		app.chainShutdown(file.Shutdown)
		app.keyFileHealth = append(app.keyFileHealth, file)
		adapter, set = file, file.LocalKeySet()
		attrs = append(attrs, "path", resolved.source.Path)
	default:
		return nil, fmt.Errorf("%s: not a local key source", resolved.anchor.ConfigPath)
	}
	keyIDs := set.KeyIDs
	if keyIDs == nil {
		keyIDs = []string{}
	}
	b.logger.Info("trust anchor key set loaded", append(attrs, "key_count", set.Set.Len(), "key_ids", keyIDs)...)
	return adapter, nil
}

// abortBuild releases what Build already started before it returns err.
func abortBuild(app *App, err error) error {
	if app.Shutdown == nil {
		return err
	}
	return errors.Join(err, app.Shutdown(context.Background()))
}
