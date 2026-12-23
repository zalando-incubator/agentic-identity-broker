package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// storedLinks models the repository contract: agent reads leave links unloaded, and only the
// loader fills them from storage.
type storedLinks struct {
	links map[id.AgentID]map[id.ServiceID]id.ServiceAccountID
	calls int
	err   error
}

func (s *storedLinks) LoadServiceAccountLinks(_ context.Context, agents []*storage.Agent) error {
	s.calls++
	if s.err != nil {
		return s.err
	}
	for _, agent := range agents {
		agent.ServiceAccountLinks = maps.Clone(s.links[agent.ID])
		if agent.ServiceAccountLinks == nil {
			agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
		}
	}
	return nil
}

func linkLoadingFixture(t *testing.T) (*Service, *mockAgentRepo, *storedLinks, *storage.Agent, *bytes.Buffer) {
	t.Helper()
	serviceID, accountID := id.NewServiceID(), id.NewServiceAccountID()
	agent := desiredAgent()
	agent.ID = id.NewAgentID()
	agent.ExternalID = new(id.ExternalID("registry"))
	stored := &storedLinks{links: map[id.AgentID]map[id.ServiceID]id.ServiceAccountID{agent.ID: {serviceID: accountID}}}
	repo := newMockAgentRepo()
	repo.agents[agent.ID] = agent.Copy()
	repo.listFn = func(context.Context) ([]*storage.Agent, error) { return []*storage.Agent{agent.Copy()}, nil }
	repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
		return []*storage.Agent{agent.Copy()}, nil
	}
	var logs bytes.Buffer
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), true, nil).
		WithServiceAccountLinks(stored)
	svc.serviceAccounts = &linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
		return &model.ServiceAccount{ID: accountID, ServiceID: serviceID}, nil
	}}
	withLinks := agent.Copy()
	withLinks.ServiceAccountLinks = maps.Clone(stored.links[agent.ID])
	return svc, repo, stored, withLinks, &logs
}

func TestAdminReadsLoadServiceAccountLinks(t *testing.T) {
	ctx := context.Background()
	svc, _, stored, want, _ := linkLoadingFixture(t)

	got, err := svc.GetWithServiceAccountLinks(ctx, want.ID)
	require.NoError(t, err)
	assert.Equal(t, want.ServiceAccountLinks, got.ServiceAccountLinks)

	listed, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, want.ServiceAccountLinks, listed[0].ServiceAccountLinks)

	filtered, err := svc.ListByExternalID(ctx, *want.ExternalID)
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, want.ServiceAccountLinks, filtered[0].ServiceAccountLinks)

	callsBefore := stored.calls
	runtime, err := svc.Get(ctx, want.ID)
	require.NoError(t, err)
	assert.Empty(t, runtime.ServiceAccountLinks, "runtime reads do not load links")
	assert.Equal(t, callsBefore, stored.calls)
}

func TestReconcileComparesLoadedServiceAccountLinks(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, want, logs := linkLoadingFixture(t)
	writes := 0
	repo.updateFn = func(context.Context, *storage.Agent) error { writes++; return nil }

	replay := desiredAgent()
	replay.PermissionSets = want.PermissionSets
	replay.ServiceAccountLinks = maps.Clone(want.ServiceAccountLinks)
	got, outcome, err := svc.ReconcileByExternalID(ctx, *want.ExternalID, replay, ReconcileInput{})
	require.NoError(t, err)
	assert.Equal(t, ReconcileUnchanged, outcome, "stored links must be loaded before the comparison")
	assert.Equal(t, want.ServiceAccountLinks, got.ServiceAccountLinks)
	assert.Zero(t, writes)
	assert.Empty(t, logs.String())
}

func TestUpdateAuditsLoadedPreviousServiceAccountLinks(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, want, logs := linkLoadingFixture(t)
	repo.updateFn = func(context.Context, *storage.Agent) error { return nil }

	desired := desiredAgent()
	desired.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
	require.NoError(t, svc.Update(ctx, want.ID, desired, UpdateInput{}))
	var fields map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &fields))
	require.Equal(t, "agents.agent.updated", fields["event"])
	previous := map[string]any{}
	for serviceID, accountID := range want.ServiceAccountLinks {
		previous[serviceID.String()] = accountID.String()
	}
	assert.Equal(t, previous, fields["previous_observed_service_account_links"])
}

func TestAdminReadsFailWhenLinksCannotBeLoaded(t *testing.T) {
	ctx := context.Background()
	svc, _, stored, want, _ := linkLoadingFixture(t)
	stored.err = errors.New("links unavailable")

	_, err := svc.GetWithServiceAccountLinks(ctx, want.ID)
	require.ErrorIs(t, err, stored.err)
	_, err = svc.List(ctx)
	require.ErrorIs(t, err, stored.err)
	_, _, err = svc.ReconcileByExternalID(ctx, *want.ExternalID, desiredAgent(), ReconcileInput{})
	require.ErrorIs(t, err, stored.err)
}
