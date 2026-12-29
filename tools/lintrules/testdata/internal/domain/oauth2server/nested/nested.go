// Package nested holds imports that only the parent package may have.
package nested

import (
	_ "net/http" // want depguard `domain-net-http.*net/http`

	_ "github.com/ory/fosite" // want depguard `fosite-containment.*Only internal/domain/oauth2server imports fosite`
)
