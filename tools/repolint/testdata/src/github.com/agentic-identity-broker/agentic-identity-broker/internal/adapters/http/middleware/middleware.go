// Package middleware holds routing middleware.
package middleware

import "net/http"

// Limiter limits requests.
type Limiter struct{ Max int }

// NewLimiter builds the middleware.
func NewLimiter(limit int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return next }
}
