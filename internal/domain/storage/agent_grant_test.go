package storage

import (
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrincipalKind_Valid(t *testing.T) {
	assert.True(t, PrincipalKindHuman.Valid())
	assert.True(t, PrincipalKindAgent.Valid())
	assert.False(t, PrincipalKind("").Valid())
	assert.False(t, PrincipalKind("Human").Valid())
}

func TestUserGrant_CopyKeepsPrincipalKind(t *testing.T) {
	grant := &UserGrant{ID: id.NewGrantID(), Principal: "p", PrincipalKind: PrincipalKindAgent, AgentID: id.NewAgentID()}

	assert.Equal(t, PrincipalKindAgent, grant.Copy().PrincipalKind)
}

func validAgentGrant() *AgentGrant {
	agentID := id.NewAgentID()
	until := time.Now().Add(time.Hour)
	setA, setB := id.MustParsePermissionSetID("10000000-0000-0000-0000-000000000002"), id.MustParsePermissionSetID("10000000-0000-0000-0000-000000000001")
	svcA, svcB := id.MustParseServiceID("20000000-0000-0000-0000-000000000001"), id.MustParseServiceID("20000000-0000-0000-0000-000000000002")
	return &AgentGrant{
		Grant: UserGrant{
			ID:            id.NewGrantID(),
			Principal:     id.Principal(agentID.String()),
			PrincipalKind: PrincipalKindAgent,
			AgentID:       agentID,
			ValidUntil:    &until,
			GrantedPermissionSets: []GrantedPermissionSetEntry{
				{PermissionSetID: setA, IncludedServiceIDs: []id.ServiceID{svcA}},
				{PermissionSetID: setB, IncludedServiceIDs: []id.ServiceID{svcA, svcB}},
			},
		},
		Bindings: []ServiceAccountBinding{
			{ServiceID: svcA, ServiceAccountID: id.NewServiceAccountID()},
			{ServiceID: svcB, ServiceAccountID: id.NewServiceAccountID()},
		},
		Version: 1,
	}
}

func TestAgentGrant_Validate(t *testing.T) {
	require.NoError(t, validAgentGrant().Validate())

	tests := map[string]func(*AgentGrant){
		"human kind":              func(g *AgentGrant) { g.Grant.PrincipalKind = PrincipalKindHuman },
		"empty kind":              func(g *AgentGrant) { g.Grant.PrincipalKind = "" },
		"principal not the agent": func(g *AgentGrant) { g.Grant.Principal = "alice@example.com" },
		"principal of another agent": func(g *AgentGrant) {
			g.Grant.Principal = id.Principal(id.NewAgentID().String())
		},
		"two bindings for one service": func(g *AgentGrant) { g.Bindings[1].ServiceID = g.Bindings[0].ServiceID },
		"unsorted bindings":            func(g *AgentGrant) { g.Bindings[0], g.Bindings[1] = g.Bindings[1], g.Bindings[0] },
		"version zero":                 func(g *AgentGrant) { g.Version = 0 },
		"negative version":             func(g *AgentGrant) { g.Version = -1 },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			grant := validAgentGrant()
			mutate(grant)
			assert.Error(t, grant.Validate())
		})
	}
}

func TestAgentGrant_Accessors(t *testing.T) {
	grant := validAgentGrant()

	assert.Equal(t, grant.Grant.AgentID, grant.AgentID())
	assert.Equal(t, []id.PermissionSetID{
		id.MustParsePermissionSetID("10000000-0000-0000-0000-000000000001"),
		id.MustParsePermissionSetID("10000000-0000-0000-0000-000000000002"),
	}, grant.PermissionSetIDs())
}

func TestAgentGrant_CopyIsIndependent(t *testing.T) {
	grant := validAgentGrant()
	copied := grant.Copy()
	require.Equal(t, grant, copied)

	copied.Bindings[0].ServiceAccountID = id.NewServiceAccountID()
	copied.Grant.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
	*copied.Grant.ValidUntil = copied.Grant.ValidUntil.Add(time.Hour)
	copied.Version = 7

	assert.NotEqual(t, grant.Bindings[0], copied.Bindings[0])
	assert.NotEqual(t, grant.Grant.GrantedPermissionSets[0].IncludedServiceIDs[0], copied.Grant.GrantedPermissionSets[0].IncludedServiceIDs[0])
	assert.NotEqual(t, *grant.Grant.ValidUntil, *copied.Grant.ValidUntil)
	assert.Equal(t, int64(1), grant.Version)
	assert.Nil(t, (*AgentGrant)(nil).Copy())
}
