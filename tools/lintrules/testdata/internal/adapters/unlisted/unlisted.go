// Package unlisted is an adapter subsystem without an adapters-<name> rule.
package unlisted

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `adapters-unlisted.*Add an adapters-<name> rule`
)
