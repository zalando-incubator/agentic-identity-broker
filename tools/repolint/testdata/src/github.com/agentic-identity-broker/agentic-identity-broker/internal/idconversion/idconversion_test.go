package idconversion

import (
	"testing"

	"github.com/google/uuid"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestSharedBytes(t *testing.T) {
	var serviceID id.ServiceID
	agentID := id.AgentID(serviceID) // want `conversion from id.ServiceID to id.AgentID`
	shared := uuid.UUID{15: 1}
	if id.AgentID(shared).String() == id.ServiceID(shared).String() && agentID.IsZero() {
		t.Fatal("unexpected")
	}
}
