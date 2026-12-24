package e2e_test

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	extprochelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

// This file runs User Story 3 of specs/20261218-123735-agent-token-exchange/spec.md against the
// production broker and the production ExtProc composition, with grant context enabled. The
// contract-level gateway specs in tests/e2e/extproc cover the remaining modes.
var _ = Describe("Agent-subject gateway journey with the real broker", func() {
	var (
		broker *agentSubjectBroker
		client extprocv3.ExternalProcessorClient
		self   string
	)

	BeforeEach(func() {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		broker = newAgentSubjectBrokerOn(listener, nil)
		policyPath, err := filepath.Abs(filepath.Join("fixtures/policies", "agent_subject_real_broker.rego"))
		Expect(err).NotTo(HaveOccurred())
		options := bootstrap.ExtProcOptions{DisableToolApprovals: true, GrantContext: extprocconfig.GrantContextConfig{
			Enabled: true, RequestTimeout: 2 * time.Second, MaxStaleness: 2 * time.Second,
		}}
		env, err := bootstrap.NewExtProcEnvironmentWithOptions(broker.Enduser.BaseURL(), broker.Assertion, policyPath, bootstrap.TestLogger(0), options)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(env.Close)
		var conn *grpc.ClientConn
		client, conn = extprochelpers.ConnectToExtProc(env.Address)
		DeferCleanup(func() { _ = conn.Close() })
		self = broker.ClientCredentialsToken(broker.Cast.TriageID)
	})

	toolCall := func(agentID, grantID string) (*extprocv3.ProcessingResponse, *extprocv3.ProcessingResponse) {
		request := extprochelpers.NewRequestHeaders().
			WithHeader(":method", http.MethodPost).
			WithPath(fixtures.AgentSubjectPlatformResource).
			WithTokenExchangeMetadata(self, fixtures.AgentSubjectPlatformResource).
			WithHeader("Mcp-Session-Id", "agent-journey").
			WithHeader("x-expected-agent", agentID).
			WithHeader("x-expected-grant", grantID).
			WithAgentgatewayProtocol("mcp").
			WithEndOfStream(false).
			BuildWithMetadata()
		body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"issues.list"}}`)
		return extprochelpers.SendHeadersAndBody(context.Background(), client, request, body)
	}
	expectStoredJWTForwarded := func(headersResp, bodyResp *extprocv3.ProcessingResponse) {
		Expect(extprochelpers.ExtractImmediateResponseStatus(headersResp)).To(BeZero(), extprochelpers.ExtractImmediateResponseBody(headersResp))
		Expect(bodyResp.GetRequestBody()).NotTo(BeNil(), "the call is forwarded: %v", bodyResp)
		Expect(extprochelpers.ExtractMutatedAuthorizationHeader(headersResp)).To(Equal("Bearer " + broker.Cast.TriageJWT))
	}

	Context("with grant context enabled", func() {
		// Scenario 3.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("passes the broker's agent permit to the policy and forwards the stored JWT of the linked account", example("gateway-token-exchange.agent-subject.stored-jwt"), example("gateway-policy-authorization.agent-subject.broker-permit"), func() {
			triage := broker.Cast.TriageID.String()
			grantID, _ := broker.GrantRevision(broker.Cast.TriageID)
			expectStoredJWTForwarded(toolCall(triage, grantID))
			Expect(fact("broker_exchanges", len(broker.Records("token_exchange.token.exchanged")))).To(Equal(1))

			headersResp, bodyResp := toolCall(broker.Cast.PlannerID.String(), grantID)
			Expect(extprochelpers.ExtractImmediateResponseStatus(headersResp)).To(BeZero(), "the policy decides in the body phase")
			Expect(fact("other_agent_status", extprochelpers.ExtractImmediateResponseStatus(bodyResp))).To(Equal(uint32(http.StatusForbidden)),
				"the policy sees the agent of the broker's permit, not one a request names")
		})

		// Scenario 3.6 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 3)
		It("exchanges again after an administrator rewrites the agent grant instead of reusing the earlier result", example("gateway-token-exchange.agent-subject.grant-rewritten"), func() {
			triage := broker.Cast.TriageID.String()
			grantID, before := broker.GrantRevision(broker.Cast.TriageID)
			expectStoredJWTForwarded(toolCall(triage, grantID))
			Expect(fact("broker_exchanges_before_rewrite", len(broker.Records("token_exchange.token.exchanged")))).To(Equal(1))

			rewritten := broker.Cast.TriageGrant()
			validUntil := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
			rewritten.ValidUntil = &validUntil
			broker.PutGrant(broker.Cast.TriageID, rewritten)
			sameGrant, after := broker.GrantRevision(broker.Cast.TriageID)
			Expect(sameGrant).To(Equal(grantID))
			Expect(after).To(BeNumerically(">", before), "the rewrite is a new Grant Revision of the same grant")

			Eventually(func(g Gomega) {
				headersResp, bodyResp := toolCall(triage, grantID)
				g.Expect(extprochelpers.ExtractMutatedAuthorizationHeader(headersResp)).To(Equal("Bearer " + broker.Cast.TriageJWT))
				g.Expect(bodyResp.GetRequestBody()).NotTo(BeNil())
				g.Expect(broker.Records("token_exchange.token.exchanged")).To(HaveLen(2))
			}, 6*time.Second, 250*time.Millisecond).Should(Succeed(),
				"once the earlier permit's freshness lapses, the permit of the new revision does not reuse the earlier result")
		})
	})
})
