package routetable

import "github.com/go-chi/chi/v5"

func setupForTest(r chi.Router) {
	r.Get("/test-only", handle)
}
