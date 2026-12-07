package domainevent

import (
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const (
	maxReferences       = 64
	maxDisplayNameBytes = 255
)

type referenceType string

const (
	agentReference         referenceType = "agent"
	permissionSetReference referenceType = "permission_set"
	serviceReference       referenceType = "service"
)

// Reference identifies a related object and its operator-defined name.
type Reference struct {
	kind        referenceType
	id          string
	displayName string
}

func AgentReference(agentID id.AgentID, displayName string) Reference {
	return Reference{agentReference, agentID.String(), displayName}
}

func PermissionSetReference(permissionSetID id.PermissionSetID, name string) Reference {
	return Reference{permissionSetReference, permissionSetID.String(), name}
}

func ServiceReference(serviceID id.ServiceID, displayName string) Reference {
	return Reference{serviceReference, serviceID.String(), displayName}
}

// References is the bounded, structured snapshot shared by all log sinks.
type References struct {
	entries   []map[string]string
	truncated bool
}

// NewReferences sorts refs in place and keeps the first name for each type and ID.
func NewReferences(refs []Reference) References {
	slices.SortStableFunc(refs, func(a, b Reference) int {
		if a.kind != b.kind {
			return strings.Compare(string(a.kind), string(b.kind))
		}
		return strings.Compare(a.id, b.id)
	})
	refs = slices.CompactFunc(refs, func(a, b Reference) bool {
		return a.kind == b.kind && a.id == b.id
	})
	result := References{truncated: len(refs) > maxReferences}
	refs = refs[:min(len(refs), maxReferences)]
	result.entries = make([]map[string]string, len(refs))
	for i, ref := range refs {
		name := ref.displayName
		end := min(len(name), maxDisplayNameBytes)
		for end > 0 && end < len(name) && !utf8.RuneStart(name[end]) {
			end--
		}
		result.entries[i] = map[string]string{
			"type": string(ref.kind), "id": ref.id, "display_name": name[:end],
		}
	}
	return result
}

func (r References) LogValue() slog.Value { return slog.AnyValue(r.entries) }

// AppendAttrs adds the canonical reference attributes to an audit record.
func (r References) AppendAttrs(attrs []slog.Attr) []slog.Attr {
	if len(r.entries) != 0 {
		attrs = append(attrs, slog.Any("references", r))
	}
	if r.truncated {
		attrs = append(attrs, slog.Bool("references_truncated", true))
	}
	return attrs
}
