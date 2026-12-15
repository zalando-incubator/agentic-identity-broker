// Package routetable registers routes in the forms that the routetable analyzer reads. The test
// reports each extracted route and each unextracted registration at its call.
package routetable

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"routetable/outside"
)

const version = "/v1"

type handler struct{}

func (handler) ServeHTTP(http.ResponseWriter, *http.Request) {}

func handle(http.ResponseWriter, *http.Request) {}

func middleware(next http.Handler) http.Handler { return next }

func Setup(r chi.Router, enabled bool) {
	r.Route("/api", func(r chi.Router) {
		r.Use(middleware)

		r.Route("/agents", func(r chi.Router) {
			r.Get("/", handle)                // want `^Setup: GET /api/agents$`
			r.Post("/", handle)               // want `^Setup: POST /api/agents$`
			r.Put("/{agent-id}", handle)      // want `^Setup: PUT /api/agents/\{agent-id\}$`
			r.Patch("/{agent-id}", handle)    // want `^Setup: PATCH /api/agents/\{agent-id\}$`
			r.Delete("/{agent-id}", handle)   // want `^Setup: DELETE /api/agents/\{agent-id\}$`
			r.Head("/{agent-id}", handle)     // want `^Setup: HEAD /api/agents/\{agent-id\}$`
			r.Options("/{agent-id}", handle)  // want `^Setup: OPTIONS /api/agents/\{agent-id\}$`
			r.Connect("/{agent-id}", handle)  // want `^Setup: CONNECT /api/agents/\{agent-id\}$`
			r.Trace("/{agent-id}", handle)    // want `^Setup: TRACE /api/agents/\{agent-id\}$`
			r.Get("/{agent-id}/", handle)     // want `^Setup: GET /api/agents/\{agent-id\}$`
			r.Get("/{resource:.*}/x", handle) // want `^Setup: GET /api/agents/\{resource:\.\*\}/x$`

			r.Route("/{agent-id}/keys", func(keys chi.Router) {
				keys.Route("/{kid}", func(key chi.Router) {
					key.Get("/", handle)        // want `^Setup: GET /api/agents/\{agent-id\}/keys/\{kid\}$`
					key.Put("/current", handle) // want `^Setup: PUT /api/agents/\{agent-id\}/keys/\{kid\}/current$`
				})
			})
		})

		if enabled {
			r.Route("/optional", func(r chi.Router) {
				r.Get("/", handle) // want `^Setup: GET /api/optional$`
			})
		}

		r.Route("/", func(authenticated chi.Router) {
			authenticated.Use(middleware)
			authenticated.Get("/me", handle) // want `^Setup: GET /api/me$`
			if enabled {
				authenticated.Route("/consent", func(consent chi.Router) {
					consent.Get("/agents", handle) // want `^Setup: GET /api/consent/agents$`
				})
			}
		})

		r.With(middleware).Post("/sweep", handle)                        // want `^Setup: POST /api/sweep$`
		r.With(middleware).With(middleware, middleware).Get("/", handle) // want `^Setup: GET /api$`
		(r.With(middleware)).Route("/with", func(r chi.Router) {
			r.With(middleware).Get("/{id}", handle) // want `^Setup: GET /api/with/\{id\}$`
		})

		protected := r.With(middleware)
		protected.Get("/protected", handle) // want `^Setup: GET /api/protected$`
		var grouped = r.Group(func(r chi.Router) {
			r.Get("/grouped", handle) // want `^Setup: GET /api/grouped$`
		})
		grouped.Get("/after-group", handle) // want `^Setup: GET /api/after-group$`
		var reassigned chi.Router
		reassigned = r.Route("/sub", func(chi.Router) {})
		reassigned.Get("/late", handle) // want `^Setup: GET /api/sub/late$`

		register(r.With(middleware), "name")
		r.Route("/named", named)
		r.Group(named)
		server{}.routes("name", r)
	})

	r.Route("/health", func(chi.Router) {})
	r.Route(version, func(r chi.Router) {
		r.Get(version+"/twice", handle) // want `^Setup: GET /v1/v1/twice$`
	})

	r.Method(http.MethodGet, "/*", handler{}) // want `^Setup: GET /\*$`
	r.MethodFunc("head", "/*", handle)        // want `^Setup: HEAD /\*$`
	r.Get("/", handle)                        // want `^Setup: GET /$`
}

func register(r chi.Router, names ...string) {
	r.Get("/helper", handle) // want `^Setup: GET /api/helper$` `^register: GET /helper$`
	recurse(r, 2)
}

func named(r chi.Router) {
	r.Get("/named", handle) // want `^Setup: GET /api/named/named$` `^Setup: GET /api/named$` `^named: GET /named$`
}

func recurse(r chi.Router, depth int) {
	if depth > 0 {
		recurse(r.With(middleware), depth-1)
	}
	r.Get("/recursive", handle) // want `^Setup: GET /api/recursive$` `^register: GET /recursive$` `^recurse: GET /recursive$`
}

type server struct{}

func (server) routes(name string, r chi.Router) {
	r.Get("/method", handle) // want `^Setup: GET /api/method$` `^server.routes: GET /method$`
}

func (*server) pointerReceiver(_ int, first chi.Router, second *chi.Mux) {
	first.Get("/first", handle)   // want `^server.pointerReceiver: GET /first$`
	second.Get("/second", handle) // want `^server.pointerReceiver: GET /second$`
}

func Unextracted(r chi.Router, pattern, method string, registerRoutes func(chi.Router), other outside.Handler) {
	r.Handle("/handle", handler{})               // want `^Unextracted: unextracted: Handle registers every method`
	r.HandleFunc("/handle-func", handle)         // want `^Unextracted: unextracted: HandleFunc registers every method`
	r.Mount("/mount", handler{})                 // want `^Unextracted: unextracted: Mount attaches a handler with its own routes`
	r.Get(pattern, handle)                       // want `^Unextracted: unextracted: the pattern is not a constant string$`
	r.Method(method, "/method", handler{})       // want `^Unextracted: unextracted: the method is not a constant string$`
	r.Method(http.MethodGet, pattern, handler{}) // want `^Unextracted: unextracted: the pattern is not a constant string$`
	r.Route(pattern, func(r chi.Router) {        // want `^Unextracted: unextracted: the pattern is not a constant string$`
		r.Get("/unknown-prefix", handle)
	})

	other.RegisterRoutes(r)                   // want `^Unextracted: unextracted: the router is passed to \(routetable/outside.Handler\).RegisterRoutes, which is not a function of this package; register the routes in this package$`
	outside.Register(r.With(middleware))      // want `^Unextracted: unextracted: the router is passed to routetable/outside.Register, which is not a function of this package`
	r.Route("/outside", other.RegisterRoutes) // want `^Unextracted: unextracted: the router is passed to \(routetable/outside.Handler\).RegisterRoutes, which is not a function of this package`
	r.Group(outside.Register)                 // want `^Unextracted: unextracted: the router is passed to routetable/outside.Register, which is not a function of this package`
	registerRoutes(r)                         // want `^Unextracted: unextracted: the router is passed to registerRoutes, which is not a function of this package`
	_ = http.Handler(r)                       // want `^Unextracted: unextracted: the router is passed to http.Handler, which is not a function of this package`

	r.Get("/extracted", handle) // want `^Unextracted: GET /extracted$`
}

func notASetup(mux *http.ServeMux) {
	router := chi.NewRouter()
	router.Get("/local", handle)
	mux.Handle("/", router)
}
