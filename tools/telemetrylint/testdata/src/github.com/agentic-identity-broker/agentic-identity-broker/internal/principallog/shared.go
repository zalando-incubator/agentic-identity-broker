package principallog

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

func setCrossFileShared(p id.Principal) {
	crossFileShared = []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
}
