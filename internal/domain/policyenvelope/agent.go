package policyenvelope

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"

// AgentContext is the broker-resolved target Agent in ExtProc's Grant Context agent shape plus
// the literal External ID and labels. Unset optional identifiers are omitted.
type AgentContext struct {
	ID          string
	CanonicalID string
	ExternalID  string
	Labels      map[string]string
}

func NewAgentContext(agent *storage.Agent) *AgentContext {
	ctx := &AgentContext{ID: agent.ID.String(), Labels: agent.ObjectMetadata.Labels()}
	if agent.CanonicalID != nil {
		ctx.CanonicalID = *agent.CanonicalID
	}
	if agent.ExternalID != nil {
		ctx.ExternalID = agent.ExternalID.String()
	}
	return ctx
}

func (a *AgentContext) Map() map[string]any {
	labels := make(map[string]any, len(a.Labels))
	for key, value := range a.Labels {
		labels[key] = value
	}
	agent := map[string]any{"id": a.ID, "labels": labels}
	if a.CanonicalID != "" {
		agent["canonical_id"] = a.CanonicalID
	}
	if a.ExternalID != "" {
		agent["external_id"] = a.ExternalID
	}
	return agent
}
