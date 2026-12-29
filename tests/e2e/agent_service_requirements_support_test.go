package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	requirementOperator = "morgan@example.com"
	requirementPipeline = "registry-sync@example.com"
	requirementUser     = "alice@example.com"
	canonicalReferences = "reference-id=canonical"
	requirementIconSVG  = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`
)

// requirementEnv runs the production broker with the shared cast of
// specs/20261222-090335-agent-service-requirements/spec.md, created through the Admin API.
type requirementEnv struct {
	store    *storageadapter.Adapter
	admin    *bootstrap.TestServer
	enduser  *bootstrap.TestServer
	upstream *helpers.MockUpstreamOAuth2Server
	logs     *bootstrap.BufferedLogCapture

	// UUIDs of the cast.
	github, jira, pagerduty, slack           string
	codeTriage, ticketTriage, incidentTriage string
	githubGroup                              fixtures.CapabilityGroupResponseBody
	triageBot                                string
}

type requirementChange struct {
	Requirement  map[string]any   `json:"service_requirement"`
	Requirements []map[string]any `json:"service_requirements"`
}

func newRequirementEnv() *requirementEnv {
	logger, capture := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
	e := &requirementEnv{logs: capture}
	e.upstream = helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse()
	DeferCleanup(e.upstream.Close)
	factory := bootstrap.NewStorageFactory(logger)
	var err error
	e.store, err = factory.NewTestStorage()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(factory.CloseStorage(e.store)).To(Succeed()) })
	application, err := bootstrap.NewServerFactory(fixtures.OAuth2ConfigWithTokenExchange(e.upstream.URL()), logger).BuildApp(e.store)
	Expect(err).NotTo(HaveOccurred())
	e.enduser, err = bootstrap.NewEndUserTestServer(application, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(e.enduser.Close)
	e.admin, err = bootstrap.NewAdminTestServer(application, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(e.admin.Close)

	e.github = e.createService("github-prod", "GitHub", "repo", "read:org")
	e.jira = e.createService("jira-prod", "Jira", "read:jira-work", "write:jira-work")
	e.pagerduty = e.createService("pagerduty-prod", "PagerDuty", "incidents.read")
	e.slack = e.createService("slack-prod", "Slack", "chat:write")
	e.githubGroup = e.createCapability("github-triage", "github-prod", "repo")
	e.createCapability("jira-triage", "jira-prod", "read:jira-work", "write:jira-work")
	e.createCapability("pagerduty-triage", "pagerduty-prod", "incidents.read")
	e.codeTriage = e.createSet("code-triage", "github-triage")
	e.ticketTriage = e.createSet("ticket-triage", "jira-triage")
	e.incidentTriage = e.createSet("incident-triage", "pagerduty-triage")
	e.triageBot = e.createAgent(e.triageBotDefinition())
	e.logs.Reset()
	return e
}

func (e *requirementEnv) triageBotDefinition() map[string]any {
	return map[string]any{
		"canonical_id": "triage-bot",
		"client_id":    "triage-bot-client",
		"display_name": "Triage bot",
		"description":  "Triages incoming work",
		"permission_sets": []map[string]any{
			{"permission_set_id": "code-triage", "requirement_type": "mandatory"},
			{"permission_set_id": "ticket-triage", "requirement_type": "optional"},
			{"permission_set_id": "incident-triage", "requirement_type": "optional"},
		},
		"service_requirements": []map[string]any{requirementFor("github-prod", "mandatory", "repo")},
	}
}

// onCallBotDefinition returns an agent whose two mandatory permission sets need different services.
func (e *requirementEnv) onCallBotDefinition() map[string]any {
	return map[string]any{
		"canonical_id": "oncall-bot",
		"display_name": "On-call bot",
		"description":  "Supports the on-call engineer",
		"permission_sets": []map[string]any{
			{"permission_set_id": "code-triage", "requirement_type": "mandatory"},
			{"permission_set_id": "incident-triage", "requirement_type": "mandatory"},
		},
	}
}

func requirementFor(serviceID, requirementType string, scopes ...string) map[string]any {
	return map[string]any{"service_id": serviceID, "requirement_type": requirementType, "required_scopes": scopes}
}

// shownRequirement is the response form of a requirement without "require all scopes".
func shownRequirement(serviceID, name, requirementType string, scopes ...any) map[string]any {
	return map[string]any{
		"service_id": serviceID, "service_name": name,
		"requirement_type": requirementType, "required_scopes": append([]any{}, scopes...),
	}
}

func requirementServiceBody(canonicalID, name, providerURL string, scopes ...string) map[string]any {
	body := fixtures.CredentialServiceRequest(canonicalID, providerURL, "")
	body["display_name"] = name
	body["protected_resources"] = []string{providerURL + "/" + canonicalID}
	entries := make([]map[string]any, len(scopes))
	for i, scope := range scopes {
		entries[i] = map[string]any{"scope_value": scope, "description": "Scope " + scope}
	}
	body["scopes"] = entries
	return body
}

func (e *requirementEnv) createService(canonicalID, name string, scopes ...string) string {
	return e.created("/api/services", requirementServiceBody(canonicalID, name, e.upstream.URL(), scopes...))
}

func (e *requirementEnv) createCapability(canonicalID, serviceID string, scopes ...string) fixtures.CapabilityGroupResponseBody {
	resp := e.send(http.MethodPost, "/api/capability-groups", fixtures.AdminCapabilityGroupBody(canonicalID,
		fixtures.AdminCapability{CanonicalID: canonicalID, ServiceID: serviceID, Scopes: scopes}))
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
	return capabilityDecode[fixtures.CapabilityGroupResponseBody](resp)
}

func requirementSetBody(canonicalID string, capabilities ...string) map[string]any {
	return map[string]any{
		"canonical_id": canonicalID, "name": canonicalID, "description": "Permission set " + canonicalID,
		"capabilities": fixtures.AdminCapabilityEntries("mandatory", capabilities...),
	}
}

func (e *requirementEnv) createSet(canonicalID string, capabilities ...string) string {
	return e.created("/api/permission-sets", requirementSetBody(canonicalID, capabilities...))
}

func (e *requirementEnv) createAgent(definition map[string]any) string {
	return e.created("/api/agents", definition)
}

func (e *requirementEnv) created(path string, body any) string {
	resp := e.send(http.MethodPost, path, body)
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
	return capabilityDecode[struct {
		ID string `json:"id"`
	}](resp).ID
}

// send sends an Admin API request as Morgan, with an optional Prefer header.
func (e *requirementEnv) send(method, path string, body any, prefer ...string) capabilityResponse {
	resp, err := e.sendAs(requirementOperator, method, path, body, prefer...)
	Expect(err).NotTo(HaveOccurred())
	return resp
}

// sendAs makes no assertion, so parallel requests can call it from their goroutines.
// requirementClient waits longer than the shared test client. The broker applies parallel changes of
// one agent one after the other, so the last of many waits for all others.
var requirementClient = &http.Client{Timeout: time.Minute}

func (e *requirementEnv) sendAs(principal, method, path string, body any, prefer ...string) (capabilityResponse, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return capabilityResponse{}, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.admin.BaseURL()+path, reader)
	if err != nil {
		return capabilityResponse{}, err
	}
	req.Header.Set("X-Remote-User", principal)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if len(prefer) > 0 {
		req.Header.Set("Prefer", prefer[0])
	}
	resp, err := requirementClient.Do(req)
	if err != nil {
		return capabilityResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	return capabilityResponse{Status: resp.StatusCode, Header: resp.Header, Body: raw}, err
}

func requirementsPath(agent string) string {
	return "/api/agents/" + agent + "/service-requirements"
}

func requirementPath(agent, service string) string {
	return requirementsPath(agent) + "/" + service
}

func (e *requirementEnv) list(agent string, prefer ...string) []map[string]any {
	resp := e.send(http.MethodGet, requirementsPath(agent), nil, prefer...)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	body := capabilityDecode[map[string]json.RawMessage](resp)
	Expect(body).To(HaveLen(1))
	Expect(string(body["service_requirements"])).NotTo(Equal("null"))
	var requirements []map[string]any
	Expect(json.Unmarshal(body["service_requirements"], &requirements)).To(Succeed())
	return requirements
}

func (e *requirementEnv) read(agent, service string, prefer ...string) capabilityResponse {
	return e.send(http.MethodGet, requirementPath(agent, service), nil, prefer...)
}

func (e *requirementEnv) add(agent string, body any, prefer ...string) capabilityResponse {
	return e.send(http.MethodPost, requirementsPath(agent), body, prefer...)
}

func (e *requirementEnv) set(agent, service string, body any, prefer ...string) capabilityResponse {
	return e.send(http.MethodPut, requirementPath(agent, service), body, prefer...)
}

func (e *requirementEnv) remove(agent, service string, prefer ...string) capabilityResponse {
	return e.send(http.MethodDelete, requirementPath(agent, service), nil, prefer...)
}

// expectChange checks the status of an accepted change and returns its body.
func expectChange(resp capabilityResponse, status int) requirementChange {
	Expect(resp.Status).To(Equal(status), string(resp.Body))
	Expect(resp.Header.Get("Vary")).To(ContainSubstring("Prefer"))
	return capabilityDecode[requirementChange](resp)
}

func expectRequirementError(resp capabilityResponse, status int, code, message string) {
	Expect(resp.Status).To(Equal(status), string(resp.Body))
	Expect(resp.Body).To(MatchJSON(fmt.Sprintf(`{"error":%q,"message":%q}`, code, message)))
}

// agent returns the full agent representation.
func (e *requirementEnv) agent(reference string) map[string]any {
	resp := e.send(http.MethodGet, "/api/agents/"+reference, nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	return capabilityDecode[map[string]any](resp)
}

// otherFields returns the full representation without the two fields that a targeted change writes.
func (e *requirementEnv) otherFields(reference string) map[string]any {
	fields := e.agent(reference)
	delete(fields, "service_requirements")
	delete(fields, "updated_at")
	return fields
}

// storedUpdateTime reads the update time from storage, because responses show only seconds.
func (e *requirementEnv) storedUpdateTime(agentID string) time.Time {
	agent, err := e.store.Agents().Get(context.Background(), id.MustParseAgentID(agentID))
	Expect(err).NotTo(HaveOccurred())
	return agent.UpdatedAt
}

// expectUnchanged runs a request that must be rejected and checks that the agent stays the same.
func (e *requirementEnv) expectUnchanged(agentID string, request func()) {
	before, updatedAt := e.agent(agentID), e.storedUpdateTime(agentID)
	request()
	Expect(e.agent(agentID)).To(Equal(before))
	Expect(e.storedUpdateTime(agentID)).To(BeTemporally("==", updatedAt))
}

func (e *requirementEnv) records(match func(map[string]any) bool) []map[string]any {
	records, err := e.logs.Records()
	Expect(err).NotTo(HaveOccurred())
	var matched []map[string]any
	for _, record := range records {
		if match(record) {
			matched = append(matched, record)
		}
	}
	return matched
}

func (e *requirementEnv) auditRecords() []map[string]any {
	return e.records(func(record map[string]any) bool { return record["event"] == "agents.agent.updated" })
}

// consentServices returns the services that a user can grant to the agent, by permission set.
func (e *requirementEnv) consentServices(agentID string) map[string][]string {
	resp := capabilityDo(e.enduser, http.MethodGet, "/api/consent/agents/"+agentID, requirementUser, nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	services := map[string][]string{}
	for _, entry := range capabilityDecode[consentAgentDetail](resp).PermissionSets {
		for _, scope := range entry.PermissionSet.ServiceScopes {
			services[entry.PermissionSet.ID] = append(services[entry.PermissionSet.ID], scope.ServiceID)
		}
	}
	return services
}
