package assessment

import (
	"cmp"
	"log/slog"
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// Status is the cause of an assessment result. A policy uses answers only with StatusComplete.
type Status string

const (
	// StatusComplete means that each question has a valid answer.
	StatusComplete Status = "complete"
	// StatusIncomplete means that the response is not valid, or that an answer is refused, missing, or invalid.
	StatusIncomplete Status = "incomplete"
	// StatusTimeout means that the decision endpoint did not answer before the request timeout.
	StatusTimeout Status = "timeout"
	// StatusUnavailable means that no usable response arrived, or that ExtProc sent no request.
	StatusUnavailable Status = "unavailable"
	// StatusContextTooLarge means that the tool definition or the context is larger than its limit.
	StatusContextTooLarge Status = "context_too_large"
	// StatusDefinitionMissing means that ExtProc knows no definition of the tool for this authorization.
	StatusDefinitionMissing Status = "definition_missing"

	// statusNotRequired means that a decision or a pending approval applies to the call.
	statusNotRequired Status = "not_required"
	// statusNotApplicable means that the request is not a standalone MCP tool call.
	statusNotApplicable Status = "not_applicable"
	// statusDisabled means that the evaluation gets no assessment in this mode.
	statusDisabled Status = "disabled"
)

// AnswerStatus is the state of the answer to one question.
type AnswerStatus string

const (
	AnswerAnswered AnswerStatus = "answered"
	AnswerRefused  AnswerStatus = "refused"
	AnswerMissing  AnswerStatus = "missing"
	AnswerInvalid  AnswerStatus = "invalid"
)

// Answer is the validated answer to one question. Only an answered question has values.
type Answer struct {
	Type          config.AssessmentQuestionType
	Status        AnswerStatus
	Probability   float64
	Probabilities []float64
	Score         *float64
	Confidence    *float64
}

// Assessment is the object that the policy reads. It holds no part of the context or the response body.
type Assessment struct {
	Status  Status
	Model   string
	Answers map[string]Answer
}

func newAssessment(status Status, questions []config.AssessmentQuestion) Assessment {
	answers := make(map[string]Answer, len(questions))
	for _, question := range questions {
		answers[question.Name] = Answer{Type: question.Type, Status: AnswerMissing}
	}
	return Assessment{Status: status, Answers: answers}
}

// Object returns the policy value of the assessment.
func (a Assessment) Object() map[string]any {
	answers := make(map[string]any, len(a.Answers))
	for name, answer := range a.Answers {
		answers[name] = answer.object()
	}
	object := map[string]any{"status": string(a.Status), "answers": answers}
	if a.Model != "" {
		object["model"] = a.Model
	}
	return object
}

func (a Answer) object() map[string]any {
	object := map[string]any{"type": string(a.Type), "status": string(a.Status)}
	if a.Status != AnswerAnswered {
		return object
	}
	if a.Type == config.AssessmentQuestionPredicate {
		object["probability"] = a.Probability
		return object
	}
	probabilities := make([]any, len(a.Probabilities))
	for index, probability := range a.Probabilities {
		probabilities[index] = probability
	}
	object["probabilities"] = probabilities
	if a.Score != nil {
		object["score"] = *a.Score
	}
	if a.Confidence != nil {
		object["confidence"] = *a.Confidence
	}
	return object
}

// LogValue returns one attribute for each question: its probability, its level probabilities, or
// the state of its answer. The names come from the configuration.
func (a Assessment) LogValue() slog.Value {
	attributes := make([]slog.Attr, 0, len(a.Answers))
	for name, answer := range a.Answers {
		switch {
		case answer.Status != AnswerAnswered:
			attributes = append(attributes, slog.String(name, string(answer.Status)))
		case answer.Type == config.AssessmentQuestionPredicate:
			attributes = append(attributes, slog.Float64(name, answer.Probability))
		default:
			attributes = append(attributes, slog.Any(name, answer.Probabilities))
		}
	}
	slices.SortFunc(attributes, func(a, b slog.Attr) int { return cmp.Compare(a.Key, b.Key) })
	return slog.GroupValue(attributes...)
}
