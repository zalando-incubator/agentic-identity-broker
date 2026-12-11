package pages

import (
	"context"
	"fmt"
	"strings"

	"github.com/mxschmitt/playwright-go"
)

const delegationDetailPath = "/delegations/%s"

// DelegationDetailPage is the delegation detail at /delegations/:agentId of an agent in the
// capabilities Consent Granularity (State E of
// specs/20261127-103502-consent-capability-narrowing): what the agent may do per set, what was
// not granted, connected accounts, Revoke All Access and Change permissions.
type DelegationDetailPage struct {
	*Page
}

// NewDelegationDetailPage creates a DelegationDetailPage.
func NewDelegationDetailPage(page playwright.Page, baseURL string) *DelegationDetailPage {
	return &DelegationDetailPage{Page: NewPage(page, baseURL)}
}

// NavigateToAgent opens the delegation detail of an agent and waits for its heading.
func (dp *DelegationDetailPage) NavigateToAgent(ctx context.Context, agentID string) error {
	if err := dp.Navigate(ctx, fmt.Sprintf(delegationDetailPath, agentID)); err != nil {
		return err
	}
	return dp.WaitForLoaded(ctx)
}

// WaitForLoaded waits until the delegation summary is shown.
func (dp *DelegationDetailPage) WaitForLoaded(_ context.Context) error {
	if err := dp.summary().WaitFor(); err != nil {
		return fmt.Errorf("delegation summary did not appear: %w", err)
	}
	return nil
}

func (dp *DelegationDetailPage) summary() playwright.Locator {
	return dp.page.GetByRole("region", playwright.PageGetByRoleOptions{Name: "What this agent may do", Exact: playwright.Bool(true)})
}

// AgentName returns the page heading.
func (dp *DelegationDetailPage) AgentName(_ context.Context) (string, error) {
	text, err := dp.page.GetByTestId("agent-name-heading").InnerText()
	return strings.TrimSpace(text), err
}

// IsActive reports whether the delegation is marked Active.
func (dp *DelegationDetailPage) IsActive(_ context.Context) (bool, error) {
	count, err := dp.page.GetByText("Active", playwright.PageGetByTextOptions{Exact: playwright.Bool(true)}).Count()
	return count > 0, err
}

func (dp *DelegationDetailPage) set(setName string) playwright.Locator {
	return dp.page.GetByTestId("delegation-set").Filter(playwright.LocatorFilterOptions{
		Has: dp.page.GetByRole("heading", playwright.PageGetByRoleOptions{Name: setName, Level: playwright.Int(3), Exact: playwright.Bool(true)}),
	})
}

// SetNames returns the granted sets in order.
func (dp *DelegationDetailPage) SetNames(_ context.Context) ([]string, error) {
	return dp.page.GetByTestId("delegation-set").Locator("h3").AllInnerTexts()
}

// SetPreset returns the preset badge of a granted set: "Full", "Read-only" or "Custom".
func (dp *DelegationDetailPage) SetPreset(_ context.Context, setName string) (string, error) {
	set := dp.set(setName)
	for _, preset := range []string{"Full", "Read-only", "Custom"} {
		count, err := set.GetByText(preset, playwright.LocatorGetByTextOptions{Exact: playwright.Bool(true)}).Count()
		if err != nil {
			return "", fmt.Errorf("failed to read preset of %q: %w", setName, err)
		}
		if count > 0 {
			return preset, nil
		}
	}
	return "", fmt.Errorf("set %q shows no preset", setName)
}

// GroupLines returns the granted capabilities of a set per capability group, as shown: the
// capability names joined with " · ".
func (dp *DelegationDetailPage) GroupLines(_ context.Context, setName string) (map[string]string, error) {
	set := dp.set(setName)
	groups, err := set.Locator("dt").AllInnerTexts()
	if err != nil {
		return nil, fmt.Errorf("failed to read groups of %q: %w", setName, err)
	}
	capabilities, err := set.Locator("dd").AllInnerTexts()
	if err != nil {
		return nil, fmt.Errorf("failed to read capabilities of %q: %w", setName, err)
	}
	if len(groups) != len(capabilities) {
		return nil, fmt.Errorf("set %q shows %d groups but %d capability lines", setName, len(groups), len(capabilities))
	}
	lines := make(map[string]string, len(groups))
	for i, group := range groups {
		lines[strings.TrimSpace(group)] = strings.TrimSpace(capabilities[i])
	}
	return lines, nil
}

// NotGranted returns the set's "Not granted" line, or empty when everything offered is granted.
func (dp *DelegationDetailPage) NotGranted(_ context.Context, setName string) (string, error) {
	line := dp.set(setName).GetByTestId("not-granted")
	count, err := line.Count()
	if err != nil || count == 0 {
		return "", err
	}
	text, err := line.InnerText()
	return strings.TrimSpace(text), err
}

// HasFixedAtApprovalNote reports whether a set carries the note that its explicit selection
// does not follow capabilities added later.
func (dp *DelegationDetailPage) HasFixedAtApprovalNote(_ context.Context, setName string) (bool, error) {
	count, err := dp.set(setName).GetByText("Fixed at approval. New capabilities need your approval", playwright.LocatorGetByTextOptions{Exact: playwright.Bool(true)}).Count()
	return count > 0, err
}

func (dp *DelegationDetailPage) accounts() playwright.Locator {
	return dp.page.GetByRole("region", playwright.PageGetByRoleOptions{Name: "Connected accounts", Exact: playwright.Bool(true)})
}

// ConnectedAccounts returns each service under Connected accounts with its status, "Connected"
// or "Not connected".
func (dp *DelegationDetailPage) ConnectedAccounts(_ context.Context) (map[string]string, error) {
	items, err := dp.accounts().GetByRole("listitem").All()
	if err != nil {
		return nil, fmt.Errorf("failed to read connected accounts: %w", err)
	}
	accounts := make(map[string]string, len(items))
	for _, item := range items {
		name, err := item.Locator("span").First().InnerText()
		if err != nil {
			return nil, err
		}
		status := "Connected"
		notConnected, err := item.GetByText("Not connected", playwright.LocatorGetByTextOptions{Exact: playwright.Bool(true)}).Count()
		if err != nil {
			return nil, err
		}
		if notConnected > 0 {
			status = "Not connected"
		}
		accounts[strings.TrimSpace(name)] = status
	}
	return accounts, nil
}

// HasLogin reports whether a not-connected service offers its Login action.
func (dp *DelegationDetailPage) HasLogin(_ context.Context, serviceName string) (bool, error) {
	login := dp.accounts().GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Login to " + serviceName, Exact: playwright.Bool(true)})
	count, err := login.Count()
	if err != nil || count == 0 {
		return false, err
	}
	text, err := login.InnerText()
	return strings.TrimSpace(text) == "Login", err
}

// ChangePermissions opens the consent screen from Change permissions.
func (dp *DelegationDetailPage) ChangePermissions(ctx context.Context) error {
	if err := dp.page.GetByRole("button", playwright.PageGetByRoleOptions{Name: "Change permissions", Exact: playwright.Bool(true)}).Click(); err != nil {
		return fmt.Errorf("failed to choose Change permissions: %w", err)
	}
	return dp.WaitForURL(ctx, `/agents/[0-9a-f-]+$`)
}

// RevokeAllAccess revokes the delegation through its confirmation dialog and waits for the
// overview.
func (dp *DelegationDetailPage) RevokeAllAccess(ctx context.Context, agentName string) error {
	if err := dp.page.GetByRole("button", playwright.PageGetByRoleOptions{Name: "Revoke all access for " + agentName, Exact: playwright.Bool(true)}).Click(); err != nil {
		return fmt.Errorf("failed to open the revoke dialog: %w", err)
	}
	dialog := dp.page.GetByRole("dialog")
	if err := dialog.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: revokeDialogTitle, Exact: playwright.Bool(true)}).Click(); err != nil {
		return fmt.Errorf("failed to confirm the revocation: %w", err)
	}
	return dp.WaitForURL(ctx, `^[a-z]+://[^/]+/(delegations)?([?#].*)?$`)
}
