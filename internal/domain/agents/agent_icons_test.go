package agents

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	agentIconSource      = `<svg xmlns="http://www.w3.org/2000/svg"><title>研究</title></svg>`
	agentIconReplacement = " <svg xmlns=\"http://www.w3.org/2000/svg\">\n<title>研究</title></svg>\n"
)

type agentIconTransition struct {
	name    string
	stored  *string
	desired *string
	present bool
	want    *string
	changed bool
}

func agentIconTransitions() []agentIconTransition {
	return []agentIconTransition{
		{name: "omit absent"},
		{name: "omit stored", stored: ptr.To(agentIconSource), want: ptr.To(agentIconSource)},
		{name: "null absent", present: true},
		{name: "null stored", stored: ptr.To(agentIconSource), present: true, changed: true},
		{name: "value absent", desired: ptr.To(agentIconSource), present: true, want: ptr.To(agentIconSource), changed: true},
		{name: "same value separate pointer", stored: ptr.To(agentIconSource), desired: ptr.To(agentIconSource), present: true, want: ptr.To(agentIconSource)},
		{name: "exact source replacement", stored: ptr.To(agentIconSource), desired: ptr.To(agentIconReplacement), present: true, want: ptr.To(agentIconReplacement), changed: true},
	}
}

func TestAgentIconCreate(t *testing.T) {
	for _, tc := range []struct {
		name string
		icon *string
	}{
		{name: "omitted"},
		{name: "null"},
		{name: "value", icon: ptr.To(agentIconSource)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			writes := 0
			repo.createFn = func(_ context.Context, agent *storage.Agent) error {
				writes++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			agent := desiredAgent()
			agent.IconSVG = tc.icon
			definition := agent.Copy()
			require.NoError(t, newTestService(repo, false).Create(context.Background(), agent))
			assert.Equal(t, 1, writes)
			assert.False(t, agent.ID.IsZero())
			assert.Equal(t, tc.icon, agent.IconSVG)
			definition.ID = agent.ID
			assert.Equal(t, definition, agent)
			stored, err := repo.Get(context.Background(), agent.ID)
			require.NoError(t, err)
			assert.Equal(t, agent, stored)
		})
	}
}

func TestAgentIconIDUpdate(t *testing.T) {
	for _, tc := range agentIconTransitions() {
		t.Run(tc.name, func(t *testing.T) {
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.IconSVG = tc.stored
			existing.CreatedAt = time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.UTC)
			existing.UpdatedAt = existing.CreatedAt.Add(time.Hour)
			original := existing.Copy()
			repo := newMockAgentRepo()
			repo.agents[existing.ID] = existing.Copy()
			writes := 0
			repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
				writes++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			for range 2 {
				desired := original.Copy()
				desired.IconSVG = tc.desired
				desired.ID = id.AgentID{}
				desired.CreatedAt = time.Time{}
				// ID PUT supplies the request timestamp even for an otherwise identical definition.
				desired.UpdatedAt = time.Now().UTC()
				requestTime := desired.UpdatedAt
				require.NoError(t, svc.Update(context.Background(), existing.ID, desired, UpdateInput{IconSVGPresent: tc.present}))
				want := original.Copy()
				want.IconSVG = tc.want
				want.UpdatedAt = requestTime
				assert.Equal(t, want, desired)
				stored, err := repo.Get(context.Background(), existing.ID)
				require.NoError(t, err)
				assert.Equal(t, want, stored)
				assert.True(t, desired.UpdatedAt.After(original.UpdatedAt))
			}
			assert.Equal(t, 2, writes, "ID PUT must write even for an identical effective definition")
			assert.Equal(t, 2, strings.Count(logs.String(), `"event":"agents.agent.updated"`))
			assert.Equal(t, original, existing)
		})
	}
}
