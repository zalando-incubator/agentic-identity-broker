package oauth2session

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// clientSecretBasic is client authentication in the Authorization header.
type clientSecretBasic struct {
	clientID     string
	clientSecret string
}

// serviceAccountTokenRequest is one token request to a provider's token endpoint.
type serviceAccountTokenRequest struct {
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

func (r serviceAccountTokenRequest) send(context.Context) (*ServiceAccountToken, error) {
	return &ServiceAccountToken{}, nil
}
