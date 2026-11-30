package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const agTestOperator = "ops-admin@example.com"

const agInvalidBodyMessage = "request body must be one JSON object of at most 64 KiB with known, unrepeated members and unrepeated service_account_bindings keys"

var (
	agAgentID   = id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440042")
	agGrantID   = id.MustParseGrantID("aa0e8400-e29b-41d4-a716-446655440062")
	agSetLow    = id.MustParsePermissionSetID("110e8400-e29b-41d4-a716-446655440051")
	agSetHigh   = id.MustParsePermissionSetID("f70e8400-e29b-41d4-a716-446655440052")
	agSvcLow    = id.MustParseServiceID("280e8400-e29b-41d4-a716-446655440020")
	agSvcHigh   = id.MustParseServiceID("e80e8400-e29b-41d4-a716-446655440021")
	agAcctLow   = id.MustParseServiceAccountID("390e8400-e29b-41d4-a716-446655440031")
	agAcctHigh  = id.MustParseServiceAccountID("990e8400-e29b-41d4-a716-446655440032")
	agCreatedAt = time.Date(2026, 11, 27, 10, 0, 0, 123, time.UTC)
	agUpdatedAt = time.Date(2026, 11, 27, 10, 1, 0, 0, time.UTC)
)

type fakeAgentResolver struct {
	calls  int
	values []string
	err    error
}

func (f *fakeAgentResolver) ResolveID(_ context.Context, value string) (id.AgentID, error) {
	f.calls++
	f.values = append(f.values, value)
	if f.err != nil {
		return id.AgentID{}, f.err
	}
	if value == "planner-bot" || value == agAgentID.String() {
		return agAgentID, nil
	}
	return id.AgentID{}, storage.NewStorageError("GetAgentByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

type putCall struct {
	operator        id.Principal
	agentID         id.AgentID
	request         consent.AgentGrantRequest
	expectedVersion *int64
}

type fakeAgentGrantWorkflow struct {
	calls   int
	grant   *storage.AgentGrant
	outcome consent.AgentGrantOutcome
	err     error
	puts    []putCall
	deletes []putCall
	gets    []id.AgentID
}

func (f *fakeAgentGrantWorkflow) Get(_ context.Context, agentID id.AgentID) (*storage.AgentGrant, error) {
	f.calls++
	f.gets = append(f.gets, agentID)
	return f.grant, f.err
}

func (f *fakeAgentGrantWorkflow) Put(_ context.Context, operator id.Principal, agentID id.AgentID, req consent.AgentGrantRequest, expectedVersion *int64) (*storage.AgentGrant, consent.AgentGrantOutcome, error) {
	f.calls++
	f.puts = append(f.puts, putCall{operator: operator, agentID: agentID, request: req, expectedVersion: expectedVersion})
	return f.grant, f.outcome, f.err
}

func (f *fakeAgentGrantWorkflow) Delete(_ context.Context, operator id.Principal, agentID id.AgentID, expectedVersion *int64) error {
	f.calls++
	f.deletes = append(f.deletes, putCall{operator: operator, agentID: agentID, expectedVersion: expectedVersion})
	return f.err
}

func agSampleGrant() *storage.AgentGrant {
	validUntil := time.Date(2027, 1, 1, 12, 0, 0, 0, time.FixedZone("CET", 3600))
	return &storage.AgentGrant{
		Grant: storage.UserGrant{
			ID: agGrantID, Principal: id.Principal(agAgentID.String()), PrincipalKind: storage.PrincipalKindAgent,
			AgentID: agAgentID, ValidUntil: &validUntil,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
				{PermissionSetID: agSetHigh, IncludedServiceIDs: []id.ServiceID{agSvcHigh, agSvcLow}},
				{PermissionSetID: agSetLow, IncludedServiceIDs: []id.ServiceID{agSvcLow}},
			},
			CreatedAt: agCreatedAt, UpdatedAt: agUpdatedAt,
		},
		Bindings: []storage.ServiceAccountBinding{
			{ServiceID: agSvcLow, ServiceAccountID: agAcctLow},
			{ServiceID: agSvcHigh, ServiceAccountID: agAcctHigh},
		},
		Version: 3,
	}
}

type agHarness struct {
	handler  *AgentGrantsHandler
	grants   *fakeAgentGrantWorkflow
	resolver *fakeAgentResolver
	logs     *bytes.Buffer
}

func newAGHarness() *agHarness {
	logs := &bytes.Buffer{}
	grants := &fakeAgentGrantWorkflow{grant: agSampleGrant(), outcome: consent.AgentGrantReplaced}
	resolver := &fakeAgentResolver{}
	return &agHarness{
		handler:  NewAgentGrantsHandler(grants, resolver, slog.New(slog.NewJSONHandler(logs, nil))),
		grants:   grants,
		resolver: resolver,
		logs:     logs,
	}
}

type agRequest struct {
	method   string
	agentRef string
	body     string
	ifMatch  []string
	operator string
}

func (h *agHarness) do(t *testing.T, req agRequest) *httptest.ResponseRecorder {
	t.Helper()
	if req.agentRef == "" {
		req.agentRef = agAgentID.String()
	}
	httpReq := httptest.NewRequestWithContext(t.Context(), req.method, "/api/agents/"+req.agentRef+"/self-grant", strings.NewReader(req.body))
	for _, value := range req.ifMatch {
		httpReq.Header.Add("If-Match", value)
	}
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("agent-id", req.agentRef)
	ctx := context.WithValue(httpReq.Context(), chi.RouteCtxKey, rctx)
	if req.operator != "" {
		ctx = principal.WithPrincipal(ctx, id.NewPrincipal(req.operator))
	}
	recorder := httptest.NewRecorder()
	handlers := map[string]http.HandlerFunc{
		http.MethodGet:    h.handler.Get,
		http.MethodPut:    h.handler.Put,
		http.MethodDelete: h.handler.Delete,
	}
	handlers[req.method](recorder, httpReq.WithContext(ctx))
	return recorder
}

func agDecodeError(t *testing.T, recorder *httptest.ResponseRecorder) ErrorResponse {
	t.Helper()
	var envelope ErrorResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &envelope), recorder.Body.String())
	return envelope
}

func TestAgentGrantsHandler_RequiresOperatorBeforeAnyRead(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h := newAGHarness()
			recorder := h.do(t, agRequest{method: method, body: `{}`, agentRef: "unknown-bot"})

			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
			assert.Equal(t, ErrorResponse{Error: "unauthorized", Message: "authentication required"}, agDecodeError(t, recorder))
			assert.Zero(t, h.resolver.calls)
			assert.Zero(t, h.grants.calls)
		})
	}
}

func TestAgentGrantsHandler_ResolvesAgentByUUIDAndCanonicalID(t *testing.T) {
	for _, ref := range []string{agAgentID.String(), "planner-bot"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			t.Run(method+" "+ref, func(t *testing.T) {
				h := newAGHarness()
				recorder := h.do(t, agRequest{method: method, agentRef: ref, body: `{}`, operator: agTestOperator})

				assert.Less(t, recorder.Code, 300, recorder.Body.String())
				assert.Equal(t, []string{ref}, h.resolver.values)
				switch method {
				case http.MethodGet:
					assert.Equal(t, []id.AgentID{agAgentID}, h.grants.gets)
				case http.MethodPut:
					require.Len(t, h.grants.puts, 1)
					assert.Equal(t, agAgentID, h.grants.puts[0].agentID)
					assert.Equal(t, id.NewPrincipal(agTestOperator), h.grants.puts[0].operator)
				case http.MethodDelete:
					require.Len(t, h.grants.deletes, 1)
					assert.Equal(t, agAgentID, h.grants.deletes[0].agentID)
					assert.Equal(t, id.NewPrincipal(agTestOperator), h.grants.deletes[0].operator)
				}
			})
		}
	}
}

func TestAgentGrantsHandler_UnknownAgentIsNotFoundBeforeIfMatchAndBody(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			h := newAGHarness()
			recorder := h.do(t, agRequest{method: method, agentRef: "unknown-bot", body: `{"x":1}`, ifMatch: []string{`W/"1"`}, operator: agTestOperator})

			assert.Equal(t, http.StatusNotFound, recorder.Code)
			assert.Equal(t, "agent not found", agDecodeError(t, recorder).Error)
			assert.Zero(t, h.grants.calls)
		})
	}
}

func TestAgentGrantsHandler_ResolverFailureIsInternal(t *testing.T) {
	h := newAGHarness()
	h.resolver.err = storage.NewStorageError("GetAgentByCanonicalID", storage.ErrorKindConnection, errors.New("dial tcp secret-host"), "failed to get agent")
	recorder := h.do(t, agRequest{method: http.MethodGet, agentRef: "planner-bot", operator: agTestOperator})

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Equal(t, ErrorResponse{Error: "internal server error"}, agDecodeError(t, recorder))
	assert.Zero(t, h.grants.calls)
	assert.Contains(t, h.logs.String(), `"error_kind":"connection"`)
	assert.NotContains(t, h.logs.String(), "secret-host")
}

func TestAgentGrantsHandler_IfMatchSyntax(t *testing.T) {
	invalid := map[string][]string{
		"weak":      {`W/"3"`},
		"unquoted":  {`3`},
		"zero":      {`"0"`},
		"text":      {`"abc"`},
		"list":      {`"3", "4"`},
		"twice":     {`"3"`, `"3"`},
		"wildcard":  {`*`},
		"empty tag": {`""`},
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for name, values := range invalid {
			t.Run(method+" "+name, func(t *testing.T) {
				h := newAGHarness()
				recorder := h.do(t, agRequest{method: method, body: `{}`, ifMatch: values, operator: agTestOperator})

				assert.Equal(t, http.StatusBadRequest, recorder.Code)
				assert.Equal(t, ErrorResponse{Error: "invalid If-Match", Message: "If-Match must be one strong ETag"}, agDecodeError(t, recorder))
				assert.Zero(t, h.grants.calls)
			})
		}
	}
}

func TestAgentGrantsHandler_IfMatchIsPassedAsExpectedVersion(t *testing.T) {
	t.Run("PUT", func(t *testing.T) {
		h := newAGHarness()
		recorder := h.do(t, agRequest{method: http.MethodPut, body: `{}`, ifMatch: []string{`"7"`}, operator: agTestOperator})
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Len(t, h.grants.puts, 1)
		require.NotNil(t, h.grants.puts[0].expectedVersion)
		assert.Equal(t, int64(7), *h.grants.puts[0].expectedVersion)
	})
	t.Run("PUT without If-Match", func(t *testing.T) {
		h := newAGHarness()
		h.do(t, agRequest{method: http.MethodPut, body: `{}`, operator: agTestOperator})
		require.Len(t, h.grants.puts, 1)
		assert.Nil(t, h.grants.puts[0].expectedVersion)
	})
	t.Run("DELETE", func(t *testing.T) {
		h := newAGHarness()
		recorder := h.do(t, agRequest{method: http.MethodDelete, ifMatch: []string{`"2"`}, operator: agTestOperator})
		require.Equal(t, http.StatusNoContent, recorder.Code)
		require.Len(t, h.grants.deletes, 1)
		require.NotNil(t, h.grants.deletes[0].expectedVersion)
		assert.Equal(t, int64(2), *h.grants.deletes[0].expectedVersion)
	})
	t.Run("DELETE without If-Match", func(t *testing.T) {
		h := newAGHarness()
		h.do(t, agRequest{method: http.MethodDelete, operator: agTestOperator})
		require.Len(t, h.grants.deletes, 1)
		assert.Nil(t, h.grants.deletes[0].expectedVersion)
	})
}

func TestAgentGrantsHandler_InvalidBodyIsRefusedWithoutDomainCall(t *testing.T) {
	svc, acct := agSvcLow.String(), agAcctLow.String()
	set := agSetLow.String()
	bodies := map[string]string{
		"oversize":                        `{"permission_sets":["` + strings.Repeat("a", 64<<10) + `"]}`,
		"unknown member":                  `{"permission_sets":[],"display_name":"x"}`,
		"member in another case":          `{"Permission_Sets":[]}`,
		"repeated top-level member":       `{"permission_sets":[],"permission_sets":[]}`,
		"repeated binding key":            `{"service_account_bindings":{"` + svc + `":"` + acct + `","` + svc + `":"` + acct + `"}}`,
		"binding key in another spelling": `{"service_account_bindings":{"` + svc + `":"` + acct + `","` + strings.ToUpper(svc) + `":"` + acct + `"}}`,
		"granted_permission_sets":         `{"granted_permission_sets":{}}`,
		"null permission_sets":            `{"permission_sets":null}`,
		"null service_account_bindings":   `{"service_account_bindings":null}`,
		"null valid_until":                `{"valid_until":null}`,
		"null permission set entry":       `{"permission_sets":[null]}`,
		"null binding value":              `{"service_account_bindings":{"` + svc + `":null}}`,
		"non-UUID permission set":         `{"permission_sets":["reader"]}`,
		"non-UUID binding key":            `{"service_account_bindings":{"company-platform":"` + acct + `"}}`,
		"non-UUID binding value":          `{"service_account_bindings":{"` + svc + `":"bot-account"}}`,
		"permission_sets not an array":    `{"permission_sets":"` + set + `"}`,
		"bindings not an object":          `{"service_account_bindings":[]}`,
		"valid_until not RFC 3339":        `{"valid_until":"2027-01-01"}`,
		"valid_until not a string":        `{"valid_until":1}`,
		"null body":                       `null`,
		"array body":                      `[]`,
		"empty body":                      ``,
		"two objects":                     `{} {}`,
		"trailing garbage":                `{}x`,
		"invalid UTF-8":                   "{\"valid_until\":\"\xff\"}",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			h := newAGHarness()
			recorder := h.do(t, agRequest{method: http.MethodPut, body: body, operator: agTestOperator})

			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Equal(t, ErrorResponse{Error: "invalid request body", Message: agInvalidBodyMessage}, agDecodeError(t, recorder))
			assert.Zero(t, h.grants.calls)
		})
	}
}

func TestAgentGrantsHandler_BodyErrorWinsOverStaleIfMatch(t *testing.T) {
	h := newAGHarness()
	h.grants.err = consent.ErrAgentGrantPreconditionFailed
	recorder := h.do(t, agRequest{method: http.MethodPut, body: `{"unknown":true}`, ifMatch: []string{`"1"`}, operator: agTestOperator})

	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Equal(t, "invalid request body", agDecodeError(t, recorder).Error)
	assert.Zero(t, h.grants.calls)
}

func TestAgentGrantsHandler_BodyAtTheLimitIsAccepted(t *testing.T) {
	h := newAGHarness()
	body := `{"permission_sets":[]}`
	body += strings.Repeat(" ", 64<<10-len(body))
	recorder := h.do(t, agRequest{method: http.MethodPut, body: body, operator: agTestOperator})

	assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}

func TestAgentGrantsHandler_PutPassesTheRequest(t *testing.T) {
	t.Run("omitted members are empty and no expiry", func(t *testing.T) {
		h := newAGHarness()
		h.do(t, agRequest{method: http.MethodPut, body: ` {} `, operator: agTestOperator})
		require.Len(t, h.grants.puts, 1)
		request := h.grants.puts[0].request
		assert.Empty(t, request.PermissionSetIDs)
		assert.Empty(t, request.Bindings)
		assert.Nil(t, request.ValidUntil)
	})
	t.Run("all members", func(t *testing.T) {
		h := newAGHarness()
		body := `{"permission_sets":["` + agSetHigh.String() + `","` + agSetLow.String() + `","` + agSetLow.String() + `"],` +
			`"service_account_bindings":{"` + agSvcLow.String() + `":"` + agAcctLow.String() + `","` + agSvcHigh.String() + `":"` + agAcctHigh.String() + `"},` +
			`"valid_until":"2027-01-01T12:00:00+01:00"}`
		h.do(t, agRequest{method: http.MethodPut, body: body, operator: agTestOperator})
		require.Len(t, h.grants.puts, 1)
		request := h.grants.puts[0].request
		assert.Equal(t, []id.PermissionSetID{agSetHigh, agSetLow, agSetLow}, request.PermissionSetIDs, "duplicates are a domain rule")
		assert.Equal(t, map[id.ServiceID]id.ServiceAccountID{agSvcLow: agAcctLow, agSvcHigh: agAcctHigh}, request.Bindings)
		require.NotNil(t, request.ValidUntil)
		assert.True(t, request.ValidUntil.Equal(time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)))
	})
}

func TestAgentGrantsHandler_PutStatusAndETag(t *testing.T) {
	tests := []struct {
		outcome consent.AgentGrantOutcome
		status  int
	}{
		{consent.AgentGrantCreated, http.StatusCreated},
		{consent.AgentGrantReplaced, http.StatusOK},
		{consent.AgentGrantUnchanged, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(string(tt.outcome), func(t *testing.T) {
			h := newAGHarness()
			h.grants.outcome = tt.outcome
			recorder := h.do(t, agRequest{method: http.MethodPut, body: `{}`, operator: agTestOperator})

			assert.Equal(t, tt.status, recorder.Code)
			assert.Equal(t, `"3"`, recorder.Header().Get("ETag"))
			assert.Empty(t, recorder.Header().Get("Location"))
			assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
		})
	}
}

func TestAgentGrantsHandler_GetAnswersTheRepresentation(t *testing.T) {
	h := newAGHarness()
	recorder := h.do(t, agRequest{method: http.MethodGet, operator: agTestOperator})

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, `"3"`, recorder.Header().Get("ETag"))
	expected := `{"id":"aa0e8400-e29b-41d4-a716-446655440062",` +
		`"agent_id":"550e8400-e29b-41d4-a716-446655440042",` +
		`"permission_sets":["110e8400-e29b-41d4-a716-446655440051","f70e8400-e29b-41d4-a716-446655440052"],` +
		`"granted_permission_sets":{` +
		`"110e8400-e29b-41d4-a716-446655440051":["280e8400-e29b-41d4-a716-446655440020"],` +
		`"f70e8400-e29b-41d4-a716-446655440052":["280e8400-e29b-41d4-a716-446655440020","e80e8400-e29b-41d4-a716-446655440021"]},` +
		`"service_account_bindings":{` +
		`"280e8400-e29b-41d4-a716-446655440020":"390e8400-e29b-41d4-a716-446655440031",` +
		`"e80e8400-e29b-41d4-a716-446655440021":"990e8400-e29b-41d4-a716-446655440032"},` +
		`"valid_until":"2027-01-01T11:00:00Z",` +
		`"created_at":"2026-11-27T10:00:00Z",` +
		`"updated_at":"2026-11-27T10:01:00Z"}` + "\n"
	assert.Equal(t, expected, recorder.Body.String())
}

func TestAgentGrantsHandler_RepresentationWithoutExpiryOrBindings(t *testing.T) {
	h := newAGHarness()
	h.grants.grant.Grant.ValidUntil = nil
	h.grants.grant.Bindings = nil
	recorder := h.do(t, agRequest{method: http.MethodGet, operator: agTestOperator})

	require.Equal(t, http.StatusOK, recorder.Code)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.JSONEq(t, `null`, string(body["valid_until"]))
	assert.JSONEq(t, `{}`, string(body["service_account_bindings"]))
}

func TestAgentGrantsHandler_DeleteAnswersNoContent(t *testing.T) {
	h := newAGHarness()
	recorder := h.do(t, agRequest{method: http.MethodDelete, operator: agTestOperator})

	assert.Equal(t, http.StatusNoContent, recorder.Code)
	assert.Empty(t, recorder.Body.String())
}

func TestAgentGrantsHandler_DomainErrorMapping(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		status   int
		envelope ErrorResponse
	}{
		{"agent not found", consent.ErrAgentGrantAgentNotFound, http.StatusNotFound, ErrorResponse{Error: "agent not found", Message: "agent not found"}},
		{"grant not found", consent.ErrAgentGrantNotFound, http.StatusNotFound, ErrorResponse{Error: "not found", Message: "agent grant not found"}},
		{
			"validation", &consent.AgentGrantValidationError{Message: "permission_sets must not contain duplicates"}, http.StatusBadRequest,
			ErrorResponse{Error: "validation failed", Message: "permission_sets must not contain duplicates"},
		},
		{
			"precondition", consent.ErrAgentGrantPreconditionFailed, http.StatusPreconditionFailed,
			ErrorResponse{Error: "precondition failed", Message: "agent grant was changed or removed; read it again and retry"},
		},
		{"internal", errors.New("connection refused to secret-host"), http.StatusInternalServerError, ErrorResponse{Error: "internal server error"}},
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		for _, tt := range tests {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				h := newAGHarness()
				h.grants.err = tt.err
				h.grants.grant = nil
				recorder := h.do(t, agRequest{method: method, body: `{}`, operator: agTestOperator})

				assert.Equal(t, tt.status, recorder.Code)
				assert.Equal(t, tt.envelope, agDecodeError(t, recorder))
				assert.Empty(t, recorder.Header().Get("ETag"))
				assert.NotContains(t, recorder.Body.String(), "secret-host")
				assert.NotContains(t, h.logs.String(), "secret-host")
			})
		}
	}
}

func TestAgentGrantsHandler_ReadFailureIsLoggedByKind(t *testing.T) {
	h := newAGHarness()
	h.grants.err = storage.NewStorageError("GetAgentGrant", storage.ErrorKindTimeout, errors.New("query on secret-host"), "timeout")
	recorder := h.do(t, agRequest{method: http.MethodGet, operator: agTestOperator})

	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	var record map[string]any
	require.NoError(t, json.Unmarshal(h.logs.Bytes(), &record), h.logs.String())
	assert.Equal(t, "ERROR", record["level"])
	assert.Equal(t, "timeout", record["error_kind"])
	assert.Equal(t, agAgentID.String(), record["agent_id"])
	assert.NotContains(t, h.logs.String(), "secret-host")
}

func TestNewAgentGrantsHandlerRequiresLogger(t *testing.T) {
	assert.PanicsWithValue(t, "admin.NewAgentGrantsHandler: logger must not be nil", func() {
		NewAgentGrantsHandler(nil, nil, nil)
	})
}
