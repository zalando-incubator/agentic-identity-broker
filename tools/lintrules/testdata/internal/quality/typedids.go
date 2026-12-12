package quality

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

func DefaultAgent() id.AgentID {
	return id.MustParseAgentID("f47ac10b-58cc-4372-a567-0e02b2c3d479") // want repolint `^mustparseid: production code uses MustParseAgentID, which panics on invalid input; use ParseAgentID and handle the error \(internal/domain/id/AGENTS\.md rules 1 and 2, tools/repolint/typedid\.go\)$`
}

func AgentForService(serviceID id.ServiceID) id.AgentID {
	return id.AgentID(serviceID) // want repolint `^idconversion: conversion from id\.ServiceID to id\.AgentID; get the ID of the target entity or correct the type of the value, and do not parse the other ID \(ADR 013-strongly-typed-entity-ids, tools/repolint/typedid\.go\)$`
}
