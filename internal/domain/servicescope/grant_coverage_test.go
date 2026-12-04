package servicescope

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestCover(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()

	t.Run("fixed requirement intersects the selected union with the ceiling", func(t *testing.T) {
		coverage := Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID), entry(triageSetID, githubID)}, sets, defs, githubID)
		assert.Equal(t, CoverageSatisfied, coverage.Failure)
		assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
		assert.True(t, coverage.RequiredScopesCovered)
	})

	t.Run("complementary sets cover required scopes together", func(t *testing.T) {
		agent := castAgent()
		emailSet := id.NewPermissionSetID()
		withEmail := map[id.PermissionSetID]*storage.PermissionSet{triageSetID: sets[triageSetID]}
		withSet(withEmail, defs, emailSet, githubID, "user:email")
		agent.PermissionSets = append(agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: emailSet, RequirementType: storage.RequirementTypeOptional})
		assert.False(t, Cover(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, withEmail, defs, githubID).RequiredScopesCovered)
		coverage := Cover(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID), entry(emailSet, githubID)}, withEmail, defs, githubID)
		assert.True(t, coverage.RequiredScopesCovered)
		assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
	})

	t.Run("require_all_scopes and no requirements use the full union despite empty required scopes", func(t *testing.T) {
		agent := castAgent()
		agent.ServiceRequirements[0] = storage.ServiceRequirement{ServiceID: githubID, RequirementType: storage.RequirementTypeOptional, RequireAllScopes: true}
		coverage := Cover(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs, githubID)
		assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
		assert.True(t, coverage.RequiredScopesCovered)

		agent.ServiceRequirements = nil
		coverage = Cover(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, sets, defs, githubID)
		assert.Equal(t, []string{"repo"}, coverage.EffectiveScopes)
		assert.True(t, coverage.RequiredScopesCovered)
	})

	t.Run("structural and inclusion failures are preserved", func(t *testing.T) {
		assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(id.NewPermissionSetID(), githubID)}, sets, defs, githubID).Failure)
		assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID)}, sets, defs, githubID).Failure)
		assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID)}, sets, defs, githubID).Failure)
		assert.Equal(t, CoverageServiceDefinitionMissing, Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID, githubID)}, sets, defs, githubID).Failure,
			"an included service that no capability of the set needs is not defined")
		withoutDefinitions := capability.Definitions{}
		assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, withoutDefinitions, githubID).Failure,
			"a capability without a definition fails closed")

		agent := castAgent()
		agent.ServiceRequirements = agent.ServiceRequirements[1:]
		assert.Equal(t, CoverageServiceRequirementExcluded, Cover(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs, githubID).Failure)

		agent = castAgent()
		agent.ServiceRequirements[0].RequiredScopes = []string{"admin:org"}
		coverage := Cover(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs, githubID)
		assert.Equal(t, CoverageScopeIntersectionEmpty, coverage.Failure)
		assert.False(t, coverage.RequiredScopesCovered)
	})

	t.Run("undeclared permission sets are detected before resolution", func(t *testing.T) {
		assert.True(t, UndeclaredPermissionSet(castAgent(), []storage.GrantedPermissionSetEntry{entry(id.NewPermissionSetID(), githubID)}))
		assert.False(t, UndeclaredPermissionSet(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}))
	})

	t.Run("an included service only the agent's narrowed entry leaves out is not covered", func(t *testing.T) {
		twoCapabilities := map[id.PermissionSetID]*storage.PermissionSet{}
		twoDefs := capability.Definitions{}
		withSet(twoCapabilities, twoDefs, readSetID, githubID, "repo")
		jiraCapability := capabilityFor(readSetID, jiraID)
		twoCapabilities[readSetID].Capabilities = append(twoCapabilities[readSetID].Capabilities,
			storage.CapabilityEntry{CapabilityID: jiraCapability, RequirementType: storage.RequirementTypeOptional})
		twoDefs[jiraCapability] = storage.Capability{ID: jiraCapability, ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: jiraID, Scopes: []string{"read:jira-work"}}}}
		agent := castAgent()
		agent.ServiceRequirements = nil
		agent.PermissionSets[1].Capabilities = []storage.CapabilityEntry{{CapabilityID: capabilityFor(readSetID, githubID), RequirementType: storage.RequirementTypeOptional}}
		grant := []storage.GrantedPermissionSetEntry{entry(readSetID, githubID, jiraID)}
		assert.Equal(t, []id.CapabilityID{capabilityFor(readSetID, githubID)}, GrantedCapabilities(agent, twoCapabilities[readSetID], grant[0], twoDefs))
		assert.Equal(t, CoverageSatisfied, Cover(agent, grant, twoCapabilities, twoDefs, githubID).Failure)
		assert.Equal(t, CoverageServiceDefinitionMissing, Cover(agent, grant, twoCapabilities, twoDefs, jiraID).Failure)
	})

	t.Run("a capability of an included set without a definition fails closed", func(t *testing.T) {
		setID := id.NewPermissionSetID()
		defined, undefined := id.NewCapabilityID(), id.NewCapabilityID()
		withUndefined := map[id.PermissionSetID]*storage.PermissionSet{setID: {ID: setID, Capabilities: []storage.CapabilityEntry{
			{CapabilityID: defined, RequirementType: storage.RequirementTypeOptional},
			{CapabilityID: undefined, RequirementType: storage.RequirementTypeOptional},
		}}}
		onlyDefined := capability.Definitions{defined: {ID: defined, ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}}}}
		agent := &storage.Agent{PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional}}}
		grant := []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, IncludedServiceIDs: []id.ServiceID{githubID}}}
		assert.Equal(t, CoveragePermissionSetMissing, Cover(agent, grant, withUndefined, onlyDefined, githubID).Failure)
	})

	t.Run("a two-service capability covers both services with its own scopes", func(t *testing.T) {
		setID := id.NewPermissionSetID()
		capabilityID := id.NewCapabilityID()
		twoService := map[id.PermissionSetID]*storage.PermissionSet{setID: {ID: setID, Capabilities: []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeOptional}}}}
		twoDefs := capability.Definitions{capabilityID: {ID: capabilityID, ServiceScopes: []storage.CapabilityServiceScope{
			{ServiceID: githubID, Scopes: []string{"repo"}}, {ServiceID: jiraID, Scopes: []string{"read:jira-work"}},
		}}}
		agent := &storage.Agent{PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional}}}
		grant := []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, IncludedServiceIDs: []id.ServiceID{githubID, jiraID}}}
		assert.Equal(t, []string{"repo"}, Cover(agent, grant, twoService, twoDefs, githubID).EffectiveScopes)
		assert.Equal(t, []string{"read:jira-work"}, Cover(agent, grant, twoService, twoDefs, jiraID).EffectiveScopes)
	})
}

func TestCoverDuplicateEntryUsesFinalInclusion(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	withSet(sets, defs, readSetID, githubID, "repo", "user:email")
	jiraCapability := capabilityFor(readSetID, jiraID)
	sets[readSetID].Capabilities = append(sets[readSetID].Capabilities, storage.CapabilityEntry{CapabilityID: jiraCapability, RequirementType: storage.RequirementTypeOptional})
	defs[jiraCapability] = storage.Capability{ID: jiraCapability, ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: jiraID, Scopes: []string{"read:jira-work"}}}}
	entries := []storage.GrantedPermissionSetEntry{entry(readSetID, githubID), entry(readSetID, jiraID)}
	assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), entries, sets, defs, githubID).Failure)
}
