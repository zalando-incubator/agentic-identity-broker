package assessment

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// Assessor makes the assessments of one ExtProc instance.
type Assessor struct {
	settings    config.AssessmentConfig
	evaluation  time.Duration
	store       *Store
	client      *modelClient
	instruments instruments
	logger      *slog.Logger
}

// NewAssessor builds the assessor for the authorization configuration of cfg. In the mode
// disabled, it makes no assessment and creates no client.
func NewAssessor(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*Assessor, error) {
	if logger == nil {
		return nil, fmt.Errorf("assessment.NewAssessor: logger must not be nil")
	}
	settings := cfg.Authorization.Assessment
	if settings.Mode == "" {
		settings.Mode = config.AssessmentModeDisabled
	}
	logger.InfoContext(ctx, "assessment question set loaded",
		"event", "assessment.question_set.loaded",
		"question_count", len(settings.Questions),
		"mode", string(settings.Mode))
	assessor := &Assessor{settings: settings, evaluation: cfg.Authorization.EvaluationTimeout, logger: logger}
	if !settings.Enabled() {
		return assessor, nil
	}
	client, err := newModelClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create the client of the decision endpoint: %w", err)
	}
	assessor.client = client
	assessor.store = NewStore()
	assessor.instruments = newInstruments(assessor.store, logger)
	return assessor, nil
}

// Enabled reports whether the assessor makes assessments. A nil assessor makes none.
func (a *Assessor) Enabled() bool {
	return a != nil && a.settings.Enabled()
}

// Mode returns the assessment mode.
func (a *Assessor) Mode() config.AssessmentMode { return a.settings.Mode }

// NewRequestingEvaluation returns the state of an evaluation that stops at the first call of the function.
func (a *Assessor) NewRequestingEvaluation() *Evaluation {
	return &Evaluation{mode: a.settings.Mode}
}

// NewDisabledEvaluation returns the state of the evaluation whose result the mode shadow applies.
func (a *Assessor) NewDisabledEvaluation() *Evaluation {
	return a.NewEvaluation(Assessment{Status: statusDisabled})
}

// NewNotApplicableEvaluation returns the state for a request that is not a standalone MCP tool call.
func (a *Assessor) NewNotApplicableEvaluation() *Evaluation {
	return a.NewEvaluation(Assessment{Status: statusNotApplicable})
}

// NewEvaluation returns the state of an evaluation in which the function returns assessment.
func (a *Assessor) NewEvaluation(assessment Assessment) *Evaluation {
	return &Evaluation{mode: a.settings.Mode, assessment: &assessment}
}

// NotRequired returns the assessment of a call that a decision of a person already covers.
func (a *Assessor) NotRequired() Assessment {
	return newAssessment(statusNotRequired, a.settings.Questions)
}

// ListingLimit returns the largest tools/list response body that the assessor reads.
func (a *Assessor) ListingLimit() int { return a.settings.MaxListingBytes }

// RecordListing starts to observe the response to one tools/list request.
func (a *Assessor) RecordListing(request ListingRequest) *ListingRecorder {
	return newListingRecorder(a.store, request, a.settings.MaxListingBytes)
}

// FinishListing applies an observed response. complete is false if the response ended early.
func (a *Assessor) FinishListing(ctx context.Context, recorder *ListingRecorder, complete bool) {
	a.instruments.recordListing(ctx, recorder.finish(complete))
}

// Call is one standalone tool call.
type Call struct {
	Partition    Partition
	TargetServer string
	Tool         string
	Arguments    map[string]any
}

// Attempt is one assessment from its start until the rules select the outcome of the call.
type Attempt struct {
	assessor   *Assessor
	ctx        context.Context
	span       trace.Span
	started    time.Time
	assessment Assessment
	reason     UnavailableReason
	finished   bool
}

// Assess makes the assessment of call with at most one model request. The caller must finish the
// returned attempt.
func (a *Assessor) Assess(ctx context.Context, call Call) *Attempt {
	ctx, span := otel.Tracer("extproc").Start(ctx, "extproc.assessment", trace.WithSpanKind(trace.SpanKindInternal))
	attempt := &Attempt{assessor: a, ctx: ctx, span: span, started: time.Now()}
	definition, status := a.store.lookup(call.Partition, call.TargetServer, call.Tool)
	if status != "" {
		attempt.assessment = newAssessment(status, a.settings.Questions)
		return attempt
	}
	document, err := buildContext(a.settings.Organization, call.TargetServer, definition, call.Arguments, a.settings.MaxContextBytes)
	if err != nil {
		attempt.assessment = newAssessment(StatusContextTooLarge, a.settings.Questions)
		return attempt
	}
	attempt.started = time.Now()
	result := a.client.ask(ctx, document)
	attempt.assessment, attempt.reason = result.assessment, result.reason
	if result.sent {
		a.instruments.recordModelRequest(ctx, result.assessment.Status, time.Since(attempt.started))
	}
	a.logFailure(ctx, result)
	return attempt
}

// logFailure records that the policy gets no answers because the model request failed. The record
// has no cause, because an error text can contain the URL of the endpoint.
func (a *Assessor) logFailure(ctx context.Context, result modelResult) {
	kind := string(result.reason)
	if result.assessment.Status == StatusTimeout {
		kind = string(StatusTimeout)
	}
	if kind == "" || result.reason == ReasonCanceled {
		return
	}
	a.logger.WarnContext(ctx, "assessment model request failed", "event", "assessment.model_request.failed", "error_kind", kind)
}

// Context returns the context for the work that belongs to the attempt.
func (t *Attempt) Context() context.Context { return t.ctx }

// Assessment returns the assessment for the policy.
func (t *Attempt) Assessment() Assessment { return t.assessment }

// ReadBudget returns the time that a broker read can use before a forward. The model request, the
// evaluation, and the read together stay inside the two timeouts of the configuration.
func (t *Attempt) ReadBudget(limit time.Duration) time.Duration {
	rest := t.assessor.settings.RequestTimeout + t.assessor.evaluation - time.Since(t.started)
	return max(0, min(rest, limit))
}

// Finish records the outcome that the rules selected. Only the first call has an effect.
func (t *Attempt) Finish(outcome Outcome) {
	if t.finished {
		return
	}
	t.finished = true
	t.span.SetAttributes(attributeStatus.String(string(t.assessment.Status)), attributeOutcome.String(string(outcome)))
	recordFailure(t.span, t.assessment.Status, t.reason)
	t.span.End()
	t.assessor.instruments.recordRequest(t.ctx, t.assessment.Status, outcome, t.reason)
}
