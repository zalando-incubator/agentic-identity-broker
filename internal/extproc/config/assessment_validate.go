package config

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// AssessmentToolDefinitionMaxBytes limits the canonical JSON of one tool definition.
	AssessmentToolDefinitionMaxBytes = 16 << 10

	assessmentCredentialMaxBytes          = 4 << 10
	assessmentMaxRequestTimeout           = 2 * time.Second
	assessmentMinContextBytes             = 1 << 10
	assessmentMaxContextBytes             = 256 << 10
	assessmentMinListingBytes             = 1 << 10
	assessmentMaxListingBytes             = 8 << 20
	assessmentMaxOrganizationName         = 200
	assessmentMaxOrganizationDescription  = 1000
	assessmentMaxInternalDomains          = 50
	assessmentMaxQuestions                = 16
	assessmentMaxQuestionText             = 500
	assessmentMinLevels                   = 2
	assessmentMaxLevels                   = 10
	assessmentMaxLevelLabel               = 120
	assessmentMaxLevelDescription         = 500
	assessmentMaxDomainLength             = 253
	assessmentKeyPrefix                   = "authorization.assessment."
	assessmentCredentialASCIIWhitespace   = " \t\r\n\v\f"
	assessmentCredentialForbiddenNewlines = "\r\n"
)

var (
	assessmentQuestionName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	assessmentDomainName   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ReadAssessmentCredential reads the bearer credential of the decision endpoint from path.
func ReadAssessmentCredential(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("credential file is not readable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("credential file must be a regular file")
	}
	file, err := os.Open(path) // #nosec G304 -- the operator configures this path.
	if err != nil {
		return "", fmt.Errorf("credential file is not readable: %w", err)
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, assessmentCredentialMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("credential file is not readable: %w", err)
	}
	if len(content) > assessmentCredentialMaxBytes {
		return "", fmt.Errorf("credential file must have at most %d bytes", assessmentCredentialMaxBytes)
	}
	credential := strings.Trim(string(content), assessmentCredentialASCIIWhitespace)
	if credential == "" {
		return "", errors.New("credential file must not be empty")
	}
	if strings.ContainsAny(credential, assessmentCredentialForbiddenNewlines) {
		return "", errors.New("credential file must contain one line")
	}
	return credential, nil
}

func validateAssessment(cfg *Config) []string {
	assessment := cfg.Authorization.Assessment
	var errs []string
	switch assessment.Mode {
	case AssessmentModeDisabled, AssessmentModeShadow, AssessmentModeGuidance, AssessmentModeAutoApprove, "":
	default:
		return []string{fmt.Sprintf(assessmentKeyPrefix+"mode must be one of disabled, shadow, guidance, auto_approve; got %q", assessment.Mode)}
	}
	if assessment.Enabled() || assessment.Questions != nil {
		errs = append(errs, validateAssessmentQuestions(assessment.Questions)...)
	}
	if !assessment.Enabled() {
		return errs
	}

	if !cfg.Authorization.Enabled {
		errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"mode %s requires authorization.enabled", assessment.Mode))
	}
	if !cfg.ToolApprovals.Enabled {
		errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"mode %s requires tool_approvals.enabled", assessment.Mode))
	}
	errs = append(errs, validateAssessmentEndpoint(assessment.Endpoint, cfg.OAuth2.TLS.AllowHTTP)...)
	if strings.TrimSpace(assessment.Model) == "" {
		errs = append(errs, assessmentKeyPrefix+"model must not be empty")
	}
	if assessment.CredentialFile != "" {
		if err := validatePolicyPath(assessmentKeyPrefix+"credential_file", assessment.CredentialFile, true); err != nil {
			errs = append(errs, err.Error())
		} else if _, err := ReadAssessmentCredential(assessment.CredentialFile); err != nil {
			errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"credential_file: %s", err))
		}
	}
	if assessment.RequestTimeout <= 0 || assessment.RequestTimeout > assessmentMaxRequestTimeout {
		errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"request_timeout must be more than 0 and at most %s, got %s", assessmentMaxRequestTimeout, assessment.RequestTimeout))
	}
	if assessment.MaxContextBytes < assessmentMinContextBytes || assessment.MaxContextBytes > assessmentMaxContextBytes {
		errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"max_context_bytes must be between %d and %d, got %d", assessmentMinContextBytes, assessmentMaxContextBytes, assessment.MaxContextBytes))
	}
	if assessment.MaxListingBytes < assessmentMinListingBytes || assessment.MaxListingBytes > assessmentMaxListingBytes {
		errs = append(errs, fmt.Sprintf(assessmentKeyPrefix+"max_listing_bytes must be between %d and %d, got %d", assessmentMinListingBytes, assessmentMaxListingBytes, assessment.MaxListingBytes))
	}
	return append(errs, validateAssessmentOrganization(assessment.Organization)...)
}

func validateAssessmentEndpoint(endpoint string, allowHTTP bool) []string {
	const field = assessmentKeyPrefix + "endpoint"
	if strings.TrimSpace(endpoint) == "" {
		return []string{field + " must not be empty"}
	}
	parsed, err := url.ParseRequestURI(endpoint)
	// ParseRequestURI reads a fragment as a part of the path.
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || strings.Contains(endpoint, "#") {
		return []string{field + " must be an absolute HTTP(S) URL with a host and no user information or fragment"}
	}
	if parsed.Scheme == "http" && !allowHTTP {
		return []string{field + " must use https:// scheme (set oauth2.tls.allow_http: true to disable — DEV ONLY)"}
	}
	return nil
}

func validateAssessmentOrganization(organization AssessmentOrganizationConfig) []string {
	const prefix = assessmentKeyPrefix + "organization."
	var errs []string
	errs = append(errs, validateAssessmentText(prefix+"name", organization.Name, assessmentMaxOrganizationName)...)
	errs = append(errs, validateAssessmentText(prefix+"description", organization.Description, assessmentMaxOrganizationDescription)...)
	if count := len(organization.InternalDomains); count < 1 || count > assessmentMaxInternalDomains {
		errs = append(errs, fmt.Sprintf(prefix+"internal_domains must have 1 to %d entries, got %d", assessmentMaxInternalDomains, count))
	}
	for _, domain := range organization.InternalDomains {
		if len(domain) > assessmentMaxDomainLength || !assessmentDomainName.MatchString(domain) {
			errs = append(errs, fmt.Sprintf(prefix+"internal_domains must contain lowercase DNS names only, got %q", domain))
		}
	}
	return errs
}

func validateAssessmentQuestions(questions []AssessmentQuestion) []string {
	const field = assessmentKeyPrefix + "questions"
	if count := len(questions); count < 1 || count > assessmentMaxQuestions {
		return []string{fmt.Sprintf(field+" must have 1 to %d entries, got %d", assessmentMaxQuestions, count)}
	}
	var errs []string
	names := make(map[string]struct{}, len(questions))
	for index, question := range questions {
		label := fmt.Sprintf("%s[%d] (%q)", field, index, question.Name)
		if !assessmentQuestionName.MatchString(question.Name) {
			errs = append(errs, fmt.Sprintf("%s: name must match %s", label, assessmentQuestionName))
		}
		if _, exists := names[question.Name]; exists {
			errs = append(errs, label+": name must be unique")
		}
		names[question.Name] = struct{}{}
		errs = append(errs, validateAssessmentQuestionText(label+": instructions", question.Instructions, assessmentMaxQuestionText)...)
		switch question.Type {
		case AssessmentQuestionPredicate:
			errs = append(errs, validateAssessmentQuestionText(label+": yes_when", question.YesWhen, assessmentMaxQuestionText)...)
			errs = append(errs, validateAssessmentQuestionText(label+": no_when", question.NoWhen, assessmentMaxQuestionText)...)
			if len(question.Levels) > 0 {
				errs = append(errs, label+": levels is not permitted for the type predicate")
			}
		case AssessmentQuestionScore:
			if question.YesWhen != "" || question.NoWhen != "" {
				errs = append(errs, label+": yes_when and no_when are not permitted for the type score")
			}
			errs = append(errs, validateAssessmentLevels(label, question.Levels)...)
		default:
			errs = append(errs, fmt.Sprintf("%s: type must be predicate or score, got %q", label, question.Type))
		}
	}
	return errs
}

func validateAssessmentLevels(label string, levels []AssessmentLevel) []string {
	var errs []string
	if count := len(levels); count < assessmentMinLevels || count > assessmentMaxLevels {
		errs = append(errs, fmt.Sprintf("%s: levels must have %d to %d entries, got %d", label, assessmentMinLevels, assessmentMaxLevels, count))
	}
	for index, level := range levels {
		errs = append(errs, validateAssessmentQuestionText(fmt.Sprintf("%s: levels[%d].label", label, index), level.Label, assessmentMaxLevelLabel)...)
		errs = append(errs, validateAssessmentQuestionText(fmt.Sprintf("%s: levels[%d].description", label, index), level.Description, assessmentMaxLevelDescription)...)
	}
	return errs
}

func validateAssessmentQuestionText(field, text string, limit int) []string {
	errs := validateAssessmentText(field, text, limit)
	if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
		errs = append(errs, field+" must not contain a placeholder")
	}
	return errs
}

func validateAssessmentText(field, text string, limit int) []string {
	if strings.TrimSpace(text) == "" {
		return []string{field + " must not be empty"}
	}
	if utf8.RuneCountInString(text) > limit {
		return []string{fmt.Sprintf("%s must have at most %d characters", field, limit)}
	}
	return nil
}
