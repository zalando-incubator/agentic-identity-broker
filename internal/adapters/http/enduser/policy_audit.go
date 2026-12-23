package enduser

import (
	"log/slog"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
)

func appendPolicyAuditAttrs(attrs []slog.Attr, decision tokenexchange.PolicyDecisionRecord) []slog.Attr {
	switch decision.Engine {
	case "cel":
		return append(attrs, slog.String("authorization_engine", "cel"))
	case "opa":
		return append(attrs, slog.String("authorization_engine", "opa"),
			slog.String("policy_label", decision.PolicyLabel),
			slog.String("policy_admission_id", decision.PolicyAdmissionID))
	default:
		return attrs
	}
}
