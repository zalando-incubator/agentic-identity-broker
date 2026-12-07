// Package tokenexchange holds deliberate production boundary violations and domain test imports
// that internal/AGENTS.md permits or forbids for internal/domain/tokenexchange.
package tokenexchange

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                     // want depguard `domain-boundary.*Domain code must not import internal/app`
)
