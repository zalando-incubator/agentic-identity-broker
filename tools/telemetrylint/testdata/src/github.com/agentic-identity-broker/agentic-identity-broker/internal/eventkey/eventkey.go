// Package eventkey holds the cases of the event-key rule. Each function is one case.
package eventkey

import (
	"context"
	"log/slog"
	structured "log/slog"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
)

func keyValue(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", "action", definition) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"; log it only as the value of "event" \(LOGGING.md section 8\)`
}

func correctKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", "event", definition)
}

func messageIsNotAKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "event", definition) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
}

func attributeValueIsNotAKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", "action", "event", definition) // want `event-key: a domainevent.Definition value is logged`
}

func groupNameIsNotAKey(definition domainevent.Definition) {
	_ = slog.Group("event", definition) // want `event-key: a domainevent.Definition value is logged`
}

func constantKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	const key = "event"
	logger.InfoContext(ctx, "record", key, definition)
}

func dynamicKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	key := "event"
	logger.InfoContext(ctx, "record", key, definition) // want `event-key: a domainevent.Definition value is logged`
}

func typedAttr(definition domainevent.Definition) {
	_ = slog.Any("action", definition) // want `event-key: a domainevent.Definition value is logged`
}

func correctAttr(definition domainevent.Definition) {
	_ = slog.Any("event", definition)
}

func with(logger *slog.Logger, definition domainevent.Definition) {
	_ = logger.With("action", definition) // want `event-key: a domainevent.Definition value is logged`
}

func group(definition domainevent.Definition) {
	_ = slog.Group("details", "action", definition) // want `event-key: a domainevent.Definition value is logged`
}

func attrLiteral(definition domainevent.Definition) {
	_ = slog.Attr{Key: "action", Value: slog.AnyValue(definition)} // want `event-key: a domainevent.Definition value is logged`
}

func positionalLiteral(definition domainevent.Definition) {
	_ = slog.Attr{"action", slog.AnyValue(definition)} // want `event-key: a domainevent.Definition value is logged`
}

func localAttrValue(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	_ = slog.Attr{Key: "action", Value: value} // want `event-key: a domainevent.Definition value is logged`
}

func correctLocalAttrValue(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	_ = slog.Attr{Key: "event", Value: value}
}

func assignedLocalAttrValue(definition domainevent.Definition) {
	var value slog.Value
	value = slog.AnyValue(definition)
	_ = slog.Attr{Key: "action", Value: value} // want `event-key: a domainevent.Definition value is logged`
}

func attrBeforeLocalAssignment(definition domainevent.Definition) {
	var value slog.Value
	_ = slog.Attr{Key: "action", Value: value}
	value = slog.AnyValue(definition)
	_ = value
}

func attrBeforeReassignment(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	_ = slog.Attr{Key: "action", Value: value} // want `event-key: a domainevent.Definition value is logged`
	value = slog.StringValue("ordinary")
	_ = value
}

func attrAfterReassignment(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	value = slog.StringValue("ordinary")
	_ = slog.Attr{Key: "action", Value: value}
}

func capturedAttrAfterReassignment(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	attr := func() slog.Attr { return slog.Attr{Key: "action", Value: value} }
	value = slog.StringValue("ordinary")
	_ = attr()
}

func capturedAttrWithoutReassignment(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	attr := func() slog.Attr { return slog.Attr{Key: "action", Value: value} } // want `event-key: a domainevent.Definition value is logged`
	_ = attr()
}

func closureLocalAttrBeforeReassignment(definition domainevent.Definition) {
	func() {
		value := slog.AnyValue(definition)
		_ = slog.Attr{Key: "action", Value: value} // want `event-key: a domainevent.Definition value is logged`
		value = slog.StringValue("ordinary")
		_ = value
	}()
}

func correctLiteral(definition domainevent.Definition) {
	_ = slog.Attr{Key: "event", Value: slog.AnyValue(definition)}
}

func slice(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{"action", definition} // want `event-key: a domainevent.Definition value is logged`
	logger.InfoContext(ctx, "record", args...)
}

func appended(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{}
	args = append(args, "action", definition) // want `event-key: a domainevent.Definition value is logged`
	logger.InfoContext(ctx, "record", args...)
}

func correctAppend(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{}
	args = append(args, "event", definition)
	logger.InfoContext(ctx, "record", args...)
}

func splitAppend(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{"action"}
	args = append(args, "a value", "event", definition)
	logger.InfoContext(ctx, "record", args...)
}

func operationalString(ctx context.Context, logger *slog.Logger) {
	logger.InfoContext(ctx, "record", "action", "operational.event.recorded")
}

func appendedAttributeValueIsNotAKey(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{}
	args = append(args, "action", "event", definition) // want `event-key: a domainevent.Definition value is logged`
	logger.InfoContext(ctx, "record", args...)
}

func appendAfterVarDeclaration(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	var args = []any{"action"}
	args = append(args, "event", definition) // want `event-key: a domainevent.Definition value is logged`
	logger.InfoContext(ctx, "record", args...)
}

func validAppendAfterVarDeclaration(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	var args = []any{"event"}
	args = append(args, definition)
	logger.InfoContext(ctx, "record", args...)
}

func appendCompletesEventPair(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	args := []any{}
	args = append(args, "event")
	args = append(args, definition)
	logger.InfoContext(ctx, "record", args...)
	paren := []any{"event"}
	(paren) = append((paren), definition)
	logger.InfoContext(ctx, "record", paren...)
	badParen := []any{"action"}
	(badParen) = append((badParen), definition) // want `event-key: a domainevent.Definition value is logged`
	logger.InfoContext(ctx, "record", badParen...)
}

func wrappedValue(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", "outcome", slog.AnyValue(definition)) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", "event", slog.AnyValue(definition))
	_ = slog.Any("outcome", slog.AnyValue(definition)) // want `event-key: a domainevent.Definition value is logged under a key`
}

func localWrappedValue(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	logger.InfoContext(ctx, "record", "outcome", value) // want `event-key: a domainevent.Definition value is logged under a key`
	logger.InfoContext(ctx, "record", "event", value)
}

func parenthesizedWrappedValue(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	_ = slog.Attr{Key: "action", Value: (slog.AnyValue(definition))} // want `event-key: a domainevent.Definition value is logged under a key`
	_ = slog.Attr{Key: "action", Value: (value)}                     // want `event-key: a domainevent.Definition value is logged under a key`
	_ = slog.Attr{Key: "event", Value: (value)}
}

func standaloneWrappedValue(definition domainevent.Definition) {
	value := slog.AnyValue(definition)
	_ = value
}

func namedGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", slog.Group("details", "event", definition))                                       // want `event-key: a domainevent.Definition value is logged in the group "details"; log it at the top level of the record, as the value of "event" \(LOGGING.md section 8\)`
	logger.InfoContext(ctx, "record", slog.Group("details", "count", 1, slog.Any("event", definition)))                 // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", slog.Attr{Key: "event", Value: slog.AnyValue(definition)})) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", "event", slog.AnyValue(definition)))                        // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", "event", "operational.event.recorded", "count", 1))
	logger.InfoContext(ctx, "record", slog.Group("details", slog.Group("event", definition))) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
}

func inlineGroupInNamedGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", slog.Group("details", slog.Group("", "event", definition)))                 // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", slog.Group("", slog.Group("", "event", definition)))) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("", slog.Group("details", "event", definition)))                 // want `event-key: a domainevent.Definition value is logged in the group "details"`
}

func spreadGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", slog.Group("details", []any{"event", definition}...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	args := []any{"event", definition}
	logger.InfoContext(ctx, "record", slog.Group("details", args...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("", args...))
	logger.InfoContext(ctx, "record", args...)
	appended := []any{}
	appended = append(appended, "event", definition)
	logger.InfoContext(ctx, "record", slog.Group("details", appended...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	appendedAttr := []slog.Attr{}
	appendedAttr = append(appendedAttr, slog.Any("event", definition))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", appendedAttr...))                              // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", append([]any{"count", 1}, "event", definition)...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	replaced := []any{}
	replaced = append(replaced, "event", definition)
	replaced = []any{"count", 1}
	logger.InfoContext(ctx, "record", slog.Group("details", replaced...))
}

func inlineGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", slog.Group("", slog.Group("", "event", definition)))
	logger.InfoContext(ctx, "record", slog.Group("", []any{"event", definition}...))
	logger.InfoContext(ctx, "record", slog.Group("", "event", definition))
	logger.InfoContext(ctx, "record", slog.Group("", slog.Any("event", definition)))
}

func groupAttrs(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", slog.Any("event", definition)))                             // want `event-key: a domainevent.Definition value is logged in the group "details"; log it at the top level of the record, as the value of "event" \(LOGGING.md section 8\)`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", slog.Attr{Key: "event", Value: slog.AnyValue(definition)})) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", slog.GroupAttrs("", slog.Any("event", definition))))        // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", slog.GroupAttrs("", slog.Any("event", definition))))             // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", []slog.Attr{slog.Any("event", definition)}...))             // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", slog.Any("action", definition)))                            // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("", slog.Any("event", definition)))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("", []slog.Attr{slog.Any("event", definition)}...))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", slog.Any("event", "operational.event.recorded")))
}

func groupedVariable(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	attr := slog.Any("event", definition)
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", attr)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", (attr)))    // want `event-key: a domainevent.Definition value is logged in the group "details"`
	inline := slog.GroupAttrs("", attr)
	logger.InfoContext(ctx, "record", slog.Group("details", inline)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.GroupAttrs("", attr))
	logger.InfoContext(ctx, "record", inline)
	logger.InfoContext(ctx, "record", attr)
	other := slog.Any("event", "operational.event.recorded")
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", other))
}

func savedGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	attr := slog.Any("event", definition)
	inline := slog.Group("", attr)
	second := inline
	attr = slog.Int("count", 1)
	func() {
		logger.InfoContext(ctx, "record", slog.Group("details", inline)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
		logger.InfoContext(ctx, "record", slog.Group("details", second)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
		logger.InfoContext(ctx, "record", slog.Group("details", attr))
	}()
	logger.InfoContext(ctx, "record", slog.Group("details", inline)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", attr))
}

func appendedGroup(ctx context.Context, logger *slog.Logger, definition domainevent.Definition, extra bool) {
	args := []any{"count", 1}
	args = append(args, "event", definition)
	logger.InfoContext(ctx, "record", slog.Group("details", args...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("", args...))
	logger.InfoContext(ctx, "record", args...)
	split := []any{"event"}
	split = append(split, definition)
	logger.InfoContext(ctx, "record", slog.Group("details", split...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	branched := []any{"count", 1}
	if extra {
		branched = append(branched, slog.Any("event", definition))
	}
	logger.InfoContext(ctx, "record", slog.Group("details", slog.Group("", branched...))) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", append(args, "count", 2)...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	attrs := []slog.Attr{slog.Int("count", 1)}
	attrs = append(attrs, slog.Any("event", definition))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", attrs...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.LogAttrs(ctx, slog.LevelInfo, "record", attrs...)
	replaced := []any{"event", definition}
	logger.InfoContext(ctx, "record", replaced...)
	replaced = []any{"count", 1}
	logger.InfoContext(ctx, "record", slog.Group("details", replaced...))
	// The group holds the slice that holds the group.
	var nested []any
	for range 2 {
		nested = append(nested, slog.Group("", nested...))
	}
	logger.InfoContext(ctx, "record", slog.Group("details", nested...))
}

func converted(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", "outcome", any(definition))                   // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", slog.Any("outcome", interface{}(definition))) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", "outcome", slog.AnyValue(any(definition)))    // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", any(definition))                              // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", "event", any(definition))
	logger.InfoContext(ctx, "record", slog.Group("details", "event", any(definition))) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	var value any = definition
	logger.InfoContext(ctx, "record", "outcome", value) // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", "event", value)
	args := []any{"outcome", value} // want `event-key: a domainevent.Definition value is logged under a key that is not the constant "event"`
	logger.InfoContext(ctx, "record", args...)
	value = 1
	logger.InfoContext(ctx, "record", "outcome", value)
}

func groupSubslice(ctx context.Context, logger *slog.Logger, definition domainevent.Definition) {
	attrs := []slog.Attr{slog.Int("count", 1)}
	attrs = append(attrs, slog.Any("event", definition))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", attrs[:1]...))
	logger.InfoContext(ctx, "record", slog.GroupAttrs("details", attrs[1:]...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
	args := []any{"count", 1}
	args = append(args, "event", definition, "limit", 2)
	logger.InfoContext(ctx, "record", slog.Group("details", args[:2]...))
	logger.InfoContext(ctx, "record", slog.Group("details", args[4:]...))
	logger.InfoContext(ctx, "record", slog.Group("details", args[2:]...))  // want `event-key: a domainevent.Definition value is logged in the group "details"`
	logger.InfoContext(ctx, "record", slog.Group("details", args[2:4]...)) // want `event-key: a domainevent.Definition value is logged in the group "details"`
}

// sharedGroup holds groups that each use the one before it two times.
func sharedGroup(ctx context.Context, logger *slog.Logger) {
	a0 := slog.Int("count", 1)
	a1 := slog.Group("", a0, a0)
	a2 := slog.Group("", a1, a1)
	a3 := slog.Group("", a2, a2)
	a4 := slog.Group("", a3, a3)
	a5 := slog.Group("", a4, a4)
	a6 := slog.Group("", a5, a5)
	a7 := slog.Group("", a6, a6)
	a8 := slog.Group("", a7, a7)
	a9 := slog.Group("", a8, a8)
	a10 := slog.Group("", a9, a9)
	a11 := slog.Group("", a10, a10)
	a12 := slog.Group("", a11, a11)
	a13 := slog.Group("", a12, a12)
	a14 := slog.Group("", a13, a13)
	a15 := slog.Group("", a14, a14)
	a16 := slog.Group("", a15, a15)
	a17 := slog.Group("", a16, a16)
	a18 := slog.Group("", a17, a17)
	a19 := slog.Group("", a18, a18)
	a20 := slog.Group("", a19, a19)
	a21 := slog.Group("", a20, a20)
	a22 := slog.Group("", a21, a21)
	a23 := slog.Group("", a22, a22)
	a24 := slog.Group("", a23, a23)
	a25 := slog.Group("", a24, a24)
	a26 := slog.Group("", a25, a25)
	a27 := slog.Group("", a26, a26)
	a28 := slog.Group("", a27, a27)
	a29 := slog.Group("", a28, a28)
	a30 := slog.Group("", a29, a29)
	logger.InfoContext(ctx, "record", slog.Group("details", a30))
}

func nonlogDefinition(definition domainevent.Definition) {
	_ = definition
}

func alias(ctx context.Context, logger *slog.Logger) {
	type Alias = domainevent.Definition
	var alias Alias
	logger.InfoContext(ctx, "record", "action", alias) // want `event-key: a domainevent.Definition value is logged`
}

func differentTypedValue(ctx context.Context, logger *slog.Logger) {
	logger.InfoContext(ctx, "record", "action", 42)
}

// resolved holds the cases that the guard test did not have: the rule resolves log/slog through
// type information.
func resolved(ctx context.Context, logger *structured.Logger, definition domainevent.Definition) {
	logger.InfoContext(ctx, "record", structured.Any("event", definition))
	logger.InfoContext(ctx, "record", structured.Any("action", definition))    // want `event-key: a domainevent.Definition value is logged`
	_ = structured.Attr{Key: "action", Value: structured.AnyValue(definition)} // want `event-key: a domainevent.Definition value is logged`
	logger.LogAttrs(ctx, slog.LevelInfo, "record", slog.Attr{Key: "event", Value: slog.AnyValue(definition)})
}
