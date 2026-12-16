package mustparseid

import (
	ids "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const fixedAgent = "f47ac10b-58cc-4372-a567-0e02b2c3d479"

func constantArgument() ids.AgentID {
	return ids.MustParseAgentID(fixedAgent) // want `production code uses MustParseAgentID, which panics on invalid input; use ParseAgentID and handle the error`
}

func parenthesized(raw string) ids.ServiceID {
	return (ids.MustParseServiceID)(raw) // want `production code uses MustParseServiceID`
}

func functionValue() func(string) ids.AgentID {
	parse := ids.MustParseAgentID // want `production code uses MustParseAgentID`
	return parse
}

func parsed(raw string) (ids.AgentID, error) {
	return ids.ParseAgentID(raw)
}

func otherMustParse(raw string) ids.AgentID {
	return ids.MustParse(raw)
}

// MustParseLocalID has the name of a MustParseXxxID function but belongs to another package.
func MustParseLocalID(s string) string { return s }

func local(raw string) string {
	return MustParseLocalID(raw)
}
