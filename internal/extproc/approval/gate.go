package approval

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const reasonPermanentlyDenied = "tool permanently denied"

type Broker interface {
	Read(context.Context, string, []string) ([]Pair, string, error)
	Create(context.Context, string, CreateRequest) (string, error)
	Consume(context.Context, string, string) error
}

type Invocation struct {
	Identity       Identity
	ToolName       string
	Arguments      map[string]any
	AgentSessionID string
	MCPSessionID   string
	RequestID      string
	SubjectToken   string
	Description    string
	RiskLevel      string
}

type Outcome struct {
	Proceed bool
	URL     string
	Reason  string
}

type Gate struct {
	cache           *Cache
	broker          Broker
	decisionCounter metric.Int64Counter
	logger          *slog.Logger
}

func NewGate(cache *Cache, broker Broker, logger *slog.Logger) *Gate {
	if logger == nil {
		panic("approval.NewGate: logger must not be nil")
	}
	decisionCounter, err := otel.GetMeterProvider().Meter("extproc").Int64Counter("extproc.approval.decisions",
		metric.WithDescription("Approval gate decisions on tool calls, by outcome"),
		metric.WithUnit("{decision}"))
	if err != nil {
		logger.Warn("failed to create approval gate decision counter instrument", "error", err)
	}
	return &Gate{cache: cache, broker: broker, decisionCounter: decisionCounter, logger: logger}
}

func (g *Gate) Evaluate(ctx context.Context, invocation Invocation) Outcome {
	return g.observe(ctx, func(ctx context.Context) Outcome {
		var held Outcome
		applyHeld := func() (found bool) {
			held, found = g.applyHeld(ctx, invocation)
			return found
		}
		found, _, failure := g.find(ctx, invocation, applyHeld, applyHeld)
		switch {
		case failure != nil:
			return *failure
		case found:
			return held
		default:
			return g.createPending(ctx, invocation)
		}
	})
}

// observe records the span and the decision count of one gate decision.
func (g *Gate) observe(ctx context.Context, decide func(context.Context) Outcome) (outcome Outcome) {
	ctx, span := otel.Tracer("extproc").Start(ctx, "extproc.approval.gate", trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	defer func() {
		approvalOutcome := "deny"
		if outcome.Proceed {
			approvalOutcome = "proceed"
		} else if outcome.URL != "" {
			approvalOutcome = "elicit"
		}

		span.SetAttributes(attribute.String("approval.outcome", approvalOutcome))
		if g != nil && g.decisionCounter != nil {
			g.decisionCounter.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(attribute.String("outcome", approvalOutcome)))
		}
	}()
	return decide(ctx)
}

// Finding is what the approval state shows about a call before its assessment.
type Finding struct {
	// Exists reports a decision that applies to the call, or a pending approval of the same call.
	Exists bool
	// read reports that a broker read confirmed the finding. A match in the held state needs none.
	read    bool
	failure *Outcome
}

// Failed reports that the approval state is not known. The gate then denies the call.
func (f Finding) Failed() bool { return f.failure != nil }

// Find looks for a decision or a pending approval of the call. It applies and reserves nothing.
func (g *Gate) Find(ctx context.Context, invocation Invocation) Finding {
	decided := func() bool {
		_, matched := g.cache.Peek(invocation.Identity, invocation.AgentSessionID, invocation.ToolName, invocation.Arguments)
		return matched
	}
	exists, read, failure := g.find(ctx, invocation, decided, func() bool {
		return decided() || g.cache.HasPending(invocation.Identity, invocation.ToolName, invocation.Arguments)
	})
	return Finding{Exists: exists, read: read, failure: failure}
}

// Apply decides a call that Find examined. It matches the call against the held state, and creates
// a pending approval only if nothing applies. It reads the broker only if Find did not: a match that
// no longer applies is not a confirmed miss.
func (g *Gate) Apply(ctx context.Context, invocation Invocation, finding Finding) Outcome {
	return g.observe(ctx, func(ctx context.Context) Outcome {
		if finding.failure != nil {
			return *finding.failure
		}
		// Match ignores stale state, but a permanent denial applies in each state.
		if g.cache.Denial(invocation.Identity, invocation.ToolName, invocation.Arguments) == DenialPermanent {
			return Outcome{Reason: reasonPermanentlyDenied}
		}
		if held, found := g.applyHeld(ctx, invocation); found {
			return held
		}
		if !finding.read {
			if err := g.refresh(ctx, invocation); err != nil {
				return refreshFailed(err)
			}
			if held, found := g.applyHeld(ctx, invocation); found {
				return held
			}
		}
		return g.createPending(ctx, invocation)
	})
}

// Denial looks for a denial that applies to the call. For stale state, it reads the broker one time,
// and only inside budget.
func (g *Gate) Denial(ctx context.Context, invocation Invocation, budget time.Duration) Denial {
	denial := g.cache.Denial(invocation.Identity, invocation.ToolName, invocation.Arguments)
	if denial != DenialUnknown || budget <= 0 {
		return denial
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if err := g.refresh(ctx, invocation); err != nil {
		return DenialUnknown
	}
	denial = g.cache.Denial(invocation.Identity, invocation.ToolName, invocation.Arguments)
	// A read can succeed after its deadline, also before the context timer cancels ctx. A denial that
	// it returned still applies.
	deadline, hasDeadline := ctx.Deadline()
	if denial == DenialAbsent && (ctx.Err() != nil || (hasDeadline && !time.Now().Before(deadline))) {
		return DenialUnknown
	}
	return denial
}

// find reports whether the state has a match for the call, and whether it read the broker for that.
// It returns a failure if the state cannot settle that question. held examines the cache, and
// current examines it after a broker read.
func (g *Gate) find(ctx context.Context, invocation Invocation, held, current func() bool) (found, read bool, failure *Outcome) {
	if g == nil || g.cache == nil || g.broker == nil {
		return false, false, &Outcome{Reason: "approval gate unavailable"}
	}
	if !invocation.Identity.Valid() {
		return false, false, &Outcome{Reason: "approval identity unavailable"}
	}
	if strings.TrimSpace(invocation.SubjectToken) == "" {
		return false, false, &Outcome{Reason: "approval subject token unavailable"}
	}

	g.cache.RecordSession(invocation.AgentSessionID)
	if held() {
		return true, false, nil
	}
	if err := g.refresh(ctx, invocation); err != nil {
		outcome := refreshFailed(err)
		return false, false, &outcome
	}
	return current(), true, nil
}

func refreshFailed(err error) Outcome {
	if isRateLimited(err) {
		return Outcome{Reason: "approval state could not be refreshed — broker rate limit; retry shortly"}
	}
	return Outcome{Reason: "approval state could not be refreshed"}
}

var errOutdatedState = errors.New("broker returned approval state older than the held state")

// refresh reads the approval state of the principal. It records each failure here, because a call
// can continue without the state and its caller then gets no reason.
func (g *Gate) refresh(ctx context.Context, invocation Invocation) error {
	pairs, etag, err := g.broker.Read(ctx, invocation.Identity.Principal, g.cache.ActiveSessions())
	if err == nil && !g.cache.ReplaceForPrincipal(invocation.Identity.Principal, pairs, etag) {
		err = errOutdatedState
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		g.logger.WarnContext(ctx, "approval state could not be read", "event", "extproc.approval.read_failed", "error_kind", readErrorKind(err))
	}
	return err
}

// readErrorKind classifies a failed read. The cause can contain the principal in the request URL.
func readErrorKind(err error) string {
	switch {
	case isRateLimited(err):
		return "rate_limited"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errOutdatedState):
		return "outdated_state"
	default:
		return "unavailable"
	}
}

func (g *Gate) applyHeld(ctx context.Context, invocation Invocation) (Outcome, bool) {
	record, matched := g.cache.Match(invocation.Identity, invocation.AgentSessionID, invocation.ToolName, invocation.Arguments)
	if !matched {
		return Outcome{}, false
	}
	return g.enforceDecision(ctx, invocation, record), true
}

func (g *Gate) createPending(ctx context.Context, invocation Invocation) Outcome {
	arguments := invocation.Arguments
	if arguments == nil {
		arguments = map[string]any{}
	}
	create := CreateRequest{ToolName: invocation.ToolName, Arguments: arguments, RiskLevel: invocation.RiskLevel}
	create.Metadata.MCPSessionID = invocation.MCPSessionID
	create.Metadata.AgentSessionID = invocation.AgentSessionID
	create.Metadata.InvocationID = invocation.RequestID
	create.Metadata.Description = invocation.Description
	if create.Metadata.Description == "" {
		create.Metadata.Description = fmt.Sprintf("Approval required for %s", invocation.ToolName)
	}
	approvalURL, err := g.broker.Create(ctx, invocation.SubjectToken, create)
	if err != nil || strings.TrimSpace(approvalURL) == "" {
		if isRateLimited(err) {
			return Outcome{Reason: "approval could not be initiated — broker rate limit; retry shortly"}
		}
		return Outcome{Reason: "approval could not be initiated"}
	}
	return Outcome{URL: approvalURL}
}

func (g *Gate) enforceDecision(ctx context.Context, invocation Invocation, record Record) Outcome {
	if record.Status == "denied" {
		return Outcome{Reason: reasonPermanentlyDenied}
	}
	if record.Persistence == nil || *record.Persistence != "once" {
		return Outcome{Proceed: true}
	}
	if err := g.broker.Consume(ctx, invocation.SubjectToken, record.ID); err != nil {
		g.cache.Release(invocation.Identity, record.ID)
		return Outcome{Reason: "approval could not be consumed"}
	}
	g.cache.ConfirmConsumed(invocation.Identity, record.ID)
	return Outcome{Proceed: true}
}

func isRateLimited(err error) bool {
	var statusErr *StatusError
	return errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusTooManyRequests
}
