// Package bootstrap provides test infrastructure for the ExtProc Token Exchange E2E tests.
// It starts an in-process ExtProc gRPC server and mock HTTP servers for controlled testing.
//
// Standalone ExtProc scenarios use mock upstreams. OPABroker adds broker integration
// journeys through the shared production app bootstrap and migrated database clones.
//
// Architecture:
//
//	MockOAuth2Server (httptest) → ExtProc gRPC Server (in-process) ← gRPC test client
//	MockTokenExchangeServer (httptest) ↗
//
// Usage:
//
//	env := bootstrap.NewTestEnvironment(cfg, logger)
//	env.Start()
//	defer env.Stop()
//	client, conn := env.NewExtProcClient()
//	defer conn.Close()
package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2" //nolint:staticcheck // the dot import is the Ginkgo and Gomega convention
	. "github.com/onsi/gomega"    //nolint:staticcheck // the dot import is the Ginkgo and Gomega convention
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/httpclient"
	extprocserver "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/server"
)

// TestEnvironment provides a complete in-process test environment for ExtProc E2E tests.
// Each test gets a fresh environment via BeforeEach/AfterEach for isolation.
type TestEnvironment struct {
	// Config for the ExtProc service under test
	Config *extprocconfig.Config

	// MockOAuth2 is the mock client_credentials OAuth2 server (for obtaining client assertions)
	MockOAuth2 *MockOAuth2Server

	// MockTokenExchange is the mock token exchange endpoint (identity broker).
	MockTokenExchange *MockTokenExchangeServer

	// MockApprovalBroker is the broker-shaped approval endpoint used when approval gating is enabled.
	MockApprovalBroker *MockApprovalBroker

	// Internal state.
	grpcServer             *grpc.Server
	grpcListener           net.Listener
	grpcAddress            string
	exchanger              *extprocserver.TokenExchanger
	authorizer             authorization.Authorizer
	approvalCache          *approval.Cache
	approvalClient         *approval.Client
	approvalSyncCancel     context.CancelFunc
	approvalSyncDone       chan struct{}
	ownsMockApprovalBroker bool
	grantContextResolver   *grantcontext.PermitResolver
	logger                 *slog.Logger
	stopOnce               sync.Once
	policyCalls            atomic.Int32
}

// NewTestEnvironment creates a new test environment with the provided config.
// The config's OAuth2 endpoints will be overridden to point to the mock servers.
// Call Start() to launch the servers.
func NewTestEnvironment(cfg *extprocconfig.Config, logger *slog.Logger) *TestEnvironment {
	return &TestEnvironment{
		Config: cfg,
		logger: logger,
	}
}

// NewTestEnvironmentWithApprovalBroker uses a caller-owned approval broker fake.
// It is useful for multi-instance tests that share one authoritative broker state.
func NewTestEnvironmentWithApprovalBroker(cfg *extprocconfig.Config, logger *slog.Logger, broker *MockApprovalBroker) *TestEnvironment {
	return &TestEnvironment{
		Config:             cfg,
		MockApprovalBroker: broker,
		logger:             logger,
	}
}

// Start launches all mock servers and the in-process ExtProc gRPC server.
// Must be called before making gRPC requests. Uses Gomega Expect so it can be
// called directly in BeforeEach blocks — test fails immediately on setup errors.
func (e *TestEnvironment) Start() {
	e.startMockServers()

	exchanger, err := extprocserver.NewTokenExchanger(e.Config, e.logger)
	Expect(err).NotTo(HaveOccurred(), "failed to create token exchanger")
	e.exchanger = exchanger

	var authorizer authorization.Authorizer
	if e.Config.Authorization.Enabled {
		var authErr error
		authorizer, authErr = NewOPAAuthorizer(e.Config, e.logger)
		Expect(authErr).NotTo(HaveOccurred(), "failed to create OPA authorizer")
		e.authorizer = authorizer
	}

	approvalGate, err := e.newApprovalGate(exchanger)
	Expect(err).NotTo(HaveOccurred())
	svc, err := e.newServer(exchanger, authorizer, approvalGate)
	Expect(err).NotTo(HaveOccurred())
	Expect(e.startGRPCServer(svc)).To(Succeed())
	e.startApprovalSync()
}

// newApprovalGate builds the approval client, cache and gate when tool approvals are
// enabled; it returns a nil gate otherwise.
func (e *TestEnvironment) newApprovalGate(exchanger *extprocserver.TokenExchanger) (*approval.Gate, error) {
	if !e.Config.ToolApprovals.Enabled {
		return nil, nil
	}
	approvalHTTPClient, err := httpclient.New(e.Config, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to create approval HTTP client: %w", err)
	}
	client, err := approval.NewClient(e.Config.ToolApprovals.URL, e.Config.ToolApprovals.RequestTimeout, exchanger, approvalHTTPClient)
	if err != nil {
		return nil, fmt.Errorf("failed to create approval client: %w", err)
	}
	e.approvalClient = client
	e.approvalCache = approval.NewCache(e.Config.ToolApprovals.ApprovalCacheIdleTTL, e.Config.ToolApprovals.MaxStaleness, e.logger)
	return approval.NewGate(e.approvalCache, client, e.logger), nil
}

// newServer selects the server constructor and builds the assessor as production startup does.
func (e *TestEnvironment) newServer(exchanger *extprocserver.TokenExchanger, authorizer authorization.Authorizer, approvalGate *approval.Gate) (*extprocserver.Server, error) {
	assessor, err := assessment.NewAssessor(context.Background(), e.Config, e.logger)
	if err != nil {
		return nil, err
	}
	switch {
	case e.Config.ToolApprovals.Enabled:
		return extprocserver.NewServerWithApprovalGate(e.Config, exchanger, authorizer, approvalGate, e.logger).WithAssessment(assessor, approvalGate), nil
	case authorizer != nil:
		return extprocserver.NewServerWithAuthorizer(e.Config, exchanger, authorizer, e.logger), nil
	default:
		return extprocserver.NewServer(e.Config, exchanger, e.logger), nil
	}
}

// StartWithGrantContext follows production startup order for grant context:
// validate configuration, build the exchanger, authorizer and approval gate, then discover
// and verify the PDP before listening. It returns the startup error instead of failing the
// test so startup-failure scenarios can observe it. On failure it stops every server it
// started, so no mock server or gRPC listener survives.
func (e *TestEnvironment) StartWithGrantContext() (err error) {
	defer func() {
		if err != nil {
			e.Stop()
		}
	}()
	e.startMockServers()
	return e.startConfiguredGrantContext()
}

// StartWithRealBroker retains the production grant-context composition against a caller-owned broker.
func (e *TestEnvironment) StartWithRealBroker(endpoint, assertion string) (err error) {
	defer func() {
		if err != nil {
			e.Stop()
		}
	}()
	e.startMockServers()
	e.MockOAuth2.WithIDToken(assertion)
	e.Config.OAuth2.ClientAssertionType = "id_token"
	e.Config.OAuth2.TokenEndpoint = endpoint + "/oauth2/token"
	e.Config.GrantContext.PolicyDecisionPoint = endpoint
	return e.startConfiguredGrantContext()
}

func (e *TestEnvironment) startConfiguredGrantContext() error {
	if err := extprocconfig.Validate(e.Config); err != nil {
		return err
	}
	exchanger, err := extprocserver.NewTokenExchanger(e.Config, e.logger)
	if err != nil {
		return err
	}
	e.exchanger = exchanger
	var authorizer authorization.Authorizer
	if e.Config.Authorization.Enabled {
		if authorizer, err = NewOPAAuthorizer(e.Config, e.logger); err != nil {
			return err
		}
		authorizer = &countedAuthorizer{Authorizer: authorizer, calls: &e.policyCalls}
		e.authorizer = authorizer
	}
	approvalGate, err := e.newApprovalGate(exchanger)
	if err != nil {
		return err
	}
	svc, err := e.newServer(exchanger, authorizer, approvalGate)
	if err != nil {
		return err
	}
	if e.Config.GrantContext.Enabled {
		resolver, err := grantcontext.NewPermitResolverFromConfig(context.Background(), e.Config, exchanger, e.logger)
		if err != nil {
			return err
		}
		e.grantContextResolver = resolver
		svc.WithPermitResolver(resolver)
	}
	if err := e.startGRPCServer(svc); err != nil {
		return err
	}
	e.startApprovalSync()
	return nil
}

type countedAuthorizer struct {
	authorization.Authorizer
	calls *atomic.Int32
}

func (a *countedAuthorizer) Evaluate(ctx context.Context, input authorization.OPAInput) (*authorization.OPADecision, error) {
	a.calls.Add(1)
	return a.Authorizer.Evaluate(ctx, input)
}

func (e *TestEnvironment) PolicyCallCount() int { return int(e.policyCalls.Load()) }

// startMockServers initializes and starts the mock OAuth2 and token exchange servers
// and updates the config to point to them.
func (e *TestEnvironment) startMockServers() {
	e.MockOAuth2 = NewMockOAuth2Server()
	e.MockOAuth2.Start()
	e.MockTokenExchange = NewMockTokenExchangeServer()
	e.MockTokenExchange.Start()
	e.Config.OAuth2.ClientCredentialsEndpoint = e.MockOAuth2.URL() + "/oauth/token"
	e.Config.OAuth2.TokenEndpoint = e.MockTokenExchange.URL() + "/oauth2/token"
	if e.Config.ToolApprovals.Enabled {
		if e.MockApprovalBroker == nil {
			e.MockApprovalBroker = NewMockApprovalBroker()
			e.MockApprovalBroker.Start()
			e.ownsMockApprovalBroker = true
		} else if e.MockApprovalBroker.URL() == "" {
			e.MockApprovalBroker.Start()
			e.ownsMockApprovalBroker = true
		}
		e.Config.ToolApprovals.URL = e.MockApprovalBroker.URL()
	}
	e.Config.OAuth2.TLS.AllowHTTP = true
}

// startApprovalSync begins the production sync lifecycle after the gRPC listener
// is ready, so a slow bootstrap can never delay test service availability.
func (e *TestEnvironment) startApprovalSync() {
	if !e.Config.ToolApprovals.Enabled {
		return
	}
	syncer := approval.NewSyncer(e.approvalCache, e.approvalClient, time.Duration(e.Config.ToolApprovals.LongPollTimeoutSeconds)*time.Second, e.logger)
	e.approvalSyncDone = make(chan struct{})
	syncContext, cancel := context.WithCancel(context.Background())
	e.approvalSyncCancel = cancel
	go func() {
		defer close(e.approvalSyncDone)
		bootstrapContext, bootstrapCancel := context.WithTimeout(syncContext, 5*time.Second)
		syncer.Bootstrap(bootstrapContext)
		bootstrapCancel()
		syncer.Run(syncContext)
	}()
}

// startGRPCServer creates and starts the gRPC server with the provided ExtProc service.
func (e *TestEnvironment) startGRPCServer(svc *extprocserver.Server) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("failed to create gRPC listener: %w", err)
	}
	e.grpcListener = listener
	e.grpcAddress = listener.Addr().String()

	e.grpcServer = grpc.NewServer()
	extprocv3.RegisterExternalProcessorServer(e.grpcServer, svc)

	go func() {
		if serveErr := e.grpcServer.Serve(e.grpcListener); serveErr != nil && serveErr != grpc.ErrServerStopped {
			e.logger.Error("gRPC server error", "error", serveErr)
		}
	}()
	return nil
}

// Stop shuts down all servers. Safe to call multiple times.
func (e *TestEnvironment) Stop() {
	e.stopOnce.Do(func() {
		if e.approvalSyncCancel != nil {
			e.approvalSyncCancel()
		}
		if e.approvalSyncDone != nil {
			select {
			case <-e.approvalSyncDone:
			case <-time.After(time.Second):
				e.logger.Warn("approval syncer did not stop before test teardown")
			}
		}
		if e.grpcServer != nil {
			e.grpcServer.GracefulStop()
		}
		if e.grantContextResolver != nil {
			e.grantContextResolver.Shutdown()
		}
		if e.exchanger != nil {
			e.exchanger.Shutdown()
		}
		if e.authorizer != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			e.authorizer.Stop(ctx)
		}
		if e.MockOAuth2 != nil {
			e.MockOAuth2.Stop()
		}
		if e.MockTokenExchange != nil {
			e.MockTokenExchange.Stop()
		}
		if e.MockApprovalBroker != nil && e.ownsMockApprovalBroker {
			e.MockApprovalBroker.Stop()
		}
	})
}

// GRPCAddress returns the address of the in-process gRPC server.
func (e *TestEnvironment) GRPCAddress() string {
	return e.grpcAddress
}

// NewExtProcClient creates a new gRPC client connected to the in-process ExtProc server.
// The caller is responsible for closing the connection via conn.Close().
func (e *TestEnvironment) NewExtProcClient() (extprocv3.ExternalProcessorClient, *grpc.ClientConn) {
	conn, err := grpc.NewClient(
		e.grpcAddress,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	Expect(err).NotTo(HaveOccurred(), "failed to create gRPC client connection")
	return extprocv3.NewExternalProcessorClient(conn), conn
}

// MockOAuth2Server is a controllable mock for the OAuth2 client_credentials endpoint.
// Used to simulate the upstream OAuth2 server that issues client assertions (ID tokens).
type MockOAuth2Server struct {
	server      *httptest.Server
	mu          sync.RWMutex
	callCount   int
	idToken     string
	accessToken string
	statusCode  int
	errorCode   string
	lastForm    string
}

// NewMockOAuth2Server creates a new mock OAuth2 server with default successful responses.
func NewMockOAuth2Server() *MockOAuth2Server {
	return &MockOAuth2Server{ // #nosec G101 -- deterministic test-only token values.
		idToken:     "mock-id-token-for-client-assertion",
		accessToken: "mock-access-token",
		statusCode:  http.StatusOK,
	}
}

// Start launches the mock HTTP server.
func (m *MockOAuth2Server) Start() {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", m.handleToken)
	m.server = httptest.NewServer(mux)
}

// Stop shuts down the mock server.
func (m *MockOAuth2Server) Stop() {
	if m.server != nil {
		m.server.Close()
	}
}

// URL returns the base URL of the mock server.
func (m *MockOAuth2Server) URL() string {
	if m.server == nil {
		return ""
	}
	return m.server.URL
}

// CallCount returns how many times the token endpoint was called (thread-safe).
func (m *MockOAuth2Server) CallCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.callCount
}

// WithIDToken configures the ID token returned in client_credentials responses.
func (m *MockOAuth2Server) WithIDToken(idToken string) *MockOAuth2Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.idToken = idToken
	return m
}

// WithError configures the server to return an error response.
func (m *MockOAuth2Server) WithError(statusCode int, errorCode string) *MockOAuth2Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusCode = statusCode
	m.errorCode = errorCode
	return m
}

// LastForm returns the last form-encoded request body received (thread-safe).
// Use this in tests to assert on parameters sent to the client_credentials endpoint.
func (m *MockOAuth2Server) LastForm() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastForm
}

// handleToken handles POST /oauth/token requests.
func (m *MockOAuth2Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	m.callCount++
	statusCode := m.statusCode
	idToken := m.idToken
	accessToken := m.accessToken
	errorCode := m.errorCode
	m.lastForm = r.Form.Encode()
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")

	if statusCode != http.StatusOK {
		w.WriteHeader(statusCode)
		fmt.Fprintf(w, `{"error":%q}`, errorCode) //nolint:errcheck // a failed write fails the request of the test
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `{"access_token":%q,"id_token":%q,"token_type":"Bearer","expires_in":3600}`, //nolint:errcheck // a failed write fails the request of the test
		accessToken, idToken)
}

// MockTokenExchangeServer is a controllable mock for the identity broker token exchange endpoint.
// Used to simulate the RFC 8693 token exchange endpoint (POST /oauth2/token).
type MockTokenExchangeServer struct {
	server                *httptest.Server
	mu                    sync.RWMutex
	callCount             int
	approvalCreateCount   int
	exchangedToken        string
	expiresIn             *int
	principal             string
	agentID               string
	grantedPermissionSets map[string][]string
	statusCode            int
	errorCode             string
	errorURI              string
	lastBody              string
	lastRequestHeaders    http.Header
	unroutedCount         int
}

// NewMockTokenExchangeServer creates a mock token exchange server with default responses.
func NewMockTokenExchangeServer() *MockTokenExchangeServer {
	defaultExpiry := 3600
	return &MockTokenExchangeServer{
		exchangedToken: "exchanged-access-token-default",
		expiresIn:      &defaultExpiry,
		principal:      "alice@example.com",
		agentID:        "7c9e6679-7425-40de-944b-e07fc1f90ae7",
		statusCode:     http.StatusOK,
	}
}

// Start launches the mock HTTP server.
func (m *MockTokenExchangeServer) Start() {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2/token", m.handleExchange)
	mux.HandleFunc("/api/approvals", m.handleApprovals)
	mux.HandleFunc("/", m.handleUnrouted)
	m.server = httptest.NewServer(mux)
}

// Stop shuts down the mock server.
func (m *MockTokenExchangeServer) Stop() {
	if m.server != nil {
		m.server.Close()
	}
}

// URL returns the base URL of the mock server.
func (m *MockTokenExchangeServer) URL() string {
	if m.server == nil {
		return ""
	}
	return m.server.URL
}

// CallCount returns how many times the exchange endpoint was called (thread-safe).
func (m *MockTokenExchangeServer) CallCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.callCount
}

// UnroutedRequestCount returns the number of requests to paths the mock does not serve,
// such as AuthZEN discovery or evaluation at the token endpoint origin (thread-safe).
func (m *MockTokenExchangeServer) UnroutedRequestCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.unroutedCount
}

func (m *MockTokenExchangeServer) handleUnrouted(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.unroutedCount++
	m.mu.Unlock()
	http.NotFound(w, r)
}

// ApprovalCreateCount returns the number of approval creation requests.
func (m *MockTokenExchangeServer) ApprovalCreateCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.approvalCreateCount
}

// LastBody returns the last form-encoded request body received (thread-safe).
func (m *MockTokenExchangeServer) LastBody() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastBody
}

// LastRequestHeaders returns a copy of the HTTP headers from the last received request (thread-safe).
// Use this to assert on trace context headers (e.g., traceparent) injected by otelhttp.NewTransport.
func (m *MockTokenExchangeServer) LastRequestHeaders() http.Header {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.lastRequestHeaders == nil {
		return nil
	}
	headers := make(http.Header, len(m.lastRequestHeaders))
	for k, v := range m.lastRequestHeaders {
		headers[k] = append([]string{}, v...)
	}
	return headers
}

// WithExchangedToken configures the access_token in successful exchange responses.
func (m *MockTokenExchangeServer) WithExchangedToken(token string) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exchangedToken = token
	return m
}

// WithExpiresIn configures the expires_in field in successful responses.
// Pass nil to omit expires_in (tests the default_ttl path per FR-012).
func (m *MockTokenExchangeServer) WithExpiresIn(seconds *int) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expiresIn = seconds
	return m
}

// WithApprovalIdentity configures the broker-authoritative identity returned by
// token exchange. Empty values model a broker response that cannot resolve it.
func (m *MockTokenExchangeServer) WithApprovalIdentity(principal, agentID string) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.principal = principal
	m.agentID = agentID
	return m
}

// WithGrantedPermissionSets configures the exchange snapshot used by OPA.
func (m *MockTokenExchangeServer) WithGrantedPermissionSets(permissionSets map[string][]string) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grantedPermissionSets = cloneGrantedPermissionSets(permissionSets)
	return m
}

// WithError configures the server to return an error response.
func (m *MockTokenExchangeServer) WithError(statusCode int, errorCode string) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusCode = statusCode
	m.errorCode = errorCode
	return m
}

// WithErrorURI configures the error_uri in failed exchange responses.
func (m *MockTokenExchangeServer) WithErrorURI(uri string) *MockTokenExchangeServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errorURI = uri
	return m
}

// Reset clears call history and resets to default responses for reuse across test scenarios.
func (m *MockTokenExchangeServer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callCount = 0
	m.lastBody = ""
}

// handleExchange handles POST /oauth2/token token exchange requests.
func (m *MockTokenExchangeServer) handleExchange(w http.ResponseWriter, r *http.Request) {
	// Capture headers before ParseForm since form parsing does not affect headers.
	capturedHeaders := r.Header.Clone()

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	m.mu.Lock()
	m.callCount++
	statusCode := m.statusCode
	exchangedToken := m.exchangedToken
	expiresIn := m.expiresIn
	principal := m.principal
	agentID := m.agentID
	grantedPermissionSets := cloneGrantedPermissionSets(m.grantedPermissionSets)
	errorCode := m.errorCode
	errorURI := m.errorURI
	m.lastBody = r.Form.Encode()
	m.lastRequestHeaders = capturedHeaders
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")

	if statusCode != http.StatusOK {
		w.WriteHeader(statusCode)
		if errorURI != "" {
			fmt.Fprintf(w, `{"error":%q,"error_description":"mock exchange error","error_uri":%q}`, errorCode, errorURI) //nolint:errcheck // a failed write fails the request of the test
		} else {
			fmt.Fprintf(w, `{"error":%q,"error_description":"mock exchange error"}`, errorCode) //nolint:errcheck // a failed write fails the request of the test
		}
		return
	}

	grantedPermissionSetsJSON, err := json.Marshal(grantedPermissionSets)
	if err != nil {
		http.Error(w, "failed to encode granted permission sets", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	if expiresIn != nil && *expiresIn > 0 {
		fmt.Fprintf(w, `{"access_token":%q,"issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":%d,"granted_permission_sets":%s,"principal":%q,"agent_id":%q}`, exchangedToken, *expiresIn, grantedPermissionSetsJSON, principal, agentID) //nolint:errcheck // a failed write fails the request of the test
	} else {
		fmt.Fprintf(w, `{"access_token":%q,"issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","granted_permission_sets":%s,"principal":%q,"agent_id":%q}`, exchangedToken, grantedPermissionSetsJSON, principal, agentID) //nolint:errcheck // a failed write fails the request of the test
	}
}

func cloneGrantedPermissionSets(permissionSets map[string][]string) map[string][]string {
	if permissionSets == nil {
		return nil
	}
	cloned := make(map[string][]string, len(permissionSets))
	for permissionSetID, serviceIDs := range permissionSets {
		cloned[permissionSetID] = append([]string(nil), serviceIDs...)
	}
	return cloned
}

func (m *MockTokenExchangeServer) handleApprovals(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"data":{"pairs":[]}}`))
		return
	}
	if r.Method == http.MethodPost {
		if r.Header.Get("X-Client-Assertion") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		m.mu.Lock()
		m.approvalCreateCount++
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"approval_url":"https://broker.example/approvals/pending"}}`))
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// NewTestLogger returns a logger that writes to GinkgoWriter for test visibility.
// Output appears in Ginkgo test output when tests fail or when running with -v.
func NewTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(GinkgoWriter, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
}
