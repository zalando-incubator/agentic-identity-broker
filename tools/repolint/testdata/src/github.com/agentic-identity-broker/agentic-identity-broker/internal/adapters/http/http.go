// Package http checks that portbypass covers the root internal/adapters/http package.
package http

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Check uses a driven port from the root HTTP adapter package.
func Check(ctx context.Context, health ports.HealthChecker) error {
	return health.HealthCheck(ctx) // want `health.HealthCheck uses method HealthCheck of driven port ports.HealthChecker`
}
