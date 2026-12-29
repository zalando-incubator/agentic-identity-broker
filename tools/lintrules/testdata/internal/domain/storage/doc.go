// Package storage holds an HTTP import that the domain-net-http rule permits for
// internal/domain/storage, and an HTTP client library that no domain package may import.
package storage

import (
	_ "net/http"

	_ "github.com/jwx-go/jwkfetch/v4" // want depguard `domain-infrastructure.*Domain code must not import an HTTP client library`
)
