package tokenexchange

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func (*evaluationCallerPolicy) Engine() string       { return "opa" }
func (*evaluationCallerPolicy) PostResolution() bool { return true }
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

func newOPAEvaluationService(t *testing.T, f *evaluationFixture, policy CallerPolicy) *AccessEvaluationService {
	t.Helper()
	svc := f.newService(t)
	provider := &callerResourceProbe{ThirdpartyOAuth2ProviderRepository: f.serviceRepo}
	encryption := &evaluationEncryptionProbe{}
	sessions := &MockSessionRepository{}
	svc.resolver.providerService = thirdparty.NewThirdpartyOAuth2ProviderService(
		provider, encryption, newNoopBranchKeyManager(), nil, false, slog.New(slog.DiscardHandler),
	).WithUserSessions(sessions)
	svc.resolver.WithCallerPolicy(policy, f.canonical)
	t.Cleanup(func() {
		assert.Zero(t, provider.credentialReads)
		assert.Zero(t, encryption.decrypts)
		assert.Zero(t, sessions.findByPrincipalAndServiceCalls)
	})
	// Neither AccessEvaluationService nor GrantResolver accepts a token-refresh port.
	return svc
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

			assert.Equal(t, tc.kind, decision.Kind)
			assert.Equal(t, tc.status, decision.Status)
			assert.Equal(t, StageClientAuthorization, decision.Diagnostic.Stage())
			assert.Equal(t, tc.detail, decision.Diagnostic.Detail())
			assert.Nil(t, decision.Context)
			assert.Zero(t, decision.MaxAge)
			assert.Empty(t, decision.ConsentURL)
			if tc.kind == DecisionPolicyDeny {
				assert.Equal(t, DetailClientPolicyDenied, decision.Detail)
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
						assert.Equal(t, original, decision, "allow releases the original non-OPA classification and observations")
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
			assert.Equal(t, want, decision, "OPA must preserve the CEL permit projection and freshness")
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
