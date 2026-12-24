package tokenexchange

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountTokenProvider obtains the linked account's token for an authorized agent subject.
type ServiceAccountTokenProvider interface {
	ServiceAccountToken(ctx context.Context, req oauth2session.ServiceAccountTokenRequest) (*oauth2session.ServiceAccountTokenResult, error)
}

// agentSubjectReaders are the resolver's dependencies of the agent-subject branch. The branch
// fails closed when any of them is missing.
type agentSubjectReaders struct {
	grants      ports.AgentGrantReader
	definitions ports.AgentDefinitionSnapshotReader
	ceilings    ports.ServiceAccountCeilingReader
	now         func() time.Time
}

// AgentSubjectDependencies wires the agent-subject branch of token exchange and the delegation check.
type AgentSubjectDependencies struct {
	Grants      ports.AgentGrantReader
	Definitions ports.AgentDefinitionSnapshotReader
	Ceilings    ports.ServiceAccountCeilingReader
	Tokens      ServiceAccountTokenProvider
	Now         func() time.Time
}

// Constant descriptions of agent-subject denials (End-User API 3.1.0). None carries a consent link.
const (
	agentDenialGrantMissing     = "the agent holds no grant for its own use"
	agentDenialGrantExpired     = "the agent's grant has expired"
	agentDenialGrantStale       = "the agent's grant no longer matches the agent's declaration"
	agentDenialNotCovered       = "the agent's grant does not cover the requested service"
	agentDenialLinkMissing      = "the agent links no service account for the requested service"
	agentDenialCeilingExceeded  = "the granted access exceeds the ceiling of the linked service account"
	agentDenialKindUnsupported  = "the kind of the linked service account is not supported"
	agentDenialAccountNotReady  = "the linked service account is not ready"
	agentSubjectNotConfiguredAt = "agent-subject token exchange is not configured"
)

// agentSubjectDenial builds an agent-subject denial: access_denied without error_uri, so the
// resolver adds no scope either, and classified for an agent subject.
func agentSubjectDenial(stage FailureStage, description string, detail FailureDetail) *TokenExchangeError {
	return NewAccessDeniedError(description).WithDiagnostic(NewDiagnosticFor(id.SubjectCategoryAgent, stage, detail))
}

// agentSubjectObservation is what the agent-subject branch has read so far, for audit.
type agentSubjectObservation struct {
	grant     *storage.UserGrant
	accountID id.ServiceAccountID
}

// resolveAgentSubject runs decision rules 5–9 for an agent subject acting as itself. The owner
// of every read is the loaded agent with principal kind agent; the subject's principal text is
// never a lookup key. Every denial is built here without a consent link, and every read failure
// is a server error.
func (r *GrantResolver) resolveAgentSubject(ctx context.Context, agent *storage.Agent, service *model.ThirdpartyOAuth2ProviderEntity,
	resourceURI string, observed *agentSubjectObservation) (_ *ResolvedGrant, err error) {
	ctx, span := otel.Tracer("tokenexchange").Start(ctx, "tokenexchange.resolve_agent_grant", trace.WithSpanKind(trace.SpanKindInternal))
	defer func() {
		var tokenErr *TokenExchangeError
		if err != nil && errors.As(err, &tokenErr) && tokenErr.Code() == "server_error" && (ctx.Err() == nil || !errors.Is(err, ctx.Err())) {
			span.SetAttributes(attribute.String("error.type", string(tokenErr.Diagnostic().Detail())))
			span.SetStatus(codes.Error, "agent grant resolution failed")
		}
		span.End()
	}()
	deps := r.agentSubject
	if deps.grants == nil || deps.definitions == nil || deps.ceilings == nil || deps.now == nil {
		return nil, NewServerErrorWithCause(agentSubjectNotConfiguredAt, errors.New("agent-subject dependencies are not wired")).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailInternalUnclassified))
	}

	// Rule 5: the agent's own grant, present and not expired.
	grant, err := deps.grants.Get(ctx, agent.ID)
	if errors.Is(err, ports.ErrNotFound) || (err == nil && grant == nil) {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailGrantMissing)
	}
	if err != nil {
		return nil, NewServerErrorWithCause("failed to read the agent grant", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	if grant.PrincipalKind != id.PrincipalKindAgent || grant.AgentID != agent.ID {
		return nil, NewServerErrorWithCause("failed to read the agent grant", errors.New("agent grant reader returned another owner")).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	observed.grant = grant
	if grant.ExpiredAt(deps.now()) {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantExpired, DetailGrantExpired)
	}

	// Rules 6–8 read the declaration and the links from one committed state.
	definition, err := r.agentDefinition(ctx, agent.ID)
	if err != nil {
		return nil, err
	}

	// Rule 6: a stale grant is denied for every service.
	stale, err := r.agentGrantStaleConfirmed(ctx, definition, grant)
	if err != nil {
		return nil, err
	}
	if stale {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
	}

	// Rule 7: coverage of the requested service, exactly as for a user grant.
	if len(grant.GrantedPermissionSets) == 0 {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialNotCovered, DetailGrantEmpty)
	}
	effectiveScopes, psIndex, defs, coverageDetail, err := r.resolveGrantCoverage(ctx, grant, definition, service.ID)
	if err != nil {
		var tokenErr *TokenExchangeError
		if errors.As(err, &tokenErr) && tokenErr.Code() == "access_denied" {
			// The declaration changed between the staleness rule and coverage.
			return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
		}
		return nil, err
	}
	if coverageDetail != DetailNone {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialNotCovered, coverageDetail)
	}
	scopes := effectiveScopes[service.ID]

	// Rule 8: the account the agent links for this service, and no other.
	accountID, linked := definition.LinkedAccount(service.ID)
	if !linked {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialLinkMissing, DetailAccountLinkMissing)
	}
	observed.accountID = accountID

	// Rule 9: the effective scopes within the linked account's ceiling, read without credentials.
	accounts, err := deps.ceilings.GetCeilings(ctx, map[id.ServiceID]id.ServiceAccountID{service.ID: accountID})
	if err != nil {
		return nil, NewServerErrorWithCause("failed to read the linked service account", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailAccountRepositoryUnavailable))
	}
	index := slices.IndexFunc(accounts, func(account model.ServiceAccount) bool {
		return account.ID == accountID && account.ServiceID == service.ID
	})
	if index < 0 {
		// The link changed between the two reads.
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialLinkMissing, DetailAccountLinkMissing)
	}
	account := model.ServiceAccount{ID: accounts[index].ID, ServiceID: accounts[index].ServiceID, Kind: accounts[index].Kind,
		Scopes: slices.Clone(accounts[index].Scopes)}
	missing, err := account.CeilingContains(scopes)
	if err != nil {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialKindUnsupported, DetailAccountKindUnsupported)
	}
	if len(missing) > 0 {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialCeilingExceeded, DetailAccountCeilingExceeded)
	}

	return &ResolvedGrant{
		SubjectCategory: id.SubjectCategoryAgent,
		Agent:           agent,
		Service:         service,
		ResourceURI:     resourceURI,
		Grant:           grant,
		PermissionSets:  psIndex,
		Capabilities:    defs,
		EffectiveScopes: scopes,
		Account:         &account,
	}, nil
}

// agentGrantStale reads the definitions the grant references and applies capability.AgentGrantStale.
// capabilityCacheForgetter is the capability resolver's way to drop cached definitions.
type capabilityCacheForgetter interface {
	Forget(ids []id.CapabilityID)
}

// agentGrantStaleConfirmed reports a grant as stale only when the definitions read from the
// repository confirm it. Each replica caches permission sets and capabilities for up to a
// minute, so a grant saved against a definition changed moments ago can look stale on a replica
// that still holds the older one; a stale grant blocks every service, so the cached answer is not
// enough to deny. The refreshed definitions stay cached, so the coverage rule that follows reads
// them too.
func (r *GrantResolver) agentGrantStaleConfirmed(ctx context.Context, agent *storage.Agent, grant *storage.UserGrant) (bool, error) {
	stale, err := r.agentGrantStale(ctx, agent, grant)
	if err != nil || !stale {
		return stale, err
	}
	setIDs := make([]id.PermissionSetID, 0, len(grant.GrantedPermissionSets))
	for _, entry := range grant.GrantedPermissionSets {
		setIDs = append(setIDs, entry.PermissionSetID)
	}
	r.permissionSetService.Forget(setIDs)
	if forgetter, ok := r.capabilities.(capabilityCacheForgetter); ok {
		sets, err := r.permissionSetService.GetByIDs(ctx, setIDs)
		if err != nil {
			return false, NewServerErrorWithCause("failed to resolve permission sets", err).
				WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
		}
		forgetter.Forget(capability.ReferencedIDs(sets, grant.GrantedPermissionSets))
	}
	return r.agentGrantStale(ctx, agent, grant)
}

func (r *GrantResolver) agentGrantStale(ctx context.Context, agent *storage.Agent, grant *storage.UserGrant) (bool, error) {
	setIDs := make([]id.PermissionSetID, 0, len(grant.GrantedPermissionSets))
	for _, entry := range grant.GrantedPermissionSets {
		setIDs = append(setIDs, entry.PermissionSetID)
	}
	var sets []*storage.PermissionSet
	if len(setIDs) > 0 {
		var err error
		sets, err = r.permissionSetService.GetByIDs(ctx, setIDs)
		if err != nil {
			return false, NewServerErrorWithCause("failed to resolve permission sets", err).
				WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
		}
	}
	index := make(map[id.PermissionSetID]*storage.PermissionSet, len(sets))
	for _, set := range sets {
		index[set.ID] = set
	}
	defs, err := capability.Resolve(ctx, r.capabilities, capability.ReferencedIDs(sets, grant.GrantedPermissionSets))
	if err != nil {
		return false, NewServerErrorWithCause("failed to resolve capabilities", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	return capability.AgentGrantStale(agent, index, defs, grant.GrantedPermissionSets), nil
}

// recheckAgentAuthority runs rules 5–8 again on the current grant, agent declaration and account
// links after the session service checked the link and read the credential. The same unexpired
// Grant Revision, a grant that is still not stale under the current declaration, the same effective
// scopes for the service and a link to the same account mean the authority that admitted the
// request held the whole time, including while the credential was read. A credential is therefore never released on a
// grant, a declaration and a link that did not hold together, even when one Admin write changes
// the declaration and the links. A missing grant is a missing-grant denial, a removed link a
// missing-link denial and an expiry meanwhile an expired-grant denial; any other change is a
// stale-grant denial that a new request resolves against the current state.
func (r *GrantResolver) recheckAgentAuthority(ctx context.Context, resolved *ResolvedGrant) error {
	deps := r.agentSubject
	if deps.grants == nil || deps.definitions == nil || deps.now == nil || resolved == nil || resolved.Grant == nil || resolved.Agent == nil ||
		resolved.Service == nil || resolved.Account == nil {
		return NewServerErrorWithCause(agentSubjectNotConfiguredAt, errors.New("agent-subject recheck is not wired")).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailInternalUnclassified))
	}
	checked := resolved.Grant
	current, err := deps.grants.Get(ctx, resolved.Agent.ID)
	if errors.Is(err, ports.ErrNotFound) || (err == nil && current == nil) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailGrantMissing)
	}
	if err != nil {
		return NewServerErrorWithCause("failed to read the agent grant", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailGrantRepositoryUnavailable))
	}
	if current.PrincipalKind != id.PrincipalKindAgent || current.AgentID != resolved.Agent.ID ||
		current.ID != checked.ID || current.Version != checked.Version {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
	}

	agent, err := r.agentDefinition(ctx, resolved.Agent.ID)
	if err != nil {
		return err
	}
	stale, err := r.agentGrantStaleConfirmed(ctx, agent, current)
	if err != nil {
		return err
	}
	if stale {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
	}
	effectiveScopes, _, _, coverageDetail, err := r.resolveGrantCoverage(ctx, current, agent, resolved.Service.ID)
	if err != nil {
		var tokenErr *TokenExchangeError
		if errors.As(err, &tokenErr) && tokenErr.Code() == "access_denied" {
			return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
		}
		return err
	}
	if coverageDetail != DetailNone {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialNotCovered, coverageDetail)
	}
	if !sameScopes(effectiveScopes[resolved.Service.ID], resolved.EffectiveScopes) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantStale, DetailGrantStale)
	}
	if !agent.LinksAccount(resolved.Service.ID, resolved.Account.ID) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialLinkMissing, DetailAccountLinkMissing)
	}
	// Expiry is checked last, so it covers the time spent on every read above.
	if current.ExpiredAt(deps.now()) {
		return agentSubjectDenial(StageGrantAuthorization, agentDenialGrantExpired, DetailGrantExpired)
	}
	return nil
}

func sameScopes(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// agentDefinition reads the agent's declaration and account links from one committed state. An
// agent removed meanwhile is an agent-subject denial, never a server error, so a gateway does not
// treat the removal as a transient failure.
func (r *GrantResolver) agentDefinition(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	definition, err := r.agentSubject.definitions.GetWithServiceAccountLinks(ctx, agentID)
	if errors.Is(err, ports.ErrNotFound) || (err == nil && definition == nil) {
		return nil, agentSubjectDenial(StageGrantAuthorization, agentDenialGrantMissing, DetailAgentMissing)
	}
	if err != nil {
		return nil, NewServerErrorWithCause("failed to lookup agent", err).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailAgentRepositoryUnavailable))
	}
	if definition.ID != agentID {
		return nil, NewServerErrorWithCause("failed to lookup agent", errors.New("agent reader returned another agent")).
			WithDiagnostic(NewDiagnostic(StageGrantAuthorization, DetailAgentRepositoryUnavailable))
	}
	return definition, nil
}
