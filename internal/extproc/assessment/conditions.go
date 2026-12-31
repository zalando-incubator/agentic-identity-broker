package assessment

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// DenialState is what the approval state shows about a denial that applies to the call.
type DenialState int

const (
	// DenialUnknown means that the approval state is stale and could not be read again.
	DenialUnknown DenialState = iota
	// DenialAbsent means that fresh approval state has no denial for the call.
	DenialAbsent
	// DenialOfCall means that a person denied the identical call before, but not permanently.
	DenialOfCall
	// DenialPermanent means that a person permanently denied the tool.
	DenialPermanent
)

// automaticApproval applies the conditions for a call without a person to an allow result of an
// evaluation that called the function. A policy cannot change them. The denial lookup runs only
// if each other condition is true.
func automaticApproval(ctx context.Context, mode config.AssessmentMode, status Status, denial func(context.Context) DenialState) Outcome {
	if mode != config.AssessmentModeAutoApprove || status != StatusComplete {
		return OutcomeHumanReview
	}
	switch denial(ctx) {
	case DenialAbsent:
		return OutcomeAutomaticApproval
	case DenialPermanent:
		return OutcomeDenied
	case DenialUnknown, DenialOfCall:
	}
	return OutcomeHumanReview
}
