package thirdparty

import (
	"context"
	"errors"
	"fmt"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const operationCredentialWrite = "credential_write" // #nosec G101 -- operation name, not a credential.

// ReplaceCredential replaces the complete credential of the stored service and returns the new
// state with its secret encrypted. It ends discovery management, keeps every configuration member
// that the write does not own, and touches no session. A refused credential returns a
// *model.ServiceCredentialRejection; a stale version wraps storage.ErrProviderVersionStale.
// Validation precedes the version check, so a request that is invalid and stale is invalid.
func (s *ThirdpartyOAuth2ProviderService) ReplaceCredential(ctx context.Context, operator id.Principal, serviceID id.ServiceID, write model.ServiceCredentialWrite, expectedVersion int64) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	stored, err := s.Describe(ctx, serviceID)
	if err != nil {
		s.logCredentialWriteFailure(ctx, operator, serviceID, err)
		return nil, err
	}
	replaced, err := s.replaceCredential(ctx, stored, write, expectedVersion)
	hosted := write.Registration() == model.ClientRegistrationCIMD
	if err != nil {
		if hosted {
			s.auditCIMD(ctx, hostedClient(serviceID, write), "update", "rejected")
		}
		var rejection *model.ServiceCredentialRejection
		if errors.As(err, &rejection) {
			s.logger.WarnContext(ctx, "service credential rejected", "event", ServiceCredentialRejected,
				"operator_principal", operator, "service_id", serviceID, "operation", operationCredentialWrite, "reason", string(rejection.Reason))
		} else {
			s.logCredentialWriteFailure(ctx, operator, serviceID, err)
		}
		return nil, err
	}
	if hosted {
		s.auditCIMD(ctx, replaced, "update", "success")
	}
	s.logger.InfoContext(ctx, "service credential changed", "event", ServiceCredentialChanged,
		"operator_principal", operator, "service_id", serviceID, "operation", operationCredentialWrite,
		"changes", credentialChanges(stored, replaced, write),
		"credential", replaced.CredentialMetadata(), "previous_observed_credential", stored.CredentialMetadata())
	return replaced, nil
}

func (s *ThirdpartyOAuth2ProviderService) replaceCredential(ctx context.Context, stored *model.ThirdpartyOAuth2ProviderEntity, write model.ServiceCredentialWrite, expectedVersion int64) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	proposed, err := write.Apply(stored)
	if err != nil {
		return nil, err
	}
	if err := s.resolveCredentialDestination(ctx, stored, proposed, write); err != nil {
		return nil, err
	}
	if err := write.ValidateResolved(proposed, s.skipHTTPSValidation); err != nil {
		return nil, err
	}
	if err := s.requireFreeCanonicalID(ctx, proposed, write); err != nil {
		return nil, err
	}
	if proposed.IsCIMDClient() {
		if proposed.ClientID, err = s.hostedClientID(stored); err != nil {
			return nil, err
		}
	}
	if err := s.requireCredentialPreconditions(ctx, stored, proposed); err != nil {
		return nil, err
	}
	if stored.Version != expectedVersion {
		return nil, staleProviderVersion()
	}
	if err := s.sealCredential(ctx, proposed); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	proposed.CredentialChangedAt, proposed.UpdatedAt = &now, now
	var identityChange *model.ClientIdentityChange
	if clientID, changed := model.EffectiveClientIDChange(stored, proposed); changed {
		identityChange = &model.ClientIdentityChange{ClientID: clientID, ChangedAt: now}
	}
	err = s.scopedWriter.ReplaceCredential(ctx, proposed, expectedVersion, identityChange)
	switch {
	case errors.Is(err, storage.ErrIssuerChangeHasSessions), errors.Is(err, storage.ErrResourceChangeHasSessions):
		return nil, sessionsExist()
	case errors.Is(err, storage.ErrServiceCanonicalIDTaken):
		return nil, canonicalIDTaken()
	case err != nil:
		return nil, err
	}
	return proposed, nil
}

// resolveCredentialDestination sets the endpoints of the result. Stated endpoints always apply. A
// stated issuer without endpoints, and a service that has no token endpoint yet, use endpoint
// discovery. A stored metadata document describes the stored issuer only, so it never resolves the
// destination of another one.
func (s *ThirdpartyOAuth2ProviderService) resolveCredentialDestination(ctx context.Context, stored, proposed *model.ThirdpartyOAuth2ProviderEntity, write model.ServiceCredentialWrite) error {
	if write.Endpoints != nil || proposed.Flavor == model.OAuth2FlavorGoogle {
		return nil
	}
	if write.IssuerURI == nil && stored.Endpoints.TokenEndpoint != "" {
		return nil
	}
	if write.IssuerURI != nil {
		proposed.Endpoints = model.OAuth2Endpoints{}
	}
	if stored.Discovery.ResourceURL != nil || !stored.Discovery.EnableDiscovery {
		return nil
	}
	metadataURL := stored.Discovery.MetadataURL
	if metadataURL != nil && *metadataURL != "" && proposed.IssuerURI != stored.IssuerURI {
		return model.NewServiceCredentialRejection(model.ServiceCredentialDestinationInvalid, "a new issuer_uri requires endpoints when the service has a discovery.metadata_url")
	}
	discovered, err := storage.DiscoverOAuth2Endpoints(ctx, proposed.IssuerURI, metadataURL, s.skipHTTPSValidation)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("discover endpoints for a credential write: %w", ctx.Err())
		}
		s.logger.WarnContext(ctx, "oauth2 endpoint discovery failed for a credential write", "service_id", stored.ID, "operation", operationCredentialWrite)
		return nil
	}
	proposed.Endpoints = *discovered
	return nil
}

func (s *ThirdpartyOAuth2ProviderService) requireFreeCanonicalID(ctx context.Context, proposed *model.ThirdpartyOAuth2ProviderEntity, write model.ServiceCredentialWrite) error {
	if write.CanonicalID == nil {
		return nil
	}
	holder, err := s.GetByCanonicalID(ctx, *write.CanonicalID)
	var storageErr *storage.StorageError
	switch {
	case errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound:
		return nil
	case err != nil:
		return err
	case holder.ID != proposed.ID:
		return canonicalIDTaken()
	default:
		return nil
	}
}

// hostedClientID derives the broker-hosted client identifier and checks it against a stored one.
func (s *ThirdpartyOAuth2ProviderService) hostedClientID(stored *model.ThirdpartyOAuth2ProviderEntity) (id.ClientID, error) {
	clientID, err := model.CIMDClientID(s.cimdPublicURL, stored.ID)
	if err != nil {
		return "", err
	}
	if stored.IsCIMDClient() && stored.ClientID != clientID {
		return "", fmt.Errorf("persisted CIMD client_id for service %s does not match server.enduser.public_url", stored.ID)
	}
	return clientID, nil
}

func (s *ThirdpartyOAuth2ProviderService) requireCredentialPreconditions(ctx context.Context, stored, proposed *model.ThirdpartyOAuth2ProviderEntity) error {
	if stored.Discovery.ResourceURL != nil && proposed.IssuerURI != stored.IssuerURI {
		if s.userSessions == nil {
			return errors.New("user session storage is unavailable")
		}
		count, err := s.userSessions.CountByService(ctx, stored.ID)
		if err != nil {
			return fmt.Errorf("count service sessions: %w", err)
		}
		if count != 0 {
			return sessionsExist()
		}
	}
	if !proposed.IsCIMDConfidentialClient() {
		return nil
	}
	err := ports.ErrCIMDPublicKeyUnavailable
	if s.cimdKeyReadiness != nil {
		err = s.cimdKeyReadiness.RequireUsablePublishedKey(ctx)
	}
	if errors.Is(err, ports.ErrCIMDPublicKeyUnavailable) {
		return model.NewServiceCredentialRejection(model.ServiceCredentialCIMDKeyUnavailable, "token_endpoint_auth_method private_key_jwt requires a usable published CIMD client key")
	}
	return err
}

// sealCredential ensures the branch key, which a service from another encryption backend may
// lack, and encrypts the stated secret.
func (s *ThirdpartyOAuth2ProviderService) sealCredential(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	subject := domainencryption.NewServiceBranchKeySubject(entity.ID)
	if _, err := s.branchKeyManager.Create(ctx, subject); err != nil {
		s.logger.ErrorContext(ctx, "failed to ensure branch key for update", "service_id", entity.ID, "error", err)
		return loggedFailure{fmt.Errorf("branch key provisioning failed: %w", err)}
	}
	if !entity.Secret.IsPlaintext() {
		return nil
	}
	plaintext, err := entity.Secret.GetPlaintext()
	if err != nil {
		return fmt.Errorf("failed to read stated client secret: %w", err)
	}
	ciphertext, err := s.encryption.Encrypt(ctx, []byte(plaintext), subject.EncryptionContext())
	if err != nil {
		s.logger.ErrorContext(ctx, "service secret encryption failed", "event", "service.thirdparty.secret_encrypt_failed", "operation", operationCredentialWrite, "service_id", entity.ID, "error_kind", "encryption_failed", "dependency", "encryption")
		return loggedFailure{fmt.Errorf("failed to encrypt client secret: %w", err)}
	}
	entity.Secret = model.NewEncryptedSecret(ciphertext)
	s.logger.InfoContext(ctx, "service secret encrypted", "event", "service.thirdparty.secret_encrypted", "operation", operationCredentialWrite, "service_id", entity.ID)
	return nil
}

// loggedFailure marks an error that already has its log record.
type loggedFailure struct{ error }

func (f loggedFailure) Unwrap() error { return f.error }

// logCredentialWriteFailure records an infrastructure failure once. A missing service, a stale
// version and a canceled request are answers, not failures.
func (s *ThirdpartyOAuth2ProviderService) logCredentialWriteFailure(ctx context.Context, operator id.Principal, serviceID id.ServiceID, err error) {
	var logged loggedFailure
	if errors.As(err, &logged) || errors.Is(err, context.Canceled) || errors.Is(err, storage.ErrProviderVersionStale) {
		return
	}
	kind := "internal_failure"
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		if storageErr.Kind == storage.ErrorKindNotFound {
			return
		}
		kind = "storage_" + string(storageErr.Kind)
	}
	s.logger.ErrorContext(ctx, "service credential write failed", "operator_principal", operator, "service_id", serviceID, "operation", operationCredentialWrite, "error_kind", kind)
}

// hostedClient carries what the CIMD audit record of a refused write needs.
func hostedClient(serviceID id.ServiceID, write model.ServiceCredentialWrite) *model.ThirdpartyOAuth2ProviderEntity {
	entity := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, ClientRegistration: model.ClientRegistrationCIMD}
	if write.TokenEndpointAuthMethod != nil {
		entity.TokenEndpointAuthMethod = *write.TokenEndpointAuthMethod
	}
	return entity
}

func sessionsExist() error {
	return model.NewServiceCredentialRejection(model.ServiceCredentialSessionsExist, "issuer_change_requires_no_sessions")
}

func canonicalIDTaken() error {
	return model.NewServiceCredentialRejection(model.ServiceCredentialCanonicalIDInvalid, "canonical_id is already used by another service")
}

// credentialChanges lists what the write changed. The secret is listed whenever the write carried
// one: the broker does not compare secrets.
func credentialChanges(stored, replaced *model.ThirdpartyOAuth2ProviderEntity, write model.ServiceCredentialWrite) []string {
	before, after := stored.CredentialMetadata(), replaced.CredentialMetadata()
	changes := []string{}
	for _, change := range []struct {
		name    string
		changed bool
	}{
		{"secret", write.StatesSecret()},
		{"client_id", before.ClientID != after.ClientID},
		{"credential_source", before.CredentialSource != after.CredentialSource},
		{"client_registration", before.ClientRegistration != after.ClientRegistration},
		{"token_endpoint_auth_method", before.TokenEndpointAuthMethod != after.TokenEndpointAuthMethod},
		{"token_destination", stored.IssuerURI != replaced.IssuerURI ||
			stored.Endpoints.TokenEndpoint != replaced.Endpoints.TokenEndpoint || stored.Endpoints.AuthorizeEndpoint != replaced.Endpoints.AuthorizeEndpoint},
		{"oauth2_flavor", stored.Flavor != replaced.Flavor},
		{"binding_key", write.CanonicalID != nil && (stored.CanonicalID == nil || *stored.CanonicalID != *write.CanonicalID)},
		{"discovery_ended", before.IsDiscoveryBacked()},
	} {
		if change.changed {
			changes = append(changes, change.name)
		}
	}
	return changes
}
