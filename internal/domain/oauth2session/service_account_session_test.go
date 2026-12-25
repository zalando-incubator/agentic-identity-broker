package oauth2session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)

// serviceAccountSessionRepoDouble stores one agent-kind session per (agent, service) and
// serializes locked replacements like the adapter's advisory lock.
type serviceAccountSessionRepoDouble struct {
	mu        sync.Mutex
	lock      sync.Mutex
	sessions  map[string]*storage.UserSession
	findErr   error
	lockErr   error
	finds     int
	locks     int
	writes    int
	afterFind func()
}

func newServiceAccountSessionRepoDouble() *serviceAccountSessionRepoDouble {
	return &serviceAccountSessionRepoDouble{sessions: map[string]*storage.UserSession{}}
}

func sessionKey(agentID id.AgentID, serviceID id.ServiceID) string {
	return agentID.String() + "|" + serviceID.String()
}

func (d *serviceAccountSessionRepoDouble) FindByAgentAndService(_ context.Context, agentID id.AgentID, serviceID id.ServiceID) (*storage.UserSession, error) {
	d.mu.Lock()
	d.finds++
	session, ok := d.sessions[sessionKey(agentID, serviceID)]
	err := d.findErr
	d.mu.Unlock()
	if d.afterFind != nil {
		d.afterFind()
	}
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, storage.NewStorageError("find", storage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	copied := *session
	return &copied, nil
}

func (d *serviceAccountSessionRepoDouble) WithLockedServiceAccountSession(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID,
	replace func(context.Context, *storage.UserSession) (*storage.UserSession, error)) (*storage.UserSession, error) {
	d.lock.Lock()
	defer d.lock.Unlock()
	d.mu.Lock()
	d.locks++
	err := d.lockErr
	current := d.sessions[sessionKey(agentID, serviceID)]
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var currentCopy *storage.UserSession
	if current != nil {
		copied := *current
		currentCopy = &copied
	}
	replacement, err := replace(ctx, currentCopy)
	if err != nil {
		return nil, err
	}
	if replacement == nil {
		return currentCopy, nil
	}
	if err := replacement.Validate(); err != nil {
		return nil, err
	}
	if current != nil {
		replacement.ID = current.ID
	}
	replacement.UpdatedAt = time.Now()
	stored := *replacement
	d.mu.Lock()
	d.writes++
	d.sessions[sessionKey(agentID, serviceID)] = &stored
	d.mu.Unlock()
	return replacement, nil
}

type accountReaderDouble struct {
	mu       sync.Mutex
	accounts map[id.ServiceAccountID]*model.ServiceAccount
	err      error
	reads    int
	// afterRead runs after each read with the read count, under the lock, for example to rotate
	// the account between the read of the credential and the version check.
	afterRead func(reads int, account *model.ServiceAccount)
}

func (d *accountReaderDouble) Get(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reads++
	if d.err != nil {
		return nil, d.err
	}
	account, ok := d.accounts[accountID]
	if !ok || account.ServiceID != serviceID {
		return nil, storage.NewStorageError("get", storage.ErrorKindNotFound, ports.ErrNotFound, "service account not found")
	}
	copied := *account
	copied.Scopes = append([]string(nil), account.Scopes...)
	if d.afterRead != nil {
		d.afterRead(d.reads, account)
	}
	return &copied, nil
}

// countingSource stands in for a source of a kind that mints: it returns a new token per call.
type linkLoaderDouble struct {
	mu    sync.Mutex
	links map[id.AgentID]map[id.ServiceID]id.ServiceAccountID
	err   error
}

func (d *linkLoaderDouble) LoadServiceAccountLinks(_ context.Context, agents []*storage.Agent) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	for _, agent := range agents {
		agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
		for serviceID, accountID := range d.links[agent.ID] {
			agent.ServiceAccountLinks[serviceID] = accountID
		}
	}
	return nil
}

func (d *linkLoaderDouble) link(agentID id.AgentID, serviceID id.ServiceID, accountID *id.ServiceAccountID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if accountID == nil {
		delete(d.links[agentID], serviceID)
		return
	}
	d.links[agentID][serviceID] = *accountID
}

type countingSource struct {
	calls  atomic.Int32
	delay  time.Duration
	scopes []string
	expiry *time.Time
	err    error
	seen   []*model.ServiceAccount
	mu     sync.Mutex
}

func (s *countingSource) Token(_ context.Context, account *model.ServiceAccount, _ []string) (*ServiceAccountToken, error) {
	n := s.calls.Add(1)
	s.mu.Lock()
	s.seen = append(s.seen, account)
	s.mu.Unlock()
	time.Sleep(s.delay)
	if s.err != nil {
		return nil, s.err
	}
	scopes := s.scopes
	if scopes == nil {
		scopes = account.Scopes
	}
	return &ServiceAccountToken{
		AccessToken: model.NewPlaintextSecret(account.ID.String() + "-v" + string(rune('0'+account.Version)) + "-" + string(rune('0'+n))),
		TokenType:   "Bearer", ExpiresAt: s.expiry, Scopes: scopes,
	}, nil
}

// tokenOutcome is one recorded last-token-request outcome; class is empty for a success.
type tokenOutcome struct {
	accountID id.ServiceAccountID
	version   int64
	at        time.Time
	class     model.TokenRequestFailureClass
}

type outcomeRecorderDouble struct {
	mu       sync.Mutex
	outcomes []tokenOutcome
	err      error
	// blocked makes a write wait for the end of its context, like a locked row.
	blocked bool
}

func (d *outcomeRecorderDouble) record(outcome tokenOutcome) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.outcomes = append(d.outcomes, outcome)
	return d.err
}

func (d *outcomeRecorderDouble) RecordTokenSuccess(ctx context.Context, _ id.ServiceID, accountID id.ServiceAccountID, version int64, at time.Time) error {
	if d.blocked {
		<-ctx.Done()
		return ctx.Err()
	}
	return d.record(tokenOutcome{accountID: accountID, version: version, at: at})
}

func (d *outcomeRecorderDouble) RecordTokenFailure(_ context.Context, _ id.ServiceID, accountID id.ServiceAccountID, version int64, at time.Time, class model.TokenRequestFailureClass) error {
	return d.record(tokenOutcome{accountID: accountID, version: version, at: at, class: class})
}

type serviceAccountSessionFixture struct {
	sessions *serviceAccountSessionRepoDouble
	accounts *accountReaderDouble
	links    *linkLoaderDouble
	source   *countingSource
	outcomes *outcomeRecorderDouble
	logs     *bytes.Buffer
	now      time.Time
	svc      *ServiceAccountSessionService
	account  *model.ServiceAccount
	agentID  id.AgentID
	request  ServiceAccountTokenRequest
}

func newServiceAccountSessionFixture(t *testing.T) *serviceAccountSessionFixture {
	t.Helper()
	f := &serviceAccountSessionFixture{
		sessions: newServiceAccountSessionRepoDouble(),
		source:   &countingSource{},
		outcomes: &outcomeRecorderDouble{},
		logs:     &bytes.Buffer{},
		now:      time.Date(2026, 12, 18, 10, 0, 5, 0, time.UTC),
		agentID:  id.NewAgentID(),
	}
	expiry := f.now.Add(time.Hour)
	f.account = &model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: id.NewServiceID(), Kind: model.ServiceAccountKindJWTBearer,
		Scopes: []string{"read", "write"}, CredentialExpiresAt: &expiry, Version: 3,
		Summary: model.CredentialSummary{Format: model.CredentialFormatSignedJWT}}
	f.accounts = &accountReaderDouble{accounts: map[id.ServiceAccountID]*model.ServiceAccount{f.account.ID: f.account}}
	f.links = &linkLoaderDouble{links: map[id.AgentID]map[id.ServiceID]id.ServiceAccountID{f.agentID: {f.account.ServiceID: f.account.ID}}}
	logger := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc, err := NewServiceAccountSessionService(f.sessions, f.accounts, f.links, testutil.NewTestEncryptionAdapter(t),
		map[model.ServiceAccountKind]TokenSource{model.ServiceAccountKindJWTBearer: f.source}, f.outcomes, func() time.Time { return f.now }, logger)
	require.NoError(t, err)
	f.svc = svc
	f.request = ServiceAccountTokenRequest{AgentID: f.agentID, ServiceID: f.account.ServiceID, AccountID: f.account.ID, EffectiveScopes: []string{"read"}}
	return f
}

func (f *serviceAccountSessionFixture) token(t *testing.T) (*ServiceAccountTokenResult, string) {
	t.Helper()
	result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.NoError(t, err)
	plaintext, err := result.Token.AccessToken.GetPlaintext()
	require.NoError(t, err)
	return result, plaintext
}

func (f *serviceAccountSessionFixture) stored(t *testing.T) *storage.UserSession {
	t.Helper()
	session, ok := f.sessions.sessions[sessionKey(f.agentID, f.account.ServiceID)]
	require.True(t, ok)
	return session
}

func (f *serviceAccountSessionFixture) records(t *testing.T) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(f.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func TestServiceAccountSession_FirstTokenIsStoredAsAnAgentSession(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	result, plaintext := f.token(t)
	assert.Equal(t, f.account.ID.String()+"-v3-1", plaintext)
	assert.Equal(t, "Bearer", result.Token.TokenType)
	assert.Equal(t, model.ServiceAccountKindJWTBearer, result.AccountKind)
	assert.Equal(t, []string{"write"}, result.ExcessScopes, "the token carries the ceiling beyond the effective scopes")

	session := f.stored(t)
	assert.Equal(t, result.SessionID, session.ID)
	assert.Equal(t, id.PrincipalKindAgent, session.PrincipalKind)
	assert.Equal(t, f.agentID.String(), session.Principal.String())
	assert.Equal(t, f.account.ID, *session.ServiceAccountID)
	assert.Equal(t, int64(3), *session.ServiceAccountVersion)
	assert.Equal(t, []string{"read"}, session.RequestedScopes)
	assert.Equal(t, []string{"read", "write"}, session.Scope)
	assert.Empty(t, session.EncryptedRefreshToken)
	assert.Equal(t, storage.EncryptionContext{ServiceID: f.account.ServiceID}, session.EncryptionContext)
	assert.NotContains(t, string(session.EncryptedAccessToken), plaintext, "the session stores the token encrypted")
	decrypted, err := testutil.NewTestEncryptionAdapter(t).Decrypt(context.Background(), session.EncryptedAccessToken,
		domainencryption.NewServiceBranchKeySubject(f.account.ServiceID).EncryptionContext())
	require.NoError(t, err)
	assert.Equal(t, plaintext, string(decrypted))

	records := f.records(t)
	require.Len(t, records, 1)
	record := records[0]
	assert.Equal(t, "session.service_account.obtained", record["event"])
	assert.Equal(t, "service-account session obtained", record["msg"])
	assert.Equal(t, f.agentID.String(), record["agent_id"])
	assert.Equal(t, f.account.ServiceID.String(), record["service_id"])
	assert.Equal(t, f.account.ID.String(), record["service_account_id"])
	assert.Equal(t, session.ID.String(), record["session_id"])
	assert.Equal(t, "jwt_bearer", record["service_account_kind"])
	assert.Equal(t, false, record["replaced"])
	assert.Equal(t, "on_demand", record["triggered_by"])
	assert.Equal(t, "agent", record["subject_category"])
	assert.NotContains(t, record, "principal")
	assert.NotContains(t, f.logs.String(), plaintext, "no record contains the token")
}

func TestServiceAccountSession_SpanCarriesNoCredentialAndNamesTheErrorType(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.Background()) })

	f := newServiceAccountSessionFixture(t)
	_, plaintext := f.token(t)
	f.account.Scopes = []string{"write"}
	_, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountCeilingExceeded)
	f.accounts.err = errors.New("connection refused")
	_, err = f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountUnavailable)

	var spans []sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == "oauth2session.service_account_token" {
			spans = append(spans, span)
		}
	}
	require.Len(t, spans, 3)
	for _, span := range spans {
		for _, attr := range span.Attributes() {
			assert.NotContains(t, attr.Value.String(), plaintext, "no span attribute contains the token")
		}
	}
	assert.Equal(t, codes.Unset, spans[1].Status().Code, "a refusal is an outcome, not a span error")
	failed := spans[2]
	assert.Equal(t, codes.Error, failed.Status().Code)
	errorType := ""
	for _, attr := range failed.Attributes() {
		if attr.Key == "error.type" {
			errorType = attr.Value.AsString()
		}
	}
	assert.Equal(t, "account_repository_unavailable", errorType)
}

func TestServiceAccountSession_ReusesAReusableSession(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	first, firstToken := f.token(t)
	f.logs.Reset()
	f.request.EffectiveScopes = []string{"read"}
	second, secondToken := f.token(t)
	assert.Equal(t, firstToken, secondToken)
	assert.Equal(t, first.SessionID, second.SessionID)
	assert.Equal(t, int32(1), f.source.calls.Load())
	assert.Equal(t, 1, f.sessions.writes)
	assert.Empty(t, f.logs.String(), "a reused session writes no record")
}

func TestServiceAccountSession_ReplacesInPlace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(f *serviceAccountSessionFixture)
	}{
		{"another account", func(f *serviceAccountSessionFixture) {
			other := &model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: f.account.ServiceID, Kind: model.ServiceAccountKindJWTBearer,
				Scopes: []string{"read"}, Version: 1, Summary: f.account.Summary}
			f.accounts.accounts[other.ID] = other
			f.links.link(f.agentID, f.account.ServiceID, &other.ID)
			f.request.AccountID = other.ID
		}},
		{"another account version", func(f *serviceAccountSessionFixture) { f.account.Version = 4 }},
		{"other requested scopes", func(f *serviceAccountSessionFixture) { f.request.EffectiveScopes = []string{"read", "write"} }},
		{"expired session token", func(f *serviceAccountSessionFixture) {
			expired := f.now
			f.sessions.sessions[sessionKey(f.agentID, f.account.ServiceID)].AccessTokenExpiresAt = &expired
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			first, firstToken := f.token(t)
			f.logs.Reset()
			tc.change(f)
			second, secondToken := f.token(t)
			assert.NotEqual(t, firstToken, secondToken)
			assert.Equal(t, first.SessionID, second.SessionID, "replacement keeps the session ID")
			assert.Equal(t, int32(2), f.source.calls.Load())
			session := f.stored(t)
			assert.Equal(t, f.request.AccountID, *session.ServiceAccountID)
			assert.Equal(t, f.request.EffectiveScopes, session.RequestedScopes)
			records := f.records(t)
			require.Len(t, records, 1)
			assert.Equal(t, true, records[0]["replaced"])
		})
	}
}

func TestServiceAccountSession_ConcurrentRequestsObtainOneToken(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.source.delay = 50 * time.Millisecond
	var wg sync.WaitGroup
	tokens := make([]string, 8)
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
			if assert.NoError(t, err) {
				tokens[i], _ = result.Token.AccessToken.GetPlaintext()
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), f.source.calls.Load())
	for _, token := range tokens {
		assert.Equal(t, tokens[0], token)
	}
}

func TestServiceAccountSession_FlightKeyHoldsKindAccountVersionAndScopes(t *testing.T) {
	request := ServiceAccountTokenRequest{AgentID: id.NewAgentID(), ServiceID: id.NewServiceID(), AccountID: id.NewServiceAccountID(),
		EffectiveScopes: []string{"write", "read"}}
	account := &model.ServiceAccount{ID: request.AccountID, Version: 7}
	key := serviceAccountFlightKey(request, account)
	assert.Equal(t, "agent|"+request.AgentID.String()+"|"+request.ServiceID.String()+"|"+request.AccountID.String()+`|7|["read","write"]`, key)
	assert.True(t, strings.HasPrefix(key, "agent|"), "agent flights never share a key with human flights")
	other := *account
	other.Version = 8
	assert.NotEqual(t, key, serviceAccountFlightKey(request, &other))
}

func TestServiceAccountSession_RequestOfAnotherVersionDoesNotJoinAnOpenFlight(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.source.delay = 100 * time.Millisecond
	started := make(chan struct{})
	f.sessions.afterFind = func() {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	var first *ServiceAccountTokenResult
	done := make(chan struct{})
	go func() {
		defer close(done)
		var err error
		first, err = f.svc.ServiceAccountToken(context.Background(), f.request)
		assert.NoError(t, err)
	}()
	<-started
	f.accounts.mu.Lock()
	f.account.Version = 4
	f.accounts.mu.Unlock()
	second, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.NoError(t, err)
	<-done
	firstToken, _ := first.Token.AccessToken.GetPlaintext()
	secondToken, _ := second.Token.AccessToken.GetPlaintext()
	assert.NotEqual(t, firstToken, secondToken, "a request that checked a later account version never receives an earlier flight's token")
	assert.Contains(t, secondToken, "-v4-")
}

func TestServiceAccountSession_ExchangeTimeRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(f *serviceAccountSessionFixture)
		want   error
	}{
		{"account gone", func(f *serviceAccountSessionFixture) { delete(f.accounts.accounts, f.account.ID) }, ErrServiceAccountGone},
		{"ceiling lowered on the full account", func(f *serviceAccountSessionFixture) { f.account.Scopes = []string{"write"} }, ErrServiceAccountCeilingExceeded},
		{"unknown kind", func(f *serviceAccountSessionFixture) { f.account.Kind = "undefined" }, ErrServiceAccountKindUnsupported},
		{"stored JWT expired", func(f *serviceAccountSessionFixture) {
			expired := f.now
			f.account.CredentialExpiresAt = &expired
		}, ErrServiceAccountNotReady},
		{"account unreadable", func(f *serviceAccountSessionFixture) { f.accounts.err = errors.New("connection refused") }, ErrServiceAccountUnavailable},
		{"agent unlinked after the decision", func(f *serviceAccountSessionFixture) {
			f.links.link(f.agentID, f.account.ServiceID, nil)
		}, ErrServiceAccountGone},
		{"agent relinked to another account after the decision", func(f *serviceAccountSessionFixture) {
			other := id.NewServiceAccountID()
			f.links.link(f.agentID, f.account.ServiceID, &other)
		}, ErrServiceAccountGone},
		{"links unreadable", func(f *serviceAccountSessionFixture) { f.links.err = errors.New("connection refused") }, ErrServiceAccountUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			tc.change(f)
			result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
			require.ErrorIs(t, err, tc.want)
			assert.Nil(t, result)
			assert.Zero(t, f.source.calls.Load(), "no source call")
			assert.Zero(t, f.sessions.finds, "no session read")
			assert.Zero(t, f.sessions.locks)
		})
	}
}

func TestServiceAccountSession_ExpiredStoredJWTIsNeverReturnedFromASession(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.token(t)
	expired := f.now
	f.account.CredentialExpiresAt = &expired
	result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountNotReady)
	assert.Nil(t, result)
	assert.Equal(t, 1, f.sessions.finds, "the not-ready refusal comes before any session is considered")
}

func TestServiceAccountSession_TokenThatExpiredDuringRetrievalIsRefused(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	expired := f.now
	f.source.expiry = &expired
	result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountNotReady)
	assert.Nil(t, result)

	f.account.Summary.Format = model.CredentialFormatPrivateKey
	result, err = f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrRefreshedTokenExpired, "a token the provider issued ran out on the way")
	assert.Nil(t, result)
	var operationErr *OperationError
	require.ErrorAs(t, err, &operationErr)
	assert.Equal(t, OperationServiceAccountToken, operationErr.Metadata().Operation())
	assert.Equal(t, DetailRefreshedTokenExpired, operationErr.Metadata().Detail())
	assert.Zero(t, f.sessions.writes, "nothing is cached")
	f.account.Summary.Format = model.CredentialFormatSignedJWT

	live := f.now.Add(500 * time.Millisecond)
	f.source.expiry = &live
	f.sessions = newServiceAccountSessionRepoDouble()
	f.svc.sessions = f.sessions
	result, err = f.svc.ServiceAccountToken(context.Background(), f.request)
	require.NoError(t, err, "a live sub-second token is handed out")
	assert.Equal(t, &live, result.Token.ExpiresAt)

	f.source.expiry = nil
	f.sessions = newServiceAccountSessionRepoDouble()
	f.svc.sessions = f.sessions
	_, err = f.svc.ServiceAccountToken(context.Background(), f.request)
	require.NoError(t, err, "a token of unknown expiry is handed out")
}

func TestServiceAccountSession_FlightKeyEncodesScopesUnambiguously(t *testing.T) {
	request := ServiceAccountTokenRequest{AgentID: id.NewAgentID(), ServiceID: id.NewServiceID(), AccountID: id.NewServiceAccountID()}
	account := &model.ServiceAccount{ID: request.AccountID, Version: 1}
	spaced, split := request, request
	spaced.EffectiveScopes = []string{"a b"}
	split.EffectiveScopes = []string{"a", "b"}
	assert.NotEqual(t, serviceAccountFlightKey(spaced, account), serviceAccountFlightKey(split, account))
	reordered := request
	reordered.EffectiveScopes = []string{"b", "a", "b"}
	assert.Equal(t, serviceAccountFlightKey(split, account), serviceAccountFlightKey(reordered, account),
		"reordered or duplicated scopes still share a flight")
}

func TestServiceAccountSession_CanceledCallerStopsWaitingForASharedFlight(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.source.delay = 500 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	started := time.Now()
	result, err := f.svc.ServiceAccountToken(ctx, f.request)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, result)
	assert.Less(t, time.Since(started), 400*time.Millisecond, "the canceled caller returns without waiting for the source")

	// Join the acquisition that continues for other callers, so its encryption ends inside this
	// test and never overlaps another test's use of the encryption library.
	shared, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.NoError(t, err)
	assert.Equal(t, int32(1), f.source.calls.Load(), "the canceled caller's acquisition went on and served the next caller")
	assert.NotNil(t, shared)
}

func TestServiceAccountSession_OlderAcquisitionNeverReplacesANewerSession(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.account.Version = 4
	_, newer := f.token(t)
	f.logs.Reset()

	// A request that read the account before its rotation still holds version 3. Its ceiling
	// check covered only that version, so it receives neither its own superseded token nor the
	// newer one.
	f.account.Version = 3
	result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountUnavailable)
	assert.Nil(t, result)
	assert.Equal(t, int32(1), f.source.calls.Load(), "the superseded version is never acquired")
	session := f.stored(t)
	assert.Equal(t, int64(4), *session.ServiceAccountVersion, "the newer session stays cached")
	assert.Contains(t, newer, "-v4-")
	assert.Empty(t, f.records(t), "nothing was stored, so no session was obtained")
}

func TestServiceAccountSession_RelinkBeforeTheLockCachesNothingForTheOldAccount(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	successor := id.NewServiceAccountID()
	f.sessions.afterFind = func() { f.links.link(f.agentID, f.account.ServiceID, &successor) }

	result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountGone)
	assert.Nil(t, result)
	assert.Zero(t, f.source.calls.Load(), "the old account is not acquired once the agent links another")
	assert.Empty(t, f.sessions.sessions, "the old account's credential never takes the successor's slot")
}

func TestServiceAccountSession_SharedAcquisitionHasItsOwnLinkedRootSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.Background()) })

	f := newServiceAccountSessionFixture(t)
	f.token(t)

	var request, acquisition sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		switch span.Name() {
		case "oauth2session.service_account_token":
			request = span
		case "oauth2session.service_account_acquire":
			acquisition = span
		}
	}
	require.NotNil(t, request)
	require.NotNil(t, acquisition, "the shared acquisition outlives a canceled caller, so it has its own span")
	assert.False(t, acquisition.Parent().IsValid(), "a new root span")
	require.Len(t, acquisition.Links(), 1)
	assert.Equal(t, request.SpanContext().SpanID(), acquisition.Links()[0].SpanContext.SpanID(), "linked to the request that started it")
}

func TestServiceAccountSession_CredentialMustStayCurrentWhileTheLinkIsChecked(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	// The account rotates once, right after the first read of its credential.
	f.accounts.afterRead = func(reads int, account *model.ServiceAccount) {
		if reads == 1 {
			account.Version++
		}
	}
	_, token := f.token(t)
	assert.Contains(t, token, "-v4-", "the credential read before the rotation is never handed out; the retry reads the current one")
	assert.Equal(t, int64(4), *f.stored(t).ServiceAccountVersion)

	unstable := newServiceAccountSessionFixture(t)
	unstable.accounts.afterRead = func(_ int, account *model.ServiceAccount) { account.Version++ }
	result, err := unstable.svc.ServiceAccountToken(context.Background(), unstable.request)
	require.ErrorIs(t, err, ErrServiceAccountUnavailable, "an account that keeps changing fails closed")
	assert.Nil(t, result)
	assert.Zero(t, unstable.source.calls.Load(), "no credential is handed out")
}

func TestServiceAccountSession_StorageFailuresAreSessionErrors(t *testing.T) {
	failure := errors.New("connection refused")
	for _, tc := range []struct {
		name   string
		change func(f *serviceAccountSessionFixture)
		detail ErrorDetail
	}{
		{"session read", func(f *serviceAccountSessionFixture) { f.sessions.findErr = failure }, DetailRepositoryUnavailable},
		{"session lock", func(f *serviceAccountSessionFixture) { f.sessions.lockErr = failure }, DetailPersistenceFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			tc.change(f)
			_, err := f.svc.ServiceAccountToken(context.Background(), f.request)
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, tc.detail, operationErr.Metadata().Detail())
		})
	}
	f := newServiceAccountSessionFixture(t)
	f.source.err = errors.New("source failed")
	_, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.Error(t, err)
	_, ok := f.sessions.sessions[sessionKey(f.agentID, f.account.ServiceID)]
	assert.False(t, ok, "a failed source stores nothing")
}

// providerAccount turns the fixture's account into one whose tokens a provider issues.
func (f *serviceAccountSessionFixture) providerAccount(lifetime time.Duration) {
	f.account.Summary.Format = model.CredentialFormatPrivateKey
	f.account.CredentialExpiresAt = nil
	expiry := f.now.Add(lifetime)
	f.source.expiry = &expiry
}

func TestServiceAccountSession_ProviderTokensAreRenewedWithAMargin(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remaining time.Duration
		reused    bool
	}{
		{"more than the margin", 61 * time.Second, true},
		{"exactly the margin", 60 * time.Second, false},
		{"less than the margin", 59 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			f.providerAccount(tc.remaining)
			first, firstToken := f.token(t)
			f.source.expiry = new(f.now.Add(time.Hour))
			second, secondToken := f.token(t)
			assert.Equal(t, tc.reused, firstToken == secondToken)
			assert.Equal(t, first.SessionID, second.SessionID, "a renewal replaces the session in place")
			assert.Equal(t, model.NarrowingScope, second.Narrowing)
		})
	}
	t.Run("a stored JWT has no margin", func(t *testing.T) {
		f := newServiceAccountSessionFixture(t)
		f.source.expiry = new(f.now.Add(time.Second))
		f.token(t)
		f.token(t)
		assert.Equal(t, int32(1), f.source.calls.Load())
	})
}

func TestServiceAccountSession_TokenWithoutLifetimeIsHandedOutAndNotStored(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.providerAccount(30 * time.Second)
	f.source.scopes = []string{"read"}
	f.token(t)
	before := *f.stored(t)
	f.logs.Reset()
	f.source.expiry = nil

	result, plaintext := f.token(t)

	assert.True(t, result.SessionID.IsZero())
	assert.Nil(t, result.Token.ExpiresAt)
	assert.Contains(t, plaintext, "-2")
	assert.Equal(t, before, *f.stored(t), "the existing row stays as it is")
	assert.Equal(t, 1, f.sessions.writes)
	records := f.records(t)
	require.Len(t, records, 1)
	assert.ElementsMatch(t, []string{"time", "level", "msg", "event", "subject_category", "agent_id", "service_id", "service_account_id",
		"service_account_kind", "replaced", "triggered_by"}, slices.Collect(maps.Keys(records[0])), "no session_id")
	assert.Equal(t, false, records[0]["replaced"])
	require.Len(t, f.outcomes.outcomes, 2, "a token that is not stored was still obtained")
	assert.Empty(t, f.outcomes.outcomes[1].class)

	_, third := f.token(t)
	assert.NotEqual(t, plaintext, third, "every request obtains its own token")
}

func TestServiceAccountSession_ThreeHoursOfUseRenewOncePerLifetime(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	start := f.now
	f.providerAccount(time.Hour)
	for f.now.Before(start.Add(3 * time.Hour)) {
		f.source.expiry = new(f.now.Add(time.Hour))
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				result, err := f.svc.ServiceAccountToken(context.Background(), f.request)
				if assert.NoError(t, err) {
					assert.True(t, result.Token.ExpiresAt.After(f.now), "no expired token is handed out")
				}
			})
		}
		wg.Wait()
		f.now = f.now.Add(30 * time.Second)
	}
	assert.Equal(t, int32(4), f.source.calls.Load(), "the first token and one renewal 60 seconds before each expiry")
	assert.Len(t, f.outcomes.outcomes, 4)
}

func TestServiceAccountSession_AgentsOnOneAccountNeverShareASession(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.providerAccount(time.Hour)
	first, firstToken := f.token(t)
	other := id.NewAgentID()
	f.links.links[other] = map[id.ServiceID]id.ServiceAccountID{f.account.ServiceID: f.account.ID}
	f.request.AgentID = other
	second, secondToken := f.token(t)
	assert.NotEqual(t, first.SessionID, second.SessionID)
	assert.NotEqual(t, firstToken, secondToken)
}

func TestServiceAccountSession_ObtainedRecordKeySet(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.providerAccount(time.Hour)
	f.source.scopes = []string{"SENTINEL-access-token", "SENTINEL-other", "read", "write"}
	result, _ := f.token(t)
	assert.Equal(t, []string{"(outside ceiling)", "write"}, result.ExcessScopes, "text that only the provider states is never repeated")
	assert.Equal(t, []string{"(outside ceiling)", "read", "write"}, f.stored(t).Scope, "nor stored, so no broker version can log it")
	reused, _ := f.token(t)
	assert.Equal(t, result.ExcessScopes, reused.ExcessScopes)
	assert.NotContains(t, f.logs.String(), "SENTINEL")
	records := f.records(t)
	require.Len(t, records, 1)
	assert.ElementsMatch(t, []string{"time", "level", "msg", "event", "subject_category", "agent_id", "service_id", "service_account_id",
		"session_id", "service_account_kind", "replaced", "triggered_by"}, slices.Collect(maps.Keys(records[0])))
}

func TestServiceAccountSession_FailedRequestIsRecordedAndCachesNothing(t *testing.T) {
	failure := func(detail ErrorDetail, dependency Dependency) error {
		return NewOperationError(NewErrorMetadata(OperationServiceAccountToken, detail).WithDependency(dependency), errors.New("CAUSE"))
	}
	for _, tc := range []struct {
		class model.TokenRequestFailureClass
		err   error
	}{
		{model.TokenRequestProviderUnavailable, failure(DetailProviderUnavailable, DependencyProvider)},
		{model.TokenRequestProviderClientRejected, failure(DetailProviderClientRejected, DependencyProvider)},
		{model.TokenRequestProviderRejected, failure(DetailProviderRejected, DependencyProvider)},
		{model.TokenRequestProviderResponseInvalid, failure(DetailProviderResponseInvalid, DependencyProvider)},
		{model.TokenRequestSigningFailed, failure(DetailProviderUnavailable, DependencySigning)},
		{model.TokenRequestCredentialUnreadable, errUndecodableCredential},
		{model.TokenRequestConfiguration, failure(DetailConfiguration, DependencyNone)},
	} {
		t.Run(string(tc.class), func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			f.providerAccount(30 * time.Second)
			f.token(t)
			before := *f.stored(t)
			f.logs.Reset()
			f.now = f.now.Add(time.Second)
			f.source.err = tc.err

			_, err := f.svc.ServiceAccountToken(context.Background(), f.request)

			require.ErrorIs(t, err, tc.err)
			assert.Equal(t, before, *f.stored(t), "the session stays as it is")
			assert.Empty(t, f.logs.String())
			require.Len(t, f.outcomes.outcomes, 2)
			assert.Equal(t, tokenOutcome{accountID: f.account.ID, version: 3, at: f.now, class: tc.class}, f.outcomes.outcomes[1])
		})
	}
}

func TestServiceAccountSession_OnlyTokenRequestsAreRecorded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(f *serviceAccountSessionFixture)
		calls  int32
	}{
		{"stored JWT", func(f *serviceAccountSessionFixture) { f.account.Summary.Format = model.CredentialFormatSignedJWT }, 1},
		{"unreadable stored JWT", func(f *serviceAccountSessionFixture) {
			f.account.Summary.Format = model.CredentialFormatSignedJWT
			f.source.err = errUndecodableCredential
		}, 1},
		{"token expired before release", func(f *serviceAccountSessionFixture) { f.source.expiry = new(f.now) }, 1},
		{"service read failure", func(f *serviceAccountSessionFixture) {
			f.source.err = NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailRepositoryUnavailable).WithDependency(DependencyProviderRepository), errors.New("down"))
		}, 1},
		{"token that cannot be stored", func(f *serviceAccountSessionFixture) {
			f.svc.encryptor = failingEncryptor{}
		}, 1},
		{"session store unavailable", func(f *serviceAccountSessionFixture) { f.sessions.lockErr = errors.New("down") }, 0},
		{"ceiling refusal", func(f *serviceAccountSessionFixture) { f.request.EffectiveScopes = []string{"admin"} }, 0},
		{"link refusal", func(f *serviceAccountSessionFixture) { f.links.link(f.agentID, f.account.ServiceID, nil) }, 0},
		{"status refusal", func(f *serviceAccountSessionFixture) { f.account.CredentialExpiresAt = new(f.now) }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceAccountSessionFixture(t)
			f.providerAccount(time.Hour)
			tc.change(f)
			_, _ = f.svc.ServiceAccountToken(context.Background(), f.request)
			assert.Equal(t, tc.calls, f.source.calls.Load())
			assert.Empty(t, f.outcomes.outcomes)
		})
	}
	t.Run("reused session", func(t *testing.T) {
		f := newServiceAccountSessionFixture(t)
		f.providerAccount(time.Hour)
		f.token(t)
		f.token(t)
		assert.Equal(t, []tokenOutcome{{accountID: f.account.ID, version: 3, at: f.now}}, f.outcomes.outcomes, "one success for one token request")
	})
}

type failingEncryptor struct{ ports.EncryptionPort }

func (failingEncryptor) Encrypt(context.Context, []byte, map[string]string) ([]byte, error) {
	return nil, errors.New("key service down")
}

func TestServiceAccountSession_BlockedRecordingIsBounded(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.providerAccount(time.Hour)
	f.outcomes.blocked = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := f.svc.ServiceAccountToken(ctx, f.request)
	require.NoError(t, err)
	assert.False(t, result.SessionID.IsZero())
}

func TestServiceAccountSession_FailedRecordingDoesNotChangeTheResult(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	f.providerAccount(time.Hour)
	f.outcomes.err = storage.NewStorageError("record", storage.ErrorKindConnection, errors.New("RAW_CAUSE"), "down")

	_, plaintext := f.token(t)

	assert.NotEmpty(t, plaintext)
	records := f.records(t)
	require.Len(t, records, 2)
	record := records[1]
	delete(record, "time")
	assert.Equal(t, map[string]any{"level": "WARN", "msg": "service-account last token request not recorded",
		"event": "session.service_account.last_token_request_not_recorded", "service_id": f.account.ServiceID.String(),
		"service_account_id": f.account.ID.String(), "error_kind": "connection"}, record)

	f.source.err = errUndecodableCredential
	f.account.Version++
	_, err := f.svc.ServiceAccountToken(context.Background(), f.request)
	require.ErrorIs(t, err, ErrServiceAccountDecryption, "the failure stays the failure it was")
}
