package opa

import (
	"context"
	"fmt"
	"testing"
	"time"

	bundleplugin "github.com/open-policy-agent/opa/v1/plugins/bundle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestConsumerRevisionAndDownloadAgeLifecycle(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			c := captureTelemetry(t)
			s := &source{decisions: []ports.PolicyDecisionRef{governedDecision}, admit: requireDecisions("governed"),
				telemetry: newConsumerTelemetry(consumer, c.logger()), instance: "age-lifecycle", admitted: make(chan struct{}),
				lastRequest: map[string]time.Time{}, lastDownload: map[string]time.Time{}}
			s.telemetry.observeRevisionAge(func() (time.Time, bool) {
				if rev := s.current.Load(); rev != nil {
					return rev.admittedAt, true
				}
				return time.Time{}, false
			})
			s.telemetry.observeDownloadAge(s.downloadAges)
			t.Cleanup(func() { s.Stop(context.Background()) })
			valid := candidateInput{modules: map[string]string{"/p.rego": allowPolicy}, data: governance(true),
				label: "policy=", configured: []string{"policy", "lookup"}, activated: []string{"policy", "lookup"}}
			incomplete := valid
			incomplete.activated = []string{"policy"}
			require.False(t, s.consider(t.Context(), incomplete))
			initial := c.metrics(t)
			assert.NotContains(t, initial, expectedMetricPrefix(consumer)+".revision_age")
			assert.NotContains(t, initial, expectedMetricPrefix(consumer)+".bundle_download_age")
			assert.NotContains(t, initial, expectedMetricPrefix(consumer)+".revisions", "initial incomplete bundles wait without a rejected count")
			assert.Empty(t, c.logs.String())

			require.True(t, s.consider(t.Context(), valid))
			held := s.Current()
			// Use historical admission/download instants without slowing the suite by a minute.
			s.current.Load().admittedAt = time.Now().Add(-time.Minute)
			downloaded := time.Now().Add(-2 * time.Minute)
			s.onBundleStatus(bundleplugin.Status{Name: "policy", LastRequest: downloaded, LastSuccessfulDownload: downloaded})
			first := c.metrics(t)
			firstRevisionAge := gaugeValues(t, first, expectedMetricPrefix(consumer)+".revision_age")[""]
			firstDownloadAge := gaugeValues(t, first, expectedMetricPrefix(consumer)+".bundle_download_age")["policy"]
			assert.GreaterOrEqual(t, firstRevisionAge, 60.0)
			assert.GreaterOrEqual(t, firstDownloadAge, 120.0)
			assert.Equal(t, map[string]float64{"policy": firstDownloadAge}, gaugeValues(t, first, expectedMetricPrefix(consumer)+".bundle_download_age"), "omit bundles without a successful download")

			for _, tc := range []struct {
				reason revisionReason
				value  string
				change func(*candidateInput)
			}{
				{reasonCompileFailed, "compile_failed", func(in *candidateInput) {
					in.modules = map[string]string{"/p.rego": "package company.impersonation\nimport rego.v1\nresult := undefined_function(\"" + telemetryMarker + "\")\n"}
				}},
				{reasonProhibitedBuiltin, "prohibited_builtin", func(in *candidateInput) {
					in.modules = map[string]string{"/p.rego": "package company.impersonation\nimport rego.v1\nresult := http.send({\"method\":\"GET\",\"url\":\"https://example.com/" + telemetryMarker + "\"})\n"}
				}},
				{reasonDecisionAbsent, "decision_absent", func(in *candidateInput) {
					in.modules = map[string]string{"/p.rego": "package unrelated\nimport rego.v1\nvalue := \"" + telemetryMarker + "\"\n"}
				}},
				{reasonSnapshotFailed, "snapshot_failed", func(in *candidateInput) {
					in.data = map[string]any{"private": func() string { return telemetryMarker }}
				}},
				{reasonBundlesIncomplete, "bundles_incomplete", func(in *candidateInput) { in.activated = []string{"policy"} }},
			} {
				t.Run(tc.value, func(t *testing.T) {
					candidate := valid
					tc.change(&candidate)
					assert.Equal(t, tc.value, string(tc.reason))
					require.False(t, s.consider(t.Context(), candidate))
					assert.Equal(t, tc.reason, s.lastRejection.reason)
					assert.Same(t, held, s.Current())
					assert.Equal(t, ports.PolicyAllow, evaluate(t, s.Current()), "no revision-age authorization cutoff")
				})
			}
			s.onBundleStatus(bundleplugin.Status{Name: "policy", LastRequest: downloaded.Add(time.Minute), LastSuccessfulDownload: downloaded, Code: "download_error", HTTPCode: "503 " + telemetryMarker, Message: telemetryMarker})
			s.onBundleStatus(bundleplugin.Status{Name: "never-downloaded", LastRequest: downloaded.Add(time.Minute), Code: "download_error", Message: telemetryMarker})
			failed := c.metrics(t)
			assert.Greater(t, gaugeValues(t, failed, expectedMetricPrefix(consumer)+".revision_age")[""], firstRevisionAge, "rejection retains and ages the active revision")
			assert.Greater(t, gaugeValues(t, failed, expectedMetricPrefix(consumer)+".bundle_download_age")["policy"], firstDownloadAge, "download failure does not reset age")
			assert.NotContains(t, gaugeValues(t, failed, expectedMetricPrefix(consumer)+".bundle_download_age"), "never-downloaded")
			assert.Equal(t, map[string]int64{
				"admitted/none": 1, "rejected/compile_failed": 1, "rejected/prohibited_builtin": 1,
				"rejected/decision_absent": 1, "rejected/snapshot_failed": 1, "rejected/bundles_incomplete": 1,
			}, revisionCounts(t, failed, expectedMetricPrefix(consumer)))
			rejectedLogs := 0
			for _, record := range telemetryLogRecords(t, c.logs.String()) {
				if record["event"] != consumer.EventPrefix+".revision_rejected" {
					continue
				}
				rejectedLogs++
				assert.Equal(t, "WARN", record["level"])
				assert.Equal(t, record["reason"], record["error_kind"])
				assert.NotContains(t, record, "policy_admission_id")
				if record["reason"] == "prohibited_builtin" {
					assert.Equal(t, "http.send", record["builtin"])
				} else {
					assert.NotContains(t, record, "builtin")
				}
				if consumer.NameAttribute == "" {
					assert.NotContains(t, record, "rule")
				}
			}
			assert.Equal(t, 5, rejectedLogs, "each rejected candidate logs exactly once")

			require.True(t, s.consider(t.Context(), valid))
			assert.Equal(t, held.Label(), s.Current().Label())
			assert.NotEqual(t, held.AdmissionID(), s.Current().AdmissionID(), "an unchanged empty manifest label still admits a new revision")
			resetAt := time.Now()
			success := bundleplugin.Status{Name: "policy", LastRequest: resetAt, LastSuccessfulDownload: resetAt}
			s.onBundleStatus(success)
			s.onBundleStatus(success)
			s.onBundleStatus(bundleplugin.Status{Name: "policy", LastRequest: downloaded, LastSuccessfulDownload: downloaded})
			s.onBundleStatus(bundleplugin.Status{Name: "policy"})
			reset := c.metrics(t)
			assert.Less(t, gaugeValues(t, reset, expectedMetricPrefix(consumer)+".revision_age")[""], firstRevisionAge)
			assert.Less(t, gaugeValues(t, reset, expectedMetricPrefix(consumer)+".bundle_download_age")["policy"], firstDownloadAge)
			counts := downloadCounts(t, reset, expectedMetricPrefix(consumer))
			assert.Equal(t, map[string]int64{"policy/success": 2, "policy/failure": 1, "never-downloaded/failure": 1}, counts, "count unchanged successful downloads, but not repeated, older or incomplete status notifications")
			assert.NotContains(t, c.logs.String(), telemetryMarker)
			assert.NotContains(t, fmt.Sprint(reset), telemetryMarker)
			s.Stop(context.Background())
			afterClose := c.metrics(t)
			assert.NotContains(t, afterClose, expectedMetricPrefix(consumer)+".revision_age")
			assert.NotContains(t, afterClose, expectedMetricPrefix(consumer)+".bundle_download_age")
		})
	}
}

func gaugeValues(t *testing.T, metrics map[string]metricdata.Aggregation, name string) map[string]float64 {
	t.Helper()
	data, ok := metrics[name].(metricdata.Gauge[float64])
	require.True(t, ok, "%s must be a Float64 observable gauge", name)
	values := map[string]float64{}
	for _, point := range data.DataPoints {
		values[attributeMap(point.Attributes)["bundle"]] = point.Value
	}
	return values
}

func revisionCounts(t *testing.T, metrics map[string]metricdata.Aggregation, prefix string) map[string]int64 {
	t.Helper()
	data, ok := metrics[prefix+".revisions"].(metricdata.Sum[int64])
	require.True(t, ok)
	counts := map[string]int64{}
	for _, point := range data.DataPoints {
		attrs := attributeMap(point.Attributes)
		counts[attrs["outcome"]+"/"+attrs["reason"]] = point.Value
	}
	return counts
}

func downloadCounts(t *testing.T, metrics map[string]metricdata.Aggregation, prefix string) map[string]int64 {
	t.Helper()
	data, ok := metrics[prefix+".bundle_downloads"].(metricdata.Sum[int64])
	require.True(t, ok)
	counts := map[string]int64{}
	for _, point := range data.DataPoints {
		attrs := attributeMap(point.Attributes)
		counts[attrs["bundle"]+"/"+attrs["outcome"]] = point.Value
	}
	return counts
}

func TestConsumerLifecycleLogEnumsAndRateLimits(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			c := captureTelemetry(t)
			telemetry := newConsumerTelemetry(consumer, c.logger())
			t.Cleanup(telemetry.close)
			for _, reason := range []string{"timeout", "bootstrap_invalid", "local_bundle_invalid"} {
				telemetry.startupFailed(reason, "governed", time.Second)
			}
			for _, reason := range []string{"unreadable", "file_too_large", "empty"} {
				telemetry.tokenUnavailable(reason)
				for _, suppressed := range []string{"unreadable", "file_too_large", "empty"} {
					telemetry.tokenUnavailable(suppressed)
				}
				telemetry.mu.Lock()
				telemetry.lastLog["token"] = time.Now().Add(-logRateInterval - time.Second)
				telemetry.mu.Unlock()
			}
			for _, kind := range []downloadErrorKind{downloadHTTPStatus, downloadTransport, downloadInvalidBundle} {
				for _, bundle := range []string{"policy", "lookup"} {
					telemetry.bundleDownload(bundle, downloadFailure, kind)
					telemetry.bundleDownload(bundle, downloadFailure, downloadTransport)
				}
				telemetry.mu.Lock()
				for _, bundle := range []string{"policy", "lookup"} {
					telemetry.lastLog["download:"+bundle] = time.Now().Add(-logRateInterval - time.Second)
				}
				telemetry.mu.Unlock()
			}
			startups, tokens, downloads := map[string]int{}, map[string]int{}, map[string]int{}
			for _, record := range telemetryLogRecords(t, c.logs.String()) {
				switch record["event"] {
				case consumer.EventPrefix + ".startup_failed":
					startups[record["reason"].(string)]++
					assert.Equal(t, "ERROR", record["level"])
					assert.Equal(t, float64(1000), record["duration_ms"])
					if consumer.NameAttribute != "" {
						assert.Equal(t, "governed", record["rule"])
					} else {
						assert.NotContains(t, record, "rule")
					}
				case consumer.EventPrefix + ".token_unavailable":
					tokens[record["reason"].(string)]++
					assert.Equal(t, "WARN", record["level"])
				case consumer.EventPrefix + ".bundle_download_failed":
					downloads[record["bundle"].(string)+"/"+record["error_kind"].(string)]++
					assert.Equal(t, "WARN", record["level"])
				default:
					t.Errorf("unexpected lifecycle event %v", record["event"])
				}
			}
			assert.Equal(t, map[string]int{"timeout": 1, "bootstrap_invalid": 1, "local_bundle_invalid": 1}, startups)
			assert.Equal(t, map[string]int{"unreadable": 1, "file_too_large": 1, "empty": 1}, tokens, "one token warning per engine per interval, irrespective of reason")
			assert.Equal(t, map[string]int{"policy/http_status": 1, "policy/transport": 1, "policy/invalid_bundle": 1, "lookup/http_status": 1, "lookup/transport": 1, "lookup/invalid_bundle": 1}, downloads, "one warning per bundle per interval, irrespective of kind")
			assert.Equal(t, map[string]int64{"policy/failure": 6, "lookup/failure": 6}, downloadCounts(t, c.metrics(t), expectedMetricPrefix(consumer)), "rate limits apply to logs, not counters")
			assert.NotContains(t, c.logs.String(), telemetryMarker)
		})
	}
}
