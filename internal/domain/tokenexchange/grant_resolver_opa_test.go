package tokenexchange

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

type callerRevision struct {
	label, admission string
	action           ports.PolicyAction
	err              error
	calls            int
	inputs           []ports.PolicyInput
	onEvaluate       func()
}

func (r *callerRevision) Label() string       { return r.label }
func (r *callerRevision) AdmissionID() string { return r.admission }
func (r *callerRevision) Evaluate(_ context.Context, name string, in ports.PolicyInput) (ports.PolicyAction, error) {
	r.calls++
	r.inputs = append(r.inputs, in)
	if name != "token_exchange" {
		return "", ports.ErrPolicyDecisionInvalid
	}
	if r.onEvaluate != nil {
		r.onEvaluate()
	}
	return r.action, r.err
}

type callerResourceProbe struct {
	ports.ThirdpartyOAuth2ProviderRepository
	lookups         []string
	credentialReads int
}

func (r *callerResourceProbe) FindByProtectedResource(ctx context.Context, resource string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.lookups = append(r.lookups, resource)
	return r.ThirdpartyOAuth2ProviderRepository.FindByProtectedResource(ctx, resource)
}

func (r *callerResourceProbe) Get(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.credentialReads++
	return nil, errors.New("unexpected provider credential read")
}

type callerSource struct {
	mu              sync.Mutex
	revision        ports.PolicyRevision
	currents, stops int
	await           func(context.Context) error
}

func (s *callerSource) Current() ports.PolicyRevision {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currents++
	return s.revision
}
func (s *callerSource) replace(r ports.PolicyRevision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision = r
}
func (s *callerSource) Stop(context.Context) { s.stops++ }
func (s *callerSource) AwaitReady(ctx context.Context) error {
	if s.await != nil {
		return s.await(ctx)
	}
	return nil
}

func opaResolver(t *testing.T, f *evaluationFixture, rev *callerRevision) (*GrantResolver, *callerSource, *callerResourceProbe) {
	t.Helper()
	f.celExpr = "false"
	r := f.newService(t).resolver
	probe := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: f.serviceRepo}
	r.providerService = newTestProviderService(probe)
	t.Cleanup(func() { assert.Zero(t, probe.credentialReads, "resolution must not read provider credentials") })
	src := &callerSource{revision: rev}
	r.WithCallerPolicy(opaOnlyPolicy(t, &opaCallerPolicy{source: src}), f.canonical)
	r.serviceScope = func(*model.ThirdpartyOAuth2ProviderEntity) string {
		return "https://broker.example.com/sessions/repo-api"
	}
	return r, src, probe
}
func resolverRequest(t *testing.T, f *evaluationFixture) GrantResolutionRequest {
	t.Helper()
	return GrantResolutionRequest{SubjectToken: f.token(t, nil), ClientAssertion: f.token(t, nil), Resource: evaluationResource, GrantType: TokenExchangeGrantType, Operation: "exchange"}
}

func TestOPAResolverHeldFailureMatrix(t *testing.T) {
	cause := errors.New("repository unavailable")
	cases := []struct {
		name                       string
		setup                      func(*evaluationFixture, *GrantResolutionRequest)
		detail                     FailureDetail
		agent                      bool
		grantReads, canonicalReads int
		recoverable                bool
	}{
		{name: "invalid agent identity", setup: func(f *evaluationFixture, req *GrantResolutionRequest) {
			req.SubjectToken = f.token(t, map[string]interface{}{"azp": "not-uuid"})
		}, detail: DetailAgentInvalid},
		{name: "agent missing", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.agentRepo.agent = nil }, detail: DetailAgentMissing},
		{name: "agent repository", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.agentRepo.err = cause }, detail: DetailAgentRepositoryUnavailable},
		{name: "anchor mismatch", setup: func(_ *evaluationFixture, req *GrantResolutionRequest) { req.ExpectedAgentID = ptr.To(id.NewAgentID()) }, detail: DetailRequestMalformed, agent: true},
		{name: "grant missing", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.grantRepo.grant = nil }, detail: DetailGrantMissing, agent: true, grantReads: 1, recoverable: true},
		{name: "grant not found", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.grantRepo.err = ports.ErrNotFound }, detail: DetailGrantMissing, agent: true, grantReads: 1, recoverable: true},
		{name: "grant expired", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.grant.ValidUntil = ptr.To(time.Now().Add(-time.Hour))
		}, detail: DetailGrantExpired, agent: true, grantReads: 1, recoverable: true},
		{name: "grant repository", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.grantRepo.err = cause }, detail: DetailGrantRepositoryUnavailable, agent: true, grantReads: 1},
		{name: "grant empty", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.grant.GrantedPermissionSets = nil }, detail: DetailGrantEmpty, agent: true, grantReads: 1, recoverable: true},
		{name: "permission set undeclared", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.agent.PermissionSets = f.agent.PermissionSets[:1]
		}, detail: DetailGrantPermissionSetUndeclared, agent: true, grantReads: 1, recoverable: true},
		{name: "permission set missing", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { delete(f.psRepo.psMap, f.readerPSID) }, detail: DetailGrantPermissionSetMissing, agent: true, grantReads: 1, recoverable: true},
		{name: "permission set repository", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.psRepo.getByIDsErr = cause }, detail: DetailGrantRepositoryUnavailable, agent: true, grantReads: 1},
		{name: "capability missing", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.capabilities = staticCapabilities{} }, detail: DetailGrantPermissionSetMissing, agent: true, grantReads: 1, recoverable: true},
		{name: "capability repository", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.capabilities = failingCapabilities{err: cause}
		}, detail: DetailGrantRepositoryUnavailable, agent: true, grantReads: 1},
		{name: "coverage service omitted", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.grant.GrantedPermissionSets = f.grant.GrantedPermissionSets[:1]
			f.grant.GrantedPermissionSets[0].GrantedCapabilityIDs = []id.CapabilityID{testCapabilities.ID(f.writerPSID, f.otherSvcID)}
		}, detail: DetailGrantServiceOmitted, agent: true, grantReads: 1, recoverable: true},
		{name: "coverage service excluded", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.agent.ServiceRequirements = f.agent.ServiceRequirements[1:]
		}, detail: DetailGrantServiceRequirementExcluded, agent: true, grantReads: 1, recoverable: true},
		{name: "coverage scopes disjoint", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) {
			f.agent.ServiceRequirements[0].RequiredScopes = []string{"ungranted"}
		}, detail: DetailGrantScopeIntersectionEmpty, agent: true, grantReads: 1, recoverable: true},
		{name: "canonical identifiers", setup: func(f *evaluationFixture, _ *GrantResolutionRequest) { f.canonical.err = cause }, detail: DetailResourceRepositoryUnavailable, agent: true, grantReads: 1, canonicalReads: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, outcome := range []string{"allow", "deny", "invalid", "error"} {
				t.Run(outcome, func(t *testing.T) {
					f := newEvaluationFixture(t)
					req := resolverRequest(t, f)
					tc.setup(f, &req)
					var original *TokenExchangeError
					if outcome == "allow" && tc.name != "canonical identifiers" {
						baseline := f.newService(t).resolver
						baseline.serviceScope = func(*model.ThirdpartyOAuth2ProviderEntity) string {
							return "https://broker.example.com/sessions/repo-api"
						}
						_, baselineErr := baseline.Resolve(t.Context(), req)
						require.ErrorAs(t, baselineErr, &original)
						f.grantRepo.findByPrincipalAndAgentCalls = 0
					}
					// CEL deliberately differs: caller denial precedes all resource/delegation reads;
					// canonical lookup is lazy and absent from ordinary CEL exchange.
					rev := &callerRevision{label: "governance", admission: "revision-1", action: ports.PolicyAllow}
					switch outcome {
					case "deny":
						rev.action = ports.PolicyDeny
					case "invalid":
						rev.err = ports.ErrPolicyDecisionInvalid
					case "error":
						rev.err = ports.ErrPolicyEvaluationFailed
					}
					r, src, probe := opaResolver(t, f, rev)
					resolved, err := r.Resolve(t.Context(), req)
					require.Error(t, err)
					assert.Nil(t, resolved)
					assert.Equal(t, 1, src.currents)
					require.Equal(t, 1, rev.calls)
					assert.Equal(t, tc.grantReads, f.grantRepo.findByPrincipalAndAgentCalls)
					assert.Equal(t, tc.canonicalReads, f.canonical.calls)
					ctx := rev.inputs[0]["context"].(map[string]any)
					assert.Equal(t, tc.agent, ctx["agent"] != nil)
					assert.Equal(t, f.service.ID.String(), ctx["service"].(map[string]any)["id"])
					for _, key := range []string{"principal", "resource", "grant", "permission_sets", "granted_capabilities"} {
						assert.NotContains(t, ctx, key)
					}
					var te *TokenExchangeError
					require.ErrorAs(t, err, &te)
					assert.Equal(t, f.service.ID, te.Service().ID)
					assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, te.PolicyDecision())
					assert.Equal(t, []string{Normalize(req.Resource)}, probe.lookups)
					want := tc.detail
					switch outcome {
					case "deny":
						want = DetailClientPolicyDenied
					case "invalid":
						want = DetailOPADecisionInvalid
					case "error":
						want = DetailOPAEvaluationFailed
					}
					assert.Equal(t, want, te.Diagnostic().Detail())
					if original != nil {
						assert.Equal(t, original.Code(), te.Code())
						assert.Equal(t, original.HTTPStatus(), te.HTTPStatus())
						assert.Equal(t, original.Description(), te.Description())
						assert.Equal(t, original.Diagnostic(), te.Diagnostic())
						assert.Equal(t, original.ErrorURI(), te.ErrorURI())
						assert.Equal(t, original.Scope(), te.Scope())
					}
					if outcome == "allow" && tc.recoverable {
						assert.Equal(t, "https://broker.example.com/agents/"+f.agent.ID.String(), te.ErrorURI())
						// Eligibility failures must not invent a scope hint.
						if tc.name == "grant missing" || tc.name == "grant expired" {
							assert.Equal(t, "https://broker.example.com/sessions/repo-api", te.Scope())
						}
					} else {
						assert.Empty(t, te.ErrorURI())
						assert.Empty(t, te.Scope())
					}
					if outcome != "allow" {
						assert.Equal(t, StageClientAuthorization, te.Diagnostic().Stage())
					}
					if tc.name == "anchor mismatch" && outcome == "allow" {
						require.ErrorIs(t, err, ErrAgentAnchorMismatch)
					}
					if tc.name == "canonical identifiers" && outcome == "allow" {
						require.ErrorIs(t, err, cause)
					}
				})
			}
		})
	}
}

func TestOPAResolverValidationAndServicePrecedePolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*testing.T, *evaluationFixture, *GrantResolutionRequest)
		detail FailureDetail
	}{
		{"invalid subject", func(_ *testing.T, _ *evaluationFixture, r *GrantResolutionRequest) { r.SubjectToken = "invalid" }, DetailSubjectInvalid},
		{"invalid client", func(_ *testing.T, _ *evaluationFixture, r *GrantResolutionRequest) { r.ClientAssertion = "invalid" }, DetailClientInvalid},
		{"untrusted subject signature", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			key, _ := generateTestRSAKeySet(t)
			untrusted := *f
			untrusted.privateKey = key
			r.SubjectToken = untrusted.token(t, nil)
		}, DetailSubjectInvalid},
		{"untrusted client signature", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			key, _ := generateTestRSAKeySet(t)
			untrusted := *f
			untrusted.privateKey = key
			r.ClientAssertion = untrusted.token(t, nil)
		}, DetailClientInvalid},
		{"expired subject", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			r.SubjectToken = f.token(t, map[string]interface{}{"exp": time.Now().Add(-time.Hour).Unix()})
		}, DetailSubjectExpired},
		{"expired client", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			r.ClientAssertion = f.token(t, map[string]interface{}{"exp": time.Now().Add(-time.Hour).Unix()})
		}, DetailClientExpired},
		{"agent extraction", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			r.SubjectToken = f.token(t, map[string]interface{}{"azp": nil})
		}, DetailCELEvaluationFailed},
		{"missing peer", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			r.RequireCallingPeer = true
			r.ClientAssertion = f.token(t, map[string]interface{}{"sub": nil})
		}, DetailClientInvalid},
		{"principal extraction", func(t *testing.T, f *evaluationFixture, r *GrantResolutionRequest) {
			r.SubjectToken = f.token(t, map[string]interface{}{"sub": nil})
		}, DetailCELEvaluationFailed},
		{"unregistered", func(_ *testing.T, f *evaluationFixture, _ *GrantResolutionRequest) {
			f.serviceRepo.service = nil
			f.serviceRepo.err = NewResourceUnregisteredError()
		}, DetailResourceUnregistered},
		{"resource repository", func(_ *testing.T, f *evaluationFixture, _ *GrantResolutionRequest) {
			f.serviceRepo.err = errors.New("unavailable")
		}, DetailResourceRepositoryUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvaluationFixture(t)
			req := resolverRequest(t, f)
			tc.setup(t, f, &req)
			r, src, probe := opaResolver(t, f, &callerRevision{action: ports.PolicyDeny})
			_, err := r.Resolve(t.Context(), req)
			require.Error(t, err)
			var te *TokenExchangeError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tc.detail, te.Diagnostic().Detail())
			lookups := probe.lookups
			if tc.name == "unregistered" || tc.name == "resource repository" {
				assert.Equal(t, []string{evaluationResource}, lookups)
			} else {
				assert.Empty(t, lookups)
			}
			assert.Zero(t, src.currents)
			assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls)
			assert.Zero(t, f.canonical.calls)
		})
	}
}

func TestOPAResolverProjectionParityAndCELReadCounts(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "scopes", true: "empty scopes"}[empty], func(t *testing.T) {
			f := newEvaluationFixture(t)
			if empty {
				f.service.ID = f.otherSvcID
				f.service.CanonicalID = nil
				f.agent.ServiceRequirements[0].RequiredScopes = nil
			}
			celService := f.newService(t)
			req := resolverRequest(t, f)
			req.Resource = evaluationResource + "/"
			celResolved, err := celService.resolver.Resolve(t.Context(), req)
			require.NoError(t, err)
			assert.Nil(t, celResolved.GrantContext)
			assert.Zero(t, f.canonical.calls)
			evaluationRequest := f.request(t)
			evaluationRequest.ResourceID = req.Resource
			permit := celService.Evaluate(t.Context(), evaluationRequest, req.ClientAssertion)
			require.Equal(t, DecisionPermit, permit.Kind)
			require.Equal(t, 1, f.canonical.calls)
			want := permit.Context
			f.canonical.calls = 0
			rev := &callerRevision{action: ports.PolicyAllow, label: "same-label", admission: "one"}
			r, source, _ := opaResolver(t, f, rev)
			got, err := r.Resolve(t.Context(), req)
			require.NoError(t, err)
			assert.Equal(t, want, got.GrantContext)
			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "same-label", PolicyAdmissionID: "one"}, got.PolicyDecision)
			assert.Equal(t, 1, source.currents)
			assert.Equal(t, 1, rev.calls)
			assert.Equal(t, 1, f.canonical.calls)
			require.NotNil(t, got.GrantContext)
			projected := rev.inputs[0]["context"].(map[string]any)
			assert.Equal(t, req.Resource, projected["request"].(map[string]any)["resource"])
			assert.Equal(t, evaluationResource, projected["service"].(map[string]any)["resource_uri"])
			assert.Equal(t, projected["service"].(map[string]any)["id"], projected["resource"].(map[string]any)["service_id"])
			assert.Equal(t, projected["service"].(map[string]any)["resource_uri"], projected["resource"].(map[string]any)["resource_uri"])
			assert.IsType(t, int64(0), projected["subject_token"].(map[string]any)["exp"])
			if empty {
				assert.Equal(t, []string{}, got.GrantContext.Resource.Scopes)
			}
		})
	}
	t.Run("CEL denies before resource and canonical queries", func(t *testing.T) {
		f := newEvaluationFixture(t)
		f.celExpr = "false"
		f.serviceRepo.err = errors.New("must not be seen")
		r := f.newService(t).resolver
		probe := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: f.serviceRepo}
		r.providerService = newTestProviderService(probe)
		_, err := r.Resolve(t.Context(), resolverRequest(t, f))
		var te *TokenExchangeError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, DetailClientPolicyDenied, te.Diagnostic().Detail())
		assert.Empty(t, probe.lookups)
		assert.Zero(t, f.canonical.calls)
		assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls)
	})
}

type snapshotAgentRepo struct {
	ports.AgentRepository
	load func() (*storage.Agent, error)
}

func (r snapshotAgentRepo) Get(context.Context, id.AgentID) (*storage.Agent, error) { return r.load() }

type snapshotServiceRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	load func(string) (*model.ThirdpartyOAuth2ProviderEntity, error)
}

func (r snapshotServiceRepo) FindByProtectedResource(_ context.Context, resource string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	return r.load(resource)
}

func TestOPAResolverDeterministicSnapshots(t *testing.T) {
	f := newEvaluationFixture(t)
	metadata := func(value string) model.ObjectMetadata {
		return model.RestoreObjectMetadata(map[string]string{"state": value}, nil)
	}
	f.service.ObjectMetadata = metadata("before-service-lookup")
	f.agent.ObjectMetadata = metadata("before-agent-lookup")
	first := &callerRevision{label: "operator-label", admission: "first", action: ports.PolicyAllow}
	second := &callerRevision{label: "operator-label", admission: "second", action: ports.PolicyDeny}
	r, source, _ := opaResolver(t, f, first)
	serviceRead, releaseService := make(chan struct{}), make(chan struct{})
	agentRead, releaseAgent := make(chan struct{}), make(chan struct{})
	reads := 0
	// The service snapshot predates the agent lookup. A write between them is visible only
	// to the latter; there is deliberately no atomic cross-object/revision snapshot.
	r.providerService = newTestProviderService(snapshotServiceRepo{load: func(resource string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
		assert.Equal(t, evaluationResource, resource)
		snapshot := f.service.Copy()
		if reads == 0 {
			close(serviceRead)
			<-releaseService
		}
		return snapshot, nil
	}})
	r.agentRepository = snapshotAgentRepo{load: func() (*storage.Agent, error) {
		snapshot := f.agent.Copy()
		if reads == 0 {
			close(agentRead)
			<-releaseAgent
		}
		reads++
		return snapshot, nil
	}}
	entered, release := make(chan struct{}), make(chan struct{})
	first.onEvaluate = func() { close(entered); <-release }
	req := resolverRequest(t, f)
	type result struct {
		resolved *ResolvedGrant
		err      error
	}
	done := make(chan result, 1)
	go func() { d, err := r.Resolve(t.Context(), req); done <- result{d, err} }()
	waitFor := func(barrier <-chan struct{}) {
		t.Helper()
		select {
		case <-barrier:
		case got := <-done:
			t.Fatalf("resolution ended before barrier: %v", got.err)
		case <-time.After(5 * time.Second):
			t.Fatal("resolution did not reach barrier")
		}
	}
	waitFor(serviceRead)
	f.service.ObjectMetadata = metadata("after-service-lookup")
	f.agent.ObjectMetadata = metadata("between-lookups")
	close(releaseService)
	waitFor(agentRead)
	f.agent.ObjectMetadata = metadata("after-agent-lookup")
	close(releaseAgent)
	waitFor(entered)
	source.replace(second)
	close(release)
	got := <-done
	require.NoError(t, got.err)
	assert.Equal(t, "first", got.resolved.PolicyDecision.PolicyAdmissionID)
	ctx := first.inputs[0]["context"].(map[string]any)
	assert.Equal(t, "before-service-lookup", ctx["service"].(map[string]any)["labels"].(map[string]any)["state"])
	assert.Equal(t, "between-lookups", ctx["agent"].(map[string]any)["labels"].(map[string]any)["state"])
	_, err := r.Resolve(t.Context(), req)
	var te *TokenExchangeError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, DetailClientPolicyDenied, te.Diagnostic().Detail())
	require.Equal(t, 1, second.calls)
	assert.Equal(t, 1, first.calls)
	assert.Equal(t, 2, source.currents)
	assert.Equal(t, "after-service-lookup", second.inputs[0]["context"].(map[string]any)["service"].(map[string]any)["labels"].(map[string]any)["state"])
	assert.Equal(t, "after-agent-lookup", second.inputs[0]["context"].(map[string]any)["agent"].(map[string]any)["labels"].(map[string]any)["state"])
}

func TestOPAResolverOperationContextParity(t *testing.T) {
	f := newEvaluationFixture(t)
	revision := &callerRevision{action: ports.PolicyAllow}
	r, source, _ := opaResolver(t, f, revision)
	req := resolverRequest(t, f)
	req.HTTP = policyenvelope.RequestAttributes{Method: "POST", Path: "/oauth2/token", ContentType: "application/x-www-form-urlencoded", Form: map[string][]string{"operation": {"forged"}, "subject_token": {"secret"}}}
	exchange, err := r.Resolve(t.Context(), req)
	require.NoError(t, err)
	req.Operation = "evaluation"
	req.HTTP.Path = "/access/v1/evaluation"
	req.HTTP.ContentType = "application/json"
	evaluation, err := r.Resolve(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, revision.inputs, 2)
	assert.Equal(t, exchange.GrantContext, evaluation.GrantContext)
	assert.Equal(t, revision.inputs[0]["context"], revision.inputs[1]["context"])
	assert.Equal(t, "exchange", revision.inputs[0]["operation"])
	assert.Equal(t, "evaluation", revision.inputs[1]["operation"])
	assert.NotEqual(t, revision.inputs[0]["attributes"], revision.inputs[1]["attributes"])
	assert.Equal(t, map[string]any{"operation": []any{"forged"}}, revision.inputs[0]["parsed_body"])
	assert.Nil(t, revision.inputs[1]["parsed_body"])
	assert.Equal(t, 2, source.currents)
	assert.Equal(t, 2, f.canonical.calls)
}

func TestOPAResolverCancellationIsPolicyFailure(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(map[bool]string{false: "resolved", true: "held grant missing"}[held], func(t *testing.T) {
			f := newEvaluationFixture(t)
			if held {
				f.grantRepo.grant = nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			revision := &callerRevision{label: "label", admission: "one", action: ports.PolicyAllow, onEvaluate: cancel}
			r, source, _ := opaResolver(t, f, revision)
			result, err := r.Resolve(ctx, resolverRequest(t, f))
			assert.Nil(t, result)
			var te *TokenExchangeError
			require.ErrorAs(t, err, &te)
			require.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, "server_error", te.Code())
			assert.Equal(t, DetailCallerCanceled, te.Diagnostic().Detail())
			assert.Equal(t, StageClientAuthorization, te.Diagnostic().Stage())
			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "label", PolicyAdmissionID: "one"}, te.PolicyDecision())
			assert.Empty(t, te.ErrorURI())
			assert.Empty(t, te.Scope())
			assert.Equal(t, 1, source.currents)
			assert.Equal(t, 1, revision.calls)
		})
	}
}

func TestOPAResolverAgentSubjectPolicyInput(t *testing.T) {
	f := newAgentSubjectFixture(t)
	f.celExpr = "false"
	rev := &callerRevision{action: ports.PolicyAllow}
	r := f.resolver(t).WithCallerPolicy(opaOnlyPolicy(t, &opaCallerPolicy{source: &callerSource{revision: rev}}), f.canonical)
	resolved, err := r.Resolve(t.Context(), GrantResolutionRequest{
		SubjectToken: f.selfToken(t, nil), ClientAssertion: f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
		Resource: evaluationResource, GrantType: TokenExchangeGrantType, Operation: "exchange", RequireCallingPeer: true,
	})
	require.NoError(t, err)
	assert.Equal(t, id.SubjectCategoryAgent, resolved.SubjectCategory)
	require.Len(t, rev.inputs, 1)
	ctx := rev.inputs[0]["context"].(map[string]any)
	assert.Equal(t, "agent", ctx["subject_category"])
	assert.NotContains(t, ctx, "principal")
	assert.Equal(t, f.agent.ID.String(), ctx["agent"].(map[string]any)["id"])
	grant := ctx["grant"].(map[string]any)
	assert.Equal(t, f.agentGrant.ID.String(), grant["id"])
	assert.Equal(t, int64(2), grant["version"])
	assert.Equal(t, []any{"read:repo"}, ctx["resource"].(map[string]any)["scopes"])
	assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "an agent subject reads no human grant")
}

// policyStageOutcome is one outcome of a stage: as a CEL expression and as an OPA revision result.
type policyStageOutcome struct {
	name       string
	expression string
	action     ports.PolicyAction
	err        error
}

var policyStageOutcomes = []policyStageOutcome{
	{name: "allow", expression: "true", action: ports.PolicyAllow},
	{name: "deny", expression: "false", action: ports.PolicyDeny},
	{name: "fault", expression: "client_assertion.missing == 'value'", err: ports.ErrPolicyEvaluationFailed},
}

func (o policyStageOutcome) revision() *callerRevision {
	return &callerRevision{label: "governance", admission: "revision-1", action: o.action, err: o.err}
}

// combinedPolicy is the caller policy of type "cel+opa" over the given evaluator and revision.
func combinedPolicy(t *testing.T, evaluator *CELEvaluator, rev *callerRevision) (*CallerPolicy, *callerSource) {
	t.Helper()
	source := &callerSource{revision: rev}
	policy, err := NewCallerPolicy(ports.AuthorizationConfig{Type: ports.AuthorizationTypeCELOPA},
		NewCELCallerPolicy(evaluator), &opaCallerPolicy{source: source})
	require.NoError(t, err)
	return policy, source
}

func combinedResolver(t *testing.T, f *evaluationFixture, rev *callerRevision) (*GrantResolver, *callerSource, *callerResourceProbe) {
	t.Helper()
	r := f.newService(t).resolver
	probe := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: f.serviceRepo}
	r.providerService = newTestProviderService(probe)
	t.Cleanup(func() { assert.Zero(t, probe.credentialReads, "resolution must not read provider credentials") })
	policy, source := combinedPolicy(t, r.celEvaluator, rev)
	r.WithCallerPolicy(policy, f.canonical)
	return r, source, probe
}

func TestCombinedPolicyExchangeMatrix(t *testing.T) {
	celRecord := PolicyDecisionRecord{Engine: "cel"}
	opaRecord := PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}
	for _, held := range []bool{false, true} {
		for _, cel := range policyStageOutcomes {
			for _, opa := range policyStageOutcomes {
				t.Run(map[bool]string{false: "resolved", true: "held failure"}[held]+"/cel "+cel.name+"/opa "+opa.name, func(t *testing.T) {
					f := newEvaluationFixture(t)
					f.celExpr = cel.expression
					if held {
						f.grantRepo.grant = nil
					}
					rev := opa.revision()
					r, source, probe := combinedResolver(t, f, rev)

					resolved, err := r.Resolve(t.Context(), resolverRequest(t, f))

					celAllows := cel.name == "allow"
					evaluations, record := 0, celRecord
					if celAllows {
						evaluations, record = 1, opaRecord
						assert.Equal(t, []string{evaluationResource}, probe.lookups)
					} else {
						assert.Empty(t, probe.lookups, "a CEL rejection or fault precedes every lookup")
						assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls)
						assert.Zero(t, f.canonical.calls)
					}
					assert.Equal(t, evaluations, rev.calls)
					assert.Equal(t, evaluations, source.currents)

					if celAllows && opa.name == "allow" && !held {
						require.NoError(t, err)
						assert.Equal(t, record, resolved.PolicyDecision)
						return
					}
					assert.Nil(t, resolved)
					var got *TokenExchangeError
					require.ErrorAs(t, err, &got)
					assert.Equal(t, record, got.PolicyDecision())
					code, detail := "server_error", DetailCELEvaluationFailed
					switch {
					case cel.name == "deny":
						code, detail = "access_denied", DetailClientPolicyDenied
					case cel.name == "fault":
					case opa.name == "deny":
						code, detail = "access_denied", DetailClientPolicyDenied
					case opa.name == "fault":
						detail = DetailOPAEvaluationFailed
					default:
						assert.Equal(t, DetailGrantMissing, got.Diagnostic().Detail())
						assert.NotEmpty(t, got.ErrorURI(), "both stages allow, so the held failure keeps its recovery")
						return
					}
					assert.Equal(t, code, got.Code())
					assert.Equal(t, detail, got.Diagnostic().Detail())
					assert.Equal(t, StageClientAuthorization, got.Diagnostic().Stage())
					assert.Empty(t, got.ErrorURI())
					assert.Empty(t, got.Scope())
				})
			}
		}
	}
}

func TestCombinedPolicyUnregisteredResourceRecordsCEL(t *testing.T) {
	f := newEvaluationFixture(t)
	f.serviceRepo.service = nil
	f.serviceRepo.err = NewResourceUnregisteredError()
	rev := &callerRevision{action: ports.PolicyDeny}
	r, source, _ := combinedResolver(t, f, rev)
	_, err := r.Resolve(t.Context(), resolverRequest(t, f))
	var got *TokenExchangeError
	require.ErrorAs(t, err, &got)
	assert.Equal(t, InvalidTargetError, got.Code())
	assert.Equal(t, DetailResourceUnregistered, got.Diagnostic().Detail())
	assert.Equal(t, PolicyDecisionRecord{Engine: "cel"}, got.PolicyDecision())
	assert.Zero(t, rev.calls)
	assert.Zero(t, source.currents)
}

func TestCombinedPolicyMalformedQueryRecordsOPAWithoutRevision(t *testing.T) {
	f := newEvaluationFixture(t)
	rev := &callerRevision{action: ports.PolicyAllow, label: "governance", admission: "one"}
	r, _, _ := combinedResolver(t, f, rev)
	req := resolverRequest(t, f)
	req.HTTP = policyenvelope.RequestAttributes{RawQuery: "%invalid"}
	_, err := r.Resolve(t.Context(), req)
	var got *TokenExchangeError
	require.ErrorAs(t, err, &got)
	assert.Equal(t, "invalid_request", got.Code())
	assert.Equal(t, PolicyDecisionRecord{Engine: "opa"}, got.PolicyDecision())
	assert.Zero(t, rev.calls)
}

func TestCombinedPolicyOPAInputMatchesTypeOPA(t *testing.T) {
	f := newEvaluationFixture(t)
	req := resolverRequest(t, f)
	combined := &callerRevision{action: ports.PolicyAllow}
	r, _, _ := combinedResolver(t, f, combined)
	_, err := r.Resolve(t.Context(), req)
	require.NoError(t, err)
	opaOnly := &callerRevision{action: ports.PolicyAllow}
	r, _, _ = opaResolver(t, f, opaOnly)
	_, err = r.Resolve(t.Context(), req)
	require.NoError(t, err)
	require.Len(t, combined.inputs, 1)
	assert.Equal(t, opaOnly.inputs, combined.inputs, "the OPA stage receives no CEL result and no policy type")
}

func TestCombinedPolicyAgentSubjectDenials(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		action           ports.PolicyAction
		engine           string
		calls            int
	}{
		{"both allow", "true", ports.PolicyAllow, "opa", 1},
		{"CEL denies", "false", ports.PolicyAllow, "cel", 0},
		{"OPA denies", "true", ports.PolicyDeny, "opa", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentSubjectFixture(t)
			f.celExpr = tc.expression
			rev := &callerRevision{action: tc.action}
			r := f.resolver(t)
			policy, _ := combinedPolicy(t, r.celEvaluator, rev)
			resolved, err := r.WithCallerPolicy(policy, f.canonical).Resolve(t.Context(), GrantResolutionRequest{
				SubjectToken: f.selfToken(t, nil), ClientAssertion: f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
				Resource: evaluationResource, GrantType: TokenExchangeGrantType, Operation: "exchange", RequireCallingPeer: true,
			})
			assert.Equal(t, tc.calls, rev.calls)
			assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "an agent subject reads no human grant")
			if tc.name == "both allow" {
				require.NoError(t, err)
				assert.Equal(t, id.SubjectCategoryAgent, resolved.SubjectCategory)
				assert.Equal(t, "agent", rev.inputs[0]["context"].(map[string]any)["subject_category"])
				return
			}
			var got *TokenExchangeError
			require.ErrorAs(t, err, &got)
			assert.Equal(t, "access_denied", got.Code())
			assert.Equal(t, DetailClientPolicyDenied, got.Diagnostic().Detail())
			assert.Equal(t, tc.engine, got.PolicyDecision().Engine)
			assert.Equal(t, id.SubjectCategoryAgent, got.Authorization().SubjectCategory)
			assert.Empty(t, got.ErrorURI())
		})
	}
}

func TestOPAResolverAgentSubjectHeldFailures(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*agentSubjectFixture)
		detail FailureDetail
	}{
		{name: "agent grant missing", setup: func(f *agentSubjectFixture) { f.grants.grant = nil }, detail: DetailGrantMissing},
		{name: "account link missing", setup: func(f *agentSubjectFixture) { f.links.links = map[id.ServiceID]id.ServiceAccountID{} }, detail: DetailAccountLinkMissing},
	}
	for _, tc := range cases {
		for _, action := range []ports.PolicyAction{ports.PolicyAllow, ports.PolicyDeny} {
			t.Run(fmt.Sprintf("%s/%s", tc.name, action), func(t *testing.T) {
				f := newAgentSubjectFixture(t)
				f.celExpr = "false"
				tc.setup(f)
				rev := &callerRevision{action: action}
				r := f.resolver(t).WithCallerPolicy(opaOnlyPolicy(t, &opaCallerPolicy{source: &callerSource{revision: rev}}), f.canonical)
				_, err := r.Resolve(t.Context(), GrantResolutionRequest{
					SubjectToken: f.selfToken(t, nil), ClientAssertion: f.token(t, map[string]interface{}{"sub": "gateway-prod"}),
					Resource: evaluationResource, GrantType: TokenExchangeGrantType, Operation: "exchange", RequireCallingPeer: true,
				})

				require.Len(t, rev.inputs, 1, "the policy decides once even when the agent's resolution already failed")
				ctx := rev.inputs[0]["context"].(map[string]any)
				assert.Equal(t, "agent", ctx["subject_category"])
				assert.NotContains(t, ctx, "principal")
				assert.NotContains(t, ctx, "grant", "a failed resolution shows the policy no delegation")
				var tokenErr *TokenExchangeError
				require.ErrorAs(t, err, &tokenErr)
				assert.Equal(t, id.SubjectCategoryAgent, tokenErr.Authorization().SubjectCategory)
				if action == ports.PolicyDeny {
					assert.Equal(t, DetailClientPolicyDenied, tokenErr.Diagnostic().Detail(), "deny hides the agent failure")
				} else {
					assert.Equal(t, tc.detail, tokenErr.Diagnostic().Detail(), "allow releases the held agent failure")
				}
				assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls, "an agent subject reads no human grant")
			})
		}
	}
}
