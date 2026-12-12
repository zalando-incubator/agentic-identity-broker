package idconversion

import (
	"github.com/google/uuid"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

type agentAlias = id.AgentID

type localID uuid.UUID

func direct(serviceID id.ServiceID) id.AgentID {
	return id.AgentID(serviceID) // want `conversion from id.ServiceID to id.AgentID; get the ID of the target entity or correct the type of the value, and do not parse the other ID`
}

func alias(serviceID id.ServiceID) agentAlias {
	return agentAlias(serviceID) // want `conversion from id.ServiceID to id.AgentID`
}

func parenthesized(serviceID id.ServiceID) id.AgentID {
	return (id.AgentID)((serviceID)) // want `conversion from id.ServiceID to id.AgentID`
}

func throughUUID(serviceID id.ServiceID) id.AgentID {
	return id.AgentID(uuid.UUID(serviceID)) // want `conversion from id.ServiceID to id.AgentID`
}

func throughString(principal id.Principal) id.ClientID {
	return id.ClientID(string(principal)) // want `conversion from id.Principal to id.ClientID`
}

func stringIDs(principal id.Principal) id.ClientID {
	return id.ClientID(principal) // want `conversion from id.Principal to id.ClientID`
}

func pointer(serviceID *id.ServiceID) *id.AgentID {
	return (*id.AgentID)(serviceID) // want `conversion from \*id.ServiceID to \*id.AgentID`
}

func local(serviceID id.ServiceID) localID {
	return localID(serviceID)
}

func fromLocal(raw localID) id.AgentID {
	return id.AgentID(raw)
}

func permitted(agentID id.AgentID, raw uuid.UUID, text string, ptr *uuid.UUID) []any {
	return []any{
		id.AgentID(agentID),
		agentAlias(agentID),
		id.AgentID(raw),
		uuid.UUID(agentID),
		id.ClientID(text),
		string(id.ClientID(text)),
		(*id.AgentID)(ptr),
		(*uuid.UUID)(&agentID),
		id.AgentID(uuid.New()),
	}
}

func generic[T ~[16]byte](serviceID id.ServiceID) T {
	return T(serviceID)
}
