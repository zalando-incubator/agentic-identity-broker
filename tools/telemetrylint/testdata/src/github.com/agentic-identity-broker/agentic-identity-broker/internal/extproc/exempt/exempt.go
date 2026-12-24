// Package exempt stands for ExtProc, which must not import id.Principal (ADR 027) and sets the
// raw principal under a reserved key.
package exempt

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func setPrincipal(ctx context.Context, logger *slog.Logger, span trace.Span, principal string) {
	span.SetAttributes(attribute.String("approval.principal", principal))
	logger.InfoContext(ctx, "approval required", "principal", principal)
	logger.InfoContext(ctx, "approval required", slog.String("principal", principal))
}
