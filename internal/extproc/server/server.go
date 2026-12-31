// Package server implements the Envoy ExtProc gRPC server for metadata-driven token exchange.
// The Server type validates token-exchange metadata, performs RFC 8693 token exchange,
// and replaces the Authorization header after success. In OPA mode, body-bearing requests
// exchange in the RequestHeaders phase and evaluate policy in the RequestBody phase;
// header-only requests evaluate policy first.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocfilterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	httpv3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
)

const (
	agentgatewayProtocolMetadataKey = "agentgateway"
	agentgatewayProtocolFieldKey    = "protocol"
	agentgatewayMCPServerFieldKey   = "mcp_server"
	tokenExchangeMetadataNamespace  = "aib.tokenexchange"
	subjectTokenFieldKey            = "subject_token"
	resourceURIFieldKey             = "resource_uri"
	resourceMetadataURLFieldKey     = "resource_metadata_url"
)

// ExchangeResult holds the result of a successful token exchange.
type ExchangeResult struct {
	handle                *tokenResultHandle
	Token                 string
	GrantedPermissionSets map[string][]string
	Principal             string
	AgentID               string
	// SubjectCategory is the broker's `human` or `agent`, empty when the broker stated none.
	SubjectCategory string
}

// Exchanger performs RFC 8693 token exchange with in-memory caching.
// Implementations must be safe for concurrent use.
type Exchanger interface {
	// Exchange exchanges subjectToken for a downstream token scoped to resourceURI.
	// ctx carries trace context and deadlines and must be passed to outbound HTTP requests.
	// Returns an ExchangeResult containing the token and any granted permission sets, or an error.
	Exchange(ctx context.Context, subjectToken, resourceURI string) (ExchangeResult, error)
	// ExchangeBound validates an observed result or exchanges after policy allow.
	ExchangeBound(ctx context.Context, subjectToken, resourceURI string, observed *ExchangeResult, binding ExchangeResultBinding) (ExchangeResult, error)
	// Shutdown releases any resources held by the exchanger (e.g., background goroutines).
	Shutdown()
}

// ApprovalGate evaluates whether an approval-required MCP tool invocation may proceed.
type ApprovalGate interface {
	Evaluate(context.Context, approval.Invocation) approval.Outcome
}

// Server implements the Envoy ExternalProcessorServer gRPC interface.
// It intercepts request headers, performs token exchange, and replaces
// the Authorization header before the request reaches the upstream.
// When an authorizer is configured, body-bearing requests exchange in the
// headers phase and evaluate OPA in the body phase; header-only requests do the reverse.
type Server struct {
	extprocv3.UnimplementedExternalProcessorServer
	cfg          *extprocconfig.Config
	exchanger    Exchanger
	authorizer   authorization.Authorizer
	approvalGate ApprovalGate
	// grantContextResolver is nil unless grant_context is enabled.
	grantContextResolver PermitResolver
	// assessor and assessmentGate are nil unless assessment is enabled.
	assessor        *assessment.Assessor
	assessmentGate  AssessmentGate
	now             func() time.Time
	logger          *slog.Logger
	requestCounter  metric.Int64Counter
	requestDuration metric.Float64Histogram
}

// requestState holds per-stream state accumulated from the RequestHeaders phase
// that is needed when processing the RequestBody phase (OPA mode only).
type requestState struct {
	subjectToken          string
	resourceURI           string
	resourceMetadata      *structpb.Value
	headers               map[string]string
	protocol              string
	targetServerName      string
	grantedPermissionSets map[string][]string
	principal             string
	agentID               string
	subjectCategory       string
	agentSessionID        string
	// delegation is the enabled-mode permit; policy may use it only before its Deadline.
	grantContext *grantcontext.Result
	// exchangeHandle identifies the exchange result of the headers phase.
	exchangeHandle *tokenResultHandle
	// listing is set if the forwarded request asks for the tools of a server.
	listing           *toolListing
	requestContext    context.Context
	finishObservation func(Diagnostic)
}

// policyContext is the OPA context for body and batch decisions: permit-derived in enabled
// mode, the exchange snapshot otherwise.
func (st *requestState) policyContext() authorization.ContextInput {
	if st.grantContext != nil {
		return contextInputFromGrantContext(st.grantContext, st.agentSessionID)
	}
	return authorization.ContextInput{SubjectCategory: st.subjectCategory, GrantedPermissionSetsAvailable: st.grantedPermissionSets != nil,
		GrantedPermissionSets: st.grantedPermissionSets, AgentSessionID: st.agentSessionID}
}

type tokenExchangeInput struct {
	subjectToken string
	resourceURI  string
	// resourceMetadata is the raw optional route metadata, validated only when a challenge
	// is produced. It never affects exchange, caching or authorization.
	resourceMetadata *structpb.Value
}

type inputRejection struct {
	code   string
	detail FailureDetail
}

func (r *inputRejection) Diagnostic() Diagnostic {
	detail := r.detail
	if detail == "" {
		detail = DetailRequestMalformed
	}
	// inputRejectionResponse answers every rejected input with a 503.
	return NewDiagnostic(StageRequestValidation, detail).asServerError(KindRejected)
}

type requestLoggerKey struct{}

type requestTraceIDKey struct{}

// NewServer creates a new ExtProc Server without OPA authorization.
// cfg provides the service configuration; exchanger performs token exchange;
// logger is used for structured logging.
// Metric instruments are obtained from the globally registered MeterProvider so
// that tests can inject a ManualReader-backed provider before calling NewServer.
func NewServer(cfg *extprocconfig.Config, exchanger Exchanger, logger *slog.Logger) *Server {
	meter := otel.GetMeterProvider().Meter("extproc")
	requestCounter, err := meter.Int64Counter("extproc.token_exchange.requests",
		metric.WithDescription("Total number of token exchange requests processed by ExtProc"),
		metric.WithUnit("{request}"))
	if err != nil {
		logger.Warn("failed to create request counter instrument", "error", err)
	}
	requestDuration, err := meter.Float64Histogram("extproc.token_exchange.duration",
		metric.WithDescription("Duration of token exchange requests in seconds"),
		metric.WithUnit("s"))
	if err != nil {
		logger.Warn("failed to create request duration instrument", "error", err)
	}
	return &Server{
		cfg:             cfg,
		exchanger:       exchanger,
		logger:          logger,
		requestCounter:  requestCounter,
		requestDuration: requestDuration,
		now:             defaultNow,
	}
}

// NewServerWithAuthorizer creates a new ExtProc Server with OPA authorization enabled.
// Body-bearing requests exchange in the headers phase, then OPA evaluates in the body phase.
// Header-only requests evaluate OPA first and exchange only after allow.
//
// This constructor is used by Phase 3+ implementation and E2E tests.
func NewServerWithAuthorizer(cfg *extprocconfig.Config, exchanger Exchanger, authorizer authorization.Authorizer, logger *slog.Logger) *Server {
	srv := NewServer(cfg, exchanger, logger)
	srv.authorizer = authorizer
	return srv
}

// NewServerWithApprovalGate creates a new ExtProc Server with OPA authorization and approval handling enabled.
func NewServerWithApprovalGate(cfg *extprocconfig.Config, exchanger Exchanger, authorizer authorization.Authorizer, gate ApprovalGate, logger *slog.Logger) *Server {
	srv := NewServerWithAuthorizer(cfg, exchanger, authorizer, logger)
	srv.approvalGate = gate
	return srv
}

func (s *Server) extractTraceContext(ctx context.Context, headers *extprocv3.HttpHeaders) context.Context {
	if !s.cfg.Telemetry.Enabled {
		return ctx
	}
	normalizeTraceparentHeaders(headers)
	ctx = otel.GetTextMapPropagator().Extract(ctx, (*headerCarrier)(headers))
	if grpcCtx, ok := extractGRPCTraceContext(ctx); ok {
		return grpcCtx
	}
	return ctx
}

// extractGRPCTraceContext extracts trace context from the ExtProc gRPC stream's
// own incoming metadata. Agentgateway injects a "traceparent" entry directly
// into this metadata when it opens the Process stream, representing
// agentgateway's own ExtProc CLIENT span: the direct, immediate caller of this
// server. That context takes precedence over any trace headers carried in the
// proxied HTTP request, which may originate from an unrelated upstream hop
// (e.g. skipper-ingress) and would otherwise orphan this span from
// agentgateway's span tree.
func extractGRPCTraceContext(ctx context.Context) (context.Context, bool) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok || len(md) == 0 {
		return ctx, false
	}
	// An inherited span must not count as a successful metadata extraction.
	extractionCtx := trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	extracted := otel.GetTextMapPropagator().Extract(extractionCtx, mdCarrier(md))
	if !trace.SpanContextFromContext(extracted).IsValid() {
		return ctx, false
	}
	return extracted, true
}

func normalizeTraceparentHeaders(headers *extprocv3.HttpHeaders) {
	if headers == nil || headers.Headers == nil {
		return
	}

	var selected *corev3.HeaderValue
	for _, header := range headers.Headers.Headers {
		if !strings.EqualFold(header.Key, "traceparent") || selected != nil {
			continue
		}
		value := header.Value
		if len(header.RawValue) > 0 {
			value = string(header.RawValue)
		}
		candidate := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": value})
		if trace.SpanContextFromContext(candidate).IsValid() {
			selected = header
		}
	}

	normalized := headers.Headers.Headers[:0]
	for _, header := range headers.Headers.Headers {
		if !strings.EqualFold(header.Key, "traceparent") || header == selected {
			normalized = append(normalized, header)
		}
	}
	headers.Headers.Headers = normalized
}

func (s *Server) withRequestLogger(ctx context.Context) (context.Context, *slog.Logger) {
	if logger, ok := ctx.Value(requestLoggerKey{}).(*slog.Logger); ok && logger != nil {
		return ctx, logger
	}

	traceID := traceIDFromContext(ctx)
	if traceID == "" {
		traceID = generateFallbackTraceID()
	}

	ctx = context.WithValue(ctx, requestTraceIDKey{}, traceID)

	logger := s.logger.With("trace_id", traceID, "actor", "anonymous")

	ctx = context.WithValue(ctx, requestLoggerKey{}, logger)
	return ctx, logger
}

func loggerFromContext(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if logger, ok := ctx.Value(requestLoggerKey{}).(*slog.Logger); ok && logger != nil {
		return logger
	}

	return fallback
}

func traceIDFromContext(ctx context.Context) string {
	if traceID, ok := ctx.Value(requestTraceIDKey{}).(string); ok && traceID != "" {
		return traceID
	}

	spanContext := trace.SpanContextFromContext(ctx)
	if spanContext.IsValid() {
		return spanContext.TraceID().String()
	}

	return ""
}

func generateFallbackTraceID() string {
	var traceID [16]byte
	if _, err := rand.Read(traceID[:]); err != nil {
		return strings.ReplaceAll(uuid.NewString(), "-", "")
	}

	return hex.EncodeToString(traceID[:])
}

func (s *Server) beginTokenExchangeObservation(ctx context.Context) (context.Context, func(Diagnostic)) {
	start := time.Now()
	tracesEnabled := s.cfg.Telemetry.Enabled && s.cfg.Telemetry.Traces.Enabled
	metricsEnabled := s.cfg.Telemetry.Enabled && s.cfg.Telemetry.Metrics.Enabled
	var span trace.Span
	if tracesEnabled {
		ctx, span = otel.Tracer("extproc").Start(ctx, "extproc.token_exchange", trace.WithSpanKind(trace.SpanKindServer))
	}
	finished := false
	return ctx, func(diagnostic Diagnostic) {
		if finished {
			return
		}
		finished = true
		attrs := diagnostic.metricAttributes()
		if tracesEnabled {
			n := len(attrs)
			if diagnostic.Outcome() == OutcomeSuccess {
				n = 4
			}
			span.SetAttributes(attrs[:n]...)
			if diagnostic.serverError != "" && diagnostic.Outcome() != OutcomeCanceled {
				span.SetAttributes(attribute.String("error.type", string(diagnostic.serverError)))
				span.SetStatus(otelcodes.Error, "token exchange failed")
			}
			span.End()
		}
		if metricsEnabled {
			options := metric.WithAttributes(attrs[:]...)
			metricCtx := context.WithoutCancel(ctx)
			if s.requestCounter != nil {
				s.requestCounter.Add(metricCtx, 1, options)
			}
			if s.requestDuration != nil {
				s.requestDuration.Record(metricCtx, time.Since(start).Seconds(), options)
			}
		}
	}
}

// Process implements the streaming ExtProc gRPC RPC.
// When OPA is disabled (authorizer == nil), RequestHeaders validates token-exchange metadata,
// exchanges it, and replaces the Authorization header. All other phases pass through unchanged.
//
// When OPA is enabled, body-bearing requests exchange validated metadata in RequestHeaders and
// evaluate policy in RequestBody. Header-only requests evaluate policy first and exchange on allow.
func (s *Server) Process(stream extprocv3.ExternalProcessor_ProcessServer) error {
	// Per-stream OPA state is populated by a preceding RequestHeaders message on the same
	// ExtProc stream and consumed by the body or header-only processing path.
	var state *requestState
	activeCtx := stream.Context()
	var listing *toolListing
	finishListing := func(complete bool) {
		if listing != nil && listing.started {
			s.assessor.FinishListing(activeCtx, listing.recorder, complete)
			listing = nil
		}
	}
	defer finishListing(false)

	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if status.Code(err) == codes.Canceled {
				return nil
			}
			logDiagnostic(activeCtx, loggerFromContext(activeCtx, s.logger), slog.LevelDebug, "stream recv error", NewDiagnostic(StageRequestValidation, DetailInternalUnclassified))
			return err
		}

		var resp *extprocv3.ProcessingResponse

		switch msg := req.Request.(type) {
		case *extprocv3.ProcessingRequest_RequestHeaders:
			activeCtx = s.extractTraceContext(stream.Context(), msg.RequestHeaders)
			activeCtx, _ = s.withRequestLogger(activeCtx)
			if s.authorizer != nil {
				resp, state = s.processRequestHeadersOPA(activeCtx, msg.RequestHeaders.EndOfStream, req, msg.RequestHeaders)
				if state != nil && msg.RequestHeaders.EndOfStream {
					// No body phase will follow. For MCP only GET (SSE streams) and POST
					// (JSON-RPC) are valid transports. POST without a body is malformed (400).
					// All other methods are unsupported (405).
					if state.protocol == "mcp" && !isMCPHeaderOnlyMethod(state.headers[":method"]) {
						if isBodyBearingMethod(state.headers[":method"]) {
							resp = immediateResponse(httpv3.StatusCode_BadRequest,
								`{"error":"invalid_request","error_description":"MCP request must have a body"}`)
						} else {
							resp = immediateResponseWithHeaders(httpv3.StatusCode_MethodNotAllowed,
								`{"error":"invalid_request","error_description":"method not supported for MCP"}`,
								map[string]string{"allow": "GET, POST"})
						}
						if state.finishObservation != nil {
							state.finishObservation(NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
						}
						state = nil
					} else {
						requestCtx := stream.Context()
						if state.requestContext != nil {
							requestCtx = state.requestContext
						}
						resp = s.processHeadersOnlyOPA(requestCtx, state)
						state = nil
					}
				}
			} else {
				resp = s.processRequestHeaders(activeCtx, req, msg.RequestHeaders)
			}

		case *extprocv3.ProcessingRequest_RequestBody:
			if state != nil {
				bodyCtx := activeCtx
				if state.requestContext != nil {
					bodyCtx = state.requestContext
				}
				activeCtx = bodyCtx
				resp = s.processRequestBody(bodyCtx, state, msg.RequestBody)
				listing = state.listing
				state = nil // consumed
			} else {
				// No OPA state from a preceding RequestHeaders phase on this stream: echo the
				// body unchanged. This preserves pass-through behavior for non-OPA traffic and
				// for any body message that arrives without prior per-stream state.
				resp = echoRequestBody(msg.RequestBody)
			}

		case *extprocv3.ProcessingRequest_ResponseHeaders:
			if listing != nil {
				listing.headers(msg.ResponseHeaders)
				if msg.ResponseHeaders.GetEndOfStream() {
					finishListing(true)
				}
			}
			resp = passThroughResponseHeaders()
			if listing != nil {
				// The route can turn off the response body, and then no tool definition arrives.
				resp.ModeOverride = &extprocfilterv3.ProcessingMode{
					ResponseBodyMode:    extprocfilterv3.ProcessingMode_FULL_DUPLEX_STREAMED,
					ResponseTrailerMode: extprocfilterv3.ProcessingMode_SEND,
				}
			}

		case *extprocv3.ProcessingRequest_ResponseBody:
			if listing != nil {
				listing.recorder.Write(msg.ResponseBody.GetBody())
				if msg.ResponseBody.GetEndOfStream() || listing.recorder.Ready() {
					finishListing(true)
				}
			}
			resp = echoResponseBody(msg.ResponseBody)

		case *extprocv3.ProcessingRequest_RequestTrailers:
			resp = passThroughRequestTrailers()

		case *extprocv3.ProcessingRequest_ResponseTrailers:
			finishListing(true)
			resp = passThroughResponseTrailers()

		default:
			resp = passThrough()
		}

		if err := stream.Send(resp); err != nil {
			diagnostic := NewDiagnostic(StageResponseWrite, DetailResponseWriteFailed)
			if stream.Context().Err() != nil {
				diagnostic = NewDiagnostic(StageResponseWrite, DetailCallerCanceled)
			}
			logDiagnostic(activeCtx, loggerFromContext(activeCtx, s.logger), slog.LevelInfo, "stream send error", diagnostic)
			return err
		}

		// After an ImmediateResponse the stream is complete.
		if _, isImmediate := resp.Response.(*extprocv3.ProcessingResponse_ImmediateResponse); isImmediate {
			return nil
		}
	}
}

// processRequestHeaders implements the primary ExtProc processing phase when OPA is disabled.
func (s *Server) processRequestHeaders(ctx context.Context, req *extprocv3.ProcessingRequest, headers *extprocv3.HttpHeaders) *extprocv3.ProcessingResponse {
	ctx = s.extractTraceContext(ctx, headers)
	ctx, finishObservation := s.beginTokenExchangeObservation(ctx)
	ctx, logger := s.withRequestLogger(ctx)
	diagnostic := SuccessDiagnostic(ExchangeUnknown)
	defer func() { finishObservation(diagnostic) }()
	input, rejection := extractTokenExchangeInput(req)
	if rejection != nil {
		diagnostic = rejection.Diagnostic()
		logDiagnostic(ctx, logger, slog.LevelWarn, "extproc: token-exchange metadata rejected", diagnostic)
		return inputRejectionResponse(rejection)
	}
	result, err := s.exchanger.Exchange(ctx, input.subjectToken, input.resourceURI)
	if err != nil {
		var response *extprocv3.ProcessingResponse
		response, diagnostic = s.exchangeErrorResponse(ctx, err, input.resourceMetadata)
		return response
	}
	logDiagnostic(ctx, logger, slog.LevelDebug, "token exchanged successfully", diagnostic)
	return replaceAuthorizationHeader("Bearer " + result.Token)
}

// processRequestHeadersOPA handles the RequestHeaders phase when OPA is enabled.
func (s *Server) processRequestHeadersOPA(ctx context.Context, endOfStream bool, req *extprocv3.ProcessingRequest, headers *extprocv3.HttpHeaders) (*extprocv3.ProcessingResponse, *requestState) {
	ctx = s.extractTraceContext(ctx, headers)
	ctx, finishObservation := s.beginTokenExchangeObservation(ctx)
	ctx, logger := s.withRequestLogger(ctx)
	finishNow := true
	diagnostic := SuccessDiagnostic(ExchangeUnknown)
	defer func() {
		if finishNow {
			finishObservation(diagnostic)
		}
	}()

	input, rejection := extractTokenExchangeInput(req)
	if rejection != nil {
		diagnostic = rejection.Diagnostic()
		logDiagnostic(ctx, logger, slog.LevelWarn, "extproc opa: token-exchange metadata rejected", diagnostic)
		return inputRejectionResponse(rejection), nil
	}
	resourceURI := input.resourceURI

	protocol, ok := extractProtocolFromMetadata(req)
	if !ok {
		diagnostic = NewDiagnostic(StageClientAuthorization, DetailPolicyConfiguration)
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: protocol metadata absent — rejecting with 403 (misconfiguration)", diagnostic)
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"protocol metadata is required when authorization is enabled"}`), nil
	}

	headerMap := extractAllHeaders(headers)
	if protocol == "mcp" && !isMCPHeaderOnlyMethod(headerMap[":method"]) && !isBodyBearingMethod(headerMap[":method"]) {
		diagnostic = NewDiagnostic(StageRequestValidation, DetailRequestMalformed)
		return immediateResponseWithHeaders(httpv3.StatusCode_MethodNotAllowed,
			`{"error":"invalid_request","error_description":"method not supported for MCP"}`,
			map[string]string{"allow": "GET, POST"}), nil
	}

	// mcp_server metadata is mandatory for MCP requests (FR-004), mirroring the
	// protocol metadata check above. It is not required for non-MCP protocols,
	// since it is never populated for those requests either way (FR-005).
	targetServerName, mcpServerOK := extractMCPServerFromMetadata(req)
	if protocol == "mcp" && !mcpServerOK {
		diagnostic = NewDiagnostic(StageClientAuthorization, DetailPolicyConfiguration)
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: mcp_server metadata absent — rejecting with 403 (misconfiguration)", diagnostic)
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"mcp_server metadata is required when authorization is enabled for MCP requests"}`), nil
	}

	state := &requestState{
		subjectToken:      input.subjectToken,
		resourceMetadata:  input.resourceMetadata,
		resourceURI:       resourceURI,
		headers:           headerMap,
		protocol:          protocol,
		targetServerName:  targetServerName,
		agentSessionID:    configuredHeader(headerMap, s.cfg.Sessions.Extraction.HTTPHeader),
		requestContext:    ctx,
		finishObservation: finishObservation,
	}

	if endOfStream {
		finishNow = false
		return passThrough(), state
	}

	var exchangeResult ExchangeResult
	var exchErr error
	if s.grantContextEnabled() {
		var grantContextErr error
		exchangeResult, state.grantContext, grantContextErr, exchErr = s.exchangeAndResolve(ctx, logger, input.subjectToken, resourceURI)
		if grantContextErr != nil {
			response, failure := s.grantContextFailureResponse(ctx, grantContextErr, exchErr, input.resourceMetadata)
			diagnostic = failure
			return response, nil
		}
	} else {
		exchangeResult, exchErr = s.exchanger.Exchange(ctx, input.subjectToken, resourceURI)
	}
	if exchErr != nil {
		response, failure := s.exchangeErrorResponse(ctx, exchErr, input.resourceMetadata)
		diagnostic = failure
		return response, nil
	}
	if state.grantContext != nil {
		exchangeResult, exchErr = s.exchangeWithGrantContext(ctx, state, &exchangeResult)
		if exchErr != nil {
			response, failure := s.exchangeErrorResponse(ctx, exchErr, input.resourceMetadata)
			diagnostic = failure
			return response, nil
		}
		if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
			diagnostic = NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable)
			return response, nil
		}
	}
	state.grantedPermissionSets = exchangeResult.GrantedPermissionSets
	state.principal = exchangeResult.Principal
	state.agentID = exchangeResult.AgentID
	state.subjectCategory = exchangeResult.SubjectCategory
	state.exchangeHandle = exchangeResult.handle
	logDiagnostic(ctx, logger, slog.LevelDebug, "opa: token exchanged in headers phase, buffering body for opa evaluation", diagnostic)
	return requestBodyBufferingResponseWithAuth("Bearer " + exchangeResult.Token), state
}

// processRequestBody handles the RequestBody phase when OPA is enabled.
// Token exchange has already occurred in the headers phase; this phase only
// evaluates OPA policy using the body and returns:
//   - allow: echo the request body unchanged (Authorization was already set)
//   - deny: 403 ImmediateResponse with JSON access_denied body
func (s *Server) processRequestBody(ctx context.Context, state *requestState, body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	ctx, logger := s.withRequestLogger(ctx)
	var bodyBytes []byte
	if body != nil {
		bodyBytes = body.Body
	}

	if state.protocol == "mcp" && isMCPHeaderOnlyMethod(state.headers[":method"]) {
		return immediateResponseWithHeaders(httpv3.StatusCode_MethodNotAllowed,
			`{"error":"invalid_request","error_description":"method not supported for MCP"}`,
			map[string]string{"allow": "GET, POST"})
	}

	maxSize := s.cfg.Authorization.MaxBodySize
	if maxSize > 0 && len(bodyBytes) > maxSize {
		logDiagnostic(ctx, logger.With("body_size", len(bodyBytes), "max_body_size", maxSize), slog.LevelWarn, "opa: request body exceeds max_body_size — rejecting", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"request_too_large","error_description":"request body exceeds maximum allowed size"}`)
	}

	if state.protocol == "mcp" {
		if trimmed := bytes.TrimLeft(bodyBytes, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
			return s.processRequestBodyBatch(ctx, state, bodyBytes, body)
		}
	}

	builder, buildErr := authorization.NewInputBuilder(state.protocol, state.headers, state.targetServerName, state.policyContext())
	if buildErr != nil {
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: failed to build request input — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"failed to parse request protocol"}`)
	}
	opaInput, buildErr := builder.Build(bodyBytes, decodeJSONBody(bodyBytes, state.protocol == "mcp"))
	if buildErr != nil {
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: failed to parse request body — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"failed to parse request protocol"}`)
	}

	if state.grantContext != nil {
		if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
			return response
		}
	}
	evaluationCtx := s.notAssessed(ctx)
	call := s.newToolCall(state, opaInput)
	if call != nil {
		evaluationCtx = assessment.WithEvaluation(ctx, call.evaluation)
	}
	decision, err := s.authorizer.Evaluate(evaluationCtx, opaInput)
	if err != nil {
		logDiagnostic(ctx, logger, slog.LevelError, "opa evaluation error — denying", NewDiagnostic(StageClientAuthorization, DetailPolicyEvaluationFailed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"authorization evaluation failed"}`)
	}

	if call != nil && s.assessmentRequested(call, decision) {
		return s.processAssessedCall(ctx, logger, state, body, opaInput, call, decision)
	}
	return s.applyDecision(ctx, logger, state, body, opaInput, decision)
}

// applyDecision applies the policy result of a request without an assessment.
func (s *Server) applyDecision(ctx context.Context, logger *slog.Logger, state *requestState, body *extprocv3.HttpBody, opaInput authorization.OPAInput, decision *authorization.OPADecision) *extprocv3.ProcessingResponse {
	if decision.Action == authorization.ActionApprovalRequired && s.approvalGate != nil {
		if state.protocol != "mcp" {
			logDiagnostic(ctx, logger, slog.LevelWarn, "opa approval-required action is not an mcp tool call", NewDiagnostic(StageClientAuthorization, DetailPolicyDenied))
			return accessDeniedResponse([]string{"approval required requests must be standalone MCP tool calls"})
		}
		message, _ := opaInput["parsed_body"].(map[string]any)
		invocation, rawID, invocationErr := approvalInvocation(message, state, decision)
		if invocationErr != nil {
			logDiagnostic(ctx, logger, slog.LevelWarn, "opa approval-required request is not a standalone tool call", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
			return accessDeniedResponse([]string{"approval required requests must be standalone MCP tool calls"})
		}
		if state.grantContext != nil {
			if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
				return response
			}
		}
		// The permit deadline was checked immediately before the gate. A granted
		// approval may already be consumed, so expiry during the gate's broker call
		// does not discard it (ADR 048 §10).
		return approvalResponse(s.approvalGate.Evaluate(ctx, invocation), rawID, body)
	}
	if decision.Action == authorization.ActionApprovalRequired {
		return accessDeniedResponse([]string{"approval_required is not yet supported"})
	}
	if decision.Action != authorization.ActionAllow {
		logDiagnostic(ctx, logger, slog.LevelInfo, "opa denied request", NewDiagnostic(StageClientAuthorization, DetailPolicyDenied))
		return accessDeniedResponse(decision.Reasons)
	}
	logDiagnostic(ctx, logger, slog.LevelDebug, "opa allowed request, echoing body", SuccessDiagnostic(ExchangeUnknown))
	state.listing = s.newToolListing(state, opaInput)
	return s.forwardRequestBody(ctx, logger, state, body)
}

// processHeadersOnlyOPA handles header-only requests in OPA mode (end_of_stream=true in
// the headers phase, meaning no body phase will follow). It evaluates OPA with an empty
// body and performs token exchange, returning a headers-phase response on success.
// Deny and exchange errors return ImmediateResponse, identical to the body path.
func (s *Server) processHeadersOnlyOPA(ctx context.Context, state *requestState) *extprocv3.ProcessingResponse {
	ctx, logger := s.withRequestLogger(ctx)
	diagnostic := SuccessDiagnostic(ExchangeUnknown)
	if state.finishObservation != nil {
		defer func() {
			state.finishObservation(diagnostic)
		}()
	}

	contextInput := authorization.ContextInput{GrantedPermissionSetsAvailable: false, AgentSessionID: state.agentSessionID}
	if s.grantContextEnabled() {
		result, grantContextErr := s.resolveGrantContext(ctx, logger, state.subjectToken, state.resourceURI)
		if grantContextErr != nil {
			var response *extprocv3.ProcessingResponse
			response, diagnostic = s.grantContextFailureResponse(ctx, grantContextErr, nil, nil)
			return response
		}
		state.grantContext = result
		contextInput = contextInputFromGrantContext(result, state.agentSessionID)
	}
	opaInput, buildErr := authorization.BuildOPAInputHeadersOnlyWithContext(state.protocol, state.headers, state.targetServerName, contextInput)
	if buildErr != nil {
		diagnostic = NewDiagnostic(StageRequestValidation, DetailRequestMalformed)
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: failed to build input for header-only request — denying", diagnostic)
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"failed to parse request protocol"}`)
	}

	if state.grantContext != nil {
		if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
			diagnostic = NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable)
			return response
		}
	}
	decision, err := s.authorizer.Evaluate(s.notAssessed(ctx), opaInput)
	if err != nil {
		diagnostic = NewDiagnostic(StageClientAuthorization, DetailPolicyEvaluationFailed)
		logDiagnostic(ctx, logger, slog.LevelError, "opa evaluation error — denying", diagnostic)
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"authorization evaluation failed"}`)
	}

	if decision.Action != "allow" {
		diagnostic = NewDiagnostic(StageClientAuthorization, DetailPolicyDenied)
		logDiagnostic(ctx, logger, slog.LevelInfo, "opa denied header-only request", diagnostic)
		return accessDeniedResponse(decision.Reasons)
	}

	var exchangeResult ExchangeResult
	var exchErr error
	if state.grantContext != nil {
		exchangeResult, exchErr = s.exchangeWithGrantContext(ctx, state, nil)
	} else {
		exchangeResult, exchErr = s.exchanger.Exchange(ctx, state.subjectToken, state.resourceURI)
	}
	if exchErr != nil {
		response, failure := s.exchangeErrorResponse(ctx, exchErr, state.resourceMetadata)
		diagnostic = failure
		return response
	}
	if state.grantContext != nil {
		if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
			diagnostic = NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable)
			return response
		}
	}
	logDiagnostic(ctx, logger, slog.LevelDebug, "opa allowed header-only request, token exchanged successfully", diagnostic)
	return replaceAuthorizationHeader("Bearer " + exchangeResult.Token)
}

// processRequestBodyBatch evaluates each JSON-RPC batch element independently.
// A malformed envelope denies the whole batch before any policy evaluation.
func (s *Server) processRequestBodyBatch(ctx context.Context, state *requestState, bodyBytes []byte, body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	ctx, logger := s.withRequestLogger(ctx)
	messages, err := decodeJSONBatch(bodyBytes)
	if err != nil {
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: failed to parse batch body — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"failed to parse batch request"}`)
	}
	if len(messages) == 0 {
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: empty batch body — rejecting as malformed", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"empty batch is not valid JSON-RPC 2.0"}`)
	}
	builder, err := authorization.NewInputBuilder(state.protocol, state.headers, state.targetServerName, state.policyContext())
	if err != nil {
		logDiagnostic(ctx, logger, slog.LevelWarn, "opa: failed to build input for batch — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
		return immediateResponse(httpv3.StatusCode_Forbidden,
			`{"error":"access_denied","error_description":"failed to parse batch request"}`)
	}

	var (
		denied      bool
		denyReasons []string
	)
	for i, message := range messages {
		if _, err := authorization.ParseMCPMessage(message.parsed); err != nil {
			logDiagnostic(ctx, logger.With("index", i), slog.LevelWarn, "opa: invalid batch element — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
			denied = true
			denyReasons = append(denyReasons, "batch element could not be evaluated")
			continue
		}
		opaInput, buildErr := builder.Build(message.raw, message.parsed)
		if buildErr != nil {
			logDiagnostic(ctx, logger.With("index", i), slog.LevelWarn, "opa: failed to build input for batch element — denying", NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
			denied = true
			denyReasons = append(denyReasons, "failed to parse batch element")
			continue
		}
		if state.grantContext != nil {
			if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
				return response
			}
		}
		evaluationCtx := s.notAssessed(ctx)
		decision, evalErr := s.authorizer.Evaluate(evaluationCtx, opaInput)
		if evalErr != nil {
			logDiagnostic(ctx, logger.With("index", i), slog.LevelError, "opa evaluation error for batch element — denying", NewDiagnostic(StageClientAuthorization, DetailPolicyEvaluationFailed))
			denied = true
			denyReasons = append(denyReasons, "authorization evaluation failed")
			continue
		}
		if decision.Action != authorization.ActionAllow {
			denied = true
			if decision.Action == authorization.ActionApprovalRequired {
				denyReasons = append(denyReasons, "approval required tool calls must be re-issued as standalone requests")
				continue
			}
			if len(decision.Reasons) > 0 {
				denyReasons = append(denyReasons, decision.Reasons...)
			} else {
				denyReasons = append(denyReasons, "access denied")
			}
		} else if s.skipsAssessment(evaluationCtx, opaInput, decision) {
			denied = true
			denyReasons = append(denyReasons, reasonAssessmentNeedsStandaloneCall)
		}
	}

	if denied {
		logDiagnostic(ctx, logger, slog.LevelInfo, "opa denied batch request", NewDiagnostic(StageClientAuthorization, DetailPolicyDenied))
		return accessDeniedResponse(denyReasons)
	}

	logDiagnostic(ctx, logger, slog.LevelDebug, "opa allowed batch, echoing body", SuccessDiagnostic(ExchangeUnknown))
	return s.forwardRequestBody(ctx, logger, state, body)
}

func decodeJSONBody(body []byte, isMCP bool) any {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var parsed any
	var err error
	if isMCP {
		parsed, err = decodeMCPMessage(decoder)
	} else {
		err = decoder.Decode(&parsed)
	}
	if err != nil || len(bytes.TrimSpace(body[decoder.InputOffset():])) != 0 {
		return nil
	}
	return parsed
}

func decodeMCPMessage(decoder *json.Decoder) (map[string]any, error) {
	opening, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if opening != json.Delim('{') {
		return nil, errors.New("MCP message must be a JSON object")
	}
	message, exactParams, err := decodeMCPObject(decoder, false)
	if err != nil {
		return nil, err
	}
	// An MCP server can ignore a member name with a different case, and run the tool without it.
	if message["method"] == "tools/call" && !exactParams {
		return nil, errors.New("MCP tool call member has a different case")
	}
	return message, nil
}

// decodeMCPObject reads a message or its params. exactParams is false if the name of a "name" or
// "arguments" member of the params has a different case.
func decodeMCPObject(decoder *json.Decoder, params bool) (object map[string]any, exactParams bool, err error) {
	object = make(map[string]any)
	exactParams = true
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, false, err
		}
		key := token.(string) //nolint:forcetypeassert // the decoder is at a member name of an object, and a name is a string
		if params {
			for _, field := range [...]string{"name", "arguments"} {
				if strings.EqualFold(key, field) {
					exactParams = exactParams && key == field
					key = field
					break
				}
			}
		} else {
			for _, field := range [...]string{"jsonrpc", "id", "method", "params"} {
				if strings.EqualFold(key, field) {
					key = field
					break
				}
			}
		}
		if _, exists := object[key]; exists {
			return nil, false, errors.New("duplicate MCP object member")
		}
		var value any
		switch {
		case params && (key == "name" || key == "arguments"):
			value, err = decodeExactMCPValue(decoder)
		case !params && key == "params":
			var opening json.Token
			opening, err = decoder.Token()
			if err != nil {
				return nil, false, err
			}
			if opening != nil {
				if opening != json.Delim('{') {
					return nil, false, errors.New("MCP params must be an object")
				}
				value, exactParams, err = decodeMCPObject(decoder, true)
			}
		default:
			err = decoder.Decode(&value)
		}
		if err != nil {
			return nil, false, err
		}
		object[key] = value
	}
	closing, err := decoder.Token()
	if err != nil {
		return nil, false, err
	}
	if closing != json.Delim('}') {
		return nil, false, errors.New("invalid MCP object")
	}
	return object, exactParams, nil
}

// decodeExactMCPValue rejects two members with one name at each depth, invalid UTF-8, and unpaired
// surrogates. ExtProc forwards the original body, thus an MCP server could read a value that the
// policy, the decision model, and the approver did not get.
func decodeExactMCPValue(decoder *json.Decoder) (any, error) {
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	if !jsontext.Value(raw).IsValid() {
		return nil, errors.New("ambiguous MCP tool name or argument")
	}
	exact := json.NewDecoder(bytes.NewReader(raw))
	exact.UseNumber()
	var value any
	err := exact.Decode(&value)
	return value, err
}

type decodedBatchMessage struct {
	raw    []byte
	parsed any
}

func decodeJSONBatch(body []byte) ([]decodedBatchMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	opening, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if opening != json.Delim('[') {
		return nil, errors.New("batch must be a JSON array")
	}
	var messages []decodedBatchMessage
	for decoder.More() {
		start := decoder.InputOffset()
		parsed, err := decodeMCPMessage(decoder)
		if err != nil {
			return nil, err
		}
		raw := bytes.TrimLeft(body[start:decoder.InputOffset()], " \t\r\n,")
		messages = append(messages, decodedBatchMessage{raw: raw, parsed: parsed})
	}
	closing, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if closing != json.Delim(']') || len(bytes.TrimSpace(body[decoder.InputOffset():])) != 0 {
		return nil, errors.New("invalid batch JSON")
	}
	return messages, nil
}

// tokenExchangeErrorResponse maps a token exchange error to the appropriate ImmediateResponse.
// Handles ErrAssertionExpired (503), ErrCircuitOpen (503), and generic failures (500).
// BrokerExchangeError with error_uri is handled by callers before reaching this function.
func (s *Server) tokenExchangeErrorResponse(ctx context.Context, err error) *extprocv3.ProcessingResponse {
	logger := loggerFromContext(ctx, s.logger)
	metadata := metadataFromError(ctx, err)
	diagnostic := diagnosticFromError(ctx, err)
	if errors.Is(err, ErrAssertionExpired) {
		logOperationError(ctx, logger, slog.LevelError, "token exchange failed: client assertion expired", metadata, diagnostic)
		return immediateResponse(httpv3.StatusCode_ServiceUnavailable,
			`{"error":"service_unavailable","error_description":"client assertion expired"}`)
	}
	if errors.Is(err, ErrCircuitOpen) {
		logOperationError(ctx, logger, slog.LevelWarn, "token exchange rejected: circuit breaker is open", metadata, diagnostic)
		return immediateResponse(httpv3.StatusCode_ServiceUnavailable,
			`{"error":"service_unavailable","error_description":"circuit breaker is open"}`)
	}
	logOperationError(ctx, logger, slog.LevelError, "token exchange failed", metadata, diagnostic)
	return immediateResponse(httpv3.StatusCode_InternalServerError,
		`{"error":"token_exchange_failed","error_description":"token exchange request failed"}`)
}

func accessDeniedResponse(reasons []string) *extprocv3.ProcessingResponse {
	body403, _ := json.Marshal(map[string]string{
		"error":             "access_denied",
		"error_description": strings.Join(reasons, "; "),
	})
	return immediateResponse(httpv3.StatusCode_Forbidden, string(body403))
}

func (s *Server) exchangeErrorResponse(ctx context.Context, err error, resourceMetadata *structpb.Value) (*extprocv3.ProcessingResponse, Diagnostic) {
	if errors.Is(err, ErrExchangeResultBindingConflict) {
		diagnostic := NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable)
		logger := loggerFromContext(ctx, s.logger)
		logDiagnostic(ctx, logger.With("event", "extproc.grant_context.unavailable", "error_kind", KindUnavailable), slog.LevelWarn, "exchange result binding conflicted", diagnostic)
		return immediateResponse(httpv3.StatusCode_ServiceUnavailable, grantContextBindingUnavailableBody), diagnostic
	}
	if errors.Is(err, errInvalidGrantTimestamp) {
		diagnostic := NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindInvalidResponse)
		logger := loggerFromContext(ctx, s.logger)
		logDiagnostic(ctx, logger.With("event", "extproc.grant_context.unavailable", "error_kind", KindInvalidResponse), slog.LevelWarn, "grant timestamp invalid", diagnostic)
		return immediateResponse(httpv3.StatusCode_ServiceUnavailable, grantContextUnavailableBody), diagnostic
	}
	metadata := metadataFromError(ctx, err)
	diagnostic := diagnosticFromError(ctx, err)
	var brokerErr *BrokerExchangeError
	hasBrokerError := errors.As(err, &brokerErr)
	if s.cfg.Telemetry.Enabled && s.cfg.Telemetry.Traces.Enabled {
		span := trace.SpanFromContext(ctx)
		span.SetAttributes(
			attribute.String("token_exchange.operation", string(metadata.Operation())),
			attribute.String("error.type", string(metadata.Kind())),
			attribute.String("token_exchange.dependency", string(metadata.Dependency())),
		)
		if hasBrokerError {
			span.SetAttributes(
				attribute.Int("token_exchange.broker_status_code", metadata.StatusCode()),
				attribute.String("token_exchange.oauth_error_code", metadata.OAuthCode()),
			)
		}
	}
	logger := loggerFromContext(ctx, s.logger)
	if hasBrokerError && brokerErr.isAgentSubjectDenial() && !isTransientBrokerError(err) {
		logOperationError(ctx, logger, slog.LevelWarn, "token exchange denied for an agent subject", metadata, diagnostic,
			slog.String("event", "extproc.token_exchange.agent_subject_denied"), slog.String("subject_category", agentSubjectCategory))
		return agentSubjectDenialResponse(brokerErr.Description), diagnostic
	}
	if hasBrokerError && brokerErr.ErrorURI != "" && !isTransientBrokerError(err) {
		metadataURL := challengeResourceMetadataURL(ctx, logger, resourceMetadata, metadata, diagnostic)
		logOperationError(ctx, logger, slog.LevelInfo, "token exchange requires re-authentication — returning 403 insufficient_scope challenge", metadata, diagnostic,
			slog.Bool("token_exchange.challenge_scope_present", validChallengeScope(brokerErr.Scope)),
			slog.Bool("token_exchange.challenge_resource_metadata_present", metadataURL != ""))
		return reauthChallengeResponse(brokerErr.ErrorURI, brokerErr.Description, brokerErr.Scope, metadataURL), diagnostic
	}

	return s.tokenExchangeErrorResponse(ctx, err), diagnostic.asServerError(metadata.Kind())
}

func extractTokenExchangeInput(req *extprocv3.ProcessingRequest) (tokenExchangeInput, *inputRejection) {
	if req == nil || req.MetadataContext == nil {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_subject_token"}
	}

	metadata, ok := req.MetadataContext.FilterMetadata[tokenExchangeMetadataNamespace]
	if !ok || metadata == nil || metadata.Fields == nil {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_subject_token"}
	}

	subjectToken, ok := metadataStringField(metadata.Fields, subjectTokenFieldKey)
	if !ok {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_subject_token"}
	}
	if strings.TrimSpace(subjectToken) == "" {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_subject_token"}
	}
	if len(subjectToken) >= len("bearer ") && strings.EqualFold(subjectToken[:len("bearer ")], "bearer ") {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_subject_token"}
	}

	resourceURI, ok := metadataStringField(metadata.Fields, resourceURIFieldKey)
	if !ok {
		detail := DetailRequestMalformed
		if metadata.Fields[resourceURIFieldKey] == nil {
			detail = DetailResourceMissing
		}
		return tokenExchangeInput{}, &inputRejection{code: "invalid_resource", detail: detail}
	}
	if strings.TrimSpace(resourceURI) == "" {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_resource", detail: DetailResourceMissing}
	}
	if !validateResourceURI(resourceURI) {
		return tokenExchangeInput{}, &inputRejection{code: "invalid_resource"}
	}

	return tokenExchangeInput{subjectToken: subjectToken, resourceURI: resourceURI, resourceMetadata: metadata.Fields[resourceMetadataURLFieldKey]}, nil
}

func metadataStringField(fields map[string]*structpb.Value, key string) (string, bool) {
	value, ok := fields[key]
	if !ok || value == nil {
		return "", false
	}

	stringValue, ok := value.GetKind().(*structpb.Value_StringValue)
	if !ok {
		return "", false
	}

	return stringValue.StringValue, true
}

// extractProtocolFromMetadata extracts the agentgateway protocol value from the
// MetadataContext FilterMetadata.
//
// Returns (protocol, true) when the agentgateway metadata key is present and contains
// a non-empty protocol string. The returned protocol may be any value (e.g. "mcp",
// "a2a", or an unrecognised string).
//
// Returns ("", false) when the metadata is entirely absent — i.e. MetadataContext is
// nil, the "agentgateway" key is missing, or the protocol field is absent or empty.
// Callers in OPA mode MUST reject the request with 403 on a false return (FR-003).
//
// The metadata structure is: FilterMetadata["agentgateway"]["protocol"] = "<type>".
func extractProtocolFromMetadata(req *extprocv3.ProcessingRequest) (string, bool) {
	if req.MetadataContext == nil {
		return "", false
	}
	agwMeta, ok := req.MetadataContext.FilterMetadata[agentgatewayProtocolMetadataKey]
	if !ok || agwMeta == nil {
		return "", false
	}
	fields := agwMeta.GetFields()
	if fields == nil {
		return "", false
	}
	protoVal, ok := fields[agentgatewayProtocolFieldKey]
	if !ok || protoVal == nil {
		return "", false
	}
	// GetStringValue returns "" for non-string protobuf Values.
	v := protoVal.GetStringValue()
	if v == "" {
		return "", false
	}
	return v, true
}

// extractMCPServerFromMetadata extracts the agentgateway mcp_server value from the
// MetadataContext FilterMetadata. This is agentgateway routing metadata identifying
// which downstream MCP server the request targets — not an MCP protocol field.
//
// Like extractProtocolFromMetadata, callers in OPA mode MUST reject the request with
// 403 on a false return when protocol == "mcp" (FR-004) — mcp_server is mandatory for
// MCP requests. It is not required for non-MCP protocols, since it is never populated
// for those requests either way (FR-005).
//
// Returns (server, true) when the agentgateway metadata key is present and contains a
// non-empty mcp_server string. Returns ("", false) when MetadataContext is entirely
// nil, the "agentgateway" key is missing, or the mcp_server field is absent or empty.
//
// The metadata structure is: FilterMetadata["agentgateway"]["mcp_server"] = "<name>".
func extractMCPServerFromMetadata(req *extprocv3.ProcessingRequest) (string, bool) {
	if req.MetadataContext == nil {
		return "", false
	}
	agwMeta, ok := req.MetadataContext.FilterMetadata[agentgatewayProtocolMetadataKey]
	if !ok || agwMeta == nil {
		return "", false
	}
	fields := agwMeta.GetFields()
	if fields == nil {
		return "", false
	}
	serverVal, ok := fields[agentgatewayMCPServerFieldKey]
	if !ok || serverVal == nil {
		return "", false
	}
	v := serverVal.GetStringValue()
	if v == "" {
		return "", false
	}
	return v, true
}

// extractAllHeaders returns all request headers as a lowercase-key map.
func extractAllHeaders(headers *extprocv3.HttpHeaders) map[string]string {
	result := make(map[string]string)
	if headers == nil || headers.Headers == nil {
		return result
	}
	for _, h := range headers.Headers.Headers {
		key := strings.ToLower(h.Key)
		if len(h.RawValue) > 0 {
			result[key] = string(h.RawValue)
		} else {
			result[key] = h.Value
		}
	}
	return result
}

// requestBodyBufferingResponseWithAuth returns a HeadersResponse that sets the exchanged
// Authorization header and instructs Envoy/proxy to buffer the full request body for the
// body phase. By including the auth mutation in the headers-phase response, proxies that
// only apply header mutations from the first ExtProc response (e.g. agentgateway) will
// correctly forward the exchanged token to the upstream.
func requestBodyBufferingResponseWithAuth(authValue string) *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_RequestHeaders{
			RequestHeaders: &extprocv3.HeadersResponse{
				Response: &extprocv3.CommonResponse{
					HeaderMutation: &extprocv3.HeaderMutation{
						SetHeaders: []*corev3.HeaderValueOption{
							{
								Header: &corev3.HeaderValue{
									Key:      "authorization",
									RawValue: []byte(authValue),
								},
							},
						},
					},
				},
			},
		},
		ModeOverride: &extprocfilterv3.ProcessingMode{
			RequestBodyMode: extprocfilterv3.ProcessingMode_BUFFERED,
		},
	}
}

// extractHeader returns the first matching header value (case-insensitive key match),
// preferring RawValue over Value. It is used for trace propagation and transport metadata.
func extractHeader(headers *extprocv3.HttpHeaders, name string) string {
	if headers == nil || headers.Headers == nil {
		return ""
	}
	nameLower := strings.ToLower(name)
	for _, h := range headers.Headers.Headers {
		if strings.ToLower(h.Key) == nameLower {
			if len(h.RawValue) > 0 {
				return string(h.RawValue)
			}
			return h.Value
		}
	}
	return ""
}

// validateResourceURI checks that resourceURI is a non-empty absolute URI with
// an HTTP or HTTPS scheme and a non-empty host.
func validateResourceURI(resourceURI string) bool {
	u, err := url.ParseRequestURI(resourceURI)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// headerCarrier adapts ExtProc headers to the OTel TextMapCarrier interface.
// Get is key-aware: list-valued propagation headers (baggage, tracestate) are
// comma-joined per RFC 9110 §5.2; single-valued headers (traceparent, b3, etc.)
// return first-match only, consistent with http.Header.Get().
type headerCarrier extprocv3.HttpHeaders

// listValuedPropagationHeaders are propagation headers whose spec allows
// multiple header fields to be combined with commas (RFC 9110 §5.2).
var listValuedPropagationHeaders = map[string]bool{
	"baggage":    true,
	"tracestate": true,
}

func (c *headerCarrier) Get(key string) string {
	if !listValuedPropagationHeaders[strings.ToLower(key)] {
		return extractHeader((*extprocv3.HttpHeaders)(c), key)
	}
	if c == nil || c.Headers == nil {
		return ""
	}
	keyLower := strings.ToLower(key)
	var vals []string
	for _, h := range c.Headers.Headers {
		if strings.ToLower(h.Key) == keyLower {
			if len(h.RawValue) > 0 {
				vals = append(vals, string(h.RawValue))
			} else if h.Value != "" {
				vals = append(vals, h.Value)
			}
		}
	}
	return strings.Join(vals, ",")
}

func (c *headerCarrier) Set(key string, value string) {
	// Extraction-only carrier: Set is intentionally a no-op because ExtProc
	// responses don't inject trace headers. If Inject() is called on this
	// carrier (via otel.GetTextMapPropagator().Inject()), injected headers
	// will be silently dropped. Implement Set with header mutation if
	// response header injection becomes needed.
}

func (c *headerCarrier) Keys() []string {
	if c == nil || c.Headers == nil {
		return []string{}
	}
	seen := make(map[string]struct{}, len(c.Headers.Headers))
	keys := make([]string, 0, len(c.Headers.Headers))
	for _, h := range c.Headers.Headers {
		lower := strings.ToLower(h.Key)
		if _, dup := seen[lower]; !dup {
			seen[lower] = struct{}{}
			keys = append(keys, h.Key)
		}
	}
	return keys
}

// mdCarrier adapts gRPC metadata.MD to the OTel TextMapCarrier interface, so
// trace context injected directly into an ExtProc gRPC call's own metadata
// (as opposed to the proxied HTTP request's headers) can be extracted with
// the same configured propagator.
type mdCarrier metadata.MD

func (c mdCarrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (c mdCarrier) Set(key string, value string) {
	metadata.MD(c).Set(key, value)
}

func (c mdCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// replaceAuthorizationHeader builds a ProcessingResponse that replaces the
// Authorization header with the provided value.
func replaceAuthorizationHeader(value string) *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_RequestHeaders{
			RequestHeaders: &extprocv3.HeadersResponse{
				Response: &extprocv3.CommonResponse{
					HeaderMutation: &extprocv3.HeaderMutation{
						SetHeaders: []*corev3.HeaderValueOption{
							{
								Header: &corev3.HeaderValue{
									Key:      "authorization",
									RawValue: []byte(value),
								},
							},
						},
					},
				},
			},
		},
	}
}

// immediateResponse builds a ProcessingResponse_ImmediateResponse with the given
// HTTP status code and JSON body. Used for error responses (403, 500, 503).
// isMCPHeaderOnlyMethod reports whether an HTTP method is a valid MCP transport
// that legitimately carries no request body. Only GET is explicitly allowed:
// it is used for SSE stream connections and protocol upgrade handshakes.
func isMCPHeaderOnlyMethod(method string) bool {
	return strings.ToUpper(method) == "GET"
}

// isBodyBearingMethod reports whether an HTTP method is the MCP JSON-RPC transport method.
// MCP uses POST exclusively for JSON-RPC messages.
func isBodyBearingMethod(method string) bool {
	return strings.ToUpper(method) == "POST"
}

func invalidSubjectTokenResponse() *extprocv3.ProcessingResponse {
	return immediateResponse(httpv3.StatusCode_ServiceUnavailable,
		`{"error":"invalid_subject_token","error_description":"subject token metadata is missing or invalid"}`)
}

func invalidResourceResponse() *extprocv3.ProcessingResponse {
	return immediateResponse(httpv3.StatusCode_ServiceUnavailable,
		`{"error":"invalid_resource","error_description":"resource metadata is missing or invalid"}`)
}

func inputRejectionResponse(rejection *inputRejection) *extprocv3.ProcessingResponse {
	if rejection.code == "invalid_resource" {
		return invalidResourceResponse()
	}
	return invalidSubjectTokenResponse()
}

func immediateResponse(code httpv3.StatusCode, body string) *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_ImmediateResponse{
			ImmediateResponse: &extprocv3.ImmediateResponse{
				Status: &httpv3.HttpStatus{Code: code},
				Headers: &extprocv3.HeaderMutation{
					SetHeaders: []*corev3.HeaderValueOption{
						{
							Header: &corev3.HeaderValue{
								Key:      "content-type",
								RawValue: []byte("application/json"),
							},
						},
					},
				},
				Body: []byte(body),
			},
		},
	}
}

// immediateResponseWithHeaders adds headers to the standard JSON content type for
// 405 Allow and 403 WWW-Authenticate responses.
func immediateResponseWithHeaders(code httpv3.StatusCode, body string, extra map[string]string) *extprocv3.ProcessingResponse {
	headers := []*corev3.HeaderValueOption{
		{Header: &corev3.HeaderValue{Key: "content-type", RawValue: []byte("application/json")}},
	}
	for k, v := range extra {
		headers = append(headers, &corev3.HeaderValueOption{
			Header: &corev3.HeaderValue{Key: k, RawValue: []byte(v)},
		})
	}
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_ImmediateResponse{
			ImmediateResponse: &extprocv3.ImmediateResponse{
				Status:  &httpv3.HttpStatus{Code: code},
				Headers: &extprocv3.HeaderMutation{SetHeaders: headers},
				Body:    []byte(body),
			},
		},
	}
}

// urlElicitationResponse builds an MCP URL elicitation JSON-RPC response.
func urlElicitationResponse(approvalURL, message string, rawID json.RawMessage) *extprocv3.ProcessingResponse {
	return immediateResponse(httpv3.StatusCode_OK, urlElicitationBody(approvalURL, message, rawID))
}

func urlElicitationBody(url, message string, rawID json.RawMessage) string {
	elicitErr := mcp.URLElicitationRequiredError{Elicitations: []mcp.ElicitationParams{{Mode: mcp.ElicitationModeURL, ElicitationID: uuid.New().String(), URL: url, Message: message}}}
	jsonRPCErr := elicitErr.JSONRPCError()
	if rawID != nil {
		jsonRPCErr.ID = mcp.NewRequestId(rawID)
	}
	jsonRPCErr.Error.Message = message
	body, _ := json.Marshal(jsonRPCErr)
	return string(body)
}

func configuredHeader(headers map[string]string, name string) string {
	for key, value := range headers {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

func approvalInvocation(message map[string]any, state *requestState, decision *authorization.OPADecision) (approval.Invocation, json.RawMessage, error) {
	params, _ := message["params"].(map[string]any)
	name, _ := params["name"].(string)
	if message["method"] != "tools/call" || name == "" {
		return approval.Invocation{}, nil, errors.New("request is not an MCP tools/call")
	}
	arguments, ok := params["arguments"].(map[string]any)
	if params["arguments"] != nil && !ok {
		return approval.Invocation{}, nil, errors.New("MCP tool arguments must be an object")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	var rawID json.RawMessage
	id := message["id"]
	if id != nil {
		var err error
		rawID, err = json.Marshal(id)
		if err != nil {
			return approval.Invocation{}, nil, err
		}
	}
	invocation := approval.Invocation{Identity: approval.Identity{Principal: state.principal, AgentID: state.agentID}, ToolName: name, Arguments: arguments, AgentSessionID: state.agentSessionID, MCPSessionID: configuredHeader(state.headers, "Mcp-Session-Id"), RequestID: semanticRequestID(id, rawID), SubjectToken: state.subjectToken}
	if decision.ApprovalContext != nil {
		invocation.Description = decision.ApprovalContext.Description
		invocation.RiskLevel = decision.ApprovalContext.RiskLevel
	}
	return invocation, rawID, nil
}

func semanticRequestID(id any, rawID json.RawMessage) string {
	if id == nil {
		return ""
	}
	if stringID, ok := id.(string); ok {
		return stringID
	}
	return string(rawID)
}

// passThrough builds a ProcessingResponse_RequestHeaders with no mutations,
// instructing Envoy to pass the request through unchanged.
func passThrough() *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_RequestHeaders{
			RequestHeaders: &extprocv3.HeadersResponse{},
		},
	}
}

// echoRequestBody echoes the request body bytes back unchanged using StreamedBodyResponse.
// StreamedBodyResponse is required by agentgateway; BodyMutation_Body causes body loss.
func echoRequestBody(body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	streamed := &extprocv3.StreamedBodyResponse{}
	if body != nil {
		streamed.Body = body.Body
		streamed.EndOfStream = body.EndOfStream
	}
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_RequestBody{
			RequestBody: &extprocv3.BodyResponse{
				Response: &extprocv3.CommonResponse{
					BodyMutation: &extprocv3.BodyMutation{
						Mutation: &extprocv3.BodyMutation_StreamedResponse{
							StreamedResponse: streamed,
						},
					},
				},
			},
		},
	}
}

// passThroughResponseHeaders builds a phase-specific pass-through response for response headers.
func passThroughResponseHeaders() *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_ResponseHeaders{
			ResponseHeaders: &extprocv3.HeadersResponse{},
		},
	}
}

// echoResponseBody echoes the response body bytes back unchanged using StreamedBodyResponse.
// StreamedBodyResponse is required by agentgateway; BodyMutation_Body causes body loss.
func echoResponseBody(body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	streamed := &extprocv3.StreamedBodyResponse{}
	if body != nil {
		streamed.Body = body.Body
		streamed.EndOfStream = body.EndOfStream
	}
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_ResponseBody{
			ResponseBody: &extprocv3.BodyResponse{
				Response: &extprocv3.CommonResponse{
					BodyMutation: &extprocv3.BodyMutation{
						Mutation: &extprocv3.BodyMutation_StreamedResponse{
							StreamedResponse: streamed,
						},
					},
				},
			},
		},
	}
}

// passThroughRequestTrailers builds a phase-specific pass-through response for request trailers.
func passThroughRequestTrailers() *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_RequestTrailers{
			RequestTrailers: &extprocv3.TrailersResponse{},
		},
	}
}

// passThroughResponseTrailers builds a phase-specific pass-through response for response trailers.
func passThroughResponseTrailers() *extprocv3.ProcessingResponse {
	return &extprocv3.ProcessingResponse{
		Response: &extprocv3.ProcessingResponse_ResponseTrailers{
			ResponseTrailers: &extprocv3.TrailersResponse{},
		},
	}
}
