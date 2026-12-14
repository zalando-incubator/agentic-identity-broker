package aib.extproc.authz

import rego.v1

# A pre-capability policy that reads only granted_permission_sets: it allows a tool call when
# the grant includes the x-required-service service for the x-required-permission-set set
# (specs/20261127-140720-capability-model US3.5).
default result := {"action": "deny", "reasons": ["permission set does not include the service"]}

result := {"action": "allow"} if {
	input.type == "mcp_tool_call"
	headers := input.attributes.request.http.headers
	headers["x-required-service"] in input.context.granted_permission_sets[headers["x-required-permission-set"]]
}
