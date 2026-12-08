package oauth2server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	dstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

const (
	scopePublicURL = "https://broker.example.com"
	githubScope    = scopePublicURL + "/sessions/github"
	scopeCallback  = "http://localhost:8080/callback"
	scopeVerifier  = "service-scope-verifier-1234567890123456789012"
)

var scopeGitHubID = id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010")

type scopeServices struct {
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	calls    int
	err      error
}

func (s *scopeServices) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	if service, ok := s.services[serviceID]; ok {
		return service, nil
	}
	return nil, ports.ErrNotFound
}

func (s *scopeServices) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	for _, service := range s.services {
		if service.CanonicalID != nil && *service.CanonicalID == canonicalID {
			return service, nil
		}
	}
	return nil, ports.ErrNotFound
}

type scopePermissionSets struct{}

func (scopePermissionSets) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*dstorage.PermissionSet, error) {
	sets := make([]*dstorage.PermissionSet, len(ids))
	for i, setID := range ids {
		sets[i] = scopeCatalog.Set(setID, "Set", scopeGitHubRepo)
	}
	return sets, nil
}

// scopeCatalog defines one capability per (permission set, service) pair, the shape migration
// 055 produces; every fixture permission set needs repo on GitHub.
var (
	scopeCatalog    = capabilitytest.New()
	scopeGitHubRepo = capabilitytest.ServiceScope{ServiceID: scopeGitHubID, Scopes: []string{"repo"}}
)

// scopeGrant returns a grant entry holding setID's GitHub capability.
func scopeGrant(setID id.PermissionSetID) dstorage.GrantedPermissionSetEntry {
	scopeCatalog.Entries(setID, scopeGitHubRepo)
	return scopeCatalog.Grant(setID, scopeGitHubID)
}

type scopeSnapshots struct {
	snapshot servicescope.SessionSnapshot
}

func (s *scopeSnapshots) ServiceSessionSnapshot(context.Context, id.Principal, id.ServiceID) servicescope.SessionSnapshot {
	return s.snapshot
}

type serviceScopeFixture struct {
	provider  *Provider
	agents    ports.AgentRepository
	agent     *dstorage.Agent
	secret    string
	services  *scopeServices
	snapshots *scopeSnapshots
	refreshes ports.RefreshTokenSessionRepository
}

func newServiceScopeFixture(t *testing.T, loggers ...*slog.Logger) *serviceScopeFixture {
	t.Helper()
	provider, agentRepo, _ := newTestProvider(t, loggers...)
	agent, _, secret := setupTestCredentials(t, provider, agentRepo)
	agent.RedirectURIs = []string{scopeCallback}
	agent.AllowedScopes = []string{"read"}
	agent.ServiceRequirements = []dstorage.ServiceRequirement{{ServiceID: scopeGitHubID, RequirementType: dstorage.RequirementTypeOptional, RequiredScopes: []string{"repo"}}}
	require.NoError(t, agentRepo.Update(context.Background(), agent))
	services := &scopeServices{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{
		scopeGitHubID: {ID: scopeGitHubID, CanonicalID: ptr.To("github")},
	}}
	snapshots := &scopeSnapshots{snapshot: servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo"}}}
	provider.WithServiceScopes(servicescope.NewResolver(services, scopePermissionSets{}, scopeCatalog, scopePublicURL), servicescope.NewEvaluator(scopePermissionSets{}, scopeCatalog, snapshots))
	grant, err := provider.fositeStorage.verifier.(*testConsentVerifier).grants.FindByPrincipalAndAgent(context.Background(), id.Principal("user@example.com"), agent.ID)
	require.NoError(t, err)
	grant.GrantedPermissionSets = []dstorage.GrantedPermissionSetEntry{scopeGrant(agent.PermissionSets[0].PermissionSetID)}
	require.NoError(t, provider.fositeStorage.verifier.(*testConsentVerifier).grants.Update(context.Background(), grant))
	return &serviceScopeFixture{provider: provider, agents: agentRepo, agent: agent, secret: secret, services: services, snapshots: snapshots, refreshes: provider.fositeStorage.refreshRepo}
}

func (f *serviceScopeFixture) authorize(t *testing.T, scope string) (string, error) {
	t.Helper()
	return f.provider.HandleAuthorize(context.Background(), f.agent.ID.String(), scopeCallback, "code", scope, "state",
		generateS256Challenge(scopeVerifier), "S256", id.NewPrincipal("user@example.com"))
}

func (f *serviceScopeFixture) exchange(code string) (*ports.TokenResponse, error) {
	return f.provider.HandleAuthorizationCodeExchange(context.Background(), f.agent.ID.String(), ports.ClientCredentials{Secret: f.secret}, code, scopeCallback, scopeVerifier)
}

func (f *serviceScopeFixture) storedScope(t *testing.T, refreshToken string) string {
	t.Helper()
	session, err := f.refreshes.FindBySignature(context.Background(), f.provider.refreshStrategy.RefreshTokenSignature(context.Background(), refreshToken))
	require.NoError(t, err)
	return session.Scope
}

// Local issuance from specs/055-incremental-service-authorization (FR-002, FR-019–FR-020, API-LOCAL-SCOPES).
func TestProviderVirtualServiceScopeIssuance(t *testing.T) {
	t.Run("virtual scopes bypass the allow-list and keep their exact form through code exchange", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		code, err := f.authorize(t, "read offline_access "+githubScope)
		require.NoError(t, err)
		resp, err := f.exchange(code)
		require.NoError(t, err)
		assert.Equal(t, "read offline_access "+githubScope, resp.Scope)
		assert.Contains(t, strings.Fields(decodeJWTPayload(t, resp.AccessToken)["scope"].(string)), githubScope)
		assert.Equal(t, "read offline_access "+githubScope, f.storedScope(t, resp.RefreshToken))
	})

	t.Run("ordinary scopes keep allow-list enforcement", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		_, err := f.authorize(t, "write "+githubScope)
		assert.ErrorIs(t, err, ErrInvalidScope)
	})

	t.Run("a malformed broker scope fails closed", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		_, err := f.authorize(t, "read "+githubScope+"/")
		assert.ErrorIs(t, err, ErrInvalidScope)
	})

	t.Run("code exchange does not recheck the service authorize already checked", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		code, err := f.authorize(t, "read offline_access "+githubScope)
		require.NoError(t, err)
		f.services.services[scopeGitHubID].CanonicalID = ptr.To("github-production")
		_, err = f.exchange(code)
		require.NoError(t, err)
		assert.Zero(t, f.services.calls)
	})

	t.Run("PKCE and code replay protections still apply", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		code, err := f.authorize(t, "read "+githubScope)
		require.NoError(t, err)
		_, err = f.provider.HandleAuthorizationCodeExchange(context.Background(), f.agent.ID.String(), ports.ClientCredentials{Secret: f.secret}, code, scopeCallback, "wrong-"+scopeVerifier)
		require.Error(t, err)
		code, err = f.authorize(t, "read "+githubScope)
		require.NoError(t, err)
		_, err = f.exchange(code)
		require.NoError(t, err)
		_, err = f.exchange(code)
		assert.ErrorIs(t, err, ErrInvalidGrant)
	})
}

func decodeJWTPayload(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, json.Unmarshal(payload, &claims))
	return claims
}

func (f *serviceScopeFixture) refresh(token, scope string) (*ports.TokenResponse, error) {
	return f.provider.HandleRefreshToken(context.Background(), f.agent.ID.String(), ports.ClientCredentials{Secret: f.secret}, token, scope)
}

func requireRFC6749(t *testing.T, err error, code, description string) {
	t.Helper()
	var rfcErr *RFC6749Error
	require.ErrorAs(t, err, &rfcErr)
	assert.Equal(t, code, rfcErr.Code())
	assert.Equal(t, description, rfcErr.Description())
}

// Refresh widening and narrowing from specs/055-incremental-service-authorization (FR-012, US1 S2,
// API-LOCAL-SCOPES; RFC 6749 §6).
func TestProviderRefreshServiceScopeWidening(t *testing.T) {
	for _, allowList := range [][]string{{"read"}, nil} {
		t.Run(strings.Join(allowList, ",")+" allow-list", func(t *testing.T) {
			f := newServiceScopeFixture(t)
			f.agent.AllowedScopes = allowList
			require.NoError(t, f.agents.Update(context.Background(), f.agent))
			code, err := f.authorize(t, "read offline_access")
			require.NoError(t, err)
			issued, err := f.exchange(code)
			require.NoError(t, err)

			_, err = f.refresh(issued.RefreshToken, "read offline_access "+githubScope)
			requireRFC6749(t, err, "invalid_scope", "scope "+githubScope+" requires interactive authorization")

			refreshed, err := f.refresh(issued.RefreshToken, "")
			require.NoError(t, err, "the refused widening must not consume the refresh token")
			assert.Equal(t, "read offline_access", refreshed.Scope)
		})
	}

	t.Run("narrowing applies to the access token only and the refresh token keeps the original scope", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		code, err := f.authorize(t, "read offline_access "+githubScope)
		require.NoError(t, err)
		issued, err := f.exchange(code)
		require.NoError(t, err)

		narrowed, err := f.refresh(issued.RefreshToken, "read")
		require.NoError(t, err)
		assert.Equal(t, "read", narrowed.Scope)
		assert.Equal(t, "read", decodeJWTPayload(t, narrowed.AccessToken)["scope"])
		assert.Equal(t, "read offline_access "+githubScope, f.storedScope(t, narrowed.RefreshToken))

		_, err = f.refresh(narrowed.RefreshToken, "READ offline_access")
		requireRFC6749(t, err, "invalid_scope", "scope READ requires interactive authorization")
		_, err = f.refresh(narrowed.RefreshToken, "read write offline_access")
		requireRFC6749(t, err, "invalid_scope", "scope write requires interactive authorization")

		restored, err := f.refresh(narrowed.RefreshToken, "read offline_access "+githubScope)
		require.NoError(t, err, "a later refresh can ask for any originally granted scope again")
		assert.Equal(t, "read offline_access "+githubScope, restored.Scope)
		scopeless, err := f.refresh(restored.RefreshToken, "")
		require.NoError(t, err)
		assert.Equal(t, "read offline_access "+githubScope, scopeless.Scope)
	})
}

// Refresh checks of requested service scopes from specs/055-incremental-service-authorization
// (FR-008, FR-012, FR-019–FR-020; SR-003; API-LOCAL-SCOPES).
func TestProviderRefreshChecksNamedServiceScopes(t *testing.T) {
	unsatisfied := "scope " + githubScope + " is no longer satisfied; interactive authorization required"
	issue := func(t *testing.T, f *serviceScopeFixture) string {
		t.Helper()
		code, err := f.authorize(t, "read offline_access "+githubScope)
		require.NoError(t, err)
		issued, err := f.exchange(code)
		require.NoError(t, err)
		return issued.RefreshToken
	}
	named := "read offline_access " + githubScope

	t.Run("a refresh that does not name the service scope does not check the service", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnusableDefinitive}
		f.services.services[scopeGitHubID].CanonicalID = ptr.To("github-production")
		refreshed, err := f.refresh(token, "")
		require.NoError(t, err)
		assert.Equal(t, named, refreshed.Scope)
		narrowed, err := f.refresh(refreshed.RefreshToken, "read offline_access")
		require.NoError(t, err)
		assert.Equal(t, "read offline_access", narrowed.Scope)
		assert.Zero(t, f.services.calls)
	})

	t.Run("a usable named service refreshes", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		refreshed, err := f.refresh(issue(t, f), named)
		require.NoError(t, err)
		assert.Equal(t, named, refreshed.Scope)
	})

	t.Run("an unusable named service is refused without consuming the token", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnusableDefinitive}
		_, err := f.refresh(token, named)
		requireRFC6749(t, err, "invalid_scope", unsatisfied)
		refreshed, err := f.refresh(token, "read offline_access")
		require.NoError(t, err, "a refused refresh does not consume the token")
		assert.Equal(t, "read offline_access", refreshed.Scope)
	})

	t.Run("a valid token missing an effective scope is unusable", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"read:org"}}
		_, err := f.refresh(token, named)
		requireRFC6749(t, err, "invalid_scope", unsatisfied)
	})

	t.Run("transient usability failures are non-consuming server errors", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnverifiableTransient}
		_, err := f.refresh(token, named)
		requireRFC6749(t, err, "server_error", "requested service usability cannot be verified")
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo"}}
		_, err = f.refresh(token, named)
		require.NoError(t, err)
	})

	t.Run("an unselected service is not_selected even when its usability is unverifiable", func(t *testing.T) {
		var logs bytes.Buffer
		f := newServiceScopeFixture(t, slog.New(slog.NewJSONHandler(&logs, nil)))
		token := issue(t, f)
		grants := f.provider.fositeStorage.verifier.(*testConsentVerifier).grants
		grant, err := grants.FindByPrincipalAndAgent(context.Background(), id.Principal("user@example.com"), f.agent.ID)
		require.NoError(t, err)
		grant.GrantedPermissionSets[0].GrantedCapabilityIDs = nil
		require.NoError(t, grants.Update(context.Background(), grant))
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnverifiableTransient}

		_, err = f.refresh(token, named)
		requireRFC6749(t, err, "invalid_scope", unsatisfied)
		output := logs.String()
		assert.Contains(t, output, `"reason":"not_selected"`)
		assert.Contains(t, output, `"error_kind":"definitive"`)
		assert.NotContains(t, output, `"reason":"unverifiable_transient"`)
	})

	t.Run("a canonical ID that no longer names an eligible service is refused", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.services.services[scopeGitHubID].CanonicalID = ptr.To("github-production")
		_, err := f.refresh(token, named)
		requireRFC6749(t, err, "invalid_scope", unsatisfied)
	})

	t.Run("a grant selecting a permission set the agent no longer declares fails closed", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		grants := f.provider.fositeStorage.verifier.(*testConsentVerifier).grants
		grant, err := grants.FindByPrincipalAndAgent(context.Background(), id.Principal("user@example.com"), f.agent.ID)
		require.NoError(t, err)
		grant.GrantedPermissionSets = []dstorage.GrantedPermissionSetEntry{scopeGrant(id.NewPermissionSetID())}
		require.NoError(t, grants.Update(context.Background(), grant))
		_, err = f.refresh(token, named)
		requireRFC6749(t, err, "invalid_scope", unsatisfied)
	})

	t.Run("a failure among several named scopes does not name a scope that may not have failed", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		uuidScope := scopePublicURL + "/sessions/" + scopeGitHubID.String()
		both := "read offline_access " + uuidScope + " " + githubScope
		code, err := f.authorize(t, both)
		require.NoError(t, err)
		issued, err := f.exchange(code)
		require.NoError(t, err)
		f.services.services[scopeGitHubID].CanonicalID = ptr.To("github-production")
		_, err = f.refresh(issued.RefreshToken, both)
		requireRFC6749(t, err, "invalid_scope", "requested service scopes are no longer satisfied; interactive authorization required")
	})

	t.Run("a grant that ends between the refresh checks is a definitive refusal", func(t *testing.T) {
		for _, grantErr := range []error{consent.ErrAgentAccessDenied, consent.ErrGrantExpired} {
			var logs bytes.Buffer
			f := newServiceScopeFixture(t, slog.New(slog.NewJSONHandler(&logs, nil)))
			token := issue(t, f)
			f.provider.fositeStorage.verifier = &endingGrantVerifier{grantVerifier: f.provider.fositeStorage.verifier, err: grantErr}
			_, err := f.refresh(token, named)
			requireRFC6749(t, err, "invalid_scope", unsatisfied)
			assert.Contains(t, logs.String(), `"reason":"grant_unavailable"`)
			assert.Contains(t, logs.String(), `"error_kind":"definitive"`)
		}
	})

	t.Run("a grant lookup failure is a non-consuming server error", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		token := issue(t, f)
		f.provider.fositeStorage.verifier = &endingGrantVerifier{grantVerifier: f.provider.fositeStorage.verifier, err: errors.New("database unavailable")}
		_, err := f.refresh(token, named)
		requireRFC6749(t, err, "server_error", "requested service usability cannot be verified")
	})

	t.Run("client_credentials cannot request service scopes", func(t *testing.T) {
		f := newServiceScopeFixture(t)
		_, err := f.provider.HandleClientCredentials(context.Background(), f.agent.ID.String(), f.secret, "read "+githubScope)
		requireRFC6749(t, err, "invalid_scope", "service scopes require a user authorization")
	})

	t.Run("refusals are logged with their kind and without token values", func(t *testing.T) {
		var logs bytes.Buffer
		f := newServiceScopeFixture(t, slog.New(slog.NewJSONHandler(&logs, nil)))
		token := issue(t, f)

		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnusableDefinitive}
		_, err := f.refresh(token, named)
		require.Error(t, err)
		f.snapshots.snapshot = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUnverifiableTransient}
		_, err = f.refresh(token, named)
		require.Error(t, err)

		output := logs.String()
		assert.Contains(t, output, `"event":"oauth2_server.service.recheck_failed"`)
		assert.Contains(t, output, `"error_kind":"definitive"`)
		assert.Contains(t, output, `"error_kind":"transient"`)
		assert.Contains(t, output, `"reason":"unusable_definitive"`)
		assert.Contains(t, output, `"reason":"unverifiable_transient"`)
		assert.Contains(t, output, `"level":"ERROR"`)
		assert.NotContains(t, output, token)
	})
}

// endingGrantVerifier passes the refresh-token grant check and then fails the service-scope check.
type endingGrantVerifier struct {
	grantVerifier
	err   error
	calls int
}

func (v *endingGrantVerifier) VerifyAgentAccess(ctx context.Context, principal id.Principal, agentID id.AgentID) (*dstorage.UserGrant, error) {
	v.calls++
	if v.calls > 1 {
		return nil, v.err
	}
	return v.grantVerifier.VerifyAgentAccess(ctx, principal, agentID)
}
