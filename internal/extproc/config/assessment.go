package config

import "time"

// AssessmentMode selects how ExtProc uses a decision model assessment.
type AssessmentMode string

const (
	// AssessmentModeDisabled makes no assessment. The function returns the status disabled.
	AssessmentModeDisabled AssessmentMode = "disabled"
	// AssessmentModeShadow records the assessment and its policy result, and uses neither.
	AssessmentModeShadow AssessmentMode = "shadow"
	// AssessmentModeGuidance uses the policy result, and keeps each allow result for a person.
	AssessmentModeGuidance AssessmentMode = "guidance"
	// AssessmentModeAutoApprove also lets a call proceed if all system conditions are true.
	AssessmentModeAutoApprove AssessmentMode = "auto_approve"
)

// AssessmentConfig holds the settings of the decision model assessment. It has no key for an
// individual target server or tool.
type AssessmentConfig struct {
	Mode            AssessmentMode               `mapstructure:"mode"`
	Endpoint        string                       `mapstructure:"endpoint"`
	Model           string                       `mapstructure:"model"`
	CredentialFile  string                       `mapstructure:"credential_file"`
	RequestTimeout  time.Duration                `mapstructure:"request_timeout"`
	MaxContextBytes int                          `mapstructure:"max_context_bytes"`
	MaxListingBytes int                          `mapstructure:"max_listing_bytes"`
	Organization    AssessmentOrganizationConfig `mapstructure:"organization"`
	Questions       []AssessmentQuestion         `mapstructure:"questions"`
}

// Enabled reports whether the mode makes assessments.
func (c AssessmentConfig) Enabled() bool {
	return c.Mode != "" && c.Mode != AssessmentModeDisabled
}

// AssessmentOrganizationConfig describes who is inside the organization of the operator.
type AssessmentOrganizationConfig struct {
	Name            string   `mapstructure:"name"`
	Description     string   `mapstructure:"description"`
	InternalDomains []string `mapstructure:"internal_domains"`
}

// AssessmentQuestionType selects the form of a question and of its answer.
type AssessmentQuestionType string

const (
	// AssessmentQuestionPredicate asks a yes or no question. The answer is the probability of yes.
	AssessmentQuestionPredicate AssessmentQuestionType = "predicate"
	// AssessmentQuestionScore asks for a level of an ordered scale. The answer has one probability for each level.
	AssessmentQuestionScore AssessmentQuestionType = "score"
)

// AssessmentQuestion is one fixed question to the decision model.
type AssessmentQuestion struct {
	Name         string                 `mapstructure:"name"`
	Type         AssessmentQuestionType `mapstructure:"type"`
	Instructions string                 `mapstructure:"instructions"`
	YesWhen      string                 `mapstructure:"yes_when"`
	NoWhen       string                 `mapstructure:"no_when"`
	Levels       []AssessmentLevel      `mapstructure:"levels"`
}

// AssessmentLevel is one level of a score question. The first level has the least risk.
type AssessmentLevel struct {
	Label       string `mapstructure:"label"`
	Description string `mapstructure:"description"`
}
