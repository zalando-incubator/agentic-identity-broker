package servicescope

import (
	"slices"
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
		coverage := Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID), entry(triageSetID, githubID)}, sets, defs), githubID)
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
		assert.False(t, Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, withEmail, defs), githubID).RequiredScopesCovered)
		coverage := Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID), entry(emailSet, githubID)}, withEmail, defs), githubID)
		assert.True(t, coverage.RequiredScopesCovered)
		assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
	})

	t.Run("require_all_scopes and no requirements use the full union despite empty required scopes", func(t *testing.T) {
		agent := castAgent()
		agent.ServiceRequirements[0] = storage.ServiceRequirement{ServiceID: githubID, RequirementType: storage.RequirementTypeOptional, RequireAllScopes: true}
		coverage := Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID)
		assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
		assert.True(t, coverage.RequiredScopesCovered)

		agent.ServiceRequirements = nil
		coverage = Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(triageSetID, githubID)}, sets, defs), githubID)
		assert.Equal(t, []string{"repo"}, coverage.EffectiveScopes)
		assert.True(t, coverage.RequiredScopesCovered)
	})

	t.Run("structural and inclusion failures are preserved", func(t *testing.T) {
		assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(id.NewPermissionSetID(), githubID)}, sets, defs), githubID).Failure)
		assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID)}, sets, defs), githubID).Failure)
		assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID)}, sets, defs), githubID).Failure)
		assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID, githubID)}, sets, defs), githubID).Failure,
			"a granted capability the set no longer includes fails closed")
		withoutDefinitions := capability.Definitions{}
		assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, withoutDefinitions), githubID).Failure,
			"a granted capability without a definition fails closed")
		undeclaredSet := castAgent()
		undeclaredSet.PermissionSets = slices.DeleteFunc(undeclaredSet.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool { return declared.PermissionSetID == readSetID })
		assert.Equal(t, CoveragePermissionSetMissing, Cover(undeclaredSet, NewResolvedGrantEntries(undeclaredSet, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID).Failure,
			"a grant of a permission set the agent no longer declares fails closed")

		agent := castAgent()
		agent.ServiceRequirements = agent.ServiceRequirements[1:]
		assert.Equal(t, CoverageServiceRequirementExcluded, Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID).Failure)

		agent = castAgent()
		agent.ServiceRequirements[0].RequiredScopes = []string{"admin:org"}
		coverage := Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID)
		assert.Equal(t, CoverageScopeIntersectionEmpty, coverage.Failure)
		assert.False(t, coverage.RequiredScopesCovered)
	})

	t.Run("undeclared permission sets are detected before resolution", func(t *testing.T) {
		assert.True(t, UndeclaredPermissionSet(castAgent(), []storage.GrantedPermissionSetEntry{entry(id.NewPermissionSetID(), githubID)}, sets))
		assert.False(t, UndeclaredPermissionSet(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets))
	})

	t.Run("a granted capability outside the agent's effective list is undeclared", func(t *testing.T) {
		twoCapabilities := map[id.PermissionSetID]*storage.PermissionSet{}
		twoDefs := capability.Definitions{}
		withSet(twoCapabilities, twoDefs, readSetID, githubID, "repo")
		twoCapabilities[readSetID].Capabilities = append(twoCapabilities[readSetID].Capabilities,
			storage.CapabilityEntry{CapabilityID: capabilityFor(readSetID, jiraID), RequirementType: storage.RequirementTypeOptional})
		agent := castAgent()
		agent.PermissionSets[1].Capabilities = []storage.CapabilityEntry{{CapabilityID: capabilityFor(readSetID, githubID), RequirementType: storage.RequirementTypeOptional}}
		grant := []storage.GrantedPermissionSetEntry{entry(readSetID, githubID, jiraID)}
		undeclared, found := firstUndeclaredCapability(agent, grant, twoCapabilities)
		assert.True(t, found)
		assert.Equal(t, capabilityFor(readSetID, jiraID), undeclared)

		stale := []storage.GrantedPermissionSetEntry{entry(readSetID, salesforceID)}
		assert.False(t, UndeclaredPermissionSet(agent, stale, twoCapabilities), "a capability no longer in the set is stale, not undeclared")
		staleID, isStale := firstStaleCapability(stale, twoCapabilities, twoDefs)
		assert.True(t, isStale)
		assert.Equal(t, capabilityFor(readSetID, salesforceID), staleID)
	})

	t.Run("a two-service capability covers both services with its own scopes", func(t *testing.T) {
		setID := id.NewPermissionSetID()
		capabilityID := id.NewCapabilityID()
		twoService := map[id.PermissionSetID]*storage.PermissionSet{setID: {ID: setID, Capabilities: []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeOptional}}}}
		twoDefs := capability.Definitions{capabilityID: {ID: capabilityID, ServiceScopes: []storage.CapabilityServiceScope{
			{ServiceID: githubID, Scopes: []string{"repo"}}, {ServiceID: jiraID, Scopes: []string{"read:jira-work"}},
		}}}
		agent := &storage.Agent{PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional}}}
		grant := []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, GrantedCapabilityIDs: []id.CapabilityID{capabilityID}}}
		assert.Equal(t, []string{"repo"}, Cover(agent, NewResolvedGrantEntries(agent, grant, twoService, twoDefs), githubID).EffectiveScopes)
		assert.Equal(t, []string{"read:jira-work"}, Cover(agent, NewResolvedGrantEntries(agent, grant, twoService, twoDefs), jiraID).EffectiveScopes)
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
	assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), entries, sets, defs), githubID).Failure)
}

func TestCoverResolvedFullIntent(t *testing.T) {
	defs := castDefinitions()

	t.Run("a resolved Full entry covers like the explicit entry it resolves to", func(t *testing.T) {
		sets := castPermissionSets()
		resolved := capability.ResolveIntents(castAgent(), []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}, sets, defs)
		assert.Equal(t, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, sets, defs), githubID),
			Cover(castAgent(), NewResolvedGrantEntries(castAgent(), resolved, sets, defs), githubID))
	})

	t.Run("a Full entry for a set the agent no longer declares fails closed", func(t *testing.T) {
		sets := castPermissionSets()
		agent := castAgent()
		agent.PermissionSets = slices.DeleteFunc(agent.PermissionSets, func(e storage.AgentPermissionSetEntry) bool { return e.PermissionSetID == readSetID })
		resolved := capability.ResolveIntents(agent, []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}, sets, defs)
		_, undeclared := firstUndeclaredCapability(agent, resolved, sets)
		assert.True(t, undeclared)
		assert.Equal(t, CoveragePermissionSetMissing, Cover(agent, NewResolvedGrantEntries(agent, resolved, sets, defs), githubID).Failure)
	})

	t.Run("a Full entry drops a capability removed from its set without failing closed", func(t *testing.T) {
		sets := castPermissionSets()
		removed := id.NewCapabilityID()
		sets[readSetID] = &storage.PermissionSet{ID: readSetID, Capabilities: []storage.CapabilityEntry{
			{CapabilityID: capabilityFor(readSetID, githubID), RequirementType: storage.RequirementTypeOptional},
		}}
		stored := []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}
		resolved := capability.ResolveIntents(castAgent(), stored, sets, defs)
		assert.NotContains(t, resolved[0].GrantedCapabilityIDs, removed)
		_, stale := firstStaleCapability(resolved, sets, defs)
		assert.False(t, stale)
		assert.Equal(t, CoverageSatisfied, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), resolved, sets, defs), githubID).Failure)
	})
}

func TestMissingMandatoryCapabilityInvalidatesTheGrant(t *testing.T) {
	defs := castDefinitions()
	sets := castPermissionSets()
	mandatoryCapability := id.NewCapabilityID()
	defs[mandatoryCapability] = storage.Capability{ID: mandatoryCapability, CanonicalID: "github-issues-write",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}}}
	sets[readSetID] = &storage.PermissionSet{ID: readSetID, Capabilities: []storage.CapabilityEntry{
		{CapabilityID: capabilityFor(readSetID, githubID), RequirementType: storage.RequirementTypeOptional},
		{CapabilityID: mandatoryCapability, RequirementType: storage.RequirementTypeMandatory},
	}}
	explicit := []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}

	missing, ok := firstMissingMandatoryCapability(castAgent(), explicit, sets, defs)
	assert.True(t, ok)
	assert.Equal(t, mandatoryCapability, missing)
	assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), NewResolvedGrantEntries(castAgent(), explicit, sets, defs), githubID).Failure)

	full := capability.ResolveIntents(castAgent(), []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}, sets, defs)
	_, ok = firstMissingMandatoryCapability(castAgent(), full, sets, defs)
	assert.False(t, ok, "a Full entry never lacks a mandatory capability")

	withMandatory := []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{capabilityFor(readSetID, githubID), mandatoryCapability}}}
	_, ok = firstMissingMandatoryCapability(castAgent(), withMandatory, sets, defs)
	assert.False(t, ok)
}
