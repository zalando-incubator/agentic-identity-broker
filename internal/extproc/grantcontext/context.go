package grantcontext

import (
	"encoding/json"
	"errors"
	"time"
)

var errInvalidContext = errors.New("permit context violates the documented shape")

// Wire types decode the permit context. Unknown members are ignored at every level and
// never copied. Pointers and raw optional members distinguish absent, null and empty values.
type wireContext struct {
	SubjectCategory *string `json:"subject_category"`
	Subject         *struct {
		ID *string `json:"id"`
	} `json:"subject"`
	Agent          *wireEntity           `json:"agent"`
	Resource       *wireResource         `json:"resource"`
	Grant          *wireGrant            `json:"grant"`
	PermissionSets *[]*wirePermissionSet `json:"permission_sets"`
	// GrantedCapabilities is required: a permit from a broker without it fails closed.
	GrantedCapabilities *[]*wireCapability `json:"granted_capabilities"`
}

type wireCapability struct {
	ID          *string `json:"id"`
	CanonicalID *string `json:"canonical_id"`
}

type wireEntity struct {
	ID          *string         `json:"id"`
	CanonicalID json.RawMessage `json:"canonical_id"`
}

type wireResource struct {
	ServiceID   *string         `json:"service_id"`
	CanonicalID json.RawMessage `json:"canonical_id"`
	ResourceURI *string         `json:"resource_uri"`
	Scopes      *[]*string      `json:"scopes"`
}

type wireGrant struct {
	ID         *string         `json:"id"`
	Version    *int64          `json:"version"`
	UpdatedAt  *string         `json:"updated_at"`
	ValidUntil json.RawMessage `json:"valid_until"`
}

type wirePermissionSet struct {
	ID          *string         `json:"id"`
	CanonicalID json.RawMessage `json:"canonical_id"`
	Services    *[]*wireService `json:"services"`
}

type wireService struct {
	ID          *string         `json:"id"`
	CanonicalID json.RawMessage `json:"canonical_id"`
	Scopes      *[]*string      `json:"scopes"`
}

func parsePermitContext(raw json.RawMessage) (Context, error) {
	if len(raw) == 0 {
		return Context{}, errInvalidContext
	}
	var wire *wireContext
	if err := json.Unmarshal(raw, &wire); err != nil || wire == nil {
		return Context{}, errInvalidContext
	}
	if wire.Agent == nil || wire.Resource == nil || wire.Grant == nil || wire.PermissionSets == nil || wire.GrantedCapabilities == nil {
		return Context{}, errInvalidContext
	}
	category := ""
	if wire.SubjectCategory != nil {
		category = *wire.SubjectCategory
		if category != SubjectCategoryHuman && category != SubjectCategoryAgent {
			return Context{}, errInvalidContext
		}
	}
	result := Context{SubjectCategory: category}
	if category == SubjectCategoryAgent {
		// An agent permit names the agent as agent.id and no subject, so no principal reaches
		// the policy input; its grant revision is (grant.id, grant.version).
		if wire.Subject != nil || wire.Grant.Version == nil || *wire.Grant.Version < 1 {
			return Context{}, errInvalidContext
		}
		result.Grant.Version = *wire.Grant.Version
	} else {
		if wire.Subject == nil {
			return Context{}, errInvalidContext
		}
		principal, ok := required(wire.Subject.ID)
		if !ok {
			return Context{}, errInvalidContext
		}
		result.Principal = principal
	}
	var ok bool

	if result.Agent, ok = entity(wire.Agent.ID, wire.Agent.CanonicalID); !ok {
		return Context{}, errInvalidContext
	}

	resourceRef, ok := entity(wire.Resource.ServiceID, wire.Resource.CanonicalID)
	if !ok {
		return Context{}, errInvalidContext
	}
	resourceURI, ok := required(wire.Resource.ResourceURI)
	if !ok {
		return Context{}, errInvalidContext
	}
	resourceScopes, ok := scopeStrings(wire.Resource.Scopes)
	if !ok {
		return Context{}, errInvalidContext
	}
	result.Resource = Resource{ServiceID: resourceRef.ID, CanonicalID: resourceRef.CanonicalID, ResourceURI: resourceURI,
		Scopes: resourceScopes}

	grantID, ok := required(wire.Grant.ID)
	if !ok {
		return Context{}, errInvalidContext
	}
	updatedAt, ok := required(wire.Grant.UpdatedAt)
	if !ok || !isRFC3339(updatedAt) {
		return Context{}, errInvalidContext
	}
	validUntil, ok := optional(wire.Grant.ValidUntil)
	if !ok || (validUntil != "" && !isRFC3339(validUntil)) {
		return Context{}, errInvalidContext
	}
	result.Grant = Grant{ID: grantID, UpdatedAt: updatedAt, ValidUntil: validUntil, Version: result.Grant.Version}

	if len(*wire.PermissionSets) == 0 {
		return Context{}, errInvalidContext
	}
	result.PermissionSets = make([]PermissionSet, 0, len(*wire.PermissionSets))
	for _, wirePS := range *wire.PermissionSets {
		if wirePS == nil || wirePS.Services == nil {
			return Context{}, errInvalidContext
		}
		ref, ok := entity(wirePS.ID, wirePS.CanonicalID)
		if !ok {
			return Context{}, errInvalidContext
		}
		ps := PermissionSet{ID: ref.ID, CanonicalID: ref.CanonicalID, Services: make([]Service, 0, len(*wirePS.Services))}
		for _, wireSvc := range *wirePS.Services {
			if wireSvc == nil || wireSvc.Scopes == nil {
				return Context{}, errInvalidContext
			}
			svcRef, ok := entity(wireSvc.ID, wireSvc.CanonicalID)
			if !ok {
				return Context{}, errInvalidContext
			}
			scopes, ok := scopeStrings(wireSvc.Scopes)
			if !ok {
				return Context{}, errInvalidContext
			}
			ps.Services = append(ps.Services, Service{ID: svcRef.ID, CanonicalID: svcRef.CanonicalID, Scopes: scopes})
		}
		result.PermissionSets = append(result.PermissionSets, ps)
	}
	if result.GrantedCapabilities, ok = grantedCapabilities(*wire.GrantedCapabilities); !ok {
		return Context{}, errInvalidContext
	}
	return result, nil
}

// grantedCapabilities requires a non-empty list of references with a non-empty id and
// canonical_id, unique by both and sorted bytewise by canonical_id.
func grantedCapabilities(wire []*wireCapability) ([]EntityRef, bool) {
	if len(wire) == 0 {
		return nil, false
	}
	refs := make([]EntityRef, 0, len(wire))
	ids := make(map[string]bool, len(wire))
	for i, entry := range wire {
		if entry == nil {
			return nil, false
		}
		capabilityID, ok := required(entry.ID)
		if !ok {
			return nil, false
		}
		canonicalID, ok := required(entry.CanonicalID)
		if !ok || ids[capabilityID] {
			return nil, false
		}
		if i > 0 && canonicalID <= refs[i-1].CanonicalID {
			return nil, false
		}
		ids[capabilityID] = true
		refs = append(refs, EntityRef{ID: capabilityID, CanonicalID: canonicalID})
	}
	return refs, true
}

func scopeStrings(wire *[]*string) ([]string, bool) {
	if wire == nil {
		return nil, false
	}
	scopes := make([]string, 0, len(*wire))
	for _, scope := range *wire {
		if scope == nil {
			return nil, false
		}
		scopes = append(scopes, *scope)
	}
	return scopes, true
}

func entity(idValue *string, canonicalID json.RawMessage) (EntityRef, bool) {
	identifier, ok := required(idValue)
	if !ok {
		return EntityRef{}, false
	}
	canonical, ok := optional(canonicalID)
	if !ok {
		return EntityRef{}, false
	}
	return EntityRef{ID: identifier, CanonicalID: canonical}, true
}

func required(value *string) (string, bool) {
	if value == nil || *value == "" {
		return "", false
	}
	return *value, true
}

// optional accepts an absent member or a non-empty string; explicit null and "" contradict
// the contract.
func optional(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil || *value == "" {
		return "", false
	}
	return *value, true
}

func isRFC3339(value string) bool {
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}
