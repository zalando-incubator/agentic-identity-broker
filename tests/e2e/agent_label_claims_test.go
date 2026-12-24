package e2e_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

func setClaimAgentMetadata(admin *bootstrap.TestServer, agentID string, labels map[string]string) {
	broker := &metadataBroker{admin: admin}
	path := "/api/agents/" + agentID
	definition := broker.expectAdmin(http.MethodGet, path, "", http.StatusOK).body
	definition["metadata"] = map[string]any{
		"labels":      labels,
		"annotations": map[string]string{"private-note": "not-for-tokens"},
	}
	body, err := json.Marshal(definition)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	broker.expectAdmin(http.MethodPut, path, string(body), http.StatusOK)
}

var _ = Describe("Agent label token claims", func() {
	var (
		store          *storageadapter.Adapter
		factory        *bootstrap.StorageFactory
		admin, enduser *bootstrap.TestServer
		agent          *storage.Agent
		secret         string
		expression     string
	)
	BeforeEach(func() {
		factory = bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelWarn))
		var err error
		store, err = factory.NewTestStorage()
		Expect(err).NotTo(HaveOccurred())
		agent = fixtures.LocalAgent()
		Expect(fixtures.SeedPlaceholderGrantData(context.Background(), store)).To(Succeed())
		Expect(store.Agents().Create(context.Background(), agent)).To(Succeed())
	})
	JustBeforeEach(func() {
		cfg := fixtures.LocalConfig()
		cfg.OAuth2AuthServer.Local.TokenClaimsExpression = expression
		app, err := bootstrap.NewServerFactory(cfg, bootstrap.TestLogger(slog.LevelWarn)).BuildApp(store)
		Expect(err).NotTo(HaveOccurred())
		admin, err = bootstrap.NewAdminTestServer(app, bootstrap.TestLogger(slog.LevelWarn))
		Expect(err).NotTo(HaveOccurred())
		enduser, err = bootstrap.NewEndUserTestServer(app, bootstrap.TestLogger(slog.LevelWarn))
		Expect(err).NotTo(HaveOccurred())
		broker := &metadataBroker{admin: admin}
		credentials := broker.expectAdmin(http.MethodPost, "/api/agents/"+agent.ID.String()+"/client-credentials", "", http.StatusCreated)
		secret = credentials.body["client_secret"].(string)
	})
	AfterEach(func() {
		if enduser != nil {
			enduser.Close()
			enduser = nil
		}
		if admin != nil {
			admin.Close()
			admin = nil
		}
		if store != nil {
			Expect(factory.CloseStorage(store)).To(Succeed())
		}
	})
	requestToken := func() (int, map[string]any) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {agent.ID.String()}, "client_secret": {secret}}
		resp, err := enduser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = resp.Body.Close() }()
		var body map[string]any
		Expect(json.NewDecoder(resp.Body).Decode(&body)).To(Succeed())
		return resp.StatusCode, body
	}
	Context("when team is optional", func() {
		BeforeEach(func() {
			expression = `{"team": "team" in agent.labels ? agent.labels["team"] : "unassigned", "has_annotations": has(agent.annotations), "sub": "cannot-override", "agent_id": "cannot-override"}`
		})
		// US1.1 from specs/20261204-153127-agent-label-token-claims/spec.md
		It("should use updated Admin labels for new tokens and keep old tokens unchanged", example("token-issuance-and-refresh.claims.agent-labels"), func() {
			var firstToken string
			for _, team := range []string{"platform", "research", "unassigned"} {
				labels := map[string]string{"team": team}
				if team == "unassigned" {
					labels = map[string]string{}
				}
				setClaimAgentMetadata(admin, agent.ID.String(), labels)
				status, body := requestToken()
				Expect(status).To(Equal(http.StatusOK), "%v", body)
				token := body["access_token"].(string)
				Expect(validateJWTWithJWKS(token, fetchBrokerJWKS(enduser.BaseURL()))).To(Succeed())
				claims := decodeJWTClaims(token)
				Expect(claims["team"]).To(Equal(team))
				Expect(claims["sub"]).To(Equal(agent.ID.String()))
				Expect(claims["agent_id"]).To(Equal(agent.ID.String()))
				Expect(claims["has_annotations"]).To(BeFalse())
				Expect(claims).NotTo(HaveKey("metadata"))
				if firstToken == "" {
					firstToken = token
				}
			}
			Expect(fact("first_token_team", decodeJWTClaims(firstToken)["team"])).To(Equal("platform"))
		})
	})
	Context("when team is required", func() {
		BeforeEach(func() { expression = `{"team": agent.labels["team"]}` })
		// US1.2 from specs/20261204-153127-agent-label-token-claims/spec.md
		It("should fail closed without an access token when the label is absent", example("token-issuance-and-refresh.claims.missing-label"), func() {
			status, body := requestToken()
			Expect(status).To(Equal(http.StatusInternalServerError), "%v", body)
			Expect(body["error"]).To(Equal("server_error"))
			Expect(body).NotTo(HaveKey("access_token"))
		})
	})
})
