package opa

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Every bundle download is an outbound Client span, whatever the service's credentials, and the
// span never carries the credential.
func TestBundleDownloadsAreTraced(t *testing.T) {
	cases := map[string]func(t *testing.T, server *bundleServer) string{
		"no credentials": func(t *testing.T, server *bundleServer) string {
			return server.bootstrap(t, "", "impersonation")
		},
		"bearer": func(t *testing.T, server *bundleServer) string {
			server.set(func(s *bundleServer) { s.token = "SYNTHETIC-BEARER-TOKEN" })
			return server.bootstrap(t, "    credentials:\n      bearer:\n        token: SYNTHETIC-BEARER-TOKEN\n", "impersonation")
		},
		"token file": func(t *testing.T, server *bundleServer) string {
			server.set(func(s *bundleServer) { s.token = "SYNTHETIC-FILE-TOKEN" })
			path := filepath.Join(t.TempDir(), "token")
			writeToken(t, path, "SYNTHETIC-FILE-TOKEN")
			return server.bootstrap(t, "    credentials:\n      plugin: aib_bearer_token_file\nplugins:\n  aib_bearer_token_file:\n    path: "+path+"\n", "impersonation")
		},
	}
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		for name, bootstrap := range cases {
			t.Run(consumer.LogSubject+"/"+name, func(t *testing.T) {
				recorder := tracetest.NewSpanRecorder()
				previous := otel.GetTracerProvider()
				provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
				otel.SetTracerProvider(provider)
				t.Cleanup(func() {
					otel.SetTracerProvider(previous)
					require.NoError(t, provider.Shutdown(context.Background()))
				})

				server := newBundleServer(t)
				server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
				src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: bootstrap(t, server)}},
					[]ports.PolicyDecisionRef{governedDecision}, admitAll, consumer, discardLogger())
				require.NoError(t, err)
				t.Cleanup(func() { src.Stop(context.Background()) })
				require.NoError(t, awaitReady(t, src, 10*time.Second))

				var requests []sdktrace.ReadOnlySpan
				for _, span := range recorder.Ended() {
					if span.Name() == "http.request" {
						requests = append(requests, span)
					}
				}
				require.NotEmpty(t, requests)
				ids := map[trace.SpanID]bool{}
				for _, span := range requests {
					ids[span.SpanContext().SpanID()] = true
				}
				for _, span := range requests {
					assert.Equal(t, trace.SpanKindClient, span.SpanKind())
					assert.False(t, ids[span.Parent().SpanID()], "a download is wrapped once")
					assert.NotContains(t, span.Status().Description, "SYNTHETIC")
					attrs := span.Attributes()
					for _, event := range span.Events() {
						assert.NotContains(t, event.Name, "SYNTHETIC")
						attrs = append(attrs, event.Attributes...)
					}
					for _, attr := range attrs {
						assert.NotContains(t, attr.Value.String(), "SYNTHETIC")
					}
				}
			})
		}
	}
}
