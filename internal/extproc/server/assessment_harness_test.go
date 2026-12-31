package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// assessedPolicy allows a share if the answers show no outside party. The tool "always" gets
// allow for each assessment, and the tools "conflict" and "slow" fail with a complete assessment.
const assessedPolicy = `package aib.extproc.authz

default result := {"action": "deny", "reasons": ["tool is not permitted"]}

assessment := aib.assessment()

complete if assessment.status == "complete"

result := {"action": "allow"} if input.mcp.method == "tools/list"

result := {"action": "allow"} if input.mcp.tool_name == "plain"

result := {"action": "approval_required", "approval_context": {"description": "Plain approval", "risk_level": "high"}} if input.mcp.tool_name == "plain_review"

result := {"action": "approval_required", "approval_context": {"description": assessment.status, "risk_level": "medium"}} if {
	input.mcp.tool_name == "share"
	not complete
}

result := {"action": "approval_required", "approval_context": {"description": "Share outside", "risk_level": "critical"}} if {
	input.mcp.tool_name == "share"
	complete
	assessment.answers.leaves_organization.probability >= 0.5
}

result := {"action": "allow", "approval_context": {"description": "Share inside", "risk_level": "low"}} if {
	input.mcp.tool_name == "share"
	complete
	assessment.answers.leaves_organization.probability < 0.5
}

result := {"action": "deny", "reasons": ["assessed and refused"]} if {
	input.mcp.tool_name == "refuse"
	is_object(assessment)
}

result := {"action": "allow", "approval_context": {"description": "Always", "risk_level": "low"}} if {
	input.mcp.tool_name == "always"
	is_object(assessment)
}

result := {"action": "allow"} if {
	input.mcp.tool_name == "conflict"
	is_object(assessment)
}

result := {"action": "deny"} if {
	input.mcp.tool_name == "conflict"
	complete
}

result := {"action": "allow"} if {
	input.mcp.tool_name == "slow"
	complete
	count([1 | some a in numbers.range(1, 5000); some b in numbers.range(1, 5000); a == b + 5000]) == 0
}
`

const (
	insideAnswers  = `{"model":"jev-1.14.0","answers":[{"type":"predicate","name":"leaves_organization","probability":0.01},{"type":"score","name":"effect","probabilities":[{"value":0,"label":"None","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}]}]}`
	outsideAnswers = `{"model":"jev-1.14.0","answers":[{"type":"predicate","name":"leaves_organization","probability":0.99},{"type":"score","name":"effect","probabilities":[{"value":0,"label":"None","probability":0.1},{"value":1,"label":"Lasting","probability":0.9}]}]}`
	approvalURL    = "https://broker.example/approvals/1"
)

func assessmentTestQuestions() []extprocconfig.AssessmentQuestion {
	return []extprocconfig.AssessmentQuestion{
		{Name: "leaves_organization", Type: extprocconfig.AssessmentQuestionPredicate, Instructions: "Does it leave?", YesWhen: "It does.", NoWhen: "It does not."},
		{Name: "effect", Type: extprocconfig.AssessmentQuestionScore, Instructions: "Which effect?", Levels: []extprocconfig.AssessmentLevel{{Label: "None", Description: "No effect."}, {Label: "Lasting", Description: "An effect."}}},
	}
}

type approvalBrokerDouble struct {
	mu       sync.Mutex
	records  []approval.Record
	read     func(ctx context.Context, call int) error
	creates  []approval.CreateRequest
	created  []time.Time
	reads    int
	consumes int
	consume  func()
}

func (b *approvalBrokerDouble) Read(ctx context.Context, principal string, _ []string) ([]approval.Pair, string, error) {
	b.mu.Lock()
	b.reads++
	call, read, records := b.reads, b.read, b.records
	b.mu.Unlock()
	if read != nil {
		if err := read(ctx, call); err != nil {
			return nil, "", err
		}
	}
	if len(records) == 0 {
		return nil, "", nil
	}
	return []approval.Pair{{Identity: approval.Identity{Principal: principal, AgentID: "agent-1"}, Approvals: records}}, "", nil
}

func (b *approvalBrokerDouble) Create(_ context.Context, _ string, request approval.CreateRequest) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.creates = append(b.creates, request)
	b.created = append(b.created, time.Now())
	return approvalURL, nil
}

func (b *approvalBrokerDouble) Consume(context.Context, string, string) error {
	b.mu.Lock()
	b.consumes++
	consume := b.consume
	b.mu.Unlock()
	if consume != nil {
		consume()
	}
	return nil
}

func (b *approvalBrokerDouble) counts() (reads, creates, consumes int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads, len(b.creates), b.consumes
}

// setRecords changes the approval state that the next broker read returns.
func (b *approvalBrokerDouble) setRecords(records ...approval.Record) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.records = records
}

func assessedRecord(status, persistence string) approval.Record {
	approvedAt := time.Now()
	record := approval.Record{ID: "record-1", ToolName: "always", ToolPattern: "always", ReviewedArgumentNames: []string{"count"}, Status: status, Persistence: &persistence}
	if status == "approved" {
		record.ApprovedAt = &approvedAt
	}
	return record
}

type assessmentHarness struct {
	t        *testing.T
	server   *Server
	cfg      *extprocconfig.Config
	broker   *approvalBrokerDouble
	cache    *approval.Cache
	logs     *lockedLog
	subject  string
	exchange map[string]ExchangeResult

	mu       sync.Mutex
	answer   http.HandlerFunc
	requests []string
}

type lockedLog struct {
	mu     sync.Mutex
	output strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.output.Write(p)
}

// records returns the log records with the attribute name equal to value.
func (l *lockedLog) records(t *testing.T, name, value string) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []map[string]any
	for line := range strings.Lines(l.output.String()) {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record[name] == value {
			found = append(found, record)
		}
	}
	return found
}

func (h *assessmentHarness) Exchange(_ context.Context, subjectToken, _ string) (ExchangeResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	result, ok := h.exchange[subjectToken]
	if !ok {
		result = ExchangeResult{Token: "provider-token", Principal: "alice@example.com", AgentID: "agent-1", handle: &tokenResultHandle{}}
		h.exchange[subjectToken] = result
	}
	return result, nil
}

func (h *assessmentHarness) ExchangeBound(ctx context.Context, subjectToken, resourceURI string, _ *ExchangeResult, _ ExchangeResultBinding) (ExchangeResult, error) {
	return h.Exchange(ctx, subjectToken, resourceURI)
}

func (*assessmentHarness) Shutdown() {}

func (h *assessmentHarness) setAnswer(handler http.HandlerFunc) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answer = handler
}

func (h *assessmentHarness) modelRequests() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.requests...)
}

func writeAnswers(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

// newAssessmentHarness builds the server from the production policy engine, gate, and assessor.
func newAssessmentHarness(t *testing.T, mode extprocconfig.AssessmentMode, change func(*extprocconfig.Config)) *assessmentHarness {
	t.Helper()
	h := &assessmentHarness{t: t, broker: &approvalBrokerDouble{}, logs: &lockedLog{}, subject: "subject-token", exchange: map[string]ExchangeResult{}, answer: writeAnswers(insideAnswers)}
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.requests = append(h.requests, string(body))
		answer := h.answer
		h.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(endpoint.Close)
	path := filepath.Join(t.TempDir(), "policy.rego")
	require.NoError(t, os.WriteFile(path, []byte(assessedPolicy), 0o600))
	h.cfg = &extprocconfig.Config{
		OAuth2: extprocconfig.OAuth2Config{TLS: extprocconfig.TLSConfig{AllowHTTP: true}},
		Authorization: extprocconfig.AuthorizationConfig{
			Enabled: true, EvaluationTimeout: 500 * time.Millisecond, MaxBodySize: 1 << 20,
			Policy: extprocconfig.PolicyConfig{Path: path, Package: "aib.extproc.authz", Decision: "result"},
			Assessment: extprocconfig.AssessmentConfig{
				Mode: mode, Endpoint: endpoint.URL + "/v1/decisions", Model: "jev-1.14.0", RequestTimeout: 2 * time.Second,
				MaxContextBytes: 16384, MaxListingBytes: 1 << 20, Questions: assessmentTestQuestions(),
				Organization: extprocconfig.AssessmentOrganizationConfig{Name: "Example Corp", Description: "Employees of Example Corp.", InternalDomains: []string{"example.com"}},
			},
		},
		ToolApprovals: extprocconfig.ToolApprovalsConfig{Enabled: true, RequestTimeout: 5 * time.Second, MaxStaleness: time.Minute, ApprovalCacheIdleTTL: time.Hour},
	}
	if change != nil {
		change(h.cfg)
	}
	logger := slog.New(slog.NewJSONHandler(h.logs, nil))
	authorizer, err := authorization.NewOPAAuthorizer(&h.cfg.Authorization, logger)
	require.NoError(t, err)
	t.Cleanup(func() { authorizer.Stop(context.Background()) })
	h.cache = approval.NewCache(h.cfg.ToolApprovals.ApprovalCacheIdleTTL, h.cfg.ToolApprovals.MaxStaleness, logger)
	gate := approval.NewGate(h.cache, h.broker, logger)
	assessor, err := assessment.NewAssessor(context.Background(), h.cfg, logger)
	require.NoError(t, err)
	h.server = NewServerWithApprovalGate(h.cfg, h, authorizer, gate, logger).WithAssessment(assessor, gate)
	return h
}

type processStream struct {
	extprocv3.ExternalProcessor_ProcessServer
	ctx       context.Context
	messages  []*extprocv3.ProcessingRequest
	responses []*extprocv3.ProcessingResponse
}

func (s *processStream) Context() context.Context { return s.ctx }

func (s *processStream) Recv() (*extprocv3.ProcessingRequest, error) {
	if len(s.messages) == 0 {
		return nil, io.EOF
	}
	message := s.messages[0]
	s.messages = s.messages[1:]
	return message, nil
}

func (s *processStream) Send(response *extprocv3.ProcessingResponse) error {
	s.responses = append(s.responses, response)
	return nil
}

func headerMap(values map[string]string) *extprocv3.HttpHeaders {
	headers := &extprocv3.HttpHeaders{Headers: &corev3.HeaderMap{}}
	for key, value := range values {
		headers.Headers.Headers = append(headers.Headers.Headers, &corev3.HeaderValue{Key: key, RawValue: []byte(value)})
	}
	return headers
}

func (h *assessmentHarness) headersMessage(server string) *extprocv3.ProcessingRequest {
	request := safetyRequest(h.subject, "https://gateway.example.com/drive", headerMap(map[string]string{":method": "POST"}))
	request.MetadataContext.FilterMetadata[agentgatewayProtocolMetadataKey].Fields[agentgatewayMCPServerFieldKey] = structpb.NewStringValue(server)
	return request
}

func requestBodyMessage(body string) *extprocv3.ProcessingRequest {
	return &extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_RequestBody{RequestBody: &extprocv3.HttpBody{Body: []byte(body), EndOfStream: true}}}
}

func responseHeadersMessage(values map[string]string) *extprocv3.ProcessingRequest {
	return &extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_ResponseHeaders{ResponseHeaders: headerMap(values)}}
}

func responseBodyMessage(chunk string, end bool) *extprocv3.ProcessingRequest {
	return &extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_ResponseBody{ResponseBody: &extprocv3.HttpBody{Body: []byte(chunk), EndOfStream: end}}}
}

func (h *assessmentHarness) process(ctx context.Context, messages ...*extprocv3.ProcessingRequest) []*extprocv3.ProcessingResponse {
	h.t.Helper()
	stream := &processStream{ctx: ctx, messages: messages}
	require.NoError(h.t, h.server.Process(stream))
	return stream.responses
}

func toolsListing(description string) string {
	var tools []string
	for _, name := range []string{"share", "refuse", "always", "conflict", "slow", "plain", "plain_review"} {
		tools = append(tools, `{"name":"`+name+`","description":"`+description+`","inputSchema":{"type":"object"}}`)
	}
	return `{"jsonrpc":"2.0","id":1,"result":{"tools":[` + strings.Join(tools, ",") + `]}}`
}

var eventStreamHeaders = map[string]string{":status": "200", "content-type": "text/event-stream"}

// list sends a tools/list exchange in the form that the gateway uses.
func (h *assessmentHarness) list(server, body string) []*extprocv3.ProcessingResponse {
	h.t.Helper()
	return h.process(context.Background(), h.headersMessage(server), requestBodyMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		responseHeadersMessage(eventStreamHeaders), responseBodyMessage("event: message\ndata: "+body+"\n\n", false), responseBodyMessage("", true))
}

type callResult struct {
	forwarded bool
	status    int
	body      string
}

// waits reports that the caller got the URL of a pending approval.
func (r callResult) waits() bool { return strings.Contains(r.body, approvalURL) }

func resultOf(response *extprocv3.ProcessingResponse) callResult {
	if immediate := response.GetImmediateResponse(); immediate != nil {
		return callResult{status: int(immediate.GetStatus().GetCode()), body: string(immediate.GetBody())}
	}
	return callResult{forwarded: response.GetRequestBody() != nil}
}

func (h *assessmentHarness) call(tool, arguments string) callResult {
	h.t.Helper()
	return h.send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}`)
}

func (h *assessmentHarness) send(body string) callResult {
	h.t.Helper()
	responses := h.process(context.Background(), h.headersMessage("drive"), requestBodyMessage(body))
	require.Len(h.t, responses, 2)
	return resultOf(responses[1])
}
