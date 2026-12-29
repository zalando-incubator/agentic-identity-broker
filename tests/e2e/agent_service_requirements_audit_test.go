package e2e_test

import (
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Agent service requirements audit", func() {
	var env *requirementEnv

	BeforeEach(func() { env = newRequirementEnv() })

	Context("when an auditor reads the records of an agent", func() {
		// Scenario 6.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 6)
		It("should write one audit record per change with the sets before and after", func() {
			stored := func(serviceID, requirementType string, scopes ...any) map[string]any {
				return map[string]any{"service_id": serviceID, "requirement_type": requirementType, "required_scopes": append([]any{}, scopes...)}
			}
			github := stored(env.github, "mandatory", "repo")
			jira := stored(env.jira, "optional", "read:jira-work")
			jiraAll := stored(env.jira, "mandatory")
			jiraAll["require_all_scopes"] = true
			agent := env.agent(env.triageBot)
			previous := []any{github}

			for i, step := range []struct {
				request func() capabilityResponse
				status  int
				after   []any
			}{
				{func() capabilityResponse {
					return env.add(env.triageBot, requirementFor(env.jira, "optional", "read:jira-work"))
				}, http.StatusCreated, []any{github, jira}},
				{func() capabilityResponse {
					return env.set(env.triageBot, env.jira, map[string]any{"requirement_type": "mandatory", "require_all_scopes": true})
				}, http.StatusOK, []any{github, jiraAll}},
				{func() capabilityResponse { return env.remove(env.triageBot, env.jira) }, http.StatusOK, []any{github}},
			} {
				updatedAt := env.storedUpdateTime(env.triageBot)
				expectChange(step.request(), step.status)

				records := env.auditRecords()
				Expect(records).To(HaveLen(i + 1))
				record := records[i]
				Expect(record).To(HaveKeyWithValue("msg", "agent updated"))
				Expect(record).To(HaveKeyWithValue("level", "INFO"))
				Expect(record).To(HaveKeyWithValue("actor", requirementOperator))
				Expect(record).To(HaveKeyWithValue("agent_id", env.triageBot))
				Expect(record).To(HaveKeyWithValue("previous_observed_service_requirements", previous))
				Expect(record).To(HaveKeyWithValue("service_requirements", step.after))
				Expect(record).To(HaveKeyWithValue("previous_observed_updated_at", updatedAt.UTC().Format(time.RFC3339Nano)))
				Expect(record["permission_sets"]).To(HaveLen(len(agent["permission_sets"].([]any))))
				Expect(record["permission_sets"]).To(Equal(record["previous_observed_permission_sets"]))
				Expect(record["service_account_links"]).To(Equal(record["previous_observed_service_account_links"]))
				keys := make([]string, 0, len(record))
				for key := range record {
					keys = append(keys, key)
				}
				Expect(keys).To(ConsistOf("time", "level", "msg", "event", "actor", "trace_id",
					"agent_id", "permission_sets", "service_requirements", "service_account_links",
					"previous_observed_service_account_links", "previous_observed_permission_sets",
					"previous_observed_service_requirements", "previous_observed_updated_at"))
				previous = step.after
			}
		})

		// Scenario 6.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 6)
		It("should write no audit record and log no rejected value for other requests", func() {
			const (
				rejectedScope   = "rejected-scope-7f3a"
				rejectedType    = "rejected-type-7f3a"
				rejectedService = "rejected-service-7f3a"
			)
			rejected := []struct {
				response                   capabilityResponse
				status                     int
				operation, reason, agentID string
			}{
				{env.add(env.triageBot, requirementFor(env.jira, "optional", rejectedScope)), http.StatusBadRequest, "add", "rule_violation", env.triageBot},
				{env.set(env.triageBot, env.jira, requirementFor(env.jira, rejectedType)), http.StatusBadRequest, "set", "rule_violation", env.triageBot},
				{env.add(env.triageBot, requirementFor(rejectedService, "optional")), http.StatusBadRequest, "add", "service_not_found", env.triageBot},
				{env.set(env.triageBot, env.jira, requirementFor(rejectedService, "optional")), http.StatusBadRequest, "set", "service_mismatch", env.triageBot},
				{env.add(env.triageBot, []string{rejectedScope}), http.StatusBadRequest, "add", "invalid_body", ""},
				{env.add(env.triageBot, requirementFor(env.github, "optional", rejectedScope)), http.StatusConflict, "add", "requirement_exists", env.triageBot},
				{env.remove(env.triageBot, env.jira), http.StatusNotFound, "remove", "requirement_not_found", env.triageBot},
				{env.add("unknown-agent", requirementFor(env.jira, "optional", rejectedScope)), http.StatusNotFound, "add", "agent_not_found", ""},
			}
			records := env.records(func(record map[string]any) bool {
				return record["msg"] == "service requirement change rejected"
			})
			Expect(records).To(HaveLen(len(rejected)))
			for i, request := range rejected {
				Expect(request.response.Status).To(Equal(request.status), string(request.response.Body))
				record := records[i]
				Expect(record).To(HaveKeyWithValue("level", "WARN"))
				Expect(record).To(HaveKeyWithValue("operation", request.operation))
				Expect(record).To(HaveKeyWithValue("reason", request.reason))
				if request.agentID == "" {
					Expect(record).NotTo(HaveKey("agent_id"))
				} else {
					Expect(record).To(HaveKeyWithValue("agent_id", request.agentID))
				}
				for key := range record {
					Expect(strings.Fields("time level msg actor trace_id calling_peer operation reason agent_id")).To(ContainElement(key))
				}
			}

			env.list(env.triageBot)
			Expect(env.read(env.triageBot, env.github).Status).To(Equal(http.StatusOK))
			expectChange(env.set(env.triageBot, env.github, requirementFor(env.github, "mandatory", "repo")), http.StatusOK)

			Expect(env.auditRecords()).To(BeEmpty())
			for _, value := range []string{rejectedScope, rejectedType, rejectedService, fixtures.CredentialClientSecret} {
				Expect(env.logs.Raw()).NotTo(ContainSubstring(value))
			}
		})

		// Scenario 6.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 6)
		It("should still clear requirements in a full replacement without the field", func() {
			definition := env.triageBotDefinition()
			delete(definition, "client_id")
			definition["canonical_id"], definition["external_id"] = "reconciled-bot", "registry/reconciled-bot"
			agentID := env.createAgent(definition)
			delete(definition, "service_requirements")

			for path, reference := range map[string]string{"/api/agents/" + env.triageBot: env.triageBot, "/api/agents?external_id=registry%2Freconciled-bot": agentID} {
				By("replacing through " + path)
				body := env.triageBotDefinition()
				delete(body, "service_requirements")
				if reference == agentID {
					body = definition
				}
				Expect(env.agent(reference)["service_requirements"]).To(HaveLen(1))
				replaced := env.send(http.MethodPut, path, body)
				Expect(replaced.Status).To(Equal(http.StatusOK), string(replaced.Body))
				Expect(env.agent(reference)["service_requirements"]).To(Or(BeNil(), BeEmpty()))
			}
		})
	})
})
