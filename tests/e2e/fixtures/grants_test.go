package fixtures

import (
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGrantFixturesUseUTCTimestamps(t *testing.T) {
	origLocal := time.Local
	time.Local = time.FixedZone("UTC-5", -5*3600)
	t.Cleanup(func() { time.Local = origLocal })

	agentID := id.NewAgentID().String()
	serviceID := PlaceholderServiceID.String()

	cases := []struct {
		name           string
		validUntilWant bool
		build          func() *time.Time
		timestamps     func() (time.Time, time.Time)
	}{
		{
			name:           "ActiveGrant",
			validUntilWant: true,
			build: func() *time.Time {
				return ActiveGrant("user@example.com", agentID, serviceID, []string{"read"}).ValidUntil
			},
			timestamps: func() (time.Time, time.Time) {
				g := ActiveGrant("user@example.com", agentID, serviceID, []string{"read"})
				return g.CreatedAt, g.UpdatedAt
			},
		},
		{
			name:           "ExpiredGrant",
			validUntilWant: true,
			build: func() *time.Time {
				return ExpiredGrant("user@example.com", agentID, serviceID, []string{"read"}).ValidUntil
			},
			timestamps: func() (time.Time, time.Time) {
				g := ExpiredGrant("user@example.com", agentID, serviceID, []string{"read"})
				return g.CreatedAt, g.UpdatedAt
			},
		},
		{
			name:           "GrantExpiringIn",
			validUntilWant: true,
			build: func() *time.Time {
				return GrantExpiringIn("user@example.com", agentID, serviceID, []string{"read"}, 30*time.Minute).ValidUntil
			},
			timestamps: func() (time.Time, time.Time) {
				g := GrantExpiringIn("user@example.com", agentID, serviceID, []string{"read"}, 30*time.Minute)
				return g.CreatedAt, g.UpdatedAt
			},
		},
		{
			name:           "IndefiniteGrant",
			validUntilWant: false,
			build: func() *time.Time {
				return IndefiniteGrant("user@example.com", agentID, serviceID, []string{"read"}).ValidUntil
			},
			timestamps: func() (time.Time, time.Time) {
				g := IndefiniteGrant("user@example.com", agentID, serviceID, []string{"read"})
				return g.CreatedAt, g.UpdatedAt
			},
		},
		{
			name:           "GrantWithMultipleServices",
			validUntilWant: true,
			build:          func() *time.Time { return GrantWithMultipleServices("user@example.com", agentID).ValidUntil },
			timestamps: func() (time.Time, time.Time) {
				g := GrantWithMultipleServices("user@example.com", agentID)
				return g.CreatedAt, g.UpdatedAt
			},
		},
		{
			name:           "GrantWithService",
			validUntilWant: true,
			build: func() *time.Time {
				return GrantWithService("user@example.com", agentID, serviceID, []string{"read"}).ValidUntil
			},
			timestamps: func() (time.Time, time.Time) {
				g := GrantWithService("user@example.com", agentID, serviceID, []string{"read"})
				return g.CreatedAt, g.UpdatedAt
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			validUntil := tc.build()
			if tc.validUntilWant {
				require.NotNil(t, validUntil)
				assert.Equal(t, time.UTC, validUntil.Location())
			} else {
				assert.Nil(t, validUntil)
			}
			createdAt, updatedAt := tc.timestamps()
			assert.Equal(t, time.UTC, createdAt.Location())
			assert.Equal(t, time.UTC, updatedAt.Location())
		})
	}
}
