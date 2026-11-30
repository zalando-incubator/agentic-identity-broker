package e2e_test

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	agentGrantExpiryTimeout = 15 * time.Second
	agentGrantExpiryPolling = 200 * time.Millisecond
	agentGrantAuditPrefix   = "consent.agent_grant."
)

var agentGrantBackends = []string{"memory", "postgres"}

// agentGrantWorld is one broker with the spec cast, both journey service accounts and a log
// capture for audit records.
type agentGrantWorld struct {
	Storage        *storageadapter.Adapter
	Admin          *bootstrap.TestServer
	EndUser        *bootstrap.TestServer
	Logs           *bootstrap.BufferedLogCapture
	Cast           *fixtures.AgentGrantCast
	TriageAccount  helpers.ServiceAccount
	PlannerAccount helpers.ServiceAccount
}

// newAgentGrantWorld seeds the cast into st and starts the broker with the local configuration.
func newAgentGrantWorld(st *storageadapter.Adapter) *agentGrantWorld {
	cast := fixtures.NewAgentGrantCast()
	Expect(cast.Seed(context.Background(), st)).To(Succeed())
	return startAgentGrantWorld(st, fixtures.LocalConfig(), cast)
}

// startAgentGrantWorld starts an admin and an end-user server on one production application for
// a store that already holds the cast, and creates both journey service accounts. The caller
// closes the servers with Close.
func startAgentGrantWorld(st *storageadapter.Adapter, cfg *ports.Config, cast *fixtures.AgentGrantCast) *agentGrantWorld {
	logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
	world := &agentGrantWorld{Storage: st, Logs: logs, Cast: cast}
	application, err := bootstrap.NewServerFactory(cfg, logger).BuildApp(st)
	Expect(err).To(Succeed())
	world.Admin, err = bootstrap.NewAdminTestServer(application, logger)
	Expect(err).To(Succeed())
	world.EndUser, err = bootstrap.NewEndUserTestServer(application, logger)
	Expect(err).To(Succeed())
	world.TriageAccount = createServiceAccount(world.Admin, fixtures.CompanyPlatformCanonicalID, fixtures.PlatformTriageBotAccount, fixtures.PlatformTriageBotCeiling, fixtures.ServiceAccountTokenT1())
	world.PlannerAccount = createServiceAccount(world.Admin, fixtures.CompanyPlatformCanonicalID, fixtures.PlatformPlannerBotAccount, fixtures.PlatformPlannerBotCeiling, fixtures.ServiceAccountTokenT1())
	logs.Reset()
	return world
}

// Close stops both servers.
func (w *agentGrantWorld) Close() {
	if w.EndUser != nil {
		w.EndUser.Close()
	}
	if w.Admin != nil {
		w.Admin.Close()
	}
}

// withAgentGrantBackend runs action against a fresh world on the named store. The postgres case
// uses a migrated PostgreSQL container and needs a container runtime.
func withAgentGrantBackend(backend string, action func(*agentGrantWorld)) {
	By("running on the " + backend + " store")
	ctx := context.Background()
	var st *storageadapter.Adapter
	if backend == "postgres" {
		fixture, err := bootstrap.NewPostgresFixture(ctx)
		Expect(err).To(Succeed())
		defer func() { Expect(fixture.Close(ctx)).To(Succeed()) }()
		st = agentGrantPostgresStorage(fixture.ConnectionURL)
	} else {
		var err error
		st, err = bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelWarn)).NewTestStorage()
		Expect(err).To(Succeed())
	}
	defer func() { Expect(st.Close(ctx)).To(Succeed()) }()
	world := newAgentGrantWorld(st)
	defer world.Close()
	action(world)
}

func agentGrantPostgresStorage(connectionURL string) *storageadapter.Adapter {
	cfg := ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: connectionURL}, Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}
	st, err := storageadapter.NewAdapter(&cfg, slog.New(slog.DiscardHandler))
	Expect(err).To(Succeed())
	return st
}

func (w *agentGrantWorld) Put(agentRef, ifMatch string, body map[string]any) helpers.CapturedResponse {
	response, err := helpers.PutAgentGrant(w.Admin, fixtures.AdminPrincipal().String(), agentRef, ifMatch, body)
	Expect(err).To(Succeed())
	return response
}

func (w *agentGrantWorld) Get(agentRef string) helpers.CapturedResponse {
	response, err := helpers.GetAgentGrant(w.Admin, fixtures.AdminPrincipal().String(), agentRef)
	Expect(err).To(Succeed())
	return response
}

func (w *agentGrantWorld) Delete(agentRef, ifMatch string) helpers.CapturedResponse {
	response, err := helpers.DeleteAgentGrant(w.Admin, fixtures.AdminPrincipal().String(), agentRef, ifMatch)
	Expect(err).To(Succeed())
	return response
}

// Admin sends any request to the admin API as the operator.
func (w *agentGrantWorld) AdminCall(method, path, ifMatch string, body any) helpers.CapturedResponse {
	return serviceAccountCall(w.Admin, method, path, ifMatch, body)
}

// EndUserGET reads an end-user resource as the given person.
func (w *agentGrantWorld) EndUserGET(path, principal string) helpers.CapturedResponse {
	response, err := helpers.ServiceAccountRequest(w.EndUser, http.MethodGet, path, principal, "", nil)
	Expect(err).To(Succeed())
	return response
}

// Grant decodes a successful agent-grant response with the expected status.
func expectAgentGrant(response helpers.CapturedResponse, status int) helpers.AgentGrant {
	Expect(response.StatusCode).To(Equal(status), string(response.Body))
	grant, err := response.AgentGrant()
	Expect(err).To(Succeed())
	return grant
}

// Create writes a grant that must be created and returns it with its ETag.
func (w *agentGrantWorld) Create(agentRef string, body map[string]any) (helpers.AgentGrant, string) {
	response := w.Put(agentRef, "", body)
	grant := expectAgentGrant(response, http.StatusCreated)
	return grant, response.Header.Get("ETag")
}

// Read returns the stored grant and its ETag.
func (w *agentGrantWorld) Read(agentRef string) (helpers.AgentGrant, string) {
	response := w.Get(agentRef)
	return expectAgentGrant(response, http.StatusOK), response.Header.Get("ETag")
}

// ExpectNoGrant asserts that the agent has no agent grant.
func (w *agentGrantWorld) ExpectNoGrant(agentRef string) {
	expectAgentGrantNotFound(w.Get(agentRef))
}

func expectAgentGrantNotFound(response helpers.CapturedResponse) {
	Expect(response.StatusCode).To(Equal(http.StatusNotFound), string(response.Body))
	envelope, err := response.Error()
	Expect(err).To(Succeed())
	Expect(envelope).To(Equal(helpers.ServiceAccountError{Error: "not found", Message: "agent grant not found"}))
}

func expectAgentNotFound(response helpers.CapturedResponse) {
	Expect(response.StatusCode).To(Equal(http.StatusNotFound), string(response.Body))
	envelope, err := response.Error()
	Expect(err).To(Succeed())
	Expect(envelope.Error).To(Equal("agent not found"))
}

func expectPreconditionFailed(response helpers.CapturedResponse) {
	Expect(response.StatusCode).To(Equal(http.StatusPreconditionFailed), string(response.Body))
	envelope, err := response.Error()
	Expect(err).To(Succeed())
	Expect(envelope).To(Equal(helpers.ServiceAccountError{Error: "precondition failed", Message: "agent grant was changed or removed; read it again and retry"}))
}

// AuditEvents returns the event names of the agent-grant audit records written so far.
func (w *agentGrantWorld) AuditEvents() []string {
	records, err := w.Logs.Records()
	Expect(err).To(Succeed())
	events := []string{}
	for _, record := range records {
		if event, ok := record["event"].(string); ok && strings.HasPrefix(event, agentGrantAuditPrefix) {
			events = append(events, event)
		}
	}
	return events
}

// AuditRecords returns the agent-grant audit records written so far.
func (w *agentGrantWorld) AuditRecords() []map[string]any {
	records, err := w.Logs.Records()
	Expect(err).To(Succeed())
	audit := []map[string]any{}
	for _, record := range records {
		if event, ok := record["event"].(string); ok && strings.HasPrefix(event, agentGrantAuditPrefix) {
			audit = append(audit, record)
		}
	}
	return audit
}

// WaitUntilExpired waits until the stored grant's valid_until lies in the past.
func (w *agentGrantWorld) WaitUntilExpired(agentRef string) {
	Eventually(func(g Gomega) {
		response := w.Get(agentRef)
		g.Expect(response.StatusCode).To(Equal(http.StatusOK))
		grant, err := response.AgentGrant()
		g.Expect(err).To(Succeed())
		g.Expect(grant.ValidUntil).NotTo(BeNil())
		validUntil, err := time.Parse(time.RFC3339, *grant.ValidUntil)
		g.Expect(err).To(Succeed())
		g.Expect(validUntil).To(BeTemporally("<", time.Now()))
	}, agentGrantExpiryTimeout, agentGrantExpiryPolling).Should(Succeed())
}

func ids(values ...interface{ String() string }) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value.String())
	}
	return out
}

func setIDs(sets ...id.PermissionSetID) []id.PermissionSetID { return sets }

func binding(serviceID id.ServiceID, accountID string) map[id.ServiceID]string {
	return map[id.ServiceID]string{serviceID: accountID}
}
