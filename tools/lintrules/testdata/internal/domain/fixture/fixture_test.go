package fixture

import (
	_ "net/http"
	_ "net/http/httptest"

	_ "github.com/jmoiron/sqlx" // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/ory/fosite"   // want depguard `fosite-containment.*Only internal/domain/oauth2server imports fosite`

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop" // want depguard `domain-boundary.*Tests use local port doubles`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                 // want depguard `domain-boundary.*internal/testutil holds adapter-backed helpers`
)
