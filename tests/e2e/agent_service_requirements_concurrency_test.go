package e2e_test

import (
	"fmt"
	"net/http"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

type parallelRequest struct {
	principal, method, path string
	body                    any
}

// inParallel starts all requests at the same moment and returns their responses in request order.
func (e *requirementEnv) inParallel(requests ...parallelRequest) []capabilityResponse {
	responses := make([]capabilityResponse, len(requests))
	errs := make([]error, len(requests))
	start := make(chan struct{})
	var group sync.WaitGroup
	for i, request := range requests {
		group.Go(func() {
			<-start
			responses[i], errs[i] = e.sendAs(request.principal, request.method, request.path, request.body)
		})
	}
	close(start)
	group.Wait()
	for _, err := range errs {
		Expect(err).NotTo(HaveOccurred())
	}
	return responses
}

var _ = Describe("Agent service requirements concurrency", func() {
	var env *requirementEnv

	BeforeEach(func() { env = newRequirementEnv() })

	Context("when several writers change one agent at the same time", func() {
		// Scenario 4.1 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 4)
		It("should keep every accepted parallel addition", func() {
			const count = 50
			services := make([]string, count)
			names := make([]string, count)
			capabilities := make([]fixtures.AdminCapability, count)
			for i := range count {
				names[i] = fmt.Sprintf("parallel-%02d", i)
				services[i] = env.createService(names[i], names[i], "read")
				capabilities[i] = fixtures.AdminCapability{CanonicalID: names[i], ServiceID: services[i], Scopes: []string{"read"}}
			}
			group := env.send(http.MethodPost, "/api/capability-groups", fixtures.AdminCapabilityGroupBody("parallel", capabilities...))
			Expect(group.Status).To(Equal(http.StatusCreated), string(group.Body))
			env.createSet("parallel", names...)
			agentID := env.createAgent(map[string]any{
				"canonical_id": "parallel-bot", "display_name": "Parallel bot", "description": "Uses many services",
				"permission_sets": []map[string]any{{"permission_set_id": "parallel", "requirement_type": "optional"}},
			})

			requests := make([]parallelRequest, count)
			for i, service := range services {
				body := requirementFor(service, "optional", "read")
				if i%2 == 0 {
					requests[i] = parallelRequest{requirementOperator, http.MethodPost, requirementsPath(agentID), body}
				} else {
					requests[i] = parallelRequest{requirementPipeline, http.MethodPut, requirementPath(agentID, service), body}
				}
			}
			for _, resp := range env.inParallel(requests...) {
				Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			}

			stored := make([]string, 0, count)
			for _, requirement := range env.list(agentID) {
				stored = append(stored, requirement["service_id"].(string))
			}
			Expect(stored).To(ConsistOf(services))
		})

		// Scenario 4.2 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 4)
		It("should accept exactly one of two parallel additions for one service", func() {
			for range 5 {
				bodies := []map[string]any{
					requirementFor(env.jira, "optional", "read:jira-work"),
					{"service_id": "jira-prod", "requirement_type": "mandatory", "require_all_scopes": true},
				}
				responses := env.inParallel(
					parallelRequest{requirementOperator, http.MethodPost, requirementsPath(env.triageBot), bodies[0]},
					parallelRequest{"alex@example.com", http.MethodPost, requirementsPath("triage-bot"), bodies[1]},
				)

				winner := 0
				if responses[1].Status == http.StatusCreated {
					winner = 1
				}
				accepted := expectChange(responses[winner], http.StatusCreated)
				Expect(accepted.Requirement).To(HaveKeyWithValue("requirement_type", bodies[winner]["requirement_type"]))
				expectRequirementError(responses[1-winner], http.StatusConflict,
					"conflict", "the agent already has a requirement for this service")
				Expect(env.list(env.triageBot)).To(Equal(accepted.Requirements))
				Expect(accepted.Requirements).To(HaveLen(2))

				expectChange(env.remove(env.triageBot, env.jira), http.StatusOK)
			}
		})

		// Scenario 4.3 from specs/20261222-090335-agent-service-requirements/spec.md (User Story 4)
		It("should never accept two parallel changes that together break coverage", func() {
			covering := requirementSetBody("ticket-triage", "jira-triage")
			uncovering := requirementSetBody("ticket-triage", "github-triage")
			setPath := "/api/permission-sets/" + env.ticketTriage
			for range 5 {
				responses := env.inParallel(
					parallelRequest{requirementOperator, http.MethodPost, requirementsPath(env.triageBot), requirementFor(env.jira, "optional", "read:jira-work")},
					parallelRequest{requirementPipeline, http.MethodPut, setPath, uncovering},
				)

				added, uncovered := responses[0].Status == http.StatusCreated, responses[1].Status == http.StatusOK
				Expect(added).NotTo(Equal(uncovered), "requirement: %s\npermission set: %s", responses[0].Body, responses[1].Body)
				if added {
					Expect(env.list(env.triageBot)).To(HaveLen(2))
					expectChange(env.remove(env.triageBot, env.jira), http.StatusOK)
					continue
				}
				expectRequirementError(responses[0], http.StatusBadRequest, "validation failed",
					fmt.Sprintf("service_requirements reference services not covered by any permission set: [%s]", env.jira))
				Expect(env.list(env.triageBot)).To(HaveLen(1))
				restored := env.send(http.MethodPut, setPath, covering)
				Expect(restored.Status).To(Equal(http.StatusOK), string(restored.Body))
			}
		})
	})
})
