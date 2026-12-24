package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.yaml.in/yaml/v3"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const opaTokenExchangeBundle = "token-exchange"

// Setup is separate from startup so scenarios can withhold the first managed revision while
// probing both HTTP listeners, or assert a loader/build failure without accessing a nil server.
type OPATokenExchangeHarness struct {
	storage            *storageadapter.Adapter
	agent              *storage.Agent
	service            *model.ThirdpartyOAuth2ProviderEntity
	group              *storage.CapabilityGroup
	set                *storage.PermissionSet
	grant              *storage.UserGrant
	upstream           *helpers.MockUpstreamOAuth2Server
	issuer             *helpers.MockJWKSServer
	bundles            *helpers.OPABundleServer
	admin, enduser     *bootstrap.TestServer
	application        *app.App
	telemetry          helpers.TelemetryCapture
	tracer             *sdktrace.TracerProvider
	signal             *bootstrap.SpanStartSignal
	logger             *slog.Logger
	dir                string
	now                time.Time
	subject, assertion string
	client             *http.Client
}

func NewOPATokenExchangeHarness() *OPATokenExchangeHarness {
	GinkgoHelper()
	j := &OPATokenExchangeHarness{now: time.Now().UTC(), client: &http.Client{Timeout: 10 * time.Second, Transport: bootstrap.ObserveTransport(http.DefaultTransport)}}
	var err error
	j.dir, err = os.MkdirTemp("", "opa-token-exchange-")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(os.RemoveAll(j.dir)).To(Succeed()) })
	j.logger, j.telemetry.Logs = bootstrap.NewBufferedJSONLogger(slog.LevelDebug)
	j.tracer, j.telemetry.Spans, j.signal = bootstrap.NewSignalingTracerProvider("tokenexchange.token_exchange.opa_evaluate")
	DeferCleanup(func() { Expect(j.tracer.Shutdown(context.Background())).To(Succeed()) })
	previousTracer, previousPropagator, previousMeter := otel.GetTracerProvider(), otel.GetTextMapPropagator(), otel.GetMeterProvider()
	j.telemetry.Metrics = sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(j.telemetry.Metrics))
	otel.SetMeterProvider(meter)
	DeferCleanup(func() {
		otel.SetTracerProvider(previousTracer)
		otel.SetTextMapPropagator(previousPropagator)
		otel.SetMeterProvider(previousMeter)
		Expect(meter.Shutdown(context.Background())).To(Succeed())
	})
	factory := bootstrap.NewStorageFactory(j.logger)
	j.storage, err = factory.NewTestStorage()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(factory.CloseStorage(j.storage)).To(Succeed()) })
	j.upstream = helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse().WithAccessToken(fixtures.OPACallerPolicySyntheticProviderValue)
	DeferCleanup(j.upstream.Close)
	j.issuer = helpers.NewMockJWKSServer()
	DeferCleanup(j.issuer.Close)
	j.bundles = helpers.NewOPABundleServer()
	DeferCleanup(j.bundles.Close)
	j.Seed()
	j.subject, err = helpers.SignTestJWT(map[string]any{
		"iss": j.upstream.URL(), "sub": fixtures.OPACallerPolicyPrincipal, "azp": fixtures.OPACallerPolicyAgentID,
		"aud": fixtures.OPACallerPolicyAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix(),
	}, j.upstream.GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	j.assertion, err = j.issuer.SignJWT(map[string]any{
		"iss": fixtures.OPACallerPolicyAssertionIssuer, "sub": fixtures.OPACallerPolicyGateway, "aud": fixtures.OPACallerPolicyAudience,
		"iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix(),
	})
	Expect(err).NotTo(HaveOccurred())
	return j
}

func (j *OPATokenExchangeHarness) Seed() {
	ctx := context.Background()
	j.service = fixtures.OPATokenExchangeService(j.upstream.URL())
	j.service.NormalizeProtectedResources()
	j.group = fixtures.OPATokenExchangeCapabilityGroup()
	j.set = fixtures.OPATokenExchangePermissionSet()
	j.agent = fixtures.OPATokenExchangeAgent()
	j.grant = fixtures.OPATokenExchangeGrant()
	// Keep the published example stable while allowing runtime journeys after its expiry.
	if !j.grant.ValidUntil.After(j.now.Add(time.Minute)) {
		until := j.now.Add(90 * 24 * time.Hour)
		j.grant.ValidUntil = &until
	}
	Expect(j.storage.Services().Create(ctx, j.service)).To(Succeed())
	Expect(j.storage.CapabilityGroups().Create(ctx, j.group)).To(Succeed())
	Expect(j.storage.PermissionSets().Create(ctx, j.set)).To(Succeed())
	Expect(j.storage.Agents().Create(ctx, j.agent)).To(Succeed())
	Expect(j.storage.UserGrants().Create(ctx, j.grant)).To(Succeed())
	session := fixtures.OPATokenExchangeSession(j.now)
	session.UpstreamClientID = &j.service.ClientID
	Expect(j.storage.UserSessions().Create(ctx, session)).To(Succeed())
}

func (j *OPATokenExchangeHarness) Config(authorization map[string]any, overlay string) (*ports.Config, error) {
	base := fixtures.OPATokenExchangeConfigDocument(j.upstream.URL(), j.issuer.JWKSURL(), bootstrap.ConnectionURLForStorage(j.storage), authorization)
	return helpers.LoadBrokerConfigOverlay(context.Background(), filepath.Join(j.dir, "broker.yaml"), base, overlay)
}

func (j *OPATokenExchangeHarness) ManagedAuthorization(startup, evaluation time.Duration) map[string]any {
	return map[string]any{"type": "opa", "opa": map[string]any{
		"policy":          map[string]any{"config_file": j.WriteYAML("token-exchange-bootstrap.yaml", helpers.OPAManagedBootstrap(j.bundles, opaTokenExchangeBundle))},
		"startup_timeout": startup.String(), "package": fixtures.OPACallerPolicyPackage, "decision": fixtures.OPACallerPolicyDecision, "evaluation_timeout": evaluation.String(),
	}}
}

// CombinedAuthorization adds a CEL stage to the managed OPA authorization.
func (j *OPATokenExchangeHarness) CombinedAuthorization(expression string, evaluation time.Duration) map[string]any {
	authorization := j.ManagedAuthorization(10*time.Second, evaluation)
	authorization["type"] = "cel+opa"
	authorization["cel"] = map[string]any{"expression": expression, "evaluation_timeout": "1s"}
	return authorization
}

func (j *OPATokenExchangeHarness) LocalAuthorization(path string, evaluation time.Duration) map[string]any {
	return map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{"path": path}, "package": fixtures.OPACallerPolicyPackage, "decision": fixtures.OPACallerPolicyDecision, "evaluation_timeout": evaluation.String()}}
}

func (j *OPATokenExchangeHarness) WriteYAML(name string, document any) string {
	encoded, err := yaml.Marshal(document)
	Expect(err).NotTo(HaveOccurred())
	return j.WriteFile(name, string(encoded))
}

func (j *OPATokenExchangeHarness) WriteFile(name, content string) string {
	path := filepath.Join(j.dir, name)
	Expect(os.MkdirAll(filepath.Dir(path), 0o700)).To(Succeed())
	temporary, err := os.CreateTemp(filepath.Dir(path), ".candidate-*")
	Expect(err).NotTo(HaveOccurred())
	_, err = temporary.WriteString(content)
	Expect(err).NotTo(HaveOccurred())
	Expect(temporary.Close()).To(Succeed())
	Expect(os.Rename(temporary.Name(), path)).To(Succeed())
	return path
}

func (j *OPATokenExchangeHarness) Publish(revision, status string, allowApprovals bool) {
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{
		Revision: revision, Data: fixtures.OPATokenExchangeGovernance(status), Modules: map[string]string{"/token-exchange.rego": fixtures.OPATokenExchangePolicy(allowApprovals)},
	})).To(Succeed())
}

// Start exposes liveness/readiness before AwaitStartup; caller controls that wait's deadline.
func (j *OPATokenExchangeHarness) Start(config *ports.Config) error {
	var err error
	j.application, err = bootstrap.NewServerFactory(config, j.logger).BuildAppWithTracerProvider(j.storage, j.tracer)
	if err != nil {
		return err
	}
	application := j.application
	DeferCleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(application.Shutdown(ctx)).To(Succeed())
	})
	j.admin, err = bootstrap.NewAdminTestServer(application, j.logger)
	if err != nil {
		return err
	}
	DeferCleanup(j.admin.CloseListener)
	j.enduser, err = bootstrap.NewEndUserTestServer(application, j.logger)
	if err != nil {
		return err
	}
	DeferCleanup(j.enduser.CloseListener)
	return nil
}

func (j *OPATokenExchangeHarness) AwaitStartup(ctx context.Context) error {
	if j.application == nil {
		return fmt.Errorf("broker has not been built")
	}
	return j.application.AwaitStartup(ctx)
}

func (j *OPATokenExchangeHarness) ExchangeForm() url.Values {
	return url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:token-exchange"}, "resource": {fixtures.OPACallerPolicyResource},
		"subject_token": {j.subject}, "subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion": {j.assertion}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
	}
}

func (j *OPATokenExchangeHarness) Exchange(ctx context.Context, form url.Values) *helpers.AuthZENResponse {
	return j.Request(ctx, http.MethodPost, "/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil)
}

func (j *OPATokenExchangeHarness) Evaluate(ctx context.Context) *helpers.AuthZENResponse {
	return j.Request(ctx, http.MethodPost, "/access/v1/evaluation", "application/json", bytes.NewReader(helpers.AuthZENEvaluationBody(j.subject, fixtures.OPACallerPolicyResource, nil)), map[string]string{"Authorization": "Bearer " + j.assertion, "X-Request-ID": "opa-evaluation"})
}

func (j *OPATokenExchangeHarness) CreateApproval(ctx context.Context, invocation string) *helpers.AuthZENResponse {
	raw, err := json.Marshal(fixtures.OPATokenExchangeApprovalBody(invocation))
	Expect(err).NotTo(HaveOccurred())
	return j.Request(ctx, http.MethodPost, "/api/approvals", "application/json", bytes.NewReader(raw), helpers.ApprovalCreateHeaders(j.subject, j.assertion, j.agent.ID))
}

func (j *OPATokenExchangeHarness) SyncApprovals(ctx context.Context, etag string) *helpers.AuthZENResponse {
	headers := helpers.ApprovalSyncHeaders(j.assertion)
	headers["X-Long-Poll-Timeout"] = "1"
	if etag != "" {
		headers["If-None-Match"] = etag
	}
	return j.Request(ctx, http.MethodGet, "/api/approvals?principal="+url.QueryEscape(fixtures.OPACallerPolicyPrincipal), "", nil, headers)
}

func (j *OPATokenExchangeHarness) Request(ctx context.Context, method, path, contentType string, body io.Reader, headers map[string]string) *helpers.AuthZENResponse {
	request, err := http.NewRequestWithContext(ctx, method, j.enduser.BaseURL()+path, body)
	Expect(err).NotTo(HaveOccurred())
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	result, err := j.Do(request)
	Expect(err).NotTo(HaveOccurred())
	return result
}

// Do returns transport errors to cancellation scenarios instead of asserting a response exists.
func (j *OPATokenExchangeHarness) Do(request *http.Request) (*helpers.AuthZENResponse, error) {
	response, err := j.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	result := &helpers.AuthZENResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Raw: string(raw)}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &result.Body); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (j *OPATokenExchangeHarness) ApprovalJourney() []helpers.OPAApprovalStep {
	return helpers.OPAApprovalJourney(j.subject, j.assertion)
}

func (j *OPATokenExchangeHarness) AwaitEvent(event, label string, before int, timeout time.Duration) {
	Eventually(func() int {
		records, err := j.telemetry.Logs.Records()
		Expect(err).NotTo(HaveOccurred())
		count := 0
		for _, record := range records {
			if record["event"] == event && (label == "" || record["policy_label"] == label) {
				count++
			}
		}
		return count
	}, timeout, 10*time.Millisecond).Should(BeNumerically(">", before))
}
