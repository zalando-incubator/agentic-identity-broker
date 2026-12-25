package model

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// ServiceAccountJWTMaxBytes is the fixed upper bound of a stored compact JWS, checked before any
// parsing.
const ServiceAccountJWTMaxBytes = 16384

// CredentialFormat is the shape of a service account's secret within its kind.
type CredentialFormat string

const (
	// CredentialFormatSignedJWT is a JWT signed outside the broker, stored exactly as submitted.
	CredentialFormatSignedJWT CredentialFormat = "signed_jwt"
	// CredentialFormatPrivateKey is a private key with which the broker signs assertions.
	CredentialFormatPrivateKey CredentialFormat = "private_key"
	// CredentialFormatGoogleServiceAccountJSON is a Google service-account key file.
	CredentialFormatGoogleServiceAccountJSON CredentialFormat = "google_service_account_json" // #nosec G101 -- format name, not a credential.
	// CredentialFormatClientSecret is an OAuth2 client with a secret.
	CredentialFormatClientSecret CredentialFormat = "client_secret"
	// CredentialFormatPrivateKeyJWT is an OAuth2 client that authenticates with a signed assertion.
	CredentialFormatPrivateKeyJWT CredentialFormat = "private_key_jwt" // #nosec G101 -- format name, not a credential.
)

// formatsByKind is the kind and format matrix.
var formatsByKind = map[ServiceAccountKind][]CredentialFormat{
	ServiceAccountKindJWTBearer:         {CredentialFormatSignedJWT, CredentialFormatPrivateKey, CredentialFormatGoogleServiceAccountJSON},
	ServiceAccountKindClientCredentials: {CredentialFormatClientSecret, CredentialFormatPrivateKeyJWT},
}

// AcceptsFormat reports whether a credential of the format belongs to an account of the kind.
func (k ServiceAccountKind) AcceptsFormat(format CredentialFormat) bool {
	return slices.Contains(formatsByKind[k], format)
}

// CredentialUse states what a stored JWT is.
type CredentialUse string

const (
	// CredentialUseAccessToken is a stored JWT that is handed out as an access token. It is the
	// default when a credential states no use.
	CredentialUseAccessToken CredentialUse = "access_token"
	// CredentialUseAssertion is reserved for a stored JWT used as an assertion at a token
	// endpoint. It is refused until a later feature offers it.
	CredentialUseAssertion CredentialUse = "assertion"
)

// CredentialRejectionReason names the credential rule a write failed.
type CredentialRejectionReason string

const (
	// CredentialRejectionUnsupportedFormat means the format does not belong to the account's kind.
	CredentialRejectionUnsupportedFormat CredentialRejectionReason = "unsupported_format"
	// CredentialRejectionUnsupportedUse means the use is neither absent nor access_token.
	CredentialRejectionUnsupportedUse CredentialRejectionReason = "unsupported_use"
	// CredentialRejectionMissingJWT means the credential carries no jwt.
	CredentialRejectionMissingJWT CredentialRejectionReason = "missing_jwt"
	// CredentialRejectionTooLarge means the jwt is longer than ServiceAccountJWTMaxBytes.
	CredentialRejectionTooLarge CredentialRejectionReason = "too_large"
	// CredentialRejectionMalformed means the jwt is not a compact JWS with valid JWT claims.
	CredentialRejectionMalformed CredentialRejectionReason = "malformed"
	// CredentialRejectionUnsigned means the jwt header states no alg, or alg none.
	CredentialRejectionUnsigned CredentialRejectionReason = "unsigned"
	// CredentialRejectionExpired means the jwt states an exp at or before the request time.
	CredentialRejectionExpired CredentialRejectionReason = "expired"
	// CredentialRejectionForeignMember means the credential carries a member of another format.
	CredentialRejectionForeignMember CredentialRejectionReason = "foreign_member"
	// CredentialRejectionMissingMember means a required member is missing or empty.
	CredentialRejectionMissingMember CredentialRejectionReason = "missing_member"
	// CredentialRejectionInvalidMember means a member is too long or holds a control character.
	CredentialRejectionInvalidMember CredentialRejectionReason = "invalid_member"
	// CredentialRejectionUnsupportedAlgorithm means the algorithm is neither RS256 nor ES256.
	CredentialRejectionUnsupportedAlgorithm CredentialRejectionReason = "unsupported_algorithm"
	// CredentialRejectionAlgorithmMismatch means the algorithm does not fit the key.
	CredentialRejectionAlgorithmMismatch CredentialRejectionReason = "algorithm_mismatch" // #nosec G101 -- reason name, not a credential.
	// CredentialRejectionInvalidTokenEndpoint means token_endpoint is not an acceptable URL.
	CredentialRejectionInvalidTokenEndpoint CredentialRejectionReason = "invalid_token_endpoint"
	// CredentialRejectionPrivateKeyTooLarge means the PEM is longer than ServiceAccountPrivateKeyMaxBytes.
	CredentialRejectionPrivateKeyTooLarge CredentialRejectionReason = "private_key_too_large"
	// CredentialRejectionPrivateKeyMalformed means the PEM is not one unencrypted private key.
	CredentialRejectionPrivateKeyMalformed CredentialRejectionReason = "private_key_malformed" // #nosec G101 -- reason name, not a credential.
	// CredentialRejectionPrivateKeyUnsupported means the key's type or size is not offered.
	CredentialRejectionPrivateKeyUnsupported CredentialRejectionReason = "private_key_unsupported" // #nosec G101 -- reason name, not a credential.
	// CredentialRejectionGoogleJSONTooLarge means the Google key file is longer than 32768 bytes.
	CredentialRejectionGoogleJSONTooLarge CredentialRejectionReason = "google_json_too_large" // #nosec G101 -- reason name, not a credential.
	// CredentialRejectionGoogleJSONInvalid means the text is no complete Google key file.
	CredentialRejectionGoogleJSONInvalid CredentialRejectionReason = "google_json_invalid"
	// CredentialRejectionGoogleJSONMissingKeyID means the Google key file states no private_key_id.
	CredentialRejectionGoogleJSONMissingKeyID CredentialRejectionReason = "google_json_missing_key_id"
	// CredentialRejectionGoogleJSONKeyUnsupported means the Google key is no usable RSA key.
	CredentialRejectionGoogleJSONKeyUnsupported CredentialRejectionReason = "google_json_key_unsupported" // #nosec G101 -- reason name, not a credential.
	// CredentialRejectionGoogleJSONInvalidTokenURI means token_uri is not an acceptable URL.
	CredentialRejectionGoogleJSONInvalidTokenURI CredentialRejectionReason = "google_json_invalid_token_uri"
	// CredentialRejectionUnsupportedAuthMethod means the token_endpoint_auth_method is not offered.
	CredentialRejectionUnsupportedAuthMethod CredentialRejectionReason = "unsupported_token_endpoint_auth_method"
)

// CredentialValidationError reports the failed credential rule. Its message is constant per rule
// and never contains the submitted value.
type CredentialValidationError struct {
	Reason CredentialRejectionReason
	// message is set for a rule whose text names the kind, the member or the format.
	message string
}

var credentialRejectionMessages = map[CredentialRejectionReason]string{ // #nosec G101 -- validation error messages, not credentials.
	CredentialRejectionUnsupportedUse: "credential.use must be access_token",
	CredentialRejectionMissingJWT:     "credential.jwt is required",
	CredentialRejectionTooLarge:       "credential.jwt must be at most 16384 bytes",
	CredentialRejectionMalformed:      "credential.jwt must be a compact JWS with valid JWT claims",
	CredentialRejectionUnsigned:       "credential.jwt must be a signed compact JWS",
	CredentialRejectionExpired:        "credential.jwt is expired",

	CredentialRejectionUnsupportedAlgorithm:      "credential.algorithm must be RS256 or ES256",
	CredentialRejectionAlgorithmMismatch:         "credential.algorithm must match the key: RS256 for an RSA key, ES256 for an EC P-256 key",
	CredentialRejectionInvalidTokenEndpoint:      "credential.token_endpoint must be an HTTPS URL without user information or fragment",
	CredentialRejectionPrivateKeyTooLarge:        "credential.private_key_pem must be at most 16384 bytes",
	CredentialRejectionPrivateKeyMalformed:       "credential.private_key_pem must be one unencrypted PEM private key",
	CredentialRejectionPrivateKeyUnsupported:     "credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key",
	CredentialRejectionGoogleJSONTooLarge:        "credential.service_account_json must be at most 32768 bytes",
	CredentialRejectionGoogleJSONInvalid:         "credential.service_account_json must be a Google service-account key with type service_account and non-empty client_email, private_key, token_uri and client_id",
	CredentialRejectionGoogleJSONMissingKeyID:    "credential.service_account_json must state a non-empty private_key_id",
	CredentialRejectionGoogleJSONKeyUnsupported:  "credential.service_account_json private_key must be an RSA key of at least 2048 bits",
	CredentialRejectionGoogleJSONInvalidTokenURI: "credential.service_account_json token_uri must be an HTTPS URL without user information or fragment",
	CredentialRejectionUnsupportedAuthMethod:     "credential.token_endpoint_auth_method must be client_secret_basic or client_secret_post",
}

var unsupportedFormatMessages = map[ServiceAccountKind]string{ // #nosec G101 -- validation error messages, not credentials.
	ServiceAccountKindJWTBearer:         "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer",
	ServiceAccountKindClientCredentials: "credential.format must be client_secret or private_key_jwt for kind client_credentials",
}

func (e *CredentialValidationError) Error() string {
	if e.message != "" {
		return e.message
	}
	return credentialRejectionMessages[e.Reason]
}

func rejectCredential(reason CredentialRejectionReason) (*ValidatedCredential, error) {
	return nil, &CredentialValidationError{Reason: reason}
}

func rejectCredentialWith(reason CredentialRejectionReason, message string) (*ValidatedCredential, error) {
	return nil, &CredentialValidationError{Reason: reason, message: message}
}

// ServiceAccountCredentialInput is a credential as submitted on a write. It holds a bearer
// credential, so every rendering of it is redacted. A nil member was not submitted.
type ServiceAccountCredentialInput struct {
	Format CredentialFormat
	Use    CredentialUse
	JWT    Secret
	// UsePresent and JWTPresent state that the write carried the member, also with an empty value.
	UsePresent bool
	JWTPresent bool

	Issuer                  *string
	Subject                 *string
	Audience                *string
	TokenEndpoint           *string
	Algorithm               *string
	KeyID                   *string
	ClientID                *string
	TokenEndpointAuthMethod *string
	PrivateKeyPEM           *Secret
	ServiceAccountJSON      *Secret
	ClientSecret            *Secret
}

const redactedCredential = "REDACTED"

// LogValue implements slog.LogValuer with a redacted form.
func (c ServiceAccountCredentialInput) LogValue() slog.Value {
	return slog.StringValue(redactedCredential)
}

// String implements fmt.Stringer with a redacted form.
func (c ServiceAccountCredentialInput) String() string {
	return redactedCredential
}

// GoString implements fmt.GoStringer with a redacted form.
func (c ServiceAccountCredentialInput) GoString() string {
	return redactedCredential
}

// CredentialSummary is the non-secret recognition data of a stored credential, for display and
// status only. Format discriminates it, and each format fills its own members. The claim values of
// a signed_jwt are read from the token without verification.
type CredentialSummary struct {
	Format CredentialFormat `json:"format"`

	Use CredentialUse `json:"use,omitempty"`
	Iss *string       `json:"iss,omitempty"`
	Sub *string       `json:"sub,omitempty"`
	Kid *string       `json:"kid,omitempty"`
	Exp *int64        `json:"exp,omitempty"`

	Issuer                  string                  `json:"issuer,omitempty"`
	Subject                 string                  `json:"subject,omitempty"`
	Audience                string                  `json:"audience,omitempty"`
	ClientEmail             string                  `json:"client_email,omitempty"`
	ClientID                string                  `json:"client_id,omitempty"`
	TokenEndpoint           string                  `json:"token_endpoint,omitempty"`
	TokenEndpointAuthMethod TokenEndpointAuthMethod `json:"token_endpoint_auth_method,omitempty"`
	Algorithm               string                  `json:"algorithm,omitempty"`
	KeyID                   string                  `json:"key_id,omitempty"`

	// Fingerprint is the digest of a stored JWT or of an account's public key. A client secret
	// has none.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Equal reports whether both summaries describe the same credential as far as a summary can tell.
func (s CredentialSummary) Equal(other CredentialSummary) bool {
	return reflect.DeepEqual(s, other)
}

// logClaimMaxBytes caps each claim value in log output; the values are untrusted input.
const logClaimMaxBytes = 256

// LogValue renders the summary for audit records. Strings are capped. sub, subject and
// client_email are rendered as id.Principal so that they pass through the principal policy. A URL
// is rendered without user information, query and fragment.
func (s CredentialSummary) LogValue() slog.Value {
	attrs := []slog.Attr{slog.String("format", string(s.Format))}
	text := func(key, value string) {
		if value != "" {
			attrs = append(attrs, slog.String(key, capLogValue(value)))
		}
	}
	text("use", string(s.Use))
	if s.Iss != nil {
		attrs = append(attrs, slog.String("iss", capLogValue(loggedIdentifier(*s.Iss))))
	}
	if s.Sub != nil {
		attrs = append(attrs, slog.Any("sub", id.NewPrincipal(capLogValue(*s.Sub))))
	}
	if s.Kid != nil {
		attrs = append(attrs, slog.String("kid", capLogValue(*s.Kid)))
	}
	if s.Exp != nil {
		attrs = append(attrs, slog.Int64("exp", *s.Exp))
	}
	text("issuer", loggedIdentifier(s.Issuer))
	if s.Subject != "" {
		attrs = append(attrs, slog.Any("subject", id.NewPrincipal(capLogValue(s.Subject))))
	}
	text("audience", loggedIdentifier(s.Audience))
	if s.ClientEmail != "" {
		attrs = append(attrs, slog.Any("client_email", id.NewPrincipal(capLogValue(s.ClientEmail))))
	}
	text("client_id", loggedIdentifier(s.ClientID))
	text("token_endpoint", urlWithoutQuery(s.TokenEndpoint))
	text("token_endpoint_auth_method", string(s.TokenEndpointAuthMethod))
	text("algorithm", s.Algorithm)
	text("key_id", s.KeyID)
	text("fingerprint", s.Fingerprint)
	return slog.GroupValue(attrs...)
}

// urlWithoutQuery returns scheme, host and path of a URL, and nothing when it cannot be parsed.
func urlWithoutQuery(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host, Path: parsed.Path}).String()
}

// loggedIdentifier returns an identifier that is no URL as it is, and a URL as urlWithoutQuery does.
func loggedIdentifier(value string) string {
	if !strings.Contains(value, "://") {
		return value
	}
	return urlWithoutQuery(value)
}

func capLogValue(value string) string {
	if len(value) <= logClaimMaxBytes {
		return value
	}
	end := logClaimMaxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// ValidatedCredential is a credential that passed every rule, with its derived values.
type ValidatedCredential struct {
	// Document is the plaintext credential document to encrypt.
	Document  Secret
	Summary   CredentialSummary
	ExpiresAt *time.Time
}

// CredentialValidationOptions are the facts of a write that the credential rules depend on.
type CredentialValidationOptions struct {
	// Now is the request time.
	Now time.Time
	// AllowInsecureTokenEndpoints accepts an HTTP token endpoint on a host other than loopback.
	AllowInsecureTokenEndpoints bool
}

// ValidateServiceAccountCredential applies the credential rules of the account's kind in order and
// builds the document and the summary. Library errors are never returned, because they can quote
// the input.
func ValidateServiceAccountCredential(kind ServiceAccountKind, input ServiceAccountCredentialInput, options CredentialValidationOptions) (*ValidatedCredential, error) {
	if !kind.AcceptsFormat(input.Format) {
		return rejectCredentialWith(CredentialRejectionUnsupportedFormat, unsupportedFormatMessages[kind])
	}
	if member := input.foreignMember(); member != "" {
		return rejectCredentialWith(CredentialRejectionForeignMember, "credential."+member+" is not allowed for format "+string(input.Format))
	}
	switch input.Format {
	case CredentialFormatPrivateKey:
		return validatePrivateKeyCredential(input, options)
	case CredentialFormatGoogleServiceAccountJSON:
		return validateGoogleCredential(input, options)
	case CredentialFormatClientSecret:
		return validateClientSecretCredential(input)
	case CredentialFormatPrivateKeyJWT:
		return validatePrivateKeyJWTCredential(input)
	default:
		return validateSignedJWTCredential(input, options)
	}
}

// validateSignedJWTCredential parses the token with jwx without a key: no signature is verified
// and nothing is fetched.
func validateSignedJWTCredential(input ServiceAccountCredentialInput, options CredentialValidationOptions) (*ValidatedCredential, error) {
	use := input.Use
	if use == "" {
		use = CredentialUseAccessToken
	}
	if use != CredentialUseAccessToken {
		return rejectCredential(CredentialRejectionUnsupportedUse)
	}
	token, err := input.JWT.GetPlaintext()
	if err != nil {
		return rejectCredential(CredentialRejectionMissingJWT)
	}
	if len(token) > ServiceAccountJWTMaxBytes {
		return rejectCredential(CredentialRejectionTooLarge)
	}
	// A line break passes the JOSE decoder but can never be sent in an Authorization header.
	if strings.ContainsAny(token, "\r\n") {
		return rejectCredential(CredentialRejectionMalformed)
	}
	message, err := jws.Parse([]byte(token), jws.WithCompact())
	if err != nil || len(message.Signatures()) != 1 {
		return rejectCredential(CredentialRejectionMalformed)
	}
	claims := jwt.New()
	if err := json.Unmarshal(message.Payload(), claims); err != nil {
		return rejectCredential(CredentialRejectionMalformed)
	}
	headers := message.Signatures()[0].ProtectedHeaders()
	alg, hasAlg := headers.Algorithm()
	if !hasAlg || alg == jwa.NoSignature() {
		return rejectCredential(CredentialRejectionUnsigned)
	}
	summary := CredentialSummary{Format: CredentialFormatSignedJWT, Use: use, Fingerprint: CredentialFingerprint(token)}
	var expiresAt *time.Time
	if expiration, ok := claims.Expiration(); ok {
		if !options.Now.Before(expiration) {
			return rejectCredential(CredentialRejectionExpired)
		}
		utc := expiration.UTC()
		seconds := utc.Unix()
		expiresAt, summary.Exp = &utc, &seconds
	}
	if issuer, ok := claims.Issuer(); ok {
		summary.Iss = &issuer
	}
	if subject, ok := claims.Subject(); ok {
		summary.Sub = &subject
	}
	if kid, ok := headers.KeyID(); ok {
		summary.Kid = &kid
	}
	document, err := json.Marshal(credentialDocument{Format: CredentialFormatSignedJWT, Use: use, JWT: token}) // #nosec G117 -- the document is held as a Secret and encrypted before storage; it is never returned.
	if err != nil {
		return rejectCredential(CredentialRejectionMalformed)
	}
	return &ValidatedCredential{Document: NewPlaintextSecret(string(document)), Summary: summary, ExpiresAt: expiresAt}, nil
}

// credentialDocument is the encrypted plaintext of a signed_jwt credential. All formats share the
// stored column and are discriminated by format.
type credentialDocument struct {
	Format CredentialFormat `json:"format"`
	Use    CredentialUse    `json:"use"`
	JWT    string           `json:"jwt"`
}

// StoredSignedJWT is a decrypted signed_jwt credential document. The JWT is a bearer credential.
type StoredSignedJWT struct {
	Use CredentialUse
	JWT Secret
}

// ErrCredentialDocumentInvalid means a decrypted credential document is not a complete document of a
// known format.
var ErrCredentialDocumentInvalid = errors.New("stored credential document is invalid")

// DecodeSignedJWTCredential decodes a decrypted credential document of format signed_jwt. Its
// errors never quote the document.
func DecodeSignedJWTCredential(document []byte) (*StoredSignedJWT, error) {
	var decoded credentialDocument
	if err := json.Unmarshal(document, &decoded); err != nil {
		return nil, ErrCredentialDocumentInvalid
	}
	if decoded.Format != CredentialFormatSignedJWT || decoded.JWT == "" {
		return nil, ErrCredentialDocumentInvalid
	}
	use := decoded.Use
	if use == "" {
		use = CredentialUseAccessToken
	}
	return &StoredSignedJWT{Use: use, JWT: NewPlaintextSecret(decoded.JWT)}, nil
}

// CredentialFingerprint returns the fingerprint of a stored credential.
// It is "SHA256:" and the unpadded standard base64 SHA-256 digest of the exact credential.
func CredentialFingerprint(credential string) string {
	digest := sha256.Sum256([]byte(credential))
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:])
}

// Upper bounds of credential members, in bytes.
const (
	credentialClaimMaxBytes         = 1024
	credentialTokenEndpointMaxBytes = 2048
	credentialClientIDMaxBytes      = 512
	credentialClientSecretMaxBytes  = 4096
)

// credentialMembers lists the members of each format besides format itself.
var credentialMembers = map[CredentialFormat][]string{ // #nosec G101 -- member names, not credentials.
	CredentialFormatSignedJWT:                {"use", "jwt"},
	CredentialFormatPrivateKey:               {"issuer", "subject", "audience", "token_endpoint", "algorithm", "key_id", "private_key_pem"},
	CredentialFormatGoogleServiceAccountJSON: {"service_account_json"},
	CredentialFormatClientSecret:             {"client_id", "client_secret", "token_endpoint_auth_method"},
	CredentialFormatPrivateKeyJWT:            {"client_id", "key_id", "private_key_pem"},
}

// foreignMember returns the first submitted member that does not belong to the format, or "".
func (c ServiceAccountCredentialInput) foreignMember() string {
	_, jwtErr := c.JWT.GetPlaintext()
	for _, member := range []struct {
		name      string
		submitted bool
	}{
		{"use", c.UsePresent || c.Use != ""},
		{"jwt", c.JWTPresent || jwtErr == nil},
		{"issuer", c.Issuer != nil},
		{"subject", c.Subject != nil},
		{"audience", c.Audience != nil},
		{"token_endpoint", c.TokenEndpoint != nil},
		{"algorithm", c.Algorithm != nil},
		{"key_id", c.KeyID != nil},
		{"private_key_pem", c.PrivateKeyPEM != nil},
		{"service_account_json", c.ServiceAccountJSON != nil},
		{"client_id", c.ClientID != nil},
		{"client_secret", c.ClientSecret != nil},
		{"token_endpoint_auth_method", c.TokenEndpointAuthMethod != nil},
	} {
		if member.submitted && !slices.Contains(credentialMembers[c.Format], member.name) {
			return member.name
		}
	}
	return ""
}

func missingMember(member string) error {
	_, err := rejectCredentialWith(CredentialRejectionMissingMember, "credential."+member+" is required")
	return err
}

// requiredText returns a required member that is at most maxBytes long and holds no control
// character.
func requiredText(member string, value *string, maxBytes int) (string, error) {
	if value == nil || *value == "" {
		return "", missingMember(member)
	}
	if len(*value) > maxBytes || !utf8.ValidString(*value) || strings.ContainsFunc(*value, unicode.IsControl) {
		_, err := rejectCredentialWith(CredentialRejectionInvalidMember,
			fmt.Sprintf("credential.%s must be at most %d bytes without control characters", member, maxBytes))
		return "", err
	}
	return *value, nil
}

func requiredSecret(member string, value *Secret) (string, error) {
	if value == nil {
		return "", missingMember(member)
	}
	plaintext, err := value.GetPlaintext()
	if err != nil {
		return "", missingMember(member)
	}
	return plaintext, nil
}

// requiredPrivateKey parses the private_key_pem member and returns it with the key's algorithm and
// fingerprint.
func requiredPrivateKey(value *Secret) (pemText, algorithm, fingerprint string, err error) {
	if pemText, err = requiredSecret("private_key_pem", value); err != nil {
		return "", "", "", err
	}
	signer, algorithm, err := ParseServiceAccountPrivateKey(pemText)
	if err != nil {
		reason := CredentialRejectionPrivateKeyMalformed
		switch {
		case errors.Is(err, ErrPrivateKeyTooLarge):
			reason = CredentialRejectionPrivateKeyTooLarge
		case errors.Is(err, ErrPrivateKeyUnsupported):
			reason = CredentialRejectionPrivateKeyUnsupported
		}
		_, rejection := rejectCredential(reason)
		return "", "", "", rejection
	}
	if fingerprint, err = KeyFingerprint(signer.Public()); err != nil {
		_, rejection := rejectCredential(CredentialRejectionPrivateKeyUnsupported)
		return "", "", "", rejection
	}
	return pemText, algorithm, fingerprint, nil
}

// IsAcceptableTokenEndpoint reports whether the broker may send a service account's credential to
// the URL: an absolute URL with a host, without user information and fragment. Its scheme is
// HTTPS, or HTTP for a loopback host, or HTTP for any host when allowInsecure is set.
func IsAcceptableTokenEndpoint(rawURL string, allowInsecure bool) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || strings.Contains(rawURL, "#") {
		return false
	}
	return isAllowedHTTPSScheme(rawURL, allowInsecure)
}

// validated builds the encrypted-to-be document and the result. None of these formats states an
// expiry.
func validated(document storedCredentialDocument, summary CredentialSummary) (*ValidatedCredential, error) {
	summary.Format = document.Format
	encoded, err := json.Marshal(document) // #nosec G117 -- the document is held as a Secret and encrypted before storage; it is never returned.
	if err != nil {
		return nil, ErrCredentialDocumentInvalid
	}
	return &ValidatedCredential{Document: NewPlaintextSecret(string(encoded)), Summary: summary}, nil
}

func validatePrivateKeyCredential(input ServiceAccountCredentialInput, options CredentialValidationOptions) (*ValidatedCredential, error) {
	document := storedCredentialDocument{Format: CredentialFormatPrivateKey}
	for _, member := range []struct {
		name     string
		value    *string
		maxBytes int
		target   *string
	}{
		{"issuer", input.Issuer, credentialClaimMaxBytes, &document.Issuer},
		{"subject", input.Subject, credentialClaimMaxBytes, &document.Subject},
		{"audience", input.Audience, credentialClaimMaxBytes, &document.Audience},
		{"token_endpoint", input.TokenEndpoint, credentialTokenEndpointMaxBytes, &document.TokenEndpoint},
		{"key_id", input.KeyID, credentialClaimMaxBytes, &document.KeyID},
	} {
		value, err := requiredText(member.name, member.value, member.maxBytes)
		if err != nil {
			return nil, err
		}
		*member.target = value
	}
	if !IsAcceptableTokenEndpoint(document.TokenEndpoint, options.AllowInsecureTokenEndpoints) {
		return rejectCredential(CredentialRejectionInvalidTokenEndpoint)
	}
	if input.Algorithm == nil || *input.Algorithm == "" {
		return nil, missingMember("algorithm")
	}
	if document.Algorithm = *input.Algorithm; document.Algorithm != AlgorithmRS256 && document.Algorithm != AlgorithmES256 {
		return rejectCredential(CredentialRejectionUnsupportedAlgorithm)
	}
	pemText, algorithm, fingerprint, err := requiredPrivateKey(input.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	if algorithm != document.Algorithm {
		return rejectCredential(CredentialRejectionAlgorithmMismatch)
	}
	document.PrivateKeyPEM = pemText
	return validated(document, CredentialSummary{
		Issuer: document.Issuer, Subject: document.Subject, Audience: document.Audience, TokenEndpoint: document.TokenEndpoint,
		Algorithm: algorithm, KeyID: document.KeyID, Fingerprint: fingerprint,
	})
}

func validateGoogleCredential(input ServiceAccountCredentialInput, options CredentialValidationOptions) (*ValidatedCredential, error) {
	text, err := requiredSecret("service_account_json", input.ServiceAccountJSON)
	if err != nil {
		return nil, err
	}
	if len(text) > maxGoogleServiceAccountKeySize {
		return rejectCredential(CredentialRejectionGoogleJSONTooLarge)
	}
	key, err := ParseGoogleServiceAccountKey(text)
	if err != nil {
		return rejectCredential(CredentialRejectionGoogleJSONInvalid)
	}
	if key.PrivateKeyID == "" {
		return rejectCredential(CredentialRejectionGoogleJSONMissingKeyID)
	}
	signer, algorithm, err := ParseServiceAccountPrivateKey(string(key.PrivateKey))
	if err != nil || algorithm != AlgorithmRS256 {
		return rejectCredential(CredentialRejectionGoogleJSONKeyUnsupported)
	}
	if !IsAcceptableTokenEndpoint(key.TokenURI, options.AllowInsecureTokenEndpoints) {
		return rejectCredential(CredentialRejectionGoogleJSONInvalidTokenURI)
	}
	fingerprint, err := KeyFingerprint(signer.Public())
	if err != nil {
		return rejectCredential(CredentialRejectionGoogleJSONKeyUnsupported)
	}
	return validated(storedCredentialDocument{Format: CredentialFormatGoogleServiceAccountJSON, ServiceAccountJSON: text}, CredentialSummary{
		ClientEmail: key.ClientEmail, KeyID: key.PrivateKeyID, TokenEndpoint: key.TokenURI, Fingerprint: fingerprint,
	})
}

func validateClientSecretCredential(input ServiceAccountCredentialInput) (*ValidatedCredential, error) {
	clientID, err := requiredText("client_id", input.ClientID, credentialClientIDMaxBytes)
	if err != nil {
		return nil, err
	}
	secret, err := requiredSecret("client_secret", input.ClientSecret)
	if err != nil {
		return nil, err
	}
	if _, err := requiredText("client_secret", &secret, credentialClientSecretMaxBytes); err != nil {
		return nil, err
	}
	method := TokenEndpointAuthMethodClientSecretBasic
	if input.TokenEndpointAuthMethod != nil {
		method = TokenEndpointAuthMethod(*input.TokenEndpointAuthMethod)
	}
	if method != TokenEndpointAuthMethodClientSecretBasic && method != TokenEndpointAuthMethodClientSecretPost {
		return rejectCredential(CredentialRejectionUnsupportedAuthMethod)
	}
	return validated(storedCredentialDocument{Format: CredentialFormatClientSecret, ClientID: clientID, ClientSecret: secret, TokenEndpointAuthMethod: method},
		CredentialSummary{ClientID: clientID, TokenEndpointAuthMethod: method})
}

func validatePrivateKeyJWTCredential(input ServiceAccountCredentialInput) (*ValidatedCredential, error) {
	clientID, err := requiredText("client_id", input.ClientID, credentialClientIDMaxBytes)
	if err != nil {
		return nil, err
	}
	keyID, err := requiredText("key_id", input.KeyID, credentialClaimMaxBytes)
	if err != nil {
		return nil, err
	}
	pemText, _, fingerprint, err := requiredPrivateKey(input.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	return validated(storedCredentialDocument{Format: CredentialFormatPrivateKeyJWT, ClientID: clientID, KeyID: keyID, PrivateKeyPEM: pemText},
		CredentialSummary{ClientID: clientID, KeyID: keyID, Fingerprint: fingerprint})
}

// storedCredentialDocument is the encrypted plaintext of the formats with which the broker requests
// tokens, discriminated by format. It is only encoded and decoded, never passed on.
type storedCredentialDocument struct {
	Format                  CredentialFormat        `json:"format"`
	Issuer                  string                  `json:"issuer,omitempty"`
	Subject                 string                  `json:"subject,omitempty"`
	Audience                string                  `json:"audience,omitempty"`
	TokenEndpoint           string                  `json:"token_endpoint,omitempty"`
	Algorithm               string                  `json:"algorithm,omitempty"`
	KeyID                   string                  `json:"key_id,omitempty"`
	ClientID                string                  `json:"client_id,omitempty"`
	TokenEndpointAuthMethod TokenEndpointAuthMethod `json:"token_endpoint_auth_method,omitempty"`
	ClientSecret            string                  `json:"client_secret,omitempty"`
	PrivateKeyPEM           string                  `json:"private_key_pem,omitempty"`
	ServiceAccountJSON      string                  `json:"service_account_json,omitempty"`
}

// LogValue implements slog.LogValuer with a redacted form.
func (d storedCredentialDocument) LogValue() slog.Value {
	return slog.StringValue(redactedCredential)
}

// String implements fmt.Stringer with a redacted form.
func (d storedCredentialDocument) String() string {
	return redactedCredential
}

// GoString implements fmt.GoStringer with a redacted form.
func (d storedCredentialDocument) GoString() string {
	return redactedCredential
}

// StoredPrivateKey is a decrypted private_key credential.
type StoredPrivateKey struct {
	Issuer        string
	Subject       string
	Audience      string
	TokenEndpoint string
	KeyID         string
	PrivateKeyPEM Secret
}

// StoredGoogleKeyFile is a decrypted google_service_account_json credential: the text as submitted.
type StoredGoogleKeyFile struct {
	JSON Secret
}

// StoredClientSecret is a decrypted client_secret credential.
type StoredClientSecret struct {
	ClientID                string
	ClientSecret            Secret
	TokenEndpointAuthMethod TokenEndpointAuthMethod
}

// StoredPrivateKeyJWT is a decrypted private_key_jwt credential.
type StoredPrivateKeyJWT struct {
	ClientID      string
	KeyID         string
	PrivateKeyPEM Secret
}

// ServiceAccountCredentialDocument is a decrypted credential document. Exactly the member of its
// format is set.
type ServiceAccountCredentialDocument struct {
	Format        CredentialFormat
	SignedJWT     *StoredSignedJWT
	PrivateKey    *StoredPrivateKey
	GoogleKeyFile *StoredGoogleKeyFile
	ClientSecret  *StoredClientSecret
	PrivateKeyJWT *StoredPrivateKeyJWT
}

// LogValue implements slog.LogValuer with a redacted form.
func (d ServiceAccountCredentialDocument) LogValue() slog.Value {
	return slog.StringValue(redactedCredential)
}

// String implements fmt.Stringer with a redacted form.
func (d ServiceAccountCredentialDocument) String() string {
	return redactedCredential
}

// GoString implements fmt.GoStringer with a redacted form.
func (d ServiceAccountCredentialDocument) GoString() string {
	return redactedCredential
}

// DecodeServiceAccountCredential decodes a decrypted credential document of any format and requires
// the members of that format. Its errors never quote the document.
func DecodeServiceAccountCredential(document []byte) (*ServiceAccountCredentialDocument, error) {
	var stored storedCredentialDocument
	if err := json.Unmarshal(document, &stored); err != nil {
		return nil, ErrCredentialDocumentInvalid
	}
	decoded := &ServiceAccountCredentialDocument{Format: stored.Format}
	var required []string
	switch stored.Format {
	case CredentialFormatSignedJWT:
		signed, err := DecodeSignedJWTCredential(document)
		if err != nil {
			return nil, err
		}
		decoded.SignedJWT = signed
	case CredentialFormatPrivateKey:
		required = []string{stored.Issuer, stored.Subject, stored.Audience, stored.TokenEndpoint, stored.Algorithm, stored.KeyID, stored.PrivateKeyPEM}
		decoded.PrivateKey = &StoredPrivateKey{Issuer: stored.Issuer, Subject: stored.Subject, Audience: stored.Audience,
			TokenEndpoint: stored.TokenEndpoint, KeyID: stored.KeyID, PrivateKeyPEM: NewPlaintextSecret(stored.PrivateKeyPEM)}
	case CredentialFormatGoogleServiceAccountJSON:
		required = []string{stored.ServiceAccountJSON}
		decoded.GoogleKeyFile = &StoredGoogleKeyFile{JSON: NewPlaintextSecret(stored.ServiceAccountJSON)}
	case CredentialFormatClientSecret:
		required = []string{stored.ClientID, stored.ClientSecret, string(stored.TokenEndpointAuthMethod)}
		decoded.ClientSecret = &StoredClientSecret{ClientID: stored.ClientID, ClientSecret: NewPlaintextSecret(stored.ClientSecret),
			TokenEndpointAuthMethod: stored.TokenEndpointAuthMethod}
	case CredentialFormatPrivateKeyJWT:
		required = []string{stored.ClientID, stored.KeyID, stored.PrivateKeyPEM}
		decoded.PrivateKeyJWT = &StoredPrivateKeyJWT{ClientID: stored.ClientID, KeyID: stored.KeyID, PrivateKeyPEM: NewPlaintextSecret(stored.PrivateKeyPEM)}
	default:
		return nil, ErrCredentialDocumentInvalid
	}
	if slices.Contains(required, "") {
		return nil, ErrCredentialDocumentInvalid
	}
	return decoded, nil
}
