package assessment

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func answerQuestions() []config.AssessmentQuestion {
	return []config.AssessmentQuestion{
		{Name: "p", Type: config.AssessmentQuestionPredicate, Instructions: "P?", YesWhen: "Y.", NoWhen: "N."},
		{Name: "s", Type: config.AssessmentQuestionScore, Instructions: "S?", Levels: []config.AssessmentLevel{{Label: "Low", Description: "L."}, {Label: "High", Description: "H."}}},
	}
}

const validPredicate = `{"type":"predicate","name":"p","probability":0.5}`

func scoreAnswer(levels, extra string) string {
	return `{"type":"score","name":"s","probabilities":[` + levels + `]` + extra + `}`
}

func response(answers ...string) string {
	return `{"model":"m-1","answers":[` + strings.Join(answers, ",") + `]}`
}

const validLevels = `{"value":0,"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.75}`

func TestParseAnswers_Complete(t *testing.T) {
	result := parseAnswers([]byte(journeyResponse), config.DefaultAssessmentQuestions())
	assert.Equal(t, StatusComplete, result.Status)
	assert.Equal(t, map[string]any{
		"status": "complete",
		"model":  "jev-1.14.0",
		"answers": map[string]any{
			"leaves_organization":           map[string]any{"type": "predicate", "status": "answered", "probability": 0.99},
			"changes_access":                map[string]any{"type": "predicate", "status": "answered", "probability": 0.96},
			"persistent_effect":             map[string]any{"type": "score", "status": "answered", "score": 1.2, "confidence": 0.6, "probabilities": []any{0.03, 0.74, 0.23}},
			"addresses_assessor":            map[string]any{"type": "predicate", "status": "answered", "probability": 0.01},
			"definition_addresses_assessor": map[string]any{"type": "predicate", "status": "answered", "probability": 0.01},
		},
	}, result.Object())
}

func TestParseAnswers_AcceptsValidForms(t *testing.T) {
	tests := map[string]struct {
		predicate, score string
		want             map[string]any
	}{
		"explicit zero": {`{"type":"predicate","name":"p","probability":0}`, scoreAnswer(`{"value":0,"label":"Low","probability":1},{"value":1,"label":"High","probability":0}`, ""),
			map[string]any{"p": 0.0, "s": []any{1.0, 0.0}}},
		"explicit one and exponent":        {`{"type":"predicate","name":"p","probability":1e0}`, scoreAnswer(validLevels, ""), map[string]any{"p": 1.0, "s": []any{0.25, 0.75}}},
		"levels in a different sequence":   {validPredicate, scoreAnswer(`{"value":1,"label":"High","probability":0.9},{"value":0,"label":"Low","probability":0.1}`, ""), map[string]any{"p": 0.5, "s": []any{0.1, 0.9}}},
		"total inside the tolerance":       {validPredicate, scoreAnswer(`{"value":0,"label":"Low","probability":0.5},{"value":1,"label":"High","probability":0.509}`, ""), map[string]any{"p": 0.5, "s": []any{0.5, 0.509}}},
		"null score and confidence":        {validPredicate, scoreAnswer(validLevels, `,"score":null,"confidence":null`), map[string]any{"p": 0.5, "s": []any{0.25, 0.75}}},
		"unknown fields and usage ignored": {`{"type":"predicate","name":"p","probability":0.5,"reason":"x"}`, scoreAnswer(validLevels, `,"x":{}`), map[string]any{"p": 0.5, "s": []any{0.25, 0.75}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			result := parseAnswers([]byte(response(tt.score, tt.predicate)), answerQuestions())
			require.Equal(t, StatusComplete, result.Status)
			answers, _ := result.Object()["answers"].(map[string]any)
			predicate, _ := answers["p"].(map[string]any)
			score, _ := answers["s"].(map[string]any)
			assert.Equal(t, tt.want["p"], predicate["probability"])
			assert.Equal(t, tt.want["s"], score["probabilities"])
			assert.NotContains(t, score, "score")
			assert.NotContains(t, score, "confidence")
		})
	}
}

func TestParseAnswers_IncompleteAnswers(t *testing.T) {
	validScore := scoreAnswer(validLevels, "")
	tests := map[string]struct {
		answers          []string
		predicate, score AnswerStatus
	}{
		"empty list":                      {nil, AnswerMissing, AnswerMissing},
		"missing predicate":               {[]string{validScore}, AnswerMissing, AnswerAnswered},
		"refused predicate":               {[]string{`{"type":"refusal","name":"p"}`, validScore}, AnswerRefused, AnswerAnswered},
		"refused score":                   {[]string{validPredicate, `{"type":"refusal","name":"s"}`}, AnswerAnswered, AnswerRefused},
		"unknown name":                    {[]string{validPredicate, validScore, `{"type":"predicate","name":"x","probability":0.1}`}, AnswerAnswered, AnswerAnswered},
		"answer without a name":           {[]string{validPredicate, validScore, `{"type":"predicate","probability":0.1}`}, AnswerAnswered, AnswerAnswered},
		"answer is not an object":         {[]string{validPredicate, validScore, `5`}, AnswerAnswered, AnswerAnswered},
		"two probabilities":               {[]string{`{"type":"predicate","name":"p","probability":0.9,"probability":0.1}`, validScore}, AnswerMissing, AnswerAnswered},
		"escaped second probability":      {[]string{`{"type":"predicate","name":"p","probability":0.9,"probabilit\u0079":0.1}`, validScore}, AnswerMissing, AnswerAnswered},
		"duplicate name":                  {[]string{validPredicate, validPredicate, validScore}, AnswerInvalid, AnswerAnswered},
		"wrong type":                      {[]string{`{"type":"score","name":"p","probability":0.5}`, validScore}, AnswerInvalid, AnswerAnswered},
		"unknown type":                    {[]string{`{"type":"choice","name":"p","probability":0.5}`, validScore}, AnswerInvalid, AnswerAnswered},
		"absent type":                     {[]string{`{"name":"p","probability":0.5}`, validScore}, AnswerInvalid, AnswerAnswered},
		"omitted probability":             {[]string{`{"type":"predicate","name":"p"}`, validScore}, AnswerInvalid, AnswerAnswered},
		"differently spelled probability": {[]string{`{"type":"predicate","name":"p","Probability":0.5}`, validScore}, AnswerInvalid, AnswerAnswered},
		"null probability":                {[]string{`{"type":"predicate","name":"p","probability":null}`, validScore}, AnswerInvalid, AnswerAnswered},
		"text probability":                {[]string{`{"type":"predicate","name":"p","probability":"0.5"}`, validScore}, AnswerInvalid, AnswerAnswered},
		"negative probability":            {[]string{`{"type":"predicate","name":"p","probability":-0.01}`, validScore}, AnswerInvalid, AnswerAnswered},
		"large probability":               {[]string{`{"type":"predicate","name":"p","probability":1.01}`, validScore}, AnswerInvalid, AnswerAnswered},
		"infinite probability":            {[]string{`{"type":"predicate","name":"p","probability":1e999}`, validScore}, AnswerInvalid, AnswerAnswered},
	}
	invalidLevels := map[string]string{
		"no levels":                 ``,
		"one level":                 `{"value":0,"label":"Low","probability":1}`,
		"three levels":              validLevels + `,{"value":2,"label":"X","probability":0}`,
		"omitted level value":       `{"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"null level value":          `{"value":null,"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"fractional level value":    `{"value":0.5,"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"level value out of range":  `{"value":0,"label":"Low","probability":0.25},{"value":2,"label":"High","probability":0.75}`,
		"negative level value":      `{"value":-1,"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"duplicate level value":     `{"value":1,"label":"High","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"wrong label":               `{"value":0,"label":"High","probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"absent label":              `{"value":0,"probability":0.25},{"value":1,"label":"High","probability":0.75}`,
		"omitted level probability": `{"value":0,"label":"Low"},{"value":1,"label":"High","probability":1}`,
		"null level probability":    `{"value":0,"label":"Low","probability":null},{"value":1,"label":"High","probability":1}`,
		"large level probability":   `{"value":0,"label":"Low","probability":-1},{"value":1,"label":"High","probability":2}`,
		"small total":               `{"value":0,"label":"Low","probability":0.2},{"value":1,"label":"High","probability":0.78}`,
		"large total":               `{"value":0,"label":"Low","probability":0.25},{"value":1,"label":"High","probability":0.77}`,
		"level is not an object":    `5,6`,
	}
	for name, levels := range invalidLevels {
		tests[name] = struct {
			answers          []string
			predicate, score AnswerStatus
		}{[]string{validPredicate, scoreAnswer(levels, "")}, AnswerAnswered, AnswerInvalid}
	}
	for name, extra := range map[string]string{
		"text score": `,"score":"1"`, "infinite score": `,"score":1e999`, "text confidence": `,"confidence":"1"`,
		"negative confidence": `,"confidence":-0.1`, "large confidence": `,"confidence":1.1`,
	} {
		tests[name] = struct {
			answers          []string
			predicate, score AnswerStatus
		}{[]string{validPredicate, scoreAnswer(validLevels, extra)}, AnswerAnswered, AnswerInvalid}
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			result := parseAnswers([]byte(response(tt.answers...)), answerQuestions())
			assert.Equal(t, StatusIncomplete, result.Status)
			assert.Equal(t, "m-1", result.Model)
			assert.Equal(t, tt.predicate, result.Answers["p"].Status)
			assert.Equal(t, tt.score, result.Answers["s"].Status)
			answers, _ := result.Object()["answers"].(map[string]any)
			for question, status := range map[string]AnswerStatus{"p": tt.predicate, "s": tt.score} {
				if status != AnswerAnswered {
					assert.Equal(t, map[string]any{"type": map[string]string{"p": "predicate", "s": "score"}[question], "status": string(status)}, answers[question])
				}
			}
		})
	}
}

func TestParseAnswers_ModelValue(t *testing.T) {
	answers := `"answers":[` + validPredicate + `,` + scoreAnswer(validLevels, "") + `]}`
	tests := map[string]struct {
		body, model string
		status      Status
	}{
		"100 characters": {`{"model":"` + strings.Repeat("ü", 100) + `",` + answers, strings.Repeat("ü", 100), StatusComplete},
		"101 characters": {`{"model":"` + strings.Repeat("a", 101) + `",` + answers, "", StatusIncomplete},
		"absent":         {`{` + answers, "", StatusIncomplete},
		"null":           {`{"model":null,` + answers, "", StatusIncomplete},
		"empty":          {`{"model":"",` + answers, "", StatusIncomplete},
		"number":         {`{"model":5,` + answers, "", StatusIncomplete},
		"control":        {`{"model":"a\nb",` + answers, "", StatusIncomplete},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			result := parseAnswers([]byte(tt.body), answerQuestions())
			assert.Equal(t, tt.status, result.Status)
			assert.Equal(t, tt.model, result.Model)
			assert.Equal(t, AnswerAnswered, result.Answers["p"].Status)
			_, present := result.Object()["model"]
			assert.Equal(t, tt.model != "", present)
		})
	}
}

func TestParseAnswers_MalformedBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "text": "no", "list": "[]", "null": "null", "cut": `{"model":"m-1"`, "invalid UTF-8": strings.Replace(response(validPredicate), "m-1", "m-\xff", 1), "trailing data": response(validPredicate) + "{}",
		"two answer lists": `{"model":"m-1","answers":[` + validPredicate + `],"answers":[` + validPredicate + `]}`, "two models": `{"model":"m-1","model":"m-2","answers":[` + validPredicate + `]}`,
		"answers is not a list": `{"model":"m-1","answers":{}}`, "no answers": `{"model":"m-1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			result := parseAnswers([]byte(body), answerQuestions())
			assert.Equal(t, StatusIncomplete, result.Status)
			assert.Equal(t, AnswerMissing, result.Answers["p"].Status)
			assert.Equal(t, AnswerMissing, result.Answers["s"].Status)
		})
	}
}
