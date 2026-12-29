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
	agent        id.AgentID
	resolveErr   error
	getErr       error
	requirements []storage.ServiceRequirement
	change       *agents.ServiceRequirementChange
	err          error
	received     *storage.ServiceRequirement
	removed      id.ServiceID
}

func (a *requirementAgents) ResolveID(_ context.Context, reference string) (id.AgentID, error) {
	if a.resolveErr != nil {
		return id.AgentID{}, a.resolveErr
	}
	if reference == "release-bot" {
		return a.agent, nil
	}
	if parsed, err := id.ParseAgentID(reference); err == nil {
		return parsed, nil
	}
	return id.AgentID{}, storage.NewStorageError("ResolveID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

func (a *requirementAgents) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if a.getErr != nil {
		return nil, a.getErr
	}
	if agentID != a.agent {
		return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
	}
	return &storage.Agent{ID: agentID}, nil
}

func (a *requirementAgents) ListServiceRequirements(context.Context, id.AgentID) ([]storage.ServiceRequirement, error) {
	return a.requirements, a.err
}

func (a *requirementAgents) GetServiceRequirement(context.Context, id.AgentID, id.ServiceID) (*storage.ServiceRequirement, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &a.requirements[0], nil
}

func (a *requirementAgents) AddServiceRequirement(_ context.Context, _ id.AgentID, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error) {
	a.received = &requirement
	return a.change, a.err
}

func (a *requirementAgents) SetServiceRequirement(_ context.Context, _ id.AgentID, requirement storage.ServiceRequirement) (*agents.ServiceRequirementChange, error) {
	a.received = &requirement
	return a.change, a.err
}

func (a *requirementAgents) RemoveServiceRequirement(_ context.Context, _ id.AgentID, serviceID id.ServiceID) (*agents.ServiceRequirementChange, error) {
	a.removed = serviceID
	return a.change, a.err
}

type requirementProviders struct {
	entities []*model.ThirdpartyOAuth2ProviderEntity
	err      error
	namesErr error
	lookups  int
}

func (p *requirementProviders) ResolveID(_ context.Context, reference string) (id.ServiceID, error) {
	p.lookups++
	if p.err != nil {
		return id.ServiceID{}, p.err
	}
	for _, entity := range p.entities {
		if entity.CanonicalID != nil && *entity.CanonicalID == reference {
			return entity.ID, nil
		}
	}
	if parsed, err := id.ParseServiceID(reference); err == nil {
		return parsed, nil
	}
	return id.ServiceID{}, storage.NewStorageError("ResolveID", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
}

func (p *requirementProviders) GetWithoutSecret(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	p.lookups++
	for _, entity := range p.entities {
		if entity.ID == serviceID {
			return entity, nil
		}
	}
	return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
}

func (p *requirementProviders) GetByIDsWithoutSecrets(_ context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	if p.namesErr != nil {
		return nil, p.namesErr
	}
	found := []*model.ThirdpartyOAuth2ProviderEntity{}
	for _, serviceID := range ids {
		if entity, err := p.GetWithoutSecret(context.Background(), serviceID); err == nil {
			found = append(found, entity)
		}
	}
	return found, nil
}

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
	return `{"service_id":"` + f.slack.String() + `","service_name":"Slack","requirement_type":"optional","required_scopes":[],"require_all_scopes":true}`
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
		Requirement: f.slackRequirement(), Requirements: []storage.ServiceRequirement{f.githubRequirement(), f.slackRequirement()},
		Outcome: agents.ServiceRequirementAdded,
	}
	for _, tt := range []struct {
		name, body string
		want       storage.ServiceRequirement
	}{
		{
			name: "all members and unknown ones",
			body: `{"service_id":"` + f.slack.String() + `","service_name":"ignored","requirement_type":"optional","required_scopes":["chat"],"require_all_scopes":true}`,
			want: storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"chat"}, RequireAllScopes: true},
		},
		{
			name: "canonical ID and omitted scopes", body: `{"service_id":"github","requirement_type":"mandatory"}`,
			want: storage.ServiceRequirement{ServiceID: f.github, RequirementType: storage.RequirementTypeMandatory},
		},
		{
			name: "null scopes", body: `{"service_id":"github","requirement_type":"mandatory","required_scopes":null}`,
			want: storage.ServiceRequirement{ServiceID: f.github, RequirementType: storage.RequirementTypeMandatory},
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
			assert.True(t, tt.want.Equal(*f.agents.received), "%+v", *f.agents.received)
		})
	}
	assert.Empty(t, f.logs.String())
}

func TestAddServiceRequirementBodyLimits(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "not JSON": "{", "null": "null", "array": "[]", "string": `"x"`, "two values": "{}{}",
		"wrong member type": `{"service_id":"github","required_scopes":"repo"}`,
		"too large":         `{"service_id":"` + strings.Repeat("x", 64<<10) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			// The body is checked first: neither reference is known.
			w := f.send(http.MethodPost, "unknown", "", body)
			requireRequirementError(t, w, http.StatusBadRequest, "invalid request body", requirementBodyMessage)
			assert.Nil(t, f.agents.received)
		})
	}

	t.Run("64 KiB is accepted", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.change = &agents.ServiceRequirementChange{Requirement: f.githubRequirement(), Outcome: agents.ServiceRequirementAdded}
		body := `{"service_id":"github","requirement_type":"mandatory","padding":""}`
		body = strings.Replace(body, `"padding":""`, `"padding":"`+strings.Repeat("x", 64<<10-len(body))+`"`, 1)
		require.Len(t, body, 64<<10)
		assert.Equal(t, http.StatusCreated, f.send(http.MethodPost, "release-bot", "", body).Code)
	})
}

func TestServiceRequirementReferenceErrors(t *testing.T) {
	unknown := id.NewServiceID().String()
	const valid = `{"service_id":"github","requirement_type":"mandatory"}`
	for _, tt := range []struct {
		name, method, agent, path, body string
		status                          int
		code, message                   string
	}{
		{name: "list, unknown agent", method: http.MethodGet, agent: "unknown", status: 404, code: "agent not found", message: "agent not found"},
		{name: "get, unknown agent UUID and service", method: http.MethodGet, agent: id.NewAgentID().String(), path: "/" + unknown, status: 404, code: "agent not found", message: "agent not found"},
		{name: "get, unknown service UUID", method: http.MethodGet, agent: "release-bot", path: "/" + unknown, status: 404, code: "service not found", message: "service not found"},
		{name: "get, unknown service reference", method: http.MethodGet, agent: "release-bot", path: "/nowhere", status: 404, code: "service not found", message: "service not found"},
		{name: "add, unknown agent UUID and service", method: http.MethodPost, agent: id.NewAgentID().String(), body: `{"service_id":"nowhere"}`, status: 404, code: "agent not found", message: "agent not found"},
		{name: "add, unknown service", method: http.MethodPost, agent: "release-bot", body: `{"service_id":"nowhere"}`, status: 400, code: "validation failed", message: "service nowhere not found"},
		{name: "add, unknown service UUID", method: http.MethodPost, agent: "release-bot", body: `{"service_id":"` + unknown + `"}`, status: 400, code: "validation failed", message: "service " + unknown + " not found"},
		{name: "add, no service", method: http.MethodPost, agent: "release-bot", body: `{"requirement_type":"mandatory"}`, status: 400, code: "validation failed", message: "service_id is required"},
		{name: "add, empty service", method: http.MethodPost, agent: "release-bot", body: `{"service_id":""}`, status: 400, code: "validation failed", message: "service_id is required"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			requireRequirementError(t, f.send(tt.method, tt.agent, tt.path, tt.body), tt.status, tt.code, tt.message)
			assert.Nil(t, f.agents.received)
			if tt.code == "agent not found" {
				assert.Zero(t, f.services.lookups, "the agent is read before a service lookup")
			}
		})
	}

	t.Run("the service is deleted during the request", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.err = storage.NewStorageError("Add", storage.ErrorKindNotFound, ports.ErrRequiredServiceNotFound, "service not found")
		requireRequirementError(t, f.send(http.MethodPost, "release-bot", "", valid), http.StatusBadRequest, "validation failed", "service github not found")
	})
	t.Run("the agent is deleted during the request", func(t *testing.T) {
		f := newRequirementHTTPFixture()
		f.agents.err = storage.NewStorageError("Add", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
		requireRequirementError(t, f.send(http.MethodPost, "release-bot", "", valid), http.StatusNotFound, "agent not found", "agent not found")
	})
}

func TestServiceRequirementRuleErrors(t *testing.T) {
	const body = `{"service_id":"github","requirement_type":"mandatory"}`
	exists := storage.NewStorageError("Add", storage.ErrorKindConflict, agents.ErrServiceRequirementExists, agents.ErrServiceRequirementExists.Error())
	missing := storage.NewStorageError("Get", storage.ErrorKindNotFound, agents.ErrServiceRequirementNotFound, agents.ErrServiceRequirementNotFound.Error())
	rule := storage.NewStorageError("Add", storage.ErrorKindValidation, nil, "scope admin not found in service GitHub")

	f := newRequirementHTTPFixture()
	f.agents.err = exists
	requireRequirementError(t, f.send(http.MethodPost, "release-bot", "", body), http.StatusConflict, "conflict", "the agent already has a requirement for this service")
	f.agents.err = rule
	requireRequirementError(t, f.send(http.MethodPost, "release-bot", "", body), http.StatusBadRequest, "validation failed", "scope admin not found in service GitHub")
	f.agents.err = missing
	requireRequirementError(t, f.send(http.MethodGet, "release-bot", "/github", ""), http.StatusNotFound, "service requirement not found", "the agent has no requirement for this service")
}

func TestServiceRequirementServerFailures(t *testing.T) {
	const detail = "PRIVATE_STORAGE_DETAIL"
	timeout := storage.NewStorageError("Op", storage.ErrorKindTimeout, context.DeadlineExceeded, detail)
	outage := storage.NewStorageError("Op", storage.ErrorKindConnection, errors.New(detail), detail)
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   string
		kind   string
	}{
		{name: "timeout", err: timeout, status: http.StatusGatewayTimeout, code: "operation timed out", kind: "timeout"},
		{name: "connection", err: outage, status: http.StatusInternalServerError, code: "internal server error", kind: "connection"},
		{name: "other", err: errors.New(detail), status: http.StatusInternalServerError, code: "internal server error", kind: "unknown"},
	} {
		for step, inject := range map[string]func(*requirementHTTPFixture){
			"resolve agent":   func(f *requirementHTTPFixture) { f.agents.resolveErr = tt.err },
			"read agent":      func(f *requirementHTTPFixture) { f.agents.getErr = tt.err },
			"resolve service": func(f *requirementHTTPFixture) { f.services.err = tt.err },
			"operation":       func(f *requirementHTTPFixture) { f.agents.err = tt.err },
			"service names":   func(f *requirementHTTPFixture) { f.services.namesErr = tt.err },
		} {
			t.Run(tt.name+"/"+step, func(t *testing.T) {
				for method, operation := range map[string]string{http.MethodGet: "get", http.MethodPost: "add"} {
					f := newRequirementHTTPFixture()
					f.agents.requirements = []storage.ServiceRequirement{f.githubRequirement()}
					f.agents.change = &agents.ServiceRequirementChange{Requirement: f.githubRequirement(), Outcome: agents.ServiceRequirementAdded}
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
	for _, tt := range []struct {
		name, path, body string
		outcome          agents.ServiceRequirementOutcome
		want             storage.ServiceRequirement
		status           int
	}{
		{name: "added, no service_id", path: "/github", body: "{" + members + "}", outcome: agents.ServiceRequirementAdded, want: f.githubRequirement(), status: http.StatusCreated},
		{name: "replaced, null service_id", path: "/github", body: `{"service_id":null,` + members + "}", outcome: agents.ServiceRequirementReplaced, want: f.githubRequirement(), status: http.StatusOK},
		{name: "unchanged, copied from a GET response", path: "/github", body: f.githubJSON(f.github.String()), outcome: agents.ServiceRequirementUnchanged, want: f.githubRequirement(), status: http.StatusOK},
		{name: "copied with a canonical ID", path: "/" + f.github.String(), body: f.githubJSON("github"), outcome: agents.ServiceRequirementUnchanged, want: f.githubRequirement(), status: http.StatusOK},
		{
			name: "copied with null scopes", path: "/github", status: http.StatusOK, outcome: agents.ServiceRequirementUnchanged,
			body: `{"service_id":"github","service_name":"GitHub","requirement_type":"optional","required_scopes":null}`,
			want: storage.ServiceRequirement{ServiceID: f.github, RequirementType: storage.RequirementTypeOptional},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.agents.change = &agents.ServiceRequirementChange{Requirement: tt.want, Requirements: []storage.ServiceRequirement{f.githubRequirement(), f.slackRequirement()}, Outcome: tt.outcome}

			w := f.send(http.MethodPut, "release-bot", tt.path, tt.body)

			require.Equal(t, tt.status, w.Code, w.Body.String())
			require.NotNil(t, f.agents.received)
			assert.Equal(t, tt.want, *f.agents.received)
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
}

func TestSetServiceRequirementRequestErrors(t *testing.T) {
	const mismatch = "service_id must name the service in the path"
	f := newRequirementHTTPFixture()
	for _, tt := range []struct {
		name, agent, path, body string
		status                  int
		code, message           string
	}{
		{name: "invalid body before unknown references", agent: "unknown", path: "/nowhere", body: "[]", status: 400, code: "invalid request body", message: requirementBodyMessage},
		{name: "unknown agent before unknown service", agent: "unknown", path: "/nowhere", body: "{}", status: 404, code: "agent not found", message: "agent not found"},
		{name: "unknown service before mismatch", agent: "release-bot", path: "/nowhere", body: `{"service_id":"github"}`, status: 404, code: "service not found", message: "service not found"},
		{name: "another service", agent: "release-bot", path: "/github", body: `{"service_id":"` + f.slack.String() + `"}`, status: 400, code: "validation failed", message: mismatch},
		{name: "another service by canonical ID", agent: "release-bot", path: "/" + f.slack.String(), body: `{"service_id":"github"}`, status: 400, code: "validation failed", message: mismatch},
		{name: "an unknown service in the body", agent: "release-bot", path: "/github", body: `{"service_id":"nowhere"}`, status: 400, code: "validation failed", message: mismatch},
		{name: "an empty service in the body", agent: "release-bot", path: "/github", body: `{"service_id":""}`, status: 400, code: "validation failed", message: mismatch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requireRequirementError(t, f.send(http.MethodPut, tt.agent, tt.path, tt.body), tt.status, tt.code, tt.message)
			assert.Nil(t, f.agents.received)
		})
	}

	f.agents.err = storage.NewStorageError("Set", storage.ErrorKindNotFound, ports.ErrRequiredServiceNotFound, "service not found")
	requireRequirementError(t, f.send(http.MethodPut, "release-bot", "/github", "{}"), http.StatusNotFound, "service not found", "service not found")
}

func TestRemoveServiceRequirementRequest(t *testing.T) {
	f := newRequirementHTTPFixture()
	f.agents.change = &agents.ServiceRequirementChange{Requirement: f.githubRequirement(), Requirements: []storage.ServiceRequirement{}, Outcome: agents.ServiceRequirementRemoved}

	w := f.send(http.MethodDelete, "release-bot", "/github", "", "reference-id=canonical")

	requireRequirementResponse(t, w, http.StatusOK, `{"service_requirement":`+f.githubJSON("github")+`,"service_requirements":[]}`)
	assert.Equal(t, f.github, f.agents.removed)
	assert.Empty(t, w.Header().Get("Location"))
	assert.Equal(t, "Prefer", w.Header().Get("Vary"))
	assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
	assert.Empty(t, f.logs.String())

	requireRequirementError(t, f.send(http.MethodDelete, id.NewAgentID().String(), "/nowhere", ""), http.StatusNotFound, "agent not found", "agent not found")
	requireRequirementError(t, f.send(http.MethodDelete, "release-bot", "/nowhere", ""), http.StatusNotFound, "service not found", "service not found")
	f.agents.err = storage.NewStorageError("Remove", storage.ErrorKindNotFound, agents.ErrServiceRequirementNotFound, agents.ErrServiceRequirementNotFound.Error())
	requireRequirementError(t, f.send(http.MethodDelete, "release-bot", "/github", ""), http.StatusNotFound, "service requirement not found", "the agent has no requirement for this service")
	f.agents.err = storage.NewStorageError("Remove", storage.ErrorKindValidation, nil, "the removal breaks the agent")
	requireRequirementError(t, f.send(http.MethodDelete, "release-bot", "/github", ""), http.StatusBadRequest, "validation failed", "the removal breaks the agent")
}

func TestServiceRequirementRejectionRecords(t *testing.T) {
	const (
		scope     = "rejected-scope"
		reference = "rejected-reference"
		kind      = "rejected-type"
	)
	exists := storage.NewStorageError("Op", storage.ErrorKindConflict, agents.ErrServiceRequirementExists, agents.ErrServiceRequirementExists.Error())
	missing := storage.NewStorageError("Op", storage.ErrorKindNotFound, agents.ErrServiceRequirementNotFound, agents.ErrServiceRequirementNotFound.Error())
	deletedService := storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrRequiredServiceNotFound, "service not found")
	deletedAgent := storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
	rule := storage.NewStorageError("Op", storage.ErrorKindValidation, errors.New(kind), "scope "+scope+" not found in service GitHub")
	valid := `{"service_id":"github","requirement_type":"` + kind + `","required_scopes":["` + scope + `"]}`
	named := `{"service_id":"` + reference + `","requirement_type":"` + kind + `","required_scopes":["` + scope + `"]}`

	for _, tt := range []struct {
		name, method, agent, path, body string
		err                             error
		operation, reason               string
		withAgent                       bool
	}{
		{name: "add, invalid body", method: http.MethodPost, agent: "release-bot", body: `["` + scope + `"]`, operation: "add", reason: "invalid_body"},
		{name: "add, unknown agent", method: http.MethodPost, agent: reference, body: valid, operation: "add", reason: "agent_not_found"},
		{name: "add, unknown agent UUID", method: http.MethodPost, agent: id.NewAgentID().String(), body: valid, operation: "add", reason: "agent_not_found"},
		{name: "add, unknown service", method: http.MethodPost, agent: "release-bot", body: named, operation: "add", reason: "service_not_found", withAgent: true},
		{name: "add, no service", method: http.MethodPost, agent: "release-bot", body: "{}", operation: "add", reason: "service_not_found", withAgent: true},
		{name: "add, deleted service", method: http.MethodPost, agent: "release-bot", body: valid, err: deletedService, operation: "add", reason: "service_not_found", withAgent: true},
		{name: "add, deleted agent", method: http.MethodPost, agent: "release-bot", body: valid, err: deletedAgent, operation: "add", reason: "agent_not_found", withAgent: true},
		{name: "add, present", method: http.MethodPost, agent: "release-bot", body: valid, err: exists, operation: "add", reason: "requirement_exists", withAgent: true},
		{name: "add, rule", method: http.MethodPost, agent: "release-bot", body: valid, err: rule, operation: "add", reason: "rule_violation", withAgent: true},
		{name: "set, invalid body", method: http.MethodPut, agent: "release-bot", path: "/github", body: scope, operation: "set", reason: "invalid_body"},
		{name: "set, unknown service", method: http.MethodPut, agent: "release-bot", path: "/" + reference, body: valid, operation: "set", reason: "service_not_found", withAgent: true},
		{name: "set, mismatch", method: http.MethodPut, agent: "release-bot", path: "/github", body: named, operation: "set", reason: "service_mismatch", withAgent: true},
		{name: "set, rule", method: http.MethodPut, agent: "release-bot", path: "/github", body: valid, err: rule, operation: "set", reason: "rule_violation", withAgent: true},
		{name: "remove, unknown agent", method: http.MethodDelete, agent: reference, path: "/github", operation: "remove", reason: "agent_not_found"},
		{name: "remove, unknown service", method: http.MethodDelete, agent: "release-bot", path: "/" + reference, operation: "remove", reason: "service_not_found", withAgent: true},
		{name: "remove, absent", method: http.MethodDelete, agent: "release-bot", path: "/github", err: missing, operation: "remove", reason: "requirement_not_found", withAgent: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementHTTPFixture()
			f.agents.err = tt.err

			w := f.send(tt.method, tt.agent, tt.path, tt.body)

			assert.GreaterOrEqual(t, w.Code, 400)
			assert.Less(t, w.Code, 500)
			want := map[string]any{"level": "WARN", "msg": "service requirement change rejected", "operation": tt.operation, "reason": tt.reason}
			if tt.withAgent {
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
		f.agents.err = missing
		assert.Equal(t, http.StatusNotFound, f.send(http.MethodGet, reference, "", "").Code)
		assert.Equal(t, http.StatusNotFound, f.send(http.MethodGet, "release-bot", "/github", "").Code)
		assert.Empty(t, f.logs.String())
	})
}
