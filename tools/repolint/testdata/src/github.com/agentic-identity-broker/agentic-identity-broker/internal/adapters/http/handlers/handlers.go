// Package handlers uses driven ports and service contracts.
package handlers

import (
	"context"

	repo "github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type store interface {
	repo.AgentRepository
	Count() int
}

type lookalike interface {
	Get(ctx context.Context, id string) (string, error)
}

type embedded struct {
	repo.GrantRepository
}

type agentRepositoryAlias = repo.AgentRepository

type memoryRepository struct{}

func (memoryRepository) Get(context.Context, string) (string, error) { return "", nil }

// Handler holds a driven port and a service contract.
type Handler struct {
	Agents  repo.AgentRepository
	Keys    repo.SigningKeyManager
	Values  repo.GenericRepository[int]
	Pointer *repo.AgentRepository
}

// Serve reports each use of a driven port method.
func (h *Handler) Serve(ctx context.Context, s store, e embedded, a agentRepositoryAlias, l lookalike) {
	_, _ = h.Agents.Get(ctx, "a") // want `h.Agents.Get uses method Get of driven port ports.AgentRepository`
	_ = h.Agents.HealthCheck(ctx) // want `h.Agents.HealthCheck uses method HealthCheck of driven port ports.AgentRepository`
	get := h.Agents.Get           // want `h.Agents.Get uses method Get of driven port ports.AgentRepository`
	_, _ = get(ctx, "a")
	_, _ = repo.AgentRepository.Get(h.Agents, ctx, "a") // want `repo.AgentRepository.Get uses method Get of driven port ports.AgentRepository`
	_, _ = (*h.Pointer).Get(ctx, "a")                   // want `\(\*h.Pointer\).Get uses method Get of driven port ports.AgentRepository`
	_, _ = s.Get(ctx, "a")                              // want `s.Get uses method Get of driven port ports.AgentRepository`
	_ = s.HealthCheck(ctx)                              // want `s.HealthCheck uses method HealthCheck of driven port ports.HealthChecker`
	_ = e.Revoke(ctx, "g")                              // want `e.Revoke uses method Revoke of driven port ports.GrantRepository`
	_, _ = a.Get(ctx, "a")                              // want `a.Get uses method Get of driven port ports.AgentRepository`
	_ = h.Values.Put(ctx, 1)                            // want `h.Values.Put uses method Put of driven port ports.GenericRepository\[int\]`

	_ = s.Count()
	_, _ = h.Keys.Get(ctx, "k")
	_, _ = l.Get(ctx, "a")
	_, _ = memoryRepository{}.Get(ctx, "a")
	var anything any = h.Agents
	_ = anything
}
