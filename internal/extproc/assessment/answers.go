package assessment

import (
	"encoding/json"
	"math"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const (
	maxModelNameLength    = 100
	probabilityTolerance  = 0.01
	roundingTolerance     = 1e-9
	answerTypeRefusal     = "refusal"
	answerTypePredicate   = string(config.AssessmentQuestionPredicate)
	answerTypeScore       = string(config.AssessmentQuestionScore)
	maximumProbabilitySum = 1 + probabilityTolerance + roundingTolerance
	minimumProbabilitySum = 1 - probabilityTolerance - roundingTolerance
)

// parseAnswers validates a response body against the question set.
func parseAnswers(body []byte, questions []config.AssessmentQuestion) Assessment {
	result := newAssessment(StatusIncomplete, questions)
	response, err := decodeObject(body)
	if err != nil || !utf8.Valid(body) {
		return result
	}
	model, modelValid := decodeString(response["model"])
	modelValid = modelValid && validModelName(model)
	if modelValid {
		result.Model = model
	}
	entries, ok := decodeList(response["answers"])
	if !ok {
		return result
	}

	byName := make(map[string]config.AssessmentQuestion, len(questions))
	for _, question := range questions {
		byName[question.Name] = question
	}
	complete := modelValid
	seen := make(map[string]struct{}, len(questions))
	for _, raw := range entries {
		entry, err := decodeObject(raw)
		if err != nil {
			complete = false
			continue
		}
		name, _ := decodeString(entry["name"])
		question, known := byName[name]
		if !known {
			complete = false
			continue
		}
		answer := parseAnswer(entry, question)
		if _, duplicate := seen[name]; duplicate {
			answer = Answer{Type: question.Type, Status: AnswerInvalid}
		}
		seen[name] = struct{}{}
		result.Answers[name] = answer
	}
	for _, answer := range result.Answers {
		complete = complete && answer.Status == AnswerAnswered
	}
	if complete {
		result.Status = StatusComplete
	}
	return result
}

func validModelName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > maxModelNameLength {
		return false
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return false
		}
	}
	return true
}

func parseAnswer(entry map[string]json.RawMessage, question config.AssessmentQuestion) Answer {
	invalid := Answer{Type: question.Type, Status: AnswerInvalid}
	answerType, _ := decodeString(entry["type"])
	switch {
	case answerType == answerTypeRefusal:
		return Answer{Type: question.Type, Status: AnswerRefused}
	case answerType != string(question.Type):
		return invalid
	case answerType == answerTypePredicate:
		probability, ok := decodeProbability(entry["probability"])
		if !ok {
			return invalid
		}
		return Answer{Type: question.Type, Status: AnswerAnswered, Probability: probability}
	case answerType == answerTypeScore:
		probabilities, ok := parseLevels(entry["probabilities"], question.Levels)
		if !ok {
			return invalid
		}
		answer := Answer{Type: question.Type, Status: AnswerAnswered, Probabilities: probabilities}
		if raw := entry["score"]; present(raw) {
			score, ok := decodeNumber(raw)
			if !ok {
				return invalid
			}
			answer.Score = &score
		}
		if raw := entry["confidence"]; present(raw) {
			confidence, ok := decodeProbability(raw)
			if !ok {
				return invalid
			}
			answer.Confidence = &confidence
		}
		return answer
	default:
		return invalid
	}
}

// parseLevels returns the probabilities at the position of their level value.
func parseLevels(raw json.RawMessage, levels []config.AssessmentLevel) ([]float64, bool) {
	entries, ok := decodeList(raw)
	if !ok || len(entries) != len(levels) {
		return nil, false
	}
	probabilities := make([]float64, len(levels))
	seen := make([]bool, len(levels))
	total := 0.0
	for _, rawEntry := range entries {
		entry, err := decodeObject(rawEntry)
		if err != nil {
			return nil, false
		}
		index, err := strconv.Atoi(string(entry["value"]))
		if err != nil || index < 0 || index >= len(levels) || seen[index] {
			return nil, false
		}
		seen[index] = true
		if label, isString := decodeString(entry["label"]); !isString || label != levels[index].Label {
			return nil, false
		}
		probability, ok := decodeProbability(entry["probability"])
		if !ok {
			return nil, false
		}
		probabilities[index] = probability
		total += probability
	}
	return probabilities, total >= minimumProbabilitySum && total <= maximumProbabilitySum
}

func decodeProbability(raw json.RawMessage) (float64, bool) {
	value, ok := decodeNumber(raw)
	return math.Abs(value), ok && value >= 0 && value <= 1
}
