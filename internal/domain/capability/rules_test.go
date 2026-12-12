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
