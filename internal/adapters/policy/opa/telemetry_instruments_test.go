package opa

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type instrumentMetadata struct {
	kind, unit, description string
}

func consumerInstrumentMetadata(consumer Consumer) map[string]instrumentMetadata {
	subject := "impersonation"
	if consumer.ConfigField == "token_exchange.authorization.opa" {
		subject = "token exchange"
	}
	return map[string]instrumentMetadata{
		expectedMetricPrefix(consumer) + ".revisions":           {"counter", "{revision}", "Candidate " + subject + " policy revisions by outcome and reason"},
		expectedMetricPrefix(consumer) + ".bundle_downloads":    {"counter", "{download}", strings.ToUpper(subject[:1]) + subject[1:] + " policy bundle download attempts by bundle and outcome"},
		expectedMetricPrefix(consumer) + ".revision_age":        {"gauge", "s", "Seconds since the active " + subject + " policy revision was admitted"},
		expectedMetricPrefix(consumer) + ".bundle_download_age": {"gauge", "s", "Seconds since each " + subject + " policy bundle was last downloaded successfully"},
	}
}

type faultMeterProvider struct {
	metric.MeterProvider
	meter *faultMeter
}

func (p faultMeterProvider) Meter(name string, opts ...metric.MeterOption) metric.Meter {
	p.meter.scopes = append(p.meter.scopes, name)
	return p.meter
}

type faultMeter struct {
	metric.Meter
	fail           string
	scopes         []string
	created        map[string][]instrumentMetadata
	gauges         map[metric.Observable]string
	callbacks      map[string]int
	unregistered   map[string]int
	unregisterFail bool
}

func (m *faultMeter) Int64Counter(name string, opts ...metric.Int64CounterOption) (metric.Int64Counter, error) {
	cfg := metric.NewInt64CounterConfig(opts...)
	m.created[name] = append(m.created[name], instrumentMetadata{"counter", cfg.Unit(), cfg.Description()})
	instrument, err := m.Meter.Int64Counter(name, opts...)
	if m.fail == name {
		return instrument, errors.New(telemetryMarker + " https://example.com/?credential=" + telemetryMarker)
	}
	return instrument, err
}

func (m *faultMeter) Float64ObservableGauge(name string, opts ...metric.Float64ObservableGaugeOption) (metric.Float64ObservableGauge, error) {
	cfg := metric.NewFloat64ObservableGaugeConfig(opts...)
	m.created[name] = append(m.created[name], instrumentMetadata{"gauge", cfg.Unit(), cfg.Description()})
	instrument, err := m.Meter.Float64ObservableGauge(name, opts...)
	m.gauges[instrument] = name
	if m.fail == name {
		return instrument, errors.New(telemetryMarker)
	}
	return instrument, err
}

func (m *faultMeter) RegisterCallback(callback metric.Callback, instruments ...metric.Observable) (metric.Registration, error) {
	name := m.gauges[instruments[0]]
	m.callbacks[name]++
	if m.fail == name+".callback" {
		return nil, errors.New(telemetryMarker)
	}
	registration, err := m.Meter.RegisterCallback(callback, instruments...)
	return &faultRegistration{Registration: registration, meter: m, name: name}, err
}

type faultRegistration struct {
	metric.Registration
	meter *faultMeter
	name  string
}

func (r *faultRegistration) Unregister() error {
	r.meter.unregistered[r.name]++
	err := r.Registration.Unregister()
	if r.meter.unregisterFail {
		return errors.New(telemetryMarker)
	}
	return err
}

func TestConsumerInstrumentFailuresDoNotAffectStartupOrAuthorization(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		for _, failure := range []string{"", ".revisions", ".bundle_downloads", ".revision_age", ".bundle_download_age", ".revision_age.callback", ".bundle_download_age.callback", ".unregister"} {
			t.Run(consumer.LogSubject+"/"+failure, func(t *testing.T) {
				c := captureTelemetry(t)
				provider := otel.GetMeterProvider()
				m := &faultMeter{Meter: provider.Meter("tokenexchange"), created: map[string][]instrumentMetadata{},
					gauges: map[metric.Observable]string{}, callbacks: map[string]int{}, unregistered: map[string]int{},
					unregisterFail: failure == ".unregister"}
				if failure != "" {
					m.fail = expectedMetricPrefix(consumer) + failure
				}
				otel.SetMeterProvider(faultMeterProvider{MeterProvider: provider, meter: m})
				server := newBundleServer(t)
				server.publish(t, "policy", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
				src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: server.bootstrap(t, "", "policy")}},
					[]ports.PolicyDecisionRef{governedDecision}, requireDecisions("governed"), consumer, c.logger())
				require.NoError(t, err)
				t.Cleanup(func() { src.Stop(context.Background()) })
				require.NoError(t, awaitReady(t, src, 10*time.Second))
				require.Eventually(t, func() bool {
					return len(src.(*source).downloadAges()) == 1
				}, 10*time.Second, time.Millisecond, "bundle status notification can follow revision readiness")
				for range 2 {
					assert.Equal(t, ports.PolicyAllow, evaluate(t, src.Current()))
				}
				wantMetadata := consumerInstrumentMetadata(consumer)
				require.Len(t, m.created, 4)
				for name, want := range wantMetadata {
					assert.Equal(t, []instrumentMetadata{want}, m.created[name], "construct each instrument exactly once")
				}
				assert.Equal(t, []string{"tokenexchange", "tokenexchange", "tokenexchange"}, m.scopes)
				for _, suffix := range []string{".revision_age", ".bundle_download_age"} {
					name := expectedMetricPrefix(consumer) + suffix
					if failure == suffix {
						assert.Zero(t, m.callbacks[name], "do not register a failed gauge")
					} else {
						assert.Equal(t, 1, m.callbacks[name])
					}
				}
				before := c.metrics(t)
				for _, suffix := range []string{".revision_age", ".bundle_download_age"} {
					if failure == suffix || failure == suffix+".callback" {
						assert.NotContains(t, before, expectedMetricPrefix(consumer)+suffix)
					} else {
						assert.Contains(t, before, expectedMetricPrefix(consumer)+suffix)
					}
				}
				src.Stop(context.Background())
				src.Stop(context.Background())
				for _, suffix := range []string{".revision_age", ".bundle_download_age"} {
					name := expectedMetricPrefix(consumer) + suffix
					if failure == suffix || failure == suffix+".callback" {
						assert.Zero(t, m.unregistered[name])
					} else {
						assert.Equal(t, 1, m.unregistered[name], "unregister every successful callback exactly once, including after an unregister error")
					}
				}
				after := c.metrics(t)
				assert.NotContains(t, after, expectedMetricPrefix(consumer)+".revision_age")
				assert.NotContains(t, after, expectedMetricPrefix(consumer)+".bundle_download_age")
				warnings := 0
				for _, record := range telemetryLogRecords(t, c.logs.String()) {
					if record["error_kind"] == "instrument_creation" {
						warnings++
						assert.Equal(t, "WARN", record["level"])
						assert.Len(t, record, 4, "instrument diagnostics contain only time, level, message and bounded error kind")
					}
				}
				wantWarnings := 1
				if failure == "" || failure == ".unregister" {
					wantWarnings = 0
				}
				assert.Equal(t, wantWarnings, warnings, "log each constructor or registration error once, not on evaluation/export/stop")
				assert.NotContains(t, c.logs.String(), telemetryMarker)
				assert.NotContains(t, c.logs.String(), "example.com")
				assert.NotContains(t, c.logs.String(), "startup_failed")
			})
		}
	}
}

func telemetryLogRecords(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func assertInstrumentMetadata(t *testing.T, m metricdata.Metrics) {
	t.Helper()
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		if want, ok := consumerInstrumentMetadata(consumer)[m.Name]; ok {
			assert.Equal(t, want.unit, m.Unit, m.Name)
			assert.Equal(t, want.description, m.Description, m.Name)
			if want.kind == "counter" {
				data, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok, "%s must be an Int64 counter, got %T", m.Name, m.Data)
				assert.True(t, data.IsMonotonic)
				assert.Equal(t, metricdata.CumulativeTemporality, data.Temporality)
			} else {
				assert.IsType(t, metricdata.Gauge[float64]{}, m.Data, m.Name)
			}
			return
		}
	}
	t.Errorf("unexpected instrument %s", m.Name)
}
