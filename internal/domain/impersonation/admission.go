package impersonation

import (
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ErrPolicyDecisionAbsent rejects a candidate revision that has no rule for a rule's OPA
// decision (decision_absent).
var ErrPolicyDecisionAbsent = errors.New("decision_absent")

// newOPAAdmission admits a candidate revision only when the decision rule of every rule with
// an OPA stage exists. A rejection applies to all rules and names the first failing rule in rule
// order. The policy itself has no reference or field-binding requirement.
func newOPAAdmission(rules []string) ports.PolicyAdmission {
	ordered := append([]string(nil), rules...)
	return func(decisionPresent map[string]bool) error {
		for _, rule := range ordered {
			if !decisionPresent[rule] {
				return &ports.PolicyAdmissionError{Name: rule, Err: ErrPolicyDecisionAbsent}
			}
		}
		return nil
	}
}
