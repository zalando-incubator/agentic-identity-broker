package telemetrylint

import (
	"fmt"
	"go/token"
	"regexp"
	"strings"
	"unicode"
)

// Settings is the telemetrylint configuration in .golangci.yml. An empty field takes its default.
type Settings struct {
	// Scopes is the instrumentation scope allowlist (OPENTELEMETRY.md section 2).
	Scopes []string `json:"scopes"`
	// PrincipalType is the qualified principal type, "<import path>.<name>" (LOGGING.md section 5).
	PrincipalType string `json:"principal-type"`
	// PrincipalKeyExemptPackages are package path patterns that may set a .principal span attribute
	// without PrincipalType.SpanAttribute. ExtProc must not import the principal type (ADR 027).
	PrincipalKeyExemptPackages []string `json:"principal-key-exempt-packages"`
	// CredentialTypes are qualified credential types that must not be log or span attribute values
	// (LOGGING.md section 6.4).
	CredentialTypes []string `json:"credential-types"`
	// PrincipalLogKeys are the log attribute keys that are reserved for principals (LOGGING.md
	// section 5.1, rule 5).
	PrincipalLogKeys []string `json:"principal-log-keys"`
	// PrincipalLogExemptPackages are package path patterns that the principal-log rule does not
	// check. ExtProc must not import the principal type and logs the raw principal under a reserved
	// key (LOGGING.md section 5.1, rule 10).
	PrincipalLogExemptPackages []string `json:"principal-log-exempt-packages"`
	// DomainEventType is the qualified domain event definition type, which is logged only under the
	// key event (LOGGING.md section 8).
	DomainEventType string `json:"domain-event-type"`
}

// DefaultPrincipalLogKeys are the reserved keys of LOGGING.md section 5.1, rule 5.
var DefaultPrincipalLogKeys = []string{"principal", "operator_principal", "actor"}

// DefaultScopes is the scope table of OPENTELEMETRY.md section 2.
var DefaultScopes = []string{
	"storage",
	"encryption",
	"jwks",
	"upstream",
	"telemetryhttp",
	"approval",
	"oauth2session",
	"tokenexchange",
	"domain_events",
	"extproc",
}

const (
	defaultPrincipalType   = "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id.Principal"
	defaultSensitiveType   = "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model.Secret"
	defaultExemptPrincipal = `/internal/extproc(/|$)`
	defaultDomainEventType = "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent.Definition"
)

var defaultPrincipalLogExempt = []string{defaultExemptPrincipal, `/cmd/extproc-token-exchange(/|$)`}

type qualifiedType struct {
	path string
	name string
}

func (q qualifiedType) String() string {
	return q.path + "." + q.name
}

// short returns the type as source code names it, "<package>.<name>".
func (q qualifiedType) short() string {
	return q.path[strings.LastIndex(q.path, "/")+1:] + "." + q.name
}

type config struct {
	scopes          map[string]bool
	principal       qualifiedType
	principalExempt []*regexp.Regexp
	credentials     []qualifiedType
	logKeys         map[string]bool
	logExempt       []*regexp.Regexp
	event           qualifiedType
}

func newConfig(s Settings) (*config, error) {
	c := &config{scopes: map[string]bool{}}
	scopes := s.Scopes
	if len(scopes) == 0 {
		scopes = DefaultScopes
	}
	for _, scope := range scopes {
		if !segment.MatchString(scope) {
			return nil, fmt.Errorf("telemetrylint: scope %q is not a lowercase snake_case segment", scope)
		}
		c.scopes[scope] = true
	}

	principal := s.PrincipalType
	if principal == "" {
		principal = defaultPrincipalType
	}
	var err error
	if c.principal, err = parseQualifiedType(principal); err != nil {
		return nil, err
	}

	exempt := s.PrincipalKeyExemptPackages
	if exempt == nil {
		exempt = []string{defaultExemptPrincipal}
	}
	if c.principalExempt, err = compilePatterns("principal-key-exempt-packages", exempt); err != nil {
		return nil, err
	}

	credentials := s.CredentialTypes
	if credentials == nil {
		credentials = []string{defaultSensitiveType}
	}
	for _, credential := range credentials {
		q, err := parseQualifiedType(credential)
		if err != nil {
			return nil, err
		}
		c.credentials = append(c.credentials, q)
	}

	logKeys := s.PrincipalLogKeys
	if len(logKeys) == 0 {
		logKeys = DefaultPrincipalLogKeys
	}
	c.logKeys = map[string]bool{}
	for _, key := range logKeys {
		if key == "" {
			return nil, fmt.Errorf("telemetrylint: principal-log-keys has an empty key")
		}
		c.logKeys[key] = true
	}

	logExempt := s.PrincipalLogExemptPackages
	if logExempt == nil {
		logExempt = defaultPrincipalLogExempt
	}
	if c.logExempt, err = compilePatterns("principal-log-exempt-packages", logExempt); err != nil {
		return nil, err
	}

	event := s.DomainEventType
	if event == "" {
		event = defaultDomainEventType
	}
	if c.event, err = parseQualifiedType(event); err != nil {
		return nil, err
	}
	return c, nil
}

func compilePatterns(setting string, patterns []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("telemetrylint: %s %q: %w", setting, pattern, err)
		}
		compiled = append(compiled, re)
	}
	return compiled, nil
}

func parseQualifiedType(s string) (qualifiedType, error) {
	dot := strings.LastIndex(s, ".")
	slash := strings.LastIndex(s, "/")
	if dot <= 0 || dot < slash || dot == len(s)-1 {
		return qualifiedType{}, fmt.Errorf("telemetrylint: %q is not a qualified type \"<import path>.<name>\"", s)
	}
	path, name := s[:dot], s[dot+1:]
	if strings.ContainsFunc(path, unicode.IsSpace) || !token.IsIdentifier(name) || token.IsKeyword(name) {
		return qualifiedType{}, fmt.Errorf("telemetrylint: %q is not a qualified type \"<import path>.<name>\"", s)
	}
	return qualifiedType{path: path, name: name}, nil
}
