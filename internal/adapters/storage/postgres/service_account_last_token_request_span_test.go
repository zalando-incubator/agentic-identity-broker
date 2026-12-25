package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestServiceAccountLastTokenRequestRepository_ErrorSpans(t *testing.T) {
	for name, adapter := range map[string]func(*testing.T) *Adapter{
		"nil adapter":            func(*testing.T) *Adapter { return nil },
		"uninitialized database": func(*testing.T) *Adapter { return &Adapter{} },
		"unreachable database":   newUnreachableAdapter,
	} {
		t.Run(name, func(t *testing.T) {
			repo := NewServiceAccountLastTokenRequestRepository(adapter(t))
			recorder := recordStorageSpans(t)
			err := repo.RecordTokenFailure(context.Background(), id.NewServiceID(), id.NewServiceAccountID(), 1, time.Now(), model.TokenRequestProviderRejected)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConnection, storageErr.Kind)
			span := requireOneStorageSpan(t, recorder, "storage.record_last_token_request.service_account")
			assertStorageSpanResult(t, span, codes.Error, "connection", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "RecordTokenFailure", "error.type": "connection"}, spanAttributes(span))
		})
	}
}
