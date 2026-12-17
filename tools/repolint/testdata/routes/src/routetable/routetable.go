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
			r.Get("/", handle)                // want `^Setup: GET /api/agents \(also with a trailing slash\)$`
			r.Post("/", handle)               // want `^Setup: POST /api/agents \(also with a trailing slash\)$`
			r.Put("/{agent-id}", handle)      // want `^Setup: PUT /api/agents/\{agent-id\}$`
			r.Patch("/{agent-id}", handle)    // want `^Setup: PATCH /api/agents/\{agent-id\}$`
			r.Delete("/{agent-id}", handle)   // want `^Setup: DELETE /api/agents/\{agent-id\}$`
			r.Head("/{agent-id}", handle)     // want `^Setup: HEAD /api/agents/\{agent-id\}$`
			r.Options("/{agent-id}", handle)  // want `^Setup: OPTIONS /api/agents/\{agent-id\}$`
			r.Connect("/{agent-id}", handle)  // want `^Setup: CONNECT /api/agents/\{agent-id\}$`
			r.Trace("/{agent-id}", handle)    // want `^Setup: TRACE /api/agents/\{agent-id\}$`
			r.Get("/{agent-id}/", handle)     // want `^Setup: GET /api/agents/\{agent-id\}/$`
			r.Get("/{resource:.*}/x", handle) // want `^Setup: GET /api/agents/\{resource:\.\*\}/x$`

			r.Route("/{agent-id}/keys", func(keys chi.Router) {
				keys.Route("/{kid}", func(key chi.Router) {
					key.Get("/", handle)        // want `^Setup: GET /api/agents/\{agent-id\}/keys/\{kid\} \(also with a trailing slash\)$`
					key.Put("/current", handle) // want `^Setup: PUT /api/agents/\{agent-id\}/keys/\{kid\}/current$`
				})
			})
		})

		if enabled {
			r.Route("/optional", func(r chi.Router) {
				r.Get("/", handle) // want `^Setup: GET /api/optional \(also with a trailing slash\)$`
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
		r.With(middleware).With(middleware, middleware).Get("/", handle) // want `^Setup: GET /api \(also with a trailing slash\)$`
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
		server.routes(server{}, "name", r)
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
	r.Get("/method", handle) // want `^Setup: GET /api/method$` `^Setup: GET /api/method$` `^server.routes: GET /method$`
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

func Reassigned(r chi.Router) {
	r = r.Route("/api", func(child chi.Router) {
		child.Get("/inside", handle) // want `^Reassigned: GET /api/inside$`
	})
	r.Get("/after", handle) // want `^Reassigned: GET /api/after$`

	first, second := r.Route("/first", func(chi.Router) {}), r.Route("/second", func(chi.Router) {})
	first, second = second, first
	first.Get("/x", handle)  // want `^Reassigned: GET /api/second/x$`
	second.Get("/x", handle) // want `^Reassigned: GET /api/first/x$`

	detached := r.With(middleware)
	detached = chi.NewRouter()
	detached.Get("/detached", handle)

	built, err := build(r) // want `^Reassigned: unextracted: the router that built receives has no known path prefix; assign the result of With, Group, or Route with a constant pattern$`
	_ = err
	built.Get("/built", handle)

	var asserted chi.Router = http.Handler(r).(chi.Router) // want `^Reassigned: unextracted: the router is passed to http.Handler, which is not a function of this package`
	asserted.Get("/asserted", handle)
}

func CallbackReassign(r chi.Router) {
	r = r.Route("/api", func(child chi.Router) {
		r = child
		child.Get("/inside", handle) // want `^CallbackReassign: GET /api/inside$`
	})
	r.Get("/me", handle) // want `^CallbackReassign: GET /api/me$`
}

type routerDeps struct {
	Router chi.Router
}

func UnknownProvenance(r chi.Router, deps routerDeps) {
	r = deps.Router
	r.Get("/hidden", handle)                    // want `^UnknownProvenance: unextracted: the router has no known path prefix`
	r.With(middleware).Post("/chained", handle) // want `^UnknownProvenance: unextracted: the router has no known path prefix`
	deps.Router.Delete("/direct", handle)       // want `^UnknownProvenance: unextracted: the router has no known path prefix`
}

func EscapesAndMethodValues(r chi.Router, ch chan chi.Router) {
	get := r.Get // want `^EscapesAndMethodValues: unextracted: the router method Get is used as a value; call Get directly on the router$`
	get("/hidden", handle)

	chi.Router.Get(r, "/method-expr", handle) // want `^EscapesAndMethodValues: unextracted: the router method Get is used as a method expression; call Get directly on the router$`

	takeStruct(routerDeps{Router: r}) // want `^EscapesAndMethodValues: unextracted: the router is stored in a composite value; pass the router directly$`
	takePtr(&r)                       // want `^EscapesAndMethodValues: unextracted: the address of a router is taken; pass the router directly$`

	var holder routerDeps
	holder.Router = r // want `^EscapesAndMethodValues: unextracted: the router is stored outside a local variable; use a local variable for each router$`
	_ = holder

	ch <- r // want `^EscapesAndMethodValues: unextracted: the router is sent on a channel; pass the router directly$`
}

func takeStruct(routerDeps) {}
func takePtr(*chi.Router)   {}

func build(r chi.Router) (chi.Router, error) {
	r.Get("/build", handle) // want `^Reassigned: GET /api/build$` `^build: GET /build$`
	return chi.NewRouter(), nil
}

func FunctionLiterals(r chi.Router) {
	later := func() { // want `^FunctionLiterals: unextracted: the function literal uses the router, and it is not an argument of Route or Group; register the routes outside the function literal$`
		r.Get("/never", handle)
	}
	_ = later
	r.Get("/handler", func(http.ResponseWriter, *http.Request) {}) // want `^FunctionLiterals: GET /handler$`
	r.Use(func(next http.Handler) http.Handler { return next })

	func() {
		r.Get("/called", handle) // want `^FunctionLiterals: GET /called$`
	}()
	func(_ int, sub chi.Router) {
		sub.Get("/argument", handle) // want `^FunctionLiterals: GET /sub/argument$`
	}(0, r.Route("/sub", func(chi.Router) {}))
	defer func() { // want `^FunctionLiterals: unextracted: a deferred call uses the router; register the routes directly$`
		r.Get("/deferred", handle)
	}()
	go func() { // want `^FunctionLiterals: unextracted: a goroutine call uses the router; register the routes directly$`
		r.Get("/goroutine", handle)
	}()
}

func Conditional(r chi.Router, enabled bool, kind int) {
	same := r
	if enabled {
		same = same.With(middleware)
	}
	same.Get("/same", handle) // want `^Conditional: GET /same$`

	moved := r
	if enabled {
		moved = r.Route("/sub", func(chi.Router) {}) // want `^Conditional: unextracted: the router variable moved has a different value on another path through the function; use one variable for each router$`
	}
	moved.Get("/moved", handle) // want `^Conditional: GET /sub/moved$`

	var either chi.Router
	if enabled {
		either = r.Route("/then", func(chi.Router) {})
	} else {
		either = r.Route("/else", func(chi.Router) {}) // want `^Conditional: unextracted: the router variable either has a different value on another path through the function`
	}
	either.Get("/either", handle) // want `^Conditional: GET /else/either$`
	either = r
	either.Get("/replaced", handle) // want `^Conditional: GET /replaced$`

	removed := r
	switch kind {
	case 1:
		removed = chi.NewRouter() // want `^Conditional: unextracted: the router variable removed has a different value on another path through the function`
	}
	removed.Get("/removed", handle)

	nested := r
	for range kind {
		nested.Get("/loop", handle)                      // want `^Conditional: GET /loop$`
		nested = nested.Route("/n", func(chi.Router) {}) // want `^Conditional: unextracted: the router variable nested has a different value on another path through the function`
	}

	if enabled {
		local := r.Route("/local", func(chi.Router) {})
		local = local.Route("/deeper", func(chi.Router) {})
		local.Get("/x", handle) // want `^Conditional: GET /local/deeper/x$`
	}

	alias := r
	if enabled {
		alias = alias.With(middleware)
		alias = alias.Route("/sub", func(chi.Router) {}) // want `^Conditional: unextracted: the router variable alias has a different value on another path through the function`
	}
	alias.Get("/alias", handle) // want `^Conditional: GET /sub/alias$`

	shortCircuit := r
	_ = enabled && func() bool {
		shortCircuit = shortCircuit.Route("/short", func(chi.Router) {}) // want `^Conditional: unextracted: the router variable shortCircuit has a different value on another path through the function`
		return true
	}()
	shortCircuit.Get("/short", handle) // want `^Conditional: GET /short/short$`
}

func Recursive(r chi.Router, depth int) {
	if depth > 0 {
		Recursive(r.Route("/nested", func(chi.Router) {}), depth-1) // want `^Recursive: unextracted: the recursive call of Recursive gives the router a different path prefix; register the routes without recursion$`
	}
	r.Get("/x", handle) // want `^Recursive: GET /x$`
}

func TrailingSlashes(r chi.Router) {
	r.Get("/leaf/", handle)   // want `^TrailingSlashes: GET /leaf/$`
	r.Get("/items//", handle) // want `^TrailingSlashes: GET /items//$`
	r.Route("/sub", func(r chi.Router) {
		r.Get("/", handle) // want `^TrailingSlashes: GET /sub \(also with a trailing slash\)$`
	})
	r.Route("/slash/", func(r chi.Router) {
		r.Get("/", handle) // want `^TrailingSlashes: GET /slash/$`
	})
}

func QueryAndGroupNil(r chi.Router) {
	r.Query("/search", handle)     // want `^QueryAndGroupNil: QUERY /search$`
	r.Group(nil).Get("/x", handle) // want `^QueryAndGroupNil: GET /x$`
}

var saved chi.Router

func PackageVariable(r chi.Router) {
	saved = r // want `^PackageVariable: unextracted: the router is stored in the package variable saved; use a local variable for each router$`
	registerSaved()
}

func registerSaved() {
	saved.Get("/saved", handle)
}

func RangeAssign(r chi.Router, routers []chi.Router) {
	q := r
	for _, q = range routers { // want `^RangeAssign: unextracted: the router variable q is assigned by a range clause; use one variable for each router$`
	}
	q.Get("/private", handle)

	for _, fresh := range routers {
		fresh.Get("/fresh", handle)
	}
}

func SwitchCases(r chi.Router, kind int) {
	later := r
	switch kind {
	case 0:
	case func() int {
		later = r.Route("/later", func(chi.Router) {}) // want `^SwitchCases: unextracted: the router variable later has a different value on another path through the function`
		return 1
	}():
	}
	later.Get("/x", handle) // want `^SwitchCases: GET /later/x$`

	first := r
	switch {
	default:
	case func() bool {
		first = r.Route("/first", func(chi.Router) {})
		return true
	}():
	}
	first.Get("/x", handle) // want `^SwitchCases: GET /first/x$`
}

func Variadic(r chi.Router) {
	addAll(r)                // want `^Variadic: unextracted: the router is passed to the variadic parameter of addAll; pass each router to a parameter of a chi router type$`
	func(rs ...chi.Router) { // want `^Variadic: unextracted: the router is passed to the variadic parameter of the function literal`
		for _, q := range rs {
			q.Get("/literal", handle)
		}
	}(r)
	addFirst(r, r) // want `^Variadic: unextracted: the router is passed to the variadic parameter of addFirst`
}

func addAll(rs ...chi.Router) {
	for _, q := range rs {
		q.Get("/x", handle)
	}
}

func addFirst(first chi.Router, _ ...chi.Router) {
	first.Get("/first", handle) // want `^Variadic: GET /first$` `^addFirst: GET /first$`
}

func notASetup(mux *http.ServeMux) {
	router := chi.NewRouter()
	router.Get("/local", handle)
	mux.Handle("/", router)
}
