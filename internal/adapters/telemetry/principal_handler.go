package telemetry

import (
	"context"
	"log/slog"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// reservedPrincipalKeys carry principals as plain strings, for callers such as
// ExtProc that cannot use id.Principal.
var reservedPrincipalKeys = map[string]struct{}{
	"principal":          {},
	"operator_principal": {},
	"actor":              {},
}

// principalPolicyHandler is the single place where principals are rendered
// into log records. Wire it before any fan-out so every sink sees the same
// output.
type principalPolicyHandler struct {
	next   slog.Handler
	policy func(string) string
}

// principalPolicy renders each principal in log records and in span attributes, so that a
// change to redaction or pseudonymisation reaches both signals. The current policy is identity.
var principalPolicy = identityPrincipalPolicy

// principalPolicyOwnerMatchable declares that principalPolicy is deterministic and one-to-one, so
// that a stored principal identifies exactly one user. The activity API serves a user their ledger
// rows only while this is true. A row holds no mark of the policy that rendered it, so a value
// from one policy can equal the value of another person under another policy. A change of
// principalPolicy therefore ships in two releases: the first only sets this to false and runs on
// every replica, and the second changes principalPolicy. No rollback to a build before the first
// release is permitted while rows of the new policy exist. The change that sets this to true again
// must first decide how rows of the earlier policy are matched. ADR
// 20261216-071624-activity-owner-matching-and-pagination records this rule.
const principalPolicyOwnerMatchable = true

type declaredPrincipalPolicy struct{}

// PrincipalPolicy returns the policy that the handler and the span exporter apply.
func PrincipalPolicy() ports.PrincipalPolicy {
	return declaredPrincipalPolicy{}
}

func (declaredPrincipalPolicy) Render(principal id.Principal) string {
	return principalPolicy(principal.String())
}

func (declaredPrincipalPolicy) OwnerMatchable() bool {
	return principalPolicyOwnerMatchable
}

// NewPrincipalPolicyHandler renders every id.Principal attribute and every
// string attribute under a reserved principal key through the principal
// policy.
func NewPrincipalPolicyHandler(next slog.Handler) slog.Handler {
	return newPrincipalPolicyHandler(next, principalPolicy)
}

func newPrincipalPolicyHandler(next slog.Handler, policy func(string) string) slog.Handler {
	return &principalPolicyHandler{next: next, policy: policy}
}

func identityPrincipalPolicy(principal string) string {
	return principal
}

func (h *principalPolicyHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *principalPolicyHandler) Handle(ctx context.Context, record slog.Record) error {
	if !needsRender(record) {
		return h.next.Handle(ctx, record)
	}
	rendered := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		rendered.AddAttrs(h.render(attr))
		return true
	})
	return h.next.Handle(ctx, rendered)
}

// needsRender reports whether any attribute can hold a principal.
func needsRender(record slog.Record) bool {
	needs := false
	record.Attrs(func(attr slog.Attr) bool {
		switch attr.Value.Kind() {
		case slog.KindLogValuer, slog.KindGroup:
			needs = true
		case slog.KindString:
			_, needs = reservedPrincipalKeys[attr.Key]
		}
		return !needs
	})
	return needs
}

func (h *principalPolicyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &principalPolicyHandler{next: h.next.WithAttrs(h.renderAll(attrs)), policy: h.policy}
}

func (h *principalPolicyHandler) WithGroup(name string) slog.Handler {
	return &principalPolicyHandler{next: h.next.WithGroup(name), policy: h.policy}
}

func (h *principalPolicyHandler) renderAll(attrs []slog.Attr) []slog.Attr {
	rendered := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		rendered[i] = h.render(attr)
	}
	return rendered
}

func (h *principalPolicyHandler) render(attr slog.Attr) slog.Attr {
	if attr.Value.Kind() == slog.KindLogValuer {
		if principal, ok := attr.Value.Any().(id.Principal); ok {
			return slog.String(attr.Key, h.policy(principal.String()))
		}
		if attr.Key == "event" {
			if _, ok := attr.Value.Any().(domainevent.Definition); ok {
				return attr
			}
		}
	}

	value := attr.Value.Resolve()
	switch value.Kind() {
	case slog.KindGroup:
		return slog.Attr{Key: attr.Key, Value: slog.GroupValue(h.renderAll(value.Group())...)}
	case slog.KindString:
		if _, reserved := reservedPrincipalKeys[attr.Key]; reserved {
			return slog.String(attr.Key, h.policy(value.String()))
		}
	}
	return slog.Attr{Key: attr.Key, Value: value}
}
