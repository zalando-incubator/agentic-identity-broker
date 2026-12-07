package quality

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

func Ended(ctx context.Context) {
	_, span := otel.Tracer("storage").Start(ctx, "storage.get.agent", trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
}

func Leaked(ctx context.Context) trace.SpanContext {
	_, span := otel.Tracer("storage").Start(ctx, "storage.get.agent", trace.WithSpanKind(trace.SpanKindInternal)) // want spancheck `span.End is not called on all paths`
	return span.SpanContext()                                                                                     // want spancheck `return can be reached without calling span.End`
}
