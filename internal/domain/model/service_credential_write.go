package model

import (
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/canonical"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// secretPlaceholder is the text that read responses before Admin API 5.0.0 showed for a secret.
const secretPlaceholder = "REDACTED"

// ServiceCredentialRejectionReason is the closed set of reasons in an audit record of a refused
// service credential.
type ServiceCredentialRejectionReason string

const (
	ServiceCredentialSourceRequired         ServiceCredentialRejectionReason = "credential_source_required" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialModeInvalid            ServiceCredentialRejectionReason = "mode_invalid"
	ServiceCredentialClientIDRequired       ServiceCredentialRejectionReason = "client_id_required" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialSecretRequired         ServiceCredentialRejectionReason = "secret_required"
	ServiceCredentialMemberNotAccepted      ServiceCredentialRejectionReason = "member_not_accepted" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialSecretPlaceholder      ServiceCredentialRejectionReason = "secret_placeholder"
	ServiceCredentialCanonicalIDRequired    ServiceCredentialRejectionReason = "canonical_id_required" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialGoogleKeyInvalid       ServiceCredentialRejectionReason = "google_key_invalid"
	ServiceCredentialDestinationNotAccepted ServiceCredentialRejectionReason = "destination_not_accepted"
	ServiceCredentialDestinationRequired    ServiceCredentialRejectionReason = "destination_required"
	ServiceCredentialCanonicalIDNotAccepted ServiceCredentialRejectionReason = "canonical_id_not_accepted"
	ServiceCredentialCanonicalIDInvalid     ServiceCredentialRejectionReason = "canonical_id_invalid" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialDestinationInvalid     ServiceCredentialRejectionReason = "destination_invalid"
	ServiceCredentialFlavorNotAccepted      ServiceCredentialRejectionReason = "flavor_not_accepted"  // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialCIMDKeyUnavailable     ServiceCredentialRejectionReason = "cimd_key_unavailable" // #nosec G101 -- rejection reason code, not a credential.
	ServiceCredentialSessionsExist          ServiceCredentialRejectionReason = "sessions_exist"
)

// IsConflict reports whether stored state, not the request, causes the refusal.
func (r ServiceCredentialRejectionReason) IsConflict() bool {
	return r == ServiceCredentialCIMDKeyUnavailable || r == ServiceCredentialSessionsExist
}

// ServiceCredentialRejection is a refused service credential. On a credential write its message
// names a member or a rule and never repeats a submitted value.
type ServiceCredentialRejection struct {
	Reason  ServiceCredentialRejectionReason
	message string
}

// NewServiceCredentialRejection returns a refusal with a message that is safe to show.
func NewServiceCredentialRejection(reason ServiceCredentialRejectionReason, message string) *ServiceCredentialRejection {
	return &ServiceCredentialRejection{Reason: reason, message: message}
}

func (r *ServiceCredentialRejection) Error() string { return r.message }

func refuseServiceCredential(reason ServiceCredentialRejectionReason, message string) error {
	return NewServiceCredentialRejection(reason, message)
}

// ServiceCredentialWrite states the complete resulting credential of a service. Nothing is kept
// by omission. A nil pointer means that the request did not state the member.
type ServiceCredentialWrite struct {
	CredentialSource        CredentialSource
	ClientRegistration      *ClientRegistration
	TokenEndpointAuthMethod *TokenEndpointAuthMethod
	ClientID                *id.ClientID
	Secret                  Secret
	SecretStated            bool
	IssuerURI               *string
	Endpoints               *OAuth2Endpoints
	Flavor                  *OAuth2Flavor
	CanonicalID             *string
}

// StatesSecret reports whether the write carries a nonempty secret.
func (w ServiceCredentialWrite) StatesSecret() bool {
	_, err := w.Secret.GetPlaintext()
	return err == nil
}

// StatesDestination reports whether the write names an issuer or endpoints.
func (w ServiceCredentialWrite) StatesDestination() bool {
	return w.IssuerURI != nil || w.Endpoints != nil
}

// LeavesGoogle reports whether the write changes the stored flavor away from google.
func (w ServiceCredentialWrite) LeavesGoogle(stored *ThirdpartyOAuth2ProviderEntity) bool {
	return w.Flavor != nil && *w.Flavor != OAuth2FlavorGoogle && stored.effectiveFlavor() == OAuth2FlavorGoogle
}

// Registration returns the stated registration, or the one that the method selects.
func (w ServiceCredentialWrite) Registration() ClientRegistration {
	if w.ClientRegistration != nil {
		return *w.ClientRegistration
	}
	return ResolveClientRegistration(w.method())
}

func (w ServiceCredentialWrite) method() TokenEndpointAuthMethod {
	if w.TokenEndpointAuthMethod == nil {
		return ""
	}
	return *w.TokenEndpointAuthMethod
}

// Apply validates the stated credential against the stored service and returns the service with
// that credential. The result carries the stated destination unresolved, a plaintext secret, and
// no client ID for a CIMD client. The stored entity is not changed. Every error is a
// *ServiceCredentialRejection.
func (w ServiceCredentialWrite) Apply(stored *ThirdpartyOAuth2ProviderEntity) (*ThirdpartyOAuth2ProviderEntity, error) {
	if err := w.validateMembers(stored); err != nil {
		return nil, err
	}
	proposed := w.replaceIn(stored)
	if err := proposed.validateCredentialState(false); err != nil {
		var rejection *ServiceCredentialRejection
		switch {
		case !errors.As(err, &rejection):
			return nil, refuseServiceCredential(ServiceCredentialModeInvalid, err.Error())
		case rejection.Reason == ServiceCredentialGoogleKeyInvalid:
			return nil, refuseServiceCredential(rejection.Reason, "client_secret must be a Google service account JSON key with client_id, client_email, private_key and a token_uri on the host of issuer_uri")
		default:
			return nil, rejection
		}
	}
	if err := w.validateDestinationAcceptance(stored, proposed); err != nil {
		return nil, err
	}
	proposed.ClientIDProvided, proposed.ClientRegistrationProvided = false, false
	return proposed, nil
}

// validateMembers checks the rules that need no resulting state.
func (w ServiceCredentialWrite) validateMembers(stored *ThirdpartyOAuth2ProviderEntity) error {
	if w.CredentialSource == "" {
		return refuseServiceCredential(ServiceCredentialSourceRequired, "credential_source is required")
	}
	if isSecretPlaceholder(w.Secret) {
		return refuseServiceCredential(ServiceCredentialSecretPlaceholder, "client_secret must not be a redaction placeholder")
	}
	if w.TokenEndpointAuthMethod != nil && w.TokenEndpointAuthMethod.IsAbsent() {
		return refuseServiceCredential(ServiceCredentialModeInvalid, `token_endpoint_auth_method: only "none" and "private_key_jwt" are accepted`)
	}
	if w.Flavor != nil {
		if w.Flavor.Validate() != nil {
			return refuseServiceCredential(ServiceCredentialFlavorNotAccepted, "oauth2_flavor must be standard, github or google")
		}
		if (*w.Flavor == OAuth2FlavorGoogle) == (stored.effectiveFlavor() == OAuth2FlavorGoogle) {
			return refuseServiceCredential(ServiceCredentialFlavorNotAccepted, "oauth2_flavor is accepted here only to state a change to or from google")
		}
	}
	if w.CanonicalID != nil {
		if w.CredentialSource != CredentialSourceFilesystem {
			return refuseServiceCredential(ServiceCredentialCanonicalIDNotAccepted, "canonical_id is accepted here only with credential_source filesystem")
		}
		if err := canonical.Validate(w.CanonicalID); err != nil {
			return refuseServiceCredential(ServiceCredentialCanonicalIDInvalid, err.Error())
		}
	}
	if w.CredentialSource == CredentialSourceFilesystem && w.SecretStated {
		return refuseServiceCredential(ServiceCredentialMemberNotAccepted, "inline credentials must be absent for filesystem credential_source")
	}
	return nil
}

// replaceIn returns a copy of stored with the stated members and without discovery management.
func (w ServiceCredentialWrite) replaceIn(stored *ThirdpartyOAuth2ProviderEntity) *ThirdpartyOAuth2ProviderEntity {
	proposed := stored.Copy()
	previousSource := stored.CredentialMetadata().CredentialSource
	proposed.CredentialSource = w.CredentialSource
	proposed.CredentialSourceTransitioned = stored.CredentialSourceTransitioned || previousSource != w.CredentialSource
	proposed.ClientRegistration, proposed.ClientRegistrationProvided = w.Registration(), w.ClientRegistration != nil
	proposed.TokenEndpointAuthMethod = w.method()
	proposed.ClientID, proposed.ClientIDProvided = "", w.ClientID != nil
	if w.ClientID != nil {
		proposed.ClientID = *w.ClientID
	}
	proposed.Secret = NewAbsentSecret()
	if w.StatesSecret() {
		proposed.Secret = w.Secret
	}
	proposed.Discovery.ResourceURL, proposed.Discovery.ClientMethod = nil, ""
	proposed.ResourceExplicit, proposed.DiscoveryStatus = false, DiscoveryStatus{}
	if w.Flavor != nil {
		proposed.Flavor = *w.Flavor
	}
	if w.CanonicalID != nil {
		canonicalID := *w.CanonicalID
		proposed.CanonicalID = &canonicalID
	}
	if w.IssuerURI != nil {
		proposed.IssuerURI = *w.IssuerURI
	}
	if w.Endpoints != nil {
		proposed.Endpoints = *w.Endpoints
	}
	return proposed
}

// validateDestinationAcceptance binds a new destination to a secret that the same request states,
// to a mounted secret, or to the end of a Google configuration.
func (w ServiceCredentialWrite) validateDestinationAcceptance(stored, proposed *ThirdpartyOAuth2ProviderEntity) error {
	if w.LeavesGoogle(stored) {
		if w.IssuerURI == nil || w.Endpoints == nil {
			return refuseServiceCredential(ServiceCredentialDestinationRequired, "a change of oauth2_flavor away from google requires issuer_uri and endpoints")
		}
		return nil
	}
	if !w.StatesDestination() {
		return nil
	}
	if w.CredentialSource != CredentialSourceFilesystem && !w.StatesSecret() {
		return refuseServiceCredential(ServiceCredentialDestinationNotAccepted, "issuer_uri and endpoints are accepted here only with a client_secret, with credential_source filesystem, or with a change of oauth2_flavor away from google")
	}
	if proposed.effectiveFlavor() == OAuth2FlavorGoogle && w.Endpoints != nil &&
		(w.Endpoints.TokenEndpoint != proposed.Endpoints.TokenEndpoint || w.Endpoints.AuthorizeEndpoint != proposed.Endpoints.AuthorizeEndpoint) {
		return refuseServiceCredential(ServiceCredentialDestinationInvalid, "endpoints of a Google-flavor service must equal the endpoints that the key defines")
	}
	return nil
}

// ValidateResolved checks the result of Apply after its destination is resolved.
func (w ServiceCredentialWrite) ValidateResolved(proposed *ThirdpartyOAuth2ProviderEntity, skipHTTPSValidation bool) error {
	outbound := ServiceCredentialModeInvalid
	if w.StatesDestination() {
		outbound = ServiceCredentialDestinationInvalid
		if proposed.Endpoints.TokenEndpoint == "" || proposed.Endpoints.AuthorizeEndpoint == "" {
			return refuseServiceCredential(outbound, "endpoints with token_endpoint and authorize_endpoint are required when discovery does not supply them")
		}
		if err := proposed.validateDestination(skipHTTPSValidation); err != nil {
			return refuseServiceCredential(outbound, err.Error())
		}
	}
	if proposed.ValidateOutboundCredentials() != nil {
		return refuseServiceCredential(outbound, "token_endpoint and authorization_params must not carry client authentication for a client without a client secret")
	}
	return nil
}

func isSecretPlaceholder(secret Secret) bool {
	plaintext, err := secret.GetPlaintext()
	return err == nil && plaintext == secretPlaceholder
}
