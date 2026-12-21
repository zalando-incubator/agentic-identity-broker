package aib.broker.token_exchange

import rego.v1

default result := {"action": "deny"}

trusted_gateway if input.context.client_assertion.sub == "system:serviceaccount:gateway:agentgateway"

result := {"action": "allow"} if {
    input.type == "tool_approval"
    trusted_gateway
}

result := {"action": "allow"} if {
    input.type == "token_exchange"
    trusted_gateway
    input.context.service.labels.environment != "production"
}

result := {"action": "allow"} if {
    input.type == "token_exchange"
    trusted_gateway
    input.context.service.labels.environment == "production"
    app := data.cmdb.applications[input.context.agent.labels.application]
    app.status == "approved"
}
