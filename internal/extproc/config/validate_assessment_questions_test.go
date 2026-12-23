package config_test

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

type questionDocument struct {
	Name         string `yaml:"name"`
	Type         string `yaml:"type"`
	Instructions string `yaml:"instructions"`
	YesWhen      string `yaml:"yes_when"`
	NoWhen       string `yaml:"no_when"`
	Levels       []struct {
		Label       string `yaml:"label"`
		Description string `yaml:"description"`
	} `yaml:"levels"`
}

func toQuestions(documents []questionDocument) []config.AssessmentQuestion {
	questions := make([]config.AssessmentQuestion, 0, len(documents))
	for _, document := range documents {
		question := config.AssessmentQuestion{Name: document.Name, Type: config.AssessmentQuestionType(document.Type), Instructions: document.Instructions, YesWhen: document.YesWhen, NoWhen: document.NoWhen}
		for _, level := range document.Levels {
			question.Levels = append(question.Levels, config.AssessmentLevel{Label: level.Label, Description: level.Description})
		}
		questions = append(questions, question)
	}
	return questions
}

func TestDefaultAssessmentQuestions_EqualPublishedTexts(t *testing.T) {
	spec, err := os.ReadFile(extprocRepoPath(t, "specs/20261123-194542-decision-model-tool-approvals/spec.md"))
	require.NoError(t, err)
	block := regexp.MustCompile("(?s)\\*\\*Step 2 — The default question set.*?```yaml\n(.*?)```").FindSubmatch(spec)
	require.NotNil(t, block, "spec.md, Journey 1, step 2")
	var fromSpec struct {
		Questions []questionDocument `yaml:"questions"`
	}
	require.NoError(t, yaml.Unmarshal(block[1], &fromSpec))
	assert.Equal(t, toQuestions(fromSpec.Questions), config.DefaultAssessmentQuestions())

	example, err := os.ReadFile(extprocRepoPath(t, "examples/config/extproc-tool-assessment.yaml"))
	require.NoError(t, err)
	var fromExample struct {
		Authorization struct {
			Assessment struct {
				Questions []questionDocument `yaml:"questions"`
			} `yaml:"assessment"`
		} `yaml:"authorization"`
	}
	require.NoError(t, yaml.Unmarshal(example, &fromExample))
	assert.Equal(t, toQuestions(fromExample.Authorization.Assessment.Questions), config.DefaultAssessmentQuestions())

	require.NoError(t, config.Validate(validAssessmentConfig(t)))
}

func TestLoadAssessment_ConfiguredQuestionsReplaceTheDefaultSet(t *testing.T) {
	writeAssessmentYAML(t, assessmentValuesYAML+`
    questions:
      - name: reads_only
        type: predicate
        instructions: Does the call only read data?
        yes_when: It reads.
        no_when: It writes.
`, "%FILE_CREDENTIAL%", writeCredential(t, "file"))
	loaded, err := config.LoadWithCommand(newTestCommand())
	require.NoError(t, err)
	assert.Equal(t, []config.AssessmentQuestion{{Name: "reads_only", Type: config.AssessmentQuestionPredicate, Instructions: "Does the call only read data?", YesWhen: "It reads.", NoWhen: "It writes."}}, loaded.Authorization.Assessment.Questions)
}

func TestLoadAssessment_RejectsAnEmptyQuestionList(t *testing.T) {
	writeAssessmentYAML(t, assessmentValuesYAML+"    questions: []\n", "%FILE_CREDENTIAL%", writeCredential(t, "file"))
	_, err := config.LoadWithCommand(newTestCommand())
	assert.ErrorContains(t, err, "authorization.assessment.questions must have 1 to 16 entries, got 0")
}

func TestValidateAssessmentQuestions(t *testing.T) {
	predicate := func() config.AssessmentQuestion {
		return config.AssessmentQuestion{Name: "first", Type: config.AssessmentQuestionPredicate, Instructions: "Question?", YesWhen: "Yes.", NoWhen: "No."}
	}
	score := func() config.AssessmentQuestion {
		return config.AssessmentQuestion{Name: "scale", Type: config.AssessmentQuestionScore, Instructions: "Question?", Levels: []config.AssessmentLevel{{Label: "Low", Description: "Low."}, {Label: "High", Description: "High."}}}
	}
	levels := func(count int) []config.AssessmentLevel {
		result := make([]config.AssessmentLevel, count)
		for index := range result {
			result[index] = config.AssessmentLevel{Label: fmt.Sprintf("Level %d", index), Description: "Text."}
		}
		return result
	}
	named := func(count int) []config.AssessmentQuestion {
		result := make([]config.AssessmentQuestion, count)
		for index := range result {
			result[index] = predicate()
			result[index].Name = fmt.Sprintf("q%d", index)
		}
		return result
	}
	mutate := func(question config.AssessmentQuestion, change func(*config.AssessmentQuestion)) []config.AssessmentQuestion {
		change(&question)
		return []config.AssessmentQuestion{question}
	}
	long := strings.Repeat("ü", 500)
	tests := []struct {
		name      string
		questions []config.AssessmentQuestion
		contains  string
	}{
		{"one predicate", []config.AssessmentQuestion{predicate()}, ""},
		{"two and ten levels", append(mutate(score(), func(q *config.AssessmentQuestion) { q.Levels = levels(10) }), predicate()), ""},
		{"16 questions", named(16), ""},
		{"maximum lengths", append(
			mutate(predicate(), func(q *config.AssessmentQuestion) {
				q.Name, q.Instructions, q.YesWhen, q.NoWhen = "a"+strings.Repeat("_", 63), long, long, long
			}),
			mutate(score(), func(q *config.AssessmentQuestion) {
				q.Levels[0] = config.AssessmentLevel{Label: strings.Repeat("ü", 120), Description: long}
			})...), ""},
		{"no question", []config.AssessmentQuestion{}, "questions must have 1 to 16 entries, got 0"},
		{"17 questions", named(17), "questions must have 1 to 16 entries, got 17"},
		{"duplicate name", []config.AssessmentQuestion{predicate(), predicate()}, `questions[1] ("first"): name must be unique`},
		{"missing name", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Name = "" }), "questions[0] (\"\"): name must match"},
		{"uppercase name", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Name = "First" }), `("First"): name must match`},
		{"long name", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Name = strings.Repeat("a", 65) }), "name must match"},
		{"missing type", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Type = "" }), `("first"): type must be predicate or score`},
		{"unknown type", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Type = "choice" }), `("first"): type must be predicate or score`},
		{"missing instructions", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Instructions = "" }), `("first"): instructions must not be empty`},
		{"long instructions", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Instructions = long + "a" }), `("first"): instructions must have at most 500`},
		{"placeholder in instructions", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Instructions = "Is {{ tool safe?" }), `("first"): instructions must not contain a placeholder`},
		{"missing yes_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.YesWhen = "" }), `("first"): yes_when must not be empty`},
		{"missing no_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.NoWhen = "" }), `("first"): no_when must not be empty`},
		{"long yes_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.YesWhen = long + "a" }), `("first"): yes_when must have at most 500`},
		{"long no_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.NoWhen = long + "a" }), `("first"): no_when must have at most 500`},
		{"placeholder in yes_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.YesWhen = "a }}" }), `("first"): yes_when must not contain a placeholder`},
		{"placeholder in no_when", mutate(predicate(), func(q *config.AssessmentQuestion) { q.NoWhen = "{{a" }), `("first"): no_when must not contain a placeholder`},
		{"predicate with levels", mutate(predicate(), func(q *config.AssessmentQuestion) { q.Levels = levels(2) }), `("first"): levels is not permitted`},
		{"score without levels", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels = nil }), `("scale"): levels must have 2 to 10 entries, got 0`},
		{"score with one level", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels = levels(1) }), `("scale"): levels must have 2 to 10 entries, got 1`},
		{"score with 11 levels", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels = levels(11) }), `("scale"): levels must have 2 to 10 entries, got 11`},
		{"score with yes_when", mutate(score(), func(q *config.AssessmentQuestion) { q.YesWhen = "Yes." }), `("scale"): yes_when and no_when are not permitted`},
		{"score with no_when", mutate(score(), func(q *config.AssessmentQuestion) { q.NoWhen = "No." }), `("scale"): yes_when and no_when are not permitted`},
		{"missing level label", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[1].Label = "" }), `("scale"): levels[1].label must not be empty`},
		{"long level label", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[1].Label = strings.Repeat("a", 121) }), `("scale"): levels[1].label must have at most 120`},
		{"placeholder in level label", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[1].Label = "{{x}}" }), `("scale"): levels[1].label must not contain a placeholder`},
		{"missing level description", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[0].Description = "" }), `("scale"): levels[0].description must not be empty`},
		{"long level description", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[0].Description = long + "a" }), `("scale"): levels[0].description must have at most 500`},
		{"placeholder in level description", mutate(score(), func(q *config.AssessmentQuestion) { q.Levels[0].Description = "{{x" }), `("scale"): levels[0].description must not contain a placeholder`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validAssessmentConfig(t)
			cfg.Authorization.Assessment.Questions = tt.questions
			err := config.Validate(cfg)
			if tt.contains == "" {
				require.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.contains)
		})
	}
}
