package aib.extproc.authz_test

import rego.v1

import data.aib.extproc.authz

granted := {"granted_capabilities": [
	{"id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit"},
	{"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view"},
]}

test_allows_a_tool_whose_capability_is_held if {
	authz.result.action == "allow" with input as {"type": "mcp_tool_call", "mcp": {"tool_name": "calendar_create_event"}, "context": granted}
}

test_denies_a_tool_whose_capability_is_missing if {
	authz.result.action == "deny" with input as {"type": "mcp_tool_call", "mcp": {"tool_name": "drive_share_file"}, "context": granted}
}

test_denies_an_unmapped_tool if {
	authz.result.action == "deny" with input as {"type": "mcp_tool_call", "mcp": {"tool_name": "delete_calendar"}, "context": granted}
}

test_denies_mapped_tools_without_grant_context if {
	authz.result.action == "deny" with input as {"type": "mcp_tool_call", "mcp": {"tool_name": "calendar_list_events"}, "context": {"granted_permission_sets_available": true}}
}

test_allows_mcp_lifecycle_and_discovery if {
	every method in ["initialize", "notifications/initialized", "ping", "tools/list"] {
		authz.result.action == "allow" with input as {"type": "mcp_method", "mcp": {"method": method}, "context": {}}
	}
}

test_allows_the_mcp_session_stream if {
	authz.result.action == "allow" with input as {"type": "mcp_headers_only", "attributes": {"request": {"http": {"method": "GET"}}}, "context": {}}
}

test_denies_other_mcp_methods if {
	every method in ["resources/read", "prompts/get"] {
		authz.result.action == "deny" with input as {"type": "mcp_method", "mcp": {"method": method}, "context": granted}
	}
}

test_denies_a_headers_only_delete if {
	authz.result.action == "deny" with input as {"type": "mcp_headers_only", "attributes": {"request": {"http": {"method": "DELETE"}}}, "context": granted}
}

test_denies_non_mcp_traffic if {
	authz.result.action == "deny" with input as {"type": "unknown", "context": granted}
}
