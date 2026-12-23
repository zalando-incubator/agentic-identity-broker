package tokenexchange

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestProjectGrantContextPreservesCanonicalLookupFailure(t *testing.T) {
	lookupErr := errors.New("canonical lookup unavailable")
	reader := &stubCanonicalIDs{err: lookupErr}
	projection, err := projectGrantContext(context.Background(), &ResolvedGrant{Grant: &storage.UserGrant{}}, reader)
	require.ErrorIs(t, err, lookupErr)
	assert.Nil(t, projection)
	assert.Equal(t, 1, reader.calls)
}
