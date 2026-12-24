// Package customlog holds the cases of the settings of the principal-log and event-key rules.
package customlog

import (
	"context"
	"log/slog"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
)

type Fact struct{ name string }

func custom(ctx context.Context, logger *slog.Logger, raw string, definition domainevent.Definition, fact Fact) {
	logger.InfoContext(ctx, "custom key", "owner", raw) // want `principal-log: key "owner" is reserved for principals`
	logger.InfoContext(ctx, "default key", "principal", raw)
	logger.InfoContext(ctx, "custom event type", "action", fact) // want `event-key: a customlog.Fact value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "default event type", "action", definition)
}
