package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	extprocfilterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval/toolpattern"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
)

const (
	modeDisabled    = extprocconfig.AssessmentModeDisabled
	modeShadow      = extprocconfig.AssessmentModeShadow
	modeGuidance    = extprocconfig.AssessmentModeGuidance
	modeAutoApprove = extprocconfig.AssessmentModeAutoApprove
)

func TestAssessment_ListingChunksPassUnchanged(t *testing.T) {
	h := newAssessmentHarness(t, modeGuidance, nil)
	event := "event: message\ndata: " + toolsListing("Listed") + "\n\n"
	chunks := []string{event[:40], event[40:200], event[200:], ""}
	messages := []*extprocv3.ProcessingRequest{h.headersMessage("drive"), requestBodyMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), responseHeadersMessage(eventStreamHeaders)}
	for index, chunk := range chunks {
		messages = append(messages, responseBodyMessage(chunk, index == len(chunks)-1))
	}
	responses := h.process(context.Background(), messages...)
	require.Len(t, responses, len(messages))
	require.NotNil(t, responses[2].GetResponseHeaders())
	for index, chunk := range chunks {
		streamed := responses[3+index].GetResponseBody().GetResponse().GetBodyMutation().GetStreamedResponse()
		assert.Equal(t, chunk, string(streamed.GetBody()))
		assert.Equal(t, index == len(chunks)-1, streamed.GetEndOfStream())
	}

	assert.True(t, h.call("share", `{"to":"a"}`).waits())
	require.Len(t, h.modelRequests(), 1)
	assert.Contains(t, h.modelRequests()[0], "Listed")
}

func TestAssessment_AsksForTheListingBody(t *testing.T) {
	headersEnd := responseHeadersMessage(eventStreamHeaders)
	headersEnd.GetResponseHeaders().EndOfStream = true
	fullBody := &extprocfilterv3.ProcessingMode{
		ResponseBodyMode:    extprocfilterv3.ProcessingMode_FULL_DUPLEX_STREAMED,
		ResponseTrailerMode: extprocfilterv3.ProcessingMode_SEND,
	}
	for name, tt := range map[string]struct {
		mode     extprocconfig.AssessmentMode
		request  string
		response *extprocv3.ProcessingRequest
		want     *extprocfilterv3.ProcessingMode
	}{
		"listing":             {modeGuidance, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, responseHeadersMessage(eventStreamHeaders), fullBody},
		"no body":             {modeGuidance, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, headersEnd, nil},
		"tool call":           {modeGuidance, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"plain"}}`, responseHeadersMessage(eventStreamHeaders), nil},
		"assessment disabled": {modeDisabled, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, responseHeadersMessage(eventStreamHeaders), nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			responses := h.process(context.Background(), h.headersMessage("drive"), requestBodyMessage(tt.request), tt.response)
			require.Len(t, responses, 3)
			require.NotNil(t, responses[2].GetResponseHeaders())
			assert.True(t, proto.Equal(tt.want, responses[2].GetModeOverride()), "got %v", responses[2].GetModeOverride())
		})
	}
}

func TestAssessment_ListingLifecycle(t *testing.T) {
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	event := "data: " + toolsListing("New") + "\n\n"
	trailers := &extprocv3.ProcessingRequest{Request: &extprocv3.ProcessingRequest_ResponseTrailers{ResponseTrailers: &extprocv3.HttpTrailers{}}}
	emptyHeaders := responseHeadersMessage(eventStreamHeaders)
	emptyHeaders.GetResponseHeaders().EndOfStream = true
	tests := map[string]struct {
		request   string
		responses []*extprocv3.ProcessingRequest
		want      string
	}{
		"complete":                      {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(event, true)}, "New"},
		"complete event on open stream": {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(event, false)}, "New"},
		"end in trailers":               {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(map[string]string{":status": "200", "content-type": "application/json"}), responseBodyMessage(toolsListing("New"), false), trailers}, "New"},
		"interrupted":                   {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(strings.TrimSuffix(event, "\n"), false)}, ""},
		"no body":                       {list, []*extprocv3.ProcessingRequest{emptyHeaders}, ""},
		"error status":                  {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(map[string]string{":status": "500", "content-type": "text/event-stream"}), responseBodyMessage(event, true)}, ""},
		"other version":                 {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(strings.Replace(event, `"2.0"`, `"1.0"`, 1), true)}, ""},
		"error with a result":           {list, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(strings.Replace(event, `"result":`, `"error":{"code":-32603,"message":"failed"},"result":`, 1), true)}, ""},
		"no response":                   {list, nil, "Old"},
		"other method":                  {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"plain"}}`, []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(event, true)}, "Old"},
		"batch with a listing":          {"[" + list + "]", []*extprocv3.ProcessingRequest{responseHeadersMessage(eventStreamHeaders), responseBodyMessage(event, true)}, "Old"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, modeGuidance, nil)
			h.list("drive", toolsListing("Old"))
			messages := append([]*extprocv3.ProcessingRequest{h.headersMessage("drive"), requestBodyMessage(tt.request)}, tt.responses...)
			responses := h.process(context.Background(), messages...)
			require.Len(t, responses, len(messages))
			for index, message := range messages {
				if chunk := message.GetResponseBody(); chunk != nil {
					assert.Equal(t, chunk.GetBody(), responses[index].GetResponseBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetBody())
				}
			}
			h.call("share", `{}`)
			if tt.want == "" {
				assert.Empty(t, h.modelRequests())
				require.Len(t, h.broker.creates, 1)
				assert.Equal(t, "definition_missing", h.broker.creates[0].Metadata.Description)
				return
			}
			require.Len(t, h.modelRequests(), 1)
			assert.Contains(t, h.modelRequests()[0], tt.want)
		})
	}
}

type channelProcessStream struct {
	extprocv3.ExternalProcessor_ProcessServer
	ctx context.Context
	in  chan *extprocv3.ProcessingRequest
	out chan *extprocv3.ProcessingResponse
}

func (s *channelProcessStream) Context() context.Context { return s.ctx }

func (s *channelProcessStream) Recv() (*extprocv3.ProcessingRequest, error) {
	message, ok := <-s.in
	if !ok {
		return nil, io.EOF
	}
	return message, nil
}

func (s *channelProcessStream) Send(response *extprocv3.ProcessingResponse) error {
	s.out <- response
	return nil
}

func TestAssessment_OpenEventStreamInstallsListingBeforeClose(t *testing.T) {
	h := newAssessmentHarness(t, modeGuidance, nil)
	stream := &channelProcessStream{
		ctx: context.Background(),
		in:  make(chan *extprocv3.ProcessingRequest),
		out: make(chan *extprocv3.ProcessingResponse),
	}
	done := make(chan error, 1)
	go func() { done <- h.server.Process(stream) }()

	send := func(message *extprocv3.ProcessingRequest) *extprocv3.ProcessingResponse {
		stream.in <- message
		return <-stream.out
	}

	send(h.headersMessage("drive"))
	send(requestBodyMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	send(responseHeadersMessage(eventStreamHeaders))
	event := "event: message\ndata: " + toolsListing("Streamed") + "\n\n"
	chunkResp := send(responseBodyMessage(event, false))
	assert.Equal(t, event, string(chunkResp.GetResponseBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetBody()))

	// While the SSE stream is still open without EndOfStream, a subsequent call sees the definition.
	assert.True(t, h.call("share", `{"to":"a"}`).waits())
	require.Len(t, h.modelRequests(), 1)
	assert.Contains(t, h.modelRequests()[0], "Streamed")

	// Trailing keepalive chunks pass through unchanged and do not clear the installed definition.
	keepalive := send(responseBodyMessage(": keepalive\n\n", false))
	assert.Equal(t, ": keepalive\n\n", string(keepalive.GetResponseBody().GetResponse().GetBodyMutation().GetStreamedResponse().GetBody()))
	close(stream.in)
	require.NoError(t, <-done)

	assert.True(t, h.call("share", `{"to":"b"}`).waits())
	require.Len(t, h.modelRequests(), 2)
	assert.Contains(t, h.modelRequests()[1], "Streamed")
}

func TestAssessment_APageRemovesAnUnusableDefinition(t *testing.T) {
	for name, tools := range map[string]string{
		"two definitions": `{"name":"share","description":"First"},{"name":"share","description":"Second"}`,
		"invalid schema":  `{"name":"share","inputSchema":[]}`,
		"two hints":       `{"name":"share","annotations":{"readOnlyHint":false,"readOnlyHint":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, modeAutoApprove, nil)
			h.list("drive", toolsListing("Listed"))
			h.list("drive", `{"jsonrpc":"2.0","id":1,"result":{"nextCursor":"next","tools":[`+tools+`]}}`)

			assert.True(t, h.call("share", `{}`).waits())
			assert.Empty(t, h.modelRequests())
			require.Len(t, h.broker.creates, 1)
			assert.Equal(t, "definition_missing", h.broker.creates[0].Metadata.Description)

			assert.True(t, h.call("always", `{}`).forwarded)
			assert.Len(t, h.modelRequests(), 1)
		})
	}
}

func TestAssessment_DefinitionsStayInTheirPartition(t *testing.T) {
	h := newAssessmentHarness(t, modeGuidance, nil)
	for _, subject := range []string{"first", "second"} {
		h.subject = subject
		h.list("drive", toolsListing("Definition of "+subject))
	}
	for index, subject := range []string{"first", "second"} {
		h.subject = subject
		h.call("share", `{}`)
		require.Len(t, h.modelRequests(), index+1)
		assert.Contains(t, h.modelRequests()[index], "Definition of "+subject)
	}

	h.subject = "third"
	h.exchange["third"] = ExchangeResult{Token: "provider-token", Principal: "alice@example.com", AgentID: "agent-1"}
	h.list("drive", toolsListing("No identifier"))
	assert.True(t, h.call("share", `{}`).waits())
	assert.Len(t, h.modelRequests(), 2, "a result without an identifier has no definitions")
}

type switchingResolver struct{ permit grantcontext.Result }

func (r *switchingResolver) Resolve(context.Context, string, string) (grantcontext.Result, bool, error) {
	return r.permit, false, nil
}
func (*switchingResolver) Shutdown() {}

func assessmentPermit(capability string, deadline time.Time) grantcontext.Result {
	return grantcontext.Result{Deadline: deadline, Context: grantcontext.Context{
		Principal: "alice@example.com", Agent: grantcontext.EntityRef{ID: "agent-1"},
		Resource:            grantcontext.Resource{ServiceID: "service-1", ResourceURI: "https://gateway.example.com/drive", Scopes: []string{"files"}},
		Grant:               grantcontext.Grant{ID: "grant-1", UpdatedAt: "2026-12-01T10:00:00Z"},
		PermissionSets:      []grantcontext.PermissionSet{{ID: "set-1", Services: []grantcontext.Service{{ID: "service-1", Scopes: []string{"files"}}}}},
		GrantedCapabilities: []grantcontext.EntityRef{{ID: capability}},
	}}
}

func TestAssessment_DefinitionsBelongToOnePermit(t *testing.T) {
	h := newAssessmentHarness(t, modeAutoApprove, nil)
	resolver := &switchingResolver{permit: assessmentPermit("capability-1", time.Now().Add(time.Hour))}
	h.server.WithPermitResolver(resolver)
	h.list("drive", toolsListing("First permit"))
	assert.True(t, h.call("share", `{"to":"a"}`).forwarded)
	require.Len(t, h.modelRequests(), 1)

	resolver.permit = assessmentPermit("capability-2", time.Now().Add(time.Hour))
	assert.True(t, h.call("share", `{"to":"b"}`).waits())
	assert.Len(t, h.modelRequests(), 1)
	require.Len(t, h.broker.creates, 1)
	assert.Equal(t, "definition_missing", h.broker.creates[0].Metadata.Description)

	h.list("drive", toolsListing("Second permit"))
	assert.True(t, h.call("share", `{"to":"c"}`).forwarded)
	require.Len(t, h.modelRequests(), 2)
	assert.Contains(t, h.modelRequests()[1], "Second permit")
}

// Without a permit, a definition belongs to one exchange result. With a permit, it belongs to the grant.
func TestAssessment_ANewExchangeResult(t *testing.T) {
	for name, tt := range map[string]struct {
		permit bool
		known  bool
	}{"without a permit": {false, false}, "with the same permit": {true, true}} {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, modeAutoApprove, nil)
			if tt.permit {
				h.server.WithPermitResolver(&switchingResolver{permit: assessmentPermit("capability-1", time.Now().Add(time.Hour))})
			}
			h.list("drive", toolsListing("Listed"))
			h.exchange[h.subject] = ExchangeResult{Token: "next-token", Principal: "alice@example.com", AgentID: "agent-1", handle: &tokenResultHandle{}}

			assert.Equal(t, tt.known, h.call("share", `{"to":"a"}`).forwarded)
			if tt.known {
				assert.Len(t, h.modelRequests(), 1)
				return
			}
			assert.Empty(t, h.modelRequests())
			require.Len(t, h.broker.creates, 1)
			assert.Equal(t, "definition_missing", h.broker.creates[0].Metadata.Description)

			h.list("drive", toolsListing("Listed again"))
			assert.True(t, h.call("share", `{"to":"b"}`).forwarded)
			require.Len(t, h.modelRequests(), 1)
			assert.Contains(t, h.modelRequests()[0], "Listed again")
		})
	}
}

func TestAssessment_OnlyStandaloneToolCallsAreAssessed(t *testing.T) {
	h := newAssessmentHarness(t, modeAutoApprove, nil)
	h.list("drive", toolsListing("Listed"))
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"share"}}`

	batch := h.send("[" + call + "]")
	assert.Equal(t, http.StatusForbidden, batch.status)
	assert.Contains(t, batch.body, "standalone requests")
	for _, tool := range []string{"share", "always"} {
		for _, arguments := range []string{"[]", "true"} {
			assert.Equal(t, http.StatusForbidden, h.call(tool, arguments).status)
		}
	}
	assert.True(t, h.call("plain", `{}`).forwarded)
	assert.Equal(t, http.StatusForbidden, h.call("unknown", `{}`).status)
	reads, creates, _ := h.broker.counts()
	assert.Zero(t, reads)
	assert.Zero(t, creates)

	assert.True(t, h.call("plain_review", `{}`).waits(), "a result that needs no assessment applies as before")
	assert.Empty(t, h.modelRequests())
	statuses := h.logs.records(t, "assessment_status", "not_applicable")
	assert.Len(t, statuses, 1, "the policy does not get a call with invalid arguments")
}

// A batch gets no assessment, so it must not let a call proceed whose policy asked for one.
func TestAssessment_ABatchCannotSkipTheConditions(t *testing.T) {
	const always = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"always","arguments":{}}}`
	const plain = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"plain","arguments":{}}}`
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	requests := map[string]struct {
		body     string
		assessed bool
	}{
		"batch of one call":                {"[" + always + "]", true},
		"batch with a call and a listing":  {"[" + list + "," + always + "]", true},
		"batch without the function":       {"[" + list + "," + plain + "]", false},
		"single call without the function": {plain, false},
	}
	for _, mode := range []extprocconfig.AssessmentMode{modeDisabled, modeShadow, modeGuidance, modeAutoApprove} {
		for name, tt := range requests {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				h := newAssessmentHarness(t, mode, nil)
				h.list("drive", toolsListing("Listed"))
				got := h.send(tt.body)
				if tt.assessed && (mode == modeGuidance || mode == modeAutoApprove) {
					assert.False(t, got.forwarded)
					assert.Equal(t, http.StatusForbidden, got.status)
					assert.Contains(t, got.body, "must be re-issued as standalone requests")
				} else {
					assert.True(t, got.forwarded)
				}
				assert.Empty(t, h.modelRequests())
				_, creates, _ := h.broker.counts()
				assert.Zero(t, creates)
			})
		}
	}
}

// deniedCall is the record of one denied call, or of a revoked permanent decision about it.
func deniedCall(tool string, arguments map[string]any) approval.Record {
	return approval.Record{ID: "denied-1", ToolName: tool, ToolPattern: tool, Status: "denied", ArgumentsHash: toolpattern.ArgumentsHash(arguments)}
}

func TestAssessment_ADeniedCallNeedsAPersonAgain(t *testing.T) {
	inside := map[string]any{"to": "a"}
	tests := map[string]struct {
		mode      extprocconfig.AssessmentMode
		record    approval.Record
		duringAsk bool
		forward   bool
	}{
		"identical call":                 {modeAutoApprove, deniedCall("share", inside), false, false},
		"denial during the assessment":   {modeAutoApprove, deniedCall("share", inside), true, false},
		"other arguments were denied":    {modeAutoApprove, deniedCall("share", map[string]any{"to": "b"}), false, true},
		"other tool was denied":          {modeAutoApprove, deniedCall("always", inside), false, true},
		"identical call in guidance":     {modeGuidance, deniedCall("share", inside), false, false},
		"shadow keeps its human process": {modeShadow, deniedCall("share", inside), false, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			h.list("drive", toolsListing("Listed"))
			if tt.duringAsk {
				h.setAnswer(func(w http.ResponseWriter, r *http.Request) {
					h.cache.Replace([]approval.Pair{{Identity: approval.Identity{Principal: "alice@example.com", AgentID: "agent-1"}, Approvals: []approval.Record{tt.record}}}, "")
					writeAnswers(insideAnswers)(w, r)
				})
			} else {
				h.broker.setRecords(tt.record)
			}
			got := h.call("share", `{"to":"a"}`)
			assert.Equal(t, tt.forward, got.forwarded)
			assert.Equal(t, !tt.forward, got.waits())
			assert.Len(t, h.modelRequests(), 1, "the approver still gets the description of the assessment")
			_, creates, _ := h.broker.counts()
			if tt.forward {
				assert.Zero(t, creates)
			} else {
				assert.Equal(t, 1, creates)
			}
		})
	}
}

func TestAssessment_LogsAFailureThatDoesNotStopTheCall(t *testing.T) {
	t.Run("approval state in the mode shadow", func(t *testing.T) {
		h := newAssessmentHarness(t, modeShadow, nil)
		h.list("drive", toolsListing("Listed"))
		h.broker.read = func(context.Context, int) error { return errors.New("sentinel-cause") }
		assert.True(t, h.call("always", `{}`).forwarded)
		records := h.logs.records(t, "event", "extproc.approval.read_failed")
		require.Len(t, records, 1)
		assert.Equal(t, "WARN", records[0]["level"])
		assert.Equal(t, "unavailable", records[0]["error_kind"])
		assert.NotContains(t, h.logs.output.String(), "sentinel-cause")
	})
	t.Run("model request", func(t *testing.T) {
		h := newAssessmentHarness(t, modeGuidance, nil)
		h.list("drive", toolsListing("Listed"))
		h.setAnswer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
		assert.True(t, h.call("always", `{}`).waits())
		records := h.logs.records(t, "event", "assessment.model_request.failed")
		require.Len(t, records, 1)
		assert.Equal(t, "WARN", records[0]["level"])
		assert.Equal(t, "endpoint", records[0]["error_kind"])
	})
}

// In the mode shadow, a request that is never assessed also gets the result of the mode disabled.
func TestAssessment_ShadowKeepsTheResultOfDisabled(t *testing.T) {
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	body := func(request string) func(*assessmentHarness) []*extprocv3.ProcessingRequest {
		return func(h *assessmentHarness) []*extprocv3.ProcessingRequest {
			return []*extprocv3.ProcessingRequest{h.headersMessage("drive"), requestBodyMessage(request)}
		}
	}
	requests := map[string]func(*assessmentHarness) []*extprocv3.ProcessingRequest{
		"tools/list":    body(list),
		"batch element": body("[" + list + "]"),
		"headers only": func(h *assessmentHarness) []*extprocv3.ProcessingRequest {
			message := h.headersMessage("drive")
			message.GetRequestHeaders().Headers = headerMap(map[string]string{":method": "GET"}).GetHeaders()
			message.GetRequestHeaders().EndOfStream = true
			return []*extprocv3.ProcessingRequest{message}
		},
	}
	policies := map[string]struct {
		text   string
		denied bool
	}{
		"allow only for disabled": {`package aib.extproc.authz
default result := {"action": "deny"}
result := {"action": "allow"} if aib.assessment().status == "disabled"
`, false},
		"deny only for disabled": {`package aib.extproc.authz
default result := {"action": "allow"}
result := {"action": "deny"} if aib.assessment().status == "disabled"
`, true},
	}
	for requestName, messages := range requests {
		for policyName, policy := range policies {
			t.Run(requestName+"/"+policyName, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "policy.rego")
				require.NoError(t, os.WriteFile(path, []byte(policy.text), 0o600))
				for _, mode := range []extprocconfig.AssessmentMode{modeDisabled, modeShadow} {
					h := newAssessmentHarness(t, mode, func(c *extprocconfig.Config) { c.Authorization.Policy.Path = path })
					responses := h.process(context.Background(), messages(h)...)
					require.NotEmpty(t, responses)
					last := responses[len(responses)-1]
					assert.Equal(t, policy.denied, last.GetImmediateResponse() != nil, "mode %s", mode)
					assert.Empty(t, h.modelRequests())
				}
			})
		}
	}
}

func TestAssessment_ModesUseTheResult(t *testing.T) {
	type want struct {
		forwarded    bool
		status       int
		description  string
		risk         string
		models       int
		recorded     int
		plainRecords int
	}
	waits := func(description, risk string, models, recorded, plain int) want {
		return want{false, http.StatusOK, description, risk, models, recorded, plain}
	}
	tests := map[string]struct {
		mode    extprocconfig.AssessmentMode
		tool    string
		answers string
		want    want
	}{
		"disabled":                      {modeDisabled, "share", outsideAnswers, waits("disabled", "medium", 0, 0, 1)},
		"shadow":                        {modeShadow, "share", outsideAnswers, waits("disabled", "medium", 1, 1, 1)},
		"shadow with an allow result":   {modeShadow, "always", outsideAnswers, want{true, 0, "", "", 1, 1, 1}},
		"shadow with a denial":          {modeShadow, "refuse", insideAnswers, want{false, http.StatusForbidden, "", "", 1, 1, 1}},
		"shadow with a failed second":   {modeShadow, "conflict", insideAnswers, want{true, 0, "", "", 1, 1, 1}},
		"guidance outside":              {modeGuidance, "share", outsideAnswers, waits("Share outside", "critical", 1, 1, 0)},
		"guidance inside":               {modeGuidance, "share", insideAnswers, waits("Share inside", "low", 1, 1, 0)},
		"guidance denial":               {modeGuidance, "refuse", insideAnswers, want{false, http.StatusForbidden, "", "", 1, 1, 0}},
		"auto approve outside":          {modeAutoApprove, "share", outsideAnswers, waits("Share outside", "critical", 1, 1, 0)},
		"auto approve inside":           {modeAutoApprove, "share", insideAnswers, want{true, 0, "", "", 1, 1, 0}},
		"auto approve denial":           {modeAutoApprove, "refuse", insideAnswers, want{false, http.StatusForbidden, "", "", 1, 1, 0}},
		"guidance without the function": {modeGuidance, "plain", insideAnswers, want{true, 0, "", "", 0, 0, 1}},
		"shadow without the function":   {modeShadow, "plain", insideAnswers, want{true, 0, "", "", 0, 0, 1}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			h.setAnswer(writeAnswers(tt.answers))
			h.list("drive", toolsListing("Listed"))
			listed := len(h.logs.records(t, "msg", "opa authorization decision"))
			got := h.call(tt.tool, `{"to":"a"}`)
			assert.Equal(t, tt.want.forwarded, got.forwarded)
			assert.Equal(t, tt.want.status, got.status)
			assert.Len(t, h.modelRequests(), tt.want.models)

			_, creates, _ := h.broker.counts()
			if tt.want.description == "" {
				assert.Zero(t, creates)
			} else {
				assert.True(t, got.waits())
				require.Equal(t, 1, creates)
				encoded, err := json.Marshal(h.broker.creates[0])
				require.NoError(t, err)
				assert.JSONEq(t, `{"tool_name":"`+tt.tool+`","arguments":{"to":"a"},"risk_level":"`+tt.want.risk+`",
					"metadata":{"tool_invocation_id":"2","description":"`+tt.want.description+`"}}`, string(encoded))
			}

			decisions := h.logs.records(t, "msg", "opa authorization decision")[listed:]
			assert.Len(t, decisions, tt.want.recorded+tt.want.plainRecords)
			recorded := 0
			for _, decision := range decisions {
				if decision["assessment_mode"] == string(tt.mode) {
					recorded++
				}
			}
			assert.Equal(t, tt.want.recorded, recorded)
		})
	}
}

func TestAssessment_ADecisionOrAPendingCallNeedsNoModelRequest(t *testing.T) {
	pending := assessedRecord("pending", "once")
	pending.Persistence = nil
	pending.ArgumentsHash = toolpattern.ArgumentsHash(map[string]any{"count": 1.0})
	tests := map[string]struct {
		record   approval.Record
		mode     extprocconfig.AssessmentMode
		forward  bool
		waits    bool
		consumes int
	}{
		"pending call":                 {pending, modeAutoApprove, false, true, 0},
		"once approval":                {assessedRecord("approved", "once"), modeGuidance, true, false, 1},
		"once approval in auto":        {assessedRecord("approved", "once"), modeAutoApprove, true, false, 1},
		"permanent denial":             {assessedRecord("denied", "permanent"), modeAutoApprove, false, false, 0},
		"shadow applies its first use": {assessedRecord("denied", "permanent"), modeShadow, true, false, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			h.list("drive", toolsListing("Listed"))
			h.broker.setRecords(tt.record)
			got := h.call("always", `{"count":1.0}`)
			assert.Equal(t, tt.forward, got.forwarded)
			assert.Equal(t, tt.waits, got.waits())
			assert.Empty(t, h.modelRequests())
			reads, creates, consumes := h.broker.counts()
			assert.Equal(t, 1, reads)
			assert.Equal(t, tt.waits, creates == 1)
			assert.Equal(t, tt.consumes, consumes)
			assert.Len(t, h.logs.records(t, "assessment_status", "not_required"), 1)
		})
	}
}

func TestAssessment_FailedGateRead(t *testing.T) {
	tests := map[string]struct {
		mode    extprocconfig.AssessmentMode
		tool    string
		forward bool
	}{
		"guidance":                          {modeGuidance, "always", false},
		"auto approve":                      {modeAutoApprove, "always", false},
		"shadow with an approval result":    {modeShadow, "share", false},
		"shadow with a result that ignores": {modeShadow, "always", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			h.list("drive", toolsListing("Listed"))
			h.broker.read = func(context.Context, int) error { return errors.New("down") }
			got := h.call(tt.tool, `{}`)
			assert.Equal(t, tt.forward, got.forwarded)
			if !tt.forward {
				assert.Equal(t, http.StatusForbidden, got.status)
				assert.Contains(t, got.body, "approval state could not be refreshed")
			}
			assert.Empty(t, h.modelRequests())
			reads, creates, _ := h.broker.counts()
			assert.Equal(t, 1, reads)
			assert.Zero(t, creates)
		})
	}
}

func TestAssessment_DecisionsThatTheSyncDeliversDuringTheModelRequest(t *testing.T) {
	tests := map[string]struct {
		record   approval.Record
		mode     extprocconfig.AssessmentMode
		forward  bool
		consumes int
	}{
		"denial before an automatic approval": {assessedRecord("denied", "permanent"), modeAutoApprove, false, 0},
		"denial before a pending approval":    {assessedRecord("denied", "permanent"), modeGuidance, false, 0},
		"approval before a pending approval":  {assessedRecord("approved", "once"), modeGuidance, true, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAssessmentHarness(t, tt.mode, nil)
			h.list("drive", toolsListing("Listed"))
			h.setAnswer(func(w http.ResponseWriter, r *http.Request) {
				h.cache.Replace([]approval.Pair{{Identity: approval.Identity{Principal: "alice@example.com", AgentID: "agent-1"}, Approvals: []approval.Record{tt.record}}}, "")
				writeAnswers(insideAnswers)(w, r)
			})
			got := h.call("always", `{}`)
			assert.Equal(t, tt.forward, got.forwarded)
			if !tt.forward {
				assert.Contains(t, got.body, "tool permanently denied")
			}
			reads, creates, consumes := h.broker.counts()
			assert.Equal(t, 1, reads)
			assert.Zero(t, creates)
			assert.Equal(t, tt.consumes, consumes)
		})
	}
}

func TestWithAssessment_RequiresItsDependencies(t *testing.T) {
	h := newAssessmentHarness(t, modeGuidance, nil)
	assert.Panics(t, func() {
		NewServer(h.cfg, h, h.server.logger).WithAssessment(h.server.assessor, h.server.assessmentGate)
	})
	assert.Panics(t, func() {
		NewServerWithAuthorizer(h.cfg, h, h.server.authorizer, h.server.logger).WithAssessment(h.server.assessor, nil)
	})
	disabled := newAssessmentHarness(t, modeDisabled, nil)
	assert.Nil(t, disabled.server.assessor)
	assert.Nil(t, disabled.server.assessmentGate)
	assert.True(t, disabled.call("share", `{}`).waits())
}
