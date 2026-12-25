package oauth2session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// clientSecretBasic is client authentication in the Authorization header.
type clientSecretBasic struct {
	clientID     string
	clientSecret model.Secret
}

// serviceAccountTokenRequest is one token request to a provider's token endpoint. The caller
// builds the grant and the client authentication; the request owns everything after that.
type serviceAccountTokenRequest struct {
	// client must not follow redirects, because the request carries a credential.
	client   *http.Client
	endpoint string
	// form holds every parameter except scope.
	form url.Values
	// basic is nil when the client authenticates otherwise.
	basic *clientSecretBasic
	// scopes are the effective scopes; they are the scopes the token must carry.
	scopes []string
	// scopeParameter sends the scopes as the scope parameter.
	scopeParameter bool
	now            func() time.Time
}

// Causes of a failed token request. They are constant: a transport error can hold the endpoint's
// query, and everything the provider sends is untrusted.
var (
	errTokenEndpointInvalid     = errors.New("token endpoint is not a usable URL")
	errTokenEndpointUnreachable = errors.New("token endpoint did not answer")
	errTokenRequestRefused      = errors.New("token endpoint refused the request")
	errTokenResponseUnusable    = errors.New("token response is not a usable Bearer token for the requested scopes")
)

func tokenRequestError(detail ErrorDetail, status int, oauthCode string, cause error) *OperationError {
	return NewOperationError(NewErrorMetadata(OperationServiceAccountToken, detail).WithProviderResponse(status, oauthCode), cause)
}

// send makes one attempt and returns the provider's token. A failure is an *OperationError of
// operation service_account_token that holds no text of the provider.
func (r serviceAccountTokenRequest) send(ctx context.Context) (*ServiceAccountToken, error) {
	ctx, span := otel.Tracer("oauth2session").Start(ctx, "oauth2session.service_account_token_request", trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	token, failure := r.exchange(ctx)
	if failure != nil {
		span.SetAttributes(attribute.String("error.type", string(failure.Metadata().Detail())))
		span.SetStatus(codes.Error, "service-account token request failed")
		return nil, failure
	}
	return token, nil
}

func (r serviceAccountTokenRequest) exchange(ctx context.Context) (*ServiceAccountToken, *OperationError) {
	scopes := sortedUnique(r.scopes)
	if r.scopeParameter && len(scopes) > 0 {
		r.form.Set("scope", strings.Join(scopes, " "))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, strings.NewReader(r.form.Encode()))
	if err != nil {
		return nil, tokenRequestError(DetailConfiguration, 0, "", errTokenEndpointInvalid)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	if r.basic != nil {
		secret, err := r.basic.clientSecret.GetPlaintext()
		if err != nil {
			return nil, tokenRequestError(DetailInternalUnclassified, 0, "", errors.New("client secret is not decrypted"))
		}
		request.SetBasicAuth(url.QueryEscape(r.basic.clientID), url.QueryEscape(secret))
	}
	requestedAt := r.now()
	response, err := r.client.Do(request)
	if err != nil {
		return nil, tokenRequestError(DetailProviderUnavailable, 0, "", errTokenEndpointUnreachable)
	}
	defer func() { _ = response.Body.Close() }()
	switch {
	case response.StatusCode >= 200 && response.StatusCode <= 299:
		return readServiceAccountToken(response, scopes, requestedAt)
	case response.StatusCode < 400:
		return nil, tokenRequestError(DetailProviderResponseInvalid, response.StatusCode, "", errTokenResponseUnusable)
	}
	code, _, err := readTokenErrorCode(response.Body)
	if err != nil {
		return nil, tokenRequestError(DetailProviderUnavailable, response.StatusCode, "", errTokenEndpointUnreachable)
	}
	return nil, tokenRequestError(tokenEndpointErrorDetail(response.StatusCode, code), response.StatusCode, code, errTokenRequestRefused)
}

// readServiceAccountToken reads a success answer. Members the broker does not use, such as a
// refresh token, are dropped.
func readServiceAccountToken(response *http.Response, scopes []string, requestedAt time.Time) (*ServiceAccountToken, *OperationError) {
	invalid := func() (*ServiceAccountToken, *OperationError) {
		return nil, tokenRequestError(DetailProviderResponseInvalid, response.StatusCode, "", errTokenResponseUnusable)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, maxTokenResponseBytes+1))
	if err != nil {
		return nil, tokenRequestError(DetailProviderUnavailable, response.StatusCode, "", errTokenEndpointUnreachable)
	}
	if len(content) > maxTokenResponseBytes {
		return invalid()
	}
	var body struct {
		AccessToken string           `json:"access_token"`
		TokenType   string           `json:"token_type"`
		ExpiresIn   *lifetimeSeconds `json:"expires_in"`
		Scope       *string          `json:"scope"`
	}
	if err := json.Unmarshal(content, &body); err != nil {
		return invalid()
	}
	if body.AccessToken == "" || !strings.EqualFold(body.TokenType, "Bearer") {
		return invalid()
	}
	token := &ServiceAccountToken{AccessToken: model.NewPlaintextSecret(body.AccessToken), TokenType: "Bearer", Scopes: scopes}
	if body.ExpiresIn != nil {
		if *body.ExpiresIn <= 0 {
			return invalid()
		}
		expiresAt := requestedAt.Add(time.Duration(*body.ExpiresIn) * time.Second)
		token.ExpiresAt = &expiresAt
	}
	if body.Scope != nil {
		token.Scopes = sortedUnique(strings.Fields(*body.Scope))
		for _, scope := range scopes {
			if !slices.Contains(token.Scopes, scope) {
				return invalid()
			}
		}
	}
	return token, nil
}
