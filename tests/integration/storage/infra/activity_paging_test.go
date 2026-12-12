//go:build integration

package storage

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/activity"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestActivityServicePagesThroughPostgres(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice, bob := "Alice@example.com", "alice@example.com"
	revoked := consent.GrantRevoked.Name()

	type stored struct {
		id         id.DomainEventID
		occurredAt time.Time
	}
	const total = 250
	want := make([]stored, 0, total)
	for n := range total {
		// Groups of seven put each 50-entry page boundary inside a timestamp tie.
		occurredAt := ownerReaderInstant.Add(-time.Duration(n/7) * time.Millisecond)
		eventID := appendOwnerEvent(t, store, revoked, &alice, &alice, occurredAt, map[string]any{
			"agent_id": "0f9d4c2e-1111-4222-8333-444455556666",
		})
		want = append(want, stored{id: eventID, occurredAt: occurredAt})
		if n%10 == 0 {
			appendOwnerEvent(t, store, revoked, &bob, &bob, occurredAt, nil)
			appendOwnerEvent(t, store, ownerReaderEvent, &alice, &alice, occurredAt, nil)
			appendOwnerEvent(t, store, revoked, nil, &alice, occurredAt, nil)
		}
	}
	slices.SortFunc(want, func(a, b stored) int {
		if c := b.occurredAt.Compare(a.occurredAt); c != 0 {
			return c
		}
		return bytes.Compare(b.id[:], a.id[:])
	})

	service, err := activity.NewService(store.DomainEventOwners(), telemetry.PrincipalPolicy(), domainevent.Definitions(), true)
	require.NoError(t, err)

	const limit = 50
	var got []stored
	cursor := ""
	for request := 1; request <= total/limit; request++ {
		pageLimit := limit
		page, err := service.List(t.Context(), activity.ListRequest{Principal: id.NewPrincipal(alice), Limit: &pageLimit, Cursor: cursor})
		require.NoError(t, err, "request %d", request)
		require.Len(t, page.Entries, limit, "request %d returns a full page and never more than the limit", request)
		for _, entry := range page.Entries {
			require.Equal(t, revoked, entry.Event)
			require.Equal(t, map[string]any{"agent_id": "0f9d4c2e-1111-4222-8333-444455556666"}, entry.Attributes)
			got = append(got, stored{id: entry.ID, occurredAt: entry.OccurredAt})
		}
		cursor = page.NextCursor
		if request < total/limit {
			require.NotEmpty(t, cursor, "request %d has a further page", request)
		}
	}

	assert.Empty(t, cursor, "the last page has no cursor")
	require.Len(t, got, total)
	for i := range want {
		require.Equal(t, want[i].id, got[i].id, "entry %d: each event one time, newest first", i)
		require.True(t, want[i].occurredAt.Equal(got[i].occurredAt), "entry %d", i)
	}
}
