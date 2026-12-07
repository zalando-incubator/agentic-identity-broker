package e2e_test

import (
	"context"
	"io"
	"net/http"
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const workspaceRedirectURI = "https://workspace-assistant.example.com/cb"

// asLocalClient makes Workspace Assistant a local OAuth2 client of the broker, without an
// upstream client ID, with its redirect URI.
func asLocalClient(agent *fixtures.AgentBody) {
	agent.ClientID = ""
	agent.RedirectURIs = []string{workspaceRedirectURI}
}

func (j *workspaceJourney) replaceAgent() {
	GinkgoHelper()
	resp := j.adminRequest(http.MethodPut, "/api/agents/"+j.agentID.String(), j.agent)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
}

// setCapabilityRequirement changes a capability's requirement type in the agent's entry.
func (j *workspaceJourney) setCapabilityRequirement(canonicalID, requirement string) {
	GinkgoHelper()
	for i, entry := range j.agent.PermissionSets[0].Capabilities {
		if entry.CapabilityID == canonicalID {
			j.agent.PermissionSets[0].Capabilities[i].RequirementType = requirement
		}
	}
	j.replaceAgent()
}

// authorize starts Workspace Assistant's authorization code flow as Alice and returns where the
// broker sends her, with the PKCE verifier.
func (j *workspaceJourney) authorize() (*url.URL, string) {
	GinkgoHelper()
	verifier := helpers.PKCEVerifier()
	resp, err := j.enduser.AuthenticatedGET("/oauth2/authorize?"+url.Values{
		"client_id":             {j.agentID.String()},
		"redirect_uri":          {workspaceRedirectURI},
		"response_type":         {"code"},
		"state":                 {"capability-authorize"},
		"code_challenge":        {helpers.GenerateCodeChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}.Encode(), j.user.String())
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(resp.StatusCode).To(Equal(http.StatusFound), string(body))
	location, err := helpers.ExtractRedirectURL(resp)
	Expect(err).NotTo(HaveOccurred())
	return location, verifier
}

// expectCode asserts the broker issued an authorization code without consent and that the code
// redeems for a token.
func (j *workspaceJourney) expectCode(location *url.URL, verifier string) {
	GinkgoHelper()
	Expect(location.String()).To(HavePrefix(workspaceRedirectURI), "the grant authorizes the agent without consent")
	code := location.Query().Get("code")
	Expect(code).NotTo(BeEmpty())
	resp := exchangeAuthorizationCode(j.enduser, j.agentID.String(), code, workspaceRedirectURI, verifier)
	defer func() { _ = resp.Body.Close() }()
	Expect(resp.StatusCode).To(Equal(http.StatusOK))
}

// expectConsent asserts the broker sent Alice back to the agent's consent page.
func (j *workspaceJourney) expectConsent(location *url.URL) {
	GinkgoHelper()
	Expect(location.String()).NotTo(HavePrefix(workspaceRedirectURI))
	Expect(location.Path).To(HaveSuffix("/agents/" + j.agentID.String()))
	Expect(location.Query().Get("session_token")).NotTo(BeEmpty())
}

var _ = Describe("OAuth2 authorization with capability grants", Label("capability-selection"), func() {
	var j *workspaceJourney

	BeforeEach(func() {
		j = newWorkspaceJourneyWith(newHybridCapabilityEnv(), asLocalClient)
	})

	// Scenario US5.1 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
	It("issues a code for a Full intent grant and keeps doing so after the grant widens", func() {
		resp := j.selectCapabilities(map[string]any{"intent": "full"})
		Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
		j.expectCode(j.authorize())

		By("widening the agent's entry with Manage spaces")
		chat := j.groups["google-chat"].AsRequest()
		chat.Capabilities = append(chat.Capabilities, fixtures.ManageSpacesCapabilityBody(j.google.ID.String()))
		resp = j.adminRequest(http.MethodPut, "/api/capability-groups/"+j.groups["google-chat"].ID, chat)
		Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
		set := fixtures.GoogleWorkspaceSetBody()
		set.Capabilities = append(set.Capabilities, fixtures.Optional(fixtures.CapabilityGoogleChatSpaces))
		resp = j.adminRequest(http.MethodPut, "/api/permission-sets/"+j.workspace.ID, set)
		Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
		j.agent.PermissionSets[0].Capabilities = append(j.agent.PermissionSets[0].Capabilities, fixtures.Optional(fixtures.CapabilityGoogleChatSpaces))
		j.replaceAgent()

		j.expectCode(j.authorize())
	})

	// Scenario US2.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 2)
	It("issues a code for the narrowed custom grant", func() {
		j.customGrant()
		j.expectCode(j.authorize())
	})

	// Scenario US5.3 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
	It("sends Alice back to consent once a write capability she did not grant becomes mandatory, and issues a code after she approves again", func() {
		j.customGrant()
		j.setCapabilityRequirement(fixtures.CapabilityGoogleDriveShare, "mandatory")

		location, _ := j.authorize()
		j.expectConsent(location)

		resp := j.selectCapabilities(map[string]any{"granted_capability_ids": j.capabilityIDs(
			fixtures.CapabilityGoogleCalendarView, fixtures.CapabilityGoogleCalendarEdit, fixtures.CapabilityGoogleDriveView,
			fixtures.CapabilityGoogleDriveShare, fixtures.CapabilityGoogleChatRead)})
		Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
		j.expectCode(j.authorize())
	})

	// Scenario US1.2 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 1)
	It("issues a code for a Read-only intent grant and sends Alice back to consent once a write capability becomes mandatory", func() {
		resp := j.selectCapabilities(map[string]any{"intent": "read_only"})
		Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
		Expect(j.grantSelections()[j.workspace.ID].Intent).To(Equal("read_only"))
		j.expectCode(j.authorize())

		j.setCapabilityRequirement(fixtures.CapabilityGoogleCalendarEdit, "mandatory")

		location, _ := j.authorize()
		j.expectConsent(location)
		selection := j.grantSelections()[j.workspace.ID]
		Expect(selection.Intent).To(Equal("read_only"), "the stored grant is unchanged")
		Expect(selection.ResolvedCapabilityIDs).NotTo(ContainElement(j.capabilityIDs(fixtures.CapabilityGoogleCalendarEdit)[0]),
			"Read-only intent never resolves to a write capability")
	})

	// Scenario US5.4 from specs/20261127-103502-consent-capability-narrowing/spec.md (User Story 5)
	It("sends Alice to consent to connect Zoom once her Full intent grant widens to Join meetings", func() {
		resp := j.selectCapabilities(map[string]any{"intent": "full"})
		Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))

		zoom := fixtures.ZoomService(j.upstream.URL())
		Expect(j.store.Services().Create(context.Background(), zoom)).To(Succeed())
		j.groups["zoom-meetings"] = j.createGroup(fixtures.MeetingsGroupBody(zoom.ID.String()))
		set := fixtures.GoogleWorkspaceSetBody()
		set.Capabilities = append(set.Capabilities, fixtures.Optional(fixtures.CapabilityZoomMeetingsJoin))
		resp = j.adminRequest(http.MethodPut, "/api/permission-sets/"+j.workspace.ID, set)
		Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
		j.agent.PermissionSets[0].Capabilities = append(j.agent.PermissionSets[0].Capabilities, fixtures.Optional(fixtures.CapabilityZoomMeetingsJoin))
		j.agent.ServiceRequirements = append(j.agent.ServiceRequirements, fixtures.AgentServiceRequirementBody{
			ServiceID: zoom.ID.String(), RequirementType: "optional", RequiredScopes: []string{fixtures.ZoomMeetingReadScope},
		})
		j.replaceAgent()

		location, _ := j.authorize()
		j.expectConsent(location)

		By("connecting Zoom")
		j.seedSession(zoom, fixtures.ZoomMeetingReadScope)
		j.expectCode(j.authorize())
	})
})
