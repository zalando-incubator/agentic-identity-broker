package tokenexchange

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwtclaims"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
)

type ApprovalAuthorizer interface {
	Authorize(context.Context, ApprovalAuthorizationRequest) (ApprovalIdentity, error)
}

type ApprovalAuthorizationRequest struct {
	Operation       string
	SubjectToken    string
	ClientAssertion string
	PrincipalFilter id.Principal
	HTTP            policyenvelope.RequestAttributes
}

func (ApprovalAuthorizationRequest) LogValue() slog.Value { return slog.StringValue("[REDACTED]") }

func (ApprovalAuthorizationRequest) String() string               { return "[REDACTED]" }
func (ApprovalAuthorizationRequest) GoString() string             { return "[REDACTED]" }
func (ApprovalAuthorizationRequest) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }

type ApprovalIdentity struct {
	Principal       id.Principal
	AgentID         id.AgentID
	GatewayClientID string
}

type ApprovalAuthorizationError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *ApprovalAuthorizationError) Error() string { return e.Message }
func (e *ApprovalAuthorizationError) Unwrap() error { return e.Cause }

type ApprovalJWTValidator interface {
	ValidateSubjectToken(context.Context, string) (jwt.Token, error)
	ValidateClientAssertion(context.Context, string) (jwt.Token, error)
}

type ApprovalIdentityExtractor interface {
	ExtractPrincipal(map[string]any) (id.Principal, error)
	IsAgentSubject(map[string]any) (bool, error)
	ExtractAgentID(map[string]any) (string, error)
}

type ApprovalAuthorizationService struct {
	validator ApprovalJWTValidator
	extractor ApprovalIdentityExtractor
	policy    CallerPolicy
}

func NewApprovalAuthorizationService(validator ApprovalJWTValidator, extractor ApprovalIdentityExtractor, policy CallerPolicy) *ApprovalAuthorizationService {
	return &ApprovalAuthorizationService{validator: validator, extractor: extractor, policy: policy}
}

func (s *ApprovalAuthorizationService) Authorize(ctx context.Context, req ApprovalAuthorizationRequest) (ApprovalIdentity, error) {
	switch req.Operation {
	case "approval_create", "approval_sync", "approval_consume":
	default:
		return ApprovalIdentity{}, approvalUnavailable("approval operation is unavailable", nil)
	}
	if s == nil || s.validator == nil || s.extractor == nil || (req.Operation != "approval_consume" && s.policy == nil) {
		return ApprovalIdentity{}, approvalUnavailable("approval authorization is unavailable", nil)
	}
	subjectClaims, clientClaims, identity, err := s.validateCredentials(ctx, req)
	if err != nil {
		return ApprovalIdentity{}, err
	}
	if req.Operation != "approval_sync" {
		identity.Principal, identity.AgentID, err = s.extractHumanIdentity(subjectClaims)
		if err != nil {
			return ApprovalIdentity{}, err
		}
	}
	if req.Operation == "approval_consume" {
		return ApprovalIdentity{Principal: identity.Principal}, nil
	}
	request := CELRequestContext{GrantType: req.Operation, Principal: identity.Principal}
	if req.Operation == "approval_sync" {
		request.Principal = req.PrincipalFilter
	} else {
		request.AgentID = identity.AgentID.String()
	}
	_, err = s.policy.Authorize(ctx, CallerPolicyInput{
		Type: "tool_approval", Operation: strings.TrimPrefix(req.Operation, "approval_"), HTTP: req.HTTP, ClientClaims: clientClaims,
		SubjectClaims: subjectClaims, Request: request,
	})
	if err != nil {
		return ApprovalIdentity{}, approvalCredentialError(err, "client assertion not authorized", "client assertion authorization is unavailable")
	}
	return identity, nil
}

func (s *ApprovalAuthorizationService) validateCredentials(ctx context.Context, req ApprovalAuthorizationRequest) (map[string]any, map[string]any, ApprovalIdentity, error) {
	subjectClaims, clientClaims := map[string]any{}, map[string]any{}
	identity := ApprovalIdentity{}
	var actor id.Principal
	if req.Operation != "approval_sync" {
		if strings.TrimSpace(req.SubjectToken) == "" {
			return nil, nil, identity, approvalUnauthorized("missing subject token", nil)
		}
		token, err := s.validator.ValidateSubjectToken(ctx, req.SubjectToken)
		if err != nil {
			return nil, nil, identity, approvalCredentialError(err, "invalid subject token", "subject token validation is unavailable")
		}
		subjectClaims = jwtclaims.FromToken(token)
		subject, _ := token.Subject()
		actor = id.Principal(subject)
	}
	if req.Operation != "approval_consume" {
		if strings.TrimSpace(req.ClientAssertion) == "" {
			return nil, nil, identity, approvalUnauthorized("missing client assertion", nil)
		}
		token, err := s.validator.ValidateClientAssertion(ctx, req.ClientAssertion)
		if err != nil {
			return nil, nil, identity, approvalCredentialError(err, "invalid client assertion", "client assertion validation is unavailable")
		}
		identity.GatewayClientID, _ = token.Subject()
		if strings.TrimSpace(identity.GatewayClientID) == "" {
			return nil, nil, ApprovalIdentity{}, approvalUnauthorized("client assertion subject is missing", nil)
		}
		clientClaims = jwtclaims.FromToken(token)
	}
	_, _ = security.FinalizeCaptureHolder(ctx, actor, identity.GatewayClientID)
	return subjectClaims, clientClaims, identity, nil
}

func (s *ApprovalAuthorizationService) extractHumanIdentity(claims map[string]any) (id.Principal, id.AgentID, error) {
	agentSubject, err := s.extractor.IsAgentSubject(claims)
	if err != nil {
		return "", id.AgentID{}, approvalUnavailable("agent-subject detection is unavailable", err)
	}
	if agentSubject {
		return "", id.AgentID{}, &ApprovalAuthorizationError{Status: 403, Code: "forbidden", Message: "agent-subject tokens cannot authenticate approval requests", Cause: ErrAgentSubjectToken}
	}
	principal, err := s.extractor.ExtractPrincipal(claims)
	if err != nil || principal == "" {
		return "", id.AgentID{}, approvalUnauthorized("subject token principal extraction failed", err)
	}
	agent, err := s.extractor.ExtractAgentID(claims)
	if err != nil {
		return "", id.AgentID{}, approvalUnauthorized("subject token agent extraction failed", err)
	}
	agentID, err := id.ParseAgentID(agent)
	if err != nil {
		return "", id.AgentID{}, approvalUnauthorized("subject token agent identity is invalid", err)
	}
	return principal, agentID, nil
}

func approvalCredentialError(err error, unauthorized, unavailable string) *ApprovalAuthorizationError {
	var tokenErr *TokenExchangeError
	if errors.As(err, &tokenErr) && tokenErr.HTTPStatus() >= 500 {
		return approvalUnavailable(unavailable, err)
	}
	return approvalUnauthorized(unauthorized, err)
}

func approvalUnauthorized(message string, cause error) *ApprovalAuthorizationError {
	return &ApprovalAuthorizationError{Status: 401, Code: "unauthorized", Message: message, Cause: cause}
}

func approvalUnavailable(message string, cause error) *ApprovalAuthorizationError {
	return &ApprovalAuthorizationError{Status: 503, Code: "service_unavailable", Message: message, Cause: cause}
}
