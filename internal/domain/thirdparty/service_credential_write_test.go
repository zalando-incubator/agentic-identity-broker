package thirdparty_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testOperator = id.Principal("operator@example.test")

	credentialChangedEvent  = "service.thirdparty.credential_changed"
	credentialRejectedEvent = "service.thirdparty.credential_rejected"

	submittedSecret = "submitted-secret-value"
)

func assertCredentialRejection(t *testing.T, err error, reason model.ServiceCredentialRejectionReason) {
	t.Helper()
	var rejection *model.ServiceCredentialRejection
	require.ErrorAs(t, err, &rejection)
	assert.Equal(t, reason, rejection.Reason)
}

func confidentialCredential(clientID id.ClientID, secret string) model.ServiceCredentialWrite {
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceStored, ClientID: &clientID, Secret: model.NewPlaintextSecret(secret), SecretStated: true}
}

func filesystemCredential() model.ServiceCredentialWrite {
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceFilesystem, Secret: model.NewAbsentSecret()}
}

func publicCredential(clientID id.ClientID) model.ServiceCredentialWrite {
	method := model.TokenEndpointAuthMethodNone
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceStored, ClientID: &clientID, TokenEndpointAuthMethod: &method, Secret: model.NewAbsentSecret()}
}

func hostedCredential(method model.TokenEndpointAuthMethod) model.ServiceCredentialWrite {
	registration := model.ClientRegistrationCIMD
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceStored, ClientRegistration: &registration, TokenEndpointAuthMethod: &method, Secret: model.NewAbsentSecret()}
}

func googleKey(clientID, tokenPath string) string {
	return fmt.Sprintf(`{"type":"service_account","client_id":%q,"client_email":"synthetic@example.iam.gserviceaccount.com","private_key":%q,"token_uri":"https://oauth2.googleapis.com%s"}`, clientID, submittedSecret, tokenPath)
}

func googleCredential(clientID, tokenPath string) model.ServiceCredentialWrite {
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceStored, Secret: model.NewPlaintextSecret(googleKey(clientID, tokenPath)), SecretStated: true}
}

// credentialFor returns a complete credential write into the given mode of a service that is not google.
func credentialFor(mode string) model.ServiceCredentialWrite {
	switch mode {
	case "confidential":
		return confidentialCredential("next-client", submittedSecret)
	case "filesystem":
		return filesystemCredential()
	case "public":
		return publicCredential("next-client")
	case "cimd":
		return hostedCredential(model.TokenEndpointAuthMethodPrivateKeyJWT)
	case "cimd public":
		return hostedCredential(model.TokenEndpointAuthMethodNone)
	default:
		google := model.OAuth2FlavorGoogle
		write := googleCredential("next-client", "/token")
		write.Flavor = &google
		issuer := ""
		write.IssuerURI = &issuer
		return write
	}
}

type credentialSessionCounter struct {
	count int
	err   error
	calls int
}

func (c *credentialSessionCounter) CountByService(context.Context, id.ServiceID) (int, error) {
	c.calls++
	return c.count, c.err
}

type unusableCIMDKey struct{ err error }

func (k unusableCIMDKey) RequireUsablePublishedKey(context.Context) error { return k.err }

func TestCredentialWriteReplacesTheCompleteCredential(t *testing.T) {
	for _, from := range []string{"confidential", "filesystem", "public", "cimd", "cimd public"} {
		for _, to := range []string{"confidential", "filesystem", "public", "cimd", "cimd public"} {
			t.Run(from+" to "+to, func(t *testing.T) {
				fixture := newCredentialSourceFixture(t)
				before := createInMode(t, fixture, from)
				sessions := &credentialSessionCounter{count: 3}
				fixture.service.WithUserSessions(sessions)
				started := time.Now().UTC()

				replaced, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor(to), before.Version)

				require.NoError(t, err)
				after := persistedCredentialSource(t, fixture, before.ID)
				assert.Equal(t, after, replaced)
				assert.Equal(t, before.Version+1, after.Version)
				require.NotNil(t, after.CredentialChangedAt)
				assert.False(t, after.CredentialChangedAt.Before(started))
				assert.Equal(t, *after.CredentialChangedAt, after.UpdatedAt)
				assert.Equal(t, (from == "filesystem") != (to == "filesystem"), after.CredentialSourceTransitioned)
				assert.Equal(t, before.DisplayName, after.DisplayName)
				assert.Equal(t, before.CanonicalID, after.CanonicalID)
				assert.Equal(t, before.Scopes, after.Scopes)
				assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
				assert.Equal(t, before.Endpoints, after.Endpoints)
				assert.Equal(t, before.IssuerURI, after.IssuerURI)
				assert.Equal(t, before.Discovery, after.Discovery)
				assert.Equal(t, 1, fixture.repo.credentials)
				assert.Zero(t, fixture.repo.updates+fixture.repo.configurations)
				assert.Zero(t, fixture.crypto.decryptCalls)
				assert.Equal(t, 1, fixture.keys.calls)
				assert.Zero(t, sessions.calls, "only the end of discovery management counts sessions")

				credential := after.CredentialMetadata()
				assert.Equal(t, to == "confidential", credential.SecretStored)
				switch to {
				case "confidential":
					assert.Equal(t, 1, fixture.crypto.encryptCalls)
					ciphertext, err := after.Secret.GetCiphertext()
					require.NoError(t, err)
					plaintext, err := fixture.crypto.EncryptionPort.Decrypt(t.Context(), ciphertext, map[string]string{"service_id": before.ID.String()})
					require.NoError(t, err)
					assert.Equal(t, submittedSecret, string(plaintext))
					_, err = fixture.crypto.EncryptionPort.Decrypt(t.Context(), ciphertext, map[string]string{"service_id": id.NewServiceID().String()})
					require.Error(t, err)
					assert.Equal(t, id.ClientID("next-client"), after.ClientID)
				case "filesystem":
					assert.True(t, after.ClientID.IsZero())
				case "public":
					assert.Equal(t, id.ClientID("next-client"), after.ClientID)
				default:
					hosted, err := model.CIMDClientID("https://broker.example", before.ID)
					require.NoError(t, err)
					assert.Equal(t, hosted, after.ClientID)
				}
				if to != "confidential" {
					assert.True(t, after.Secret.IsAbsent(), "the previous ciphertext must not stay behind another mode")
					assert.Zero(t, fixture.crypto.encryptCalls)
				}

				records := fixture.events(t, credentialChangedEvent)
				require.Len(t, records, 1)
				assert.Equal(t, "INFO", records[0]["level"])
				assert.Equal(t, "credential_write", records[0]["operation"])
				assert.Equal(t, before.ID.String(), records[0]["service_id"])
				assert.Contains(t, records[0], "operator_principal")
				assert.Contains(t, records[0], "credential")
				assert.Contains(t, records[0], "previous_observed_credential")
				assert.Equal(t, to == "confidential", assert.ObjectsAreEqual(true, containsChange(records[0], "secret")))
				assert.Equal(t, from == "filesystem" != (to == "filesystem"), containsChange(records[0], "credential_source"))
				assert.Empty(t, fixture.events(t, credentialRejectedEvent))
				if event := map[string]string{"cimd": "service.thirdparty.cimd_confidential_service_updated", "cimd public": "service.thirdparty.cimd_public_service_updated"}[to]; event != "" {
					assert.Len(t, fixture.events(t, event), 1)
				}
				assert.NotContains(t, fixture.logs.String(), submittedSecret)
				assert.NotContains(t, fixture.logs.String(), "inline-secret")
			})
		}
	}
}

func containsChange(record map[string]any, name string) bool {
	changes, _ := record["changes"].([]any)
	for _, change := range changes {
		if change == name {
			return true
		}
	}
	return false
}

func TestCredentialWriteCountsARepeatedSecretAsAChange(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "confidential")

	_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, confidentialCredential("inline-client", "inline-secret"), before.Version)

	require.NoError(t, err)
	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Equal(t, before.Version+1, after.Version)
	assert.NotEqual(t, before.CredentialChangedAt, after.CredentialChangedAt)
	assert.Empty(t, fixture.repo.changes, "the client ID stays the same")
	records := fixture.events(t, credentialChangedEvent)
	require.Len(t, records, 1)
	assert.Equal(t, []any{"secret"}, records[0]["changes"])
	assert.NotContains(t, fixture.logs.String(), "inline-secret")
}

func TestCredentialWriteKeepsTheTransitionHistory(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	version := createInMode(t, fixture, "confidential").Version
	var serviceID id.ServiceID
	for key := range fixture.repo.rows {
		serviceID = key
	}
	for _, step := range []struct {
		mode         string
		transitioned bool
	}{{"confidential", false}, {"filesystem", true}, {"filesystem", true}, {"confidential", true}, {"confidential", true}} {
		replaced, err := fixture.service.ReplaceCredential(t.Context(), testOperator, serviceID, credentialFor(step.mode), version)
		require.NoError(t, err)
		assert.Equal(t, step.transitioned, replaced.CredentialSourceTransitioned)
		version = replaced.Version
	}
}

func TestCredentialWriteOfAGoogleKey(t *testing.T) {
	const issuer = "https://oauth2.googleapis.com/tenant"
	for _, test := range []struct {
		name, storedIssuer, wantIssuer string
	}{
		{"keeps a stored issuer with a path", issuer, issuer},
		{"derives an empty issuer", "", "https://oauth2.googleapis.com"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := createInMode(t, fixture, "google")
			before.IssuerURI = test.storedIssuer
			fixture.repo.rows[before.ID] = before.Copy()

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, googleCredential("rotated-client", "/v2/token"), before.Version)

			require.NoError(t, err)
			after := persistedCredentialSource(t, fixture, before.ID)
			assert.Equal(t, id.ClientID("rotated-client"), after.ClientID)
			assert.Equal(t, "https://oauth2.googleapis.com/v2/token", after.Endpoints.TokenEndpoint)
			assert.Equal(t, test.wantIssuer, after.IssuerURI)
			assert.Equal(t, 1, fixture.crypto.encryptCalls)
			require.Len(t, fixture.repo.changes, 1)
			assert.Equal(t, id.ClientID("rotated-client"), fixture.repo.changes[0].current)
			assert.NotContains(t, fixture.logs.String(), submittedSecret)
		})
	}
}

func TestCredentialWriteChangesTheFlavorToAndFromGoogle(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "public")

	toGoogle, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("google"), before.Version)
	require.NoError(t, err)
	assert.Equal(t, model.OAuth2FlavorGoogle, toGoogle.Flavor)
	assert.Equal(t, "https://oauth2.googleapis.com/token", toGoogle.Endpoints.TokenEndpoint)
	assert.Equal(t, "https://oauth2.googleapis.com", toGoogle.IssuerURI)

	standard, issuer := model.OAuth2FlavorStandard, "https://provider.example"
	leave := publicCredential("next-client")
	leave.Flavor, leave.IssuerURI, leave.Endpoints = &standard, &issuer, &before.Endpoints
	fromGoogle, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, leave, toGoogle.Version)
	require.NoError(t, err)
	assert.Equal(t, model.OAuth2FlavorStandard, fromGoogle.Flavor)
	assert.Equal(t, before.Endpoints, fromGoogle.Endpoints)
	assert.Equal(t, issuer, fromGoogle.IssuerURI)
	assert.True(t, fromGoogle.Secret.IsAbsent())
	records := fixture.events(t, credentialChangedEvent)
	require.Len(t, records, 2)
	for _, record := range records {
		assert.True(t, containsChange(record, "oauth2_flavor"))
		assert.True(t, containsChange(record, "token_destination"))
	}
}

func TestCredentialWriteResolvesAStatedDestination(t *testing.T) {
	stated := model.OAuth2Endpoints{AuthorizeEndpoint: "https://stated.example/authorize", TokenEndpoint: "https://stated.example/token"}
	discovered := model.OAuth2Endpoints{AuthorizeEndpoint: "https://discovered.example/authorize", TokenEndpoint: "https://discovered.example/token"}
	const (
		storedIssuer = "stored"
		newIssuer    = "https://stated.example"
		liveIssuer   = "live"
	)
	for _, test := range []struct {
		name         string
		discovery    bool
		metadataPath string
		issuer       string
		endpoints    *model.OAuth2Endpoints
		want         *model.OAuth2Endpoints
	}{
		{"stated endpoints without discovery", false, "", newIssuer, &stated, &stated},
		{"stated endpoints win over the stored metadata document", true, "/custom-metadata", newIssuer, &stated, &stated},
		{"stated endpoints win over the metadata of the new issuer", true, "", liveIssuer, &stated, &stated},
		{"stated endpoints win for the stored issuer", true, "/custom-metadata", storedIssuer, &stated, &stated},
		{"stored issuer resolves through the stored metadata document", true, "/custom-metadata", storedIssuer, nil, &discovered},
		{"new issuer resolves through its own metadata", true, "", liveIssuer, nil, &discovered},
		{"new issuer with a stored metadata document", true, "/custom-metadata", newIssuer, nil, nil},
		{"incomplete endpoints with discovery", true, "/custom-metadata", storedIssuer, &model.OAuth2Endpoints{TokenEndpoint: stated.TokenEndpoint}, nil},
		{"issuer only without discovery", false, "", newIssuer, nil, nil},
		{"issuer only when discovery fails", true, "/missing", storedIssuer, nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := test.metadataPath
			if path == "" {
				path = "/.well-known/oauth-authorization-server"
			}
			if path == "/missing" {
				path = "/custom-metadata"
			}
			server := metadataServer(t, path, "https://discovered.example")
			fixture := newCredentialSourceFixtureWith(t, true)
			before := createInMode(t, fixture, "confidential")
			before.Discovery.EnableDiscovery = test.discovery
			if test.metadataPath != "" {
				metadataURL := server.URL + test.metadataPath
				before.Discovery.MetadataURL = &metadataURL
			}
			fixture.repo.rows[before.ID] = before.Copy()
			issuer := map[string]string{storedIssuer: before.IssuerURI, liveIssuer: server.URL, newIssuer: newIssuer}[test.issuer]
			write := credentialFor("confidential")
			write.IssuerURI, write.Endpoints = &issuer, test.endpoints

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, write, before.Version)

			if test.want == nil {
				assertCredentialRejection(t, err, model.ServiceCredentialDestinationInvalid)
				assertCredentialSourceUnchanged(t, fixture, before)
				return
			}
			require.NoError(t, err)
			after := persistedCredentialSource(t, fixture, before.ID)
			assert.Equal(t, test.want.TokenEndpoint, after.Endpoints.TokenEndpoint)
			assert.Equal(t, test.want.AuthorizeEndpoint, after.Endpoints.AuthorizeEndpoint)
			assert.Equal(t, issuer, after.IssuerURI)
			assert.Equal(t, before.Discovery, after.Discovery)
		})
	}

	t.Run("endpoints only keep the stored issuer", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "filesystem")
		write := filesystemCredential()
		write.Endpoints = &stated
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, write, before.Version)
		require.NoError(t, err)
		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, before.IssuerURI, after.IssuerURI)
		assert.Equal(t, stated, after.Endpoints)
	})
}

func TestConfigurationWriteCorrectsTheMetadataURLAfterAMove(t *testing.T) {
	fixture := newCredentialSourceFixtureWith(t, true)
	before := createInMode(t, fixture, "confidential")
	previous := metadataServer(t, "/metadata", "https://provider.example").URL + "/metadata"
	before.Discovery = model.DiscoveryConfig{EnableDiscovery: true, MetadataURL: &previous}
	fixture.repo.rows[before.ID] = before.Copy()
	write := credentialFor("confidential")
	issuer := "https://moved.example"
	write.IssuerURI, write.Endpoints = &issuer, &model.OAuth2Endpoints{AuthorizeEndpoint: issuer + "/authorize", TokenEndpoint: issuer + "/token"}
	_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, write, before.Version)
	require.NoError(t, err)
	moved := persistedCredentialSource(t, fixture, before.ID)

	require.ErrorIs(t, fixture.service.UpdateConfiguration(t.Context(), configurationOf(moved), model.ServiceCredentialEcho{}, nil), thirdparty.ErrTokenDestinationChange)

	corrected := configurationOf(moved)
	current := metadataServer(t, "/metadata", issuer).URL + "/metadata"
	corrected.Discovery.MetadataURL = &current
	require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), corrected, model.ServiceCredentialEcho{}, nil))
	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Equal(t, moved.Endpoints, after.Endpoints)
	assert.Equal(t, &current, after.Discovery.MetadataURL)
	assertCredentialKept(t, moved, after)
}

func TestConfigurationWriteAfterStatedEndpointsThatTheIssuerDoesNotPublish(t *testing.T) {
	fixture := newCredentialSourceFixtureWith(t, true)
	before := createInMode(t, fixture, "confidential")
	before.Discovery = model.DiscoveryConfig{EnableDiscovery: true}
	fixture.repo.rows[before.ID] = before.Copy()
	issuer := metadataServer(t, "/.well-known/oauth-authorization-server", "https://published.example").URL
	write := credentialFor("confidential")
	write.IssuerURI, write.Endpoints = &issuer, &model.OAuth2Endpoints{AuthorizeEndpoint: "https://stated.example/authorize", TokenEndpoint: "https://stated.example/token"}
	_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, write, before.Version)
	require.NoError(t, err)
	stated := persistedCredentialSource(t, fixture, before.ID)

	renamed := configurationOf(stated)
	renamed.DisplayName = "Renamed"
	require.ErrorIs(t, fixture.service.UpdateConfiguration(t.Context(), renamed, model.ServiceCredentialEcho{}, nil), thirdparty.ErrTokenDestinationChange)

	manual := configurationOf(stated)
	manual.DisplayName, manual.Discovery = "Renamed", model.DiscoveryConfig{}
	require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), manual, model.ServiceCredentialEcho{}, nil))
	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Equal(t, "Renamed", after.DisplayName)
	assert.Equal(t, stated.Endpoints, after.Endpoints)
	assertCredentialKept(t, stated, after)
}

func TestCredentialWriteFillsMissingEndpoints(t *testing.T) {
	provider := model.OAuth2Endpoints{AuthorizeEndpoint: "https://provider.example/authorize", TokenEndpoint: "https://provider.example/token"}
	for _, test := range []struct {
		name         string
		target       string
		metadataPath string
		discovery    bool
		stored       model.OAuth2Endpoints
		want         model.OAuth2Endpoints
	}{
		{"rotation", "confidential", "/metadata", true, model.OAuth2Endpoints{}, provider},
		{"filesystem credential", "filesystem", "/metadata", true, model.OAuth2Endpoints{}, provider},
		{"public client", "public", "/metadata", true, model.OAuth2Endpoints{}, provider},
		{"discovery fails", "confidential", "/missing", true, model.OAuth2Endpoints{}, model.OAuth2Endpoints{}},
		{"discovery disabled", "confidential", "/metadata", false, model.OAuth2Endpoints{}, model.OAuth2Endpoints{}},
		{"stored endpoints stay", "confidential", "/metadata", true, model.OAuth2Endpoints{AuthorizeEndpoint: "https://stored.example/authorize", TokenEndpoint: "https://stored.example/token"}, model.OAuth2Endpoints{AuthorizeEndpoint: "https://stored.example/authorize", TokenEndpoint: "https://stored.example/token"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixtureWith(t, true)
			before := createInMode(t, fixture, "confidential")
			metadataURL := metadataServer(t, "/metadata", "https://provider.example").URL + test.metadataPath
			before.Discovery = model.DiscoveryConfig{EnableDiscovery: test.discovery, MetadataURL: &metadataURL}
			before.Endpoints = test.stored
			fixture.repo.rows[before.ID] = before.Copy()

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor(test.target), before.Version)

			require.NoError(t, err)
			after := persistedCredentialSource(t, fixture, before.ID)
			assert.Equal(t, test.want.TokenEndpoint, after.Endpoints.TokenEndpoint)
			assert.Equal(t, test.want.AuthorizeEndpoint, after.Endpoints.AuthorizeEndpoint)
			assert.Equal(t, before.IssuerURI, after.IssuerURI)
			assert.Equal(t, before.Discovery, after.Discovery)
			assert.Equal(t, test.want != test.stored, strings.Contains(fixture.logs.String(), "token_destination"))
		})
	}
}

func TestCredentialWriteEndsDiscoveryManagement(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := putDiscoveryBacked(t, fixture)
	sessions := &credentialSessionCounter{count: 2}
	fixture.service.WithUserSessions(sessions)

	_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("confidential"), before.Version)

	require.NoError(t, err, "sessions do not block a new client at the same issuer")
	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Nil(t, after.Discovery.ResourceURL)
	assert.Empty(t, after.Discovery.ClientMethod)
	assert.Equal(t, model.DiscoveryStatus{}, after.DiscoveryStatus)
	assert.Equal(t, model.CredentialManagedByOperator, after.CredentialMetadata().ManagedBy)
	assert.Equal(t, before.AuthorizationParams, after.AuthorizationParams)
	records := fixture.events(t, credentialChangedEvent)
	require.Len(t, records, 1)
	assert.True(t, containsChange(records[0], "discovery_ended"))

	for name, sessions := range map[string]*credentialSessionCounter{"sessions": {count: 1}, "count failure": {err: errors.New("sessions unavailable")}} {
		t.Run("issuer change with "+name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := putDiscoveryBacked(t, fixture)
			fixture.service.WithUserSessions(sessions)
			write := credentialFor("confidential")
			issuer := "https://stated.example"
			write.IssuerURI = &issuer
			write.Endpoints = &model.OAuth2Endpoints{AuthorizeEndpoint: issuer + "/authorize", TokenEndpoint: issuer + "/token"}

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, write, before.Version)

			if sessions.err != nil {
				require.ErrorIs(t, err, sessions.err)
			} else {
				assertCredentialRejection(t, err, model.ServiceCredentialSessionsExist)
			}
			assertCredentialSourceUnchanged(t, fixture, before)
		})
	}
}

// Every reason of the closed set gives one rejection record and changes nothing.
func TestCredentialWriteRefusals(t *testing.T) {
	other := "https://stated.example"
	google, standard := model.OAuth2FlavorGoogle, model.OAuth2FlavorStandard
	badCanonicalID, renamed := "path/segment", "renamed-service"
	with := func(write model.ServiceCredentialWrite, change func(*model.ServiceCredentialWrite)) model.ServiceCredentialWrite {
		change(&write)
		return write
	}
	badMode := with(confidentialCredential("next-client", submittedSecret), func(w *model.ServiceCredentialWrite) {
		static, method := model.ClientRegistrationStatic, model.TokenEndpointAuthMethodPrivateKeyJWT
		w.ClientRegistration, w.TokenEndpointAuthMethod = &static, &method
	})
	for _, test := range []struct {
		reason model.ServiceCredentialRejectionReason
		mode   string
		write  model.ServiceCredentialWrite
		setup  func(*credentialSourceFixture)
	}{
		{reason: model.ServiceCredentialSourceRequired, mode: "confidential", write: with(confidentialCredential("next-client", submittedSecret), func(w *model.ServiceCredentialWrite) { w.CredentialSource = "" })},
		{reason: model.ServiceCredentialModeInvalid, mode: "confidential", write: badMode},
		{reason: model.ServiceCredentialClientIDRequired, mode: "confidential", write: with(confidentialCredential("", submittedSecret), func(w *model.ServiceCredentialWrite) { w.ClientID = nil })},
		{reason: model.ServiceCredentialSecretRequired, mode: "confidential", write: with(confidentialCredential("next-client", ""), func(w *model.ServiceCredentialWrite) { w.Secret, w.SecretStated = model.NewAbsentSecret(), false })},
		{reason: model.ServiceCredentialMemberNotAccepted, mode: "filesystem", write: with(filesystemCredential(), func(w *model.ServiceCredentialWrite) {
			w.Secret, w.SecretStated = model.NewPlaintextSecret(submittedSecret), true
		})},
		{reason: model.ServiceCredentialSecretPlaceholder, mode: "confidential", write: confidentialCredential("next-client", "REDACTED")},
		{reason: model.ServiceCredentialCanonicalIDRequired, mode: "confidential", write: filesystemCredential(), setup: func(f *credentialSourceFixture) {
			for _, row := range f.repo.rows {
				row.CanonicalID = nil
			}
		}},
		{reason: model.ServiceCredentialGoogleKeyInvalid, mode: "google", write: confidentialCredential("", submittedSecret)},
		{reason: model.ServiceCredentialDestinationNotAccepted, mode: "public", write: with(publicCredential("next-client"), func(w *model.ServiceCredentialWrite) { w.IssuerURI = &other })},
		{reason: model.ServiceCredentialDestinationRequired, mode: "google", write: with(publicCredential("next-client"), func(w *model.ServiceCredentialWrite) { w.Flavor = &standard })},
		{reason: model.ServiceCredentialCanonicalIDNotAccepted, mode: "confidential", write: with(confidentialCredential("next-client", submittedSecret), func(w *model.ServiceCredentialWrite) { w.CanonicalID = &renamed })},
		{reason: model.ServiceCredentialCanonicalIDInvalid, mode: "filesystem", write: with(filesystemCredential(), func(w *model.ServiceCredentialWrite) { w.CanonicalID = &badCanonicalID })},
		{reason: model.ServiceCredentialDestinationInvalid, mode: "confidential", write: with(confidentialCredential("next-client", submittedSecret), func(w *model.ServiceCredentialWrite) { w.IssuerURI = &other })},
		{reason: model.ServiceCredentialFlavorNotAccepted, mode: "google", write: with(googleCredential("next-client", "/token"), func(w *model.ServiceCredentialWrite) { w.Flavor = &google })},
		{reason: model.ServiceCredentialCIMDKeyUnavailable, mode: "confidential", write: hostedCredential(model.TokenEndpointAuthMethodPrivateKeyJWT), setup: func(f *credentialSourceFixture) {
			f.service.WithCIMDKeyReadiness(unusableCIMDKey{err: ports.ErrCIMDPublicKeyUnavailable})
		}},
		{reason: model.ServiceCredentialSessionsExist, mode: "confidential", write: confidentialCredential("next-client", submittedSecret), setup: func(f *credentialSourceFixture) {
			f.repo.writeErr = storage.NewStorageError("fake", storage.ErrorKindConflict, storage.ErrIssuerChangeHasSessions, "sessions exist")
		}},
	} {
		t.Run(string(test.reason), func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			stored := createInMode(t, fixture, test.mode)
			if test.setup != nil {
				test.setup(fixture)
			}
			before := persistedCredentialSource(t, fixture, stored.ID)

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, test.write, before.Version+5*boolVersion(test.reason != model.ServiceCredentialSessionsExist))

			assertCredentialRejection(t, err, test.reason)
			assert.Equal(t, before, persistedCredentialSource(t, fixture, before.ID))
			assert.NotContains(t, err.Error(), submittedSecret)
			records := fixture.events(t, credentialRejectedEvent)
			require.Len(t, records, 1)
			assert.Equal(t, "WARN", records[0]["level"])
			assert.Equal(t, string(test.reason), records[0]["reason"])
			assert.Equal(t, "credential_write", records[0]["operation"])
			assert.Equal(t, before.ID.String(), records[0]["service_id"])
			assert.Contains(t, records[0], "operator_principal")
			assert.NotContains(t, records[0], "credential")
			assert.Empty(t, fixture.events(t, credentialChangedEvent))
			hosted := fixture.events(t, "service.thirdparty.cimd_confidential_service_update_rejected")
			assert.Len(t, hosted, int(boolVersion(test.reason == model.ServiceCredentialCIMDKeyUnavailable)))
			for _, value := range []string{submittedSecret, "REDACTED", badCanonicalID, "inline-secret"} {
				assert.NotContains(t, fixture.logs.String(), value)
			}
		})
	}
}

// boolVersion is 1 for true. A refusal of the request wins over a stale version.
func boolVersion(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func TestCredentialWriteWithoutARecord(t *testing.T) {
	t.Run("missing service", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, id.NewServiceID(), credentialFor("public"), 1)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		assert.Empty(t, fixture.logs.String())
	})

	t.Run("stale version", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("confidential"), before.Version+1)
		require.ErrorIs(t, err, storage.ErrProviderVersionStale)
		assert.Zero(t, fixture.repo.credentials+fixture.crypto.encryptCalls)
		assertCredentialSourceUnchanged(t, fixture, before)
		assert.Empty(t, fixture.logs.String())
	})

	t.Run("lost race", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		fixture.repo.afterGet = func() { fixture.repo.rows[before.ID].Version++ }
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("confidential"), before.Version)
		require.ErrorIs(t, err, storage.ErrProviderVersionStale)
		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, before.Secret, after.Secret)
		assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
	})

	t.Run("encryption failure", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "filesystem")
		fixture.crypto.encryptErr = errors.New("encryption unavailable")
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("confidential"), before.Version)
		require.ErrorIs(t, err, fixture.crypto.encryptErr)
		assertCredentialSourceUnchanged(t, fixture, before)
		assert.Zero(t, fixture.repo.credentials)
		assert.Len(t, fixture.events(t, "service.thirdparty.secret_encrypt_failed"), 1)
		assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
		assert.NotContains(t, fixture.logs.String(), submittedSecret)
	})

	t.Run("storage failure", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		fixture.repo.writeErr = storage.NewStorageError("fake", storage.ErrorKindConnection, errors.New("dial tcp: detail"), "down")
		_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, credentialFor("public"), before.Version)
		require.ErrorIs(t, err, fixture.repo.writeErr)
		assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
		assert.NotContains(t, fixture.logs.String(), "detail")
		var record map[string]any
		require.NoError(t, json.Unmarshal(fixture.logs.Bytes(), &record), "the failure has exactly one record")
		assert.Equal(t, "storage_connection", record["error_kind"])
	})
}

// US6: configuration writes and credential writes do not undo each other.
func TestConfigurationAndCredentialWritesKeepEachOther(t *testing.T) {
	ctx := context.Background()

	t.Run("a configuration write built before a rotation keeps the rotated credential", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		built := configurationOf(before)
		built.DisplayName = "Rollout"
		echo := model.ServiceCredentialEcho{ClientID: &before.ClientID}
		rotated, err := fixture.service.ReplaceCredential(ctx, testOperator, before.ID, confidentialCredential(before.ClientID, "rotated-secret"), before.Version)
		require.NoError(t, err)

		withResources := configurationOf(before)
		withResources.ProtectedResources = []string{"https://api.example/replacement"}
		require.ErrorIs(t, fixture.service.UpdateConfiguration(ctx, withResources, echo, &before.Version), storage.ErrProviderVersionStale)

		require.NoError(t, fixture.service.UpdateConfiguration(ctx, built, echo, nil))
		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, "Rollout", after.DisplayName)
		assertCredentialKept(t, rotated, after)
	})

	t.Run("a configuration write built before a mode change is a conflict", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		read := before.CredentialMetadata()
		_, err := fixture.service.ReplaceCredential(ctx, testOperator, before.ID, publicCredential(before.ClientID), before.Version)
		require.NoError(t, err)
		err = fixture.service.UpdateConfiguration(ctx, configurationOf(before), model.ServiceCredentialEcho{TokenEndpointAuthMethod: &read.TokenEndpointAuthMethod}, nil)
		assertCredentialSourceConflict(t, err)
	})

	t.Run("a credential write after a configuration write needs the current version and keeps the scopes", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		rollout := configurationOf(before)
		rollout.Scopes = []model.OAuthScope{{ScopeValue: "read:v2", Description: "Read access"}}
		require.NoError(t, fixture.service.UpdateConfiguration(ctx, rollout, model.ServiceCredentialEcho{}, nil))

		_, err := fixture.service.ReplaceCredential(ctx, testOperator, before.ID, credentialFor("confidential"), before.Version)
		require.ErrorIs(t, err, storage.ErrProviderVersionStale)
		replaced, err := fixture.service.ReplaceCredential(ctx, testOperator, before.ID, credentialFor("confidential"), rollout.Version)
		require.NoError(t, err)
		assert.Equal(t, rollout.Scopes, replaced.Scopes)
	})

	t.Run("an unversioned configuration write that loses a race is refused", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		fixture.repo.afterGet = func() {
			_, err := fixture.service.ReplaceCredential(ctx, testOperator, before.ID, filesystemCredential(), before.Version)
			require.NoError(t, err)
		}
		err := fixture.service.UpdateConfiguration(ctx, configurationOf(before), model.ServiceCredentialEcho{}, nil)
		require.ErrorIs(t, err, storage.ErrProviderVersionStale)
		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, model.CredentialSourceFilesystem, after.CredentialSource)
		assert.True(t, after.Secret.IsAbsent())
	})
}
