// Step 8 of specs/20261123-194542-decision-model-tool-approvals/quickstart.md: assessed calls
// through a real agentgateway container. These cases are not acceptance scenarios.
package extproc_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	mcpserver "github.com/mark3labs/mcp-go/server"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/testcontainers/testcontainers-go"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
)

func assessedToolSection(assessed string) any {
	GinkgoHelper()
	var sections map[string]any
	Expect(json.Unmarshal([]byte(assessed), &sections)).To(Succeed())
	return sections["tool"]
}

func gatewayApprovalURL(body []byte) string {
	GinkgoHelper()
	var response struct {
		Error struct {
			Code int `json:"code"`
			Data struct {
				Elicitations []struct {
					URL string `json:"url"`
				} `json:"elicitations"`
			} `json:"data"`
		} `json:"error"`
	}
	Expect(json.Unmarshal(body, &response)).To(Succeed(), "body: %s", body)
	Expect(response.Error.Code).To(Equal(-32042), "body: %s", body)
	Expect(response.Error.Data.Elicitations).To(HaveLen(1))
	return response.Error.Data.Elicitations[0].URL
}

var _ = Describe("Assessed tool calls through agentgateway", Ordered, ContinueOnFailure, Label("docker"), func() {
	var (
		e           *assessmentEnvironment
		drive       *verifyUpstreamRecorder
		container   testcontainers.Container
		gatewayPort string
		token       string
	)

	BeforeAll(func() {
		_, dockerErr := testcontainers.ProviderDocker.GetProvider()
		Expect(dockerErr).NotTo(HaveOccurred(), "assessed calls through agentgateway require a container runtime")

		jwtFixture, err := fixtures.NewRS256JWTFixture(opaAgentgwJWTIssuer, opaAgentgwJWTAudience)
		Expect(err).NotTo(HaveOccurred())
		token, err = jwtFixture.MintToken("assessed-gateway-subject", time.Now().Add(30*time.Minute))
		Expect(err).NotTo(HaveOccurred())

		drivePort, recorder, server := verifyStartMCPServer(func(s *mcpserver.MCPServer) {
			s.AddTool(verifyShareFileTool(), verifyTextResult("shared"))
		})
		drive = recorder
		DeferCleanup(server.Close)

		e = startAssessmentEnvironment(extprocconfig.AssessmentModeAutoApprove, func(cfg *extprocconfig.Config) {
			// The start of the container can take longer than the default of the fixture.
			cfg.ToolApprovals.MaxStaleness = 10 * time.Minute
		})
		DeferCleanup(e.stop)
		_, port, err := net.SplitHostPort(e.env.GRPCAddress())
		Expect(err).NotTo(HaveOccurred())
		extprocPort, err := strconv.Atoi(port)
		Expect(err).NotTo(HaveOccurred())

		setupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		configYAML := "binds:\n" + verifyListenerYAML(verifySingleTargetPort, fixtures.AssessmentServer, verifyTargetYAML("drive", drivePort), extprocPort, jwtFixture)
		container = verifyStartGateway(setupCtx, []string{verifySingleTargetPort}, extprocPort, []int{drivePort}, configYAML, jwtFixture.JWKSJSON())
		DeferCleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = container.Terminate(cleanupCtx)
		})
		mapped, err := container.MappedPort(setupCtx, verifySingleTargetPort)
		Expect(err).NotTo(HaveOccurred())
		gatewayPort = mapped.Port()
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() || container == nil {
			return
		}
		logs, err := container.Logs(context.Background())
		if err != nil {
			GinkgoWriter.Println(err)
			return
		}
		defer logs.Close() //nolint:errcheck // test cleanup
		data, _ := io.ReadAll(logs)
		GinkgoWriter.Println(string(data))
	})

	for _, protocol := range []string{verifyLegacyProtocol, verifyModernProtocol} {
		listedClient := func(ctx context.Context) *verifyMCPClient {
			GinkgoHelper()
			client := verifyConnect(ctx, gatewayPort, token, protocol)
			id := "assessed-list-" + protocol
			listed := client.call(ctx, id, "tools/list", nil, nil)
			Expect(listed.status).To(Equal(http.StatusOK), "tools/list must succeed: %s", listed.body)
			Expect(verifyToolNames(verifyJSONRPCResult(listed.headers.Get("Content-Type"), listed.body, id))).To(ConsistOf("drive.share_file"))
			return client
		}

		It("assesses an external share with the listed definition and keeps it for a person (MCP "+protocol+")", NodeTimeout(time.Minute), func(ctx SpecContext) {
			e.answer(fixtures.ExternalShareAnswers())
			client := listedClient(ctx)
			decisions, creates, calls := len(e.endpoint.Requests()), len(e.creates()), len(drive.withMethod("tools/call"))
			arguments := fixtures.ShareArguments("editor", externalDomain)
			arguments["file_id"] = "external-" + protocol

			called := client.call(ctx, "assessed-external-"+protocol, "tools/call", map[string]any{"name": "drive.share_file", "arguments": arguments}, nil)

			Expect(called.status).To(Equal(http.StatusOK), "body: %s", called.body)
			Expect(gatewayApprovalURL(called.body)).To(HavePrefix("https://broker.example/approvals/"))
			Expect(drive.withMethod("tools/call")).To(HaveLen(calls), "the call must not reach the MCP server")

			requests := e.endpoint.Requests()
			Expect(requests).To(HaveLen(decisions + 1))
			_, assessed := decodeDecision(requests[decisions])
			Expect(assessedToolSection(assessed)).To(Equal(assessedToolSection(verifyDecisionContext)), "the model must get the definition that agentgateway listed")

			Expect(e.creates()).To(HaveLen(creates + 1))
			var created struct {
				Metadata struct {
					Description string `json:"description"`
				} `json:"metadata"`
				ToolName  string         `json:"tool_name"`
				Arguments map[string]any `json:"arguments"`
				RiskLevel string         `json:"risk_level"`
			}
			Expect(json.Unmarshal([]byte(e.creates()[creates]), &created)).To(Succeed())
			Expect(created.ToolName).To(Equal("drive.share_file"))
			Expect(created.Arguments).To(Equal(arguments))
			Expect(created.Metadata.Description).To(Equal(outsideDescription))
			Expect(created.RiskLevel).To(Equal("critical"))
		})

		It("lets an assessed internal reader share reach the MCP server (MCP "+protocol+")", NodeTimeout(time.Minute), func(ctx SpecContext) {
			e.answer(fixtures.InternalShareAnswers())
			client := listedClient(ctx)
			decisions, creates, calls := len(e.endpoint.Requests()), len(e.creates()), len(drive.withMethod("tools/call"))
			arguments := fixtures.ShareArguments("reader", "example.com")
			arguments["file_id"] = "internal-" + protocol

			called := client.call(ctx, "assessed-internal-"+protocol, "tools/call", map[string]any{"name": "drive.share_file", "arguments": arguments}, nil)

			Expect(called.status).To(Equal(http.StatusOK), "body: %s", called.body)
			Expect(string(called.body)).To(ContainSubstring("shared"))
			Expect(drive.withMethod("tools/call")).To(HaveLen(calls + 1))
			Expect(e.endpoint.Requests()).To(HaveLen(decisions + 1))
			Expect(e.creates()).To(HaveLen(creates))
			Expect(e.lastDecision()).To(And(HaveKeyWithValue("action", "allow"), HaveKeyWithValue("assessment_status", "complete")))
		})
	}
})
