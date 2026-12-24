package opa

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const telemetryMarker = "SYNTHETIC-CLAIM-4d1e"

type capturedTelemetry struct {
	spans  *tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	logs   *lockedBuffer
}

func captureTelemetry(t *testing.T) *capturedTelemetry {
	t.Helper()
	c := &capturedTelemetry{spans: tracetest.NewSpanRecorder(), reader: sdkmetric.NewManualReader(), logs: &lockedBuffer{}}
	previousTracer, previousMeter := otel.GetTracerProvider(), otel.GetMeterProvider()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(c.spans))
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(c.reader))
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previousTracer)
		otel.SetMeterProvider(previousMeter)
		require.NoError(t, tracerProvider.Shutdown(context.Background()))
		require.NoError(t, meterProvider.Shutdown(context.Background()))
	})
	return c
}

func (c *capturedTelemetry) logger() *slog.Logger { return slog.New(slog.NewJSONHandler(c.logs, nil)) }

func (c *capturedTelemetry) metrics(t *testing.T) map[string]metricdata.Aggregation {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, c.reader.Collect(context.Background(), &rm))
	out := map[string]metricdata.Aggregation{}
	for _, scope := range rm.ScopeMetrics {
		assert.Equal(t, "tokenexchange", scope.Scope.Name)
		for _, m := range scope.Metrics {
			assertInstrumentMetadata(t, m)
			wantKeys := []string{}
			switch {
			case strings.HasSuffix(m.Name, ".revisions"):
				wantKeys = []string{"outcome", "reason"}
			case strings.HasSuffix(m.Name, ".bundle_downloads"):
				wantKeys = []string{"bundle", "outcome"}
			case strings.HasSuffix(m.Name, ".bundle_download_age"):
				wantKeys = []string{"bundle"}
			default:
				assert.True(t, strings.HasSuffix(m.Name, ".revision_age"), "unexpected instrument %s", m.Name)
			}
			checkAttributes := func(attrs attribute.Set) {
				keys := make([]string, 0, attrs.Len())
				for _, kv := range attrs.ToSlice() {
					keys = append(keys, string(kv.Key))
					assert.NotContains(t, kv.Value.AsString(), telemetryMarker)
				}
				assert.ElementsMatch(t, wantKeys, keys, "%s cannot export principal, labels, IDs, rule or input type", m.Name)
			}
			switch data := m.Data.(type) {
			case metricdata.Sum[int64]:
				for _, point := range data.DataPoints {
					checkAttributes(point.Attributes)
				}
			case metricdata.Gauge[float64]:
				for _, point := range data.DataPoints {
					checkAttributes(point.Attributes)
				}
			default:
				t.Errorf("unexpected aggregation type %T for %s", m.Data, m.Name)
			}
			out[m.Name] = m.Data
		}
	}
	return out
}

func attributeMap(set attribute.Set) map[string]string {
	out := map[string]string{}
	for _, kv := range set.ToSlice() {
		out[string(kv.Key)] = kv.Value.String()
	}
	return out
}

func TestConsumerTelemetryIsolation(t *testing.T) {
	c := captureTelemetry(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"p.rego": allowPolicy, "data.json": `{"governance":{"allowed":true}}`})
	start := func(consumer Consumer) ports.PolicySource {
		t.Helper()
		src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
			[]ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
		require.NoError(t, err)
		t.Cleanup(func() { src.Stop(context.Background()) })
		require.NoError(t, awaitReady(t, src, time.Second))
		return src
	}
	consumer := TokenExchangeConsumer
	exchange := start(consumer)
	consumer.EventPrefix = "changed"
	impersonation := start(ImpersonationConsumer)
	for _, src := range []ports.PolicySource{impersonation, exchange} {
		assert.Equal(t, ports.PolicyAllow, evaluate(t, src.Current()))
		s := src.(*source)
		s.telemetry.bundleDownload("policy", downloadSuccess, "")
		s.telemetry.bundleDownload("policy", downloadFailure, downloadTransport)
		s.telemetry.bundleDownload("policy", downloadFailure, downloadTransport)
		s.telemetry.tokenUnavailable("empty")
		s.telemetry.tokenUnavailable("empty")
		s.telemetry.revisionRejected(&rejection{reason: reasonDecisionAbsent, rule: "governed"}, "bad")
		s.telemetry.startupFailed("timeout", "governed", time.Second)
		s.telemetry.observeDownloadAge(func() map[string]time.Time { return map[string]time.Time{"policy": time.Now()} })
	}
	metrics := c.metrics(t)
	require.Len(t, metrics, 8)
	for _, prefix := range []string{"tokenexchange.impersonation_opa", "tokenexchange.token_exchange_opa"} {
		revisions := metrics[prefix+".revisions"].(metricdata.Sum[int64])
		require.Len(t, revisions.DataPoints, 2)
		for _, p := range revisions.DataPoints {
			assert.Equal(t, int64(1), p.Value)
			assert.Len(t, p.Attributes.ToSlice(), 2)
		}
		age := metrics[prefix+".revision_age"].(metricdata.Gauge[float64])
		require.Len(t, age.DataPoints, 1)
		assert.Empty(t, age.DataPoints[0].Attributes.ToSlice())
		for _, p := range metrics[prefix+".bundle_downloads"].(metricdata.Sum[int64]).DataPoints {
			assert.Len(t, p.Attributes.ToSlice(), 2)
			assert.Equal(t, "policy", attributeMap(p.Attributes)["bundle"])
		}
		for _, p := range metrics[prefix+".bundle_download_age"].(metricdata.Gauge[float64]).DataPoints {
			assert.Equal(t, map[string]string{"bundle": "policy"}, attributeMap(p.Attributes))
		}
	}
	spans := c.spans.Ended()
	require.Len(t, spans, 2)
	assert.Equal(t, "tokenexchange.impersonation.opa_evaluate", spans[0].Name())
	assert.Equal(t, "tokenexchange.token_exchange.opa_evaluate", spans[1].Name())
	assert.Equal(t, map[string]string{"token_exchange.authorization.action": "allow"}, attributeMap(attribute.NewSet(spans[1].Attributes()...)))
	logs := c.logs.String()
	for _, prefix := range []string{"oauth2_server.impersonation_policy", "token_exchange.policy"} {
		for _, event := range []string{"local_mode", "revision_admitted", "revision_rejected", "startup_failed", "bundle_download_failed", "token_unavailable"} {
			assert.Equal(t, 1, strings.Count(logs, `"event":"`+prefix+"."+event+`"`))
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if strings.HasPrefix(record["event"].(string), "token_exchange.policy.") {
			assert.NotContains(t, record, "rule")
			assert.NotContains(t, record, "rule_count")
		}
	}
	impersonationID, impersonationLabel := impersonation.Current().AdmissionID(), impersonation.Current().Label()
	exchangeID := exchange.Current().AdmissionID()
	assert.True(t, exchange.(*source).consider(t.Context(), candidateInput{
		modules: map[string]string{"/p.rego": allowPolicy}, data: governance(true), label: "policy=exchange-only",
	}))
	updated := c.metrics(t)
	assert.Equal(t, impersonationID, impersonation.Current().AdmissionID())
	assert.Equal(t, impersonationLabel, impersonation.Current().Label())
	assert.NotEqual(t, exchangeID, exchange.Current().AdmissionID())
	assert.Equal(t, revisionCounts(t, metrics, "tokenexchange.impersonation_opa"), revisionCounts(t, updated, "tokenexchange.impersonation_opa"))
	assert.Equal(t, downloadCounts(t, metrics, "tokenexchange.impersonation_opa"), downloadCounts(t, updated, "tokenexchange.impersonation_opa"))
	assert.Equal(t, int64(2), revisionCounts(t, updated, "tokenexchange.token_exchange_opa")["admitted/none"])
	assert.Equal(t, 1, strings.Count(c.logs.String(), `"event":"oauth2_server.impersonation_policy.revision_admitted"`))
	assert.Equal(t, 2, strings.Count(c.logs.String(), `"event":"token_exchange.policy.revision_admitted"`))
	exchange.Stop(context.Background())
	after := c.metrics(t)
	assert.NotContains(t, after, "tokenexchange.token_exchange_opa.revision_age")
	assert.NotContains(t, after, "tokenexchange.token_exchange_opa.bundle_download_age")
	assert.Contains(t, after, "tokenexchange.impersonation_opa.revision_age")
	assert.Contains(t, after, "tokenexchange.impersonation_opa.bundle_download_age")
}

func TestConsumerTokenPluginErrorContext(t *testing.T) {
	for _, tc := range []struct {
		consumer  Consumer
		errorText string
	}{
		{ImpersonationConsumer, "bundle token unavailable"},
		{TokenExchangeConsumer, "token_exchange.authorization.opa.plugins.aib_bearer_token_file.path: bundle token unavailable"},
	} {
		t.Run(tc.consumer.LogSubject, func(t *testing.T) {
			c := captureTelemetry(t)
			path := filepath.Join(t.TempDir(), "token")
			writeToken(t, path, " ")
			plugin := &tokenPlugin{cfg: tokenFileConfig{path: path, scheme: "Bearer"}, telemetry: newConsumerTelemetry(tc.consumer, c.logger())}
			req := httptest.NewRequest(http.MethodGet, "https://example.com/bundle?secret="+telemetryMarker, nil)
			err := plugin.Prepare(req)
			require.ErrorIs(t, err, errTokenUnavailable)
			require.EqualError(t, err, tc.errorText)
			assert.Empty(t, req.Header.Get("Authorization"))
			assert.NotContains(t, c.logs.String(), telemetryMarker)
			assert.Contains(t, c.logs.String(), `"event":"`+tc.consumer.EventPrefix+`.token_unavailable"`)
		})
	}
}

func TestEvaluationSpan(t *testing.T) {
	c := captureTelemetry(t)
	module := func(body string) map[string]string {
		return map[string]string{"/p.rego": "package company.impersonation\n\nimport rego.v1\n\n" + body + "\n"}
	}
	input := ports.PolicyInput{"type": "token_exchange", "context": map[string]any{
		"subject_token":    map[string]any{"sub": telemetryMarker, "private": map[string]any{"claim": telemetryMarker}},
		"client_assertion": map[string]any{"sub": telemetryMarker + "-caller"},
		"agent":            map[string]any{"labels": map[string]any{telemetryMarker: telemetryMarker}},
		"service":          map[string]any{"labels": map[string]any{telemetryMarker + "-service": telemetryMarker}},
		"credential":       telemetryMarker + "-credential",
	}}
	cases := map[string]struct {
		body      string
		ctx       func() context.Context
		action    string
		errorType string
		timeout   time.Duration
	}{
		"timeout":     {body: `result := {"action": "allow", "private": "` + telemetryMarker + `"}`, action: "error", errorType: "opa_evaluation_failed", timeout: time.Nanosecond},
		"allow":       {body: `result := {"action": "allow", "reasons": ["` + telemetryMarker + `"]}`, action: "allow"},
		"deny":        {body: `result := {"action": "deny"}`, action: "deny"},
		"invalid":     {body: `result := {"action": "approval_required"}`, action: "invalid", errorType: "opa_decision_invalid"},
		"error":       {body: `result := {"action": "allow"} if to_number(input.context.subject_token.sub) > 0`, action: "error", errorType: "opa_evaluation_failed"},
		"label error": {body: `result := {"action": "allow"} if to_number(input.context.agent.labels["` + telemetryMarker + `"]) > 0`, action: "error", errorType: "opa_evaluation_failed"},
		"canceled":    {body: `default result := {"action": "deny"}`, action: "canceled", ctx: func() context.Context { ctx, cancel := context.WithCancel(context.Background()); cancel(); return ctx }},
	}
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		for name, tc := range cases {
			t.Run(consumer.LogSubject+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				writeTree(t, dir, module(tc.body))
				ref := decision("governed-inventory", "company.impersonation", "result")
				ref.EvaluationTimeout = tc.timeout
				src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
					[]ports.PolicyDecisionRef{ref}, requireDecisions("governed-inventory"), consumer, c.logger())
				require.NoError(t, err)
				defer src.Stop(context.Background())
				rev := src.Current()
				require.NotNil(t, rev)
				ctx := context.Background()
				if tc.ctx != nil {
					ctx = tc.ctx()
				}
				before := len(c.spans.Ended())
				_, evalErr := rev.Evaluate(ctx, "governed-inventory", input)
				if evalErr != nil {
					assert.NotContains(t, evalErr.Error(), telemetryMarker)
				}
				assert.NotContains(t, c.logs.String(), telemetryMarker)
				assert.NotContains(t, fmt.Sprintf("%+v", c.metrics(t)), telemetryMarker)
				spans := c.spans.Ended()[before:]
				require.Len(t, spans, 1)
				span := spans[0]
				assert.Equal(t, expectedEvaluateSpan(consumer), span.Name())
				assert.Equal(t, trace.SpanKindInternal, span.SpanKind())
				attrs := attributeMap(attribute.NewSet(span.Attributes()...))
				if consumer.NameAttribute != "" {
					assert.Equal(t, "governed-inventory", attrs[consumer.NameAttribute])
				} else {
					assert.NotContains(t, attrs, "impersonation.rule")
				}
				assert.Equal(t, tc.action, attrs[consumer.ActionAttribute])
				if consumer.tokenExchange() {
					assert.Equal(t, "token_exchange", attrs["token_exchange.policy.input_type"])
				} else {
					assert.NotContains(t, attrs, "token_exchange.policy.input_type")
				}
				wantAttrs := map[string]string{consumer.ActionAttribute: tc.action}
				if consumer.NameAttribute != "" {
					wantAttrs[consumer.NameAttribute] = "governed-inventory"
				} else {
					wantAttrs["token_exchange.policy.input_type"] = "token_exchange"
				}
				if tc.errorType != "" {
					wantAttrs["error.type"] = tc.errorType
					assert.Equal(t, codes.Error, span.Status().Code)
				} else {
					assert.Equal(t, codes.Unset, span.Status().Code)
				}
				assert.Equal(t, wantAttrs, attrs)
				assert.NotContains(t, span.Status().Description, telemetryMarker)
				for key, value := range attrs {
					assert.NotContains(t, key, telemetryMarker)
					assert.NotContains(t, value, telemetryMarker)
					assert.NotContains(t, value, "local=")
				}
				assert.Empty(t, span.Events())
			})
		}
	}
}

func TestStartupAndRejectedSourcesNeverExportPolicyOrBootstrapValues(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		for _, tc := range []struct{ name, module string }{
			{"missing decision", "package other\nimport rego.v1\nvalue := \"" + telemetryMarker + "\"\n"},
			{"compile failure", "package company.impersonation\nimport rego.v1\nresult := undefined_function(\"" + telemetryMarker + "\")\n"},
			{"prohibited builtin", "package company.impersonation\nimport rego.v1\nresult := http.send({\"method\": \"GET\", \"url\": \"https://example.com/" + telemetryMarker + "\"})\n"},
		} {
			t.Run(consumer.LogSubject+"/"+tc.name, func(t *testing.T) {
				c := captureTelemetry(t)
				dir := t.TempDir()
				writeTree(t, dir, map[string]string{"p.rego": tc.module, "data.json": `{"private":"` + telemetryMarker + `"}`})
				src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
					[]ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
				require.Error(t, err, "invalid local revisions fail before the application can bind")
				assert.Nil(t, src)
				assert.NotContains(t, err.Error(), telemetryMarker)
				assert.Contains(t, c.logs.String(), consumer.EventPrefix+".revision_rejected")
				assert.Contains(t, c.logs.String(), consumer.EventPrefix+".startup_failed")
				assert.NotContains(t, c.logs.String(), telemetryMarker)
				assert.NotContains(t, fmt.Sprintf("%+v", c.metrics(t)), telemetryMarker)
				assert.Empty(t, c.spans.Ended(), "compilation/startup must not export native OPA errors as spans")
			})
		}
		t.Run(consumer.LogSubject+"/bootstrap", func(t *testing.T) {
			c := captureTelemetry(t)
			path := writeBootstrapFile(t, t.TempDir(), minimalBootstrap+"decision_logs: {console: true, marker: "+telemetryMarker+"}\n")
			src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: path}},
				[]ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
			require.Error(t, err)
			assert.Nil(t, src)
			assert.NotContains(t, err.Error(), telemetryMarker)
			assert.Contains(t, c.logs.String(), consumer.EventPrefix+".startup_failed")
			assert.NotContains(t, c.logs.String(), telemetryMarker)
			assert.NotContains(t, fmt.Sprintf("%+v", c.metrics(t)), telemetryMarker)
			assert.Empty(t, c.spans.Ended())
		})
	}
}

func TestEvaluationSpanInputTypeAllowlist(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			c := captureTelemetry(t)
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"p.rego": allowPolicy})
			src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
				[]ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
			require.NoError(t, err)
			defer src.Stop(context.Background())
			rev := src.Current()
			require.NotNil(t, rev)
			for _, tc := range []struct {
				name  string
				input ports.PolicyInput
				want  string
			}{
				{"exchange", ports.PolicyInput{"type": "token_exchange"}, "token_exchange"},
				{"tool approval", ports.PolicyInput{"type": "tool_approval"}, "tool_approval"},
				{"former approval type", ports.PolicyInput{"type": "approval"}, ""},
				{"absent", nil, ""},
				{"unknown", ports.PolicyInput{"type": telemetryMarker}, ""},
				{"non-string", ports.PolicyInput{"type": []any{telemetryMarker}}, ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					before := len(c.spans.Ended())
					_, err := rev.Evaluate(t.Context(), "governed", tc.input)
					require.NoError(t, err)
					spans := c.spans.Ended()[before:]
					require.Len(t, spans, 1)
					attrs := attributeMap(attribute.NewSet(spans[0].Attributes()...))
					if consumer.tokenExchange() && tc.want != "" {
						assert.Equal(t, tc.want, attrs["token_exchange.policy.input_type"])
					} else {
						assert.NotContains(t, attrs, "token_exchange.policy.input_type")
					}
					assert.NotContains(t, fmt.Sprint(attrs), telemetryMarker)
				})
			}
		})
	}
}

func TestRevisionMetricsAndLogs(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			c := captureTelemetry(t)
			server := newBundleServer(t)
			server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
			src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{
				ConfigFile: server.bootstrap(t, "    credentials:\n      bearer: {token: "+telemetryMarker+"}\n", "impersonation"),
			}}, []ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
			require.NoError(t, err)
			defer src.Stop(context.Background())
			require.NoError(t, awaitReady(t, src, 10*time.Second))

			server.publish(t, "impersonation", "r2", map[string]string{"/p.rego": "package company.impersonation\n\nimport rego.v1\n\nx := http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"})\n"}, nil)
			require.Eventually(t, func() bool { return strings.Contains(c.logs.String(), "revision_rejected") }, 10*time.Second, 50*time.Millisecond)
			server.set(func(s *bundleServer) { s.failing = true })
			require.Eventually(t, func() bool { return strings.Contains(c.logs.String(), "bundle_download_failed") }, 10*time.Second, 50*time.Millisecond)

			_, err = src.Current().Evaluate(context.Background(), "governed", ports.PolicyInput{
				"context": map[string]any{"agent": map[string]any{"labels": map[string]any{telemetryMarker: telemetryMarker}}},
			})
			require.NoError(t, err)
			metrics := c.metrics(t)
			revisions := metrics[expectedMetricPrefix(consumer)+".revisions"].(metricdata.Sum[int64])
			seen := map[string]bool{}
			for _, point := range revisions.DataPoints {
				attrs := attributeMap(point.Attributes)
				assert.Len(t, attrs, 2, "outcome and reason only")
				seen[attrs["outcome"]+"/"+attrs["reason"]] = true
			}
			assert.True(t, seen["admitted/none"])
			assert.True(t, seen["rejected/prohibited_builtin"])

			age := metrics[expectedMetricPrefix(consumer)+".revision_age"].(metricdata.Gauge[float64])
			require.Len(t, age.DataPoints, 1)
			assert.Empty(t, age.DataPoints[0].Attributes.ToSlice())
			assert.GreaterOrEqual(t, age.DataPoints[0].Value, 0.0)

			downloads := metrics[expectedMetricPrefix(consumer)+".bundle_downloads"].(metricdata.Sum[int64])
			outcomes := map[string]bool{}
			for _, point := range downloads.DataPoints {
				attrs := attributeMap(point.Attributes)
				assert.Equal(t, "impersonation", attrs["bundle"])
				assert.Len(t, attrs, 2, "bundle and outcome only")
				outcomes[attrs["outcome"]] = true
			}
			assert.True(t, outcomes["success"])
			assert.True(t, outcomes["failure"])

			first := metrics[expectedMetricPrefix(consumer)+".bundle_download_age"].(metricdata.Gauge[float64]).DataPoints[0].Value
			time.Sleep(1200 * time.Millisecond)
			second := c.metrics(t)[expectedMetricPrefix(consumer)+".bundle_download_age"].(metricdata.Gauge[float64]).DataPoints[0].Value
			assert.Greater(t, second, first, "the download age grows while downloads fail")

			logs := c.logs.String()
			assert.NotContains(t, logs, telemetryMarker)
			assert.NotContains(t, logs, server.URL)
			assert.Equal(t, 1, strings.Count(logs, "bundle_download_failed"), "rate-limited per bundle")
			for _, point := range revisions.DataPoints {
				for _, kv := range point.Attributes.ToSlice() {
					assert.NotContains(t, kv.Value.String(), "impersonation=r")
					assert.NotContains(t, kv.Value.String(), src.Current().AdmissionID())
				}
			}

			src.Stop(context.Background())
			assert.NotContains(t, c.metrics(t), expectedMetricPrefix(consumer)+".revision_age", "gauge callbacks are unregistered on stop")
		})
	}
}

func TestStartupBeforeEveryBundleActivatesIsNotARejectedRevision(t *testing.T) {
	c := captureTelemetry(t)
	server := newBundleServer(t)
	server.publish(t, "governance", "g1", map[string]string{"/p.rego": allowPolicy}, governance(true), "company", "governance")
	server.publish(t, "lookup", "l1", map[string]string{"/lookup.rego": "package lookup\n\nimport rego.v1\n\nx := 1\n"}, nil, "lookup")
	src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{
		ConfigFile: server.bootstrap(t, "", "governance", "lookup"),
	}}, []ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), ImpersonationConsumer, c.logger())
	require.NoError(t, err)
	defer src.Stop(context.Background())
	require.NoError(t, awaitReady(t, src, 10*time.Second))
	assert.Equal(t, "governance=g1,lookup=l1", src.Current().Label())

	assert.NotContains(t, c.logs.String(), "revision_rejected")
	revisions := c.metrics(t)["tokenexchange.impersonation_opa.revisions"].(metricdata.Sum[int64])
	for _, point := range revisions.DataPoints {
		assert.Equal(t, "admitted", attributeMap(point.Attributes)["outcome"])
	}
}

func expectedEvaluateSpan(consumer Consumer) string {
	if consumer.tokenExchange() {
		return "tokenexchange.token_exchange.opa_evaluate"
	}
	return "tokenexchange.impersonation.opa_evaluate"
}

func expectedMetricPrefix(consumer Consumer) string {
	if consumer.tokenExchange() {
		return "tokenexchange.token_exchange_opa"
	}
	return "tokenexchange.impersonation_opa"
}
