package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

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
		{"use", c.Use != ""},
		{"jwt", jwtErr == nil},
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
