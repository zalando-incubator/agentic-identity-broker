package oauth2session

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
)

var (
	// ErrStateTokenExpired is returned when a state token has expired.
	ErrStateTokenExpired = errors.New("state token expired")

	// ErrPrincipalMismatch is returned when the principal in the state token doesn't match the request.
	ErrPrincipalMismatch = errors.New("principal mismatch (CSRF protection)")

	// ErrServiceNotFound is returned when the service ID doesn't exist.
	ErrServiceNotFound = errors.New("service not found")

	// ErrSessionNotFound is returned when a session doesn't exist.
	ErrSessionNotFound = errors.New("session not found")

	// ErrUnauthorized is returned when access to a resource is denied (principal mismatch on resource ownership).
	ErrUnauthorized = errors.New("unauthorized access to resource")

	// ErrInvalidPKCE is returned when PKCE validation fails.
	ErrInvalidPKCE = errors.New("invalid PKCE")

	// ErrInvalidStateToken is returned when state token is invalid or tampered.
	ErrInvalidStateToken = errors.New("invalid state token")

	// ErrStateTokenTooLarge prevents oversized state from reaching the provider.
	ErrStateTokenTooLarge = errors.New("state token exceeds provider size limit")

	// ErrServiceIDMismatch is returned when service_id in token doesn't match callback.
	ErrServiceIDMismatch = errors.New("service_id mismatch")

	// ErrTokenExchange is returned when code-for-token exchange fails.
	ErrTokenExchange = errors.New("token exchange failed")

	// ErrEncryptionFailed is returned when token encryption fails.
	ErrEncryptionFailed = errors.New("token encryption failed")

	// ErrInvalidConfiguration is returned when OAuth2 service configuration is invalid.
	ErrInvalidConfiguration = errors.New("invalid OAuth2 service configuration")

	// ErrReauthenticationRequired indicates the broker cannot obtain another access token for the
	// session: the provider rejected the refresh token, or access expired without a refresh token.
	ErrReauthenticationRequired = errors.New("session requires reauthentication")

	// ErrRefreshFailed indicates token refresh operation failed with upstream provider.
	ErrRefreshFailed = errors.New("failed to refresh access token with upstream provider")

	// ErrRefreshRejected indicates that a provider rejected a refresh with invalid_grant.
	ErrRefreshRejected = errors.New("refresh token rejected by provider")

	// ErrRefreshNotAvailable indicates the session has no usable refresh token.
	ErrRefreshNotAvailable = errors.New("no valid refresh token available for session")

	// ErrClientIDInvalidated marks a session whose established client ID was superseded.
	ErrClientIDInvalidated = errors.New("session client ID invalidated")

	// ErrSessionChanged marks a refresh or token release whose session the user replaced by
	// reconnecting. A retry uses the new session.
	ErrSessionChanged = errors.New("session changed during refresh")

	// ErrRefreshedTokenExpired marks a request whose unchanged session's access token expired
	// before release on its last evaluation. A retry renews it.
	ErrRefreshedTokenExpired = errors.New("access token expired before release")
)

// RefreshRejectedError reports that the third-party service's token endpoint answered a refresh request
// with a non-2xx status. The message omits the response body, which may echo credentials.
type RefreshRejectedError struct {
	StatusCode int
	// OAuthError is the RFC 6749 §5.2 "error" code from a JSON error body; empty otherwise.
	OAuthError string
}

func (e *RefreshRejectedError) Error() string {
	return fmt.Sprintf("third-party token endpoint returned error status %d", e.StatusCode)
}

// Unwrap identifies a terminal provider rejection without trusting provider descriptions.
func (e *RefreshRejectedError) Unwrap() error {
	if e.OAuthError == "invalid_grant" && e.StatusCode >= 400 && e.StatusCode <= 499 && e.StatusCode != http.StatusTooManyRequests {
		return ErrRefreshRejected
	}
	return nil
}

type Operation string

const (
	// OperationUnknown means the broker could not tell which session operation failed; it comes with the
	// `internal_unclassified` detail.
	OperationUnknown Operation = "unknown"
	// OperationSessionLookup means the broker failed to read or decrypt the stored session of the user for the
	// service, or found none.
	OperationSessionLookup Operation = "session_lookup"
	// OperationRefresh means the broker could not renew the access token with the stored refresh token, or could
	// not save the renewed tokens.
	OperationRefresh Operation = "refresh"
	// OperationScopeValidation is reserved and currently unused; a token exchange reports missing session scopes
	// as `session_scope_insufficient` in `token_exchange.failure_detail`.
	OperationScopeValidation Operation = "scope_validation"
	// OperationCodeExchange means connecting the user to the service failed, while starting the authorization or
	// while exchanging the authorization code on the callback. Token exchanges never report it.
	OperationCodeExchange Operation = "code_exchange"
	// OperationServiceAccountToken means the broker could not obtain a token from the provider for an agent's
	// linked service account.
	OperationServiceAccountToken Operation = "service_account_token"
)

type ErrorDetail string

const (
	// DetailSessionMissing means no session is stored for the user and the service, so the user must connect to
	// the service. The background refresh and the session sweep skip such sessions instead of counting a failure.
	DetailSessionMissing ErrorDetail = "session_missing"
	// DetailAccessTokenExpired means the access token has expired and the session has no refresh token, so the
	// user must reconnect to the service.
	DetailAccessTokenExpired ErrorDetail = "access_token_expired"
	// DetailRefreshUnavailable means a refresh was due or requested but the session has no refresh token, so the
	// user must reconnect to the service; if the access token has already expired when a refresh is due, the
	// detail is `access_token_expired` instead.
	DetailRefreshUnavailable ErrorDetail = "refresh_unavailable"
	// DetailRefreshRejected means the provider answered a refresh with a 4xx `invalid_grant` error, now or earlier,
	// so the user must reconnect to the service. The broker records the rejection and stops refreshing the session
	// until the user reconnects.
	DetailRefreshRejected ErrorDetail = "refresh_rejected"
	// DetailClientIDInvalidated means the service's client ID no longer matches the one that
	// established the session, so the user must reconnect to the service. The session stays
	// unusable even if the client ID changes back.
	DetailClientIDInvalidated ErrorDetail = "client_id_invalidated"
	// DetailSessionChanged means the user reconnected to the service while the broker refreshed or checked the
	// session, twice for a token release, so the broker used neither the old nor the new session. A retry uses the
	// new session. It is not a storage failure.
	DetailSessionChanged ErrorDetail = "session_changed"
	// DetailRefreshedTokenExpired means the access token of the unchanged session expired before the broker
	// released it, twice in a row, so the broker released no token. It points to short provider token lifetimes
	// or slow refreshes, not to a reconnect. A retry renews the token. It also means that a token the provider
	// issued for a service account expired before the broker released it.
	DetailRefreshedTokenExpired ErrorDetail = "refreshed_token_expired"
	// DetailProviderClientRejected means the provider answered with a 4xx `invalid_client` or `unauthorized_client`
	// error, so fix the client credentials or the client registration of the service, or the credential of the
	// service account.
	DetailProviderClientRejected ErrorDetail = "provider_client_rejected"
	// DetailProviderRejected means the provider's token endpoint refused the request with a 4xx error that is
	// neither a client rejection nor a refresh `invalid_grant`. At the callback, this includes an authorization
	// code that the provider no longer accepts. For a service account it includes `invalid_grant`.
	DetailProviderRejected ErrorDetail = "provider_rejected"
	// DetailProviderUnavailable means the provider's token endpoint was unreachable, timed out or answered 429 or
	// 5xx, or signing the client assertion or a service account's assertion failed. The dependency is `signing` for
	// the signing case.
	DetailProviderUnavailable ErrorDetail = "provider_unavailable"
	// DetailProviderResponseInvalid means the provider answered a refresh with a success status but a malformed or
	// oversized body, or one without an access token. For a service account it also means a redirect, a token type
	// other than `Bearer`, a lifetime of zero or less, or a token that lacks a requested scope.
	DetailProviderResponseInvalid ErrorDetail = "provider_response_invalid"
	// DetailCredentialSourceUnavailable means no credential files are configured for the service, the broker could not
	// read them, or the recorded client ID is missing or differs from the configured one. A token exchange reports the
	// client ID cases as `credential_identity_changed`.
	DetailCredentialSourceUnavailable ErrorDetail = "credential_source_unavailable" // #nosec G101 -- diagnostic detail code, not a credential.
	// DetailRepositoryUnavailable means the broker could not read or lock the stored session, or read the service
	// registration, so check the storage backend. The session sweep stops at this failure instead of counting it.
	DetailRepositoryUnavailable ErrorDetail = "repository_unavailable"
	// DetailDecryptionFailed means the broker could not decrypt the session's stored tokens or the service's
	// client secret, so check the encryption keys.
	DetailDecryptionFailed ErrorDetail = "decryption_failed"
	// DetailEncryptionFailed means the broker could not encrypt new tokens from the provider before storing them,
	// so check the encryption keys. Starting an authorization also logs it when the broker cannot encrypt the
	// authorization state.
	DetailEncryptionFailed ErrorDetail = "encryption_failed"
	// DetailPersistenceFailed means the broker could not save new tokens, or a recorded refresh rejection, to the
	// session, so check the storage backend. The session sweep stops at this failure instead of counting it.
	DetailPersistenceFailed ErrorDetail = "persistence_failed"
	// DetailConfiguration means the service's OAuth2 registration is missing, invalid or incomplete, so fix the service
	// configuration. For a service account it means that its credential or service has no usable token endpoint or `resource`
	// parameter.
	DetailConfiguration ErrorDetail = "configuration"
	// DetailCallerCanceled means the request was canceled, or its deadline passed, before the session operation
	// finished. A refresh that other requests share keeps running and reports its own result.
	DetailCallerCanceled ErrorDetail = "caller_canceled"
	// DetailInternalUnclassified means the broker could not classify the failure into any other detail.
	DetailInternalUnclassified ErrorDetail = "internal_unclassified"
)

type ErrorKind string

const (
	// KindSession means the stored session prevented the operation: none is stored, or a due refresh is impossible
	// because the session has no refresh token, so the user must connect to the service; or the user reconnected
	// during the operation, or the session's access token expired before release, so a retry can succeed.
	KindSession ErrorKind = "session"
	// KindProvider means the provider rejected the request, including a rejected refresh token, or answered a
	// refresh with an invalid response.
	KindProvider ErrorKind = "provider"
	// KindInfrastructure means a dependency failed: the provider was unavailable, or storage, encryption, signing
	// or the credential files failed.
	KindInfrastructure ErrorKind = "infrastructure"
	// KindConfiguration means the service's configuration is wrong, including a provider that rejects the broker's
	// client, so fix the configuration.
	KindConfiguration ErrorKind = "configuration"
	// KindCanceled means the request was canceled, or its deadline passed, before the session operation finished.
	KindCanceled ErrorKind = "canceled"
	// KindInternal means the broker could not classify the failure.
	KindInternal ErrorKind = "internal"
)

type Dependency string

const (
	// DependencyNone means the failure is not attributed to a dependency, as for most configuration errors,
	// cancellations and unclassified failures.
	DependencyNone Dependency = "none"
	// DependencySessionRepository means the failure concerns the stored session: storage failed, or the session is
	// missing or has no refresh token.
	DependencySessionRepository Dependency = "session_repository"
	// DependencyProviderRepository means the broker could not load the service registration, because storage
	// failed or the service is missing.
	DependencyProviderRepository Dependency = "provider_repository"
	// DependencyProvider means the provider's token endpoint failed, rejected the request or sent an invalid
	// response.
	DependencyProvider Dependency = "provider"
	// DependencyEncryption means encrypting or decrypting the session's tokens or the service's client secret
	// failed.
	DependencyEncryption Dependency = "encryption"
	// DependencyCredentialSource means the service's credential files are not configured or could not be read, or the
	// recorded client ID is missing or differs.
	DependencyCredentialSource Dependency = "credential_source" // #nosec G101 -- diagnostic dependency name, not a credential.
	// DependencySigning means the broker had no usable key to sign the client assertion, or signing it failed.
	DependencySigning Dependency = "signing"
)

// ErrorMetadata contains only bounded, credential-free classifications.
// Copies can be enriched independently, including after a shared refresh fails.
type ErrorMetadata struct {
	operation  Operation
	detail     ErrorDetail
	kind       ErrorKind
	dependency Dependency
	statusCode int
	oauthCode  string
}

func NewErrorMetadata(operation Operation, detail ErrorDetail) ErrorMetadata {
	switch operation {
	case OperationSessionLookup, OperationRefresh, OperationScopeValidation, OperationCodeExchange, OperationServiceAccountToken:
	default:
		operation = OperationUnknown
	}
	metadata := ErrorMetadata{operation: operation, detail: detail, dependency: DependencyNone}
	switch detail {
	case DetailSessionMissing, DetailAccessTokenExpired, DetailRefreshUnavailable, DetailClientIDInvalidated:
		metadata.kind, metadata.dependency = KindSession, DependencySessionRepository
	case DetailSessionChanged, DetailRefreshedTokenExpired:
		metadata.kind = KindSession
	case DetailRefreshRejected, DetailProviderRejected, DetailProviderResponseInvalid:
		metadata.kind, metadata.dependency = KindProvider, DependencyProvider
	case DetailProviderClientRejected:
		metadata.kind, metadata.dependency = KindConfiguration, DependencyProvider
	case DetailProviderUnavailable:
		metadata.kind, metadata.dependency = KindInfrastructure, DependencyProvider
	case DetailCredentialSourceUnavailable:
		metadata.kind, metadata.dependency = KindInfrastructure, DependencyCredentialSource
	case DetailRepositoryUnavailable, DetailPersistenceFailed:
		metadata.kind, metadata.dependency = KindInfrastructure, DependencySessionRepository
	case DetailDecryptionFailed, DetailEncryptionFailed:
		metadata.kind, metadata.dependency = KindInfrastructure, DependencyEncryption
	case DetailConfiguration:
		metadata.kind = KindConfiguration
	case DetailCallerCanceled:
		metadata.kind = KindCanceled
	default:
		metadata.detail, metadata.kind = DetailInternalUnclassified, KindInternal
	}
	return metadata
}

func (m ErrorMetadata) Operation() Operation {
	if m.operation == "" {
		return OperationUnknown
	}
	return m.operation
}

func (m ErrorMetadata) Detail() ErrorDetail {
	if m.detail == "" {
		return DetailInternalUnclassified
	}
	return m.detail
}

func (m ErrorMetadata) Kind() ErrorKind {
	if m.kind == "" {
		return KindInternal
	}
	return m.kind
}

func (m ErrorMetadata) Dependency() Dependency {
	if m.dependency == "" {
		return DependencyNone
	}
	return m.dependency
}

func (m ErrorMetadata) StatusCode() int   { return m.statusCode }
func (m ErrorMetadata) OAuthCode() string { return m.oauthCode }

func (m ErrorMetadata) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("operation", string(m.Operation())),
		slog.String("failure_detail", string(m.Detail())),
		slog.String("error_kind", string(m.Kind())),
		slog.String("dependency", string(m.Dependency())),
		slog.Int("http_status_code", m.StatusCode()),
		slog.String("oauth_error_code", m.OAuthCode()),
	)
}

func (m ErrorMetadata) WithDependency(dependency Dependency) ErrorMetadata {
	switch dependency {
	case DependencyNone, DependencySessionRepository, DependencyProviderRepository, DependencyProvider, DependencyEncryption, DependencyCredentialSource, DependencySigning:
		m.dependency = dependency
	default:
		m.dependency = DependencyNone
	}
	return m
}

func (m ErrorMetadata) WithProviderResponse(status int, code string) ErrorMetadata {
	m.statusCode = 0
	if status >= 100 && status <= 599 {
		m.statusCode = status
	}
	m.oauthCode = code
	if code != "" && !IsSafeOAuthErrorCode(code) {
		m.oauthCode = "unknown"
	}
	return m
}

type OperationError struct {
	metadata ErrorMetadata
	cause    error
}

func NewOperationError(metadata ErrorMetadata, cause error) *OperationError {
	return &OperationError{metadata: metadata, cause: cause}
}

func (e *OperationError) Error() string {
	return fmt.Sprintf("OAuth2 session operation failed: operation=%s detail=%s", e.metadata.Operation(), e.metadata.Detail())
}

func (e *OperationError) Metadata() ErrorMetadata { return e.metadata }
func (e *OperationError) Unwrap() error           { return e.cause }

func (e *OperationError) WithMetadata(metadata ErrorMetadata) *OperationError {
	return NewOperationError(metadata, e.cause)
}
