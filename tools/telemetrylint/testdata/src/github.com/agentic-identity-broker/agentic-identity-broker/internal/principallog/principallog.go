// Package principallog holds the cases of the principal-log rule.
package principallog

import (
	"context"
	"fmt"
	"log/slog"
	structured "log/slog"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const (
	reservedKey = "operator_principal"
	ownerKey    = "owner"
)

type owner = id.Principal

type label string

func logPrincipals(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	logger.InfoContext(ctx, "typed", "principal", p)
	logger.InfoContext(ctx, "typed attr", slog.Any("operator_principal", p))
	logger.With("actor", p).InfoContext(ctx, "typed with")

	logger.InfoContext(ctx, "slog string", slog.String("principal", p.String())) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not p.String\(\) \(LOGGING.md section 5.1\)`
	logger.InfoContext(ctx, "stringer", "principal", p.String())                 // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not p.String\(\)`
	logger.InfoContext(ctx, "conversion", "principal", string(p))                // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not string\(p\)`
	logger.InfoContext(ctx, "plain string", "principal", raw)                    // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	operator := raw
	logger.InfoContext(ctx, "operator", "operator_principal", operator) // want `principal-log: key "operator_principal" is reserved for principals; log the id.Principal value, not operator`
	actor := raw
	logger.With("actor", actor).InfoContext(ctx, "actor")             // want `principal-log: key "actor" is reserved for principals; log the id.Principal value, not actor`
	logger.InfoContext(ctx, "any string", slog.Any("principal", raw)) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.LogAttrs(ctx, slog.LevelInfo, "typed attr literal", slog.Attr{Key: "principal", Value: slog.AnyValue(p)})
	logger.LogAttrs(ctx, slog.LevelInfo, "string attr literal", slog.Attr{Key: "principal", Value: slog.StringValue(raw)}) // want `principal-log: key "principal" is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal, not slog.StringValue\(raw\) \(LOGGING.md section 5.1\)`
	logger.LogAttrs(ctx, slog.LevelInfo, "any attr literal", slog.Attr{Key: "actor", Value: slog.AnyValue(raw)})           // want `principal-log: key "actor" is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal, not slog.AnyValue\(raw\)`
	logger.LogAttrs(ctx, slog.LevelInfo, "unkeyed attr literal", slog.Attr{"operator_principal", p.LogValue()})            // want `principal-log: key "operator_principal" is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal, not p.LogValue\(\)`
	logger.LogAttrs(ctx, slog.LevelInfo, "other attr literal", slog.Attr{Key: "agent_id", Value: slog.StringValue(raw)})
	spread := []any{"principal", raw} // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "spread args", spread...)
	typedSpread := []any{"principal", p, "agent_id", raw}
	typedSpread = append(typedSpread, "actor", raw) // want `principal-log: key "actor" is reserved for principals; log the id.Principal value, not raw`
	typedSpread = append(typedSpread, "operator_principal", p)
	logger.InfoContext(ctx, "spread typed args", typedSpread...)
	logger.InfoContext(ctx, "other key", "agent_id", raw)
}

// resolved holds the cases that the guard test did not have: the rule resolves log/slog, the
// principal type, and the key through type information.
func resolved(ctx context.Context, logger *structured.Logger, p id.Principal, o owner, raw string) {
	logger.InfoContext(ctx, "aliased import", structured.Any("principal", p))
	logger.InfoContext(ctx, "aliased import", structured.String("principal", raw)) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "constant key", reservedKey, o)
	logger.InfoContext(ctx, "constant key", reservedKey, raw)                                                           // want `principal-log: key "operator_principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "pointer", "principal", &p)                                                                 // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not &p`
	logger.LogAttrs(ctx, slog.LevelInfo, "attr without value", slog.Attr{Key: "principal"})                             // want `principal-log: key "principal" is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal \(LOGGING.md section 5.1\)`
	logger.LogAttrs(ctx, slog.LevelInfo, "rendered attr", slog.Attr{Key: "actor", Value: slog.StringValue(p.String())}) // want `principal-log: key "actor" is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal, not slog.StringValue\(p.String\(\)\)`
	logger.InfoContext(ctx, "rendered value", "principal", slog.StringValue(string(p)))                                 // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not slog.StringValue\(string\(p\)\)`
}

// aligned holds the arguments that log/slog does not read as a key: the message, a group name,
// and the value of a different key.
func aligned(ctx context.Context, logger *slog.Logger, raw string, dynamic any) {
	logger.InfoContext(ctx, "principal", "count", 1)
	logger.InfoContext(ctx, "value", "field", "principal", "count", 1)
	logger.InfoContext(ctx, "after attr", slog.Int("count", 1), "principal", raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	_ = slog.Group("principal", "count", 1)
	_ = slog.Group("grant", "principal", raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	// An argument of an interface type can be a key or an attribute, so each reserved key counts.
	logger.InfoContext(ctx, "dynamic", dynamic, "principal", raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	// The position of the first key in a []any is not known, so each reserved key counts.
	_ = []any{"field", "principal", "count", 1} // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not "count"`
}

// rendered holds a principal that is a string under a key that is not reserved.
func rendered(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	logger.InfoContext(ctx, "owner", slog.String("owner", p.String()))        // want `principal-log: a principal is logged as a string; log the id.Principal value under a reserved key \(LOGGING.md section 5.1\)`
	logger.InfoContext(ctx, "owner", slog.String(ownerKey, string(p)))        // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", p.String())                     // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", label(p))                       // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", "user:"+string(p))              // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", fmt.Sprintf("user:%s", p))      // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", slog.Group("grant", "owner", string(p))) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", slog.StringValue(p.String()))   // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", p)
	logger.InfoContext(ctx, "owner", "has_owner", p.IsZero())
	logger.InfoContext(ctx, "owner", "owner", raw)
}

// spreadRendered holds a principal that is a string in a []any that a log/slog call spreads.
func spreadRendered(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	args := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string; log the id.Principal value under a reserved key \(LOGGING.md section 5.1\)`
	logger.InfoContext(ctx, "literal", args...)
	fields := []any{"agent_id", raw}
	fields = append(fields, "owner", string(p)) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "append", fields...)
	var declared = []any{"owner", fmt.Sprintf("user:%s", p)} // want `principal-log: a principal is logged as a string`
	logger.With(declared...).InfoContext(ctx, "declaration")
	logger.InfoContext(ctx, "direct literal", []any{"owner", label(p)}...)            // want `principal-log: a principal is logged as a string`
	base := []any{"owner", "user:" + string(p)}                                       // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "direct append", append(base, "delegate", p.String())...) // want `principal-log: a principal is logged as a string`
	derived := append(base, "agent_id", raw)
	logger.InfoContext(ctx, "derived", derived[:2]...)
	reserved := []any{"principal", p.String()} // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not p.String\(\)`
	logger.InfoContext(ctx, "reserved", reserved...)
	typed := []any{"owner", p, "has_owner", p.IsZero(), "label", raw}
	logger.InfoContext(ctx, "typed", typed...)
	// A []any that no log/slog call spreads is not a log argument.
	query := []any{p.String()}
	query = append(query, string(p))
	_ = query
	// The result of this append does not go to a log/slog call.
	logged := []any{"agent_id", raw}
	logger.InfoContext(ctx, "logged before the append", logged...)
	queryArgs := append(logged, p.String())
	_ = queryArgs
	// This value is assigned after the last log/slog call that spreads the variable.
	reused := []any{"agent_id", raw}
	logger.InfoContext(ctx, "logged before the assignment", reused...)
	reused = []any{"owner", p.String()}
	_ = reused
	// In a loop, a value assigned after the call goes to the call of the next pass.
	var looped []any
	for i := 0; i < 2; i++ {
		logger.InfoContext(ctx, "looped", looped...)
		looped = []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	}
	// A closure can run after a later assignment.
	var captured []any
	record := func() {
		logger.InfoContext(ctx, "captured", captured...)
	}
	captured = []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	record()
	// A slice that a closure builds from a different slice reads that slice when the closure runs.
	var source []any
	build := func() {
		built := append(source, "agent_id", raw)
		logger.InfoContext(ctx, "built", built...)
	}
	source = []any{"owner", string(p)} // want `principal-log: a principal is logged as a string`
	build()
}

// splitPair holds a reserved key and its value in two consecutive statements.
func splitPair(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	args := []any{"principal"}
	args = append(args, raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "split pair", args...)
	typed := []any{"agent_id", raw}
	typed = append(typed, "principal")
	typed = append(typed, p, "actor")
	typed = append(typed, p)
	logger.InfoContext(ctx, "typed split pair", typed...)
}
