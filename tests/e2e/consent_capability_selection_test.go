package e2e_test

import (
	"context"
	"net/http"
	"sort"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// workspaceJourney is the Workspace Assistant cast of
// specs/20261127-103502-consent-capability-narrowing/spec.md: eight Google capabilities in the
// Calendar, Drive and Chat groups, the Google Workspace set, an agent entry that lists all eight
// with View events mandatory, and Alice's usable Google session covering every Google scope.
type workspaceJourney struct {
	*capabilityPolicyJourney
	groups    map[string]fixtures.CapabilityGroupResponseBody
	workspace fixtures.PermissionSetResponseBody
}

func newWorkspaceJourney() *workspaceJourney {
	return newWorkspaceJourneyWith(newCapabilityEnv())
}

func newWorkspaceJourneyWith(env *capabilityEnv, configure ...func(*fixtures.AgentBody)) *workspaceJourney {
	j := &workspaceJourney{
		capabilityPolicyJourney: &capabilityPolicyJourney{capabilityEnv: env, sets: map[string]fixtures.PermissionSetResponseBody{}},
		groups:                  map[string]fixtures.CapabilityGroupResponseBody{},
	}
	j.addServiceScopes(j.google, fixtures.WorkspaceGoogleScopes...)
	googleID := j.google.ID.String()
	for _, body := range []fixtures.CapabilityGroupBody{
		fixtures.WorkspaceCalendarGroupBody(googleID), fixtures.WorkspaceDriveGroupBody(googleID), fixtures.WorkspaceChatGroupBody(googleID),
	} {
		j.groups[body.CanonicalID] = j.createGroup(body)
	}
	j.workspace = j.createSet(fixtures.GoogleWorkspaceSetBody())
	j.sets["google-workspace"] = j.workspace
	j.seedSession(j.google, fixtures.WorkspaceGoogleScopes...)
	j.clientAssertion = j.sign(map[string]any{"sub": "capability-gateway"})
	j.agent = fixtures.AgentBody{
		ClientID:       "workspace-assistant-" + id.NewAgentID().String()[:8],
		DisplayName:    "Workspace Assistant",
		Description:    "Plans your week across calendar, files and chat",
		PermissionSets: []fixtures.AgentPermissionSetBody{fixtures.WorkspaceAssistantEntry(j.workspace.ID)},
		ServiceRequirements: []fixtures.AgentServiceRequirementBody{
			{ServiceID: googleID, RequirementType: "optional", RequiredScopes: fixtures.WorkspaceGoogleScopes},
		},
	}
	for _, apply := range configure {
		apply(&j.agent)
	}
	j.agentID = j.createAgent(j.agent)
	j.subjectToken = j.sign(map[string]any{"sub": j.user.String(), "azp": j.agentID.String()})
	return j
}

// addServiceScopes registers additional scopes on a stored service.
func (e *capabilityEnv) addServiceScopes(service *model.ThirdpartyOAuth2ProviderEntity, scopes ...string) {
	stored, err := e.store.Services().Get(context.Background(), service.ID)
	Expect(err).NotTo(HaveOccurred())
	for _, scope := range scopes {
		known := false
		for _, existing := range stored.Scopes {
			known = known || existing.ScopeValue == scope
		}
		if !known {
			stored.Scopes = append(stored.Scopes, model.OAuthScope{ScopeValue: scope, Description: scope})
		}
	}
	stored.UpdatedAt = time.Now()
	Expect(e.store.Services().Update(context.Background(), stored, nil)).To(Succeed())
}

// capabilityIDs returns the UUIDs of the named capabilities.
func (j *workspaceJourney) capabilityIDs(canonicalIDs ...string) []string {
	ids := make([]string, 0, len(canonicalIDs))
	for _, canonicalID := range canonicalIDs {
		for _, group := range j.groups {
			if capabilityID := group.CapabilityID(canonicalID); capabilityID != "" {
				ids = append(ids, capabilityID)
			}
		}
	}
	Expect(ids).To(HaveLen(len(canonicalIDs)), "every named capability exists")
	return ids
}

// selectCapabilities approves the Google Workspace set with the selection object.
func (j *workspaceJourney) selectCapabilities(selection map[string]any) capabilityResponse {
	return j.userRequest(http.MethodPost, "/api/consent/agents/"+j.agentID.String()+"/grants",
		map[string]any{"granted_permission_sets": map[string]any{j.workspace.ID: selection}})
}

// customGrant approves the US2.2 selection: the read-only preset plus Create and edit events.
func (j *workspaceJourney) customGrant() {
	resp := j.selectCapabilities(map[string]any{"granted_capability_ids": j.capabilityIDs(
		fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead)})
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
}

// grantSelections returns capability_selections of Alice's grant through the end-user API.
func (j *workspaceJourney) grantSelections() map[string]struct {
	Intent                string   `json:"intent"`
	ResolvedCapabilityIDs []string `json:"resolved_capability_ids"`
} {
	resp := j.userRequest(http.MethodGet, "/api/consent/agents/"+j.agentID.String()+"/grants", nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	grant := capabilityDecode[struct {
		CapabilitySelections map[string]struct {
			Intent                string   `json:"intent"`
			ResolvedCapabilityIDs []string `json:"resolved_capability_ids"`
		} `json:"capability_selections"`
	}](resp)
	return grant.CapabilitySelections
}

// permitScopes returns the effective scopes the permit for resource reports.
func (j *workspaceJourney) permitScopes(resource string) []string {
	resp, err := helpers.DoAuthZENEvaluation(&http.Client{Timeout: 10 * time.Second}, j.enduser.BaseURL(), j.clientAssertion, "",
		helpers.AuthZENEvaluationBody(j.subjectToken, resource, nil))
	Expect(err).NotTo(HaveOccurred())
	raw := permitContext(resp)["resource"].(map[string]any)["scopes"].([]any)
	scopes := make([]string, len(raw))
	for i, scope := range raw {
		scopes[i] = scope.(string)
	}
	sort.Strings(scopes)
	return scopes
}

var _ = Describe("Capability selection on the consent screen", Label("capability-selection"), func() {
	var j *workspaceJourney

	BeforeEach(func() {
		j = newWorkspaceJourney()
	})

	Context("when Workspace Assistant declares no service requirements", func() {
		BeforeEach(func() {
			j = newWorkspaceJourneyWith(newCapabilityEnv(), func(agent *fixtures.AgentBody) { agent.ServiceRequirements = nil })
		})

		// Scenario US1.7 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("lists Google, which the offered capabilities need, with its connection status so the screen can offer its login", func() {
			resp := j.userRequest(http.MethodGet, "/api/consent/agents/"+j.agentID.String(), nil)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			detail := capabilityDecode[struct {
				Services []struct {
					ServiceID        string `json:"serviceId"`
					ServiceName      string `json:"serviceName"`
					RequirementType  string `json:"requirementType"`
					ConnectionStatus string `json:"connectionStatus"`
					RequiredScopes   []struct {
						Name string `json:"name"`
					} `json:"requiredScopes"`
				} `json:"services"`
				PermissionSets []struct {
					ReadOnlyPreset     []string `json:"read_only_preset"`
					RequiredServiceIDs []string `json:"required_service_ids"`
				} `json:"permission_sets"`
			}](resp)
			Expect(detail.Services).To(HaveLen(1))
			google := detail.Services[0]
			Expect(google.ServiceID).To(Equal(j.google.ID.String()))
			Expect(google.ServiceName).To(Equal("Google"))
			Expect(google.RequirementType).To(Equal("mandatory"), "View events is mandatory in a mandatory set")
			Expect(google.ConnectionStatus).To(Equal("connected"))
			scopes := make([]string, len(google.RequiredScopes))
			for i, scope := range google.RequiredScopes {
				scopes[i] = scope.Name
			}
			Expect(scopes).To(ConsistOf(
				fixtures.GoogleCalendarReadonlyScope, fixtures.GoogleCalendarEventsScope, fixtures.GoogleDriveReadonlyScope, fixtures.GoogleDriveFileScope,
				fixtures.GoogleDriveScope, fixtures.GoogleChatReadonlyScope, fixtures.GoogleChatCreateScope,
			), "the scopes the offered capabilities need, without chat.spaces, which no offered capability uses")

			By("sending the set's Read-only preset and no required service, so Read-only mode can approve")
			Expect(detail.PermissionSets).To(HaveLen(1))
			Expect(detail.PermissionSets[0].ReadOnlyPreset).To(Equal(j.capabilityIDs(
				fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead)))
			Expect(detail.PermissionSets[0].RequiredServiceIDs).To(BeEmpty(),
				"the agent declares no service requirement, so no selection must keep a Google capability")
		})
	})

	Context("when Alice already holds the custom Workspace Assistant grant", func() {
		BeforeEach(func() {
			j.customGrant()
		})

		// Scenario US2.4 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
		It("rejects a selection that adds an unoffered or repeats a capability with 400, one that omits a mandatory capability with 409, and keeps the grant", func() {
			before := j.storedGrant(j.agentID)
			Expect(before).NotTo(BeNil())
			view, edit := j.capabilityIDs(fixtures.CapabilityGoogleCalendarView)[0], j.capabilityIDs(fixtures.CapabilityGoogleCalendarEdit)[0]
			unoffered := id.NewCapabilityID().String()

			for name, case_ := range map[string]struct {
				ids    []string
				status int
				error  string
				names  string
			}{
				"omits a mandatory capability": {ids: []string{edit}, status: http.StatusConflict, error: "capability selection conflict",
					names: "mandatory capability " + view + " is not selected"},
				"adds an unoffered capability": {ids: []string{view, unoffered}, status: http.StatusBadRequest, error: "invalid capability selection",
					names: "capability " + unoffered + " is not offered"},
				"repeats a capability": {ids: []string{view, view}, status: http.StatusBadRequest, error: "invalid capability selection",
					names: "capability " + view + " is selected more than once"},
			} {
				By(name)
				resp := j.selectCapabilities(map[string]any{"granted_capability_ids": case_.ids})
				Expect(resp.Status).To(Equal(case_.status), string(resp.Body))
				body := capabilityDecode[map[string]string](resp)
				Expect(body["error"]).To(Equal(case_.error))
				Expect(body["message"]).To(Equal("permission set " + j.workspace.ID + ": " + case_.names))
			}

			after := j.storedGrant(j.agentID)
			Expect(after.GrantedPermissionSets).To(Equal(before.GrantedPermissionSets), "a rejected selection never changes the grant")
			Expect(after.UpdatedAt).To(Equal(before.UpdatedAt))
		})

		// Scenario US3.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 3)
		It("narrows the permit to the Calendar write scope with only the Drive and Chat read scopes, capped by the ceiling, and returns the session's token unchanged", func() {
			status, body := j.exchange()
			Expect(status).To(Equal(http.StatusOK), "%v", body)
			Expect(body["access_token"]).To(Equal("token-"+j.google.ID.String()), "the exchange returns the user's provider access token as stored")
			Expect(scopeSet(body["scope"])).To(ConsistOf(fixtures.WorkspaceGoogleScopes),
				"the provider token is not downscoped: its scope is the session's, every Workspace scope (048-authzen-delegation-pip § 10)")

			By("narrowing the delegation permit to the selected capabilities' scopes")
			Expect(j.permitScopes(fixtures.GoogleMCPResource)).To(Equal([]string{
				fixtures.GoogleCalendarEventsScope, fixtures.GoogleCalendarReadonlyScope, fixtures.GoogleChatReadonlyScope, fixtures.GoogleDriveReadonlyScope,
			}))

			By("capping the request by a narrower service-requirement ceiling")
			j.agent.ServiceRequirements[0].RequiredScopes = []string{fixtures.GoogleCalendarReadonlyScope, fixtures.GoogleDriveReadonlyScope, fixtures.GoogleDriveScope}
			resp := j.adminRequest(http.MethodPut, "/api/agents/"+j.agentID.String(), j.agent)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			Expect(j.permitScopes(fixtures.GoogleMCPResource)).To(Equal([]string{fixtures.GoogleCalendarReadonlyScope, fixtures.GoogleDriveReadonlyScope}),
				"the withheld Share files capability never adds drive, even under a ceiling that allows it")
		})
	})

	Context("when Workspace Assistant makes Create and edit events mandatory", func() {
		var readOnlyPreset []string

		BeforeEach(func() {
			j = newWorkspaceJourneyWith(newCapabilityEnv(), func(agent *fixtures.AgentBody) {
				for i, entry := range agent.PermissionSets[0].Capabilities {
					if entry.CapabilityID == fixtures.CapabilityGoogleCalendarEdit {
						agent.PermissionSets[0].Capabilities[i] = fixtures.Mandatory(fixtures.CapabilityGoogleCalendarEdit)
					}
				}
			})
			readOnlyPreset = j.capabilityIDs(fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit,
				fixtures.CapabilityGoogleDriveView, fixtures.CapabilityGoogleChatRead)
			resp := j.selectCapabilities(map[string]any{"granted_capability_ids": readOnlyPreset})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
		})

		// Scenario US1.8 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("rejects Read-only intent with 409 and keeps the explicit grant", func() {
			resp := j.selectCapabilities(map[string]any{"intent": "read_only"})
			Expect(resp.Status).To(Equal(http.StatusConflict), string(resp.Body))
			body := capabilityDecode[map[string]string](resp)
			Expect(body["error"]).To(Equal("read-only intent conflict"))
			Expect(body["message"]).To(ContainSubstring(j.capabilityIDs(fixtures.CapabilityGoogleCalendarEdit)[0]))

			selection := j.grantSelections()[j.workspace.ID]
			Expect(selection.Intent).To(BeEmpty(), "the stored grant keeps no intent")
			Expect(selection.ResolvedCapabilityIDs).To(ConsistOf(readOnlyPreset))
		})
	})

	Context("when Notifications offers only Post updates, which is mandatory and writes", func() {
		var notifications fixtures.PermissionSetResponseBody
		var channels fixtures.CapabilityGroupResponseBody
		var agentID string

		BeforeEach(func() {
			slackID := j.slack.ID.String()
			channels = j.createGroup(fixtures.CapabilityGroupBody{CanonicalID: "channel-updates", Name: "Channels", Description: "Slack channels", Capabilities: []fixtures.CapabilityBody{
				fixtures.NewCapabilityBody(fixtures.CapabilitySlackChannelsPost, "Post updates", "Post updates to channels", false, slackID, fixtures.SlackChatWriteScope),
				fixtures.NewCapabilityBody("slack-messages-delete", "Delete messages", "Delete channel messages", false, slackID, fixtures.SlackChatWriteScope),
			}})
			notifications = j.createSet(fixtures.PermissionSetBody{CanonicalID: "notifications", Name: "Notifications", Description: "Channel updates",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Mandatory(fixtures.CapabilitySlackChannelsPost)}})
			agentID = j.createAgent(fixtures.AgentBody{
				ClientID: "notifier-" + id.NewAgentID().String()[:8], ConsentGranularity: "capabilities", DisplayName: "Notifier", Description: "Posts updates",
				PermissionSets: []fixtures.AgentPermissionSetBody{{PermissionSetID: notifications.ID, RequirementType: "mandatory"}},
				ServiceRequirements: []fixtures.AgentServiceRequirementBody{
					{ServiceID: slackID, RequirementType: "mandatory", RequiredScopes: []string{fixtures.SlackChatWriteScope}},
				},
			}).String()
			j.seedSession(j.slack, fixtures.SlackChatWriteScope)
		})

		// Scenario US1.10 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
		It("stores the Read-only approval as a fixed list that a write capability added later does not widen", func() {
			post := channels.CapabilityID(fixtures.CapabilitySlackChannelsPost)
			resp := j.userRequest(http.MethodPost, "/api/consent/agents/"+agentID+"/grants",
				map[string]any{"granted_permission_sets": map[string]any{notifications.ID: map[string]any{"granted_capability_ids": []string{post}}}})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))

			resp = j.adminRequest(http.MethodPut, "/api/permission-sets/"+notifications.ID, fixtures.PermissionSetBody{
				CanonicalID: "notifications", Name: "Notifications", Description: "Channel updates",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Mandatory(fixtures.CapabilitySlackChannelsPost), fixtures.Optional("slack-messages-delete")},
			})
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))

			resp = j.userRequest(http.MethodGet, "/api/consent/agents/"+agentID+"/grants", nil)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			selection := capabilityDecode[struct {
				CapabilitySelections map[string]struct {
					Intent                string   `json:"intent"`
					ResolvedCapabilityIDs []string `json:"resolved_capability_ids"`
				} `json:"capability_selections"`
			}](resp).CapabilitySelections[notifications.ID]
			Expect(selection.Intent).To(BeEmpty(), "Read-only equals Full here, so the approval is stored without an intent")
			Expect(selection.ResolvedCapabilityIDs).To(Equal([]string{post}), "Delete messages is never granted without consent")
		})
	})

	Context("when the operator requires Slack, which only the optional Notifications set uses", func() {
		var notifications fixtures.PermissionSetResponseBody
		var agent fixtures.AgentBody

		BeforeEach(func() {
			slackID := j.slack.ID.String()
			j.createGroup(fixtures.CapabilityGroupBody{CanonicalID: "channel-updates", Name: "Channels", Description: "Slack channels", Capabilities: []fixtures.CapabilityBody{
				fixtures.NewCapabilityBody(fixtures.CapabilitySlackChannelsPost, "Post updates", "Post updates to channels", false, slackID, fixtures.SlackChatWriteScope),
			}})
			notifications = j.createSet(fixtures.PermissionSetBody{CanonicalID: "notifications", Name: "Notifications", Description: "Channel updates",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Optional(fixtures.CapabilitySlackChannelsPost)}})
			agent = fixtures.AgentBody{
				ClientID: "notifier-" + id.NewAgentID().String()[:8], ConsentGranularity: "capabilities", DisplayName: "Notifier", Description: "Posts updates",
				PermissionSets: []fixtures.AgentPermissionSetBody{{PermissionSetID: notifications.ID, RequirementType: "optional"}},
				ServiceRequirements: []fixtures.AgentServiceRequirementBody{
					{ServiceID: slackID, RequirementType: "mandatory", RequiredScopes: []string{fixtures.SlackChatWriteScope}},
				},
			}
		})

		// Scenario US6.6 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("rejects the agent, because consent could switch the set off and leave the required Slack login off the page, and accepts it with the set mandatory", func() {
			resp := j.adminRequest(http.MethodPost, "/api/agents", agent)
			Expect(resp.Status).To(Equal(http.StatusBadRequest), string(resp.Body))
			Expect(string(resp.Body)).To(ContainSubstring("a mandatory service requirement needs a mandatory permission set"))

			agent.PermissionSets[0].RequirementType = "mandatory"
			j.createAgent(agent)
		})
	})
})
