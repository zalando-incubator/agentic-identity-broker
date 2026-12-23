package fixtures

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestSeed(t *testing.T) {
	created := map[string]any{"id": serviceUUID}
	if id.MustParseServiceID(created["id"].(string)) != Service {
		t.Fatal("service ID differs")
	}
}
