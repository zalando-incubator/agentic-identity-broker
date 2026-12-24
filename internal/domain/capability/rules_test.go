package capability

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	mandatory = storage.RequirementTypeMandatory
	optional  = storage.RequirementTypeOptional
)

type fixture struct {
	google, slack, github id.ServiceID
	view, edit, post      storage.Capability
	defs                  Definitions
}

func newFixture() fixture {
	f := fixture{google: id.NewServiceID(), slack: id.NewServiceID(), github: id.NewServiceID()}
	f.view = storage.Capability{ID: id.NewCapabilityID(), CanonicalID: "google-calendar-view",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: f.google, Scopes: []string{"calendar.readonly"}}}}
	f.edit = storage.Capability{ID: id.NewCapabilityID(), CanonicalID: "google-calendar-edit",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: f.google, Scopes: []string{"calendar.events", "calendar.readonly"}}}}
	f.post = storage.Capability{ID: id.NewCapabilityID(), CanonicalID: "calendar-to-slack",
		ServiceScopes: []storage.CapabilityServiceScope{
			{ServiceID: f.google, Scopes: []string{"calendar.readonly"}},
			{ServiceID: f.slack, Scopes: []string{"chat:write"}},
		}}
	f.defs = NewDefinitions([]storage.Capability{f.view, f.edit, f.post})
	return f
}

func set(entries ...storage.CapabilityEntry) *storage.PermissionSet {
	return &storage.PermissionSet{ID: id.NewPermissionSetID(), Capabilities: entries}
}

func entry(capability storage.Capability, requirement storage.RequirementType) storage.CapabilityEntry {
	return storage.CapabilityEntry{CapabilityID: capability.ID, RequirementType: requirement}
}

func effective(capability storage.Capability, requirement storage.RequirementType) EffectiveCapability {
	return EffectiveCapability{CapabilityID: capability.ID, RequirementType: requirement}
}

func TestAgentGrantSelection(t *testing.T) {
	f := newFixture()
	allOptional := set(entry(f.view, optional), entry(f.edit, optional), entry(f.post, optional))
	withMandatory := set(entry(f.view, mandatory), entry(f.edit, optional), entry(f.post, optional))
	unknownSet, unknownCapability := id.NewPermissionSetID(), id.NewCapabilityID()
	sets := map[id.PermissionSetID]*storage.PermissionSet{allOptional.ID: allOptional, withMandatory.ID: withMandatory}
	grant := func(ps *storage.PermissionSet, capabilities ...id.CapabilityID) storage.GrantedPermissionSetEntry {
		return storage.GrantedPermissionSetEntry{PermissionSetID: ps.ID, GrantedCapabilityIDs: capabilities}
	}
	declare := func(ps *storage.PermissionSet, requirement storage.RequirementType, capabilities ...storage.CapabilityEntry) storage.AgentPermissionSetEntry {
		return storage.AgentPermissionSetEntry{PermissionSetID: ps.ID, RequirementType: requirement, Capabilities: capabilities}
	}
	tests := []struct {
		name              string
		declared          []storage.AgentPermissionSetEntry
		requirements      []storage.ServiceRequirement
		requested         []storage.GrantedPermissionSetEntry
		want              []storage.GrantedPermissionSetEntry
		errSet            id.PermissionSetID
		errCapability     id.CapabilityID
		missingDefinition bool
	}{
		{
			name: "no declarations and no request selects nothing",
		},
		{
			name:      "omitted agent capability list inherits eligibility but not optional selection",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID)},
		},
		{
			name:      "absent service requirements do not exclude multi-service capabilities",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID)},
		},
		{
			name:         "all services of a requested capability may be explicitly required",
			declared:     []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requirements: []storage.ServiceRequirement{{ServiceID: f.google}, {ServiceID: f.slack}},
			requested:    []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID)},
			want:         []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID)},
		},
		{
			name:         "one undeclared service excludes the entire requested capability",
			declared:     []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requirements: []storage.ServiceRequirement{{ServiceID: f.google}},
			requested:    []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID)},
			errSet:       allOptional.ID, errCapability: f.post.ID,
		},
		{
			name:         "mandatory set with no service-eligible capabilities is rejected",
			declared:     []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory)},
			requirements: []storage.ServiceRequirement{{ServiceID: f.slack}},
			errSet:       withMandatory.ID,
		},
		{
			name:         "service exclusion is applied before mandatory filling",
			declared:     []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory, entry(f.view, optional), entry(f.post, mandatory))},
			requirements: []storage.ServiceRequirement{{ServiceID: f.google}},
			want:         []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
		{
			name:      "agent subset excludes a set capability",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional, entry(f.view, optional))},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID)},
			errSet:    allOptional.ID, errCapability: f.edit.ID,
		},
		{
			name:      "agent tightening makes an optional capability mandatory",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional, entry(f.view, optional), entry(f.edit, mandatory))},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.view.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(allOptional, f.view.ID, f.edit.ID)},
		},
		{
			name:      "agent cannot relax a mandatory set capability",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, optional, entry(f.view, optional), entry(f.edit, optional))},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.edit.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID, f.edit.ID)},
		},
		{
			name:     "omitted mandatory set and its mandatory capability are filled",
			declared: []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory)},
			want:     []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
		{
			name:      "explicit empty mandatory set is filled",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory)},
			want:      []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
		{
			name:      "explicit optional set can be filled with its mandatory capability",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory)},
			want:      []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
		{
			name:      "already selected mandatory set and capability are not added twice",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory, entry(f.view, mandatory), entry(f.edit, optional))},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
		{
			name:      "duplicate requested optional sets are rejected",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.view.ID), grant(allOptional, f.edit.ID)},
			errSet:    allOptional.ID,
		},
		{
			name:      "repeated mandatory set inputs are rejected rather than merged",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID), grant(withMandatory, f.view.ID)},
			errSet:    withMandatory.ID,
		},
		{
			name:      "duplicate optional capability inputs are rejected",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID, f.edit.ID)},
			errSet:    allOptional.ID, errCapability: f.edit.ID,
		},
		{
			name:      "repeated mandatory capability inputs are rejected before filling",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, mandatory)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID, f.view.ID)},
			errSet:    withMandatory.ID, errCapability: f.view.ID,
		},
		{
			name:      "unknown set is rejected when agent declarations are omitted",
			requested: []storage.GrantedPermissionSetEntry{{PermissionSetID: unknownSet, GrantedCapabilityIDs: []id.CapabilityID{f.view.ID}}},
			errSet:    unknownSet,
		},
		{
			name:      "known but undeclared set is rejected",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
			errSet:    withMandatory.ID,
		},
		{
			name:      "unknown capability is rejected",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, unknownCapability)},
			errSet:    allOptional.ID, errCapability: unknownCapability,
		},
		{
			name:      "capability no longer in the set is ineligible even if agent lists it",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional, storage.CapabilityEntry{CapabilityID: unknownCapability, RequirementType: mandatory})},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, unknownCapability)},
			errSet:    allOptional.ID, errCapability: unknownCapability,
		},
		{
			name:      "missing selected capability definition fails closed",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.view.ID)},
			errSet:    allOptional.ID, errCapability: f.view.ID, missingDefinition: true,
		},
		{
			name:      "selected optional set must not remain empty",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional)},
			errSet:    allOptional.ID,
		},
		{
			name:     "mandatory set with only optional capabilities must not remain empty",
			declared: []storage.AgentPermissionSetEntry{declare(allOptional, mandatory)},
			errSet:   allOptional.ID,
		},
		{
			name:      "mandatory set with an explicit optional selection is nonempty",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, mandatory)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(allOptional, f.edit.ID)},
		},
		{
			name:      "sets follow declaration order and capabilities follow set order not request order",
			declared:  []storage.AgentPermissionSetEntry{declare(withMandatory, optional), declare(allOptional, optional)},
			requested: []storage.GrantedPermissionSetEntry{grant(allOptional, f.post.ID, f.edit.ID, f.view.ID), grant(withMandatory, f.post.ID, f.edit.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID, f.edit.ID, f.post.ID), grant(allOptional, f.view.ID, f.edit.ID, f.post.ID)},
		},
		{
			name:      "reversed declarations and agent capability order still use current declaration and set order",
			declared:  []storage.AgentPermissionSetEntry{declare(allOptional, optional, entry(f.post, optional), entry(f.edit, optional), entry(f.view, optional)), declare(withMandatory, mandatory)},
			requested: []storage.GrantedPermissionSetEntry{grant(withMandatory, f.edit.ID), grant(allOptional, f.post.ID, f.edit.ID, f.view.ID)},
			want:      []storage.GrantedPermissionSetEntry{grant(allOptional, f.view.ID, f.edit.ID, f.post.ID), grant(withMandatory, f.view.ID, f.edit.ID)},
		},
		{
			name:     "unselected optional set is not granted even when it contains mandatory capabilities",
			declared: []storage.AgentPermissionSetEntry{declare(withMandatory, optional)},
		},
		{
			name:     "mandatory filling does not select optional sets or optional capabilities",
			declared: []storage.AgentPermissionSetEntry{declare(allOptional, optional), declare(withMandatory, mandatory)},
			want:     []storage.GrantedPermissionSetEntry{grant(withMandatory, f.view.ID)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defs := NewDefinitions([]storage.Capability{f.view, f.edit, f.post})
			if tt.missingDefinition {
				delete(defs, f.view.ID)
			}
			agent := &storage.Agent{PermissionSets: tt.declared, ServiceRequirements: tt.requirements}
			got, err := AgentGrantSelection(agent, sets, defs, tt.requested)
			if tt.errSet != (id.PermissionSetID{}) {
				var selectionErr *SelectionError
				require.ErrorAs(t, err, &selectionErr)
				assert.Equal(t, tt.errSet, selectionErr.PermissionSetID)
				assert.Equal(t, tt.errCapability, selectionErr.CapabilityID)
				require.ErrorContains(t, err, tt.errSet.String())
				if tt.errCapability != (id.CapabilityID{}) {
					require.ErrorContains(t, err, tt.errCapability.String())
				}
				assert.Empty(t, got, "invalid requests must not return a partial selection")
				return
			}
			require.NoError(t, err)
			if len(tt.want) == 0 {
				assert.Empty(t, got)
				return
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAgentGrantSavedMembershipSurvivesDefinitionChanges(t *testing.T) {
	for _, change := range []string{"catalogue expansion", "scope widening", "declaration drop", "new mandatory capability", "broaden declaration"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture()
			ps := set(entry(f.view, optional), entry(f.edit, optional))
			agent := &storage.Agent{ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: ps.ID, RequirementType: optional}}}
			if change == "broaden declaration" {
				agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{entry(f.view, optional)}
			}
			saved := &storage.UserGrant{ID: id.NewGrantID(), Version: 4, PrincipalKind: id.PrincipalKindAgent,
				Principal: id.NewPrincipal(agent.ID.String()), AgentID: agent.ID,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: ps.ID, GrantedCapabilityIDs: []id.CapabilityID{f.view.ID}}}}
			before := saved.Copy()
			switch change {
			case "catalogue expansion":
				ps.Capabilities = append(ps.Capabilities, entry(f.post, optional))
			case "scope widening":
				definition := f.defs[f.view.ID]
				definition.ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: f.google, Scopes: []string{"calendar.readonly", "drive"}}}
				f.defs[f.view.ID] = definition
			case "declaration drop":
				agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{entry(f.edit, optional)}
			case "new mandatory capability":
				ps.Capabilities = append(ps.Capabilities, entry(f.post, mandatory))
			case "broaden declaration":
				agent.PermissionSets[0].Capabilities = nil
			}
			effective := EffectiveForAgent(agent, ps, agent.PermissionSets[0], f.defs)
			assert.NotEmpty(t, effective, "otherwise-valid current declarations are independent of stored grant membership")
			selected, err := AgentGrantSelection(agent, map[id.PermissionSetID]*storage.PermissionSet{ps.ID: ps}, f.defs, saved.GrantedPermissionSets)
			switch change {
			case "declaration drop":
				var invalid *SelectionError
				require.ErrorAs(t, err, &invalid, "only the later grant rewrite rejects stale membership")
				assert.Equal(t, f.view.ID, invalid.CapabilityID)
			case "new mandatory capability":
				require.NoError(t, err)
				assert.Equal(t, []id.CapabilityID{f.view.ID, f.post.ID}, selected[0].GrantedCapabilityIDs)
			default:
				require.NoError(t, err)
				assert.Equal(t, before.GrantedPermissionSets, selected, "an omitted agent list is not a live all-capabilities grant")
			}
			if change == "scope widening" {
				view := ServiceView([]EffectiveCapability{effective[0]}, f.defs)
				require.Len(t, view, 1)
				assert.ElementsMatch(t, []string{"calendar.readonly", "drive"}, view[0].Scopes)
			}
			assert.Equal(t, before, saved, "definition changes and rewrite selection never mutate saved IDs or revisions")
		})
	}
}

func TestAgentGrantCatalogueEditsDoNotGateOnSavedGrantReferences(t *testing.T) {
	for _, change := range []string{"catalogue expansion", "scope widening"} {
		t.Run(change, func(t *testing.T) {
			f := newServiceFixture()
			original := f.created(t)
			capabilityID := original.Capabilities[0].ID
			f.grants.references[capabilityID] = 1
			f.groups.setReferences[capabilityID] = 1
			candidate := original.Copy()
			if change == "catalogue expansion" {
				candidate.Capabilities = append(candidate.Capabilities, capabilityOn("calendar-edit", on(f.calendar, "calendar.events")))
			} else {
				candidate.Capabilities[0].ServiceScopes[0].Scopes = []string{"calendar.readonly", "calendar.events"}
			}
			require.NoError(t, f.svc.Update(t.Context(), candidate), "grant references protect deletion, not otherwise-valid catalogue or scope edits")
			stored, err := f.groups.Get(t.Context(), original.ID)
			require.NoError(t, err)
			assert.Equal(t, capabilityID, stored.Capabilities[0].ID)
			assert.Equal(t, 1, f.grants.references[capabilityID])
			assert.Equal(t, 1, f.groups.updates)
			if change == "catalogue expansion" {
				require.Len(t, stored.Capabilities, 3)
				assert.NotEqual(t, capabilityID, stored.Capabilities[2].ID)
			} else {
				assert.Equal(t, []string{"calendar.readonly", "calendar.events"}, stored.Capabilities[0].ServiceScopes[0].Scopes)
			}
		})
	}
}

func TestUndeclaredSets(t *testing.T) {
	first, second, unknown := id.NewPermissionSetID(), id.NewPermissionSetID(), id.NewPermissionSetID()
	declared := []storage.AgentPermissionSetEntry{
		{PermissionSetID: first, RequirementType: mandatory},
		{PermissionSetID: second, RequirementType: optional},
	}
	tests := []struct {
		name     string
		declared []storage.AgentPermissionSetEntry
		selected []id.PermissionSetID
		want     []id.PermissionSetID
	}{
		{"empty inputs", nil, nil, nil},
		{"no selection", declared, nil, nil},
		{"declared mandatory and optional", declared, []id.PermissionSetID{second, first}, nil},
		{"no declarations", nil, []id.PermissionSetID{unknown}, []id.PermissionSetID{unknown}},
		{"undeclared in selection order", declared, []id.PermissionSetID{unknown, first, unknown}, []id.PermissionSetID{unknown, unknown}},
		{"duplicate declared selection remains valid", declared, []id.PermissionSetID{first, first}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, UndeclaredSets(tt.declared, tt.selected))
		})
	}
}

func TestMissingMandatorySets(t *testing.T) {
	first, second, optionalID, unknown := id.NewPermissionSetID(), id.NewPermissionSetID(), id.NewPermissionSetID(), id.NewPermissionSetID()
	declared := []storage.AgentPermissionSetEntry{
		{PermissionSetID: first, RequirementType: mandatory},
		{PermissionSetID: optionalID, RequirementType: optional},
		{PermissionSetID: second, RequirementType: mandatory},
	}
	tests := []struct {
		name     string
		declared []storage.AgentPermissionSetEntry
		selected []id.PermissionSetID
		want     []id.PermissionSetID
	}{
		{"empty inputs", nil, nil, nil},
		{"missing in declaration order", declared, nil, []id.PermissionSetID{first, second}},
		{"one missing", declared, []id.PermissionSetID{second}, []id.PermissionSetID{first}},
		{"optional omission allowed", declared, []id.PermissionSetID{second, first}, nil},
		{"unknown selection cannot fill mandatory sets", declared, []id.PermissionSetID{unknown}, []id.PermissionSetID{first, second}},
		{"duplicate selection does not change presence", declared, []id.PermissionSetID{first, first}, []id.PermissionSetID{second}},
		{"optional only needs no selection", declared[1:2], nil, nil},
		{"repeated mandatory declaration preserves order", append(declared, declared[0]), nil, []id.PermissionSetID{first, second, first}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, MissingMandatorySets(tt.declared, tt.selected))
		})
	}
}

func TestEffective(t *testing.T) {
	f := newFixture()
	ps := set(entry(f.view, mandatory), entry(f.edit, optional), entry(f.post, optional))

	tests := []struct {
		name  string
		agent []storage.CapabilityEntry
		want  []EffectiveCapability
	}{
		{"nil agent list uses the set in set order", nil,
			[]EffectiveCapability{effective(f.view, mandatory), effective(f.edit, optional), effective(f.post, optional)}},
		{"subset in set order", []storage.CapabilityEntry{entry(f.post, optional), entry(f.view, mandatory)},
			[]EffectiveCapability{effective(f.view, mandatory), effective(f.post, optional)}},
		{"restated mandatory", []storage.CapabilityEntry{entry(f.view, mandatory)},
			[]EffectiveCapability{effective(f.view, mandatory)}},
		{"tightened optional", []storage.CapabilityEntry{entry(f.edit, mandatory)},
			[]EffectiveCapability{effective(f.edit, mandatory)}},
		{"optional agent entry cannot relax a mandatory set entry", []storage.CapabilityEntry{entry(f.view, optional)},
			[]EffectiveCapability{effective(f.view, mandatory)}},
		{"capability no longer in the set is dropped", []storage.CapabilityEntry{entry(storage.Capability{ID: id.NewCapabilityID()}, mandatory)},
			[]EffectiveCapability{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Effective(ps, storage.AgentPermissionSetEntry{PermissionSetID: ps.ID, Capabilities: tt.agent})
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestForIncludedServices(t *testing.T) {
	f := newFixture()
	tests := []struct {
		name      string
		effective []EffectiveCapability
		included  []id.ServiceID
		want      []id.CapabilityID
		wantErr   error
	}{
		{"all services included grants every capability",
			[]EffectiveCapability{effective(f.view, mandatory), effective(f.edit, optional)},
			[]id.ServiceID{f.google}, []id.CapabilityID{f.view.ID, f.edit.ID}, nil},
		{"mandatory capability on an excluded service",
			[]EffectiveCapability{effective(f.view, mandatory)},
			[]id.ServiceID{}, nil, ErrMandatoryCapabilityExcluded},
		{"included service yielding no capability",
			[]EffectiveCapability{effective(f.post, optional)},
			[]id.ServiceID{f.slack}, nil, ErrIncludedServiceWithoutCapability},
		{"included service outside the set",
			[]EffectiveCapability{effective(f.view, optional)},
			[]id.ServiceID{f.google, f.github}, nil, ErrIncludedServiceWithoutCapability},
		{"two-service capability needs both",
			[]EffectiveCapability{effective(f.post, optional)},
			[]id.ServiceID{f.slack, f.google}, []id.CapabilityID{f.post.ID}, nil},
		{"optional capability on an excluded service is left out",
			[]EffectiveCapability{effective(f.view, optional), effective(f.post, optional)},
			[]id.ServiceID{f.google}, []id.CapabilityID{f.view.ID}, nil},
		{"missing definition fails closed",
			[]EffectiveCapability{{CapabilityID: id.NewCapabilityID(), RequirementType: optional}},
			[]id.ServiceID{f.google}, nil, ErrDefinitionMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ForIncludedServices(tt.effective, f.defs, tt.included)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestServiceView(t *testing.T) {
	f := newFixture()
	t.Run("service is mandatory when a mandatory capability needs it and scopes are unioned", func(t *testing.T) {
		view := ServiceView([]EffectiveCapability{effective(f.view, optional), effective(f.edit, mandatory), effective(f.post, optional)}, f.defs)
		assert.Equal(t, []ServiceRequirement{
			{ServiceID: f.google, Scopes: []string{"calendar.readonly", "calendar.events"}, RequirementType: mandatory},
			{ServiceID: f.slack, Scopes: []string{"chat:write"}, RequirementType: optional},
		}, view)
	})
	t.Run("agent entry that makes a capability mandatory makes its service mandatory", func(t *testing.T) {
		ps := set(entry(f.post, optional))
		agentEntry := storage.AgentPermissionSetEntry{PermissionSetID: ps.ID, Capabilities: []storage.CapabilityEntry{entry(f.post, mandatory)}}
		view := ServiceView(Effective(ps, agentEntry), f.defs)
		require.Len(t, view, 2)
		assert.Equal(t, mandatory, view[0].RequirementType)
		assert.Equal(t, mandatory, view[1].RequirementType)
	})
}

func TestSetServiceView(t *testing.T) {
	f := newFixture()
	ps := set(entry(f.post, optional), entry(f.edit, mandatory))
	assert.Equal(t, []ServiceRequirement{
		{ServiceID: f.google, Scopes: []string{"calendar.readonly", "calendar.events"}, RequirementType: mandatory},
		{ServiceID: f.slack, Scopes: []string{"chat:write"}, RequirementType: optional},
	}, SetServiceView(ps, f.defs), "every set entry counts, with the set's own requirement types")
	assert.Empty(t, SetServiceView(set(entry(f.view, mandatory)), Definitions{}), "a capability without a definition contributes nothing")
}

func TestIncludedServices(t *testing.T) {
	f := newFixture()
	assert.Equal(t, []id.ServiceID{f.google, f.slack}, IncludedServices([]id.CapabilityID{f.view.ID, f.post.ID, f.edit.ID}, f.defs))
	assert.Equal(t, []id.ServiceID{}, IncludedServices([]id.CapabilityID{id.NewCapabilityID()}, f.defs))
}

func TestUncoveredRequirements(t *testing.T) {
	f := newFixture()
	ps := set(entry(f.view, mandatory), entry(f.post, optional))
	sets := map[id.PermissionSetID]*storage.PermissionSet{ps.ID: ps}
	requirements := []storage.ServiceRequirement{{ServiceID: f.google}, {ServiceID: f.slack}}

	tests := []struct {
		name  string
		agent []storage.CapabilityEntry
		want  []id.ServiceID
	}{
		{"every set capability covers both services", nil, nil},
		{"subset without the Slack capability leaves Slack uncovered", []storage.CapabilityEntry{entry(f.view, mandatory)}, []id.ServiceID{f.slack}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &storage.Agent{ServiceRequirements: requirements, PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: ps.ID, Capabilities: tt.agent}}}
			assert.Equal(t, tt.want, UncoveredRequirements(agent, sets, f.defs))
		})
	}
	t.Run("agent without requirements has nothing uncovered", func(t *testing.T) {
		assert.Nil(t, UncoveredRequirements(&storage.Agent{}, sets, f.defs))
	})
	t.Run("a capability that needs a service outside the requirements covers nothing", func(t *testing.T) {
		slackOnly := set(entry(f.post, mandatory))
		agent := &storage.Agent{
			ServiceRequirements: []storage.ServiceRequirement{{ServiceID: f.google}},
			PermissionSets:      []storage.AgentPermissionSetEntry{{PermissionSetID: slackOnly.ID}},
		}
		assert.Equal(t, []id.ServiceID{f.google}, UncoveredRequirements(agent, map[id.PermissionSetID]*storage.PermissionSet{slackOnly.ID: slackOnly}, f.defs))
	})
}

func TestUngrantableMandatorySets(t *testing.T) {
	f := newFixture()
	crossService := set(entry(f.post, mandatory))
	mixed := set(entry(f.view, optional), entry(f.post, mandatory))
	sets := map[id.PermissionSetID]*storage.PermissionSet{crossService.ID: crossService, mixed.ID: mixed}
	googleOnly := []storage.ServiceRequirement{{ServiceID: f.google}}

	tests := []struct {
		name         string
		requirements []storage.ServiceRequirement
		entries      []storage.AgentPermissionSetEntry
		want         []id.PermissionSetID
	}{
		{"mandatory set whose only capability needs an undeclared service", googleOnly,
			[]storage.AgentPermissionSetEntry{{PermissionSetID: crossService.ID, RequirementType: mandatory}}, []id.PermissionSetID{crossService.ID}},
		{"optional set is not checked", googleOnly,
			[]storage.AgentPermissionSetEntry{{PermissionSetID: crossService.ID, RequirementType: optional}}, nil},
		{"agent requiring both services can be granted the capability", []storage.ServiceRequirement{{ServiceID: f.google}, {ServiceID: f.slack}},
			[]storage.AgentPermissionSetEntry{{PermissionSetID: crossService.ID, RequirementType: mandatory}}, nil},
		{"mandatory set with a capability within the requirements", googleOnly,
			[]storage.AgentPermissionSetEntry{{PermissionSetID: mixed.ID, RequirementType: mandatory}}, nil},
		{"agent without requirements can be granted every capability", nil,
			[]storage.AgentPermissionSetEntry{{PermissionSetID: crossService.ID, RequirementType: mandatory}}, nil},
		{"unresolved set is left to the existence check", googleOnly,
			[]storage.AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: mandatory}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &storage.Agent{ServiceRequirements: tt.requirements, PermissionSets: tt.entries}
			assert.Equal(t, tt.want, UngrantableMandatorySets(agent, sets, f.defs))
		})
	}
}

func TestReferencedIDs(t *testing.T) {
	f := newFixture()
	ps := set(entry(f.view, mandatory), entry(f.edit, optional))
	got := ReferencedIDs([]*storage.PermissionSet{ps, nil}, []storage.GrantedPermissionSetEntry{{GrantedCapabilityIDs: []id.CapabilityID{f.edit.ID, f.post.ID}}})
	assert.Equal(t, []id.CapabilityID{f.view.ID, f.edit.ID, f.post.ID}, got)
}

func TestAgentGrantStale(t *testing.T) {
	type state struct {
		agent   *storage.Agent
		sets    map[id.PermissionSetID]*storage.PermissionSet
		defs    Definitions
		entries []storage.GrantedPermissionSetEntry
	}
	setup := func() (fixture, *storage.PermissionSet, *storage.PermissionSet, state) {
		f := newFixture()
		reader := set(entry(f.view, optional), entry(f.edit, optional))
		poster := set(entry(f.post, optional))
		agent := &storage.Agent{ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: reader.ID, RequirementType: mandatory},
			{PermissionSetID: poster.ID, RequirementType: optional},
		}}
		return f, reader, poster, state{
			agent: agent,
			sets:  map[id.PermissionSetID]*storage.PermissionSet{reader.ID: reader, poster.ID: poster},
			defs:  f.defs,
			entries: []storage.GrantedPermissionSetEntry{
				{PermissionSetID: reader.ID, GrantedCapabilityIDs: []id.CapabilityID{f.view.ID}},
			},
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func(f fixture, reader, poster *storage.PermissionSet, s *state)
		want   bool
	}{
		{"matching grant", func(fixture, *storage.PermissionSet, *storage.PermissionSet, *state) {}, false},
		{"matching grant with an optional set", func(f fixture, _ *storage.PermissionSet, poster *storage.PermissionSet, s *state) {
			s.entries = append(s.entries, storage.GrantedPermissionSetEntry{PermissionSetID: poster.ID, GrantedCapabilityIDs: []id.CapabilityID{f.post.ID}})
		}, false},
		{"omitted agent capability list grants from every set entry", func(f fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.agent.PermissionSets[0].Capabilities = nil
			s.entries[0].GrantedCapabilityIDs = []id.CapabilityID{f.view.ID, f.edit.ID}
		}, false},
		{"set no longer declared", func(_ fixture, _ *storage.PermissionSet, poster *storage.PermissionSet, s *state) {
			s.entries = append(s.entries, storage.GrantedPermissionSetEntry{PermissionSetID: poster.ID})
			s.agent.PermissionSets = s.agent.PermissionSets[:1]
		}, true},
		{"capability outside the agent's effective capabilities", func(f fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{entry(f.edit, optional)}
		}, true},
		{"capability no longer in its set", func(f fixture, reader *storage.PermissionSet, _ *storage.PermissionSet, _ *state) {
			reader.Capabilities = []storage.CapabilityEntry{entry(f.edit, optional)}
		}, true},
		{"declared mandatory set missing from the grant", func(f fixture, _ *storage.PermissionSet, poster *storage.PermissionSet, s *state) {
			s.entries = []storage.GrantedPermissionSetEntry{{PermissionSetID: poster.ID, GrantedCapabilityIDs: []id.CapabilityID{f.post.ID}}}
		}, true},
		{"set made mandatory after the grant", func(_ fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.agent.PermissionSets[1].RequirementType = mandatory
		}, true},
		{"mandatory capability of a granted set missing", func(f fixture, reader *storage.PermissionSet, _ *storage.PermissionSet, _ *state) {
			reader.Capabilities[1] = entry(f.edit, mandatory)
		}, true},
		{"capability made mandatory by the agent entry", func(f fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{entry(f.view, optional), entry(f.edit, mandatory)}
		}, true},
		{"granted set definition missing", func(_ fixture, reader *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			delete(s.sets, reader.ID)
		}, true},
		{"granted capability definition missing", func(f fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.defs = NewDefinitions([]storage.Capability{f.edit, f.post})
		}, true},
		{"empty grant entries with a mandatory set", func(_ fixture, _ *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.entries = nil
		}, true},
		{"declaration and set order changed after the grant", func(f fixture, reader *storage.PermissionSet, poster *storage.PermissionSet, s *state) {
			s.entries = []storage.GrantedPermissionSetEntry{
				{PermissionSetID: poster.ID, GrantedCapabilityIDs: []id.CapabilityID{f.post.ID}},
				{PermissionSetID: reader.ID, GrantedCapabilityIDs: []id.CapabilityID{f.edit.ID, f.view.ID}},
			}
			s.agent.PermissionSets[0], s.agent.PermissionSets[1] = s.agent.PermissionSets[1], s.agent.PermissionSets[0]
		}, false},
		{"duplicate set entry", func(f fixture, reader *storage.PermissionSet, _ *storage.PermissionSet, s *state) {
			s.entries = append(s.entries, storage.GrantedPermissionSetEntry{PermissionSetID: reader.ID, GrantedCapabilityIDs: []id.CapabilityID{f.view.ID}})
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, reader, poster, s := setup()
			tc.mutate(f, reader, poster, &s)
			assert.Equal(t, tc.want, AgentGrantStale(s.agent, s.sets, s.defs, s.entries))
		})
	}
}
