package impersonation

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// JWKSProviderFactory builds a JWKS provider for a trusted issuer. It is supplied by the app
// builder so the domain compiles rules without creating adapters (Principle VI).
type JWKSProviderFactory func(issuer ports.TrustedTokenIssuerConfig) (tokenexchange.JWKSProvider, error)

// compiledRole holds the resolved per-role semantics of a rule (data-model §1).
type compiledRole struct {
	role                  ports.CredentialRole
	expectedAudience      string
	requireAbsentAudience bool // signed role only; true when audience_requirement is "absent" (CR-009)
	principal             *extractionProgram
	email                 *extractionProgram // subject role only; nil when no email extraction
	unverified            bool               // subject role only; true when verification is "none" (FR-003d)
}

// compiledIssuer pairs a trusted issuer with its signed-credential validator and the signed
// roles it may sign (CR-008).
type compiledIssuer struct {
	issuerURI  string
	signsRoles map[ports.CredentialRole]bool
	validator  *signedValidator
}

// compiledRule is a startup-compiled impersonation rule ready for first-match evaluation.
type compiledRule struct {
	name        string
	roles       map[ports.CredentialRole]*compiledRole
	issuers     []*compiledIssuer
	authz       authorization            // nil without a CEL stage
	opa         *ports.PolicyDecisionRef // nil without an OPA stage
	allowsHuman bool
	allowsAgent bool
}

// compileRule compiles a rule's authorization predicate, per-role extraction, and per-issuer
// validators at startup (fail-fast). It fails when required roles are missing or expressions
// are invalid.
func compileRule(cfg ports.ImpersonationRuleConfig, factory JWKSProviderFactory, clockSkew time.Duration) (*compiledRule, error) {
	if err := validateRuleInvariants(cfg); err != nil {
		return nil, err
	}

	// A rule without a CEL stage has no CEL timeout: its extraction uses the CEL default.
	// authorization.opa.evaluation_timeout bounds only the OPA decision.
	var timeout time.Duration
	var authz *authorizationProgram
	var opa *ports.PolicyDecisionRef
	if cfg.Authorization.UsesOPA() {
		ref := opaDecisionRef(cfg)
		opa = &ref
	}
	if cfg.Authorization.UsesCEL() {
		timeout = cfg.Authorization.CEL.EvaluationTimeout
		var err error
		authz, err = compileAuthorization(cfg.Authorization.CEL.Expression, timeout)
		if err != nil {
			return nil, fmt.Errorf("authorization: %w", err)
		}
	}

	roles := make(map[ports.CredentialRole]*compiledRole, len(cfg.Roles))
	for name, roleCfg := range cfg.Roles {
		role := ports.CredentialRole(name)
		principal, err := compileExtraction(role, roleCfg.PrincipalExpression, timeout)
		if err != nil {
			return nil, fmt.Errorf("role %q principal_expression: %w", name, err)
		}
		if role == ports.CredentialRoleSubject {
			if roleCfg.Verification != "" &&
				roleCfg.Verification != ports.SubjectVerificationJWKS &&
				roleCfg.Verification != ports.SubjectVerificationNone {
				return nil, fmt.Errorf("rule %q: subject verification must be %q or %q, got %q", cfg.Name, ports.SubjectVerificationJWKS, ports.SubjectVerificationNone, roleCfg.Verification)
			}
		}
		compiled := &compiledRole{
			role:                  role,
			expectedAudience:      roleCfg.ExpectedAudience,
			requireAbsentAudience: roleCfg.AudienceRequirement == ports.ImpersonationAudienceRequirementAbsent,
			principal:             principal,
			unverified:            role == ports.CredentialRoleSubject && roleCfg.Verification == ports.SubjectVerificationNone,
		}
		if role == ports.CredentialRoleSubject && roleCfg.EmailExpression != "" {
			email, err := compileExtraction(ports.CredentialRoleSubject, roleCfg.EmailExpression, timeout)
			if err != nil {
				return nil, fmt.Errorf("role %q email_expression: %w", name, err)
			}
			compiled.email = email
		}
		roles[role] = compiled
	}

	for _, requiredRole := range []ports.CredentialRole{
		ports.CredentialRoleClientAssertion,
		ports.CredentialRoleActor,
		ports.CredentialRoleSubject,
	} {
		if roles[requiredRole] == nil {
			return nil, fmt.Errorf("rule %q is missing the %q role", cfg.Name, requiredRole)
		}
	}

	issuers := make([]*compiledIssuer, 0, len(cfg.TrustedIssuers))
	for _, issuerCfg := range cfg.TrustedIssuers {
		if len(issuerCfg.AllowedAlgorithms) == 0 {
			return nil, fmt.Errorf("issuer %q: allowed_algorithms must not be empty", issuerCfg.IssuerURI)
		}
		allowed := make(map[jwa.SignatureAlgorithm]struct{}, len(issuerCfg.AllowedAlgorithms))
		for _, name := range issuerCfg.AllowedAlgorithms {
			alg, ok := jwa.LookupSignatureAlgorithm(name)
			if !ok || !isApprovedAlgorithm(alg) {
				return nil, fmt.Errorf("issuer %q: allowed_algorithms contains a non-approved algorithm %q (asymmetric only; none and HS* are rejected)", issuerCfg.IssuerURI, name)
			}
			allowed[alg] = struct{}{}
		}
		if len(issuerCfg.SignsRoles) == 0 {
			return nil, fmt.Errorf("issuer %q: signs_roles must not be empty", issuerCfg.IssuerURI)
		}
		provider, err := factory(issuerCfg)
		if err != nil {
			return nil, fmt.Errorf("issuer %q: %w", issuerCfg.IssuerURI, err)
		}
		signs := make(map[ports.CredentialRole]bool, len(issuerCfg.SignsRoles))
		for _, r := range issuerCfg.SignsRoles {
			signs[ports.CredentialRole(r)] = true
		}
		issuers = append(issuers, &compiledIssuer{
			issuerURI:  issuerCfg.IssuerURI,
			signsRoles: signs,
			validator: &signedValidator{
				jwksProvider:      provider,
				issuerURI:         issuerCfg.IssuerURI,
				allowedAlgorithms: allowed,
				clockSkew:         clockSkew,
				// Value providers have no stable instance identity for verification reuse.
				cacheByProvider: reflect.TypeOf(provider).Kind() == reflect.Pointer,
			},
		})
	}

	// FR-007a / CR-005a: a rule that accepts the unverified subject mode MUST bind the subject in its
	// single authorization predicate; the compiled expression MUST reference subject_token. Enforced
	// at startup (fail-fast) from the checked AST so an unbound unverified rule can never start.
	if authz != nil && roles[ports.CredentialRoleSubject].unverified && !authz.References(celSubjectToken) {
		return nil, fmt.Errorf("rule %q: the unverified subject mode requires the authorization predicate to reference subject_token (FR-007a)", cfg.Name)
	}

	// CR-009: a role that drops the aud binding via audience_requirement: absent MUST be bound by the
	// rule's authorization predicate, so an audience-less credential can never be accepted unconstrained.
	for _, role := range []ports.CredentialRole{
		ports.CredentialRoleClientAssertion,
		ports.CredentialRoleActor,
		ports.CredentialRoleSubject,
	} {
		if authz != nil && roles[role].requireAbsentAudience && !authz.References(extractionVariable(role)) {
			return nil, fmt.Errorf("rule %q: role %q uses audience_requirement %q and requires the authorization predicate to reference %s (CR-009)",
				cfg.Name, role, ports.ImpersonationAudienceRequirementAbsent, extractionVariable(role))
		}
	}

	allowsHuman, allowsAgent, err := ParseAllowedSubjectCategories(cfg.AllowedSubjectCategories)
	if err != nil {
		return nil, fmt.Errorf("rule %q: %w", cfg.Name, err)
	}
	rule := &compiledRule{
		allowsHuman: allowsHuman,
		allowsAgent: allowsAgent,
		name:        cfg.Name,
		roles:       roles,
		issuers:     issuers,
		opa:         opa,
	}
	if authz != nil {
		rule.authz = authz
	}
	return rule, nil
}

// authorizationFor returns the rule's authorization for one request. An OPA stage decides on the
// revision the request read before its first rule.
func (r *compiledRule) authorizationFor(rev ports.PolicyRevision, publicURL *url.URL) authorization {
	if r.opa == nil {
		return r.authz
	}
	opa := opaAuthorization{rule: r.name, revision: rev, publicURL: publicURL}
	if r.authz == nil {
		return opa
	}
	return celOPAAuthorization{cel: r.authz, opa: opa}
}

// Defaults of a rule's OPA decision, applied at use.
const (
	defaultOPAPackage  = "aib.broker.impersonation"
	defaultOPADecision = "result"
)

// opaDecisionRef names the rule's decision with the defaults applied.
func opaDecisionRef(cfg ports.ImpersonationRuleConfig) ports.PolicyDecisionRef {
	ref := ports.PolicyDecisionRef{
		Name:              cfg.Name,
		Package:           cfg.Authorization.OPA.Package,
		Decision:          cfg.Authorization.OPA.Decision,
		EvaluationTimeout: cfg.Authorization.OPA.EvaluationTimeout,
	}
	if ref.Package == "" {
		ref.Package = defaultOPAPackage
	}
	if ref.Decision == "" {
		ref.Decision = defaultOPADecision
	}
	if ref.EvaluationTimeout == 0 {
		ref.EvaluationTimeout = defaultEvaluationTimeout
	}
	return ref
}

var regoIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ConfigFieldError names an invalid impersonation configuration field relative to the block that
// was validated, so configuration loading and the domain report one rule under their own prefixes.
type ConfigFieldError struct {
	Field    string
	Value    string
	Expected string
}

func (e *ConfigFieldError) Error() string {
	if e.Field == "" {
		return "must be " + e.Expected
	}
	return e.Field + ": must be " + e.Expected
}

// under returns err with its field placed beneath base.
func under(base string, err error) error {
	var fieldErr *ConfigFieldError
	if !errors.As(err, &fieldErr) {
		return fmt.Errorf("%s: %w", base, err)
	}
	prefixed := *fieldErr
	prefixed.Field = base
	if fieldErr.Field != "" {
		prefixed.Field += "." + fieldErr.Field
	}
	return &prefixed
}

// ValidateAuthorization enforces the engine blocks that the rule's type uses and their value ranges.
// Fields are relative to the rule's authorization block.
func ValidateAuthorization(auth ports.ImpersonationAuthorizationConfig) error {
	switch auth.Type {
	case ports.AuthorizationTypeCEL:
		if auth.OPA != (ports.ImpersonationRuleOPADecision{}) {
			return &ConfigFieldError{Field: "opa", Expected: `empty when authorization.type is "cel"`}
		}
	case ports.AuthorizationTypeOPA:
		if auth.CEL != (ports.CELAuthorizationConfig{}) {
			return &ConfigFieldError{Field: "cel", Expected: `empty when authorization.type is "opa"`}
		}
	case ports.AuthorizationTypeCELOPA:
		if strings.TrimSpace(auth.CEL.Expression) == "" {
			return &ConfigFieldError{Field: "cel.expression", Expected: `a non-empty CEL expression when authorization.type is "cel+opa"`}
		}
	default:
		return &ConfigFieldError{Field: "type", Value: auth.Type, Expected: `"cel", "opa" or "cel+opa"`}
	}
	if t := auth.CEL.EvaluationTimeout; t != 0 && (t < 10*time.Millisecond || t > 5*time.Second) {
		return &ConfigFieldError{Field: "cel.evaluation_timeout", Value: t.String(), Expected: "a duration between 10ms and 5s"}
	}
	if pkg := auth.OPA.Package; pkg != "" {
		for _, segment := range strings.Split(pkg, ".") {
			if !regoIdentifier.MatchString(segment) {
				return &ConfigFieldError{Field: "opa.package", Value: pkg, Expected: "a dot-separated Rego package path"}
			}
		}
	}
	if decision := auth.OPA.Decision; decision != "" && !regoIdentifier.MatchString(decision) {
		return &ConfigFieldError{Field: "opa.decision", Value: decision, Expected: "a Rego identifier"}
	}
	if t := auth.OPA.EvaluationTimeout; t != 0 && (t < 10*time.Millisecond || t > 5*time.Second) {
		return &ConfigFieldError{Field: "opa.evaluation_timeout", Value: t.String(), Expected: "a duration between 10ms and 5s"}
	}
	return nil
}

// ValidateOPAEngine preserves impersonation configuration errors around the shared validator.
func ValidateOPAEngine(engine ports.OPAEngineConfig, opaRules bool) error {
	err := ports.ValidateOPAEngine(engine, opaRules)
	if err == nil {
		return nil
	}
	var fieldErr *ports.OPAEngineFieldError
	if !errors.As(err, &fieldErr) {
		return err
	}
	expected := fieldErr.Expected
	if fieldErr.Field == "" {
		expected = `present when a rule selects authorization.type "opa" or "cel+opa"`
	}
	return &ConfigFieldError{Field: fieldErr.Field, Value: fieldErr.Value, Expected: expected}
}

// validateRuleInvariants enforces the structural rule invariants (CR-003, CR-005, CR-008) at
// startup, independently of internal/config.Validate, so a directly constructed config cannot
// start the broker with an invalid impersonation rule (fail closed regardless of the loader).
func validateRuleInvariants(cfg ports.ImpersonationRuleConfig) error {
	if _, _, err := ParseAllowedSubjectCategories(cfg.AllowedSubjectCategories); err != nil {
		return fmt.Errorf("rule %q: %w", cfg.Name, err)
	}
	if err := ValidateAuthorization(cfg.Authorization); err != nil {
		return under("authorization", err)
	}

	for name := range cfg.Roles {
		switch ports.CredentialRole(name) {
		case ports.CredentialRoleClientAssertion, ports.CredentialRoleActor, ports.CredentialRoleSubject:
		default:
			return fmt.Errorf("rule %q: unknown role %q (allowed: client_assertion, actor, subject)", cfg.Name, name)
		}
	}
	allRoles := []ports.CredentialRole{
		ports.CredentialRoleClientAssertion,
		ports.CredentialRoleActor,
		ports.CredentialRoleSubject,
	}
	for _, role := range allRoles {
		roleCfg, ok := cfg.Roles[string(role)]
		if !ok {
			return fmt.Errorf("rule %q: missing the %q role", cfg.Name, role)
		}
		if roleCfg.PrincipalExpression == "" {
			return fmt.Errorf("rule %q role %q: principal_expression is required", cfg.Name, role)
		}
		absentAudience := roleCfg.AudienceRequirement == ports.ImpersonationAudienceRequirementAbsent
		if roleCfg.AudienceRequirement != "" && !absentAudience {
			return fmt.Errorf("rule %q role %q: audience_requirement must be %q or unset", cfg.Name, role, ports.ImpersonationAudienceRequirementAbsent)
		}
		unverifiedSubject := role == ports.CredentialRoleSubject && roleCfg.Verification == ports.SubjectVerificationNone
		switch {
		case unverifiedSubject:
			if absentAudience {
				return fmt.Errorf("rule %q role %q: audience_requirement is not valid for the unverified subject mode", cfg.Name, role)
			}
			if roleCfg.ExpectedAudience != "" {
				return fmt.Errorf("rule %q role %q: expected_audience must be empty for the unverified subject mode", cfg.Name, role)
			}
		case absentAudience:
			if roleCfg.ExpectedAudience != "" {
				return fmt.Errorf("rule %q role %q: expected_audience must be empty when audience_requirement is %q", cfg.Name, role, ports.ImpersonationAudienceRequirementAbsent)
			}
		case roleCfg.ExpectedAudience == "":
			return fmt.Errorf("rule %q role %q: expected_audience is required for a signed role", cfg.Name, role)
		}
		if role != ports.CredentialRoleSubject {
			if roleCfg.EmailExpression != "" {
				return fmt.Errorf("rule %q role %q: email_expression is only valid on the subject role", cfg.Name, role)
			}
			if roleCfg.Verification != "" {
				return fmt.Errorf("rule %q role %q: verification is only valid on the subject role", cfg.Name, role)
			}
		}
	}

	if len(cfg.TrustedIssuers) == 0 {
		return fmt.Errorf("rule %q: at least one trusted_issuer is required", cfg.Name)
	}
	subjectUnverified := cfg.Roles[string(ports.CredentialRoleSubject)].Verification == ports.SubjectVerificationNone
	seenIssuer := make(map[string]bool)
	covered := make(map[ports.CredentialRole]bool)
	for _, issuer := range cfg.TrustedIssuers {
		if issuer.IssuerURI == "" {
			return fmt.Errorf("rule %q: trusted_issuer issuer_uri is required", cfg.Name)
		}
		if seenIssuer[issuer.IssuerURI] {
			return fmt.Errorf("rule %q: duplicate trusted_issuer issuer_uri %q", cfg.Name, issuer.IssuerURI)
		}
		seenIssuer[issuer.IssuerURI] = true
		for _, r := range issuer.SignsRoles {
			role := ports.CredentialRole(r)
			switch role {
			case ports.CredentialRoleClientAssertion, ports.CredentialRoleActor:
				covered[role] = true
			case ports.CredentialRoleSubject:
				// CR-008: an unverified subject role must never be signed by any trusted issuer.
				if subjectUnverified {
					return fmt.Errorf("rule %q: the unverified subject role (verification: none) must not appear in any signs_roles", cfg.Name)
				}
				covered[role] = true
			default:
				return fmt.Errorf("rule %q: issuer %q signs unknown role %q", cfg.Name, issuer.IssuerURI, r)
			}
		}
	}
	// Only signed roles must be covered by a trusted issuer; an unverified subject is issuer-less.
	signedRoles := []ports.CredentialRole{ports.CredentialRoleClientAssertion, ports.CredentialRoleActor}
	if !subjectUnverified {
		signedRoles = append(signedRoles, ports.CredentialRoleSubject)
	}
	for _, role := range signedRoles {
		if !covered[role] {
			return fmt.Errorf("rule %q: no trusted_issuer signs the %q role", cfg.Name, role)
		}
	}
	return nil
}

// issuerFor returns the unique trusted issuer that both matches iss and is authorized to sign
// role, or nil when none does (CR-008). Uniqueness of issuer_uri within a rule is enforced at
// startup, so at most one issuer matches.
func (r *compiledRule) issuerFor(role ports.CredentialRole, iss string) *compiledIssuer {
	for _, issuer := range r.issuers {
		if issuer.issuerURI == iss && issuer.signsRoles[role] {
			return issuer
		}
	}
	return nil
}

// unverifiedIssuer reads the iss claim from a compact JWT without verifying its signature. Used
// to select the trusted issuer before validation; the selected issuer's validator re-checks iss.
func unverifiedIssuer(tokenString string) (string, error) {
	token, err := jwt.ParseString(tokenString, jwt.WithVerify(false), jwt.WithValidate(false))
	if err != nil {
		return "", fmt.Errorf("not a parseable JWT: %w", err)
	}
	iss, _ := token.Issuer()
	return iss, nil
}

// clockSkewOrDefault returns the configured clock skew or the default.
func clockSkewOrDefault(skew time.Duration) time.Duration {
	if skew <= 0 {
		return defaultClockSkew
	}
	return skew
}
