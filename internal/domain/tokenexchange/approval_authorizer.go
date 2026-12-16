package tokenexchange

import (
	"context"
	"log/slog"

	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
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

func (*ApprovalAuthorizationService) Authorize(context.Context, ApprovalAuthorizationRequest) (ApprovalIdentity, error) {
	return ApprovalIdentity{}, &ApprovalAuthorizationError{Status: 503, Code: "service_unavailable", Message: "approval authorization is unavailable"}
}
