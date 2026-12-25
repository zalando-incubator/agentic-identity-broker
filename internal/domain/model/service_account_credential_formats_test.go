package model

import (
	"crypto/elliptic"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTokenEndpoint = "https://idp.example.com/oauth2/token" // #nosec G101 -- endpoint URL, not a credential.
	testClientSecret  = "SENTINEL-client-secret"               // #nosec G101 -- synthetic secret.
)

func secretOf(value string) *Secret { return new(NewPlaintextSecret(value)) }

func privateKeyInput(pemText, algorithm string) ServiceAccountCredentialInput {
	return ServiceAccountCredentialInput{Format: CredentialFormatPrivateKey, Issuer: new("svc-broker"), Subject: new("svc-subject"), Audience: new("https://idp.example.com"),
		TokenEndpoint: new(testTokenEndpoint), Algorithm: &algorithm, KeyID: new("2026-11"), PrivateKeyPEM: secretOf(pemText)}
}

func googleKeyFile(t testing.TB, pemText string, members map[string]any) string {
	t.Helper()
	file := map[string]any{"type": "service_account", "project_id": "acme-prod", "private_key_id": "4f2a9c1d7b3e", "private_key": pemText,
		"client_email": "reporting@acme-prod.iam.gserviceaccount.com", "client_id": "1048576", "token_uri": "https://oauth2.googleapis.com/token"}
	for name, value := range members {
		file[name] = value
	}
	encoded, err := json.Marshal(file)
	require.NoError(t, err)
	return string(encoded)
}

func googleInput(file string) ServiceAccountCredentialInput {
	return ServiceAccountCredentialInput{Format: CredentialFormatGoogleServiceAccountJSON, ServiceAccountJSON: secretOf(file)}
}

func clientSecretInput() ServiceAccountCredentialInput {
	return ServiceAccountCredentialInput{Format: CredentialFormatClientSecret, ClientID: new("broker-billing"), ClientSecret: secretOf(testClientSecret)}
}

func privateKeyJWTInput(pemText string) ServiceAccountCredentialInput {
	return ServiceAccountCredentialInput{Format: CredentialFormatPrivateKeyJWT, ClientID: new("broker-billing"), KeyID: new("2026-11"), PrivateKeyPEM: secretOf(pemText)}
}

func fingerprintOf(t testing.TB, pemText string) string {
	t.Helper()
	signer, _, err := ParseServiceAccountPrivateKey(pemText)
	require.NoError(t, err)
	fingerprint, err := KeyFingerprint(signer.Public())
	require.NoError(t, err)
	return fingerprint
}

func TestServiceAccountKind_AcceptsFormat(t *testing.T) {
	for kind, formats := range map[ServiceAccountKind]map[CredentialFormat]bool{
		ServiceAccountKindJWTBearer: {CredentialFormatSignedJWT: true, CredentialFormatPrivateKey: true, CredentialFormatGoogleServiceAccountJSON: true,
			CredentialFormatClientSecret: false, CredentialFormatPrivateKeyJWT: false, "": false, "opaque": false},
		ServiceAccountKindClientCredentials: {CredentialFormatSignedJWT: false, CredentialFormatPrivateKey: false, CredentialFormatGoogleServiceAccountJSON: false,
			CredentialFormatClientSecret: true, CredentialFormatPrivateKeyJWT: true, "": false, "opaque": false},
		"password": {CredentialFormatClientSecret: false, CredentialFormatSignedJWT: false},
	} {
		for format, want := range formats {
			assert.Equal(t, want, kind.AcceptsFormat(format), "%s/%s", kind, format)
		}
	}
}

func TestValidateServiceAccountCredential_NewFormatsAccepted(t *testing.T) {
	rsaPEM, ecPEM := pkcs8TestPEM(t, newTestRSAKey(t, 2048)), sec1TestPEM(t, newTestECKey(t, elliptic.P256()))
	file := googleKeyFile(t, rsaPEM, nil)
	post := clientSecretInput()
	post.TokenEndpointAuthMethod = new("client_secret_post")
	for _, tc := range []struct {
		name     string
		kind     ServiceAccountKind
		input    ServiceAccountCredentialInput
		summary  CredentialSummary
		wire     string
		document ServiceAccountCredentialDocument
	}{
		{"private_key ES256", ServiceAccountKindJWTBearer, privateKeyInput(ecPEM, "ES256"),
			CredentialSummary{Format: CredentialFormatPrivateKey, Issuer: "svc-broker", Subject: "svc-subject", Audience: "https://idp.example.com",
				TokenEndpoint: testTokenEndpoint, Algorithm: "ES256", KeyID: "2026-11", Fingerprint: fingerprintOf(t, ecPEM)},
			`{"format":"private_key","issuer":"svc-broker","subject":"svc-subject","audience":"https://idp.example.com","token_endpoint":"` + testTokenEndpoint + `","algorithm":"ES256","key_id":"2026-11","fingerprint":"` + fingerprintOf(t, ecPEM) + `"}`,
			ServiceAccountCredentialDocument{Format: CredentialFormatPrivateKey, PrivateKey: &StoredPrivateKey{Issuer: "svc-broker", Subject: "svc-subject",
				Audience: "https://idp.example.com", TokenEndpoint: testTokenEndpoint, KeyID: "2026-11", PrivateKeyPEM: NewPlaintextSecret(ecPEM)}}},
		{"google_service_account_json", ServiceAccountKindJWTBearer, googleInput(file),
			CredentialSummary{Format: CredentialFormatGoogleServiceAccountJSON, ClientEmail: "reporting@acme-prod.iam.gserviceaccount.com", KeyID: "4f2a9c1d7b3e",
				TokenEndpoint: "https://oauth2.googleapis.com/token", Fingerprint: fingerprintOf(t, rsaPEM)},
			`{"format":"google_service_account_json","client_email":"reporting@acme-prod.iam.gserviceaccount.com","key_id":"4f2a9c1d7b3e","token_endpoint":"https://oauth2.googleapis.com/token","fingerprint":"` + fingerprintOf(t, rsaPEM) + `"}`,
			ServiceAccountCredentialDocument{Format: CredentialFormatGoogleServiceAccountJSON, GoogleKeyFile: &StoredGoogleKeyFile{JSON: NewPlaintextSecret(file)}}},
		{"client_secret with the default method", ServiceAccountKindClientCredentials, clientSecretInput(),
			CredentialSummary{Format: CredentialFormatClientSecret, ClientID: "broker-billing", TokenEndpointAuthMethod: "client_secret_basic"},
			`{"format":"client_secret","client_id":"broker-billing","token_endpoint_auth_method":"client_secret_basic"}`,
			ServiceAccountCredentialDocument{Format: CredentialFormatClientSecret, ClientSecret: &StoredClientSecret{ClientID: "broker-billing",
				ClientSecret: NewPlaintextSecret(testClientSecret), TokenEndpointAuthMethod: "client_secret_basic"}}},
		{"client_secret_post", ServiceAccountKindClientCredentials, post,
			CredentialSummary{Format: CredentialFormatClientSecret, ClientID: "broker-billing", TokenEndpointAuthMethod: "client_secret_post"},
			`{"format":"client_secret","client_id":"broker-billing","token_endpoint_auth_method":"client_secret_post"}`,
			ServiceAccountCredentialDocument{Format: CredentialFormatClientSecret, ClientSecret: &StoredClientSecret{ClientID: "broker-billing",
				ClientSecret: NewPlaintextSecret(testClientSecret), TokenEndpointAuthMethod: "client_secret_post"}}},
		{"private_key_jwt", ServiceAccountKindClientCredentials, privateKeyJWTInput(rsaPEM),
			CredentialSummary{Format: CredentialFormatPrivateKeyJWT, ClientID: "broker-billing", KeyID: "2026-11", Fingerprint: fingerprintOf(t, rsaPEM)},
			`{"format":"private_key_jwt","client_id":"broker-billing","key_id":"2026-11","fingerprint":"` + fingerprintOf(t, rsaPEM) + `"}`,
			ServiceAccountCredentialDocument{Format: CredentialFormatPrivateKeyJWT, PrivateKeyJWT: &StoredPrivateKeyJWT{ClientID: "broker-billing", KeyID: "2026-11",
				PrivateKeyPEM: NewPlaintextSecret(rsaPEM)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			validated, err := ValidateServiceAccountCredential(tc.kind, tc.input, CredentialValidationOptions{Now: credentialTestNow})
			require.NoError(t, err)
			assert.Equal(t, tc.summary, validated.Summary)
			assert.Nil(t, validated.ExpiresAt, "the format states no expiry")
			encoded, err := json.Marshal(validated.Summary)
			require.NoError(t, err)
			assert.JSONEq(t, tc.wire, string(encoded))
			var restored CredentialSummary
			require.NoError(t, json.Unmarshal(encoded, &restored))
			assert.True(t, validated.Summary.Equal(restored), "a stored summary equals a repeated write")

			document, err := validated.Document.GetPlaintext()
			require.NoError(t, err)
			decoded, err := DecodeServiceAccountCredential([]byte(document))
			require.NoError(t, err)
			assert.Equal(t, tc.document, *decoded)
		})
	}
}

func TestValidateServiceAccountCredential_NewFormatRules(t *testing.T) {
	rsaPEM, ecPEM := pkcs8TestPEM(t, newTestRSAKey(t, 2048)), pkcs8TestPEM(t, newTestECKey(t, elliptic.P256()))
	weakPEM := pkcs8TestPEM(t, newTestRSAKey(t, 1024))
	const (
		jwtBearer         = ServiceAccountKindJWTBearer
		clientCredentials = ServiceAccountKindClientCredentials
		urlMessage        = "credential.token_endpoint must be an HTTPS URL without user information or fragment"
		googleMessage     = "credential.service_account_json must be a Google service-account key with type service_account and non-empty client_email, private_key, token_uri and client_id"
		googleURLMessage  = "credential.service_account_json token_uri must be an HTTPS URL without user information or fragment"
	)
	pk := func(mutate func(*ServiceAccountCredentialInput)) ServiceAccountCredentialInput {
		input := privateKeyInput(rsaPEM, "RS256")
		mutate(&input)
		return input
	}
	cs := func(mutate func(*ServiceAccountCredentialInput)) ServiceAccountCredentialInput {
		input := clientSecretInput()
		mutate(&input)
		return input
	}
	pkj := func(mutate func(*ServiceAccountCredentialInput)) ServiceAccountCredentialInput {
		input := privateKeyJWTInput(rsaPEM)
		mutate(&input)
		return input
	}
	google := func(members map[string]any) ServiceAccountCredentialInput {
		return googleInput(googleKeyFile(t, rsaPEM, members))
	}
	type in = ServiceAccountCredentialInput
	for _, tc := range []struct {
		name    string
		kind    ServiceAccountKind
		input   ServiceAccountCredentialInput
		reason  CredentialRejectionReason
		message string
	}{
		{"no format", clientCredentials, cs(func(i *in) { i.Format = "" }), CredentialRejectionUnsupportedFormat, "credential.format must be client_secret or private_key_jwt for kind client_credentials"},
		{"format of the other kind", clientCredentials, pk(func(*in) {}), CredentialRejectionUnsupportedFormat, "credential.format must be client_secret or private_key_jwt for kind client_credentials"},
		{"client secret on jwt_bearer", jwtBearer, clientSecretInput(), CredentialRejectionUnsupportedFormat, "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer"},

		{"jwt beside a private key", jwtBearer, pk(func(i *in) { i.JWT = NewPlaintextSecret("SENTINEL.x.y") }), CredentialRejectionForeignMember, "credential.jwt is not allowed for format private_key"},
		{"use beside a private key", jwtBearer, pk(func(i *in) { i.Use = CredentialUseAccessToken }), CredentialRejectionForeignMember, "credential.use is not allowed for format private_key"},
		{"client ID beside a private key", jwtBearer, pk(func(i *in) { i.ClientID = new("") }), CredentialRejectionForeignMember, "credential.client_id is not allowed for format private_key"},
		{"key ID beside a stored JWT", jwtBearer, in{Format: CredentialFormatSignedJWT, KeyID: new("k")}, CredentialRejectionForeignMember, "credential.key_id is not allowed for format signed_jwt"},
		{"token endpoint beside a Google file", jwtBearer, in{Format: CredentialFormatGoogleServiceAccountJSON, TokenEndpoint: new(testTokenEndpoint)}, CredentialRejectionForeignMember, "credential.token_endpoint is not allowed for format google_service_account_json"},
		{"key beside a secret", clientCredentials, cs(func(i *in) { i.PrivateKeyPEM = secretOf(rsaPEM) }), CredentialRejectionForeignMember, "credential.private_key_pem is not allowed for format client_secret"},
		{"secret beside a key", clientCredentials, pkj(func(i *in) { i.ClientSecret = secretOf(testClientSecret) }), CredentialRejectionForeignMember, "credential.client_secret is not allowed for format private_key_jwt"},
		{"method beside a key", clientCredentials, pkj(func(i *in) { i.TokenEndpointAuthMethod = new("client_secret_basic") }), CredentialRejectionForeignMember, "credential.token_endpoint_auth_method is not allowed for format private_key_jwt"},

		{"no issuer", jwtBearer, pk(func(i *in) { i.Issuer = nil }), CredentialRejectionMissingMember, "credential.issuer is required"},
		{"empty subject", jwtBearer, pk(func(i *in) { i.Subject = new("") }), CredentialRejectionMissingMember, "credential.subject is required"},
		{"no audience", jwtBearer, pk(func(i *in) { i.Audience = nil }), CredentialRejectionMissingMember, "credential.audience is required"},
		{"no token endpoint", jwtBearer, pk(func(i *in) { i.TokenEndpoint = nil }), CredentialRejectionMissingMember, "credential.token_endpoint is required"},
		{"no algorithm", jwtBearer, pk(func(i *in) { i.Algorithm = nil }), CredentialRejectionMissingMember, "credential.algorithm is required"},
		{"no key ID", jwtBearer, pk(func(i *in) { i.KeyID = nil }), CredentialRejectionMissingMember, "credential.key_id is required"},
		{"no key", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = nil }), CredentialRejectionMissingMember, "credential.private_key_pem is required"},
		{"empty key", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = secretOf("") }), CredentialRejectionMissingMember, "credential.private_key_pem is required"},
		{"long issuer", jwtBearer, pk(func(i *in) { i.Issuer = new(strings.Repeat("i", 1025)) }), CredentialRejectionInvalidMember, "credential.issuer must be at most 1024 bytes without control characters"},
		{"control character in the key ID", jwtBearer, pk(func(i *in) { i.KeyID = new("a\nb") }), CredentialRejectionInvalidMember, "credential.key_id must be at most 1024 bytes without control characters"},
		{"long token endpoint", jwtBearer, pk(func(i *in) { i.TokenEndpoint = new("https://idp.example.com/" + strings.Repeat("p", 2048)) }), CredentialRejectionInvalidMember, "credential.token_endpoint must be at most 2048 bytes without control characters"},
		{"HTTP token endpoint", jwtBearer, pk(func(i *in) { i.TokenEndpoint = new("http://idp.example.com/token") }), CredentialRejectionInvalidTokenEndpoint, urlMessage},
		{"unknown algorithm", jwtBearer, pk(func(i *in) { i.Algorithm = new("RS512") }), CredentialRejectionUnsupportedAlgorithm, "credential.algorithm must be RS256 or ES256"},
		{"algorithm none", jwtBearer, pk(func(i *in) { i.Algorithm = new("none") }), CredentialRejectionUnsupportedAlgorithm, "credential.algorithm must be RS256 or ES256"},
		{"ES256 with an RSA key", jwtBearer, pk(func(i *in) { i.Algorithm = new("ES256") }), CredentialRejectionAlgorithmMismatch, "credential.algorithm must match the key: RS256 for an RSA key, ES256 for an EC P-256 key"},
		{"RS256 with an EC key", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = secretOf(ecPEM) }), CredentialRejectionAlgorithmMismatch, "credential.algorithm must match the key: RS256 for an RSA key, ES256 for an EC P-256 key"},
		{"key too large", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = secretOf(strings.Repeat("k", ServiceAccountPrivateKeyMaxBytes+1)) }), CredentialRejectionPrivateKeyTooLarge, "credential.private_key_pem must be at most 16384 bytes"},
		{"no PEM", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = secretOf("SENTINEL no key") }), CredentialRejectionPrivateKeyMalformed, "credential.private_key_pem must be one unencrypted PEM private key"},
		{"weak key", jwtBearer, pk(func(i *in) { i.PrivateKeyPEM = secretOf(weakPEM) }), CredentialRejectionPrivateKeyUnsupported, "credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key"},

		{"no Google file", jwtBearer, in{Format: CredentialFormatGoogleServiceAccountJSON}, CredentialRejectionMissingMember, "credential.service_account_json is required"},
		{"Google file too large", jwtBearer, google(map[string]any{"padding": strings.Repeat("p", 32768)}), CredentialRejectionGoogleJSONTooLarge, "credential.service_account_json must be at most 32768 bytes"},
		{"no JSON", jwtBearer, googleInput("SENTINEL no JSON"), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"another Google type", jwtBearer, google(map[string]any{"type": "authorized_user"}), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"empty client_email", jwtBearer, google(map[string]any{"client_email": ""}), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"empty private_key", jwtBearer, google(map[string]any{"private_key": ""}), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"empty token_uri", jwtBearer, google(map[string]any{"token_uri": ""}), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"empty client_id", jwtBearer, google(map[string]any{"client_id": ""}), CredentialRejectionGoogleJSONInvalid, googleMessage},
		{"empty private_key_id", jwtBearer, google(map[string]any{"private_key_id": ""}), CredentialRejectionGoogleJSONMissingKeyID, "credential.service_account_json must state a non-empty private_key_id"},
		{"weak Google key", jwtBearer, google(map[string]any{"private_key": weakPEM}), CredentialRejectionGoogleJSONKeyUnsupported, "credential.service_account_json private_key must be an RSA key of at least 2048 bits"},
		{"EC Google key", jwtBearer, google(map[string]any{"private_key": ecPEM}), CredentialRejectionGoogleJSONKeyUnsupported, "credential.service_account_json private_key must be an RSA key of at least 2048 bits"},
		{"malformed Google key", jwtBearer, google(map[string]any{"private_key": "SENTINEL"}), CredentialRejectionGoogleJSONKeyUnsupported, "credential.service_account_json private_key must be an RSA key of at least 2048 bits"},
		{"HTTP token_uri", jwtBearer, google(map[string]any{"token_uri": "http://oauth2.example.com/token"}), CredentialRejectionGoogleJSONInvalidTokenURI, googleURLMessage},

		{"no client ID", clientCredentials, cs(func(i *in) { i.ClientID = nil }), CredentialRejectionMissingMember, "credential.client_id is required"},
		{"long client ID", clientCredentials, cs(func(i *in) { i.ClientID = new(strings.Repeat("c", 513)) }), CredentialRejectionInvalidMember, "credential.client_id must be at most 512 bytes without control characters"},
		{"no secret", clientCredentials, cs(func(i *in) { i.ClientSecret = nil }), CredentialRejectionMissingMember, "credential.client_secret is required"},
		{"empty secret", clientCredentials, cs(func(i *in) { i.ClientSecret = secretOf("") }), CredentialRejectionMissingMember, "credential.client_secret is required"},
		{"long secret", clientCredentials, cs(func(i *in) { i.ClientSecret = secretOf(strings.Repeat("s", 4097)) }), CredentialRejectionInvalidMember, "credential.client_secret must be at most 4096 bytes without control characters"},
		{"control character in the secret", clientCredentials, cs(func(i *in) { i.ClientSecret = secretOf("SENTINEL\x00") }), CredentialRejectionInvalidMember, "credential.client_secret must be at most 4096 bytes without control characters"},
		{"unknown method", clientCredentials, cs(func(i *in) { i.TokenEndpointAuthMethod = new("none") }), CredentialRejectionUnsupportedAuthMethod, "credential.token_endpoint_auth_method must be client_secret_basic or client_secret_post"},
		{"empty method", clientCredentials, cs(func(i *in) { i.TokenEndpointAuthMethod = new("") }), CredentialRejectionUnsupportedAuthMethod, "credential.token_endpoint_auth_method must be client_secret_basic or client_secret_post"},
		{"assertion client without ID", clientCredentials, pkj(func(i *in) { i.ClientID = nil }), CredentialRejectionMissingMember, "credential.client_id is required"},
		{"assertion client without key ID", clientCredentials, pkj(func(i *in) { i.KeyID = nil }), CredentialRejectionMissingMember, "credential.key_id is required"},
		{"assertion client without key", clientCredentials, pkj(func(i *in) { i.PrivateKeyPEM = nil }), CredentialRejectionMissingMember, "credential.private_key_pem is required"},
		{"assertion client with a weak key", clientCredentials, pkj(func(i *in) { i.PrivateKeyPEM = secretOf(weakPEM) }), CredentialRejectionPrivateKeyUnsupported, "credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			validated, err := ValidateServiceAccountCredential(tc.kind, tc.input, CredentialValidationOptions{Now: credentialTestNow})
			assert.Nil(t, validated)
			var rejection *CredentialValidationError
			require.ErrorAs(t, err, &rejection)
			assert.Equal(t, tc.reason, rejection.Reason)
			assert.Equal(t, tc.message, err.Error())
			assert.NotContains(t, fmt.Sprintf("%v %+v", err, rejection), "SENTINEL")
		})
	}
}

func TestIsAcceptableTokenEndpoint(t *testing.T) {
	for url, want := range map[string]struct{ strict, insecure bool }{
		"https://idp.example.com/token":           {true, true},
		"https://idp.example.com:8443/t?tenant=a": {true, true},
		"http://127.0.0.1:9000/token":             {true, true},
		"http://localhost/token":                  {true, true},
		"http://[::1]:9000/token":                 {true, true},
		"http://idp.example.com/token":            {false, true},
		"https://user:pass@idp.example.com/token": {false, false},
		"https://@idp.example.com/token":          {false, false},
		"https://idp.example.com/token#part":      {false, false},
		"https://idp.example.com/token#":          {false, false},
		"https:///token":                          {false, false},
		"https://:443/token":                      {false, false},
		"https:idp.example.com":                   {false, false},
		"ftp://idp.example.com/token":             {false, false},
		"/token":                                  {false, false},
		"":                                        {false, false},
		"https://idp example.com":                 {false, false},
	} {
		assert.Equal(t, want.strict, IsAcceptableTokenEndpoint(url, false), "strict %q", url)
		assert.Equal(t, want.insecure, IsAcceptableTokenEndpoint(url, true), "insecure %q", url)
	}
	input := privateKeyInput(pkcs8TestPEM(t, newTestRSAKey(t, 2048)), "RS256")
	input.TokenEndpoint = new("http://idp.example.com/token")
	_, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, input, CredentialValidationOptions{AllowInsecureTokenEndpoints: true})
	require.NoError(t, err)
}

func TestDecodeServiceAccountCredential_RefusesIncompleteDocuments(t *testing.T) {
	for _, document := range []string{
		``, `SENTINEL`, `[]`, `{}`, `{"format":"opaque"}`, `{"format":"signed_jwt","jwt":""}`,
		`{"format":"private_key","issuer":"i","subject":"s","audience":"a","token_endpoint":"t","algorithm":"RS256","key_id":"k"}`,
		`{"format":"private_key","subject":"s","audience":"a","token_endpoint":"t","algorithm":"RS256","key_id":"k","private_key_pem":"SENTINEL"}`,
		`{"format":"google_service_account_json"}`,
		`{"format":"client_secret","client_id":"c","client_secret":"SENTINEL"}`,
		`{"format":"private_key_jwt","client_id":"c","private_key_pem":"SENTINEL"}`,
	} {
		decoded, err := DecodeServiceAccountCredential([]byte(document))
		require.ErrorIs(t, err, ErrCredentialDocumentInvalid, document)
		assert.Nil(t, decoded)
		assert.NotContains(t, err.Error(), "SENTINEL")
	}
}

func TestServiceAccountCredentialTypes_Redacted(t *testing.T) {
	input := clientSecretInput()
	input.PrivateKeyPEM, input.ServiceAccountJSON = secretOf("SENTINEL key"), secretOf("SENTINEL file")
	stored := storedCredentialDocument{Format: CredentialFormatClientSecret, ClientSecret: testClientSecret, PrivateKeyPEM: "SENTINEL key", ServiceAccountJSON: "SENTINEL file"}
	document := ServiceAccountCredentialDocument{Format: CredentialFormatClientSecret, ClientSecret: &StoredClientSecret{ClientID: "c", ClientSecret: NewPlaintextSecret(testClientSecret)}}
	for _, value := range []any{input, &input, stored, &stored, document, &document, *document.ClientSecret, document.ClientSecret,
		StoredPrivateKey{PrivateKeyPEM: NewPlaintextSecret("SENTINEL key")}, StoredGoogleKeyFile{JSON: NewPlaintextSecret("SENTINEL file")},
		StoredPrivateKeyJWT{PrivateKeyPEM: NewPlaintextSecret("SENTINEL key")}} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			assert.NotContains(t, fmt.Sprintf(format, value), "SENTINEL", "%T with %s", value, format)
		}
		encoded, err := json.Marshal(logRecord(t, "credential", value))
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "SENTINEL", "%T in a log record", value)
	}
}

func TestCredentialSummary_LogValueOfNewFormats(t *testing.T) {
	for _, tc := range []struct {
		name    string
		summary CredentialSummary
		want    map[string]any
	}{
		{"private_key", CredentialSummary{Format: CredentialFormatPrivateKey, Issuer: "svc-broker", Subject: "alex@example.com", Audience: "aud",
			TokenEndpoint: "https://idp.example.com/token?tenant=SENTINEL", Algorithm: "ES256", KeyID: "2026-11", Fingerprint: "SHA256:x"},
			map[string]any{"format": "private_key", "issuer": "svc-broker", "subject": "policy(alex@example.com)", "audience": "aud",
				"token_endpoint": "https://idp.example.com/token", "algorithm": "ES256", "key_id": "2026-11", "fingerprint": "SHA256:x"}},
		{"google_service_account_json", CredentialSummary{Format: CredentialFormatGoogleServiceAccountJSON, ClientEmail: "reporting@acme.example", KeyID: "4f",
			TokenEndpoint: "https://oauth2.googleapis.com/token", Fingerprint: "SHA256:x"},
			map[string]any{"format": "google_service_account_json", "client_email": "policy(reporting@acme.example)", "key_id": "4f",
				"token_endpoint": "https://oauth2.googleapis.com/token", "fingerprint": "SHA256:x"}},
		{"client_secret", CredentialSummary{Format: CredentialFormatClientSecret, ClientID: "broker-billing", TokenEndpointAuthMethod: "client_secret_post"},
			map[string]any{"format": "client_secret", "client_id": "broker-billing", "token_endpoint_auth_method": "client_secret_post"}},
		{"private_key_jwt", CredentialSummary{Format: CredentialFormatPrivateKeyJWT, ClientID: "broker-billing", KeyID: strings.Repeat("k", 300), Fingerprint: "SHA256:x"},
			map[string]any{"format": "private_key_jwt", "client_id": "broker-billing", "key_id": strings.Repeat("k", 256), "fingerprint": "SHA256:x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, logRecord(t, "credential", tc.summary)["credential"])
		})
	}
}

func FuzzValidateGoogleCredential(f *testing.F) {
	f.Add(googleKeyFile(f, pkcs8TestPEM(f, newTestECKey(f, elliptic.P256())), nil))
	f.Add(`{"type":"service_account"}`)
	f.Add("")
	f.Fuzz(func(t *testing.T, file string) {
		validated, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, googleInput(file), CredentialValidationOptions{Now: credentialTestNow})
		if (validated == nil) == (err == nil) {
			t.Fatalf("inconsistent result: %v, %v", validated, err)
		}
		if err != nil && len(file) > 40 && strings.Contains(err.Error(), file) {
			t.Fatal("the message quotes the input")
		}
	})
}
