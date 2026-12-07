package servicescope

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

type fakeSnapshots struct {
	snapshots map[id.ServiceID]SessionSnapshot
	reads     map[id.ServiceID]int
}

func (f *fakeSnapshots) ServiceSessionSnapshot(_ context.Context, _ id.Principal, serviceID id.ServiceID) SessionSnapshot {
	if f.reads == nil {
		f.reads = map[id.ServiceID]int{}
	}
	f.reads[serviceID]++
	if snapshot, ok := f.snapshots[serviceID]; ok {
		return snapshot
	}
	return SessionSnapshot{Usability: UsabilityMissing}
}

func TestEvaluatorEvaluateRequested(t *testing.T) {
	snapshots := &fakeSnapshots{snapshots: map[id.ServiceID]SessionSnapshot{
		githubID: {Usability: UsabilityUsable, Scopes: []string{"repo", "user:email"}},
	}}
	evaluator := NewEvaluator(&fakePermissionSets{sets: castPermissionSets()}, &fakeCapabilities{defs: castDefinitions()}, snapshots)
	outcomes, err := evaluator.Evaluate(context.Background(), "alice@example.com", castAgent(),
		[]storage.GrantedPermissionSetEntry{entry(readSetID, githubID)}, []id.ServiceID{githubID, jiraID})
	require.NoError(t, err)
	require.Len(t, outcomes, 2)
	assert.True(t, outcomes[0].Satisfied)
	assert.Len(t, outcomes[0].Candidates, 2)
	assert.False(t, outcomes[1].Satisfied)
	assert.Equal(t, UsabilityMissing, outcomes[1].Usability)
	assert.Equal(t, 1, snapshots.reads[githubID], "one verified snapshot per service")
	assert.False(t, AllSatisfied(outcomes))
	assert.False(t, AnyTransient(outcomes))
	assert.True(t, AnyTransient([]Outcome{{Selected: true, Usability: UsabilityUnverifiableTransient}}))
	assert.False(t, AnyTransient([]Outcome{{Usability: UsabilityUnverifiableTransient}}), "not selected precedes transient usability")
	assert.True(t, AnyTransient([]Outcome{{Usability: UsabilityUnverifiableTransient}, {Selected: true, Usability: UsabilityUnverifiableTransient}}))

	_, err = NewEvaluator(&fakePermissionSets{sets: castPermissionSets()}, &fakeCapabilities{err: errStorage}, snapshots).Evaluate(context.Background(), "alice@example.com", castAgent(), nil, []id.ServiceID{githubID})
	require.ErrorIs(t, err, errStorage)

	_, err = NewEvaluator(&fakePermissionSets{err: errStorage}, &fakeCapabilities{defs: castDefinitions()}, snapshots).Evaluate(context.Background(), "alice@example.com", castAgent(), nil, []id.ServiceID{githubID})
	assert.ErrorIs(t, err, errStorage)
}

func TestEvaluatorEvaluateResolvesFullIntent(t *testing.T) {
	snapshots := &fakeSnapshots{snapshots: map[id.ServiceID]SessionSnapshot{
		githubID: {Usability: UsabilityUsable, Scopes: []string{"repo", "user:email"}},
	}}
	evaluator := NewEvaluator(&fakePermissionSets{sets: castPermissionSets()}, &fakeCapabilities{defs: castDefinitions()}, snapshots)
	full := storage.GrantedPermissionSetEntry{PermissionSetID: readSetID, Intent: storage.GrantIntentFull}

	outcomes, err := evaluator.Evaluate(context.Background(), "alice@example.com", castAgent(),
		[]storage.GrantedPermissionSetEntry{full}, []id.ServiceID{githubID})
	require.NoError(t, err)
	require.Len(t, outcomes, 1)
	assert.True(t, outcomes[0].Satisfied, "a Full entry resolves to the set's capabilities before coverage")

	resolved := entry(readSetID, githubID)
	resolved.Intent = storage.GrantIntentFull
	again, err := evaluator.Evaluate(context.Background(), "alice@example.com", castAgent(),
		[]storage.GrantedPermissionSetEntry{resolved}, []id.ServiceID{githubID})
	require.NoError(t, err)
	assert.Equal(t, outcomes, again, "an already resolved selection evaluates the same")
}
