package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Consent granularity per agent", Label("capability-selection", "grant-context"), func() {
	Context("when Alice approves Docs Helper on the per-service screen (Journey 5)", func() {
		var j *workspaceJourney

		BeforeEach(func() {
			j = newWorkspaceJourney()
			j.agent = fixtures.AgentBody{
				ClientID: "docs-helper-" + id.NewAgentID().String()[:8], DisplayName: "Docs Helper", Description: "Finds your documents",
				PermissionSets: []fixtures.AgentPermissionSetBody{{PermissionSetID: j.workspace.ID, RequirementType: "optional"}},
			}
			resp := j.adminRequest(http.MethodPost, "/api/agents", j.agent)
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			created := capabilityDecode[struct {
				ID                 string `json:"id"`
				ConsentGranularity string `json:"consent_granularity"`
			}](resp)
			Expect(created.ConsentGranularity).To(Equal("services"), "an agent without capability lists derives services")
			j.agentID = id.MustParseAgentID(created.ID)
			j.subjectToken = j.sign(map[string]any{"sub": j.user.String(), "azp": j.agentID.String()})
		})

		// Scenario US6.4 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 6)
		It("stores a per-service approval of every service as explicit IDs that do not widen", func() {
			resp := j.consent(j.agentID, map[string][]string{j.workspace.ID: {j.google.ID.String()}})
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			stored := j.storedGrant(j.agentID)
			Expect(stored.GrantedPermissionSets).To(HaveLen(1))
			Expect(stored.GrantedPermissionSets[0].HasIntent()).To(BeFalse(), "the per-service screen never stores an intent (FR-015)")
			Expect(stored.GrantedPermissionSets[0].GrantedCapabilityIDs).To(HaveLen(len(fixtures.WorkspaceCanonicalIDs)))

			By("adding Manage spaces to the set the agent entry does not narrow")
			chat := j.groups["google-chat"].AsRequest()
			chat.Capabilities = append(chat.Capabilities, fixtures.ManageSpacesCapabilityBody(j.google.ID.String()))
			resp = j.adminRequest(http.MethodPut, "/api/capability-groups/"+j.groups["google-chat"].ID, chat)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			set := fixtures.GoogleWorkspaceSetBody()
			set.Capabilities = append(set.Capabilities, fixtures.Optional(fixtures.CapabilityGoogleChatSpaces))
			resp = j.adminRequest(http.MethodPut, "/api/permission-sets/"+j.workspace.ID, set)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))

			Expect(j.permitScopes(fixtures.GoogleMCPResource)).NotTo(ContainElement(fixtures.GoogleChatSpacesScope), "the added capability is not requested")
			Expect(j.grantedCanonicalIDs(fixtures.GoogleMCPResource)).NotTo(ContainElement(fixtures.CapabilityGoogleChatSpaces), "nor in the policy input")
			Expect(j.storedGrant(j.agentID).GrantedPermissionSets).To(Equal(stored.GrantedPermissionSets))
		})
	})
})
