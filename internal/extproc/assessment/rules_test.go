package assessment

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func TestRule(t *testing.T) {
	const (
		auto     = config.AssessmentModeAutoApprove
		guidance = config.AssessmentModeGuidance
		shadow   = config.AssessmentModeShadow
	)
	allow := PolicyResult{Action: ActionAllow, Description: "Share inside", RiskLevel: "low", Called: true}
	review := PolicyResult{Action: ActionApprovalRequired, Description: "Share outside", RiskLevel: "critical", Called: true}
	deny := PolicyResult{Action: ActionDeny, Reasons: []string{"not permitted"}, Called: true}
	plainAllow := PolicyResult{Action: ActionAllow}
	never := []bool{false, false}

	tests := map[string]struct {
		mode    config.AssessmentMode
		result  PolicyResult
		used    *PolicyResult
		denial  DenialState
		expired []bool
		want    Ruling
		steps   []string
	}{
		"deny": {guidance, deny, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeDenied, Reasons: []string{"not permitted"}}, []string{"permit", "evaluate"}},
		"approval required": {auto, review, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeHumanReview, Description: "Share outside", RiskLevel: "critical"}, []string{"permit", "evaluate", "permit"}},
		"allow with each condition": {auto, allow, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeAutomaticApproval, Description: "Share inside", RiskLevel: "low"}, []string{"permit", "evaluate", "denial", "permit"}},
		"allow with a permanent denial": {auto, allow, nil, DenialPresent, never,
			Ruling{Outcome: OutcomeDenied, Reasons: []string{"tool permanently denied"}, Description: "Share inside", RiskLevel: "low"}, []string{"permit", "evaluate", "denial"}},
		"allow with a false condition": {guidance, allow, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeHumanReview, Description: "Share inside", RiskLevel: "low"}, []string{"permit", "evaluate", "permit"}},
		"allow with a false condition and no approval context": {guidance, PolicyResult{Action: ActionAllow, Called: true}, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeHumanReview}, []string{"permit", "evaluate", "permit"}},
		"allow without the function in guidance": {guidance, plainAllow, nil, DenialPresent, never,
			Ruling{Outcome: OutcomeAllowed}, []string{"permit", "evaluate", "permit"}},
		"allow without the function in auto approve": {auto, plainAllow, nil, DenialPresent, never,
			Ruling{Outcome: OutcomeAllowed}, []string{"permit", "evaluate", "permit"}},
		"unknown action": {auto, PolicyResult{Action: "ciba_required", Called: true}, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeDenied}, []string{"permit", "evaluate"}},
		"failed evaluation": {auto, PolicyResult{Action: ActionDeny, Reasons: []string{"policy evaluation error"}}, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeDenied, Reasons: []string{"policy evaluation error"}}, []string{"permit", "evaluate"}},
		"permit expired before the evaluation": {auto, allow, nil, DenialAbsent, []bool{true},
			Ruling{Outcome: OutcomeDenied, PermitExpired: true}, []string{"permit"}},
		"permit expired before the forward": {auto, allow, nil, DenialAbsent, []bool{false, true},
			Ruling{Outcome: OutcomeDenied, PermitExpired: true}, []string{"permit", "evaluate", "denial", "permit"}},
		"permit expired before the gate": {guidance, review, nil, DenialAbsent, []bool{false, true},
			Ruling{Outcome: OutcomeDenied, PermitExpired: true}, []string{"permit", "evaluate", "permit"}},
		"shadow applies the used approval result": {shadow, allow, &review, DenialAbsent, never,
			Ruling{Outcome: OutcomeHumanReview, Description: "Share outside", RiskLevel: "critical"}, []string{"permit", "evaluate", "permit"}},
		"shadow applies the used allow result": {shadow, deny, &allow, DenialPresent, never,
			Ruling{Outcome: OutcomeAllowed, Description: "Share inside", RiskLevel: "low"}, []string{"permit", "evaluate", "permit"}},
		"shadow applies the used denial": {shadow, allow, &deny, DenialAbsent, never,
			Ruling{Outcome: OutcomeDenied, Reasons: []string{"not permitted"}}, []string{"permit", "evaluate"}},
		"shadow ignores a failed evaluation": {shadow, PolicyResult{Action: ActionDeny, Reasons: []string{"evaluation timeout"}}, &review, DenialAbsent, never,
			Ruling{Outcome: OutcomeHumanReview, Description: "Share outside", RiskLevel: "critical"}, []string{"permit", "evaluate", "permit"}},
		"shadow without a used result": {shadow, allow, nil, DenialAbsent, never,
			Ruling{Outcome: OutcomeDenied}, []string{"permit", "evaluate"}},
		"permit expired before the shadow evaluation": {shadow, allow, &review, DenialAbsent, []bool{true},
			Ruling{Outcome: OutcomeDenied, PermitExpired: true}, []string{"permit"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var steps []string
			checks := 0
			got := Rule(context.Background(), tt.mode, StatusComplete, tt.used, Steps{
				PermitExpired: func() bool {
					steps = append(steps, "permit")
					checks++
					return tt.expired[checks-1]
				},
				Evaluate: func(context.Context) PolicyResult {
					steps = append(steps, "evaluate")
					return tt.result
				},
				PermanentDenial: func(context.Context) DenialState {
					steps = append(steps, "denial")
					return tt.denial
				},
			})
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.steps, steps)
		})
	}
}
