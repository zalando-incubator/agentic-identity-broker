package routing // want package:`admin.go:10 GET /api/agents, .*admin.go:54 GET /helper-only, .*internal/adapters/http/routing/routing.go:11 GET /api/local, internal/adapters/http/routing/routing.go:11 GET /api/missing-local, internal/adapters/http/routing/routing.go:32 GET /api/:literal\}$`

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
)

// local handles GET /api/local and handles GET /api/missing-local.
func local(http.ResponseWriter, *http.Request) {}

// SetupAdminRoutes is the first function that registers routes, so it has the diagnostics.
func SetupAdminRoutes(r chi.Router, h *app.AdminHandlers) { // want `^internal/adapters/http/handlers/admin/admin.go:36: the handler comment names POST /api/third-party/oauth2/clients, which is not a registered route; correct the comment or register the route \(internal/AGENTS.md, tools/repolint/handlercomment.go\)$` `^internal/adapters/http/handlers/admin/admin.go:39: the handler comment names GET /api/agent/:agent-id, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:42: the handler comment names PATCH /api/agents, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:45: the handler comment names GET /api/sessions/\{id\}, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:45: the handler comment names HEAD /api/sessions, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:48: the handler comment names GET /health, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:52: the handler comment names POST /api/block, which is not a registered route` `^internal/adapters/http/handlers/admin/admin.go:54: the handler comment names GET /helper-only, which is not a registered route` `^internal/adapters/http/routing/routing.go:11: the handler comment names GET /api/missing-local, which is not a registered route`
	r.Route("/api", func(r chi.Router) {
		r.Route("/agents", func(r chi.Router) {
			r.Get("/", h.Agents.List)
			r.Post("/", h.Agents.Create)
			r.Get("/{agent-id}", h.Agents.Get)
			r.Put("/{agent-id}", h.Agents.Update)
			r.Delete("/{agent-id}", h.Agents.Delete)
			r.Get("/{agent-id}/keys", h.Agents.Keys)
		})
		r.Get("/files/{path:.*}", h.Agents.File)
		r.Get("/local", local)
		r.Get("/:literal", literal)
		registerHelper(r, h)
	})
}

// literal handles GET /api/:literal, which chi registers as literal text.
func literal(http.ResponseWriter, *http.Request) {}

func registerHelper(r chi.Router, h *app.AdminHandlers) {
	r.Get("/helper-only", h.Agents.Helper)
}

func SetupEnduserRoutes(r chi.Router, h *app.AdminHandlers) {
	r.With(http.NewCrossOriginProtection().Handler).Route("/api/sessions", func(r chi.Router) {
		r.Get("/", h.Sessions.ServeHTTP)
		r.Post("/", h.Sessions.ServeHTTP)
		r.Delete("/", h.Sessions.ServeHTTP)
	})
}
