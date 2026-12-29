package oauth2session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// A separate record lock models the storage port's update-only row lock without
// holding a global lock across an upstream request.
type backgroundRecord struct {
	mu      sync.Mutex
	session *storage.UserSession
}

type backgroundStore struct {
	mu      sync.RWMutex
	records map[string]*backgroundRecord
}

func backgroundKey(principal id.Principal, serviceID id.ServiceID) string {
	return string(id.PrincipalKindHuman) + "|" + principal.String() + "|" + serviceID.String()
}

func newBackgroundStore(sessions ...*storage.UserSession) *backgroundStore {
	store := &backgroundStore{records: make(map[string]*backgroundRecord, len(sessions))}
	for _, session := range sessions {
		store.records[backgroundKey(session.Principal, session.ServiceID)] = &backgroundRecord{session: session}
	}
	return store
}

func (r *backgroundStore) record(principal id.Principal, serviceID id.ServiceID) *backgroundRecord {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.records[backgroundKey(principal, serviceID)]
}

func (r *backgroundStore) find(_ context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	record := r.record(principal, serviceID)
	if record == nil {
		return nil, nil
	}
	record.mu.Lock()
	defer record.mu.Unlock()
	copy := *record.session
	copy.EncryptedAccessToken = bytes.Clone(record.session.EncryptedAccessToken)
	copy.EncryptedRefreshToken = bytes.Clone(record.session.EncryptedRefreshToken)
	return &copy, nil
}

func (r *backgroundStore) withLocked(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	record := r.record(principal, serviceID)
	if record == nil {
		return nil, nil
	}
	record.mu.Lock()
	defer record.mu.Unlock()
	current := *record.session
	current.EncryptedAccessToken = bytes.Clone(record.session.EncryptedAccessToken)
	current.EncryptedRefreshToken = bytes.Clone(record.session.EncryptedRefreshToken)
	changed, err := refresh(ctx, &current)
	if err != nil {
		return nil, err
	}
	if changed {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record.session = &current
	}
	return &current, nil
}

func (r *backgroundStore) delete(principal id.Principal, serviceID id.ServiceID) {
	key := backgroundKey(principal, serviceID)
	r.mu.Lock()
	delete(r.records, key)
	r.mu.Unlock()
}

type backgroundLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *backgroundLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *backgroundLog) events(t *testing.T, event string) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.b.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if entry["event"] == event {
			found = append(found, entry)
		}
	}
	return found
}

func (l *backgroundLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func backgroundSession(serviceID id.ServiceID, principal id.Principal) *storage.UserSession {
	expiry := time.Now().Add(2 * time.Minute)
	return &storage.UserSession{
		ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID,
		EncryptedAccessToken:  []byte("sealed:old-" + principal.String()),
		EncryptedRefreshToken: []byte("sealed:refresh-" + principal.String()),
		TokenType:             "Bearer", AccessTokenExpiresAt: &expiry,
		EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
	}
}

func newBackgroundFixture(t *testing.T, sessions ...*storage.UserSession) (*OAuth2SessionService, *backgroundStore, *backgroundLog) {
	t.Helper()
	logs := new(backgroundLog)
	service, provider, _ := newOperationTestService(t, logs)
	provider.ID = sessions[0].ServiceID
	store := newBackgroundStore(sessions...)
	service.sessionRepo = operationSessionRepository{find: store.find}
	service.refreshRepo = operationRefreshRepository(store.withLocked)
	service.encryption = operationEncryption{
		encrypt: func(_ context.Context, data []byte, binding map[string]string) ([]byte, error) {
			require.Equal(t, sessions[0].ServiceID.String(), binding["service_id"])
			return []byte("sealed:" + string(data)), nil
		},
		decrypt: func(_ context.Context, data []byte, binding map[string]string) ([]byte, error) {
			require.Equal(t, sessions[0].ServiceID.String(), binding["service_id"])
			if !bytes.HasPrefix(data, []byte("sealed:")) {
				return nil, errors.New("expected encrypted token")
			}
			return bytes.Clone(data[len("sealed:"):]), nil
		},
	}
	service.logger = slog.New(slog.NewJSONHandler(logs, nil))
	service.config.MaxRetries = 1
	service.config.RefreshLookahead = 5 * time.Minute
	return service, store, logs
}

func backgroundMetrics(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() {
		otel.SetMeterProvider(previous)
		assert.NoError(t, provider.Shutdown(context.Background()))
	})
	return reader
}

// backgroundMetricKeys lists the only attributes each background counter may carry (spec 053 FR-027 to FR-029).
var backgroundMetricKeys = map[string][]string{
	"oauth2session.proactive_refresh.triggered": {"triggered_by", "service_id"},
	"oauth2session.proactive_refresh.dropped":   {"triggered_by"},
	"oauth2session.proactive_refresh.failed":    {"triggered_by", "service_id", "failure_detail"},
}

func assertBackgroundMetrics(t *testing.T, reader *sdkmetric.ManualReader, expected map[string]int64) {
	t.Helper()
	got := make(map[string]int64)
	for name, points := range backgroundCounterPoints(t, reader) {
		for _, point := range points {
			got[name] += point.Value
		}
	}
	for name, value := range expected {
		assert.Equal(t, value, got[name], "counter %s", name)
	}
}

// backgroundFailures returns oauth2session.proactive_refresh.failed keyed by "service_id/failure_detail".
func backgroundFailures(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	failures := make(map[string]int64)
	for _, point := range backgroundCounterPoints(t, reader)["oauth2session.proactive_refresh.failed"] {
		service, _ := point.Attributes.Value("service_id")
		detail, _ := point.Attributes.Value("failure_detail")
		failures[service.AsString()+"/"+detail.AsString()] += point.Value
	}
	return failures
}

func backgroundCounterPoints(t *testing.T, reader *sdkmetric.ManualReader) map[string][]metricdata.DataPoint[int64] {
	t.Helper()
	var collected metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &collected))
	points := make(map[string][]metricdata.DataPoint[int64])
	for _, scope := range collected.ScopeMetrics {
		for _, instrument := range scope.Metrics {
			if !strings.HasPrefix(instrument.Name, "oauth2session.proactive_refresh.") {
				continue
			}
			sum, ok := instrument.Data.(metricdata.Sum[int64])
			require.True(t, ok, "%s must be an Int64Counter", instrument.Name)
			for _, point := range sum.DataPoints {
				var keys []string
				for _, attr := range point.Attributes.ToSlice() {
					keys = append(keys, string(attr.Key))
				}
				assert.ElementsMatch(t, backgroundMetricKeys[instrument.Name], keys, "session ID and principal must not be metric labels")
				trigger, _ := point.Attributes.Value("triggered_by")
				assert.Equal(t, "background", trigger.AsString())
				points[instrument.Name] = append(points[instrument.Name], point)
			}
		}
	}
	return points
}

func receiveBackground[T any](t *testing.T, result <-chan T) T {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("background operation did not reach its expected synchronization point")
		var zero T
		return zero
	}
}

func submitBackground(t *testing.T, pool *backgroundRefresher, ctx context.Context, session *storage.UserSession) {
	t.Helper()
	pool.service.background = pool
	returned := make(chan struct{})
	go func() { pool.submit(ctx, session, 5*time.Minute); close(returned) }()
	receiveBackground(t, returned)
}

func TestGetValidAccessToken_UnusableRefreshTokenDoesNotAdmitBackgroundWork(t *testing.T) {
	for _, name := range []string{"absent refresh token", "rejected refresh token"} {
		t.Run(name, func(t *testing.T) {
			reader := backgroundMetrics(t)
			session := backgroundSession(id.NewServiceID(), "unrefreshable-user")
			rejected := name == "rejected refresh token"
			if rejected {
				rejectedAt := time.Now().Add(-time.Minute)
				session.RefreshRejectedAt = &rejectedAt
			} else {
				session.EncryptedRefreshToken = nil
			}
			service, store, _ := newBackgroundFixture(t, session)
			var providerLookups atomic.Int32
			service.providerService = thirdparty.NewThirdpartyOAuth2ProviderService(
				operationProviderRepository{get: func(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
					providerLookups.Add(1)
					return &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, ClientID: "client", Secret: model.NewEncryptedSecret([]byte("not-decrypted"))}, nil
				}}, operationEncryption{decrypt: func(context.Context, []byte, map[string]string) ([]byte, error) {
					return nil, errors.New("unexpected client secret decryption")
				}}, operationBranchKeyManager{}, nil, false, service.logger,
			)
			service.background = newBackgroundRefresher(service, 1)
			defer func() { assert.NoError(t, service.Close(context.Background())) }()

			got, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
			if rejected {
				require.ErrorIs(t, err, ErrRefreshRejected, "a recorded rejection refuses issuance even while the access token is valid")
				require.ErrorIs(t, err, ErrReauthenticationRequired)
				assert.Nil(t, got)
				assert.Empty(t, token)
			} else {
				require.NoError(t, err)
				assert.Equal(t, session.ID, got.ID)
				assert.Equal(t, "old-unrefreshable-user", token)
			}
			require.NoError(t, service.Close(context.Background()))
			assert.Equal(t, int32(1), providerLookups.Load(), "the release reads the service once, without its client secret")
			assertBackgroundMetrics(t, reader, map[string]int64{
				"oauth2session.proactive_refresh.triggered": 0,
				"oauth2session.proactive_refresh.dropped":   0,
				"oauth2session.proactive_refresh.failed":    0,
			})
			persisted, err := store.find(context.Background(), session.Principal, session.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, session, persisted)
		})
	}
}

func TestBackgroundRefresh_CreatesRootSpanLinkedToSubmittingRequest(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "linked-user")
	service, _, _ := newBackgroundFixture(t, session)
	service.httpClient.Transport = operationTransport(func(_ *http.Request) (*http.Response, error) {
		return operationTokenResponse(http.StatusOK, `{"access_token":"renewed-access","refresh_token":"renewed-refresh","expires_in":3600}`), nil
	})
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	requestCtx, requestSpan := provider.Tracer("exchange").Start(context.Background(), "token_exchange")
	pool := newBackgroundRefresher(service, 1)
	pool.tracer = provider.Tracer("oauth2session")
	submitBackground(t, pool, requestCtx, session)
	require.NoError(t, pool.Close(context.Background()))
	requestSpan.End()

	var background sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "oauth2session.background_refresh" {
			background = span
		}
	}
	require.NotNil(t, background)
	assert.False(t, background.Parent().IsValid(), "background refresh must start a separate trace")
	require.Len(t, background.Links(), 1)
	assert.Equal(t, requestSpan.SpanContext(), background.Links()[0].SpanContext)
	assert.NotEqual(t, requestSpan.SpanContext().TraceID(), background.SpanContext().TraceID())
}

func TestBackgroundRefresh_SubmitIsNonblockingDeduplicatedAndDropsOnlyDistinctSaturatedWork(t *testing.T) {
	reader := backgroundMetrics(t)
	serviceID := id.NewServiceID()
	first := backgroundSession(serviceID, "first-user")
	second := backgroundSession(serviceID, "second-user")
	third := backgroundSession(serviceID, "third-user")
	service, store, logs := newBackgroundFixture(t, first, second, third)
	service.sessionRepo = operationSessionRepository{find: func(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
		if principal == first.Principal {
			stale := *first
			return &stale, nil
		}
		return store.find(ctx, principal, serviceID)
	}}
	started := make(chan string, 3)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		principal := strings.TrimPrefix(r.Form.Get("refresh_token"), "refresh-")
		started <- principal
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return operationTokenResponse(200, fmt.Sprintf(`{"access_token":"new-%s","refresh_token":"rotated-%s","expires_in":3600}`, principal, principal)), nil
	})
	pool := newBackgroundRefresher(service, 2)
	request, cancelRequest := context.WithCancel(context.Background())
	defer cancelRequest()
	submitBackground(t, pool, request, first)
	assert.Equal(t, "first-user", receiveBackground(t, started))
	_, humanInflight := pool.inflight.Load(backgroundKey(first.Principal, serviceID))
	assert.True(t, humanInflight, "background coalescing key must explicitly include human kind")
	_, agentInflight := pool.inflight.Load(string(id.PrincipalKindAgent) + "|" + first.Principal.String() + "|" + serviceID.String())
	assert.False(t, agentInflight, "human work must not occupy an agent owner's key")
	cancelRequest() // The admitted refresh must outlive its HTTP caller.
	submitBackground(t, pool, context.Background(), first)
	submitBackground(t, pool, context.Background(), second)
	assert.Equal(t, "second-user", receiveBackground(t, started), "duplicate first-user must not take the second slot")
	submitBackground(t, pool, context.Background(), third)

	current, token, err := service.GetValidAccessToken(context.Background(), first.Principal, first.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, current.ID)
	assert.Equal(t, "old-first-user", token, "the caller must receive its current valid token before provider completion")
	assertBackgroundMetrics(t, reader, map[string]int64{"oauth2session.proactive_refresh.triggered": 2, "oauth2session.proactive_refresh.dropped": 1, "oauth2session.proactive_refresh.failed": 0})
	drops := logs.events(t, "session.oauth2.proactive_refresh_dropped")
	require.Len(t, drops, 1)
	assert.Equal(t, "WARN", drops[0]["level"])
	assert.Equal(t, third.ID.String(), drops[0]["session_id"])
	assert.Equal(t, serviceID.String(), drops[0]["service_id"])
	assert.Equal(t, third.Principal.String(), drops[0]["principal"])

	releaseOnce.Do(func() { close(release) })
	require.NoError(t, pool.Close(context.Background()))
	for _, session := range []*storage.UserSession{first, second} {
		persisted, err := store.find(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		newAccess, err := service.DecryptAccessToken(context.Background(), persisted)
		require.NoError(t, err)
		assert.NotEqual(t, newAccess, string(persisted.EncryptedAccessToken))
		assert.Equal(t, "new-"+session.Principal.String(), newAccess)
		newRefresh, err := service.DecryptRefreshToken(context.Background(), persisted)
		require.NoError(t, err)
		assert.Equal(t, "rotated-"+session.Principal.String(), newRefresh)
	}
	unmodified, err := store.find(context.Background(), third.Principal, third.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, third.EncryptedAccessToken, unmodified.EncryptedAccessToken)
	submitBackground(t, pool, context.Background(), third)
	require.NoError(t, pool.Close(context.Background()))
	assertBackgroundMetrics(t, reader, map[string]int64{"oauth2session.proactive_refresh.triggered": 2, "oauth2session.proactive_refresh.dropped": 1, "oauth2session.proactive_refresh.failed": 0})
	select {
	case unexpected := <-started:
		t.Fatalf("closed pool made another upstream request: %s", unexpected)
	default:
	}
}

func TestBackgroundRefresh_OnDemandJoinDecryptsSharedCiphertext(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "joined-user")
	service, store, _ := newBackgroundFixture(t, session)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return operationTokenResponse(200, `{"access_token":"renewed-access","refresh_token":"renewed-refresh","expires_in":3600}`), nil
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, started)
	read := make(chan struct{}, 1)
	service.sessionRepo = operationSessionRepository{find: func(_ context.Context, _ id.Principal, _ id.ServiceID) (*storage.UserSession, error) {
		stale := *session
		expired := time.Now().Add(-time.Minute)
		stale.AccessTokenExpiresAt = &expired
		read <- struct{}{}
		return &stale, nil
	}}
	type result struct {
		session *storage.UserSession
		token   string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		done <- result{current, token, err}
	}()
	receiveBackground(t, read)
	select {
	case <-done:
		t.Fatal("expired caller returned before its shared background flight completed")
	default:
	}
	close(release)
	joined := receiveBackground(t, done)
	require.NoError(t, joined.err)
	require.NotNil(t, joined.session)
	assert.Equal(t, "renewed-access", joined.token)
	assert.NotEqual(t, joined.token, string(joined.session.EncryptedAccessToken), "singleflight must return ciphertext, not a shared plaintext token")
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, stored.EncryptedAccessToken, joined.session.EncryptedAccessToken)
	require.NoError(t, pool.Close(context.Background()))
	assert.EqualValues(t, 1, requests.Load())
}

func TestBackgroundRefresh_ShortLivedOnDemandRenewalIsNotRepeated(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "short-lived-user")
	expired := time.Now().Add(-time.Minute)
	session.AccessTokenExpiresAt = &expired
	service, store, _ := newBackgroundFixture(t, session)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
		call := requests.Add(1)
		if call == 1 {
			started <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return operationTokenResponse(http.StatusOK, fmt.Sprintf(`{"access_token":"renewed-%d","refresh_token":"rotated-%d","expires_in":60}`, call, call)), nil
	})
	caller := make(chan error, 1)
	go func() {
		_, _, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		caller <- err
	}()
	receiveBackground(t, started)
	flightChannel := service.refreshGroup.DoChan(backgroundKey(session.Principal, session.ServiceID), func() (any, error) {
		t.Error("on-demand flight ended before the shared result was observed")
		return refreshFlightResult{}, nil
	})
	close(release)
	require.NoError(t, receiveBackground(t, caller))
	flight := receiveBackground(t, flightChannel)
	require.NoError(t, flight.Err)
	shared := flight.Val.(refreshFlightResult)
	require.Equal(t, RefreshTriggerOnDemand, shared.trigger)
	require.True(t, shared.refreshed)
	require.True(t, shared.session.AccessTokenExpiresBy(time.Now().Add(5*time.Minute)))
	pool := newBackgroundRefresher(service, 1)
	continued, err := pool.continueSharedRefresh(context.Background(), generationOf(session), session.Principal, session.ServiceID, backgroundDue{lookahead: 5 * time.Minute, observedToken: session.EncryptedAccessToken}, shared)
	require.NoError(t, err)
	require.True(t, continued.refreshed)
	require.NoError(t, pool.Close(context.Background()))
	assert.EqualValues(t, 1, requests.Load(), "the joined background request must not rotate a freshly issued token again")
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, []byte("sealed:renewed-1"), stored.EncryptedAccessToken)
}

func TestBackgroundRefresh_OnDemandNoOpStillRefreshesInsideLookahead(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "noop-user")
	service, store, _ := newBackgroundFixture(t, session)
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(_ *http.Request) (*http.Response, error) {
		requests.Add(1)
		return operationTokenResponse(http.StatusOK, `{"access_token":"renewed-access","refresh_token":"renewed-refresh","expires_in":3600}`), nil
	})
	current, changed, _, err := service.refreshDueSession(context.Background(), generationOf(session), session.Principal, session.ServiceID, dueNow, RefreshTriggerOnDemand)
	require.NoError(t, err)
	require.False(t, changed)
	require.EqualValues(t, 0, requests.Load())
	pool := newBackgroundRefresher(service, 1)
	continued, err := pool.continueSharedRefresh(context.Background(), generationOf(session), session.Principal, session.ServiceID, backgroundDue{lookahead: 5 * time.Minute, observedToken: session.EncryptedAccessToken},
		refreshFlightResult{session: current, refreshed: changed, trigger: RefreshTriggerOnDemand})
	require.NoError(t, err)
	require.True(t, continued.refreshed)
	require.NoError(t, pool.Close(context.Background()))
	assert.EqualValues(t, 1, requests.Load())
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, []byte("sealed:renewed-access"), stored.EncryptedAccessToken)
}

func TestOnDemandRefresh_RechecksExpiryAfterDelayedLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "delayed-lock-user")
		expired := time.Now().Add(-time.Minute)
		session.AccessTokenExpiresAt = &expired
		service, store, _ := newBackgroundFixture(t, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, `{"access_token":"upstream-access","refresh_token":"upstream-refresh","expires_in":3600}`), nil
		})
		lockGate := make(chan struct{})
		service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
			<-lockGate
			return store.withLocked(ctx, principal, serviceID, refresh)
		})
		type result struct {
			token string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
			done <- result{token, err}
		}()
		synctest.Wait()

		record := store.record(session.Principal, session.ServiceID)
		record.mu.Lock()
		renewed := *record.session
		renewed.EncryptedAccessToken = []byte("sealed:short-lived-access")
		shortLived := time.Now().Add(time.Second)
		renewed.AccessTokenExpiresAt = &shortLived
		record.session = &renewed
		record.mu.Unlock()
		time.Sleep(2 * time.Second)
		close(lockGate)

		got := <-done
		require.NoError(t, got.err)
		assert.Equal(t, "upstream-access", got.token, "an expired token must not be returned after the lock wait")
		assert.EqualValues(t, 1, requests.Load())
		stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, []byte("sealed:upstream-access"), stored.EncryptedAccessToken)
	})
}

func TestBackgroundRefresh_DelayedLockNeverHandsAnExpiredReplacementToAJoiningRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "delayed-background-user")
		observed := time.Now().Add(time.Second)
		session.AccessTokenExpiresAt = &observed
		service, store, _ := newBackgroundFixture(t, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, `{"access_token":"upstream-access","refresh_token":"upstream-refresh","expires_in":3600}`), nil
		})
		lockGate := make(chan struct{})
		var lockCalls atomic.Int32
		service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
			lockCalls.Add(1)
			<-lockGate
			return store.withLocked(ctx, principal, serviceID, refresh)
		})
		pool := newBackgroundRefresher(service, 1)
		submitBackground(t, pool, context.Background(), session)
		synctest.Wait()

		// Another replica renews the same generation with a token that expires after the one the
		// worker observed, and that token expires before the worker takes the lock.
		record := store.record(session.Principal, session.ServiceID)
		record.mu.Lock()
		replacement := *record.session
		replacementExpiry := time.Now().Add(2 * time.Second)
		replacement.EncryptedAccessToken, replacement.AccessTokenExpiresAt = []byte("sealed:replacement-access"), &replacementExpiry
		record.session = &replacement
		record.mu.Unlock()
		time.Sleep(3 * time.Second)

		type result struct {
			token string
			err   error
		}
		caller := &joinedFlightContext{Context: context.Background(), joined: make(chan struct{})}
		done := make(chan result, 1)
		go func() {
			_, token, err := service.GetValidAccessToken(caller, session.Principal, session.ServiceID)
			done <- result{token, err}
		}()
		synctest.Wait()
		requireJoinedHeldFlight(t, caller, &lockCalls)
		close(lockGate)

		got := <-done
		require.NoError(t, pool.Close(context.Background()))
		require.NoError(t, got.err)
		assert.Equal(t, "upstream-access", got.token, "a joining request must never receive an expired token")
		assert.EqualValues(t, 1, requests.Load())
		stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, []byte("sealed:upstream-access"), stored.EncryptedAccessToken)
	})
}

func TestBackgroundRefresh_ReplacementThatExpiresAfterTheSkipIsRenewedForAJoiningRequest(t *testing.T) {
	for _, tc := range []struct {
		name             string
		providerLifetime int
		renewalDelay     time.Duration
		wantToken        string
	}{
		{name: "renewed token released", providerLifetime: 3600, wantToken: "upstream-access"},
		// The renewed token also expires before the request receives it. The request withholds it
		// and does not report a reconnect, because the session generation never changed.
		{name: "renewed token expires before release", providerLifetime: 1, renewalDelay: 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				observed := backgroundSession(id.NewServiceID(), "expiring-replacement-user")
				observedExpiry := time.Now().Add(time.Second)
				observed.AccessTokenExpiresAt = &observedExpiry
				replacement := *observed
				replacementExpiry := time.Now().Add(2 * time.Second)
				replacement.EncryptedAccessToken, replacement.AccessTokenExpiresAt = []byte("sealed:replacement-access"), &replacementExpiry
				// Another replica renewed the session after the request that submitted the worker read it.
				service, store, _ := newBackgroundFixture(t, &replacement)
				var requests atomic.Int32
				service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
					requests.Add(1)
					return operationTokenResponse(http.StatusOK, fmt.Sprintf(`{"access_token":"upstream-access","refresh_token":"upstream-refresh","expires_in":%d}`, tc.providerLifetime)), nil
				})
				afterSkip := make(chan struct{})
				var lockCalls atomic.Int32
				service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
					current, err := store.withLocked(ctx, principal, serviceID, refresh)
					switch lockCalls.Add(1) {
					case 1:
						<-afterSkip
					case 2:
						time.Sleep(tc.renewalDelay)
					}
					return current, err
				})
				pool := newBackgroundRefresher(service, 1)
				submitBackground(t, pool, context.Background(), observed)
				synctest.Wait()
				require.Zero(t, requests.Load(), "the worker must skip the still-valid replacement")

				time.Sleep(3 * time.Second)
				type result struct {
					token string
					err   error
				}
				caller := &joinedFlightContext{Context: context.Background(), joined: make(chan struct{})}
				done := make(chan result, 1)
				go func() {
					_, token, err := service.GetValidAccessToken(caller, observed.Principal, observed.ServiceID)
					done <- result{token, err}
				}()
				synctest.Wait()
				requireJoinedHeldFlight(t, caller, &lockCalls)
				close(afterSkip)

				got := <-done
				require.NoError(t, pool.Close(context.Background()))
				assert.EqualValues(t, 1, requests.Load())
				assert.EqualValues(t, 2, lockCalls.Load(), "the request must evaluate the returned session exactly once more")
				stored, err := store.find(context.Background(), observed.Principal, observed.ServiceID)
				require.NoError(t, err)
				assert.Equal(t, []byte("sealed:upstream-access"), stored.EncryptedAccessToken)
				if tc.wantToken != "" {
					require.NoError(t, got.err)
					assert.Equal(t, tc.wantToken, got.token, "a joining request must never receive an expired token")
					return
				}
				require.Error(t, got.err)
				assert.Empty(t, got.token, "an expired token must never be released")
				require.NotErrorIs(t, got.err, ErrSessionChanged, "an unchanged generation is not a reconnect")
				var operationErr *OperationError
				require.ErrorAs(t, got.err, &operationErr)
				assert.Equal(t, DetailRefreshedTokenExpired, operationErr.Metadata().Detail())
				assert.Equal(t, OperationRefresh, operationErr.Metadata().Operation())
			})
		})
	}
}

func TestBackgroundRefresh_AdmittedRequestJoinsOnDemandNoOpAndRenews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "shared-noop-user")
		service, store, _ := newBackgroundFixture(t, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, `{"access_token":"renewed-access","refresh_token":"renewed-refresh","expires_in":3600}`), nil
		})
		var reads atomic.Int32
		service.sessionRepo = operationSessionRepository{find: func(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
			if reads.Add(1) == 1 {
				stale := *session
				expired := time.Now().Add(-time.Minute)
				stale.AccessTokenExpiresAt = &expired
				return &stale, nil
			}
			return store.find(ctx, principal, serviceID)
		}}
		holdOnDemand := make(chan struct{})
		var lockCalls atomic.Int32
		service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
			if lockCalls.Add(1) == 1 {
				<-holdOnDemand
			}
			return store.withLocked(ctx, principal, serviceID, refresh)
		})
		pool := newBackgroundRefresher(service, 1)
		service.background = pool
		type result struct {
			token string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
			done <- result{token, err}
		}()
		synctest.Wait()

		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+session.Principal.String(), token)
		synctest.Wait()
		close(holdOnDemand)
		got := <-done
		require.NoError(t, got.err)
		assert.Equal(t, "old-"+session.Principal.String(), got.token)
		require.NoError(t, pool.Close(context.Background()))
		assert.EqualValues(t, 1, requests.Load())
		stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, []byte("sealed:renewed-access"), stored.EncryptedAccessToken)
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered": 1,
			"oauth2session.proactive_refresh.dropped":   0,
			"oauth2session.proactive_refresh.failed":    0,
		})
	})
}

func TestBackgroundRefresh_JoinedFlightOfAnotherGenerationNeitherRenewsNorFailsTheWorkersSession(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rejectA  bool
		wantAErr bool
		// renewedExpiry, when set, gives the expiry of a valid token that another request of the
		// worker's generation issues before the worker evaluates its session.
		renewedExpiry func(observed time.Time) time.Time
	}{
		{name: "older generation renewed"},
		{name: "older generation rejected", rejectA: true, wantAErr: true},
		{name: "own generation renewed meanwhile with a later expiry", renewedExpiry: func(observed time.Time) time.Time { return observed.Add(time.Minute) }},
		{name: "own generation renewed meanwhile with an earlier expiry", renewedExpiry: func(observed time.Time) time.Time { return observed.Add(-time.Minute) }},
		{name: "own generation renewed meanwhile with the same expiry", renewedExpiry: func(observed time.Time) time.Time { return observed }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reader := backgroundMetrics(t)
				older := backgroundSession(id.NewServiceID(), "reconnected-user")
				older.CallbackID = "callback-a"
				expired := time.Now().Add(-time.Minute)
				older.AccessTokenExpiresAt = &expired
				service, store, logs := newBackgroundFixture(t, older)
				var olderRequests, newerRequests atomic.Int32
				service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
					if err := r.ParseForm(); err != nil {
						return nil, err
					}
					if r.Form.Get("refresh_token") == "refresh-b" {
						newerRequests.Add(1)
						return operationTokenResponse(http.StatusOK, `{"access_token":"renewed-b","refresh_token":"renewed-refresh-b","expires_in":3600}`), nil
					}
					olderRequests.Add(1)
					if tc.rejectA {
						return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
					}
					return operationTokenResponse(http.StatusOK, `{"access_token":"renewed-a","refresh_token":"renewed-refresh-a","expires_in":3600}`), nil
				})
				afterCommit := make(chan struct{})
				var lockCalls atomic.Int32
				service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
					current, err := store.withLocked(ctx, principal, serviceID, refresh)
					if lockCalls.Add(1) == 1 {
						<-afterCommit
					}
					return current, err
				})
				pool := newBackgroundRefresher(service, 1)
				service.background = pool

				olderDone := make(chan error, 1)
				go func() {
					_, _, err := service.GetValidAccessToken(context.Background(), older.Principal, older.ServiceID)
					olderDone <- err
				}()
				synctest.Wait()
				require.EqualValues(t, 1, olderRequests.Load(), "the older generation's refresh must have committed")

				newer := backgroundSession(older.ServiceID, older.Principal)
				newer.ID, newer.CallbackID = older.ID, "callback-b"
				newer.EncryptedAccessToken = []byte("sealed:access-b")
				newer.EncryptedRefreshToken = []byte("sealed:refresh-b")
				record := store.record(older.Principal, older.ServiceID)
				record.mu.Lock()
				record.session = newer
				record.mu.Unlock()

				_, token, err := service.GetValidAccessToken(context.Background(), newer.Principal, newer.ServiceID)
				require.NoError(t, err)
				assert.Equal(t, "access-b", token)
				synctest.Wait()
				wantToken, wantNewer := []byte("sealed:renewed-b"), int32(1)
				if tc.renewedExpiry != nil {
					// Another request of the worker's generation renews the token before the worker
					// evaluates its session. The new token is valid and within the lookahead.
					renewed := *newer
					shortLived := tc.renewedExpiry(*newer.AccessTokenExpiresAt)
					renewed.EncryptedAccessToken, renewed.AccessTokenExpiresAt = []byte("sealed:short-b"), &shortLived
					record.mu.Lock()
					record.session = &renewed
					record.mu.Unlock()
					wantToken, wantNewer = renewed.EncryptedAccessToken, 0
				}
				close(afterCommit)
				olderErr := <-olderDone
				require.NoError(t, pool.Close(context.Background()))

				assert.Equal(t, tc.wantAErr, olderErr != nil, "older generation result: %v", olderErr)
				assert.EqualValues(t, 1, olderRequests.Load())
				assert.Equal(t, wantNewer, newerRequests.Load(), "the worker renews only the token its request observed, once")
				stored, err := store.find(context.Background(), newer.Principal, newer.ServiceID)
				require.NoError(t, err)
				assert.Equal(t, "callback-b", stored.CallbackID)
				assert.Equal(t, wantToken, stored.EncryptedAccessToken)
				assert.Nil(t, stored.RefreshRejectedAt, "the older generation's rejection must not reach the newer session")
				assertBackgroundMetrics(t, reader, map[string]int64{
					"oauth2session.proactive_refresh.triggered": 1,
					"oauth2session.proactive_refresh.failed":    0,
				})
				for _, event := range logs.events(t, "session.oauth2.refresh_failed") {
					assert.NotEqual(t, string(RefreshTriggerBackground), event["triggered_by"], "no failure may be attributed to the worker's session")
				}
			})
		})
	}
}

func TestBackgroundRefresh_OpenPoolAdmitsWorkAfterEachCompletion(t *testing.T) {
	for _, tc := range []struct {
		name          string
		providerError bool
		wantFailed    int64
	}{
		{name: "after success"},
		{name: "after provider error", providerError: true, wantFailed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reader := backgroundMetrics(t)
				serviceID := id.NewServiceID()
				first := backgroundSession(serviceID, "reuse-first")
				second := backgroundSession(serviceID, "reuse-second")
				service, store, _ := newBackgroundFixture(t, first, second)
				var calls atomic.Int32
				service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
					if err := r.ParseForm(); err != nil {
						return nil, err
					}
					principal := strings.TrimPrefix(r.Form.Get("refresh_token"), "refresh-")
					call := calls.Add(1)
					if tc.providerError && call == 1 {
						return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_client"}`), nil
					}
					return operationTokenResponse(http.StatusOK, fmt.Sprintf(`{"access_token":"new-%s-%d","refresh_token":"refresh-%s","expires_in":3600}`, principal, call, principal)), nil
				})
				pool := newBackgroundRefresher(service, 1)
				defer func() { require.NoError(t, pool.Close(context.Background())) }()
				submitBackground(t, pool, context.Background(), first)
				synctest.Wait()
				submitBackground(t, pool, context.Background(), second)
				synctest.Wait()
				if !tc.providerError {
					record := store.record(first.Principal, first.ServiceID)
					record.mu.Lock()
					soon := time.Now().Add(2 * time.Minute)
					record.session.AccessTokenExpiresAt = &soon
					record.mu.Unlock()
				}
				// A request submits the session that it read, here the row as the first refresh left it.
				current, err := store.find(context.Background(), first.Principal, first.ServiceID)
				require.NoError(t, err)
				submitBackground(t, pool, context.Background(), current)
				synctest.Wait()
				assert.EqualValues(t, 3, calls.Load())
				storedFirst, err := store.find(context.Background(), first.Principal, first.ServiceID)
				require.NoError(t, err)
				assert.Equal(t, []byte("sealed:new-reuse-first-3"), storedFirst.EncryptedAccessToken)
				storedSecond, err := store.find(context.Background(), second.Principal, second.ServiceID)
				require.NoError(t, err)
				assert.Equal(t, []byte("sealed:new-reuse-second-2"), storedSecond.EncryptedAccessToken)
				assertBackgroundMetrics(t, reader, map[string]int64{
					"oauth2session.proactive_refresh.triggered": 3,
					"oauth2session.proactive_refresh.dropped":   0,
					"oauth2session.proactive_refresh.failed":    tc.wantFailed,
				})
			})
		})
	}
}

// requireJoinedHeldFlight checks, while a test gate still holds the background flight, that the
// request waits on a flight and has made no WithLockedSession call of its own, so it joined the
// held flight.
func requireJoinedHeldFlight(t *testing.T, caller *joinedFlightContext, lockCalls *atomic.Int32) {
	t.Helper()
	select {
	case <-caller.joined:
	default:
		require.FailNow(t, "the request must wait on the held background flight")
	}
	require.EqualValues(t, 1, lockCalls.Load(), "only the background flight may have called WithLockedSession")
}

// Done is first consulted after DoChan registers the on-demand caller with singleflight.
type joinedFlightContext struct {
	context.Context
	joined chan struct{}
	once   sync.Once
}

func (c *joinedFlightContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.joined) })
	return c.Context.Done()
}

func TestBackgroundRefresh_OnDemandJoinRefusesRejectionFoundUnderLock(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "joined-rejected-user")
	stale := *session
	expired := time.Now().Add(-time.Minute)
	stale.AccessTokenExpiresAt = &expired
	service, store, _ := newBackgroundFixture(t, session)
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return store.withLocked(ctx, principal, serviceID, refresh)
	})
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return operationTokenResponse(http.StatusOK, `{"access_token":"unexpected-renewal","expires_in":3600}`), nil
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, started)
	rejectedAt := time.Now()
	record := store.record(session.Principal, session.ServiceID)
	record.mu.Lock()
	record.session.RefreshRejectedAt = &rejectedAt
	record.mu.Unlock()
	service.sessionRepo = operationSessionRepository{find: func(context.Context, id.Principal, id.ServiceID) (*storage.UserSession, error) {
		return &stale, nil
	}}
	caller := &joinedFlightContext{Context: context.Background(), joined: make(chan struct{})}
	type result struct {
		session *storage.UserSession
		token   string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		current, token, err := service.GetValidAccessToken(caller, session.Principal, session.ServiceID)
		done <- result{current, token, err}
	}()
	receiveBackground(t, caller.joined)
	close(release)
	joined := receiveBackground(t, done)
	require.ErrorIs(t, joined.err, ErrRefreshRejected)
	require.ErrorIs(t, joined.err, ErrReauthenticationRequired)
	assert.Nil(t, joined.session)
	assert.Empty(t, joined.token)
	require.NoError(t, pool.Close(context.Background()))
	assert.Zero(t, requests.Load())
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, &rejectedAt, stored.RefreshRejectedAt)
	assert.Equal(t, stale.EncryptedAccessToken, stored.EncryptedAccessToken)
	assert.Equal(t, stale.EncryptedRefreshToken, stored.EncryptedRefreshToken)
}

func TestBackgroundRefresh_OnDemandJoinReportsSynchronousFailure(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "joined-failure-user")
	service, store, logs := newBackgroundFixture(t, session)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, started)
	service.sessionRepo = operationSessionRepository{find: func(_ context.Context, _ id.Principal, _ id.ServiceID) (*storage.UserSession, error) {
		stale := *session
		expired := time.Now().Add(-time.Minute)
		stale.AccessTokenExpiresAt = &expired
		return &stale, nil
	}}
	caller := &joinedFlightContext{Context: context.Background(), joined: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, _, err := service.GetValidAccessToken(caller, session.Principal, session.ServiceID)
		done <- err
	}()
	receiveBackground(t, caller.joined)
	close(release)
	require.Error(t, receiveBackground(t, done))
	require.NoError(t, pool.Close(context.Background()))
	assert.EqualValues(t, 1, requests.Load())
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, session.EncryptedAccessToken, stored.EncryptedAccessToken)
	assert.Equal(t, session.EncryptedRefreshToken, stored.EncryptedRefreshToken)
	events := logs.events(t, "session.oauth2.refresh_failed")
	require.Len(t, events, 2, "both failed background refresh and synchronous caller need an event")
	triggers := make(map[string]string, len(events))
	for _, event := range events {
		triggers[event["triggered_by"].(string)] = event["level"].(string)
		assert.Equal(t, session.Principal.String(), event["principal"])
		assert.Equal(t, true, event["public_client"], "known provider type must survive the shared flight")
	}
	assert.Equal(t, "WARN", triggers[string(RefreshTriggerBackground)])
	assert.Equal(t, "ERROR", triggers[string(RefreshTriggerOnDemand)])
}

func TestBackgroundRefresh_CloseDrainsCommittedTokenBeforeCancelingAndRejectsLateWork(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "drain-user")
	service, store, _ := newBackgroundFixture(t, session)
	committing := make(chan struct{}, 1)
	releaseCommit := make(chan struct{})
	defer func() {
		select {
		case <-releaseCommit:
		default:
			close(releaseCommit)
		}
	}()
	service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
		return store.withLocked(ctx, principal, serviceID, func(ctx context.Context, current *storage.UserSession) (bool, error) {
			changed, err := refresh(ctx, current)
			if changed && err == nil {
				committing <- struct{}{}
				select {
				case <-releaseCommit:
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}
			return changed, err
		})
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, committing)
	closed := make(chan error, 1)
	go func() { closed <- pool.Close(context.Background()) }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned before committing the rotated token: %v", err)
	default:
	}
	close(releaseCommit)
	require.NoError(t, receiveBackground(t, closed))
	persisted, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, []byte("sealed:new-access"), persisted.EncryptedAccessToken)
	assert.Equal(t, []byte("sealed:new-refresh"), persisted.EncryptedRefreshToken)
	require.NoError(t, pool.Close(context.Background()))
}

func TestBackgroundRefresh_CloseDeadlineCancelsActiveRequest(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "deadline-user")
	service, store, _ := newBackgroundFixture(t, session)
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	service.httpClient.Transport = operationTransport(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-r.Context().Done()
		canceled <- struct{}{}
		return nil, r.Context().Err()
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, started)
	shutdown, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- pool.Close(shutdown) }()
	require.ErrorIs(t, receiveBackground(t, result), context.DeadlineExceeded)
	receiveBackground(t, canceled)
	persisted, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, session.EncryptedRefreshToken, persisted.EncryptedRefreshToken)
}

func TestBackgroundRefresh_DeletedSessionIsNotRecreated(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "deleted-user")
	service, store, logs := newBackgroundFixture(t, session)
	beforeLock := make(chan struct{}, 1)
	releaseLock := make(chan struct{})
	defer func() {
		select {
		case <-releaseLock:
		default:
			close(releaseLock)
		}
	}()
	service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
		beforeLock <- struct{}{}
		<-releaseLock
		return store.withLocked(ctx, principal, serviceID, refresh)
	})
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return operationTokenResponse(200, `{"access_token":"resurrected","expires_in":3600}`), nil
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	receiveBackground(t, beforeLock)
	store.delete(session.Principal, session.ServiceID)
	close(releaseLock)
	require.NoError(t, pool.Close(context.Background()))
	found, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	assert.Nil(t, found)
	assert.Zero(t, requests.Load())
	assert.Empty(t, logs.events(t, "session.oauth2.refresh_failed"), "a deleted session is not a background failure")
}

// canonicalProviderRepository adds canonical IDs to operationProviderRepository.
type canonicalProviderRepository struct {
	operationProviderRepository
	canonicalIDs map[id.ServiceID]string
}

func (r canonicalProviderRepository) GetByCanonicalID(context.Context, string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	return nil, errors.New("unexpected canonical ID resolution")
}

func (r canonicalProviderRepository) GetCanonicalIDs(context.Context, []id.ServiceID) (map[id.ServiceID]string, error) {
	return r.canonicalIDs, nil
}

func TestBackgroundRefresh_CountsUnderCanonicalIDWhereSet(t *testing.T) {
	reader := backgroundMetrics(t)
	session := backgroundSession(id.NewServiceID(), "canonical-user")
	service, _, _ := newBackgroundFixture(t, session)
	provider := &model.ThirdpartyOAuth2ProviderEntity{
		ID: session.ServiceID, ClientID: "public-client", Secret: model.NewAbsentSecret(),
		TokenEndpointAuthMethod: model.TokenEndpointAuthMethodNone,
		Endpoints:               model.OAuth2Endpoints{TokenEndpoint: "https://provider.example/token"},
	}
	service.providerService = thirdparty.NewThirdpartyOAuth2ProviderService(canonicalProviderRepository{
		operationProviderRepository: operationProviderRepository{get: func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
			return provider, nil
		}},
		canonicalIDs: map[id.ServiceID]string{session.ServiceID: "calendar"},
	}, operationEncryption{}, operationBranchKeyManager{}, nil, false, service.logger)
	service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
		return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
	})
	pool := newBackgroundRefresher(service, 1)
	submitBackground(t, pool, context.Background(), session)
	require.NoError(t, pool.Close(context.Background()))

	triggered := backgroundCounterPoints(t, reader)["oauth2session.proactive_refresh.triggered"]
	require.Len(t, triggered, 1)
	serviceAttr, _ := triggered[0].Attributes.Value("service_id")
	assert.Equal(t, "calendar", serviceAttr.AsString())
	assert.Equal(t, map[string]int64{"calendar/" + string(DetailRefreshRejected): 1}, backgroundFailures(t, reader))
}

func TestBackgroundRefresh_ClassifiesProviderAndEncryptionErrorsWithFixedCardinalityCounters(t *testing.T) {
	for _, tc := range []struct {
		name      string
		level     string
		detail    ErrorDetail
		configure func(*OAuth2SessionService)
	}{
		{"provider rejection", "WARN", DetailRefreshRejected, func(service *OAuth2SessionService) {
			service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
				return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"private-provider-body"}`), nil
			})
		}},
		{"encryption outage", "ERROR", DetailEncryptionFailed, func(service *OAuth2SessionService) {
			service.encryption = operationEncryption{
				decrypt: func(_ context.Context, data []byte, _ map[string]string) ([]byte, error) {
					return bytes.Clone(bytes.TrimPrefix(data, []byte("sealed:"))), nil
				},
				encrypt: func(context.Context, []byte, map[string]string) ([]byte, error) {
					return nil, errors.New("private-encryption-cause")
				},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := backgroundMetrics(t)
			session := backgroundSession(id.NewServiceID(), "private-user")
			service, store, logs := newBackgroundFixture(t, session)
			tc.configure(service)
			pool := newBackgroundRefresher(service, 1)
			submitBackground(t, pool, context.Background(), session)
			require.NoError(t, pool.Close(context.Background()))
			unchanged, err := store.find(context.Background(), session.Principal, session.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, session.EncryptedAccessToken, unchanged.EncryptedAccessToken)
			assert.Equal(t, session.EncryptedRefreshToken, unchanged.EncryptedRefreshToken)
			failures := logs.events(t, "session.oauth2.refresh_failed")
			require.Len(t, failures, 1, "a background attempt must classify its failure exactly once")
			assert.Equal(t, tc.level, failures[0]["level"])
			assert.Equal(t, session.ID.String(), failures[0]["session_id"])
			assert.Equal(t, "background", failures[0]["triggered_by"])
			assert.Equal(t, session.Principal.String(), failures[0]["principal"])
			assert.Equal(t, true, failures[0]["public_client"], "known provider type must reach background failure logs")
			assert.NotContains(t, logs.text(), "private-provider-body")
			assert.NotContains(t, logs.text(), "private-encryption-cause")
			assertBackgroundMetrics(t, reader, map[string]int64{"oauth2session.proactive_refresh.triggered": 1, "oauth2session.proactive_refresh.dropped": 0, "oauth2session.proactive_refresh.failed": 1})
			assert.Equal(t, map[string]int64{session.ServiceID.String() + "/" + string(tc.detail): 1}, backgroundFailures(t, reader))
		})
	}
}

type backgroundCredentialFileReader struct {
	readClientID func(string) (string, error)
	readPair     func(string, string) (string, string, error)
}

func (r backgroundCredentialFileReader) ReadClientID(path string) (string, error) {
	return r.readClientID(path)
}

func (r backgroundCredentialFileReader) ReadPair(idPath, secretPath string) (string, string, error) {
	if r.readPair != nil {
		return r.readPair(idPath, secretPath)
	}
	return "", "", errors.New("unexpected credential pair read")
}

func TestBackgroundRefresh_SkipsAlreadyInvalidatedSessionWithoutProviderCallOrFailureLog(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*storage.UserSession)
	}{
		{"derived superseded", func(session *storage.UserSession) {
			session.ClientIdentitySuperseded = true
		}},
		{"persisted invalidation", func(session *storage.UserSession) {
			invalidatedAt := time.Now().Add(-time.Minute)
			session.ClientIDInvalidatedAt = &invalidatedAt
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := backgroundMetrics(t)
			session := backgroundSession(id.NewServiceID(), "invalidated-bg-user")
			tc.configure(session)
			service, store, logs := newBackgroundFixture(t, session)
			var requests atomic.Int32
			service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
				requests.Add(1)
				return operationTokenResponse(http.StatusOK, `{"access_token":"unexpected","expires_in":3600}`), nil
			})
			recorder := tracetest.NewSpanRecorder()
			tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			t.Cleanup(func() { require.NoError(t, tracerProvider.Shutdown(context.Background())) })
			pool := newBackgroundRefresher(service, 1)
			pool.tracer = tracerProvider.Tracer("oauth2session")

			submitBackground(t, pool, context.Background(), session)
			require.NoError(t, pool.Close(context.Background()))

			assert.Zero(t, requests.Load(), "already invalidated sessions must never call the provider")
			assert.Empty(t, logs.events(t, "session.oauth2.refresh_failed"))
			assert.Empty(t, logs.events(t, "session.oauth2.credential_source_failed"))
			assertBackgroundMetrics(t, reader, map[string]int64{
				"oauth2session.proactive_refresh.triggered": 1,
				"oauth2session.proactive_refresh.dropped":   0,
				"oauth2session.proactive_refresh.failed":    0,
			})
			var outcome string
			for _, span := range recorder.Ended() {
				if span.Name() == "oauth2session.background_refresh" {
					for _, attr := range span.Attributes() {
						if attr.Key == "oauth2.refresh.outcome" {
							outcome = attr.Value.AsString()
						}
					}
				}
			}
			assert.Equal(t, "not_due", outcome)
			stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, session.EncryptedAccessToken, stored.EncryptedAccessToken)
		})
	}
}

func TestBackgroundRefresh_FirstFileDetectedInvalidationLogsCredentialSourceOnlyAndCountsFailure(t *testing.T) {
	reader := backgroundMetrics(t)
	serviceID := id.NewServiceID()
	canonicalID := "crm"
	established := id.ClientID("file-client-A")
	session := backgroundSession(serviceID, "file-bg-user")
	session.UpstreamClientID = &established
	session.LockedService = &storage.LockedServiceState{
		Version:          3,
		CredentialSource: model.CredentialSourceFilesystem,
		CanonicalID:      &canonicalID,
	}
	service, store, logs := newBackgroundFixture(t, session)
	provider := &model.ThirdpartyOAuth2ProviderEntity{
		ID:               serviceID,
		Version:          3,
		CanonicalID:      &canonicalID,
		CredentialSource: model.CredentialSourceFilesystem,
		Secret:           model.NewAbsentSecret(),
		Endpoints:        model.OAuth2Endpoints{TokenEndpoint: "https://provider.example/token"},
	}
	service.providerService = thirdparty.NewThirdpartyOAuth2ProviderService(
		canonicalProviderRepository{
			operationProviderRepository: operationProviderRepository{get: func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
				return provider, nil
			}},
			canonicalIDs: map[id.ServiceID]string{serviceID: canonicalID},
		},
		operationEncryption{},
		operationBranchKeyManager{},
		nil,
		false,
		service.logger,
	)
	service.config.CredentialFiles = map[string]ports.CredentialFileBinding{
		canonicalID: {ClientIDFile: "/var/run/secrets/crm/client_id", ClientSecretFile: "/var/run/secrets/crm/client_secret"},
	}
	service.WithCredentialFileReader(backgroundCredentialFileReader{
		readClientID: func(string) (string, error) { return "file-client-B", nil },
	})
	var requests atomic.Int32
	service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return operationTokenResponse(http.StatusOK, `{"access_token":"unexpected","expires_in":3600}`), nil
	})
	recorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, tracerProvider.Shutdown(context.Background())) })
	pool := newBackgroundRefresher(service, 1)
	pool.tracer = tracerProvider.Tracer("oauth2session")

	submitBackground(t, pool, context.Background(), session)
	require.NoError(t, pool.Close(context.Background()))

	assert.Zero(t, requests.Load(), "file-detected invalidation must not call the provider")
	persisted, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	require.NotNil(t, persisted.ClientIDInvalidatedAt, "first detection must persist client_id_invalidated_at")
	assert.Equal(t, session.EncryptedAccessToken, persisted.EncryptedAccessToken)

	assert.Empty(t, logs.events(t, "session.oauth2.refresh_failed"),
		"first file-detected invalidation must not emit a duplicate refresh_failed log")
	sourceEvents := logs.events(t, "session.oauth2.credential_source_failed")
	require.Len(t, sourceEvents, 1)
	assert.Equal(t, "WARN", sourceEvents[0]["level"])
	assert.Equal(t, credentialOperationRefresh, sourceEvents[0]["operation"])
	assert.Equal(t, string(model.CredentialSourceReasonIdentityMismatch), sourceEvents[0]["reason"])
	assert.Equal(t, session.ID.String(), sourceEvents[0]["session_id"])
	assert.Equal(t, session.Principal.String(), sourceEvents[0]["principal"])
	assert.Equal(t, serviceID.String(), sourceEvents[0]["service_id"])
	assert.NotContains(t, logs.text(), "file-client-A")
	assert.NotContains(t, logs.text(), "file-client-B")
	assert.NotContains(t, logs.text(), "/var/run/secrets/crm/client_id")

	var outcome string
	for _, span := range recorder.Ended() {
		if span.Name() == "oauth2session.background_refresh" {
			for _, attr := range span.Attributes() {
				if attr.Key == "oauth2.refresh.outcome" {
					outcome = attr.Value.AsString()
				}
			}
		}
	}
	assert.Equal(t, "failed", outcome)
	assertBackgroundMetrics(t, reader, map[string]int64{
		"oauth2session.proactive_refresh.triggered": 1,
		"oauth2session.proactive_refresh.dropped":   0,
		"oauth2session.proactive_refresh.failed":    1,
	})
	assert.Equal(t, map[string]int64{canonicalID + "/" + string(DetailClientIDInvalidated): 1}, backgroundFailures(t, reader))
}
