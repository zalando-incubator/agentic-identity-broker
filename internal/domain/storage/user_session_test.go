package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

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
