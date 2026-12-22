package capability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const serviceClientSecret = "SERVICE_CLIENT_SECRET_VALUE"

// fakeGroups is an in-memory CapabilityGroupRepository that assigns IDs like the adapters.
type fakeGroups struct {
	groups              map[id.CapabilityGroupID]*storage.CapabilityGroup
	creates, updates    int
	deletes             int
	gets                int
	capabilityLookups   int
	setReferences       map[id.CapabilityID]int
	deleteReportsAbsent bool
	duringLookup        func()
}

func newFakeGroups() *fakeGroups {
	return &fakeGroups{groups: map[id.CapabilityGroupID]*storage.CapabilityGroup{}, setReferences: map[id.CapabilityID]int{}}
}

func (f *fakeGroups) assign(group *storage.CapabilityGroup) {
	for i := range group.Capabilities {
		if group.Capabilities[i].ID.IsZero() {
			group.Capabilities[i].ID = id.NewCapabilityID()
		}
		group.Capabilities[i].GroupID = group.ID
	}
	group.UpdatedAt = time.Now().UTC()
}

func (f *fakeGroups) Create(_ context.Context, group *storage.CapabilityGroup) error {
	f.creates++
	if group.ID.IsZero() {
		group.ID = id.NewCapabilityGroupID()
	}
	f.assign(group)
	group.CreatedAt = group.UpdatedAt
	f.groups[group.ID] = group.Copy()
	return nil
}

func (f *fakeGroups) Get(_ context.Context, groupID id.CapabilityGroupID) (*storage.CapabilityGroup, error) {
	f.gets++
	group, ok := f.groups[groupID]
	if !ok {
		return nil, storage.NewStorageError("GetCapabilityGroup", storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	return group.Copy(), nil
}

func (f *fakeGroups) Update(_ context.Context, group *storage.CapabilityGroup) error {
	f.updates++
	f.assign(group)
	group.CreatedAt = f.groups[group.ID].CreatedAt
	f.groups[group.ID] = group.Copy()
	return nil
}

func (f *fakeGroups) Delete(_ context.Context, groupID id.CapabilityGroupID) (bool, error) {
	f.deletes++
	if f.deleteReportsAbsent {
		return false, nil
	}
	_, ok := f.groups[groupID]
	delete(f.groups, groupID)
	return ok, nil
}

func (f *fakeGroups) List(context.Context) ([]*storage.CapabilityGroup, error) {
	result := make([]*storage.CapabilityGroup, 0, len(f.groups))
	for _, group := range f.groups {
		result = append(result, group.Copy())
	}
	return result, nil
}

// GetByIDs and CountPermissionSetsReferencingCapability implement ports.CapabilityRepository
// over the stored groups.
func (f *fakeGroups) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	f.capabilityLookups++
	result := []storage.Capability{}
	for _, capabilityID := range ids {
		for _, group := range f.groups {
			for _, capability := range group.Capabilities {
				if capability.ID == capabilityID {
					result = append(result, capability.Copy())
				}
			}
		}
	}
	if f.duringLookup != nil {
		f.duringLookup()
	}
	return result, nil
}

func (f *fakeGroups) CountPermissionSetsReferencingCapability(_ context.Context, capabilityID id.CapabilityID) (int, error) {
	return f.setReferences[capabilityID], nil
}

type fakeGrants struct {
	ports.UserGrantRepository
	references map[id.CapabilityID]int
}

func (f *fakeGrants) CountActiveGrantsReferencingCapability(_ context.Context, capabilityID id.CapabilityID) (int, error) {
	return f.references[capabilityID], nil
}

type fakeServices struct {
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	err      error
}

func (f *fakeServices) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if f.err != nil {
		return nil, f.err
	}
	service, ok := f.services[serviceID]
	if !ok {
		return nil, storage.NewStorageError("GetService", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
	}
	return service, nil
}

type serviceFixture struct {
	groups         *fakeGroups
	grants         *fakeGrants
	services       *fakeServices
	logs           *bytes.Buffer
	svc            *Service
	calendar, chat id.ServiceID
	unscoped       id.ServiceID
}

func newServiceFixture() *serviceFixture {
	f := &serviceFixture{
		groups:   newFakeGroups(),
		grants:   &fakeGrants{references: map[id.CapabilityID]int{}},
		logs:     &bytes.Buffer{},
		calendar: id.NewServiceID(), chat: id.NewServiceID(), unscoped: id.NewServiceID(),
	}
	scoped := func(serviceID id.ServiceID, scopes ...string) *model.ThirdpartyOAuth2ProviderEntity {
		entity := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, Secret: model.NewPlaintextSecret(serviceClientSecret)}
		for _, scope := range scopes {
			entity.Scopes = append(entity.Scopes, model.OAuthScope{ScopeValue: scope})
		}
		return entity
	}
	f.services = &fakeServices{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{
		f.calendar: scoped(f.calendar, "calendar.readonly", "calendar.events"),
		f.chat:     scoped(f.chat, "chat:write"),
		f.unscoped: scoped(f.unscoped),
	}}
	f.svc = NewService(f.groups, f.groups, f.grants, f.services, slog.New(slog.NewJSONHandler(f.logs, nil)))
	return f
}

func capabilityOn(canonicalID string, scopes ...storage.CapabilityServiceScope) storage.Capability {
	return storage.Capability{CanonicalID: canonicalID, Name: canonicalID, Description: "PRIVATE_CAPABILITY_DESCRIPTION", ReadOnly: true, ServiceScopes: scopes}
}

func on(serviceID id.ServiceID, scopes ...string) storage.CapabilityServiceScope {
	return storage.CapabilityServiceScope{ServiceID: serviceID, Scopes: scopes}
}

func (f *serviceFixture) newGroup(capabilities ...storage.Capability) *storage.CapabilityGroup {
	return &storage.CapabilityGroup{CanonicalID: ptr.To("calendar"), Name: "PRIVATE_GROUP_NAME", Description: "PRIVATE_GROUP_DESCRIPTION", Capabilities: capabilities}
}

// created stores a two-capability group and clears the logs.
func (f *serviceFixture) created(t *testing.T) *storage.CapabilityGroup {
	t.Helper()
	group := f.newGroup(
		capabilityOn("calendar-view", on(f.calendar, "calendar.readonly")),
		capabilityOn("calendar-to-chat", on(f.calendar, "calendar.readonly"), on(f.chat, "chat:write")),
	)
	require.NoError(t, f.svc.Create(context.Background(), group))
	f.logs.Reset()
	return group.Copy()
}

func (f *serviceFixture) records(t *testing.T) []map[string]any {
	t.Helper()
	assert.NotContains(t, f.logs.String(), serviceClientSecret)
	assert.NotContains(t, f.logs.String(), "PRIVATE_")
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(f.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func requireKind(t *testing.T, err error, kind storage.ErrorKind, message string) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
	assert.Contains(t, err.Error(), message)
}

func auditCapabilities(t *testing.T, value any) []capabilityAudit {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var result []capabilityAudit
	require.NoError(t, json.Unmarshal(encoded, &result))
	return result
}

func expectedAudit(capabilities []storage.Capability) []capabilityAudit {
	result := make([]capabilityAudit, len(capabilities))
	for i, capability := range capabilities {
		result[i] = capabilityAudit{ID: capability.ID, CanonicalID: capability.CanonicalID, ReadOnly: capability.ReadOnly, ServiceScopes: capability.ServiceScopes}
	}
	return result
}

func TestServiceCreateGetListAndAudit(t *testing.T) {
	f := newServiceFixture()
	group := f.newGroup(
		capabilityOn("calendar-view", on(f.calendar, "calendar.readonly")),
		capabilityOn("unscoped-use", on(f.unscoped)),
	)
	require.NoError(t, f.svc.Create(context.Background(), group))
	require.False(t, group.ID.IsZero())
	for _, capability := range group.Capabilities {
		assert.False(t, capability.ID.IsZero())
	}

	got, err := f.svc.Get(context.Background(), group.ID)
	require.NoError(t, err)
	assert.Equal(t, group.Capabilities, got.Capabilities)
	listed, err := f.svc.List(context.Background())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, group.ID, listed[0].ID)

	records := f.records(t)
	require.Len(t, records, 1)
	record := records[0]
	assert.Equal(t, "capability group created", record["msg"])
	assert.Equal(t, "capability.capability_group.created", record["event"])
	assert.Equal(t, "anonymous", record["operator_principal"], "a call without an operator is attributed to the anonymous actor")
	assert.Equal(t, group.ID.String(), record["capability_group_id"])
	assert.Equal(t, "calendar", record["canonical_id"])
	assert.Equal(t, expectedAudit(group.Capabilities), auditCapabilities(t, record["capabilities"]))
	for _, key := range []string{"name", "description", "actor", "trace_id"} {
		assert.NotContains(t, record, key)
	}
}

func TestServiceCreateRejectsInvalidGroups(t *testing.T) {
	missing := id.NewServiceID()
	for _, tc := range []struct {
		name    string
		group   func(f *serviceFixture) *storage.CapabilityGroup
		message string
	}{
		{name: "no capabilities", group: func(f *serviceFixture) *storage.CapabilityGroup { return f.newGroup() }, message: "at least one capability"},
		{name: "preset capability id", group: func(f *serviceFixture) *storage.CapabilityGroup {
			capability := capabilityOn("calendar-view", on(f.calendar, "calendar.readonly"))
			capability.ID = id.NewCapabilityID()
			return f.newGroup(capability)
		}, message: "capability id must not be set on create"},
		{name: "missing canonical id", group: func(f *serviceFixture) *storage.CapabilityGroup {
			return f.newGroup(capabilityOn("", on(f.calendar, "calendar.readonly")))
		}, message: "canonical_id is required"},
		{name: "no service scopes", group: func(f *serviceFixture) *storage.CapabilityGroup {
			return f.newGroup(capabilityOn("calendar-view"))
		}, message: "at least one service scope"},
		{name: "missing service", group: func(f *serviceFixture) *storage.CapabilityGroup {
			return f.newGroup(capabilityOn("calendar-view", on(f.calendar, "calendar.readonly"), on(missing, "x")))
		}, message: "capabilities[0].service_scopes[1]: service does not exist"},
		{name: "scoped service without scopes", group: func(f *serviceFixture) *storage.CapabilityGroup {
			return f.newGroup(capabilityOn("calendar-view", on(f.calendar)))
		}, message: "scopes are required for a scoped service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture()
			err := f.svc.Create(context.Background(), tc.group(f))
			requireKind(t, err, storage.ErrorKindValidation, tc.message)
			assert.Zero(t, f.groups.creates)
			assert.Empty(t, f.records(t))
		})
	}
}

func TestServiceCreateReportsServiceLookupFailure(t *testing.T) {
	f := newServiceFixture()
	cause := errors.New("service store unavailable")
	f.services.err = cause
	err := f.svc.Create(context.Background(), f.newGroup(capabilityOn("calendar-view", on(f.calendar, "calendar.readonly"))))
	require.ErrorIs(t, err, cause)
	var storageErr *storage.StorageError
	assert.NotErrorAs(t, err, &storageErr, "a lookup failure is not a validation error")
	assert.Zero(t, f.groups.creates)
}

func TestServiceUpdateAppliesIDDiffAndAudits(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	previous := group.Copy()
	view, toChat := group.Capabilities[0], group.Capabilities[1]
	view.ServiceScopes = []storage.CapabilityServiceScope{on(f.calendar, "calendar.events", "calendar.readonly")}
	view.ReadOnly = false
	added := capabilityOn("chat-post", on(f.chat, "chat:write"))
	group.Capabilities = []storage.Capability{view, added}

	require.NoError(t, f.svc.Update(principal.WithPrincipal(context.Background(), id.NewPrincipal("operator@example.com")), group))
	assert.Equal(t, 1, f.groups.updates)
	stored, err := f.svc.Get(context.Background(), group.ID)
	require.NoError(t, err)
	require.Len(t, stored.Capabilities, 2)
	assert.Equal(t, view, stored.Capabilities[0], "the kept capability keeps its ID and takes the new scopes")
	assert.False(t, stored.Capabilities[1].ID.IsZero())
	assert.NotEqual(t, toChat.ID, stored.Capabilities[1].ID)
	assert.Equal(t, "chat-post", stored.Capabilities[1].CanonicalID)

	records := f.records(t)
	require.Len(t, records, 1)
	record := records[0]
	assert.Equal(t, "capability group updated", record["msg"])
	assert.Equal(t, "capability.capability_group.updated", record["event"])
	assert.Equal(t, "operator@example.com", record["operator_principal"])
	assert.Equal(t, group.ID.String(), record["capability_group_id"])
	assert.Equal(t, "calendar", record["canonical_id"])
	assert.Equal(t, expectedAudit(stored.Capabilities), auditCapabilities(t, record["capabilities"]))
	assert.Equal(t, expectedAudit(previous.Capabilities), auditCapabilities(t, record["previous_observed_capabilities"]))
	assert.Equal(t, previous.UpdatedAt.UTC().Format(time.RFC3339Nano), record["previous_observed_updated_at"])
}

func TestServiceUpdateRejectsChangedServicesOfExistingCapability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(f *serviceFixture, capability *storage.Capability)
	}{
		{name: "adds a service", change: func(f *serviceFixture, capability *storage.Capability) {
			capability.ServiceScopes = append(capability.ServiceScopes, on(f.unscoped))
		}},
		{name: "removes a service", change: func(f *serviceFixture, capability *storage.Capability) {
			capability.ServiceScopes = capability.ServiceScopes[:1]
		}},
		{name: "replaces a service", change: func(f *serviceFixture, capability *storage.Capability) {
			capability.ServiceScopes[1] = on(f.unscoped)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture()
			group := f.created(t)
			before := f.groups.groups[group.ID].Copy()
			tc.change(f, &group.Capabilities[1])
			err := f.svc.Update(context.Background(), group)
			requireKind(t, err, storage.ErrorKindValidation, "capabilities[1]: service_scopes services of an existing capability cannot be changed")
			assert.Zero(t, f.groups.updates)
			assert.Equal(t, before, f.groups.groups[group.ID])
			assert.Empty(t, f.records(t))
		})
	}
}

func TestServiceUpdateRejectsRenamedCanonicalIDOfExistingCapability(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	before := f.groups.groups[group.ID].Copy()
	group.Capabilities[1].CanonicalID += "-renamed"
	err := f.svc.Update(context.Background(), group)
	requireKind(t, err, storage.ErrorKindValidation, "capabilities[1]: canonical_id of an existing capability cannot be changed")
	assert.Zero(t, f.groups.updates)
	assert.Equal(t, before, f.groups.groups[group.ID])
	assert.Empty(t, f.records(t))
}

func TestServiceUpdateRejectsInvalidChanges(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(f *serviceFixture, group *storage.CapabilityGroup)
		message string
	}{
		{name: "unknown capability id", change: func(_ *serviceFixture, group *storage.CapabilityGroup) {
			group.Capabilities[0].ID = id.NewCapabilityID()
		}, message: "capabilities[0]: id does not belong to this capability group"},
		{name: "capability id of another group", change: func(f *serviceFixture, group *storage.CapabilityGroup) {
			other := f.newGroup(capabilityOn("other", on(f.chat, "chat:write")))
			other.CanonicalID = nil
			require.NoError(t, f.svc.Create(context.Background(), other))
			f.logs.Reset()
			group.Capabilities[0].ID = other.Capabilities[0].ID
			group.Capabilities[0].ServiceScopes = other.Capabilities[0].ServiceScopes
		}, message: "capabilities[0]: id does not belong to this capability group"},
		{name: "missing service on a new capability", change: func(_ *serviceFixture, group *storage.CapabilityGroup) {
			group.Capabilities = append(group.Capabilities, capabilityOn("new", on(id.NewServiceID(), "x")))
		}, message: "capabilities[2].service_scopes[0]: service does not exist"},
		{name: "scoped service loses its scopes", change: func(_ *serviceFixture, group *storage.CapabilityGroup) {
			group.Capabilities[0].ServiceScopes[0].Scopes = nil
		}, message: "scopes are required for a scoped service"},
		{name: "duplicate canonical id", change: func(_ *serviceFixture, group *storage.CapabilityGroup) {
			group.Capabilities[1].CanonicalID = group.Capabilities[0].CanonicalID
		}, message: "duplicate capability canonical_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newServiceFixture()
			group := f.created(t)
			before := f.groups.groups[group.ID].Copy()
			tc.change(f, group)
			err := f.svc.Update(context.Background(), group)
			requireKind(t, err, storage.ErrorKindValidation, tc.message)
			assert.Zero(t, f.groups.updates)
			assert.Equal(t, before, f.groups.groups[group.ID])
			assert.Empty(t, f.records(t))
		})
	}
}

func TestServiceUpdateOfMissingGroupIsNotFound(t *testing.T) {
	f := newServiceFixture()
	group := f.newGroup(capabilityOn("calendar-view", on(f.calendar, "calendar.readonly")))
	group.ID = id.NewCapabilityGroupID()
	err := f.svc.Update(context.Background(), group)
	require.ErrorIs(t, err, ports.ErrNotFound)
	assert.Zero(t, f.groups.updates)
}

func TestServiceRejectsRemovingReferencedCapability(t *testing.T) {
	for _, reference := range []string{"permission set", "active grant"} {
		for _, operation := range []string{"update", "delete"} {
			t.Run(reference+"/"+operation, func(t *testing.T) {
				f := newServiceFixture()
				group := f.created(t)
				before := f.groups.groups[group.ID].Copy()
				removed := group.Capabilities[1].ID
				message := "is included by 2 permission set(s)"
				if reference == "permission set" {
					f.groups.setReferences[removed] = 2
				} else {
					f.grants.references[removed] = 1
					message = "is held by 1 active grant(s)"
				}
				var err error
				if operation == "update" {
					group.Capabilities = group.Capabilities[:1]
					err = f.svc.Update(context.Background(), group)
				} else {
					err = f.svc.Delete(context.Background(), group.ID)
				}
				requireKind(t, err, storage.ErrorKindConflict, removed.String()+" "+message)
				assert.Zero(t, f.groups.updates)
				assert.Zero(t, f.groups.deletes)
				assert.Equal(t, before, f.groups.groups[group.ID])
				assert.Empty(t, f.records(t))
			})
		}
	}
}

func TestServiceUpdateKeepsReferencedCapabilities(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	f.groups.setReferences[group.Capabilities[0].ID] = 1
	f.grants.references[group.Capabilities[0].ID] = 1
	group.Capabilities[0].ServiceScopes[0].Scopes = []string{"calendar.events"}
	group.Capabilities = group.Capabilities[:1]
	require.NoError(t, f.svc.Update(context.Background(), group), "a referenced capability that stays may change its scopes")
	assert.Equal(t, 1, f.groups.updates)
}

func TestServiceDeleteAudits(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	require.NoError(t, f.svc.Delete(principal.WithPrincipal(context.Background(), id.NewPrincipal("operator@example.com")), group.ID))
	assert.NotContains(t, f.groups.groups, group.ID)
	records := f.records(t)
	require.Len(t, records, 1)
	record := records[0]
	assert.Equal(t, "capability group deleted", record["msg"])
	assert.Equal(t, "capability.capability_group.deleted", record["event"])
	assert.Equal(t, "operator@example.com", record["operator_principal"])
	assert.Equal(t, group.ID.String(), record["capability_group_id"])
	assert.Equal(t, "calendar", record["canonical_id"])
	assert.NotContains(t, record, "capabilities")

	err := f.svc.Delete(context.Background(), group.ID)
	assert.ErrorIs(t, err, ports.ErrNotFound)
}

func TestServiceDeleteWithoutCanonicalIDOrActualDeletion(t *testing.T) {
	f := newServiceFixture()
	group := f.newGroup(capabilityOn("calendar-view", on(f.calendar, "calendar.readonly")))
	group.CanonicalID = nil
	require.NoError(t, f.svc.Create(context.Background(), group))
	f.logs.Reset()
	f.groups.deleteReportsAbsent = true
	require.NoError(t, f.svc.Delete(context.Background(), group.ID))
	assert.Empty(t, f.records(t), "no audit when the repository deleted nothing")

	f.groups.deleteReportsAbsent = false
	require.NoError(t, f.svc.Delete(context.Background(), group.ID))
	records := f.records(t)
	require.Len(t, records, 1)
	assert.NotContains(t, records[0], "canonical_id")
}

func TestServiceGetByIDsCachesCopiesAndOmitsMissing(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	view, toChat := group.Capabilities[0], group.Capabilities[1]
	unknown := id.NewCapabilityID()

	got, err := f.svc.GetByIDs(context.Background(), []id.CapabilityID{toChat.ID, unknown, view.ID, toChat.ID})
	require.NoError(t, err)
	assert.Equal(t, []storage.Capability{toChat, view}, got)
	assert.Equal(t, 1, f.groups.capabilityLookups)

	got[0].ServiceScopes[0].Scopes[0] = "mutated"
	again, err := f.svc.GetByIDs(context.Background(), []id.CapabilityID{toChat.ID, view.ID})
	require.NoError(t, err)
	assert.Equal(t, []storage.Capability{toChat, view}, again, "callers cannot mutate the cache")
	assert.Equal(t, 1, f.groups.capabilityLookups, "cached definitions are not reloaded")

	defs, err := f.svc.Definitions(context.Background(), []id.CapabilityID{view.ID, unknown})
	require.NoError(t, err)
	assert.Equal(t, Definitions{view.ID: view}, defs)
	canonicalIDs, err := f.svc.CanonicalIDs(context.Background(), []id.CapabilityID{view.ID, unknown})
	require.NoError(t, err)
	assert.Equal(t, map[id.CapabilityID]string{view.ID: "calendar-view"}, canonicalIDs)
}

func TestServiceGetByIDsCacheExpires(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	f.svc.cacheTTL = 10 * time.Millisecond
	ids := []id.CapabilityID{group.Capabilities[0].ID}
	_, err := f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	time.Sleep(20 * time.Millisecond)
	_, err = f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	assert.Equal(t, 2, f.groups.capabilityLookups)
}

func TestServiceMutationsInvalidateCache(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	view := group.Capabilities[0]
	ids := []id.CapabilityID{view.ID, group.Capabilities[1].ID}
	_, err := f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)

	group.Capabilities[0].ServiceScopes[0].Scopes = []string{"calendar.events"}
	group.Capabilities = group.Capabilities[:1]
	require.NoError(t, f.svc.Update(context.Background(), group))
	got, err := f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	require.Len(t, got, 1, "a removed capability is no longer resolved")
	assert.Equal(t, []string{"calendar.events"}, got[0].ServiceScopes[0].Scopes)

	require.NoError(t, f.svc.Delete(context.Background(), group.ID))
	got, err = f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestServiceGetByIDsDoesNotCacheALoadThatRacedAnInvalidation(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	ids := []id.CapabilityID{group.Capabilities[0].ID}
	f.groups.duringLookup = func() {
		f.groups.duringLookup = nil
		delete(f.groups.groups, group.ID)
		f.svc.invalidate()
	}

	got, err := f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	require.Len(t, got, 1, "the racing caller still gets what it loaded")

	got, err = f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	assert.Empty(t, got, "a capability deleted during the first load is not served from the cache")
	assert.Equal(t, 2, f.groups.capabilityLookups)
}

func TestResolveRequiresResolverOnlyForLookups(t *testing.T) {
	defs, err := Resolve(context.Background(), nil, nil)
	require.NoError(t, err)
	assert.Empty(t, defs)
	_, err = Resolve(context.Background(), nil, []id.CapabilityID{id.NewCapabilityID()})
	require.Error(t, err)
}

// refusingLock refuses every caller without running it, so a removal that returns errLockRefused
// and changes nothing did its reference checks and its write inside the lock.
type refusingLock struct{}

var errLockRefused = errors.New("capability model write lock refused")

func (refusingLock) WithLock(context.Context, func(context.Context) error) error {
	return errLockRefused
}

// FR-024: capability removal checks references and writes under the capability-model write lock.
func TestServiceRemovalRunsUnderCapabilityModelWriteLock(t *testing.T) {
	f := newServiceFixture()
	group := f.created(t)
	f.svc.WithWriteLock(refusingLock{})

	narrowed := group.Copy()
	narrowed.Capabilities = narrowed.Capabilities[:1]
	require.ErrorIs(t, f.svc.Update(context.Background(), narrowed), errLockRefused)
	require.ErrorIs(t, f.svc.Delete(context.Background(), group.ID), errLockRefused)
	require.Contains(t, f.groups.groups, group.ID)
	assert.Len(t, f.groups.groups[group.ID].Capabilities, 2)
}

// A group mutation drops every cached definition, not only those of the group as it was read
// before the write: a capability that a concurrent update added after that read would otherwise
// stay cached after it is removed.
func TestServiceLockedRemovalUsesStorageAfterAnotherInstanceAddsCapability(t *testing.T) {
	for _, operation := range []string{"update", "delete"} {
		t.Run(operation, func(t *testing.T) {
			f := newServiceFixture()
			group := f.created(t)
			before, err := f.svc.GetByIDs(context.Background(), []id.CapabilityID{group.Capabilities[0].ID})
			require.NoError(t, err)
			other := NewService(f.groups, f.groups, f.grants, f.services, slog.Default())
			updated := group.Copy()
			updated.Capabilities = append(updated.Capabilities, capabilityOn("added-by-other-instance", on(f.calendar, "calendar.events")))
			require.NoError(t, other.Update(context.Background(), updated))
			added := updated.Capabilities[len(updated.Capabilities)-1].ID
			f.groups.setReferences[added] = 1
			writes, deletes := f.groups.updates, f.groups.deletes
			if operation == "update" {
				err = f.svc.Update(context.Background(), group.Copy())
			} else {
				err = f.svc.Delete(context.Background(), group.ID)
			}
			requireKind(t, err, storage.ErrorKindConflict, added.String())
			assert.Equal(t, writes, f.groups.updates)
			assert.Equal(t, deletes, f.groups.deletes)
			after, err := f.svc.GetByIDs(context.Background(), []id.CapabilityID{group.Capabilities[0].ID})
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

func TestServiceMutationsClearTheWholeCache(t *testing.T) {
	f := newServiceFixture()
	first := f.created(t)
	other := f.newGroup(capabilityOn("chat-post", on(f.chat, "chat:write")))
	require.NoError(t, f.svc.Create(context.Background(), other))
	ids := []id.CapabilityID{other.Capabilities[0].ID}
	_, err := f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	lookups := f.groups.capabilityLookups

	require.NoError(t, f.svc.Delete(context.Background(), first.ID))
	_, err = f.svc.GetByIDs(context.Background(), ids)
	require.NoError(t, err)
	assert.Equal(t, lookups+1, f.groups.capabilityLookups, "the definition is loaded again")
}

func TestServiceGroupNamesUseTheCapabilityCache(t *testing.T) {
	f := newServiceFixture()
	ctx := context.Background()
	group := f.created(t)
	ids := []id.CapabilityID{group.Capabilities[0].ID, group.Capabilities[1].ID}
	_, err := f.svc.GetByIDs(ctx, ids)
	require.NoError(t, err)
	f.groups.gets = 0

	names, err := f.svc.GroupNames(ctx, []id.CapabilityGroupID{group.ID})
	require.NoError(t, err)
	assert.Equal(t, map[id.CapabilityGroupID]string{group.ID: "PRIVATE_GROUP_NAME"}, names)
	assert.Equal(t, 1, f.groups.gets, "a miss loads the group")

	_, err = f.svc.GroupNames(ctx, []id.CapabilityGroupID{group.ID, group.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, f.groups.gets, "a repeat request is served from the capability cache")

	group.Name = "Calendar"
	require.NoError(t, f.svc.Update(ctx, group))
	_, err = f.svc.GetByIDs(ctx, ids)
	require.NoError(t, err)
	names, err = f.svc.GroupNames(ctx, []id.CapabilityGroupID{group.ID})
	require.NoError(t, err)
	assert.Equal(t, "Calendar", names[group.ID], "a rename is visible after the group update's invalidation")
}

func TestServiceGroupNamesFailsOnRepositoryError(t *testing.T) {
	f := newServiceFixture()
	_, err := f.svc.GroupNames(context.Background(), []id.CapabilityGroupID{id.NewCapabilityGroupID()})
	require.Error(t, err)
}
