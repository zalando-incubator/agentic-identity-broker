package domainevent

import (
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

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

var referenceTypes = map[referenceType]struct{}{
	agentReference:         {},
	permissionSetReference: {},
	serviceReference:       {},
}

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

// StoredReferences reads the references of a stored document. It keeps, in stored order, each
// element whose type, id and display_name have the form that NewReferences writes, drops any
// other element, and returns at most as many elements as NewReferences keeps. It copies only
// those three members, so a member that a later writer adds is not returned and does not drop
// the reference.
func StoredReferences(stored any) []map[string]string {
	elements, ok := stored.([]any)
	if !ok {
		return nil
	}
	var references []map[string]string
	for _, element := range elements {
		if len(references) == maxReferences {
			break
		}
		if reference, ok := storedReference(element); ok {
			references = append(references, reference)
		}
	}
	return references
}

func storedReference(stored any) (map[string]string, bool) {
	object, ok := stored.(map[string]any)
	if !ok {
		return nil, false
	}
	kind, ok := object["type"].(string)
	if !ok {
		return nil, false
	}
	if _, known := referenceTypes[referenceType(kind)]; !known {
		return nil, false
	}
	referenceID, ok := object["id"].(string)
	if !ok {
		return nil, false
	}
	// The writer stores the canonical lowercase form of a typed ID.
	if parsed, err := uuid.Parse(referenceID); err != nil || parsed.String() != referenceID {
		return nil, false
	}
	displayName, ok := object["display_name"].(string)
	if !ok || len(displayName) > maxDisplayNameBytes || !utf8.ValidString(displayName) {
		return nil, false
	}
	return map[string]string{"type": kind, "id": referenceID, "display_name": displayName}, true
}
