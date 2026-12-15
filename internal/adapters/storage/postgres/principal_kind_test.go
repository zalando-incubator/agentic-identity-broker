//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type grantKindFixture struct {
	adapter      *Adapter
	repo         *UserGrantRepository
	human, agent *storage.UserGrant
	serviceID    id.ServiceID
}

func newGrantKindFixture(t *testing.T) *grantKindFixture {
	t.Helper()
	adapter, agents, repo, cleanup := setupUserGrantTestDB(t)
	t.Cleanup(cleanup)
	agent := createUserGrantTestAgent(t, agents, "kind-isolation")
	serviceID := id.NewServiceID()
	entry := newGrantedPermissionSetEntry(t, adapter, serviceID)
	f := &grantKindFixture{adapter: adapter, repo: repo, serviceID: serviceID}
	for i, kind := range []id.PrincipalKind{id.PrincipalKindHuman, id.PrincipalKindAgent} {
		grant := newUserGrant(id.Principal(agent.ID.String()), agent.ID, entry)
		grant.ID, grant.PrincipalKind, grant.Version = id.NewGrantID(), kind, int64(4+i)
		entries, err := json.Marshal(grant.GrantedPermissionSets)
		require.NoError(t, err)
		_, err = adapter.db.ExecContext(context.Background(), `
			INSERT INTO user_grants (id, principal_kind, principal, agent_id, version, granted_permission_sets, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
			grant.ID, kind, grant.Principal, grant.AgentID, grant.Version, entries, grant.CreatedAt)
		require.NoError(t, err)
		stored := readGrantKindRow(t, adapter, grant.ID)
		if kind == id.PrincipalKindHuman {
			f.human = stored
		} else {
			f.agent = stored
		}
	}
	return f
}

func readGrantKindRow(t *testing.T, adapter *Adapter, grantID id.GrantID) *storage.UserGrant {
	t.Helper()
	var grant storage.UserGrant
	var entries []byte
	err := adapter.db.QueryRowContext(context.Background(), `
		SELECT id, principal_kind, principal, agent_id, version, valid_until, granted_permission_sets, created_at, updated_at
		FROM user_grants WHERE id = $1`, grantID).Scan(&grant.ID, &grant.PrincipalKind, &grant.Principal,
		&grant.AgentID, &grant.Version, &grant.ValidUntil, &entries, &grant.CreatedAt, &grant.UpdatedAt)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(entries, &grant.GrantedPermissionSets))
	return &grant
}

func (f *grantKindFixture) removeHuman(t *testing.T) {
	t.Helper()
	_, err := f.adapter.db.ExecContext(context.Background(), `DELETE FROM user_grants WHERE id = $1`, f.human.ID)
	require.NoError(t, err)
}

func TestGrantPrincipalKindMethodInventory(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *grantKindFixture){
		"UserGrantRepository.Create": func(t *testing.T, f *grantKindFixture) {
			f.removeHuman(t)
			grant := newUserGrant(f.human.Principal, f.human.AgentID, f.human.GrantedPermissionSets...)
			grant.Version = 99
			require.NoError(t, f.repo.Create(ctx, grant))
			require.NotEqual(t, f.agent.ID, grant.ID)
			require.EqualValues(t, 1, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
			originalID := grant.ID
			grant.ID = id.NewGrantID()
			grant.UpdatedAt = grant.UpdatedAt.Add(time.Minute)
			require.NoError(t, f.repo.Create(ctx, grant))
			assert.Equal(t, originalID, grant.ID)
			assert.EqualValues(t, 2, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
		},
		"UserGrantRepository.Get": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.Get(ctx, f.human.ID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			grant, err = f.repo.Get(ctx, f.agent.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantRepository.Update": func(t *testing.T, f *grantKindFixture) {
			grant := f.human.Copy()
			grant.UpdatedAt = grant.UpdatedAt.Add(time.Minute)
			grant.Version = 99
			require.NoError(t, f.repo.Update(ctx, grant))
			assert.Equal(t, f.human.Version+1, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
			grant.ID = f.agent.ID
			before := grant.Copy()
			require.ErrorIs(t, f.repo.Update(ctx, grant), ports.ErrNotFound)
			assert.Equal(t, before, grant)
		},
		"UserGrantRepository.Delete": func(t *testing.T, f *grantKindFixture) {
			require.NoError(t, f.repo.Delete(ctx, f.agent.ID))
			assert.Equal(t, f.human, readGrantKindRow(t, f.adapter, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			_, err := f.repo.Get(ctx, f.human.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
		},
		"UserGrantRepository.DeleteByAgent": func(t *testing.T, f *grantKindFixture) {
			require.NoError(t, f.repo.DeleteByAgent(ctx, f.human.AgentID))
			require.NoError(t, f.repo.DeleteByAgent(ctx, f.human.AgentID))
			_, err := f.repo.Get(ctx, f.human.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
		},
		"UserGrantRepository.DeleteByPrincipalAndAgentID": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.DeleteByPrincipalAndAgentID(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			grant, err = f.repo.DeleteByPrincipalAndAgentID(ctx, f.human.Principal, f.human.AgentID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantQueryRepository.ListByPrincipalAndAgent": func(t *testing.T, f *grantKindFixture) {
			grants, err := f.repo.ListByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, []*storage.UserGrant{f.human}, grants)
			f.removeHuman(t)
			grants, err = f.repo.ListByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Empty(t, grants)
		},
		"UserGrantQueryRepository.FindByPrincipalAndAgent": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.FindByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			f.removeHuman(t)
			grant, err = f.repo.FindByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantQueryRepository.ListByPrincipal": func(t *testing.T, f *grantKindFixture) {
			grants, err := f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Equal(t, []storage.UserGrant{*f.human}, grants)
			f.removeHuman(t)
			grants, err = f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, grants)
		},
		"UserGrantQueryRepository.CountAgentsByPrincipalAndServiceID": func(t *testing.T, f *grantKindFixture) {
			count, err := f.repo.CountAgentsByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
			f.removeHuman(t)
			count, err = f.repo.CountAgentsByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Zero(t, count)
		},
		"UserGrantQueryRepository.ListByPrincipalAndServiceID": func(t *testing.T, f *grantKindFixture) {
			agents, err := f.repo.ListByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Equal(t, []id.AgentID{f.human.AgentID}, agents)
			f.removeHuman(t)
			agents, err = f.repo.ListByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Empty(t, agents)
		},
	}
	interfaces := []reflect.Type{
		reflect.TypeFor[ports.UserGrantRepository](),
		reflect.TypeFor[ports.UserGrantQueryRepository](),
	}
	var inventory, registered, executed []string
	for _, port := range interfaces {
		require.LessOrEqual(t, port.NumMethod(), 7)
		for i := 0; i < port.NumMethod(); i++ {
			inventory = append(inventory, port.Name()+"."+port.Method(i).Name)
		}
	}
	for key := range cases {
		registered = append(registered, key)
	}
	slices.Sort(registered)
	require.ElementsMatch(t, inventory, registered, "missing or stale same-text behavioral case")
	for _, key := range registered {
		if t.Run(key, func(t *testing.T) {
			f := newGrantKindFixture(t)
			cases[key](t, f)
			assert.Equal(t, f.agent, readGrantKindRow(t, f.adapter, f.agent.ID), "human operation changed agent row")
		}) {
			executed = append(executed, key)
		}
	}
	assert.ElementsMatch(t, inventory, executed, "every interface method must execute its isolation assertions")
}

func TestUserGrantRepositoryRejectsWrongKind(t *testing.T) {
	f := newGrantKindFixture(t)
	for _, kind := range []id.PrincipalKind{"", "unknown", id.PrincipalKindAgent} {
		for name, write := range map[string]func(context.Context, *storage.UserGrant) error{
			"Create": f.repo.Create, "Update": f.repo.Update,
		} {
			t.Run(name+"/"+string(kind), func(t *testing.T) {
				grant := f.human.Copy()
				grant.PrincipalKind = kind
				before := grant.Copy()
				var storageErr *storage.StorageError
				require.ErrorAs(t, write(context.Background(), grant), &storageErr)
				assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
				assert.Equal(t, before, grant, "must reject, not normalize, wrong kind")
				assert.Equal(t, f.human, readGrantKindRow(t, f.adapter, f.human.ID))
				assert.Equal(t, f.agent, readGrantKindRow(t, f.adapter, f.agent.ID))
			})
		}
	}
}

func TestGrantPrincipalKindAllKindReferences(t *testing.T) {
	for _, port := range []reflect.Type{
		reflect.TypeFor[ports.ServiceSessionReferenceCounter](),
		reflect.TypeFor[ports.PermissionSetGrantReferenceCounter](),
		reflect.TypeFor[ports.CapabilityGrantReferenceCounter](),
	} {
		require.Equal(t, 1, port.NumMethod(), port.Name())
	}
	f := newGrantKindFixture(t)
	ctx := context.Background()
	var sets ports.PermissionSetGrantReferenceCounter = f.repo
	var capabilities ports.CapabilityGrantReferenceCounter = f.repo
	entry := f.agent.GrantedPermissionSets[0]
	for _, want := range []int{2, 1, 0} {
		count, err := sets.CountGrantsReferencingPermissionSet(ctx, entry.PermissionSetID)
		require.NoError(t, err)
		assert.Equal(t, want, count)
		count, err = capabilities.CountActiveGrantsReferencingCapability(ctx, entry.GrantedCapabilityIDs[0])
		require.NoError(t, err)
		assert.Equal(t, want, count)
		if want == 2 {
			f.removeHuman(t)
		} else if want == 1 {
			_, err = NewPermissionSetRepository(f.adapter).Delete(ctx, entry.PermissionSetID)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind, "agent-only grant protects permission set")
			err = NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter).Delete(ctx, f.serviceID)
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind, "agent-only grant protects provider deletion")
			var referenced bool
			require.NoError(t, f.adapter.db.QueryRowContext(ctx, activeProviderGrantReferenceQuery, f.serviceID).Scan(&referenced))
			assert.True(t, referenced, "agent-only grant protects provider identity")
			_, err = f.adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, time.Now().Add(-time.Hour), f.agent.ID)
			require.NoError(t, err)
		}
	}
	var referenced bool
	require.NoError(t, f.adapter.db.QueryRowContext(ctx, activeProviderGrantReferenceQuery, f.serviceID).Scan(&referenced))
	assert.False(t, referenced, "expired agent grant does not protect provider identity")
}
