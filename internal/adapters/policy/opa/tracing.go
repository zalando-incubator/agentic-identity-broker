package opa

import (
	"net/http"
	"sync"

	"github.com/open-policy-agent/opa/v1/plugins"
	opatracing "github.com/open-policy-agent/opa/v1/tracing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/telemetryhttp"
)

// bundleTracing marks the distributed-tracing options of one broker OPA consumer. OPA's REST
// client hands them to the registered tracing service when it builds each configured service's
// HTTP client, whatever its credentials, so every bundle download gets a telemetryhttp span.
type bundleTracing struct{ consumer Consumer }

// bundleTracingService wraps only clients built with the bundleTracing marker. OPA keeps one
// registered service per process.
type bundleTracingService struct{}

func (bundleTracingService) NewTransport(base http.RoundTripper, opts opatracing.Options) http.RoundTripper {
	for _, option := range opts {
		if _, ok := option.(bundleTracing); ok {
			return telemetryhttp.NewTransport(base)
		}
	}
	return base
}

func (bundleTracingService) NewHandler(handler http.Handler, _ string, _ opatracing.Options) http.Handler {
	return handler
}

var registerBundleTracing sync.Once

// bundleTracingOption registers the tracing service once and selects it for one OPA engine.
func bundleTracingOption(consumer Consumer) func(*plugins.Manager) {
	registerBundleTracing.Do(func() { opatracing.RegisterHTTPTracing(bundleTracingService{}) })
	return plugins.WithDistributedTracingOpts(opatracing.NewOptions(bundleTracing{consumer: consumer}))
}
