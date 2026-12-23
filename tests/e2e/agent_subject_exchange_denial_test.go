package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Agent-subject token exchange refusals", func() {
	var broker *agentSubjectBroker

	BeforeEach(func() {
		broker = newAgentSubjectBroker(nil)
	})

	Context("when the agent links an account but holds no agent grant", func() {
		BeforeEach(func() {
			broker.DeleteGrant(broker.Cast.TriageID)
			broker.Logs.Reset()
		})

		// Scenario 2.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses an agent without a grant on the exchange and the delegation check with no consent link", example("token-exchange.agent-subject.grant-missing"), example("delegation-lookup.agent-subject.denial"), func() {
			self := broker.ClientCredentialsToken(broker.Cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialGrantMissing)
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectPlatformResource), "grant_missing")

			audit := broker.OnlyRecord(agentSubjectFailedEvent)
			Expect(fact("failure_detail", audit["token_exchange.failure_detail"])).To(Equal("grant_missing"))
			Expect(audit).To(HaveKeyWithValue("token_exchange.subject_category", "agent"))
			Expect(audit).NotTo(HaveKey("principal"))
		})
	})

	Context("when a granted capability was widened beyond the linked account's ceiling", func() {
		BeforeEach(func() {
			cast := broker.Cast
			broker.AdminCall(http.MethodPut, "/api/capability-groups/"+cast.GroupID.String(), cast.PlatformGroupBody("read", "write"), http.StatusOK)
		})

		// Scenario 2.2 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses when a widened capability exceeds the ceiling", example("token-exchange.agent-subject.capability-widened"), func() {
			self := broker.ClientCredentialsToken(broker.Cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialCeilingExceeded)
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectPlatformResource), "account_ceiling_exceeded")
		})
	})

	Context("when an administrator lowers the ceiling of a working agent's account", func() {
		// Scenario 2.3 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("accepts a lowered ceiling and refuses the next exchange that worked before", example("token-exchange.agent-subject.ceiling-lowered"), example("service-accounts.use.ceiling-lowered"), example("agent-registration.self-grant.checked-at-request"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.PlannerID)
			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectStoredJWT(response, body, cast.PlannerJWT, cast.PlannerID, broker.PlatformSets(cast.ReaderID, cast.OperatorID))

			broker.UpdatePlatformAccount(cast.PlannerAccountID, []string{"read"}, "")

			response, body = broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialCeilingExceeded)
			Expect(response.Body).NotTo(ContainSubstring(cast.PlannerJWT))
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectPlatformResource), "account_ceiling_exceeded")
		})
	})

	Context("when the grant covers a second service for which the agent links no account", func() {
		var wiki *fixtures.AgentSubjectWiki

		BeforeEach(func() {
			cast := broker.Cast
			var err error
			wiki, err = cast.SeedWiki(broker.Admin, broker.Operator)
			Expect(err).NotTo(HaveOccurred())
			grant := cast.TriageGrant()
			grant.GrantedPermissionSets[0].GrantedCapabilityIDs = append(grant.GrantedPermissionSets[0].GrantedCapabilityIDs, wiki.ReadID.String())
			broker.PutGrant(cast.TriageID, grant)
		})

		// Scenario 2.4 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses the unlinked service, uses no other account and keeps the linked service working", example("token-exchange.agent-subject.link-missing"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectWikiResource)
			broker.ExpectAgentRefusal(response, body, agentDenialLinkMissing)
			Expect(response.Body).NotTo(ContainSubstring(wiki.JWT), "the only account of the service is not used")
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectWikiResource), "account_link_missing")

			response, body = broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
			Expect(body["access_token"]).To(Equal(cast.TriageJWT))
			Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
		})
	})

	Context("when the agent's declaration drops a capability that the grant names", func() {
		BeforeEach(func() {
			_, err := broker.Cast.SeedWiki(broker.Admin, broker.Operator)
			Expect(err).NotTo(HaveOccurred())
		})

		// Scenario 2.5 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses every service when the declaration drops a granted capability", example("token-exchange.agent-subject.grant-stale"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.PlannerID)

			broker.UpdateAgent(cast.PlannerID, cast.PlannerDefinition(cast.PlannerLinks(), fixtures.Mandatory(cast.ReadID.String())))

			for _, resource := range []string{fixtures.AgentSubjectPlatformResource, fixtures.AgentSubjectWikiResource} {
				response, body := broker.Exchange(self, resource)
				broker.ExpectAgentRefusal(response, body, agentDenialGrantStale)
				broker.ExpectAgentCheckDenial(broker.Check(self, resource), "grant_stale")
			}
		})
	})

	Context("when the agent's declaration gains a mandatory capability", func() {
		// Scenario 2.6 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses when the declaration gains a mandatory capability the grant lacks", example("token-exchange.agent-subject.grant-stale-mandatory"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)

			broker.UpdateAgent(cast.TriageID, cast.TriageDefinition(cast.TriageLinks(), fixtures.AgentPermissionSetBody{
				PermissionSetID: cast.OperatorID.String(), RequirementType: "mandatory",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Mandatory(cast.ReadID.String()), fixtures.Mandatory(cast.WriteID.String())},
			}))

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialGrantStale)
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectPlatformResource), "grant_stale")
		})
	})

	Context("when an agent refused for a stale grant gets its grant rewritten", func() {
		var self string

		BeforeEach(func() {
			cast := broker.Cast
			self = broker.ClientCredentialsToken(cast.PlannerID)
			broker.UpdateAgent(cast.PlannerID, cast.PlannerDefinition(cast.PlannerLinks(), fixtures.Mandatory(cast.ReadID.String())))
		})

		// Scenario 2.7 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("succeeds again after an administrator rewrites the stale grant", example("token-exchange.agent-subject.grant-rewritten"), example("delegation-lookup.agent-subject.permit"), func() {
			cast := broker.Cast
			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialGrantStale)

			rewritten := cast.PlannerGrant()
			rewritten.GrantedPermissionSets[1].GrantedCapabilityIDs = []string{cast.ReadID.String()}
			broker.PutGrant(cast.PlannerID, rewritten)
			grantID, version := broker.GrantRevision(cast.PlannerID)
			Expect(version).To(BeEquivalentTo(2))

			response, body = broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectStoredJWT(response, body, cast.PlannerJWT, cast.PlannerID, broker.PlatformSets(cast.ReaderID, cast.OperatorID))
			permit := broker.ExpectAgentPermit(broker.Check(self, fixtures.AgentSubjectPlatformResource), cast.PlannerID)
			Expect(permit["grant"]).To(And(HaveKeyWithValue("id", grantID), HaveKeyWithValue("version", BeEquivalentTo(2))))
			Expect(permit["granted_capabilities"]).To(Equal([]any{map[string]any{"id": cast.ReadID.String(), "canonical_id": "platform-read"}}))
		})
	})

	Context("when the agent grant's valid_until has passed", func() {
		BeforeEach(func() {
			broker.ExpireGrant(broker.Cast.TriageID)
		})

		// Scenario 2.8 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 2)
		It("refuses an expired agent grant with its own reason and no consent link", example("token-exchange.agent-subject.grant-expired"), func() {
			self := broker.ClientCredentialsToken(broker.Cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialGrantExpired)
			broker.ExpectAgentCheckDenial(broker.Check(self, fixtures.AgentSubjectPlatformResource), "grant_expired")
		})
	})
})
