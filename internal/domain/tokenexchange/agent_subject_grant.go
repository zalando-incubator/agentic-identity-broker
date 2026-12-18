package tokenexchange

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// AgentGrantReader reads an agent's own grant (agent-kind UserGrant) by agent UUID.
type AgentGrantReader interface {
	Get(ctx context.Context, agentID id.AgentID) (*storage.UserGrant, error)
}

// ServiceAccountTokenProvider obtains the linked account's token for an authorized agent subject.
type ServiceAccountTokenProvider interface {
	ServiceAccountToken(ctx context.Context, req oauth2session.ServiceAccountTokenRequest) (*oauth2session.ServiceAccountTokenResult, error)
}

// agentSubjectReaders are the resolver's dependencies of the agent-subject branch. The branch
// fails closed when any of them is missing.
type agentSubjectReaders struct {
	grants   AgentGrantReader
	links    ports.AgentServiceAccountLinkLoader
	ceilings ports.ServiceAccountCeilingReader
	now      func() time.Time
}

// AgentSubjectDependencies wires the agent-subject branch of token exchange and the delegation check.
type AgentSubjectDependencies struct {
	Grants   AgentGrantReader
	Links    ports.AgentServiceAccountLinkLoader
	Ceilings ports.ServiceAccountCeilingReader
	Tokens   ServiceAccountTokenProvider
	Now      func() time.Time
}
