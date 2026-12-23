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
	logger.InfoContext(ctx, "owner", slog.String("owner", p.String()))                                  // want `principal-log: a principal is logged as a string; log the id.Principal value under a reserved key \(LOGGING.md section 5.1\)`
	logger.InfoContext(ctx, "owner", slog.String(ownerKey, string(p)))                                  // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", p.String())                                               // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", label(p))                                                 // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", "user:"+string(p))                                        // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", fmt.Sprintf("user:%s", p))                                // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", slog.Group("grant", "owner", string(p)))                           // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", slog.StringValue(p.String()))                             // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", p.LogValue())                                             // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", slog.Any("owner", (&p).LogValue()))                                // want `principal-log: a principal is logged as a string`
	logger.LogAttrs(ctx, slog.LevelInfo, "attr logvalue", slog.Attr{Key: "owner", Value: p.LogValue()}) // want `principal-log: a principal is logged as a string`
	logger.LogAttrs(ctx, slog.LevelInfo, "positional attr logvalue", slog.Attr{"owner", p.LogValue()})  // want `principal-log: a principal is logged as a string`
	logVal := p.LogValue()
	logger.LogAttrs(ctx, slog.LevelInfo, "var attr logvalue", slog.Attr{Key: "owner", Value: logVal}) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", p)
	logger.InfoContext(ctx, "owner", "owner", slog.AnyValue(p))
	logger.InfoContext(ctx, "owner", "has_owner", p.IsZero())
	logger.InfoContext(ctx, "owner", "owner", p.String()[:])              // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", id.Principal.String(p))     // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", (*id.Principal).String(&p)) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", id.Principal.LogValue(p))   // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", raw[:1])
	logger.InfoContext(ctx, "owner", "has_owner", id.Principal.IsZero(p))
	logger.InfoContext(ctx, "owner", "state", fmt.Sprintf("empty:%t", p.IsZero()))
	logger.InfoContext(ctx, "owner", "state", fmt.Sprintf("empty:%t", id.Principal.IsZero(p)))
	logger.InfoContext(ctx, "owner", "state", fmt.Sprint(string(p) == raw))
	logger.InfoContext(ctx, "owner", "owner", any(p.String()))           // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", interface{}(p.LogValue())) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "owner", "owner", any(p))
	logger.InfoContext(ctx, "owner", "owner", any(raw))
	logger.InfoContext(ctx, "owner", "owner", raw)
}

// assigned holds a principal string that a variable carries to the log/slog call.
func assigned(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	owner := p.String()
	logger.InfoContext(ctx, "record", "owner", owner)              // want `principal-log: a principal is logged as a string; log the id.Principal value under a reserved key \(LOGGING.md section 5.1\)`
	logger.InfoContext(ctx, "record", slog.String("owner", owner)) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", "principal", owner)          // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not owner`
	value := p.LogValue()
	logger.InfoContext(ctx, "record", "owner", value) // want `principal-log: a principal is logged as a string`
	args := []any{"owner", owner}                     // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", args...)
	name := raw
	logger.InfoContext(ctx, "record", "owner", name)
	typed := p
	logger.InfoContext(ctx, "record", "owner", typed)
	empty := p.IsZero()
	logger.InfoContext(ctx, "record", "has_owner", empty)
	// A []any that no log/slog call spreads is not a log argument.
	query := []any{owner}
	_ = query
	// The value of a variable is not known after a second assignment.
	replaced := p.String()
	replaced = raw
	logger.InfoContext(ctx, "record", "owner", replaced)
	parenthesized := p.String()
	(parenthesized) = raw
	logger.InfoContext(ctx, "record", "owner", parenthesized)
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
	src := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "ellipsis append", append([]any{"agent_id", raw}, src...)...)
	bounded := []any{"component", "broker", "label", p.String()}
	logger.InfoContext(ctx, "subslice prefix", bounded[:2]...)
	boundedTail := []any{"label", p.String(), "component", "broker"}
	logger.InfoContext(ctx, "subslice suffix", boundedTail[2:]...)
	boundedNested := []any{"a", "b", "c", p.String()}
	logger.InfoContext(ctx, "subslice nested", boundedNested[1:4][:2]...)
	boundedInRange := []any{"component", "broker", "label", p.String()} // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "subslice in range", boundedInRange[2:]...)
	n := len(raw)
	boundedDynamic := []any{"component", "broker", "label", p.String()} // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "subslice dynamic", boundedDynamic[:n]...)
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

// chained holds a principal string that passes through a second variable or expression.
func chained(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	first := p.String()
	second := first
	logger.InfoContext(ctx, "record", "owner", second)                        // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", "owner", first+"@example.com")          // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", "owner", label(second))                 // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", "owner", fmt.Sprintf("user:%s", first)) // want `principal-log: a principal is logged as a string`
	value := p.LogValue()
	logger.InfoContext(ctx, "record", "owner", value.String()) // want `principal-log: a principal is logged as a string`
	// The second variable keeps the string when the first one gets a new value.
	first = raw
	logger.InfoContext(ctx, "record", "owner", second) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", "owner", first+"@example.com")
	other := raw
	logger.InfoContext(ctx, "record", "owner", other+"@example.com")
	empty := p.IsZero()
	logger.InfoContext(ctx, "record", "state", fmt.Sprintf("empty:%t", empty))
	// Each variable uses the one before it two times.
	v0 := raw
	v1 := v0 + v0
	v2 := v1 + v1
	v3 := v2 + v2
	v4 := v3 + v3
	v5 := v4 + v4
	v6 := v5 + v5
	v7 := v6 + v6
	v8 := v7 + v7
	v9 := v8 + v8
	v10 := v9 + v9
	v11 := v10 + v10
	v12 := v11 + v11
	v13 := v12 + v12
	v14 := v13 + v13
	v15 := v14 + v14
	v16 := v15 + v15
	v17 := v16 + v16
	v18 := v17 + v17
	v19 := v18 + v18
	v20 := v19 + v19
	v21 := v20 + v20
	v22 := v21 + v21
	v23 := v22 + v22
	v24 := v23 + v23
	v25 := v24 + v24
	v26 := v25 + v25
	v27 := v26 + v26
	v28 := v27 + v27
	v29 := v28 + v28
	v30 := v29 + v29
	logger.InfoContext(ctx, "record", "owner", v30)
}

// converted holds a principal in a variable of an interface type.
func converted(ctx context.Context, logger *slog.Logger, p id.Principal) {
	var text any = p.String()
	logger.InfoContext(ctx, "record", "owner", text) // want `principal-log: a principal is logged as a string`
	var typed any = p
	logger.InfoContext(ctx, "record", "owner", typed)
	logger.InfoContext(ctx, "record", "owner", fmt.Sprintf("user:%s", typed)) // want `principal-log: a principal is logged as a string`
	var empty any = p.IsZero()
	logger.InfoContext(ctx, "record", "state", fmt.Sprintf("empty:%t", empty))
}

// subslice logs a part of a slice that append calls build.
func subslice(ctx context.Context, logger *slog.Logger, p id.Principal, raw string, more []any) {
	head := []any{"count", 1}
	head = append(head, "owner", p.String())
	logger.InfoContext(ctx, "record", head[:2]...)
	tail := []any{"count", 1}
	tail = append(tail, "owner", p.String()) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", tail[2:]...)
	middle := []any{"count", 1}
	middle = append(middle, "owner", p.String()) // want `principal-log: a principal is logged as a string`
	middle = append(middle, "user", p.String())
	logger.InfoContext(ctx, "record", middle[:4]...)
	base := []any{"count", 1}
	copied := append(base, "owner", p.String())
	logger.InfoContext(ctx, "record", copied[:2]...)
	logger.InfoContext(ctx, "record", append([]any{"count", 1}, "owner", p.String())[:2]...)
	owner := []any{"owner", p.String()}
	excluded := append(base, owner...)
	logger.InfoContext(ctx, "record", excluded[:2]...)
	user := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	included := append(base, user...)
	logger.InfoContext(ctx, "record", included[2:]...)
	// The length of the destination is not known.
	unknown := append(more, "owner", p.String()) // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "record", unknown[:2]...)
	repeated := []any{"count", 1}
	for range 2 {
		repeated = append(repeated, "owner", p.String()) // want `principal-log: a principal is logged as a string`
	}
	logger.InfoContext(ctx, "record", repeated[4:6]...)
}

func runQuery(args ...any) {}

// replacedSlice holds a []any variable that gets a new literal between two uses.
func replacedSlice(ctx context.Context, logger *slog.Logger, p id.Principal, raw string) {
	// The new literal replaces the slice before the only log/slog call that spreads it.
	replaced := []any{p.String()}
	runQuery(replaced...)
	replaced = []any{"agent_id", raw}
	logger.InfoContext(ctx, "replaced", replaced...)
	if raw != "" {
		logger.InfoContext(ctx, "replaced in a branch", replaced...)
	}
	// A log/slog call spreads the slice before the replacement.
	early := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	logger.InfoContext(ctx, "early", early...)
	early = []any{"agent_id", raw}
	logger.InfoContext(ctx, "early again", early...)
	// A replacement in a branch does not always run.
	branched := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	if raw != "" {
		branched = []any{"agent_id", raw}
	}
	logger.InfoContext(ctx, "branched", branched...)
	// An append keeps the elements of its input.
	extended := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	extended = append(extended, "agent_id", raw)
	logger.InfoContext(ctx, "extended", extended...)
	// A closure can run before the replacement.
	captured := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	record := func() {
		logger.InfoContext(ctx, "captured", captured...)
	}
	record()
	captured = []any{"agent_id", raw}
	record()
}

// jumped holds a goto that repeats the log/slog call after a later assignment.
func jumped(ctx context.Context, logger *slog.Logger, p id.Principal) {
	retry := true
	var args []any
again:
	logger.InfoContext(ctx, "record", args...)
	args = []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	if retry {
		retry = false
		goto again
	}
	// A goto can also jump over a replacement.
	skipped := []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
	if retry {
		goto log
	}
	skipped = []any{"retry", retry}
log:
	logger.InfoContext(ctx, "record", skipped...)
}

var shared []any
var crossFileShared []any

// logShared spreads a package-level slice: a different function can assign it at each time.
func logShared(ctx context.Context, logger *slog.Logger, raw string) {
	shared = []any{"agent_id", raw}
	runQuery(raw)
	logger.InfoContext(ctx, "shared", shared...)
	logger.InfoContext(ctx, "cross file shared", crossFileShared...)
}

func setShared(p id.Principal) {
	shared = []any{"owner", p.String()} // want `principal-log: a principal is logged as a string`
}

// splitPair holds a reserved key and its value in two consecutive statements.
func splitPair(ctx context.Context, logger *slog.Logger, p id.Principal, raw string, dynamic any) {
	args := []any{"principal"}
	args = append(args, raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "split pair", args...)
	paren := []any{"principal"}
	(paren) = append((paren), raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "parenthesized split pair", paren...)
	pairedValue := []any{"field", "principal"}
	pairedValue = append(pairedValue, "count", 1)
	logger.InfoContext(ctx, "paired value before append", pairedValue...)
	pairedAcross := []any{"field"}
	pairedAcross = append(pairedAcross, "principal", "count", 1)
	logger.InfoContext(ctx, "paired value across append", pairedAcross...)
	suffix := []any{"ignored"}
	suffix = append(suffix, "principal", raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "suffix of an append chain", suffix[1:]...)
	typedSuffix := []any{"ignored"}
	typedSuffix = append(typedSuffix, "principal", p)
	logger.InfoContext(ctx, "typed suffix of an append chain", typedSuffix[1:]...)
	bothWays := []any{"count", 1}
	bothWays = append(bothWays, "principal", raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "suffix with the same pairs", bothWays[2:]...)
	dynamicPrefix := []any{dynamic, "principal"}
	dynamicPrefix = append(dynamicPrefix, raw) // want `principal-log: key "principal" is reserved for principals; log the id.Principal value, not raw`
	logger.InfoContext(ctx, "unalignable prefix", dynamicPrefix...)
	typed := []any{"agent_id", raw}
	typed = append(typed, "principal")
	typed = append(typed, p, "actor")
	typed = append(typed, p)
	logger.InfoContext(ctx, "typed split pair", typed...)
}
