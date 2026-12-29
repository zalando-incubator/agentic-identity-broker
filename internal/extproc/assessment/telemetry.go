package assessment

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	attributeStatus            = attribute.Key("assessment.status")
	attributeOutcome           = attribute.Key("assessment.outcome")
	attributeUnavailableReason = attribute.Key("assessment.unavailable_reason")
	attributeListingResult     = attribute.Key("assessment.listing_result")
	attributeErrorType         = attribute.Key("error.type")
)

// UnavailableReason tells why an assessment has the status unavailable.
type UnavailableReason string

const (
	// ReasonEndpoint means that the exchange with the decision endpoint failed, or that the response was not usable.
	ReasonEndpoint UnavailableReason = "endpoint"
	// ReasonCredential means that the credential file was not readable, so ExtProc sent no request.
	ReasonCredential UnavailableReason = "credential"
	// ReasonCanceled means that the caller canceled the tool call during the model request. It is not a failure of the decision endpoint.
	ReasonCanceled UnavailableReason = "canceled"
	// ReasonConcurrencyLimited means that the largest number of model requests was in progress, so ExtProc sent no request.
	ReasonConcurrencyLimited UnavailableReason = "concurrency_limited"
)

// ListingResult is the use that ExtProc makes of one tools/list response.
type ListingResult string

const (
	// ListingStored means that ExtProc stored the definitions of the response.
	ListingStored ListingResult = "stored"
	// ListingTooLarge means that the body was larger than max_listing_bytes. ExtProc removed the definitions of the server.
	ListingTooLarge ListingResult = "too_large"
	// ListingNotParsed means that the response was an error, had a content encoding, or was not a valid listing. ExtProc removed the definitions of the server.
	ListingNotParsed ListingResult = "not_parsed"
	// ListingIgnored means that the request had no target server name or no authorization values to store definitions for.
	ListingIgnored ListingResult = "ignored"
)

// Outcome is the outcome of an assessed call that the system rules select.
type Outcome string

const (
	// OutcomeAutomaticApproval means that the call proceeds without a person, because each condition for automatic approval is true.
	OutcomeAutomaticApproval Outcome = "automatic_approval"
	// OutcomeHumanReview means that the call goes to the approval gate.
	OutcomeHumanReview Outcome = "human_review"
	// OutcomeDenied means that the policy, a permanent denial, or an expired delegation permit stops the call.
	OutcomeDenied Outcome = "denied"
	// OutcomeAllowed means that the call proceeds by an allow result that does not depend on the assessment.
	OutcomeAllowed Outcome = "allowed"
)

type instruments struct {
	requests        metric.Int64Counter
	requestDuration metric.Float64Histogram
	listings        metric.Int64Counter
}

func newInstruments(store *Store, logger *slog.Logger) instruments {
	meter := otel.GetMeterProvider().Meter("extproc")
	var created instruments
	var err error
	created.requests, err = meter.Int64Counter("extproc.assessment.requests",
		metric.WithDescription("Assessed tool calls, by assessment status and selected outcome"),
		metric.WithUnit("{assessment}"))
	if err != nil {
		logger.Warn("failed to create assessment request counter instrument", "error", err)
	}
	created.requestDuration, err = meter.Float64Histogram("extproc.assessment.model_request_duration",
		metric.WithDescription("Duration of model requests to the decision endpoint in seconds, by assessment status"),
		metric.WithUnit("s"))
	if err != nil {
		logger.Warn("failed to create assessment model request duration instrument", "error", err)
	}
	created.listings, err = meter.Int64Counter("extproc.assessment.listings",
		metric.WithDescription("Observed tools/list responses, by use of the response"),
		metric.WithUnit("{listing}"))
	if err != nil {
		logger.Warn("failed to create assessment listing counter instrument", "error", err)
	}
	definitions, err := meter.Int64ObservableGauge("extproc.assessment.tool_definitions",
		metric.WithDescription("Tool definitions that ExtProc keeps in memory"),
		metric.WithUnit("{definition}"))
	if err != nil {
		logger.Warn("failed to create assessment tool definition gauge instrument", "error", err)
	} else if _, err := meter.RegisterCallback(func(_ context.Context, observer metric.Observer) error {
		observer.ObserveInt64(definitions, int64(store.Len()))
		return nil
	}, definitions); err != nil {
		logger.Warn("failed to register assessment tool definition gauge callback", "error", err)
	}
	return created
}

func (i instruments) recordRequest(ctx context.Context, status Status, outcome Outcome, reason UnavailableReason) {
	if i.requests == nil {
		return
	}
	attributes := []attribute.KeyValue{attributeStatus.String(string(status)), attributeOutcome.String(string(outcome))}
	if reason != "" {
		attributes = append(attributes, attributeUnavailableReason.String(string(reason)))
	}
	i.requests.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(attributes...))
}

func (i instruments) recordModelRequest(ctx context.Context, status Status, duration time.Duration) {
	if i.requestDuration != nil {
		i.requestDuration.Record(context.WithoutCancel(ctx), duration.Seconds(), metric.WithAttributes(attributeStatus.String(string(status))))
	}
}

func (i instruments) recordListing(ctx context.Context, result ListingResult) {
	if i.listings != nil {
		i.listings.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(attributeListingResult.String(string(result))))
	}
}

func recordFailure(span trace.Span, status Status, reason UnavailableReason) {
	switch status { //nolint:exhaustive // Only these two statuses are failures of the operation.
	case StatusTimeout:
		span.SetAttributes(attributeErrorType.String(string(StatusTimeout)))
		span.SetStatus(codes.Error, "decision endpoint timed out")
	case StatusUnavailable:
		span.SetAttributes(attributeUnavailableReason.String(string(reason)))
		if reason == ReasonCanceled {
			return
		}
		span.SetAttributes(attributeErrorType.String(string(reason)))
		span.SetStatus(codes.Error, "assessment is unavailable")
	}
}
