package oauth2session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type refreshFlightResult struct {
	initiator sessionGeneration
	session   *storage.UserSession
	refreshed bool
	trigger   RefreshTrigger
	client    refreshClientInfo
}

// pendingRefresh lets token exchanges wait for an admitted background refresh (spec 029 FR-002).
// done closes after flight and err are set.
type pendingRefresh struct {
	done   chan struct{}
	flight refreshFlightResult
	err    error
}

type backgroundRefresher struct {
	service  *OAuth2SessionService
	slots    chan struct{}
	inflight map[string]*pendingRefresh // guarded by mu
	baseCtx  context.Context
	cancel   context.CancelFunc
	tracer   trace.Tracer

	mu      sync.Mutex
	closed  bool
	drained chan struct{}

	triggered   metric.Int64Counter
	dropped     metric.Int64Counter
	failed      metric.Int64Counter
	waitExpired metric.Int64Counter
	trigger     attribute.KeyValue
}

func newBackgroundRefresher(service *OAuth2SessionService, workers int) *backgroundRefresher {
	meter := otel.Meter("oauth2session")
	logger := service.logger
	triggered, err := meter.Int64Counter("oauth2session.proactive_refresh.triggered",
		metric.WithDescription("Background session refreshes admitted to the pool"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.proactive_refresh.triggered", "error", err)
	}
	dropped, err := meter.Int64Counter("oauth2session.proactive_refresh.dropped",
		metric.WithDescription("Background session refreshes dropped because the pool is full"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.proactive_refresh.dropped", "error", err)
	}
	failed, err := meter.Int64Counter("oauth2session.proactive_refresh.failed",
		metric.WithDescription("Admitted background session refreshes that failed"), metric.WithUnit("{refresh}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.proactive_refresh.failed", "error", err)
	}
	waitExpired, err := meter.Int64Counter("oauth2session.proactive_refresh.wait_expired",
		metric.WithDescription("Token exchanges that returned the current token because the exchange wait ran out"), metric.WithUnit("{exchange}"))
	if err != nil {
		logger.Warn("metric instrument creation failed", "instrument", "oauth2session.proactive_refresh.wait_expired", "error", err)
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	return &backgroundRefresher{
		service: service, slots: make(chan struct{}, workers),
		baseCtx: baseCtx, cancel: cancel, tracer: otel.Tracer("oauth2session"),
		drained: make(chan struct{}), inflight: make(map[string]*pendingRefresh),
		triggered: triggered, dropped: dropped, failed: failed, waitExpired: waitExpired,
		trigger: attribute.String("triggered_by", string(RefreshTriggerBackground)),
	}
}

// submit admits a refresh of session without waiting for it. It returns the refresh that an exchange
// can wait for: the one already in flight for the session, or a newly admitted one. It returns nil when
// the pool is closed or every slot is busy.
func (p *backgroundRefresher) submit(ctx context.Context, session *storage.UserSession, lookahead time.Duration) *pendingRefresh {
	principal, serviceID, sessionID, generation := session.Principal, session.ServiceID, session.ID, generationOf(session)
	due := backgroundDue{lookahead: lookahead, observedToken: bytes.Clone(session.EncryptedAccessToken)}
	key := string(id.PrincipalKindHuman) + "|" + principal.String() + "|" + serviceID.String()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	pending := &pendingRefresh{done: make(chan struct{})}
	if existing, present := p.inflight[key]; present {
		p.mu.Unlock()
		return existing
	}
	select {
	case p.slots <- struct{}{}:
		p.inflight[key] = pending
	default:
		p.mu.Unlock()
		p.dropped.Add(ctx, 1, metric.WithAttributes(p.trigger))
		p.service.logger.WarnContext(ctx, "oauth2 proactive refresh dropped",
			"event", "session.oauth2.proactive_refresh_dropped",
			"session_id", sessionID.String(), "service_id", serviceID.String(),
			"principal", principal,
			"triggered_by", RefreshTriggerBackground, "workers", cap(p.slots))
		return nil
	}
	p.mu.Unlock()
	origin := trace.SpanContextFromContext(ctx)
	go p.refresh(key, pending, principal, serviceID, sessionID, generation, due, origin)
	return pending
}

// countWaitExpired records an exchange that stopped waiting for an admitted refresh. The exchange has
// already read the service, so its canonical ID needs no lookup.
func (p *backgroundRefresher) countWaitExpired(ctx context.Context, service *model.ThirdpartyOAuth2ProviderEntity) {
	canonicalID := ""
	if service.CanonicalID != nil {
		canonicalID = *service.CanonicalID
	}
	p.waitExpired.Add(ctx, 1, metric.WithAttributes(p.trigger, serviceIDAttribute(service.ID, canonicalID)))
}

func (p *backgroundRefresher) refresh(key string, pending *pendingRefresh, principal id.Principal, serviceID id.ServiceID, sessionID id.SessionID, generation sessionGeneration, due backgroundDue, origin trace.SpanContext) {
	defer p.finish()
	options := []trace.SpanStartOption{trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindInternal)}
	if origin.IsValid() {
		options = append(options, trace.WithLinks(trace.Link{SpanContext: origin}))
	}
	spanCtx, span := p.tracer.Start(p.baseCtx, "oauth2session.background_refresh", options...)
	defer span.End()
	span.SetAttributes(attribute.String("oauth2.refresh.triggered_by", string(RefreshTriggerBackground)))
	refreshCtx, cancel := p.service.refreshOperationContext(spanCtx)
	defer cancel()
	// Counted here rather than in submit, so the canonical ID lookup runs in the refresh. Only an
	// exchange that waits for the refresh also waits for the lookup.
	serviceAttr := p.service.lookupServiceIDAttribute(refreshCtx, serviceID)
	p.triggered.Add(refreshCtx, 1, metric.WithAttributes(p.trigger, serviceAttr))

	value, err, _ := p.service.refreshGroup.Do(key, func() (any, error) {
		return p.refreshGeneration(refreshCtx, generation, principal, serviceID, due)
	})
	flight := value.(refreshFlightResult) //nolint:forcetypeassert // the flight function returns this type
	if flight.initiator != generation {
		// A flight started for another session generation neither renewed nor failed this one.
		flight, err = p.refreshGeneration(refreshCtx, generation, principal, serviceID, due)
	} else if err == nil {
		flight, err = p.continueSharedRefresh(refreshCtx, generation, principal, serviceID, due, flight)
	}
	pending.flight, pending.err = flight, err
	p.publish(key, pending)
	if err == nil {
		outcome := "not_due"
		if flight.refreshed {
			outcome = "refreshed"
		}
		span.SetAttributes(attribute.String("oauth2.refresh.outcome", outcome))
		return
	}
	metadata := sessionFailureMetadata(err)
	if errors.Is(err, ErrSessionNotFound) || metadata.Detail() == DetailSessionMissing {
		span.SetAttributes(attribute.String("oauth2.refresh.outcome", "not_due"))
		return
	}
	span.SetAttributes(attribute.String("oauth2.refresh.outcome", "failed"))
	p.failed.Add(refreshCtx, 1, metric.WithAttributes(p.trigger, serviceAttr, attribute.String("failure_detail", string(metadata.Detail()))))
	level := slog.LevelError
	switch metadata.Kind() {
	case KindProvider, KindSession, KindConfiguration, KindCanceled:
		level = slog.LevelWarn
	case KindInfrastructure:
		if metadata.Dependency() == DependencyProvider {
			level = slog.LevelWarn
		}
	case KindInternal:
	}
	attrs := []slog.Attr{
		slog.String("event", "session.oauth2.refresh_failed"),
		slog.String("session_id", sessionID.String()),
		slog.Any("principal", principal),
		slog.String("service_id", serviceID.String()),
		slog.String("triggered_by", string(RefreshTriggerBackground)),
		slog.Any("oauth2_session", metadata),
		slog.Int64("timestamp", time.Now().Unix()),
	}
	if flight.client.known {
		attrs = append(attrs, slog.Bool("public_client", flight.client.public))
	}
	p.service.logger.LogAttrs(refreshCtx, level, "oauth2 session refresh failed", attrs...)
}

func (p *backgroundRefresher) continueSharedRefresh(ctx context.Context, generation sessionGeneration, principal id.Principal, serviceID id.ServiceID, due backgroundDue, flight refreshFlightResult) (refreshFlightResult, error) {
	if flight.trigger == RefreshTriggerOnDemand && !flight.refreshed && flight.session != nil && !flight.session.ClientIDInvalidated() && !flight.session.RefreshRejected() && flight.session.AccessTokenExpiresBy(due.by(flight.session)) {
		return p.refreshGeneration(ctx, generation, principal, serviceID, due)
	}
	return flight, nil
}

// publish hands the result to waiting exchanges before the refresh logs and records it.
func (p *backgroundRefresher) publish(key string, pending *pendingRefresh) {
	p.mu.Lock()
	delete(p.inflight, key)
	p.mu.Unlock()
	close(pending.done)
}

// backgroundDue limits proactive renewal to the access token that the request observed. Another
// request renewed the session when the locked row holds a different token; that token is due only
// once it has expired, so it is neither renewed again while valid nor returned expired.
type backgroundDue struct {
	lookahead     time.Duration
	observedToken []byte
}

func (d backgroundDue) by(current *storage.UserSession) time.Time {
	if current != nil && !bytes.Equal(current.EncryptedAccessToken, d.observedToken) {
		return time.Now()
	}
	return time.Now().Add(d.lookahead)
}

func (p *backgroundRefresher) refreshGeneration(ctx context.Context, generation sessionGeneration, principal id.Principal, serviceID id.ServiceID, due backgroundDue) (refreshFlightResult, error) {
	current, refreshed, provider, err := p.service.refreshDueSession(ctx, generation, principal, serviceID, dueBy(due.by), RefreshTriggerBackground)
	return refreshFlightResult{initiator: generation, session: current, refreshed: refreshed, trigger: RefreshTriggerBackground, client: clientInfoFromProvider(provider)}, err
}

func (p *backgroundRefresher) finish() {
	p.mu.Lock()
	<-p.slots
	if p.closed && len(p.slots) == 0 {
		close(p.drained)
	}
	p.mu.Unlock()
}

func (p *backgroundRefresher) Close(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		if len(p.slots) == 0 {
			close(p.drained)
		}
	}
	p.mu.Unlock()
	select {
	case <-p.drained:
		p.cancel()
		return nil
	case <-ctx.Done():
		p.cancel()
		return ctx.Err()
	}
}
