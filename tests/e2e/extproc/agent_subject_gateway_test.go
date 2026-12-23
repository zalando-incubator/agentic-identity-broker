// This file covers User Story 3 (Scenarios 3.1–3.7) of
// specs/20261218-123735-agent-token-exchange/spec.md. The production ExtProc composition runs
// in-process with the policy bundle of the spec's shared setup. A broker double answers the
// exchange, the delegation check and the approval API with the bodies of the End-User API 3.1.0
// contract; the broker's own answers are covered by the broker suite's Scenarios 1.x and 2.x.
package extproc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
)

// agentSubjectGateway is one ExtProc instance with its recorded policy inputs.
type agentSubjectGateway struct {
	client extprocv3.ExternalProcessorClient
	policy *bootstrap.RecordingAuthorizer
}

// agentSubjectCall is the outcome of one request: the forwarded Authorization value, or the
// immediate response that refused it.
type agentSubjectCall struct {
	forwarded string
	refusal   *extprocv3.ProcessingResponse
}

func startAgentSubjectGateway(broker *bootstrap.ContractBroker, grantContext bool) *agentSubjectGateway {
	cfg := opaEnabledConfig(policyPath("agent_subject_category.rego"))
	cfg.ToolApprovals = extprocconfig.ToolApprovalsConfig{
		Enabled: true, LongPollTimeoutSeconds: 1, ApprovalCacheIdleTTL: 5 * time.Minute, RequestTimeout: 5 * time.Second, MaxStaleness: 10 * time.Second,
	}
	if grantContext {
		cfg.GrantContext = extprocconfig.GrantContextConfig{Enabled: true, RequestTimeout: 2 * time.Second, MaxStaleness: time.Minute}
	}
	env := bootstrap.NewTestEnvironment(cfg, opaLogger)
	recorder, err := env.StartAgainstBroker(broker.URL())
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(env.Stop)
	client, conn := env.NewExtProcClient()
	DeferCleanup(conn.Close)
	return &agentSubjectGateway{client: client, policy: recorder}
}

// toolCall sends an MCP tools/call for the tool with the subject token.
func (g *agentSubjectGateway) toolCall(subjectToken, tool string) agentSubjectCall {
	headers := helpers.NewRequestHeaders().
		WithTokenExchangeMetadata(subjectToken, fixtures.AgentSubjectResource).
		WithHeader(":method", http.MethodPost).
		WithAgentgatewayProtocol("mcp").
		BuildWithMetadata()
	headersResp, bodyResp := helpers.SendHeadersAndBody(context.Background(), g.client, headers,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`"}}`))
	if _, immediate := headersResp.Response.(*extprocv3.ProcessingResponse_ImmediateResponse); immediate {
		return agentSubjectCall{refusal: headersResp}
	}
	if _, immediate := bodyResp.Response.(*extprocv3.ProcessingResponse_ImmediateResponse); immediate {
		return agentSubjectCall{refusal: bodyResp}
	}
	Expect(bodyResp.GetRequestBody()).NotTo(BeNil())
	return agentSubjectCall{forwarded: helpers.ExtractMutatedAuthorizationHeader(headersResp)}
}

// headerOnly sends the session stream's header-only GET.
func (g *agentSubjectGateway) headerOnly(subjectToken string) agentSubjectCall {
	request := helpers.NewRequestHeaders().
		WithTokenExchangeMetadata(subjectToken, fixtures.AgentSubjectResource).
		WithHeader(":method", http.MethodGet).
		WithAgentgatewayProtocol("mcp").
		WithEndOfStream(true).
		BuildWithMetadata()
	response := helpers.SendRequestHeaders(context.Background(), g.client, request)
	if _, immediate := response.Response.(*extprocv3.ProcessingResponse_ImmediateResponse); immediate {
		return agentSubjectCall{refusal: response}
	}
	return agentSubjectCall{forwarded: helpers.ExtractMutatedAuthorizationHeader(response)}
}

// lastContext returns the policy input's context of the latest evaluation.
func (g *agentSubjectGateway) lastContext() map[string]any {
	contexts := g.policy.Contexts()
	Expect(contexts).NotTo(BeEmpty(), "the policy was evaluated")
	return contexts[len(contexts)-1]
}

func expectForwarded(call agentSubjectCall, token string) {
	Expect(call.refusal).To(BeNil(), func() string {
		return "refused with " + helpers.ExtractImmediateResponseBody(call.refusal)
	})
	Expect(call.forwarded).To(Equal("Bearer " + token))
}

// expectAccessDenied asserts a 403 access_denied refusal with the description, without a consent
// link or a re-authentication challenge, and that nothing was forwarded.
func expectAccessDenied(call agentSubjectCall, description string) {
	Expect(call.refusal).NotTo(BeNil(), "the request was forwarded with %q", call.forwarded)
	Expect(fact("refusal_status", helpers.ExtractImmediateResponseStatus(call.refusal))).To(Equal(uint32(http.StatusForbidden)), helpers.ExtractImmediateResponseBody(call.refusal))
	var body map[string]any
	Expect(json.Unmarshal([]byte(helpers.ExtractImmediateResponseBody(call.refusal)), &body)).To(Succeed())
	Expect(body).To(HaveLen(2))
	Expect(fact("refusal_error", body["error"])).To(Equal("access_denied"))
	Expect(body["error_description"]).To(Equal(description))
	Expect(fact("refusal_challenge", helpers.ExtractImmediateResponseHeader(call.refusal, "www-authenticate"))).To(BeEmpty())
}

var _ = Describe("Agent-subject gateway decisions", func() {
	var (
		broker   *bootstrap.ContractBroker
		enabled  *agentSubjectGateway
		disabled *agentSubjectGateway
	)

	BeforeEach(func() {
		broker = bootstrap.NewContractBroker()
		DeferCleanup(broker.Stop)
		broker.SetEvaluation(fixtures.AgentSubjectTriageSelfToken, fixtures.AgentSubjectPermitReply(fixtures.AgentSubjectTriageID, 1, 60))
		broker.SetExchange(fixtures.AgentSubjectTriageSelfToken, fixtures.AgentSubjectExchangeReply(fixtures.AgentSubjectTriageID, fixtures.AgentSubjectTriageJWT))
		broker.SetEvaluation(fixtures.AgentSubjectPlannerSelfToken, fixtures.AgentSubjectPermitReply(fixtures.AgentSubjectPlannerID, 1, 60))
		broker.SetExchange(fixtures.AgentSubjectPlannerSelfToken, fixtures.AgentSubjectExchangeReply(fixtures.AgentSubjectPlannerID, fixtures.AgentSubjectPlannerJWT))
		broker.SetEvaluation(fixtures.AgentSubjectHumanToken, fixtures.AgentSubjectHumanPermitReply())
		broker.SetExchange(fixtures.AgentSubjectHumanToken, fixtures.AgentSubjectHumanExchangeReply())
		enabled = startAgentSubjectGateway(broker, true)
		disabled = startAgentSubjectGateway(broker, false)
	})

	Context("with grant context enabled", func() {
		// Scenario 3.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("decides by subject category and capability with grant context enabled and forwards the stored JWT", example("gateway-policy-authorization.agent-subject.capability"), func() {
			expectForwarded(enabled.toolCall(fixtures.AgentSubjectTriageSelfToken, "issues.triage_queue"), fixtures.AgentSubjectTriageJWT)
			input := enabled.lastContext()
			Expect(fact("subject_category", input["subject_category"])).To(Equal("agent"))
			Expect(input["agent"]).To(HaveKeyWithValue("id", fixtures.AgentSubjectTriageID))
			_, hasPrincipal := input["principal"]
			Expect(fact("has_principal", hasPrincipal)).To(BeFalse())
			Expect(fact("granted_capabilities", input["granted_capabilities"])).To(Equal([]any{map[string]any{"id": fixtures.AgentSubjectReadCapabilityID, "canonical_id": "platform-read"}}))

			expectAccessDenied(enabled.toolCall(fixtures.AgentSubjectTriageSelfToken, "issues.close"), fixtures.AgentSubjectPolicyDenial)
		})

		// Scenario 3.5 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("forwards nothing when the check permits and the exchange refuses an expired account", example("gateway-token-exchange.agent-subject.account-not-ready"), func() {
			broker.SetExchange(fixtures.AgentSubjectTriageSelfToken, fixtures.AgentSubjectRefusalReply("the linked service account is not ready"))

			expectAccessDenied(enabled.toolCall(fixtures.AgentSubjectTriageSelfToken, "issues.list"), "the linked service account is not ready")
			Expect(fact("evaluations", broker.EvaluationCount(fixtures.AgentSubjectTriageSelfToken))).To(Equal(1), "the check permits")
			Expect(broker.ExchangeCount(fixtures.AgentSubjectTriageSelfToken)).To(BeNumerically(">=", 1), "the exchange refuses")
		})

		// Scenario 3.6 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("does not reuse an exchange result bound to an earlier grant revision", example("gateway-token-exchange.agent-subject.grant-revision"), func() {
			broker.SetEvaluation(fixtures.AgentSubjectPlannerSelfToken, fixtures.AgentSubjectPermitReply(fixtures.AgentSubjectPlannerID, 1, 1))
			expectForwarded(enabled.toolCall(fixtures.AgentSubjectPlannerSelfToken, "issues.list"), fixtures.AgentSubjectPlannerJWT)
			forwardedAt := time.Now()
			Expect(fact("exchanges_before_rewrite", broker.ExchangeCount(fixtures.AgentSubjectPlannerSelfToken))).To(Equal(1))

			broker.SetEvaluation(fixtures.AgentSubjectPlannerSelfToken, fixtures.AgentSubjectPermitReply(fixtures.AgentSubjectPlannerID, 2, 1))
			Eventually(func() time.Duration { return time.Since(forwardedAt) }, 3*time.Second, 25*time.Millisecond).
				Should(BeNumerically(">", 1100*time.Millisecond), "the permit's freshness lapses")

			expectForwarded(enabled.toolCall(fixtures.AgentSubjectPlannerSelfToken, "issues.list"), fixtures.AgentSubjectPlannerJWT)
			Expect(fact("evaluations", broker.EvaluationCount(fixtures.AgentSubjectPlannerSelfToken))).To(Equal(2))
			Expect(fact("exchanges_after_rewrite", broker.ExchangeCount(fixtures.AgentSubjectPlannerSelfToken))).To(Equal(2), "the result bound to grant version 1 is not reused for version 2")
			Expect(enabled.lastContext()["grant"]).To(HaveKeyWithValue("id", fixtures.AgentSubjectPlannerGrantID))
		})

		// Scenario 3.7 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("refuses a tool that requires approval for an agent and creates no approval", example("gateway-policy-authorization.agent-subject.no-approval"), func() {
			expectAccessDenied(enabled.toolCall(fixtures.AgentSubjectPlannerSelfToken, "issues.delete"), "approval identity unavailable")
			input := enabled.lastContext()
			Expect(fact("subject_category", input["subject_category"])).To(Equal("agent"))
			Expect(input).NotTo(HaveKey("principal"))
			Expect(fact("approvals_created", broker.ApprovalCreateCount())).To(BeZero())
		})
	})

	Context("with grant context disabled", func() {
		// Scenario 3.2 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("passes subject category from the exchange response with grant context disabled and none on a header-only request", example("gateway-policy-authorization.agent-subject.resolver-off"), func() {
			expectForwarded(disabled.toolCall(fixtures.AgentSubjectPlannerSelfToken, "issues.triage_queue"), fixtures.AgentSubjectPlannerJWT)
			input := disabled.lastContext()
			Expect(fact("subject_category", input["subject_category"])).To(Equal("agent"))
			Expect(fact("granted_permission_sets_available", input["granted_permission_sets_available"])).To(BeTrue())
			Expect(input).To(HaveKeyWithValue("granted_permission_sets", fixtures.AgentSubjectGrantedPermissionSets(fixtures.AgentSubjectPlannerID)))
			Expect(input).NotTo(HaveKey("principal"))

			disabled.policy.Reset()
			expectForwarded(disabled.headerOnly(fixtures.AgentSubjectPlannerSelfToken), fixtures.AgentSubjectPlannerJWT)
			_, hasCategory := disabled.lastContext()["subject_category"]
			Expect(fact("header_only_has_subject_category", hasCategory)).To(BeFalse(), "the policy runs before the exchange")
		})
	})

	Context("in both gateway modes", func() {
		BeforeEach(func() {
			broker.SetEvaluation(fixtures.AgentSubjectUngrantedSelfToken, fixtures.AgentSubjectDenialReply("grant_missing"))
			broker.SetExchange(fixtures.AgentSubjectUngrantedSelfToken, fixtures.AgentSubjectRefusalReply("the agent holds no grant for its own use"))
		})

		// Scenario 3.3 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("answers 403 access_denied without consent link or challenge for an agent without a grant in both modes", example("gateway-token-exchange.agent-subject.no-grant"), func() {
			expectAccessDenied(enabled.toolCall(fixtures.AgentSubjectUngrantedSelfToken, "issues.list"), "delegation denied: grant_missing")
			expectAccessDenied(disabled.toolCall(fixtures.AgentSubjectUngrantedSelfToken, "issues.list"), "the agent holds no grant for its own use")
		})

		// Scenario 3.4 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("keeps a human request unchanged apart from subject category human in both modes", example("gateway-policy-authorization.agent-subject.human-unchanged"), func() {
			expectForwarded(enabled.toolCall(fixtures.AgentSubjectHumanToken, "issues.close"), fixtures.AgentSubjectHumanSession)
			input := enabled.lastContext()
			Expect(fact("subject_category", input["subject_category"])).To(Equal("human"))
			Expect(fact("principal", input["principal"])).To(Equal(fixtures.AgentSubjectHuman))
			Expect(input["agent"]).To(HaveKeyWithValue("id", fixtures.AgentSubjectPlannerID))
			Expect(input["grant"]).To(HaveKeyWithValue("id", fixtures.AgentSubjectHumanGrantID))

			expectForwarded(disabled.toolCall(fixtures.AgentSubjectHumanToken, "issues.close"), fixtures.AgentSubjectHumanSession)
			input = disabled.lastContext()
			Expect(fact("subject_category", input["subject_category"])).To(Equal("human"))
			Expect(input).To(HaveKeyWithValue("granted_permission_sets", fixtures.AgentSubjectGrantedPermissionSets(fixtures.AgentSubjectPlannerID)))
			Expect(fact("resolver_off_members", len(input))).To(Equal(3), "granted_permission_sets_available, granted_permission_sets and subject_category")
		})
	})
})
