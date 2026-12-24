package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserSession_OwnershipValidation(t *testing.T) {
	agentID := id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000")
	serviceID := id.NewServiceID()
	for _, tc := range []struct {
		name      string
		kind      id.PrincipalKind
		principal id.Principal
		serviceID id.ServiceID
		wantErr   string
	}{
		{"human", id.PrincipalKindHuman, "alice", serviceID, ""},
		{"UUID-looking human", id.PrincipalKindHuman, id.Principal(agentID.String()), serviceID, ""},
		{"human maximum length", id.PrincipalKindHuman, id.Principal(strings.Repeat("a", 200)), serviceID, ""},
		{"human too long", id.PrincipalKindHuman, id.Principal(strings.Repeat("a", 201)), serviceID, "principal exceeds 200 characters"},
		{"missing principal", id.PrincipalKindHuman, "", serviceID, "principal is required"},
		{"missing service", id.PrincipalKindHuman, "alice", id.ServiceID{}, "service_id is required"},
		{"agent missing service", id.PrincipalKindAgent, id.Principal(agentID.String()), id.ServiceID{}, "service_id is required"},
		{"agent", id.PrincipalKindAgent, id.Principal(agentID.String()), serviceID, ""},
		{"missing kind", "", "alice", serviceID, "principal kind"},
		{"unknown kind", "machine", "alice", serviceID, "principal kind"},
		{"agent non-UUID", id.PrincipalKindAgent, "alice", serviceID, "canonical agent UUID"},
		{"agent uppercase", id.PrincipalKindAgent, id.Principal(strings.ToUpper(agentID.String())), serviceID, "canonical agent UUID"},
		{"agent compact", id.PrincipalKindAgent, id.Principal(strings.ReplaceAll(agentID.String(), "-", "")), serviceID, "canonical agent UUID"},
		{"agent zero", id.PrincipalKindAgent, "00000000-0000-0000-0000-000000000000", serviceID, "canonical agent UUID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := &UserSession{ID: id.NewSessionID(), PrincipalKind: tc.kind, Principal: tc.principal, ServiceID: tc.serviceID,
				EncryptedAccessToken: []byte{1, 2, 3}, TokenType: "Bearer", EncryptionContext: EncryptionContext{ServiceID: tc.serviceID}}
			if tc.kind == id.PrincipalKindAgent {
				withServiceAccountSource(session)
			}
			if tc.wantErr == "" {
				require.NoError(t, session.Validate())
				encoded, err := json.Marshal(session)
				require.NoError(t, err)
				assert.NotContains(t, string(encoded), "principal_kind", "unchanged human response contract")
				assert.Equal(t, EncryptionContext{ServiceID: tc.serviceID}, session.EncryptionContext)
			} else {
				require.ErrorContains(t, session.Validate(), tc.wantErr)
			}
		})
	}
}

func TestUserSession_AccessTokenExpiresBy(t *testing.T) {
	expiry := time.Date(2026, time.October, 8, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		expiry *time.Time
		by     time.Time
		want   bool
	}{
		{name: "no recorded expiry is never due", expiry: nil, by: expiry.Add(time.Hour), want: false},
		{name: "before expiry", expiry: &expiry, by: expiry.Add(-time.Second), want: false},
		{name: "at expiry", expiry: &expiry, by: expiry, want: true},
		{name: "after expiry", expiry: &expiry, by: expiry.Add(time.Second), want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := &UserSession{AccessTokenExpiresAt: tt.expiry}
			assert.Equal(t, tt.want, session.AccessTokenExpiresBy(tt.by))
		})
	}
}

func TestUserSession_AccessTokenExpiresByMatchesAccessTokenValidity(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	tests := []struct {
		name   string
		expiry *time.Time
	}{
		{name: "no recorded expiry", expiry: nil},
		{name: "expired token", expiry: &past},
		{name: "valid token", expiry: &future},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := &UserSession{AccessTokenExpiresAt: tt.expiry}
			assert.Equal(t, !session.HasValidAccessToken(), session.AccessTokenExpiresBy(now))
		})
	}
}

func withServiceAccountSource(session *UserSession) *UserSession {
	account := id.MustParseServiceAccountID("62000000-0000-4000-8000-000000000004")
	version := int64(3)
	session.ServiceAccountID = &account
	session.ServiceAccountVersion = &version
	session.RequestedScopes = []string{"read"}
	return session
}

func serviceAccountSession() *UserSession {
	serviceID := id.NewServiceID()
	return withServiceAccountSource(&UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindAgent,
		Principal: "550e8400-e29b-41d4-a716-446655440000", ServiceID: serviceID, EncryptedAccessToken: []byte{1},
		TokenType: "Bearer", EncryptionContext: EncryptionContext{ServiceID: serviceID}})
}

func TestUserSession_ServiceAccountSourceValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*UserSession)
		wantErr string
	}{
		{"complete agent session", func(*UserSession) {}, ""},
		{"agent session for a scope-less service", func(s *UserSession) { s.RequestedScopes = []string{} }, ""},
		{"agent session without account", func(s *UserSession) { s.ServiceAccountID = nil }, "service-account source"},
		{"agent session with zero account", func(s *UserSession) { s.ServiceAccountID = &id.ServiceAccountID{} }, "service-account source"},
		{"agent session without version", func(s *UserSession) { s.ServiceAccountVersion = nil }, "service-account source"},
		{"agent session with version zero", func(s *UserSession) { zero := int64(0); s.ServiceAccountVersion = &zero }, "service-account source"},
		{"agent session with nil requested scopes", func(s *UserSession) { s.RequestedScopes = nil }, "service-account source"},
		{"agent session with refresh token", func(s *UserSession) { s.EncryptedRefreshToken = []byte{9} }, "refresh token"},
		{"human session with account", func(s *UserSession) {
			s.PrincipalKind = id.PrincipalKindHuman
			s.ServiceAccountVersion, s.RequestedScopes = nil, nil
		}, "service-account source"},
		{"human session with version", func(s *UserSession) {
			s.PrincipalKind = id.PrincipalKindHuman
			s.ServiceAccountID, s.RequestedScopes = nil, nil
		}, "service-account source"},
		{"human session with empty requested scopes", func(s *UserSession) {
			s.PrincipalKind = id.PrincipalKindHuman
			s.ServiceAccountID, s.ServiceAccountVersion, s.RequestedScopes = nil, nil, []string{}
		}, "service-account source"},
		{"human session with refresh token", func(s *UserSession) {
			s.PrincipalKind = id.PrincipalKindHuman
			s.ServiceAccountID, s.ServiceAccountVersion, s.RequestedScopes = nil, nil, nil
			s.EncryptedRefreshToken = []byte{9}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := serviceAccountSession()
			tc.mutate(session)
			if tc.wantErr == "" {
				require.NoError(t, session.Validate())
			} else {
				require.ErrorContains(t, session.Validate(), tc.wantErr)
			}
		})
	}
}

func TestUserSession_Reusable(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	account := id.MustParseServiceAccountID("62000000-0000-4000-8000-000000000004")
	future, past := now.Add(time.Minute), now
	for _, tc := range []struct {
		name    string
		mutate  func(*UserSession)
		account id.ServiceAccountID
		version int64
		scopes  []string
		want    bool
	}{
		{"same account, version and scopes without expiry", func(*UserSession) {}, account, 3, []string{"read"}, true},
		{"same scopes in another order", func(s *UserSession) { s.RequestedScopes = []string{"write", "read"} }, account, 3, []string{"read", "write"}, true},
		{"unexpired token", func(s *UserSession) { s.AccessTokenExpiresAt = &future }, account, 3, []string{"read"}, true},
		{"empty scopes for a scope-less service", func(s *UserSession) { s.RequestedScopes = []string{} }, account, 3, nil, true},
		{"another account", func(*UserSession) {}, id.NewServiceAccountID(), 3, []string{"read"}, false},
		{"another account version", func(*UserSession) {}, account, 4, []string{"read"}, false},
		{"fewer scopes requested", func(*UserSession) {}, account, 3, []string{}, false},
		{"more scopes requested", func(*UserSession) {}, account, 3, []string{"read", "write"}, false},
		{"other scopes requested", func(*UserSession) {}, account, 3, []string{"write"}, false},
		{"token expired at now", func(s *UserSession) { s.AccessTokenExpiresAt = &past }, account, 3, []string{"read"}, false},
		{"human session", func(s *UserSession) { s.PrincipalKind = id.PrincipalKindHuman }, account, 3, []string{"read"}, false},
		{"session without source", func(s *UserSession) { s.ServiceAccountID = nil }, account, 3, []string{"read"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := serviceAccountSession()
			tc.mutate(session)
			assert.Equal(t, tc.want, session.Reusable(tc.account, tc.version, tc.scopes, now))
		})
	}
}

func TestSessionSweepSelection_Includes(t *testing.T) {
	now := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)
	selection := SessionSweepSelection{Now: now, Threshold: now.Add(2 * time.Hour), Lookahead: 2 * time.Hour, KeepAlive: 24 * time.Hour}
	soon := now.Add(time.Minute)
	session := func(lastByte byte, written time.Time, lifetime time.Duration) *UserSession {
		expiry := written.Add(lifetime)
		var sessionID id.SessionID
		sessionID[15] = lastByte
		return &UserSession{ID: sessionID, AccessTokenExpiresAt: &expiry, UpdatedAt: written}
	}
	tests := []struct {
		name    string
		session *UserSession
		want    bool
	}{
		{name: "no recorded expiry", session: &UserSession{UpdatedAt: now.Add(-48 * time.Hour)}, want: false},
		{name: "long-lived token expiring after the threshold", session: session(0, now.Add(-time.Hour), 4*time.Hour), want: false},
		{name: "long-lived token due within the lookahead", session: session(0, now.Add(-3*time.Hour), 4*time.Hour), want: true},
		{name: "token that lived exactly the lookahead", session: session(0, now.Add(-time.Hour), 2*time.Hour), want: true},
		{name: "short-lived token refreshed recently", session: session(0, now.Add(-50*time.Minute), 15*time.Minute), want: false},
		{name: "short-lived token refreshed a full interval ago", session: session(0, now.Add(-24*time.Hour), 15*time.Minute), want: true},
		{name: "short-lived token within its full interval", session: session(0, now.Add(-24*time.Hour+time.Microsecond), 15*time.Minute), want: false},
		{name: "short-lived token past its spread interval", session: session(0xff, now.Add(-13*time.Hour), 15*time.Minute), want: true},
		{name: "short-lived token within its spread interval", session: session(0xff, now.Add(-12*time.Hour), 15*time.Minute), want: false},
		{name: "token already expired when stored", session: session(0, now.Add(-time.Hour), -time.Minute), want: false},
		{name: "no recorded token write", session: &UserSession{AccessTokenExpiresAt: &soon}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, selection.Includes(tt.session))
		})
	}
}

func TestSessionSweepSelection_KeepAliveFor(t *testing.T) {
	selection := SessionSweepSelection{KeepAlive: 24 * time.Hour}
	var sessionID id.SessionID
	assert.Equal(t, 24*time.Hour, selection.KeepAliveFor(sessionID))
	sessionID[15] = 0x80
	assert.Equal(t, 18*time.Hour, selection.KeepAliveFor(sessionID))
	sessionID[15] = 0xff
	assert.Equal(t, 12*time.Hour+168750*time.Millisecond, selection.KeepAliveFor(sessionID))
	sessionID[0] = 0xff
	assert.Equal(t, 12*time.Hour+168750*time.Millisecond, selection.KeepAliveFor(sessionID), "only the last byte spreads the interval")
}
