// Package fixture holds deliberate infrastructure, fosite, and non-API OpenTelemetry imports and
// hexagonal boundary violations in a domain package.
package fixture

import (
	_ "database/sql" // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "database/sql/driver"
	_ "net/http"          // want depguard `domain-net-http.*net/http`
	_ "net/http/httptest" // want depguard `domain-net-http.*net/http`

	_ "github.com/aws/aws-encryption-sdk/releases/go/encryption-sdk/awscryptographyencryptionsdksmithygenerated" // want depguard `domain-infrastructure.*Domain code must not import an AWS SDK`
	_ "github.com/aws/aws-sdk-go-v2/service/kms"                                                                 // want depguard `domain-infrastructure.*Domain code must not import an AWS SDK`
	_ "github.com/go-chi/chi/v5"                                                                                 // want depguard `domain-infrastructure.*Domain code must not import an HTTP framework`
	_ "github.com/golang-migrate/migrate/v4"                                                                     // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/hashicorp/go-cleanhttp"                                                                        // want depguard `domain-infrastructure.*Domain code must not import an HTTP client library`
	_ "github.com/hashicorp/go-retryablehttp"                                                                    // want depguard `domain-infrastructure.*Domain code must not import an HTTP client library`
	_ "github.com/jackc/pgx/v5"                                                                                  // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/jmoiron/sqlx"                                                                                  // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/jwx-go/jwkfetch/v4"                                                                            // want depguard `domain-infrastructure.*Domain code must not import an HTTP client library`
	_ "github.com/lestrrat-go/httprc/v3"                                                                         // want depguard `domain-infrastructure.*Domain code must not import an HTTP client library`
	_ "github.com/lib/pq"                                                                                        // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/ory/fosite/handler/oauth2"                                                                     // want depguard `fosite-containment.*Only internal/domain/oauth2server imports fosite`
	_ "github.com/riandyrn/otelchi"                                                                              // want depguard `domain-infrastructure.*Domain code must not import an HTTP framework`

	_ "go.opentelemetry.io/otel"
	_ "go.opentelemetry.io/otel/metric"
	_ "go.opentelemetry.io/otel/semconv/v1.26.0" // want depguard `Domain packages import only the OpenTelemetry API`

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"        // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `domain-boundary.*Domain code must not import internal/app`
)
