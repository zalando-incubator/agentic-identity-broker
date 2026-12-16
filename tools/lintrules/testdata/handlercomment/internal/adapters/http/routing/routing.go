// Package routing holds a route setup function that does not register a route that a handler
// comment names. It is apart from the other routing fixture, which imports internal/app and so
// receives the handler comments of the broker.
package routing

import (
	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/lintrules/testdata/handlercomment/internal/app"
)

// SetupAdminRoutes registers one of the two routes that the handler comments name.
func SetupAdminRoutes(r chi.Router, h *app.Handlers) { // want repolint `^handlercomment: tools/lintrules/testdata/handlercomment/internal/adapters/http/handlers/handlers\.go:10: the handler comment names GET /api/fixture/unregistered, which is not a registered route; correct the comment or register the route \(internal/AGENTS\.md, tools/repolint/handlercomment\.go\)$`
	r.Get("/api/fixture/registered", h.Registered)
}
