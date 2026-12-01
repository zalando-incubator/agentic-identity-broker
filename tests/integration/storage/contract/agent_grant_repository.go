package contract

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// agentGrantWorld is the data an agent grant refers to: an agent, two services with one account
// each, and two permission sets on the first service.
type agentGrantWorld struct {
	st             *storageadapter.Adapter
	agent          *storage.Agent
	service        id.ServiceID
	otherService   id.ServiceID
	account        id.ServiceAccountID
	otherAccount   id.ServiceAccountID
	foreignAccount id.ServiceAccountID
	reader         id.PermissionSetID
	operator       id.PermissionSetID
}

func contractAgent(t *testing.T, st *storageadapter.Adapter, sets ...id.PermissionSetID) *storage.Agent {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	declared := make([]storage.AgentPermissionSetEntry, 0, len(sets))
	for _, setID := range sets {
		declared = append(declared, storage.AgentPermissionSetEntry{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional})
	}
	agent := &storage.Agent{
		ID:             id.NewAgentID(),
		DisplayName:    "Contract agent",
		Description:    "Agent of the agent-grant contract",
		PermissionSets: declared,
		RedirectURIs:   []string{},
		AllowedScopes:  []string{},
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, st.Agents().Create(context.Background(), agent))
	return agent
}

func contractPermissionSet(t *testing.T, st *storageadapter.Adapter, serviceID id.ServiceID, scopes ...string) id.PermissionSetID {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	set := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		Name:          "Contract set " + id.NewPermissionSetID().String(),
		Description:   "Permission set of the agent-grant contract",
		ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID, Scopes: scopes, RequirementType: storage.RequirementTypeOptional}},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, st.PermissionSets().Create(context.Background(), set))
	return set.ID
}

func contractStoredAccount(t *testing.T, st *storageadapter.Adapter, serviceID id.ServiceID, canonicalID string) id.ServiceAccountID {
	t.Helper()
	account := contractAccount(serviceID, canonicalID)
	require.NoError(t, st.ServiceAccounts().Create(context.Background(), account))
	return account.ID
}

func newAgentGrantWorld(t *testing.T, st *storageadapter.Adapter) *agentGrantWorld {
	t.Helper()
	w := &agentGrantWorld{st: st, service: contractService(t, st), otherService: contractService(t, st)}
	w.reader = contractPermissionSet(t, st, w.service, "read")
	w.operator = contractPermissionSet(t, st, w.service, "read", "write")
	w.account = contractStoredAccount(t, st, w.service, "contract-agent-account")
	w.otherAccount = contractStoredAccount(t, st, w.service, "contract-second-account")
	w.foreignAccount = contractStoredAccount(t, st, w.otherService, "contract-foreign-account")
	w.agent = contractAgent(t, st, w.reader, w.operator)
	return w
}

// grant returns an unsaved agent grant for the world's agent with the given sets and bindings.
func (w *agentGrantWorld) grant(agent *storage.Agent, sets []id.PermissionSetID, bindings ...storage.ServiceAccountBinding) *storage.AgentGrant {
	now := time.Now().UTC().Truncate(time.Microsecond)
	entries := make([]storage.GrantedPermissionSetEntry, 0, len(sets))
	for _, setID := range sets {
		entries = append(entries, storage.GrantedPermissionSetEntry{PermissionSetID: setID, IncludedServiceIDs: []id.ServiceID{w.service}})
	}
	return &storage.AgentGrant{
		Grant: storage.UserGrant{
			AgentID:               agent.ID,
			GrantedPermissionSets: entries,
			CreatedAt:             now,
			UpdatedAt:             now,
		},
		Bindings: bindings,
	}
}

func (w *agentGrantWorld) binding(account id.ServiceAccountID) storage.ServiceAccountBinding {
	return storage.ServiceAccountBinding{ServiceID: w.service, ServiceAccountID: account}
}

func assertSameAgentGrant(t *testing.T, want, got *storage.AgentGrant) {
	t.Helper()
	assert.Equal(t, want.Grant.ID, got.Grant.ID)
	assert.Equal(t, want.Grant.AgentID, got.Grant.AgentID)
	assert.Equal(t, storage.PrincipalKindAgent, got.Grant.PrincipalKind)
	assert.Equal(t, id.Principal(want.Grant.AgentID.String()), got.Grant.Principal)
	assert.Equal(t, want.Grant.GrantedPermissionSets, got.Grant.GrantedPermissionSets)
	if want.Grant.ValidUntil == nil {
		assert.Nil(t, got.Grant.ValidUntil)
	} else if assert.NotNil(t, got.Grant.ValidUntil) {
		assert.WithinDuration(t, *want.Grant.ValidUntil, *got.Grant.ValidUntil, time.Microsecond)
	}
	assert.WithinDuration(t, want.Grant.CreatedAt, got.Grant.CreatedAt, time.Microsecond)
	assert.WithinDuration(t, want.Grant.UpdatedAt, got.Grant.UpdatedAt, time.Microsecond)
	if len(want.Bindings) == 0 {
		assert.Empty(t, got.Bindings)
	} else {
		assert.Equal(t, want.Bindings, got.Bindings)
	}
	assert.Equal(t, want.Version, got.Version)
}

func requireAgentGrantSentinel(t *testing.T, err error, kind storage.ErrorKind, sentinel error) {
	t.Helper()
	requireKind(t, err, kind)
	assert.ErrorIs(t, err, sentinel)
}

// RunAgentGrantRepository runs the AgentGrantRepository contract against fresh storage per subtest.
func RunAgentGrantRepository(t *testing.T, newStorage NewStorage) {
	ctx := context.Background()

	t.Run("get of an agent without a grant is not found", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		_, err := st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
	})

	t.Run("save creates version 1 and get returns it with sorted bindings", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		other := contractStoredAccount(t, st, w.otherService, "contract-second-foreign")
		setOther := contractPermissionSet(t, st, w.otherService, "read")
		w.agent = contractAgent(t, st, w.reader, setOther)
		grant := w.grant(w.agent, []id.PermissionSetID{w.reader})
		grant.Grant.GrantedPermissionSets = append(grant.Grant.GrantedPermissionSets, storage.GrantedPermissionSetEntry{PermissionSetID: setOther, IncludedServiceIDs: []id.ServiceID{w.otherService}})
		grant.Bindings = sortedBindings(w.binding(w.account), storage.ServiceAccountBinding{ServiceID: w.otherService, ServiceAccountID: other})

		created, err := st.AgentGrants().Save(ctx, grant, nil)

		require.NoError(t, err)
		assert.True(t, created)
		assert.Equal(t, int64(1), grant.Version)
		assert.False(t, grant.Grant.ID.IsZero())
		assert.Equal(t, storage.PrincipalKindAgent, grant.Grant.PrincipalKind)
		assert.Equal(t, id.Principal(w.agent.ID.String()), grant.Grant.Principal)
		stored, err := st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		assertSameAgentGrant(t, grant, stored)
	})

	t.Run("save without a version replaces the grant and keeps id and created_at", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		first := w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account))
		_, err := st.AgentGrants().Save(ctx, first, nil)
		require.NoError(t, err)

		second := w.grant(w.agent, []id.PermissionSetID{w.reader, w.operator})
		second.Grant.ID = id.NewGrantID()
		second.Grant.CreatedAt = first.Grant.CreatedAt.Add(time.Hour)
		second.Grant.UpdatedAt = first.Grant.UpdatedAt.Add(time.Hour)
		until := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond)
		second.Grant.ValidUntil = &until
		created, err := st.AgentGrants().Save(ctx, second, nil)

		require.NoError(t, err)
		assert.False(t, created)
		assert.Equal(t, first.Grant.ID, second.Grant.ID)
		assert.WithinDuration(t, first.Grant.CreatedAt, second.Grant.CreatedAt, time.Microsecond)
		assert.Equal(t, int64(2), second.Version)
		stored, err := st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		assertSameAgentGrant(t, second, stored)
		assert.Empty(t, stored.Bindings, "the binding set is replaced whole")
	})

	t.Run("save with a version replaces only that version", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		grant := w.grant(w.agent, []id.PermissionSetID{w.reader})
		_, err := st.AgentGrants().Save(ctx, grant, nil)
		require.NoError(t, err)

		stale := int64(2)
		_, err = st.AgentGrants().Save(ctx, w.grant(w.agent, []id.PermissionSetID{w.operator}), &stale)
		requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)

		current := int64(1)
		replacement := w.grant(w.agent, []id.PermissionSetID{w.operator})
		_, err = st.AgentGrants().Save(ctx, replacement, &current)
		require.NoError(t, err)
		assert.Equal(t, int64(2), replacement.Version)
	})

	t.Run("save with a version when no grant exists is a version conflict", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		version := int64(1)
		_, err := st.AgentGrants().Save(ctx, w.grant(w.agent, []id.PermissionSetID{w.reader}), &version)
		requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
		_, err = st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
	})

	t.Run("concurrent first inserts leave one grant and report the loser as a version conflict", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		const writers = 8
		var wg sync.WaitGroup
		results := make(chan error, writers)
		for range writers {
			wg.Go(func() {
				_, err := st.AgentGrants().Save(ctx, w.grant(w.agent, []id.PermissionSetID{w.reader}), nil)
				results <- err
			})
		}
		wg.Wait()
		close(results)
		for err := range results {
			if err != nil {
				requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
			}
		}
		stored, err := st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, stored.Version, int64(1))
	})

	t.Run("save refuses missing references and writes nothing", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		cases := map[string]*storage.AgentGrant{
			"missing permission set":     w.grant(w.agent, []id.PermissionSetID{id.NewPermissionSetID()}),
			"missing account":            w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(id.NewServiceAccountID())),
			"account of another service": w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.foreignAccount)),
		}
		for name, grant := range cases {
			t.Run(name, func(t *testing.T) {
				_, err := st.AgentGrants().Save(ctx, grant, nil)
				requireAgentGrantSentinel(t, err, storage.ErrorKindNotFound, ports.ErrAgentGrantReferenceMissing)
				_, err = st.AgentGrants().Get(ctx, w.agent.ID)
				requireKind(t, err, storage.ErrorKindNotFound)
			})
		}
	})

	t.Run("save refuses a grant whose kind or principal is not the agent's", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		human := w.grant(w.agent, []id.PermissionSetID{w.reader})
		human.Grant.PrincipalKind = storage.PrincipalKindHuman
		_, err := st.AgentGrants().Save(ctx, human, nil)
		requireKind(t, err, storage.ErrorKindValidation)

		foreign := w.grant(w.agent, []id.PermissionSetID{w.reader})
		foreign.Grant.Principal = "alice@example.com"
		_, err = st.AgentGrants().Save(ctx, foreign, nil)
		requireKind(t, err, storage.ErrorKindValidation)

		_, err = st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
	})

	t.Run("get returns an expired grant", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		grant := w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account))
		past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
		grant.Grant.ValidUntil = &past
		_, err := st.AgentGrants().Save(ctx, grant, nil)
		require.NoError(t, err)

		stored, err := st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		assertSameAgentGrant(t, grant, stored)
	})

	t.Run("delete returns the snapshot and honours the version", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		_, err := st.AgentGrants().Delete(ctx, w.agent.ID, nil)
		requireKind(t, err, storage.ErrorKindNotFound)
		version := int64(1)
		_, err = st.AgentGrants().Delete(ctx, w.agent.ID, &version)
		requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)

		grant := w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account))
		_, err = st.AgentGrants().Save(ctx, grant, nil)
		require.NoError(t, err)
		stale := int64(2)
		_, err = st.AgentGrants().Delete(ctx, w.agent.ID, &stale)
		requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)

		deleted, err := st.AgentGrants().Delete(ctx, w.agent.ID, &version)
		require.NoError(t, err)
		assertSameAgentGrant(t, grant, deleted)
		_, err = st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
		agents, err := st.AgentGrants().ListAgentsBindingServiceAccount(ctx, w.account)
		require.NoError(t, err)
		assert.Empty(t, agents)
	})

	t.Run("binding agents are distinct, ascending and include expired grants", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		none, err := st.AgentGrants().ListAgentsBindingServiceAccount(ctx, w.account)
		require.NoError(t, err)
		assert.NotNil(t, none)
		assert.Empty(t, none)

		second := contractAgent(t, st, w.reader)
		past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
		expired := w.grant(second, []id.PermissionSetID{w.reader}, w.binding(w.account))
		expired.Grant.ValidUntil = &past
		for _, grant := range []*storage.AgentGrant{w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account)), expired} {
			_, err := st.AgentGrants().Save(ctx, grant, nil)
			require.NoError(t, err)
		}

		agents, err := st.AgentGrants().ListAgentsBindingServiceAccount(ctx, w.account)
		require.NoError(t, err)
		assert.Equal(t, sortedAgents(w.agent.ID, second.ID), agents)
		unbound, err := st.AgentGrants().ListAgentsBindingServiceAccount(ctx, w.otherAccount)
		require.NoError(t, err)
		assert.Empty(t, unbound)
	})

	t.Run("deleting a bound account is refused and deleting the agent frees it", func(t *testing.T) {
		st := newStorage(t)
		w := newAgentGrantWorld(t, st)
		_, err := st.AgentGrants().Save(ctx, w.grant(w.agent, []id.PermissionSetID{w.reader}, w.binding(w.account)), nil)
		require.NoError(t, err)

		err = st.ServiceAccounts().Delete(ctx, w.service, w.account, nil)
		requireAgentGrantSentinel(t, err, storage.ErrorKindConflict, ports.ErrServiceAccountReferenced)
		_, err = st.ServiceAccounts().Get(ctx, w.service, w.account)
		require.NoError(t, err)

		deleted, err := st.Agents().Delete(ctx, w.agent.ID)
		require.NoError(t, err)
		require.True(t, deleted)
		_, err = st.AgentGrants().Get(ctx, w.agent.ID)
		requireKind(t, err, storage.ErrorKindNotFound)
		agents, err := st.AgentGrants().ListAgentsBindingServiceAccount(ctx, w.account)
		require.NoError(t, err)
		assert.Empty(t, agents)
		require.NoError(t, st.ServiceAccounts().Delete(ctx, w.service, w.account, nil))
	})
}

func sortedBindings(bindings ...storage.ServiceAccountBinding) []storage.ServiceAccountBinding {
	slices.SortFunc(bindings, func(a, b storage.ServiceAccountBinding) int {
		return strings.Compare(a.ServiceID.String(), b.ServiceID.String())
	})
	return bindings
}

func sortedAgents(agents ...id.AgentID) []id.AgentID {
	slices.SortFunc(agents, func(a, b id.AgentID) int { return strings.Compare(a.String(), b.String()) })
	return agents
}
