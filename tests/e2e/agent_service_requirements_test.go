package e2e_test

import (
	"maps"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Agent service requirements", func() {
	var env *requirementEnv

	BeforeEach(func() { env = newRequirementEnv() })

	Context("when an administrator adds and reads single requirements", func() {
		// Scenario 1.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 1)
		It("should add a requirement last and leave every other agent field unchanged", func() {
			resp := env.send(http.MethodPost, helpers.ServiceAccountsPath(env.github),
				fixtures.ServiceAccountCreateBody("triage-machine", []string{"repo"}, fixtures.ServiceAccountTokenT1()))
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			accountID := capabilityDecode[map[string]any](resp)["id"]

			modes := map[string]map[string]any{
				"client_id":   {"client_id": "full-agent-client"},
				"client_uris": {"client_uris": []string{"https://agent.example.com/client.json"}},
			}
			for mode, client := range modes {
				By("changing an agent with " + mode)
				definition := env.triageBotDefinition()
				delete(definition, "client_id")
				maps.Copy(definition, client)
				maps.Copy(definition, map[string]any{
					"canonical_id":           "full-" + map[string]string{"client_id": "proxy", "client_uris": "cimd"}[mode],
					"external_id":            "registry/" + mode,
					"governance_url":         "https://governance.example.com/agent",
					"user_documentation_url": "https://docs.example.com/agent",
					"agent_interface_url":    "https://agent.example.com/",
					"service_account_links":  map[string]any{env.github: accountID},
					"redirect_uris":          []string{"https://agent.example.com/callback"},
					"allowed_scopes":         []string{"openid"},
					"icon_svg":               requirementIconSVG,
					"metadata": map[string]any{
						"labels":      map[string]string{"example.com/team": "triage"},
						"annotations": map[string]string{"example.com/note": "on call"},
					},
					"permission_sets": []map[string]any{
						{"permission_set_id": "code-triage", "requirement_type": "mandatory",
							"capabilities": fixtures.AdminCapabilityEntries("mandatory", "github-triage")},
						{"permission_set_id": "ticket-triage", "requirement_type": "optional"},
					},
				})
				agentID := env.createAgent(definition)
				before := env.otherFields(agentID)
				Expect(before).To(HaveKey(mode))
				Expect(before).To(HaveKeyWithValue("icon_svg", requirementIconSVG))
				updatedAt := env.storedUpdateTime(agentID)

				change := expectChange(env.add(agentID, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated)

				added := shownRequirement(env.jira, "Jira", "optional", "read:jira-work")
				Expect(change.Requirement).To(Equal(added))
				Expect(change.Requirements).To(Equal([]map[string]any{shownRequirement(env.github, "GitHub", "mandatory", "repo"), added}))
				Expect(env.list(agentID)).To(Equal(change.Requirements))
				Expect(env.otherFields(agentID)).To(Equal(before))
				Expect(env.storedUpdateTime(agentID)).To(BeTemporally(">", updatedAt))
			}
		})

		// Scenario 1.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 1)
		It("should list and read requirements as in the full agent representation", func() {
			expectChange(env.set(env.triageBot, env.jira, map[string]any{"requirement_type": "mandatory", "require_all_scopes": true}), http.StatusCreated)

			full := env.agent(env.triageBot)["service_requirements"].([]any)
			listed := env.list(env.triageBot)
			Expect(listed).To(HaveLen(2))
			for i, requirement := range listed {
				Expect(requirement).To(Equal(full[i]))
				resp := env.read(env.triageBot, requirement["service_id"].(string))
				Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
				Expect(capabilityDecode[map[string]any](resp)).To(Equal(requirement))
			}

			Expect(env.list(env.createAgent(env.onCallBotDefinition()))).To(BeEmpty())
		})

		// Scenario 1.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 1)
		It("should answer a second addition for a service with a conflict", func() {
			for _, body := range []map[string]any{
				requirementFor("github-prod", "mandatory", "repo"),
				requirementFor(env.github, "optional", "read:org"),
			} {
				env.expectUnchanged(env.triageBot, func() {
					expectRequirementError(env.add(env.triageBot, body), http.StatusConflict,
						"conflict", "the agent already has a requirement for this service")
				})
			}

			By("checking the body before the conflict and before the agent")
			for _, body := range []map[string]any{
				{"service_id": "github-prod", "requirement_type": nil},
				{"service_id": "github-prod", "requirement_type": "optional", "required_scopes": []any{nil}},
			} {
				for _, resp := range []capabilityResponse{env.add(env.triageBot, body), env.set("unknown-agent", "github-prod", body)} {
					expectRequirementError(resp, http.StatusBadRequest, "invalid request body",
						"request body must be one JSON object of at most 64 KiB with valid member types")
				}
			}
		})

		// Scenario 1.4 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 1)
		It("should accept UUIDs and canonical IDs and honor the reference preference", func() {
			location := requirementPath(env.triageBot, env.jira)
			body := map[string]any{"requirement_type": "optional", "required_scopes": []string{"read:jira-work"}}
			for _, agent := range []string{env.triageBot, "triage-bot"} {
				for _, service := range []string{env.jira, "jira-prod"} {
					By("addressing " + agent + " and " + service)
					added := env.add(agent, requirementFor(service, "optional", "read:jira-work"))
					Expect(expectChange(added, http.StatusCreated).Requirement).To(HaveKeyWithValue("service_id", env.jira))
					Expect(added.Header.Get("Location")).To(Equal(location))
					Expect(added.Header.Get("Preference-Applied")).To(BeEmpty())

					read := env.read(agent, service, canonicalReferences)
					Expect(read.Status).To(Equal(http.StatusOK), string(read.Body))
					Expect(read.Header.Get("Preference-Applied")).To(Equal(canonicalReferences))
					Expect(capabilityDecode[map[string]any](read)).To(HaveKeyWithValue("service_id", "jira-prod"))
					Expect(env.list(agent, canonicalReferences)).To(HaveExactElements(
						HaveKeyWithValue("service_id", "github-prod"), HaveKeyWithValue("service_id", "jira-prod")))

					Expect(expectChange(env.set(agent, service, body, canonicalReferences), http.StatusOK).Requirement).
						To(HaveKeyWithValue("service_id", "jira-prod"))
					removed := expectChange(env.remove(agent, service, canonicalReferences), http.StatusOK)
					Expect(removed.Requirement).To(HaveKeyWithValue("service_id", "jira-prod"))
					Expect(removed.Requirements).To(HaveExactElements(HaveKeyWithValue("service_id", "github-prod")))
				}
			}

			set := env.set("triage-bot", "jira-prod", body, canonicalReferences)
			expectChange(set, http.StatusCreated)
			Expect(set.Header.Get("Location")).To(Equal(location))
		})

		// Scenario 1.5 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 1)
		It("should say whether the agent, the service, or the requirement is missing", func() {
			unknownAgent, unknownService := id.NewAgentID().String(), id.NewServiceID().String()
			valid := map[string]any{"requirement_type": "optional"}
			item := func(agent, service string) []capabilityResponse {
				return []capabilityResponse{env.read(agent, service), env.set(agent, service, valid), env.remove(agent, service)}
			}

			for _, agent := range []string{unknownAgent, (id.AgentID{}).String(), "unknown-agent"} {
				responses := []capabilityResponse{
					env.send(http.MethodGet, requirementsPath(agent), nil),
					env.add(agent, requirementFor(env.jira, "optional")),
					env.add(agent, requirementFor(unknownService, "optional")),
				}
				for _, service := range []string{env.jira, unknownService, (id.ServiceID{}).String(), "unknown-service"} {
					responses = append(responses, item(agent, service)...)
				}
				for _, resp := range responses {
					expectRequirementError(resp, http.StatusNotFound, "agent not found", "agent not found")
				}
			}
			for _, service := range []string{unknownService, (id.ServiceID{}).String(), "unknown-service"} {
				for _, resp := range item(env.triageBot, service) {
					expectRequirementError(resp, http.StatusNotFound, "service not found", "service not found")
				}
			}
			for _, resp := range []capabilityResponse{env.read(env.triageBot, env.jira), env.remove(env.triageBot, env.jira)} {
				expectRequirementError(resp, http.StatusNotFound,
					"service requirement not found", "the agent has no requirement for this service")
			}
		})
	})

	Context("when automation sets a requirement to a desired state", func() {
		// Scenario 2.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 2)
		It("should report an addition when the requirement is absent", func() {
			before := env.otherFields(env.triageBot)
			resp := env.set(env.triageBot, "pagerduty-prod", map[string]any{
				"requirement_type": "optional", "required_scopes": []string{"incidents.read"},
			})

			change := expectChange(resp, http.StatusCreated)
			Expect(resp.Header.Get("Location")).To(Equal(requirementPath(env.triageBot, env.pagerduty)))
			added := shownRequirement(env.pagerduty, "PagerDuty", "optional", "incidents.read")
			Expect(change.Requirement).To(Equal(added))
			Expect(env.list(env.triageBot)).To(Equal([]map[string]any{shownRequirement(env.github, "GitHub", "mandatory", "repo"), added}))
			Expect(env.otherFields(env.triageBot)).To(Equal(before))
		})

		// Scenario 2.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 2)
		It("should replace the complete requirement in its position", func() {
			expectChange(env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated)
			expectChange(env.add(env.triageBot, requirementFor(env.pagerduty, "optional", "incidents.read")), http.StatusCreated)
			before := env.otherFields(env.triageBot)

			resp := env.set(env.triageBot, env.jira, map[string]any{
				"requirement_type": "mandatory", "required_scopes": []string{"write:jira-work", "read:jira-work"},
			})

			change := expectChange(resp, http.StatusOK)
			Expect(resp.Header.Get("Location")).To(BeEmpty())
			replaced := shownRequirement(env.jira, "Jira", "mandatory", "write:jira-work", "read:jira-work")
			Expect(change.Requirement).To(Equal(replaced))
			Expect(env.list(env.triageBot)).To(Equal([]map[string]any{
				shownRequirement(env.github, "GitHub", "mandatory", "repo"), replaced,
				shownRequirement(env.pagerduty, "PagerDuty", "optional", "incidents.read"),
			}))
			Expect(env.otherFields(env.triageBot)).To(Equal(before))

			By("dropping the scope list that the next request omits")
			change = expectChange(env.set(env.triageBot, env.jira, map[string]any{"requirement_type": "mandatory", "require_all_scopes": true}), http.StatusOK)
			Expect(change.Requirement).To(HaveKeyWithValue("required_scopes", BeNil()))
			Expect(change.Requirement).To(HaveKeyWithValue("require_all_scopes", true))
			Expect(env.otherFields(env.triageBot)).To(Equal(before))
		})

		// Scenario 2.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 2)
		It("should store nothing when the requirement is already equal", func() {
			desired := map[string]any{"requirement_type": "optional", "required_scopes": []string{"read:jira-work"}}
			expectChange(env.set(env.triageBot, env.jira, desired), http.StatusCreated)
			first := expectChange(env.set(env.triageBot, env.jira, desired), http.StatusOK)
			updatedAt := env.storedUpdateTime(env.triageBot)
			for range 10 {
				Expect(expectChange(env.set(env.triageBot, env.jira, desired), http.StatusOK)).To(Equal(first))
			}
			Expect(env.storedUpdateTime(env.triageBot)).To(BeTemporally("==", updatedAt))
			Expect(env.auditRecords()).To(HaveLen(1))

			By("sending back a requirement that a full replacement stored without a scope list")
			definition := env.triageBotDefinition()
			definition["service_requirements"] = []map[string]any{{"service_id": env.github, "requirement_type": "mandatory"}}
			replaced := env.send(http.MethodPut, "/api/agents/"+env.triageBot, definition)
			Expect(replaced.Status).To(Equal(http.StatusOK), string(replaced.Body))
			stored := capabilityDecode[map[string]any](env.read(env.triageBot, env.github))
			Expect(stored).To(HaveKeyWithValue("required_scopes", BeNil()))
			updatedAt = env.storedUpdateTime(env.triageBot)
			audits := len(env.auditRecords())

			Expect(expectChange(env.set(env.triageBot, env.github, stored), http.StatusOK).Requirement).To(Equal(stored))
			Expect(env.storedUpdateTime(env.triageBot)).To(BeTemporally("==", updatedAt))
			Expect(env.auditRecords()).To(HaveLen(audits))
		})

		// Scenario 2.4 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 2)
		It("should reject a body that names another service", func() {
			for _, other := range []string{env.github, "github-prod", "unknown-service", id.NewServiceID().String(), (id.ServiceID{}).String()} {
				env.expectUnchanged(env.triageBot, func() {
					expectRequirementError(env.set(env.triageBot, env.jira, requirementFor(other, "optional", "read:jira-work")),
						http.StatusBadRequest, "validation failed", "service_id must name the service in the path")
				})
			}

			expectChange(env.set(env.triageBot, "jira-prod", requirementFor(env.jira, "optional")), http.StatusCreated)
			expectChange(env.set(env.triageBot, env.jira, requirementFor("jira-prod", "mandatory")), http.StatusOK)
		})
	})

	Context("when an administrator removes a requirement", func() {
		// Scenario 3.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 3)
		It("should return the removed requirement and the remaining set", func() {
			expectChange(env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated)
			before := env.otherFields(env.triageBot)

			change := expectChange(env.remove(env.triageBot, env.jira), http.StatusOK)

			Expect(change.Requirement).To(Equal(shownRequirement(env.jira, "Jira", "optional", "read:jira-work")))
			Expect(change.Requirements).To(Equal([]map[string]any{shownRequirement(env.github, "GitHub", "mandatory", "repo")}))
			Expect(env.list(env.triageBot)).To(Equal(change.Requirements))
			Expect(env.otherFields(env.triageBot)).To(Equal(before))
			expectRequirementError(env.read(env.triageBot, env.jira), http.StatusNotFound,
				"service requirement not found", "the agent has no requirement for this service")
		})

		// Scenario 3.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 3)
		It("should report a repeated removal as not found", func() {
			expectChange(env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work")), http.StatusCreated)
			expectChange(env.remove(env.triageBot, env.jira), http.StatusOK)

			env.expectUnchanged(env.triageBot, func() {
				expectRequirementError(env.remove(env.triageBot, env.jira), http.StatusNotFound,
					"service requirement not found", "the agent has no requirement for this service")
			})
		})

		// Scenario 3.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 3)
		It("should remove the last requirement and let the permission sets alone limit access", func() {
			definition := env.triageBotDefinition()
			definition["canonical_id"], definition["client_id"] = "never-restricted", "never-restricted-client"
			delete(definition, "service_requirements")
			neverRestricted := env.consentServices(env.createAgent(definition))
			Expect(neverRestricted).To(Equal(map[string][]string{
				env.codeTriage: {env.github}, env.ticketTriage: {env.jira}, env.incidentTriage: {env.pagerduty},
			}))
			Expect(env.consentServices(env.triageBot)).To(Equal(map[string][]string{env.codeTriage: {env.github}}))

			before := env.otherFields(env.triageBot)

			change := expectChange(env.remove(env.triageBot, env.github), http.StatusOK)

			Expect(change.Requirement).To(HaveKeyWithValue("service_id", env.github))
			Expect(change.Requirements).To(And(Not(BeNil()), BeEmpty()))
			Expect(env.list(env.triageBot)).To(BeEmpty())
			Expect(env.otherFields(env.triageBot)).To(Equal(before))
			Expect(env.consentServices(env.triageBot)).To(Equal(neverRestricted))
		})
	})
})
