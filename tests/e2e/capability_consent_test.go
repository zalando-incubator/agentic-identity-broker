package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

// consentAgentDetail is the part of today's consent agent detail that the capability scenarios read.
type consentAgentDetail struct {
	PermissionSets []struct {
		PermissionSet struct {
			ID            string `json:"id"`
			ServiceScopes []struct {
				ServiceID       string `json:"service_id"`
				RequirementType string `json:"requirement_type"`
			} `json:"service_scopes"`
		} `json:"permission_set"`
		RequirementType string `json:"requirement_type"`
	} `json:"permission_sets"`
}

// grantedCapabilities returns the capability IDs a stored grant holds for a set.
func grantedCapabilities(grant *storage.UserGrant, setID string) []id.CapabilityID {
	for _, entry := range grant.GrantedPermissionSets {
		if entry.PermissionSetID.String() == setID {
			return entry.GrantedCapabilityIDs
		}
	}
	return nil
}

var _ = Describe("Capability Consent", func() {
	var env *capabilityEnv

	BeforeEach(func() {
		env = newCapabilityEnv()
	})

	Context("when a mandatory and an optional capability of the agent entry both need Google", func() {
		var (
			calendar fixtures.CapabilityGroupResponseBody
			setID    string
			agentID  id.AgentID
		)

		BeforeEach(func() {
			googleID := env.google.ID.String()
			calendar = env.createGroup(fixtures.CalendarGroupBody(googleID))
			setID = env.createSet(fixtures.CalendarSetBody()).ID
			agentID = env.createAgent(fixtures.WorkspaceAssistantBody(googleID, fixtures.AgentPermissionSetBody{
				PermissionSetID: setID, RequirementType: "mandatory",
				Capabilities: []fixtures.CapabilityEntryBody{
					fixtures.Mandatory(fixtures.CapabilityGoogleCalendarView), fixtures.Optional(fixtures.CapabilityGoogleCalendarEdit)},
			}))
			env.seedSession(env.google, fixtures.GoogleScopes...)
		})

		// Spec: US2.4 — specs/20261127-140720-capability-model/spec.md (User Story 2, Scenario US2.4)
		It("shows a service as required when a mandatory capability needs it and grants its optional capabilities with it", example("consent-and-delegation.capabilities.required-provider"), func() {
			googleID := env.google.ID.String()
			resp := env.userRequest(http.MethodGet, "/api/consent/agents/"+agentID.String(), nil)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			Expect(resp.Body).NotTo(ContainSubstring("capabilit"), "the end-user API exposes no capabilities (FR-013)")
			detail := capabilityDecode[consentAgentDetail](resp)
			Expect(detail.PermissionSets).To(HaveLen(1))
			Expect(detail.PermissionSets[0].RequirementType).To(Equal("mandatory"))
			Expect(detail.PermissionSets[0].PermissionSet.ID).To(Equal(setID))
			Expect(detail.PermissionSets[0].PermissionSet.ServiceScopes).To(HaveLen(1))
			Expect(detail.PermissionSets[0].PermissionSet.ServiceScopes[0].ServiceID).To(Equal(googleID))
			Expect(detail.PermissionSets[0].PermissionSet.ServiceScopes[0].RequirementType).To(Equal("mandatory"),
				"View events is mandatory for the agent and needs Google")

			By("approving today's grant request with Google included")
			grantResp := env.consent(agentID, map[string][]string{setID: {googleID}})
			Expect(grantResp.Status).To(Equal(http.StatusCreated), string(grantResp.Body))
			Expect(capabilityDecode[struct {
				GrantedPermissionSets map[string][]string `json:"granted_permission_sets"`
			}](grantResp).GrantedPermissionSets).To(Equal(map[string][]string{setID: {googleID}}))
			grant := env.storedGrant(agentID)
			Expect(grant).NotTo(BeNil())
			Expect(grantedCapabilities(grant, setID)).To(ConsistOf(
				id.MustParseCapabilityID(calendar.CapabilityID(fixtures.CapabilityGoogleCalendarView)),
				id.MustParseCapabilityID(calendar.CapabilityID(fixtures.CapabilityGoogleCalendarEdit)),
			), "Create and edit events rides along with the required service")
		})
	})

	Context("when an optional set's only capability needs Google and Slack", func() {
		var (
			postToChannel string
			setID         string
			agentID       id.AgentID
		)

		BeforeEach(func() {
			googleID, slackID := env.google.ID.String(), env.slack.ID.String()
			chat := env.createGroup(fixtures.CapabilityGroupBody{
				CanonicalID: "team-chat", Name: "Team chat", Description: "Share your calendar in channels",
				Capabilities: []fixtures.CapabilityBody{{
					CanonicalID: "post-to-channel", Name: "Post to channel", Description: "Post upcoming events to a channel",
					ReadOnly: new(bool),
					ServiceScopes: []fixtures.CapabilityServiceScopeBody{
						{ServiceID: googleID, Scopes: []string{fixtures.GoogleCalendarReadonlyScope}},
						{ServiceID: slackID, Scopes: []string{"chat:write"}},
					},
				}},
			})
			postToChannel = chat.CapabilityID("post-to-channel")
			setID = env.createSet(fixtures.PermissionSetBody{CanonicalID: "team-chat", Name: "Team chat", Description: "Post to channels",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Optional("post-to-channel")}}).ID
			body := fixtures.WorkspaceAssistantBody(googleID, fixtures.AgentPermissionSetBody{PermissionSetID: setID, RequirementType: "optional"})
			body.ServiceRequirements = append(body.ServiceRequirements, fixtures.AgentServiceRequirementBody{
				ServiceID: slackID, RequirementType: "optional", RequiredScopes: []string{"chat:write"}})
			agentID = env.createAgent(body)
			env.seedSession(env.google, fixtures.GoogleScopes...)
			env.seedSession(env.slack, "chat:write")
		})

		// Spec: US2.5 — specs/20261127-140720-capability-model/spec.md (User Story 2, Scenario US2.5)
		It("rejects an included service that yields no capability and grants a two-service capability when both services are included", example("consent-and-delegation.capabilities.provider-without-capability"), func() {
			googleID, slackID := env.google.ID.String(), env.slack.ID.String()
			resp := env.consent(agentID, map[string][]string{setID: {slackID}})
			Expect(resp.Status).To(Equal(http.StatusBadRequest), string(resp.Body))
			Expect(env.storedGrant(agentID)).To(BeNil(), "no grant is stored")

			By("including both services")
			resp = env.consent(agentID, map[string][]string{setID: {googleID, slackID}})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			grant := env.storedGrant(agentID)
			Expect(grant).NotTo(BeNil())
			Expect(grantedCapabilities(grant, setID)).To(Equal([]id.CapabilityID{id.MustParseCapabilityID(postToChannel)}))
		})
	})
})
