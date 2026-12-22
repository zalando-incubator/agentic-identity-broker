package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	extprochelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/pages"
)

// capabilityScreen runs the cast of specs/20261127-103502-consent-capability-narrowing/spec.md
// § Concrete Example Journeys in the browser: the production broker with a URL-aware end-user
// server and an Admin API server on the suite's storage, the Google service with every
// Workspace scope, and the Calendar, Drive and Chat groups in the Google Workspace set. The
// browser user is the suite's default principal.
type capabilityScreen struct {
	ctx             context.Context
	broker          *bootstrap.TestServer
	admin           *bootstrap.TestServer
	principal       string
	google          *model.ThirdpartyOAuth2ProviderEntity
	groups          map[string]fixtures.CapabilityGroupResponseBody
	workspace       fixtures.PermissionSetResponseBody
	consent         *pages.ConsentPage
	detail          *pages.DelegationDetailPage
	clientAssertion string
}

// capabilityAgent is an agent created through the Admin API, with the body that a replace
// sends again.
type capabilityAgent struct {
	ID          string
	Body        fixtures.AgentBody
	Granularity string
}

// capabilityGrantSelection is one capability_selections member of the end-user grant.
type capabilityGrantSelection struct {
	Intent                string   `json:"intent"`
	ResolvedCapabilityIDs []string `json:"resolved_capability_ids"`
}

func newCapabilityScreen() *capabilityScreen {
	GinkgoHelper()
	s := &capabilityScreen{ctx: context.Background(), principal: fixtures.DefaultPrincipal().String(), groups: map[string]fixtures.CapabilityGroupResponseBody{}}
	GetMockUpstream().WithSuccessfulTokenResponse()
	config := fixtures.OAuth2ConfigWithTokenExchange(GetMockUpstream().URL())
	builder, err := bootstrap.NewTestServerBuilder(config, GetTestStorage(), bootstrap.NewServerFactory(config, GetLogger()), GetLogger())
	Expect(err).NotTo(HaveOccurred())
	s.broker, err = builder.Build()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(s.broker.Close)
	s.admin, err = bootstrap.NewAdminTestServer(s.broker.App(), GetLogger())
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(s.admin.CloseListener)

	s.google = fixtures.GoogleWorkspaceService(GetMockUpstream().URL())
	s.google.Scopes = nil
	for _, scope := range fixtures.WorkspaceGoogleScopes {
		s.google.Scopes = append(s.google.Scopes, model.OAuthScope{ScopeValue: scope, Description: "Google " + scope})
	}
	s.createService(s.google)
	googleID := s.google.ID.String()
	for _, body := range []fixtures.CapabilityGroupBody{
		fixtures.WorkspaceCalendarGroupBody(googleID), fixtures.WorkspaceDriveGroupBody(googleID), fixtures.WorkspaceChatGroupBody(googleID),
	} {
		s.groups[body.CanonicalID] = s.createGroup(body)
	}
	s.workspace = s.createSet(fixtures.GoogleWorkspaceSetBody())
	s.consent = pages.NewConsentPage(GetTestPage(), s.broker.BaseURL())
	s.detail = pages.NewDelegationDetailPage(GetTestPage(), s.broker.BaseURL())
	s.clientAssertion = s.sign(map[string]any{"sub": "capability-gateway"})
	return s
}

func capabilityDecodeData[T any](raw []byte) T {
	GinkgoHelper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) == nil && len(envelope.Data) > 0 && envelope.Data[0] == '{' {
		raw = envelope.Data
	}
	var value T
	Expect(json.Unmarshal(raw, &value)).To(Succeed(), string(raw))
	return value
}

func capabilityRequest(server *bootstrap.TestServer, method, path, principal string, body any) (int, []byte) {
	GinkgoHelper()
	var input io.Reader
	headers := map[string]string{}
	if body != nil {
		raw, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		input = bytes.NewReader(raw)
		headers["Content-Type"] = "application/json"
	}
	resp, err := server.DirectRequest(method, path, principal, headers, input)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return resp.StatusCode, raw
}

// adminRequest sends an Admin API request as the operator and expects status.
func (s *capabilityScreen) adminRequest(method, path string, body any, status int) []byte {
	GinkgoHelper()
	got, raw := capabilityRequest(s.admin, method, path, fixtures.AdminPrincipal().String(), body)
	Expect(got).To(Equal(status), "%s %s: %s", method, path, raw)
	return raw
}

func (s *capabilityScreen) createService(service *model.ThirdpartyOAuth2ProviderEntity) {
	GinkgoHelper()
	Expect(GetTestStorage().Services().Create(s.ctx, service)).To(Succeed())
}

func (s *capabilityScreen) createGroup(body fixtures.CapabilityGroupBody) fixtures.CapabilityGroupResponseBody {
	GinkgoHelper()
	return capabilityDecodeData[fixtures.CapabilityGroupResponseBody](s.adminRequest(http.MethodPost, "/api/capability-groups", body, http.StatusCreated))
}

func (s *capabilityScreen) createSet(body fixtures.PermissionSetBody) fixtures.PermissionSetResponseBody {
	GinkgoHelper()
	return capabilityDecodeData[fixtures.PermissionSetResponseBody](s.adminRequest(http.MethodPost, "/api/permission-sets", body, http.StatusCreated))
}

type agentResponse struct {
	ID                 string `json:"id"`
	ConsentGranularity string `json:"consent_granularity"`
}

func (s *capabilityScreen) createAgent(body fixtures.AgentBody) *capabilityAgent {
	GinkgoHelper()
	created := capabilityDecodeData[agentResponse](s.adminRequest(http.MethodPost, "/api/agents", body, http.StatusCreated))
	return &capabilityAgent{ID: created.ID, Body: body, Granularity: created.ConsentGranularity}
}

// replaceAgent sends the agent's body as a replace and records the granularity it reports.
func (s *capabilityScreen) replaceAgent(agent *capabilityAgent) {
	GinkgoHelper()
	agent.Granularity = capabilityDecodeData[agentResponse](s.adminRequest(http.MethodPut, "/api/agents/"+agent.ID, agent.Body, http.StatusOK)).ConsentGranularity
}

// workspaceAssistant creates Workspace Assistant: its mandatory Google Workspace entry lists all
// eight capabilities with View events mandatory, and its optional Google requirement allows
// every Workspace scope. It sends no consent_granularity.
func (s *capabilityScreen) workspaceAssistant() *capabilityAgent {
	GinkgoHelper()
	return s.createAgent(fixtures.AgentBody{
		ClientID:       "workspace-assistant-" + id.NewAgentID().String()[:8],
		DisplayName:    "Workspace Assistant",
		Description:    "Schedules meetings and drafts documents from your files",
		PermissionSets: []fixtures.AgentPermissionSetBody{fixtures.WorkspaceAssistantEntry(s.workspace.ID)},
		ServiceRequirements: []fixtures.AgentServiceRequirementBody{
			{ServiceID: s.google.ID.String(), RequirementType: "optional", RequiredScopes: fixtures.WorkspaceGoogleScopes},
		},
	})
}

// docsHelper creates Docs Helper with one optional Google Workspace entry without a capability
// list and without consent_granularity.
func (s *capabilityScreen) docsHelper() *capabilityAgent {
	GinkgoHelper()
	return s.createAgent(fixtures.AgentBody{
		ClientID:       "docs-helper-" + id.NewAgentID().String()[:8],
		DisplayName:    "Docs Helper",
		Description:    "Summarises documents in your Drive",
		PermissionSets: []fixtures.AgentPermissionSetBody{{PermissionSetID: s.workspace.ID, RequirementType: "optional"}},
	})
}

// addManageSpaces adds Manage spaces to the Chat group, the Google Workspace set and the agent's
// entry (US5.1, US5.2).
func (s *capabilityScreen) addManageSpaces(agent *capabilityAgent) {
	GinkgoHelper()
	chat := s.groups["google-chat"].AsRequest()
	chat.Capabilities = append(chat.Capabilities, fixtures.ManageSpacesCapabilityBody(s.google.ID.String()))
	s.groups["google-chat"] = capabilityDecodeData[fixtures.CapabilityGroupResponseBody](
		s.adminRequest(http.MethodPut, "/api/capability-groups/"+s.groups["google-chat"].ID, chat, http.StatusOK))
	s.extendWorkspace(agent, fixtures.CapabilityGoogleChatSpaces)
}

// addJoinMeetings adds Join meetings on the new Zoom service to the set, the agent's entry and
// the agent's service requirements (US1.5, US5.4), and returns the Zoom service.
func (s *capabilityScreen) addJoinMeetings(agent *capabilityAgent) *model.ThirdpartyOAuth2ProviderEntity {
	GinkgoHelper()
	zoom := fixtures.ZoomService(GetMockUpstream().URL())
	s.createService(zoom)
	s.groups["zoom-meetings"] = s.createGroup(fixtures.MeetingsGroupBody(zoom.ID.String()))
	agent.Body.ServiceRequirements = append(agent.Body.ServiceRequirements, fixtures.AgentServiceRequirementBody{
		ServiceID: zoom.ID.String(), RequirementType: "optional", RequiredScopes: []string{fixtures.ZoomMeetingReadScope},
	})
	s.extendWorkspace(agent, fixtures.CapabilityZoomMeetingsJoin)
	return zoom
}

// extendWorkspace adds an optional capability to the Google Workspace set and the agent's entry.
func (s *capabilityScreen) extendWorkspace(agent *capabilityAgent, canonicalID string) {
	GinkgoHelper()
	set := fixtures.GoogleWorkspaceSetBody()
	for _, entry := range s.set(s.workspace.ID).Capabilities {
		if !containsCapabilityEntry(set.Capabilities, entry.CanonicalID) {
			set.Capabilities = append(set.Capabilities, fixtures.Optional(entry.CanonicalID))
		}
	}
	set.Capabilities = append(set.Capabilities, fixtures.Optional(canonicalID))
	s.adminRequest(http.MethodPut, "/api/permission-sets/"+s.workspace.ID, set, http.StatusOK)
	agent.Body.PermissionSets[0].Capabilities = append(agent.Body.PermissionSets[0].Capabilities, fixtures.Optional(canonicalID))
	s.replaceAgent(agent)
}

func containsCapabilityEntry(entries []fixtures.CapabilityEntryBody, canonicalID string) bool {
	for _, entry := range entries {
		if entry.CapabilityID == canonicalID {
			return true
		}
	}
	return false
}

func (s *capabilityScreen) set(reference string) fixtures.PermissionSetResponseBody {
	GinkgoHelper()
	return capabilityDecodeData[fixtures.PermissionSetResponseBody](s.adminRequest(http.MethodGet, "/api/permission-sets/"+reference, nil, http.StatusOK))
}

// capabilityIDs returns the UUIDs of the named capabilities.
func (s *capabilityScreen) capabilityIDs(canonicalIDs ...string) []string {
	GinkgoHelper()
	ids := make([]string, 0, len(canonicalIDs))
	for _, canonicalID := range canonicalIDs {
		for _, group := range s.groups {
			if capabilityID := group.CapabilityID(canonicalID); capabilityID != "" {
				ids = append(ids, capabilityID)
			}
		}
	}
	Expect(ids).To(HaveLen(len(canonicalIDs)), "every named capability exists")
	return ids
}

// seedSession stores a usable session of the browser user for service with scopes.
func (s *capabilityScreen) seedSession(service *model.ThirdpartyOAuth2ProviderEntity, scopes ...string) {
	GinkgoHelper()
	Expect(GetTestStorage().UserSessions().Create(s.ctx, fixtures.SessionForServiceWithScopes(s.principal, service.ID, scopes))).To(Succeed())
}

// approve consents through the end-user API with the selection per set.
func (s *capabilityScreen) approve(agent *capabilityAgent, selections map[string]any) {
	GinkgoHelper()
	status, raw := capabilityRequest(s.broker, http.MethodPost, "/api/consent/agents/"+agent.ID+"/grants", s.principal,
		map[string]any{"granted_permission_sets": selections})
	Expect(status).To(Equal(http.StatusCreated), string(raw))
}

// selections returns capability_selections of the user's grant through the end-user API, or nil
// when there is no grant.
func (s *capabilityScreen) selections(agent *capabilityAgent) map[string]capabilityGrantSelection {
	GinkgoHelper()
	status, raw := capabilityRequest(s.broker, http.MethodGet, "/api/consent/agents/"+agent.ID+"/grants", s.principal, nil)
	Expect(status).To(Equal(http.StatusOK), string(raw))
	var body struct {
		Data *struct {
			CapabilitySelections map[string]capabilityGrantSelection `json:"capability_selections"`
		} `json:"data"`
	}
	Expect(json.Unmarshal(raw, &body)).To(Succeed(), string(raw))
	if body.Data == nil {
		return nil
	}
	return body.Data.CapabilitySelections
}

func (s *capabilityScreen) sign(claims map[string]any) string {
	GinkgoHelper()
	now := time.Now()
	claims["iss"], claims["aud"] = GetMockUpstream().URL(), "token-exchange-broker"
	claims["iat"], claims["exp"] = now.Add(-time.Minute).Unix(), now.Add(time.Hour).Unix()
	token, err := helpers.SignTestJWT(claims, GetMockUpstream().GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	return token
}

func (s *capabilityScreen) subjectToken(agent *capabilityAgent) string {
	return s.sign(map[string]any{"sub": s.principal, "azp": agent.ID})
}

// exchange performs the RFC 8693 exchange a gateway sends for the agent and resource.
func (s *capabilityScreen) exchange(agent *capabilityAgent, resource string) (int, map[string]any) {
	GinkgoHelper()
	form := url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {s.subjectToken(agent)},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion":      {s.clientAssertion},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"resource":              {resource},
	}
	resp, err := s.broker.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	Expect(json.NewDecoder(resp.Body).Decode(&body)).To(Succeed())
	return resp.StatusCode, body
}

// evaluate asks the broker PDP for the agent's delegation permit for resource.
func (s *capabilityScreen) evaluate(agent *capabilityAgent, resource string) *helpers.AuthZENResponse {
	GinkgoHelper()
	resp, err := helpers.DoAuthZENEvaluation(&http.Client{Timeout: 10 * time.Second}, s.broker.BaseURL(), s.clientAssertion, "",
		helpers.AuthZENEvaluationBody(s.subjectToken(agent), resource, nil))
	Expect(err).NotTo(HaveOccurred())
	return resp
}

// gateway starts ExtProc with the shipped sample policy that maps MCP tools to capabilities.
func (s *capabilityScreen) gateway() extprocv3.ExternalProcessorClient {
	GinkgoHelper()
	policy, err := filepath.Abs("../../../examples/policies/capability-tool-map.rego")
	Expect(err).NotTo(HaveOccurred())
	env, err := bootstrap.NewExtProcEnvironmentWithOptions(s.broker.BaseURL(), s.clientAssertion, policy, bootstrap.TestLogger(0), bootstrap.ExtProcOptions{
		DisableToolApprovals: true,
		GrantContext:         extprocconfig.GrantContextConfig{Enabled: true, RequestTimeout: 2 * time.Second, MaxStaleness: time.Minute},
	})
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(env.Close)
	client, conn := extprochelpers.ConnectToExtProc(env.Address)
	DeferCleanup(func() { _ = conn.Close() })
	return client
}

// callTool sends an MCP tools/call for the agent through ExtProc to the Google MCP resource and
// reports whether ExtProc forwarded it with an exchanged token.
func (s *capabilityScreen) callTool(client extprocv3.ExternalProcessorClient, agent *capabilityAgent, tool string) bool {
	GinkgoHelper()
	headers := extprochelpers.NewRequestHeaders().
		WithHeader(":method", http.MethodPost).
		WithPath(fixtures.GoogleMCPResource).
		WithTokenExchangeMetadata(s.subjectToken(agent), fixtures.GoogleMCPResource).
		WithHeader("Mcp-Session-Id", "capability-screen").
		WithAgentgatewayProtocol("mcp").
		WithEndOfStream(false)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": map[string]any{}}})
	Expect(err).NotTo(HaveOccurred())
	headersResp, bodyResp := extprochelpers.SendHeadersAndBody(context.Background(), client, headers.BuildWithMetadata(), body)
	return bodyResp.GetRequestBody() != nil && extprochelpers.ExtractMutatedAuthorizationHeader(headersResp) != ""
}

// permit returns the requested scopes, sorted, and the granted capability canonical IDs, in
// order, of the agent's permit for resource.
func (s *capabilityScreen) permit(agent *capabilityAgent, resource string) ([]string, []string) {
	GinkgoHelper()
	resp := s.evaluate(agent, resource)
	Expect(resp.StatusCode).To(Equal(http.StatusOK), resp.Raw)
	Expect(resp.Body).To(HaveKeyWithValue("decision", true), resp.Raw)
	permit := resp.Body["context"].(map[string]any)
	var scopes, capabilities []string
	for _, scope := range permit["resource"].(map[string]any)["scopes"].([]any) {
		scopes = append(scopes, scope.(string))
	}
	sort.Strings(scopes)
	for _, ref := range permit["granted_capabilities"].([]any) {
		capabilities = append(capabilities, ref.(map[string]any)["canonical_id"].(string))
	}
	return scopes, capabilities
}

// expectNoServiceOrScope asserts SC-002 on the permissions card: no scope string anywhere and no
// element that names one of the services.
func (s *capabilityScreen) expectNoServiceOrScope(services []*model.ThirdpartyOAuth2ProviderEntity) {
	GinkgoHelper()
	text, err := s.consent.PermissionsCardText(s.ctx)
	Expect(err).NotTo(HaveOccurred())
	for _, service := range services {
		for _, scope := range service.Scopes {
			Expect(regexp.MustCompile(`(^|[^\w:./])`+regexp.QuoteMeta(scope.ScopeValue)+`($|[^\w:./])`).MatchString(text)).To(BeFalse(),
				"the permissions card names the scope %q: %s", scope.ScopeValue, text)
		}
		Expect(s.consent.PermissionsCardElementsNamed(s.ctx, service.DisplayName)).To(BeZero(),
			"the permissions card names the service %q", service.DisplayName)
	}
}

// opsCast is the Ops Copilot cast of Journey 3: GitHub Production, PagerDuty and Slack with
// their capability groups and sets, and the agent declaring GitHub Repositories as mandatory.
type opsCast struct {
	agent                    *capabilityAgent
	sets                     map[string]fixtures.PermissionSetResponseBody
	github, pagerDuty, slack *model.ThirdpartyOAuth2ProviderEntity
}

func (s *capabilityScreen) opsCopilot() opsCast {
	GinkgoHelper()
	cast := opsCast{
		github:    fixtures.OpsGitHubService(GetMockUpstream().URL()),
		pagerDuty: fixtures.PagerDutyService(GetMockUpstream().URL()),
		slack:     fixtures.SlackService(GetMockUpstream().URL()),
		sets:      map[string]fixtures.PermissionSetResponseBody{},
	}
	for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{cast.github, cast.pagerDuty, cast.slack} {
		s.createService(service)
	}
	for _, body := range fixtures.OpsGroupBodies(cast.github.ID.String(), cast.pagerDuty.ID.String(), cast.slack.ID.String()) {
		s.groups[body.CanonicalID] = s.createGroup(body)
	}
	for _, body := range fixtures.OpsSetBodies() {
		cast.sets[body.CanonicalID] = s.createSet(body)
	}
	cast.agent = s.createAgent(fixtures.AgentBody{
		ClientID: "ops-copilot-" + id.NewAgentID().String()[:8], ConsentGranularity: "capabilities",
		DisplayName: "Ops Copilot", Description: "Triages incidents across GitHub, PagerDuty and Slack",
		RedirectURIs: []string{"https://client.example.com/cb"},
		PermissionSets: []fixtures.AgentPermissionSetBody{
			{PermissionSetID: cast.sets["github-repositories"].ID, RequirementType: "mandatory"},
			{PermissionSetID: cast.sets["incident-timeline"].ID, RequirementType: "optional"},
			{PermissionSetID: cast.sets["slack-notifications"].ID, RequirementType: "optional"},
		},
		ServiceRequirements: []fixtures.AgentServiceRequirementBody{
			{ServiceID: cast.github.ID.String(), RequirementType: "optional", RequiredScopes: []string{fixtures.GitHubReadScope, fixtures.GitHubRepoScope}},
			{ServiceID: cast.pagerDuty.ID.String(), RequirementType: "optional", RequiredScopes: []string{fixtures.PagerDutyReadScope, fixtures.PagerDutyWriteScope}},
			{ServiceID: cast.slack.ID.String(), RequirementType: "optional", RequiredScopes: []string{fixtures.SlackChatWriteScope}},
		},
	})
	return cast
}

// authorizeToConsent sends the browser user's OAuth2 authorize request for agent with scope and
// returns the session token of the consent-page redirect.
func (s *capabilityScreen) authorizeToConsent(agent *capabilityAgent, scope string) string {
	GinkgoHelper()
	response, err := s.broker.AuthenticatedGET("/oauth2/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {agent.ID},
		"redirect_uri": {"https://client.example.com/cb"}, "state": {"requested-capabilities"}, "scope": {scope},
	}.Encode(), s.principal)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusFound), string(body))
	location, err := helpers.ExtractRedirectURL(response)
	Expect(err).NotTo(HaveOccurred())
	Expect(location.Path).To(Equal("/agents/" + agent.ID))
	return location.Query().Get("session_token")
}

func (s *capabilityScreen) approveOnScreen() {
	GinkgoHelper()
	Expect(s.consent.ExpectGrantSuccess(func() error { return s.consent.SubmitConsent(s.ctx) })).To(Succeed())
}

func (s *capabilityScreen) saveOnScreen() {
	GinkgoHelper()
	Expect(s.consent.ExpectGrantSuccess(func() error { return s.consent.SaveConsent(s.ctx) })).To(Succeed())
}

func (s *capabilityScreen) expectReadOnlyMode(on bool, description string) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		got, text, err := s.consent.ReadOnlyMode(s.ctx)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(Equal(on))
		g.Expect(text).To(Equal(description))
	}).Should(Succeed())
}

func (s *capabilityScreen) expectSetState(setName, state string) {
	GinkgoHelper()
	Eventually(func() (string, error) { return s.consent.CapabilitySetState(s.ctx, setName) }).Should(Equal(state))
}

func (s *capabilityScreen) expectConnectAccounts(names ...string) {
	GinkgoHelper()
	if names == nil {
		names = []string{}
	}
	Eventually(func() ([]string, error) { return s.consent.ConnectAccountServices(s.ctx) }).Should(ConsistOf(names))
}

func (s *capabilityScreen) expectApproveEnabled(enabled bool) {
	GinkgoHelper()
	Eventually(func() (bool, error) { return s.consent.IsConsentButtonEnabled(s.ctx) }).Should(Equal(enabled))
}

// details returns the visible label of a set row's details control and whether it is expanded.
func (s *capabilityScreen) details(setName string) (string, bool) {
	GinkgoHelper()
	label, expanded, err := s.consent.CapabilityDetailsToggle(s.ctx, setName)
	Expect(err).NotTo(HaveOccurred())
	return label, expanded
}

func (s *capabilityScreen) expectNoGrant(agent *capabilityAgent) {
	GinkgoHelper()
	Expect(s.selections(agent)).To(BeNil(), "no grant is stored")
}

const (
	googleWorkspace = "Google Workspace"
	viewEvents      = "View events"
	editEvents      = "Create and edit events"
	deleteEvents    = "Delete events"
	viewFiles       = "View and download files"
	editFiles       = "Create and edit files"
	shareFiles      = "Share files"
	readMessages    = "Read messages"
	sendMessages    = "Send messages"
)

var (
	workspaceReadOnlyNames = []string{viewEvents, viewFiles, readMessages}
	workspaceWriteNames    = []string{editEvents, deleteEvents, editFiles, shareFiles, sendMessages}
)

var _ = Describe("Capability selection on the consent screen", Label("capability-selection"), func() {
	var s *capabilityScreen

	BeforeEach(func() {
		s = newCapabilityScreen()
	})

	Context("when Alice opens Workspace Assistant for the first time without a Google session", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
		})

		// Scenario US1.1 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("shows one Google Workspace row at Full with no service or scope name and waits for the Google login", func() {
			Expect(s.consent.CapabilitySetNames(s.ctx)).To(Equal([]string{googleWorkspace}))
			s.expectSetState(googleWorkspace, "Full")
			label, expanded := s.details(googleWorkspace)
			Expect(label).To(Equal("Show what Full includes"))
			Expect(expanded).To(BeFalse(), "the details link starts collapsed")
			s.expectReadOnlyMode(false, "")
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			s.expectConnectAccounts("Google")
			s.expectApproveEnabled(false)
			Expect(s.consent.TakeScreenshot(s.ctx, "consent_capabilities_state_a_full")).To(Succeed())
			s.expectNoGrant(agent)

			By("enabling Approve & Delegate once Google is connected")
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			s.expectConnectAccounts()
			s.expectApproveEnabled(true)
		})
	})

	Context("when Alice opens Workspace Assistant with Google connected", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			s.expectApproveEnabled(true)
		})

		// Scenario US1.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("unchecks optional write capabilities when Read-only mode is switched on and stores exactly the three read-only IDs", func() {
			Expect(s.consent.SetReadOnlyMode(s.ctx, true)).To(Succeed())
			s.expectReadOnlyMode(true, "")
			s.expectSetState(googleWorkspace, "Read-only")
			label, expanded := s.details(googleWorkspace)
			Expect(label).To(Equal("Show what Read-only includes"))
			Expect(expanded).To(BeFalse())
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			Expect(s.consent.TakeScreenshot(s.ctx, "consent_capabilities_state_b_read_only")).To(Succeed())

			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			Expect(s.consent.CheckedCapabilities(s.ctx, googleWorkspace)).To(Equal(workspaceReadOnlyNames))
			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				Intent: "read_only", ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead),
			}}))

			By("sending the screen-built grant through the ExtProc gateway")
			gateway := s.gateway()
			Expect(s.callTool(gateway, agent, "calendar_list_events")).To(BeTrue(), "a read tool reaches the MCP target")
			Expect(s.callTool(gateway, agent, "calendar_create_event")).To(BeFalse(), "a write tool is denied before the MCP target")
		})

		// Scenario US2.1 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
		It("shows capabilities under group headings with a locked required capability", func() {
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			label, expanded := s.details(googleWorkspace)
			Expect(label).To(Equal("Hide details"))
			Expect(expanded).To(BeTrue())
			headings, capabilities, err := s.consent.CapabilityGroups(s.ctx, googleWorkspace)
			Expect(err).NotTo(HaveOccurred())
			Expect(headings).To(Equal([]string{"Calendar", "Drive", "Chat"}))
			Expect(capabilities).To(Equal(map[string][]string{
				"Calendar": {viewEvents, editEvents, deleteEvents},
				"Drive":    {viewFiles, editFiles, shareFiles},
				"Chat":     {readMessages, sendMessages},
			}))
			locked, err := s.consent.Capability(s.ctx, googleWorkspace, viewEvents)
			Expect(err).NotTo(HaveOccurred())
			Expect(locked.Locked).To(BeTrue(), "View events is checked and disabled")
			Expect(locked.Description).To(HavePrefix("Required by this agent."))
			for _, name := range append(workspaceWriteNames, viewFiles, readMessages) {
				optional, err := s.consent.Capability(s.ctx, googleWorkspace, name)
				Expect(err).NotTo(HaveOccurred())
				Expect(optional.Checked).To(BeTrue(), name)
				Expect(optional.Locked).To(BeFalse(), name)
				Expect(optional.Description).NotTo(ContainSubstring("Required by this agent"), name)
			}
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			s.expectNoGrant(agent)
		})

		// Scenario US2.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
		It("shows Custom and Partly after adding a write capability and stores four IDs", func() {
			Expect(s.consent.SetReadOnlyMode(s.ctx, true)).To(Succeed())
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			Expect(s.consent.SetCapability(s.ctx, googleWorkspace, editEvents, true)).To(Succeed())
			s.expectSetState(googleWorkspace, "Custom")
			s.expectReadOnlyMode(false, "Partly")
			Expect(s.consent.CheckedCapabilities(s.ctx, googleWorkspace)).To(Equal([]string{viewEvents, editEvents, viewFiles, readMessages}))
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			Expect(s.consent.TakeScreenshot(s.ctx, "consent_capabilities_state_c_custom")).To(Succeed())

			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit,
					fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead),
			}}))
		})

		// Scenario US2.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
		It("derives Read-only from a hand-checked selection and stores the same grant as the preset", func() {
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			for _, name := range workspaceWriteNames {
				Expect(s.consent.SetCapability(s.ctx, googleWorkspace, name, false)).To(Succeed())
			}
			s.expectSetState(googleWorkspace, "Read-only")
			s.expectReadOnlyMode(true, "")
			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				Intent: "read_only", ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead),
			}}), "identical to the grant that the Read-only preset stores")

			By("deriving Full from a hand-checked Full selection and storing Full intent")
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			for _, name := range workspaceWriteNames {
				Expect(s.consent.SetCapability(s.ctx, googleWorkspace, name, true)).To(Succeed())
			}
			s.expectSetState(googleWorkspace, "Full")
			s.expectReadOnlyMode(false, "")
			s.saveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				Intent: "full", ResolvedCapabilityIDs: s.capabilityIDs(fixtures.WorkspaceCanonicalIDs...),
			}}))
		})
	})

	Context("when the operator makes Create and edit events mandatory while Alice's page is open in Read-only mode", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.SetReadOnlyMode(s.ctx, true)).To(Succeed())
			s.expectReadOnlyMode(true, "")
			for i, entry := range agent.Body.PermissionSets[0].Capabilities {
				if entry.CapabilityID == fixtures.CapabilityGoogleCalendarEdit {
					agent.Body.PermissionSets[0].Capabilities[i] = fixtures.Mandatory(fixtures.CapabilityGoogleCalendarEdit)
				}
			}
			s.replaceAgent(agent)
		})

		// Scenario US1.9 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("asks for a reload instead of saving, then stores the Read-only preset with the kept write capability explicitly", func() {
			Expect(s.consent.SubmitConsent(s.ctx)).To(Succeed())
			Expect(s.consent.SaveConflictMessage(s.ctx)).To(Equal(
				"This agent's permissions changed after you opened this page. Reload the page to review them, then save again."))
			Expect(s.consent.TakeScreenshot(s.ctx, "consent_capabilities_save_conflict_reload")).To(Succeed())
			s.expectNoGrant(agent)

			Expect(s.consent.ReloadAfterSaveConflict(s.ctx)).To(Succeed())
			Expect(s.consent.SetReadOnlyMode(s.ctx, true)).To(Succeed())
			Expect(s.consent.KeepsWriteAccess(s.ctx, googleWorkspace)).To(ContainSubstring("Create and edit events"))
			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit,
					fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead),
			}}))
		})
	})

	Context("when the operator makes Delete events mandatory while Alice's custom selection is open", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			for _, name := range []string{deleteEvents, shareFiles, sendMessages} {
				Expect(s.consent.SetCapability(s.ctx, googleWorkspace, name, false)).To(Succeed())
			}
			s.expectSetState(googleWorkspace, "Custom")
			for i, entry := range agent.Body.PermissionSets[0].Capabilities {
				if entry.CapabilityID == fixtures.CapabilityGoogleCalendarDel {
					agent.Body.PermissionSets[0].Capabilities[i] = fixtures.Mandatory(fixtures.CapabilityGoogleCalendarDel)
				}
			}
			s.replaceAgent(agent)
		})

		// Scenario US2.5 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
		It("asks for a reload instead of saving, then stores the custom selection with the newly mandatory capability", func() {
			Expect(s.consent.SubmitConsent(s.ctx)).To(Succeed())
			Expect(s.consent.SaveConflictMessage(s.ctx)).To(Equal(
				"This agent's permissions changed after you opened this page. Reload the page to review them, then save again."))
			s.expectNoGrant(agent)

			Expect(s.consent.ReloadAfterSaveConflict(s.ctx)).To(Succeed())
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			deleteBox, err := s.consent.Capability(s.ctx, googleWorkspace, deleteEvents)
			Expect(err).NotTo(HaveOccurred())
			Expect(deleteBox.Locked).To(BeTrue(), "the newly mandatory capability is checked and locked")
			for _, name := range []string{shareFiles, sendMessages} {
				Expect(s.consent.SetCapability(s.ctx, googleWorkspace, name, false)).To(Succeed())
			}
			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit,
					fixtures.CapabilityGoogleCalendarDel, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleDriveEdit,
					fixtures.CapabilityGoogleChatRead),
			}}))
		})
	})

	Context("when Workspace Assistant's set also offers Join meetings on Zoom", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.addJoinMeetings(agent)
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
		})

		// Scenario US1.5 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("removes a service from Connect Your Accounts when no checked capability needs it", func() {
			s.expectConnectAccounts("Zoom")
			s.expectApproveEnabled(false)
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			Expect(s.consent.SetCapability(s.ctx, googleWorkspace, "Join meetings", false)).To(Succeed())
			s.expectConnectAccounts()
			s.expectApproveEnabled(true)
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})

			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.WorkspaceCanonicalIDs...),
			}}), "the grant holds the eight Google capabilities without Join meetings")
		})
	})

	Context("when Alice turns on Read-only mode for Ops Copilot with only GitHub Production connected", func() {
		var (
			agent              *capabilityAgent
			ops                map[string]fixtures.PermissionSetResponseBody
			github, pagerDuty  *model.ThirdpartyOAuth2ProviderEntity
			slack              *model.ThirdpartyOAuth2ProviderEntity
			readRepositories   string
			viewIncidents      string
			opsServiceEntities []*model.ThirdpartyOAuth2ProviderEntity
		)

		BeforeEach(func() {
			cast := s.opsCopilot()
			agent, ops = cast.agent, cast.sets
			github, pagerDuty, slack = cast.github, cast.pagerDuty, cast.slack
			opsServiceEntities = []*model.ThirdpartyOAuth2ProviderEntity{github, pagerDuty, slack}
			readRepositories = s.capabilityIDs(fixtures.CapabilityGitHubRepoRead)[0]
			viewIncidents = s.capabilityIDs(fixtures.CapabilityPagerDutyView)[0]
			s.seedSession(github, fixtures.GitHubReadScope, fixtures.GitHubRepoScope)
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.SetReadOnlyMode(s.ctx, true)).To(Succeed())
			s.expectReadOnlyMode(true, "")
		})

		// Scenario US1.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("keeps a mandatory write capability under Read-only mode and names it with Keeps write access", func() {
			Expect(s.consent.KeepsWriteAccess(s.ctx, "Slack Notifications")).To(Equal("Post updates is required in this set. Switch the set off to withhold it."))
			Expect(s.consent.IsPermissionSetSelected(s.ctx, "Slack Notifications")).To(BeTrue())
			s.expectSetState("GitHub Repositories", "Read-only")
			Expect(s.consent.KeepsWriteAccess(s.ctx, "GitHub Repositories")).To(BeEmpty())
			Expect(s.consent.HasPresetControl(s.ctx, "Incident Timeline")).To(BeFalse(), "its read-only preset is its whole offer")
			Expect(s.consent.IsPermissionSetSelected(s.ctx, "Incident Timeline")).To(BeTrue())
			Expect(s.consent.ExpandCapabilities(s.ctx, "Incident Timeline")).To(Succeed())
			Expect(s.consent.CheckedCapabilities(s.ctx, "Incident Timeline")).To(Equal([]string{"View incidents"}))
			s.expectConnectAccounts("PagerDuty", "Slack")
			s.expectApproveEnabled(false)
			s.expectNoServiceOrScope(opsServiceEntities)
			Expect(s.consent.TakeScreenshot(s.ctx, "consent_capabilities_state_d_keeps_write")).To(Succeed())
			s.expectNoGrant(agent)
		})

		// Scenario US1.4 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("withholds a switched-off optional set entirely, removes its login and requests none of its scopes", func() {
			Expect(s.consent.TogglePermissionSet(s.ctx, "Slack Notifications")).To(Succeed())
			s.expectConnectAccounts("PagerDuty")

			By("logging in to PagerDuty and keeping the selection across the provider round trip")
			Expect(s.consent.DelegateService(s.ctx, "PagerDuty")).To(Succeed())
			Eventually(func() (string, error) { return s.consent.GetURLQueryParam("success") }, 10*time.Second, 100*time.Millisecond).Should(Equal("true"))
			Expect(s.consent.WaitForPageLoad(s.ctx)).To(Succeed())
			s.expectConnectAccounts()
			s.expectReadOnlyMode(true, "")
			Expect(s.consent.IsPermissionSetSelected(s.ctx, "Slack Notifications")).To(BeFalse())
			Expect(s.consent.IsPermissionSetSelected(s.ctx, "Incident Timeline")).To(BeTrue())
			s.expectSetState("GitHub Repositories", "Read-only")
			s.expectApproveEnabled(true)

			s.approveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{
				ops["github-repositories"].ID: {Intent: "read_only", ResolvedCapabilityIDs: []string{readRepositories}},
				ops["incident-timeline"].ID:   {Intent: "read_only", ResolvedCapabilityIDs: []string{viewIncidents}},
			}), "the grant has no entry for Slack Notifications, and Incident Timeline, whose presets are equal, keeps Read-only intent")
			slackDecision := s.evaluate(agent, slack.ProtectedResources[0])
			Expect(slackDecision.Body).To(HaveKeyWithValue("decision", false), "the broker requests no Slack scopes for this grant: %s", slackDecision.Raw)
		})
	})

	Context("when Ops Copilot asks for GitHub Production after Alice approved it in Read-only mode", func() {
		var (
			agent  *capabilityAgent
			ops    map[string]fixtures.PermissionSetResponseBody
			github *model.ThirdpartyOAuth2ProviderEntity
		)

		BeforeEach(func() {
			cast := s.opsCopilot()
			agent, ops, github = cast.agent, cast.sets, cast.github
			s.seedSession(github, fixtures.GitHubReadScope, fixtures.GitHubRepoScope)
			s.approve(agent, map[string]any{ops["github-repositories"].ID: map[string]any{"intent": "read_only"}})
			sessionToken := s.authorizeToConsent(agent, "openid "+s.broker.BaseURL()+"/sessions/github-production")
			Expect(s.consent.NavigateToAgentWithSessionToken(s.ctx, agent.ID, sessionToken)).To(Succeed())
			Expect(s.consent.WaitForRequestedService(s.ctx, "GitHub Production")).To(Succeed())
		})

		// Scenario US1.6 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("opens the covering set, marks the capabilities that allow the request and names no scope", func() {
			Expect(s.consent.IsRequestedCandidate(s.ctx, "GitHub Repositories")).To(BeTrue())
			Expect(s.consent.RequestedServiceStatus(s.ctx, "GitHub Production")).To(Equal("Connected"))
			Expect(s.consent.RequestedServiceSelection(s.ctx, "GitHub Production")).To(Equal("More capabilities needed"))
			_, expanded := s.details("GitHub Repositories")
			Expect(expanded).To(BeTrue(), "a covering set opens while the request is not allowed")
			Expect(s.consent.AskedForCapabilities(s.ctx, "GitHub Repositories")).To(Equal([]string{"Read repositories", "Write repositories"}))
			Expect(s.consent.CheckedCapabilities(s.ctx, "GitHub Repositories")).To(Equal([]string{"Read repositories"}))
			Expect(s.consent.IsSaveButtonEnabled(s.ctx)).To(BeFalse())
			Expect(s.consent.SaveDisabledReason(s.ctx)).To(Equal("To save: turn on more capabilities marked Asked for under GitHub Production."))
			card, err := s.consent.PermissionsCardText(s.ctx)
			Expect(err).NotTo(HaveOccurred())
			for _, scope := range []string{fixtures.GitHubReadScope, fixtures.GitHubRepoScope} {
				Expect(card).NotTo(MatchRegexp(`(^|\s)`+regexp.QuoteMeta(scope)+`(\s|$)`), "the permissions card names scope %q", scope)
			}
			Expect(s.consent.TakeRequestedServiceScreenshot(s.ctx, "consent_capabilities_requested_service_needs_capability")).To(Succeed())

			Expect(s.consent.SetCapability(s.ctx, "GitHub Repositories", "Write repositories", true)).To(Succeed())
			Eventually(func() (string, error) {
				return s.consent.RequestedServiceSelection(s.ctx, "GitHub Production")
			}).Should(Equal("Allowed"))
			Eventually(func() (bool, error) { return s.consent.IsSaveButtonEnabled(s.ctx) }).Should(BeTrue())
			Expect(s.consent.TakeRequestedServiceScreenshot(s.ctx, "consent_capabilities_requested_service_ready")).To(Succeed())

			Expect(s.consent.ClickSave(s.ctx)).To(Succeed())
			Eventually(func() string {
				return s.selections(agent)[ops["github-repositories"].ID].Intent
			}, 10*time.Second, 100*time.Millisecond).Should(Equal("full"), "the set at its Full preset is stored as Full intent")
		})
	})

	Context("when Alice holds the custom Workspace Assistant grant (Journey 2)", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			s.approve(agent, map[string]any{s.workspace.ID: map[string]any{"granted_capability_ids": s.capabilityIDs(
				fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead)}})
		})

		// Scenario US4.1 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 4)
		It("summarises granted capabilities by group, lists withheld ones and shows connected accounts", func() {
			Expect(s.consent.NavigateToOverview(s.ctx)).To(Succeed())
			Expect(s.consent.OpenDelegationCard(s.ctx, "Workspace Assistant")).To(Succeed())
			Expect(s.detail.WaitForLoaded(s.ctx)).To(Succeed())
			Expect(s.detail.GetCurrentURL(s.ctx)).To(HaveSuffix("/delegations/" + agent.ID))
			Expect(s.detail.AgentName(s.ctx)).To(Equal("Workspace Assistant"))
			Expect(s.detail.IsActive(s.ctx)).To(BeTrue())
			Expect(s.detail.SetNames(s.ctx)).To(Equal([]string{googleWorkspace}))
			Expect(s.detail.SetPreset(s.ctx, googleWorkspace)).To(Equal("Custom"))
			Expect(s.detail.GroupLines(s.ctx, googleWorkspace)).To(Equal(map[string]string{
				"Calendar": "View events · Create and edit events",
				"Drive":    "View and download files",
				"Chat":     "Read messages",
			}))
			Expect(s.detail.NotGranted(s.ctx, googleWorkspace)).To(Equal("Not granted: Delete events, Create and edit files, Share files, Send messages"))
			Expect(s.detail.HasFixedAtApprovalNote(s.ctx, googleWorkspace)).To(BeFalse())
			Expect(s.detail.ConnectedAccounts(s.ctx)).To(Equal(map[string]string{"Google": "Connected"}))
			Expect(s.detail.TakeScreenshot(s.ctx, "consent_capabilities_state_e_detail")).To(Succeed())
			Expect(s.selections(agent)).To(HaveKey(s.workspace.ID))

			By("revoking from the delegation detail")
			Expect(s.detail.RevokeAllAccess(s.ctx, "Workspace Assistant")).To(Succeed())
			Eventually(func() map[string]capabilityGrantSelection { return s.selections(agent) }).Should(BeNil())
		})

		// Scenario US4.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 4)
		It("reopens the consent screen from Change permissions with the stored selection", func() {
			Expect(s.detail.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.detail.ChangePermissions(s.ctx)).To(Succeed())
			Expect(s.consent.WaitForPageLoad(s.ctx)).To(Succeed())
			Expect(s.consent.GetCurrentURL(s.ctx)).To(HaveSuffix("/agents/" + agent.ID))
			s.expectSetState(googleWorkspace, "Custom")
			s.expectReadOnlyMode(false, "Partly")
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			Expect(s.consent.CheckedCapabilities(s.ctx, googleWorkspace)).To(Equal([]string{viewEvents, editEvents, viewFiles, readMessages}))
			locked, err := s.consent.Capability(s.ctx, googleWorkspace, viewEvents)
			Expect(err).NotTo(HaveOccurred())
			Expect(locked.Locked).To(BeTrue())
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			Expect(s.selections(agent)[s.workspace.ID].ResolvedCapabilityIDs).To(HaveLen(4))
		})
	})

	Context("when Bob's grant from before this feature explicitly holds all eight capabilities", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			var ids []id.CapabilityID
			for _, capabilityID := range s.capabilityIDs(fixtures.WorkspaceCanonicalIDs...) {
				ids = append(ids, id.MustParseCapabilityID(capabilityID))
			}
			Expect(GetTestStorage().UserGrants().Create(s.ctx, fixtures.ExplicitCapabilityGrant(
				id.Principal(s.principal), id.MustParseAgentID(agent.ID), id.MustParsePermissionSetID(s.workspace.ID), ids...))).To(Succeed())
		})

		// Scenario US5.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
		It("keeps a fixed Full-equal grant, notes it and shows the added capability as not granted", func() {
			Expect(s.detail.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.detail.SetPreset(s.ctx, googleWorkspace)).To(Equal("Full"))
			Expect(s.detail.HasFixedAtApprovalNote(s.ctx, googleWorkspace)).To(BeTrue())
			Expect(s.detail.NotGranted(s.ctx, googleWorkspace)).To(BeEmpty())
			Expect(s.detail.TakeScreenshot(s.ctx, "consent_capabilities_fixed_full_note")).To(Succeed())

			By("adding Manage spaces to the set and the agent's entry")
			s.addManageSpaces(agent)
			status, body := s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)
			scopes, capabilities := s.permit(agent, fixtures.GoogleMCPResource)
			Expect(scopes).NotTo(ContainElement(fixtures.GoogleChatSpacesScope), "the fixed grant requests no chat.spaces")
			Expect(capabilities).NotTo(ContainElement(fixtures.CapabilityGoogleChatSpaces), "policy receives no google-chat-spaces reference")
			Expect(capabilities).To(HaveLen(len(fixtures.WorkspaceCanonicalIDs)))

			Expect(s.detail.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.detail.SetPreset(s.ctx, googleWorkspace)).To(Equal("Custom"))
			Expect(s.detail.NotGranted(s.ctx, googleWorkspace)).To(Equal("Not granted: Manage spaces"))
			Expect(s.detail.HasFixedAtApprovalNote(s.ctx, googleWorkspace)).To(BeFalse())
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.WorkspaceCanonicalIDs...),
			}}))
		})
	})

	Context("when Carol holds a Read-only grant and the operator makes Create and edit events mandatory", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			s.approve(agent, map[string]any{s.workspace.ID: map[string]any{"intent": "read_only"}})
			Expect(s.selections(agent)[s.workspace.ID].Intent).To(Equal("read_only"))
			status, body := s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)
			for i, entry := range agent.Body.PermissionSets[0].Capabilities {
				if entry.CapabilityID == fixtures.CapabilityGoogleCalendarEdit {
					agent.Body.PermissionSets[0].Capabilities[i] = fixtures.Mandatory(fixtures.CapabilityGoogleCalendarEdit)
				}
			}
			s.replaceAgent(agent)
		})

		// Scenario US5.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
		It("fails closed with the consent error URI when a Read-only intent grant lacks a newly mandatory capability, shows it locked and succeeds after re-approval", func() {
			status, body := s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusForbidden))
			Expect(body).To(HaveKeyWithValue("error", "access_denied"))
			Expect(body).NotTo(HaveKey("access_token"))
			Expect(body).To(HaveKeyWithValue("error_uri", s.broker.BaseURL()+"/agents/"+agent.ID))

			errorURI, err := url.Parse(body["error_uri"].(string))
			Expect(err).NotTo(HaveOccurred())
			Expect(s.consent.Navigate(s.ctx, errorURI.RequestURI())).To(Succeed())
			Expect(s.consent.WaitForPageLoad(s.ctx)).To(Succeed())
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			edit, err := s.consent.Capability(s.ctx, googleWorkspace, editEvents)
			Expect(err).NotTo(HaveOccurred())
			Expect(edit.Locked).To(BeTrue(), "Create and edit events is checked and locked")
			Expect(edit.Description).To(HavePrefix("Required by this agent."))
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})

			s.saveOnScreen()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit,
					fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead),
			}}))
			status, body = s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)
		})
	})

	Context("when Alice's Full intent grant picks up Join meetings on Zoom, which she never connected", func() {
		var (
			agent *capabilityAgent
			zoom  *model.ThirdpartyOAuth2ProviderEntity
		)

		BeforeEach(func() {
			agent = s.workspaceAssistant()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
			s.approve(agent, map[string]any{s.workspace.ID: map[string]any{"intent": "full"}})
			s.addManageSpaces(agent)
			zoom = s.addJoinMeetings(agent)
		})

		// Scenario US5.4 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
		It("keeps a Full intent grant valid, returns the session-recovery error for a new unconnected service and shows it as Not connected", func() {
			status, body := s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)

			status, body = s.exchange(agent, fixtures.ZoomMCPResource)
			Expect(status).To(Equal(http.StatusBadRequest), "%v", body)
			Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
			recovery, err := url.Parse(body["error_uri"].(string))
			Expect(err).NotTo(HaveOccurred())
			Expect(recovery.Scheme + "://" + recovery.Host).To(Equal(s.broker.BaseURL()))
			Expect(recovery.Path).To(Equal("/api/third-party/" + zoom.ID.String() + "/oauth2/authorize"))
			Expect(recovery.Query().Get("redirect_uri")).To(Equal(s.broker.BaseURL() + "/sessions/zoom"))

			Expect(s.detail.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.detail.SetPreset(s.ctx, googleWorkspace)).To(Equal("Full"))
			Expect(s.detail.ConnectedAccounts(s.ctx)).To(Equal(map[string]string{"Google": "Connected", "Zoom": "Not connected"}))
			Expect(s.detail.HasLogin(s.ctx, "Zoom")).To(BeTrue())
			selection := s.selections(agent)[s.workspace.ID]
			Expect(selection.Intent).To(Equal("full"))
			Expect(selection.ResolvedCapabilityIDs).To(ContainElements(s.capabilityIDs(fixtures.CapabilityGoogleChatSpaces, fixtures.CapabilityZoomMeetingsJoin)))
			Expect(selection.ResolvedCapabilityIDs).To(HaveLen(10))
		})
	})

	Context("when the operator creates Workspace Assistant without consent_granularity", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.workspaceAssistant()
		})

		// Scenario US6.1 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("derives the capabilities granularity for an agent created with capability lists and shows Read-only mode", func() {
			Expect(agent.Granularity).To(Equal("capabilities"))
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeTrue())
			Expect(s.consent.HasPresetControl(s.ctx, googleWorkspace)).To(BeTrue())
			s.expectSetState(googleWorkspace, "Full")
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			s.expectNoGrant(agent)
		})
	})

	Context("when the operator creates Docs Helper without capability lists or consent_granularity (Journey 5)", func() {
		var agent *capabilityAgent

		BeforeEach(func() {
			agent = s.docsHelper()
			s.seedSession(s.google, fixtures.WorkspaceGoogleScopes...)
		})

		approveEverything := func() {
			GinkgoHelper()
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.TogglePermissionSet(s.ctx, googleWorkspace)).To(Succeed())
			Eventually(func() (bool, error) { return s.consent.IsPermissionSetSelected(s.ctx, googleWorkspace) }).Should(BeTrue())
			s.expectApproveEnabled(true)
			s.approveOnScreen()
		}

		// Scenario US6.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("derives the services granularity for an agent without capability lists and keeps the per-service screen and card link", func() {
			Expect(agent.Granularity).To(Equal("services"))
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeFalse())
			Expect(s.consent.HasPresetControl(s.ctx, googleWorkspace)).To(BeFalse())
			approveEverything()
			Expect(s.selections(agent)).To(Equal(map[string]capabilityGrantSelection{s.workspace.ID: {
				ResolvedCapabilityIDs: s.capabilityIDs(fixtures.WorkspaceCanonicalIDs...),
			}}), "the per-service screen stores explicit IDs")

			Expect(s.consent.NavigateToOverview(s.ctx)).To(Succeed())
			Expect(s.consent.OpenDelegationCard(s.ctx, "Docs Helper")).To(Succeed())
			Expect(s.consent.WaitForPageLoad(s.ctx)).To(Succeed())
			Expect(s.consent.GetCurrentURL(s.ctx)).To(HaveSuffix("/agents/" + agent.ID))
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeFalse())
		})

		// Scenario US6.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("uses an explicit consent granularity and derives it again when a replace omits it", func() {
			agent.Body.ConsentGranularity = "capabilities"
			s.replaceAgent(agent)
			Expect(agent.Granularity).To(Equal("capabilities"))
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeTrue())
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})

			agent.Body.ConsentGranularity = ""
			s.replaceAgent(agent)
			Expect(agent.Granularity).To(Equal("services"))
			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeFalse())
			s.expectNoGrant(agent)
		})

		// Scenario US6.5 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("keeps a grant valid and rebuilds it on the capability screen after the granularity changes", func() {
			approveEverything()
			before := s.selections(agent)
			status, body := s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)
			scopes, capabilities := s.permit(agent, fixtures.GoogleMCPResource)

			agent.Body.ConsentGranularity = "capabilities"
			s.replaceAgent(agent)
			Expect(agent.Granularity).To(Equal("capabilities"))
			status, body = s.exchange(agent, fixtures.GoogleMCPResource)
			Expect(status).To(Equal(http.StatusOK), "%v", body)
			afterScopes, afterCapabilities := s.permit(agent, fixtures.GoogleMCPResource)
			Expect(afterScopes).To(Equal(scopes), "the exchange requests the same scopes")
			Expect(afterCapabilities).To(Equal(capabilities), "policy receives the same capabilities")

			Expect(s.consent.NavigateToAgent(s.ctx, agent.ID)).To(Succeed())
			Expect(s.consent.HasReadOnlyMode(s.ctx)).To(BeTrue())
			s.expectSetState(googleWorkspace, "Full")
			Expect(s.consent.ExpandCapabilities(s.ctx, googleWorkspace)).To(Succeed())
			Expect(s.consent.CheckedCapabilities(s.ctx, googleWorkspace)).To(Equal([]string{
				viewEvents, editEvents, deleteEvents, viewFiles, editFiles, shareFiles, readMessages, sendMessages,
			}))
			s.expectNoServiceOrScope([]*model.ThirdpartyOAuth2ProviderEntity{s.google})
			Expect(s.selections(agent)).To(Equal(before), "the stored grant is unchanged")
		})
	})
})
