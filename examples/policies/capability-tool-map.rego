package aib.extproc.authz

import rego.v1

# Maps MCP tools to capability canonical IDs and allows a tool call only when the user's
# grant holds the mapped capability. Requires ExtProc grant-context mode
# (grant_context.enabled: true), which supplies input.context.granted_capabilities.
# Deny by default: an unmapped tool, a request without granted capabilities, any other MCP
# method (such as resources/read or prompts/get) and non-MCP traffic are denied. Only the MCP
# lifecycle and discovery methods and the GET session stream are allowed without a capability.

tool_capabilities := {
	"calendar_list_events": "google-calendar-view",
	"calendar_create_event": "google-calendar-edit",
	"drive_read_file": "google-drive-view",
	"drive_share_file": "google-drive-share",
}

granted_capability(canonical_id) if {
	some capability in input.context.granted_capabilities
	capability.canonical_id == canonical_id
}

allow contains {"action": "allow", "reason": "MCP lifecycle or discovery request"} if {
	input.type == "mcp_method"
	input.mcp.method in {"initialize", "notifications/initialized", "ping", "tools/list"}
}

allow contains {"action": "allow", "reason": "MCP session stream"} if {
	input.type == "mcp_headers_only"
	input.attributes.request.http.method == "GET"
}

allow contains {"action": "allow", "reason": "grant holds the tool's capability"} if {
	input.type == "mcp_tool_call"
	granted_capability(tool_capabilities[input.mcp.tool_name])
}

result := {"action": "allow"} if {
	count(allow) > 0
} else := {"action": "deny", "reasons": ["default deny: the grant does not hold the tool's capability"]}
