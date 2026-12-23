package assessment

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// Action is the action of a policy result that the rules know. Each other action denies the call.
type Action string

const (
	ActionAllow            Action = "allow"
	ActionApprovalRequired Action = "approval_required"
	ActionDeny             Action = "deny"
)

// PolicyResult is the result of one policy evaluation.
type PolicyResult struct {
	Action      Action
	Reasons     []string
	Description string
	RiskLevel   string
	// Called reports that the evaluation called the function.
	Called bool
}

// Ruling is the outcome of a call that the system rules select.
type Ruling struct {
	Outcome Outcome
	// PermitExpired means that the call gets HTTP 503. The outcome is then OutcomeDenied.
	PermitExpired bool
	Reasons       []string
	// Description and RiskLevel are for the approver of a call with OutcomeHumanReview.
	Description string
	RiskLevel   string
}

// Steps are the actions that the rules start, in this sequence, if they need them.
type Steps struct {
	// PermitExpired reports whether the delegation permit of the request expired.
	PermitExpired func() bool
	// Evaluate evaluates the policy with the assessment. A failed evaluation denies.
	Evaluate func(context.Context) PolicyResult
	// PermanentDenial looks for a permanent denial of the tool before an automatic approval.
	PermanentDenial func(context.Context) DenialState
}

// Rule selects the outcome of a call after its assessment. used is the result of the evaluation
// with the status disabled, which the shadow mode applies; it is nil in the other modes.
func Rule(ctx context.Context, mode config.AssessmentMode, status Status, used *PolicyResult, steps Steps) Ruling {
	expired := Ruling{Outcome: OutcomeDenied, PermitExpired: true}
	if steps.PermitExpired() {
		return expired
	}
	result := steps.Evaluate(ctx)
	shadow := mode == config.AssessmentModeShadow
	if shadow {
		if used == nil {
			return Ruling{Outcome: OutcomeDenied}
		}
		result = *used
	}

	ruling := Ruling{Outcome: OutcomeDenied, Reasons: result.Reasons, Description: result.Description, RiskLevel: result.RiskLevel}
	switch result.Action {
	case ActionAllow:
		ruling.Outcome = OutcomeAllowed
		if !shadow && result.Called {
			ruling.Outcome = automaticApproval(ctx, mode, status, steps.PermanentDenial)
			if ruling.Outcome == OutcomeDenied {
				ruling.Reasons = []string{"tool permanently denied"}
			}
		}
	case ActionApprovalRequired:
		ruling.Outcome = OutcomeHumanReview
	case ActionDeny:
	}
	if ruling.Outcome != OutcomeDenied && steps.PermitExpired() {
		return expired
	}
	return ruling
}
