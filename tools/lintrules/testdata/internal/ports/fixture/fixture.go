// Package fixture holds deliberate imports that the ports layer must not have.
package fixture

import (
	_ "github.com/ory/fosite" // want depguard `fosite-containment.*Only internal/domain/oauth2server imports fosite`

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `ports-boundary.*Ports must not import adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `ports-boundary.*Ports must not import internal/app`
)
