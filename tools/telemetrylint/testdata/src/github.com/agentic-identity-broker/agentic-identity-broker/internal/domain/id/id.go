// Package id is a minimal stub of the broker's typed principal for analyzer tests.
package id

import (
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
)

type Principal string

func (p Principal) String() string { return string(p) }

func (p Principal) IsZero() bool { return p == "" }

func (p Principal) LogValue() slog.Value { return slog.StringValue(string(p)) }

func (p Principal) SpanAttribute(key string) attribute.KeyValue {
	return attribute.String(key, string(p))
}
