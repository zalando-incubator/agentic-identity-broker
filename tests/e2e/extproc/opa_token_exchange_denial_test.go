package extproc_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	brokerbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	brokerfixtures "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("OPA token-exchange authorization consumer", func() {
	type denialVariant struct {
		name                       string
		body, grant, exchangeAllow bool
		broker                     *bootstrap.OPABroker
		environment                *bootstrap.TestEnvironment
	}
	var variants []denialVariant

	BeforeEach(func(ctx SpecContext) {
		logger := brokerbootstrap.TestLogger(slog.LevelDebug)
		dir, err := os.MkdirTemp("", "extproc-policy-denial-")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(os.RemoveAll(dir)).To(Succeed()) })
		policyPath := filepath.Join(dir, "local.rego")
		Expect(os.WriteFile(policyPath, []byte(`package aib.extproc.authz
import rego.v1
result := {"action":"approval_required"}
`), 0o600)).To(Succeed())
		variants = nil
		for _, body := range []bool{false, true} {
			for _, grant := range []bool{true, false} {
				for _, exchangeAllow := range []bool{true, false} {
					broker, err := bootstrap.NewOPABroker(ctx, logger)
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { Expect(broker.Close()).To(Succeed()) })
					broker.WaitForExchange = body
					Expect(broker.Start(ctx, logger, grant, exchangeAllow)).To(Succeed())
					config := fixtures.DefaultConfig()
					config.Authorization = extprocconfig.AuthorizationConfig{
						Enabled: true, Policy: extprocconfig.PolicyConfig{Path: policyPath, Package: "aib.extproc.authz", Decision: "result"},
						DefaultDecision: "deny", EvaluationTimeout: time.Second, MaxBodySize: 1024 * 1024,
					}
					config.GrantContext = extprocconfig.GrantContextConfig{Enabled: true, PolicyDecisionPoint: broker.URL, RequestTimeout: 5 * time.Second, MaxStaleness: time.Minute}
					config.ToolApprovals = extprocconfig.ToolApprovalsConfig{Enabled: true, LongPollTimeoutSeconds: 30, ApprovalCacheIdleTTL: time.Minute, RequestTimeout: time.Second, MaxStaleness: time.Minute}
					environment := bootstrap.NewTestEnvironment(config, logger)
					DeferCleanup(environment.Stop)
					Expect(environment.StartWithRealBroker(broker.URL, broker.Assertion)).To(Succeed())
					variants = append(variants, denialVariant{name: fmt.Sprintf("body=%t grant=%t exchange_allow=%t", body, grant, exchangeAllow), body: body, grant: grant, exchangeAllow: exchangeAllow, broker: broker, environment: environment})
				}
			}
		}
	})

	Context("Story 2", func() {
		// Scenario 2.6 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("terminates header and body requests on uncached broker policy denial without consent or downstream controls", example("gateway-token-exchange.policy-denial.terminal"), func(ctx SpecContext) {
			for _, variant := range variants {
				By(variant.name)
				environment, broker := variant.environment, variant.broker
				client, connection := environment.NewExtProcClient()
				DeferCleanup(func() { Expect(connection.Close()).To(Succeed()) })
				for attempt := 1; attempt <= 2; attempt++ {
					headers := helpers.NewRequestHeaders().WithPath("/").WithBearerToken(broker.Subject).
						WithAgentgatewayProtocol("mcp").WithTokenExchangeMetadata(broker.Subject, brokerfixtures.OPACallerPolicyResource).
						WithEndOfStream(!variant.body)
					var response *extprocv3.ProcessingResponse
					if variant.body {
						request := headers.WithHeader(":method", "POST").WithHeader("content-type", "application/json").BuildWithMetadata()
						first, second := helpers.SendHeadersAndBody(ctx, client, request, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inventory.read","arguments":{}}}`))
						Expect(helpers.ExtractMutatedAuthorizationHeader(first)).To(BeEmpty())
						Expect(second).To(BeNil(), "denial terminates at headers without buffering, local policy, or body forwarding")
						response = first
					} else {
						response = helpers.SendRequestHeaders(ctx, client, headers.BuildWithMetadata())
					}
					Expect(fact("status", helpers.ExtractImmediateResponseStatus(response))).To(Equal(uint32(http.StatusForbidden)), "response: %s; evaluations: %+v", helpers.ExtractImmediateResponseBody(response), broker.Responses("/access/v1/evaluation"))
					var body map[string]any
					Expect(json.Unmarshal([]byte(helpers.ExtractImmediateResponseBody(response)), &body)).To(Succeed())
					Expect(fact("body", body)).To(Equal(map[string]any{"error": "access_denied", "error_description": brokerfixtures.OPACallerPolicyDeniedDescription}))
					Expect(helpers.ExtractImmediateResponseHeader(response, "Content-Type")).To(Equal("application/json"))
					Expect(fact("cache_control", helpers.ExtractImmediateResponseHeader(response, "Cache-Control"))).To(Equal("no-store"))
					Expect(fact("challenge", helpers.ExtractImmediateResponseHeader(response, "WWW-Authenticate"))).To(BeEmpty())
					Expect(helpers.ExtractImmediateResponseHeader(response, "Location")).To(BeEmpty())
					Expect(fact("authorization_header", helpers.ExtractMutatedAuthorizationHeader(response))).To(BeEmpty())
					Expect(broker.Count("/access/v1/evaluation")).To(Equal(attempt), "denial must never enter the permit cache or stale fallback")
					evaluations := broker.Responses("/access/v1/evaluation")
					Expect(evaluations).To(HaveLen(attempt))
					Expect(evaluations[attempt-1].StatusCode).To(Equal(http.StatusOK))
					Expect(evaluations[attempt-1].Body).To(Equal(map[string]any{"decision": false, "context": map[string]any{"subject_category": "human", "reason_admin": map[string]any{"code": "client_policy_denied"}}}))
					Expect(fact("local_policy_calls", environment.PolicyCallCount())).To(BeZero())
					Expect(environment.MockApprovalBroker.TargetedReadCount()).To(BeZero())
					Expect(fact("approvals_created", environment.MockApprovalBroker.CreateCount())).To(BeZero())
					Expect(environment.MockApprovalBroker.ConsumeCount()).To(BeZero())
					Expect(broker.Count("/api/approvals")).To(BeZero())
					Expect(broker.Upstream.GetTokenRequests()).To(BeEmpty(), "no provider token fetch or refresh")
					if variant.body {
						Expect(broker.Count("/oauth2/token")).To(BeNumerically(">=", 1), "body path completes concurrent exchange without overriding policy denial")
						exchanges := broker.Responses("/oauth2/token")
						Expect(exchanges).NotTo(BeEmpty())
						if variant.grant && variant.exchangeAllow {
							Expect(exchanges[0].StatusCode).To(Equal(http.StatusOK))
							Expect(exchanges[0].Body["access_token"]).To(Equal(brokerfixtures.OPACallerPolicySyntheticProviderValue))
						} else {
							Expect(exchanges[0].StatusCode).To(Equal(http.StatusForbidden))
							Expect(exchanges[0].Body["error"]).To(Equal("access_denied"))
							if variant.exchangeAllow {
								Expect(exchanges[0].Body["error_uri"]).To(Equal(broker.URL + "/agents/" + brokerfixtures.OPACallerPolicyAgentID))
							} else {
								Expect(exchanges[0].Body).NotTo(HaveKey("error_uri"))
							}
						}
					} else {
						Expect(broker.Count("/oauth2/token")).To(BeZero(), "header path denies before exchange")
					}
				}
			}
		})
	})
})
