package servicescope

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestSessionSnapshotFor(t *testing.T) {
	snapshot := SessionSnapshot{Usability: UsabilityUsable, Scopes: []string{"repo", "user:email"}}
	assert.Equal(t, UsabilityUsable, snapshot.For(nil))
	assert.Equal(t, UsabilityUsable, snapshot.For([]string{"repo"}))
	assert.Equal(t, UsabilityUnusableDefinitive, snapshot.For([]string{"repo", "admin:org"}))
	for _, state := range []Usability{UsabilityMissing, UsabilityUnusableDefinitive, UsabilityUnverifiableTransient} {
		assert.Equal(t, state, SessionSnapshot{Usability: state, Scopes: []string{"repo"}}.For([]string{"repo"}))
	}
}

func TestEvaluate(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	usable := SessionSnapshot{Usability: UsabilityUsable, Scopes: []string{"repo", "user:email"}}

	t.Run("selected, covered and usable is satisfied", func(t *testing.T) {
		outcome := Evaluate(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID), entry(readSetID, githubID)}, sets, defs), githubID, usable)
		assert.True(t, outcome.Selected)
		assert.True(t, outcome.RequiredScopesCovered)
		assert.Equal(t, UsabilityUsable, outcome.Usability)
		assert.True(t, outcome.Satisfied)
		assert.Equal(t, []string{"repo", "user:email"}, outcome.RequiredScopes)
	})

	t.Run("every declared candidate is listed with supplied required scopes and contribution usability", func(t *testing.T) {
		outcome := Evaluate(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID)}, sets, defs), githubID, SessionSnapshot{Usability: UsabilityUsable, Scopes: []string{"repo"}})
		assert.False(t, outcome.Selected)
		assert.False(t, outcome.Satisfied)
		assert.Equal(t, UsabilityUnusableDefinitive, outcome.Baseline, "the baseline checks the configured required scopes")
		assert.Equal(t, []Candidate{
			{PermissionSetID: readSetID, SuppliedRequiredScopes: []string{"repo", "user:email"}, Usability: UsabilityUnusableDefinitive,
				Capabilities: []CoveringCapability{{CapabilityID: capabilityFor(readSetID, githubID), SuppliedRequiredScopes: []string{"repo", "user:email"}}}},
			{PermissionSetID: triageSetID, SuppliedRequiredScopes: []string{"repo"}, Usability: UsabilityUsable,
				Capabilities: []CoveringCapability{{CapabilityID: capabilityFor(triageSetID, githubID), SuppliedRequiredScopes: []string{"repo"}}}},
		}, outcome.Candidates)
	})

	t.Run("an optional capability needing several services makes its set a candidate", func(t *testing.T) {
		sets, defs := castPermissionSets(), castDefinitions()
		pairSetID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440005")
		pairID := id.MustParseCapabilityID("990e8400-e29b-41d4-a716-446655440005")
		sets[pairSetID] = &storage.PermissionSet{ID: pairSetID, Capabilities: []storage.CapabilityEntry{{CapabilityID: pairID, RequirementType: storage.RequirementTypeOptional}}}
		defs[pairID] = storage.Capability{ID: pairID, CanonicalID: "github-jira", ServiceScopes: []storage.CapabilityServiceScope{
			{ServiceID: githubID, Scopes: []string{"repo"}},
			{ServiceID: jiraID, Scopes: []string{"read:jira-work"}},
		}}
		agent := castAgent()
		agent.PermissionSets = append(agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: pairSetID, RequirementType: storage.RequirementTypeOptional})

		for _, serviceID := range []id.ServiceID{githubID, jiraID} {
			outcome := Evaluate(agent, NewResolvedGrantEntries(agent, nil, sets, defs), serviceID, usable)
			assert.True(t, slices.ContainsFunc(outcome.Candidates, func(candidate Candidate) bool { return candidate.PermissionSetID == pairSetID }), "service %s", serviceID)
			assert.Equal(t, CoverageSatisfied, Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{{PermissionSetID: pairSetID, GrantedCapabilityIDs: []id.CapabilityID{pairID}}}, sets, defs), serviceID).Failure,
				"a grant of the capability covers both services")
		}
	})

	t.Run("a capability needing a service outside the agent's requirements does not make its set a candidate", func(t *testing.T) {
		sets, defs := castPermissionSets(), castDefinitions()
		pairSetID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440005")
		pairID := id.MustParseCapabilityID("990e8400-e29b-41d4-a716-446655440005")
		sets[pairSetID] = &storage.PermissionSet{ID: pairSetID, Capabilities: []storage.CapabilityEntry{{CapabilityID: pairID, RequirementType: storage.RequirementTypeOptional}}}
		defs[pairID] = storage.Capability{ID: pairID, CanonicalID: "github-jira", ServiceScopes: []storage.CapabilityServiceScope{
			{ServiceID: githubID, Scopes: []string{"repo"}},
			{ServiceID: jiraID, Scopes: []string{"read:jira-work"}},
		}}
		agent := castAgent()
		agent.ServiceRequirements = agent.ServiceRequirements[:1]
		agent.PermissionSets = append(agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: pairSetID, RequirementType: storage.RequirementTypeOptional})

		outcome := Evaluate(agent, NewResolvedGrantEntries(agent, nil, sets, defs), githubID, usable)
		assert.False(t, slices.ContainsFunc(outcome.Candidates, func(candidate Candidate) bool { return candidate.PermissionSetID == pairSetID }),
			"consent cannot include Jira for this agent, so it cannot grant the capability")
	})

	t.Run("a partial selection does not cover fixed required scopes", func(t *testing.T) {
		outcome := Evaluate(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, sets, defs), githubID, usable)
		assert.True(t, outcome.Selected)
		assert.False(t, outcome.RequiredScopesCovered)
		assert.False(t, outcome.Satisfied)
	})

	t.Run("valid tokens missing a selected contribution are unusable under all-scopes and no requirements", func(t *testing.T) {
		repoOnly := SessionSnapshot{Usability: UsabilityUsable, Scopes: []string{"repo"}}
		agent := castAgent()
		agent.ServiceRequirements[0] = storage.ServiceRequirement{ServiceID: githubID, RequirementType: storage.RequirementTypeOptional, RequireAllScopes: true}
		for _, candidate := range []*storage.Agent{agent, {ID: agent.ID, PermissionSets: agent.PermissionSets}} {
			outcome := Evaluate(candidate, NewResolvedGrantEntries(candidate, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID, repoOnly)
			assert.Empty(t, outcome.RequiredScopes)
			assert.Equal(t, UsabilityUsable, outcome.Baseline)
			assert.True(t, outcome.RequiredScopesCovered)
			assert.Equal(t, UsabilityUnusableDefinitive, outcome.Usability)
			assert.False(t, outcome.Satisfied)
			assert.Equal(t, UsabilityUnusableDefinitive, outcome.Candidates[0].Usability)
			assert.Equal(t, UsabilityUsable, outcome.Candidates[1].Usability)

			outcome = Evaluate(candidate, NewResolvedGrantEntries(candidate, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, sets, defs), githubID, repoOnly)
			assert.True(t, outcome.Satisfied)
		}
	})

	t.Run("every usability outcome is preserved", func(t *testing.T) {
		for _, state := range []Usability{UsabilityMissing, UsabilityUnusableDefinitive, UsabilityUnverifiableTransient} {
			outcome := Evaluate(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID, SessionSnapshot{Usability: state})
			assert.Equal(t, state, outcome.Usability)
			assert.Equal(t, state, outcome.Baseline)
			assert.False(t, outcome.Satisfied)
		}
	})

	t.Run("a set that coverage would reject on its own is not a candidate", func(t *testing.T) {
		withoutRequiredScopes := castAgent()
		withoutRequiredScopes.ServiceRequirements[0].RequiredScopes = nil
		unlisted := castAgent()
		unlisted.ServiceRequirements = unlisted.ServiceRequirements[1:]
		for name, agent := range map[string]*storage.Agent{
			"fixed requirement without required scopes": withoutRequiredScopes,
			"service missing from the requirements":     unlisted,
		} {
			outcome := Evaluate(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID, usable)
			assert.Empty(t, outcome.Candidates, name)
			assert.False(t, outcome.Satisfied, name)
		}
	})

	t.Run("structural coverage denials are never satisfied", func(t *testing.T) {
		agent := castAgent()
		agent.ServiceRequirements[0].RequiredScopes = []string{"admin:org"}
		outcome := Evaluate(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID, usable)
		assert.Equal(t, CoverageScopeIntersectionEmpty, outcome.Failure)
		assert.False(t, outcome.Satisfied)
	})
}

func TestEvaluateCoveringCapabilities(t *testing.T) {
	sets, defs := castPermissionSets(), castDefinitions()
	setID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440009")
	view, write, other := id.NewCapabilityID(), id.NewCapabilityID(), id.NewCapabilityID()
	defs[view] = storage.Capability{ID: view, CanonicalID: "github-view", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"user:email"}}}}
	defs[write] = storage.Capability{ID: write, CanonicalID: "github-write", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo", "admin:org"}}}}
	defs[other] = storage.Capability{ID: other, CanonicalID: "jira-read", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: jiraID, Scopes: []string{"read:jira-work"}}}}
	sets[setID] = &storage.PermissionSet{ID: setID, Capabilities: []storage.CapabilityEntry{
		{CapabilityID: view, RequirementType: storage.RequirementTypeOptional},
		{CapabilityID: write, RequirementType: storage.RequirementTypeOptional},
		{CapabilityID: other, RequirementType: storage.RequirementTypeOptional},
	}}
	agent := castAgent()
	agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional}}

	outcome := Evaluate(agent, NewResolvedGrantEntries(agent, nil, sets, defs), githubID, SessionSnapshot{Usability: UsabilityMissing})

	require.Len(t, outcome.Candidates, 1)
	assert.Equal(t, []CoveringCapability{
		{CapabilityID: view, SuppliedRequiredScopes: []string{"user:email"}},
		{CapabilityID: write, SuppliedRequiredScopes: []string{"repo"}},
	}, outcome.Candidates[0].Capabilities, "each capability needing the service supplies its share of the required scopes; jira-read does not need GitHub")
}
