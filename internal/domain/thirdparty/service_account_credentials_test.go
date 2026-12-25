package thirdparty

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

const saClientSecret = "SENTINEL-billing-secret" // #nosec G101 -- synthetic secret.

func saPEM(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func saECPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return saPEM(t, key)
}

func saRSAPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return saPEM(t, key)
}

func saSecret(value string) *model.Secret { return new(model.NewPlaintextSecret(value)) }

func saPrivateKeyInput(pemText string) *model.ServiceAccountCredentialInput {
	return &model.ServiceAccountCredentialInput{Format: model.CredentialFormatPrivateKey, Issuer: new("svc-broker"), Subject: new("alex@example.com"), Audience: new("aud"),
		TokenEndpoint: new("https://idp.example.com/token?tenant=SENTINEL"), Algorithm: new("ES256"), KeyID: new("2026-11"), PrivateKeyPEM: saSecret(pemText)}
}

func saGoogleInput(t *testing.T, pemText string) *model.ServiceAccountCredentialInput {
	t.Helper()
	file, err := json.Marshal(map[string]string{"type": "service_account", "private_key_id": "4f2a", "private_key": pemText, "client_id": "1",
		"client_email": "reporting@acme.example", "token_uri": "https://oauth2.googleapis.com/token"})
	require.NoError(t, err)
	return &model.ServiceAccountCredentialInput{Format: model.CredentialFormatGoogleServiceAccountJSON, ServiceAccountJSON: saSecret(string(file))}
}

func saClientSecretInput(secret string) *model.ServiceAccountCredentialInput {
	return &model.ServiceAccountCredentialInput{Format: model.CredentialFormatClientSecret, ClientID: new("broker-billing"), ClientSecret: saSecret(secret)}
}

func saPrivateKeyJWTInput(pemText string) *model.ServiceAccountCredentialInput {
	return &model.ServiceAccountCredentialInput{Format: model.CredentialFormatPrivateKeyJWT, ClientID: new("broker-billing"), KeyID: new("2026-11"), PrivateKeyPEM: saSecret(pemText)}
}

func recordKeys(record map[string]any) []string { return slices.Sorted(maps.Keys(record)) }

// assertLogsFreeOfSecrets checks for the sentinels and every line of the PEM keys.
func (h *saHarness) assertLogsFreeOfSecrets(t *testing.T, pems ...string) {
	t.Helper()
	assert.NotContains(t, h.logs.String(), "SENTINEL")
	for _, pemText := range pems {
		for _, line := range strings.Split(strings.TrimSpace(pemText), "\n") {
			assert.NotContains(t, h.logs.String(), line)
		}
	}
}

func TestServiceAccountService_NewFormatsCreateAndRotate(t *testing.T) {
	first, second := saECPEM(t), saECPEM(t)
	firstRSA, secondRSA := saRSAPEM(t), saRSAPEM(t)
	keySummary := []string{"algorithm", "audience", "fingerprint", "format", "issuer", "key_id", "subject", "token_endpoint"}
	for _, tc := range []struct {
		name           string
		kind           model.ServiceAccountKind
		first, rotated *model.ServiceAccountCredentialInput
		summaryKeys    []string
		pems           []string
		principals     map[string]string
	}{
		{"private_key", model.ServiceAccountKindJWTBearer, saPrivateKeyInput(first), saPrivateKeyInput(second), keySummary, []string{first, second},
			map[string]string{"subject": "policy(alex@example.com)", "token_endpoint": "https://idp.example.com/token"}},
		{"google_service_account_json", model.ServiceAccountKindJWTBearer, saGoogleInput(t, firstRSA), saGoogleInput(t, secondRSA),
			[]string{"client_email", "fingerprint", "format", "key_id", "token_endpoint"}, []string{firstRSA, secondRSA}, map[string]string{"client_email": "policy(reporting@acme.example)"}},
		{"client_secret", model.ServiceAccountKindClientCredentials, saClientSecretInput(saClientSecret), saClientSecretInput(saClientSecret + "-2"),
			[]string{"client_id", "format", "token_endpoint_auth_method"}, nil, nil},
		{"private_key_jwt", model.ServiceAccountKindClientCredentials, saPrivateKeyJWTInput(first), saPrivateKeyJWTInput(second),
			[]string{"client_id", "fingerprint", "format", "key_id"}, []string{first, second}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := newSAHarness(t)
			created, err := h.service.Create(ctx, saOperator, h.serviceID, ServiceAccountCreate{CanonicalID: "account", Kind: tc.kind, Scopes: []string{"read"}, Credential: tc.first})
			require.NoError(t, err)
			assert.Equal(t, model.NarrowingScope, created.Narrowing)
			assert.Equal(t, model.ServiceAccountStatusReady, created.Status)
			assert.Nil(t, created.Account.CredentialExpiresAt)
			assert.Equal(t, map[string]string{"service_id": h.serviceID.String()}, h.encryption.contexts[0])
			records := h.eventRecords(t, "service.service_account.")
			require.Len(t, records, 1)
			assert.Equal(t, "service.service_account.created", records[0]["event"])
			base := []string{"canonical_id", "credential", "event", "kind", "level", "msg", "operator_principal", "scopes", "service_account_id", "service_id", "time"}
			assert.Equal(t, base, recordKeys(records[0]))
			assert.Equal(t, string(tc.kind), records[0]["kind"])
			credential, ok := records[0]["credential"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tc.summaryKeys, recordKeys(credential))
			for key, want := range tc.principals {
				assert.Equal(t, want, credential[key])
			}
			h.assertLogsFreeOfSecrets(t, tc.pems...)
			h.resetLogs()

			h.now = h.now.Add(time.Minute)
			repeated, outcome, err := h.service.Update(ctx, saOperator, h.serviceID, created.Account.ID, ServiceAccountUpdate{Scopes: []string{"read"}, Credential: tc.first})
			require.NoError(t, err)
			assert.Equal(t, ServiceAccountUnchanged, outcome, "a repeated write changes nothing")
			assert.Equal(t, int64(1), repeated.Account.Version)
			assert.Empty(t, h.eventRecords(t, "service.service_account."))

			rotated, outcome, err := h.service.Update(ctx, saOperator, h.serviceID, created.Account.ID, ServiceAccountUpdate{Scopes: []string{"read"}, Credential: tc.rotated})
			require.NoError(t, err)
			assert.Equal(t, ServiceAccountUpdated, outcome)
			assert.Equal(t, int64(2), rotated.Account.Version)
			assert.Equal(t, h.now, rotated.Account.UpdatedAt)
			records = h.eventRecords(t, "service.service_account.")
			require.Len(t, records, 1)
			assert.Equal(t, "service.service_account.credential_rotated", records[0]["event"])
			assert.Equal(t, slices.Sorted(slices.Values(append(slices.Clone(base), "changes", "previous_observed_credential"))), recordKeys(records[0]))
			previous, ok := records[0]["previous_observed_credential"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tc.summaryKeys, recordKeys(previous))
			if tc.first.Format == model.CredentialFormatClientSecret {
				assert.Equal(t, previous, records[0]["credential"], "a secret rotation shows no derived value")
				assert.Equal(t, 2, h.encryption.decrypts, "only the comparison of client secrets decrypts")
			} else {
				assert.NotEqual(t, previous["fingerprint"], records[0]["credential"].(map[string]any)["fingerprint"])
				assert.Zero(t, h.encryption.decrypts)
			}
			h.assertLogsFreeOfSecrets(t, tc.pems...)
		})
	}
}

func TestServiceAccountService_FormatChangesWithinTheKind(t *testing.T) {
	ctx := context.Background()
	h := newSAHarness(t)
	created := h.create(t, "platform-triage-bot", h.token(t, "k", h.now.Add(time.Hour)))
	assert.Equal(t, model.NarrowingNone, created.Narrowing)

	view, outcome, err := h.service.Update(ctx, saOperator, h.serviceID, created.Account.ID, ServiceAccountUpdate{Scopes: []string{"read"}, Credential: saPrivateKeyInput(saECPEM(t))})

	require.NoError(t, err)
	assert.Equal(t, ServiceAccountUpdated, outcome)
	assert.Equal(t, created.Account.ID, view.Account.ID)
	assert.Equal(t, model.ServiceAccountKindJWTBearer, view.Account.Kind)
	assert.Equal(t, model.NarrowingScope, view.Narrowing)
	assert.Nil(t, view.Account.CredentialExpiresAt, "the stored JWT's expiry is gone")

	h.resetLogs()
	_, _, err = h.service.Update(ctx, saOperator, h.serviceID, created.Account.ID, ServiceAccountUpdate{Scopes: []string{"read"}, Credential: saClientSecretInput(saClientSecret)})
	requireValidation(t, err, "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer")
	assert.Equal(t, int64(2), h.repo.accounts[created.Account.ID].Version, "a refused update stores nothing")
	records := h.eventRecords(t, "service.service_account.credential_rejected")
	require.Len(t, records, 1)
	assert.Equal(t, []string{"event", "level", "msg", "operation", "operator_principal", "reason", "service_account_id", "service_id", "time"}, recordKeys(records[0]))
	assert.Equal(t, "unsupported_format", records[0]["reason"])
	h.assertLogsFreeOfSecrets(t)
}

func TestServiceAccountService_UnreadableClientSecretCountsAsRotated(t *testing.T) {
	ctx := context.Background()
	h := newSAHarness(t)
	request := ServiceAccountCreate{CanonicalID: "billing", Kind: model.ServiceAccountKindClientCredentials, Scopes: []string{"read"}, Credential: saClientSecretInput(saClientSecret)}
	created, err := h.service.Create(ctx, saOperator, h.serviceID, request)
	require.NoError(t, err)
	h.encryption.decryptErr = errors.New("SENTINEL key unavailable")

	_, outcome, err := h.service.Update(ctx, saOperator, h.serviceID, created.Account.ID, ServiceAccountUpdate{Scopes: []string{"read"}, Credential: request.Credential})

	require.NoError(t, err)
	assert.Equal(t, ServiceAccountUpdated, outcome)
	h.assertLogsFreeOfSecrets(t)
}

func TestServiceAccountService_InsecureTokenEndpointNeedsTheFlag(t *testing.T) {
	ctx := context.Background()
	h := newSAHarness(t)
	input := saPrivateKeyInput(saECPEM(t))
	input.TokenEndpoint = new("http://idp.example.com/token")
	request := ServiceAccountCreate{CanonicalID: "idp", Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"}, Credential: input}

	_, err := h.service.Create(ctx, saOperator, h.serviceID, request)
	requireValidation(t, err, "credential.token_endpoint must be an HTTPS URL without user information or fragment")
	assert.Empty(t, h.repo.accounts)

	h.service.WithInsecureTokenEndpoints(true)
	_, err = h.service.Create(ctx, saOperator, h.serviceID, request)
	require.NoError(t, err)
}

func TestServiceAccountService_RefusedCredentialIsAuditedWithoutItsValues(t *testing.T) {
	pemText := saECPEM(t)
	mismatched := saPrivateKeyInput(pemText)
	mismatched.Algorithm = new("RS256")
	foreign := saClientSecretInput(saClientSecret)
	foreign.PrivateKeyPEM = saSecret(pemText)
	for _, tc := range []struct {
		kind   model.ServiceAccountKind
		input  *model.ServiceAccountCredentialInput
		reason string
	}{
		{model.ServiceAccountKindJWTBearer, mismatched, "algorithm_mismatch"},
		{model.ServiceAccountKindJWTBearer, saGoogleInput(t, pemText), "google_json_key_unsupported"},
		{model.ServiceAccountKindClientCredentials, foreign, "foreign_member"},
		{model.ServiceAccountKindClientCredentials, saPrivateKeyJWTInput("SENTINEL no key"), "private_key_malformed"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := newSAHarness(t)
			_, err := h.service.Create(context.Background(), saOperator, h.serviceID, ServiceAccountCreate{CanonicalID: "a", Kind: tc.kind, Scopes: []string{"read"}, Credential: tc.input})
			var rejection *model.CredentialValidationError
			require.ErrorAs(t, err, &rejection)
			assert.Empty(t, h.repo.accounts)
			assert.Empty(t, h.encryption.plaintexts)
			records := h.records(t)
			require.Len(t, records, 1)
			assert.Equal(t, []string{"event", "level", "msg", "operation", "operator_principal", "reason", "service_id", "time"}, recordKeys(records[0]))
			assert.Equal(t, tc.reason, records[0]["reason"])
			h.assertLogsFreeOfSecrets(t, pemText)
			assert.NotContains(t, err.Error(), "SENTINEL")
		})
	}
}
