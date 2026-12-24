package e2e_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lib/pq"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// Journey 2 of specs/20261127-140720-capability-model/spec.md.
const (
	journey2AgentID     = "550e8400-e29b-41d4-a716-446655440001"
	journey2SetID       = "770e8400-e29b-41d4-a716-446655440002"
	journey2GitHubID    = "880e8400-e29b-41d4-a716-446655440011"
	journey2SlackID     = "880e8400-e29b-41d4-a716-446655440012"
	journey2GitHubURI   = "https://mcp.example.com/github"
	journey2SlackURI    = "https://mcp.example.com/slack"
	journey2GitHubScope = "repo:read"
	journey2SlackScope  = "chat:write"
)

// journey2LegacySet is the pre-capability Ops Tools set with mandatory GitHub and optional Slack.
const journey2LegacySet = `
	INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
		('` + journey2SetID + `', 'ops-tools', 'Ops Tools', 'Repositories and team chat');
	INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type) VALUES
		('` + journey2SetID + `', '` + journey2GitHubID + `', '["repo:read"]', 'mandatory'),
		('` + journey2SetID + `', '` + journey2SlackID + `', '["chat:write"]', 'optional');
`

// journey2LegacyGrants are two pre-capability grants: Alice consented with GitHub only, Bob with GitHub
// and Slack.
const journey2LegacyGrants = `
	INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets, created_at, updated_at) VALUES
		($1, 'alice@example.com', '` + journey2AgentID + `',
		 '[{"permission_set_id":"` + journey2SetID + `","included_service_ids":["` + journey2GitHubID + `"]}]',
		 '2026-11-27 09:00:00', '2026-11-27 09:30:00'),
		($2, 'bob@example.com', '` + journey2AgentID + `',
		 '[{"permission_set_id":"` + journey2SetID + `","included_service_ids":["` + journey2GitHubID + `","` + journey2SlackID + `"]}]',
		 '2026-11-27 09:00:00', '2026-11-27 09:30:00');
`

func journey2Service(serviceID id.ServiceID, canonicalID, name, resource, providerURL, scope string) *model.ThirdpartyOAuth2ProviderEntity {
	service := fixtures.ServiceWithID(serviceID)
	service.CanonicalID = ptr.To(canonicalID)
	service.DisplayName = name
	service.ProtectedResources = []string{resource}
	service.Scopes = []model.OAuthScope{{ScopeValue: scope, Description: name + " " + scope}}
	service.Endpoints.TokenEndpoint = providerURL + "/oauth/token"
	service.Endpoints.AuthorizeEndpoint = providerURL + "/oauth/authorize"
	return service
}

// upgradeBroker starts only after the historical schema has all production migrations applied.
type upgradeBroker struct {
	*capabilityEnv
	clientAssertion string
}

func (b *upgradeBroker) subjectToken(principal string) string {
	now := time.Now()
	token, err := helpers.SignTestJWT(map[string]any{
		"sub": principal, "azp": journey2AgentID, "iss": b.upstream.URL(), "aud": "token-exchange-broker",
		"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(),
	}, b.upstream.GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	return token
}

func (b *upgradeBroker) exchange(principal, resource string) (int, map[string]any) {
	form := url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {b.subjectToken(principal)},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion":      {b.clientAssertion},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"resource":              {resource},
	}
	resp, err := b.enduser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	Expect(json.NewDecoder(resp.Body).Decode(&body)).To(Succeed())
	return resp.StatusCode, body
}

// permit returns the delegation permit context of the principal for the resource.
func (b *upgradeBroker) permit(principal, resource string) map[string]any {
	resp, err := helpers.DoAuthZENEvaluation(&http.Client{Timeout: 10 * time.Second}, b.enduser.BaseURL(), b.clientAssertion, "",
		helpers.AuthZENEvaluationBody(b.subjectToken(principal), resource, nil))
	Expect(err).NotTo(HaveOccurred())
	return permitContext(resp)
}

// capabilityIDs returns the migrated capability UUIDs by canonical ID.
func (b *upgradeBroker) capabilityIDs() map[string]string {
	ids := map[string]string{}
	for _, entry := range b.set(journey2SetID).Capabilities {
		ids[entry.CanonicalID] = entry.CapabilityID
	}
	return ids
}

var _ = Describe("Capability Model Upgrade", func() {
	var broker *upgradeBroker

	BeforeEach(func() {
		ctx := context.Background()
		postgres, err := bootstrap.NewPostgresFixtureAtVersion(ctx, 53)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(postgres.Close(context.Background())).To(Succeed()) })
		logger := bootstrap.TestLogger(slog.LevelWarn)
		env := &capabilityEnv{operator: fixtures.AdminPrincipal().String(), user: id.Principal("alice@example.com")}
		env.upstream = helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse()
		DeferCleanup(env.upstream.Close)
		config := fixtures.OAuth2ConfigWithTokenExchange(env.upstream.URL())
		config.Storage = ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: postgres.ConnectionURL},
			Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}

		By("seeding Journey 2 before the upgrade, at migration 053")
		db, err := sql.Open("pgx", postgres.ConnectionURL)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(db.Close()).To(Succeed()) })
		github := journey2Service(id.MustParseServiceID(journey2GitHubID), "github-production", "GitHub Production", journey2GitHubURI, env.upstream.URL(), journey2GitHubScope)
		slack := journey2Service(id.MustParseServiceID(journey2SlackID), "slack", "Slack", journey2SlackURI, env.upstream.URL(), journey2SlackScope)
		for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{github, slack} {
			scopes, err := json.Marshal([]map[string]string{{"scope_value": service.Scopes[0].ScopeValue, "description": service.Scopes[0].Description}})
			Expect(err).NotTo(HaveOccurred())
			secret, err := service.Secret.GetCiphertext()
			Expect(err).NotTo(HaveOccurred())
			_, err = db.ExecContext(ctx, `INSERT INTO thirdparty_oauth2_services
  (id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery,
   token_endpoint, authorize_endpoint, scopes, created_at, updated_at)
  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
				service.ID, service.CanonicalID, service.DisplayName, service.ClientID, secret, service.IssuerURI,
				service.Discovery.EnableDiscovery, service.Endpoints.TokenEndpoint, service.Endpoints.AuthorizeEndpoint,
				scopes, service.CreatedAt, service.UpdatedAt)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.ExecContext(ctx, `INSERT INTO service_protected_resources (resource_uri, service_id) VALUES ($1,$2)`,
				service.ProtectedResources[0], service.ID)
			Expect(err).NotTo(HaveOccurred())
		}
		agent := fixtures.ValidAgent()
		agent.ID = id.MustParseAgentID(journey2AgentID)
		agent.DisplayName, agent.Description = "Ops Copilot", "Triages incidents across repositories and team chat"
		agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: id.MustParsePermissionSetID(journey2SetID), RequirementType: storage.RequirementTypeMandatory}}
		agent.ServiceRequirements = []storage.ServiceRequirement{
			{ServiceID: github.ID, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{journey2GitHubScope}},
			{ServiceID: slack.ID, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{journey2SlackScope}},
		}
		_, err = db.ExecContext(ctx, journey2LegacySet)
		Expect(err).NotTo(HaveOccurred())
		permissionSets, err := json.Marshal(agent.PermissionSets)
		Expect(err).NotTo(HaveOccurred())
		serviceRequirements, err := json.Marshal(agent.ServiceRequirements)
		Expect(err).NotTo(HaveOccurred())
		_, err = db.ExecContext(ctx, `INSERT INTO agents
  (id, client_id, display_name, description, permission_sets, service_requirements, created_at, updated_at)
  VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, agent.ID, agent.ClientID, agent.DisplayName, agent.Description,
			permissionSets, serviceRequirements, agent.CreatedAt, agent.UpdatedAt)
		Expect(err).NotTo(HaveOccurred())
		for _, principal := range []string{"alice@example.com", "bob@example.com"} {
			for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{github, slack} {
				session := fixtures.SessionForServiceWithScopes(principal, service.ID, []string{service.Scopes[0].ScopeValue})
				_, err = db.ExecContext(ctx, `INSERT INTO user_sessions
  (id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type,
   access_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at)
  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, session.ID, session.Principal, session.ServiceID,
					session.EncryptedAccessToken, session.EncryptedRefreshToken, session.TokenType, session.AccessTokenExpiresAt,
					pq.Array(session.Scope), session.EncryptionContext, session.InitiatedAt, session.CreatedAt, session.UpdatedAt)
				Expect(err).NotTo(HaveOccurred())
			}
		}
		_, err = db.ExecContext(ctx, journey2LegacyGrants, id.NewGrantID().String(), id.NewGrantID().String())
		Expect(err).NotTo(HaveOccurred())

		By("closing historical writers before applying all production migrations")
		Expect(db.Close()).To(Succeed())
		Expect(postgres.MigrateTo(0)).To(Succeed())
		version, dirty, err := postgres.MigrationVersion()
		Expect(err).NotTo(HaveOccurred())
		Expect(version).To(Equal(uint(65)))
		Expect(dirty).To(BeFalse())

		By("starting the dual servers on the migrated store")
		env.store, err = storageadapter.NewAdapter(&config.Storage, logger)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(env.store.Close(context.Background())).To(Succeed()) })
		builder, err := bootstrap.NewTestServerBuilder(config, env.store, bootstrap.NewServerFactory(config, logger), logger)
		Expect(err).NotTo(HaveOccurred())
		env.enduser, err = builder.Build()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(env.enduser.Close)
		env.admin, err = bootstrap.NewAdminTestServer(env.enduser.App(), logger)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(env.admin.Close)
		env.google, env.slack = github, slack
		broker = &upgradeBroker{capabilityEnv: env}
		assertion, err := helpers.SignTestJWT(map[string]any{
			"sub": "ops-gateway", "iss": env.upstream.URL(), "aud": "token-exchange-broker",
			"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		}, env.upstream.GetPrivateKeyPEM())
		Expect(err).NotTo(HaveOccurred())
		broker.clientAssertion = assertion
	})

	// Spec: US2.1 — specs/20261127-140720-capability-model/spec.md (User Story 2, Scenario US2.1)
	It("converts each legacy set into a group with one capability per former service scope", example("storage-and-encryption.migrations.capability-conversion"), func() {
		set := broker.set("ops-tools")
		Expect(set.ID).To(Equal(journey2SetID))
		Expect(set.Capabilities).To(HaveLen(2))
		Expect(fact("github_capability", set.Capabilities[0].CanonicalID)).To(Equal("ops-tools-github-production"))
		Expect(fact("github_requirement", set.Capabilities[0].RequirementType)).To(Equal("mandatory"))
		Expect(fact("slack_capability", set.Capabilities[1].CanonicalID)).To(Equal("ops-tools-slack"))
		Expect(fact("slack_requirement", set.Capabilities[1].RequirementType)).To(Equal("optional"))

		groups := broker.groups()
		Expect(groups).To(HaveLen(1))
		Expect(fact("group_canonical_id", groups[0].CanonicalID)).To(Equal(ptr.To("ops-tools")))
		Expect(fact("group_name", groups[0].Name)).To(Equal("Ops Tools"))
		Expect(groups[0].Description).To(Equal("Repositories and team chat"))
		Expect(groups[0].Capabilities).To(Equal([]fixtures.CapabilityResponseBody{
			{ID: set.Capabilities[0].CapabilityID, CanonicalID: "ops-tools-github-production", Name: "GitHub Production",
				Description: "Migrated from permission set Ops Tools", ReadOnly: false,
				ServiceScopes: []fixtures.CapabilityServiceScopeBody{{ServiceID: journey2GitHubID, Scopes: []string{journey2GitHubScope}}}},
			{ID: set.Capabilities[1].CapabilityID, CanonicalID: "ops-tools-slack", Name: "Slack",
				Description: "Migrated from permission set Ops Tools", ReadOnly: false,
				ServiceScopes: []fixtures.CapabilityServiceScopeBody{{ServiceID: journey2SlackID, Scopes: []string{journey2SlackScope}}}},
		}))

		By("keeping the agent that references the set valid without changes")
		resp := broker.adminRequest(http.MethodGet, "/api/agents/"+journey2AgentID, nil)
		Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
		var agent map[string]any
		Expect(json.Unmarshal(resp.Body, &agent)).To(Succeed())
		Expect(agent["permission_sets"]).To(Equal([]any{map[string]any{"permission_set_id": journey2SetID, "requirement_type": "mandatory"}}))
		detail := capabilityDecode[consentAgentDetail](broker.userRequest(http.MethodGet, "/api/consent/agents/"+journey2AgentID, nil))
		Expect(detail.PermissionSets).To(HaveLen(1))
		Expect(detail.PermissionSets[0].PermissionSet.ServiceScopes).To(ConsistOf(
			And(HaveField("ServiceID", journey2GitHubID), HaveField("RequirementType", "mandatory")),
			And(HaveField("ServiceID", journey2SlackID), HaveField("RequirementType", "optional")),
		), "today's consent screen shows the same services as before the upgrade")
	})

	// Spec: US2.2 — specs/20261127-140720-capability-model/spec.md (User Story 2, Scenario US2.2)
	It("keeps effective scopes and granted_permission_sets for a grant that omitted an optional service", example("storage-and-encryption.migrations.capability-grant-omitted-service"), func() {
		capabilities := broker.capabilityIDs()
		status, body := broker.exchange("alice@example.com", journey2GitHubURI)
		Expect(status).To(Equal(http.StatusOK), "%v", body)
		Expect(body["granted_permission_sets"]).To(Equal(map[string]any{journey2SetID: []any{journey2GitHubID}}))
		Expect(body["principal"]).To(Equal("alice@example.com"))
		Expect(body["agent_id"]).To(Equal(journey2AgentID))

		permit := broker.permit("alice@example.com", journey2GitHubURI)
		Expect(fact("github_resource", permit["resource"])).To(HaveKeyWithValue("scopes", []any{journey2GitHubScope}), "the broker requests repo:read, as before the upgrade")
		Expect(permit["granted_capabilities"]).To(Equal([]any{
			map[string]any{"id": capabilities["ops-tools-github-production"], "canonical_id": "ops-tools-github-production"},
		}), "the capability generated for the omitted Slack service is not granted")

		By("refusing the omitted Slack service")
		status, body = broker.exchange("alice@example.com", journey2SlackURI)
		Expect(fact("omitted_service_status", status)).To(Equal(http.StatusForbidden))
		Expect(fact("omitted_service_error", body["error"])).To(Equal("access_denied"))

		By("keeping both services for the grant that included Slack")
		status, body = broker.exchange("bob@example.com", journey2SlackURI)
		Expect(status).To(Equal(http.StatusOK), "%v", body)
		Expect(body["granted_permission_sets"]).To(HaveKeyWithValue(journey2SetID, ConsistOf(journey2GitHubID, journey2SlackID)))
		Expect(broker.permit("bob@example.com", journey2SlackURI)["resource"]).To(HaveKeyWithValue("scopes", []any{journey2SlackScope}))
	})

	// Spec: US2.3 — specs/20261127-140720-capability-model/spec.md (User Story 2, Scenario US2.3)
	It("accepts today's consent request unchanged and yields the pre-upgrade scopes", example("storage-and-encryption.migrations.capability-consent-unchanged"), func() {
		capabilities := broker.capabilityIDs()
		resp := broker.consent(id.MustParseAgentID(journey2AgentID), map[string][]string{journey2SetID: {journey2GitHubID, journey2SlackID}})
		Expect(fact("consent_status", resp.Status)).To(Equal(http.StatusCreated), string(resp.Body))
		Expect(string(resp.Body)).NotTo(ContainSubstring("capabilit"), "the end-user response shape is unchanged")
		granted := capabilityDecode[struct {
			GrantedPermissionSets map[string][]string `json:"granted_permission_sets"`
		}](resp).GrantedPermissionSets
		Expect(granted).To(HaveKeyWithValue(journey2SetID, ConsistOf(journey2GitHubID, journey2SlackID)))
		grant := broker.storedGrant(id.MustParseAgentID(journey2AgentID))
		Expect(grant).NotTo(BeNil())
		Expect(grantedCapabilities(grant, journey2SetID)).To(ConsistOf(
			id.MustParseCapabilityID(capabilities["ops-tools-github-production"]),
			id.MustParseCapabilityID(capabilities["ops-tools-slack"]),
		))

		By("exchanging with the pre-upgrade scopes for each service")
		for _, service := range []struct{ resource, scope string }{{journey2GitHubURI, journey2GitHubScope}, {journey2SlackURI, journey2SlackScope}} {
			status, body := broker.exchange("alice@example.com", service.resource)
			Expect(status).To(Equal(http.StatusOK), "%s: %v", service.resource, body)
			Expect(broker.permit("alice@example.com", service.resource)["resource"]).To(HaveKeyWithValue("scopes", []any{service.scope}))
		}
	})
})
