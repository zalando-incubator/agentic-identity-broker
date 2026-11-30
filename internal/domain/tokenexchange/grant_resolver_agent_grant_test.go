package tokenexchange_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)

const (
	agentGrantIssuer   = "https://auth.example.com"
	agentGrantAudience = "agentic-identity-broker"
	agentGrantResource = "https://api.example.com/agent-grant"
)

type agentGrantKeySet struct{ set jwk.Set }

func (p agentGrantKeySet) GetKeySet(context.Context) (jwk.Set, error) { return p.set, nil }

func (p agentGrantKeySet) GetKey(_ context.Context, kid string) (jwk.Key, error) {
	key, ok := p.set.LookupKeyID(kid)
	if !ok {
		return nil, tokenexchange.NewInvalidClientError("key not found")
	}
	return key, nil
}

type agentGrantBranchKeys struct{}

func (agentGrantBranchKeys) Create(context.Context, domainencryption.BranchKeySubject) (string, error) {
	return "", nil
}

type agentGrantResolverWorld struct {
	st       *storageadapter.Adapter
	resolver *tokenexchange.GrantResolver
	key      *rsa.PrivateKey
	agent    *storage.Agent
	service  id.ServiceID
	set      id.PermissionSetID
}

func newAgentGrantResolverWorld(t *testing.T) *agentGrantResolverWorld {
	t.Helper()
	ctx := context.Background()
	st, err := storageadapter.NewAdapter(&ports.StorageConfig{
		Backend:  "memory",
		Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 5 * time.Second},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close(context.Background()) })

	now := time.Now().UTC().Truncate(time.Microsecond)
	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID:                      id.NewServiceID(),
		DisplayName:             "Agent grant service",
		ClientID:                id.ClientID("agent-grant-client"),
		Secret:                  model.NewAbsentSecret(),
		TokenEndpointAuthMethod: model.TokenEndpointAuthMethodNone,
		IssuerURI:               "https://issuer.example.test",
		Endpoints: model.OAuth2Endpoints{
			TokenEndpoint:     "https://issuer.example.test/token",
			AuthorizeEndpoint: "https://issuer.example.test/authorize",
		},
		Scopes:             []model.OAuthScope{{ScopeValue: "read", Description: "Read"}},
		ProtectedResources: []string{agentGrantResource},
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	require.NoError(t, st.Services().Create(ctx, service))
	set := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		Name:          "Agent grant reader",
		ServiceScopes: []storage.ServiceScope{{ServiceID: service.ID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, st.PermissionSets().Create(ctx, set))
	agent := &storage.Agent{
		ID:             id.NewAgentID(),
		DisplayName:    "Agent A",
		Description:    "Agent whose UUID a human principal mirrors",
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeOptional}},
		RedirectURIs:   []string{},
		AllowedScopes:  []string{},
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, st.Agents().Create(ctx, agent))

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	publicKey, err := jwk.Import[jwk.Key](&privateKey.PublicKey)
	require.NoError(t, err)
	require.NoError(t, publicKey.Set(jwk.KeyIDKey, "agent-grant-key"))
	require.NoError(t, publicKey.Set(jwk.AlgorithmKey, jwa.RS256()))
	keySet := jwk.NewSet()
	require.NoError(t, keySet.AddKey(publicKey))

	jwtValidator, err := tokenexchange.NewJWTValidator(agentGrantKeySet{keySet}, agentGrantIssuer, agentGrantAudience, 60)
	require.NoError(t, err)
	celEvaluator, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
		PrincipalExpression:     "subject_token.sub",
		AgentIDExpression:       "subject_token.azp",
		AuthorizationExpression: "true",
		EvaluationTimeout:       100 * time.Millisecond,
	})
	require.NoError(t, err)
	logger := slog.New(slog.DiscardHandler)
	providerService := thirdparty.NewThirdpartyOAuth2ProviderService(st.Services(), testutil.NewTestEncryptionAdapter(t), agentGrantBranchKeys{}, nil, false, logger)
	psService := permissionset.NewPermissionSetService(st.PermissionSets(), st.UserGrants(), logger)
	t.Cleanup(psService.Close)
	consentService := consent.NewService(st.Agents(), providerService, st.UserGrants(), st.UserSessions(), st.RefreshTokenSessions(), psService, logger)
	resolver, err := tokenexchange.NewGrantResolver(jwtValidator, celEvaluator, providerService, consentService, psService, st.Agents(), "https://broker.example.com/")
	require.NoError(t, err)
	return &agentGrantResolverWorld{st: st, resolver: resolver, key: privateKey, agent: agent, service: service.ID, set: set.ID}
}

func (w *agentGrantResolverWorld) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	token := jwt.New()
	for name, value := range claims {
		require.NoError(t, token.Set(name, value))
	}
	privateKey, err := jwk.Import[jwk.Key](w.key)
	require.NoError(t, err)
	require.NoError(t, privateKey.Set(jwk.KeyIDKey, "agent-grant-key"))
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.RS256(), privateKey))
	require.NoError(t, err)
	return string(signed)
}

func (w *agentGrantResolverWorld) request(t *testing.T, subjectClaims map[string]any) tokenexchange.GrantResolutionRequest {
	t.Helper()
	claims := map[string]any{
		"iss": agentGrantIssuer,
		"aud": agentGrantAudience,
		"azp": w.agent.ID.String(),
		"iat": time.Now().Unix(),
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	for name, value := range subjectClaims {
		claims[name] = value
	}
	return tokenexchange.GrantResolutionRequest{
		SubjectToken:    w.sign(t, claims),
		ClientAssertion: w.sign(t, map[string]any{"iss": agentGrantIssuer, "aud": agentGrantAudience, "sub": "gateway", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}),
		Resource:        agentGrantResource,
		GrantType:       tokenexchange.TokenExchangeGrantType,
	}
}

func (w *agentGrantResolverWorld) saveAgentGrant(t *testing.T) *storage.AgentGrant {
	t.Helper()
	grant := &storage.AgentGrant{Grant: storage.UserGrant{
		AgentID:               w.agent.ID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: w.set, IncludedServiceIDs: []id.ServiceID{w.service}}},
	}}
	created, err := w.st.AgentGrants().Save(context.Background(), grant, nil)
	require.NoError(t, err)
	require.True(t, created)
	return grant
}

func resolveFailure(t *testing.T, w *agentGrantResolverWorld, req tokenexchange.GrantResolutionRequest) *tokenexchange.TokenExchangeError {
	t.Helper()
	resolved, err := w.resolver.Resolve(context.Background(), req)
	require.Nil(t, resolved)
	var exchangeErr *tokenexchange.TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	return exchangeErr
}

// TestGrantResolver_AgentGrantInvisibleToHumanDecision proves FR-018 and SR-005 (US5.3, US5.4):
// an agent grant that would cover the request is never read for a human principal whose text
// equals the agent's UUID, and agent-subject tokens stay rejected under ADR 045 decision 6.
func TestGrantResolver_AgentGrantInvisibleToHumanDecision(t *testing.T) {
	t.Run("human principal equal to the agent UUID gets the same no-grant denial", func(t *testing.T) {
		w := newAgentGrantResolverWorld(t)
		req := w.request(t, map[string]any{"sub": w.agent.ID.String()})
		without := resolveFailure(t, w, req)
		require.Equal(t, tokenexchange.DetailGrantMissing, without.Diagnostic().Detail())

		w.saveAgentGrant(t)
		with := resolveFailure(t, w, req)

		assert.Equal(t, without.Code(), with.Code())
		assert.Equal(t, without.Error(), with.Error())
		assert.Equal(t, without.ErrorURI(), with.ErrorURI())
		assert.Equal(t, without.Diagnostic(), with.Diagnostic())
		assert.Equal(t, tokenexchange.StageGrantAuthorization, with.Diagnostic().Stage())
		assert.ErrorIs(t, with, consent.ErrAgentAccessDenied)
		assert.Equal(t, without.Authorization(), with.Authorization())
		assert.True(t, with.Authorization().GrantID.IsZero(), "no grant may be attributed to the human decision")
		assert.Equal(t, id.Principal(w.agent.ID.String()), with.Authorization().Principal)

		human := &storage.UserGrant{
			ID:                    id.NewGrantID(),
			Principal:             id.Principal(w.agent.ID.String()),
			AgentID:               w.agent.ID,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: w.set, IncludedServiceIDs: []id.ServiceID{w.service}}},
		}
		require.NoError(t, w.st.UserGrants().Create(context.Background(), human))
		resolved, err := w.resolver.Resolve(context.Background(), req)
		require.NoError(t, err, "the same request permits once the same-text human grants consent")
		assert.Equal(t, human.ID, resolved.Grant.ID)
	})

	t.Run("agent-subject token is rejected the same with and without the agent grant", func(t *testing.T) {
		w := newAgentGrantResolverWorld(t)
		req := w.request(t, map[string]any{"sub": w.agent.ID.String(), "agent_id": w.agent.ID.String()})
		without := resolveFailure(t, w, req)
		require.Equal(t, tokenexchange.DetailSubjectCategoryUnsupported, without.Diagnostic().Detail())

		w.saveAgentGrant(t)
		with := resolveFailure(t, w, req)

		assert.Equal(t, "access_denied", with.Code())
		assert.Equal(t, without.Code(), with.Code())
		assert.Equal(t, without.Error(), with.Error())
		assert.Equal(t, without.Diagnostic(), with.Diagnostic())
		assert.Empty(t, with.ErrorURI())
		assert.ErrorIs(t, with, tokenexchange.ErrAgentSubjectToken)
		assert.Equal(t, without.Authorization(), with.Authorization())
		assert.True(t, with.Authorization().AgentID.IsZero(), "rejection precedes agent resolution and any grant lookup")
	})
}
