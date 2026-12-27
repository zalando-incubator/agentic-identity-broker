# OPA stage of the rule "governed-inventory" in impersonation-cel-opa.yaml. The CEL predicate already
# checked the client and the actor. Do not use this policy with type opa: it does not constrain them.
package company.impersonation

import rego.v1

default result := {"action": "deny"}

result := {"action": "allow"} if {
	registration := data.governance.agents[input.context.agent.external_id]
	registration.status == "approved"
	registration.application == "inventory-api"
}
