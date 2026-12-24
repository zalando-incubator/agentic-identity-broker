package ports

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

type policyInputLogExporter struct{ records []sdklog.Record }

func (e *policyInputLogExporter) Export(_ context.Context, records []sdklog.Record) error {
	for _, record := range records {
		e.records = append(e.records, record.Clone())
	}
	return nil
}
func (*policyInputLogExporter) Shutdown(context.Context) error   { return nil }
func (*policyInputLogExporter) ForceFlush(context.Context) error { return nil }

func TestPolicyInputRendersOnlyARedactedConstant(t *testing.T) {
	const marker = "SYNTHETIC-CLAIM-7f3a"
	populated := PolicyInput{
		"context": map[string]any{
			"subject_token": map[string]any{"sub": marker, "email": marker + "@example.com"},
			"agent":         map[string]any{"labels": map[string]any{marker: marker}},
		},
		"attributes": map[string]any{"request": map[string]any{"http": map[string]any{"headers": map[string]any{"x-tenant": marker}}}},
	}
	inputs := map[string]PolicyInput{
		"nil":       nil,
		"empty":     {},
		"populated": populated,
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			var asAny any = input
			_, isValuer := any(&input).(slog.LogValuer)
			_, isStringer := asAny.(fmt.Stringer)
			_, isGoStringer := asAny.(fmt.GoStringer)
			assert.True(t, isValuer && isStringer && isGoStringer)

			pointer := &input
			for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
				for _, value := range []any{input, pointer} {
					rendered := fmt.Sprintf(format, value)
					assert.NotContains(t, rendered, marker, format)
					assert.Equal(t, "[REDACTED]", rendered, format)
				}
			}

			for _, handler := range []func(*bytes.Buffer) slog.Handler{
				func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
				func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			} {
				var buf bytes.Buffer
				slog.New(handler(&buf)).InfoContext(context.Background(), "evaluate", slog.Any("input", input), slog.Any("pointer", pointer))
				assert.NotContains(t, buf.String(), marker)
				assert.Contains(t, buf.String(), "[REDACTED]")
			}

			exporter := &policyInputLogExporter{}
			provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter)))
			slog.New(otelslog.NewHandler("policy-input-test", otelslog.WithLoggerProvider(provider))).InfoContext(context.Background(), "evaluate", slog.Any("input", input), slog.Any("pointer", pointer))
			require.Len(t, exporter.records, 1)
			attributes := map[string]string{}
			exporter.records[0].WalkAttributes(func(kv attribute.KeyValue) bool {
				attributes[string(kv.Key)] = kv.Value.String()
				return true
			})
			assert.Equal(t, map[string]string{"input": "[REDACTED]", "pointer": "[REDACTED]"}, attributes, "the OpenTelemetry log bridge must export only the constant")
		})
	}

	t.Run("nil pointer", func(t *testing.T) {
		var input *PolicyInput
		for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
			assert.Equal(t, "[REDACTED]", fmt.Sprintf(format, input), format)
		}
		// LogValue has a value receiver so that values passed by value stay redacted for every
		// handler. A nil pointer holds no claims; slog recovers its method-wrapper panic.
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).InfoContext(context.Background(), "evaluate", slog.Any("input", input))
		var record map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &record))
		assert.IsType(t, "", record["input"])
		buf.Reset()
		slog.New(slog.NewTextHandler(&buf, nil)).InfoContext(context.Background(), "evaluate", slog.Any("input", input))
		assert.Contains(t, buf.String(), "input=")
	})

	encoded, err := json.Marshal(populated)
	require.NoError(t, err)
	assert.JSONEq(t, `"[REDACTED]"`, string(encoded))
	full, err := json.Marshal(map[string]any(populated))
	require.NoError(t, err)
	assert.Contains(t, string(full), marker, "the explicit policy document retains full evaluation semantics")

	assert.Equal(t, marker, populated["context"].(map[string]any)["subject_token"].(map[string]any)["sub"],
		"evaluation still receives the full typed document")
}
