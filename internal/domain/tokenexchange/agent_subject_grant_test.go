package tokenexchange

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// agentGrantReaderDouble serves the agent's own grant by agent UUID.
type agentGrantReaderDouble struct {
	grant *storagedomain.UserGrant
	err   error
	asked []id.AgentID
}

func (d *agentGrantReaderDouble) Get(_ context.Context, agentID id.AgentID) (*storagedomain.UserGrant, error) {
	d.asked = append(d.asked, agentID)
	if d.err != nil {
		return nil, d.err
	}
	if d.grant == nil {
		return nil, ports.ErrNotFound
	}
	return d.grant.Copy(), nil
}

// linkLoaderDouble fills the agent's account links.
type linkLoaderDouble struct {
	links map[id.ServiceID]id.ServiceAccountID
	err   error
	calls int
}

func (d *linkLoaderDouble) LoadServiceAccountLinks(_ context.Context, agents []*storagedomain.Agent) error {
	d.calls++
	if d.err != nil {
		return d.err
	}
	for _, agent := range agents {
		agent.ServiceAccountLinks = make(map[id.ServiceID]id.ServiceAccountID, len(d.links))
		for serviceID, accountID := range d.links {
			agent.ServiceAccountLinks[serviceID] = accountID
		}
	}
	return nil
}

// ceilingReaderDouble returns the credential-free accounts it holds for the requested links.
type ceilingReaderDouble struct {
	accounts []model.ServiceAccount
	err      error
	asked    []map[id.ServiceID]id.ServiceAccountID
}

func (d *ceilingReaderDouble) GetCeilings(_ context.Context, links map[id.ServiceID]id.ServiceAccountID) ([]model.ServiceAccount, error) {
	d.asked = append(d.asked, links)
	if d.err != nil {
		return nil, d.err
	}
	var accounts []model.ServiceAccount
	for _, account := range d.accounts {
		if links[account.ServiceID] == account.ID {
			accounts = append(accounts, account)
		}
	}
	return accounts, nil
}

type agentSubjectFixture struct {
	*evaluationFixture
	agentGrant *storagedomain.UserGrant
	grants     *agentGrantReaderDouble
	links      *linkLoaderDouble
	ceilings   *ceilingReaderDouble
	accountID  id.ServiceAccountID
	detector   string
}

func newAgentSubjectFixture(t *testing.T) *agentSubjectFixture {
	t.Helper()
	f := newEvaluationFixture(t)
	accountID := id.NewServiceAccountID()
	validUntil := f.now.Add(10 * time.Minute)
	agentGrant := &storagedomain.UserGrant{
		ID: id.NewGrantID(), Version: 2, PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(f.agent.ID.String()),
		AgentID: f.agent.ID, ValidUntil: &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{testCapabilities.Grant(f.readerPSID, f.service.ID)},
		CreatedAt:             f.now.Add(-time.Hour), UpdatedAt: f.now.Add(-time.Minute),
	}
	return &agentSubjectFixture{
		evaluationFixture: f,
		agentGrant:        agentGrant,
		grants:            &agentGrantReaderDouble{grant: agentGrant},
		links:             &linkLoaderDouble{links: map[id.ServiceID]id.ServiceAccountID{f.service.ID: accountID}},
		ceilings: &ceilingReaderDouble{accounts: []model.ServiceAccount{{
			ID: accountID, ServiceID: f.service.ID, Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read:repo", "write:repo"},
		}}},
		accountID: accountID,
	}
}

func (f *agentSubjectFixture) resolver(t *testing.T) *GrantResolver {
	t.Helper()
	jwtValidator, err := NewJWTValidator(&MockJWKSProvider{keySet: f.keySet}, "https://auth.example.com", "agentic-identity-broker", 60)
	require.NoError(t, err)
	celEvaluator, err := NewCELEvaluator(CELEvaluatorConfig{
		PrincipalExpression:     "subject_token.sub",
		AgentIDExpression:       "subject_token.azp",
		AgentSubjectExpression:  f.detector,
		AuthorizationExpression: f.celExpr,
		EvaluationTimeout:       100 * time.Millisecond,
	})
	require.NoError(t, err)
	providerService := newTestProviderService(f.serviceRepo)
	psService := permissionset.NewPermissionSetService(f.psRepo, f.grantRepo, slog.Default())
	t.Cleanup(psService.Close)
	consentService := consent.NewService(f.agentRepo, providerService, f.grantRepo, f.grantRepo, nil, nil, nil, nil, slog.Default())
	resolver, err := NewGrantResolver(jwtValidator, celEvaluator, providerService, consentService, psService, f.agentRepo, "https://broker.example.com/")
	require.NoError(t, err)
	return resolver.WithCapabilities(f.capabilities).WithAgentSubject(AgentSubjectDependencies{
		Grants: f.grants, Links: f.links, Ceilings: f.ceilings, Now: func() time.Time { return f.now },
	})
}

// selfToken is a broker token of the agent acting as itself: sub and agent_id are its UUID.
func (f *agentSubjectFixture) selfToken(t *testing.T, overrides map[string]interface{}) string {
	t.Helper()
	claims := map[string]interface{}{"sub": f.agent.ID.String(), "agent_id": f.agent.ID.String()}
	for key, value := range overrides {
		claims[key] = value
	}
	return f.token(t, claims)
}

func (f *agentSubjectFixture) resolve(t *testing.T, subjectToken string) (*ResolvedGrant, *security.CaptureHolder, error) {
	t.Helper()
	holder := security.NewCaptureHolder(security.TransportCapture{})
	ctx := security.WithCaptureHolder(context.Background(), holder)
	resolved, err := f.resolver(t).Resolve(ctx, GrantResolutionRequest{
		SubjectToken:       subjectToken,
		ClientAssertion:    f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
		Resource:           evaluationResource,
		GrantType:          "urn:ietf:params:oauth:grant-type:token-exchange",
		RequireCallingPeer: true,
	})
	return resolved, holder, err
}

func TestAgentSubjectResolve_PermitsWithGrantLinkAndCeiling(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved, holder, err := f.resolve(t, f.selfToken(t, nil))
	require.NoError(t, err)

	assert.Equal(t, id.SubjectCategoryAgent, resolved.SubjectCategory)
	assert.True(t, resolved.Principal.IsZero(), "an agent subject has no principal")
	assert.Equal(t, f.agent.ID, resolved.Agent.ID)
	assert.Equal(t, f.service.ID, resolved.Service.ID)
	assert.Equal(t, f.agentGrant.ID, resolved.Grant.ID)
	assert.Equal(t, int64(2), resolved.Grant.Version)
	assert.Equal(t, id.PrincipalKindAgent, resolved.Grant.PrincipalKind)
	assert.Equal(t, []string{"read:repo"}, resolved.EffectiveScopes)
	require.NotNil(t, resolved.Account)
	assert.Equal(t, f.accountID, resolved.Account.ID)
	assert.Equal(t, model.Secret{}, resolved.Account.Credential, "the delegation check never sees a credential")
	assert.Nil(t, resolved.Account.CredentialExpiresAt, "the delegation check never sees a credential expiry")

	assert.Equal(t, []id.AgentID{f.agent.ID}, f.grants.asked)
	assert.Equal(t, 1, f.links.calls)
	assert.Equal(t, []map[id.ServiceID]id.ServiceAccountID{{f.service.ID: f.accountID}}, f.ceilings.asked)
	assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "no human grant is read for an agent subject")

	capture, finalized := holder.Finalized()
	require.True(t, finalized)
	assert.Equal(t, id.NewPrincipal(security.AnonymousActor), capture.Actor, "the agent UUID never becomes the actor")
	assert.Equal(t, "gateway-prod", capture.CallingPeer)
}

func TestAgentSubjectResolve_OwnerIsTheLoadedAgentWhenSubDiffers(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.detector = "has(subject_token.sub) && has(subject_token.kind) && subject_token.kind == 'workload'"
	// The same text as a human principal must not choose whose state is read.
	resolved, _, err := f.resolve(t, f.selfToken(t, map[string]interface{}{"sub": "alice@example.com", "agent_id": nil, "kind": "workload"}))
	require.NoError(t, err)
	assert.Equal(t, id.SubjectCategoryAgent, resolved.SubjectCategory)
	assert.True(t, resolved.Principal.IsZero())
	assert.Equal(t, []id.AgentID{f.agent.ID}, f.grants.asked, "the agent grant is read by the loaded agent's UUID")
	assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "the principal text is never a lookup key")
}

func TestAgentSubjectResolve_ReadFailuresAreServerErrors(t *testing.T) {
	failure := errors.New("storage unavailable")
	for _, tc := range []struct {
		name      string
		breakStep func(*agentSubjectFixture)
		detail    FailureDetail
	}{
		{"agent grant", func(f *agentSubjectFixture) { f.grants.err = failure }, DetailGrantRepositoryUnavailable},
		{"permission sets", func(f *agentSubjectFixture) { f.psRepo.getByIDsErr = failure }, DetailGrantRepositoryUnavailable},
		{"account links", func(f *agentSubjectFixture) { f.links.err = failure }, DetailAccountRepositoryUnavailable},
		{"account ceiling", func(f *agentSubjectFixture) { f.ceilings.err = failure }, DetailAccountRepositoryUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentSubjectFixture(t)
			tc.breakStep(f)
			resolved, _, err := f.resolve(t, f.selfToken(t, nil))
			require.Nil(t, resolved)
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, "server_error", exchangeErr.Code())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Equal(t, OutcomeInfrastructureError, exchangeErr.Diagnostic().Outcome())
			assert.Empty(t, exchangeErr.ErrorURI())
			assert.Equal(t, id.SubjectCategoryAgent, exchangeErr.Authorization().SubjectCategory)
			assert.True(t, exchangeErr.Authorization().Principal.IsZero())
		})
	}
}

func TestAgentSubjectResolve_FailsClosedWithoutDependencies(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolver := f.resolver(t)
	resolver.agentSubject = agentSubjectReaders{}
	holder := security.NewCaptureHolder(security.TransportCapture{})
	_, err := resolver.Resolve(security.WithCaptureHolder(context.Background(), holder), GrantResolutionRequest{
		SubjectToken: f.selfToken(t, nil), ClientAssertion: f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
		Resource: evaluationResource, GrantType: "urn:ietf:params:oauth:grant-type:token-exchange",
	})
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "server_error", exchangeErr.Code())
	assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "a missing agent-subject wiring never falls back to the human path")
}

func TestAgentSubjectResolve_HumanSubjectUsesNoAgentDependency(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved, holder, err := f.resolve(t, f.token(t, nil))
	require.NoError(t, err)
	assert.Equal(t, id.SubjectCategoryHuman, resolved.SubjectCategory)
	assert.Equal(t, id.Principal("alice@example.com"), resolved.Principal)
	assert.Nil(t, resolved.Account)
	assert.Empty(t, f.grants.asked)
	assert.Zero(t, f.links.calls)
	assert.Empty(t, f.ceilings.asked)
	assert.Nil(t, resolved.Agent.ServiceAccountLinks, "a human exchange loads no links")
	capture, _ := holder.Finalized()
	assert.Equal(t, id.Principal("alice@example.com"), capture.Actor)
}

func (f *agentSubjectFixture) evaluationService(t *testing.T) *AccessEvaluationService {
	t.Helper()
	svc, err := NewAccessEvaluationService(f.resolver(t), f.canonical)
	require.NoError(t, err)
	svc.now = func() time.Time { return f.now }
	return svc
}

func (f *agentSubjectFixture) evaluate(t *testing.T, subject string) GrantDecision {
	t.Helper()
	req := f.request(t)
	req.SubjectID = subject
	return f.evaluationService(t).Evaluate(context.Background(), req, f.token(t, map[string]interface{}{"sub": "gateway-prod"}))
}

func TestAgentSubjectEvaluation_PermitHasNoSubjectAndCarriesTheGrantVersion(t *testing.T) {
	f := newAgentSubjectFixture(t)
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionPermit, decision.Kind)
	assert.Equal(t, 60, decision.MaxAge)
	raw, err := json.Marshal(decision.Context)
	require.NoError(t, err)
	var permit map[string]any
	require.NoError(t, json.Unmarshal(raw, &permit))
	assert.Equal(t, "agent", permit["subject_category"])
	assert.NotContains(t, permit, "subject", "an agent permit names no subject")
	assert.Equal(t, map[string]any{"id": f.agent.ID.String(), "canonical_id": "data-assistant"}, permit["agent"])
	grant := permit["grant"].(map[string]any)
	assert.Equal(t, f.agentGrant.ID.String(), grant["id"])
	assert.InDelta(t, 2, grant["version"], 0)
	assert.Equal(t, f.agentGrant.ValidUntil.UTC().Format(time.RFC3339Nano), grant["valid_until"])
	resource := permit["resource"].(map[string]any)
	assert.Equal(t, []any{"read:repo"}, resource["scopes"])
	assert.NotContains(t, string(raw), f.accountID.String(), "the permit names no service account")
	assert.Equal(t, id.SubjectCategoryAgent, decision.Authorization.SubjectCategory)
	assert.True(t, decision.Authorization.Principal.IsZero())
	assert.Equal(t, int64(2), decision.Authorization.GrantVersion)
	assert.Equal(t, f.accountID, decision.Authorization.ServiceAccountID)
}

func TestAgentSubjectEvaluation_FreshnessIsBoundedByTheGrantExpiry(t *testing.T) {
	f := newAgentSubjectFixture(t)
	validUntil := f.now.Add(15 * time.Second)
	f.agentGrant.ValidUntil = &validUntil
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionPermit, decision.Kind)
	assert.Equal(t, 15, decision.MaxAge)
}

func TestAgentSubjectEvaluation_HumanPermitChangesOnlyByCategory(t *testing.T) {
	f := newAgentSubjectFixture(t)
	decision := f.evaluate(t, f.token(t, nil))
	require.Equal(t, DecisionPermit, decision.Kind)
	raw, err := json.Marshal(decision.Context)
	require.NoError(t, err)
	var permit map[string]any
	require.NoError(t, json.Unmarshal(raw, &permit))
	assert.Equal(t, "human", permit["subject_category"])
	assert.Equal(t, map[string]any{"id": "alice@example.com"}, permit["subject"])
	assert.NotContains(t, permit["grant"], "version", "a human permit keeps its grant shape")
}

func TestAgentSubjectEvaluation_DenialIsADecisionWithoutConsentURL(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.grants.grant = nil
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionDeny, decision.Kind)
	assert.Equal(t, DetailGrantMissing, decision.Detail)
	assert.Empty(t, decision.ConsentURL, "nobody can consent for an agent")
	assert.Equal(t, id.SubjectCategoryAgent, decision.Authorization.SubjectCategory)
	assert.Equal(t, TargetAgentDelegation, decision.Diagnostic.RecoveryTarget())

	human := newAgentSubjectFixture(t)
	human.grantRepo.grant = nil
	humanDecision := human.evaluate(t, human.token(t, nil))
	require.Equal(t, DecisionDeny, humanDecision.Kind)
	assert.Equal(t, "https://broker.example.com/agents/"+human.agent.ID.String(), humanDecision.ConsentURL, "a human denial keeps its consent URL")
	assert.Equal(t, id.SubjectCategoryHuman, humanDecision.Authorization.SubjectCategory)
}

func TestAgentSubjectEvaluation_ExpiredGrantIsAnAgentDenial(t *testing.T) {
	f := newAgentSubjectFixture(t)
	expired := f.now
	f.agentGrant.ValidUntil = &expired
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionDeny, decision.Kind)
	assert.Equal(t, DetailGrantExpired, decision.Detail)
	assert.Empty(t, decision.ConsentURL)
}

func TestAgentSubjectEvaluation_DependencyFailureStaysAnError(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.links.err = errors.New("connection refused")
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionRequestFailure, decision.Kind)
	assert.Equal(t, 500, decision.Status, "an agent subject is never answered with 400")
	assert.Equal(t, DetailAccountRepositoryUnavailable, decision.Diagnostic.Detail())
}
