// Package routing holds the import of internal/app that HTTP routing keeps, a deliberate import of
// another adapter subsystem, and a deliberate construction of the broker.
package routing

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage" // want depguard `adapters-http.*An adapter subsystem must not import another`
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
)

// Builder constructs the broker in routing.
var Builder = app.NewBuilder // want repolint `^routingwiring: routing constructs app\.NewBuilder; construct it in internal/app/builder\.go and pass it to routing \(constitution Principle XII, tools/repolint/routingwiring\.go\)$`
