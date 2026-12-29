package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const reasonAssessmentNeedsStandaloneCall = "assessed tool calls must be re-issued as standalone requests"

// AssessmentGate gives an assessed call its approval steps one by one.
type AssessmentGate interface {
	// Find reads the approval state of a call before its assessment.
	Find(context.Context, approval.Invocation) approval.Finding
	// Apply decides a call that goes to a person. It uses the held approval state, and reads the
	// broker before a pending approval only if Find did not.
	Apply(context.Context, approval.Invocation, approval.Finding) approval.Outcome
	// Denial looks for a denial that applies to the call before an automatic approval. It reads
	// stale state again only inside the budget.
	Denial(ctx context.Context, invocation approval.Invocation, budget time.Duration) approval.Denial
}

// WithAssessment gives policies the answers of assessor. It requires an authorizer and a gate. An
// assessor in the mode disabled changes nothing.
func (s *Server) WithAssessment(assessor *assessment.Assessor, gate AssessmentGate) *Server {
	if assessor.Enabled() {
		if s.authorizer == nil || gate == nil {
			panic("server.WithAssessment: assessment requires an authorizer and an approval gate")
		}
		s.assessor = assessor
		s.assessmentGate = gate
	}
	return s
}

func (s *Server) assessmentEnabled() bool { return s.assessor != nil }

// notAssessed returns the context for the evaluation of a request that is not a standalone MCP tool call.
func (s *Server) notAssessed(ctx context.Context) context.Context {
	if !s.assessmentEnabled() {
		return ctx
	}
	evaluation := s.assessor.NewNotApplicableEvaluation()
	if s.assessor.Mode() == extprocconfig.AssessmentModeShadow {
		evaluation = s.assessor.NewDisabledEvaluation()
	}
	return assessment.WithEvaluation(ctx, evaluation)
}

// skipsAssessment reports whether decision lets a tool call of a batch proceed although the policy
// asked for its assessment. A batch gets none, and a policy cannot disable the conditions for an
// automatic approval, so the call must not proceed. ctx is the context of the evaluation.
func (s *Server) skipsAssessment(ctx context.Context, input authorization.OPAInput, decision *authorization.OPADecision) bool {
	if !s.assessmentEnabled() || s.assessor.Mode() == extprocconfig.AssessmentModeShadow {
		return false
	}
	mcp, _ := input["mcp"].(map[string]any)
	return mcp["method"] == "tools/call" && decision.Action == authorization.ActionAllow && assessment.EvaluationFromContext(ctx).Called()
}

// toolCall is a standalone MCP tool call that the policy can have assessed.
type toolCall struct {
	invocation approval.Invocation
	rawID      json.RawMessage
	evaluation *assessment.Evaluation
}

// newToolCall returns nil if the request is not a standalone MCP tool call or assessment is not enabled.
func (s *Server) newToolCall(state *requestState, opaInput authorization.OPAInput) *toolCall {
	if !s.assessmentEnabled() || state.protocol != "mcp" {
		return nil
	}
	message, _ := opaInput["parsed_body"].(map[string]any)
	invocation, rawID, err := approvalInvocation(message, state, &authorization.OPADecision{})
	if err != nil {
		return nil
	}
	evaluation := s.assessor.NewRequestingEvaluation()
	if s.assessor.Mode() == extprocconfig.AssessmentModeShadow {
		evaluation = s.assessor.NewDisabledEvaluation()
	}
	return &toolCall{invocation: invocation, rawID: rawID, evaluation: evaluation}
}

// assessmentRequested reports whether the first evaluation asks for an assessment. In the mode
// shadow, that evaluation does not stop, so a call of the function is the request.
func (s *Server) assessmentRequested(call *toolCall, decision *authorization.OPADecision) bool {
	if s.assessor.Mode() == extprocconfig.AssessmentModeShadow {
		return call.evaluation.Called()
	}
	return decision.Outcome == authorization.EvaluationAssessmentRequested
}

// processAssessedCall completes a call whose first evaluation called the policy function. In the
// mode shadow, first is the decision that applies to the call.
func (s *Server) processAssessedCall(ctx context.Context, logger *slog.Logger, state *requestState, body *extprocv3.HttpBody, opaInput authorization.OPAInput, call *toolCall, first *authorization.OPADecision) *extprocv3.ProcessingResponse {
	mode := s.assessor.Mode()
	shadow := mode == extprocconfig.AssessmentModeShadow
	finding := s.assessmentGate.Find(ctx, call.invocation)
	if finding.Failed() {
		if shadow && first.Action != authorization.ActionApprovalRequired {
			return s.applyDecision(ctx, logger, state, body, opaInput, first)
		}
		if state.grantContext != nil {
			if response, expired := s.grantContextExpired(ctx, logger, state.grantContext); expired {
				return response
			}
		}
		return approvalResponse(s.assessmentGate.Apply(ctx, call.invocation, finding), call.rawID, body)
	}

	assessed := s.assessor.NotRequired()
	var attempt *assessment.Attempt
	workCtx := ctx
	if !finding.Exists {
		attempt = s.assessor.Assess(ctx, assessment.Call{
			Partition:    toolPartition(state),
			TargetServer: state.targetServerName,
			Tool:         call.invocation.ToolName,
			Arguments:    call.invocation.Arguments,
		})
		defer attempt.Finish(assessment.OutcomeDenied)
		workCtx, assessed = attempt.Context(), attempt.Assessment()
	}

	var used *assessment.PolicyResult
	if shadow {
		result := policyResult(first, call.evaluation)
		used = &result
	}
	var expiredResponse *extprocv3.ProcessingResponse
	ruling := assessment.Rule(workCtx, mode, assessed.Status, used, assessment.Steps{
		PermitExpired: func() bool {
			if state.grantContext == nil {
				return false
			}
			var expired bool
			expiredResponse, expired = s.grantContextExpired(workCtx, logger, state.grantContext)
			return expired
		},
		Evaluate: func(ctx context.Context) assessment.PolicyResult {
			evaluation := s.assessor.NewEvaluation(assessed)
			decision, err := s.authorizer.Evaluate(assessment.WithEvaluation(ctx, evaluation), opaInput)
			if err != nil {
				logDiagnostic(ctx, logger, slog.LevelError, "opa evaluation error — denying", NewDiagnostic(StageClientAuthorization, DetailPolicyEvaluationFailed))
				return assessment.PolicyResult{Action: assessment.ActionDeny, Reasons: []string{"authorization evaluation failed"}}
			}
			return policyResult(decision, evaluation)
		},
		Denial: func(ctx context.Context) assessment.DenialState {
			var budget time.Duration
			if attempt != nil {
				budget = attempt.ReadBudget(s.cfg.ToolApprovals.RequestTimeout)
			}
			switch s.assessmentGate.Denial(ctx, call.invocation, budget) {
			case approval.DenialPermanent:
				return assessment.DenialPermanent
			case approval.DenialOfCall:
				return assessment.DenialOfCall
			case approval.DenialAbsent:
				return assessment.DenialAbsent
			case approval.DenialUnknown:
			}
			return assessment.DenialUnknown
		},
	})
	if attempt != nil {
		attempt.Finish(ruling.Outcome)
	}

	switch {
	case ruling.PermitExpired:
		return expiredResponse
	case ruling.Outcome == assessment.OutcomeAutomaticApproval || ruling.Outcome == assessment.OutcomeAllowed:
		logDiagnostic(ctx, logger, slog.LevelDebug, "opa allowed request, echoing body", SuccessDiagnostic(ExchangeUnknown))
		return echoRequestBody(body)
	case ruling.Outcome == assessment.OutcomeHumanReview:
		call.invocation.Description, call.invocation.RiskLevel = ruling.Description, ruling.RiskLevel
		return approvalResponse(s.assessmentGate.Apply(ctx, call.invocation, finding), call.rawID, body)
	default:
		logDiagnostic(ctx, logger, slog.LevelInfo, "opa denied request", NewDiagnostic(StageClientAuthorization, DetailPolicyDenied))
		return accessDeniedResponse(ruling.Reasons)
	}
}

func policyResult(decision *authorization.OPADecision, evaluation *assessment.Evaluation) assessment.PolicyResult {
	result := assessment.PolicyResult{Action: assessment.Action(decision.Action), Reasons: decision.Reasons, Called: evaluation.Called()}
	if decision.ApprovalContext != nil {
		result.Description, result.RiskLevel = decision.ApprovalContext.Description, decision.ApprovalContext.RiskLevel
	}
	return result
}

func approvalResponse(outcome approval.Outcome, rawID json.RawMessage, body *extprocv3.HttpBody) *extprocv3.ProcessingResponse {
	switch {
	case outcome.Proceed:
		return echoRequestBody(body)
	case outcome.URL != "":
		return urlElicitationResponse(outcome.URL, "approval required", rawID)
	default:
		return accessDeniedResponse([]string{outcome.Reason})
	}
}

// toolPartition selects the tool definitions that belong to the authorization of the request.
func toolPartition(state *requestState) assessment.Partition {
	source := assessment.PartitionSource{
		SubjectCategory: state.subjectCategory,
		Principal:       state.principal,
		AgentID:         state.agentID,
		ResourceURI:     state.resourceURI,
		ExchangeID:      state.exchangeHandle.identifier(),
	}
	if state.grantContext != nil {
		permit := state.grantContext.Context
		source.SubjectCategory, source.Principal, source.AgentID = permit.SubjectCategory, permit.Principal, permit.Agent.ID
		source.Grant = &assessment.GrantRevision{
			ID:        permit.Grant.ID,
			UpdatedAt: permit.Grant.UpdatedAt,
			Version:   permit.Grant.Version,
			Scopes:    permit.Resource.Scopes,
		}
		for _, capability := range permit.GrantedCapabilities {
			source.Grant.CapabilityIDs = append(source.Grant.CapabilityIDs, capability.ID)
		}
	}
	return assessment.NewPartition(source)
}

// toolListing observes the response to a forwarded tools/list request.
type toolListing struct {
	recorder *assessment.ListingRecorder
	started  bool
}

// newToolListing returns nil if the request is not a standalone tools/list request.
func (s *Server) newToolListing(state *requestState, opaInput authorization.OPAInput) *toolListing {
	if !s.assessmentEnabled() || state.protocol != "mcp" {
		return nil
	}
	message, _ := opaInput["parsed_body"].(map[string]any)
	if message["method"] != "tools/list" {
		return nil
	}
	switch message["id"].(type) {
	case string, json.Number:
	default:
		return nil
	}
	params, _ := message["params"].(map[string]any)
	return &toolListing{recorder: s.assessor.RecordListing(assessment.ListingRequest{
		Partition:    toolPartition(state),
		TargetServer: state.targetServerName,
		RequestID:    message["id"],
		Paged:        params["cursor"] != nil,
	})}
}

func (l *toolListing) headers(headers *extprocv3.HttpHeaders) {
	l.started = true
	values := extractAllHeaders(headers)
	l.recorder.Headers(values[":status"], values["content-type"], values["content-encoding"])
}
