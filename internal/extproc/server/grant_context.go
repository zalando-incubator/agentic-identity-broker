package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	httpv3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
)

// PermitResolver is the fourth ExtProc port (ADR 048). It returns a fresh broker
// delegation permit, a consent or caller-policy denial, or an error. hit reports a cache hit.
type PermitResolver interface {
	Resolve(ctx context.Context, subjectToken, resourceURI string) (result grantcontext.Result, hit bool, err error)
	Shutdown()
}

const grantContextUnavailableBody = `{"error":"service_unavailable","error_description":"grant context unavailable"}`
const grantContextBindingUnavailableBody = `{"error":"service_unavailable","error_description":"exchange result binding unavailable"}`

var errInvalidGrantTimestamp = errors.New("grant timestamp invalid")

const agentSubjectCategory = grantcontext.SubjectCategoryAgent

func (s *Server) exchangeWithGrantContext(ctx context.Context, state *requestState, observed *ExchangeResult) (ExchangeResult, error) {
	permit := state.grantContext.Context
	if permit.SubjectCategory == agentSubjectCategory {
		// An agent's result is bound to its Grant Revision; there is no principal to compare.
		binding := ExchangeResultBinding{SubjectCategory: agentSubjectCategory, AgentID: permit.Agent.ID,
			Scopes: copyStrings(permit.Resource.Scopes), GrantID: permit.Grant.ID, GrantVersion: permit.Grant.Version}
		return s.exchanger.ExchangeBound(ctx, state.subjectToken, state.resourceURI, observed, binding)
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, permit.Grant.UpdatedAt)
	if err != nil {
		return ExchangeResult{}, errInvalidGrantTimestamp
	}
	binding := ExchangeResultBinding{SubjectCategory: permit.SubjectCategory, Principal: permit.Principal, AgentID: permit.Agent.ID,
		Scopes: copyStrings(permit.Resource.Scopes), GrantUpdatedAt: updatedAt}
	return s.exchanger.ExchangeBound(ctx, state.subjectToken, state.resourceURI, observed, binding)
}

// validSubjectCategory accepts an absent category (an older broker) or human or agent.
func validSubjectCategory(category string) bool {
	return category == "" || category == grantcontext.SubjectCategoryHuman || category == agentSubjectCategory
}

// agentSubjectDenialResponse answers a refusal of the agent-subject path with 403 and the
// broker's reason, without a consent link or a re-authentication challenge.
func agentSubjectDenialResponse(description string) *extprocv3.ProcessingResponse {
	body, _ := json.Marshal(map[string]string{"error": "access_denied", "error_description": description})
	return immediateResponse(httpv3.StatusCode_Forbidden, string(body))
}

// WithPermitResolver enables grant context. It requires an authorizer.
func (s *Server) WithPermitResolver(resolver PermitResolver) *Server {
	s.grantContextResolver = resolver
	return s
}

func (s *Server) grantContextEnabled() bool {
	return s.grantContextResolver != nil && s.authorizer != nil
}

// resolveGrantContext resolves and observes one delegation without credentials in logs.
func (s *Server) resolveGrantContext(ctx context.Context, logger *slog.Logger, subjectToken, resourceURI string) (*grantcontext.Result, error) {
	result, hit, err := s.grantContextResolver.Resolve(ctx, subjectToken, resourceURI)
	cache := "miss"
	if hit {
		cache = "hit"
	}
	logger = logger.With("operation", "grant_resolution", "grant_context.cache", cache)
	if err != nil {
		var denied *grantcontext.DeniedError
		var policyDenied *grantcontext.PolicyDeniedError
		if errors.As(err, &policyDenied) {
			logDiagnostic(ctx, logger.With("event", "extproc.grant_context.denied", "grant_context.code", "client_policy_denied", "subject_category", policyDenied.SubjectCategory), slog.LevelInfo, "caller policy denied", policyDenialDiagnostic())
		} else if errors.As(err, &denied) {
			deniedLogger := logger.With("event", "extproc.grant_context.denied", "grant_context.code", denied.Code)
			if denied.SubjectCategory != "" {
				deniedLogger = deniedLogger.With("subject_category", denied.SubjectCategory)
			}
			logDiagnostic(ctx, deniedLogger, slog.LevelInfo, "delegation denied", grantContextDeniedDiagnostic(denied))
		} else {
			category := "unavailable"
			var resolveErr *grantcontext.Error
			if errors.As(err, &resolveErr) {
				category = resolveErr.Category
			}
			logDiagnostic(ctx, logger.With("event", "extproc.grant_context.unavailable", "error_kind", category), slog.LevelWarn, "grant context unavailable", NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable))
		}
		return nil, err
	}
	logDiagnostic(ctx, logger, slog.LevelDebug, "delegation permitted", SuccessDiagnostic(ExchangeUnknown))
	return &result, nil
}

// grantContextDeniedDiagnostic classifies a delegation denial. Nobody can consent for an agent, so
// an agent-subject denial names configuration recovery by an administrator instead of consent.
func grantContextDeniedDiagnostic(denied *grantcontext.DeniedError) Diagnostic {
	diagnostic := NewDiagnostic(StageClientAuthorization, DetailGrantContextDenied)
	if denied.SubjectCategory == agentSubjectCategory {
		diagnostic.action, diagnostic.target = RecoveryFixConfiguration, TargetNone
	}
	return diagnostic
}

// grantContextFailureResponse maps a resolution failure to the client response: 403 for a consent,
// agent-subject or caller-policy denial, otherwise 503. Only a human consent denial offers recovery:
// the consent URL and the disabled-mode insufficient_scope challenge when the concurrent body-path
// exchange names the service
// (adrs/20261122-103452-virtual-service-scopes-revision-2.md); the header-only path passes no exchange error.
func (s *Server) grantContextFailureResponse(ctx context.Context, err, exchangeErr error, resourceMetadata *structpb.Value) (*extprocv3.ProcessingResponse, Diagnostic) {
	var policyDenied *grantcontext.PolicyDeniedError
	if errors.As(err, &policyDenied) {
		return immediateResponseWithHeaders(httpv3.StatusCode_Forbidden, `{"error":"access_denied","error_description":"privileged client authorization failed"}`, map[string]string{"cache-control": "no-store"}), policyDenialDiagnostic()
	}
	var denied *grantcontext.DeniedError
	if !errors.As(err, &denied) {
		return immediateResponse(httpv3.StatusCode_ServiceUnavailable, grantContextUnavailableBody), NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable)
	}
	diagnostic := grantContextDeniedDiagnostic(denied)
	description := "delegation denied: " + denied.Code
	if denied.SubjectCategory == agentSubjectCategory {
		return agentSubjectDenialResponse(description), diagnostic
	}
	body, _ := json.Marshal(map[string]string{
		"error":             "access_denied",
		"error_description": description,
		"error_uri":         denied.ConsentURL,
	})
	scope, ok := denialServiceScope(denied, exchangeErr)
	if !ok {
		return immediateResponse(httpv3.StatusCode_Forbidden, string(body)), diagnostic
	}
	logger := loggerFromContext(ctx, s.logger)
	metadata := metadataFromError(ctx, exchangeErr)
	metadataURL := challengeResourceMetadataURL(ctx, logger, resourceMetadata, metadata, diagnostic)
	logOperationError(ctx, logger, slog.LevelInfo, "delegation denied for a known service — adding insufficient_scope challenge", metadata, diagnostic,
		slog.Bool("token_exchange.challenge_scope_present", true),
		slog.Bool("token_exchange.challenge_resource_metadata_present", metadataURL != ""))
	return immediateResponseWithHeaders(httpv3.StatusCode_Forbidden, string(body),
		map[string]string{"www-authenticate": serviceScopeChallenge(description, denied.ConsentURL, scope, metadataURL)}), diagnostic
}

func policyDenialDiagnostic() Diagnostic {
	diagnostic := NewDiagnostic(StageClientAuthorization, DetailGrantContextDenied)
	diagnostic.action, diagnostic.target = RecoveryNone, TargetNone
	return diagnostic
}

// denialServiceScope returns the service scope of an authoritative broker access_denied for
// the same consent URL. Any other exchange outcome names no service for the denial.
func denialServiceScope(denied *grantcontext.DeniedError, exchangeErr error) (string, bool) {
	var brokerErr *BrokerExchangeError
	if !errors.As(exchangeErr, &brokerErr) || isTransientBrokerError(exchangeErr) || brokerErr.Code != "access_denied" ||
		brokerErr.ErrorURI != denied.ConsentURL || !validChallengeScope(brokerErr.Scope) {
		return "", false
	}
	return brokerErr.Scope, true
}

// grantContextExpired rejects a permit whose deadline has passed before a policy evaluation.
// The caller returns 503 without evaluating policy, forwarding or re-resolving.
func (s *Server) grantContextExpired(ctx context.Context, logger *slog.Logger, result *grantcontext.Result) (*extprocv3.ProcessingResponse, bool) {
	if s.now().Before(result.Deadline) {
		return nil, false
	}
	logDiagnostic(ctx, logger.With("event", "extproc.grant_context.permit_expired", "operation", "grant_resolution"), slog.LevelWarn, "delegation permit expired before policy evaluation", NewDiagnostic(StageClientAuthorization, DetailGrantContextUnavailable).asServerError(KindUnavailable))
	return immediateResponse(httpv3.StatusCode_ServiceUnavailable, grantContextUnavailableBody), true
}

// contextInputFromGrantContext builds the enabled-mode OPA context from a permit. It deep-copies
// every slice so policy inputs never alias the shared cached Result, and derives the
// permanently retained granted_permission_sets from the permit, never from exchange.
func contextInputFromGrantContext(result *grantcontext.Result, agentSessionID string) authorization.ContextInput {
	c := result.Context
	granted := make(map[string][]string, len(c.PermissionSets))
	permissionSets := make([]authorization.PermissionSetContext, 0, len(c.PermissionSets))
	for _, ps := range c.PermissionSets {
		serviceIDs := make([]string, 0, len(ps.Services))
		services := make([]authorization.ServiceContext, 0, len(ps.Services))
		for _, svc := range ps.Services {
			serviceIDs = append(serviceIDs, svc.ID)
			services = append(services, authorization.ServiceContext{ID: svc.ID, CanonicalID: svc.CanonicalID, Scopes: copyStrings(svc.Scopes)})
		}
		granted[ps.ID] = serviceIDs
		permissionSets = append(permissionSets, authorization.PermissionSetContext{ID: ps.ID, CanonicalID: ps.CanonicalID, Services: services})
	}
	capabilities := make([]authorization.CapabilityContext, len(c.GrantedCapabilities))
	for i, ref := range c.GrantedCapabilities {
		capabilities[i] = authorization.CapabilityContext{ID: ref.ID, CanonicalID: ref.CanonicalID}
	}
	return authorization.ContextInput{
		SubjectCategory:                c.SubjectCategory,
		GrantedPermissionSetsAvailable: true,
		GrantedPermissionSets:          granted,
		AgentSessionID:                 agentSessionID,
		Principal:                      c.Principal,
		Agent:                          &authorization.AgentContext{ID: c.Agent.ID, CanonicalID: c.Agent.CanonicalID},
		Resource: &authorization.ResourceContext{ServiceID: c.Resource.ServiceID, CanonicalID: c.Resource.CanonicalID,
			ResourceURI: c.Resource.ResourceURI, Scopes: copyStrings(c.Resource.Scopes)},
		Grant:               &authorization.GrantContext{ID: c.Grant.ID, UpdatedAt: c.Grant.UpdatedAt, ValidUntil: c.Grant.ValidUntil},
		PermissionSets:      permissionSets,
		GrantedCapabilities: capabilities,
	}
}

func (s *Server) forwardRequestBody(ctx context.Context, logger *slog.Logger, state *requestState, body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	if state.grantContext != nil {
		if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
			return response
		}
	}
	return echoRequestBody(body)
}

func copyStrings(values []string) []string {
	return append(make([]string, 0, len(values)), values...)
}

// exchangeAndResolve runs exchange and resolution concurrently on the body path and waits
// for both without cancelling either. Precedence: denial, resolution error, exchange error.
func (s *Server) exchangeAndResolve(ctx context.Context, logger *slog.Logger, subjectToken, resourceURI string) (ExchangeResult, *grantcontext.Result, error, error) {
	type resolved struct {
		result *grantcontext.Result
		err    error
	}
	resolution := make(chan resolved, 1)
	go func() {
		result, err := s.resolveGrantContext(ctx, logger, subjectToken, resourceURI)
		resolution <- resolved{result: result, err: err}
	}()
	exchangeResult, exchangeErr := s.exchanger.Exchange(ctx, subjectToken, resourceURI)
	r := <-resolution
	return exchangeResult, r.result, r.err, exchangeErr
}

func defaultNow() time.Time { return time.Now() }
