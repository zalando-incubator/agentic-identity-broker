package oauth2session_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type fileIdentityFixture struct {
	*credentialSessionHarness
	binding   ports.CredentialFileBinding
	provider  *model.ThirdpartyOAuth2ProviderEntity
	principal id.Principal
	logs      *strings.Builder
}

// newFileIdentityFixture connects one principal to a filesystem service whose files hold
// client-A.
func newFileIdentityFixture(t *testing.T) *fileIdentityFixture {
	t.Helper()
	binding := credentialPair(t, "client-A", "secret-A")
	logs := new(strings.Builder)
	h := newCredentialSessionHarness(t, map[string]ports.CredentialFileBinding{"file-service": binding}, slog.New(slog.NewJSONHandler(logs, nil)))
	provider := h.register(t, model.CredentialSourceFilesystem, "file-service", "", "")
	principal := id.Principal("file-identity@example.com")
	f := &fileIdentityFixture{credentialSessionHarness: h, binding: binding, provider: provider, principal: principal, logs: logs}
	f.connect(t)
	return f
}

func (f *fileIdentityFixture) connect(t *testing.T) *storage.UserSession {
	t.Helper()
	flow := f.initiate(t, f.principal, f.provider.ID)
	return f.callback(t, f.principal, f.provider.ID, flow.StateToken)
}

func (f *fileIdentityFixture) stored(t *testing.T) *storage.UserSession {
	t.Helper()
	session, err := f.sessions.FindByPrincipalAndService(context.Background(), f.principal, f.provider.ID)
	require.NoError(t, err)
	require.NotNil(t, session)
	return session
}

// replace stores a changed copy of the principal's session.
func (f *fileIdentityFixture) replace(t *testing.T, change func(*storage.UserSession)) {
	t.Helper()
	updated := *f.stored(t)
	change(&updated)
	require.NoError(t, f.sessions.Create(context.Background(), &updated))
}

func (f *fileIdentityFixture) release(ctx context.Context) (string, error) {
	_, token, err := f.service.GetValidAccessTokenForService(ctx, f.principal, f.provider)
	return token, err
}

type credentialSourceRecord struct {
	operation string
	reason    string
	// sessionID and principal identify the session whose invalidation the record reports; they
	// are empty when the failure committed nothing to a session.
	sessionID string
	principal string
}

// credentialSourceRecords returns the credential_source_failed records and asserts that each one
// carries only the permitted fields.
func credentialSourceRecords(t *testing.T, logs string) []credentialSourceRecord {
	t.Helper()
	var records []credentialSourceRecord
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record["event"] != "session.oauth2.credential_source_failed" {
			continue
		}
		for field := range record {
			switch field {
			case "time", "level", "msg", "event", "service_id", "operation", "outcome", "reason", "oauth2_session", "session_id", "principal":
			default:
				assert.Failf(t, "unsafe credential audit field", "field %q must not be recorded", field)
			}
		}
		assert.Equal(t, "failed", record["outcome"])
		operation, _ := record["operation"].(string)
		reason, _ := record["reason"].(string)
		level := "ERROR"
		if reason == "identity_mismatch" || reason == "identity_missing" {
			level = "WARN"
		}
		assert.Equal(t, level, record["level"], "a client-ID difference is a fail-closed denial; an unreadable source needs operator action")
		sessionID, _ := record["session_id"].(string)
		principal, _ := record["principal"].(string)
		records = append(records, credentialSourceRecord{operation: operation, reason: reason, sessionID: sessionID, principal: principal})
	}
	return records
}

func assertNoFileIdentityLeak(t *testing.T, f *fileIdentityFixture, err error) {
	t.Helper()
	for _, sentinel := range []string{f.binding.ClientIDFile, f.binding.ClientSecretFile, "client-A", "client-B", "secret-A", "secret-B", "credential-access", "credential-refresh"} {
		assert.NotContains(t, f.logs.String(), sentinel)
		if err != nil {
			assert.NotContains(t, err.Error(), sentinel)
		}
	}
}

func TestClientIdentityAtRelease_UnreadableClientIDFileFailsWithoutWriting(t *testing.T) {
	cases := []struct {
		name   string
		reason model.CredentialSourceReason
		break_ func(t *testing.T, path string)
	}{
		{"not found", model.CredentialSourceReasonNotFound, func(t *testing.T, path string) { require.NoError(t, os.Remove(path)) }},
		{"empty", model.CredentialSourceReasonEmpty, func(t *testing.T, path string) { require.NoError(t, publishCredential(path, "  ")) }},
		{"not regular", model.CredentialSourceReasonNotRegular, func(t *testing.T, path string) {
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.Mkdir(path, 0o700))
		}},
		{"too large", model.CredentialSourceReasonTooLarge, func(t *testing.T, path string) {
			require.NoError(t, publishCredential(path, strings.Repeat("x", 65537)))
		}},
	}
	for _, tc := range cases {
		for _, legacy := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "", true: "/legacy session"}[legacy], func(t *testing.T) {
				f := newFileIdentityFixture(t)
				if legacy {
					f.replace(t, func(s *storage.UserSession) { s.UpstreamClientID = nil })
				}
				before := f.stored(t)
				require.True(t, before.HasValidAccessToken())
				requests := len(f.endpoint.captured(t))
				ids, pairs := f.reader.counts()
				tc.break_(t, f.binding.ClientIDFile)
				f.logs.Reset()

				token, err := f.release(context.Background())

				assertCredentialSourceReason(t, err, tc.reason)
				assertOperationMetadata(t, err, oauth2session.OperationSessionLookup, oauth2session.DetailCredentialSourceUnavailable)
				require.NotErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
				assert.Empty(t, token)
				gotIDs, gotPairs := f.reader.counts()
				assert.Equal(t, ids+1, gotIDs, "step 3 reads only the client-ID file")
				assert.Equal(t, pairs, gotPairs, "release never reads the secret file")
				assert.Len(t, f.endpoint.captured(t), requests)
				assert.Equal(t, before, f.stored(t), "an unreadable client-ID file writes nothing")
				assert.Equal(t, []credentialSourceRecord{{operation: "token_release", reason: string(tc.reason)}}, credentialSourceRecords(t, f.logs.String()))
				assertNoFileIdentityLeak(t, f, err)
			})
		}
	}
}

func TestClientIdentityAtRelease_MissingBindingFailsWithoutWriting(t *testing.T) {
	ctx := context.Background()
	h := newCredentialSessionHarness(t, map[string]ports.CredentialFileBinding{})
	provider := h.register(t, model.CredentialSourceFilesystem, "unbound-service", "", "")
	principal := id.Principal("unbound@example.com")
	established := id.ClientID("client-A")
	session := h.seedSession(t, principal, provider.ID, &established)
	valid := time.Now().Add(time.Hour)
	session.AccessTokenExpiresAt = &valid
	require.NoError(t, h.sessions.Create(ctx, session))
	before, err := h.sessions.FindByPrincipalAndService(ctx, principal, provider.ID)
	require.NoError(t, err)

	_, token, err := h.service.GetValidAccessTokenForService(ctx, principal, provider)

	assertCredentialSourceReason(t, err, model.CredentialSourceReasonMissingBinding)
	assert.Empty(t, token)
	after, err := h.sessions.FindByPrincipalAndService(ctx, principal, provider.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestClientIdentityAtRelease_ChangedOrMissingFileIdentityPersistsInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
		change func(t *testing.T, f *fileIdentityFixture)
	}{
		{"changed file client ID", "identity_mismatch", func(t *testing.T, f *fileIdentityFixture) {
			require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
		}},
		{"no established client ID", "identity_missing", func(t *testing.T, f *fileIdentityFixture) {
			f.replace(t, func(s *storage.UserSession) { s.UpstreamClientID = nil })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFileIdentityFixture(t)
			tc.change(t, f)
			before := f.stored(t)
			requests := len(f.endpoint.captured(t))
			_, pairs := f.reader.counts()
			f.logs.Reset()

			token, err := f.release(context.Background())

			assertClientIDInvalidated(t, err)
			assert.Empty(t, token)
			after := f.stored(t)
			require.NotNil(t, after.ClientIDInvalidatedAt, "a file-detected difference is persisted")
			assert.Equal(t, before.ID, after.ID)
			assert.Equal(t, before.EncryptedAccessToken, after.EncryptedAccessToken)
			assert.Equal(t, before.UpstreamClientID, after.UpstreamClientID)
			_, gotPairs := f.reader.counts()
			assert.Equal(t, pairs, gotPairs, "release never reads the secret file")
			assert.Len(t, f.endpoint.captured(t), requests, "detection sends no provider request")
			assert.Equal(t, []credentialSourceRecord{{operation: "token_release", reason: tc.reason, sessionID: before.ID.String(), principal: f.principal.String()}}, credentialSourceRecords(t, f.logs.String()))
			assertNoFileIdentityLeak(t, f, err)

			require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-A", "secret-A"))
			ids, _ := f.reader.counts()
			_, err = f.release(context.Background())
			assertClientIDInvalidated(t, err)
			gotIDs, _ := f.reader.counts()
			assert.Equal(t, ids, gotIDs, "a persisted invalidation rejects before any file read and survives a revert")
		})
	}
}

// publishCredentialGenerationFiles replaces the plain files of a credentialPair binding.
func publishCredentialGenerationFiles(binding ports.CredentialFileBinding, clientID, secret string) error {
	if err := publishCredential(binding.ClientIDFile, clientID); err != nil {
		return err
	}
	return publishCredential(binding.ClientSecretFile, secret)
}

func TestClientIdentityAtRelease_MatchingFileIdentityReleasesWithoutReadingTheSecret(t *testing.T) {
	f := newFileIdentityFixture(t)
	require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-A", "secret-rotated"))
	ids, pairs := f.reader.counts()
	requests := len(f.endpoint.captured(t))

	token, err := f.release(context.Background())

	require.NoError(t, err)
	assert.Equal(t, "credential-access", token)
	gotIDs, gotPairs := f.reader.counts()
	assert.Equal(t, ids+1, gotIDs)
	assert.Equal(t, pairs, gotPairs)
	assert.Len(t, f.endpoint.captured(t), requests)
	assert.Nil(t, f.stored(t).ClientIDInvalidatedAt)
}

func TestClientIdentityAtRelease_ReconnectBetweenReadAndWriteReleasesTheNewSession(t *testing.T) {
	f := newFileIdentityFixture(t)
	old := f.stored(t)
	require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
	var reconnected *storage.UserSession
	f.reader.onNextID(func() { reconnected = f.connect(t) })
	f.logs.Reset()

	session, token, err := f.service.GetValidAccessTokenForService(context.Background(), f.principal, f.provider)

	require.NoError(t, err, "a user who reconnected during the request is never told to reconnect")
	assert.Equal(t, "credential-access", token)
	require.NotNil(t, reconnected)
	assert.Equal(t, reconnected.ID, session.ID)
	current := f.stored(t)
	assert.NotEqual(t, old.CallbackID, current.CallbackID)
	assert.Nil(t, current.ClientIDInvalidatedAt, "a newer callback generation is never invalidated by an older comparison")
	require.NotNil(t, current.UpstreamClientID)
	assert.Equal(t, id.ClientID("client-B"), *current.UpstreamClientID)
	assert.Empty(t, credentialSourceRecords(t, f.logs.String()), "no invalidation was committed")
}

func TestClientIdentityAtRelease_ASecondReconnectDuringTheReevaluationReportsTheSessionChange(t *testing.T) {
	f := newFileIdentityFixture(t)
	require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
	f.reader.onNextID(func() {
		f.connect(t)
		require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-C", "secret-C"))
		f.reader.onNextID(func() { f.connect(t) })
	})
	f.logs.Reset()

	token, err := f.release(context.Background())

	assert.Empty(t, token)
	require.ErrorIs(t, err, oauth2session.ErrSessionChanged)
	require.NotErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
	var failure *oauth2session.OperationError
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, oauth2session.DetailSessionChanged, failure.Metadata().Detail())
	current := f.stored(t)
	assert.Nil(t, current.ClientIDInvalidatedAt)
	require.NotNil(t, current.UpstreamClientID)
	assert.Equal(t, id.ClientID("client-C"), *current.UpstreamClientID)
	assert.Empty(t, credentialSourceRecords(t, f.logs.String()), "no invalidation was committed")
	token, err = f.release(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "credential-access", token)
}

func TestClientIdentityAtRelease_ASupersededSessionOnTheRetryIsRejectedBeforeTheServiceRead(t *testing.T) {
	f := newFileIdentityFixture(t)
	require.NoError(t, publishCredential(f.binding.ClientIDFile, "client-B"))
	unavailable := errors.New("provider store unavailable")
	gets := 0
	f.reader.onNextID(func() {
		f.transition(t, f.provider.ID, model.CredentialSourceStored, "client-C", "secret-C")
		f.records.mu.Lock()
		f.records.getErr = unavailable
		gets = f.records.gets
		f.records.mu.Unlock()
	})
	requests := len(f.endpoint.captured(t))
	f.logs.Reset()

	token, err := f.release(context.Background())

	assert.Empty(t, token)
	assertClientIDInvalidated(t, err)
	require.NotErrorIs(t, err, unavailable)
	f.records.mu.Lock()
	assert.Equal(t, gets, f.records.gets, "the superseded session is rejected before a second service read")
	f.records.mu.Unlock()
	assert.Len(t, f.endpoint.captured(t), requests)
	assert.True(t, f.stored(t).ClientIdentitySuperseded)
	assert.Nil(t, f.stored(t).ClientIDInvalidatedAt, "the stale comparison writes nothing")
	assert.Equal(t, servicescope.UsabilityUnusableDefinitive, f.service.ServiceSessionSnapshot(context.Background(), f.principal, f.provider.ID).Usability)
}

func TestClientIdentityAtRelease_AdminSwitchToStoredBeforeTheSessionReadReevaluates(t *testing.T) {
	f := newFileIdentityFixture(t)
	resolved, err := f.providers.GetWithoutSecret(context.Background(), f.provider.ID)
	require.NoError(t, err)
	require.Equal(t, model.CredentialSourceFilesystem, resolved.CredentialSource)
	f.transition(t, f.provider.ID, model.CredentialSourceStored, "client-B", "secret-B")
	f.connect(t)
	reconnected := f.stored(t)
	require.NotNil(t, reconnected.UpstreamClientID)
	require.Equal(t, id.ClientID("client-B"), *reconnected.UpstreamClientID)

	session, token, err := f.service.GetValidAccessTokenForService(context.Background(), f.principal, resolved)

	require.NoError(t, err)
	assert.Equal(t, "credential-access", token)
	assert.Equal(t, reconnected.ID, session.ID)
	assert.Nil(t, f.stored(t).ClientIDInvalidatedAt, "a stale service state writes nothing")
}

func TestClientIdentityAtRefresh_ChangedFilePersistsBeforeTheSecretRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, f *fileIdentityFixture)
	}{
		{"secret file missing", func(t *testing.T, f *fileIdentityFixture) {
			require.NoError(t, publishCredential(f.binding.ClientIDFile, "client-B"))
			require.NoError(t, os.Remove(f.binding.ClientSecretFile))
		}},
		{"no refresh token", func(t *testing.T, f *fileIdentityFixture) {
			f.replace(t, func(s *storage.UserSession) { s.EncryptedRefreshToken = nil })
			require.NoError(t, publishCredential(f.binding.ClientIDFile, "client-B"))
		}},
	} {
		for _, operation := range []string{"forced refresh", "automatic refresh"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				f := newFileIdentityFixture(t)
				f.expire(t, f.principal, f.provider.ID)
				tc.prepare(t, f)
				requests := len(f.endpoint.captured(t))
				_, pairs := f.reader.counts()
				f.logs.Reset()

				var err error
				if operation == "forced refresh" {
					_, err = f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)
				} else {
					_, _, err = f.service.GetValidAccessToken(context.Background(), f.principal, f.provider.ID)
				}

				assertClientIDInvalidated(t, err)
				require.ErrorIs(t, err, oauth2session.ErrRefreshNotAvailable, "forced refresh maps to 409 refresh_unavailable")
				assert.NotNil(t, f.stored(t).ClientIDInvalidatedAt)
				_, gotPairs := f.reader.counts()
				assert.Equal(t, pairs, gotPairs, "steps 3 and 4 run before the pair read")
				assert.Len(t, f.endpoint.captured(t), requests)
				wantOperation := "refresh"
				if operation == "automatic refresh" {
					wantOperation = "token_release"
				}
				assert.Equal(t, []credentialSourceRecord{{operation: wantOperation, reason: "identity_mismatch", sessionID: f.stored(t).ID.String(), principal: f.principal.String()}}, credentialSourceRecords(t, f.logs.String()))
				assert.Empty(t, eventRecords(t, f.logs.String(), "session.oauth2.refresh_failed"), "the committed invalidation is logged once")
				assertNoFileIdentityLeak(t, f, err)
			})
		}
	}
}

func TestClientIdentityAtRefresh_MissingEstablishedIdentityPersistsInvalidation(t *testing.T) {
	f := newFileIdentityFixture(t)
	f.replace(t, func(s *storage.UserSession) { s.UpstreamClientID = nil })
	requests := len(f.endpoint.captured(t))
	_, pairs := f.reader.counts()
	f.logs.Reset()

	_, err := f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)

	assertClientIDInvalidated(t, err)
	assertOperationMetadata(t, err, oauth2session.OperationRefresh, oauth2session.DetailClientIDInvalidated)
	require.ErrorIs(t, err, oauth2session.ErrRefreshNotAvailable, "forced refresh maps to 409 refresh_unavailable")
	assert.NotNil(t, f.stored(t).ClientIDInvalidatedAt)
	_, gotPairs := f.reader.counts()
	assert.Equal(t, pairs, gotPairs, "steps 3 and 4 run before the pair read")
	assert.Len(t, f.endpoint.captured(t), requests)
	assert.Equal(t, []credentialSourceRecord{{operation: "refresh", reason: "identity_missing", sessionID: f.stored(t).ID.String(), principal: f.principal.String()}}, credentialSourceRecords(t, f.logs.String()))
	assert.Empty(t, eventRecords(t, f.logs.String(), "session.oauth2.refresh_failed"), "the committed invalidation is logged once")
	assertNoFileIdentityLeak(t, f, err)
}

func TestClientIdentityAtRefresh_UnreadableClientIDFileWritesNothing(t *testing.T) {
	f := newFileIdentityFixture(t)
	f.expire(t, f.principal, f.provider.ID)
	require.NoError(t, os.Remove(f.binding.ClientIDFile))
	before := f.stored(t)
	_, pairs := f.reader.counts()
	f.logs.Reset()

	_, err := f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)

	assertCredentialSourceReason(t, err, model.CredentialSourceReasonNotFound)
	assertOperationMetadata(t, err, oauth2session.OperationRefresh, oauth2session.DetailCredentialSourceUnavailable)
	assert.Equal(t, before, f.stored(t))
	_, gotPairs := f.reader.counts()
	assert.Equal(t, pairs, gotPairs)
	assert.Equal(t, []credentialSourceRecord{{operation: "refresh", reason: "not_found"}}, credentialSourceRecords(t, f.logs.String()))
}

func TestClientIdentityAtRefresh_LegacyTransitionedStoredRefusalIsNotPersisted(t *testing.T) {
	f := newFileIdentityFixture(t)
	f.transition(t, f.provider.ID, model.CredentialSourceStored, "client-A", "secret-A")
	provider, err := f.providers.GetWithoutSecret(context.Background(), f.provider.ID)
	require.NoError(t, err)
	require.True(t, provider.CredentialSourceTransitioned)
	f.replace(t, func(s *storage.UserSession) {
		s.UpstreamClientID = nil
		s.ClientIdentityEpoch = provider.ClientIdentityEpoch
	})

	_, err = f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)

	assertCredentialSourceReason(t, err, model.CredentialSourceReasonIdentityMissing)
	assert.Nil(t, f.stored(t).ClientIDInvalidatedAt, "a stored service's legacy refusal is not persisted")
	_, token, err := f.service.GetValidAccessToken(context.Background(), f.principal, f.provider.ID)
	require.NoError(t, err)
	assert.Equal(t, "credential-access", token, "the still-valid access token stays releasable")
}

func TestClientIdentitySweep_FirstDetectionPersistsAndCountsFailed(t *testing.T) {
	for _, hasRefresh := range []bool{true, false} {
		t.Run(map[bool]string{true: "with refresh token", false: "without refresh token"}[hasRefresh], func(t *testing.T) {
			f := newFileIdentityFixture(t)
			soon := time.Now().Add(time.Minute)
			f.replace(t, func(s *storage.UserSession) {
				s.AccessTokenExpiresAt = &soon
				if !hasRefresh {
					s.EncryptedRefreshToken = nil
				}
			})
			require.NoError(t, publishCredential(f.binding.ClientIDFile, "client-B"))
			requests := len(f.endpoint.captured(t))
			sweeper := oauth2session.NewSessionSweepService(f.sessions, f.service, slog.New(slog.NewJSONHandler(f.logs, nil)))
			ids, pairs := f.reader.counts()

			preview, err := sweeper.Sweep(context.Background(), oauth2session.SweepRequest{Lookahead: 5 * time.Minute, DryRun: true})
			require.NoError(t, err)
			assert.Equal(t, 1, preview.TotalEvaluated)
			gotIDs, gotPairs := f.reader.counts()
			assert.Equal(t, ids, gotIDs, "a dry run reads no file")
			assert.Equal(t, pairs, gotPairs)
			assert.Nil(t, f.stored(t).ClientIDInvalidatedAt, "a dry run writes nothing")

			f.logs.Reset()
			result, err := sweeper.Sweep(context.Background(), oauth2session.SweepRequest{Lookahead: 5 * time.Minute})
			require.NoError(t, err)
			assertSweepCounts(t, result, 0, 0, 1, false)
			assert.NotNil(t, f.stored(t).ClientIDInvalidatedAt)
			assert.Contains(t, f.logs.String(), `"failure_detail":"client_id_invalidated"`)
			assert.Equal(t, []credentialSourceRecord{{operation: "refresh", reason: "identity_mismatch", sessionID: f.stored(t).ID.String(), principal: f.principal.String()}}, credentialSourceRecords(t, f.logs.String()))
			assert.Empty(t, eventRecords(t, f.logs.String(), "session.oauth2.refresh_failed"), "the committed invalidation is logged once")
			assert.Len(t, f.endpoint.captured(t), requests)
			_, gotPairs = f.reader.counts()
			assert.Equal(t, pairs, gotPairs)
			assertNoFileIdentityLeak(t, f, nil)

			next, err := sweeper.Sweep(context.Background(), oauth2session.SweepRequest{Lookahead: 5 * time.Minute})
			require.NoError(t, err)
			assert.Zero(t, next.TotalEvaluated, "later sweeps exclude the invalidated session")
		})
	}
}

func TestClientIdentityAtRefresh_PairReadDifferenceAfterTheClientIDCheckPersists(t *testing.T) {
	for _, commit := range []bool{true, false} {
		t.Run(map[bool]string{true: "commit", false: "rollback"}[commit], func(t *testing.T) {
			f := newFileIdentityFixture(t)
			requests := len(f.endpoint.captured(t))
			f.reader.onNextID(func() {
				assert.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
			})
			sessions := f.sessions
			var recordedInside []credentialSourceRecord
			var start int
			sessions.insideLock = func(entering bool) {
				if entering {
					start = len(f.logs.String())
					return
				}
				recordedInside = append(recordedInside, credentialSourceRecords(t, f.logs.String()[start:])...)
			}
			if !commit {
				sessions.commitErr = errors.New("commit failed")
			}
			f.logs.Reset()

			_, err := f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)

			assert.Empty(t, recordedInside, "the session lock is held while the transaction is open")
			assert.Len(t, f.endpoint.captured(t), requests)
			sessions.commitErr = nil
			if !commit {
				var failure *oauth2session.OperationError
				require.ErrorAs(t, err, &failure)
				assert.Equal(t, oauth2session.DetailPersistenceFailed, failure.Metadata().Detail())
				require.NotErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
				assert.Nil(t, f.stored(t).ClientIDInvalidatedAt, "a rolled-back invalidation leaves no durable marker")
				assert.Empty(t, credentialSourceRecords(t, f.logs.String()), "no event describes an invalidation that did not persist")
				return
			}
			assertClientIDInvalidated(t, err)
			require.ErrorIs(t, err, oauth2session.ErrRefreshNotAvailable)
			assert.NotNil(t, f.stored(t).ClientIDInvalidatedAt, "the locked row and verified binding make the pair-read difference persistent")
			assert.Equal(t, []credentialSourceRecord{{operation: "refresh", reason: "identity_mismatch", sessionID: f.stored(t).ID.String(), principal: f.principal.String()}}, credentialSourceRecords(t, f.logs.String()))
			assert.Empty(t, eventRecords(t, f.logs.String(), "session.oauth2.refresh_failed"), "the committed invalidation is logged once")
		})
	}
}

func TestClientIdentityAtRefresh_AnOlderRefreshNeverInvalidatesAReconnect(t *testing.T) {
	f := newFileIdentityFixture(t)
	requests := len(f.endpoint.captured(t))
	sessions := f.sessions
	reconnectedID := id.ClientID("client-B")
	var reconnect sync.Once
	sessions.beforeLock = func() {
		// Another replica, whose mount holds client-B, reconnects the user after this refresh
		// read the provider and before it takes the session lock.
		reconnect.Do(func() {
			f.replace(t, func(session *storage.UserSession) {
				session.CallbackID = "callback-B"
				session.UpstreamClientID = &reconnectedID
			})
		})
	}
	f.logs.Reset()

	_, err := f.service.ForceRefreshSession(context.Background(), f.principal, f.provider.ID)

	requireSessionChanged(t, err, f.logs.String())
	records := logRecords(t, f.logs.String())
	var failures []map[string]any
	for _, record := range records {
		assert.NotEqual(t, "ERROR", record["level"], "a reconnect race is not a broker failure: %v", record["event"])
		if record["event"] == "session.oauth2.refresh_failed" {
			failures = append(failures, record)
		}
	}
	require.Len(t, failures, 1)
	assert.Equal(t, "WARN", failures[0]["level"], "a reconnect race is not a broker failure")
	assert.Equal(t, string(oauth2session.DetailSessionChanged), failures[0]["oauth2_session"].(map[string]any)["failure_detail"])
	stored := f.stored(t)
	assert.Equal(t, "callback-B", stored.CallbackID)
	assert.Nil(t, stored.ClientIDInvalidatedAt, "a refresh that started from the replaced generation writes nothing")
	assert.Len(t, f.endpoint.captured(t), requests, "a refresh that started from the replaced generation calls no provider")
	assert.Empty(t, credentialSourceRecords(t, f.logs.String()))

	require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
	token, err := f.release(context.Background())
	require.NoError(t, err)
	assert.NotEmpty(t, token)
}

func logRecords(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

// eventRecords returns the log records of one event.
func eventRecords(t *testing.T, logs, event string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, record := range logRecords(t, logs) {
		if record["event"] == event {
			records = append(records, record)
		}
	}
	return records
}

// requireSessionChanged asserts the transient session-change failure: neither a storage outage
// nor a reason for the user to reconnect.
func requireSessionChanged(t *testing.T, err error, logs string) {
	t.Helper()
	var failure *oauth2session.OperationError
	require.ErrorAs(t, err, &failure)
	metadata := failure.Metadata()
	assert.Equal(t, oauth2session.OperationRefresh, metadata.Operation())
	assert.Equal(t, oauth2session.DetailSessionChanged, metadata.Detail())
	assert.Equal(t, oauth2session.KindSession, metadata.Kind())
	assert.Equal(t, oauth2session.DependencyNone, metadata.Dependency())
	require.ErrorIs(t, err, oauth2session.ErrSessionChanged)
	for _, reauthentication := range []error{oauth2session.ErrClientIDInvalidated, oauth2session.ErrRefreshRejected, oauth2session.ErrRefreshNotAvailable, oauth2session.ErrSessionNotFound} {
		require.NotErrorIs(t, err, reauthentication)
	}
	assert.NotContains(t, logs, string(oauth2session.DetailRepositoryUnavailable))
}

func TestClientIdentityAtRelease_ASupersededRequestNeverActsOnTheReplacement(t *testing.T) {
	for _, method := range []string{"GetValidAccessToken", "GetValidAccessTokenForService"} {
		t.Run(method, func(t *testing.T) {
			f := newFileIdentityFixture(t)
			expired := time.Now().Add(-time.Minute)
			f.replace(t, func(session *storage.UserSession) { session.AccessTokenExpiresAt = &expired })
			requests := len(f.endpoint.captured(t))
			sessions := f.sessions
			reconnectedID := id.ClientID("client-B")
			var reconnect sync.Once
			sessions.beforeLock = func() {
				// This replica's mount still holds client-A. Another replica reconnects the user on
				// client-B after this request passed its file check and before its refresh locks.
				reconnect.Do(func() {
					f.replace(t, func(session *storage.UserSession) {
						session.CallbackID = "callback-B"
						session.UpstreamClientID = &reconnectedID
					})
				})
			}
			release := func() (string, error) {
				if method == "GetValidAccessToken" {
					_, token, err := f.service.GetValidAccessToken(context.Background(), f.principal, f.provider.ID)
					return token, err
				}
				return f.release(context.Background())
			}
			f.logs.Reset()

			token, err := release()

			requireSessionChanged(t, err, f.logs.String())
			assert.Empty(t, token)
			stored := f.stored(t)
			assert.Equal(t, "callback-B", stored.CallbackID)
			assert.Nil(t, stored.ClientIDInvalidatedAt, "a request whose session was replaced must not act on the replacement")
			assert.Len(t, f.endpoint.captured(t), requests, "the superseded request calls no provider")
			assert.Empty(t, credentialSourceRecords(t, f.logs.String()))

			sessions.beforeLock = nil
			require.NoError(t, publishCredentialGenerationFiles(f.binding, "client-B", "secret-B"))
			token, err = release()
			require.NoError(t, err)
			assert.NotEmpty(t, token)
		})
	}
}

func TestClientIdentityUsability_FileClientIDCheckDecidesTheVirtualScopeOutcome(t *testing.T) {
	f := newFileIdentityFixture(t)
	require.NoError(t, os.Remove(f.binding.ClientIDFile))
	snapshot := f.service.ServiceSessionSnapshot(context.Background(), f.principal, f.provider.ID)
	assert.Equal(t, servicescope.UsabilityUnverifiableTransient, snapshot.Usability, "an unreadable client-ID file is transient")
	assert.Nil(t, f.stored(t).ClientIDInvalidatedAt)

	require.NoError(t, publishCredential(f.binding.ClientIDFile, "client-B"))
	snapshot = f.service.ServiceSessionSnapshot(context.Background(), f.principal, f.provider.ID)
	assert.Equal(t, servicescope.UsabilityUnusableDefinitive, snapshot.Usability, "a changed client-ID file is definitive")
	assert.NotNil(t, f.stored(t).ClientIDInvalidatedAt)
}
