// Package domainevent is a minimal stub of the broker's domain event definition for analyzer tests.
package domainevent

import "log/slog"

type Definition struct{ name string }

func (d Definition) LogValue() slog.Value { return slog.StringValue(d.name) }
