package routing

import "net/http"

// fake handles GET /api/test-only in a test file.
func fake(http.ResponseWriter, *http.Request) {}
