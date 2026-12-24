package assessment

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func newAssessorFor(t *testing.T, endpoint string, change func(*config.AssessmentConfig)) *Assessor {
	t.Helper()
	cfg := testConfig(endpoint + "/v1/decisions")
	if change != nil {
		change(&cfg.Authorization.Assessment)
	}
	assessor, err := NewAssessor(context.Background(), cfg, discardLogger())
	require.NoError(t, err)
	return assessor
}

func TestAssess_SendsOneRequestWithTheContext(t *testing.T) {
	double := newDecisionDouble(t, answerJourney)
	assessor := newAssessorFor(t, double.URL, nil)
	partition := testPartition("alice@example.com")
	assessor.store.apply(partition, testServer, parseTools(t, shareFileTool))

	attempt := assessor.Assess(context.Background(), Call{partition, testServer, "drive.share_file", shareArguments()})
	defer attempt.Finish(OutcomeDenied)
	assert.Equal(t, parseAnswers([]byte(journeyResponse), config.DefaultAssessmentQuestions()), attempt.Assessment())
	requests := double.recorded()
	require.Len(t, requests, 1)
	encoded, err := canonicalJSON(journeyContext)
	require.NoError(t, err)
	assert.Contains(t, string(requests[0].body), string(encoded))
}

func TestAssess_WithoutARequest(t *testing.T) {
	double := newDecisionDouble(t, answerJourney)
	assessor := newAssessorFor(t, double.URL, func(c *config.AssessmentConfig) { c.MaxContextBytes = 1024 })
	partition := testPartition("alice@example.com")
	assessor.store.apply(partition, testServer, parseTools(t, shareFileTool, tool("large", strings.Repeat("a", maxDefinitionBytes))))
	tests := map[string]struct {
		call Call
		want Status
	}{
		"unknown tool":                {Call{partition, testServer, "unknown", nil}, StatusDefinitionMissing},
		"tool of a different server":  {Call{partition, "wiki", "drive.share_file", nil}, StatusDefinitionMissing},
		"definition of a second user": {Call{testPartition("bob@example.com"), testServer, "drive.share_file", nil}, StatusDefinitionMissing},
		"no partition":                {Call{"", testServer, "drive.share_file", nil}, StatusDefinitionMissing},
		"large definition":            {Call{partition, testServer, "large", nil}, StatusContextTooLarge},
		"large context":               {Call{partition, testServer, "drive.share_file", shareArguments()}, StatusContextTooLarge},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			attempt := assessor.Assess(context.Background(), tt.call)
			defer attempt.Finish(OutcomeHumanReview)
			assert.Equal(t, tt.want, attempt.Assessment().Status)
			assert.Len(t, attempt.Assessment().Answers, 5)
		})
	}
	assert.Empty(t, double.recorded())
}

func TestAttempt_ReadBudget(t *testing.T) {
	attempt := &Attempt{assessor: &Assessor{settings: config.AssessmentConfig{RequestTimeout: 2 * time.Second}, evaluation: time.Second}, started: time.Now()}
	assert.Equal(t, time.Second, attempt.ReadBudget(time.Second))
	assert.InDelta(t, 3*time.Second, attempt.ReadBudget(time.Minute), float64(200*time.Millisecond))
	attempt.started = time.Now().Add(-2500 * time.Millisecond)
	assert.InDelta(t, 500*time.Millisecond, attempt.ReadBudget(time.Second), float64(200*time.Millisecond))
	attempt.started = time.Now().Add(-4 * time.Second)
	assert.Zero(t, attempt.ReadBudget(time.Second))
}

func TestAssessment_LogValue(t *testing.T) {
	var output bytes.Buffer
	result := parseAnswers([]byte(response(validPredicate, scoreAnswer(validLevels, ""))), answerQuestions())
	result.Answers["r"] = Answer{Type: config.AssessmentQuestionPredicate, Status: AnswerRefused}
	slog.New(slog.NewJSONHandler(&output, nil)).Info("m", "assessment_answers", result)
	var record map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &record))
	assert.Equal(t, map[string]any{"p": 0.5, "s": []any{0.25, 0.75}, "r": "refused"}, record["assessment_answers"])
}
