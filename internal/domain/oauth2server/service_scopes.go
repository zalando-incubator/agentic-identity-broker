package oauth2server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/ory/fosite"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
)

const descriptionServiceScopeNotPermitted = "requested service scope is not permitted"

// WithServiceScopes enables Virtual Service Scopes (ADR 20261106-141214-virtual-service-scopes):
// they bypass the per-client allow-list, are checked by the authorization service before a code
// is issued, and are checked again on refresh only when the request names them.
func (p *Provider) WithServiceScopes(resolver *servicescope.Resolver, evaluator *servicescope.Evaluator) *Provider {
	p.serviceScopes = resolver
	p.serviceEvaluator = evaluator
	publicURL := resolver.PublicURL()
	p.config.ScopeStrategy = func(allowedScopes []string, scope string) bool {
		return servicescope.IsBrokerScope(scope, publicURL) || oauth2.IsScopeAllowed(allowedScopes, scope)
	}
	return p
}

// isBrokerScope reports whether the configured public URL marks scope as a broker scope.
func (p *Provider) isBrokerScope(scope string) bool {
	return p.serviceScopes != nil && servicescope.IsBrokerScope(scope, p.serviceScopes.PublicURL())
}

// rejectMalformedServiceScopes fails closed on a broker scope that is not a Virtual Service Scope.
func (p *Provider) rejectMalformedServiceScopes(scopes fosite.Arguments) error {
	for _, scope := range scopes {
		if !p.isBrokerScope(scope) {
			continue
		}
		if _, kind := servicescope.Parse(scope, p.serviceScopes.PublicURL()); kind != servicescope.KindVirtual {
			return fosite.ErrInvalidScope.WithHint(descriptionServiceScopeNotPermitted)
		}
	}
	return nil
}

// narrowRefreshScope grants the requested subset of the refresh token's scope to the new access
// token; fosite itself always re-grants the full original scope. Any requested scope outside it
// is widening and is refused before the refresh token is rotated (FR-012). The successor refresh
// token keeps the original scope (RFC 6749 §6), so a later refresh can ask for it again.
func narrowRefreshScope(req *fosite.AccessRequest, scope string) error {
	requested := fosite.Arguments(oauth2.SplitScope(scope))
	if len(requested) == 0 {
		return nil
	}
	current := req.GetGrantedScopes()
	var narrowed fosite.Arguments
	for _, value := range requested {
		if !slices.Contains(current, value) {
			return NewRFC6749Error("invalid_scope", "scope "+value+" requires interactive authorization", http.StatusBadRequest, ErrInvalidScope)
		}
		if !slices.Contains(narrowed, value) {
			narrowed = append(narrowed, value)
		}
	}
	req.GrantedScope = narrowed
	return nil
}

// checkRequestedServiceScopes checks the Virtual Service Scopes a refresh request names against
// current identity, eligibility, grant coverage and verified usability. A refresh that names
// none performs no service check: token exchange checks the service on every call. It runs after
// fosite validation and before rotation, so every refusal leaves the refresh token unconsumed.
func (p *Provider) checkRequestedServiceScopes(ctx context.Context, req *fosite.AccessRequest, scope string) error {
	var named []string
	for _, value := range oauth2.SplitScope(scope) {
		if p.isBrokerScope(value) && !slices.Contains(named, value) {
			named = append(named, value)
		}
	}
	if len(named) == 0 {
		return nil
	}
	holder, ok := req.GetClient().(agentHolder)
	if !ok || p.serviceEvaluator == nil {
		return fosite.ErrServerError.WithDebug("service scope check unavailable")
	}
	agent := holder.getAgent()
	principal := id.Principal(req.GetSession().GetSubject())

	// unattributed names the only requested scope; with several, the failing one is unknown.
	unattributed := ""
	if len(named) == 1 {
		unattributed = named[0]
	}
	refuse := func(scope string, serviceID id.ServiceID, reason refreshScopeReason) error {
		attrs := []any{"event", "oauth2_server.service.recheck_failed", "agent_id", agent.ID, "principal", principal}
		if !serviceID.IsZero() {
			attrs = append(attrs, "service_id", serviceID)
		}
		attrs = append(attrs, "reason", reason, "error_kind", refreshScopeDefinitive)
		p.logger.WarnContext(ctx, "refresh service recheck failed", attrs...)
		if scope == "" {
			return NewRFC6749Error("invalid_scope", "requested service scopes are no longer satisfied; interactive authorization required", http.StatusBadRequest, ErrInvalidScope)
		}
		return NewRFC6749Error("invalid_scope", "scope "+scope+" is no longer satisfied; interactive authorization required", http.StatusBadRequest, ErrInvalidScope)
	}
	transient := func(reason refreshScopeReason) error {
		p.logger.ErrorContext(ctx, "refresh service recheck failed", "event", "oauth2_server.service.recheck_failed",
			"agent_id", agent.ID, "principal", principal, "reason", reason, "error_kind", refreshScopeTransient)
		return NewRFC6749Error("server_error", "requested service usability cannot be verified", http.StatusInternalServerError, ErrServerError)
	}

	requested, err := p.serviceScopes.Resolve(ctx, strings.Join(named, " "), agent, nil)
	if err != nil {
		if servicescope.IsPermissionFailure(err) {
			return refuse(unattributed, id.ServiceID{}, refreshScopeServiceUnresolved)
		}
		return transient(refreshScopeServiceLookupFailed)
	}
	scopesByService := map[id.ServiceID]string{}
	for _, value := range named {
		if serviceID, ok := requested.Bindings[value]; ok {
			if _, seen := scopesByService[serviceID]; !seen {
				scopesByService[serviceID] = value
			}
		}
	}
	grant, err := p.fositeStorage.verifier.VerifyAgentAccess(ctx, principal, agent.ID)
	if errors.Is(err, consent.ErrAgentAccessDenied) || errors.Is(err, consent.ErrGrantExpired) {
		return refuse(unattributed, id.ServiceID{}, refreshScopeGrantUnavailable)
	}
	if err != nil {
		return transient(refreshScopeGrantLookupFailed)
	}
	if servicescope.UndeclaredPermissionSet(agent, grant.GrantedPermissionSets, nil) {
		return refuse(unattributed, id.ServiceID{}, refreshScopePermissionSetUndeclared)
	}
	outcomes, err := p.serviceEvaluator.Evaluate(ctx, principal, agent, grant.GrantedPermissionSets, requested.ServiceIDs())
	if err != nil {
		return transient(refreshScopePermissionSetLookupFailed)
	}
	if servicescope.AnyTransient(outcomes) {
		return transient(refreshScopeReason(servicescope.OutcomeReasonUnverifiableTransient))
	}
	for _, outcome := range outcomes {
		if !outcome.Satisfied {
			return refuse(scopesByService[outcome.ServiceID], outcome.ServiceID, refreshScopeReason(outcome.Reason()))
		}
	}
	return nil
}

type refreshScopeReason string
type refreshScopeErrorKind string

const (
	refreshScopeServiceUnresolved         refreshScopeReason    = "service_unresolved"
	refreshScopeServiceLookupFailed       refreshScopeReason    = "service_lookup_failed"
	refreshScopeGrantLookupFailed         refreshScopeReason    = "grant_lookup_failed"
	refreshScopeGrantUnavailable          refreshScopeReason    = "grant_unavailable"
	refreshScopePermissionSetLookupFailed refreshScopeReason    = "permission_set_lookup_failed"
	refreshScopePermissionSetUndeclared   refreshScopeReason    = "permission_set_undeclared"
	refreshScopeDefinitive                refreshScopeErrorKind = "definitive"
	refreshScopeTransient                 refreshScopeErrorKind = "transient"
)

// rejectServiceScopesWithoutUser refuses virtual scopes on grants without a user.
func (p *Provider) rejectServiceScopesWithoutUser(scopes fosite.Arguments) error {
	for _, scope := range scopes {
		if p.isBrokerScope(scope) {
			return NewRFC6749Error("invalid_scope", "service scopes require a user authorization", http.StatusBadRequest, ErrInvalidScope)
		}
	}
	return nil
}
