package fixtures

// AdminCapability describes one capability of an Admin API 4.0.0 capability-group request
// that needs Scopes on one service. ServiceID is a service UUID or canonical ID.
type AdminCapability struct {
	CanonicalID string
	ServiceID   string
	Scopes      []string
	ReadOnly    bool
}

// AdminCapabilityGroupBody returns an Admin API 4.0.0 capability-group request body.
func AdminCapabilityGroupBody(name string, capabilities ...AdminCapability) map[string]any {
	entries := make([]map[string]any, len(capabilities))
	for i, capability := range capabilities {
		scopes := capability.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		entries[i] = map[string]any{
			"canonical_id": capability.CanonicalID,
			"name":         capability.CanonicalID,
			"description":  "Capability " + capability.CanonicalID,
			"read_only":    capability.ReadOnly,
			"service_scopes": []map[string]any{{
				"service_id": capability.ServiceID,
				"scopes":     scopes,
			}},
		}
	}
	return map[string]any{
		"name":         name,
		"description":  "Capabilities of " + name,
		"capabilities": entries,
	}
}

// AdminCapabilityEntries returns permission-set `capabilities` entries that give each
// capability, a UUID or canonical ID, the requirement type.
func AdminCapabilityEntries(requirementType string, capabilityIDs ...string) []map[string]any {
	entries := make([]map[string]any, len(capabilityIDs))
	for i, capabilityID := range capabilityIDs {
		entries[i] = map[string]any{"capability_id": capabilityID, "requirement_type": requirementType}
	}
	return entries
}
