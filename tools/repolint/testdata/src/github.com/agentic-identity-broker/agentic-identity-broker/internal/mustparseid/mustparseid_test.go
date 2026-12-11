package mustparseid

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestFixture(t *testing.T) {
	raw := fixedAgent
	if id.MustParseAgentID(raw).IsZero() {
		t.Fatal("zero agent ID")
	}
}
