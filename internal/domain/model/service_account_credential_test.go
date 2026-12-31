package model

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var credentialTestNow = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

func signTestJWT(t *testing.T, kid string, payload string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	headers := jws.NewHeaders()
	require.NoError(t, headers.Set("typ", "JWT"))
	if kid != "" {
		require.NoError(t, headers.Set("kid", kid))
	}
	signed, err := jws.Sign([]byte(payload), jws.WithKey(jwa.ES256(), key, jws.WithProtectedHeaders(headers)))
	require.NoError(t, err)
	return string(signed)
}

func segment(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func t1Payload(exp int64) string {
	encoded, _ := json.Marshal(map[string]any{
		"iss": "https://idp.example.com", "sub": "triage-bot", "aud": "https://platform.example.com",
		"scope": "read", "iat": credentialTestNow.Unix() - 60, "exp": exp,
	})
	return string(encoded)
}

func signedInput(jwt string) ServiceAccountCredentialInput {
	return ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT, JWT: NewPlaintextSecret(jwt)}
}

func jwtOfLength(t *testing.T, length int) string {
	t.Helper()
	exp := itoa(credentialTestNow.Add(time.Hour).Unix())
	for _, kid := range []string{"k", "kk", "kkk", "kkkk"} {
		estimate := (length - len(signTestJWT(t, kid, `{"exp":`+exp+`,"p":""}`))) * 3 / 4
		for padding := max(0, estimate-3); padding <= estimate+3; padding++ {
			if token := signTestJWT(t, kid, `{"exp":`+exp+`,"p":"`+strings.Repeat("p", padding)+`"}`); len(token) == length {
				return token
			}
		}
	}
	t.Fatalf("cannot build a JWT of %d bytes", length)
	return ""
}

func itoa(value int64) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func TestValidateServiceAccountCredential_Rules(t *testing.T) {
	future := credentialTestNow.Add(time.Hour).Unix()
	valid := signTestJWT(t, "2026-11", t1Payload(future))
	validSegments := strings.Split(valid, ".")
	claims := segment(t1Payload(future))

	tests := []struct {
		name    string
		input   ServiceAccountCredentialInput
		reason  CredentialRejectionReason
		message string
	}{
		{"unknown format", ServiceAccountCredentialInput{Format: "opaque", JWT: NewPlaintextSecret(valid)}, CredentialRejectionUnsupportedFormat, "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer"},
		{"empty format", ServiceAccountCredentialInput{JWT: NewPlaintextSecret(valid)}, CredentialRejectionUnsupportedFormat, "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer"},
		{"format checked before use", ServiceAccountCredentialInput{Format: "opaque", Use: CredentialUseAssertion}, CredentialRejectionUnsupportedFormat, "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer"},
		{"use assertion", ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT, Use: CredentialUseAssertion, JWT: NewPlaintextSecret(valid)}, CredentialRejectionUnsupportedUse, "credential.use must be access_token"},
		{"unknown use", ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT, Use: "refresh_token", JWT: NewPlaintextSecret(valid)}, CredentialRejectionUnsupportedUse, "credential.use must be access_token"},
		{"use checked before jwt", ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT, Use: CredentialUseAssertion}, CredentialRejectionUnsupportedUse, "credential.use must be access_token"},
		{"missing jwt", ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT}, CredentialRejectionMissingJWT, "credential.jwt is required"},
		{"empty jwt", signedInput(""), CredentialRejectionMissingJWT, "credential.jwt is required"},
		{"16385 bytes refused before parsing", signedInput(strings.Repeat("x", ServiceAccountJWTMaxBytes+1)), CredentialRejectionTooLarge, "credential.jwt must be at most 16384 bytes"},
		{"16385-byte signed token", signedInput(jwtOfLength(t, ServiceAccountJWTMaxBytes+1)), CredentialRejectionTooLarge, "credential.jwt must be at most 16384 bytes"},
		{"two segments", signedInput(validSegments[0] + "." + validSegments[1]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"five segments", signedInput(valid + "." + validSegments[1] + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"JSON serialization", signedInput(`{"payload":"` + claims + `"}`), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"empty payload", signedInput(validSegments[0] + ".." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"payload not an object", signedInput(signTestJWT(t, "k", `["read"]`)), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"header not an object", signedInput(segment(`["ES256"]`) + "." + claims + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"undecodable segment", signedInput("!!!." + claims + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"alg unknown to the library", signedInput(segment(`{"alg":"XYZ"}`) + "." + claims + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"alg NONE", signedInput(segment(`{"alg":"NONE"}`) + "." + claims + "."), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"alg None", signedInput(segment(`{"alg":"None"}`) + "." + claims + "."), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"leading space", signedInput(" " + valid), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"trailing space", signedInput(valid + " "), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"trailing line feed", signedInput(valid + "\n"), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"trailing carriage return and line feed", signedInput(valid + "\r\n"), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"line feed inside a segment", signedInput(validSegments[0] + "." + claims[:10] + "\n" + claims[10:] + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"carriage return inside a segment", signedInput(validSegments[0][:5] + "\r" + validSegments[0][5:] + "." + claims + "." + validSegments[2]), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"boolean exp", signedInput(signTestJWT(t, "k", `{"exp":true}`)), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"exp beyond the date range", signedInput(signTestJWT(t, "k", `{"exp":1e300}`)), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"numeric sub", signedInput(signTestJWT(t, "k", `{"sub":5}`)), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"payload a nested compact JWS", signedInput(signTestJWT(t, "outer", signTestJWT(t, "inner", t1Payload(future)))), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"payload a nested JWS of an unsigned token", signedInput(signTestJWT(t, "outer", segment(`{"alg":"none"}`)+"."+claims+".")), CredentialRejectionMalformed, "credential.jwt must be a compact JWS with valid JWT claims"},
		{"alg none", signedInput(segment(`{"alg":"none"}`) + "." + claims + "."), CredentialRejectionUnsigned, "credential.jwt must be a signed compact JWS"},
		{"no alg", signedInput(segment(`{"typ":"JWT"}`) + "." + claims + "." + validSegments[2]), CredentialRejectionUnsigned, "credential.jwt must be a signed compact JWS"},
		{"exp before the request time", signedInput(signTestJWT(t, "k", t1Payload(credentialTestNow.Unix()-1))), CredentialRejectionExpired, "credential.jwt is expired"},
		{"exp at the request time", signedInput(signTestJWT(t, "k", t1Payload(credentialTestNow.Unix()))), CredentialRejectionExpired, "credential.jwt is expired"},
		{"negative exp", signedInput(signTestJWT(t, "k", `{"exp":-5}`)), CredentialRejectionExpired, "credential.jwt is expired"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			validated, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, tc.input, CredentialValidationOptions{Now: credentialTestNow})

			require.Error(t, err)
			assert.Nil(t, validated)
			var rejection *CredentialValidationError
			require.ErrorAs(t, err, &rejection)
			assert.Equal(t, tc.reason, rejection.Reason)
			assert.Equal(t, tc.message, err.Error())
			if submitted, plainErr := tc.input.JWT.GetPlaintext(); plainErr == nil {
				assertNoJWTMaterial(t, err.Error(), submitted)
			}
		})
	}
}

func assertNoJWTMaterial(t *testing.T, text, jwt string) {
	t.Helper()
	for _, part := range append([]string{jwt}, strings.Split(jwt, ".")...) {
		if strings.TrimSpace(part) != "" {
			assert.NotContains(t, text, strings.TrimSpace(part))
		}
	}
}

func TestValidateServiceAccountCredential_Accepts(t *testing.T) {
	future := credentialTestNow.Add(time.Hour).Unix()
	valid := signTestJWT(t, "2026-11", t1Payload(future))
	segments := strings.Split(valid, ".")
	padded := segments[0] + "." + base64.URLEncoding.EncodeToString([]byte(t1Payload(future))) + "." + segments[2]

	tests := []struct {
		name    string
		input   ServiceAccountCredentialInput
		wantExp *int64
	}{
		{"exp one second after the request time", signedInput(signTestJWT(t, "k", t1Payload(credentialTestNow.Unix()+1))), new(credentialTestNow.Unix() + 1)},
		{"no exp", signedInput(signTestJWT(t, "k", `{"iss":"https://idp.example.com"}`)), nil},
		{"explicit use access_token", ServiceAccountCredentialInput{Format: CredentialFormatSignedJWT, Use: CredentialUseAccessToken, JWT: NewPlaintextSecret(valid)}, &future},
		{"exactly 16384 bytes", signedInput(jwtOfLength(t, ServiceAccountJWTMaxBytes)), &future},
		{"padded base64", signedInput(padded), &future},
		{"exp as numeric string", signedInput(signTestJWT(t, "k", `{"exp":"`+itoa(future)+`"}`)), &future},
		{"fractional exp in whole seconds", signedInput(signTestJWT(t, "k", `{"exp":`+itoa(future)+`.7}`)), &future},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			validated, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, tc.input, CredentialValidationOptions{Now: credentialTestNow})

			require.NoError(t, err)
			submitted, _ := tc.input.JWT.GetPlaintext()
			assert.Equal(t, tc.wantExp, validated.Summary.Exp)
			if tc.wantExp == nil {
				assert.Nil(t, validated.ExpiresAt)
			} else {
				require.NotNil(t, validated.ExpiresAt)
				assert.Equal(t, time.Unix(*tc.wantExp, 0).UTC(), *validated.ExpiresAt)
			}
			assert.Equal(t, CredentialFingerprint(submitted), validated.Summary.Fingerprint)
			document, err := validated.Document.GetPlaintext()
			require.NoError(t, err)
			var decoded map[string]string
			require.NoError(t, json.Unmarshal([]byte(document), &decoded))
			assert.Equal(t, map[string]string{"format": "signed_jwt", "use": "access_token", "jwt": submitted}, decoded, "stored exactly as submitted")
		})
	}
}

func TestValidateServiceAccountCredential_Summary(t *testing.T) {
	exp := credentialTestNow.Add(36 * 24 * time.Hour).Unix()
	token := signTestJWT(t, "2026-11", t1Payload(exp))

	validated, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, signedInput(token), CredentialValidationOptions{Now: credentialTestNow})

	require.NoError(t, err)
	assert.Equal(t, CredentialSummary{
		Format: CredentialFormatSignedJWT, Use: CredentialUseAccessToken,
		Iss: new("https://idp.example.com"), Sub: new("triage-bot"), Kid: new("2026-11"),
		Exp: &exp, Fingerprint: CredentialFingerprint(token),
	}, validated.Summary)

	bare, err := ValidateServiceAccountCredential(ServiceAccountKindJWTBearer, signedInput(signTestJWT(t, "", `{"aud":"x"}`)), CredentialValidationOptions{Now: credentialTestNow})
	require.NoError(t, err)
	assert.Equal(t, CredentialSummary{Format: CredentialFormatSignedJWT, Use: CredentialUseAccessToken, Fingerprint: bare.Summary.Fingerprint}, bare.Summary)
	encoded, err := json.Marshal(bare.Summary)
	require.NoError(t, err)
	assert.JSONEq(t, `{"format":"signed_jwt","use":"access_token","fingerprint":"`+bare.Summary.Fingerprint+`"}`, string(encoded))
}

func TestCredentialFingerprint(t *testing.T) {
	first := signTestJWT(t, "a", `{"exp":1}`)
	second := signTestJWT(t, "a", `{"exp":1}`)

	fingerprint := CredentialFingerprint(first)
	assert.Equal(t, fingerprint, CredentialFingerprint(first))
	assert.NotEqual(t, fingerprint, CredentialFingerprint(second))
	assert.Regexp(t, `^SHA256:[A-Za-z0-9+/]{43}$`, fingerprint)
	digest := sha256.Sum256([]byte(first))
	assert.Equal(t, "SHA256:"+base64.RawStdEncoding.EncodeToString(digest[:]), CredentialFingerprint(first))
	assertNoJWTMaterial(t, CredentialFingerprint(first), first)
}

const (
	testTokenEndpoint = "https://idp.example.com/oauth2/token" // #nosec G101 -- endpoint URL, not a credential.
	testClientSecret  = "SENTINEL-client-secret"               // #nosec G101 -- synthetic secret.
)

func TestValidateServiceAccountCredential_EmptyForeignMembers(t *testing.T) {
	for member, input := range map[string]ServiceAccountCredentialInput{
		"use": {Format: CredentialFormatClientSecret, UsePresent: true},
		"jwt": {Format: CredentialFormatClientSecret, JWTPresent: true},
	} {
		input.ClientID, input.ClientSecret = new("c"), secretOf(testClientSecret)
		_, err := ValidateServiceAccountCredential(ServiceAccountKindClientCredentials, input, CredentialValidationOptions{})
		require.EqualError(t, err, "credential."+member+" is not allowed for format client_secret")
	}
}

func TestCredentialSummary_LogValueDropsURLQueries(t *testing.T) {
	const secret = "https://user:SENTINEL@idp.example.com/a?key=SENTINEL#SENTINEL"
	summary := CredentialSummary{Format: CredentialFormatPrivateKey, Iss: new(secret), Issuer: secret, Audience: secret, ClientID: secret, TokenEndpoint: secret}
	logged := map[string]string{}
	for _, attr := range summary.LogValue().Group() {
		logged[attr.Key] = attr.Value.String()
	}
	const clean = "https://idp.example.com/a"
	assert.Equal(t, map[string]string{"format": "private_key", "iss": clean, "issuer": clean, "audience": clean, "client_id": clean, "token_endpoint": clean}, logged)

	plain := CredentialSummary{Format: CredentialFormatPrivateKey, Issuer: "urn:a?b", ClientID: "https://%zz?SENTINEL"}
	assert.Contains(t, plain.LogValue().String(), "urn:a?b", "an identifier that is no URL is unchanged")
	assert.NotContains(t, plain.LogValue().String(), "SENTINEL")
}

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
