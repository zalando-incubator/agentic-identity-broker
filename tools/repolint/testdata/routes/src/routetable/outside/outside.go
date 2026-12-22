// Package outside registers routes that the routetable analyzer cannot read from another package.
package outside

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

type Handler struct{}

func (Handler) RegisterRoutes(r chi.Router) {
	r.Get("/outside", func(http.ResponseWriter, *http.Request) {})
}

func Register(r chi.Router) {}
