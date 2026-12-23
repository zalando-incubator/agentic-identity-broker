package aib.extproc.authz

import rego.v1

# Real-broker gateway journey for an agent acting as itself
# (specs/20261218-123735-agent-token-exchange/spec.md, Scenarios 3.1 and 3.6). It allows a tool
# call only for an agent permit without a principal, for the agent and grant that the request
# headers name, holding the capability platform-read. Every condition is positive, so a missing
# header or member denies.

default result := {"action": "deny", "reasons": ["unexpected agent permit"]}

result := {"action": "allow"} if {
	c := input.context
	headers := input.attributes.request.http.headers
	c.subject_category == "agent"
	not "principal" in object.keys(c)
	c.agent.id == headers["x-expected-agent"]
	c.grant.id == headers["x-expected-grant"]
	some capability in c.granted_capabilities
	capability.canonical_id == "platform-read"
}
