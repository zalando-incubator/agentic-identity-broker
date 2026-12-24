package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	consenthttp "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/consent"
	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	domainstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// PrincipalKindUpgradeFixture owns Journey 4's historical database and upgraded dual servers.
// Construct it in BeforeEach; cleanup closes both listeners and jobs before dropping the database.
type PrincipalKindUpgradeFixture struct {
	Postgres           *bootstrap.PostgresFixture
	DB                 *sql.DB
	Store              *storageadapter.Adapter
	Admin              *bootstrap.TestServer
	EndUser            *bootstrap.TestServer
	AgentID            id.AgentID
	ServiceID          id.ServiceID
	SetID              id.PermissionSetID
	CapabilityID       id.CapabilityID
	HumanGrantID       id.GrantID
	HumanSessionID     id.SessionID
	HumanGrantBefore   json.RawMessage
	HumanSessionBefore json.RawMessage
}

// NewPrincipalKindUpgradeFixture seeds and reads the old schema without starting an old broker.
// Only the fully migrated database is ever opened by the production Builder.
func NewPrincipalKindUpgradeFixture() *PrincipalKindUpgradeFixture {
	ctx := context.Background()
	f := &PrincipalKindUpgradeFixture{
		AgentID:      id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		ServiceID:    id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010"),
		SetID:        id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001"),
		CapabilityID: id.MustParseCapabilityID("660e8400-e29b-41d4-a716-446655440001"),
		HumanGrantID: id.NewGrantID(),
	}
	var err error
	f.Postgres, err = bootstrap.NewPostgresFixtureAtVersion(ctx, 58)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.Postgres.Close(context.Background())).To(Succeed()) })
	f.DB, err = sql.Open("pgx", f.Postgres.ConnectionURL)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.DB.Close()).To(Succeed()) })
	version, dirty, err := f.Postgres.MigrationVersion()
	Expect(err).NotTo(HaveOccurred())
	Expect(version).To(Equal(uint(58)))
	Expect(dirty).To(BeFalse())

	// SQL keeps historical setup independent of kind-aware repository signatures and workers.
	_, err = f.DB.ExecContext(ctx, principalKindHistoricalCast)
	Expect(err).NotTo(HaveOccurred())
	selection, err := json.Marshal([]map[string]any{{"permission_set_id": f.SetID.String(), "granted_capability_ids": []string{f.CapabilityID.String()}}})
	Expect(err).NotTo(HaveOccurred())
	_, err = f.DB.ExecContext(ctx, `INSERT INTO user_grants
  (id, principal, agent_id, granted_permission_sets, created_at, updated_at)
  VALUES ($1,$2,$3,$4,'2026-12-11 08:00:00','2026-12-11 08:00:00')`,
		f.HumanGrantID, f.AgentID.String(), f.AgentID, selection)
	Expect(err).NotTo(HaveOccurred())
	session := fixtures.SessionForServiceWithScopes(f.AgentID.String(), f.ServiceID, []string{"read"})
	f.HumanSessionID = session.ID
	_, err = f.DB.ExecContext(ctx, `INSERT INTO user_sessions
  (id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type,
   access_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at, upstream_client_id)
  VALUES ($1,$2,$3,$4,$5,$6,$7,ARRAY['read'],$8,$9,$10,$11,'platform-client')`,
		session.ID, session.Principal, session.ServiceID, session.EncryptedAccessToken, session.EncryptedRefreshToken,
		session.TokenType, session.AccessTokenExpiresAt, session.EncryptionContext, session.InitiatedAt, session.CreatedAt, session.UpdatedAt)
	Expect(err).NotTo(HaveOccurred())
	Expect(f.DB.QueryRowContext(ctx, `SELECT jsonb_build_object(
  'id', id, 'principal', principal, 'agent_id', agent_id, 'granted_permission_sets', granted_permission_sets,
  'valid_until', valid_until, 'created_at', created_at, 'updated_at', updated_at)
  FROM user_grants WHERE id=$1`, f.HumanGrantID).Scan(&f.HumanGrantBefore)).To(Succeed())
	Expect(f.DB.QueryRowContext(ctx, `SELECT jsonb_build_object(
  'id', id, 'principal', principal, 'service_id', service_id,
  'encrypted_access_token', encode(encrypted_access_token,'hex'),
  'encrypted_refresh_token', encode(encrypted_refresh_token,'hex'),
  'scope', scope, 'encryption_context', encryption_context, 'token_type', token_type,
  'access_token_expires_at', access_token_expires_at, 'created_at', created_at, 'updated_at', updated_at)
  FROM user_sessions WHERE id=$1`, f.HumanSessionID).Scan(&f.HumanSessionBefore)).To(Succeed())

	// No broker or job runs during this stop-the-world transition (research R18).
	Expect(f.Postgres.MigrateTo(63)).To(Succeed())
	version, dirty, err = f.Postgres.MigrationVersion()
	Expect(err).NotTo(HaveOccurred())
	Expect(version).To(Equal(uint(63)))
	Expect(dirty).To(BeFalse())
	// Migrations 064 and 065 add the service-account session and Agent icon columns that the current broker needs.
	Expect(f.Postgres.MigrateTo(65)).To(Succeed())
	logger := bootstrap.TestLogger(slog.LevelWarn)
	config := fixtures.LocalConfig()
	config.DomainEvents = fixtures.DomainEventConfig(f.Postgres.ConnectionURL, true).DomainEvents
	config.Storage = ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: f.Postgres.ConnectionURL}, Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}
	f.Store, err = storageadapter.NewAdapter(&config.Storage, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.Store.Close(context.Background())).To(Succeed()) })
	builder, err := bootstrap.NewTestServerBuilder(config, f.Store, bootstrap.NewServerFactory(config, logger), logger)
	Expect(err).NotTo(HaveOccurred())
	f.EndUser, err = builder.Build()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(f.EndUser.Close)
	f.Admin, err = bootstrap.NewAdminTestServer(f.EndUser.App(), logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(f.Admin.CloseListener)
	return f
}

const principalKindHistoricalCast = `
 INSERT INTO thirdparty_oauth2_services
  (id, canonical_id, display_name, client_id, issuer_uri, enable_discovery, token_endpoint,
   authorize_endpoint, token_endpoint_auth_method, scopes)
 VALUES ('880e8400-e29b-41d4-a716-446655440010','platform','Platform','platform-client',
  'https://platform.example.com',false,'https://platform.example.com/token',
  'https://platform.example.com/authorize','none','[{"scope_value":"read","description":"Read"}]');
 INSERT INTO capability_groups (id, canonical_id, name, description)
 VALUES ('660e8400-e29b-41d4-a716-446655440010','platform','Platform','Platform capabilities');
 INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only)
 VALUES ('660e8400-e29b-41d4-a716-446655440001','660e8400-e29b-41d4-a716-446655440010',0,'platform-read','Read','Read platform issues',true);
 INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
 VALUES ('660e8400-e29b-41d4-a716-446655440001','880e8400-e29b-41d4-a716-446655440010',0,'["read"]');
 INSERT INTO permission_sets (id, canonical_id, name, description)
 VALUES ('770e8400-e29b-41d4-a716-446655440001','reader','Reader','Read platform issues');
 INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
 VALUES ('770e8400-e29b-41d4-a716-446655440001','660e8400-e29b-41d4-a716-446655440001',0,'mandatory');
 INSERT INTO agents (id, display_name, description, external_id, permission_sets)
 VALUES ('550e8400-e29b-41d4-a716-446655440000','Triage bot','Triages platform issues','platform/triage-bot',
  '[{"permission_set_id":"770e8400-e29b-41d4-a716-446655440001","requirement_type":"mandatory"}]');
`

var _ = Describe("Principal kind isolation", func() {
	var (
		fixture           *PrincipalKindUpgradeFixture
		selfGrantPath     string
		humanGrantPath    string
		sessionPath       string
		machineSession    id.SessionID
		accountCredential string
	)

	request := func(server *bootstrap.TestServer, method, path, principal string, body any, status int) helpers.CapturedResponse {
		var reader io.Reader
		headers := map[string]string{}
		if body != nil {
			encoded, err := json.Marshal(body)
			Expect(err).NotTo(HaveOccurred())
			reader = bytes.NewReader(encoded)
			headers["Content-Type"] = "application/json"
		}
		response, err := server.DirectRequest(method, path, principal, headers, reader)
		Expect(err).NotTo(HaveOccurred())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		encoded, err := io.ReadAll(response.Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(status), string(encoded))
		return helpers.CapturedResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Body: encoded}
	}
	admin := func(method, path string, body any, status int) helpers.CapturedResponse {
		return request(fixture.Admin, method, path, fixtures.AdminPrincipal().String(), body, status)
	}
	human := func(method, path string, body any, status int) helpers.CapturedResponse {
		return request(fixture.EndUser, method, path, fixture.AgentID.String(), body, status)
	}
	storedState := func(kind string) string {
		var state string
		Expect(fixture.DB.QueryRowContext(context.Background(), `SELECT jsonb_build_object(
 'grants', (SELECT COALESCE(jsonb_agg(jsonb_build_object(
   'id', id, 'principal_kind', principal_kind, 'principal', principal, 'agent_id', agent_id,
   'granted_permission_sets', granted_permission_sets, 'valid_until', valid_until,
   'version', version, 'created_at', created_at, 'updated_at', updated_at) ORDER BY id), '[]'::jsonb)
   FROM user_grants WHERE principal_kind=$1 AND principal=$2),
 'sessions', (SELECT COALESCE(jsonb_agg(jsonb_build_object(
   'id', id, 'principal_kind', principal_kind, 'principal', principal, 'service_id', service_id,
   'encrypted_access_token', encode(encrypted_access_token,'hex'),
   'encrypted_refresh_token', encode(encrypted_refresh_token,'hex'), 'token_type', token_type,
   'access_token_expires_at', access_token_expires_at, 'refresh_rejected_at', refresh_token_expires_at,
   'scope', scope, 'encryption_context', encryption_context, 'initiated_at', initiated_at,
   'created_at', created_at, 'updated_at', updated_at, 'callback_id', callback_id,
   'upstream_client_id', upstream_client_id) ORDER BY id), '[]'::jsonb)
   FROM user_sessions WHERE principal_kind=$1 AND principal=$2))`, kind, fixture.AgentID.String()).Scan(&state)).To(Succeed())
		return state
	}
	refreshState := func() string {
		var state string
		Expect(fixture.DB.QueryRowContext(context.Background(), `SELECT COALESCE(jsonb_agg(jsonb_build_object(
 'signature', signature, 'request_id', request_id, 'principal', principal, 'agent_id', agent_id,
 'client_id', client_id, 'grant_id', grant_id, 'scope', scope, 'expires_at', expires_at,
 'used_at', used_at, 'created_at', created_at, 'email', email, 'display_name', display_name,
 'client_auth_method', client_auth_method) ORDER BY signature), '[]'::jsonb)
 FROM refresh_token_sessions WHERE principal=$1 AND agent_id=$2`, fixture.AgentID.String(), fixture.AgentID).Scan(&state)).To(Succeed())
		return state
	}
	grantBody := func(until *time.Time) map[string]any {
		body := map[string]any{"granted_permission_sets": map[string][]string{
			fixture.SetID.String(): {fixture.ServiceID.String()},
		}}
		if until != nil {
			body["valid_until"] = until
		}
		return body
	}
	selfGrant := func(until time.Time, status int) helpers.CapturedResponse {
		response := admin(http.MethodPut, selfGrantPath, selfGrantBody{ValidUntil: &until}, status)
		Expect(response.Header.Get("ETag")).NotTo(BeEmpty())
		var body selfGrantBody
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		Expect(body.GrantedPermissionSets).To(Equal([]selfGrantEntry{{
			PermissionSetID: fixture.SetID.String(), GrantedCapabilityIDs: []string{fixture.CapabilityID.String()},
		}}))
		Expect(body.ValidUntil).To(HaveValue(BeTemporally("==", until)))
		return response
	}
	tokenRequest := func(form url.Values, status int) map[string]any {
		form.Set("client_id", fixture.AgentID.String())
		response, err := fixture.EndUser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		Expect(err).NotTo(HaveOccurred())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		var body map[string]any
		Expect(json.NewDecoder(response.Body).Decode(&body)).To(Succeed())
		Expect(response.StatusCode).To(Equal(status), "%v", body)
		return body
	}
	issueRefresh := func() string {
		verifier := helpers.PKCEVerifier()
		response := human(http.MethodGet, "/oauth2/authorize?"+url.Values{
			"response_type": {"code"}, "client_id": {fixture.AgentID.String()},
			"redirect_uri": {"https://client.example.com/cb"}, "state": {"principal-kind-isolation"},
			"scope": {"read offline_access"}, "code_challenge": {helpers.GenerateCodeChallenge(verifier)},
			"code_challenge_method": {"S256"},
		}.Encode(), nil, http.StatusFound)
		location, err := url.Parse(response.Header.Get("Location"))
		Expect(err).NotTo(HaveOccurred())
		Expect(location.Query().Get("state")).To(Equal("principal-kind-isolation"))
		Expect(location.Query().Get("code")).NotTo(BeEmpty())
		body := tokenRequest(url.Values{
			"grant_type": {"authorization_code"}, "code": {location.Query().Get("code")},
			"redirect_uri": {"https://client.example.com/cb"}, "code_verifier": {verifier},
		}, http.StatusOK)
		Expect(body["refresh_token"]).To(BeAssignableToTypeOf(""))
		Expect(body["refresh_token"]).NotTo(BeEmpty())
		return body["refresh_token"].(string)
	}
	readHumanGrant := func() *consenthttp.GrantResponse {
		response := human(http.MethodGet, humanGrantPath, nil, http.StatusOK)
		var body struct {
			Data *consenthttp.GrantResponse `json:"data"`
		}
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		return body.Data
	}
	assertHumanViews := func(hasGrant, hasSession bool) {
		grant := readHumanGrant()
		if hasGrant {
			Expect(grant).NotTo(BeNil())
			Expect(grant.Principal).To(Equal(fixture.AgentID.String()))
			Expect(grant.AgentID).To(Equal(fixture.AgentID.String()))
			Expect(grant.GrantedPermissionSets).To(Equal(map[string][]string{fixture.SetID.String(): {fixture.ServiceID.String()}}))
		} else {
			Expect(grant).To(BeNil(), "an agent grant must not appear as human consent")
		}
		delegations := human(http.MethodGet, "/api/consent/agents", nil, http.StatusOK)
		var list consenthttp.GetAgentDelegationsResponse
		Expect(json.Unmarshal(delegations.Body, &list)).To(Succeed())
		if hasGrant {
			Expect(list.Data).To(HaveLen(1))
			Expect(list.Data[0].AgentID).To(Equal(fixture.AgentID))
			Expect(list.Data[0].ActiveGrantCount).To(Equal(1))
		} else {
			Expect(list.Data).To(BeEmpty())
		}
		detail := human(http.MethodGet, "/api/consent/agents/"+fixture.AgentID.String(), nil, http.StatusOK)
		var consent consenthttp.GetAgentDetailResponse
		Expect(json.Unmarshal(detail.Body, &consent)).To(Succeed())
		if hasSession {
			Expect(consent.Data.ActiveSessionIDs).To(ConsistOf(fixture.ServiceID.String()))
		} else {
			Expect(consent.Data.ActiveSessionIDs).To(BeEmpty(), "machine sessions cannot satisfy human consent")
		}
		sessions := human(http.MethodGet, "/api/third-party/sessions", nil, http.StatusOK)
		var sessionList struct {
			Data struct {
				Sessions []domainstorage.UserSessionSummary `json:"sessions"`
			} `json:"data"`
		}
		Expect(json.Unmarshal(sessions.Body, &sessionList)).To(Succeed())
		if hasSession {
			Expect(sessionList.Data.Sessions).To(HaveLen(1))
			Expect(sessionList.Data.Sessions[0].ID).To(Equal(fixture.HumanSessionID))
			Expect(sessionList.Data.Sessions[0].Scope).To(ConsistOf("read"))
			expectedDependents := 0
			if hasGrant {
				expectedDependents = 1
			}
			Expect(sessionList.Data.Sessions[0].DependentAgentCount).To(Equal(expectedDependents))
			response := human(http.MethodGet, sessionPath, nil, http.StatusOK)
			var details struct {
				Data struct {
					Session domainstorage.UserSessionDetails `json:"session"`
				} `json:"data"`
			}
			Expect(json.Unmarshal(response.Body, &details)).To(Succeed())
			Expect(details.Data.Session.ID).To(Equal(fixture.HumanSessionID))
			Expect(details.Data.Session.Principal.String()).To(Equal(fixture.AgentID.String()))
			Expect(details.Data.Session.Scope).To(ConsistOf("read"))
			Expect(details.Data.Session.DependentAgentCount).To(Equal(expectedDependents))
			Expect(string(response.Body)).NotTo(ContainSubstring(accountCredential))
		} else {
			Expect(sessionList.Data.Sessions).To(BeEmpty())
			human(http.MethodGet, sessionPath, nil, http.StatusNotFound)
		}
		for _, response := range []helpers.CapturedResponse{detail, sessions} {
			Expect(string(response.Body)).NotTo(ContainSubstring(machineSession.String()))
			Expect(string(response.Body)).NotTo(ContainSubstring("machine-only"))
			Expect(string(response.Body)).NotTo(ContainSubstring("signed_jwt"))
			Expect(string(response.Body)).NotTo(ContainSubstring(accountCredential))
		}
	}

	BeforeEach(func() {
		fixture = NewPrincipalKindUpgradeFixture()
		selfGrantPath = "/api/agents/" + fixture.AgentID.String() + "/self-grant"
		humanGrantPath = "/api/consent/agents/" + fixture.AgentID.String() + "/grants"
		sessionPath = "/api/third-party/" + fixture.ServiceID.String() + "/session"
		humanBefore := storedState("human")
		accountCredential = fixtures.ServiceAccountTokenT1()
		account := admin(http.MethodPost, "/api/services/"+fixture.ServiceID.String()+"/service-accounts",
			fixtures.ServiceAccountCreateBody("platform-triage", []string{"read"}, accountCredential), http.StatusCreated)
		created, err := account.Object()
		Expect(err).NotTo(HaveOccurred())
		accountID, ok := created["id"].(string)
		Expect(ok).To(BeTrue())
		Expect(accountID).NotTo(BeEmpty())
		accountUUID, err := id.ParseServiceAccountID(accountID)
		Expect(err).NotTo(HaveOccurred())
		Expect(storedState("human")).To(Equal(humanBefore))
		session := fixtures.SessionForServiceWithScopes(fixture.AgentID.String(), fixture.ServiceID, []string{"read", "machine-only"})
		session.PrincipalKind = id.PrincipalKindAgent
		session.EncryptedAccessToken = fixtures.EncryptedToken(fixture.ServiceID.String(), "machine-only-access")
		session.EncryptedRefreshToken = nil
		accountVersion := int64(1)
		session.ServiceAccountID = &accountUUID
		session.ServiceAccountVersion = &accountVersion
		session.RequestedScopes = []string{"read"}
		machineSession = session.ID
		Expect(fixtures.SeedAgentKindSession(context.Background(), fixture.DB, fixture.AgentID, session)).To(Succeed())
		Expect(storedState("human")).To(Equal(humanBefore))
		agentBefore := storedState("agent")
		admin(http.MethodPut, "/api/agents/"+fixture.AgentID.String(), map[string]any{
			"display_name": "Triage bot", "description": "Triages platform issues", "external_id": "platform/triage-bot",
			"redirect_uris":         []string{"https://client.example.com/cb"},
			"permission_sets":       []fixtures.AgentPermissionSetBody{{PermissionSetID: fixture.SetID.String(), RequirementType: "mandatory"}},
			"service_account_links": map[string]string{fixture.ServiceID.String(): accountID},
		}, http.StatusOK)
		Expect(storedState("human")).To(Equal(humanBefore))
		Expect(storedState("agent")).To(Equal(agentBefore))
	})

	Context("when an operator manages a colliding self-grant", func() {
		// Scenario 4.1 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 4).
		It("leaves a same-text human grant unchanged through self-grant create, replace and delete", example("consent-and-delegation.agent-identity.self-grant-leaves-user"), func() {
			agentBefore := storedState("agent")
			token := issueRefresh()
			Expect(storedState("agent")).To(Equal(agentBefore))
			humanBefore, refreshBefore := storedState("human"), refreshState()
			Expect(refreshBefore).NotTo(Equal("[]"))
			ledgerBefore := helpers.CommittedDomainEvents(fixture.DB)
			Expect(ledgerBefore).To(BeEmpty())
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			created := selfGrant(until, http.StatusCreated)
			createdState := storedState("agent")
			Expect(createdState).NotTo(Equal(agentBefore))
			Expect(storedState("human")).To(Equal(humanBefore))
			Expect(refreshState()).To(Equal(refreshBefore))
			Expect(helpers.CommittedDomainEvents(fixture.DB)).To(Equal(ledgerBefore))
			assertHumanViews(true, true)
			Expect(readHumanGrant().ID).To(Equal(fixture.HumanGrantID.String()))

			replaced := selfGrant(until.Add(time.Hour), http.StatusOK)
			Expect(replaced.Header.Get("ETag")).NotTo(Equal(created.Header.Get("ETag")))
			Expect(storedState("agent")).NotTo(Equal(createdState))
			Expect(storedState("human")).To(Equal(humanBefore))
			Expect(refreshState()).To(Equal(refreshBefore))
			Expect(helpers.CommittedDomainEvents(fixture.DB)).To(Equal(ledgerBefore))
			admin(http.MethodDelete, selfGrantPath, nil, http.StatusNoContent)
			Expect(storedState("agent")).To(Equal(agentBefore), "only the self-grant is removed, not its agent-kind session")
			Expect(storedState("human")).To(Equal(humanBefore))
			Expect(refreshState()).To(Equal(refreshBefore))
			Expect(helpers.CommittedDomainEvents(fixture.DB)).To(Equal(ledgerBefore))
			admin(http.MethodGet, selfGrantPath, nil, http.StatusNotFound)
			assertHumanViews(true, true)
			rotated := tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}, http.StatusOK)
			Expect(rotated["refresh_token"]).NotTo(BeEmpty())
			Expect(rotated["refresh_token"]).NotTo(Equal(token))
			Expect(storedState("agent")).To(Equal(agentBefore))
			Expect(storedState("human")).To(Equal(humanBefore))
			Expect(fact("ledger_events", helpers.CommittedDomainEvents(fixture.DB))).To(Equal(ledgerBefore))
		})
	})

	Context("when the human manages grants and sessions with identical owner text", func() {
		// Scenario 4.2 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 4).
		It("shows and changes only human-kind grants and sessions in human flows", example("consent-and-delegation.agent-identity.user-flows"), func() {
			humanBefore := storedState("human")
			selfGrant(time.Now().Add(2*time.Hour).UTC().Truncate(time.Second), http.StatusCreated)
			Expect(storedState("human")).To(Equal(humanBefore))
			agentBefore := storedState("agent")
			selfBefore := admin(http.MethodGet, selfGrantPath, nil, http.StatusOK)
			for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
				human(method, selfGrantPath, map[string]any{}, http.StatusNotFound)
				Expect(storedState("human")).To(Equal(humanBefore))
				Expect(storedState("agent")).To(Equal(agentBefore))
			}
			assertHumanViews(true, true)
			token := issueRefresh()
			Expect(storedState("agent")).To(Equal(agentBefore))

			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			human(http.MethodPost, humanGrantPath, grantBody(&until), http.StatusCreated)
			Expect(readHumanGrant().ValidUntil).To(HaveValue(BeTemporally("==", until)))
			Expect(storedState("agent")).To(Equal(agentBefore))
			human(http.MethodDelete, humanGrantPath, nil, http.StatusNoContent)
			Expect(storedState("agent")).To(Equal(agentBefore))
			assertHumanViews(false, true)
			events := helpers.CommittedDomainEvents(fixture.DB)
			Expect(events).To(HaveLen(1))
			Expect(fact("ledger_event", events[0].Event)).To(Equal("consent.grant.revoked"))
			Expect(events[0].Principal).To(HaveValue(Equal(fixture.AgentID.String())))
			var remaining, total int
			Expect(fixture.DB.QueryRowContext(context.Background(), `SELECT COUNT(*), COUNT(*) FILTER (WHERE used_at IS NULL)
 FROM refresh_token_sessions WHERE principal=$1 AND agent_id=$2`, fixture.AgentID.String(), fixture.AgentID).Scan(&total, &remaining)).To(Succeed())
			Expect(total).To(BeNumerically(">", 0))
			Expect(fact("usable_refresh_tokens", remaining)).To(BeZero(), "human revocation must revoke its local refresh sessions")
			denied := tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}, http.StatusBadRequest)
			Expect(denied["error"]).To(Equal("invalid_grant"))
			Expect(denied).NotTo(HaveKey("access_token"))
			Expect(storedState("agent")).To(Equal(agentBefore))

			human(http.MethodPost, humanGrantPath, grantBody(nil), http.StatusCreated)
			Expect(storedState("agent")).To(Equal(agentBefore))
			assertHumanViews(true, true)
			human(http.MethodDelete, humanGrantPath, nil, http.StatusNoContent)
			Expect(storedState("agent")).To(Equal(agentBefore))
			human(http.MethodDelete, sessionPath, nil, http.StatusOK)
			Expect(storedState("agent")).To(Equal(agentBefore))
			assertHumanViews(false, false)
			Expect(storedState("human")).To(MatchJSON(`{"grants":[],"sessions":[]}`))
			human(http.MethodPost, humanGrantPath, grantBody(nil), http.StatusBadRequest)
			Expect(storedState("agent")).To(Equal(agentBefore))
			Expect(readHumanGrant()).To(BeNil(), "the agent session cannot be borrowed to recreate human consent")
			Expect(storedState("human")).To(MatchJSON(`{"grants":[],"sessions":[]}`))
			after := admin(http.MethodGet, selfGrantPath, nil, http.StatusOK)
			Expect(after.Body).To(MatchJSON(selfBefore.Body))
			Expect(after.Header.Get("ETag")).To(Equal(selfBefore.Header.Get("ETag")))
		})
	})

	Context("when UUID-looking human records cross the stopped-broker upgrade", func() {
		// Scenario 4.3 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 4).
		It("keeps grants and sessions from before the upgrade as human", example("storage-and-encryption.migrations.principal-kind-upgrade"), func() {
			var grant, session json.RawMessage
			Expect(fixture.DB.QueryRowContext(context.Background(), `SELECT jsonb_build_object(
 'id', id, 'principal', principal, 'agent_id', agent_id, 'granted_permission_sets', granted_permission_sets,
 'valid_until', valid_until, 'created_at', created_at, 'updated_at', updated_at)
 FROM user_grants WHERE id=$1 AND principal_kind='human' AND version=1`, fixture.HumanGrantID).Scan(&grant)).To(Succeed())
			Expect(grant).To(MatchJSON(fixture.HumanGrantBefore))
			Expect(fixture.DB.QueryRowContext(context.Background(), `SELECT jsonb_build_object(
 'id', id, 'principal', principal, 'service_id', service_id,
 'encrypted_access_token', encode(encrypted_access_token,'hex'),
 'encrypted_refresh_token', encode(encrypted_refresh_token,'hex'),
 'scope', scope, 'encryption_context', encryption_context, 'token_type', token_type,
 'access_token_expires_at', access_token_expires_at, 'created_at', created_at, 'updated_at', updated_at)
 FROM user_sessions WHERE id=$1 AND principal_kind='human'`, fixture.HumanSessionID).Scan(&session)).To(Succeed())
			Expect(session).To(MatchJSON(fixture.HumanSessionBefore))
			humanBefore := storedState("human")
			assertHumanViews(true, true)
			selfGrant(time.Now().Add(time.Hour).UTC().Truncate(time.Second), http.StatusCreated)
			Expect(storedState("human")).To(Equal(humanBefore))
			agentBefore := storedState("agent")
			assertHumanViews(true, true)
			Expect(readHumanGrant().ID).To(Equal(fixture.HumanGrantID.String()))
			human(http.MethodPost, humanGrantPath, grantBody(nil), http.StatusCreated)
			Expect(storedState("agent")).To(Equal(agentBefore))
			human(http.MethodDelete, humanGrantPath, nil, http.StatusNoContent)
			Expect(storedState("agent")).To(Equal(agentBefore))
			human(http.MethodDelete, sessionPath, nil, http.StatusOK)
			Expect(storedState("agent")).To(Equal(agentBefore))
			assertHumanViews(false, false)
			Expect(storedState("human")).To(MatchJSON(`{"grants":[],"sessions":[]}`))
			admin(http.MethodGet, selfGrantPath, nil, http.StatusOK)
		})
	})
})
