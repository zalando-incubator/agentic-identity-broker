package domainevent

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferencesDisplayNameLimit(t *testing.T) {
	const short = "Calendar"
	boundary := strings.Repeat("a", 253) + "é"
	beforeRune := strings.Repeat("a", 254)
	for _, tc := range []struct{ name, input, want string }{
		{"short", short, short},
		{"exactly 255 bytes", boundary, boundary},
		{"full rune before cutoff", boundary + "suffix", boundary},
		{"rune crosses cutoff", beforeRune + "€", beforeRune},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentID := id.NewAgentID()
			refs := NewReferences([]Reference{AgentReference(agentID, tc.input)})
			assert.Equal(t, []map[string]string{
				{"type": "agent", "id": agentID.String(), "display_name": tc.want},
			}, refs.LogValue().Any())
		})
	}
}

func TestReferencesSortDeduplicateAndLimit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		unique    int
		truncated bool
	}{
		{"duplicates do not count toward limit", 64, false},
		{"more than 64 distinct references", 65, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sharedID id.ServiceID
			sharedID[15] = 1
			var agentID id.AgentID
			agentID[15] = sharedID[15]
			refList := make([]Reference, 0, tc.unique+1)
			for i := tc.unique - 1; i >= 1; i-- {
				var serviceID id.ServiceID
				serviceID[15] = byte(i)
				refList = append(refList, ServiceReference(serviceID, "Calendar"))
			}
			refList = append(refList, AgentReference(agentID, "Travel Assistant"), ServiceReference(sharedID, "Ignored duplicate"))
			attrs := NewReferences(refList).AppendAttrs(nil)
			require.NotEmpty(t, attrs)
			assert.Equal(t, "references", attrs[0].Key)
			want := []map[string]string{{"type": "agent", "id": agentID.String(), "display_name": "Travel Assistant"}}
			for i := range 63 {
				var serviceID id.ServiceID
				serviceID[15] = byte(i + 1)
				want = append(want, map[string]string{"type": "service", "id": serviceID.String(), "display_name": "Calendar"})
			}
			assert.Equal(t, want, attrs[0].Value.Resolve().Any())
			if tc.truncated {
				assert.Equal(t, []slog.Attr{slog.Bool("references_truncated", true)}, attrs[1:])
			} else {
				assert.Empty(t, attrs[1:])
			}
		})
	}
}

func TestReferencesEmptyOmitsAttributes(t *testing.T) {
	assert.Empty(t, NewReferences(nil).AppendAttrs(nil))
	existing := []slog.Attr{slog.String("event", "consent.grant.revoked")}
	assert.Equal(t, existing, NewReferences(nil).AppendAttrs(existing))
}
