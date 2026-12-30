package oauth2session_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestForceRefreshRefusesAnInvalidatedSessionWithoutAProviderRequestOrSecretDecryption(t *testing.T) {
	invalidatedAt := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name   string
		mutate func(*storage.UserSession)
	}{
		{name: "persisted invalidation", mutate: func(s *storage.UserSession) { s.ClientIDInvalidatedAt = &invalidatedAt }},
		{name: "derived invalidation", mutate: func(s *storage.UserSession) { s.UpstreamClientID = new(id.ClientID("previous-client")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			logs := new(strings.Builder)
			service, _, sessions, _, _, services := setupServiceWithHTTPClient(t, nil, &http.Client{}, slog.New(slog.NewJSONHandler(logs, nil)))
			principal := id.Principal("force@example.com")
			serviceID := id.NewServiceID()
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer upstream.Close()
			provider := createTestService(serviceID)
			provider.Endpoints.TokenEndpoint = upstream.URL
			require.NoError(t, services.Create(ctx, provider))
			storeClientIdentitySession(t, sessions, principal, serviceID, -time.Minute, tc.mutate)
			logs.Reset()

			summary, err := service.ForceRefreshSession(ctx, principal, serviceID)

			assert.Nil(t, summary)
			require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
			require.ErrorIs(t, err, oauth2session.ErrRefreshNotAvailable)
			require.ErrorIs(t, err, oauth2session.ErrReauthenticationRequired)
			assert.Zero(t, calls.Load())
			assert.NotContains(t, logs.String(), "service.thirdparty.secret_decrypted", "an invalidated session needs no client secret")
			var failures []map[string]any
			for _, record := range logRecords(t, logs.String()) {
				if record["event"] == "session.oauth2.refresh_failed" {
					failures = append(failures, record)
				}
			}
			require.Len(t, failures, 1)
			assert.Equal(t, "WARN", failures[0]["level"], "a fail-closed denial logs at WARN")
			assert.Equal(t, string(oauth2session.DetailClientIDInvalidated), failures[0]["oauth2_session"].(map[string]any)["failure_detail"])
		})
	}
}

func TestRefreshDecryptsNoSecretForASessionInvalidatedAfterItsFirstRead(t *testing.T) {
	for _, entry := range []string{"ForceRefreshSession", "GetValidAccessToken"} {
		t.Run(entry, func(t *testing.T) {
			ctx := context.Background()
			logs := new(strings.Builder)
			service, _, sessions, _, _, services := setupServiceWithHTTPClient(t, nil, &http.Client{}, slog.New(slog.NewJSONHandler(logs, nil)))
			principal := id.Principal("interleaved@example.com")
			serviceID := id.NewServiceID()
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer upstream.Close()
			provider := createTestService(serviceID)
			provider.Endpoints.TokenEndpoint = upstream.URL
			require.NoError(t, services.Create(ctx, provider))
			storeClientIdentitySession(t, sessions, principal, serviceID, -time.Minute, nil)
			repo := sessions
			var invalidate sync.Once
			repo.beforeLock = func() {
				// Another replica persists a file-detected invalidation after this request's first read.
				invalidate.Do(func() {
					invalidatedAt := time.Now()
					repo.mu.Lock()
					repo.sessions[testSessionKey{principal, serviceID}].ClientIDInvalidatedAt = &invalidatedAt
					repo.mu.Unlock()
				})
			}
			logs.Reset()

			var err error
			if entry == "ForceRefreshSession" {
				_, err = service.ForceRefreshSession(ctx, principal, serviceID)
			} else {
				_, _, err = service.GetValidAccessToken(ctx, principal, serviceID)
			}

			require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
			assert.Zero(t, calls.Load())
			assert.NotContains(t, logs.String(), "service.thirdparty.secret_decrypted", "the locked invalidation check runs before the client secret is decrypted")
		})
	}
}

func TestRefreshRecordsEachSecretDecryptionOnceAfterTheSessionTransaction(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		commitErr error
	}{
		{name: "committed refresh", status: http.StatusOK},
		{name: "rolled-back commit", status: http.StatusOK, commitErr: errors.New("commit failed")},
		{name: "failed provider request", status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			logs := new(strings.Builder)
			service, _, sessions, _, _, services := setupServiceWithHTTPClient(t, nil, &http.Client{}, slog.New(slog.NewJSONHandler(logs, nil)))
			principal := id.Principal("audit@example.com")
			serviceID := id.NewServiceID()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
					return
				}
				sweepSuccess(w)
			}))
			defer upstream.Close()
			provider := createTestService(serviceID)
			provider.Endpoints.TokenEndpoint = upstream.URL
			require.NoError(t, services.Create(ctx, provider))
			storeClientIdentitySession(t, sessions, principal, serviceID, -time.Minute, nil)
			repo := sessions
			repo.commitErr = tc.commitErr
			var inside []string
			var start int
			repo.insideLock = func(entering bool) {
				if entering {
					start = len(logs.String())
					return
				}
				inside = append(inside, logs.String()[start:])
			}
			logs.Reset()

			_, err := service.ForceRefreshSession(ctx, principal, serviceID)

			if tc.status == http.StatusOK && tc.commitErr == nil {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.NotEmpty(t, inside)
			for _, written := range inside {
				assert.NotContains(t, written, "service.thirdparty.secret_decrypted", "no audit is written while the session transaction is open")
			}
			assert.Equal(t, 1, strings.Count(logs.String(), `"event":"service.thirdparty.secret_decrypted"`), "the one decryption is recorded once, whatever the transaction outcome")
		})
	}
}

func TestSessionSweepNeverEvaluatesAnInvalidatedSession(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "real run", true: "dry run"}[dryRun], func(t *testing.T) {
			f := newSweepFixture(t)
			var upstreamCalls atomic.Int32
			f.provider(func(w http.ResponseWriter, _ *http.Request) {
				upstreamCalls.Add(1)
				sweepSuccess(w)
			})
			expired := time.Now().Add(-time.Minute)
			invalidatedAt := time.Now().Add(-time.Hour)
			for n, hasRefresh := range map[int]bool{1: true, 2: false} {
				session := f.seed(n, &expired, nil, hasRefresh)
				session.ClientIDInvalidatedAt = &invalidatedAt
				require.NoError(t, f.repo.Create(context.Background(), session))
			}
			f.seed(3, &expired, nil, true)

			result, err := f.sweeper().Sweep(context.Background(), oauth2session.SweepRequest{DryRun: dryRun})

			require.NoError(t, err)
			assertSweepCounts(t, result, 1, 0, 0, dryRun)
			if dryRun {
				assert.Zero(t, upstreamCalls.Load())
			} else {
				assert.Equal(t, int32(1), upstreamCalls.Load(), "only the current session is refreshed")
			}
		})
	}
}

func TestSessionSweepSkipsCandidateInvalidatedAfterSelection(t *testing.T) {
	for _, hasRefresh := range []bool{true, false} {
		name := "without refresh token"
		if hasRefresh {
			name = "with refresh token"
		}
		t.Run(name, func(t *testing.T) {
			f := newSweepFixture(t)
			var upstreamCalls atomic.Int32
			f.provider(func(w http.ResponseWriter, _ *http.Request) {
				upstreamCalls.Add(1)
				sweepSuccess(w)
			})
			expired := time.Now().Add(-time.Minute)
			seeded := f.seed(1, &expired, nil, hasRefresh)
			f.expiry.afterList = func(_ int, _ []*storage.UserSession) {
				invalidatedAt := time.Now()
				updated := *seeded
				updated.ClientIDInvalidatedAt = &invalidatedAt
				require.NoError(t, f.repo.Create(context.Background(), &updated))
			}

			result, err := f.sweeper().Sweep(context.Background(), oauth2session.SweepRequest{})

			require.NoError(t, err)
			assertSweepCounts(t, result, 0, 1, 0, false)
			assert.Zero(t, upstreamCalls.Load(), "a candidate invalidated after selection must not reach the provider")
		})
	}
}
