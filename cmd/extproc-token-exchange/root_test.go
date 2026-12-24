package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
	extprocserver "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/server"
)

// ---------------------------------------------------------------------------
// Signal-interrupted startup regression tests
// ---------------------------------------------------------------------------

func TestIsSignalCancellation_SignalContextCanceled_ReturnsTrue(t *testing.T) {
	// Simulate SIGINT/SIGTERM: parent context is already cancelled, and
	// the init error is context.Canceled.
	sigCtx, cancel := context.WithCancel(context.Background())
	cancel() // signal fired

	assert.True(t, isSignalCancellation(sigCtx, context.Canceled),
		"must recognise context.Canceled after signal as a clean exit")
}

func TestIsSignalCancellation_SignalContextCanceledWrappedError_ReturnsTrue(t *testing.T) {
	sigCtx, cancel := context.WithCancel(context.Background())
	cancel()

	wrapped := fmt.Errorf("OTLP connect: %w", context.Canceled)
	assert.True(t, isSignalCancellation(sigCtx, wrapped),
		"must recognise wrapped context.Canceled after signal as a clean exit")
}

func TestIsSignalCancellation_RealInitFailure_WithSignal_ReturnsFalse(t *testing.T) {
	// Signal fired, but the init failure is NOT context.Canceled — this is a
	// real startup error that happened to coincide with a signal.
	sigCtx, cancel := context.WithCancel(context.Background())
	cancel()

	realErr := fmt.Errorf("OTLP connect: connection refused")
	assert.False(t, isSignalCancellation(sigCtx, realErr),
		"must NOT treat a non-cancellation error as a clean exit, even if signal fired")
}

func TestIsSignalCancellation_NoSignal_CanceledError_ReturnsFalse(t *testing.T) {
	// No signal, but the error is context.Canceled (e.g. from a timeout).
	// Without a signal, this is a real failure.
	sigCtx := context.Background()

	assert.False(t, isSignalCancellation(sigCtx, context.Canceled),
		"must NOT treat context.Canceled as clean exit when no signal was received")
}

func TestIsSignalCancellation_NoSignal_NoError_ReturnsFalse(t *testing.T) {
	assert.False(t, isSignalCancellation(context.Background(), nil),
		"nil error must not be treated as signal cancellation")
}

func TestIsSignalCancellation_DeadlineExceeded_ReturnsFalse(t *testing.T) {
	// DeadlineExceeded is intentionally not treated as signal cancellation:
	// accepting it would mask real init timeouts if a signal arrives in the
	// narrow window between the timeout firing and the check.
	sigCtx, cancel := context.WithCancel(context.Background())
	cancel()

	assert.False(t, isSignalCancellation(sigCtx, context.DeadlineExceeded),
		"DeadlineExceeded must not be treated as signal cancellation")
}

type blockingApprovalSyncer struct {
	bootstrapStarted chan struct{}
	bootstrapRelease chan struct{}
	runStarted       chan struct{}
	stopped          chan struct{}
	bootstrapCalls   int
	runCalls         int
}

func (s *blockingApprovalSyncer) Bootstrap(context.Context) {
	s.bootstrapCalls++
	close(s.bootstrapStarted)
	<-s.bootstrapRelease
}

func (s *blockingApprovalSyncer) Run(ctx context.Context) {
	s.runCalls++
	close(s.runStarted)
	<-ctx.Done()
	close(s.stopped)
}

func TestStartApprovalSyncer_BootstrapsAsynchronouslyAndStopsOnce(t *testing.T) {
	syncer := &blockingApprovalSyncer{
		bootstrapStarted: make(chan struct{}),
		bootstrapRelease: make(chan struct{}),
		runStarted:       make(chan struct{}),
		stopped:          make(chan struct{}),
	}

	stop := startApprovalSyncer(context.Background(), syncer)
	select {
	case <-syncer.bootstrapStarted:
	case <-time.After(time.Second):
		t.Fatal("approval syncer bootstrap did not start asynchronously")
	}
	select {
	case <-syncer.runStarted:
		t.Fatal("syncer started polling before bootstrap completed")
	default:
	}

	close(syncer.bootstrapRelease)
	select {
	case <-syncer.runStarted:
	case <-time.After(time.Second):
		t.Fatal("approval syncer did not start after bootstrap")
	}
	stop()
	<-syncer.stopped
	stop()

	assert.Equal(t, 1, syncer.bootstrapCalls)
	assert.Equal(t, 1, syncer.runCalls)
}

type mockGRPCServerStopper struct {
	gracefulStarted chan struct{}
	gracefulRelease chan struct{}
	gracefulCalls   int
	stopCalls       int
}

func (m *mockGRPCServerStopper) GracefulStop() {
	m.gracefulCalls++
	if m.gracefulStarted != nil {
		select {
		case <-m.gracefulStarted:
		default:
			close(m.gracefulStarted)
		}
	}
	if m.gracefulRelease != nil {
		<-m.gracefulRelease
	}
}

func (m *mockGRPCServerStopper) Stop() {
	m.stopCalls++
	if m.gracefulRelease != nil {
		select {
		case <-m.gracefulRelease:
		default:
			close(m.gracefulRelease)
		}
	}
}

func TestStopGRPCServerWithTimeout_GracefulStopCompletes(t *testing.T) {
	stopper := &mockGRPCServerStopper{}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	stopGRPCServerWithTimeout(stopper, 50*time.Millisecond, logger)

	assert.Equal(t, 1, stopper.gracefulCalls)
	assert.Equal(t, 0, stopper.stopCalls)
}

func TestStopGRPCServerWithTimeout_ForceStopsAfterTimeout(t *testing.T) {
	stopper := &mockGRPCServerStopper{
		gracefulStarted: make(chan struct{}),
		gracefulRelease: make(chan struct{}),
	}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	done := make(chan struct{})
	go func() {
		stopGRPCServerWithTimeout(stopper, 10*time.Millisecond, logger)
		close(done)
	}()

	<-stopper.gracefulStarted
	<-done

	assert.Equal(t, 1, stopper.gracefulCalls)
	assert.Equal(t, 1, stopper.stopCalls)
}

func TestShutdownTelemetry_CallsShutdownWithTimeout(t *testing.T) {
	called := false
	var deadline time.Time
	var hasDeadline bool

	shutdownTelemetry(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), func(ctx context.Context) error {
		called = true
		deadline, hasDeadline = ctx.Deadline()
		return nil
	})

	require.True(t, called, "shutdown helper must invoke the shutdown callback")
	require.True(t, hasDeadline, "shutdown helper must bound the shutdown with a deadline")
	assert.WithinDuration(t, time.Now().Add(5*time.Second), deadline, 500*time.Millisecond,
		"shutdown helper must use the standard 5s shutdown timeout")
}

func TestShutdownTelemetry_LogsShutdownError(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	shutdownTelemetry(logger, func(context.Context) error {
		return fmt.Errorf("exporter close failed")
	})

	assert.Contains(t, logBuf.String(), "exporter close failed")
}

// recvOneProcessor accepts a single ProcessingRequest and answers it.
type recvOneProcessor struct {
	extprocv3.UnimplementedExternalProcessorServer
}

func (recvOneProcessor) Process(stream extprocv3.ExternalProcessor_ProcessServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	return stream.Send(&extprocv3.ProcessingResponse{})
}

// A BUFFERED request body reaches ExtProc as one ProcessingRequest, so the gRPC
// server must accept every body that authorization.max_body_size allows.
func TestGRPCServerOptions_AcceptsBufferedBodyUpToMaxBodySize(t *testing.T) {
	tests := []struct {
		name        string
		maxBodySize int
		bodySize    int
	}{
		{name: "body above grpc-go default within max_body_size", maxBodySize: 30 << 20, bodySize: 5 << 20},
		{name: "default max_body_size keeps grpc-go default limit", maxBodySize: 1 << 20, bodySize: 3 << 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &extprocconfig.Config{}
			cfg.GRPC.MaxConcurrentStreams = 100
			cfg.Authorization.MaxBodySize = tt.maxBodySize

			srv := grpc.NewServer(grpcServerOptions(cfg)...)
			extprocv3.RegisterExternalProcessorServer(srv, recvOneProcessor{})
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			go func() { _ = srv.Serve(listener) }()
			t.Cleanup(srv.Stop)

			conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			stream, err := extprocv3.NewExternalProcessorClient(conn).Process(ctx)
			require.NoError(t, err)

			require.NoError(t, stream.Send(&extprocv3.ProcessingRequest{
				Request: &extprocv3.ProcessingRequest_RequestBody{
					RequestBody: &extprocv3.HttpBody{Body: make([]byte, tt.bodySize), EndOfStream: true},
				},
			}))
			_, err = stream.Recv()
			require.NoError(t, err, "a %d-byte body within max_body_size=%d must reach ExtProc", tt.bodySize, tt.maxBodySize)
		})
	}
}

// listingPolicy permits tools/list and reads the assessment for each tool call.
const listingPolicy = `package aib.extproc.authz

default result := {"action": "deny"}

result := {"action": "allow"} if input.mcp.method == "tools/list"

result := {"action": "approval_required", "approval_context": {"description": aib.assessment().status}} if input.mcp.method == "tools/call"
`

type listingExchanger struct{}

func (listingExchanger) Exchange(context.Context, string, string) (extprocserver.ExchangeResult, error) {
	return extprocserver.ExchangeResult{Token: "provider-token", Principal: "alice@example.com", AgentID: "agent-1"}, nil
}

func (e listingExchanger) ExchangeBound(ctx context.Context, subject, resource string, _ *extprocserver.ExchangeResult, _ extprocserver.ExchangeResultBinding) (extprocserver.ExchangeResult, error) {
	return e.Exchange(ctx, subject, resource)
}

func (listingExchanger) Shutdown() {}

type listingPermit struct{}

func (listingPermit) Resolve(context.Context, string, string) (grantcontext.Result, bool, error) {
	return grantcontext.Result{Deadline: time.Now().Add(time.Minute), Context: grantcontext.Context{
		Principal: "alice@example.com", Agent: grantcontext.EntityRef{ID: "agent-1"},
		Resource: grantcontext.Resource{ResourceURI: "https://gateway.example.com/drive"},
		Grant:    grantcontext.Grant{ID: "grant-1", UpdatedAt: "2026-12-01T10:00:00Z"},
	}}, false, nil
}

func (listingPermit) Shutdown() {}

type listingGate struct{}

func (listingGate) Evaluate(context.Context, approval.Invocation) approval.Outcome {
	return approval.Outcome{Reason: "not approved"}
}

func (listingGate) Find(context.Context, approval.Invocation) approval.Finding {
	return approval.Finding{}
}

func (g listingGate) Apply(ctx context.Context, invocation approval.Invocation, _ approval.Finding) approval.Outcome {
	return g.Evaluate(ctx, invocation)
}

func (listingGate) PermanentDenial(context.Context, approval.Invocation, time.Duration) approval.Denial {
	return approval.DenialUnknown
}

// agentgateway sends a complete listing page in one response_body message, so the gRPC server
// must accept every page that max_listing_bytes allows.
func TestGRPCServerOptions_AcceptsAListingUpToMaxListingBytes(t *testing.T) {
	modelRequests := make(chan string, 1)
	endpoint := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		modelRequests <- string(body)
	}))
	t.Cleanup(endpoint.Close)
	policy := filepath.Join(t.TempDir(), "policy.rego")
	require.NoError(t, os.WriteFile(policy, []byte(listingPolicy), 0o600))
	cfg := &extprocconfig.Config{
		OAuth2: extprocconfig.OAuth2Config{TLS: extprocconfig.TLSConfig{AllowHTTP: true}},
		Authorization: extprocconfig.AuthorizationConfig{
			Enabled: true, EvaluationTimeout: time.Second, MaxBodySize: 1 << 20,
			Policy: extprocconfig.PolicyConfig{Path: policy, Package: "aib.extproc.authz", Decision: "result"},
			Assessment: extprocconfig.AssessmentConfig{
				Mode: extprocconfig.AssessmentModeGuidance, Endpoint: endpoint.URL, Model: "model-1", RequestTimeout: 5 * time.Second,
				MaxContextBytes: 16384, MaxListingBytes: 8 << 20, Questions: extprocconfig.DefaultAssessmentQuestions(),
				Organization: extprocconfig.AssessmentOrganizationConfig{Name: "Example Corp", Description: "Employees.", InternalDomains: []string{"example.com"}},
			},
		},
		ToolApprovals: extprocconfig.ToolApprovalsConfig{Enabled: true, RequestTimeout: time.Second},
	}
	cfg.GRPC.MaxConcurrentStreams = 100
	logger := slog.New(slog.DiscardHandler)
	authorizer, err := authorization.NewOPAAuthorizer(&cfg.Authorization, logger)
	require.NoError(t, err)
	t.Cleanup(func() { authorizer.Stop(context.Background()) })
	assessor, err := assessment.NewAssessor(context.Background(), cfg, logger)
	require.NoError(t, err)
	processor := extprocserver.NewServerWithApprovalGate(cfg, listingExchanger{}, authorizer, listingGate{}, logger).
		WithPermitResolver(listingPermit{}).WithAssessment(assessor, listingGate{})

	srv := grpc.NewServer(grpcServerOptions(cfg)...)
	extprocv3.RegisterExternalProcessorServer(srv, processor)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(16<<20)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exchange := func(messages ...*extprocv3.ProcessingRequest) *extprocv3.ProcessingResponse {
		stream, err := extprocv3.NewExternalProcessorClient(conn).Process(ctx)
		require.NoError(t, err)
		var last *extprocv3.ProcessingResponse
		for _, message := range messages {
			require.NoError(t, stream.Send(message))
			last, err = stream.Recv()
			require.NoError(t, err)
		}
		require.NoError(t, stream.CloseSend())
		return last
	}
	fields := func(values map[string]any) *structpb.Struct {
		result, err := structpb.NewStruct(values)
		require.NoError(t, err)
		return result
	}
	requestHeaders := &extprocv3.ProcessingRequest{
		Request: &extprocv3.ProcessingRequest_RequestHeaders{RequestHeaders: &extprocv3.HttpHeaders{Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{{Key: ":method", RawValue: []byte("POST")}}}}},
		MetadataContext: &corev3.Metadata{FilterMetadata: map[string]*structpb.Struct{
			"aib.tokenexchange": fields(map[string]any{"subject_token": "subject", "resource_uri": "https://gateway.example.com/drive"}),
			"agentgateway":      fields(map[string]any{"protocol": "mcp", "mcp_server": "drive"}),
		}},
	}
	requestBody := func(body string) *extprocv3.ProcessingRequest {
		return &extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_RequestBody{RequestBody: &extprocv3.HttpBody{Body: []byte(body), EndOfStream: true}}}
	}

	listing := []byte("data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"_meta\":{\"padding\":\"" + strings.Repeat("a", 5<<20) +
		"\"},\"tools\":[{\"name\":\"share\",\"description\":\"Listed description\",\"inputSchema\":{\"type\":\"object\"}}]}}\n\n")
	last := exchange(requestHeaders, requestBody(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		&extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_ResponseHeaders{ResponseHeaders: &extprocv3.HttpHeaders{Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
			{Key: ":status", RawValue: []byte("200")}, {Key: "content-type", RawValue: []byte("text/event-stream")}}}}}},
		&extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_ResponseBody{ResponseBody: &extprocv3.HttpBody{Body: listing, EndOfStream: true}}})
	returned := last.GetResponseBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetBody()
	assert.True(t, bytes.Equal(listing, returned), "the page must return without a change")

	exchange(requestHeaders, requestBody(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"share"}}`))
	select {
	case request := <-modelRequests:
		assert.Contains(t, request, "Listed description")
	default:
		t.Fatal("the store has no definition from the listing")
	}
	oversized := exchange(requestHeaders, requestBody(`{"padding":"`+strings.Repeat("a", 1<<20)+`"}`))
	assert.Contains(t, string(oversized.GetImmediateResponse().GetBody()), "request_too_large", "a request body keeps its own limit")
}
