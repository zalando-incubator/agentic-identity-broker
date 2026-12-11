package consent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	consentdomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestAgentIconDetailCurrentSourceWireContract(t *testing.T) {
	first := `<svg xmlns="http://www.w3.org/2000/svg"><text>星 &amp; Atlas</text></svg>`
	replacement := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>`
	owner := id.Principal("user@example.com")
	modified := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Atlas", Description: "Current Agent", CreatedAt: modified, UpdatedAt: modified}
	loads := 0
	service := &mockAgentDetailService{getAgentConsentDetailFunc: func(_ context.Context, agentID id.AgentID, acting id.Principal) (*consentdomain.AgentConsentDetail, error) {
		loads++
		assert.Equal(t, agent.ID, agentID)
		assert.Equal(t, owner, acting)
		return &consentdomain.AgentConsentDetail{Agent: agent.Copy()}, nil
	}}
	handler := NewAgentDetailHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())

	for _, tc := range []struct {
		name   string
		source *string
	}{
		{name: "present", source: &first},
		{name: "replaced", source: &replacement},
		{name: "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent.IconSVG, loads = tc.source, 0
			req := httptest.NewRequest(http.MethodGet, "/api/consent/agents/"+agent.ID.String(), nil)
			route := chi.NewRouteContext()
			route.URLParams.Add("agent-id", agent.ID.String())
			ctx := context.WithValue(req.Context(), chi.RouteCtxKey, route)
			req = req.WithContext(principal.WithPrincipal(ctx, owner))
			recorder := httptest.NewRecorder()
			handler.GetAgentDetail(recorder, req)

			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			assert.Equal(t, 1, loads, "use the existing authorized Agent detail load")
			var response struct {
				Data struct {
					Agent map[string]any `json:"agent"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			expected := map[string]any{
				"agentId": agent.ID.String(), "display_name": "Atlas", "description": "Current Agent",
				"created_at": modified.Format(time.RFC3339), "updated_at": modified.Format(time.RFC3339),
			}
			if tc.source != nil {
				expected["icon_svg"] = *tc.source
			}
			assert.Equal(t, expected, response.Data.Agent, "exact source under icon_svg only, omitted after removal")
		})
	}
}

func TestAgentIconDetailRequiresExistingPrincipal(t *testing.T) {
	service := &mockAgentDetailService{getAgentConsentDetailFunc: func(context.Context, id.AgentID, id.Principal) (*consentdomain.AgentConsentDetail, error) {
		t.Error("unauthenticated request reached Agent detail service")
		return nil, assert.AnError
	}}
	handler := NewAgentDetailHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	agentID := id.NewAgentID()
	req := httptest.NewRequest(http.MethodGet, "/api/consent/agents/"+agentID.String(), nil)
	route := chi.NewRouteContext()
	route.URLParams.Add("agent-id", agentID.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, route))
	response := httptest.NewRecorder()
	handler.GetAgentDetail(response, req)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.NotContains(t, response.Body.String(), "icon_svg")
	assert.NotContains(t, response.Body.String(), "<svg")
}
