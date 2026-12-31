package model

import (
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
)

// CredentialManager says who selects the client of a service.
type CredentialManager string

const (
	CredentialManagedByOperator  CredentialManager = "operator"
	CredentialManagedByDiscovery CredentialManager = "discovery"
)

// ServiceCredentialMetadata is the non-secret view of a Service Credential, derived from the
// entity on each read. It has no field for a secret, a digest of one, or a credential file path.
type ServiceCredentialMetadata struct {
	CredentialSource        CredentialSource
	ClientRegistration      ClientRegistration
	TokenEndpointAuthMethod TokenEndpointAuthMethod
	ClientID                id.ClientID // zero for a filesystem credential
	SecretStored            bool
	ManagedBy               CredentialManager
	ChangedAt               *time.Time // nil for a credential set before the time was recorded
}

// ServiceCredentialEcho holds the credential members that a configuration write repeats from a
// read. A nil member was not stated. An empty method states that no method is stored.
type ServiceCredentialEcho struct {
	CredentialSource        *CredentialSource
	ClientRegistration      *ClientRegistration
	TokenEndpointAuthMethod *TokenEndpointAuthMethod
	ClientID                *id.ClientID
}

// CredentialMetadata derives the non-secret view of the service's credential.
func (e *ThirdpartyOAuth2ProviderEntity) CredentialMetadata() ServiceCredentialMetadata {
	metadata := ServiceCredentialMetadata{
		CredentialSource:        e.CredentialSource,
		ClientRegistration:      e.ClientRegistration,
		TokenEndpointAuthMethod: e.TokenEndpointAuthMethod,
		ManagedBy:               CredentialManagedByOperator,
		ChangedAt:               copyTime(e.CredentialChangedAt),
	}
	if metadata.CredentialSource == "" {
		metadata.CredentialSource = CredentialSourceStored
	}
	if metadata.CredentialSource == CredentialSourceStored {
		metadata.ClientID = e.ClientID
		metadata.SecretStored = !e.Secret.IsAbsent()
	}
	if e.Discovery.ResourceURL != nil {
		metadata.ManagedBy = CredentialManagedByDiscovery
	}
	return metadata
}

// HoldsStoredOperatorSecret reports whether the broker stores a secret that the operator supplied.
func (m ServiceCredentialMetadata) HoldsStoredOperatorSecret() bool {
	return m.CredentialSource == CredentialSourceStored && m.SecretStored && !m.IsDiscoveryBacked()
}

// HoldsOperatorSecret also counts a mounted secret, which is bound to its destination like a stored one.
func (m ServiceCredentialMetadata) HoldsOperatorSecret() bool {
	return m.HoldsStoredOperatorSecret() || m.CredentialSource == CredentialSourceFilesystem
}

// IsDiscoveryBacked reports whether protected-resource discovery selected the client.
func (m ServiceCredentialMetadata) IsDiscoveryBacked() bool {
	return m.ManagedBy == CredentialManagedByDiscovery
}

// DiffersFrom reports whether a stated member is not equal to the stored value.
func (m ServiceCredentialMetadata) DiffersFrom(echo ServiceCredentialEcho) bool {
	return echo.CredentialSource != nil && *echo.CredentialSource != m.CredentialSource ||
		echo.ClientRegistration != nil && *echo.ClientRegistration != m.ClientRegistration ||
		echo.TokenEndpointAuthMethod != nil && *echo.TokenEndpointAuthMethod != m.TokenEndpointAuthMethod ||
		echo.ClientID != nil && *echo.ClientID != m.ClientID
}

// LogValue renders the metadata group of an audit record. Members without a stored value are omitted.
func (m ServiceCredentialMetadata) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("credential_source", string(m.CredentialSource)),
		slog.String("client_registration", string(m.ClientRegistration)),
	}
	if !m.TokenEndpointAuthMethod.IsAbsent() {
		attrs = append(attrs, slog.String("token_endpoint_auth_method", string(m.TokenEndpointAuthMethod)))
	}
	if !m.ClientID.IsZero() {
		clientID := m.ClientID.String()
		if m.ClientRegistration == ClientRegistrationCIMD {
			clientID = security.RedactURL(clientID)
		}
		attrs = append(attrs, slog.String("client_id", clientID))
	}
	attrs = append(attrs, slog.Bool("secret_stored", m.SecretStored), slog.String("managed_by", string(m.ManagedBy)))
	if m.ChangedAt != nil {
		attrs = append(attrs, slog.Time("changed_at", *m.ChangedAt))
	}
	return slog.GroupValue(attrs...)
}

func copyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
