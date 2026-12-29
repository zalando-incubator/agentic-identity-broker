// Package routing provides HTTP route configuration for different server types.
package routing

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// AdminRouteConfig provides configuration for admin route setup.
type AdminRouteConfig struct {
	CORS      ports.CORSConfig
	PublicURL string
}

// SetupAdminRoutes registers all administrative API routes.
// Routes include agent and service management endpoints.
//
// Route structure:
//
//	POST   /api/agents                 - Create agent
//	GET    /api/agents                 - List agents
//	GET    /api/agents/{agent-id}      - Get agent details
//	PUT    /api/agents/{agent-id}      - Update agent
//	DELETE /api/agents/{agent-id}      - Delete agent
//
//	GET    /api/agents/{agent-id}/service-requirements              - List service requirements
//	POST   /api/agents/{agent-id}/service-requirements              - Add service requirement
//	GET    /api/agents/{agent-id}/service-requirements/{service-id} - Get service requirement
//	PUT    /api/agents/{agent-id}/service-requirements/{service-id} - Set service requirement
//	DELETE /api/agents/{agent-id}/service-requirements/{service-id} - Remove service requirement
//
//	POST   /api/services               - Create service
//	GET    /api/services               - List services
//	GET    /api/services/{service-id}  - Get service details
//	GET    /api/services/{service-id}/discovery-status - Read stored discovery status
//	PUT    /api/services/{service-id}  - Update service
//	DELETE /api/services/{service-id}  - Delete service
//
//	POST   /api/services/{service-id}/service-accounts                             - Create service account
//	GET    /api/services/{service-id}/service-accounts                             - List service accounts
//	GET    /api/services/{service-id}/service-accounts/{service-account-id}        - Get service account
//	PUT    /api/services/{service-id}/service-accounts/{service-account-id}        - Update service account
//	DELETE /api/services/{service-id}/service-accounts/{service-account-id}        - Delete service account
//	GET    /api/services/{service-id}/service-accounts/{service-account-id}/status - Read service account status
func SetupAdminRoutes(r chi.Router, h *app.AdminHandlers, cfg AdminRouteConfig) {

	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.RequireAdminHost(cfg.PublicURL))
		r.Use(http.NewCrossOriginProtection().Handler)
		r.Use(middleware.RequireAdminJSON)
		// Apply CORS middleware (no-op if AllowedOrigins empty)
		r.Use(middleware.CORSMiddleware(cfg.CORS))

		// Agent management routes
		r.Route("/agents", func(r chi.Router) {
			r.Put("/", h.Agents.ReconcileAgent)
			r.Post("/", h.Agents.CreateAgent)             // POST /api/agents
			r.Get("/", h.Agents.ListAgents)               // GET /api/agents
			r.Get("/{agent-id}", h.Agents.GetAgent)       // GET /api/agents/:agent-id
			r.Put("/{agent-id}", h.Agents.UpdateAgent)    // PUT /api/agents/:agent-id
			r.Delete("/{agent-id}", h.Agents.DeleteAgent) // DELETE /api/agents/:agent-id
			r.Get("/{agent-id}/self-grant", h.AgentSelfGrant.Get)
			r.Put("/{agent-id}/self-grant", h.AgentSelfGrant.Replace)
			r.Delete("/{agent-id}/self-grant", h.AgentSelfGrant.Delete)
			r.Route("/{agent-id}/service-requirements", func(r chi.Router) {
				r.Get("/", h.AgentServiceRequirements.List)
				r.Post("/", h.AgentServiceRequirements.Add)
				r.Get("/{service-id}", h.AgentServiceRequirements.Get)
				r.Put("/{service-id}", h.AgentServiceRequirements.Set)
				r.Delete("/{service-id}", h.AgentServiceRequirements.Remove)
			})
		})

		// Services management routes
		r.Route("/services", func(r chi.Router) {
			r.Post("/", h.Services.CreateService)                                  // POST /api/services
			r.Get("/", h.Services.ListServices)                                    // GET /api/services
			r.Get("/{service-id}", h.Services.GetService)                          // GET /api/services/:service-id
			r.Get("/{service-id}/discovery-status", h.Services.GetDiscoveryStatus) // GET /api/services/:service-id/discovery-status
			r.Put("/{service-id}", h.Services.UpdateService)                       // PUT /api/services/:service-id
			r.Delete("/{service-id}", h.Services.DeleteService)                    // DELETE /api/services/:service-id
			// Protected-resource member routes use a catch-all matcher so encoded slashes
			// remain addressable as one escaped URI segment; the handler validates it.
			r.Route("/{service-id}/protected-resources", func(r chi.Router) {
				r.Get("/", h.ProtectedResources.List)
				r.Post("/", h.ProtectedResources.Create)
				r.Put("/{resource:.*}", h.ProtectedResources.Add)
				r.Patch("/{resource:.*}", h.ProtectedResources.Rename)
				r.Delete("/{resource:.*}", h.ProtectedResources.Remove)
			})
			r.Route("/{service-id}/service-accounts", func(r chi.Router) {
				r.Post("/", h.ServiceAccounts.Create)
				r.Get("/", h.ServiceAccounts.List)
				r.Get("/{service-account-id}", h.ServiceAccounts.Get)
				r.Put("/{service-account-id}", h.ServiceAccounts.Update)
				r.Delete("/{service-account-id}", h.ServiceAccounts.Delete)
				r.Get("/{service-account-id}/status", h.ServiceAccounts.Status)
			})
		})

		r.Route("/capability-groups", func(r chi.Router) {
			r.Post("/", h.CapabilityGroups.Create)
			r.Get("/", h.CapabilityGroups.List)
			r.Route("/{capability-group-id}", func(r chi.Router) {
				r.Get("/", h.CapabilityGroups.Get)
				r.Put("/", h.CapabilityGroups.Update)
				r.Delete("/", h.CapabilityGroups.Delete)
			})
		})

		// Permission sets management routes
		r.Route("/permission-sets", func(r chi.Router) {
			r.Post("/", h.PermissionSets.Create) // POST /api/permission-sets
			r.Get("/", h.PermissionSets.List)    // GET /api/permission-sets
			r.Route("/{id}", func(r chi.Router) {
				r.Get("/", h.PermissionSets.Get)       // GET /api/permission-sets/:id
				r.Put("/", h.PermissionSets.Update)    // PUT /api/permission-sets/:id
				r.Delete("/", h.PermissionSets.Delete) // DELETE /api/permission-sets/:id
			})
		})

		// Client credential management routes (per-agent)
		if h.ClientCredentials != nil {
			r.Route("/agents/{agent-id}/client-credentials", func(r chi.Router) {
				r.Post("/", h.ClientCredentials.Generate) // POST /api/agents/:agent-id/client-credentials
				r.Get("/", h.ClientCredentials.Get)       // GET /api/agents/:agent-id/client-credentials
				r.Delete("/", h.ClientCredentials.Revoke) // DELETE /api/agents/:agent-id/client-credentials
			})
		}

		// CIMD client-authentication key management routes are available in every OAuth server mode.
		if h.CIMDClientKeys != nil {
			r.Route("/cimd-client-keys", func(r chi.Router) {
				r.Post("/", h.CIMDClientKeys.Create)
				r.Get("/", h.CIMDClientKeys.List)
				r.Put("/{kid}/current", h.CIMDClientKeys.Promote)
				r.Delete("/{kid}", h.CIMDClientKeys.Remove)
			})
		}

		r.Post("/sessions/sweep", h.SessionSweep.Sweep)

		// Signing key management routes
		if h.SigningKeys != nil {
			r.Route("/oauth2-server/signing-keys", func(r chi.Router) {
				r.Post("/", h.SigningKeys.Add)                    // POST /api/oauth2-server/signing-keys
				r.Get("/", h.SigningKeys.List)                    // GET /api/oauth2-server/signing-keys
				r.Put("/{kid}/current", h.SigningKeys.SetCurrent) // PUT /api/oauth2-server/signing-keys/:kid/current
				r.Delete("/{kid}", h.SigningKeys.Remove)          // DELETE /api/oauth2-server/signing-keys/:kid
			})
		}
	})
}
