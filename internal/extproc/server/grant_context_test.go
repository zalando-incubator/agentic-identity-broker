package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/server"
)

const consentURL = "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"

type stubResolver struct {
	calls   atomic.Int32
	resolve func() (grantcontext.Result, error)
}

func (r *stubResolver) Resolve(_ context.Context, _, _ string) (grantcontext.Result, bool, error) {
	r.calls.Add(1)
	result, err := r.resolve()
	return result, false, err
}

func (r *stubResolver) Shutdown() {}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func samplePermit(deadline time.Time) grantcontext.Result {
	return grantcontext.Result{Deadline: deadline, Context: grantcontext.Context{
		Principal: "alice@example.com",
		Agent:     grantcontext.EntityRef{ID: "agent-uuid", CanonicalID: "data-assistant"},
		Resource:  grantcontext.Resource{ServiceID: "svc-uuid", CanonicalID: "repo-api", ResourceURI: "https://api.example.com/repos", Scopes: []string{"read:repo"}},
		Grant:     grantcontext.Grant{ID: "grant-uuid", UpdatedAt: "2026-10-26T09:59:00Z"},
		PermissionSets: []grantcontext.PermissionSet{{ID: "ps-uuid", CanonicalID: "repo-reader",
			Services: []grantcontext.Service{{ID: "svc-uuid", CanonicalID: "repo-api", Scopes: []string{"read:repo"}}}}},
		GrantedCapabilities: []grantcontext.EntityRef{{ID: "cap-browse-uuid", CanonicalID: "repo-browse"}, {ID: "cap-read-uuid", CanonicalID: "repo-read"}},
	}}
}

const sampleGrantedCapabilitiesJSON = `[{"id": "cap-browse-uuid", "canonical_id": "repo-browse"}, {"id": "cap-read-uuid", "canonical_id": "repo-read"}]`

type grantContextHarness struct {
	client     extprocv3.ExternalProcessorClient
	clock      *testClock
	resolver   *stubResolver
	exchanges  atomic.Int32
	policies   atomic.Int32
	lastInput  atomic.Value
	exchangeFn func() (server.ExchangeResult, error)
	policyFn   func(input authorization.OPAInput) (*authorization.OPADecision, error)

	// Server-side record of every response the handler tried to send, including sends a canceled stream drops.
	sentMu         sync.Mutex
	sent           []*extprocv3.ProcessingResponse
	activeHandlers atomic.Int32
}

type recordingServerStream struct {
	grpc.ServerStream
	h *grantContextHarness
}

func (s *recordingServerStream) SendMsg(m any) error {
	if response, ok := m.(*extprocv3.ProcessingResponse); ok {
		s.h.sentMu.Lock()
		s.h.sent = append(s.h.sent, response)
		s.h.sentMu.Unlock()
	}
	return s.ServerStream.SendMsg(m)
}

func (h *grantContextHarness) sentResponses() []*extprocv3.ProcessingResponse {
	h.sentMu.Lock()
	defer h.sentMu.Unlock()
	return append([]*extprocv3.ProcessingResponse(nil), h.sent...)
}

func newGrantContextHarness(t *testing.T, resolve func() (grantcontext.Result, error), loggers ...*slog.Logger) *grantContextHarness {
	t.Helper()
	return newGrantContextHarnessWithExchanger(t, resolve, nil, loggers...)
}

func newGrantContextHarnessWithExchanger(t *testing.T, resolve func() (grantcontext.Result, error), exchanger server.Exchanger, loggers ...*slog.Logger) *grantContextHarness {
	t.Helper()
	h := &grantContextHarness{
		clock:    &testClock{now: time.Unix(1_000, 0)},
		resolver: &stubResolver{resolve: resolve},
		exchangeFn: func() (server.ExchangeResult, error) {
			return server.ExchangeResult{Token: "exchanged", GrantedPermissionSets: map[string][]string{"from-exchange": {"x"}},
				Principal: "alice@example.com", AgentID: "agent-uuid"}, nil
		},
		policyFn: func(authorization.OPAInput) (*authorization.OPADecision, error) {
			return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
		},
	}
	if exchanger == nil {
		exchanger = &mockExchanger{exchangeFunc: func(context.Context, string, string) (server.ExchangeResult, error) {
			h.exchanges.Add(1)
			return h.exchangeFn()
		}}
	}
	authorizer := &mockAuthorizer{evaluateFunc: func(_ context.Context, input authorization.OPAInput) (*authorization.OPADecision, error) {
		h.policies.Add(1)
		raw, err := json.Marshal(input["context"])
		if err != nil {
			// The gRPC handler goroutine runs this callback, so report without FailNow and fail closed.
			t.Errorf("marshal policy context: %v", err)
			return nil, err
		}
		h.lastInput.Store(string(raw))
		return h.policyFn(input)
	}}
	cfg := testConfig()
	cfg.Authorization.Enabled = true
	cfg.Authorization.MaxBodySize = 1 << 20
	cfg.Sessions.Extraction.HTTPHeader = "Mcp-Session-Id"
	logger := testLogger()
	if len(loggers) > 0 {
		logger = loggers[0]
	}
	srv := server.NewServerWithAuthorizer(cfg, exchanger, authorizer, logger).WithPermitResolver(h.resolver)
	srv.SetClock(h.clock.Now)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcSrv := grpc.NewServer(grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		h.activeHandlers.Add(1)
		defer h.activeHandlers.Add(-1)
		return handler(srv, &recordingServerStream{ServerStream: ss, h: h})
	}))
	extprocv3.RegisterExternalProcessorServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = conn.Close()
		grpcSrv.GracefulStop()
	})
	h.client = extprocv3.NewExternalProcessorClient(conn)
	return h
}

func (h *grantContextHarness) permitFor(d time.Duration) func() (grantcontext.Result, error) {
	return func() (grantcontext.Result, error) { return samplePermit(h.clock.Now().Add(d)), nil }
}

func immediate(t *testing.T, response *extprocv3.ProcessingResponse) (int, map[string]string) {
	t.Helper()
	ir, ok := response.Response.(*extprocv3.ProcessingResponse_ImmediateResponse)
	require.True(t, ok, "expected an ImmediateResponse, got %T", response.Response)
	var body map[string]string
	require.NoError(t, json.Unmarshal(ir.ImmediateResponse.Body, &body))
	return int(ir.ImmediateResponse.Status.Code), body
}

var mcpCall = []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_files"}}`)

type bindingPortStub struct {
	*mockExchanger
	bind func(context.Context, *server.ExchangeResult, server.ExchangeResultBinding) (server.ExchangeResult, error)
}

func (e *bindingPortStub) ExchangeBound(ctx context.Context, _, _ string, observed *server.ExchangeResult, binding server.ExchangeResultBinding) (server.ExchangeResult, error) {
	return e.bind(ctx, observed, binding)
}

func TestGrantContext_BindingPortPrecedenceAndTerminalResponse(t *testing.T) {
	for _, headerOnly := range []bool{false, true} {
		failures := []string{"binding conflict", "exchange failure", "denial", "resolution failure"}
		if !headerOnly {
			failures = append(failures, "initial exchange failure")
		}
		for _, failure := range failures {
			t.Run(failure+"/"+map[bool]string{false: "body", true: "header-only"}[headerOnly], func(t *testing.T) {
				var binds atomic.Int32
				var h *grantContextHarness
				exchanger := &bindingPortStub{mockExchanger: &mockExchanger{exchangeFunc: func(context.Context, string, string) (server.ExchangeResult, error) {
					if failure == "initial exchange failure" {
						return server.ExchangeResult{}, errors.New("initial failure")
					}
					return server.ExchangeResult{Token: "prior"}, nil
				}}, bind: func(_ context.Context, observed *server.ExchangeResult, binding server.ExchangeResultBinding) (server.ExchangeResult, error) {
					binds.Add(1)
					assert.Equal(t, []string{"read:repo"}, binding.Scopes)
					assert.True(t, binding.GrantUpdatedAt.Equal(time.Date(2026, 10, 26, 9, 59, 0, 0, time.UTC)))
					assert.Equal(t, headerOnly, observed == nil)
					assert.Equal(t, int32(1), h.resolver.calls.Load())
					if headerOnly {
						assert.Equal(t, int32(1), h.policies.Load())
					} else {
						assert.Zero(t, h.policies.Load())
					}
					if failure == "binding conflict" {
						return server.ExchangeResult{}, server.ErrExchangeResultBindingConflict
					}
					return server.ExchangeResult{}, errors.New("replacement failure")
				}}
				h = newGrantContextHarnessWithExchanger(t, func() (grantcontext.Result, error) {
					if failure == "denial" {
						return grantcontext.Result{}, &grantcontext.DeniedError{Code: "grant_missing", ConsentURL: consentURL}
					}
					if failure == "resolution failure" {
						return grantcontext.Result{}, errors.New("resolver failure")
					}
					return samplePermit(time.Unix(1000, 0).Add(time.Minute)), nil
				}, exchanger)
				response := bindingHarnessCall(t, h, headerOnly)
				status, body := immediate(t, response)
				wantStatus := 500
				wantBinds := int32(1)
				if failure == "binding conflict" {
					wantStatus = 503
					assert.Equal(t, "exchange result binding unavailable", body["error_description"])
				}
				if failure == "denial" {
					wantStatus = 403
					wantBinds = 0
				}
				if failure == "resolution failure" {
					wantStatus = 503
					wantBinds = 0
				}
				if failure == "initial exchange failure" {
					wantBinds = 0
				}
				assert.Equal(t, wantStatus, status)
				assert.Equal(t, wantBinds, binds.Load())
				assert.Nil(t, response.GetRequestHeaders())
			})
		}
	}
}

func TestGrantContext_RejectsExpiryDuringBindingReplacement(t *testing.T) {
	for _, headerOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "body", true: "header-only"}[headerOnly], func(t *testing.T) {
			var h *grantContextHarness
			exchanger, calls := bindingExchanger(t, func(w http.ResponseWriter, call int32) {
				if call > 1 {
					h.clock.Advance(time.Minute)
				}
				bindingSuccess(w, "SYNTHETIC_PROVIDER_TOKEN", 3600)
			})
			permit := samplePermit(time.Unix(1_000, 0).Add(time.Minute))
			h = newGrantContextHarnessWithExchanger(t, func() (grantcontext.Result, error) { return permit, nil }, exchanger)
			require.Equal(t, "Bearer SYNTHETIC_PROVIDER_TOKEN", requireAuthorizationMutation(t, bindingHarnessCall(t, h, headerOnly)))
			permit.Context.Grant.UpdatedAt = "2026-10-26T10:00:00Z"
			response := bindingHarnessCall(t, h, headerOnly)
			status, body := immediate(t, response)
			assert.Equal(t, http.StatusServiceUnavailable, status)
			assert.Equal(t, map[string]string{"error": "service_unavailable", "error_description": "grant context unavailable"}, body)
			assert.Nil(t, response.GetRequestHeaders(), "expiry during replacement must precede Authorization mutation and body buffering")
			assert.Equal(t, int32(2), calls.Load(), "one replacement exchange, no retry or re-resolution on expiry")
			wantPolicies := int32(1)
			if headerOnly {
				wantPolicies++
			}
			assert.Equal(t, wantPolicies, h.policies.Load(), "expired body requests never reach policy; header-only retains its evaluated permit")
			assert.Equal(t, int32(2), h.resolver.calls.Load())
		})
	}
}

// requirePolicyInput returns the context the harness last sent to policy and fails if policy was never called.
func requirePolicyInput(t *testing.T, h *grantContextHarness) string {
	t.Helper()
	input, ok := h.lastInput.Load().(string)
	require.True(t, ok, "policy was not evaluated")
	return input
}

func TestGrantContext_BodyPathGivesPolicyPermitDerivedDirectMembers(t *testing.T) {
	var h *grantContextHarness
	h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(time.Minute)() })

	headersResp, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST", "mcp-session-id": "sess-1"},
		validTokenExchangeMetadata("mcp"), mcpCall)

	assert.Equal(t, "Bearer exchanged", requireAuthorizationMutation(t, headersResp))
	require.NotNil(t, bodyResp)
	_, allowed := bodyResp.Response.(*extprocv3.ProcessingResponse_RequestBody)
	assert.True(t, allowed)
	assert.Equal(t, int32(1), h.resolver.calls.Load())
	assert.Equal(t, int32(1), h.exchanges.Load())
	assert.JSONEq(t, `{
		"granted_permission_sets_available": true,
		"granted_permission_sets": {"ps-uuid": ["svc-uuid"]},
		"agent_session_id": "sess-1",
		"principal": "alice@example.com",
		"agent": {"id": "agent-uuid", "canonical_id": "data-assistant"},
		"resource": {"service_id": "svc-uuid", "canonical_id": "repo-api", "resource_uri": "https://api.example.com/repos", "scopes": ["read:repo"]},
		"grant": {"id": "grant-uuid", "updated_at": "2026-10-26T09:59:00Z"},
		"permission_sets": [{"id": "ps-uuid", "canonical_id": "repo-reader",
			"services": [{"id": "svc-uuid", "canonical_id": "repo-api", "scopes": ["read:repo"]}]}],
		"granted_capabilities": `+sampleGrantedCapabilitiesJSON+`
	}`, requirePolicyInput(t, h))
}

func TestGrantContext_BatchPathGivesEveryDecisionGrantedCapabilities(t *testing.T) {
	var h *grantContextHarness
	h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(time.Minute)() })
	var inputs sync.Map
	h.policyFn = func(input authorization.OPAInput) (*authorization.OPADecision, error) {
		raw, err := json.Marshal(input["context"])
		if err != nil {
			return nil, err
		}
		inputs.Store(h.policies.Load(), string(raw))
		return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
	}
	batch := []byte(`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a"}},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"b"}}]`)

	_, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), batch)

	require.NotNil(t, bodyResp)
	_, allowed := bodyResp.Response.(*extprocv3.ProcessingResponse_RequestBody)
	assert.True(t, allowed)
	require.Equal(t, int32(2), h.policies.Load())
	for _, decision := range []int32{1, 2} {
		raw, ok := inputs.Load(decision)
		require.True(t, ok, "decision %d was not evaluated", decision)
		var ctxInput map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(raw.(string)), &ctxInput))
		assert.JSONEq(t, sampleGrantedCapabilitiesJSON, string(ctxInput["granted_capabilities"]))
	}
}

func TestGrantContext_PolicyDenialIsTerminal(t *testing.T) {
	for _, headerOnly := range []bool{false, true} {
		for _, exchangeErr := range []error{nil, errors.New("exchange-error-marker"), context.Canceled, &server.BrokerExchangeError{StatusCode: 403, Code: "access_denied", ErrorURI: consentURL}} {
			t.Run(fmt.Sprintf("headers=%t/error=%v", headerOnly, exchangeErr), func(t *testing.T) {
				h := newGrantContextHarness(t, func() (grantcontext.Result, error) { return grantcontext.Result{}, &grantcontext.PolicyDeniedError{} })
				h.exchangeFn = func() (server.ExchangeResult, error) {
					return server.ExchangeResult{Token: "must-not-forward"}, exchangeErr
				}
				var response *extprocv3.ProcessingResponse
				if headerOnly {
					var err error
					response, err = sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
					require.NoError(t, err)
				} else {
					var bodyResponse *extprocv3.ProcessingResponse
					response, bodyResponse = sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), mcpCall)
					assert.Nil(t, bodyResponse)
				}
				status, body := immediate(t, response)
				assert.Equal(t, http.StatusForbidden, status)
				assert.Equal(t, map[string]string{"error": "access_denied", "error_description": "privileged client authorization failed"}, body)
				headers := map[string]string{}
				for _, h := range response.GetImmediateResponse().GetHeaders().GetSetHeaders() {
					headers[h.Header.Key] = string(h.Header.RawValue)
				}
				assert.Equal(t, "no-store", headers["cache-control"])
				assert.Equal(t, "application/json", headers["content-type"])
				assert.NotContains(t, headers, "www-authenticate")
				assert.Zero(t, h.policies.Load())
				if headerOnly {
					assert.Zero(t, h.exchanges.Load())
				} else {
					assert.Equal(t, int32(1), h.exchanges.Load())
				}
				require.Len(t, h.sentResponses(), 1)
				assert.Nil(t, response.GetRequestHeaders(), "no authorization mutation or forwarding")
			})
		}
	}
}

func TestGrantContext_EvaluationAllowCannotOverrideExchangeDeny(t *testing.T) {
	for _, headerOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("headers=%t", headerOnly), func(t *testing.T) {
			var h *grantContextHarness
			h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return samplePermit(h.clock.Now().Add(time.Minute)), nil })
			h.exchangeFn = func() (server.ExchangeResult, error) {
				return server.ExchangeResult{}, &server.BrokerExchangeError{StatusCode: 403, Code: "access_denied"}
			}
			var response *extprocv3.ProcessingResponse
			if headerOnly {
				var err error
				response, err = sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
				require.NoError(t, err)
			} else {
				var bodyResponse *extprocv3.ProcessingResponse
				response, bodyResponse = sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), mcpCall)
				assert.Nil(t, bodyResponse)
			}
			status, body := immediate(t, response)
			assert.Equal(t, http.StatusInternalServerError, status)
			assert.Equal(t, "token_exchange_failed", body["error"])
			assert.Nil(t, response.GetRequestHeaders())
		})
	}
}

func TestGrantContext_BodyPathPrecedence(t *testing.T) {
	denied := &grantcontext.DeniedError{Code: "grant_missing", ConsentURL: consentURL}
	unavailable := &grantcontext.Error{Category: grantcontext.CategoryUnavailable}
	exchangeErr := errors.New("broker exchange failed")
	tests := []struct {
		name        string
		resolveErr  error
		exchangeErr error
		status      int
		errorCode   string
	}{
		{"policy denial wins over exchange success", &grantcontext.PolicyDeniedError{}, nil, 403, "access_denied"},
		{"policy denial wins over exchange error", &grantcontext.PolicyDeniedError{}, exchangeErr, 403, "access_denied"},
		{"policy denial wins over exchange cancellation", &grantcontext.PolicyDeniedError{}, context.Canceled, 403, "access_denied"},
		{"denial wins over exchange success", denied, nil, 403, "access_denied"},
		{"denial wins over exchange error", denied, exchangeErr, 403, "access_denied"},
		{"denial wins over exchange cancellation", denied, context.Canceled, 403, "access_denied"},
		{"resolution error wins over exchange success", unavailable, nil, 503, "service_unavailable"},
		{"resolution error wins over exchange error", unavailable, exchangeErr, 503, "service_unavailable"},
		{"resolution timeout wins over exchange error", context.DeadlineExceeded, exchangeErr, 503, "service_unavailable"},
		{"resolution cancellation wins over exchange error", context.Canceled, exchangeErr, 503, "service_unavailable"},
		{"exchange error after permit", nil, exchangeErr, 500, "token_exchange_failed"},
	}
	for _, tt := range tests {
		for _, resolverFirst := range []bool{true, false} {
			t.Run(tt.name, func(t *testing.T) {
				resolverDone := make(chan struct{})
				exchangeDone := make(chan struct{})
				var h *grantContextHarness
				// Bounded so a server that serializes the calls in the other order fails instead of hanging.
				await := func(done <-chan struct{}, what string) {
					select {
					case <-done:
					case <-time.After(5 * time.Second):
						t.Errorf("timed out waiting for %s; the body path must run exchange and resolution concurrently", what)
					}
				}
				h = newGrantContextHarness(t, func() (grantcontext.Result, error) {
					if !resolverFirst {
						await(exchangeDone, "exchange")
					}
					defer close(resolverDone)
					if tt.resolveErr != nil {
						return grantcontext.Result{}, tt.resolveErr
					}
					return h.permitFor(time.Minute)()
				})
				h.exchangeFn = func() (server.ExchangeResult, error) {
					if resolverFirst {
						await(resolverDone, "resolution")
					}
					defer close(exchangeDone)
					return server.ExchangeResult{}, tt.exchangeErr
				}

				headersResp, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), mcpCall)

				assert.Nil(t, bodyResp)
				status, body := immediate(t, headersResp)
				assert.Equal(t, int32(1), h.exchanges.Load(), "both calls complete on the body path")
				assert.Equal(t, int32(1), h.resolver.calls.Load())
				assert.Zero(t, h.policies.Load())
				assert.Equal(t, tt.status, status)
				assert.Equal(t, tt.errorCode, body["error"])
				var policyDenied *grantcontext.PolicyDeniedError
				switch {
				case errors.As(tt.resolveErr, &policyDenied):
					assert.Equal(t, "privileged client authorization failed", body["error_description"])
					assert.NotContains(t, body, "error_uri")
				case tt.status == 403:
					assert.Equal(t, "delegation denied: grant_missing", body["error_description"])
					assert.Equal(t, consentURL, body["error_uri"])
				case tt.resolveErr != nil:
					assert.Equal(t, "grant context unavailable", body["error_description"])
				default:
					assert.Equal(t, "token exchange request failed", body["error_description"])
				}
			})
		}
	}
}

// A consent denial for a service that the concurrent exchange names adds the disabled-mode
// insufficient_scope challenge to the denial, so the agent can reauthorize
// (adrs/20261122-103452-virtual-service-scopes-revision-2.md).
func TestGrantContext_BodyPathConsentDenialOffersServiceScopeChallenge(t *testing.T) {
	const serviceScope = "https://broker.example.com/sessions/github"
	const metadataURL = "https://gateway.example.com/.well-known/oauth-protected-resource/mcp"
	denied := &grantcontext.DeniedError{Code: "grant_service_omitted", ConsentURL: consentURL}
	coverageErr := func(mutate func(*server.BrokerExchangeError)) error {
		err := &server.BrokerExchangeError{StatusCode: 403, Code: "access_denied", Description: "service not granted",
			ErrorURI: consentURL, Scope: serviceScope}
		if mutate != nil {
			mutate(err)
		}
		return err
	}
	const challenge = `Bearer error="insufficient_scope", error_description="delegation denied: grant_service_omitted", error_uri="` +
		consentURL + `", scope="` + serviceScope + `"`

	tests := []struct {
		name          string
		resolveErr    error
		exchangeErr   error
		metadata      *structpb.Value
		wantStatus    int
		wantChallenge string
	}{
		{name: "coverage denial with scoped exchange denial", resolveErr: denied, exchangeErr: coverageErr(nil),
			wantStatus: 403, wantChallenge: challenge},
		{name: "wrapped scoped exchange denial", resolveErr: denied, exchangeErr: fmt.Errorf("exchange: %w", coverageErr(nil)),
			wantStatus: 403, wantChallenge: challenge},
		{name: "route resource metadata follows the scope", resolveErr: denied, exchangeErr: coverageErr(nil),
			metadata: structpb.NewStringValue(metadataURL), wantStatus: 403, wantChallenge: challenge + `, resource_metadata="` + metadataURL + `"`},
		{name: "invalid route resource metadata is omitted", resolveErr: denied, exchangeErr: coverageErr(nil),
			metadata: structpb.NewStringValue("http://gateway.example.com/metadata"), wantStatus: 403, wantChallenge: challenge},
		{name: "exchange success keeps plain denial", resolveErr: denied, wantStatus: 403},
		{name: "exchange denial without scope keeps plain denial", resolveErr: denied,
			exchangeErr: coverageErr(func(e *server.BrokerExchangeError) { e.Scope = "" }), wantStatus: 403},
		{name: "invalid scope keeps plain denial", resolveErr: denied,
			exchangeErr: coverageErr(func(e *server.BrokerExchangeError) { e.Scope = "github" }), wantStatus: 403},
		{name: "another agent's consent URL keeps plain denial", resolveErr: denied,
			exchangeErr: coverageErr(func(e *server.BrokerExchangeError) {
				e.ErrorURI = "https://broker.example.com/agents/660e8400-e29b-41d4-a716-446655440000"
			}), wantStatus: 403},
		{name: "session recovery error keeps plain denial", resolveErr: denied,
			exchangeErr: coverageErr(func(e *server.BrokerExchangeError) {
				e.StatusCode, e.Code = 400, "invalid_grant"
			}), wantStatus: 403},
		{name: "transient exchange failure keeps plain denial", resolveErr: denied,
			exchangeErr: coverageErr(func(e *server.BrokerExchangeError) { e.StatusCode = 503 }), wantStatus: 403},
		{name: "non-broker exchange failure keeps plain denial", resolveErr: denied, exchangeErr: errors.New("network"), wantStatus: 403},
		{name: "resolution failure stays closed", resolveErr: &grantcontext.Error{Category: grantcontext.CategoryRejected},
			exchangeErr: coverageErr(nil), wantStatus: 503},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newGrantContextHarness(t, func() (grantcontext.Result, error) { return grantcontext.Result{}, tt.resolveErr })
			h.exchangeFn = func() (server.ExchangeResult, error) {
				if tt.exchangeErr == nil {
					return server.ExchangeResult{Token: "exchanged", Principal: "alice@example.com", AgentID: "agent-uuid"}, nil
				}
				return server.ExchangeResult{}, tt.exchangeErr
			}
			metadata := validTokenExchangeMetadata("mcp")
			if tt.metadata != nil {
				metadata.FilterMetadata[tokenExchangeMetadataNamespace].Fields["resource_metadata_url"] = tt.metadata
			}

			headersResp, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, metadata, mcpCall)

			assert.Nil(t, bodyResp)
			ir := headersResp.GetImmediateResponse()
			require.NotNil(t, ir)
			assert.Equal(t, int32(tt.wantStatus), int32(ir.Status.Code))
			assert.Zero(t, h.policies.Load())
			assert.Equal(t, tt.wantChallenge, headerMutationValue(ir.Headers, "www-authenticate"))
			assert.NotContains(t, string(ir.Body), testSubjectToken)
			var body map[string]string
			require.NoError(t, json.Unmarshal(ir.Body, &body))
			if tt.wantStatus == 403 {
				assert.Equal(t, map[string]string{"error": "access_denied", "error_description": "delegation denied: grant_service_omitted",
					"error_uri": consentURL}, body, "the Feature 054 denial body is unchanged")
			}
		})
	}
}

// The header-only path resolves before any exchange (ADR 048), so ExtProc knows no service
// scope there: a denial keeps the plain consent response and makes no extra broker call.
func TestGrantContext_HeaderOnlyDenialKeepsPlainConsentResponse(t *testing.T) {
	h := newGrantContextHarness(t, func() (grantcontext.Result, error) {
		return grantcontext.Result{}, &grantcontext.DeniedError{Code: "grant_service_omitted", ConsentURL: consentURL}
	})
	metadata := validTokenExchangeMetadata("mcp")
	metadata.FilterMetadata[tokenExchangeMetadataNamespace].Fields["resource_metadata_url"] =
		structpb.NewStringValue("https://gateway.example.com/.well-known/oauth-protected-resource/mcp")

	resp, err := sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, metadata, true)
	require.NoError(t, err)

	ir := resp.GetImmediateResponse()
	require.NotNil(t, ir)
	assert.Equal(t, int32(403), int32(ir.Status.Code))
	assert.Empty(t, headerMutationValue(ir.Headers, "www-authenticate"))
	assert.Zero(t, h.exchanges.Load())
}

func TestGrantContext_BodyPathRejectsPermitExpiredBeforePolicy(t *testing.T) {
	start := time.Unix(1_000, 0)
	h := newGrantContextHarness(t, func() (grantcontext.Result, error) { return samplePermit(start.Add(time.Second)), nil })
	h.exchangeFn = func() (server.ExchangeResult, error) {
		h.clock.Advance(time.Second)
		return server.ExchangeResult{Token: "exchanged"}, nil
	}

	headersResp, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), mcpCall)

	require.Nil(t, bodyResp, "an expired permit cannot mutate headers or start body buffering")
	assert.Nil(t, headersResp.GetRequestHeaders())
	status, body := immediate(t, headersResp)
	assert.Equal(t, 503, status)
	assert.Equal(t, "grant context unavailable", body["error_description"])
	assert.Zero(t, h.policies.Load(), "an expired permit never reaches policy")
	assert.Equal(t, int32(1), h.resolver.calls.Load(), "no re-resolution")
}

func TestGrantContext_RejectsPermitExpiredWhileBufferingBody(t *testing.T) {
	var h *grantContextHarness
	h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(time.Second)() })
	stream, err := h.client.Process(context.Background())
	require.NoError(t, err)
	require.NoError(t, stream.Send(&extprocv3.ProcessingRequest{
		MetadataContext: validTokenExchangeMetadata("mcp"),
		Request: &extprocv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: extProcHeaders(map[string]string{":method": "POST"}, false),
		},
	}))
	headersResp, err := stream.Recv()
	require.NoError(t, err)
	requireAuthorizationMutation(t, headersResp)
	h.clock.Advance(time.Second)
	require.NoError(t, stream.Send(&extprocv3.ProcessingRequest{
		Request: &extprocv3.ProcessingRequest_RequestBody{
			RequestBody: &extprocv3.HttpBody{Body: mcpCall, EndOfStream: true},
		},
	}))
	require.NoError(t, stream.CloseSend())
	bodyResp, err := stream.Recv()
	require.NoError(t, err)
	status, body := immediate(t, bodyResp)
	assert.Equal(t, 503, status)
	assert.Equal(t, "grant context unavailable", body["error_description"])
	assert.Zero(t, h.policies.Load())
	assert.Equal(t, int32(1), h.resolver.calls.Load(), "no re-resolution after buffering")
	assert.Equal(t, int32(1), h.exchanges.Load())
}

func TestGrantContext_BatchRejectsPermitExpiringBetweenDecisions(t *testing.T) {
	var h *grantContextHarness
	h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(2 * time.Second)() })
	h.policyFn = func(authorization.OPAInput) (*authorization.OPADecision, error) {
		h.clock.Advance(2 * time.Second)
		return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
	}
	batch := []byte(`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a"}},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"b"}}]`)

	_, bodyResp := sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), batch)

	require.NotNil(t, bodyResp)
	status, _ := immediate(t, bodyResp)
	assert.Equal(t, 503, status)
	assert.Equal(t, int32(1), h.policies.Load(), "the expired second decision is not evaluated")
}

func TestGrantContext_HeaderOnlyOrdering(t *testing.T) {
	t.Run("resolve, then policy, then exchange", func(t *testing.T) {
		var h *grantContextHarness
		h = newGrantContextHarness(t, func() (grantcontext.Result, error) {
			assert.Zero(t, h.policies.Load())
			return h.permitFor(time.Minute)()
		})
		h.policyFn = func(authorization.OPAInput) (*authorization.OPADecision, error) {
			assert.Zero(t, h.exchanges.Load(), "policy runs before exchange")
			return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
		}
		resp, err := sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
		require.NoError(t, err)
		assert.Equal(t, "Bearer exchanged", requireAuthorizationMutation(t, resp))
		var ctxInput map[string]any
		require.NoError(t, json.Unmarshal([]byte(requirePolicyInput(t, h)), &ctxInput))
		assert.Equal(t, true, ctxInput["granted_permission_sets_available"])
		assert.Equal(t, "alice@example.com", ctxInput["principal"])
		capabilities, err := json.Marshal(ctxInput["granted_capabilities"])
		require.NoError(t, err)
		assert.JSONEq(t, sampleGrantedCapabilitiesJSON, string(capabilities))
		for _, forbidden := range []string{"delegation", "delegation_available", "subject"} {
			assert.NotContains(t, ctxInput, forbidden)
		}
	})

	t.Run("policy deny makes no exchange call", func(t *testing.T) {
		var h *grantContextHarness
		h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(time.Minute)() })
		h.policyFn = func(authorization.OPAInput) (*authorization.OPADecision, error) {
			return &authorization.OPADecision{Action: "deny", Reasons: []string{"not repo-reader"}}, nil
		}
		resp, err := sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
		require.NoError(t, err)
		status, _ := immediate(t, resp)
		assert.Equal(t, 403, status)
		assert.Zero(t, h.exchanges.Load())
	})

	for name, tc := range map[string]struct {
		resolve func(h *grantContextHarness) (grantcontext.Result, error)
		status  int
	}{
		"denial": {func(*grantContextHarness) (grantcontext.Result, error) {
			return grantcontext.Result{}, &grantcontext.DeniedError{Code: "grant_expired", ConsentURL: consentURL}
		}, 403},
		"resolution error": {func(*grantContextHarness) (grantcontext.Result, error) {
			return grantcontext.Result{}, &grantcontext.Error{Category: grantcontext.CategoryTimeout}
		}, 503},
		"expired permit": {func(h *grantContextHarness) (grantcontext.Result, error) { return samplePermit(h.clock.Now()), nil }, 503},
	} {
		t.Run(name+" stops before policy and exchange", func(t *testing.T) {
			var h *grantContextHarness
			h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return tc.resolve(h) })
			resp, err := sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
			require.NoError(t, err)
			status, body := immediate(t, resp)
			assert.Equal(t, tc.status, status)
			assert.Zero(t, h.policies.Load())
			assert.Zero(t, h.exchanges.Load())
			assert.Equal(t, int32(1), h.resolver.calls.Load())
			assert.NotContains(t, body["error_description"], testSubjectToken)
		})
	}
}

func TestGrantContext_HeaderOnlyChecksDeadlineImmediatelyBeforePolicy(t *testing.T) {
	var h *grantContextHarness
	h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return samplePermit(h.clock.Now()), nil })

	resp, err := sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET", ":path": "/%zz"}, validTokenExchangeMetadata("mcp"), true)

	require.NoError(t, err)
	status, body := immediate(t, resp)
	assert.Equal(t, 403, status, "input construction precedes the deadline check, which runs immediately before policy as on the body path")
	assert.Equal(t, "failed to parse request protocol", body["error_description"])
	assert.Zero(t, h.policies.Load())
	assert.Zero(t, h.exchanges.Load())
}

func TestGrantContext_RejectsExpiryBeforeFinalForwarding(t *testing.T) {
	for _, path := range []string{"body", "batch", "header-only"} {
		t.Run(path, func(t *testing.T) {
			const providerToken = "expired-permit-provider-token"
			logger, logs := newJSONTestLogger()
			var h *grantContextHarness
			h = newGrantContextHarness(t, func() (grantcontext.Result, error) { return h.permitFor(time.Second)() }, logger)
			if path == "header-only" {
				h.exchangeFn = func() (server.ExchangeResult, error) {
					h.clock.Advance(time.Second)
					return server.ExchangeResult{Token: providerToken}, nil
				}
			} else {
				h.exchangeFn = func() (server.ExchangeResult, error) {
					return server.ExchangeResult{Token: providerToken, Principal: "alice@example.com", AgentID: "agent-uuid"}, nil
				}
				h.policyFn = func(authorization.OPAInput) (*authorization.OPADecision, error) {
					h.clock.Advance(time.Second)
					return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
				}
			}
			var response *extprocv3.ProcessingResponse
			if path == "header-only" {
				var err error
				response, err = sendRequestHeadersWithMetadata(t, h.client, map[string]string{":method": "GET"}, validTokenExchangeMetadata("mcp"), true)
				require.NoError(t, err)
			} else {
				body := mcpCall
				if path == "batch" {
					body = append(append([]byte("["), mcpCall...), ']')
				}
				_, response = sendHeadersThenBodyWithMetadata(t, h.client, map[string]string{":method": "POST"}, validTokenExchangeMetadata("mcp"), body)
			}
			require.NotNil(t, response)
			status, body := immediate(t, response)
			assert.Equal(t, 503, status)
			assert.Equal(t, map[string]string{"error": "service_unavailable", "error_description": "grant context unavailable"}, body)
			assert.Equal(t, int32(1), h.policies.Load())
			assert.Equal(t, int32(1), h.exchanges.Load())
			assert.Equal(t, int32(1), h.resolver.calls.Load(), "the expired permit is never re-resolved")
			assert.NotContains(t, response.String(), providerToken)
			assert.NotContains(t, response.String(), testSubjectToken)
			records := logs.records(t)
			raw, err := json.Marshal(records)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), testSubjectToken)
			assert.NotContains(t, string(raw), providerToken)
			assert.NotContains(t, string(raw), "2026-10-26T09:59:00Z")
			assert.NotContains(t, string(raw), "read:repo")
			found := false
			for _, record := range records {
				if record["event"] == "extproc.grant_context.permit_expired" {
					found = true
					assert.Equal(t, "grant_resolution", record["operation"])
				}
			}
			assert.True(t, found, "the expiry is reported through the existing credential-safe event")
		})
	}
}

func TestContextInputFromGrantContext_DeepCopiesAndIgnoresExchange(t *testing.T) {
	result := samplePermit(time.Now().Add(time.Minute))
	input := server.ContextInputFromGrantContext(&result, "sess-1")

	input.Resource.Scopes[0] = "mutated"
	input.PermissionSets[0].Services[0].Scopes[0] = "mutated"
	input.GrantedPermissionSets["ps-uuid"][0] = "mutated"
	input.GrantedCapabilities[0].CanonicalID = "mutated"

	assert.Equal(t, "read:repo", result.Context.Resource.Scopes[0])
	assert.Equal(t, "read:repo", result.Context.PermissionSets[0].Services[0].Scopes[0])
	assert.Equal(t, "svc-uuid", result.Context.PermissionSets[0].Services[0].ID)
	assert.Equal(t, "repo-browse", result.Context.GrantedCapabilities[0].CanonicalID)
	assert.Len(t, input.GrantedCapabilities, 2)
	assert.True(t, input.GrantedPermissionSetsAvailable)
	assert.Equal(t, "sess-1", input.AgentSessionID)
}

func TestGrantContext_DisabledModeMakesNoResolverCallsAndKeepsInput(t *testing.T) {
	var captured atomic.Value
	authorizer := &mockAuthorizer{evaluateFunc: func(_ context.Context, input authorization.OPAInput) (*authorization.OPADecision, error) {
		raw, _ := json.Marshal(input["context"])
		captured.Store(string(raw))
		return &authorization.OPADecision{Action: authorization.ActionAllow}, nil
	}}
	cfg := testConfig()
	cfg.Sessions.Extraction.HTTPHeader = "Mcp-Session-Id"
	client, cleanup := startTestServerWithAuthorizerConfig(t, cfg, &mockExchanger{exchangeFunc: func(context.Context, string, string) (server.ExchangeResult, error) {
		return server.ExchangeResult{Token: "t"}, nil
	}}, authorizer)
	defer cleanup()

	_, err := sendRequestHeadersWithMetadata(t, client, map[string]string{":method": "GET", "mcp-session-id": "s"}, validTokenExchangeMetadata("mcp"), true)
	require.NoError(t, err)
	assert.Equal(t, `{"granted_permission_sets_available":false,"agent_session_id":"s"}`, captured.Load())
}
