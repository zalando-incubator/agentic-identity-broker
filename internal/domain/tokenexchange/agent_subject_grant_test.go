package tokenexchange

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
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

// definitionsDouble reads the agent's declaration and fills its links; the doubles have no
// concurrent writers, so the two reads stand for one snapshot.
type definitionsDouble struct {
	agents ports.AgentRepository
	links  *linkLoaderDouble
}

func (d *definitionsDouble) GetWithServiceAccountLinks(ctx context.Context, agentID id.AgentID) (*storagedomain.Agent, error) {
	agent, err := d.agents.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	agent = agent.Copy()
	if err := d.links.LoadServiceAccountLinks(ctx, []*storagedomain.Agent{agent}); err != nil {
		return nil, err
	}
	return agent, nil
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
		Grants: f.grants, Definitions: &definitionsDouble{agents: f.agentRepo, links: f.links}, Ceilings: f.ceilings,
		Now: func() time.Time { return f.now },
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
		{"agent declaration and links", func(f *agentSubjectFixture) { f.links.err = failure }, DetailAgentRepositoryUnavailable},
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
	assert.Equal(t, DetailAgentRepositoryUnavailable, decision.Diagnostic.Detail())
}

func TestAgentSubjectResolve_EachRuleDeniesWithoutConsentLink(t *testing.T) {
	for _, tc := range []struct {
		name        string
		setup       func(*agentSubjectFixture)
		detail      FailureDetail
		description string
		linksRead   bool
		ceilingRead bool
	}{
		{"no agent grant", func(f *agentSubjectFixture) { f.grants.grant = nil }, DetailGrantMissing, agentDenialGrantMissing, false, false},
		{"expired agent grant", func(f *agentSubjectFixture) {
			expired := f.now
			f.agentGrant.ValidUntil = &expired
		}, DetailGrantExpired, agentDenialGrantExpired, false, false},
		{"set no longer declared", func(f *agentSubjectFixture) {
			f.agent.PermissionSets = f.agent.PermissionSets[1:]
		}, DetailGrantStale, agentDenialGrantStale, true, false},
		{"declared set made mandatory", func(f *agentSubjectFixture) {
			f.agent.PermissionSets[1].RequirementType = storagedomain.RequirementTypeMandatory
		}, DetailGrantStale, agentDenialGrantStale, true, false},
		{"granted capability removed from its set", func(f *agentSubjectFixture) {
			f.psRepo.psMap[f.readerPSID].Capabilities = nil
		}, DetailGrantStale, agentDenialGrantStale, true, false},
		{"empty grant", func(f *agentSubjectFixture) {
			f.agentGrant.GrantedPermissionSets = nil
		}, DetailGrantEmpty, agentDenialNotCovered, true, false},
		{"service dropped from the agent's requirements", func(f *agentSubjectFixture) {
			f.agent.ServiceRequirements = f.agent.ServiceRequirements[1:]
		}, DetailGrantStale, agentDenialGrantStale, true, false},
		{"scope cap without overlap", func(f *agentSubjectFixture) {
			f.agent.ServiceRequirements[0].RequiredScopes = []string{"admin:repo"}
		}, DetailGrantScopeIntersectionEmpty, agentDenialNotCovered, true, false},
		{"no link for the service", func(f *agentSubjectFixture) {
			f.links.links = map[id.ServiceID]id.ServiceAccountID{f.otherSvcID: f.accountID}
		}, DetailAccountLinkMissing, agentDenialLinkMissing, true, false},
		{"link changed between the reads", func(f *agentSubjectFixture) {
			f.ceilings.accounts = nil
		}, DetailAccountLinkMissing, agentDenialLinkMissing, true, true},
		{"effective scopes beyond the ceiling", func(f *agentSubjectFixture) {
			f.ceilings.accounts[0].Scopes = []string{"write:repo"}
		}, DetailAccountCeilingExceeded, agentDenialCeilingExceeded, true, true},
		{"kind without grammar", func(f *agentSubjectFixture) {
			f.ceilings.accounts[0].Kind = "undefined"
		}, DetailAccountKindUnsupported, agentDenialKindUnsupported, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentSubjectFixture(t)
			tc.setup(f)
			resolved, _, err := f.resolve(t, f.selfToken(t, nil))
			require.Nil(t, resolved)
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, "access_denied", exchangeErr.Code())
			assert.Equal(t, tc.description, exchangeErr.Description())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Equal(t, RecoveryFixConfiguration, exchangeErr.Diagnostic().RecoveryAction())
			assert.Empty(t, exchangeErr.ErrorURI(), "nobody can consent for an agent")
			assert.Empty(t, exchangeErr.Scope())
			assert.Equal(t, id.SubjectCategoryAgent, exchangeErr.Authorization().SubjectCategory)
			assert.True(t, exchangeErr.Authorization().Principal.IsZero())
			assert.Equal(t, tc.linksRead, f.links.calls > 0, "the declaration and links are read together once the grant exists and has not expired")
			assert.Equal(t, tc.ceilingRead, len(f.ceilings.asked) > 0, "the ceiling is read only after the link")
			assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "a denial is never retried as a human request")
		})
	}
}

func TestAgentSubjectResolve_ClientCredentialsAccountWithinItsCeilingIsPermitted(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.ceilings.accounts[0].Kind = model.ServiceAccountKindClientCredentials
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.NoError(t, err)
	assert.Equal(t, f.accountID, resolved.Account.ID)

	f.ceilings.accounts[0].Scopes = []string{"unrelated"}
	_, _, err = f.resolve(t, f.selfToken(t, nil))
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, DetailAccountCeilingExceeded, exchangeErr.Diagnostic().Detail())
}

func TestAgentSubjectDenialDetailsAreTheOnesOfTheAgentSubjectDecision(t *testing.T) {
	var denials []FailureDetail
	for _, err := range []error{oauth2session.ErrServiceAccountGone, oauth2session.ErrServiceAccountCeilingExceeded,
		oauth2session.ErrServiceAccountKindUnsupported, oauth2session.ErrServiceAccountNotReady, oauth2session.ErrServiceAccountDecryption,
		oauth2session.ErrServiceAccountUnavailable, oauth2session.ExpiredServiceAccountToken(model.NarrowingScope)} {
		if mapped := serviceAccountTokenError(err); mapped.Code() == "access_denied" {
			denials = append(denials, mapped.Diagnostic().Detail())
		}
	}
	for _, detail := range []oauth2session.ErrorDetail{oauth2session.DetailProviderUnavailable, oauth2session.DetailProviderClientRejected,
		oauth2session.DetailProviderRejected, oauth2session.DetailProviderResponseInvalid, oauth2session.DetailConfiguration} {
		err := oauth2session.NewOperationError(oauth2session.NewErrorMetadata(oauth2session.OperationServiceAccountToken, detail), errors.New("cause"))
		mapped := serviceAccountTokenError(err)
		assert.Equal(t, "server_error", mapped.Code(), "a failed token request is never a denial: %s", detail)
		assert.Empty(t, mapped.ErrorURI())
	}
	assert.Equal(t, []FailureDetail{DetailAccountLinkMissing, DetailAccountCeilingExceeded, DetailAccountKindUnsupported, DetailAccountNotReady}, denials)
}

func TestAgentSubjectResolve_ScopeLessServicePassesTheCeilingButNeedsALink(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.agentGrant.GrantedPermissionSets = []storagedomain.GrantedPermissionSetEntry{testCapabilities.Grant(f.writerPSID, f.otherSvcID)}
	f.serviceRepo.service.ID = f.otherSvcID
	f.links.links = map[id.ServiceID]id.ServiceAccountID{f.otherSvcID: f.accountID}
	f.ceilings.accounts[0].ServiceID = f.otherSvcID
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.NoError(t, err)
	assert.Empty(t, resolved.EffectiveScopes)

	unlinked := newAgentSubjectFixture(t)
	unlinked.agentGrant.GrantedPermissionSets = []storagedomain.GrantedPermissionSetEntry{testCapabilities.Grant(unlinked.writerPSID, unlinked.otherSvcID)}
	unlinked.serviceRepo.service.ID = unlinked.otherSvcID
	_, _, err = unlinked.resolve(t, unlinked.selfToken(t, nil))
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, DetailAccountLinkMissing, exchangeErr.Diagnostic().Detail())
}

type tokenProviderDouble struct {
	result *oauth2session.ServiceAccountTokenResult
	err    error
	asked  []oauth2session.ServiceAccountTokenRequest
}

func (d *tokenProviderDouble) ServiceAccountToken(_ context.Context, req oauth2session.ServiceAccountTokenRequest) (*oauth2session.ServiceAccountTokenResult, error) {
	d.asked = append(d.asked, req)
	return d.result, d.err
}

func agentResolvedGrant(f *agentSubjectFixture, t *testing.T) *ResolvedGrant {
	t.Helper()
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.NoError(t, err)
	return resolved
}

// exchangeService is a TokenExchangeService over the fixture's readers whose agent-subject
// branch reads the grant through grants and uses now as its clock.
func (f *agentSubjectFixture) exchangeService(t *testing.T, provider ServiceAccountTokenProvider, grants ports.AgentGrantReader, now func() time.Time) *TokenExchangeService {
	t.Helper()
	psService := permissionset.NewPermissionSetService(f.psRepo, f.grantRepo, slog.Default())
	t.Cleanup(psService.Close)
	if now == nil {
		now = func() time.Time { return f.now }
	}
	return &TokenExchangeService{
		serviceAccountTokens: provider,
		permissionSetService: psService,
		capabilities:         f.capabilities,
		agentRepository:      f.agentRepo,
		agentSubject: agentSubjectReaders{grants: grants, definitions: &definitionsDouble{agents: f.agentRepo, links: f.links},
			ceilings: f.ceilings, now: now},
	}
}

func TestAgentSubjectExchange_ResponseCarriesTheAccountTokenWithoutPrincipalOrScope(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved := agentResolvedGrant(f, t)
	expiry := time.Now().Add(time.Hour)
	provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
		Token:        oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer", ExpiresAt: &expiry, Scopes: []string{"read:repo", "write:repo"}},
		SessionID:    id.NewSessionID(),
		AccountKind:  model.ServiceAccountKindJWTBearer,
		ExcessScopes: []string{"write:repo"},
	}}
	svc := f.exchangeService(t, provider, f.grants, nil)
	authRef := agentAuthorizationRef(resolved.Agent.ID, agentSubjectObservation{grant: resolved.Grant, accountID: resolved.Account.ID})
	authRef.SubjectCategory = id.SubjectCategoryAgent
	response, err := svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, authRef)
	require.NoError(t, err)

	assert.Equal(t, []oauth2session.ServiceAccountTokenRequest{{AgentID: f.agent.ID, ServiceID: f.service.ID, AccountID: f.accountID,
		EffectiveScopes: []string{"read:repo"}}}, provider.asked)
	raw, err := response.ToJSON()
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, "eyJ.stored.jwt", body["access_token"])
	assert.Equal(t, "Bearer", body["token_type"])
	assert.Equal(t, AccessTokenType, body["issued_token_type"])
	assert.InDelta(t, 3600, body["expires_in"], 2)
	assert.Equal(t, f.agent.ID.String(), body["agent_id"])
	assert.Equal(t, "agent", body["subject_category"])
	assert.Equal(t, map[string]any{f.readerPSID.String(): []any{f.service.ID.String()}}, body["granted_permission_sets"])
	assert.NotContains(t, body, "principal")
	assert.NotContains(t, body, "scope", "an agent-subject exchange states no scope")
	assert.Equal(t, []string{"write:repo"}, response.ExcessScopes)
	assert.Equal(t, f.accountID, response.Authorization.ServiceAccountID)
	assert.Equal(t, int64(2), response.Authorization.GrantVersion)

	provider.result.Token.ExpiresAt = nil
	response, err = svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, authRef)
	require.NoError(t, err)
	assert.Nil(t, response.ExpiresIn, "a stored JWT without exp states no lifetime")
}

func TestAgentSubjectExchange_RefusesATokenThatExpiredBeforeTheResponse(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved := agentResolvedGrant(f, t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
		Token:     oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer", ExpiresAt: &now},
		Narrowing: model.NarrowingNone,
	}}
	svc := f.exchangeService(t, provider, f.grants, func() time.Time { return now })
	response, err := svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
	require.Nil(t, response)
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "access_denied", exchangeErr.Code())
	assert.Equal(t, DetailAccountNotReady, exchangeErr.Diagnostic().Detail())

	provider.result.Narrowing = model.NarrowingScope
	response, err = svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
	require.Nil(t, response)
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "server_error", exchangeErr.Code(), "a token the provider issued ran out on the way")
	assert.Equal(t, DetailRefreshedTokenExpired, exchangeErr.Diagnostic().Detail())
	assert.Equal(t, StageRefresh, exchangeErr.Diagnostic().Stage())

	live := now.Add(500 * time.Millisecond)
	provider.result.Token.ExpiresAt = &live
	response, err = svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
	require.NoError(t, err, "a live sub-second token is handed out")
	require.NotNil(t, response.ExpiresIn)
	assert.Zero(t, *response.ExpiresIn)
}

func TestAgentSubjectExchange_GrantMustStayUnchangedUntilTheTokenIsHandedOut(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved := agentResolvedGrant(f, t)
	replaced := f.agentGrant.Copy()
	replaced.ID = id.NewGrantID()
	edited := f.agentGrant.Copy()
	edited.Version++
	expired := f.agentGrant.Copy()
	past := f.now.Add(-time.Second)
	expired.ValidUntil = &past
	for _, tc := range []struct {
		name        string
		grants      *agentGrantReaderDouble
		code        string
		detail      FailureDetail
		description string
	}{
		{"revoked", &agentGrantReaderDouble{}, "access_denied", DetailGrantMissing, agentDenialGrantMissing},
		{"recreated", &agentGrantReaderDouble{grant: replaced}, "access_denied", DetailGrantStale, agentDenialGrantStale},
		{"edited", &agentGrantReaderDouble{grant: edited}, "access_denied", DetailGrantStale, agentDenialGrantStale},
		{"expired", &agentGrantReaderDouble{grant: expired}, "access_denied", DetailGrantExpired, agentDenialGrantExpired},
		{"unreadable", &agentGrantReaderDouble{err: errors.New("down")}, "server_error", DetailGrantRepositoryUnavailable, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
				Token: oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer"},
			}}
			svc := f.exchangeService(t, provider, tc.grants, nil)
			response, err := svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
			require.Nil(t, response, "no credential is handed out")
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, tc.code, exchangeErr.Code())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Empty(t, exchangeErr.ErrorURI())
			if tc.description != "" {
				assert.Equal(t, tc.description, exchangeErr.Description())
			}
			assert.Len(t, provider.asked, 1, "the grant is read again after the link was checked")
			assert.Equal(t, []id.AgentID{f.agent.ID}, tc.grants.asked)
		})
	}
}

func TestAgentSubjectExchange_DeclarationMustStillAdmitTheGrantWhenTheTokenIsHandedOut(t *testing.T) {
	for _, tc := range []struct {
		name    string
		declare func(agent *storagedomain.Agent)
		detail  FailureDetail
	}{
		{"set no longer declared", func(agent *storagedomain.Agent) {
			agent.PermissionSets = slices.DeleteFunc(agent.PermissionSets, func(entry storagedomain.AgentPermissionSetEntry) bool {
				return entry.PermissionSetID != agent.PermissionSets[len(agent.PermissionSets)-1].PermissionSetID
			})
		}, DetailGrantStale},
		{"service no longer required", func(agent *storagedomain.Agent) {
			agent.ServiceRequirements = agent.ServiceRequirements[1:]
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentSubjectFixture(t)
			resolved := agentResolvedGrant(f, t)
			provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
				Token: oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer"},
			}}
			// One Admin write replaced the declaration while the session service checked the link.
			changed := f.agent.Copy()
			tc.declare(changed)
			f.agentRepo.agent = changed

			response, err := f.exchangeService(t, provider, f.grants, nil).
				exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
			require.Nil(t, response, "no credential is handed out")
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, "access_denied", exchangeErr.Code())
			assert.Empty(t, exchangeErr.ErrorURI())
			if tc.detail != "" {
				assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			}
			assert.Len(t, provider.asked, 1)
		})
	}
}

// agentRepoHook runs after each agent read, for example to let time pass during the final checks.
type agentRepoHook struct {
	*singleAgentRepo
	after func()
}

func (r *agentRepoHook) Get(ctx context.Context, agentID id.AgentID) (*storagedomain.Agent, error) {
	agent, err := r.singleAgentRepo.Get(ctx, agentID)
	r.after()
	return agent, err
}

func TestAgentSubjectExchange_LinkMustStillHoldWhenTheTokenIsHandedOut(t *testing.T) {
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
	}{
		{"link removed", map[id.ServiceID]id.ServiceAccountID{}},
		{"relinked to another account", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentSubjectFixture(t)
			resolved := agentResolvedGrant(f, t)
			provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
				Token: oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer"},
			}}
			// The link changed after the session service checked it.
			links := tc.links
			if links == nil {
				links = map[id.ServiceID]id.ServiceAccountID{f.service.ID: id.NewServiceAccountID()}
			}
			f.links.links = links

			response, err := f.exchangeService(t, provider, f.grants, nil).
				exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
			require.Nil(t, response, "no credential is handed out")
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, "access_denied", exchangeErr.Code())
			assert.Equal(t, DetailAccountLinkMissing, exchangeErr.Diagnostic().Detail())
			assert.Equal(t, agentDenialLinkMissing, exchangeErr.Description())
			assert.Empty(t, exchangeErr.ErrorURI())
		})
	}
}

func TestAgentSubjectExchange_GrantExpiringDuringTheFinalChecksIsDenied(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved := agentResolvedGrant(f, t)
	provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
		Token: oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer"},
	}}
	now := f.now
	svc := f.exchangeService(t, provider, f.grants, func() time.Time { return now })
	svc.agentSubject.definitions = &definitionsDouble{links: f.links,
		agents: &agentRepoHook{singleAgentRepo: f.agentRepo, after: func() { now = f.agentGrant.ValidUntil.Add(time.Second) }}}

	response, err := svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
	require.Nil(t, response, "no credential is handed out")
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "access_denied", exchangeErr.Code())
	assert.Equal(t, DetailGrantExpired, exchangeErr.Diagnostic().Detail())
}

// alternatingDefinitions serves committed agent definitions in turn, one per read, like Admin
// writes that alternate between them while an exchange runs.
type alternatingDefinitions struct {
	states []*storagedomain.Agent
	reads  int
}

func (d *alternatingDefinitions) GetWithServiceAccountLinks(_ context.Context, _ id.AgentID) (*storagedomain.Agent, error) {
	state := d.states[d.reads%len(d.states)].Copy()
	d.reads++
	return state, nil
}

func TestAgentSubjectExchange_DeclarationAndLinkComeFromOneCommittedState(t *testing.T) {
	f := newAgentSubjectFixture(t)
	successor := id.NewServiceAccountID()
	f.ceilings.accounts = append(f.ceilings.accounts, model.ServiceAccount{
		ID: successor, ServiceID: f.service.ID, Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read:repo"},
	})
	// D0 declares the granted set and links the fixture's account; D1 omits the set and links the
	// successor. Neither state lets the grant use the successor.
	d0 := f.agent.Copy()
	d0.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{f.service.ID: f.accountID}
	d1 := f.agent.Copy()
	d1.PermissionSets = slices.DeleteFunc(slices.Clone(d1.PermissionSets), func(entry storagedomain.AgentPermissionSetEntry) bool {
		return entry.PermissionSetID == f.readerPSID
	})
	d1.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{f.service.ID: successor}
	definitions := &alternatingDefinitions{states: []*storagedomain.Agent{d0, d1}}

	resolver := f.resolver(t)
	resolver.agentSubject.definitions = definitions
	holder := security.NewCaptureHolder(security.TransportCapture{})
	resolved, err := resolver.Resolve(security.WithCaptureHolder(context.Background(), holder), GrantResolutionRequest{
		SubjectToken:       f.selfToken(t, nil),
		ClientAssertion:    f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
		Resource:           evaluationResource,
		GrantType:          "urn:ietf:params:oauth:grant-type:token-exchange",
		RequireCallingPeer: true,
	})
	require.NoError(t, err)
	assert.Equal(t, f.accountID, resolved.Account.ID, "the link follows the declaration it was read with")
	assert.Equal(t, 1, definitions.reads, "rules 6 to 8 read the declaration and the links once")

	provider := &tokenProviderDouble{result: &oauth2session.ServiceAccountTokenResult{
		Token: oauth2session.ServiceAccountToken{AccessToken: model.NewPlaintextSecret("eyJ.stored.jwt"), TokenType: "Bearer"},
	}}
	svc := f.exchangeService(t, provider, f.grants, nil)
	svc.agentSubject.definitions = definitions
	response, err := svc.exchangeAgentSubject(context.Background(), resolved, ServiceRef{ID: resolved.Service.ID}, AuthorizationRef{})
	require.Nil(t, response, "D1 no longer admits the grant, so no credential is handed out")
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "access_denied", exchangeErr.Code())
	assert.Equal(t, DetailGrantStale, exchangeErr.Diagnostic().Detail())
	assert.Equal(t, 2, definitions.reads, "the final check reads one committed state too")
}

func TestAgentSubjectResolve_RemovedAgentIsADenialNotAServerError(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.agentRepo.err = ports.ErrNotFound
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.Nil(t, resolved)
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "access_denied", exchangeErr.Code(), "a gateway must not take a removed agent for a transient failure")
	assert.Equal(t, DetailAgentMissing, exchangeErr.Diagnostic().Detail())
	assert.Equal(t, OutcomeAuthorizationDenied, exchangeErr.Diagnostic().Outcome(), "logged as a refusal at WARN, not a broker misconfiguration")
	assert.Equal(t, TargetAgentDelegation, exchangeErr.Diagnostic().RecoveryTarget())
	assert.Equal(t, agentDenialGrantMissing, exchangeErr.Description())
	assert.Empty(t, exchangeErr.ErrorURI())
	assert.Empty(t, f.grants.asked, "no agent state is read for an unregistered agent")

	// Removed between the identity lookup and the agent-subject rules.
	f = newAgentSubjectFixture(t)
	resolver := f.resolver(t)
	resolver.agentSubject.definitions = &definitionsDouble{agents: &singleAgentRepo{}, links: f.links}
	_, err = resolver.Resolve(security.WithCaptureHolder(context.Background(), security.NewCaptureHolder(security.TransportCapture{})),
		GrantResolutionRequest{
			SubjectToken:       f.selfToken(t, nil),
			ClientAssertion:    f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
			Resource:           evaluationResource,
			GrantType:          "urn:ietf:params:oauth:grant-type:token-exchange",
			RequireCallingPeer: true,
		})
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "access_denied", exchangeErr.Code())
	assert.Equal(t, DetailAgentMissing, exchangeErr.Diagnostic().Detail())
}

func TestAgentSubjectEvaluation_RemovedAgentIsADecision(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.agentRepo.err = ports.ErrNotFound
	decision := f.evaluate(t, f.selfToken(t, nil))
	require.Equal(t, DecisionDeny, decision.Kind, "an AuthZEN client gets decision false, not a server error: %+v", decision.Diagnostic)
	assert.Equal(t, DetailGrantMissing, decision.Detail, "the wire code stays within the published enumeration")
	assert.Equal(t, DetailAgentMissing, decision.Diagnostic.Detail(), "audit keeps the precise reason")
	assert.Empty(t, decision.ConsentURL)
}

func TestAgentSubjectResolve_AgentResolverFindingNoAgentIsADenial(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.detector = "subject_token.sub.startsWith('workload-')"
	missing := NewServerErrorWithCause("no agent configured for the subject identity", ports.ErrNotFound).
		WithDiagnostic(NewDiagnostic(StageIdentityResolution, DetailAgentMissing))
	for _, tc := range []struct {
		name     string
		detector string
		claims   map[string]interface{}
		code     string
	}{
		{"agent subject", f.detector, map[string]interface{}{"sub": "workload-1", "kind": "workload", "azp": "removed-client"}, "access_denied"},
		{"human subject", f.detector, map[string]interface{}{"sub": "alice@example.com", "azp": "removed-client"}, "server_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jwtValidator, err := NewJWTValidator(&MockJWKSProvider{keySet: f.keySet}, "https://auth.example.com", "agentic-identity-broker", 60)
			require.NoError(t, err)
			celEvaluator, err := NewCELEvaluator(CELEvaluatorConfig{
				PrincipalExpression:      "subject_token.sub",
				AgentIDExpression:        "resolveAgentIdByClientId(subject_token.azp)",
				AgentSubjectExpression:   tc.detector,
				AuthorizationExpression:  "true",
				EvaluationTimeout:        100 * time.Millisecond,
				ResolveAgentIDByClientID: func(string) (string, error) { return "", missing },
			})
			require.NoError(t, err)
			resolver := f.resolver(t)
			resolver.jwtValidator, resolver.celEvaluator = jwtValidator, celEvaluator
			_, err = resolver.Resolve(security.WithCaptureHolder(context.Background(), security.NewCaptureHolder(security.TransportCapture{})),
				GrantResolutionRequest{
					SubjectToken:       f.token(t, tc.claims),
					ClientAssertion:    f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
					Resource:           evaluationResource,
					GrantType:          "urn:ietf:params:oauth:grant-type:token-exchange",
					RequireCallingPeer: true,
				})
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, tc.code, exchangeErr.Code())
			assert.Equal(t, DetailAgentMissing, exchangeErr.Diagnostic().Detail())
		})
	}
}

func TestAgentSubjectResolve_CachedDefinitionDoesNotMakeAFreshGrantStale(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolver := f.resolver(t)
	resolve := func() error {
		_, err := resolver.Resolve(security.WithCaptureHolder(context.Background(), security.NewCaptureHolder(security.TransportCapture{})),
			GrantResolutionRequest{
				SubjectToken:       f.selfToken(t, nil),
				ClientAssertion:    f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
				Resource:           evaluationResource,
				GrantType:          "urn:ietf:params:oauth:grant-type:token-exchange",
				RequireCallingPeer: true,
			})
		return err
	}
	// This replica cached the set before the administrator added the granted capability to it.
	current := f.psRepo.psMap[f.readerPSID]
	older := current.Copy()
	older.Capabilities = nil
	f.psRepo.psMap[f.readerPSID] = older
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, resolve(), &exchangeErr)
	require.Equal(t, DetailGrantStale, exchangeErr.Diagnostic().Detail(), "a grant that the stored set does not cover is stale")

	f.psRepo.psMap[f.readerPSID] = current
	require.NoError(t, resolve(), "the stored definitions admit the grant, so the cached ones must not deny it")
	require.NoError(t, resolve(), "the refreshed definitions stay cached")
}

func TestAgentSubjectExchange_FailsClosedWithoutTokenProvider(t *testing.T) {
	f := newAgentSubjectFixture(t)
	resolved := agentResolvedGrant(f, t)
	_, err := (&TokenExchangeService{}).exchangeAgentSubject(context.Background(), resolved, ServiceRef{}, AuthorizationRef{})
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "server_error", exchangeErr.Code())
}

func TestAgentSubjectExchange_ExchangeTimeConditionsAreAgentDenials(t *testing.T) {
	for _, tc := range []struct {
		err         error
		code        string
		detail      FailureDetail
		description string
	}{
		{oauth2session.ErrServiceAccountGone, "access_denied", DetailAccountLinkMissing, agentDenialLinkMissing},
		{oauth2session.ErrServiceAccountCeilingExceeded, "access_denied", DetailAccountCeilingExceeded, agentDenialCeilingExceeded},
		{oauth2session.ErrServiceAccountKindUnsupported, "access_denied", DetailAccountKindUnsupported, agentDenialKindUnsupported},
		{oauth2session.ErrServiceAccountNotReady, "access_denied", DetailAccountNotReady, agentDenialAccountNotReady},
		{oauth2session.ErrServiceAccountDecryption, "server_error", DetailAccountDecryptionFailed, ""},
		{oauth2session.ErrServiceAccountUnavailable, "server_error", DetailAccountRepositoryUnavailable, ""},
		{oauth2session.NewOperationError(oauth2session.NewErrorMetadata(oauth2session.OperationSessionLookup, oauth2session.DetailPersistenceFailed), errors.New("down")),
			"server_error", DetailSessionPersistenceFailed, ""},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			mapped := serviceAccountTokenError(tc.err)
			assert.Equal(t, tc.code, mapped.Code())
			assert.Equal(t, tc.detail, mapped.Diagnostic().Detail())
			assert.Empty(t, mapped.ErrorURI())
			if tc.description != "" {
				assert.Equal(t, tc.description, mapped.Description())
				assert.Equal(t, RecoveryFixConfiguration, mapped.Diagnostic().RecoveryAction())
			}
		})
	}
	notReady := serviceAccountTokenError(oauth2session.ErrServiceAccountNotReady)
	assert.Equal(t, StageSessionLookup, notReady.Diagnostic().Stage())
	assert.Equal(t, TargetServiceAccount, notReady.Diagnostic().RecoveryTarget())
}

func TestAgentSubjectResolve_DetectionFailureReadsNoAgentState(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.detector = "subject_token.sub == subject_token.missing"
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.Nil(t, resolved)
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, "server_error", exchangeErr.Code(), "a detection failure is never \"not an agent\"")
	assert.Empty(t, f.grants.asked)
	assert.Zero(t, f.links.calls)
	assert.Empty(t, f.ceilings.asked)
	assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls)
}

func TestAgentSubjectResolve_NonMatchingDetectorTakesTheHumanPath(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.detector = "has(subject_token.sub) && subject_token.sub == 'nobody'"
	f.grantRepo.grant = nil
	resolved, _, err := f.resolve(t, f.selfToken(t, nil))
	require.Nil(t, resolved)
	var exchangeErr *TokenExchangeError
	require.ErrorAs(t, err, &exchangeErr)
	assert.Equal(t, DetailGrantMissing, exchangeErr.Diagnostic().Detail())
	assert.NotEmpty(t, exchangeErr.ErrorURI(), "the human path keeps its consent recovery")
	assert.Equal(t, id.SubjectCategoryHuman, exchangeErr.Authorization().SubjectCategory)
	assert.Equal(t, 1, f.grantRepo.findByPrincipalAndAgentCalls, "only the human-kind grant is read")
	assert.Empty(t, f.grants.asked, "no agent grant is read")
	assert.Zero(t, f.links.calls)
}
