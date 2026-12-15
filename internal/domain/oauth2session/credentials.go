package oauth2session

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"golang.org/x/oauth2"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

const (
	credentialOperationInitiation = "authorization_initiation"
	credentialOperationExchange   = "code_exchange"
	credentialOperationRefresh    = "refresh"
	// credentialOperationTokenRelease is the release of a stored access token, where the broker
	// compares a filesystem service's client-ID file with the session's Established Client ID.
	credentialOperationTokenRelease = "token_release"
)

func credentialSourceEligible(entity *model.ThirdpartyOAuth2ProviderEntity) bool {
	return !entity.IsPublicClient() && !entity.IsCIMDConfidentialClient() && entity.Flavor != model.OAuth2FlavorGoogle
}

// clientIDDigest is the fixed-size digest that authorization state seals for the service kinds
// that do not seal the full client ID.
func clientIDDigest(clientID id.ClientID) string {
	sum := sha256.Sum256([]byte(clientID))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// selectCredentials acquires credentials for one operation without changing the provider.
// Only initiation may establish a new identity; exchange and refresh must retain theirs, given
// as the full established client ID or, for a callback, the sealed digest of it.
func (s *OAuth2SessionService) selectCredentials(
	ctx context.Context,
	entity *model.ThirdpartyOAuth2ProviderEntity,
	operation string,
	established *id.ClientID,
	establishedDigest string,
) (clientID id.ClientID, clientSecret string, err error) {
	candidate := *entity
	if candidate.CredentialSource == "" && !candidate.CredentialSourceProvided {
		candidate.CredentialSource = model.CredentialSourceStored
	}
	errorOperation := OperationCodeExchange
	if operation == credentialOperationRefresh {
		errorOperation = OperationRefresh
	}
	defer func() {
		if errors.Is(err, model.ErrCredentialSourceUnavailable) {
			err = sessionOperationError(ctx, errorOperation, DetailCredentialSourceUnavailable, err)
			if ctx.Value(lockedRefreshContextKey{}) != true {
				s.auditCredentialSourceFailure(ctx, candidate.ID, operation, err)
			}
		} else if err == nil && candidate.CredentialSource == model.CredentialSourceFilesystem {
			s.logger.InfoContext(ctx, "oauth2 credential files selected",
				"event", "session.oauth2.credential_files_used",
				"service_id", candidate.ID,
				"operation", operation,
				"outcome", "used")
		}
	}()
	if err := candidate.ValidateOutboundCredentials(); err != nil {
		return "", "", sessionOperationError(ctx, errorOperation, DetailConfiguration, errors.Join(ErrInvalidConfiguration, err))
	}

	clientID = candidate.ClientID
	if candidate.CredentialSource == model.CredentialSourceFilesystem {
		binding, ok := s.config.CredentialFiles[*candidate.CanonicalID]
		if !ok {
			return "", "", model.NewCredentialSourceError(model.CredentialSourceReasonMissingBinding)
		}
		if s.credentialFileReader == nil {
			return "", "", model.NewCredentialSourceError(model.CredentialSourceReasonReadFailed)
		}
		var selectedID string
		if operation == credentialOperationInitiation {
			selectedID, err = s.credentialFileReader.ReadClientID(binding.ClientIDFile)
		} else {
			selectedID, clientSecret, err = s.credentialFileReader.ReadPair(binding.ClientIDFile, binding.ClientSecretFile)
		}
		if err != nil {
			return "", "", err
		}
		clientID = id.ClientID(selectedID)
	} else if operation != credentialOperationInitiation && !candidate.IsPublicClient() && !candidate.IsCIMDConfidentialClient() {
		clientSecret, err = candidate.Secret.GetPlaintext()
		if err != nil {
			return "", "", sessionOperationError(ctx, errorOperation, DetailDecryptionFailed, fmt.Errorf("provider secret not in plaintext state; ensure entity was fetched via ThirdpartyOAuth2ProviderService.Get: %w", err))
		}
	}

	if operation != credentialOperationInitiation {
		if err := checkEstablishedIdentity(&candidate, clientID, established, establishedDigest); err != nil {
			return "", "", err
		}
	}
	return clientID, clientSecret, nil
}

// checkEstablishedIdentity compares the selected client ID with the established identity for
// every service kind. Without one, only kinds that never sealed an identity and legacy,
// never-transitioned stored services proceed.
func checkEstablishedIdentity(candidate *model.ThirdpartyOAuth2ProviderEntity, clientID id.ClientID, established *id.ClientID, establishedDigest string) error {
	switch {
	case established != nil && established.IsZero():
		return model.NewCredentialSourceError(model.CredentialSourceReasonIdentityMissing)
	case established != nil:
		if clientID != *established {
			return model.NewCredentialSourceError(model.CredentialSourceReasonIdentityMismatch)
		}
	case establishedDigest != "":
		if clientIDDigest(clientID) != establishedDigest {
			return model.NewCredentialSourceError(model.CredentialSourceReasonIdentityMismatch)
		}
	case credentialSourceEligible(candidate) && (candidate.CredentialSource != model.CredentialSourceStored || candidate.CredentialSourceTransitioned):
		return model.NewCredentialSourceError(model.CredentialSourceReasonIdentityMissing)
	}
	return nil
}

// compareFileClientID runs steps 3 and 4 of a client-ID check at use for a filesystem service
// (contracts/session-invalidation.md §2). It reads only the client-ID file and returns the
// identity reason when the file value differs from the Established Client ID or none is
// recorded. A read failure returns the credential source error.
func (s *OAuth2SessionService) compareFileClientID(canonicalID *string, established *id.ClientID) (model.CredentialSourceReason, error) {
	if canonicalID == nil {
		return "", model.NewCredentialSourceError(model.CredentialSourceReasonMissingBinding)
	}
	binding, ok := s.config.CredentialFiles[*canonicalID]
	if !ok {
		return "", model.NewCredentialSourceError(model.CredentialSourceReasonMissingBinding)
	}
	if s.credentialFileReader == nil {
		return "", model.NewCredentialSourceError(model.CredentialSourceReasonReadFailed)
	}
	clientID, err := s.credentialFileReader.ReadClientID(binding.ClientIDFile)
	if err != nil {
		return "", err
	}
	switch {
	case established == nil || established.IsZero():
		return model.CredentialSourceReasonIdentityMissing, nil
	case id.ClientID(clientID) != *established:
		return model.CredentialSourceReasonIdentityMismatch, nil
	}
	return "", nil
}

// fileIdentityReason reports the identity reason of a credential source error from a pair read.
func fileIdentityReason(err error) model.CredentialSourceReason {
	var sourceError *model.CredentialSourceError
	if errors.As(err, &sourceError) && (sourceError.Reason == model.CredentialSourceReasonIdentityMismatch || sourceError.Reason == model.CredentialSourceReasonIdentityMissing) {
		return sourceError.Reason
	}
	return ""
}

// serviceBindingMatches reports whether the post-lock service binding is the one that a
// file-detected comparison used.
func serviceBindingMatches(binding *storage.ServiceBindingSnapshot, service *model.ThirdpartyOAuth2ProviderEntity) bool {
	if binding == nil || service == nil {
		return false
	}
	if binding.Version != service.Version || effectiveCredentialSource(binding.CredentialSource) != effectiveCredentialSource(service.CredentialSource) {
		return false
	}
	if binding.CanonicalID == nil || service.CanonicalID == nil {
		return binding.CanonicalID == nil && service.CanonicalID == nil
	}
	return *binding.CanonicalID == *service.CanonicalID
}

func effectiveCredentialSource(source model.CredentialSource) model.CredentialSource {
	if source == "" {
		return model.CredentialSourceStored
	}
	return source
}

// lockedRefreshContextKey marks a refresh that runs under the session lock. Its credential source
// failures are audited after the transaction ends, not by selectCredentials.
type lockedRefreshContextKey struct{}

// errClientIDInvalidationAudited marks a Client-ID Invalidation failure whose
// session.oauth2.credential_source_failed record already reports it.
var errClientIDInvalidationAudited = errors.New("client ID invalidation audited")

func (s *OAuth2SessionService) auditCredentialSourceFailure(ctx context.Context, serviceID id.ServiceID, operation string, err error) {
	reason := model.CredentialSourceReasonReadFailed
	var sourceError *model.CredentialSourceError
	if errors.As(err, &sourceError) {
		reason = sourceError.Reason
	}
	s.auditCredentialSourceReason(ctx, serviceID, operation, reason, err)
}

// auditCredentialSourceReason records a credential source failure. err supplies only the bounded
// failure metadata. A client-ID difference is a fail-closed denial and logs at Warn; a source
// that cannot be read needs operator action and logs at Error.
func (s *OAuth2SessionService) auditCredentialSourceReason(ctx context.Context, serviceID id.ServiceID, operation string, reason model.CredentialSourceReason, err error, sessionAttrs ...any) {
	level := slog.LevelError
	if reason == model.CredentialSourceReasonIdentityMismatch || reason == model.CredentialSourceReasonIdentityMissing {
		level = slog.LevelWarn
	}
	attrs := append([]any{
		"event", "session.oauth2.credential_source_failed",
		"service_id", serviceID,
		"operation", operation,
		"outcome", "failed",
		"reason", reason,
		"oauth2_session", sessionFailureMetadata(err),
	}, sessionAttrs...)
	s.logger.Log(ctx, level, "oauth2 credential source unavailable", attrs...)
}

// committedClientIDInvalidation records a Client-ID Invalidation that the broker committed to a
// session, with the session and its owner, and returns the failure. The failure carries
// errClientIDInvalidationAudited, so refresh logging does not record it a second time.
func (s *OAuth2SessionService) committedClientIDInvalidation(ctx context.Context, operation Operation, principal id.Principal, sessionID id.SessionID, serviceID id.ServiceID, credentialOperation string, reason model.CredentialSourceReason) error {
	failure := sessionOperationError(ctx, operation, DetailClientIDInvalidated,
		errors.Join(ErrClientIDInvalidated, ErrReauthenticationRequired, ErrRefreshNotAvailable, errClientIDInvalidationAudited))
	s.auditCredentialSourceReason(ctx, serviceID, credentialOperation, reason, failure,
		"session_id", sessionID.String(), "principal", principal)
	return failure
}

func (s *OAuth2SessionService) auditCredentialProviderRejection(ctx context.Context, serviceID id.ServiceID, operation string) {
	s.logger.WarnContext(ctx, "oauth2 provider rejected selected credentials",
		"event", "session.oauth2.credential_provider_rejected",
		"service_id", serviceID,
		"operation", operation,
		"outcome", "rejected",
		"reason", "provider_rejected")
}

func credentialProviderRejected(err error) bool {
	var responseError *oauth2.RetrieveError
	if !errors.As(err, &responseError) || responseError.Response == nil {
		return false
	}
	status := responseError.Response.StatusCode
	return status >= 400 && status < 500 && status != http.StatusTooManyRequests && (status == http.StatusUnauthorized ||
		responseError.ErrorCode == "invalid_client" || responseError.ErrorCode == "unauthorized_client")
}
