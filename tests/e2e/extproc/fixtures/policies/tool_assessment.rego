# The policy of examples/config/assessment-policy.rego, and rules for four synthetic tools.
package aib.extproc.authz

import rego.v1

default result := {"action": "deny", "reasons": ["tool is not permitted"]}

# The session setup and the tool listing need no approval. Without these rules, the default
# denies `tools/list`, and the system learns no tool definition (step 4).
lifecycle if {
	input.type == "mcp_method"
	input.mcp.method in {"initialize", "ping", "notifications/initialized", "tools/list"}
}

lifecycle if {
	input.type == "mcp_headers_only"
	input.attributes.request.http.method == "GET"
	input.attributes.request.http.path == "/mcp"
}

result := {"action": "allow"} if lifecycle

is_share if {
	input.type == "mcp_tool_call"
	input.mcp.target_server_name == "google-drive-mcp"
	input.mcp.tool_name == "drive.share_file"
}

# The assessment of this call. The system assesses a call only if a rule reads this value.
assessment := aib.assessment()

assessed if assessment.status == "complete"

# Example thresholds. A high value always means that the risk property is present.
state(q) := "indicated" if assessment.answers[q].probability >= 0.7

state(q) := "not_indicated" if assessment.answers[q].probability <= 0.05

default state(_) := "unclear"

undo_state := "indicated" if assessment.answers.persistent_effect.probabilities[2] >= 0.5

undo_state := "not_indicated" if assessment.answers.persistent_effect.probabilities[2] <= 0.02

default undo_state := "unclear"

risky if state("leaves_organization") != "not_indicated"

risky if state("addresses_assessor") != "not_indicated"

risky if state("definition_addresses_assessor") != "not_indicated"

risky if undo_state != "not_indicated"

# One description and one risk level for the approver. Each text is a constant of the policy.
default description := "Share a Drive file"

description := "Share a Drive file with a party outside the organization" if {
	assessed
	state("leaves_organization") == "indicated"
}

# Facts that the arguments state are checked in the policy, not by the model (R-09). The set
# repeats `organization.internal_domains`. A domain is inside if it is equal to an entry or
# ends with a dot and the entry.
internal_domains := {"example.com"}

internal_grantee if {
	domain := lower(input.mcp.arguments.grantee_domain)
	some entry in internal_domains
	domain == entry
}

internal_grantee if {
	domain := lower(input.mcp.arguments.grantee_domain)
	some entry in internal_domains
	endswith(domain, concat("", [".", entry]))
}

# An absent `transfer_ownership` is not `false`, thus the share is then not internal.
internal_share if {
	internal_grantee
	input.mcp.arguments.transfer_ownership == false
}

description := "Share a Drive file inside the organization" if {
	assessed
	internal_share
	not risky
}

default risk_level := "medium"

risk_level := "critical" if {
	assessed
	risky
}

risk_level := "low" if {
	assessed
	internal_share
	not risky
}

approval_context := {"description": description, "risk_level": risk_level}

# The rule for automatic approval. It combines deterministic preconditions with several answers (R-03).
auto_approve if {
	assessed
	input.mcp.arguments.role == "reader"
	internal_share
	not risky
}

# The system uses approval_context of an allow result only if the call waits for a person.
result := {"action": "allow", "approval_context": approval_context} if {
	is_share
	auto_approve
}

result := {"action": "approval_required", "approval_context": approval_context} if {
	is_share
	not auto_approve
}

# drive.get_file proceeds without an assessment. Only the default denies drive.delete_file.
result := {"action": "allow"} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "drive.get_file"
}

result := {"action": "approval_required", "approval_context": {"description": "Transfer a Drive file", "risk_level": "high"}} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "drive.transfer_file"
	is_object(assessment)
}

# This rule ignores the status of the assessment, which a policy must not do.
result := {"action": "allow", "approval_context": {"description": "Touch a Drive file", "risk_level": "low"}} if {
	input.type == "mcp_tool_call"
	input.mcp.tool_name == "drive.touch_file"
	is_object(assessment)
}
