package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	extprocbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/bootstrap"
	extprocfixtures "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
	extprochelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// Journey 1 of specs/20261123-194542-decision-model-tool-approvals/spec.md with the real broker.
var _ = Describe("Tool Assessment Journey", func() {
	var (
		broker          *bootstrap.TestServer
		endpoint        *extprocbootstrap.MockDecisionEndpoint
		client          extprocv3.ExternalProcessorClient
		clientAssertion string
		subjectToken    string
		principal       string
		agentID         string
		toolURL         string
		toolCalls       *atomic.Int64
		assessmentMode  extprocconfig.AssessmentMode
		initialAnswers  []map[string]any
	)

	BeforeEach(func() {
		assessmentMode = extprocconfig.AssessmentModeGuidance
		initialAnswers = extprocfixtures.ExternalShareAnswers()
		logger := bootstrap.TestLogger(0)
		upstream := helpers.NewMockUpstreamOAuth2Server()
		DeferCleanup(upstream.Close)
		config := fixtures.OAuth2ConfigWithTokenExchange(upstream.URL())
		config.Approvals.SyncCoalesceWindow = 0

		storageFactory := bootstrap.NewStorageFactory(logger)
		storage, err := storageFactory.NewTestStorage()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = storageFactory.CloseStorage(storage) })
		application, err := bootstrap.NewServerFactory(config, logger).BuildApp(storage)
		Expect(err).NotTo(HaveOccurred())
		broker, err = bootstrap.NewEndUserTestServer(application, logger)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(broker.Close)

		ctx := context.Background()
		principal = fixtures.DefaultPrincipal().String()
		agent := fixtures.ValidAgent()
		agentID = agent.ID.String()
		service := fixtures.GitHubService()
		service.Endpoints.TokenEndpoint = upstream.URL() + "/oauth/token"
		service.Endpoints.AuthorizeEndpoint = upstream.URL() + "/oauth/authorize"
		Expect(storage.Services().Create(ctx, service)).To(Succeed())
		Expect(fixtures.SeedPlaceholderGrantData(ctx, storage, service.ID)).To(Succeed())
		Expect(storage.Agents().Create(ctx, agent)).To(Succeed())
		Expect(storage.UserGrants().Create(ctx, fixtures.ActiveGrant(principal, agent.ID, service.ID, []string{"repo", "user"}))).To(Succeed())
		Expect(storage.UserSessions().Create(ctx, fixtures.GitHubSessionForPrincipal(principal))).To(Succeed())
		machineAuth, err := helpers.NewApprovalRequestAuthFixture(upstream, agent.ID)
		Expect(err).NotTo(HaveOccurred())
		clientAssertion = machineAuth.ClientAssertion
		subjectToken = subjectTokenFor(machineAuth, principal)

		toolCalls = &atomic.Int64{}
		tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			toolCalls.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		}))
		DeferCleanup(tool.Close)
		toolURL = tool.URL

	})

	JustBeforeEach(func() {
		logger := bootstrap.TestLogger(0)
		endpoint = extprocbootstrap.NewMockDecisionEndpoint(extprocfixtures.DecisionResponse(initialAnswers))
		DeferCleanup(endpoint.Stop)
		policyPath, err := filepath.Abs("../../examples/config/assessment-policy.rego")
		Expect(err).NotTo(HaveOccurred())
		assessment := extprocfixtures.AssessmentConfig(policyPath, endpoint.URL(), assessmentMode).Authorization.Assessment
		environment, err := bootstrap.NewExtProcEnvironmentWithOptions(broker.BaseURL(), clientAssertion, policyPath, logger, bootstrap.ExtProcOptions{Assessment: assessment})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(environment.Close)
		grpcClient, connection := extprochelpers.ConnectToExtProc(environment.Address)
		DeferCleanup(func() { _ = connection.Close() })
		client = grpcClient
	})

	request := func() *extprocv3.ProcessingRequest {
		return extprochelpers.NewRequestHeaders().
			WithHeader(":method", http.MethodPost).
			WithPath("https://api.github.com").
			WithBearerToken(subjectToken).
			WithTokenExchangeMetadata(subjectToken, "https://api.github.com").
			WithHeader("Mcp-Session-Id", "0f8b6c1e-2d4a-4b7e-9c3f-5a6b7c8d9e0f").
			WithAgentgatewayProtocol("mcp").
			WithAgentgatewayMCPServer(extprocfixtures.AssessmentServer).
			BuildWithMetadata()
	}
	// shareWith sends a drive.share_file call as the gateway does: the tool gets only a call that
	// ExtProc forwards.
	shareWith := func(arguments map[string]any) *extprocv3.ProcessingResponse {
		GinkgoHelper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{
			"name": "drive.share_file", "arguments": arguments,
		}})
		Expect(err).NotTo(HaveOccurred())
		_, response := extprochelpers.SendHeadersAndBody(context.Background(), client, request(), body)
		if response.GetImmediateResponse() == nil {
			forwarded, err := http.Post(toolURL, "application/json", bytes.NewReader(body))
			Expect(err).NotTo(HaveOccurred())
			Expect(forwarded.Body.Close()).To(Succeed())
		}
		return response
	}
	share := func() *extprocv3.ProcessingResponse {
		GinkgoHelper()
		return shareWith(extprocfixtures.ShareArguments("editor", "thirdparty.example.net"))
	}
	listTools := func() {
		GinkgoHelper()
		extprochelpers.SendToolListing(context.Background(), client, request(),
			[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), bytes.TrimSpace(extprocfixtures.AssessmentListingPage1))
		extprochelpers.SendToolListing(context.Background(), client, request(),
			[]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"cursor":"page-2"}}`), bytes.TrimSpace(extprocfixtures.AssessmentListingPage2))
	}
	approvals := func() []helpers.ApprovalSummary {
		GinkgoHelper()
		sync := approvalJourneySync(broker, clientAssertion)
		Expect(sync.Data.Pairs).To(HaveLen(1))
		Expect(sync.Data.Pairs[0].AgentID).To(Equal(agentID))
		return sync.Data.Pairs[0].Approvals
	}
	// requestApproval follows the steps 4 to 9 and returns the approval that Alice opens.
	requestApproval := func() helpers.ApprovalRecord {
		GinkgoHelper()
		listTools()
		approvalURL := approvalJourneyElicitationURL(share())
		Expect(endpoint.Requests()).To(HaveLen(1))
		Expect(toolCalls.Load()).To(BeZero())

		stored := approvals()
		Expect(stored).To(HaveLen(1))
		detail := approvalJourneyDetail(broker, stored[0].ID, principal).Data
		Expect(detail.ApprovalURL).To(Equal(approvalURL))
		Expect(detail.Status).To(Equal("pending"))
		Expect(detail.ToolName).To(Equal("drive.share_file"))
		Expect(detail.Arguments).To(Equal(extprocfixtures.ShareArguments("editor", "thirdparty.example.net")))
		Expect(detail.RiskLevel).To(Equal("critical"))
		Expect(detail.Description).To(Equal("Share a Drive file with a party outside the organization"))
		return detail
	}

	// US1.1, Journey 1.
	It("shows the assessed share to the approver and denies it permanently", func() {
		approval := requestApproval()

		response, err := postJSON(broker, "/api/approvals/"+approval.ID+"/deny", principal, helpers.DenyRequest{Persistence: "permanent"})
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(http.StatusOK))
		Expect(decodeJSON[helpers.DenyResponse](response).Data.ID).To(Equal(approval.ID))

		retried := share()
		Expect(extprochelpers.ExtractImmediateResponseStatus(retried)).To(Equal(uint32(http.StatusForbidden)))
		Expect(extprochelpers.ExtractImmediateResponseBody(retried)).To(ContainSubstring("tool permanently denied"))
		Expect(endpoint.Requests()).To(HaveLen(1))
		Expect(approvals()).To(HaveLen(1))
		Expect(toolCalls.Load()).To(BeZero())
	})

	// US1.1, FR-042.
	It("lets the assessed share proceed one time after an approval", func() {
		approval := requestApproval()

		response, err := postJSON(broker, "/api/approvals/"+approval.ID+"/approve", principal, helpers.ApproveRequest{Persistence: "once"})
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(http.StatusOK))
		Expect(decodeJSON[helpers.ApproveResponse](response).Data.Persistence).To(Equal("once"))

		Eventually(share, 5*time.Second, 50*time.Millisecond).Should(extprochelpers.BeForwardedRequestBody())
		Expect(toolCalls.Load()).To(Equal(int64(1)))
		Expect(approvalJourneyDetail(broker, approval.ID, principal).Data.Consumed).To(BeTrue())

		Expect(approvalJourneyElicitationURL(share())).NotTo(Equal(approval.ApprovalURL))
		Expect(toolCalls.Load()).To(Equal(int64(1)))
		pending := 0
		for _, stored := range approvals() {
			if stored.ID != approval.ID {
				Expect(stored.Status).To(Equal("pending"))
				pending++
			}
		}
		Expect(pending).To(Equal(1))
	})

	Context("in auto_approve mode", func() {
		BeforeEach(func() {
			assessmentMode = extprocconfig.AssessmentModeAutoApprove
			initialAnswers = extprocfixtures.InternalShareAnswers()
		})

		// US4.1, US4.4, FR-064, Journey 2 from specs/20261123-194542-decision-model-tool-approvals/spec.md.
		It("auto-approves an internal share and keeps a non-permanently denied identical call for a person", func() {
			listTools()

			By("automatically forwarding an internal reader share without creating a broker approval")
			internal := extprocfixtures.ShareArguments("reader", "example.com")
			Expect(shareWith(internal)).To(extprochelpers.BeForwardedRequestBody())
			Expect(endpoint.Requests()).To(HaveLen(1))
			Expect(toolCalls.Load()).To(Equal(int64(1)))
			Expect(approvalJourneySync(broker, clientAssertion).Data.Pairs).To(BeEmpty())

			By("recording a non-permanent denial of an internal reader share in the real broker")
			deniedArgs := extprocfixtures.ShareArguments("reader", "example.com")
			deniedArgs["file_id"] = "denied-file"
			endpoint.Respond(http.StatusServiceUnavailable, "")
			firstURL := approvalJourneyElicitationURL(shareWith(deniedArgs))
			Expect(toolCalls.Load()).To(Equal(int64(1)))
			stored := approvals()
			Expect(stored).To(HaveLen(1))
			firstID := stored[0].ID
			Expect(approvalJourneyDetail(broker, firstID, principal).Data.ApprovalURL).To(Equal(firstURL))

			denyResponse, err := postJSON(broker, "/api/approvals/"+firstID+"/deny", principal, helpers.DenyRequest{})
			Expect(err).NotTo(HaveOccurred())
			Expect(denyResponse.StatusCode).To(Equal(http.StatusOK))
			denied := decodeJSON[helpers.DenyResponse](denyResponse)
			Expect(denied.Data.ID).To(Equal(firstID))
			Expect(denied.Data.Persistence).To(BeNil())

			By("waiting for Alice when the identical denied call is resent")
			endpoint.Respond(http.StatusOK, extprocfixtures.DecisionResponse(extprocfixtures.InternalShareAnswers()))
			retryURL := approvalJourneyElicitationURL(shareWith(deniedArgs))
			Expect(retryURL).NotTo(Equal(firstURL))
			Expect(toolCalls.Load()).To(Equal(int64(1)))

			var retryID string
			for _, summary := range approvals() {
				if summary.ID != firstID {
					retryID = summary.ID
				}
			}
			Expect(retryID).NotTo(BeEmpty())
			retryDetail := approvalJourneyDetail(broker, retryID, principal).Data
			Expect(retryDetail.Status).To(Equal("pending"))
			Expect(retryDetail.ApprovalURL).To(Equal(retryURL))
			Expect(retryDetail.RiskLevel).To(Equal("low"))
			Expect(retryDetail.Description).To(Equal("Share a Drive file inside the organization"))
			Expect(retryDetail.Arguments).To(Equal(deniedArgs))

			By("automatically forwarding the same share for a different file")
			otherArgs := extprocfixtures.ShareArguments("reader", "example.com")
			otherArgs["file_id"] = "other-file"
			Expect(shareWith(otherArgs)).To(extprochelpers.BeForwardedRequestBody())
			Expect(toolCalls.Load()).To(Equal(int64(2)))
		})
	})
})
