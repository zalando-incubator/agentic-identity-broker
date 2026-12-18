package servicescope

import (
	"context"
	"fmt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// SnapshotReader returns one verified session snapshot for a principal's service.
type SnapshotReader interface {
	ServiceSessionSnapshot(ctx context.Context, principal id.Principal, serviceID id.ServiceID) SessionSnapshot
}

// Evaluator evaluates requested services against a grant selection, loading the agent's
// declared and selected permission sets and their capability definitions once and one session
// snapshot per service.
type Evaluator struct {
	permissionSets PermissionSetLookup
	capabilities   capability.Resolver
	sessions       SnapshotReader
}

// NewEvaluator creates an Evaluator.
func NewEvaluator(permissionSets PermissionSetLookup, capabilities capability.Resolver, sessions SnapshotReader) *Evaluator {
	if permissionSets == nil || capabilities == nil || sessions == nil {
		panic("servicescope.NewEvaluator: dependencies must not be nil")
	}
	return &Evaluator{permissionSets: permissionSets, capabilities: capabilities, sessions: sessions}
}

// Evaluate returns one outcome per requested service, in request order. It resolves the
// intents of the stored selection before coverage. Only a permission-set
// or capability lookup failure is an error; session failures are usability outcomes.
func (e *Evaluator) Evaluate(ctx context.Context, principal id.Principal, agent *storage.Agent, selection []storage.GrantedPermissionSetEntry, serviceIDs []id.ServiceID) ([]Outcome, error) {
	ids := make([]id.PermissionSetID, 0, len(agent.PermissionSets)+len(selection))
	seen := map[id.PermissionSetID]bool{}
	for _, declared := range agent.PermissionSets {
		if !seen[declared.PermissionSetID] {
			seen[declared.PermissionSetID] = true
			ids = append(ids, declared.PermissionSetID)
		}
	}
	for _, selected := range selection {
		if !seen[selected.PermissionSetID] {
			seen[selected.PermissionSetID] = true
			ids = append(ids, selected.PermissionSetID)
		}
	}
	sets := map[id.PermissionSetID]*storage.PermissionSet{}
	var resolved []*storage.PermissionSet
	if len(ids) > 0 {
		var err error
		resolved, err = e.permissionSets.GetByIDs(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("resolve permission sets: %w", err)
		}
		for _, set := range resolved {
			sets[set.ID] = set
		}
	}
	defs, err := capability.Resolve(ctx, e.capabilities, capability.ReferencedIDs(resolved, selection))
	if err != nil {
		return nil, err
	}
	return e.EvaluateResolved(ctx, principal, agent, selection, serviceIDs, sets, defs), nil
}

// EvaluateResolved checks sessions against an already-resolved capability-model snapshot.
// Grant writers use it before locking so cached definitions cannot mask a required recheck.
func (e *Evaluator) EvaluateResolved(ctx context.Context, principal id.Principal, agent *storage.Agent, selection []storage.GrantedPermissionSetEntry, serviceIDs []id.ServiceID, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) []Outcome {
	grant := NewResolvedGrantEntries(agent, selection, sets, defs)
	outcomes := make([]Outcome, len(serviceIDs))
	for i, serviceID := range serviceIDs {
		outcomes[i] = Evaluate(agent, grant, serviceID, e.sessions.ServiceSessionSnapshot(ctx, principal, serviceID))
	}
	return outcomes
}

// AllSatisfied reports whether every outcome is satisfied.
func AllSatisfied(outcomes []Outcome) bool {
	for _, outcome := range outcomes {
		if !outcome.Satisfied {
			return false
		}
	}
	return true
}

// AnyTransient reports whether usability of a selected requested service could not be verified.
// An unselected service is ignored: not selected takes precedence over transient usability, as in
// Outcome.Reason, so it leads to focused consent or a not_selected refusal instead of a retry.
func AnyTransient(outcomes []Outcome) bool {
	for _, outcome := range outcomes {
		if outcome.Selected && outcome.Usability == UsabilityUnverifiableTransient {
			return true
		}
	}
	return false
}
