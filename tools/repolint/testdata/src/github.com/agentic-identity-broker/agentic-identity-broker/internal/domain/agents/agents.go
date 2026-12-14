// Package agents is a domain service that may use driven ports.
package agents

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Service owns the agent rules.
type Service struct {
	Agents ports.AgentRepository
}

// NewService builds the service.
func NewService(agents ports.AgentRepository) *Service {
	return &Service{Agents: agents}
}

// New builds the service.
func New() *Service { return &Service{} }

// New2 builds the service.
func New2() *Service { return &Service{} }

// Newsletter is not a constructor.
func Newsletter() string { return "" }

// Get reads an agent.
func (s *Service) Get(ctx context.Context, id string) (string, error) {
	return s.Agents.Get(ctx, id)
}

// NewChild is a method, not a constructor.
func (s *Service) NewChild() *Service { return s }

// Names is not a struct type.
type Names map[string]string
