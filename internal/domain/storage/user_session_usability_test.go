package storage

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

func TestUserSession_RequiresReauthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		past, future := now.Add(-time.Second), now.Add(time.Second)
		for _, tc := range []struct {
			name         string
			accessExpiry *time.Time
			rejectedAt   *time.Time
			refresh      []byte
			wantRequired bool
		}{
			{name: "access-only valid", accessExpiry: &future},
			{name: "access-only spent", accessExpiry: &past, wantRequired: true},
			{name: "access expires now", accessExpiry: &now, wantRequired: true},
			{name: "unknown access expiry"},
			{name: "refreshable with spent access", accessExpiry: &past, refresh: []byte("refresh")},
			{name: "refreshable with unknown access expiry", refresh: []byte("refresh")},
			{name: "rejected with spent access", accessExpiry: &past, rejectedAt: &past, refresh: []byte("refresh"), wantRequired: true},
			{name: "rejected with valid access", accessExpiry: &future, rejectedAt: &past, refresh: []byte("refresh"), wantRequired: true},
			{name: "rejected with unknown access expiry", rejectedAt: &past, refresh: []byte("refresh"), wantRequired: true},
		} {
			session := &UserSession{AccessTokenExpiresAt: tc.accessExpiry, RefreshRejectedAt: tc.rejectedAt, EncryptedRefreshToken: tc.refresh}
			assert.Equal(t, tc.wantRequired, session.RequiresReauthentication(), tc.name)
			assert.Equal(t, tc.rejectedAt == nil && len(tc.refresh) > 0, session.CanRefresh(), tc.name)
			summary := NewUserSessionSummary(session, "provider", 0)
			assert.Equal(t, tc.wantRequired, summary.RequiresReauthentication, tc.name)
			assert.Equal(t, tc.wantRequired, summary.IsExpired, tc.name)
		}
	})
}

func TestUserSession_ClientIDInvalidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		past, future := now.Add(-time.Second), now.Add(time.Hour)
		for _, tc := range []struct {
			name          string
			superseded    bool
			invalidatedAt *time.Time
			rejectedAt    *time.Time
			want          bool
		}{
			{name: "usable"},
			{name: "superseded", superseded: true, want: true},
			{name: "persisted invalidation", invalidatedAt: &past, want: true},
			{name: "superseded and persisted", superseded: true, invalidatedAt: &past, want: true},
			{name: "superseded and refresh rejected", superseded: true, rejectedAt: &past, want: true},
		} {
			session := &UserSession{
				AccessTokenExpiresAt:     &future,
				EncryptedRefreshToken:    []byte("refresh"),
				RefreshRejectedAt:        tc.rejectedAt,
				ClientIdentitySuperseded: tc.superseded,
				ClientIDInvalidatedAt:    tc.invalidatedAt,
			}
			assert.Equal(t, tc.want, session.ClientIDInvalidated(), tc.name)
			assert.Equal(t, tc.want || tc.rejectedAt != nil, session.RequiresReauthentication(), tc.name)
			assert.Equal(t, !tc.want && tc.rejectedAt == nil, session.CanRefresh(), tc.name)
			assert.True(t, session.HasValidAccessToken(), "the stored access-token expiry is unchanged: %s", tc.name)
			summary := NewUserSessionSummary(session, "provider", 0)
			assert.Equal(t, tc.want || tc.rejectedAt != nil, summary.RequiresReauthentication, tc.name)
			assert.Equal(t, tc.want || tc.rejectedAt != nil, summary.IsExpired, tc.name)
			assert.False(t, summary.AccessTokenExpired, "access_token_expired keeps reporting the stored expiry: %s", tc.name)
		}
	})
}

func TestRequiresReauthenticationProjection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		future := time.Now().Add(time.Hour)
		assert.False(t, RequiresReauthentication(&future, false, false, true))
		assert.True(t, RequiresReauthentication(&future, false, true, true), "a client-ID invalidation requires reauthentication")
		assert.True(t, RequiresReauthentication(&future, true, false, true))
	})
}

func TestUserSessionJSONOmitsClientIdentity(t *testing.T) {
	invalidatedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	established := id.ClientID("established-client-id")
	session := &UserSession{
		UpstreamClientID:         &established,
		ClientIdentityEpoch:      7,
		ClientIDInvalidatedAt:    &invalidatedAt,
		ClientIdentitySuperseded: true,
		LockedService:            &LockedServiceState{Version: 3, CredentialSource: model.CredentialSourceStored},
	}
	encoded, err := json.Marshal(session)
	require.NoError(t, err)
	for _, forbidden := range []string{"established-client-id", "client_identity", "ClientIdentity", "invalidated", "Invalidated", "LockedService", "locked_service", "ServiceBinding", "service_binding", "2026-12-01T10:00:00Z"} {
		assert.NotContains(t, string(encoded), forbidden)
	}
}
