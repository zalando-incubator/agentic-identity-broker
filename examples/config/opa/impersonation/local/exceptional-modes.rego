# Policies for the exceptional credential modes on OPA rules.
#
# On an OPA rule the broker performs no static check that the policy constrains caller-asserted
# values. The operator's policy is the only control on:
#   - context.subject_token of an unsigned subject (roles.subject.verification: none), including
#     email when email_expression mints it, and sub when the rule allows agent subjects;
#   - the token map of each role with audience_requirement: absent.
# Signature, issuer, lifetime, audience absence, category eligibility, cross-agent rejection,
# delegation, and scope checks stay mandatory and run whatever the policy decides.
package company.impersonation.exceptional

import rego.v1

default unsigned_subject := {"action": "deny"}

# Rule "chat-bridge" (verification: none, allowed_subject_categories: [human, agent]).
unsigned_subject := {"action": "allow"} if {
	input.context.subject_unverified
	input.context.client_assertion.sub == "chat-bridge"
	human_or_listed_agent
}

human_or_listed_agent if {
	# Human: an unsigned sub that differs from the target UUID. The minted email is
	# caller-asserted, so constrain it. Without the sub check, a sub equal to an unlisted target
	# would pass here and be issued as that agent.
	input.context.subject_token.sub != input.context.agent.id
	endswith(input.context.subject_token.email, "@example.com")
}

human_or_listed_agent if {
	# Agent: an unsigned sub equal to the target UUID is agent category on an OPA rule, so the
	# comparison alone restricts nothing. Constrain the target against the agents this client may
	# represent.
	input.context.subject_token.sub == input.context.agent.id
	input.context.agent.id in data.governance.chat_bridge_agents
}

default audienceless_client := {"action": "deny"}

# Rule "audienceless-gateway" (roles.client_assertion.audience_requirement: absent).
audienceless_client := {"action": "allow"} if {
	input.context.client_assertion.iss == "https://idp.internal.example.com"
	input.context.client_assertion.sub == "audienceless-gateway"
}
