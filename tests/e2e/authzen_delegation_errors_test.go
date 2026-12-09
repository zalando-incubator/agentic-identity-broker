package e2e_test

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// Every scenario here is a request or dependency failure, never a grant decision.
var _ = Describe("AuthZEN evaluation request failures", Label("authzen-delegation"), func() {
	Context("with the in-memory broker", func() {
		var f *authzenFixture

		BeforeEach(func() {
			f = newAuthZENFixture(nil)
		})

		// Scenario US2.11 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for a subject token with an invalid signature", example("delegation-lookup.failure.subject-token"), func() {
			parts := strings.Split(f.SubjectToken, ".")
			tampered := parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2]))
			resp := f.EvaluateRaw(f.ClientAssertion, helpers.AuthZENEvaluationBody(tampered, authzenRepoResource, nil))
			expectAuthZENErrorExample(resp, http.StatusBadRequest, "invalid_request")
			Expect(resp.Raw).NotTo(ContainSubstring(tampered))
		})

		// Scenario US2.12 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for an expired subject token", func() {
			expired := f.SignSubject(time.Now().Add(-time.Hour))
			resp := f.EvaluateRaw(f.ClientAssertion, helpers.AuthZENEvaluationBody(expired, authzenRepoResource, nil))
			expectAuthZENError(resp, http.StatusBadRequest, "invalid_request")
		})

		// Scenario US2.13 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for an asserted identity subject", example("delegation-lookup.failure.asserted-identity"), func() {
			body := []byte(`{"subject":{"type":"identity","id":"alice@example.com"},
				"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},
				"resource":{"type":"protected_resource","id":"` + authzenRepoResource + `"}}`)
			expectAuthZENErrorExample(f.EvaluateRaw(f.ClientAssertion, body), http.StatusBadRequest, "invalid_request")
		})

		// Scenario US2.14 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for malformed JSON without resolving delegation", func() {
			resp := f.EvaluateRaw(f.ClientAssertion, []byte(`{"subject":`))
			expectAuthZENError(resp, http.StatusBadRequest, "invalid_request")
			f.ExpectEvaluationIdentity(resp, "anonymous", "", false)
			Expect(f.Logs.Raw()).To(ContainSubstring(`"token_exchange.failure_stage":"request_validation"`))
			Expect(f.Logs.Raw()).NotTo(ContainSubstring(`"token_exchange.failure_stage":"grant_authorization"`))
			Expect(f.Logs.Raw()).NotTo(ContainSubstring(`"agent_id"`), "no delegation was resolved")
		})

		// Scenario US2.15 from specs/054-authzen-delegation-pip/spec.md
		It("returns 401 without a bearer client assertion", example("delegation-lookup.failure.missing-assertion"), func() {
			resp := f.EvaluateRaw("", helpers.AuthZENEvaluationBody(f.SubjectToken, authzenRepoResource, nil))
			expectAuthZENErrorExample(resp, http.StatusUnauthorized, "unauthorized")
			Expect(fact("challenge", resp.Header.Get("WWW-Authenticate"))).To(Equal("Bearer"))
			f.ExpectEvaluationIdentity(resp, "anonymous", "", false)
			Expect(resp.Raw).NotTo(ContainSubstring(f.Grant.ID.String()))
		})

		// Scenario US2.16 from specs/054-authzen-delegation-pip/spec.md
		It("returns 401 for an expired or untrusted client assertion", example("delegation-lookup.failure.untrusted-assertion"), func() {
			for _, assertion := range []string{f.SignAssertion(time.Now().Add(-time.Hour)), f.SignUntrustedAssertion(time.Now().Add(time.Hour))} {
				resp := f.EvaluateRaw(assertion, helpers.AuthZENEvaluationBody(f.SubjectToken, authzenRepoResource, nil))
				expectAuthZENErrorExample(resp, http.StatusUnauthorized, "unauthorized")
				Expect(resp.Header.Get("WWW-Authenticate")).To(Equal(`Bearer error="invalid_token"`))
				f.ExpectEvaluationIdentity(resp, "anonymous", "", true)
				Expect(resp.Raw).NotTo(ContainSubstring(f.Grant.ID.String()))
			}
		})

		// Scenario US2.18 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for a mismatched context.agent anchor", example("delegation-lookup.failure.agent-mismatch"), func() {
			now := time.Now().UTC()
			otherGrant := &storagedomain.UserGrant{
				ID: id.NewGrantID(), Principal: f.Principal, AgentID: f.OtherAgent.ID,
				GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
					{PermissionSetID: f.Reader.ID, IncludedServiceIDs: []id.ServiceID{f.Repo.ID}},
				},
				CreatedAt: now, UpdatedAt: now,
			}
			Expect(f.Storage.UserGrants().Create(context.Background(), otherGrant)).To(Succeed())

			resp := f.Evaluate(authzenRepoResource, map[string]any{"agent": f.OtherAgent.ID.String()})

			expectAuthZENErrorExample(resp, http.StatusBadRequest, "invalid_request")
			Expect(resp.Raw).NotTo(ContainSubstring(otherGrant.ID.String()), "the anchored agent's covering grant never becomes a decision")
			Expect(f.Logs.Raw()).NotTo(ContainSubstring(`"grant_id"`), "neither agent's grant is read")
			Expect(f.Logs.Raw()).NotTo(ContainSubstring(otherGrant.ID.String()))

			permit := f.Evaluate(authzenRepoResource, nil)
			Expect(permit.StatusCode).To(Equal(http.StatusOK))
			Expect(permit.Raw).To(ContainSubstring(f.Grant.ID.String()), "the token's own agent grant decides")
			Expect(permit.Raw).NotTo(ContainSubstring(otherGrant.ID.String()))
		})

		// Scenario US2.20 from specs/054-authzen-delegation-pip/spec.md
		It("returns 400 for an unregistered protected resource", example("delegation-lookup.failure.unregistered-resource"), func() {
			resp := f.Evaluate("https://unregistered.example.com/api", nil)
			expectAuthZENErrorExample(resp, http.StatusBadRequest, "invalid_request")
			Expect(f.Logs.Raw()).To(ContainSubstring(`"token_exchange.failure_detail":"resource_unregistered"`))
		})
	})

	Context("when the token-exchange caller policy rejects the gateway", func() {
		var f *authzenFixture

		BeforeEach(func() {
			f = newAuthZENFixture(func(cfg *ports.Config) {
				cfg.TokenExchange.Authorization.CEL.Expression = `request.grant_type == "urn:ietf:params:oauth:grant-type:token-exchange" && client_assertion.sub == "another-gateway"`
			})
			f.SeedSession(f.Repo, []string{"read:repo"})
		})

		// Scenario US2.17 from specs/054-authzen-delegation-pip/spec.md
		It("returns 403 when the unchanged token-exchange caller policy rejects the gateway", example("delegation-lookup.failure.caller-policy"), func() {
			resp := f.Evaluate(authzenRepoResource, nil)
			expectAuthZENErrorExample(resp, http.StatusForbidden, "forbidden")
			f.ExpectEvaluationIdentity(resp, f.Principal.String(), "authzen-gateway", true)
			status, body := f.Exchange(authzenRepoResource)
			Expect(status).To(Equal(http.StatusForbidden), "exchange is rejected by the same policy")
			Expect(body["error"]).To(Equal("access_denied"))
		})
	})

	Context("when the grant repository is unavailable", Label("docker"), func() {
		var (
			f        *authzenFixture
			postgres *bootstrap.PostgresFixture
			db       *sql.DB
		)

		BeforeEach(func() {
			Expect(bootstrap.CanAccessContainerRuntime()).To(Succeed(), "US2.19 requires a Docker runtime")
			ctx := context.Background()
			var err error
			postgres, err = bootstrap.NewPostgresFixture(ctx)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(postgres.Close(context.Background())).To(Succeed()) })
			storageConfig := ports.StorageConfig{
				Backend:  "postgres",
				Postgres: ports.PostgresConfig{ConnectionURL: postgres.ConnectionURL},
				Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second},
			}
			storage, err := storageadapter.NewAdapter(&storageConfig, slog.New(slog.DiscardHandler))
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(storage.Close(context.Background())).To(Succeed()) })
			Expect(fixtures.SeedPlaceholderGrantData(ctx, storage)).To(Succeed())
			f = newAuthZENData(storage)
			f.Boot(func(cfg *ports.Config) { cfg.Storage = storageConfig })

			db, err = sql.Open("pgx", postgres.ConnectionURL)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(db.Close()).To(Succeed()) })
		})

		// Scenario US2.19 from specs/054-authzen-delegation-pip/spec.md
		It("returns 500 during a grant-repository outage", example("delegation-lookup.failure.repository-outage"), func() {
			permitContext(f.Evaluate(authzenRepoResource, nil))
			_, err := db.ExecContext(context.Background(), "ALTER TABLE user_grants RENAME TO user_grants_unavailable")
			Expect(err).NotTo(HaveOccurred())

			resp := f.Evaluate(authzenRepoResource, nil)
			expectAuthZENErrorExample(resp, http.StatusInternalServerError, "server_error")
			Expect(resp.Raw).NotTo(ContainSubstring("consent_url"))
			Expect(f.Logs.Raw()).To(ContainSubstring(`"token_exchange.failure_detail":"grant_repository_unavailable"`))
		})
	})
})
