// Package app wires handlers.
package app

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers"

// Handlers groups handlers for routing.
type Handlers struct {
	Agents *handlers.Handler
}

// NewBuilder builds the builder.
func NewBuilder() *Handlers { return &Handlers{} }
