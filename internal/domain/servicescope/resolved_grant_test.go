package servicescope

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveGrantLoadsAndResolvesIntents(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	stored := []storage.GrantedPermissionSetEntry{entry(identitySetID, identityID), {PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}

	grant, err := ResolveGrant(context.Background(), &fakePermissionSets{sets: sets}, &fakeCapabilities{defs: defs}, castAgent(), stored)

	require.NoError(t, err)
	assert.Equal(t, []storage.GrantedPermissionSetEntry{
		entry(identitySetID, identityID),
		{PermissionSetID: readSetID, Intent: storage.GrantIntentFull, GrantedCapabilityIDs: []id.CapabilityID{capabilityFor(readSetID, githubID)}},
	}, grant.Entries())
	assert.Equal(t, []id.ServiceID{identityID, githubID}, grant.IncludedServices())
	assert.Equal(t, storage.GrantIntentFull, stored[1].Intent)
	assert.Empty(t, stored[1].GrantedCapabilityIDs, "the stored entry is never rewritten")
}

func TestResolveGrantReportsLookupFailures(t *testing.T) {
	errStorage := errors.New("storage unavailable")
	stored := []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}

	_, err := ResolveGrant(context.Background(), &fakePermissionSets{err: errStorage}, &fakeCapabilities{defs: castDefinitions()}, castAgent(), stored)
	require.ErrorIs(t, err, errStorage)

	_, err = ResolveGrant(context.Background(), &fakePermissionSets{sets: castPermissionSets()}, &fakeCapabilities{err: errStorage}, castAgent(), stored)
	require.ErrorIs(t, err, errStorage)
}

func TestResolvedGrantEntriesAreCopies(t *testing.T) {
	grant := NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, castPermissionSets(), castDefinitions())

	entries := grant.Entries()
	entries[0].GrantedCapabilityIDs[0] = id.NewCapabilityID()

	assert.Equal(t, capabilityFor(readSetID, githubID), grant.Entries()[0].GrantedCapabilityIDs[0])
}

func TestValidityOrder(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	writeID := id.NewCapabilityID()
	defs[writeID] = storage.Capability{ID: writeID, CanonicalID: "github-write",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}}}
	sets[readSetID].Capabilities = append(sets[readSetID].Capabilities, storage.CapabilityEntry{CapabilityID: writeID, RequirementType: storage.RequirementTypeMandatory})
	undeclaredSet := castAgent()
	undeclaredSet.PermissionSets = slices.DeleteFunc(undeclaredSet.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool { return declared.PermissionSetID == jiraSetID })
	narrowed := castAgent()
	narrowed.PermissionSets[1].Capabilities = []storage.CapabilityEntry{{CapabilityID: writeID, RequirementType: storage.RequirementTypeMandatory}}
	foreign := id.NewCapabilityID()

	tests := []struct {
		name    string
		agent   *storage.Agent
		entries []storage.GrantedPermissionSetEntry
		want    GrantFailure
		wantID  id.CapabilityID
	}{
		{"valid", castAgent(), []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{capabilityFor(readSetID, githubID), writeID}}}, GrantValid, id.CapabilityID{}},
		{"an undeclared set comes first, even after a stale capability", undeclaredSet,
			[]storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{foreign}}, entry(jiraSetID, jiraID)},
			GrantPermissionSetUndeclared, id.CapabilityID{}},
		{"an undeclared capability comes before a missing mandatory one", narrowed,
			[]storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, GrantCapabilityUndeclared, capabilityFor(readSetID, githubID)},
		{"a capability its set no longer includes", castAgent(),
			[]storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{foreign, writeID}}}, GrantCapabilityStale, foreign},
		{"a missing set", castAgent(),
			[]storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), Intent: storage.GrantIntentFull}}, GrantPermissionSetUndeclared, id.CapabilityID{}},
		{"an explicit entry lacking a mandatory capability", castAgent(),
			[]storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, GrantMandatoryCapabilityMissing, writeID},
		{"a Full entry never lacks a mandatory capability", castAgent(),
			[]storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}}, GrantValid, id.CapabilityID{}},
		{"a Read-only entry lacks a mandatory write capability", castAgent(),
			[]storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentReadOnly}}, GrantMandatoryCapabilityMissing, writeID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failure, capabilityID := NewResolvedGrantEntries(tt.agent, tt.entries, sets, defs).Validity(tt.agent)
			assert.Equal(t, tt.want, failure)
			assert.Equal(t, tt.wantID, capabilityID)
		})
	}
}

func TestMissingMandatoryCapabilityInvalidatesEverySet(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	writeID := id.NewCapabilityID()
	defs[writeID] = storage.Capability{ID: writeID, CanonicalID: "github-write",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}}}
	sets[readSetID].Capabilities = append(sets[readSetID].Capabilities, storage.CapabilityEntry{CapabilityID: writeID, RequirementType: storage.RequirementTypeMandatory})
	grant := NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{entry(readSetID, githubID), entry(jiraSetID, jiraID)}, sets, defs)

	assert.Equal(t, CoveragePermissionSetMissing, Cover(castAgent(), grant, jiraID).Failure,
		"a service granted only by an unaffected set is still refused")
}

// A persisted grant can repeat a permission set. As in Cover, the final entry for a set decides
// whether it holds a capability now mandatory for the agent.
func TestMissingMandatoryCapabilityUsesTheFinalEntryOfARepeatedSet(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	writeID := id.NewCapabilityID()
	defs[writeID] = storage.Capability{ID: writeID, CanonicalID: "github-write",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}}}
	sets[readSetID].Capabilities = append(sets[readSetID].Capabilities, storage.CapabilityEntry{CapabilityID: writeID, RequirementType: storage.RequirementTypeMandatory})
	read := capabilityFor(readSetID, githubID)

	final := NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{
		{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{read}},
		{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{read, writeID}},
	}, sets, defs)
	failure, _ := final.Validity(castAgent())
	assert.Equal(t, GrantValid, failure, "the final entry holds the mandatory capability")

	earlier := NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{
		{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{read, writeID}},
		{PermissionSetID: readSetID, GrantedCapabilityIDs: []id.CapabilityID{read}},
	}, sets, defs)
	failure, missing := earlier.Validity(castAgent())
	assert.Equal(t, GrantMandatoryCapabilityMissing, failure, "only an earlier entry holds it")
	assert.Equal(t, writeID, missing)
}

// An intent entry whose set no longer offers anything it resolves to grants nothing, and the
// grant stays valid: capabilities removed later drop out without failing closed (FR-011).
func TestIntentResolvingToNothingKeepsTheGrantValid(t *testing.T) {
	grant := NewResolvedGrantEntries(castAgent(), []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentReadOnly}}, castPermissionSets(), castDefinitions())

	require.Empty(t, grant.Entries()[0].GrantedCapabilityIDs, "no capability of the set is read-only")
	failure, _ := grant.Validity(castAgent())
	assert.Equal(t, GrantValid, failure)
	assert.Equal(t, CoverageServiceOmitted, Cover(castAgent(), grant, githubID).Failure)
}

func TestReadOnlyIntentCoversOnlyReadOnlyCapabilities(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	readID := capabilityFor(readSetID, githubID)
	read := defs[readID]
	read.ReadOnly = true
	defs[readID] = read
	writeID := id.NewCapabilityID()
	defs[writeID] = storage.Capability{ID: writeID, CanonicalID: "github-admin",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"admin:org"}}}}
	sets[readSetID].Capabilities = append(sets[readSetID].Capabilities, storage.CapabilityEntry{CapabilityID: writeID, RequirementType: storage.RequirementTypeOptional})
	agent := castAgent()
	agent.ServiceRequirements = nil

	coverage := Cover(agent, NewResolvedGrantEntries(agent, []storage.GrantedPermissionSetEntry{{PermissionSetID: readSetID, Intent: storage.GrantIntentReadOnly}}, sets, defs), githubID)

	assert.Equal(t, CoverageSatisfied, coverage.Failure)
	assert.Equal(t, []string{"repo", "user:email"}, coverage.EffectiveScopes)
}

func TestCandidatesListOnlyOfferedCapabilities(t *testing.T) {
	sets := castPermissionSets()
	defs := castDefinitions()
	pairID := id.NewCapabilityID()
	defs[pairID] = storage.Capability{ID: pairID, CanonicalID: "github-to-salesforce",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: githubID, Scopes: []string{"repo"}}, {ServiceID: salesforceID, Scopes: []string{"api"}}}}
	sets[triageSetID].Capabilities = append(sets[triageSetID].Capabilities, storage.CapabilityEntry{CapabilityID: pairID, RequirementType: storage.RequirementTypeOptional})

	outcome := Evaluate(castAgent(), NewResolvedGrantEntries(castAgent(), nil, sets, defs), githubID, SessionSnapshot{Usability: UsabilityUsable, Scopes: []string{"repo", "user:email"}})

	for _, candidate := range outcome.Candidates {
		for _, covering := range candidate.Capabilities {
			assert.NotEqual(t, pairID, covering.CapabilityID, "a capability needing Salesforce, outside the agent's requirements, is not offered")
		}
	}
}
