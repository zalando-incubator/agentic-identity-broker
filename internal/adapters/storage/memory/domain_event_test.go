package memory

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func memoryDomainEvent() *model.DomainEvent {
	return &model.DomainEvent{
		ID:         id.NewDomainEventID(),
		Event:      "test.ledger.recorded",
		OccurredAt: time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.UTC),
	}
}

func TestDomainEventAppendStoresIsolatedCopy(t *testing.T) {
	adapter := NewAdapter()
	principal, actor := "policy:owner", "policy:operator"
	event := memoryDomainEvent()
	event.Principal, event.Actor = &principal, &actor
	event.TraceID = "0123456789abcdef0123456789abcdef"
	event.RecordedAt = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	type detail struct{ Names []string }
	type embeddedDetail struct {
		detail
		Parent *embeddedDetail `json:"-"`
	}
	label := "original"
	entry := &embeddedDetail{detail: detail{Names: []string{"original"}}}
	entry.Parent = entry
	event.Attributes = map[string]any{
		"nested": map[string]any{"items": []any{map[string]any{"value": "original"}}},
		"array":  [1]map[string]any{{"items": []string{"original"}}},
		"label":  &label,
		"detail": entry,
	}
	before := time.Now()
	require.NoError(t, adapter.Append(context.Background(), event))
	after := time.Now()
	require.False(t, event.RecordedAt.IsZero(), "Append must return storage time")
	assert.False(t, event.RecordedAt.Before(before))
	assert.False(t, event.RecordedAt.After(after))
	require.Len(t, adapter.domainEvents, 1)
	stored := adapter.domainEvents[0]
	assert.Equal(t, event.ID, stored.ID)
	assert.True(t, event.RecordedAt.Equal(stored.RecordedAt))
	assert.Equal(t, event.TraceID, stored.TraceID)

	principal, actor = "changed owner", "changed actor"
	event.Attributes["nested"].(map[string]any)["items"].([]any)[0].(map[string]any)["value"] = "changed"
	event.Attributes["array"].([1]map[string]any)[0]["items"].([]string)[0] = "changed"
	label = "changed"
	entry.Names[0] = "changed"
	event.Event = "test.ledger.changed"
	assert.Equal(t, "policy:owner", *stored.Principal)
	assert.Equal(t, "policy:operator", *stored.Actor)
	assert.JSONEq(t, `{"nested":{"items":[{"value":"original"}]},"array":[{"items":["original"]}],"label":"original","detail":{"Names":["original"]}}`, string(stored.attributes))
	assert.Equal(t, "test.ledger.recorded", stored.Event)
}

func TestDomainEventAppendOccurrencePrecision(t *testing.T) {
	for _, occurredAt := range []time.Time{
		time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.UTC),
		time.Date(2025, time.January, 2, 3, 4, 5, 999999999, time.FixedZone("offset", 5*3600+1800)),
	} {
		t.Run(occurredAt.Format(time.RFC3339Nano), func(t *testing.T) {
			adapter := NewAdapter()
			event := memoryDomainEvent()
			event.OccurredAt = occurredAt
			require.NoError(t, adapter.Append(context.Background(), event))
			require.Len(t, adapter.domainEvents, 1)
			stored := adapter.domainEvents[0]
			assert.Equal(t, event.ID, stored.ID)
			assert.True(t, occurredAt.Equal(stored.OccurredAt), "memory must preserve every nanosecond")
			assert.Equal(t, occurredAt, event.OccurredAt, "Append must not normalize or truncate caller occurrence time")
		})
	}
}

func TestDomainEventAppendNilAttributesAndDuplicate(t *testing.T) {
	adapter := NewAdapter()
	event := memoryDomainEvent()
	require.NoError(t, adapter.Append(context.Background(), event))
	require.Len(t, adapter.domainEvents, 1)
	stored := adapter.domainEvents[0]
	assert.Equal(t, event.ID, stored.ID)
	assert.JSONEq(t, `{}`, string(stored.attributes))
	assert.Nil(t, stored.Principal)
	assert.Nil(t, stored.Actor)
	assert.Nil(t, event.Attributes, "normalization must not mutate caller attributes")
	recordedAt := stored.RecordedAt
	event.Event = "test.ledger.duplicate"
	var storageErr *storage.StorageError
	require.ErrorAs(t, adapter.Append(context.Background(), event), &storageErr)
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	assert.Len(t, adapter.domainEvents, 1)
	assert.Equal(t, "test.ledger.recorded", stored.Event)
	assert.True(t, recordedAt.Equal(stored.RecordedAt))
}

func TestDomainEventAppendPreservesNUL(t *testing.T) {
	adapter := NewAdapter()
	event := memoryDomainEvent()
	event.Attributes = map[string]any{"nested": []any{"a\x00b"}}
	require.NoError(t, adapter.Append(t.Context(), event))
	require.Len(t, adapter.domainEvents, 1)
	assert.JSONEq(t, `{"nested":["a\u0000b"]}`, string(adapter.domainEvents[0].attributes))
}

func TestDomainEventAppendRejectsInvalidInput(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*model.DomainEvent) *model.DomainEvent
	}{
		{"nil", func(*model.DomainEvent) *model.DomainEvent { return nil }},
		{"zero ID", func(event *model.DomainEvent) *model.DomainEvent { event.ID = id.DomainEventID{}; return event }},
		{"empty event", func(event *model.DomainEvent) *model.DomainEvent { event.Event = ""; return event }},
		{"zero occurrence", func(event *model.DomainEvent) *model.DomainEvent { event.OccurredAt = time.Time{}; return event }},
		{"invalid attributes", func(event *model.DomainEvent) *model.DomainEvent {
			event.Attributes = map[string]any{"attribute": make(chan int)}
			return event
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter := NewAdapter()
			var storageErr *storage.StorageError
			require.ErrorAs(t, adapter.Append(context.Background(), test.edit(memoryDomainEvent())), &storageErr)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
			assert.Empty(t, adapter.domainEvents)
		})
	}
}

func TestDomainEventDeleteRecordedBeforeOrdersAndLimits(t *testing.T) {
	adapter := NewAdapter()
	cutoff := time.Date(2025, time.March, 4, 5, 6, 7, 0, time.UTC)
	ids := []id.DomainEventID{
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000001")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000002")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000003")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000004")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000005")),
	}
	// The highest ID is oldest. The next two tie and must be ordered by ID.
	for index, recordedAt := range []time.Time{cutoff.Add(-time.Hour), cutoff.Add(-time.Hour), cutoff, cutoff.Add(time.Hour), cutoff.Add(-2 * time.Hour)} {
		adapter.domainEvents = append(adapter.domainEvents, &storedDomainEvent{ID: ids[index], RecordedAt: recordedAt})
	}
	deleted, err := adapter.DeleteRecordedBefore(context.Background(), cutoff, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	assert.NotContains(t, memoryDomainEventIDs(adapter), ids[4])
	assert.Contains(t, memoryDomainEventIDs(adapter), ids[0])

	deleted, err = adapter.DeleteRecordedBefore(context.Background(), cutoff, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	assert.NotContains(t, memoryDomainEventIDs(adapter), ids[0])
	assert.Contains(t, memoryDomainEventIDs(adapter), ids[1], "equal timestamps must use ID order")

	deleted, err = adapter.DeleteRecordedBefore(context.Background(), cutoff, 1000)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	assert.Contains(t, memoryDomainEventIDs(adapter), ids[2], "cutoff is exclusive")
	assert.Contains(t, memoryDomainEventIDs(adapter), ids[3])
	deleted, err = adapter.DeleteRecordedBefore(context.Background(), cutoff, 1000)
	require.NoError(t, err)
	assert.Zero(t, deleted)
}

func TestDomainEventOperationsRejectExpiredContexts(t *testing.T) {
	adapter := NewAdapter()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var storageErr *storage.StorageError
	require.ErrorAs(t, adapter.Append(ctx, memoryDomainEvent()), &storageErr)
	assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
	assert.Empty(t, adapter.domainEvents)
	deleted, err := adapter.DeleteRecordedBefore(ctx, time.Now(), 1)
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
	assert.Zero(t, deleted)
}

func TestDomainEventAppendTimesOutWhileStorageIsLocked(t *testing.T) {
	adapter := NewAdapter()
	require.True(t, adapter.ledgerLock.TryAcquire(1))
	defer adapter.ledgerLock.Release(1)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- adapter.Append(ctx, memoryDomainEvent()) }()
	select {
	case err := <-result:
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		t.Fatal("append waited for the lock after its deadline")
	}
}

func memoryDomainEventIDs(adapter *Adapter) []id.DomainEventID {
	ids := make([]id.DomainEventID, len(adapter.domainEvents))
	for index, event := range adapter.domainEvents {
		ids[index] = event.ID
	}
	return ids
}

func TestDomainEventReferenceReaderGetReferences(t *testing.T) {
	ctx := t.Context()
	agents := NewAgentRepository()
	permissionSets := NewPermissionSetRepository()
	providers := NewInMemoryThirdpartyOAuth2ProviderRepository()
	reader := NewDomainEventReferenceReader(agents, permissionSets, providers)

	agentID := id.NewAgentID()
	psID := id.NewPermissionSetID()
	serviceID := id.NewServiceID()
	require.NoError(t, agents.Create(ctx, &storage.Agent{
		ID: agentID, DisplayName: "Travel Assistant", Description: "Travel assistant agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory}},
	}))
	require.NoError(t, permissionSets.Create(ctx, &storage.PermissionSet{
		ID: psID, Name: "Calendar read", Description: "Calendar read access",
		ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional}},
	}))
	require.NoError(t, providers.Create(ctx, &model.ThirdpartyOAuth2ProviderEntity{
		ID: serviceID, DisplayName: "Work Calendar", IssuerURI: "https://calendar.example.com",
		ClientID: "client-id", Secret: model.NewEncryptedSecret([]byte("opaque")),
	}))

	empty, err := reader.GetReferences(ctx, ports.DomainEventReferenceLookup{})
	require.NoError(t, err)
	assert.Nil(t, empty)

	refs, err := reader.GetReferences(ctx, ports.DomainEventReferenceLookup{
		AgentIDs:         []id.AgentID{agentID, id.NewAgentID()},
		PermissionSetIDs: []id.PermissionSetID{psID, id.NewPermissionSetID()},
		ServiceIDs:       []id.ServiceID{serviceID, id.NewServiceID()},
	})
	require.NoError(t, err)
	assert.Equal(t, []map[string]string{
		{"type": "agent", "id": agentID.String(), "display_name": "Travel Assistant"},
		{"type": "permission_set", "id": psID.String(), "display_name": "Calendar read"},
		{"type": "service", "id": serviceID.String(), "display_name": "Work Calendar"},
	}, domainevent.NewReferences(refs).LogValue().Any())

	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var storageErr *storage.StorageError
	_, err = reader.GetReferences(expiredCtx, ports.DomainEventReferenceLookup{AgentIDs: []id.AgentID{agentID}})
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
}
