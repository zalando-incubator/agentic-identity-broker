package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const assessmentBaseYAML = `
grpc: {bind: 127.0.0.1, port: 50051}
oauth2:
  token_endpoint: https://broker.example.com/oauth2/token
  issuer: https://issuer.example.com
  client_id: test
  client_secret: test
tool_approvals: {enabled: true, url: https://broker.example.com}
authorization:
  enabled: true
  policy: {path: "%POLICY%"}
`

const assessmentValuesYAML = `
  assessment:
    mode: guidance
    endpoint: https://file.example.com/v1/decisions
    model: file-model
    credential_file: "%FILE_CREDENTIAL%"
    request_timeout: 600ms
    max_context_bytes: 2000
    max_listing_bytes: 3000
    organization:
      name: File Corp
      description: File description
      internal_domains: [file.example.com]
`

func writeAssessmentYAML(t *testing.T, assessment string, replacements ...string) {
	t.Helper()
	directory := t.TempDir()
	policy := filepath.Join(directory, "policy.rego")
	require.NoError(t, os.WriteFile(policy, []byte("package aib.extproc.authz\nresult := {\"action\": \"deny\"}\n"), 0o600))
	content := strings.NewReplacer(append(replacements, "%POLICY%", policy)...).Replace(assessmentBaseYAML + assessment)
	path := filepath.Join(directory, "extproc.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("EXTPROC_CONFIG_PATH", path)
}

func TestLoadAssessment_Defaults(t *testing.T) {
	writeAssessmentYAML(t, "")
	loaded, err := config.LoadWithCommand(newTestCommand())
	require.NoError(t, err)
	assert.Equal(t, config.AssessmentConfig{
		Mode:            config.AssessmentModeDisabled,
		RequestTimeout:  500 * time.Millisecond,
		MaxContextBytes: 16384,
		MaxListingBytes: 1048576,
		Organization:    config.AssessmentOrganizationConfig{InternalDomains: []string{}},
		Questions:       config.DefaultAssessmentQuestions(),
	}, loaded.Authorization.Assessment)
	assert.False(t, loaded.Authorization.Assessment.Enabled())
}

func TestLoadAssessment_SourceOrder(t *testing.T) {
	fileCredential, envCredential, flagCredential := writeCredential(t, "file"), writeCredential(t, "env"), writeCredential(t, "flag")
	tests := []struct {
		key              string
		environment      string
		flag             string
		value            func(config.AssessmentConfig) any
		file, env, flagV any
	}{
		{"mode", "shadow", "auto_approve", func(c config.AssessmentConfig) any { return c.Mode }, config.AssessmentModeGuidance, config.AssessmentModeShadow, config.AssessmentModeAutoApprove},
		{"endpoint", "https://env.example.com/d", "https://flag.example.com/d", func(c config.AssessmentConfig) any { return c.Endpoint }, "https://file.example.com/v1/decisions", "https://env.example.com/d", "https://flag.example.com/d"},
		{"model", "env-model", "flag-model", func(c config.AssessmentConfig) any { return c.Model }, "file-model", "env-model", "flag-model"},
		{"credential_file", envCredential, flagCredential, func(c config.AssessmentConfig) any { return c.CredentialFile }, fileCredential, envCredential, flagCredential},
		{"request_timeout", "700ms", "800ms", func(c config.AssessmentConfig) any { return c.RequestTimeout }, 600 * time.Millisecond, 700 * time.Millisecond, 800 * time.Millisecond},
		{"max_context_bytes", "2001", "2002", func(c config.AssessmentConfig) any { return c.MaxContextBytes }, 2000, 2001, 2002},
		{"max_listing_bytes", "3001", "3002", func(c config.AssessmentConfig) any { return c.MaxListingBytes }, 3000, 3001, 3002},
		{"organization.name", "Env Corp", "Flag Corp", func(c config.AssessmentConfig) any { return c.Organization.Name }, "File Corp", "Env Corp", "Flag Corp"},
		{"organization.description", "Env text", "Flag text", func(c config.AssessmentConfig) any { return c.Organization.Description }, "File description", "Env text", "Flag text"},
		{"organization.internal_domains", "env.example.com,b.example.com", "flag.example.com,c.example.com", func(c config.AssessmentConfig) any { return c.Organization.InternalDomains }, []string{"file.example.com"}, []string{"env.example.com", "b.example.com"}, []string{"flag.example.com", "c.example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			writeAssessmentYAML(t, assessmentValuesYAML, "%FILE_CREDENTIAL%", fileCredential)
			load := func(command *cobra.Command) any {
				t.Helper()
				loaded, err := config.LoadWithCommand(command)
				require.NoError(t, err)
				return tt.value(loaded.Authorization.Assessment)
			}
			assert.Equal(t, tt.file, load(newTestCommand()))

			key := "authorization.assessment." + tt.key
			t.Setenv("EXTPROC_"+strings.ToUpper(replaceDotsWithUnderscores().Replace(key)), tt.environment)
			assert.Equal(t, tt.env, load(newTestCommand()))

			command := newTestCommand()
			require.NoError(t, command.Flags().Set(key, tt.flag))
			assert.Equal(t, tt.flagV, load(command))
		})
	}
}

func TestLoadAssessment_QuestionsIgnoreTheEnvironment(t *testing.T) {
	custom := []config.AssessmentQuestion{{
		Name: "leaves_organization", Type: config.AssessmentQuestionPredicate,
		Instructions: "Does it leave?", YesWhen: "It does.", NoWhen: "It does not.",
	}}
	tests := map[string]struct {
		yaml string
		want []config.AssessmentQuestion
	}{
		"default set": {"", config.DefaultAssessmentQuestions()},
		"YAML set": {`
  assessment:
    questions:
      - {name: leaves_organization, type: predicate, instructions: "Does it leave?", yes_when: "It does.", no_when: "It does not."}
`, custom},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			writeAssessmentYAML(t, tt.yaml)
			t.Setenv("EXTPROC_AUTHORIZATION_ASSESSMENT_QUESTIONS", "not a question list")
			t.Setenv("EXTPROC_AUTHORIZATION_ASSESSMENT_MODEL", "env-model")
			loaded, err := config.LoadWithCommand(newTestCommand())
			require.NoError(t, err)
			assert.Equal(t, tt.want, loaded.Authorization.Assessment.Questions)
			assert.Equal(t, "env-model", loaded.Authorization.Assessment.Model)
		})
	}

	t.Run("explicit empty list", func(t *testing.T) {
		writeAssessmentYAML(t, "\n  assessment: {questions: []}\n")
		t.Setenv("EXTPROC_AUTHORIZATION_ASSESSMENT_QUESTIONS", "not a question list")
		_, err := config.LoadWithCommand(newTestCommand())
		assert.ErrorContains(t, err, "authorization.assessment.questions must have 1 to 16 entries, got 0")
	})
}

func TestAssessmentSchema_HasNoExceptionKeys(t *testing.T) {
	keys := map[string]struct{}{}
	var collect func(reflect.Type, string)
	collect = func(typ reflect.Type, prefix string) {
		for index := range typ.NumField() {
			field := typ.Field(index)
			key := prefix + field.Tag.Get("mapstructure")
			keys[key] = struct{}{}
			if field.Type.Kind() == reflect.Struct {
				collect(field.Type, key+".")
			}
		}
	}
	collect(reflect.TypeOf(config.AssessmentConfig{}), "")
	assert.Equal(t, map[string]struct{}{
		"mode": {}, "endpoint": {}, "model": {}, "credential_file": {}, "request_timeout": {},
		"max_context_bytes": {}, "max_listing_bytes": {}, "organization": {}, "organization.name": {},
		"organization.description": {}, "organization.internal_domains": {}, "questions": {},
	}, keys)
	assert.Nil(t, newTestCommand().Flags().Lookup("authorization.assessment.questions"))
}
