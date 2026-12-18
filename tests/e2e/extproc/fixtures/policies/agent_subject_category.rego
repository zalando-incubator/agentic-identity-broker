package aib.extproc.authz

import rego.v1

# One bundle for humans and agents on the issues MCP (specs/20261218-123735-agent-token-exchange/spec.md,
# Shared cast and setup and Journey 5). With grant context enabled it decides on capabilities; with
# it disabled, on the permission sets of the exchange response. Only the subject_category
# condition is new.

platform_service := "880e8400-e29b-41d4-a716-446655440010"

capability_sets := {
	"platform-read": {"770e8400-e29b-41d4-a716-446655440001", "770e8400-e29b-41d4-a716-446655440002"},
	"platform-write": {"770e8400-e29b-41d4-a716-446655440002"},
}

tool_capabilities := {
	"issues.list": "platform-read",
	"issues.triage_queue": "platform-read",
	"issues.close": "platform-write",
	"issues.delete": "platform-write",
}

# The high-volume triage queue is reserved for agents. On a header-only request with grant
# context disabled, subject_category is absent, so an unknown subject never matches.
agent_only_tools := {"issues.triage_queue"}

granted(capability) if {
	some entry in input.context.granted_capabilities
	entry.canonical_id == capability
}

# With grant context disabled there is no permit, so no capabilities: fall back to the
# permission sets of the exchange response. A permit's capabilities stay authoritative.
granted(capability) if {
	not input.context.grant
	input.context.granted_permission_sets_available == true
	some set in capability_sets[capability]
	platform_service in input.context.granted_permission_sets[set]
}

tool := input.mcp.tool_name if input.type == "mcp_tool_call"

allow if {
	input.type == "mcp_method"
	input.mcp.method in {"initialize", "notifications/initialized", "ping", "tools/list"}
}

allow if {
	input.type == "mcp_headers_only"
	input.attributes.request.http.method == "GET"
}

allow if {
	not tool in agent_only_tools
	tool != "issues.delete"
	granted(tool_capabilities[tool])
}

allow if {
	tool in agent_only_tools
	input.context.subject_category == "agent"
	granted(tool_capabilities[tool])
}

# Written without a category condition: the gateway's approval gate refuses agent subjects.
needs_approval if {
	tool == "issues.delete"
	granted("platform-write")
}

result := {"action": "allow"} if {
	allow
} else := {
	"action": "approval_required",
	"approval_context": {"description": "Deleting an issue needs a human's approval", "risk_level": "high"},
} if {
	needs_approval
} else := {"action": "deny", "reasons": ["the grant does not allow this tool for this subject"]}
