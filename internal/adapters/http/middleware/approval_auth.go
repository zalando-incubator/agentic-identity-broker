package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
)

const ApprovalClientAssertionHeaderName = "X-Client-Assertion"

type ApprovalAuthContext struct {
	Principal       id.Principal
	AgentID         id.AgentID
	GatewayClientID string
}

type approvalAuthContextKey struct{}

func ApprovalAuthFromContext(ctx context.Context) (ApprovalAuthContext, bool) {
	values, ok := ctx.Value(approvalAuthContextKey{}).(ApprovalAuthContext)
	return values, ok
}

func withApprovalAuthContext(ctx context.Context, values ApprovalAuthContext) context.Context {
	return context.WithValue(ctx, approvalAuthContextKey{}, values)
}

type ApprovalRequestAuthenticator struct {
	authorizer tokenexchange.ApprovalAuthorizer
}

func NewApprovalRequestAuthenticatorWithAuthorizer(authorizer tokenexchange.ApprovalAuthorizer) *ApprovalRequestAuthenticator {
	return &ApprovalRequestAuthenticator{authorizer: authorizer}
}

func RequireApprovalSubjectTokenAndClientAssertion(auth *ApprovalRequestAuthenticator) func(http.Handler) http.Handler {
	return requireApprovalAuthorization(auth, "approval_create")
}

func RequireApprovalClientAssertion(auth *ApprovalRequestAuthenticator) func(http.Handler) http.Handler {
	return requireApprovalAuthorization(auth, "approval_sync")
}

func RequireApprovalSubjectToken(auth *ApprovalRequestAuthenticator) func(http.Handler) http.Handler {
	return requireApprovalAuthorization(auth, "approval_consume")
}

func requireApprovalAuthorization(auth *ApprovalRequestAuthenticator, operation string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Sync reports a missing or malformed assertion before unconfigured validation;
			// create and consume report unconfigured validation first.
			var req tokenexchange.ApprovalAuthorizationRequest
			var err error
			if operation == "approval_sync" {
				req, err = parseApprovalAuthorization(r, operation)
			}
			if err == nil && (auth == nil || auth.authorizer == nil) {
				message := "approval subject token validation is not configured"
				if operation == "approval_sync" {
					message = "approval client assertion validation is not configured"
				}
				writeApprovalAuthError(w, http.StatusServiceUnavailable, "service_unavailable", message)
				return
			}
			if err == nil && operation != "approval_sync" {
				req, err = parseApprovalAuthorization(r, operation)
			}
			if err == nil {
				var identity tokenexchange.ApprovalIdentity
				identity, err = auth.authorizer.Authorize(r.Context(), req)
				if err == nil {
					ctx := r.Context()
					if identity.Principal != "" {
						ctx = principal.WithPrincipal(ctx, identity.Principal)
					}
					ctx = withApprovalAuthContext(ctx, ApprovalAuthContext(identity))
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
			}
			if !mapApprovalAuthError(w, err) {
				writeApprovalAuthError(w, http.StatusInternalServerError, "internal_error", "failed to authenticate approval request")
			}
		})
	}
}

func parseApprovalAuthorization(r *http.Request, operation string) (tokenexchange.ApprovalAuthorizationRequest, error) {
	req := tokenexchange.ApprovalAuthorizationRequest{Operation: operation, HTTP: policyenvelope.RequestAttributes{
		Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery,
		Protocol: r.Proto, ContentType: r.Header.Get("Content-Type"), Headers: r.Header.Clone(),
	}}
	var err error
	if operation == "approval_sync" {
		req.ClientAssertion, err = extractBearerToken(r.Header.Get("Authorization"), "client assertion")
		req.PrincipalFilter = id.Principal(strings.TrimSpace(r.URL.Query().Get("principal")))
	} else {
		req.SubjectToken, err = extractBearerToken(r.Header.Get("Authorization"), "subject token")
		if err == nil && operation == "approval_create" {
			req.ClientAssertion, err = extractTokenValue(r.Header.Get(ApprovalClientAssertionHeaderName), "client assertion")
		}
	}
	return req, err
}

func mapApprovalAuthError(w http.ResponseWriter, err error) bool {
	var authErr *tokenexchange.ApprovalAuthorizationError
	if !errors.As(err, &authErr) {
		return false
	}
	writeApprovalAuthError(w, authErr.Status, authErr.Code, authErr.Message)
	return true
}

func writeApprovalAuthError(w http.ResponseWriter, statusCode int, errCode, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": errCode, "message": message})
}

func newUnauthorizedApprovalAuthError(message string, cause error) *tokenexchange.ApprovalAuthorizationError {
	return &tokenexchange.ApprovalAuthorizationError{Status: http.StatusUnauthorized, Code: "unauthorized", Message: message, Cause: cause}
}

func extractBearerToken(headerValue, label string) (string, error) {
	if strings.TrimSpace(headerValue) == "" {
		return "", newUnauthorizedApprovalAuthError(fmt.Sprintf("missing %s", label), nil)
	}
	if !strings.HasPrefix(strings.ToLower(headerValue), "bearer ") {
		return "", newUnauthorizedApprovalAuthError(fmt.Sprintf("%s must be supplied as a Bearer token", label), nil)
	}
	tokenValue := strings.TrimSpace(headerValue[len("Bearer "):])
	if tokenValue == "" {
		return "", newUnauthorizedApprovalAuthError(fmt.Sprintf("missing %s", label), nil)
	}
	return tokenValue, nil
}

func extractTokenValue(rawValue, label string) (string, error) {
	trimmed := strings.TrimSpace(rawValue)
	if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") {
		trimmed = strings.TrimSpace(trimmed[len("Bearer "):])
	}
	if trimmed == "" {
		return "", newUnauthorizedApprovalAuthError(fmt.Sprintf("missing %s", label), nil)
	}
	return trimmed, nil
}
