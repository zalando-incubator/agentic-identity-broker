package tokenexchange

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwtclaims"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// GrantResolutionRequest is the input to the authoritative grant resolution shared by
// token exchange and AuthZEN access evaluation.
type GrantResolutionRequest struct {
	HTTP            policyenvelope.RequestAttributes
	Operation       string
	SubjectToken    string
	ClientAssertion string
	Resource        string
	GrantType       string
	Scope           string
	// ExpectedAgentID is an optional consistency anchor, compared after the agent is
	// loaded and before any grant is read. Exchange never sets it.
	ExpectedAgentID *id.AgentID
	// RequireCallingPeer rejects a client assertion without a non-blank sub, so every
	// finalized security context names the calling peer. Exchange never sets it.
	RequireCallingPeer bool
}

// ResolvedGrant is the outcome of a successful resolution: every invariant of exchange
// steps 2–9a holds. Resolution decrypts no credential, but Service is the full provider
// entity and still carries its encrypted client secret; only the GrantContext projection
// is credential-free.
type ResolvedGrant struct {
	SubjectCategory id.SubjectCategory
	// Principal is empty for an agent subject.
	GrantContext    *GrantContext
	PolicyDecision  PolicyDecisionRecord
	Principal       id.Principal
	Agent           *storage.Agent
	Service         *model.ThirdpartyOAuth2ProviderEntity
	ResourceURI     string
	Grant           *storage.UserGrant
	PermissionSets  map[id.PermissionSetID]*storage.PermissionSet
	Capabilities    capability.Definitions
	EffectiveScopes []string
	// Account is the linked service account read without credential columns; agent subjects only.
	Account *model.ServiceAccount
}

// GrantResolver verifies the subject and caller, authorizes the caller, resolves the
// resource and agent, and authorizes the requested service against the active grant.
// It has no provider-session dependency, so resolution never reads provider credentials.
type GrantResolver struct {
	callerPolicy         *CallerPolicy
	canonicalIDs         ServiceCanonicalIDReader
	jwtValidator         *JWTValidator
	celEvaluator         *CELEvaluator
	providerService      *thirdparty.ThirdpartyOAuth2ProviderService
	consentService       *consent.Service
	permissionSetService *permissionset.Service
	capabilities         capability.Resolver
	agentRepository      ports.AgentRepository
	agentSubject         agentSubjectReaders
	consentBaseURL       string
	// serviceScope names the resolved service's Virtual Service Scope on recoverable errors.
	serviceScope func(*model.ThirdpartyOAuth2ProviderEntity) string
}

// NewGrantResolver creates a resolver. consentBaseURL is the end-user public base used
// for consent recovery URLs.
func NewGrantResolver(
	jwtValidator *JWTValidator,
	celEvaluator *CELEvaluator,
	providerService *thirdparty.ThirdpartyOAuth2ProviderService,
	consentService *consent.Service,
	permissionSetService *permissionset.Service,
	agentRepository ports.AgentRepository,
	consentBaseURL string,
) (*GrantResolver, error) {
	if jwtValidator == nil {
		return nil, fmt.Errorf("jwtValidator cannot be nil")
	}
	if celEvaluator == nil {
		return nil, fmt.Errorf("celEvaluator cannot be nil")
	}
	if providerService == nil {
		return nil, fmt.Errorf("providerService cannot be nil")
	}
	if consentService == nil {
		return nil, fmt.Errorf("consentService cannot be nil")
	}
	if permissionSetService == nil {
		return nil, fmt.Errorf("permissionSetService cannot be nil")
	}
	if agentRepository == nil {
		return nil, fmt.Errorf("agentRepository cannot be nil")
	}
	return &GrantResolver{
		jwtValidator:         jwtValidator,
		celEvaluator:         celEvaluator,
		providerService:      providerService,
		consentService:       consentService,
		permissionSetService: permissionSetService,
		agentRepository:      agentRepository,
		consentBaseURL:       consentBaseURL,
	}, nil
}

// WithCapabilities sets the capability resolver. Grant coverage fails closed without it.
func (r *GrantResolver) WithCapabilities(capabilities capability.Resolver) *GrantResolver {
	r.capabilities = capabilities
	return r
}

// WithAgentSubject sets the readers of the agent-subject branch. The branch fails closed without them.
func (r *GrantResolver) WithAgentSubject(deps AgentSubjectDependencies) *GrantResolver {
	r.agentSubject = agentSubjectReaders{grants: deps.Grants, definitions: deps.Definitions, ceilings: deps.Ceilings, now: deps.Now}
	return r
}

// WithCallerPolicy selects caller authorization and its canonical-ID projection reader.
func (r *GrantResolver) WithCallerPolicy(policy *CallerPolicy, canonicalIDs ServiceCanonicalIDReader) *GrantResolver {
	r.callerPolicy = policy
	r.canonicalIDs = canonicalIDs
	return r
}

// Resolve runs exchange steps 2–9a. Every error is a *TokenExchangeError that carries the
// failing stage's diagnostic and the service and authorization references observed so far.
func (r *GrantResolver) Resolve(ctx context.Context, req GrantResolutionRequest) (resolved *ResolvedGrant, err error) {
	var serviceRef ServiceRef
	var service *model.ThirdpartyOAuth2ProviderEntity
	var agent *storage.Agent
	var resolvedPrincipal id.Principal
	var registeredAgentID id.AgentID
	var grant *storage.UserGrant
	var subjectCategory id.SubjectCategory
	var agentObserved agentSubjectObservation
	stage := StageSubjectValidation
	policy := r.callerPolicy
	if policy == nil {
		policy = &CallerPolicy{beforeResolution: NewCELCallerPolicy(r.celEvaluator)}
	}
	var subjectTokenClaims, clientAssertionClaims map[string]any
	var requestContext *CELRequestContext
	var decision PolicyDecisionRecord
	defer func() {
		// Only a resolved target permits the stage after resolution. Keep the original first
		// failure until that stage allows its release. A stage before resolution that did not
		// allow ends the request before the target is resolved.
		if policy.afterResolution != nil && !serviceRef.ID.IsZero() {
			if err == nil {
				stage = StageResourceResolution
				if r.canonicalIDs == nil {
					err = NewServerError("canonical service identifier reader is required").WithDiagnostic(NewDiagnostic(stage, DetailResourceRepositoryUnavailable))
				} else {
					resolved.GrantContext, err = projectGrantContext(ctx, resolved, r.canonicalIDs)
					if err != nil {
						err = NewServerErrorWithCause("failed to load canonical service identifiers", err).WithDiagnostic(NewDiagnostic(stage, DetailResourceRepositoryUnavailable))
					}
				}
			}
			var projection *GrantContext
			if err == nil {
				projection = resolved.GrantContext
			}
			var policyErr error
			decision, policyErr = policy.afterResolution.Authorize(ctx, CallerPolicyInput{
				Type: "token_exchange", Operation: req.Operation, SubjectCategory: subjectCategory, HTTP: req.HTTP,
				ClientClaims: clientAssertionClaims, SubjectClaims: subjectTokenClaims, Request: *requestContext,
				Service: service, Agent: agent, GrantContext: projection,
			})
			if policyErr != nil {
				err = policyErr
			}
		}
		if resolved != nil {
			resolved.PolicyDecision = decision
		}
		if err == nil {
			return
		}
		var tokenErr *TokenExchangeError
		if !errors.As(err, &tokenErr) {
			tokenErr = NewServerErrorWithCause("token exchange failed", err)
		}
		diagnostic := tokenErr.Diagnostic()
		if diagnostic.Detail() == DetailInternalUnclassified {
			diagnostic = NewDiagnostic(stage, DetailInternalUnclassified)
		}
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			diagnostic = NewDiagnostic(diagnostic.Stage(), DetailCallerCanceled)
		}
		if tokenErr.ErrorURI() != "" {
			if scope := r.eligibleServiceScope(ctx, agent, service); scope != "" {
				tokenErr = tokenErr.WithScope(scope)
			}
		}
		ref := authorizationRef(resolvedPrincipal, registeredAgentID, grant)
		if subjectCategory == id.SubjectCategoryAgent {
			ref = agentAuthorizationRef(registeredAgentID, agentObserved)
		}
		ref.SubjectCategory = subjectCategory
		err = tokenErr.WithObservation(diagnostic, serviceRef, ref).WithPolicyDecision(decision)
		resolved = nil
	}()

	// Step 2: Validate subject_token JWT
	subjectTokenJWT, err := r.jwtValidator.ValidateSubjectToken(ctx, req.SubjectToken)
	if err != nil {
		return nil, err
	}

	// Step 3: Validate client_assertion JWT
	stage = StageClientValidation
	clientAssertionJWT, err := r.jwtValidator.ValidateClientAssertion(ctx, req.ClientAssertion)
	if err != nil {
		return nil, err
	}
	if req.RequireCallingPeer {
		if callingPeer, ok := clientAssertionJWT.Subject(); !ok || strings.TrimSpace(callingPeer) == "" {
			return nil, NewInvalidClientError("client_assertion subject is required").
				WithDiagnostic(NewDiagnostic(stage, DetailClientInvalid))
		}
	}

	// Steps 4–5: classify the subject and resolve the principal and agent_id. A detected agent
	// subject takes the agent-subject branch after the agent is loaded; a detection failure is
	// terminal (ADR 20261218-132438-agent-subject-token-exchange decision 1).
	stage = StageIdentityResolution
	subjectTokenClaims = jwtclaims.FromToken(subjectTokenJWT)
	subjectCategory, principal, agentID, err := r.celEvaluator.ResolveSubject(subjectTokenClaims)

	// ADR 033 §3: finalize the request security context at the post-validation
	// token-exchange seam. The subject-token principal (Actor) and the validated
	// client_assertion subject (CallingPeer) are both known here. Finalizing before
	// the authorization decision guarantees a denied exchange still carries
	// actor/calling_peer on the security-sensitive failure audit path. An agent subject
	// finalizes with the anonymous actor, so the agent UUID never becomes a principal.
	if subjectCategory == id.SubjectCategoryAgent {
		callingPeer, _ := clientAssertionJWT.Subject()
		_, _ = security.FinalizeCaptureHolder(ctx, "", callingPeer)
	} else if principal != "" {
		resolvedPrincipal = principal
		callingPeer, _ := clientAssertionJWT.Subject()
		_, _ = security.FinalizeCaptureHolder(ctx, principal, callingPeer)
	}
	if err != nil {
		var tokenErr *TokenExchangeError
		if subjectCategory == id.SubjectCategoryAgent && errors.As(err, &tokenErr) && tokenErr.Diagnostic().Detail() == DetailAgentMissing {
			// The configured agent resolver found no registered agent, for example one removed
			// meanwhile: the same denial as for an extracted UUID that names no agent.
			return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailAgentMissing).WithCause(err)
		}
		return nil, err
	}

	// Step 6: Run the caller-policy stage that authorizes before resolution
	stage = StageClientAuthorization
	clientAssertionClaims = jwtclaims.FromToken(clientAssertionJWT)
	requestContext = &CELRequestContext{
		Resource:  req.Resource,
		GrantType: req.GrantType,
		Scope:     req.Scope,
		Principal: principal,
		AgentID:   agentID,
	}
	decision, err = policy.authorizeBeforeResolution(ctx, CallerPolicyInput{Type: "token_exchange", Operation: req.Operation, HTTP: req.HTTP, ClientClaims: clientAssertionClaims, SubjectClaims: subjectTokenClaims, Request: *requestContext})
	if err != nil {
		return nil, err
	}

	// Step 7: Normalize resource URI
	normalizedResource := Normalize(req.Resource)

	// Step 8: Lookup service by resource URI
	stage = StageResourceResolution
	service, err = r.providerService.FindByProtectedResource(ctx, normalizedResource)
	if err != nil {
		if IsTokenExchangeError(err) {
			// InvalidTarget error from repository
			return nil, err
		}
		return nil, NewServerErrorWithCause("failed to lookup service by resource URI", err).WithDiagnostic(NewDiagnostic(stage, DetailResourceRepositoryUnavailable))
	}
	serviceRef = ServiceRef{ID: service.ID}

	// Step 9: Verify user has granted agent access to service (T059-T065)
	// CRITICAL (T078): Grant verification MUST occur BEFORE session check
	// This prevents information leakage: if grant is missing, return access_denied (no permission).
	// Only if grant exists but session is missing do we return invalid_grant (no session).
	//
	// T060 (Feature 021): agentID is the broker-internal agent UUID (resolved by CEL).
	// Parse it as UUID and look up by primary key — no GetByClientID needed.
	stage = StageIdentityResolution
	parsedAgentID, parseErr := id.ParseAgentID(agentID)
	if parseErr != nil {
		return nil, NewServerErrorWithCause("agent identity configuration is invalid", parseErr).WithDiagnostic(NewDiagnostic(stage, DetailAgentInvalid))
	}
	agent, err = r.agentRepository.Get(ctx, parsedAgentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) && subjectCategory == id.SubjectCategoryAgent {
			// An agent subject naming no registered agent, for example one deleted meanwhile, is
			// denied, so a gateway never takes the removal for a transient failure.
			return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailAgentMissing).WithCause(err)
		}
		if errors.Is(err, ports.ErrNotFound) {
			return nil, NewServerErrorWithCause("agent is not configured", err).WithDiagnostic(NewDiagnostic(stage, DetailAgentMissing))
		}
		return nil, NewServerErrorWithCause("failed to lookup agent", err).WithDiagnostic(NewDiagnostic(stage, DetailAgentRepositoryUnavailable))
	}
	registeredAgentID = agent.ID
	if req.ExpectedAgentID != nil && *req.ExpectedAgentID != agent.ID {
		return nil, NewInvalidRequestError("context.agent does not match the agent resolved from the subject token").
			WithCause(ErrAgentAnchorMismatch).WithDiagnostic(NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
	}
	if subjectCategory == id.SubjectCategoryAgent {
		stage = StageGrantAuthorization
		return r.resolveAgentSubject(ctx, agent, service, normalizedResource, &agentObserved)
	}

	// T061-T065: Delegate grant verification to ConsentService using internal agent UUID
	stage = StageGrantAuthorization
	grantCtx, grantSpan := otel.Tracer("tokenexchange").Start(ctx, "tokenexchange.verify_agent_access",
		trace.WithSpanKind(trace.SpanKindInternal))
	grant, err = r.consentService.VerifyAgentAccess(grantCtx, principal, agent.ID)
	if err != nil && !errors.Is(err, consent.ErrAgentAccessDenied) && !errors.Is(err, consent.ErrGrantExpired) &&
		(ctx.Err() == nil || !errors.Is(err, ctx.Err())) {
		grantSpan.SetAttributes(attribute.String("error.type", string(DetailGrantRepositoryUnavailable)))
		grantSpan.SetStatus(codes.Error, "grant verification failed")
	}
	grantSpan.End()
	if err != nil {
		if errors.Is(err, consent.ErrAgentAccessDenied) {
			return nil, NewAccessDeniedError("user has not granted permission for this agent to access the requested service").
				WithCause(err).WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(stage, DetailGrantMissing))
		}
		if errors.Is(err, consent.ErrGrantExpired) {
			return nil, NewAccessDeniedError("user grant has expired").WithCause(err).
				WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(stage, DetailGrantExpired))
		}
		return nil, NewServerErrorWithCause("failed to verify user grant", err).WithDiagnostic(NewDiagnostic(stage, DetailGrantRepositoryUnavailable))
	}

	// Step 9a: Authorize the requested service against the grant (FR-010, SR-007).
	// Fail closed for every agent: the grant must cover the requested service before any
	// session lookup or credential decryption. Agents that declare neither PermissionSets
	// nor ServiceRequirements are not exempt.
	if len(grant.GrantedPermissionSets) == 0 {
		return nil, NewAccessDeniedError("grant has no permission set entries; re-consent required").
			WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(stage, DetailGrantEmpty))
	}
	effectiveScopes, psIndex, defs, coverageDetail, err := r.resolveGrantCoverage(ctx, grant, agent, service.ID)
	if err != nil {
		return nil, err
	}
	if coverageDetail != DetailNone {
		return nil, NewAccessDeniedError("service is not authorized by the grant; re-consent required").
			WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(stage, coverageDetail))
	}

	return &ResolvedGrant{
		SubjectCategory: id.SubjectCategoryHuman,
		Principal:       principal,
		Agent:           agent,
		Service:         service,
		ResourceURI:     normalizedResource,
		Grant:           grant,
		PermissionSets:  psIndex,
		Capabilities:    defs,
		EffectiveScopes: effectiveScopes[service.ID],
	}, nil
}

// eligibleServiceScope names the service's Virtual Service Scope only when the agent may request
// it, so a client is never pointed at a scope its authorization request would be refused for.
// A failed eligibility lookup omits the scope; it is a recovery hint, not a decision.
func (r *GrantResolver) eligibleServiceScope(ctx context.Context, agent *storage.Agent, service *model.ThirdpartyOAuth2ProviderEntity) string {
	if r.serviceScope == nil || agent == nil || service == nil {
		return ""
	}
	eligible, err := servicescope.EligibleServices(ctx, r.permissionSetService, r.capabilities, agent)
	if err != nil || !eligible[service.ID] {
		return ""
	}
	return r.serviceScope(service)
}

// ConsentURL returns the end-user consent page for the agent.
func (r *GrantResolver) ConsentURL(agentID id.AgentID) string {
	return r.agentConsentURL(agentID)
}

func (r *GrantResolver) agentConsentURL(agentID id.AgentID) string {
	return strings.TrimRight(r.consentBaseURL, "/") + "/agents/" + agentID.String()
}

func authorizationRef(principal id.Principal, agentID id.AgentID, grant *storage.UserGrant) AuthorizationRef {
	ref := AuthorizationRef{Principal: principal, AgentID: agentID}
	if grant == nil {
		return ref
	}
	ref.GrantID = grant.ID
	ref.GrantUpdatedAt = grant.UpdatedAt
	if grant.ValidUntil != nil {
		ref.GrantValidUntil = *grant.ValidUntil
		ref.GrantHasValidUntil = true
	}
	return ref
}

// agentAuthorizationRef is the observation of an agent subject: the agent, its grant revision and
// the linked account once read, and never a principal.
func agentAuthorizationRef(agentID id.AgentID, observed agentSubjectObservation) AuthorizationRef {
	ref := authorizationRef("", agentID, observed.grant)
	if observed.grant != nil {
		ref.GrantVersion = observed.grant.Version
	}
	ref.ServiceAccountID = observed.accountID
	return ref
}

// resolveGrantCoverage resolves the grant's permission sets and capability definitions and
// applies the shared servicescope coverage rule for the requested service (FR-011, FR-012).
// A permission set or capability the agent no longer declares, and a granted capability its set
// no longer includes or that has no definition, fail closed. Structural failures return an
// error; coverage failures return their diagnostic detail.
func (r *GrantResolver) resolveGrantCoverage(
	ctx context.Context,
	grant *storage.UserGrant,
	agent *storage.Agent,
	requestedServiceID id.ServiceID,
) (map[id.ServiceID][]string, map[id.PermissionSetID]*storage.PermissionSet, capability.Definitions, FailureDetail, error) {
	undeclared := func(capabilityID id.CapabilityID) error {
		return NewAccessDeniedError("grant references a permission set not declared by the agent; re-consent required").
			WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantPermissionSetUndeclared).WithCapability(capabilityID))
	}
	missing := func(capabilityID id.CapabilityID) error {
		return NewAccessDeniedError("grant references a missing permission set; re-consent required").
			WithErrorURI(r.agentConsentURL(agent.ID)).WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantPermissionSetMissing).WithCapability(capabilityID))
	}
	if servicescope.UndeclaredPermissionSet(agent, grant.GrantedPermissionSets, nil) {
		return nil, nil, nil, DetailNone, undeclared(id.CapabilityID{})
	}

	psIDs := make([]id.PermissionSetID, len(grant.GrantedPermissionSets))
	for i, entry := range grant.GrantedPermissionSets {
		psIDs[i] = entry.PermissionSetID
	}
	resolvedSets, err := r.permissionSetService.GetByIDs(ctx, psIDs)
	if err != nil {
		return nil, nil, nil, DetailNone, NewServerErrorWithCause("failed to resolve permission sets", err).WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	psIndex := make(map[id.PermissionSetID]*storage.PermissionSet, len(resolvedSets))
	for _, ps := range resolvedSets {
		psIndex[ps.ID] = ps
	}
	if capabilityID, found := servicescope.FirstUndeclaredCapability(agent, grant.GrantedPermissionSets, psIndex); found {
		return nil, nil, nil, DetailNone, undeclared(capabilityID)
	}
	defs, err := capability.Resolve(ctx, r.capabilities, capability.ReferencedIDs(resolvedSets, grant.GrantedPermissionSets))
	if err != nil {
		return nil, nil, nil, DetailNone, NewServerErrorWithCause("failed to resolve capabilities", err).WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	if capabilityID, stale := servicescope.FirstStaleCapability(grant.GrantedPermissionSets, psIndex, defs); stale {
		return nil, nil, nil, DetailNone, missing(capabilityID)
	}

	effectiveScopes := make(map[id.ServiceID][]string)
	for _, entry := range grant.GrantedPermissionSets {
		for _, serviceID := range capability.IncludedServices(entry.GrantedCapabilityIDs, defs) {
			if _, seen := effectiveScopes[serviceID]; seen {
				continue
			}
			if coverage := servicescope.Cover(agent, grant.GrantedPermissionSets, psIndex, defs, serviceID); coverage.Failure == servicescope.CoverageSatisfied {
				effectiveScopes[serviceID] = coverage.EffectiveScopes
			}
		}
	}

	switch servicescope.Cover(agent, grant.GrantedPermissionSets, psIndex, defs, requestedServiceID).Failure {
	case servicescope.CoverageSatisfied:
		return effectiveScopes, psIndex, defs, DetailNone, nil
	case servicescope.CoveragePermissionSetMissing:
		return nil, nil, nil, DetailNone, missing(id.CapabilityID{})
	case servicescope.CoverageServiceOmitted:
		return effectiveScopes, psIndex, defs, DetailGrantServiceOmitted, nil
	case servicescope.CoverageServiceRequirementExcluded:
		return effectiveScopes, psIndex, defs, DetailGrantServiceRequirementExcluded, nil
	default:
		return effectiveScopes, psIndex, defs, DetailGrantScopeIntersectionEmpty, nil
	}
}
