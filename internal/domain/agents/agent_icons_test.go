package agents

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	agentIconSource      = `<svg xmlns="http://www.w3.org/2000/svg"><title>研究</title></svg>`
	agentIconReplacement = " <svg xmlns=\"http://www.w3.org/2000/svg\">\n<title>研究</title></svg>\n"
)

type agentIconTransition struct {
	name    string
	stored  *string
	desired *string
	present bool
	want    *string
	changed bool
}

func agentIconTransitions() []agentIconTransition {
	return []agentIconTransition{
		{name: "omit absent"},
		{name: "omit stored", stored: ptr.To(agentIconSource), want: ptr.To(agentIconSource)},
		{name: "null absent", present: true},
		{name: "null stored", stored: ptr.To(agentIconSource), present: true, changed: true},
		{name: "value absent", desired: ptr.To(agentIconSource), present: true, want: ptr.To(agentIconSource), changed: true},
		{name: "same value separate pointer", stored: ptr.To(agentIconSource), desired: ptr.To(agentIconSource), present: true, want: ptr.To(agentIconSource)},
		{name: "exact source replacement", stored: ptr.To(agentIconSource), desired: ptr.To(agentIconReplacement), present: true, want: ptr.To(agentIconReplacement), changed: true},
	}
}

func TestAgentIconCreate(t *testing.T) {
	for _, tc := range []struct {
		name string
		icon *string
	}{
		{name: "omitted"},
		{name: "null"},
		{name: "value", icon: ptr.To(agentIconSource)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			writes := 0
			repo.createFn = func(_ context.Context, agent *storage.Agent) error {
				writes++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			agent := desiredAgent()
			agent.IconSVG = tc.icon
			definition := agent.Copy()
			require.NoError(t, newTestService(repo, false).Create(context.Background(), agent))
			assert.Equal(t, 1, writes)
			assert.False(t, agent.ID.IsZero())
			assert.Equal(t, tc.icon, agent.IconSVG)
			definition.ID = agent.ID
			assert.Equal(t, definition, agent)
			stored, err := repo.Get(context.Background(), agent.ID)
			require.NoError(t, err)
			assert.Equal(t, agent, stored)
		})
	}
}

func TestAgentIconIDUpdate(t *testing.T) {
	for _, tc := range agentIconTransitions() {
		t.Run(tc.name, func(t *testing.T) {
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.IconSVG = tc.stored
			existing.CreatedAt = time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.UTC)
			existing.UpdatedAt = existing.CreatedAt.Add(time.Hour)
			original := existing.Copy()
			repo := newMockAgentRepo()
			repo.agents[existing.ID] = existing.Copy()
			writes := 0
			repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
				writes++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			for range 2 {
				desired := original.Copy()
				desired.IconSVG = tc.desired
				desired.ID = id.AgentID{}
				desired.CreatedAt = time.Time{}
				// ID PUT supplies the request timestamp even for an otherwise identical definition.
				desired.UpdatedAt = time.Now().UTC()
				requestTime := desired.UpdatedAt
				require.NoError(t, svc.Update(context.Background(), existing.ID, desired, UpdateInput{IconSVGPresent: tc.present}))
				want := original.Copy()
				want.IconSVG = tc.want
				want.UpdatedAt = requestTime
				assert.Equal(t, want, desired)
				stored, err := repo.Get(context.Background(), existing.ID)
				require.NoError(t, err)
				assert.Equal(t, want, stored)
				assert.True(t, desired.UpdatedAt.After(original.UpdatedAt))
			}
			assert.Equal(t, 2, writes, "ID PUT must write even for an identical effective definition")
			assert.Equal(t, 2, strings.Count(logs.String(), `"event":"agents.agent.updated"`))
			assert.Equal(t, original, existing)
		})
	}
}

func invalidAgentIcons() []struct{ name, source, message string } {
	const root = `<svg xmlns="http://www.w3.org/2000/svg"`
	const size = "icon_svg must contain 1 to 65536 UTF-8 bytes"
	const document = "icon_svg must be a well-formed SVG document"
	const content = "icon_svg contains prohibited content"
	return []struct{ name, source, message string }{
		{"empty", "", size}, {"whitespace", " \n\t", document},
		{"oversized ASCII", root + ">" + strings.Repeat("x", 65536) + "</svg>", size},
		{"oversized multibyte", root + ">" + strings.Repeat("星", 22000) + "</svg>", size},
		{"URL", "https://example.invalid/ICON_SENTINEL.svg", document},
		{"path", "/icons/ICON_SENTINEL.svg", document},
		{"data URI", "data:image/svg+xml,ICON_SENTINEL", document},
		{"missing namespace", "<svg/>", document},
		{"wrong namespace", `<svg xmlns="urn:wrong"/>`, document},
		{"wrong root", `<g xmlns="http://www.w3.org/2000/svg"/>`, document},
		{"malformed XML", root + "><g></svg>", document},
		{"two roots", root + "/>" + root + "/>", document},
		{"trailing text", root + "/>ICON_SENTINEL", document},
		{"unknown entity", root + "><text>&unknown;</text></svg>", document},
		{"NUL comment", root + "><!--\x00--></svg>", document},
		{"duplicate attributes", root + ` width="8" width="9"/>`, document},
		{"undeclared prefix", root + "><missing:g/></svg>", document},
		{"script", root + "><script>ICON_SENTINEL</script></svg>", content},
		{"foreign script", root + ` xmlns:x="urn:foreign"><x:ScRiPt/></svg>`, content},
		{"hyperlink", root + `><a href="#ICON_SENTINEL"/></svg>`, content},
		{"foreign object", root + "><FOREIGNobject/></svg>", content},
		{"event", root + ` onload="ICON_SENTINEL"/>`, content},
		{"namespaced event", root + ` xmlns:x="urn:foreign"><g x:ONLOAD="ICON_SENTINEL"/></svg>`, content},
		{"script URL", root + `><image href="javascript:ICON_SENTINEL"/></svg>`, content},
		{"encoded script URL", root + `><image href="&#x6a;AvA&#x09;sCrIpT&#x3a;ICON_SENTINEL"/></svg>`, content},
		{"vbscript", root + `><image href=" &#x0a;VbScRiPt :ICON_SENTINEL"/></svg>`, content},
		{"internal subset", "<!DOCTYPE svg []>" + root + "/>", content},
		{"entity declaration", `<!DOCTYPE svg [<!ENTITY art "ICON_SENTINEL">]>` + root + "/>", content},
		{"external entity", `<!DOCTYPE svg [<!ENTITY art SYSTEM "https://example.invalid/ICON_SENTINEL">]>` + root + "/>", content},
		{"duplicate doctype", "<!DOCTYPE svg><!DOCTYPE svg>" + root + "/>", content},
		{"doctype inside", root + "><!DOCTYPE svg></svg>", content},
		{"doctype after", root + "/><!DOCTYPE svg>", content},
		{"wrong doctype", "<!DOCTYPE html>" + root + "/>", content},
		{"invalid doctype tail", "<!DOCTYPE svg garbage>" + root + "/>", content},
		{"invalid system doctype", "<!DOCTYPE svg SYSTEM>" + root + "/>", content},
		{"invalid public doctype", `<!DOCTYPE svg PUBLIC "identifier">` + root + "/>", content},
		{"processing instruction", `<?xml-stylesheet href="ICON_SENTINEL"?>` + root + "/>", content},
		{"nonUTF8 declaration", `<?xml version="1.0" encoding="ISO-8859-1"?>` + root + "/>", document},
	}
}

func TestAgentIconInvalidWritesNeverPersist(t *testing.T) {
	for _, branch := range []string{"create", "update", "reconcile create", "reconcile update"} {
		for _, tc := range invalidAgentIcons() {
			t.Run(branch+"/"+tc.name, func(t *testing.T) {
				repo := newMockAgentRepo()
				existing := desiredAgent()
				existing.ID, existing.ExternalID, existing.IconSVG = id.NewAgentID(), ptr.To(id.ExternalID("registry")), ptr.To(agentIconSource)
				existing.CreatedAt = time.Date(2026, 1, 1, 0, 0, 0, 123, time.UTC)
				existing.UpdatedAt = existing.CreatedAt.Add(time.Hour)
				repo.agents[existing.ID] = existing.Copy()
				repo.listByExternalIDFn = func(_ context.Context, key id.ExternalID) ([]*storage.Agent, error) {
					if key == "registry" {
						return []*storage.Agent{existing.Copy()}, nil
					}
					return nil, nil
				}
				repo.createFn = func(context.Context, *storage.Agent) error {
					t.Error("invalid icon reached Create")
					return assert.AnError
				}
				repo.updateFn = func(context.Context, *storage.Agent) error {
					t.Error("invalid icon reached Update")
					return assert.AnError
				}
				desired := desiredAgent()
				desired.DisplayName, desired.Description, desired.IconSVG = "must not change", "rejected definition", ptr.To(tc.source)
				svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.DiscardHandler), false, nil)
				var err error
				switch branch {
				case "create":
					err = svc.Create(context.Background(), desired)
				case "update":
					err = svc.Update(context.Background(), existing.ID, desired, UpdateInput{IconSVGPresent: true})
				default:
					key := id.ExternalID("registry")
					if branch == "reconcile create" {
						key = "new-registry"
					}
					result, _, reconcileErr := svc.ReconcileByExternalID(context.Background(), key, desired, ReconcileInput{IconSVGPresent: true})
					assert.Nil(t, result)
					err = reconcileErr
				}
				var validation *storage.StorageError
				require.ErrorAs(t, err, &validation)
				assert.Equal(t, storage.ErrorKindValidation, validation.Kind)
				assert.Equal(t, tc.message, validation.Message)
				assert.NotContains(t, err.Error(), "ICON_SENTINEL")
				require.Len(t, repo.agents, 1)
				assert.Equal(t, existing, repo.agents[existing.ID], "entire persisted definition and times must survive refusal")
			})
		}
	}
}
