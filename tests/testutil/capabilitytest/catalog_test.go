package capabilitytest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// failingGroups fails the create calls listed in failOn (counted from 1) and records the
// names of the groups it created.
type failingGroups struct {
	ports.CapabilityGroupRepository
	calls   int
	failOn  map[int]bool
	created []string
}

func (g *failingGroups) Create(_ context.Context, group *storage.CapabilityGroup) error {
	g.calls++
	if g.failOn[g.calls] {
		return errors.New("create failed")
	}
	g.created = append(g.created, group.Name)
	return nil
}

func TestSeedRetriesGroupsThatWereNotCreated(t *testing.T) {
	catalog := New()
	sets := []id.PermissionSetID{id.NewPermissionSetID(), id.NewPermissionSetID(), id.NewPermissionSetID()}
	for _, setID := range sets {
		catalog.Entries(setID, ServiceScope{ServiceID: id.NewServiceID(), Scopes: []string{"read"}})
	}
	groups := &failingGroups{failOn: map[int]bool{2: true}}

	require.Error(t, catalog.Seed(context.Background(), groups))
	require.NoError(t, catalog.Seed(context.Background(), groups))
	require.NoError(t, catalog.Seed(context.Background(), groups))

	assert.Equal(t, []string{"Group " + sets[0].String(), "Group " + sets[1].String(), "Group " + sets[2].String()}, groups.created,
		"the failed and the unattempted group are created on retry, the created one only once")
}
