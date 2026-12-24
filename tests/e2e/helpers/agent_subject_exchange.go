package helpers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
)

// RFC 8693 and RFC 7523 values of the token requests in
// specs/20261218-123735-agent-token-exchange/spec.md.
const (
	TokenExchangeGrantType = "urn:ietf:params:oauth:grant-type:token-exchange"        // #nosec G101 -- RFC 8693 grant type URI, not a credential.
	AccessTokenTokenType   = "urn:ietf:params:oauth:token-type:access_token"          // #nosec G101 -- RFC 8693 token type URI, not a credential.
	JWTTokenType           = "urn:ietf:params:oauth:token-type:jwt"                   // #nosec G101 -- RFC 8693 token type URI, not a credential.
	JWTBearerAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" // #nosec G101 -- RFC 7523 assertion type URI, not a credential.
)

// AgentSubjectExchangeForm returns the token exchange of Journey 1 step 2: the subject token, the
// gateway's client assertion and the protected resource.
func AgentSubjectExchangeForm(subjectToken, clientAssertion, resource string) url.Values {
	return url.Values{
		"grant_type":            {TokenExchangeGrantType},
		"subject_token":         {subjectToken},
		"subject_token_type":    {AccessTokenTokenType},
		"client_assertion":      {clientAssertion},
		"client_assertion_type": {JWTBearerAssertionType},
		"resource":              {resource},
	}
}

// AgentSubjectImpersonationForm returns the impersonation request of Journey 2 step 1: a workload
// acts as the target agent, whose UUID ends the audience.
func AgentSubjectImpersonationForm(audiencePrefix string, target id.AgentID, clientAssertion, actorToken, subjectToken string) url.Values {
	return url.Values{
		"grant_type":            {TokenExchangeGrantType},
		"audience":              {audiencePrefix + "/" + target.String()},
		"client_assertion_type": {JWTBearerAssertionType},
		"client_assertion":      {clientAssertion},
		"actor_token_type":      {JWTTokenType},
		"actor_token":           {actorToken},
		"subject_token_type":    {JWTTokenType},
		"subject_token":         {subjectToken},
	}
}

// PostTokenForm posts a form to the end-user token endpoint and reads the whole response.
func PostTokenForm(server *bootstrap.TestServer, form url.Values) (CapturedResponse, error) {
	response, err := server.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return CapturedResponse{}, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return CapturedResponse{}, err
	}
	return CapturedResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Body: body}, nil
}

// AccessTokenFromForm posts a token request and returns the access token of a 200 response.
func AccessTokenFromForm(server *bootstrap.TestServer, form url.Values) (string, error) {
	response, err := PostTokenForm(server, form)
	if err != nil {
		return "", err
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token request: expected 200, got %d: %s", response.StatusCode, response.Body)
	}
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(response.Body, &body); err != nil {
		return "", err
	}
	if body.AccessToken == "" {
		return "", fmt.Errorf("token response carries no access_token")
	}
	return body.AccessToken, nil
}

// ClientCredentialsSelfToken creates the agent's broker client credentials through the Admin API
// and returns the self token of a client_credentials grant (Journey 1 step 1).
func ClientCredentialsSelfToken(admin, enduser *bootstrap.TestServer, operator string, agentID id.AgentID) (string, error) {
	response, err := admin.AuthenticatedPOST("/api/agents/"+agentID.String()+"/client-credentials", operator, "application/json", nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("client credentials: expected 201 or 200, got %d", response.StatusCode)
	}
	var credentials struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(response.Body).Decode(&credentials); err != nil {
		return "", err
	}
	clientID := credentials.ClientID
	if clientID == "" {
		clientID = agentID.String()
	}
	return AccessTokenFromForm(enduser, url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {credentials.ClientSecret},
	})
}

// EvaluateDelegation asks the delegation check of Journey 1 step 2 with the gateway's assertion.
func EvaluateDelegation(server *bootstrap.TestServer, assertion, subjectToken, resource string) (*AuthZENResponse, error) {
	return DoAuthZENEvaluation(HTTPClient(), server.BaseURL(), assertion, "", AuthZENEvaluationBody(subjectToken, resource, nil))
}
