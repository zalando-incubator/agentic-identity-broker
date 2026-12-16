package fixtures

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const (
	agentUUID   = "f47ac10b-58cc-4372-a567-0e02b2c3d479"
	serviceUUID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
)

var (
	Agent   = id.MustParseAgentID(agentUUID)
	Service = id.MustParseServiceID("6ba7b810-9dad-11d1-80b4-00c04fd430c8")
	Typed   = id.MustParseServiceID(string(serviceUUID))
)

func Seed(agentID string) id.AgentID {
	return id.MustParseAgentID(agentID) // want `MustParseAgentID has an argument that is not a constant; use ParseAgentID and handle the error, or pass the typed ID`
}

func SeedFromMap(created map[string]any) id.ServiceID {
	return id.MustParseServiceID(created["id"].(string)) // want `MustParseServiceID has an argument that is not a constant`
}

func Parser() func(string) id.AgentID {
	return id.MustParseAgentID // want `MustParseAgentID is used as a function value, so its argument cannot be checked`
}

func Parse(agentID string) (id.AgentID, error) {
	return id.ParseAgentID(agentID)
}
