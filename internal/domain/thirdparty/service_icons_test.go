package thirdparty

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

func TestServiceIconRejectsBeforeSideEffects(t *testing.T) {
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			var logs bytes.Buffer
			serviceID := id.NewServiceID()
			repo := &functionFieldProviderRepository{getFn: func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
				stored := readyRefreshProvider(model.TokenEndpointAuthMethodClientSecretBasic)
				stored.ID = serviceID
				return stored, nil
			}}
			crypto := &functionFieldEncryption{}
			keys := &functionFieldBranchKeyManager{}
			svc := NewThirdpartyOAuth2ProviderService(repo, crypto, keys, nil, false, slog.New(slog.NewJSONHandler(&logs, nil)))
			entity := minimalValidEntity(serviceID, model.NewPlaintextSecret("SECRET_SENTINEL"))
			invalid := `<svg xmlns="http://www.w3.org/2000/svg" onload="SVG_SENTINEL"/>`
			entity.IconSVG, entity.IconSVGProvided = &invalid, true
			resource := "https://must-not-discover.invalid/resource"
			entity.Discovery.ResourceURL = &resource
			before := entity.Copy()
			var err error
			switch operation {
			case "create":
				err = svc.Create(context.Background(), entity)
			case "update":
				err = svc.WithScopedWriter(repo).UpdateConfiguration(context.Background(), entity, model.ServiceCredentialEcho{}, nil)
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), "icon_svg")
			if operation == "create" {
				assert.Equal(t, before, entity)
			}
			assert.NotContains(t, logs.String(), "SVG_SENTINEL")
			assert.NotContains(t, logs.String(), "SECRET_SENTINEL")
		})
	}
}

func TestServiceIconConfigurationWritePresence(t *testing.T) {
	original := `<svg xmlns="http://www.w3.org/2000/svg"><text>original 星</text></svg>`
	replacement := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>`
	for _, tc := range []struct {
		name     string
		source   *string
		provided bool
		want     *string
	}{
		{"omitted preserves", nil, false, &original},
		{"null clears", nil, true, nil},
		{"source replaces", &replacement, true, &replacement},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stored := storedManualProvider()
			stored.IconSVG = &original
			var written *model.ThirdpartyOAuth2ProviderEntity
			repo := &functionFieldProviderRepository{
				getFn: func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) { return stored, nil },
				updateConfigurationFn: func(_ context.Context, value *model.ThirdpartyOAuth2ProviderEntity, _ int64) error {
					written = value
					return nil
				},
			}
			svc := NewThirdpartyOAuth2ProviderService(repo, &functionFieldEncryption{}, &functionFieldBranchKeyManager{}, nil, false, slog.New(slog.DiscardHandler)).WithScopedWriter(repo)
			candidate := configurationOf(stored)
			candidate.IconSVG, candidate.IconSVGProvided = tc.source, tc.provided

			require.NoError(t, svc.UpdateConfiguration(context.Background(), candidate, model.ServiceCredentialEcho{}, nil))

			require.NotNil(t, written)
			assert.Equal(t, tc.want, written.IconSVG)
			assert.Equal(t, &original, stored.IconSVG, "a write must not mutate repository pointers")
		})
	}
}
