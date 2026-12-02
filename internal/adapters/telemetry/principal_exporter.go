package telemetry

import (
	"context"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// principalSpanKeySuffix marks the span attribute keys that are reserved for principals
// (coding-standards/OPENTELEMETRY.md section 4.3). Broker code sets them with
// id.Principal.SpanAttribute. ExtProc sets them with the raw principal from the broker.
const principalSpanKeySuffix = ".principal"

// principalSpanExporter renders the value of each reserved principal key through the principal
// policy before it passes the spans to the next exporter. It is the only component that renders
// a principal on a span. Span names, events and status descriptions must not hold a principal,
// because it does not see them.
type principalSpanExporter struct {
	sdktrace.SpanExporter
	policy func(string) string
}

func newPrincipalSpanExporter(next sdktrace.SpanExporter, policy func(string) string) sdktrace.SpanExporter {
	return &principalSpanExporter{SpanExporter: next, policy: policy}
}

// ExportSpans passes spans whose principals the policy leaves unchanged as they are, so the
// identity policy costs no copy.
func (e *principalSpanExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	var exported []sdktrace.ReadOnlySpan
	for i, span := range spans {
		rendered, changed := e.renderSpan(span)
		if !changed {
			continue
		}
		if exported == nil {
			exported = slices.Clone(spans)
		}
		exported[i] = rendered
	}
	if exported == nil {
		exported = spans
	}
	return e.SpanExporter.ExportSpans(ctx, exported)
}

// renderSpan returns the span with the value of each reserved principal key rendered through the
// policy, and whether a value changed.
func (e *principalSpanExporter) renderSpan(span sdktrace.ReadOnlySpan) (sdktrace.ReadOnlySpan, bool) {
	original := span.Attributes()
	var attributes []attribute.KeyValue
	for i, kv := range original {
		if kv.Value.Type() != attribute.STRING || !strings.HasSuffix(string(kv.Key), principalSpanKeySuffix) {
			continue
		}
		value := e.policy(kv.Value.AsString())
		if value == kv.Value.AsString() {
			continue
		}
		if attributes == nil {
			attributes = append([]attribute.KeyValue(nil), original...)
		}
		attributes[i] = attribute.KeyValue{Key: kv.Key, Value: attribute.StringValue(value)}
	}
	if attributes == nil {
		return span, false
	}
	return renderedSpan{ReadOnlySpan: span, attributes: attributes}, true
}

// renderedSpan is a span whose principal attributes the policy has rendered.
type renderedSpan struct {
	sdktrace.ReadOnlySpan
	attributes []attribute.KeyValue
}

func (s renderedSpan) Attributes() []attribute.KeyValue {
	return s.attributes
}
