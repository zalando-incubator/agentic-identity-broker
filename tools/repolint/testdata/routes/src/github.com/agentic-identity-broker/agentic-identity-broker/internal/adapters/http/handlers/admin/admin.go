package admin // want package:`\) internal/adapters/http/handlers/admin/admin\.go:10 GET /api/agents, internal/adapters/http/handlers/admin/admin\.go:13 POST /api/agents, internal/adapters/http/handlers/admin/admin\.go:16 GET /api/agents/\{agent-id\}, internal/adapters/http/handlers/admin/admin\.go:19 PUT /api/agents/:agent-id, internal/adapters/http/handlers/admin/admin\.go:22 DELETE /api/agents/\{id\}, internal/adapters/http/handlers/admin/admin\.go:25 GET /api/agents/\{agent-id\}/keys/, internal/adapters/http/handlers/admin/admin\.go:28 GET /api/files/\{path\}, internal/adapters/http/handlers/admin/admin\.go:31 DELETE /api/sessions, internal/adapters/http/handlers/admin/admin\.go:31 GET /api/sessions, internal/adapters/http/handlers/admin/admin\.go:31 POST /api/sessions, internal/adapters/http/handlers/admin/admin\.go:36 POST /api/third-party/oauth2/clients, internal/adapters/http/handlers/admin/admin\.go:39 GET /api/agent/:agent-id, internal/adapters/http/handlers/admin/admin\.go:42 PATCH /api/agents, internal/adapters/http/handlers/admin/admin\.go:45 GET /api/sessions/\{id\}, internal/adapters/http/handlers/admin/admin\.go:45 HEAD /api/sessions, internal/adapters/http/handlers/admin/admin\.go:48 GET /health, internal/adapters/http/handlers/admin/admin\.go:52 POST /api/block, internal/adapters/http/handlers/admin/admin\.go:54 GET /helper-only, internal/adapters/http/handlers/admin/admin\.go:57 GET /api/helper-only\}$`

// The comments of these handlers name routes. internal/adapters/http/routing imports this package
// only through internal/app.

import "net/http"

type AgentsHandler struct{}

// List handles GET /api/agents
func (*AgentsHandler) List(http.ResponseWriter, *http.Request) {}

// Create handles POST /api/agents.
func (*AgentsHandler) Create(http.ResponseWriter, *http.Request) {}

// Get handles GET /api/agents/{agent-id}, where {agent-id} is a UUID.
func (*AgentsHandler) Get(http.ResponseWriter, *http.Request) {}

// Update handles PUT /api/agents/:agent-id (full replacement).
func (*AgentsHandler) Update(http.ResponseWriter, *http.Request) {}

// Delete handles DELETE /api/agents/{id}; the parameter name is not compared.
func (*AgentsHandler) Delete(http.ResponseWriter, *http.Request) {}

// Keys handles GET /api/agents/{agent-id}/keys/ and ignores the trailing slash.
func (*AgentsHandler) Keys(http.ResponseWriter, *http.Request) {}

// File handles GET /api/files/{path}, which the route matches with {path:.*}.
func (*AgentsHandler) File(http.ResponseWriter, *http.Request) {}

// SessionsHandler handles GET, POST and DELETE /api/sessions.
type SessionsHandler struct{}

func (*SessionsHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}

// Stale handles POST /api/third-party/oauth2/clients
func (*AgentsHandler) Stale(http.ResponseWriter, *http.Request) {}

// Singular handles GET /api/agent/:agent-id.
func (*AgentsHandler) Singular(http.ResponseWriter, *http.Request) {}

// WrongMethod handles PATCH /api/agents.
func (*AgentsHandler) WrongMethod(http.ResponseWriter, *http.Request) {}

// Several handles GET /api/sessions/{id} and it also handles HEAD /api/sessions.
func (*AgentsHandler) Several(http.ResponseWriter, *http.Request) {}

// health handles GET /health, which the server registers outside routing.
func health(http.ResponseWriter, *http.Request) {}

/*
Block handles POST /api/block in a block comment.
*/
// HelperUnprefixed handles GET /helper-only.
func (*AgentsHandler) HelperUnprefixed(http.ResponseWriter, *http.Request) {}

// Helper handles GET /api/helper-only.
func (*AgentsHandler) Helper(http.ResponseWriter, *http.Request) {}

func Block(http.ResponseWriter, *http.Request) {
	// The words handles GET without a path, handles requests, and Handles GET /api/upper are
	// not handler comments.
}
