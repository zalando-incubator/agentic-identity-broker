package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

var (
	_ agentServiceRequirements = (*agents.Service)(nil)
	_ requiredServices         = (*thirdparty.ThirdpartyOAuth2ProviderService)(nil)
)

const requirementClientSecret = "PRIVATE_CLIENT_SECRET"

// requirementAgents answers with prepared results and records what the handler passes on.
type requirementAgents struct {
	agent                id.AgentID
	requirements         []storage.ServiceRequirement
	change               *agents.ServiceRequirementChange
	err                  error
	calls                int
	agentRef, serviceRef string
	bodyRef              *string
	received             *storage.ServiceRequirement
}

func (a *requirementAgents) record(agentRef, serviceRef string) error {
	a.calls++
	a.agentRef, a.serviceRef = agentRef, serviceRef
	return a.err
}

// refuse prepares the error of a change that failed after the agent was resolved.
func (a *requirementAgents) refuse(err error) {
	a.err = &agents.ServiceRequirementError{AgentID: a.agent, Err: err}
}

func (a *requirementAgents) ListServiceRequirements(_ context.Context, agentRef string) ([]storage.ServiceRequirement, error) {
	return a.requirements, a.record(agentRef, "")
}

func (a *requirementAgents) GetServiceRequirement(_ context.Context, agentRef, serviceRef string) (*storage.ServiceRequirement, error) {
	if err := a.record(agentRef, serviceRef); err != nil {
		return nil, err
	}
	return &a.requirements[0], nil
}

func (a *requirementAgents) AddServiceRequirement(_ context.Context, agentRef, serviceRef string, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error) {
	a.received = &requirement
	return a.change, a.record(agentRef, serviceRef)
}

func (a *requirementAgents) SetServiceRequirement(_ context.Context, agentRef, serviceRef string, bodyServiceRef *string, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error) {
	a.received, a.bodyRef = &requirement, bodyServiceRef
	return a.change, a.record(agentRef, serviceRef)
}

func (a *requirementAgents) RemoveServiceRequirement(_ context.Context, agentRef, serviceRef string) (*agents.ServiceRequirementChange, error) {
	return a.change, a.record(agentRef, serviceRef)
}

type requirementProviders struct {
	entities []*model.ThirdpartyOAuth2ProviderEntity
	err      error
}

func (p *requirementProviders) GetByIDsWithoutSecrets(_ context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	if p.err != nil {
		return nil, p.err
	}
	found := []*model.ThirdpartyOAuth2ProviderEntity{}
	for _, entity := range p.entities {
		if slices.Contains(ids, entity.ID) {
			found = append(found, entity)
		}
	}
	return found, nil
}

var (
	errMissingAgent   = storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
	errMissingService = storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrRequiredServiceNotFound, "service not found")
	errOtherService   = storage.NewStorageError("Op", storage.ErrorKindValidation, agents.ErrServiceReferenceMismatch, agents.ErrServiceReferenceMismatch.Error())
	errPresent        = storage.NewStorageError("Op", storage.ErrorKindConflict, agents.ErrServiceRequirementExists, agents.ErrServiceRequirementExists.Error())
	errAbsent         = storage.NewStorageError("Op", storage.ErrorKindNotFound, agents.ErrServiceRequirementNotFound, agents.ErrServiceRequirementNotFound.Error())
)

// requirementHTTPFixture has the agent release-bot and the services github, with a canonical ID,
// and slack, without one.
type requirementHTTPFixture struct {
	agents        *requirementAgents
	services      *requirementProviders
	github, slack id.ServiceID
	router        chi.Router
	logs          bytes.Buffer
}

func newRequirementHTTPFixture() *requirementHTTPFixture {
	f := &requirementHTTPFixture{github: id.NewServiceID(), slack: id.NewServiceID()}
	f.agents = &requirementAgents{agent: id.NewAgentID()}
	f.services = &requirementProviders{entities: []*model.ThirdpartyOAuth2ProviderEntity{
		{ID: f.github, CanonicalID: ptr.To("github"), DisplayName: "GitHub", Secret: model.NewPlaintextSecret(requirementClientSecret)},
		{ID: f.slack, DisplayName: "Slack", Secret: model.NewPlaintextSecret(requirementClientSecret)},
	}}
	h := NewAgentServiceRequirementsHandler(f.agents, f.services, slog.New(slog.NewJSONHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	f.router = chi.NewRouter()
	f.router.Route("/api/agents/{agent-id}/service-requirements", func(r chi.Router) {
		r.Get("/", h.List)
		r.Post("/", h.Add)
		r.Get("/{service-id}", h.Get)
		r.Put("/{service-id}", h.Set)
		r.Delete("/{service-id}", h.Remove)
	})
	return f
}

func (f *requirementHTTPFixture) githubRequirement() storage.ServiceRequirement {
	return storage.ServiceRequirement{ServiceID: f.github, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"repo"}}
}

func (f *requirementHTTPFixture) slackRequirement() storage.ServiceRequirement {
	return storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{}, RequireAllScopes: true}
}

func (f *requirementHTTPFixture) githubJSON(reference string) string {
	return `{"service_id":"` + reference + `","service_name":"GitHub","requirement_type":"mandatory","required_scopes":["repo"]}`
}

func (f *requirementHTTPFixture) slackJSON() string {
	return `{"service_id":"` + f.slack.String() + `","service_name":"Slack","requirement_type":"optional","required_scopes":null,"require_all_scopes":true}`
}

// send requests path below the service requirements of the agent.
func (f *requirementHTTPFixture) send(method, agent, path, body string, prefer ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/agents/"+agent+"/service-requirements"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for _, value := range prefer {
		r.Header.Set("Prefer", value)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func requireRequirementResponse(t *testing.T, w *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	assert.JSONEq(t, body, w.Body.String())
	assert.NotContains(t, w.Body.String(), requirementClientSecret)
}

func requireRequirementError(t *testing.T, w *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	require.Equal(t, status, w.Code, w.Body.String())
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	var got ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, ErrorResponse{Error: code, Message: message}, got)
}

const requirementBodyMessage = "request body must be one JSON object of at most 64 KiB with valid member types"

func TestServiceRequirementReads(t *testing.T) {
	f := newRequirementHTTPFixture()
	f.agents.requirements = []storage.ServiceRequirement{f.githubRequirement(), f.slackRequirement()}

	for _, tt := range []struct {
		name, prefer, reference string
		applied                 string
	}{
		{name: "UUIDs", reference: f.github.String()},
		{name: "canonical IDs with the UUID fallback", prefer: "reference-id=canonical", reference: "github", applied: "reference-id=canonical"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			list := f.send(http.MethodGet, "release-bot", "", "", tt.prefer)
			requireRequirementResponse(t, list, http.StatusOK, `{"service_requirements":[`+f.githubJSON(tt.reference)+`,`+f.slackJSON()+`]}`)
			item := f.send(http.MethodGet, f.agents.agent.String(), "/github", "", tt.prefer)
			requireRequirementResponse(t, item, http.StatusOK, f.githubJSON(tt.reference))
			for _, w := range []*httptest.ResponseRecorder{list, item} {
				assert.Equal(t, "Prefer", w.Header().Get("Vary"))
				assert.Equal(t, tt.applied, w.Header().Get("Preference-Applied"))
				assert.Empty(t, w.Header().Get("ETag"))
			}
		})
	}

	t.Run("an empty list is an array", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		requireRequirementResponse(t, f.send(http.MethodGet, "release-bot", "", ""), http.StatusOK, `{"service_requirements":[]}`)
	})

	t.Run("a stored null scope list stays null", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.requirements = []storage.ServiceRequirement{{ServiceID: f.slack, RequirementType: storage.RequirementTypeOptional}}
		want := `{"service_id":"` + f.slack.String() + `","service_name":"Slack","requirement_type":"optional","required_scopes":null}`
		requireRequirementResponse(t, f.send(http.MethodGet, "release-bot", "/"+f.slack.String(), ""), http.StatusOK, want)
	})
	assert.Empty(t, f.logs.String())
}

func TestAddServiceRequirementRequest(t *testing.T) {
	f := newRequirementHTTPFixture()
	f.agents.change = &agents.ServiceRequirementChange{
		AgentID: f.agents.agent, Requirement: f.slackRequirement(), Requirements: []storage.ServiceRequirement{f.githubRequirement(), f.slackRequirement()},
		Outcome: agents.ServiceRequirementAdded,
	}
	for _, tt := range []struct {
		name, body, reference string
		want                  storage.ServiceRequirement
	}{
		{
			name: "all members and unknown ones", reference: f.slack.String(),
			body: `{"service_id":"` + f.slack.String() + `","service_name":"ignored","requirement_type":"optional","required_scopes":["chat"],"require_all_scopes":true}`,
			want: storage.ServiceRequirement{RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"chat"}, RequireAllScopes: true},
		},
		{
			name: "canonical ID and omitted scopes", reference: "github", body: `{"service_id":"github","requirement_type":"mandatory"}`,
			want: storage.ServiceRequirement{RequirementType: storage.RequirementTypeMandatory},
		},
		{
			name: "null scopes", reference: "github", body: `{"service_id":"github","requirement_type":"mandatory","required_scopes":null}`,
			want: storage.ServiceRequirement{RequirementType: storage.RequirementTypeMandatory},
		},
		{
			name: "RFC 8259 whitespace", reference: "github", body: " \t\r\n{\"service_id\":\"github\",\"requirement_type\":\"mandatory\",\"require_all_scopes\":false}\r\n ",
			want: storage.ServiceRequirement{RequirementType: storage.RequirementTypeMandatory},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := f.send(http.MethodPost, "release-bot", "", tt.body, "reference-id=canonical")

			requireRequirementResponse(t, w, http.StatusCreated,
				`{"service_requirement":`+f.slackJSON()+`,"service_requirements":[`+f.githubJSON("github")+`,`+f.slackJSON()+`]}`)
			assert.Equal(t, "/api/agents/"+f.agents.agent.String()+"/service-requirements/"+f.slack.String(), w.Header().Get("Location"))
			assert.Equal(t, "Prefer", w.Header().Get("Vary"))
			assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
			require.NotNil(t, f.agents.received)
			assert.Equal(t, tt.want, *f.agents.received)
			assert.Equal(t, [2]string{"release-bot", tt.reference}, [2]string{f.agents.agentRef, f.agents.serviceRef})
		})
	}
	assert.Empty(t, f.logs.String())
}

func TestAddServiceRequirementBodyLimits(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "not JSON": "{", "null": "null", "array": "[]", "string": `"x"`, "two values": "{}{}",
		"wrong member type":         `{"service_id":"github","required_scopes":"repo"}`,
		"null service_id":           `{"service_id":null,"requirement_type":"mandatory"}`,
		"null requirement_type":     `{"service_id":"github","requirement_type":null}`,
		"null scope":                `{"service_id":"github","requirement_type":"optional","required_scopes":[null]}`,
		"null after a valid scope":  `{"service_id":"github","requirement_type":"optional","required_scopes":["repo",null]}`,
		"null require_all_scopes":   `{"service_id":"github","requirement_type":"mandatory","require_all_scopes":null}`,
		"string require_all_scopes": `{"service_id":"github","requirement_type":"mandatory","require_all_scopes":"true"}`,
		"leading vertical tab":      "\v{\"service_id\":\"github\",\"requirement_type\":\"mandatory\"}",
		"trailing form feed":        "{\"service_id\":\"github\",\"requirement_type\":\"mandatory\"}\f",
		"leading nbsp":              "\u00a0{\"service_id\":\"github\",\"requirement_type\":\"mandatory\"}",
		"trailing nbsp":             "{\"service_id\":\"github\",\"requirement_type\":\"mandatory\"}\u00a0",
		"too large":                 `{"service_id":"` + strings.Repeat("x", 64<<10) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			// The body is checked first: neither reference is known.
			w := f.send(http.MethodPost, "unknown", "", body)
			requireRequirementError(t, w, http.StatusBadRequest, "invalid request body", requirementBodyMessage)
			assert.Zero(t, f.agents.calls)
		})
	}

	t.Run("64 KiB is accepted", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.change = &agents.ServiceRequirementChange{AgentID: f.agents.agent, Requirement: f.githubRequirement(), Outcome: agents.ServiceRequirementAdded}
		body := `{"service_id":"github","requirement_type":"mandatory","padding":""}`
		body = strings.Replace(body, `"padding":""`, `"padding":"`+strings.Repeat("x", 64<<10-len(body))+`"`, 1)
		require.Len(t, body, 64<<10)
		assert.Equal(t, http.StatusCreated, f.send(http.MethodPost, "release-bot", "", body).Code)
	})
}

func TestServiceRequirementErrorResponses(t *testing.T) {
	const (
		body     = `{"service_id":"github","requirement_type":"mandatory"}`
		mismatch = "service_id must name the service in the path"
	)
	rule := storage.NewStorageError("Op", storage.ErrorKindValidation, nil, "scope admin not found in service GitHub")
	for _, tt := range []struct {
		name, method, path, body string
		err                      error
		status                   int
		code, message            string
	}{
		{name: "list, agent", method: http.MethodGet, err: errMissingAgent, status: 404, code: "agent not found", message: "agent not found"},
		{name: "get, agent", method: http.MethodGet, path: "/github", err: errMissingAgent, status: 404, code: "agent not found", message: "agent not found"},
		{name: "get, service", method: http.MethodGet, path: "/github", err: errMissingService, status: 404, code: "service not found", message: "service not found"},
		{name: "get, requirement", method: http.MethodGet, path: "/github", err: errAbsent, status: 404, code: "service requirement not found", message: "the agent has no requirement for this service"},
		{name: "add, agent", method: http.MethodPost, body: body, err: errMissingAgent, status: 404, code: "agent not found", message: "agent not found"},
		{name: "add, service", method: http.MethodPost, body: body, err: errMissingService, status: 400, code: "validation failed", message: "service github not found"},
		{name: "add, no service", method: http.MethodPost, body: "{}", err: errMissingService, status: 400, code: "validation failed", message: "service_id is required"},
		{name: "add, empty service", method: http.MethodPost, body: `{"service_id":""}`, err: errMissingService, status: 400, code: "validation failed", message: "service_id is required"},
		{name: "add, present", method: http.MethodPost, body: body, err: errPresent, status: 409, code: "conflict", message: "the agent already has a requirement for this service"},
		{name: "add, rule", method: http.MethodPost, body: body, err: rule, status: 400, code: "validation failed", message: "scope admin not found in service GitHub"},
		{name: "set, agent", method: http.MethodPut, path: "/github", body: body, err: errMissingAgent, status: 404, code: "agent not found", message: "agent not found"},
		{name: "set, service", method: http.MethodPut, path: "/github", body: body, err: errMissingService, status: 404, code: "service not found", message: "service not found"},
		{name: "set, another service", method: http.MethodPut, path: "/github", body: body, err: errOtherService, status: 400, code: "validation failed", message: mismatch},
		{name: "remove, agent", method: http.MethodDelete, path: "/github", err: errMissingAgent, status: 404, code: "agent not found", message: "agent not found"},
		{name: "remove, service", method: http.MethodDelete, path: "/github", err: errMissingService, status: 404, code: "service not found", message: "service not found"},
		{name: "remove, requirement", method: http.MethodDelete, path: "/github", err: errAbsent, status: 404, code: "service requirement not found", message: "the agent has no requirement for this service"},
		{name: "remove, rule", method: http.MethodDelete, path: "/github", err: rule, status: 400, code: "validation failed", message: "scope admin not found in service GitHub"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			f.agents.err = tt.err
			requireRequirementError(t, f.send(tt.method, "release-bot", tt.path, tt.body), tt.status, tt.code, tt.message)
			f.agents.refuse(tt.err)
			requireRequirementError(t, f.send(tt.method, "release-bot", tt.path, tt.body), tt.status, tt.code, tt.message)
		})
	}
}

func TestServiceRequirementEmptyReferences(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		f := newRequirementHTTPFixture()
		requireRequirementError(t, f.send(method, "", "", "{}"), http.StatusBadRequest, "agent ID is required", "")
		assert.Zero(t, f.agents.calls)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		f := newRequirementHTTPFixture()
		requireRequirementError(t, f.send(method, "", "/github", "{}"), http.StatusBadRequest, "agent ID is required", "")
		assert.Zero(t, f.agents.calls)
	}
}

func TestServiceRequirementServerFailures(t *testing.T) {
	const detail = "PRIVATE_STORAGE_DETAIL"
	timeout := storage.NewStorageError("Op", storage.ErrorKindTimeout, context.DeadlineExceeded, detail)
	// AgentRepository.GetByCanonicalID reports a timeout in this form.
	wrappedDeadline := storage.NewStorageError("Op", storage.ErrorKindConnection, fmt.Errorf("query: %w", context.DeadlineExceeded), detail)
	outage := storage.NewStorageError("Op", storage.ErrorKindConnection, errors.New(detail), detail)
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   string
		kind   string
	}{
		{name: "timeout", err: timeout, status: http.StatusGatewayTimeout, code: "operation timed out", kind: "timeout"},
		{name: "timeout as connection failure", err: wrappedDeadline, status: http.StatusGatewayTimeout, code: "operation timed out", kind: "timeout"},
		{name: "bare timeout", err: context.DeadlineExceeded, status: http.StatusGatewayTimeout, code: "operation timed out", kind: "timeout"},
		{name: "connection", err: outage, status: http.StatusInternalServerError, code: "internal server error", kind: "connection"},
		{name: "other", err: errors.New(detail), status: http.StatusInternalServerError, code: "internal server error", kind: "unknown"},
	} {
		for step, inject := range map[string]func(*requirementHTTPFixture){
			"agent":         func(f *requirementHTTPFixture) { f.agents.err = tt.err },
			"change":        func(f *requirementHTTPFixture) { f.agents.refuse(tt.err) },
			"service names": func(f *requirementHTTPFixture) { f.services.err = tt.err },
		} {
			t.Run(tt.name+"/"+step, func(t *testing.T) {
				for method, operation := range map[string]string{http.MethodGet: "get", http.MethodPost: "add"} {
					f := newRequirementHTTPFixture()
					f.agents.requirements = []storage.ServiceRequirement{f.githubRequirement()}
					f.agents.change = &agents.ServiceRequirementChange{AgentID: f.agents.agent, Requirement: f.githubRequirement(), Outcome: agents.ServiceRequirementAdded}
					inject(f)
					path, body := "/github", ""
					if method == http.MethodPost {
						path, body = "", `{"service_id":"github","requirement_type":"mandatory"}`
					}

					requireRequirementError(t, f.send(method, "release-bot", path, body), tt.status, tt.code, "")

					records := requirementLogRecords(t, f)
					require.Len(t, records, 1)
					assert.Equal(t, map[string]any{"level": "ERROR", "msg": "service requirement request failed", "operation": operation, "error_kind": tt.kind}, records[0])
				}
			})
		}
	}
}

// requirementLogRecords returns the log records without their time.
func requirementLogRecords(t *testing.T, f *requirementHTTPFixture) []map[string]any {
	t.Helper()
	records := []map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(f.logs.Bytes()))
	for decoder.More() {
		var record map[string]any
		require.NoError(t, decoder.Decode(&record))
		delete(record, "time")
		records = append(records, record)
	}
	return records
}

func TestSetServiceRequirementRequest(t *testing.T) {
	f := newRequirementHTTPFixture()
	members := `"service_name":"GitHub","requirement_type":"mandatory","required_scopes":["repo"]`
	sent := storage.ServiceRequirement{RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"repo"}}
	for _, tt := range []struct {
		name, path, body string
		bodyRef          *string
		outcome          agents.ServiceRequirementOutcome
		want             storage.ServiceRequirement
		status           int
	}{
		{name: "added, no service_id", path: "github", body: "{" + members + "}", outcome: agents.ServiceRequirementAdded, want: sent, status: http.StatusCreated},
		{name: "replaced, null service_id", path: "github", body: `{"service_id":null,` + members + "}", outcome: agents.ServiceRequirementReplaced, want: sent, status: http.StatusOK},
		{name: "unchanged, copied from a GET response", path: "github", body: f.githubJSON(f.github.String()), bodyRef: ptr.To(f.github.String()), outcome: agents.ServiceRequirementUnchanged, want: sent, status: http.StatusOK},
		{name: "copied with a canonical ID", path: f.github.String(), body: f.githubJSON("github"), bodyRef: ptr.To("github"), outcome: agents.ServiceRequirementUnchanged, want: sent, status: http.StatusOK},
		{name: "empty service_id", path: "github", body: `{"service_id":"",` + members + "}", bodyRef: ptr.To(""), outcome: agents.ServiceRequirementUnchanged, want: sent, status: http.StatusOK},
		{
			name: "copied with null scopes", path: "github", bodyRef: ptr.To("github"), status: http.StatusOK, outcome: agents.ServiceRequirementUnchanged,
			body: `{"service_id":"github","service_name":"GitHub","requirement_type":"optional","required_scopes":null}`,
			want: storage.ServiceRequirement{RequirementType: storage.RequirementTypeOptional},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.agents.change = &agents.ServiceRequirementChange{
				AgentID: f.agents.agent, Requirement: f.githubRequirement(),
				Requirements: []storage.ServiceRequirement{f.githubRequirement(), f.slackRequirement()}, Outcome: tt.outcome,
			}

			w := f.send(http.MethodPut, "release-bot", "/"+tt.path, tt.body)

			require.Equal(t, tt.status, w.Code, w.Body.String())
			require.NotNil(t, f.agents.received)
			assert.Equal(t, tt.want, *f.agents.received)
			assert.Equal(t, [2]string{"release-bot", tt.path}, [2]string{f.agents.agentRef, f.agents.serviceRef})
			assert.Equal(t, tt.bodyRef, f.agents.bodyRef)
			location := ""
			if tt.status == http.StatusCreated {
				location = "/api/agents/" + f.agents.agent.String() + "/service-requirements/" + f.github.String()
			}
			assert.Equal(t, location, w.Header().Get("Location"))
			assert.Equal(t, "Prefer", w.Header().Get("Vary"))
			var got serviceRequirementChangeResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
			assert.Equal(t, f.github.String(), got.Requirement.ServiceID)
			assert.Len(t, got.Requirements, 2)
		})
	}
	assert.Empty(t, f.logs.String())

	for _, bad := range []string{
		"[]",
		`{"requirement_type":null}`,
		`{"requirement_type":"optional","required_scopes":[null]}`,
		`{"requirement_type":"mandatory","require_all_scopes":null}`,
		"\v{\"requirement_type\":\"mandatory\"}",
	} {
		f = newRequirementHTTPFixture()
		requireRequirementError(t, f.send(http.MethodPut, "unknown", "/nowhere", bad), http.StatusBadRequest, "invalid request body", requirementBodyMessage)
		assert.Zero(t, f.agents.calls)
	}
}

func TestRemoveServiceRequirementRequest(t *testing.T) {
	f := newRequirementHTTPFixture()
	f.agents.change = &agents.ServiceRequirementChange{AgentID: f.agents.agent, Requirement: f.githubRequirement(), Requirements: []storage.ServiceRequirement{}, Outcome: agents.ServiceRequirementRemoved}

	w := f.send(http.MethodDelete, "release-bot", "/github", "", "reference-id=canonical")

	requireRequirementResponse(t, w, http.StatusOK, `{"service_requirement":`+f.githubJSON("github")+`,"service_requirements":[]}`)
	assert.Equal(t, [2]string{"release-bot", "github"}, [2]string{f.agents.agentRef, f.agents.serviceRef})
	assert.Empty(t, w.Header().Get("Location"))
	assert.Equal(t, "Prefer", w.Header().Get("Vary"))
	assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
	assert.Empty(t, f.logs.String())
}

func TestServiceRequirementRejectionRecords(t *testing.T) {
	const (
		scope     = "rejected-scope"
		reference = "rejected-reference"
		kind      = "rejected-type"
	)
	rule := storage.NewStorageError("Op", storage.ErrorKindValidation, errors.New(kind), "scope "+scope+" not found in service GitHub")
	body := `{"service_id":"` + reference + `","requirement_type":"` + kind + `","required_scopes":["` + scope + `"]}`

	for _, tt := range []struct {
		name, method, path, body string
		err                      error
		unresolved               bool
		operation, reason        string
	}{
		{name: "add, invalid body", method: http.MethodPost, body: `["` + scope + `"]`, unresolved: true, operation: "add", reason: "invalid_body"},
		{name: "add, unknown agent", method: http.MethodPost, body: body, err: errMissingAgent, unresolved: true, operation: "add", reason: "agent_not_found"},
		{name: "add, deleted agent", method: http.MethodPost, body: body, err: errMissingAgent, operation: "add", reason: "agent_not_found"},
		{name: "add, unknown service", method: http.MethodPost, body: body, err: errMissingService, operation: "add", reason: "service_not_found"},
		{name: "add, no service", method: http.MethodPost, body: "{}", err: errMissingService, operation: "add", reason: "service_not_found"},
		{name: "add, present", method: http.MethodPost, body: body, err: errPresent, operation: "add", reason: "requirement_exists"},
		{name: "add, rule", method: http.MethodPost, body: body, err: rule, operation: "add", reason: "rule_violation"},
		{name: "set, invalid body", method: http.MethodPut, path: "/" + reference, body: scope, unresolved: true, operation: "set", reason: "invalid_body"},
		{name: "set, unknown service", method: http.MethodPut, path: "/" + reference, body: body, err: errMissingService, operation: "set", reason: "service_not_found"},
		{name: "set, mismatch", method: http.MethodPut, path: "/github", body: body, err: errOtherService, operation: "set", reason: "service_mismatch"},
		{name: "set, rule", method: http.MethodPut, path: "/github", body: body, err: rule, operation: "set", reason: "rule_violation"},
		{name: "remove, unknown agent", method: http.MethodDelete, path: "/" + reference, err: errMissingAgent, unresolved: true, operation: "remove", reason: "agent_not_found"},
		{name: "remove, unknown service", method: http.MethodDelete, path: "/" + reference, err: errMissingService, operation: "remove", reason: "service_not_found"},
		{name: "remove, absent", method: http.MethodDelete, path: "/github", err: errAbsent, operation: "remove", reason: "requirement_not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			f.agents.refuse(tt.err)
			if tt.unresolved {
				f.agents.err = tt.err
			}

			w := f.send(tt.method, "release-bot", tt.path, tt.body)

			assert.GreaterOrEqual(t, w.Code, 400)
			assert.Less(t, w.Code, 500)
			want := map[string]any{"level": "WARN", "msg": "service requirement change rejected", "operation": tt.operation, "reason": tt.reason}
			if !tt.unresolved {
				want["agent_id"] = f.agents.agent.String()
			}
			assert.Equal(t, []map[string]any{want}, requirementLogRecords(t, f))
			for _, value := range []string{scope, reference, kind, requirementClientSecret} {
				assert.NotContains(t, f.logs.String(), value)
			}
		})
	}

	t.Run("rejected reads write no record", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.err = errMissingAgent
		assert.Equal(t, http.StatusNotFound, f.send(http.MethodGet, reference, "", "").Code)
		f.agents.err = errAbsent
		assert.Equal(t, http.StatusNotFound, f.send(http.MethodGet, "release-bot", "/github", "").Code)
		assert.Empty(t, f.logs.String())
	})
}
