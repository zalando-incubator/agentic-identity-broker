package tokenexchange

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// AuthZEN Access Evaluation request values this broker accepts.
const (
	AuthZENSubjectTypeJWT        = "urn:ietf:params:oauth:token-type:jwt" // #nosec G101 -- RFC-defined token type URI, not a credential.
	AuthZENActionTokenExchange   = TokenExchangeGrantType
	AuthZENResourceTypeProtected = "protected_resource"
	MaxGrantContextAgeSeconds    = 60
)

// AccessEvaluationRequest is a decoded AuthZEN Access Evaluation request. The bearer client
// assertion is passed separately and never travels in the body.
type AccessEvaluationRequest struct {
	SubjectType  string
	SubjectID    string
	ActionName   string
	ResourceType string
	ResourceID   string
	// AgentAnchor is the raw context.agent value; nil when absent.
	AgentAnchor *string
}

// GrantContext is the credential-free projection of an authorized resolved (FR-007,
// FR-008). Optional members are omitted when unset, never null or synthesized.
type GrantContext struct {
	SubjectCategory id.SubjectCategory `json:"subject_category"`
	// Subject is set for a human subject only; an agent permit names the agent as Agent.
	Subject        *GrantSubject        `json:"subject,omitempty"`
	Agent          GrantEntityRef       `json:"agent"`
	Resource       GrantResource        `json:"resource"`
	Grant          GrantDetails         `json:"grant"`
	PermissionSets []GrantPermissionSet `json:"permission_sets"`
	// GrantedCapabilities holds one reference per granted capability across all granted sets,
	// de-duplicated and sorted by canonical ID, without set attribution (FR-014).
	GrantedCapabilities []GrantEntityRef `json:"granted_capabilities"`
}

type GrantSubject struct {
	ID string `json:"id"`
}

type GrantEntityRef struct {
	ID          string `json:"id"`
	CanonicalID string `json:"canonical_id,omitempty"`
}

type GrantResource struct {
	ServiceID   string   `json:"service_id"`
	CanonicalID string   `json:"canonical_id,omitempty"`
	ResourceURI string   `json:"resource_uri"`
	Scopes      []string `json:"scopes"`
}

type GrantDetails struct {
	ID string `json:"id"`
	// Version is the Grant Revision version; set on agent permits only.
	Version    *int64 `json:"version,omitempty"`
	UpdatedAt  string `json:"updated_at"`
	ValidUntil string `json:"valid_until,omitempty"`
}

type GrantPermissionSet struct {
	ID          string         `json:"id"`
	CanonicalID string         `json:"canonical_id,omitempty"`
	Services    []GrantService `json:"services"`
}

type GrantService struct {
	ID          string   `json:"id"`
	CanonicalID string   `json:"canonical_id,omitempty"`
	Scopes      []string `json:"scopes"`
}

// DecisionKind classifies an evaluation outcome.
type DecisionKind int

const (
	DecisionPermit DecisionKind = iota + 1
	DecisionDeny
	DecisionRequestFailure
)

// GrantDecision is the outcome of an access evaluation.
//
// A Permit carries Context and MaxAge. A Deny carries an allowlisted grant Detail and the
// consent URL. A RequestFailure carries the HTTP Status. Diagnostic, Service and
// Authorization are the credential-free observation for audit.
type GrantDecision struct {
	Kind          DecisionKind
	Context       *GrantContext
	MaxAge        int
	Detail        FailureDetail
	ConsentURL    string
	Status        int
	Diagnostic    Diagnostic
	Service       ServiceRef
	Authorization AuthorizationRef
}

// ServiceCanonicalIDReader batch-loads canonical service IDs.
type ServiceCanonicalIDReader interface {
	CanonicalIDs(ctx context.Context, ids []id.ServiceID) (map[id.ServiceID]string, error)
}

// AccessEvaluationService answers AuthZEN access evaluations with the authoritative
// grant resolution shared with token exchange. It reads no provider session.
type AccessEvaluationService struct {
	resolver     *GrantResolver
	canonicalIDs ServiceCanonicalIDReader
	now          func() time.Time
}

// NewAccessEvaluationService creates the evaluation service.
func NewAccessEvaluationService(resolver *GrantResolver, canonicalIDs ServiceCanonicalIDReader) (*AccessEvaluationService, error) {
	if resolver == nil {
		return nil, fmt.Errorf("resolver cannot be nil")
	}
	if canonicalIDs == nil {
		return nil, fmt.Errorf("canonicalIDs cannot be nil")
	}
	return &AccessEvaluationService{resolver: resolver, canonicalIDs: canonicalIDs, now: time.Now}, nil
}

var consentDenialDetails = map[FailureDetail]bool{
	DetailGrantMissing:                    true,
	DetailGrantExpired:                    true,
	DetailGrantEmpty:                      true,
	DetailGrantPermissionSetUndeclared:    true,
	DetailGrantPermissionSetMissing:       true,
	DetailGrantServiceOmitted:             true,
	DetailGrantServiceDefinitionMissing:   true,
	DetailGrantServiceRequirementExcluded: true,
	DetailGrantScopeIntersectionEmpty:     true,
}

// agentSubjectDenialDetails are the details an agent-subject denial can carry. They are reported
// as decisions without a consent URL.
var agentSubjectDenialDetails = map[FailureDetail]bool{
	DetailAgentMissing:                    true,
	DetailGrantMissing:                    true,
	DetailGrantExpired:                    true,
	DetailGrantStale:                      true,
	DetailGrantEmpty:                      true,
	DetailGrantServiceOmitted:             true,
	DetailGrantServiceDefinitionMissing:   true,
	DetailGrantServiceRequirementExcluded: true,
	DetailGrantScopeIntersectionEmpty:     true,
	DetailAccountLinkMissing:              true,
	DetailAccountCeilingExceeded:          true,
	DetailAccountKindUnsupported:          true,
}

// IsAgentSubjectDenialDetail reports whether detail is one that an evaluation of an agent
// subject reports as a decision without a consent URL.
func IsAgentSubjectDenialDetail(detail FailureDetail) bool {
	return agentSubjectDenialDetails[detail]
}

// IsConsentDenialDetail reports whether detail is one of the nine grant-authorization
// details that an evaluation reports as a decision instead of an error.
func IsConsentDenialDetail(detail FailureDetail) bool {
	return consentDenialDetails[detail]
}

// Evaluate validates the request, resolves the resolved and classifies the result.
func (s *AccessEvaluationService) Evaluate(ctx context.Context, req AccessEvaluationRequest, clientAssertion string) GrantDecision {
	anchor, err := validateEvaluationRequest(req)
	if err != nil {
		return requestFailure(err)
	}
	if ctx.Err() != nil {
		return requestFailure(NewServerErrorWithCause("access evaluation canceled", ctx.Err()).
			WithDiagnostic(NewDiagnostic(StageRequestValidation, DetailCallerCanceled)))
	}
	resolved, err := s.resolver.Resolve(ctx, GrantResolutionRequest{
		SubjectToken:    req.SubjectID,
		ClientAssertion: clientAssertion,
		Resource:        req.ResourceID,
		GrantType:       TokenExchangeGrantType,
		Scope:           "",
		ExpectedAgentID: anchor,
		// ADR 048 §6: permits and caller-policy denials carry both identities.
		RequireCallingPeer: true,
	})
	if err != nil {
		return s.classify(err)
	}

	grantRef := authorizationRef(resolved.Principal, resolved.Agent.ID, resolved.Grant)
	if resolved.SubjectCategory == id.SubjectCategoryAgent {
		grantRef = agentAuthorizationRef(resolved.Agent.ID, agentSubjectObservation{grant: resolved.Grant, accountID: resolved.Account.ID})
	}
	grantRef.SubjectCategory = resolved.SubjectCategory
	serviceRef := ServiceRef{ID: resolved.Service.ID}
	if _, expired := s.maxAge(resolved.Grant); expired {
		return s.grantExpired(resolved, serviceRef, grantRef)
	}

	grantContextContext, err := s.project(ctx, resolved)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return s.classify(NewServerErrorWithCause("access evaluation canceled", err).
				WithObservation(NewDiagnostic(StageResourceResolution, DetailCallerCanceled), serviceRef, grantRef))
		}
		return s.classify(NewServerErrorWithCause("failed to load canonical service identifiers", err).
			WithObservation(NewDiagnostic(StageResourceResolution, DetailResourceRepositoryUnavailable), serviceRef, grantRef))
	}
	// The canonical-ID lookup takes time; freshness is computed after it so a permit
	// never outlives the grant.
	maxAge, expired := s.maxAge(resolved.Grant)
	if expired {
		return s.grantExpired(resolved, serviceRef, grantRef)
	}
	return GrantDecision{
		Kind:          DecisionPermit,
		Context:       grantContextContext,
		MaxAge:        maxAge,
		Diagnostic:    SuccessDiagnostic(ExchangeThirdParty),
		Service:       serviceRef,
		Authorization: grantRef,
	}
}

// maxAge returns the permit freshness bound, min(60, whole seconds until grant expiry),
// and whether the grant has already expired.
func (s *AccessEvaluationService) maxAge(grant *storage.UserGrant) (int, bool) {
	if grant.ValidUntil == nil {
		return MaxGrantContextAgeSeconds, false
	}
	remaining := grant.ValidUntil.Sub(s.now())
	if remaining <= 0 {
		return 0, true
	}
	return min(int(remaining/time.Second), MaxGrantContextAgeSeconds), false
}

func (s *AccessEvaluationService) grantExpired(resolved *ResolvedGrant, serviceRef ServiceRef, grantRef AuthorizationRef) GrantDecision {
	if resolved.SubjectCategory == id.SubjectCategoryAgent {
		return s.classify(agentSubjectDenial(StageGrantAuthorization, agentDenialGrantExpired, DetailGrantExpired).
			WithObservation(NewDiagnosticFor(id.SubjectCategoryAgent, StageGrantAuthorization, DetailGrantExpired), serviceRef, grantRef))
	}
	return s.classify(NewAccessDeniedError("user grant has expired").
		WithErrorURI(s.resolver.ConsentURL(resolved.Agent.ID)).
		WithObservation(NewDiagnostic(StageGrantAuthorization, DetailGrantExpired), serviceRef, grantRef))
}

func validateEvaluationRequest(req AccessEvaluationRequest) (*id.AgentID, error) {
	malformed := func(description string) error {
		return NewInvalidRequestError(description).WithDiagnostic(NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
	}
	if req.SubjectType != AuthZENSubjectTypeJWT {
		return nil, malformed("unsupported subject type")
	}
	if req.SubjectID == "" {
		return nil, malformed("subject id is required")
	}
	if req.ActionName != AuthZENActionTokenExchange {
		return nil, malformed("unsupported action")
	}
	if req.ResourceType != AuthZENResourceTypeProtected {
		return nil, malformed("unsupported resource type")
	}
	if _, err := NewResourceURI(req.ResourceID); err != nil {
		return nil, malformed("resource id must be an absolute URI")
	}
	if req.AgentAnchor == nil {
		return nil, nil
	}
	anchor, err := id.ParseAgentID(*req.AgentAnchor)
	if err != nil {
		return nil, malformed("context.agent must be an agent UUID")
	}
	return &anchor, nil
}

func requestFailure(err error) GrantDecision {
	var tokenErr *TokenExchangeError
	if !errors.As(err, &tokenErr) {
		tokenErr = NewServerErrorWithCause("access evaluation failed", err).WithDiagnostic(NewDiagnostic(StageExchangeRouting, DetailInternalUnclassified))
	}
	return GrantDecision{Kind: DecisionRequestFailure, Status: evaluationStatus(tokenErr),
		Diagnostic: tokenErr.Diagnostic(), Service: tokenErr.Service(), Authorization: tokenErr.Authorization()}
}

func (s *AccessEvaluationService) classify(err error) GrantDecision {
	var tokenErr *TokenExchangeError
	if !errors.As(err, &tokenErr) {
		return requestFailure(err)
	}
	diagnostic := tokenErr.Diagnostic()
	if tokenErr.Authorization().SubjectCategory == id.SubjectCategoryAgent {
		// The allowlist holds only agent-subject denials; agent_missing reports the identity stage.
		if tokenErr.Code() == "access_denied" && IsAgentSubjectDenialDetail(diagnostic.Detail()) {
			detail := diagnostic.Detail()
			if detail == DetailAgentMissing {
				// A removed agent has no grant either; the wire code stays within End-User API 2.5.0.
				detail = DetailGrantMissing
			}
			return GrantDecision{
				Kind:          DecisionDeny,
				Detail:        detail,
				Diagnostic:    diagnostic,
				Service:       tokenErr.Service(),
				Authorization: tokenErr.Authorization(),
			}
		}
		return requestFailure(tokenErr)
	}
	if tokenErr.Code() == "access_denied" && diagnostic.Stage() == StageGrantAuthorization && IsConsentDenialDetail(diagnostic.Detail()) {
		return GrantDecision{
			Kind:          DecisionDeny,
			Detail:        diagnostic.Detail(),
			ConsentURL:    s.resolver.ConsentURL(tokenErr.Authorization().AgentID),
			Diagnostic:    diagnostic,
			Service:       tokenErr.Service(),
			Authorization: tokenErr.Authorization(),
		}
	}
	return requestFailure(tokenErr)
}

// evaluationStatus maps a non-denial failure to its AuthZEN HTTP status (research R6).
func evaluationStatus(err *TokenExchangeError) int {
	switch err.Code() {
	case "invalid_request", "invalid_grant", "invalid_target":
		return 400
	case "invalid_client":
		return 401
	case "access_denied":
		switch err.Diagnostic().Detail() {
		case DetailClientPolicyDenied:
			return 403
		default:
		}
	}
	return 500
}

func (s *AccessEvaluationService) project(ctx context.Context, d *ResolvedGrant) (*GrantContext, error) {
	serviceIDs := make([]id.ServiceID, 0)
	seen := make(map[id.ServiceID]bool)
	for _, entry := range d.Grant.GrantedPermissionSets {
		for _, svcID := range capability.IncludedServices(entry.GrantedCapabilityIDs, d.Capabilities) {
			if !seen[svcID] {
				seen[svcID] = true
				serviceIDs = append(serviceIDs, svcID)
			}
		}
	}
	canonicalIDs, err := s.canonicalIDs.CanonicalIDs(ctx, serviceIDs)
	if err != nil {
		return nil, err
	}
	// The resolved service keeps the canonical ID read during resolution, even when unset,
	// so a concurrent rename cannot give one UUID two names in the same permit.
	canonicalID := func(svcID id.ServiceID) string {
		if svcID == d.Service.ID {
			return deref(d.Service.CanonicalID)
		}
		return canonicalIDs[svcID]
	}

	result := &GrantContext{
		SubjectCategory: d.SubjectCategory,
		Agent:           GrantEntityRef{ID: d.Agent.ID.String(), CanonicalID: deref(d.Agent.CanonicalID)},
		Resource: GrantResource{
			ServiceID:   d.Service.ID.String(),
			CanonicalID: deref(d.Service.CanonicalID),
			ResourceURI: d.ResourceURI,
			Scopes:      sortedCopy(d.EffectiveScopes),
		},
		Grant: GrantDetails{
			ID:        d.Grant.ID.String(),
			UpdatedAt: d.Grant.UpdatedAt.UTC().Format(time.RFC3339Nano),
		},
		PermissionSets:      make([]GrantPermissionSet, 0, len(d.Grant.GrantedPermissionSets)),
		GrantedCapabilities: grantedCapabilityRefs(d.Grant.GrantedPermissionSets, d.Capabilities),
	}
	if d.SubjectCategory == id.SubjectCategoryAgent {
		version := d.Grant.Version
		result.Grant.Version = &version
	} else {
		result.Subject = &GrantSubject{ID: string(d.Principal)}
	}
	if d.Grant.ValidUntil != nil {
		result.Grant.ValidUntil = d.Grant.ValidUntil.UTC().Format(time.RFC3339Nano)
	}
	for _, entry := range d.Grant.GrantedPermissionSets {
		ps := d.PermissionSets[entry.PermissionSetID]
		included := capability.IncludedServices(entry.GrantedCapabilityIDs, d.Capabilities)
		projected := GrantPermissionSet{
			ID:       entry.PermissionSetID.String(),
			Services: make([]GrantService, 0, len(included)),
		}
		if ps != nil {
			projected.CanonicalID = deref(ps.CanonicalID)
		}
		contributions := make(map[id.ServiceID][]string)
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			for _, ss := range d.Capabilities[capabilityID].ServiceScopes {
				contributions[ss.ServiceID] = append(contributions[ss.ServiceID], ss.Scopes...)
			}
		}
		for _, svcID := range included {
			projected.Services = append(projected.Services, GrantService{
				ID:          svcID.String(),
				CanonicalID: canonicalID(svcID),
				Scopes:      sortedCopy(contributions[svcID]),
			})
		}
		result.PermissionSets = append(result.PermissionSets, projected)
	}
	return result, nil
}

// grantedCapabilityRefs returns one reference per granted capability, de-duplicated by ID
// and sorted bytewise by canonical ID.
func grantedCapabilityRefs(entries []storage.GrantedPermissionSetEntry, defs capability.Definitions) []GrantEntityRef {
	refs := make([]GrantEntityRef, 0)
	seen := make(map[id.CapabilityID]bool)
	for _, entry := range entries {
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if seen[capabilityID] {
				continue
			}
			seen[capabilityID] = true
			refs = append(refs, GrantEntityRef{ID: capabilityID.String(), CanonicalID: defs[capabilityID].CanonicalID})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].CanonicalID < refs[j].CanonicalID })
	return refs
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func sortedCopy(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
