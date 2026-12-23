// Package ports defines interfaces for hexagonal architecture boundaries.
package ports

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// ThirdpartyOAuth2ProviderRepository defines storage operations for third-party OAuth2
// provider entities. Stored entities carry Secret in encrypted state or an explicitly
// absent state for public clients.
//
// IMPORTANT CONTRACT (Encryption Invariant):
//   - Input (Create/Update): Entity must have an encrypted or absent Secret
//   - Output (Get/GetByIDs/List/Find): Entity has an encrypted or absent Secret; the domain service decrypts only Get/GetByIDs/List results
//   - The repository is unaware of encryption mechanics; it treats Secret as opaque ciphertext or explicit absence
//
// All third-party OAuth2 provider storage operations use ThirdpartyOAuth2ProviderEntity.

// ProtectedResourceMutationResult is the atomic post-mutation resource state.
// Version is the strong ETag value for the provider after the operation. Changed
// is false only for successful idempotent or no-op mutations.
type ProtectedResourceMutationResult struct {
	Resource           string
	ProtectedResources []string
	Version            int64
	Changed            bool
}

// ThirdpartyOAuth2ProviderRepository stores third-party OAuth2 providers and their protected
// resources. Deletion and identity-change protection counts grants and sessions of every
// principal kind, preserving existing expiry rules; human CRUD/query filters must not apply.
//
//repolint:drivenport
type ThirdpartyOAuth2ProviderRepository interface {
	Create(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error
	Get(ctx context.Context, id id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
	// GetByIDs retrieves existing providers once per ID, in requested order; missing IDs are omitted.
	GetByIDs(ctx context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error)
	Update(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error
	// UpdateWithClientIdentityChange applies Update with a required expected version. In the same
	// transaction it increments client_identity_epoch and appends one ClientIdentityChange
	// {epoch: new epoch, client_id: current, changed_at: changedAt}. It writes no session row and
	// takes no session lock. On success it sets entity.ClientIdentityEpoch. Any error leaves the
	// service and its history unchanged.
	UpdateWithClientIdentityChange(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity,
		expectedVersion int64, current id.ClientID, changedAt time.Time) error
	Delete(ctx context.Context, id id.ServiceID) error
	List(ctx context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error)
	FindByProtectedResource(ctx context.Context, resourceURI string) (*model.ThirdpartyOAuth2ProviderEntity, error)
	AddProtectedResource(ctx context.Context, serviceID id.ServiceID, resourceURI string) (ProtectedResourceMutationResult, error)
	RemoveProtectedResource(ctx context.Context, serviceID id.ServiceID, resourceURI string) (ProtectedResourceMutationResult, error)
	RenameProtectedResource(ctx context.Context, serviceID id.ServiceID, fromURI, toURI string) (ProtectedResourceMutationResult, error)
	ListProtectedResources(ctx context.Context, serviceID id.ServiceID) ([]string, int64, error)
}

// ThirdpartyOAuth2ProviderScopedWriter writes one column group of a stored provider, so that a
// configuration write cannot change a credential and a credential write cannot change other
// configuration. Both methods write updated_at, increment the version, and change nothing unless
// the stored version equals expectedVersion. They return a storage.StorageError: not_found, or
// conflict wrapping storage.ErrProviderVersionStale, storage.ErrIssuerChangeHasSessions or
// storage.ErrResourceChangeHasSessions. On success they copy the stored bookkeeping to entity.
//
//repolint:drivenport
type ThirdpartyOAuth2ProviderScopedWriter interface {
	// UpdateConfiguration writes the configuration columns and replaces the protected resources
	// with those of entity. A nil AuthorizationParams keeps the stored map. It never writes a
	// credential column. The caller passes the stored credential in entity.
	UpdateConfiguration(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) error
	// ReplaceCredential writes the credential columns, credential_changed_at, and the issuer,
	// endpoint, flavor, canonical-ID and discovery-state columns that a credential write owns. It
	// never writes another configuration column. A non-nil identityChange also increments
	// client_identity_epoch and appends the change in the same transaction; the adapter assigns
	// its epoch. It writes no session row.
	ReplaceCredential(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, identityChange *model.ClientIdentityChange) error
}

// ThirdpartyOAuth2ProviderCanonicalIDRepository resolves and batch-loads type-scoped canonical service IDs.
//
//repolint:drivenport
type ThirdpartyOAuth2ProviderCanonicalIDRepository interface {
	GetByCanonicalID(ctx context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error)
	GetCanonicalIDs(ctx context.Context, ids []id.ServiceID) (map[id.ServiceID]string, error)
}
