package pages

import (
	"encoding/json"
	"fmt"

	"github.com/mxschmitt/playwright-go"
)

type AgentIconSurface string

const (
	AgentIconOverview     AgentIconSurface = "delegations"
	AgentIconDetail       AgentIconSurface = "agent_detail"
	AgentIconApproval     AgentIconSurface = "approval_detail"
	AgentIconApprovalList AgentIconSurface = "approval_list"
)

type AgentIconImage struct {
	Source                  string `json:"source"`
	Decoded                 string `json:"decoded"`
	Alt                     string `json:"alt"`
	Complete                bool   `json:"complete"`
	NaturalWidth            int    `json:"naturalWidth"`
	Visible                 bool   `json:"visible"`
	HiddenFromAccessibility bool   `json:"hiddenFromAccessibility"`
	Focusable               bool   `json:"focusable"`
}

type AgentIconIdentity struct {
	NameVisible bool             `json:"nameVisible"`
	Initials    int              `json:"initials"`
	Images      []AgentIconImage `json:"images"`
	InlineArt   int              `json:"inlineArt"`
	Embeddings  int              `json:"embeddings"`
}

type AgentIconCIMDSummary struct {
	Text   string
	Images int
}

type AgentIconsPage struct{ *Page }

func NewAgentIconsPage(page playwright.Page, baseURL string) *AgentIconsPage {
	return &AgentIconsPage{Page: NewPage(page, baseURL)}
}

func (p *AgentIconsPage) identity(surface AgentIconSurface, name string) playwright.Locator {
	page := p.GetPlaywrightPage()
	switch surface {
	case AgentIconOverview:
		return page.GetByRole("button").Filter(playwright.LocatorFilterOptions{Has: page.GetByRole("heading", playwright.PageGetByRoleOptions{Name: name, Exact: playwright.Bool(true)})})
	case AgentIconDetail:
		return page.GetByTestId("agent-name-heading").Locator("xpath=ancestor::div[.//img or .//span[normalize-space(.)='" + name[:1] + "']][1]")
	case AgentIconApproval, AgentIconApprovalList:
		return page.GetByText(name, playwright.PageGetByTextOptions{Exact: playwright.Bool(true)}).Locator("xpath=../..")
	default:
		panic("unknown Agent icon surface: " + string(surface))
	}
}

func (p *AgentIconsPage) ReadIdentity(surface AgentIconSurface, name string) (AgentIconIdentity, error) {
	var result AgentIconIdentity
	root := p.identity(surface, name)
	if err := root.ScrollIntoViewIfNeeded(); err != nil {
		return result, err
	}
	value, err := root.Evaluate(`(root, name) => {
		const visible = el => { const r = el.getBoundingClientRect(); const s = getComputedStyle(el); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
		const nameNode = [...root.querySelectorAll('*')].find(el => el.textContent.trim() === name && !el.children.length);
		return {
			nameVisible: !!nameNode && visible(nameNode),
			initials: [...root.querySelectorAll('span')].filter(el => el.textContent === name[0].toUpperCase() && visible(el)).length,
			images: [...root.querySelectorAll('img')].map(img => {
				const source = img.getAttribute('src') ?? '';
				return { source, decoded: source.startsWith('data:image/svg+xml;charset=utf-8,') ? decodeURIComponent(source.slice(source.indexOf(',') + 1)) : '',
					alt: img.alt, complete: img.complete, naturalWidth: img.naturalWidth, visible: visible(img),
					hiddenFromAccessibility: !!img.closest('[aria-hidden="true"]'), focusable: img.tabIndex >= 0 };
			}),
			inlineArt: document.querySelectorAll('[id="agent-icon-artwork"]').length,
			embeddings: root.querySelectorAll('object,embed,iframe').length
		};
	}`, name)
	if err != nil {
		return result, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return result, err
	}
	err = json.Unmarshal(encoded, &result)
	return result, err
}

// Source fidelity and successful image decoding are deliberately separate observations.
func (p *AgentIconsPage) WaitForImage(surface AgentIconSurface, name string) error {
	return p.identity(surface, name).Locator("img").WaitForFunction(`img => img.complete && img.naturalWidth > 0 && !img.hidden`, nil)
}

// FailImage exercises the real onError path after a valid stored image decodes.
func (p *AgentIconsPage) FailImage(surface AgentIconSurface, name string) error {
	if err := p.WaitForImage(surface, name); err != nil {
		return err
	}
	return p.identity(surface, name).Locator("img").DispatchEvent("error", nil)
}

func (p *AgentIconsPage) KeyboardReach(action string) error {
	button := p.GetPlaywrightPage().GetByRole("button", playwright.PageGetByRoleOptions{Name: action, Exact: playwright.Bool(true)})
	if err := button.WaitFor(); err != nil {
		return err
	}
	for range 100 {
		if err := p.GetPlaywrightPage().Keyboard().Press("Tab"); err != nil {
			return err
		}
		bad, err := p.GetPlaywrightPage().Evaluate(`() => document.activeElement?.tagName === 'IMG' || !!document.activeElement?.closest('[id="agent-icon-artwork"]')`)
		if err != nil {
			return err
		}
		if bad == true {
			return fmt.Errorf("agent artwork received keyboard focus")
		}
		focused, err := button.Evaluate(`el => el === document.activeElement`, nil)
		if err != nil {
			return err
		}
		if focused == true {
			return nil
		}
	}
	return fmt.Errorf("keyboard could not reach %q", action)
}

func (p *AgentIconsPage) MandatoryPermissionAvailable(permission, service string) (bool, error) {
	card := p.GetPlaywrightPage().GetByTestId("permission-set-mandatory").Filter(playwright.LocatorFilterOptions{HasText: permission})
	if err := card.WaitFor(); err != nil {
		return false, err
	}
	return card.GetByLabel(service+" (required)", playwright.LocatorGetByLabelOptions{Exact: playwright.Bool(true)}).IsVisible()
}

func (p *AgentIconsPage) ReadCIMDSummary() (AgentIconCIMDSummary, error) {
	var result AgentIconCIMDSummary
	summary := p.GetPlaywrightPage().GetByText("wants to access").Locator("xpath=../..")
	if err := summary.WaitFor(); err != nil {
		return result, err
	}
	var err error
	result.Text, err = summary.InnerText()
	if err != nil {
		return result, err
	}
	result.Images, err = summary.Locator("img").Count()
	return result, err
}

func (p *AgentIconsPage) RememberDocument() error {
	_, err := p.GetPlaywrightPage().Evaluate(`() => { window.__agentIconDocument = document }`)
	return err
}

func (p *AgentIconsPage) DocumentPreserved() (bool, error) {
	value, err := p.GetPlaywrightPage().Evaluate(`() => window.__agentIconDocument === document`)
	return value == true, err
}

func (p *AgentIconsPage) ApprovalDecisionsAvailable() (bool, error) {
	for _, name := range []string{"Approve", "Deny"} {
		button := p.GetPlaywrightPage().GetByRole("button", playwright.PageGetByRoleOptions{Name: name, Exact: playwright.Bool(true)})
		enabled, err := button.IsEnabled()
		if err != nil || !enabled {
			return false, err
		}
	}
	return true, nil
}
