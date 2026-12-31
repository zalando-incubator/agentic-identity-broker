package tokenexchange

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestExchange_PreservesKnownSubsecondExpiry(t *testing.T) {
	for _, known := range []bool{false, true} {
		name := "unknown expiry"
		if known {
			name = "known subsecond expiry"
		}
		t.Run(name, func(t *testing.T) {
			session := &storage.UserSession{EncryptedAccessToken: []byte("access"), TokenType: "Bearer"}
			repo := &MockSessionRepository{session: session}
			fixture := newExchangeFixture(t, exchangeFixtureConfig{sessionRepo: repo, encryption: &MockEncryption{}})
			if known {
				expiry := time.Now().Add(900 * time.Millisecond)
				session.AccessTokenExpiresAt = &expiry
			}
			response, err := fixture.svc.Exchange(context.Background(), fixture.req)
			require.NoError(t, err)
			body, err := json.Marshal(response)
			require.NoError(t, err)
			var wire map[string]any
			require.NoError(t, json.Unmarshal(body, &wire))
			if known {
				assert.Contains(t, wire, "expires_in")
				assert.Equal(t, float64(0), wire["expires_in"])
			} else {
				assert.NotContains(t, wire, "expires_in")
			}
		})
	}
}

// Spec 029 FR-016: a refreshable session's expires_in ends at the start of the refresh lookahead.
func TestExchange_ReportsExpiresInBeforeTheRefreshLookahead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refresh []byte
		want    float64
	}{
		{"refreshable session", []byte("refresh"), 2700},
		{"session without a refresh token", nil, 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expiry := time.Now().Add(50 * time.Minute)
			session := &storage.UserSession{EncryptedAccessToken: []byte("access"), EncryptedRefreshToken: tc.refresh, TokenType: "Bearer", AccessTokenExpiresAt: &expiry}
			repo := &MockSessionRepository{session: session}
			fixture := newExchangeFixture(t, exchangeFixtureConfig{sessionRepo: repo, encryption: &MockEncryption{}})
			response, err := fixture.svc.Exchange(context.Background(), fixture.req)
			require.NoError(t, err)
			require.NotNil(t, response.ExpiresIn)
			assert.InDelta(t, tc.want, float64(*response.ExpiresIn), 1)
		})
	}
}
