package aib.extproc.authz

import rego.v1

# Allows a tool call only when input.context.granted_capabilities equals the JSON document in
# the x-expected-granted-capabilities header. The value null expects the member to be absent
# (specs/20261127-140720-capability-model US3.1, US3.3, US3.6).
default result := {"action": "deny", "reasons": ["granted_capabilities differ from the expected input"]}

result := {"action": "allow"} if {
	input.type == "mcp_tool_call"
	expected := json.unmarshal(input.attributes.request.http.headers["x-expected-granted-capabilities"])
	object.get(input.context, "granted_capabilities", null) == expected
}
