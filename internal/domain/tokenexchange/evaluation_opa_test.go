package tokenexchange

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// The policy double isolates domain classification from OPA input/parser validation.
// Real-policy operation propagation is covered separately below.
type evaluationCallerPolicy struct {
	inputs      []CallerPolicyInput
	err         error
	onAuthorize func()
}

func (p *evaluationCallerPolicy) Authorize(_ context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	p.inputs = append(p.inputs, in)
	if p.onAuthorize != nil {
		p.onAuthorize()
	}
	return PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, p.err
}

type evaluationEncryptionProbe struct {
	MockEncryption
	decrypts int
}

func (p *evaluationEncryptionProbe) Decrypt(context.Context, []byte, map[string]string) ([]byte, error) {
	p.decrypts++
	return nil, errors.New("evaluation must not decrypt provider credentials")
}

func newOPAEvaluationService(t *testing.T, f *evaluationFixture, policy CallerPolicyStage) *AccessEvaluationService {
	t.Helper()
	svc := f.newService(t)
	provider := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: f.serviceRepo}
	encryption := &evaluationEncryptionProbe{}
	sessions := &MockSessionRepository{}
	svc.resolver.providerService = thirdparty.NewThirdpartyOAuth2ProviderService(
		provider, encryption, newNoopBranchKeyManager(), nil, false, slog.New(slog.DiscardHandler),
	).WithUserSessions(sessions)
	svc.resolver.WithCallerPolicy(opaOnlyPolicy(t, policy), f.canonical)
	t.Cleanup(func() {
		assert.Zero(t, provider.credentialReads)
		assert.Zero(t, encryption.decrypts)
		assert.Zero(t, sessions.findByPrincipalAndServiceCalls)
	})
	// Neither AccessEvaluationService nor GrantResolver accepts a token-refresh port.
	return svc
}

func TestAccessEvaluationOPA_PolicyDenialWithoutSubjectCategoryIsAFault(t *testing.T) {
	denied := NewAccessDeniedError("caller denied").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailClientPolicyDenied)).
		WithPolicyDecision(PolicyDecisionRecord{Engine: "opa"})
	decision := (&AccessEvaluationService{}).classify(denied)
	assert.Equal(t, DecisionRequestFailure, decision.Kind)
	assert.Equal(t, 503, decision.Status)

	agent := denied.WithObservation(denied.Diagnostic(), ServiceRef{}, AuthorizationRef{SubjectCategory: id.SubjectCategoryAgent})
	decision = (&AccessEvaluationService{}).classify(agent)
	assert.Equal(t, DecisionPolicyDeny, decision.Kind)
	assert.Equal(t, id.SubjectCategoryAgent, decision.Authorization.SubjectCategory)
}

func TestAccessEvaluationOPA_ResponseClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		kind   DecisionKind
		status int
		detail FailureDetail
	}{
		{name: "caller denial is not consent denial", err: NewAccessDeniedError("caller denied").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailClientPolicyDenied)), kind: DecisionPolicyDeny, detail: DetailClientPolicyDenied},
		{name: "invalid decision is unavailable", err: NewServerError("invalid decision").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPADecisionInvalid)), kind: DecisionRequestFailure, status: 503, detail: DetailOPADecisionInvalid},
		{name: "evaluation failure is unavailable", err: NewServerError("evaluation failed").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPAEvaluationFailed)), kind: DecisionRequestFailure, status: 503, detail: DetailOPAEvaluationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvaluationFixture(t)
			f.celExpr = "false"
			policy := &evaluationCallerPolicy{err: tc.err}
			svc := newOPAEvaluationService(t, f, policy)

			decision := svc.Evaluate(t.Context(), f.request(t), f.token(t, nil))

			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, decision.PolicyDecision)
			assert.Equal(t, tc.kind, decision.Kind)
			assert.Equal(t, tc.status, decision.Status)
			assert.Equal(t, StageClientAuthorization, decision.Diagnostic.Stage())
			assert.Equal(t, tc.detail, decision.Diagnostic.Detail())
			assert.Nil(t, decision.Context)
			assert.Zero(t, decision.MaxAge)
			assert.Empty(t, decision.ConsentURL)
			if tc.kind == DecisionPolicyDeny {
				assert.Equal(t, DetailClientPolicyDenied, decision.Detail)
				assert.Equal(t, id.SubjectCategoryHuman, decision.Authorization.SubjectCategory)
			}
			require.Len(t, policy.inputs, 1, "OPA is selected without CEL fallback")
		})
	}
}

func TestAccessEvaluationOPA_HeldFailurePrecedence(t *testing.T) {
	cause := errors.New("repository unavailable")
	for _, tc := range []struct {
		name  string
		setup func(*evaluationFixture)
	}{
		{name: "agent missing", setup: func(f *evaluationFixture) { f.agentRepo.agent = nil }},
		{name: "agent repository", setup: func(f *evaluationFixture) { f.agentRepo.err = cause }},
		{name: "grant missing", setup: func(f *evaluationFixture) { f.grantRepo.grant = nil }},
		{name: "grant expired", setup: func(f *evaluationFixture) { f.grant.ValidUntil = ptr.To(time.Now().Add(-time.Hour)) }},
		{name: "grant empty", setup: func(f *evaluationFixture) { f.grant.GrantedPermissionSets = nil }},
		{name: "grant repository", setup: func(f *evaluationFixture) { f.grantRepo.err = cause }},
		{name: "permission set repository", setup: func(f *evaluationFixture) { f.psRepo.getByIDsErr = cause }},
		{name: "coverage missing", setup: func(f *evaluationFixture) { f.agent.ServiceRequirements = f.agent.ServiceRequirements[1:] }},
		{name: "canonical identifiers", setup: func(f *evaluationFixture) { f.canonical.err = cause }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, outcome := range []string{"allow", "deny", "invalid", "failure"} {
				t.Run(outcome, func(t *testing.T) {
					f := newEvaluationFixture(t)
					tc.setup(f)
					req := f.request(t)
					assertion := f.token(t, nil)
					original := f.newService(t).Evaluate(t.Context(), req, assertion)
					require.NotEqual(t, DecisionPermit, original.Kind)
					policy := &evaluationCallerPolicy{}
					switch outcome {
					case "deny":
						policy.err = NewAccessDeniedError("caller denied").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailClientPolicyDenied))
					case "invalid":
						policy.err = NewServerError("invalid decision").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPADecisionInvalid))
					case "failure":
						policy.err = NewServerError("evaluation failed").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPAEvaluationFailed))
					}
					svc := newOPAEvaluationService(t, f, policy)

					decision := svc.Evaluate(t.Context(), req, assertion)

					require.Len(t, policy.inputs, 1)
					assert.Nil(t, policy.inputs[0].GrantContext, "held failures omit the entire delegation")
					assert.Nil(t, decision.Context)
					assert.Zero(t, decision.MaxAge)
					if outcome == "allow" {
						assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, decision.PolicyDecision)
						decision.PolicyDecision = original.PolicyDecision
						assert.Equal(t, original, decision, "allow releases the original non-OPA classification and observations, plus deciding revision audit metadata")
						if original.Kind == DecisionDeny {
							assert.NotEmpty(t, decision.ConsentURL)
						}
						return
					}
					assert.Empty(t, decision.ConsentURL, "caller outcomes hide grant recovery")
					assert.Equal(t, StageClientAuthorization, decision.Diagnostic.Stage())
					if outcome == "deny" {
						assert.Equal(t, DecisionPolicyDeny, decision.Kind)
						assert.Equal(t, DetailClientPolicyDenied, decision.Detail)
						assert.Zero(t, decision.Status)
					} else {
						assert.Equal(t, DecisionRequestFailure, decision.Kind)
						assert.Equal(t, 503, decision.Status)
						want := DetailOPAEvaluationFailed
						if outcome == "invalid" {
							want = DetailOPADecisionInvalid
						}
						assert.Equal(t, want, decision.Diagnostic.Detail())
					}
				})
			}
		})
	}
}

func TestAccessEvaluationOPA_PermitProjectionAndFreshness(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remaining time.Duration
		maxAge    int
	}{
		{name: "no expiry", maxAge: 60},
		{name: "bounded to sixty seconds", remaining: time.Hour, maxAge: 60},
		{name: "whole seconds until expiry", remaining: 15900 * time.Millisecond, maxAge: 15},
		{name: "subsecond expiry", remaining: 900 * time.Millisecond, maxAge: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvaluationFixture(t)
			if tc.remaining != 0 {
				// Resolver uses wall time; the evaluation clock advances to the boundary deterministically.
				expiry := time.Now().Add(time.Hour)
				f.grant.ValidUntil = &expiry
				f.now = expiry.Add(-tc.remaining)
			}
			want := f.newService(t).Evaluate(t.Context(), f.request(t), f.token(t, nil))
			require.Equal(t, DecisionPermit, want.Kind)
			f.canonical.calls = 0
			policy := &evaluationCallerPolicy{}
			svc := newOPAEvaluationService(t, f, policy)

			decision := svc.Evaluate(t.Context(), f.request(t), f.token(t, nil))

			require.Equal(t, DecisionPermit, decision.Kind)
			assert.Equal(t, PolicyDecisionRecord{Engine: "cel"}, want.PolicyDecision)
			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, decision.PolicyDecision)
			want.PolicyDecision = decision.PolicyDecision
			assert.Equal(t, want, decision, "OPA must preserve the CEL permit projection and freshness, with its own audit metadata")
			assert.Equal(t, tc.maxAge, decision.MaxAge)
			require.Len(t, policy.inputs, 1)
			assert.Same(t, policy.inputs[0].GrantContext, decision.Context, "reuse the authorized projection, not a second lookup")
			assert.Equal(t, 1, f.canonical.calls)
		})
	}
}

func TestAccessEvaluationOPA_FreshnessRecheckedAfterPolicy(t *testing.T) {
	for _, remaining := range []time.Duration{-time.Millisecond, 1500 * time.Millisecond} {
		t.Run(remaining.String(), func(t *testing.T) {
			f := newEvaluationFixture(t)
			expiry := time.Now().Add(time.Hour)
			f.grant.ValidUntil = &expiry
			f.now = expiry.Add(-time.Minute)
			policy := &evaluationCallerPolicy{onAuthorize: func() { f.now = expiry.Add(-remaining) }}
			svc := newOPAEvaluationService(t, f, policy)
			decision := svc.Evaluate(t.Context(), f.request(t), f.token(t, nil))
			if remaining < 0 {
				require.Equal(t, DecisionDeny, decision.Kind)
				assert.Equal(t, DetailGrantExpired, decision.Detail)
				assert.NotEmpty(t, decision.ConsentURL)
				assert.Nil(t, decision.Context)
				return
			}
			require.Equal(t, DecisionPermit, decision.Kind)
			assert.Equal(t, 1, decision.MaxAge)
		})
	}
}

func TestAccessEvaluationOPA_RealPolicyReceivesEvaluationOperation(t *testing.T) {
	f := newEvaluationFixture(t)
	revision := &callerRevision{action: ports.PolicyAllow, label: "governance", admission: "revision-1"}
	source := &callerSource{revision: revision}
	svc := newOPAEvaluationService(t, f, &opaCallerPolicy{source: source})

	decision := svc.Evaluate(t.Context(), f.request(t), f.token(t, nil))

	assert.Equal(t, DecisionPermit, decision.Kind)
	require.Len(t, revision.inputs, 1)
	assert.Equal(t, "evaluation", revision.inputs[0]["operation"])
	assert.Equal(t, 1, source.currents)
}

func TestAccessEvaluationOPA_PolicyCancellationIsUnavailable(t *testing.T) {
	f := newEvaluationFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	policy := &evaluationCallerPolicy{
		onAuthorize: cancel,
		err: NewServerErrorWithCause("caller policy evaluation failed", context.Canceled).
			WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPAEvaluationFailed)),
	}
	svc := newOPAEvaluationService(t, f, policy)

	decision := svc.Evaluate(ctx, f.request(t), f.token(t, nil))

	assert.Equal(t, DecisionRequestFailure, decision.Kind)
	assert.Equal(t, 503, decision.Status)
	assert.Equal(t, DetailCallerCanceled, decision.Diagnostic.Detail())
	assert.Nil(t, decision.Context)
	assert.Empty(t, decision.ConsentURL)
	require.Len(t, policy.inputs, 1)
}

func TestOPAExchangeAndEvaluationFaultPrecedence(t *testing.T) {
	for _, state := range []string{"resolved", "agent missing", "grant missing", "grant repository", "canonical identifiers"} {
		for _, fault := range []string{"invalid", "malformed action", "timeout", "canceled allow", "canceled invalid"} {
			for _, operation := range []string{"exchange", "evaluation"} {
				t.Run(state+"/"+fault+"/"+operation, func(t *testing.T) {
					sessions := &MockSessionRepository{}
					encryption := &evaluationEncryptionProbe{}
					f := newExchangeFixture(t, exchangeFixtureConfig{sessionRepo: sessions, refreshRepo: sessions, encryption: encryption})
					canonical := &stubCanonicalIDs{ids: map[id.ServiceID]string{f.serviceID: "provider"}}
					switch state {
					case "agent missing":
						f.svc.agentRepository = &singleAgentRepo{}
					case "grant missing":
						f.grantRepo.grant = nil
					case "grant repository":
						f.grantRepo.err = errors.New("held repository failure")
					case "canonical identifiers":
						canonical.err = errors.New("held canonical failure")
					}
					service, err := f.svc.providerService.FindByProtectedResource(t.Context(), f.req.Resource)
					require.NoError(t, err)
					provider := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: &MockServiceRepository{service: service}}
					f.svc.providerService = newTestProviderService(provider)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					revision := &faultRevision{callerRevision: callerRevision{label: "pinned", admission: "one"}}
					revision.evaluate = func(evalCtx context.Context, _ string, _ ports.PolicyInput) (ports.PolicyAction, error) {
						switch fault {
						case "timeout":
							deadlineCtx, stop := context.WithTimeout(evalCtx, time.Millisecond)
							defer stop()
							<-deadlineCtx.Done()
							return "", deadlineCtx.Err()
						case "canceled allow":
							cancel()
							return ports.PolicyAllow, nil
						case "canceled invalid":
							cancel()
							return "", ports.ErrPolicyDecisionInvalid
						case "malformed action":
							return "approval_required", nil
						default:
							return "", ports.ErrPolicyDecisionInvalid
						}
					}
					source := &callerSource{revision: revision}
					f.svc.WithCallerPolicy(opaOnlyPolicy(t, &opaCallerPolicy{source: source}), canonical)
					wantDetail := DetailOPADecisionInvalid
					switch fault {
					case "timeout":
						wantDetail = DetailOPAEvaluationFailed
					case "canceled allow", "canceled invalid":
						wantDetail = DetailCallerCanceled
					}
					if operation == "exchange" {
						response, err := f.svc.Exchange(ctx, f.req)
						assert.Nil(t, response, "policy faults never issue a token")
						var exchangeErr *TokenExchangeError
						require.ErrorAs(t, err, &exchangeErr)
						assert.Equal(t, "server_error", exchangeErr.Code())
						assert.Equal(t, 500, exchangeErr.HTTPStatus())
						assert.Equal(t, StageClientAuthorization, exchangeErr.Diagnostic().Stage())
						assert.Equal(t, wantDetail, exchangeErr.Diagnostic().Detail())
						assert.Empty(t, exchangeErr.ErrorURI())
						assert.Empty(t, exchangeErr.Scope())
						assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "pinned", PolicyAdmissionID: "one"}, exchangeErr.PolicyDecision())
					} else {
						evaluation, err := NewAccessEvaluationService(f.svc.GrantResolver(), canonical)
						require.NoError(t, err)
						decision := evaluation.Evaluate(ctx, AccessEvaluationRequest{
							SubjectType: AuthZENSubjectTypeJWT, SubjectID: f.req.SubjectToken,
							ActionName: AuthZENActionTokenExchange, ResourceType: AuthZENResourceTypeProtected, ResourceID: f.req.Resource,
						}, f.req.ClientAssertion)
						assert.Equal(t, DecisionRequestFailure, decision.Kind)
						assert.Equal(t, 503, decision.Status)
						assert.Equal(t, StageClientAuthorization, decision.Diagnostic.Stage())
						assert.Equal(t, wantDetail, decision.Diagnostic.Detail())
						assert.Nil(t, decision.Context, "policy faults never issue a permit")
						assert.Zero(t, decision.MaxAge)
						assert.Empty(t, decision.ConsentURL)
					}
					assert.Equal(t, 1, revision.calls)
					assert.Equal(t, 1, source.currents, "no retry or CEL fallback")
					require.Len(t, revision.inputs, 1)
					assert.Equal(t, operation, revision.inputs[0]["operation"])
					inputContext := revision.inputs[0]["context"].(map[string]any)
					assert.Equal(t, state == "resolved", inputContext["grant"] != nil)
					assert.Zero(t, provider.credentialReads)
					assert.Zero(t, sessions.findByPrincipalAndServiceCalls, "no session lookup, refresh or provider access before allow")
					assert.Zero(t, encryption.decrypts)
				})
			}
		}
	}
}

func TestAccessEvaluationOPA_CELCallerDenialRemainsRequestFailure(t *testing.T) {
	f := newEvaluationFixture(t)
	f.celExpr = "false"
	decision := f.newService(t).Evaluate(t.Context(), f.request(t), f.token(t, nil))
	require.Equal(t, DecisionRequestFailure, decision.Kind)
	assert.Equal(t, 403, decision.Status)
	assert.Equal(t, DetailClientPolicyDenied, decision.Diagnostic.Detail())
	assert.Empty(t, decision.ConsentURL)
	assert.Nil(t, decision.Context)
	assert.Zero(t, f.canonical.calls)
}

func TestAccessEvaluationCombinedPolicyMatrix(t *testing.T) {
	for _, category := range []id.SubjectCategory{id.SubjectCategoryHuman, id.SubjectCategoryAgent} {
		for _, cel := range policyStageOutcomes {
			for _, opa := range policyStageOutcomes {
				t.Run(string(category)+"/cel "+cel.name+"/opa "+opa.name, func(t *testing.T) {
					f := newAgentSubjectFixture(t)
					f.celExpr = cel.expression
					rev := opa.revision()
					svc := f.newService(t)
					req := f.request(t)
					if category == id.SubjectCategoryAgent {
						svc = f.evaluationService(t)
						req.SubjectID = f.selfToken(t, nil)
					}
					policy, _ := combinedPolicy(t, svc.resolver.celEvaluator, rev)
					svc.resolver.WithCallerPolicy(policy, f.canonical)

					decision := svc.Evaluate(t.Context(), req, f.token(t, map[string]interface{}{"sub": "gateway-prod"}))

					kind, status, detail := DecisionRequestFailure, 0, DetailClientPolicyDenied
					record, evaluations := PolicyDecisionRecord{Engine: "cel"}, 0
					switch {
					case cel.name == "deny":
						status = 403
					case cel.name == "fault":
						status, detail = 500, DetailCELEvaluationFailed
					default:
						record, evaluations = PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "revision-1"}, 1
						switch opa.name {
						case "deny":
							kind = DecisionPolicyDeny
						case "fault":
							status, detail = 503, DetailOPAEvaluationFailed
						default:
							kind = DecisionPermit
						}
					}
					assert.Equal(t, evaluations, rev.calls)
					assert.Equal(t, record, decision.PolicyDecision)
					assert.Equal(t, kind, decision.Kind)
					assert.Equal(t, status, decision.Status)
					assert.Empty(t, decision.ConsentURL)
					if kind == DecisionPermit {
						require.NotNil(t, decision.Context)
						return
					}
					assert.Nil(t, decision.Context)
					assert.Equal(t, StageClientAuthorization, decision.Diagnostic.Stage())
					assert.Equal(t, detail, decision.Diagnostic.Detail())
					if kind == DecisionPolicyDeny {
						assert.Equal(t, DetailClientPolicyDenied, decision.Detail)
						assert.Equal(t, category, decision.Authorization.SubjectCategory)
					}
				})
			}
		}
	}
}
