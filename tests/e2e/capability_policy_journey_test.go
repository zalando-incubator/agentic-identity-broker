package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	extprochelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// sampleCapabilityPolicy is the shipped sample policy that maps MCP tools to capabilities.
const sampleCapabilityPolicy = "../../examples/policies/capability-tool-map.rego"

// capabilityPolicyJourney runs Journey 1 of specs/20261127-140720-capability-model/spec.md: the
// real broker with the Calendar and Drive groups and three sets over the Google service, Alice's
// usable Google session, and the production ExtProc composition with the embedded OPA engine.
type capabilityPolicyJourney struct {
	*capabilityEnv
	calendar, drive fixtures.CapabilityGroupResponseBody
	sets            map[string]fixtures.PermissionSetResponseBody
	agentID         id.AgentID
	agent           fixtures.AgentBody
	subjectToken    string
	clientAssertion string
}

func newCapabilityPolicyJourney() *capabilityPolicyJourney {
	j := &capabilityPolicyJourney{capabilityEnv: newCapabilityEnv(), sets: map[string]fixtures.PermissionSetResponseBody{}}
	googleID := j.google.ID.String()
	j.calendar = j.createGroup(fixtures.CalendarGroupBody(googleID))
	j.drive = j.createGroup(fixtures.DriveGroupBody(googleID))
	for _, body := range []fixtures.PermissionSetBody{fixtures.CalendarSetBody(), fixtures.DriveReaderSetBody(), fixtures.WorkspaceReaderSetBody()} {
		j.sets[body.CanonicalID] = j.createSet(body)
	}
	j.seedSession(j.google, fixtures.GoogleScopes...)
	j.clientAssertion = j.sign(map[string]any{"sub": "capability-gateway"})
	return j
}

func (j *capabilityPolicyJourney) sign(claims map[string]any) string {
	now := time.Now()
	claims["iss"], claims["aud"] = j.upstream.URL(), "token-exchange-broker"
	claims["iat"], claims["exp"] = now.Add(-time.Minute).Unix(), now.Add(time.Hour).Unix()
	token, err := helpers.SignTestJWT(claims, j.upstream.GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	return token
}

// declare registers the Workspace Assistant with the set entries and signs Alice's subject token.
func (j *capabilityPolicyJourney) declare(entries ...fixtures.AgentPermissionSetBody) {
	j.agent = fixtures.WorkspaceAssistantBody(j.google.ID.String(), entries...)
	j.agentID = j.createAgent(j.agent)
	j.subjectToken = j.sign(map[string]any{"sub": j.user.String(), "azp": j.agentID.String()})
}

// entry returns an agent entry for the set with that canonical ID.
func (j *capabilityPolicyJourney) entry(canonicalID, requirement string, capabilities ...fixtures.CapabilityEntryBody) fixtures.AgentPermissionSetBody {
	return fixtures.AgentPermissionSetBody{PermissionSetID: j.sets[canonicalID].ID, RequirementType: requirement, Capabilities: capabilities}
}

// grant consents through today's grant request with Google included in every named set.
func (j *capabilityPolicyJourney) grant(canonicalIDs ...string) {
	included := map[string][]string{}
	for _, canonicalID := range canonicalIDs {
		included[j.sets[canonicalID].ID] = []string{j.google.ID.String()}
	}
	resp := j.consent(j.agentID, included)
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
}

func (j *capabilityPolicyJourney) capabilityRef(group fixtures.CapabilityGroupResponseBody, canonicalID string) map[string]string {
	return map[string]string{"id": group.CapabilityID(canonicalID), "canonical_id": canonicalID}
}

func (j *capabilityPolicyJourney) consentURL() string {
	return j.enduser.BaseURL() + "/agents/" + j.agentID.String()
}

// gateway starts production ExtProc with the policy, in grant-context mode when enabled.
func (j *capabilityPolicyJourney) gateway(policy string, enabled bool) extprocv3.ExternalProcessorClient {
	policyPath, err := filepath.Abs(policy)
	Expect(err).NotTo(HaveOccurred())
	options := bootstrap.ExtProcOptions{DisableToolApprovals: true}
	if enabled {
		options.GrantContext = extprocconfig.GrantContextConfig{Enabled: true, RequestTimeout: 2 * time.Second, MaxStaleness: time.Minute}
	}
	env, err := bootstrap.NewExtProcEnvironmentWithOptions(j.enduser.BaseURL(), j.clientAssertion, policyPath, bootstrap.TestLogger(0), options)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(env.Close)
	client, conn := extprochelpers.ConnectToExtProc(env.Address)
	DeferCleanup(func() { _ = conn.Close() })
	return client
}

// callTool sends an MCP tools/call through ExtProc to the Google MCP resource.
func (j *capabilityPolicyJourney) callTool(client extprocv3.ExternalProcessorClient, tool string, headers map[string]string) (*extprocv3.ProcessingResponse, *extprocv3.ProcessingResponse) {
	builder := extprochelpers.NewRequestHeaders().
		WithHeader(":method", http.MethodPost).
		WithPath(fixtures.GoogleMCPResource).
		WithTokenExchangeMetadata(j.subjectToken, fixtures.GoogleMCPResource).
		WithHeader("Mcp-Session-Id", "capability-session").
		WithAgentgatewayProtocol("mcp").
		WithEndOfStream(false)
	for name, value := range headers {
		builder = builder.WithHeader(name, value)
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": map[string]any{}}})
	Expect(err).NotTo(HaveOccurred())
	return extprochelpers.SendHeadersAndBody(context.Background(), client, builder.BuildWithMetadata(), body)
}

// expectedCapabilities is the x-expected-granted-capabilities header of the capture policy.
func expectedCapabilities(refs ...map[string]string) map[string]string {
	raw, err := json.Marshal(refs)
	Expect(err).NotTo(HaveOccurred())
	if refs == nil {
		raw = []byte("null")
	}
	return map[string]string{"x-expected-granted-capabilities": string(raw)}
}

// expectPolicyDenied asserts that ExtProc answered the tool call itself, so it never reached
// the MCP target server. It records facts: every scenario that calls it carries an example.
func expectPolicyDenied(headersResp, bodyResp *extprocv3.ProcessingResponse) {
	Expect(bodyResp).NotTo(BeNil())
	Expect(bodyResp).NotTo(extprochelpers.BeForwardedRequestBody())
	status, body := immediateJSON(bodyResp)
	Expect(fact("policy_denied_status", status)).To(Equal(uint32(http.StatusForbidden)))
	Expect(fact("policy_denied_error", body["error"])).To(Equal("access_denied"))
}

// exchange performs the RFC 8693 exchange that a gateway would send for the Google resource.
func (j *capabilityPolicyJourney) exchange() (int, map[string]any) {
	form := url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {j.subjectToken},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion":      {j.clientAssertion},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"resource":              {fixtures.GoogleMCPResource},
	}
	resp, err := j.enduser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	Expect(json.NewDecoder(resp.Body).Decode(&body)).To(Succeed())
	return resp.StatusCode, body
}

// evaluate asks the broker PDP for the delegation permit of the Google resource.
func (j *capabilityPolicyJourney) evaluate() *helpers.AuthZENResponse {
	resp, err := helpers.DoAuthZENEvaluation(&http.Client{Timeout: 10 * time.Second}, j.enduser.BaseURL(), j.clientAssertion, "",
		helpers.AuthZENEvaluationBody(j.subjectToken, fixtures.GoogleMCPResource, nil))
	Expect(err).NotTo(HaveOccurred())
	return resp
}

var _ = Describe("Capability Policy journey", Label("grant-context"), func() {
	var j *capabilityPolicyJourney

	BeforeEach(func() {
		j = newCapabilityPolicyJourney()
	})

	Context("when the grant holds View events and Create and edit events (Journey 1)", func() {
		BeforeEach(func() {
			j.declare(j.entry("google-calendar", "mandatory",
				fixtures.Mandatory(fixtures.CapabilityGoogleCalendarView), fixtures.Optional(fixtures.CapabilityGoogleCalendarEdit)))
			j.grant("google-calendar")
		})

		// Spec: US3.1 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.1)
		It("passes granted capability references to policy and forwards a mapped tool", example("delegation-lookup.capabilities.policy-input"), example("gateway-policy-authorization.capabilities.mapped-tool"), func() {
			sample := j.gateway(sampleCapabilityPolicy, true)
			Expect(forwarded(j.callTool(sample, "calendar_create_event", nil))).To(BeTrue(), "the sample policy forwards a tool mapped to a held capability")

			By("capturing the policy input")
			capture := j.gateway("fixtures/policies/capability_input_capture.rego", true)
			Expect(forwarded(j.callTool(capture, "calendar_create_event", expectedCapabilities(
				j.capabilityRef(j.calendar, fixtures.CapabilityGoogleCalendarEdit),
				j.capabilityRef(j.calendar, fixtures.CapabilityGoogleCalendarView),
			)))).To(BeTrue(), "input.context.granted_capabilities holds one {id, canonical_id} reference per capability, sorted by canonical_id")
		})

		// Spec: US3.2 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.2)
		It("denies a tool mapped to a capability the grant does not hold before it reaches the MCP target", example("gateway-policy-authorization.capabilities.unheld-capability"), func() {
			sample := j.gateway(sampleCapabilityPolicy, true)
			headersResp, bodyResp := j.callTool(sample, "drive_share_file", nil)
			expectPolicyDenied(headersResp, bodyResp)
		})
	})

	Context("when two granted sets both include google-drive-view", func() {
		BeforeEach(func() {
			j.declare(j.entry("google-workspace-reader", "optional"), j.entry("google-drive-reader", "optional"))
			j.grant("google-workspace-reader", "google-drive-reader")
		})

		// Spec: US3.3 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.3)
		It("lists a capability included by two granted sets exactly once", example("delegation-lookup.capabilities.listed-once"), func() {
			expected := []map[string]string{
				j.capabilityRef(j.calendar, fixtures.CapabilityGoogleCalendarView),
				j.capabilityRef(j.drive, fixtures.CapabilityGoogleDriveView),
			}
			permit := permitContext(j.evaluate())
			raw, err := json.Marshal(expected)
			Expect(err).NotTo(HaveOccurred())
			var want any
			Expect(json.Unmarshal(raw, &want)).To(Succeed())
			Expect(fact("granted_capabilities", permit["granted_capabilities"])).To(Equal(want),
				"one entry per capability, sorted by canonical_id, without the granting set")
			Expect(fact("permission_sets", permit["permission_sets"])).To(HaveLen(2))

			capture := j.gateway("fixtures/policies/capability_input_capture.rego", true)
			Expect(forwarded(j.callTool(capture, "drive_read_file", expectedCapabilities(expected...)))).To(BeTrue())

			By("deciding with the sample policy")
			sample := j.gateway(sampleCapabilityPolicy, true)
			Expect(forwarded(j.callTool(sample, "drive_read_file", nil))).To(BeTrue())
			expectPolicyDenied(j.callTool(sample, "drive_share_file", nil))
		})
	})

	Context("when a granted capability leaves its set", func() {
		BeforeEach(func() {
			j.declare(j.entry("google-calendar", "mandatory"))
			j.grant("google-calendar")
			status, _ := j.exchange()
			Expect(status).To(Equal(http.StatusOK))
			body := fixtures.CalendarSetBody()
			body.Capabilities = []fixtures.CapabilityEntryBody{fixtures.Optional(fixtures.CapabilityGoogleCalendarView)}
			resp := j.adminRequest(http.MethodPut, "/api/permission-sets/"+j.sets["google-calendar"].ID, body)
			Expect(resp.Status).To(Equal(http.StatusOK), "only the grant references google-calendar-edit: %s", resp.Body)
		})

		// Spec: US3.4 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.4)
		It("fails closed with the consent error URI when a granted capability leaves its set", example("delegation-lookup.capabilities.left-set"), example("token-exchange.grant.capability-left-set"), func() {
			status, body := j.exchange()
			Expect(status).To(Equal(http.StatusForbidden))
			Expect(body["error"]).To(Equal("access_denied"))
			Expect(body["error_uri"]).To(Equal(j.consentURL()))
			Expect(body).NotTo(HaveKey("access_token"))

			By("denying the delegation permit with the missing permission set detail")
			permit := j.evaluate()
			Expect(fact("denial_status", permit.StatusCode)).To(Equal(http.StatusOK))
			Expect(fact("denial", permit.Body)).To(Equal(map[string]any{
				"decision": false,
				"context": map[string]any{
					"subject_category": "human",
					"reason_admin":     map[string]any{"code": "grant_permission_set_missing"},
					"reason_user":      map[string]any{"consent_url": j.consentURL()},
				},
			}))

			By("denying the tool call in ExtProc before policy")
			headersResp, bodyResp := j.callTool(j.gateway(sampleCapabilityPolicy, true), "calendar_list_events", nil)
			Expect(bodyResp).To(BeNil())
			expectGrantContextDeniedExample(headersResp, j.consentURL())
		})
	})

	Context("when a capability becomes mandatory after consent", func() {
		const redirectURI = "https://workspace-assistant.example.com/cb"
		var setID, viewEvents, postToChannel string

		// authorize starts Alice's authorization and returns the redirect it answers with. This
		// broker delegates user authentication upstream, so a satisfied consent check forwards the
		// request to the upstream issuer.
		authorize := func() *url.URL {
			path := "/oauth2/authorize?" + url.Values{
				"client_id":             {j.agentID.String()},
				"redirect_uri":          {redirectURI},
				"response_type":         {"code"},
				"state":                 {"s1"},
				"code_challenge":        {helpers.GenerateCodeChallenge(helpers.PKCEVerifier())},
				"code_challenge_method": {"S256"},
			}.Encode()
			resp, err := j.enduser.AuthenticatedGET(path, j.user.String())
			Expect(err).NotTo(HaveOccurred())
			defer func() { _ = resp.Body.Close() }()
			Expect(resp.StatusCode).To(Equal(http.StatusFound))
			location, err := helpers.ExtractRedirectURL(resp)
			Expect(err).NotTo(HaveOccurred())
			return location
		}

		BeforeEach(func() {
			googleID, slackID := j.google.ID.String(), j.slack.ID.String()
			team := j.createGroup(fixtures.CapabilityGroupBody{
				CanonicalID: "team-tools", Name: "Team tools", Description: "Calendar and chat",
				Capabilities: []fixtures.CapabilityBody{
					fixtures.NewCapabilityBody("team-view-events", "View events", "See your calendar events", true,
						googleID, fixtures.GoogleCalendarReadonlyScope),
					fixtures.NewCapabilityBody("team-post-to-channel", "Post to channel", "Post to a Slack channel", false,
						slackID, "chat:write"),
				},
			})
			viewEvents, postToChannel = team.CapabilityID("team-view-events"), team.CapabilityID("team-post-to-channel")
			setID = j.createSet(fixtures.PermissionSetBody{CanonicalID: "team-tools", Name: "Team tools", Description: "Calendar and chat",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Optional("team-view-events"), fixtures.Optional("team-post-to-channel")}}).ID
			j.agent = fixtures.WorkspaceAssistantBody(googleID, fixtures.AgentPermissionSetBody{PermissionSetID: setID, RequirementType: "mandatory"})
			j.agent.ServiceRequirements = append(j.agent.ServiceRequirements, fixtures.AgentServiceRequirementBody{
				ServiceID: slackID, RequirementType: "optional", RequiredScopes: []string{"chat:write"}})
			j.agent.RedirectURIs = []string{redirectURI}
			j.agentID = j.createAgent(j.agent)
			j.subjectToken = j.sign(map[string]any{"sub": j.user.String(), "azp": j.agentID.String()})
			j.seedSession(j.slack, "chat:write")

			resp := j.consent(j.agentID, map[string][]string{setID: {googleID}})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			Expect(grantedCapabilities(j.storedGrant(j.agentID), setID)).To(Equal([]id.CapabilityID{id.MustParseCapabilityID(viewEvents)}))
			Expect(authorize().String()).To(HavePrefix(j.upstream.URL()+"/oauth/authorize?"),
				"the grant satisfies the consent check, so the broker forwards the authorization upstream")
		})

		// Spec: US1.7 — specs/20261127-140720-capability-model/spec.md (User Story 1, Scenario US1.7)
		It("redirects the next authorization to consent, where Slack is required, and keeps token exchange working", example("consent-and-delegation.reconsent.capability-made-mandatory"), func() {
			googleID, slackID := j.google.ID.String(), j.slack.ID.String()
			resp := j.adminRequest(http.MethodPut, "/api/permission-sets/"+setID, fixtures.PermissionSetBody{
				CanonicalID: "team-tools", Name: "Team tools", Description: "Calendar and chat",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Optional("team-view-events"), fixtures.Mandatory("team-post-to-channel")}})
			Expect(resp.Status).To(Equal(http.StatusOK), "no agent entry marks team-post-to-channel optional (FR-021): %s", resp.Body)

			By("redirecting the authorization to the consent page instead of continuing it (FR-023)")
			location := authorize()
			Expect(location.String()).To(HavePrefix(j.enduser.BaseURL()))
			Expect(location.Path).To(Equal("/agents/" + j.agentID.String()))
			Expect(location.Query().Get("session_token")).NotTo(BeEmpty())

			By("showing Slack as required on the consent page")
			detail := capabilityDecode[consentAgentDetail](j.userRequest(http.MethodGet, "/api/consent/agents/"+j.agentID.String(), nil))
			Expect(detail.PermissionSets).To(HaveLen(1))
			required := map[string]string{}
			for _, scope := range detail.PermissionSets[0].PermissionSet.ServiceScopes {
				required[scope.ServiceID] = scope.RequirementType
			}
			Expect(required).To(HaveKeyWithValue(slackID, "mandatory"))

			By("exchanging with the capabilities the grant still holds")
			status, body := j.exchange()
			Expect(status).To(Equal(http.StatusOK), "%v", body)

			By("storing both capabilities once Alice approves Slack")
			resp = j.consent(j.agentID, map[string][]string{setID: {googleID, slackID}})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			Expect(grantedCapabilities(j.storedGrant(j.agentID), setID)).To(ConsistOf(
				id.MustParseCapabilityID(viewEvents), id.MustParseCapabilityID(postToChannel)))
		})
	})

	Context("when the agent entry is narrowed after consent", func() {
		BeforeEach(func() {
			j.declare(j.entry("google-calendar", "mandatory",
				fixtures.Mandatory(fixtures.CapabilityGoogleCalendarView), fixtures.Optional(fixtures.CapabilityGoogleCalendarEdit)))
			j.grant("google-calendar")
			status, _ := j.exchange()
			Expect(status).To(Equal(http.StatusOK))

			j.agent.PermissionSets[0].Capabilities = []fixtures.CapabilityEntryBody{fixtures.Mandatory(fixtures.CapabilityGoogleCalendarView)}
			resp := j.adminRequest(http.MethodPut, "/api/agents/"+j.agentID.String(), j.agent)
			Expect(resp.Status).To(Equal(http.StatusOK), "only the grant holds google-calendar-edit: %s", resp.Body)
		})

		// Spec: US3.4 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.4, agent entry variant)
		It("fails closed with the consent error URI when the agent no longer declares a granted capability", example("delegation-lookup.capabilities.agent-undeclared"), example("token-exchange.grant.capability-undeclared"), func() {
			status, body := j.exchange()
			Expect(status).To(Equal(http.StatusForbidden))
			Expect(body["error"]).To(Equal("access_denied"))
			Expect(body["error_uri"]).To(Equal(j.consentURL()))
			Expect(body).NotTo(HaveKey("access_token"))

			By("denying the delegation permit with the undeclared permission set detail")
			permit := j.evaluate()
			Expect(fact("denial_status", permit.StatusCode)).To(Equal(http.StatusOK))
			Expect(fact("denial", permit.Body)).To(Equal(map[string]any{
				"decision": false,
				"context": map[string]any{
					"subject_category": "human",
					"reason_admin":     map[string]any{"code": "grant_permission_set_undeclared"},
					"reason_user":      map[string]any{"consent_url": j.consentURL()},
				},
			}))

			By("denying the tool call in ExtProc before policy")
			headersResp, bodyResp := j.callTool(j.gateway(sampleCapabilityPolicy, true), "calendar_list_events", nil)
			Expect(bodyResp).To(BeNil())
			expectGrantContextDeniedExample(headersResp, j.consentURL())
		})
	})

	Context("when a deployed policy reads only granted_permission_sets", func() {
		var calendarSet, readerSet string

		BeforeEach(func() {
			j.declare(j.entry("google-calendar", "optional"), j.entry("google-drive-reader", "optional"))
			j.grant("google-calendar")
			calendarSet, readerSet = j.sets["google-calendar"].ID, j.sets["google-drive-reader"].ID
		})

		// Spec: US3.5 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.5)
		It("keeps decisions of a policy that reads only granted_permission_sets", example("token-exchange.exchange.permission-sets-policy"), example("gateway-policy-authorization.capabilities.permission-sets-policy"), func() {
			googleID := j.google.ID.String()
			status, exchange := j.exchange()
			Expect(status).To(Equal(http.StatusOK))
			Expect(exchange["granted_permission_sets"]).To(Equal(map[string]any{calendarSet: []any{googleID}}),
				"the granted set maps to the services of its granted capabilities, as before the upgrade")

			for _, mode := range []struct {
				name    string
				enabled bool
			}{{"grant-context mode", true}, {"disabled mode", false}} {
				By("deciding in " + mode.name)
				legacy := j.gateway("fixtures/policies/granted_permission_sets_only.rego", mode.enabled)
				Expect(forwarded(j.callTool(legacy, "calendar_list_events", map[string]string{
					"x-required-permission-set": calendarSet, "x-required-service": googleID,
				}))).To(BeTrue(), "%s: the granted set includes Google", mode.name)
				expectPolicyDenied(j.callTool(legacy, "drive_read_file", map[string]string{
					"x-required-permission-set": readerSet, "x-required-service": googleID,
				}))
			}
		})
	})

	Context("when grant-context mode is disabled", func() {
		BeforeEach(func() {
			j.declare(j.entry("google-calendar", "mandatory"))
			j.grant("google-calendar")
		})

		// Spec: US3.6 — specs/20261127-140720-capability-model/spec.md (User Story 3, Scenario US3.6)
		It("omits granted_capabilities when grant-context mode is disabled", example("token-exchange.exchange.no-capability-member"), example("gateway-policy-authorization.capabilities.resolver-off"), func() {
			capture := j.gateway("fixtures/policies/capability_input_capture.rego", false)
			Expect(forwarded(j.callTool(capture, "calendar_create_event", expectedCapabilities()))).To(BeTrue(),
				"the policy input has no granted_capabilities member")

			By("denying every capability-mapped tool with the sample policy")
			sample := j.gateway(sampleCapabilityPolicy, false)
			for _, tool := range []string{"calendar_list_events", "calendar_create_event", "drive_read_file", "drive_share_file"} {
				expectPolicyDenied(j.callTool(sample, tool, nil))
			}

			By("returning the unchanged token-exchange response")
			status, body := j.exchange()
			Expect(status).To(Equal(http.StatusOK))
			keys := make([]string, 0, len(body))
			for key := range body {
				keys = append(keys, key)
			}
			Expect(keys).To(ContainElements("access_token", "issued_token_type", "token_type", "granted_permission_sets", "principal", "agent_id"))
			Expect(keys).To(HaveEach(BeElementOf("access_token", "issued_token_type", "token_type", "expires_in", "refresh_token", "scope",
				"granted_permission_sets", "principal", "agent_id", "subject_category")), "the response gains no capability member")
		})
	})
})
