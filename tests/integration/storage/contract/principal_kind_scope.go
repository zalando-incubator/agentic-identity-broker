package contract

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func contractHumanGrant(principal id.Principal, agentID id.AgentID, setID id.PermissionSetID, serviceID id.ServiceID) *storage.UserGrant {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return &storage.UserGrant{
		ID:                    id.NewGrantID(),
		Principal:             principal,
		AgentID:               agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, IncludedServiceIDs: []id.ServiceID{serviceID}}},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

func contractSession(principal id.Principal, serviceID id.ServiceID) *storage.UserSession {
	now := time.Now().UTC().Truncate(time.Microsecond)
	expires := now.Add(time.Hour)
	return &storage.UserSession{
		ID:                   id.NewSessionID(),
		Principal:            principal,
		ServiceID:            serviceID,
		EncryptedAccessToken: []byte("opaque access ciphertext"),
		TokenType:            "Bearer",
		AccessTokenExpiresAt: &expires,
		Scope:                []string{"read"},
		InitiatedAt:          now,
		CreatedAt:            now,
		UpdatedAt:            now,
	}
}

// RunPrincipalKindScope runs the human-scope contract of UserGrantRepository and
// UserSessionRepository against fresh storage per subtest: with an agent grant of agent A
// stored, no human-scoped method returns, changes or deletes it, also for a human principal
// whose text equals A's UUID; only the named guards count both kinds.
func RunPrincipalKindScope(t *testing.T, newStorage NewStorage) {
	ctx := context.Background()

	setup := func(t *testing.T) (*agentGrantWorld, *storage.AgentGrant, id.Principal) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		grant := w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account))
		_, err := st.AgentGrants().Save(ctx, grant, nil)
		require.NoError(t, err)
		return w, grant, id.Principal(w.agent.ID.String())
	}
	expectAgentGrantIntact := func(t *testing.T, w *agentGrantWorld, want *storage.AgentGrant) {
		t.Helper()
		stored, err := w.st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		assertSameAgentGrant(t, want, stored)
	}

	t.Run("human principal-keyed reads never return the agent grant", func(t *testing.T) {
		w, grant, sameText := setup(t)
		grants := w.st.UserGrants()

		listed, err := grants.ListByPrincipalAndAgent(ctx, sameText, w.agent.ID)
		require.NoError(t, err)
		assert.Empty(t, listed)
		_, err = grants.FindByPrincipalAndAgent(ctx, sameText, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
		all, err := grants.ListByPrincipal(ctx, sameText)
		require.NoError(t, err)
		assert.Empty(t, all)
		count, err := grants.CountAgentsByPrincipalAndServiceID(ctx, sameText, w.service)
		require.NoError(t, err)
		assert.Zero(t, count)
		agents, err := grants.ListByPrincipalAndServiceID(ctx, sameText, w.service)
		require.NoError(t, err)
		assert.Empty(t, agents)
		_, err = grants.Get(ctx, grant.Grant.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
	})

	t.Run("human writes and deletes never change the agent grant", func(t *testing.T) {
		w, grant, sameText := setup(t)
		grants := w.st.UserGrants()

		_, err := grants.DeleteByPrincipalAndAgentID(ctx, sameText, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
		changed := grant.Grant.Copy()
		changed.PrincipalKind = ""
		changed.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{{PermissionSetID: w.operator, IncludedServiceIDs: []id.ServiceID{w.service}}}
		requireKind(t, grants.Update(ctx, changed), storage.ErrorKindNotFound)
		_ = grants.Delete(ctx, grant.Grant.ID)

		expectAgentGrantIntact(t, w, grant)
	})

	t.Run("a human grant with the agent's UUID as principal coexists and stays independent", func(t *testing.T) {
		w, grant, sameText := setup(t)
		grants := w.st.UserGrants()
		human := contractHumanGrant(sameText, w.agent.ID, w.operator, w.service)
		require.NoError(t, grants.Create(ctx, human))

		found, err := grants.FindByPrincipalAndAgent(ctx, sameText, w.agent.ID)
		require.NoError(t, err)
		assert.Equal(t, human.ID, found.ID)
		assert.NotEqual(t, grant.Grant.ID, found.ID)
		listed, err := grants.ListByPrincipal(ctx, sameText)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, human.ID, listed[0].ID)
		count, err := grants.CountAgentsByPrincipalAndServiceID(ctx, sameText, w.service)
		require.NoError(t, err)
		assert.Equal(t, 1, count)

		_, err = grants.DeleteByPrincipalAndAgentID(ctx, sameText, w.agent.ID)
		require.NoError(t, err)
		expectAgentGrantIntact(t, w, grant)

		require.NoError(t, grants.Create(ctx, contractHumanGrant(sameText, w.agent.ID, w.reader, w.service)))
		_, err = w.st.AgentGrants().Delete(ctx, w.agent.ID, nil)
		require.NoError(t, err)
		_, err = grants.FindByPrincipalAndAgent(ctx, sameText, w.agent.ID)
		require.NoError(t, err)
	})

	t.Run("human create refuses another kind and leaves an unset kind unset", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		principal := id.Principal(w.agent.ID.String())
		agentKind := contractHumanGrant(principal, w.agent.ID, w.reader, w.service)
		agentKind.PrincipalKind = storage.PrincipalKindAgent
		requireKind(t, st.UserGrants().Create(ctx, agentKind), storage.ErrorKindValidation)
		_, err := st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)

		human := contractHumanGrant(principal, w.agent.ID, w.reader, w.service)
		require.NoError(t, st.UserGrants().Create(ctx, human))
		stored, err := st.UserGrants().Get(ctx, human.ID)
		require.NoError(t, err)
		assert.Empty(t, stored.PrincipalKind, "the human port implies the kind")
		assert.Empty(t, human.PrincipalKind)
	})

	t.Run("delete by agent and the permission-set guard count both kinds", func(t *testing.T) {
		w, grant, _ := setup(t)
		grants := w.st.UserGrants()
		require.NoError(t, grants.Create(ctx, contractHumanGrant("alice@example.com", w.agent.ID, w.reader, w.service)))

		count, err := grants.CountGrantsReferencingPermissionSet(ctx, w.reader)
		require.NoError(t, err)
		assert.Equal(t, 2, count)

		past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
		grant.Grant.ValidUntil = &past
		_, err = w.st.AgentGrants().Save(ctx, grant, nil)
		require.NoError(t, err)
		count, err = grants.CountGrantsReferencingPermissionSet(ctx, w.reader)
		require.NoError(t, err)
		assert.Equal(t, 1, count, "an expired agent grant does not block permission-set deletion")

		require.NoError(t, grants.DeleteByAgent(ctx, w.agent.ID))
		_, err = w.st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
		listed, err := grants.ListByPrincipalAndAgent(ctx, "alice@example.com", w.agent.ID)
		require.NoError(t, err)
		assert.Empty(t, listed)
	})

	t.Run("session writes refuse another kind and store human sessions", func(t *testing.T) {
		st := newStorage(t)
		serviceID := contractService(t, st)
		sessions := st.UserSessions()

		agentKind := contractSession("agent-principal", serviceID)
		agentKind.PrincipalKind = storage.PrincipalKindAgent
		requireKind(t, sessions.Create(ctx, agentKind), storage.ErrorKindValidation)
		_, err := sessions.CreateIfAbsent(ctx, agentKind)
		requireKind(t, err, storage.ErrorKindValidation)
		listed, err := sessions.ListByPrincipal(ctx, "agent-principal")
		require.NoError(t, err)
		assert.Empty(t, listed)

		human := contractSession("agent-principal", serviceID)
		require.NoError(t, sessions.Create(ctx, human))
		found, err := sessions.FindByPrincipalAndService(ctx, "agent-principal", serviceID)
		require.NoError(t, err)
		assert.Equal(t, human.ID, found.ID)
		assert.Empty(t, found.PrincipalKind, "the human port implies the kind")
		count, err := sessions.CountByService(ctx, serviceID)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
	})
}
