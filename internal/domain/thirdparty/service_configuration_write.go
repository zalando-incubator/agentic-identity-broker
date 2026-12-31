package thirdparty

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// A configuration write is refused with one of these errors when its result would need a
// credential write.
var (
	ErrCredentialDiffers          = errors.New("the stated credential differs from the stored credential")
	ErrGoogleFlavorChange         = errors.New("a flavor change to or from google requires a credential write")
	ErrDiscoveryRequiresNoSecret  = errors.New("a service with a stored operator secret cannot become discovery-backed")
	ErrDiscoveryManagementChange  = errors.New("leaving discovery management requires a credential write")
	ErrTokenDestinationChange     = errors.New("a token destination change of a service with an operator secret requires a credential write")
	ErrFilesystemBindingKeyChange = errors.New("a canonical ID change of a filesystem service requires a credential write")
)

func configurationConflict(cause error) error {
	return storage.NewStorageError("UpdateProvider", storage.ErrorKindConflict, cause, cause.Error())
}

func configurationInvalid(cause error) error {
	return storage.NewStorageError("UpdateProvider", storage.ErrorKindValidation, cause, cause.Error())
}

func staleProviderVersion() error {
	return storage.NewStorageError("UpdateProvider", storage.ErrorKindConflict, storage.ErrProviderVersionStale, "provider version does not match")
}

// UpdateConfiguration replaces the configuration of the stored service with that of entity and
// sets entity to the new state. It never decrypts, and it keeps the stored credential. Only a
// discovery-backed service that registers a new client gets a new one.
//
// echo holds the credential members that the caller repeats from a read; a member that differs
// from the stored one refuses the write. In entity, an absent CanonicalID, IconSVG, ObjectMetadata,
// Flavor, IssuerURI, AuthorizationParams or ProtectedResources keeps the stored value, and a
// credential member is ignored. A nil expectedVersion binds the write to the version that it reads.
func (s *ThirdpartyOAuth2ProviderService) UpdateConfiguration(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, echo model.ServiceCredentialEcho, expectedVersion *int64) error {
	if entity.ID.IsZero() {
		return configurationInvalid(errors.New("provider ID cannot be empty"))
	}
	stored, err := s.Describe(ctx, entity.ID)
	if err != nil {
		return err
	}
	if err := refuseCredentialChange(stored, entity, echo); err != nil {
		return configurationConflict(err)
	}
	inheritConfiguration(entity, stored)
	version := stored.Version
	if expectedVersion != nil {
		version = *expectedVersion
	}
	if entity.Discovery.ResourceURL != nil {
		return s.updateDiscoveryBacked(ctx, entity, stored, version)
	}
	return s.updateOperatorManaged(ctx, entity, stored, version)
}

// refuseCredentialChange applies the rules that need no outbound request and no credential file.
func refuseCredentialChange(stored, entity *model.ThirdpartyOAuth2ProviderEntity, echo model.ServiceCredentialEcho) error {
	credential := stored.CredentialMetadata()
	if credential.DiffersFrom(echo) {
		return ErrCredentialDiffers
	}
	if entity.Flavor != "" && (entity.Flavor == model.OAuth2FlavorGoogle) != (stored.Flavor == model.OAuth2FlavorGoogle) {
		return ErrGoogleFlavorChange
	}
	if entity.Discovery.ResourceURL != nil && credential.HoldsStoredOperatorSecret() {
		return ErrDiscoveryRequiresNoSecret
	}
	if entity.Discovery.ResourceURL == nil && credential.IsDiscoveryBacked() {
		return ErrDiscoveryManagementChange
	}
	if credential.HoldsOperatorSecret() && entity.IssuerURI != "" && entity.IssuerURI != stored.IssuerURI {
		return ErrTokenDestinationChange
	}
	if credential.CredentialSource == model.CredentialSourceFilesystem && changesCanonicalID(stored, entity) {
		return ErrFilesystemBindingKeyChange
	}
	return nil
}

func changesCanonicalID(stored, entity *model.ThirdpartyOAuth2ProviderEntity) bool {
	if entity.ClearCanonicalID {
		return stored.CanonicalID != nil
	}
	return entity.CanonicalID != nil && (stored.CanonicalID == nil || *entity.CanonicalID != *stored.CanonicalID)
}

func inheritConfiguration(entity, stored *model.ThirdpartyOAuth2ProviderEntity) {
	if entity.IconSVG == nil && !entity.IconSVGProvided {
		entity.IconSVG = stored.IconSVG
	}
	if !entity.ObjectMetadataProvided {
		entity.ObjectMetadata = stored.ObjectMetadata
	}
	if entity.CanonicalID == nil && !entity.ClearCanonicalID {
		entity.CanonicalID = stored.CanonicalID
	}
	if entity.Flavor == "" {
		entity.Flavor = stored.Flavor
	}
	if entity.IssuerURI == "" {
		entity.IssuerURI = stored.IssuerURI
	}
	if entity.ProtectedResources == nil {
		entity.ProtectedResources = slices.Clone(stored.ProtectedResources)
	}
}

func keepCredential(entity, stored *model.ThirdpartyOAuth2ProviderEntity) {
	entity.CredentialSource, entity.CredentialSourceProvided = stored.CredentialMetadata().CredentialSource, false
	entity.ClientRegistration, entity.ClientRegistrationProvided = stored.ClientRegistration, false
	entity.TokenEndpointAuthMethod = stored.TokenEndpointAuthMethod
	entity.ClientID, entity.ClientIDProvided = stored.ClientID, false
	entity.Secret = stored.Secret
	entity.CredentialSourceTransitioned = stored.CredentialSourceTransitioned
	entity.CredentialChangedAt = stored.CredentialChangedAt
	entity.ClientIdentityEpoch = stored.ClientIdentityEpoch
}

func (s *ThirdpartyOAuth2ProviderService) updateOperatorManaged(ctx context.Context, entity, stored *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) (resultErr error) {
	keepCredential(entity, stored)
	if entity.IsCIMDClient() {
		defer func() {
			outcome := "success"
			if resultErr != nil {
				outcome = "rejected"
			}
			s.auditCIMD(ctx, entity, "update", outcome)
		}()
	}
	if err := s.resolveConfiguredEndpoints(ctx, entity, stored); err != nil {
		return configurationInvalid(err)
	}
	if stored.CredentialMetadata().HoldsOperatorSecret() && entity.Endpoints.TokenEndpoint != stored.Endpoints.TokenEndpoint {
		return configurationConflict(ErrTokenDestinationChange)
	}
	if expectedVersion != stored.Version {
		return staleProviderVersion()
	}
	if entity.AuthorizationParams == nil {
		entity.AuthorizationParams = maps.Clone(stored.AuthorizationParams)
	}
	if err := s.scopedWriter.UpdateConfiguration(ctx, entity, expectedVersion); err != nil {
		return err
	}
	if !entity.IsCIMDClient() {
		s.logger.InfoContext(ctx, "provider updated", "event", "service.thirdparty.provider_updated", "service_id", entity.ID, "display_name", entity.DisplayName, "public_client", entity.IsPublicClient())
	}
	return nil
}

// resolveConfiguredEndpoints validates the configuration and sets its endpoints: those of the
// stored key for the google flavor, the discovered ones when discovery is enabled and succeeds,
// and the stated ones otherwise.
func (s *ThirdpartyOAuth2ProviderService) resolveConfiguredEndpoints(ctx context.Context, entity, stored *model.ThirdpartyOAuth2ProviderEntity) error {
	stated := entity.Endpoints
	discover := entity.Discovery.EnableDiscovery && entity.Flavor != model.OAuth2FlavorGoogle
	switch {
	case entity.Flavor == model.OAuth2FlavorGoogle:
		entity.Endpoints = stored.Endpoints
	case discover:
		entity.Endpoints = model.OAuth2Endpoints{}
	}
	if err := entity.ValidateConfigurationUpdate(s.skipHTTPSValidation); err != nil {
		return err
	}
	if discover {
		discovered, err := storage.DiscoverOAuth2Endpoints(ctx, entity.IssuerURI, entity.Discovery.MetadataURL, s.skipHTTPSValidation)
		if err != nil {
			s.logger.WarnContext(ctx, "oauth2 endpoint discovery failed, falling back to manual endpoints",
				"service_id", entity.ID, "issuer_uri", entity.IssuerURI, "error", err)
			entity.Endpoints = stated
		} else {
			entity.Endpoints = *discovered
		}
		if err := entity.ValidateConfigurationUpdate(s.skipHTTPSValidation); err != nil {
			return err
		}
	}
	entity.NormalizeProtectedResources()
	return entity.ValidateProtectedResources()
}

// updateDiscoveryBacked refreshes the selected client under
// 040-protected-resource-discovery-and-dcr and stores configuration and client in one write.
func (s *ThirdpartyOAuth2ProviderService) updateDiscoveryBacked(ctx context.Context, entity, stored *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) (resultErr error) {
	var known *model.ThirdpartyOAuth2ProviderEntity
	defer func() { s.auditDiscovery(ctx, entity, "update", resultErr, known) }()

	entity.ClientID, entity.ClientIDProvided, entity.Secret = "", false, model.NewAbsentSecret()
	entity.ClientRegistration, entity.ClientRegistrationProvided, entity.TokenEndpointAuthMethod = "", false, ""
	entity.CredentialSource = stored.CredentialMetadata().CredentialSource
	entity.CredentialSourceTransitioned = stored.CredentialSourceTransitioned
	request := *entity
	if err := request.ValidateDiscoveryRequest(); err != nil {
		return configurationInvalid(err)
	}
	// The version comes before any outbound request: a stale write registers no client.
	if expectedVersion != stored.Version {
		known = stored
		return staleProviderVersion()
	}
	attemptedAt, active, err := s.prepareDiscoveryUpdate(ctx, entity, stored)
	known = active
	if err != nil {
		if active != nil {
			return s.recordFailedDiscoveryUpdate(ctx, active, attemptedAt, err)
		}
		return err
	}
	known = entity
	if err := entity.ValidateForUpdate(s.skipHTTPSValidation); err != nil {
		return configurationInvalid(err)
	}
	entity.NormalizeProtectedResources()
	if err := entity.ValidateProtectedResources(); err != nil {
		return configurationInvalid(err)
	}
	if entity.IsCIMDClient() {
		clientID, err := model.CIMDClientID(s.cimdPublicURL, entity.ID)
		if err != nil || active.ClientID != clientID {
			return discoveryFailure("cimd_unavailable")
		}
		entity.ClientID = active.ClientID
	}
	if err := s.sealRegisteredSecret(ctx, entity); err != nil {
		return err
	}
	entity.DiscoveryStatus = model.DiscoveryStatus{LastAttemptAt: &attemptedAt, LastSuccessAt: &attemptedAt}
	err = s.storeUpdate(ctx, active, entity, expectedVersion)
	if errors.Is(err, storage.ErrDuplicateDCRClientIdentity) || errors.Is(err, storage.ErrIssuerChangeHasSessions) || errors.Is(err, storage.ErrResourceChangeHasSessions) {
		return s.recordFailedDiscoveryUpdate(ctx, active, time.Now().UTC(), err)
	}
	return err
}

// sealRegisteredSecret encrypts the secret of a client that this write registered. The secret of
// a kept client is already encrypted.
func (s *ThirdpartyOAuth2ProviderService) sealRegisteredSecret(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	subject := domainencryption.NewServiceBranchKeySubject(entity.ID)
	if _, err := s.branchKeyManager.Create(ctx, subject); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("branch key provisioning failed: %w", errDiscoveryInfrastructure)
	}
	if !entity.Secret.IsPlaintext() {
		return nil
	}
	plaintext, err := entity.Secret.GetPlaintext()
	if err != nil {
		return fmt.Errorf("failed to read registered client secret: %w", err)
	}
	ciphertext, err := s.encryption.Encrypt(ctx, []byte(plaintext), subject.EncryptionContext())
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("failed to encrypt client secret: %w", errDiscoveryInfrastructure)
	}
	entity.Secret = model.NewEncryptedSecret(ciphertext)
	return nil
}

// storeUpdate writes the update and, when it changes the effective stored client ID of basis,
// records the Client Identity Epoch increment and its change-history row in the same write.
func (s *ThirdpartyOAuth2ProviderService) storeUpdate(ctx context.Context, basis, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) error {
	current, changed := model.EffectiveClientIDChange(basis, entity)
	if changed {
		return s.repo.UpdateWithClientIdentityChange(ctx, entity, expectedVersion, current, time.Now().UTC())
	}
	return s.repo.Update(ctx, entity, &expectedVersion)
}
