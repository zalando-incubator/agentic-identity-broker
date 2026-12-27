// Package id is a minimal stub of the broker's typed principal for analyzer tests.
package id

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
)

type Principal string

func (p Principal) String() string { return string(p) }

func (p Principal) IsZero() bool { return p == "" }

func (p Principal) LogValue() slog.Value { return slog.StringValue(string(p)) }

func (p Principal) audit(ctx context.Context, logger *slog.Logger) {
	logger.InfoContext(ctx, "checked", "principal", p.String()) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not p.String\(\)`
	logger.InfoContext(ctx, "checked", "owner", p.String())     // want `principal-log: a principal is logged as a string`
}

func (p Principal) SpanAttribute(key string) attribute.KeyValue {
	return attribute.String(key, string(p))
}
