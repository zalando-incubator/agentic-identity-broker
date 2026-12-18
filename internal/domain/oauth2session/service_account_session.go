package oauth2session

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Exchange-time conditions of a service-account token. The token exchange maps the first four
// to agent-subject denials and the others to server errors.
var (
	// ErrServiceAccountGone means the linked account no longer exists for the service.
	ErrServiceAccountGone = errors.New("linked service account is gone")
	// ErrServiceAccountCeilingExceeded means the effective scopes are not within the full account's ceiling.
	ErrServiceAccountCeilingExceeded = errors.New("effective scopes exceed the service account ceiling")
	// ErrServiceAccountKindUnsupported means no ceiling grammar or token source exists for the account's kind.
	ErrServiceAccountKindUnsupported = errors.New("service account kind is unsupported")
	// ErrServiceAccountNotReady means the account's status is not ready, such as an expired stored JWT.
	ErrServiceAccountNotReady = errors.New("service account is not ready")
	// ErrServiceAccountDecryption means the account's credential could not be decrypted or decoded.
	ErrServiceAccountDecryption = errors.New("service account credential cannot be decrypted")
	// ErrServiceAccountUnavailable means the account could not be read.
	ErrServiceAccountUnavailable = errors.New("service account cannot be read")
)

// ServiceAccountReader reads one service account with its encrypted credential.
type ServiceAccountReader interface {
	Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error)
}

// ServiceAccountTokenRequest names what the agent-subject decision authorized: the agent, the
// service, the linked account and the effective scopes.
type ServiceAccountTokenRequest struct {
	AgentID         id.AgentID
	ServiceID       id.ServiceID
	AccountID       id.ServiceAccountID
	EffectiveScopes []string
}

// ServiceAccountTokenResult is the token handed out for an agent-subject exchange.
type ServiceAccountTokenResult struct {
	Token       ServiceAccountToken
	SessionID   id.SessionID
	AccountKind model.ServiceAccountKind
	// ExcessScopes are the scopes the token carries beyond the effective scopes, sorted.
	ExcessScopes []string
}

// ServiceAccountSessionService obtains and caches the tokens of linked service accounts in
// agent-kind sessions (Service Account Sessions). It never reads or writes human state.
type ServiceAccountSessionService struct {
	sessions  ports.ServiceAccountSessionRepository
	accounts  ServiceAccountReader
	encryptor ports.EncryptionPort
	sources   map[model.ServiceAccountKind]TokenSource
	now       func() time.Time
	logger    *slog.Logger
}

// NewServiceAccountSessionService creates the service.
func NewServiceAccountSessionService(
	sessions ports.ServiceAccountSessionRepository,
	accounts ServiceAccountReader,
	encryptor ports.EncryptionPort,
	sources map[model.ServiceAccountKind]TokenSource,
	now func() time.Time,
	logger *slog.Logger,
) (*ServiceAccountSessionService, error) {
	switch {
	case sessions == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: sessions must not be nil")
	case accounts == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: accounts must not be nil")
	case encryptor == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: encryptor must not be nil")
	case now == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: now must not be nil")
	case logger == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: logger must not be nil")
	}
	return &ServiceAccountSessionService{
		sessions:  sessions,
		accounts:  accounts,
		encryptor: encryptor,
		sources:   sources,
		now:       now,
		logger:    logger,
	}, nil
}

// ServiceAccountToken returns a token of the linked account for the agent-subject exchange.
func (s *ServiceAccountSessionService) ServiceAccountToken(context.Context, ServiceAccountTokenRequest) (*ServiceAccountTokenResult, error) {
	return nil, errors.New("service-account session service is not implemented")
}
