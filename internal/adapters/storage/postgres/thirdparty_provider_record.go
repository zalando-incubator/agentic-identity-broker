package postgres

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/canonical"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// ThirdpartyOAuth2ProviderRecord is the adapter-local database record struct for
// third-party OAuth2 providers. It maps directly to the thirdparty_oauth2_services
// table schema using db tags.
//
// Unlike the legacy storage struct, this record holds SecretCiphertext only —
// there is no plaintext client_secret field. Plaintext secrets never touch this struct.
//
// This type is used exclusively within the postgres adapter; it is never exposed to
// domain code. Conversion to/from domain entities uses entityToRecord and recordToEntity.
type ThirdpartyOAuth2ProviderRecord struct {
	ID                           string                      `db:"id"`
	CanonicalID                  *string                     `db:"canonical_id"`
	DisplayName                  string                      `db:"display_name"`
	IconSVG                      *string                     `db:"icon_svg"`
	Labels                       []byte                      `db:"labels"`
	Annotations                  []byte                      `db:"annotations"`
	ClientID                     *string                     `db:"client_id"`
	ClientIdentity               *string                     `db:"client_identity"`
	ClientIdentityRevision       int64                       `db:"client_identity_revision"`
	SecretCiphertext             []byte                      `db:"client_secret_encrypted"`
	TokenEndpointAuthMethod      *string                     `db:"token_endpoint_auth_method"`
	ClientRegistration           string                      `db:"client_registration"`
	CredentialSource             string                      `db:"credential_source"`
	CredentialSourceTransitioned bool                        `db:"credential_source_transitioned"`
	Flavor                       string                      `db:"oauth2_flavor"`
	IssuerURI                    string                      `db:"issuer_uri"`
	EnableDiscovery              bool                        `db:"enable_discovery"`
	MetadataURL                  *string                     `db:"metadata_url"`
	ResourceURL                  *string                     `db:"resource_url"`
	ClientMethod                 *string                     `db:"client_method"`
	ResourceExplicit             bool                        `db:"resource_explicit"`
	DiscoveryLastAttemptAt       *time.Time                  `db:"discovery_last_attempt_at"`
	DiscoveryLastSuccessAt       *time.Time                  `db:"discovery_last_success_at"`
	DiscoveryFailureReason       *string                     `db:"discovery_failure_reason"`
	TokenEndpoint                string                      `db:"token_endpoint"`
	AuthorizeEndpoint            string                      `db:"authorize_endpoint"`
	Scopes                       providerScopeArray          `db:"scopes"`
	ProtectedResources           []string                    `db:"-"` // scanned via pq.Array in query methods
	AuthorizationParams          providerAuthorizationParams `db:"authorization_params"`
	CreatedAt                    time.Time                   `db:"created_at"`
	UpdatedAt                    time.Time                   `db:"updated_at"`
	Version                      int64                       `db:"version"`
}

// providerScopeArray handles JSONB serialization of model.OAuthScope slices for PostgreSQL.
// This is an adapter-local type; model.OAuthScope has no db/json tags by design.
type providerScopeArray []model.OAuthScope

// scopeJSON is an intermediate struct for JSON serialization with snake_case keys,
// since model.OAuthScope intentionally has no json tags.
type scopeJSON struct {
	ScopeValue  string `json:"scope_value"`
	Description string `json:"description"`
}

// Scan implements sql.Scanner for JSONB deserialization of OAuthScope arrays.
func (a *providerScopeArray) Scan(value any) error {
	if value == nil {
		*a = []model.OAuthScope{}
		return nil
	}

	b, ok := value.([]byte)
	if !ok {
		return errors.New("failed to scan providerScopeArray: expected []byte")
	}

	var raw []scopeJSON
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("failed to unmarshal providerScopeArray: %w", err)
	}

	scopes := make([]model.OAuthScope, len(raw))
	for i, r := range raw {
		scopes[i] = model.OAuthScope{
			ScopeValue:  r.ScopeValue,
			Description: r.Description,
		}
	}
	*a = scopes
	return nil
}

// Value implements driver.Valuer for JSONB serialization of OAuthScope arrays.
func (a providerScopeArray) Value() (driver.Value, error) {
	if a == nil {
		return json.Marshal([]scopeJSON{})
	}
	raw := make([]scopeJSON, len(a))
	for i, scope := range a {
		raw[i] = scopeJSON{
			ScopeValue:  scope.ScopeValue,
			Description: scope.Description,
		}
	}
	return json.Marshal(raw)
}

type providerAuthorizationParams map[string]string

func (p *providerAuthorizationParams) Scan(value any) error {
	if value == nil {
		*p = providerAuthorizationParams{}
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("failed to scan providerAuthorizationParams: expected []byte")
	}
	return json.Unmarshal(bytes, p)
}

func (p providerAuthorizationParams) Value() (driver.Value, error) {
	if p == nil {
		return json.Marshal(map[string]string{})
	}
	return json.Marshal(p)
}

// entityToRecord converts a ThirdpartyOAuth2ProviderEntity to a ThirdpartyOAuth2ProviderRecord.
// The entity's Secret must be encrypted or explicitly absent; plaintext secrets cannot be stored.
// Returns an error for invalid source-specific credentials or a non-encrypted stored secret.
func entityToRecord(entity *model.ThirdpartyOAuth2ProviderEntity) (*ThirdpartyOAuth2ProviderRecord, error) {
	if entity == nil {
		return nil, errors.New("entity cannot be nil")
	}
	if err := entity.ValidateStoredClientAuthentication(); err != nil {
		return nil, fmt.Errorf("invalid stored client authentication: %w", err)
	}

	source := entity.CredentialSource
	if source == "" && !entity.CredentialSourceProvided {
		source = model.CredentialSourceStored
	}
	if source == model.CredentialSourceFilesystem && (entity.ClientIDProvided || entity.ClientSecretProvided || entity.ClearCanonicalID) {
		return nil, errors.New("filesystem credential_source requires absent inline credentials and a canonical_id")
	}
	var clientID *string
	if !entity.ClientID.IsZero() {
		value := entity.ClientID.String()
		clientID = &value
	}
	flavor := entity.Flavor
	if source == model.CredentialSourceFilesystem && flavor == "" {
		flavor = model.DefaultOAuth2Flavor
	}

	var ciphertext []byte
	if !entity.Secret.IsAbsent() {
		var err error
		ciphertext, err = entity.Secret.GetCiphertext()
		if err != nil {
			return nil, fmt.Errorf("entity secret must be encrypted before storing: %w", err)
		}
	}

	var tokenEndpointAuthMethod *string
	if !entity.TokenEndpointAuthMethod.IsAbsent() {
		method := string(entity.TokenEndpointAuthMethod)
		tokenEndpointAuthMethod = &method
	}

	record := &ThirdpartyOAuth2ProviderRecord{
		ID:                           entity.ID.String(),
		CanonicalID:                  entity.CanonicalID,
		DisplayName:                  entity.DisplayName,
		ClientID:                     clientID,
		ClientIdentityRevision:       entity.ClientIdentityRevision,
		SecretCiphertext:             ciphertext,
		TokenEndpointAuthMethod:      tokenEndpointAuthMethod,
		ClientRegistration:           string(entity.ClientRegistration),
		CredentialSource:             string(source),
		CredentialSourceTransitioned: entity.CredentialSourceTransitioned,
		Flavor:                       string(flavor),
		IssuerURI:                    entity.IssuerURI,
		EnableDiscovery:              entity.Discovery.EnableDiscovery,
		ResourceExplicit:             entity.ResourceExplicit,
		TokenEndpoint:                entity.Endpoints.TokenEndpoint,
		AuthorizeEndpoint:            entity.Endpoints.AuthorizeEndpoint,
		Scopes:                       providerScopeArray(entity.Scopes),
		CreatedAt:                    entity.CreatedAt,
		AuthorizationParams:          providerAuthorizationParams(maps.Clone(entity.AuthorizationParams)),
		UpdatedAt:                    entity.UpdatedAt,
	}
	if entity.IconSVG != nil {
		source := *entity.IconSVG
		record.IconSVG = &source
	}
	labels, annotations, err := marshalObjectMetadata(entity.ObjectMetadata)
	if err != nil {
		return nil, err
	}
	record.Labels, record.Annotations = labels, annotations

	if entity.ClientIdentity != nil {
		record.ClientIdentity = new(entity.ClientIdentity.String())
	}
	if entity.Discovery.MetadataURL != nil {
		s := *entity.Discovery.MetadataURL
		record.MetadataURL = &s
	}
	if entity.Discovery.ResourceURL != nil {
		s := *entity.Discovery.ResourceURL
		record.ResourceURL = &s
	}
	if entity.Discovery.ClientMethod != "" {
		method := string(entity.Discovery.ClientMethod)
		record.ClientMethod = &method
	}
	if entity.DiscoveryStatus.LastAttemptAt != nil {
		attempt := *entity.DiscoveryStatus.LastAttemptAt
		record.DiscoveryLastAttemptAt = &attempt
	}
	if entity.DiscoveryStatus.LastSuccessAt != nil {
		success := *entity.DiscoveryStatus.LastSuccessAt
		record.DiscoveryLastSuccessAt = &success
	}
	if entity.DiscoveryStatus.FailureReason != nil {
		reason := *entity.DiscoveryStatus.FailureReason
		record.DiscoveryFailureReason = &reason
	}

	if entity.ProtectedResources != nil {
		record.ProtectedResources = make([]string, len(entity.ProtectedResources))
		copy(record.ProtectedResources, entity.ProtectedResources)
	}
	if _, err := clientAuthenticationFromRecord(record); err != nil {
		return nil, err
	}

	return record, nil
}

// recordToEntity converts a ThirdpartyOAuth2ProviderRecord to a ThirdpartyOAuth2ProviderEntity.
// The resulting entity's Secret is encrypted when ciphertext is stored or absent when it is NULL.
// The domain service must decrypt encrypted secrets before they can be used for OAuth2 operations.
// Invalid client registration or authentication state returns a storage validation error.
func recordToEntity(record *ThirdpartyOAuth2ProviderRecord) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if record == nil {
		return nil, nil
	}

	serviceID, err := id.ParseServiceID(record.ID)
	if err != nil {
		return nil, storage.NewStorageError(
			"recordToEntity",
			storage.ErrorKindValidation,
			err,
			fmt.Sprintf("invalid service ID in database record: %s", record.ID),
		)
	}

	tokenEndpointAuthMethod, err := clientAuthenticationFromRecord(record)
	if err != nil {
		return nil, storage.NewStorageError("recordToEntity", storage.ErrorKindValidation, err,
			fmt.Sprintf("service %s: stored client registration or authentication is invalid", serviceID))
	}
	secret := model.NewAbsentSecret()
	if record.SecretCiphertext != nil {
		secret = model.NewEncryptedSecret(record.SecretCiphertext)
	}

	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:                           serviceID,
		CanonicalID:                  record.CanonicalID,
		DisplayName:                  record.DisplayName,
		Secret:                       secret,
		TokenEndpointAuthMethod:      tokenEndpointAuthMethod,
		ClientRegistration:           model.ClientRegistration(record.ClientRegistration),
		CredentialSource:             model.CredentialSource(record.CredentialSource),
		CredentialSourceTransitioned: record.CredentialSourceTransitioned,
		ClientIdentityRevision:       record.ClientIdentityRevision,
		Flavor:                       model.OAuth2Flavor(record.Flavor),
		IssuerURI:                    record.IssuerURI,
		Discovery: model.DiscoveryConfig{
			EnableDiscovery: record.EnableDiscovery,
		},
		ResourceExplicit: record.ResourceExplicit,
		Endpoints: model.OAuth2Endpoints{
			TokenEndpoint:     record.TokenEndpoint,
			AuthorizeEndpoint: record.AuthorizeEndpoint,
		},
		CreatedAt:           record.CreatedAt,
		AuthorizationParams: maps.Clone(map[string]string(record.AuthorizationParams)),
		UpdatedAt:           record.UpdatedAt,
		Version:             record.Version,
	}
	if record.IconSVG != nil {
		source := *record.IconSVG
		entity.IconSVG = &source
	}
	if entity.ObjectMetadata, err = restoreObjectMetadata("recordToEntity", record.Labels, record.Annotations); err != nil {
		return nil, err
	}
	if record.ClientID != nil {
		entity.ClientID = id.ClientID(*record.ClientID)
	}
	if record.ClientIdentity != nil {
		entity.ClientIdentity = new(id.ClientID(*record.ClientIdentity))
	}

	if record.MetadataURL != nil {
		s := *record.MetadataURL
		entity.Discovery.MetadataURL = &s
	}
	if record.ResourceURL != nil {
		s := *record.ResourceURL
		entity.Discovery.ResourceURL = &s
	}
	if record.ClientMethod != nil {
		entity.Discovery.ClientMethod = model.ClientBootstrapMethod(*record.ClientMethod)
	}
	if record.DiscoveryLastAttemptAt != nil {
		attempt := *record.DiscoveryLastAttemptAt
		entity.DiscoveryStatus.LastAttemptAt = &attempt
	}
	if record.DiscoveryLastSuccessAt != nil {
		success := *record.DiscoveryLastSuccessAt
		entity.DiscoveryStatus.LastSuccessAt = &success
	}
	if record.DiscoveryFailureReason != nil {
		reason := *record.DiscoveryFailureReason
		entity.DiscoveryStatus.FailureReason = &reason
	}

	if record.Scopes != nil {
		entity.Scopes = make([]model.OAuthScope, len(record.Scopes))
		copy(entity.Scopes, record.Scopes)
	}

	if record.ProtectedResources != nil {
		entity.ProtectedResources = make([]string, len(record.ProtectedResources))
		copy(entity.ProtectedResources, record.ProtectedResources)
	}

	return entity, nil
}

func invalidProviderRecord(message string) error {
	return storage.NewStorageError("recordToEntity", storage.ErrorKindValidation, nil, message)
}

func clientAuthenticationFromRecord(record *ThirdpartyOAuth2ProviderRecord) (model.TokenEndpointAuthMethod, error) {
	registration := model.ClientRegistration(record.ClientRegistration)
	if registration != model.ClientRegistrationStatic && registration != model.ClientRegistrationCIMD {
		return "", invalidProviderRecord("stored client_registration is invalid")
	}
	if registration == model.ClientRegistrationCIMD {
		if record.CredentialSource != string(model.CredentialSourceStored) || record.SecretCiphertext != nil || record.Flavor == string(model.OAuth2FlavorGoogle) ||
			(record.ClientMethod != nil && *record.ClientMethod == string(model.ClientBootstrapDCR)) ||
			(record.TokenEndpointAuthMethod == nil || (*record.TokenEndpointAuthMethod != string(model.TokenEndpointAuthMethodPrivateKeyJWT) && *record.TokenEndpointAuthMethod != string(model.TokenEndpointAuthMethodNone))) {
			return "", invalidProviderRecord("stored client_registration is incompatible with client authentication")
		}
	} else if (record.TokenEndpointAuthMethod != nil && *record.TokenEndpointAuthMethod == string(model.TokenEndpointAuthMethodPrivateKeyJWT)) ||
		(record.ClientMethod != nil && *record.ClientMethod == string(model.ClientBootstrapCIMD)) {
		return "", invalidProviderRecord("stored client_registration is incompatible with client authentication")
	}
	if record.ClientMethod != nil && *record.ClientMethod == string(model.ClientBootstrapCIMD) &&
		(record.TokenEndpointAuthMethod == nil || *record.TokenEndpointAuthMethod != string(model.TokenEndpointAuthMethodPrivateKeyJWT)) {
		return "", invalidProviderRecord("discovered CIMD requires private_key_jwt authentication")
	}
	switch model.CredentialSource(record.CredentialSource) {
	case model.CredentialSourceFilesystem:
		if record.ClientID != nil || record.SecretCiphertext != nil || record.TokenEndpointAuthMethod != nil || record.ResourceURL != nil || record.ClientMethod != nil {
			return "", invalidProviderRecord("filesystem credentials and discovery client state must be absent in stored record")
		}
		if record.Flavor != string(model.OAuth2FlavorStandard) && record.Flavor != string(model.OAuth2FlavorGitHub) {
			return "", invalidProviderRecord("filesystem credential_source is not supported for stored flavor")
		}
		if record.CanonicalID == nil || canonical.Validate(record.CanonicalID) != nil {
			return "", invalidProviderRecord("filesystem credential_source requires a valid stored canonical_id")
		}
		return "", nil
	case model.CredentialSourceStored:
		if record.ClientID == nil || *record.ClientID == "" {
			return "", invalidProviderRecord("stored client_id cannot be absent or empty")
		}
	default:
		return "", invalidProviderRecord("stored credential_source is invalid")
	}
	if record.TokenEndpointAuthMethod != nil {
		method := model.TokenEndpointAuthMethod(*record.TokenEndpointAuthMethod)
		if method == "client_secret_basic" || method == "client_secret_post" {
			if record.ClientMethod == nil || *record.ClientMethod != string(model.ClientBootstrapDCR) {
				return "", invalidProviderRecord("stored token_endpoint_auth_method is invalid")
			}
			if len(record.SecretCiphertext) == 0 {
				return "", invalidProviderRecord("stored confidential client secret ciphertext cannot be empty")
			}
			return method, nil
		}
		if err := method.Validate(); err != nil || method.IsAbsent() {
			return "", invalidProviderRecord("stored token_endpoint_auth_method is invalid")
		}
		if record.SecretCiphertext != nil {
			return "", invalidProviderRecord("stored token endpoint authentication method and client secret state must agree")
		}
		return method, nil
	}
	if len(record.SecretCiphertext) == 0 {
		return "", invalidProviderRecord("stored confidential client secret ciphertext cannot be empty")
	}
	return "", nil
}
