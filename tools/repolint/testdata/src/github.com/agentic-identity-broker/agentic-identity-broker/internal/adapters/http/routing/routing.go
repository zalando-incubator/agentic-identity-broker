// Package routing registers routes and constructs nothing but middleware and configuration.
package routing

import (
	"net/http"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	. "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	svc "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type localHandler struct{}

type handlerAlias = handlers.Handler

// NewLocal builds a value of this package.
func NewLocal() *localHandler { return &localHandler{} }

var constructor = svc.NewService // want `routing constructs agents.NewService`

// Setup registers routes.
func Setup(mux *http.ServeMux, h *app.Handlers, cfg ports.Config) {
	_ = svc.NewService(nil) // want `routing constructs agents.NewService`
	_ = NewService(nil)     // want `routing constructs agents.NewService`
	_ = svc.New()           // want `routing constructs agents.New`
	_ = svc.New2()          // want `routing constructs agents.New2`
	_ = app.NewBuilder()    // want `routing constructs app.NewBuilder`
	_ = constructor

	_ = &handlers.Handler{}             // want `routing constructs a handlers.Handler literal`
	_ = []*handlers.Handler{{}}         // want `routing constructs a handlers.Handler literal`
	_ = app.Handlers{Agents: h.Agents}  // want `routing constructs a app.Handlers literal`
	_ = new(svc.Service)                // want `routing constructs new\(agents.Service\)`
	_ = map[string]svc.Service{"a": {}} // want `routing constructs a agents.Service literal`
	_ = handlerAlias{}                  // want `routing constructs a handlers.Handler literal`
	_ = &handlerAlias{}                 // want `routing constructs a handlers.Handler literal`
	_ = new(handlerAlias)               // want `routing constructs new\(handlers.Handler\)`

	_ = new(*app.Handlers)
	_ = new(h)
	_ = middleware.NewLimiter(10)
	_ = middleware.Limiter{Max: 1}
	_ = ports.NewConfig(cfg.PublicURL)
	_ = ports.Config{PublicURL: cfg.PublicURL}
	_ = http.NewCrossOriginProtection()
	_ = http.NewServeMux()
	_ = NewLocal()
	_ = localHandler{}
	_ = svc.Newsletter()
	_ = svc.Names{}
	_ = h.Agents
	var service *svc.Service
	_ = service.NewChild()
	mux.Handle("/agents", http.NotFoundHandler())
}
