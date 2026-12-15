package opa

import "log/slog"

// Consumer selects the engine's lifecycle and evaluation signals. Constructors copy it so an
// engine retains its selected consumer for its lifetime.
type Consumer struct {
	newTelemetry func(*slog.Logger) *telemetry
}

// ImpersonationConsumer preserves the existing impersonation signal contract.
var ImpersonationConsumer = Consumer{newTelemetry: newTelemetry}
