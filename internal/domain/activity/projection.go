package activity

import "unicode/utf8"

const (
	maxReferences       = 64
	maxDisplayNameBytes = 255
)

// projection builds the attributes of an entry from the stored document of one event. It returns
// new values and copies only what the event's owner may see.
type projection func(stored map[string]any) map[string]any

// supportedEvents holds the events that this package can show to their owner.
var supportedEvents = map[string]projection{
	"consent.grant.revoked": projectGrantRevoked,
}

var referenceTypes = map[string]struct{}{
	"agent":          {},
	"permission_set": {},
	"service":        {},
}

func projectGrantRevoked(stored map[string]any) map[string]any {
	attributes := map[string]any{}
	for _, key := range []string{"agent_id", "grant_id"} {
		if value, ok := canonicalUUID(stored[key]); ok {
			attributes[key] = value
		}
	}
	if permissionSets, ok := projectPermissionSets(stored["granted_permission_sets"]); ok {
		attributes["granted_permission_sets"] = permissionSets
	}
	if references := projectReferences(stored["references"]); len(references) != 0 {
		attributes["references"] = references
	}
	return attributes
}

// projectPermissionSets keeps the identifier of each element. One malformed element rejects the
// list, because a partial list would misstate what the grant held.
func projectPermissionSets(stored any) ([]map[string]string, bool) {
	elements, ok := stored.([]any)
	if !ok {
		return nil, false
	}
	permissionSets := make([]map[string]string, 0, len(elements))
	for _, element := range elements {
		object, ok := element.(map[string]any)
		if !ok {
			return nil, false
		}
		permissionSetID, ok := canonicalUUID(object["permission_set_id"])
		if !ok {
			return nil, false
		}
		permissionSets = append(permissionSets, map[string]string{"permission_set_id": permissionSetID})
	}
	return permissionSets, true
}

func projectReferences(stored any) []map[string]string {
	elements, ok := stored.([]any)
	if !ok {
		return nil
	}
	var references []map[string]string
	for _, element := range elements {
		if len(references) == maxReferences {
			break
		}
		if reference, ok := projectReference(element); ok {
			references = append(references, reference)
		}
	}
	return references
}

func projectReference(stored any) (map[string]string, bool) {
	object, ok := stored.(map[string]any)
	if !ok || len(object) != 3 {
		return nil, false
	}
	kind, ok := object["type"].(string)
	if !ok {
		return nil, false
	}
	if _, supported := referenceTypes[kind]; !supported {
		return nil, false
	}
	referenceID, ok := canonicalUUID(object["id"])
	if !ok {
		return nil, false
	}
	displayName, ok := object["display_name"].(string)
	if !ok || len(displayName) > maxDisplayNameBytes || !utf8.ValidString(displayName) {
		return nil, false
	}
	return map[string]string{"type": kind, "id": referenceID, "display_name": displayName}, true
}

// canonicalUUID accepts only the form that the broker writes: 8-4-4-4-12 with lowercase
// hexadecimal digits.
func canonicalUUID(stored any) (string, bool) {
	value, ok := stored.(string)
	if !ok || len(value) != 36 {
		return "", false
	}
	for i := range len(value) {
		c := value[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return "", false
			}
		}
	}
	return value, true
}
