# OPA stage of token-exchange-cel-opa.yaml. The CEL stage already checked the gateway, so the policy
# does not repeat that check. Do not use it with type opa: it would admit every trusted caller.
package aib.broker.token_exchange

import rego.v1

default result := {"action": "deny"}

# Approval requests have no service or agent.
result := {"action": "allow"} if input.type == "tool_approval"

result := {"action": "allow"} if {
    input.type == "token_exchange"
    application := input.context.agent.labels.application
    data.cmdb.applications[application].status == "approved"
}
