package main

import (
	. "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func main() {
	_ = MustParseAgentID("f47ac10b-58cc-4372-a567-0e02b2c3d479") // want `production code uses MustParseAgentID`
}
