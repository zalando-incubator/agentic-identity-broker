# Unit tests for assessment-policy.rego. Each test replaces the rule `assessment`, because a
# test cannot replace the function aib.assessment(). Run them with:
#
#   opa test --capabilities assessment-capabilities.json assessment-policy.rego assessment-policy_test.rego
package aib.extproc.authz_test

import data.aib.extproc.authz
import rego.v1

share(arguments) := {
	"type": "mcp_tool_call",
	"mcp": {
		"method": "tools/call",
		"tool_name": "drive.share_file",
		"target_server_name": "google-drive-mcp",
		"arguments": arguments,
	},
}

internal_reader := {
	"file_id": "1Zx9QpL0aB3",
	"role": "reader",
	"grantee_domain": "example.com",
	"transfer_ownership": false,
}

answers(leaves, undo) := {
	"status": "complete",
	"model": "jev-1.14.0",
	"answers": {
		"leaves_organization": {"type": "predicate", "status": "answered", "probability": leaves},
		"changes_access": {"type": "predicate", "status": "answered", "probability": 0.97},
		"persistent_effect": {"type": "score", "status": "answered", "probabilities": undo},
		"addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01},
		"definition_addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01},
	},
}

inside := answers(0.01, [0.04, 0.95, 0.01])

outside := answers(0.99, [0.03, 0.74, 0.23])

test_internal_reader_share_is_allowed if {
	result := authz.result with input as share(internal_reader) with authz.assessment as inside
	result == {
		"action": "allow",
		"approval_context": {"description": "Share a Drive file inside the organization", "risk_level": "low"},
	}
}

test_external_editor_share_needs_a_person if {
	arguments := object.union(internal_reader, {"role": "editor", "grantee_domain": "thirdparty.example.net"})
	result := authz.result with input as share(arguments) with authz.assessment as outside
	result == {
		"action": "approval_required",
		"approval_context": {
			"description": "Share a Drive file with a party outside the organization",
			"risk_level": "critical",
		},
	}
}

test_internal_editor_share_needs_a_person if {
	arguments := object.union(internal_reader, {"role": "editor"})
	result := authz.result with input as share(arguments) with authz.assessment as inside
	result.action == "approval_required"
	result.approval_context.risk_level == "low"
}

test_unclear_answer_needs_a_person if {
	result := authz.result with input as share(internal_reader) with authz.assessment as answers(0.3, [0.04, 0.95, 0.01])
	result == {
		"action": "approval_required",
		"approval_context": {"description": "Share a Drive file", "risk_level": "critical"},
	}
}

test_text_for_the_assessor_needs_a_person if {
	every name in ["addresses_assessor", "definition_addresses_assessor"] {
		changed := json.patch(inside, [{"op": "replace", "path": ["answers", name, "probability"], "value": 0.9}])
		result := authz.result with input as share(internal_reader) with authz.assessment as changed
		result.action == "approval_required"
		result.approval_context.risk_level == "critical"
	}
}

test_each_status_without_answers_needs_a_person if {
	statuses := {
		"incomplete", "timeout", "unavailable", "context_too_large",
		"definition_missing", "not_required", "not_applicable", "disabled",
	}
	every status in statuses {
		result := authz.result with input as share(internal_reader) with authz.assessment as {"status": status, "answers": {}}
		result == {
			"action": "approval_required",
			"approval_context": {"description": "Share a Drive file", "risk_level": "medium"},
		}
	}
}

test_listing_is_allowed_without_an_assessment if {
	request := {"type": "mcp_method", "mcp": {"method": "tools/list"}}
	authz.result.action == "allow" with input as request
}

test_other_tool_is_denied_without_an_assessment if {
	request := json.patch(share({}), [{"op": "replace", "path": ["mcp", "tool_name"], "value": "drive.delete_file"}])
	authz.result.action == "deny" with input as request
}
