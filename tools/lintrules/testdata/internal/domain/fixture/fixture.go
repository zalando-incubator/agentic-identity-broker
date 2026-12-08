// Package fixture holds deliberate non-API OpenTelemetry imports and hexagonal boundary
// violations in a domain package.
package fixture

import (
	_ "go.opentelemetry.io/otel"
	_ "go.opentelemetry.io/otel/metric"
	_ "go.opentelemetry.io/otel/semconv/v1.26.0" // want depguard `Domain packages import only the OpenTelemetry API`

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"        // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `domain-boundary.*Domain code must not import internal/app`
)
