// Package fixture holds test support code outside internal/ and cmd/, which may call
// MustParseXxxID only with a constant UUID.
package fixture

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

var Agent = id.MustParseAgentID("f47ac10b-58cc-4372-a567-0e02b2c3d479")

func AgentFromString(agentID string) id.AgentID {
	return id.MustParseAgentID(agentID) // want repolint `^mustparseid: MustParseAgentID has an argument that is not a constant; use ParseAgentID and handle the error, or pass the typed ID`
}
