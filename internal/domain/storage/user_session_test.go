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
