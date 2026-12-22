package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestServiceAccountLinkRepository_ErrorSpans(t *testing.T) {
	for _, tc := range []struct {
		name    string
		adapter func(*testing.T) *Adapter
	}{
		{"nil adapter", func(*testing.T) *Adapter { return nil }},
		{"uninitialized database", func(*testing.T) *Adapter { return &Adapter{} }},
		{"unreachable database", newUnreachableAdapter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := NewServiceAccountLinkRepository(tc.adapter(t))
			recorder := recordStorageSpans(t)
			linked, err := repo.IsLinked(context.Background(), id.NewServiceAccountID())
			require.Error(t, err)
			assert.False(t, linked)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConnection, storageErr.Kind)
			span := requireOneStorageSpan(t, recorder, "storage.is_linked.service_account_link")
			assertStorageSpanResult(t, span, codes.Error, "connection", "")
			assert.Equal(t, map[string]string{
				"db.system": "postgresql", "db.operation": "IsLinked", "error.type": "connection",
			}, spanAttributes(span))
			assert.NotContains(t, span.Status().Description, errDatabaseUnreachable.Error())
		})
	}
}
