package oauth2_sessions

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Detail contract from specs/055-incremental-service-authorization (API-SESSION-DETAIL).
func TestServiceDetailDataContract(t *testing.T) {
	serviceID := id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010")
	agentID := id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000")
	canonical := "github"
	detail := &oauth2session.ServiceSessionDetail{
		Service:         &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, CanonicalID: &canonical, DisplayName: "GitHub Production"},
		ScopeURL:        "https://broker.example.com/sessions/github",
		DependentAgents: []oauth2session.AgentInfo{{ID: agentID, DisplayName: "Data Analysis Assistant"}},
	}
	encoded, err := json.Marshal(toServiceDetailData(detail))
	require.NoError(t, err)
	assert.JSONEq(t, `{"service":{"id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"github","display_name":"GitHub Production","scope_url":"https://broker.example.com/sessions/github"},"session":null,"dependent_agents":[{"agent_id":"550e8400-e29b-41d4-a716-446655440000","display_name":"Data Analysis Assistant"}]}`, string(encoded))

	expired := time.Now().Add(-time.Minute)
	detail.Session = &storage.UserSession{ID: id.NewSessionID(), EncryptedRefreshToken: []byte("sealed"), AccessTokenExpiresAt: &expired, RefreshRejectedAt: &expired, Scope: []string{"repo"}}
	var decoded struct {
		Session map[string]any `json:"session"`
	}
	encoded, err = json.Marshal(toServiceDetailData(detail))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, true, decoded.Session["requires_reauthentication"], "a persisted rejection is unusable")
	assert.Equal(t, true, decoded.Session["is_expired"], "the deprecated alias follows requires_reauthentication")
	assert.NotContains(t, decoded.Session, "refresh_token_expires_at")
	assert.NotContains(t, decoded.Session, "refresh_rejected_at")
	assert.Equal(t, true, decoded.Session["has_refresh_token"])
	assert.Equal(t, true, decoded.Session["is_encrypted"])
	assert.Equal(t, "GitHub Production", decoded.Session["service_display_name"])
	assert.Equal(t, float64(1), decoded.Session["dependent_agent_count"])
}

func TestServiceDetailDataCurrentServiceIcon(t *testing.T) {
	first := `<svg xmlns="http://www.w3.org/2000/svg"><circle cx="12" cy="12" r="8"/></svg>`
	service := &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), DisplayName: "GitHub Production", IconSVG: &first}
	detail := &oauth2session.ServiceSessionDetail{
		Service: service,
		Session: &storage.UserSession{ID: id.NewSessionID(), Scope: []string{"repo"}},
	}
	sessionData := func() map[string]any {
		t.Helper()
		encoded, err := json.Marshal(toServiceDetailData(detail))
		require.NoError(t, err)
		var response struct {
			Session map[string]any `json:"session"`
		}
		require.NoError(t, json.Unmarshal(encoded, &response))
		return response.Session
	}

	assert.Equal(t, first, sessionData()["service_icon_svg"])
	replacement := `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h24v24H0z"/></svg>`
	service.IconSVG = &replacement
	assert.Equal(t, replacement, sessionData()["service_icon_svg"])
	service.IconSVG = nil
	assert.NotContains(t, sessionData(), "service_icon_svg")
}
