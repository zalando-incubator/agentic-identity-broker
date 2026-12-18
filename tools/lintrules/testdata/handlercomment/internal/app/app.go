// Package app passes a handler to the routing fixture, as internal/app does.
package app

import (
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/lintrules/testdata/handlercomment/internal/adapters/http/handlers"
)

// Handlers groups the handlers of the routing fixture.
type Handlers struct {
	Registered http.HandlerFunc
}

// Wire returns the handlers.
func Wire() *Handlers {
	return &Handlers{Registered: handlers.Registered}
}
