package ports

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// PolicyAction is a valid policy decision.
type PolicyAction string

// Policy decisions. Every other decision document is invalid.
const (
	PolicyAllow PolicyAction = "allow"
	PolicyDeny  PolicyAction = "deny"
)

// PolicyInput is the OPA input document of one decision. It excludes
// raw credentials but contains sensitive identity claims, so it renders only as a constant.
type PolicyInput map[string]any

const redactedPolicyInput = "[REDACTED]"

// LogValue renders the input as a constant, so no claim reaches a log record.
func (PolicyInput) LogValue() slog.Value { return slog.StringValue(redactedPolicyInput) }

func (PolicyInput) String() string { return redactedPolicyInput }

func (PolicyInput) GoString() string { return redactedPolicyInput }

// PolicyDecisionRef names one decision in the shared engine.
type PolicyDecisionRef struct {
	Name              string
	Package           string
	Decision          string
	EvaluationTimeout time.Duration
}

// PolicyRevision is an immutable admitted snapshot holding one prepared query per
// decision reference. It is safe for concurrent use.
//
//repolint:drivenport
type PolicyRevision interface {
	// Label is the operator manifest label, for logs and audit only.
	Label() string
	// AdmissionID identifies this snapshot within the process instance, for logs and audit only.
	AdmissionID() string
	// Evaluate runs the named decision and returns allow or deny, or an error wrapping
	// ErrPolicyDecisionInvalid or ErrPolicyEvaluationFailed. It honors ctx and its configured
	// evaluation timeout.
	Evaluate(ctx context.Context, name string, input PolicyInput) (PolicyAction, error)
}

// PolicySource owns one shared OPA engine.
//
//repolint:drivenport
type PolicySource interface {
	// AwaitReady blocks until an admitted revision containing every configured bundle is active.
	// A deadline or engine failure returns a PolicyNotReadyError; a cancelled ctx
	// returns ctx.Err() without recording a startup failure.
	AwaitReady(ctx context.Context) error
	// Current returns the active revision; it is non-nil after AwaitReady succeeds.
	Current() PolicyRevision
	Stop(ctx context.Context)
}

// PolicySourceFactory starts an OPA engine without blocking on readiness.
// The app builder supplies the adapter and its consumer descriptor.
type PolicySourceFactory func(cfg OPAEngineConfig, decisions []PolicyDecisionRef, admit PolicyAdmission) (PolicySource, error)

// PolicyAdmission decides whether a candidate revision may become active. It
// receives, per decision name, whether that decision rule exists in the candidate. A non-nil
// error rejects the whole candidate.
type PolicyAdmission func(decisionPresent map[string]bool) error

// PolicyAdmissionError names the first decision that rejected a candidate.
type PolicyAdmissionError struct {
	Name string
	Err  error
}

func (e *PolicyAdmissionError) Error() string {
	return "rule " + e.Name + ": " + e.Err.Error()
}

func (e *PolicyAdmissionError) Unwrap() error { return e.Err }

// Policy evaluation failures.
var (
	ErrPolicyDecisionInvalid  = errors.New("policy decision invalid")
	ErrPolicyEvaluationFailed = errors.New("policy evaluation failed")
)

// PolicyNotReadyError reports that no admissible revision became active. Reason is
// the last candidate rejection reason and Name the decision that rejected it, when known.
type PolicyNotReadyError struct {
	Reason string
	Name   string
}

func (e *PolicyNotReadyError) Error() string {
	if e.Reason == "" {
		return "no admissible policy revision"
	}
	return "no admissible policy revision (last rejection: " + e.Reason + ")"
}
