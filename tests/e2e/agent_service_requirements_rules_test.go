package e2e_test

import (
	"fmt"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

var _ = Describe("Agent service requirements rules", func() {
	var env *requirementEnv

	BeforeEach(func() { env = newRequirementEnv() })

	ungrantable := func(index int, setID string) string {
		return fmt.Sprintf("permission_sets[%d]: mandatory permission set %s has no capability whose services are all among the service requirements, so consent could never grant it", index, setID)
	}

	Context("when a change would break the agent", func() {
		// Scenario 5.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should reject an unknown service or scope and name it", func() {
			for _, reference := range []string{"unknown-service", id.NewServiceID().String()} {
				env.expectUnchanged(env.triageBot, func() {
					expectRequirementError(env.add(env.triageBot, requirementFor(reference, "optional")),
						http.StatusBadRequest, "validation failed", "service "+reference+" not found")
				})
			}
			env.expectUnchanged(env.triageBot, func() {
				for _, resp := range []capabilityResponse{
					env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work", "admin:jira")),
					env.set(env.triageBot, "jira-prod", requirementFor("jira-prod", "optional", "admin:jira")),
				} {
					expectRequirementError(resp, http.StatusBadRequest, "validation failed", "scope admin:jira not found in service Jira")
				}
			})
		})

		// Scenario 5.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should reject an invalid type, an empty scope name, and conflicting scope members", func() {
			for member, body := range map[string]map[string]any{
				"requirement_type":   {"requirement_type": "sometimes", "required_scopes": []string{"read:jira-work"}},
				"required_scopes[1]": {"requirement_type": "optional", "required_scopes": []string{"read:jira-work", ""}},
				"require_all_scopes": {"requirement_type": "optional", "required_scopes": []string{"read:jira-work"}, "require_all_scopes": true},
			} {
				By("sending an invalid " + member)
				env.expectUnchanged(env.triageBot, func() {
					set := env.set(env.triageBot, env.jira, body)
					body["service_id"] = env.jira
					for _, resp := range []capabilityResponse{set, env.add(env.triageBot, body)} {
						Expect(resp.Status).To(Equal(http.StatusBadRequest), string(resp.Body))
						rejection := capabilityDecode[map[string]string](resp)
						Expect(rejection).To(HaveKeyWithValue("error", "validation failed"))
						Expect(rejection).To(HaveKeyWithValue("message", ContainSubstring(member)))
					}
				})
			}
		})

		// Scenario 5.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should reject a service that no permission set covers", func() {
			env.expectUnchanged(env.triageBot, func() {
				body := requirementFor("slack-prod", "optional", "chat:write")
				for _, resp := range []capabilityResponse{env.add(env.triageBot, body), env.set(env.triageBot, "slack-prod", body)} {
					expectRequirementError(resp, http.StatusBadRequest, "validation failed",
						fmt.Sprintf("service_requirements reference services not covered by any permission set: [%s]", env.slack))
				}
			})
		})

		// Scenario 5.4 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should reject a removal that a mandatory permission set depends on", func() {
			expectChange(env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated)

			env.expectUnchanged(env.triageBot, func() {
				expectRequirementError(env.remove(env.triageBot, "github-prod"), http.StatusBadRequest,
					"validation failed", ungrantable(0, env.codeTriage))
			})
			Expect(env.list(env.triageBot)).To(HaveLen(2))
		})

		// Scenario 5.5 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should reject a first requirement that blocks another mandatory set and accept a full replacement", func() {
			definition := env.onCallBotDefinition()
			agentID := env.createAgent(definition)

			env.expectUnchanged(agentID, func() {
				expectRequirementError(env.add(agentID, requirementFor("github-prod", "mandatory", "repo")), http.StatusBadRequest,
					"validation failed", ungrantable(1, env.incidentTriage))
			})
			Expect(env.list(agentID)).To(BeEmpty())

			definition["service_requirements"] = []map[string]any{
				requirementFor("github-prod", "mandatory", "repo"),
				requirementFor("pagerduty-prod", "mandatory", "incidents.read"),
			}
			replaced := env.send(http.MethodPut, "/api/agents/"+agentID, definition)
			Expect(replaced.Status).To(Equal(http.StatusOK), string(replaced.Body))
			Expect(env.list(agentID)).To(HaveLen(2))
		})

		// Scenario 5.6 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 5)
		It("should not let an outdated requirement block changes to other requirements", func() {
			definition := env.onCallBotDefinition()
			definition["permission_sets"] = append(definition["permission_sets"].([]map[string]any),
				map[string]any{"permission_set_id": "ticket-triage", "requirement_type": "optional"})
			definition["service_requirements"] = []map[string]any{
				requirementFor("github-prod", "mandatory", "repo"),
				requirementFor("pagerduty-prod", "mandatory", "incidents.read"),
			}
			agentID := env.createAgent(definition)
			env.replaceGitHubScope("contents:read")
			outdated := shownRequirement(env.github, "GitHub", "mandatory", "repo")
			Expect(env.list(agentID)[0]).To(Equal(outdated))

			for _, change := range []struct {
				response capabilityResponse
				status   int
			}{
				{env.set(agentID, env.pagerduty, requirementFor(env.pagerduty, "optional", "incidents.read")), http.StatusOK},
				{env.add(agentID, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated},
				{env.remove(agentID, env.jira), http.StatusOK},
			} {
				Expect(expectChange(change.response, change.status).Requirements[0]).To(Equal(outdated))
			}

			env.expectUnchanged(agentID, func() {
				expectRequirementError(env.set(agentID, env.github, requirementFor(env.github, "mandatory", "repo")),
					http.StatusBadRequest, "validation failed", "scope repo not found in service GitHub")
			})
			repaired := expectChange(env.set(agentID, env.github, requirementFor(env.github, "mandatory", "contents:read")), http.StatusOK)
			Expect(repaired.Requirements).To(Equal([]map[string]any{
				shownRequirement(env.github, "GitHub", "mandatory", "contents:read"),
				shownRequirement(env.pagerduty, "PagerDuty", "optional", "incidents.read"),
			}))
		})
	})
})

// replaceGitHubScope moves the GitHub service and its capability from the scope repo to scope.
func (e *requirementEnv) replaceGitHubScope(scope string) {
	replace := func(path string, body any) {
		resp := e.send(http.MethodPut, path, body)
		Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	}
	replaceService := func(scopes ...string) {
		body := requirementServiceBody("github-prod", "GitHub", e.upstream.URL(), scopes...)
		delete(body, "protected_resources")
		replace("/api/services/"+e.github, body)
	}
	replaceService("repo", "read:org", scope)
	group := e.githubGroup.AsRequest()
	group.Capabilities[0].ServiceScopes[0].Scopes = []string{scope}
	replace("/api/capability-groups/"+e.githubGroup.ID, group)
	replaceService(scope, "read:org")
}
