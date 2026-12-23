package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/canonical"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
)

// credentialMaxBodyBytes bounds a body that can carry a credential. It fits the largest valid
// annotation map of a service account sent as \u00XX escapes beside a 16 KiB JWT.
const credentialMaxBodyBytes = 512 << 10

const (
	invalidCredentialMember = "credential must be one JSON object with known members of the documented types" // #nosec G101 -- error text, not a credential.
	refusedOnUpdate         = " is not accepted here; use PUT /api/services/{service-id}/credential"
	refusedOnCreate         = " is not accepted here; use the credential member"
)

// memberPresence records that a JSON member is present, with any value, and drops the value.
type memberPresence bool

// UnmarshalJSON implements json.Unmarshaler.
func (p *memberPresence) UnmarshalJSON([]byte) error {
	*p = true
	return nil
}

// refusedCredentialMembers detects the credential members that no service body accepts at its top level.
type refusedCredentialMembers struct {
	ClientSecret            memberPresence `json:"client_secret"`
	ClientID                memberPresence `json:"client_id"`
	CredentialSource        memberPresence `json:"credential_source"`
	ClientRegistration      memberPresence `json:"client_registration"`
	TokenEndpointAuthMethod memberPresence `json:"token_endpoint_auth_method"`
}

// first names the first present member, or returns an empty string.
func (m refusedCredentialMembers) first() string {
	switch {
	case bool(m.ClientSecret):
		return "client_secret"
	case bool(m.ClientID):
		return "client_id"
	case bool(m.CredentialSource):
		return "credential_source"
	case bool(m.ClientRegistration):
		return "client_registration"
	case bool(m.TokenEndpointAuthMethod):
		return "token_endpoint_auth_method"
	default:
		return ""
	}
}

// statedString distinguishes an omitted member from a null or empty one.
type statedString struct {
	stated bool
	value  string
}

// UnmarshalJSON implements json.Unmarshaler. A null value is stated and empty.
func (s *statedString) UnmarshalJSON(data []byte) error {
	s.stated, s.value = true, ""
	return json.Unmarshal(data, &s.value)
}

// serviceCredentialMembers are the members that create and the credential write share.
type serviceCredentialMembers struct {
	CredentialSource        statedString `json:"credential_source"`
	ClientRegistration      statedString `json:"client_registration"`
	TokenEndpointAuthMethod *string      `json:"token_endpoint_auth_method"`
	ClientID                statedString `json:"client_id"`
	ClientSecret            statedString `json:"client_secret"`
}

func (m serviceCredentialMembers) secret() model.Secret {
	if m.ClientSecret.value == "" {
		return model.NewAbsentSecret()
	}
	return model.NewPlaintextSecret(m.ClientSecret.value)
}

type serviceCredentialWriteRequest struct {
	serviceCredentialMembers
	IssuerURI    *string                 `json:"issuer_uri"`
	Endpoints    *OAuth2EndpointsRequest `json:"endpoints"`
	OAuth2Flavor *string                 `json:"oauth2_flavor"`
	CanonicalID  *string                 `json:"canonical_id"`
}

func (r serviceCredentialWriteRequest) toDomain() model.ServiceCredentialWrite {
	write := model.ServiceCredentialWrite{
		CredentialSource: model.CredentialSource(r.CredentialSource.value),
		Secret:           r.secret(),
		SecretStated:     r.ClientSecret.stated,
		IssuerURI:        r.IssuerURI,
		CanonicalID:      r.CanonicalID,
	}
	if r.ClientRegistration.stated {
		write.ClientRegistration = new(model.ClientRegistration(r.ClientRegistration.value))
	}
	if r.TokenEndpointAuthMethod != nil {
		write.TokenEndpointAuthMethod = new(model.TokenEndpointAuthMethod(*r.TokenEndpointAuthMethod))
	}
	if r.ClientID.stated {
		write.ClientID = new(id.ClientID(r.ClientID.value))
	}
	if r.Endpoints != nil {
		write.Endpoints = &model.OAuth2Endpoints{TokenEndpoint: r.Endpoints.TokenEndpoint, AuthorizeEndpoint: r.Endpoints.AuthorizeEndpoint}
	}
	if r.OAuth2Flavor != nil {
		write.Flavor = new(model.OAuth2Flavor(*r.OAuth2Flavor))
	}
	return write
}

// serviceCredentialEchoRequest reads the four compared members of a repeated credential block.
type serviceCredentialEchoRequest struct {
	CredentialSource        statedString   `json:"credential_source"`
	ClientRegistration      statedString   `json:"client_registration"`
	TokenEndpointAuthMethod statedString   `json:"token_endpoint_auth_method"`
	ClientID                statedString   `json:"client_id"`
	ClientSecret            memberPresence `json:"client_secret"`
}

func (r serviceCredentialEchoRequest) toDomain() model.ServiceCredentialEcho {
	echo := model.ServiceCredentialEcho{}
	if r.CredentialSource.stated {
		echo.CredentialSource = new(model.CredentialSource(r.CredentialSource.value))
	}
	if r.ClientRegistration.stated {
		echo.ClientRegistration = new(model.ClientRegistration(r.ClientRegistration.value))
	}
	if r.TokenEndpointAuthMethod.stated {
		echo.TokenEndpointAuthMethod = new(model.TokenEndpointAuthMethod(r.TokenEndpointAuthMethod.value))
	}
	if r.ClientID.stated {
		echo.ClientID = new(id.ClientID(r.ClientID.value))
	}
	return echo
}

// decodeCredentialMember decodes a present credential member of a service body. Its error is a
// constant, because the member can carry a secret.
func decodeCredentialMember(raw json.RawMessage, strict bool, target any) error {
	if raw == nil {
		return nil
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return errors.New(invalidCredentialMember)
	}
	err := json.Unmarshal(raw, target)
	if err == nil && strict {
		err = strictUnmarshal(raw, target)
	}
	if err != nil {
		return errors.New(invalidCredentialMember)
	}
	return nil
}

// ServiceCredentialResponse is the non-secret view of a service credential.
type ServiceCredentialResponse struct {
	CredentialSource        model.CredentialSource         `json:"credential_source"`
	ClientRegistration      model.ClientRegistration       `json:"client_registration"`
	TokenEndpointAuthMethod *model.TokenEndpointAuthMethod `json:"token_endpoint_auth_method"`
	ClientID                string                         `json:"client_id,omitempty"`
	SecretStored            bool                           `json:"secret_stored"`
	ManagedBy               model.CredentialManager        `json:"managed_by"`
	ChangedAt               *string                        `json:"changed_at"`
}

func toServiceCredentialResponse(credential model.ServiceCredentialMetadata) ServiceCredentialResponse {
	response := ServiceCredentialResponse{
		CredentialSource:   credential.CredentialSource,
		ClientRegistration: credential.ClientRegistration,
		ClientID:           credential.ClientID.String(),
		SecretStored:       credential.SecretStored,
		ManagedBy:          credential.ManagedBy,
	}
	if !credential.TokenEndpointAuthMethod.IsAbsent() {
		response.TokenEndpointAuthMethod = &credential.TokenEndpointAuthMethod
	}
	if credential.ChangedAt != nil {
		response.ChangedAt = new(credential.ChangedAt.UTC().Format(time.RFC3339))
	}
	return response
}

// GetServiceCredential handles GET /api/services/{service-id}/credential.
func (h *ServicesHandler) GetServiceCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reference := chi.URLParam(r, "service-id")
	if _, err := id.ParseServiceID(reference); err != nil && (reference == "" || canonical.Validate(&reference) != nil) {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid service ID", "service ID is invalid")
		return
	}
	serviceID, err := h.providerService.ResolveID(ctx, reference)
	if err != nil {
		h.handleStorageError(w, r, "GetServiceCredential", err)
		return
	}
	entity, err := h.providerService.Describe(ctx, serviceID)
	if err != nil {
		h.handleStorageError(w, r, "GetServiceCredential", err)
		return
	}
	h.writeCredential(ctx, w, entity)
}

// ReplaceServiceCredential handles PUT /api/services/{service-id}/credential. The precondition is
// checked before the body is read, so that a caller without one sends no secret into the broker.
func (h *ServicesHandler) ReplaceServiceCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	operator, ok := operatorPrincipalFromContext(ctx, h.logger)
	if !ok {
		h.writeError(ctx, w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	expectedVersion, err := parseIfMatch(r)
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "invalid If-Match", err.Error())
		return
	}
	if expectedVersion == nil {
		h.writeError(ctx, w, http.StatusPreconditionRequired, "precondition required", "If-Match is required")
		return
	}
	serviceID, err := id.ParseServiceID(chi.URLParam(r, "service-id"))
	if err != nil {
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", "a credential write addresses the service by its UUID")
		return
	}
	var request serviceCredentialWriteRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, credentialMaxBodyBytes))
	if err == nil {
		err = strictUnmarshal(body, &request)
	}
	if err != nil || isJSONNull(body) {
		h.writeError(ctx, w, http.StatusBadRequest, errInvalidBody.Error(), invalidStrictBody)
		return
	}
	entity, err := h.providerService.ReplaceCredential(ctx, operator, serviceID, request.toDomain(), *expectedVersion)
	if err != nil {
		h.credentialWriteError(ctx, w, err)
		return
	}
	h.writeCredential(ctx, w, entity)
}

// credentialWriteError maps a domain result. The domain has logged every failure.
func (h *ServicesHandler) credentialWriteError(ctx context.Context, w http.ResponseWriter, err error) {
	var rejection *model.ServiceCredentialRejection
	var storageErr *storage.StorageError
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
	case errors.As(err, &rejection) && rejection.Reason.IsConflict():
		h.writeError(ctx, w, http.StatusConflict, "conflict", rejection.Error())
	case errors.As(err, &rejection):
		h.writeError(ctx, w, http.StatusBadRequest, "validation failed", rejection.Error())
	case errors.Is(err, storage.ErrProviderVersionStale):
		h.writeError(ctx, w, http.StatusPreconditionFailed, "precondition failed", "service was changed; read it again and retry")
	case errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound:
		h.writeError(ctx, w, http.StatusNotFound, "service not found", storageErr.Message)
	default:
		h.writeError(ctx, w, http.StatusInternalServerError, "internal server error", "")
	}
}

func (h *ServicesHandler) writeCredential(ctx context.Context, w http.ResponseWriter, entity *model.ThirdpartyOAuth2ProviderEntity) {
	w.Header().Set("ETag", strongETag(entity.Version))
	h.writeJSON(ctx, w, http.StatusOK, toServiceCredentialResponse(entity.CredentialMetadata()))
}

// parseIfMatch returns the version of one strong ETag, or nil when the request has no If-Match.
func parseIfMatch(r *http.Request) (*int64, error) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) == 1 {
		if version, err := parseStrongETag(values[0]); err == nil {
			return &version, nil
		}
	}
	return nil, errors.New("If-Match must be one strong ETag")
}

// configurationConflicts maps the refusals of a configuration write to their fixed messages.
var configurationConflicts = []struct {
	cause   error
	message string
}{
	{thirdparty.ErrCredentialDiffers, "credential differs from the stored credential; use PUT /api/services/{service-id}/credential"},
	{thirdparty.ErrGoogleFlavorChange, "oauth2_flavor change to or from google requires a credential write; use PUT /api/services/{service-id}/credential"},
	{thirdparty.ErrDiscoveryRequiresNoSecret, "conversion to a discovery-backed client requires a service without a stored secret"},
	{thirdparty.ErrDiscoveryManagementChange, "leaving discovery management requires a credential write; use PUT /api/services/{service-id}/credential"},
	{thirdparty.ErrTokenDestinationChange, "issuer_uri or token_endpoint change requires a credential write"},
	{thirdparty.ErrFilesystemBindingKeyChange, "canonical_id change of a filesystem service requires a credential write; use PUT /api/services/{service-id}/credential"},
}

func configurationConflictMessage(err error) (string, bool) {
	for _, conflict := range configurationConflicts {
		if errors.Is(err, conflict.cause) {
			return conflict.message, true
		}
	}
	return "", false
}
