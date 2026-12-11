package storage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentIconValidation(t *testing.T) {
	const root = `<svg xmlns="http://www.w3.org/2000/svg"`
	const prefix = root + `><text>`
	const suffix = `</text></svg>`
	boundary := prefix + strings.Repeat("界", (65536-len(prefix)-len(suffix))/3) + strings.Repeat("x", (65536-len(prefix)-len(suffix))%3) + suffix
	const sizeError = "icon_svg must contain 1 to 65536 UTF-8 bytes"
	const documentError = "icon_svg must be a well-formed SVG document"
	const contentError = "icon_svg contains prohibited content"
	for _, tc := range []struct {
		name   string
		source *string
		err    string
	}{
		{name: "absent"},
		{name: "exact unicode source", source: ptr.To("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\r\n<!-- keep -->\n" + root + `><text>café 東京 &amp; 星</text></svg>` + "\n")},
		{name: "minimal", source: ptr.To(root + `/>`)},
		{name: "decoded UTF8 boundary", source: &boundary},
		{name: "one byte over", source: ptr.To(boundary + " "), err: sizeError},
		{name: "empty", source: ptr.To(""), err: sizeError},
		{name: "one byte", source: ptr.To("x"), err: documentError},
		{name: "whitespace", source: ptr.To(" \n\t"), err: documentError},
		{name: "invalid UTF8", source: ptr.To(root + ">\xff</svg>"), err: sizeError},
		{name: "URL", source: ptr.To("https://example.invalid/ICON_SENTINEL.svg"), err: documentError},
		{name: "path", source: ptr.To("/icons/ICON_SENTINEL.svg"), err: documentError},
		{name: "data URI", source: ptr.To("data:image/svg+xml,ICON_SENTINEL"), err: documentError},
		{name: "oversized multibyte", source: ptr.To(root + ">" + strings.Repeat("星", 22000) + "</svg>"), err: sizeError},
		{name: "wrong namespace", source: ptr.To(`<svg xmlns="urn:wrong"/>`), err: documentError},
		{name: "multiple roots", source: ptr.To(root + `/>` + root + `/>`), err: documentError},
		{name: "trailing text", source: ptr.To(root + `/>sentinel-source`), err: documentError},
		{name: "malformed XML", source: ptr.To(root + `><g></svg>`), err: documentError},
		{name: "script", source: ptr.To(root + `><script>sentinel-source</script></svg>`), err: contentError},
		{name: "event", source: ptr.To(root + ` onload="sentinel-source"/>`), err: contentError},
		{name: "foreign object", source: ptr.To(root + `><foreignObject/></svg>`), err: contentError},
		{name: "link", source: ptr.To(root + `><a href="#sentinel-source"/></svg>`), err: contentError},
		{name: "script URL", source: ptr.To(root + `><image href="javascript:sentinel-source"/></svg>`), err: contentError},
		{name: "internal subset", source: ptr.To(`<!DOCTYPE svg []>` + root + `/>`), err: contentError},
		{name: "external doctype", source: ptr.To(`<!DOCTYPE svg SYSTEM "https://example.invalid/svg.dtd">` + root + `/>`)},
		{name: "inert external image and CSS", source: ptr.To(root + `><style>@import url(https://example.invalid/style.css)</style><image href="https://example.invalid/a.png"/></svg>`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{
				ID: id.NewAgentID(), DisplayName: "Atlas", Description: "Research assistant", IconSVG: tc.source,
				PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeOptional}},
			}
			var before string
			if tc.source != nil {
				before = *tc.source
			}
			for _, validate := range []func() error{agent.ValidateForCreate, agent.Validate} {
				if tc.err == "" {
					require.NoError(t, validate())
				} else {
					require.EqualError(t, validate(), tc.err)
				}
			}
			if tc.source != nil {
				assert.Equal(t, []byte(before), []byte(*agent.IconSVG), "validation must preserve exact source")
			}
		})
	}
}

func TestAgentIconCopyAndJSONExclusion(t *testing.T) {
	for _, source := range []*string{nil, ptr.To("\r\n<svg xmlns=\"http://www.w3.org/2000/svg\"><text>sentinel-source café 星</text></svg>\n")} {
		t.Run(map[bool]string{true: "present", false: "absent"}[source != nil], func(t *testing.T) {
			agent := &Agent{ID: id.NewAgentID(), DisplayName: "Atlas", IconSVG: source}
			copy := agent.Copy()
			require.Equal(t, agent, copy)
			data, err := json.Marshal(agent)
			require.NoError(t, err)
			var object map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(data, &object))
			assert.NotContains(t, object, "icon_svg")
			assert.NotContains(t, object, "IconSVG")
			assert.NotContains(t, string(data), "sentinel-source")
			if source == nil {
				assert.Nil(t, copy.IconSVG)
				return
			}
			require.NotSame(t, agent.IconSVG, copy.IconSVG)
			original := *agent.IconSVG
			*copy.IconSVG = "copy mutation"
			assert.Equal(t, original, *agent.IconSVG)
			*agent.IconSVG = "original mutation"
			assert.Equal(t, "copy mutation", *copy.IconSVG)
		})
	}
	var absent *Agent
	assert.Nil(t, absent.Copy())
}
