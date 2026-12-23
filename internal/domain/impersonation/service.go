package impersonation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Service orchestrates impersonation rule selection, credential validation, authorization,
// target-agent context, and local token minting. It is safe for concurrent use.
type Service struct {
	audiencePrefix   string
	rules            []*compiledRule
	agents           ports.AgentRepository
	canonicalAgents  ports.AgentCanonicalIDRepository
	issuer           ports.ImpersonationTokenIssuer
	consentChecker   ports.ConsentChecker
	consentBaseURL   string
	serviceScopes    *servicescope.Resolver
	serviceEvaluator *servicescope.Evaluator
	logger           *slog.Logger
	policies         ports.PolicySource
	opaRules         bool
	startupTimeout   time.Duration
	ruleIndex        map[string]int
	publicURL        *url.URL
}

// NewService compiles the impersonation rules at startup and validates direct construction.
func NewService(
	cfg *ports.ImpersonationConfig,
	factory JWKSProviderFactory,
	agents ports.AgentRepository,
	issuer ports.ImpersonationTokenIssuer,
	clockSkew time.Duration,
	logger *slog.Logger,
	consentChecker ports.ConsentChecker,
	consentBaseURL string,
	policySources ports.PolicySourceFactory,
	publicURL string,
) (*Service, error) {
	if cfg == nil {
		return nil, fmt.Errorf("impersonation config is nil")
	}
	if agents == nil {
		return nil, fmt.Errorf("impersonation agent repository is nil")
	}
	canonicalAgents, ok := agents.(ports.AgentCanonicalIDRepository)
	if !ok {
		return nil, fmt.Errorf("impersonation agent repository must support canonical ID resolution")
	}
	if issuer == nil {
		return nil, fmt.Errorf("impersonation token issuer is nil")
	}
	if consentChecker == nil {
		return nil, fmt.Errorf("impersonation consent checker is nil")
	}
	if consentBaseURL == "" {
		return nil, fmt.Errorf("impersonation consent base URL is required")
	}
	if err := ValidateAudiencePrefix(cfg.AudiencePrefix); err != nil {
		return nil, err
	}
	if len(cfg.Rules) == 0 {
		return nil, fmt.Errorf("at least one impersonation rule is required")
	}
	seenNames := make(map[string]bool)
	rules := make([]*compiledRule, 0, len(cfg.Rules))
	for i, ruleCfg := range cfg.Rules {
		if ruleCfg.Name == "" {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation.rules[%d]: name is required", i)
		}
		if seenNames[ruleCfg.Name] {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation.rules[%d]: duplicate rule name %q", i, ruleCfg.Name)
		}
		seenNames[ruleCfg.Name] = true
		rule, err := compileRule(ruleCfg, factory, clockSkewOrDefault(clockSkew))
		if err != nil {
			return nil, fmt.Errorf("oauth2_authorization_server.impersonation.rules[%d] (%s): %w", i, ruleCfg.Name, err)
		}
		rules = append(rules, rule)
	}
	svc := &Service{audiencePrefix: cfg.AudiencePrefix, rules: rules, agents: agents, canonicalAgents: canonicalAgents, issuer: issuer, consentChecker: consentChecker, consentBaseURL: consentBaseURL, logger: logger}
	if err := svc.startPolicyEngine(cfg, policySources, publicURL); err != nil {
		return nil, err
	}
	return svc, nil
}

const (
	opaEngineField        = "oauth2_authorization_server.impersonation.opa"
	defaultStartupTimeout = 30 * time.Second
)

// startPolicyEngine starts the shared OPA engine when its block is configured, whether or not a
// rule selects OPA yet, so the engine can be rolled out before any rule depends on it. It never
// waits: AwaitPolicyEngine bounds the first admission once the servers serve.
func (s *Service) startPolicyEngine(cfg *ports.ImpersonationConfig, policySources ports.PolicySourceFactory, publicURL string) error {
	var decisions []ports.PolicyDecisionRef
	var names []string
	index := map[string]int{}
	for i, rule := range s.rules {
		index[rule.name] = i
		if rule.opa != nil {
			decisions = append(decisions, *rule.opa)
			names = append(names, rule.name)
		}
	}
	engine := cfg.OPA
	if err := ValidateOPAEngine(engine, len(decisions) > 0); err != nil {
		return under(opaEngineField, err)
	}
	if engine == (ports.OPAEngineConfig{}) {
		return nil
	}
	if engine.StartupTimeout == 0 {
		engine.StartupTimeout = defaultStartupTimeout
	}
	if policySources == nil {
		return fmt.Errorf("%s: no policy engine is available", opaEngineField)
	}
	parsed, err := url.Parse(publicURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%s: the end-user public URL is required for OPA policy input", opaEngineField)
	}
	s.publicURL = parsed

	source, err := policySources(engine, decisions, newOPAAdmission(names))
	if err != nil {
		return fmt.Errorf("%s: %w", opaEngineField, err)
	}
	s.policies = source
	s.opaRules = len(decisions) > 0
	s.startupTimeout = engine.StartupTimeout
	s.ruleIndex = index
	return nil
}

// AwaitPolicyEngine waits up to startup_timeout for the engine's first admitted revision. A
// failure stops the engine and fails startup; a caller cancellation returns its error.
func (s *Service) AwaitPolicyEngine(ctx context.Context) error {
	if s.policies == nil {
		return nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, s.startupTimeout)
	defer cancel()
	err := s.policies.AwaitReady(waitCtx)
	if err == nil && s.policies.Current() == nil {
		err = errors.New("no admitted policy revision")
	}
	if err == nil {
		return nil
	}
	s.policies.Stop(context.Background())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var notReady *ports.PolicyNotReadyError
	if errors.As(err, &notReady) {
		if notReady.Reason == "" {
			return fmt.Errorf("%s.startup_timeout: no admissible policy revision within %s", opaEngineField, s.startupTimeout)
		}
		rule := ""
		if notReady.Name != "" {
			rule = fmt.Sprintf(" for rules[%d] (%s)", s.ruleIndex[notReady.Name], notReady.Name)
		}
		return fmt.Errorf("%s.startup_timeout: no admissible policy revision within %s (last rejection: %s%s)",
			opaEngineField, s.startupTimeout, notReady.Reason, rule)
	}
	return fmt.Errorf("%s: %w", opaEngineField, err)
}

// PolicyEngineReady reports whether impersonation can serve: true without an engine, and with
// one only once a revision has been admitted.
func (s *Service) PolicyEngineReady() bool {
	return s.policies == nil || s.policies.Current() != nil
}

// Close stops the shared OPA engine. It is safe to call when no engine runs and more than once.
func (s *Service) Close(ctx context.Context) error {
	if s.policies != nil {
		s.policies.Stop(ctx)
	}
	return nil
}

// WithServiceScopes enables Virtual Service Scopes (ADR 20261106-141214-virtual-service-scopes) with the resolver and evaluator
// shared by authorization, consent and local refresh. Without them every broker-prefixed scope is
// refused.
func (s *Service) WithServiceScopes(resolver *servicescope.Resolver, evaluator *servicescope.Evaluator) *Service {
	s.serviceScopes = resolver
	s.serviceEvaluator = evaluator
	return s
}

// AuditRecord is the credential-free decision record emitted for every impersonation attempt
// (FR-012). It never contains credential values, key material, or wholesale claims (SC-005).
type AuditRecord struct {
	SubjectCategory          SubjectCategory
	Outcome                  string   // "success" or the OAuth2 error code
	TargetAgentID            string   // resolved target agent identity, when available
	SelectedRule             string   // rule name (matched rule, or furthest-evaluated on access_denied)
	IssuerRoles              []string // validated credential roles
	PrivilegedClientIdentity string   // extracted client identity, when available
	ActorIdentity            string   // extracted actor identity, when available
	SubjectIdentity          string   // represented subject: extracted principal for humans, target UUID for agents
	OAuthErrorCode           string   // OAuth2 error code on failure
	AuthorizationEngine      string   // "cel" or "opa" once a rule reached authorization
	PolicyLabel              string   // OPA only: the deciding revision's manifest label
	PolicyAdmissionID        string   // OPA only: the deciding revision's admission identifier
}

// Outcome carries the result of an impersonation attempt: a success response (nil on failure)
// and the audit record (always populated).
type Outcome struct {
	Response *tokenexchange.TokenExchangeResponse
	Audit    AuditRecord
}

func (s *Service) Impersonate(ctx context.Context, req *Request, target *Target) (*Outcome, error) {
	if target == nil || target.Agent == nil || target.Agent.ID.IsZero() {
		err := serverError("impersonation target agent is required").
			WithDiagnostic(impersonationDiagnostic(tokenexchange.StageIdentityResolution, tokenexchange.DetailAgentInvalid))
		return &Outcome{Audit: failureAudit("", nil, err)}, err
	}
	request := requestContext{Scope: req.Scope, GrantType: GrantType, AgentID: target.Agent.ID.String()}
	for _, scope := range req.Scopes {
		if !s.isBrokerScope(scope) && !oauth2.IsScopeAllowed(target.Agent.AllowedScopes, scope) {
			err := invalidScope("requested scope is not permitted")
			return &Outcome{Audit: failureAudit(target.Agent.ID.String(), nil, err)}, err
		}
	}

	// Every OPA stage of this request decides on the same revision, read once before the first rule.
	var revision ports.PolicyRevision
	if s.opaRules {
		revision = s.policies.Current()
		if revision == nil {
			err := serverError("impersonation policy is unavailable").
				WithDiagnostic(impersonationDiagnostic(tokenexchange.StageClientAuthorization, tokenexchange.DetailOPAEvaluationFailed))
			return &Outcome{Audit: failureAudit(target.Agent.ID.String(), nil, err)}, err
		}
	}
	agent := policyenvelope.NewAgentContext(target.Agent)

	results := make([]*ruleResult, 0, len(s.rules))
	validationCache := verifiedCredentialCache{}
	for _, rule := range s.rules {
		authz := rule.authorizationFor(revision, s.publicURL)
		res := s.evaluateRule(ctx, rule, authz, req, request, agent, target.Agent, &validationCache)
		if res.matched {
			return &Outcome{Response: res.response, Audit: successAudit(target.Agent.ID.String(), res)}, nil
		}
		if res.abort != nil {
			return &Outcome{Audit: failureAudit(target.Agent.ID.String(), res, res.abort)}, res.abort
		}
		results = append(results, res)
	}

	failures := make([]*tokenexchange.TokenExchangeError, 0, len(results))
	for _, res := range results {
		failures = append(failures, res.failure)
	}
	selected := selectNoMatchError(failures)
	auditRes := resultForCode(results, selected.Code())
	return &Outcome{Audit: failureAudit(target.Agent.ID.String(), auditRes, selected)}, selected
}

// ruleResult captures the outcome of evaluating one rule, including audit-safe context.
type ruleResult struct {
	ruleName string
	matched  bool
	response *tokenexchange.TokenExchangeResponse
	failure  *tokenexchange.TokenExchangeError // set when the rule did not match (fall-through)
	abort    *tokenexchange.TokenExchangeError // set on terminal fail-closed error

	category    SubjectCategory
	client      string
	actor       string
	subject     string
	issuerRoles []string

	engine            string
	policyLabel       string
	policyAdmissionID string
}

// recordAuthorization records which engine, and for OPA which revision, decided this rule.
func (r *ruleResult) recordAuthorization(decision authorizationDecision) {
	r.engine = decision.engine
	if decision.revision != nil {
		r.policyLabel = decision.revision.Label()
		r.policyAdmissionID = decision.revision.AdmissionID()
	}
}

// authorizationFailureDetail classifies a failed authorization decision.
func authorizationFailureDetail(err error) tokenexchange.FailureDetail {
	switch {
	case errors.Is(err, ports.ErrPolicyDecisionInvalid):
		return tokenexchange.DetailOPADecisionInvalid
	case errors.Is(err, ports.ErrPolicyEvaluationFailed):
		return tokenexchange.DetailOPAEvaluationFailed
	default:
		return tokenexchange.DetailCELEvaluationFailed
	}
}

func (s *Service) evaluateRule(ctx context.Context, rule *compiledRule, authz authorization, req *Request, request requestContext, agent *policyenvelope.AgentContext, targetAgent *storage.Agent, validationCache *verifiedCredentialCache) *ruleResult {
	res := &ruleResult{ruleName: rule.name}

	clientClaims, _, err := s.validateCredential(ctx, rule, ports.CredentialRoleClientAssertion, req.ClientAssertion, validationCache)
	if err != nil {
		res.failure = credentialError(ctx, invalidClient("client assertion validation failed"), err, tokenexchange.StageClientValidation)
		return res
	}
	res.issuerRoles = append(res.issuerRoles, string(ports.CredentialRoleClientAssertion))

	actorClaims, actorIssuer, err := s.validateCredential(ctx, rule, ports.CredentialRoleActor, req.ActorToken, validationCache)
	if err != nil {
		res.failure = credentialError(ctx, invalidRequest("actor token validation failed"), err, tokenexchange.StageSubjectValidation)
		return res
	}
	res.issuerRoles = append(res.issuerRoles, string(ports.CredentialRoleActor))

	subjectRole := rule.roles[ports.CredentialRoleSubject]
	subjectUnverified := subjectRole.unverified
	// Signed and unverified subjects are both carried under the RFC 8693 JWT token type; the rule's
	// verification mode plus the token's own alg (checked below) select the path (FR-003a/003d).
	if req.SubjectTokenType != JWTTokenType {
		res.failure = invalidRequest("subject_token_type must be the RFC 8693 JWT token type")
		return res
	}
	var subjectClaims map[string]interface{}
	if subjectUnverified {
		// FR-003d: unsigned unverified subject; parseUnverifiedSubject requires alg:none, so a
		// signed JWS fails here and the rule falls through.
		claims, err := parseUnverifiedSubject(req.SubjectToken)
		if err != nil {
			res.failure = credentialError(ctx, invalidRequest("unverified subject token is invalid"), err, tokenexchange.StageSubjectValidation)
			return res
		}
		subjectClaims = claims
	} else {
		claims, _, err := s.validateCredential(ctx, rule, ports.CredentialRoleSubject, req.SubjectToken, validationCache)
		if err != nil {
			res.failure = credentialError(ctx, invalidRequest("subject token validation failed"), err, tokenexchange.StageSubjectValidation)
			return res
		}
		res.issuerRoles = append(res.issuerRoles, string(ports.CredentialRoleSubject))
		subjectClaims = claims
	}

	clientID, err := rule.roles[ports.CredentialRoleClientAssertion].principal.extract(ctx, clientClaims)
	if err != nil || clientID == "" {
		res.failure = originError(ctx, invalidRequest("could not extract privileged client identity"), err, tokenexchange.StageIdentityResolution, tokenexchange.DetailCELEvaluationFailed)
		return res
	}
	res.client = clientID

	actorID, err := rule.roles[ports.CredentialRoleActor].principal.extract(ctx, actorClaims)
	if err != nil || actorID == "" {
		res.failure = originError(ctx, invalidRequest("could not extract actor identity"), err, tokenexchange.StageIdentityResolution, tokenexchange.DetailCELEvaluationFailed)
		return res
	}
	res.actor = actorID

	subjectID, err := subjectRole.principal.extract(ctx, subjectClaims)
	if err != nil || subjectID == "" {
		res.failure = originError(ctx, invalidRequest("could not extract subject identity"), err, tokenexchange.StageIdentityResolution, tokenexchange.DetailCELEvaluationFailed)
		return res
	}
	res.subject = subjectID
	subBound := authz.bindsSubjectField("sub")
	res.category = classifySubject(subjectUnverified, subBound, subjectClaims, targetAgent.ID)
	if res.category == SubjectCategoryAgent {
		res.subject = targetAgent.ID.String()
	}
	if res.category == SubjectCategoryHuman && (!subjectUnverified || subBound) {
		rawSub, _ := subjectClaims["sub"].(string)
		crossAgent, err := s.isOtherRegisteredAgent(ctx, targetAgent.ID, rawSub, subjectID)
		if err != nil {
			res.abort = originError(ctx, serverError("subject agent lookup failed"), err, tokenexchange.StageIdentityResolution, tokenexchange.DetailAgentRepositoryUnavailable)
			return res
		}
		if crossAgent {
			res.category = SubjectCategoryAgent
			res.failure = categoryIneligible()
			return res
		}
	}
	if !rule.allows(res.category) {
		res.failure = categoryIneligible()
		return res
	}

	var email *string
	if extractor := subjectRole.email; res.category == SubjectCategoryHuman && extractor != nil {
		// FR-006a: a caller-controlled unverified-subject email is mintable only when the rule's
		// authorization binds subject_token.email: a CEL predicate that references it, or the
		// decision of an OPA-only rule, whose policy is then the only control. A signed-subject
		// email (from a verified issuer) requires no such binding.
		if !subjectUnverified || authz.bindsSubjectField("email") {
			value, err := extractor.extract(ctx, subjectClaims)
			if err != nil {
				res.failure = originError(ctx, invalidRequest("could not extract subject email"), err, tokenexchange.StageIdentityResolution, tokenexchange.DetailCELEvaluationFailed)
				return res
			}
			if value != "" {
				email = &value
			}
		}
	}

	decision, err := authz.evaluate(ctx, policyInputs{
		clientClaims:      clientClaims,
		actorClaims:       actorClaims,
		subjectClaims:     subjectClaims,
		subjectUnverified: subjectUnverified,
		subjectCategory:   res.category,
		request:           request.toMap(),
		http:              req.HTTP,
		agent:             agent,
	})
	res.recordAuthorization(decision)
	if errors.Is(err, policyenvelope.ErrMalformedQuery) {
		res.abort = invalidRequest("malformed query string")
		return res
	}
	if err != nil {
		res.abort = originError(ctx, serverError("authorization evaluation failed"), err, tokenexchange.StageClientAuthorization, authorizationFailureDetail(err))
		return res
	}
	if !decision.allowed {
		res.failure = accessDenied("impersonation not authorized by policy")
		return res
	}

	var selection []storage.GrantedPermissionSetEntry
	if res.category == SubjectCategoryHuman {
		status, err := s.consentChecker.CheckConsent(ctx, id.Principal(subjectID), targetAgent)
		if err != nil {
			stage, detail := tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantRepositoryUnavailable
			if status.Reason == ports.ConsentSessionLookupFailed {
				stage, detail = tokenexchange.StageSessionLookup, tokenexchange.DetailSessionRepositoryUnavailable
			}
			res.abort = originError(ctx, serverError("user consent check failed"), err, stage, detail)
			return res
		}
		var detail tokenexchange.FailureDetail
		switch status.Reason {
		case ports.ConsentReady:
		case ports.ConsentGrantMissing:
			detail = tokenexchange.DetailGrantMissing
		case ports.ConsentGrantExpired:
			detail = tokenexchange.DetailGrantExpired
		case ports.ConsentPermissionSetUndeclared:
			detail = tokenexchange.DetailGrantPermissionSetUndeclared
		case ports.ConsentCapabilityStale:
			detail = tokenexchange.DetailGrantPermissionSetMissing
		case ports.ConsentIncludedSessionMissing:
			detail = tokenexchange.DetailConsentIncludedSessionMissing
		case ports.ConsentIncludedSessionUnusable:
			detail = tokenexchange.DetailConsentIncludedSessionUnusable
		case ports.ConsentMandatorySessionMissing:
			detail = tokenexchange.DetailConsentMandatorySessionMissing
		case ports.ConsentMandatorySessionUnusable:
			detail = tokenexchange.DetailConsentMandatorySessionUnusable
		case ports.ConsentMandatoryScopeInsufficient:
			detail = tokenexchange.DetailConsentMandatoryScopeInsufficient
		default:
			res.abort = originError(ctx, serverError("user consent status is unknown"), nil, tokenexchange.StageGrantAuthorization, tokenexchange.DetailInternalUnclassified)
			return res
		}
		if detail != "" {
			res.abort = consentRequired(strings.TrimRight(s.consentBaseURL, "/") + "/agents/" + targetAgent.ID.String()).
				WithDiagnostic(impersonationDiagnostic(tokenexchange.StageGrantAuthorization, detail))
			return res
		}
		selection = status.GrantedPermissionSets
	}

	if abort := s.checkServiceScopes(ctx, req.Scopes, res.category, id.Principal(subjectID), targetAgent, selection); abort != nil {
		res.abort = abort
		return res
	}

	token, err := s.issuer.IssueImpersonationToken(ctx, ports.ImpersonationMintInput{
		Subject:     res.subject,
		Email:       email,
		Actor:       actorID,
		ActorIssuer: actorIssuer.issuerURI,
		TargetAgent: targetAgent,
		Scopes:      req.Scopes,
	})
	if err != nil {
		res.abort = originError(ctx, serverError("failed to mint impersonation token"), err, tokenexchange.StageExchangeRouting, tokenexchange.DetailInternalUnclassified)
		return res
	}

	res.matched = true
	response := tokenexchange.NewTokenExchangeResponse(token, BearerTokenType, AccessTokenType)
	response.Scope = strings.Join(req.Scopes, " ")
	res.response = response
	return res
}

func (s *Service) isBrokerScope(scope string) bool {
	return servicescope.IsBrokerScope(scope, s.consentBaseURL)
}

// checkServiceScopes applies the authorization and local-refresh rules to the requested Virtual
// Service Scopes: each must resolve to an existing service eligible for the agent, and the
// user's grant must cover a usable session for it. An agent subject has no user, so, like
// client_credentials, it never receives a service scope. The minted access token is the only
// artifact, so there is no authorization code or refresh session to carry bindings.
func (s *Service) checkServiceScopes(ctx context.Context, scopes []string, category SubjectCategory, principal id.Principal, agent *storage.Agent, selection []storage.GrantedPermissionSetEntry) *tokenexchange.TokenExchangeError {
	var requested []string
	for _, scope := range scopes {
		if s.isBrokerScope(scope) {
			requested = append(requested, scope)
		}
	}
	if len(requested) == 0 {
		return nil
	}
	if category != SubjectCategoryHuman {
		return invalidScope("service scopes require a user authorization")
	}
	if s.serviceScopes == nil || s.serviceEvaluator == nil {
		return invalidScope(serviceScopeNotPermittedDescription)
	}
	// Resolve splits on any whitespace, so a malformed element such as one containing a tab
	// must be refused here rather than resolved as a valid scope plus an unchecked remainder.
	for _, scope := range requested {
		if _, kind := servicescope.Parse(scope, s.consentBaseURL); kind == servicescope.KindMalformed {
			return invalidScope(serviceScopeNotPermittedDescription)
		}
	}
	if servicescope.UndeclaredPermissionSet(agent, selection, nil) {
		return invalidScope("grant references a permission set the agent no longer declares; interactive authorization required")
	}
	services, err := s.serviceScopes.Resolve(ctx, strings.Join(requested, " "), agent, nil)
	if err != nil {
		if servicescope.IsPermissionFailure(err) {
			return invalidScope(serviceScopeNotPermittedDescription)
		}
		return originError(ctx, serverError("requested service resolution failed"), err, tokenexchange.StageScopeValidation, tokenexchange.DetailInternalUnclassified)
	}
	outcomes, err := s.serviceEvaluator.Evaluate(ctx, principal, agent, selection, services.ServiceIDs())
	if err != nil {
		return originError(ctx, serverError("requested service evaluation failed"), err, tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantRepositoryUnavailable)
	}
	if servicescope.AnyTransient(outcomes) {
		return originError(ctx, serverError("requested service usability cannot be verified"), nil, tokenexchange.StageScopeValidation, tokenexchange.DetailInternalUnclassified)
	}
	if !servicescope.AllSatisfied(outcomes) {
		return invalidScope("requested service scope is not satisfied; interactive authorization required")
	}
	return nil
}

func credentialError(ctx context.Context, envelope *tokenexchange.TokenExchangeError, cause error, stage tokenexchange.FailureStage) *tokenexchange.TokenExchangeError {
	detail := tokenexchange.DetailSubjectInvalid
	if stage == tokenexchange.StageClientValidation {
		detail = tokenexchange.DetailClientInvalid
	}
	if errors.Is(cause, jwt.TokenExpiredError{}) {
		detail = tokenexchange.DetailSubjectExpired
		if stage == tokenexchange.StageClientValidation {
			detail = tokenexchange.DetailClientExpired
		}
	}
	var dependencyErr *tokenexchange.TokenExchangeError
	if errors.As(cause, &dependencyErr) && dependencyErr.Diagnostic().Detail() == tokenexchange.DetailJWKSUnavailable {
		detail = tokenexchange.DetailJWKSUnavailable
	}
	return originError(ctx, envelope, cause, stage, detail)
}

// validateCredential selects the trusted issuer matching the credential's iss and role, then
// validates signature, algorithm, issuer, audience, expiry, and not-before (FR-004).
func (s *Service) validateCredential(
	ctx context.Context,
	rule *compiledRule,
	role ports.CredentialRole,
	token string,
	validationCache *verifiedCredentialCache,
) (map[string]interface{}, *compiledIssuer, error) {
	iss, err := unverifiedIssuer(token)
	if err != nil {
		return nil, nil, err
	}
	issuer := rule.issuerFor(role, iss)
	if issuer == nil {
		return nil, nil, fmt.Errorf("no trusted issuer authorized to sign role %q for iss", role)
	}
	if err := issuer.validator.validateAlgorithm(token); err != nil {
		return nil, nil, err
	}
	verified, err := validationCache.verify(ctx, role, token, issuer)
	if err != nil {
		return nil, nil, err
	}

	credentialRole := rule.roles[role]
	claims, err := issuer.validator.validateClaims(verified, credentialRole.expectedAudience, credentialRole.requireAbsentAudience)
	if err != nil {
		return nil, nil, err
	}
	return claims, issuer, nil
}

// resultForCode returns the first rule result whose failure carries the given OAuth2 code, or
// the last result as a fallback for audit context.
func resultForCode(results []*ruleResult, code string) *ruleResult {
	for _, res := range results {
		if res.failure != nil && res.failure.Code() == code {
			return res
		}
	}
	if len(results) > 0 {
		return results[len(results)-1]
	}
	return &ruleResult{}
}

func successAudit(targetAgentID string, res *ruleResult) AuditRecord {
	return AuditRecord{
		Outcome:                  "success",
		TargetAgentID:            targetAgentID,
		SelectedRule:             res.ruleName,
		IssuerRoles:              res.issuerRoles,
		PrivilegedClientIdentity: res.client,
		ActorIdentity:            res.actor,
		SubjectIdentity:          res.subject,
		SubjectCategory:          res.category,
		AuthorizationEngine:      res.engine,
		PolicyLabel:              res.policyLabel,
		PolicyAdmissionID:        res.policyAdmissionID,
	}
}

func failureAudit(targetAgentID string, res *ruleResult, err *tokenexchange.TokenExchangeError) AuditRecord {
	record := AuditRecord{
		Outcome:        err.Code(),
		TargetAgentID:  targetAgentID,
		OAuthErrorCode: err.Code(),
	}
	if res != nil {
		record.SelectedRule = res.ruleName
		record.IssuerRoles = res.issuerRoles
		record.PrivilegedClientIdentity = res.client
		record.ActorIdentity = res.actor
		record.SubjectIdentity = res.subject
		record.SubjectCategory = res.category
		record.AuthorizationEngine = res.engine
		record.PolicyLabel = res.policyLabel
		record.PolicyAdmissionID = res.policyAdmissionID
	}
	return record
}

// isOtherRegisteredAgent reports whether any candidate (the raw sub or the extracted principal) is
// the canonical UUID of a registered agent other than the target. Such a cross-agent subject is
// never eligible and never falls back to human delegation (ADR 045 decision 2b).
func (s *Service) isOtherRegisteredAgent(ctx context.Context, target id.AgentID, candidates ...string) (bool, error) {
	checked := make(map[id.AgentID]struct{}, len(candidates))
	for _, candidate := range candidates {
		agentID, err := id.ParseAgentID(candidate)
		if err != nil || agentID.String() != candidate || agentID == target {
			continue
		}
		if _, seen := checked[agentID]; seen {
			continue
		}
		checked[agentID] = struct{}{}
		if _, err := s.agents.Get(ctx, agentID); err != nil {
			if ports.IsNotFoundErr(err) {
				continue
			}
			return false, err
		}
		return true, nil
	}
	return false, nil
}
