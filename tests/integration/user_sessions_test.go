package integration

import (
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListUserSessions_ScopesResultsToPrincipal(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.sessions.per-user")
	ctx := t.Context()
	sessions := newInMemorySessionRepo()
	providers := newInMemoryProviderRepo()
	now := time.Now()
	testCases := []struct {
		principal id.Principal
		count     int
		want      []id.SessionID
	}{
		{principal: "first@example.com", count: 3},
		{principal: "second@example.com", count: 2},
		{principal: "missing@example.com"},
	}
	for i := range testCases {
		tc := &testCases[i]
		for range tc.count {
			serviceID, sessionID := id.NewServiceID(), id.NewSessionID()
			require.NoError(t, providers.Create(ctx, &model.ThirdpartyOAuth2ProviderEntity{
				ID: serviceID, DisplayName: "Example service", CredentialSource: model.CredentialSourceFilesystem, Secret: model.NewAbsentSecret(),
			}))
			require.NoError(t, sessions.Create(ctx, &storage.UserSession{
				PrincipalKind: id.PrincipalKindHuman,
				ID:            sessionID, Principal: tc.principal, ServiceID: serviceID,
				EncryptedAccessToken: []byte("token"), TokenType: "Bearer", CreatedAt: now,
			}))
			tc.want = append(tc.want, sessionID)
		}
	}
	service := createOAuth2SessionService(t, providers, sessions, sessions, sessions, newInMemoryGrantRepo(), nil, nil, oauth2session.DefaultConfig())
	for _, tc := range testCases {
		t.Run(tc.principal.String(), func(t *testing.T) {
			listed, err := service.ListUserSessions(ctx, tc.principal)
			require.NoError(t, err)
			var got []id.SessionID
			for _, session := range listed {
				got = append(got, session.ID)
			}
			assert.ElementsMatch(t, tc.want, got)
		})
	}
}
