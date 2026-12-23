package oauth2session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var ErrInvalidSweepRequest = errors.New("invalid session sweep request")

var (
	sweepTrigger          = attribute.String("triggered_by", string(RefreshTriggerSweep))
	sweepMetricAttributes = metric.WithAttributeSet(attribute.NewSet(sweepTrigger))
)

type SweepRequest struct {
	// Lookahead zero means use token_refresh.lookahead_duration; after defaulting, it must be > 0.
	Lookahead time.Duration
	// DryRun zero means a real sweep.
	DryRun bool
	// PageSize zero means use token_refresh.sweep.default_page_size; after defaulting, 1 <= n <= 1000.
	PageSize int
}

// SweepResult classifies every evaluated candidate exactly once:
// Refreshed + Skipped + Failed == TotalEvaluated.
type SweepResult struct {
	Refreshed      int
	Skipped        int
	Failed         int
	TotalEvaluated int
	// ServiceAccountSessionsRemoved counts the Service Account Sessions removed, or that a dry run
	// would remove. It is outside the refresh invariant.
	ServiceAccountSessionsRemoved int
	DryRun                        bool
	EffectiveLookahead            time.Duration
	EffectivePageSize             int
}

type SessionSweepService struct {
	expiry           ports.UserSessionExpiryRepository
	sessions         *OAuth2SessionService
	logger           *slog.Logger
	refreshedCounter metric.Int64Counter
	failedCounter    metric.Int64Counter
	skippedCounter   metric.Int64Counter

	serviceAccountSessions ports.ServiceAccountSessionSweepRepository
	agentGrants            ports.AgentGrantReader
	agentLinks             ports.AgentServiceAccountLinkLoader
	now                    func() time.Time
	removedCounter         metric.Int64Counter
}

// Reasons why the sweep removes a Service Account Session.
const (
	serviceAccountRemovalGrantMissing = "grant_missing"
	serviceAccountRemovalGrantExpired = "grant_expired"
	serviceAccountRemovalLinkChanged  = "link_changed"
)

func NewSessionSweepService(expiry ports.UserSessionExpiryRepository, sessions *OAuth2SessionService, logger *slog.Logger) *SessionSweepService {
	if logger == nil {
		panic("oauth2session.NewSessionSweepService: logger must not be nil")
	}
	meter := otel.Meter("oauth2session")
	refreshed, err := meter.Int64Counter("oauth2session.sweep.refreshed",
		metric.WithDescription("Sessions refreshed and committed by an admin sweep"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.sweep.refreshed", "error", err)
	}
	failed, err := meter.Int64Counter("oauth2session.sweep.failed",
		metric.WithDescription("Admin sweep candidates that could not be refreshed"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.sweep.failed", "error", err)
	}
	skipped, err := meter.Int64Counter("oauth2session.sweep.skipped",
		metric.WithDescription("Admin sweep candidates skipped because they were already refreshed or deleted"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.sweep.skipped", "error", err)
	}
	removed, err := meter.Int64Counter("oauth2session.sweep.service_account_sessions_removed",
		metric.WithDescription("Service-account sessions removed by an admin sweep"), metric.WithUnit("{session}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.sweep.service_account_sessions_removed", "error", err)
	}
	return &SessionSweepService{
		expiry: expiry, sessions: sessions, logger: logger,
		refreshedCounter: refreshed, failedCounter: failed, skippedCounter: skipped, removedCounter: removed,
	}
}

// WithServiceAccountSessions enables the service-account pass: it removes the Service Account
// Sessions whose agent grant is missing or expired or whose agent no longer links the account.
func (s *SessionSweepService) WithServiceAccountSessions(sessions ports.ServiceAccountSessionSweepRepository, grants ports.AgentGrantReader,
	links ports.AgentServiceAccountLinkLoader, now func() time.Time) *SessionSweepService {
	s.serviceAccountSessions, s.agentGrants, s.agentLinks, s.now = sessions, grants, links, now
	return s
}

// Sweep evaluates the human sessions that one fixed storage.SessionSweepSelection includes, in
// expiry/ID order, then runs the service-account pass. The locked refresh re-checks that
// selection, so concurrent refreshes are counted as skipped.
func (s *SessionSweepService) Sweep(ctx context.Context, req SweepRequest) (SweepResult, error) {
	result, err := s.sweepHumanSessions(ctx, req)
	if err != nil || s.serviceAccountSessions == nil {
		return result, err
	}
	removed, err := s.sweepServiceAccountSessions(ctx, result.EffectivePageSize, req.DryRun)
	result.ServiceAccountSessionsRemoved = removed
	return result, err
}

// sweepServiceAccountSessions pages through agent-kind sessions and removes one when its agent
// has no agent grant, the grant has expired, or the agent no longer links the session's account.
// A stale grant removes nothing; the next exchange refuses it. A dry run counts without removing.
// The conditional delete leaves a session that an exchange replaced after it was listed. Grants
// and links are read once per agent and page, after the page is listed, so no page is judged on
// what an earlier page read.
func (s *SessionSweepService) sweepServiceAccountSessions(ctx context.Context, pageSize int, dryRun bool) (int, error) {
	removed := 0
	var after id.SessionID
	for {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		page, err := s.serviceAccountSessions.ListServiceAccountSessions(ctx, after, pageSize)
		if err != nil {
			return removed, s.abortServiceAccountPass(ctx, removed, err)
		}
		grants := make(map[id.AgentID]*storage.UserGrant)
		links := make(map[id.AgentID]*storage.Agent)
		for _, session := range page {
			after = session.ID
			agentID, reason, err := s.serviceAccountRemovalReason(ctx, session, grants, links)
			if err != nil {
				return removed, s.abortServiceAccountPass(ctx, removed, err)
			}
			if reason == "" {
				continue
			}
			if dryRun {
				removed++
				continue
			}
			deleted, err := s.serviceAccountSessions.DeleteUnchanged(ctx, session.ID, session.UpdatedAt)
			if err != nil {
				return removed, s.abortServiceAccountPass(ctx, removed, err)
			}
			if !deleted {
				continue
			}
			removed++
			s.removedCounter.Add(context.WithoutCancel(ctx), 1, sweepMetricAttributes)
			s.logger.InfoContext(ctx, "service-account session removed",
				slog.String("event", "session.service_account.removed"),
				slog.String("subject_category", string(id.SubjectCategoryAgent)),
				slog.String("agent_id", agentID.String()),
				slog.String("service_id", session.ServiceID.String()),
				slog.String("service_account_id", session.ServiceAccountID.String()),
				slog.String("session_id", session.ID.String()),
				slog.String("reason", reason),
				slog.String("triggered_by", string(RefreshTriggerSweep)),
			)
		}
		if len(page) < pageSize {
			return removed, nil
		}
	}
}

func (s *SessionSweepService) serviceAccountRemovalReason(ctx context.Context, session *storage.UserSession,
	grants map[id.AgentID]*storage.UserGrant, links map[id.AgentID]*storage.Agent) (id.AgentID, string, error) {
	agentID, err := id.ParseAgentID(session.Principal.String())
	if err != nil || session.ServiceAccountID == nil {
		return agentID, "", errors.New("service-account session has no canonical agent owner or source account")
	}
	grant, cached := grants[agentID]
	if !cached {
		grant, err = s.agentGrants.Get(ctx, agentID)
		if err != nil && !errors.Is(err, ports.ErrNotFound) {
			return agentID, "", err
		}
		grants[agentID] = grant
	}
	if grant == nil {
		return agentID, serviceAccountRemovalGrantMissing, nil
	}
	if grant.ExpiredAt(s.now()) {
		return agentID, serviceAccountRemovalGrantExpired, nil
	}
	agent, cached := links[agentID]
	if !cached {
		agent = &storage.Agent{ID: agentID}
		if err := s.agentLinks.LoadServiceAccountLinks(ctx, []*storage.Agent{agent}); err != nil {
			return agentID, "", err
		}
		links[agentID] = agent
	}
	if !agent.LinksAccount(session.ServiceID, *session.ServiceAccountID) {
		return agentID, serviceAccountRemovalLinkChanged, nil
	}
	return agentID, "", nil
}

func (s *SessionSweepService) abortServiceAccountPass(ctx context.Context, removed int, err error) error {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return ctx.Err()
	}
	failure := sessionOperationError(ctx, OperationSessionLookup, DetailRepositoryUnavailable, err)
	s.logger.ErrorContext(ctx, "session sweep aborted", "event", "session.oauth2.sweep_aborted", "triggered_by", RefreshTriggerSweep,
		"oauth2_session", sessionFailureMetadata(failure), "service_account_sessions_removed", removed)
	return failure
}

func (s *SessionSweepService) sweepHumanSessions(ctx context.Context, req SweepRequest) (SweepResult, error) {
	result := SweepResult{DryRun: req.DryRun}
	if req.Lookahead == 0 {
		req.Lookahead = s.sessions.config.RefreshLookahead
	}
	if req.PageSize == 0 {
		req.PageSize = s.sessions.config.SweepDefaultPageSize
	}
	result.EffectiveLookahead = req.Lookahead
	result.EffectivePageSize = req.PageSize
	if req.Lookahead <= 0 {
		return result, fmt.Errorf("%w: lookahead_duration must be greater than zero", ErrInvalidSweepRequest)
	}
	if req.PageSize < 1 || req.PageSize > 1000 {
		return result, fmt.Errorf("%w: page_size must be between 1 and 1000", ErrInvalidSweepRequest)
	}

	now := time.Now()
	selection := storage.SessionSweepSelection{
		Now: now, Threshold: now.Add(req.Lookahead), Lookahead: req.Lookahead, KeepAlive: s.sessions.config.SweepKeepAliveInterval,
	}
	sweepDue := func(current *storage.UserSession) (time.Time, bool) {
		return selection.Threshold, selection.Includes(current)
	}
	var cursor storage.SessionExpiryCursor
	seen := make(map[id.SessionID]struct{})
	// One canonical ID lookup per service and run.
	serviceAttrs := make(map[id.ServiceID]attribute.KeyValue)
	serviceAttr := func(serviceID id.ServiceID) attribute.KeyValue {
		attr, ok := serviceAttrs[serviceID]
		if !ok {
			attr = s.sessions.lookupServiceIDAttribute(ctx, serviceID)
			serviceAttrs[serviceID] = attr
		}
		return attr
	}
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		page, err := s.expiry.ListExpiringSessions(ctx, selection, cursor, req.PageSize)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			failure := sessionOperationError(ctx, OperationSessionLookup, DetailRepositoryUnavailable, err)
			s.logAbort(ctx, result, failure)
			return result, failure
		}
		nextCursor, err := nextSweepCursor(page, cursor)
		if err != nil {
			failure := sessionOperationError(ctx, OperationSessionLookup, DetailRepositoryUnavailable, err)
			s.logAbort(ctx, result, failure)
			return result, failure
		}
		cursor = nextCursor
		for _, candidate := range page {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if _, exists := seen[candidate.ID]; exists {
				continue
			}
			seen[candidate.ID] = struct{}{}
			if req.DryRun {
				switch {
				case candidate.ClientIDInvalidated() || candidate.RefreshRejected() || !selection.Includes(candidate):
					result.Skipped++
				case !candidate.CanRefresh():
					result.Failed++
				default:
					result.Refreshed++
				}
			} else {
				refreshCtx, cancel := s.sessions.refreshOperationContext(context.WithoutCancel(ctx))
				var refreshed bool
				var provider *model.ThirdpartyOAuth2ProviderEntity
				var refreshErr error
				if !candidate.CanRefresh() {
					var needsRefresh bool
					needsRefresh, refreshErr = s.sessions.checkUnrefreshableSweepCandidate(refreshCtx, generationOf(candidate), candidate.Principal, candidate.ServiceID, selection)
					if refreshErr == nil && needsRefresh {
						_, refreshed, provider, refreshErr = s.sessions.refreshDueSession(refreshCtx, generationOf(candidate), candidate.Principal, candidate.ServiceID, sweepDue, RefreshTriggerSweep)
					}
				} else {
					_, refreshed, provider, refreshErr = s.sessions.refreshDueSession(refreshCtx, generationOf(candidate), candidate.Principal, candidate.ServiceID, sweepDue, RefreshTriggerSweep)
				}
				cancel()
				if refreshErr != nil {
					metadata := sessionFailureMetadata(refreshErr)
					switch {
					case metadata.Detail() == DetailSessionMissing:
						result.Skipped++
						s.skippedCounter.Add(ctx, 1, sweepMetricAttributes)
						s.logger.DebugContext(ctx, "session sweep candidate no longer exists", "session_id", candidate.ID, "service_id", candidate.ServiceID, "triggered_by", RefreshTriggerSweep)
					case metadata.Kind() == KindCanceled:
						return result, refreshErr
					case metadata.Kind() == KindInfrastructure && (metadata.Dependency() == DependencySessionRepository || metadata.Dependency() == DependencyProviderRepository):
						s.logAbort(ctx, result, refreshErr)
						return result, refreshErr
					default:
						result.Failed++
						s.failedCounter.Add(ctx, 1, metric.WithAttributes(sweepTrigger, serviceAttr(candidate.ServiceID),
							attribute.String("failure_detail", string(metadata.Detail()))))
						if errors.Is(refreshErr, errClientIDInvalidationAudited) {
							// The credential_source_failed record reports this failure.
							break
						}
						level := slog.LevelWarn
						if metadata.Kind() == KindInternal || (metadata.Kind() == KindInfrastructure && metadata.Dependency() != DependencyProvider) {
							level = slog.LevelError
						}
						attrs := []slog.Attr{
							slog.String("event", "session.oauth2.refresh_failed"),
							slog.String("session_id", candidate.ID.String()),
							slog.String("service_id", candidate.ServiceID.String()),
							slog.Any("principal", candidate.Principal),
							slog.String("triggered_by", string(RefreshTriggerSweep)),
							slog.Any("oauth2_session", metadata),
						}
						if client := clientInfoFromProvider(provider); client.known {
							attrs = append(attrs, slog.Bool("public_client", client.public))
						}
						s.logger.LogAttrs(ctx, level, "session sweep refresh failed", attrs...)
					}
				} else if refreshed {
					result.Refreshed++
					s.refreshedCounter.Add(ctx, 1, metric.WithAttributes(sweepTrigger, serviceAttr(candidate.ServiceID)))
				} else {
					result.Skipped++
					s.skippedCounter.Add(ctx, 1, sweepMetricAttributes)
				}
			}
			result.TotalEvaluated++
		}
		if len(page) < req.PageSize {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			return result, nil
		}
	}
}

func nextSweepCursor(page []*storage.UserSession, previous storage.SessionExpiryCursor) (storage.SessionExpiryCursor, error) {
	for _, candidate := range page {
		if candidate == nil || candidate.AccessTokenExpiresAt == nil || candidate.ID.IsZero() {
			return previous, errors.New("session expiry repository returned an invalid cursor tuple")
		}
		next := storage.SessionExpiryCursor{AccessTokenExpiresAt: *candidate.AccessTokenExpiresAt, ID: candidate.ID}
		if !previous.ID.IsZero() {
			order := next.AccessTokenExpiresAt.Compare(previous.AccessTokenExpiresAt)
			if order < 0 || (order == 0 && bytes.Compare(next.ID[:], previous.ID[:]) <= 0) {
				return previous, errors.New("session expiry repository returned a non-increasing cursor tuple")
			}
		}
		previous = next
	}
	return previous, nil
}

func (s *SessionSweepService) logAbort(ctx context.Context, result SweepResult, err error) {
	s.logger.ErrorContext(ctx, "session sweep aborted", "event", "session.oauth2.sweep_aborted", "triggered_by", RefreshTriggerSweep,
		"oauth2_session", sessionFailureMetadata(err), "refreshed", result.Refreshed, "skipped", result.Skipped,
		"failed", result.Failed, "total_evaluated", result.TotalEvaluated)
}
