package assessment

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func TestAutomaticApproval(t *testing.T) {
	auto := config.AssessmentModeAutoApprove
	tests := map[string]struct {
		mode    config.AssessmentMode
		status  Status
		denial  DenialState
		want    Outcome
		lookups int
	}{
		"each condition is true":            {auto, StatusComplete, DenialAbsent, OutcomeAutomaticApproval, 1},
		"permanent denial":                  {auto, StatusComplete, DenialPermanent, OutcomeDenied, 1},
		"denial of the identical call":      {auto, StatusComplete, DenialOfCall, OutcomeHumanReview, 1},
		"unknown approval state":            {auto, StatusComplete, DenialUnknown, OutcomeHumanReview, 1},
		"guidance":                          {config.AssessmentModeGuidance, StatusComplete, DenialAbsent, OutcomeHumanReview, 0},
		"guidance with a denial":            {config.AssessmentModeGuidance, StatusComplete, DenialPermanent, OutcomeHumanReview, 0},
		"incomplete":                        {auto, StatusIncomplete, DenialAbsent, OutcomeHumanReview, 0},
		"timeout":                           {auto, StatusTimeout, DenialAbsent, OutcomeHumanReview, 0},
		"unavailable":                       {auto, StatusUnavailable, DenialAbsent, OutcomeHumanReview, 0},
		"context too large":                 {auto, StatusContextTooLarge, DenialAbsent, OutcomeHumanReview, 0},
		"definition missing":                {auto, StatusDefinitionMissing, DenialAbsent, OutcomeHumanReview, 0},
		"existing decision or pending call": {auto, statusNotRequired, DenialAbsent, OutcomeHumanReview, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			lookups := 0
			got := automaticApproval(context.Background(), tt.mode, tt.status, func(context.Context) DenialState {
				lookups++
				return tt.denial
			})
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.lookups, lookups)
		})
	}
}
