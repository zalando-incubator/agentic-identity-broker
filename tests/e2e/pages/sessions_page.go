package pages

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/mxschmitt/playwright-go"
)

const thirdPartySessionsRoute = "/sessions"

// sessionStatusPattern matches the status badge labels of a session card.
var sessionStatusPattern = regexp.MustCompile(`^(Active|Access Token Expired|Login required)$`)

type SessionsPage struct {
	*Page
}

func NewSessionsPage(page playwright.Page, baseURL string) *SessionsPage {
	return &SessionsPage{Page: NewPage(page, baseURL)}
}

func (sp *SessionsPage) NavigateToSessions(ctx context.Context) error {
	if err := sp.Navigate(ctx, thirdPartySessionsRoute); err != nil {
		return err
	}
	return sp.waitForPageLoad(ctx)
}

func (sp *SessionsPage) GetRefreshButtonCount(ctx context.Context) (int, error) {
	count, err := sp.refreshButtonLocator().Count()
	if err != nil {
		return 0, fmt.Errorf("failed to count refresh buttons: %w", err)
	}
	return count, nil
}

func (sp *SessionsPage) IsRefreshButtonVisible(ctx context.Context) (bool, error) {
	button := sp.refreshButtonLocator().First()
	if err := button.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return false, fmt.Errorf("refreshable session button did not become visible: %w", err)
	}
	return true, nil
}

func (sp *SessionsPage) ClickRefreshButton(ctx context.Context) error {
	button := sp.refreshButtonLocator().First()
	if err := button.Click(); err != nil {
		return fmt.Errorf("failed to click refresh button: %w", err)
	}
	return nil
}

func (sp *SessionsPage) RefreshSession(ctx context.Context, serviceName string) error {
	return sp.refreshButtonLocator().And(sp.sessionCard(serviceName).Locator("button")).Click()
}

func (sp *SessionsPage) OpenSessionDetails(ctx context.Context, serviceName string) error {
	if err := sp.terminateButtonLocator().And(sp.sessionCard(serviceName).Locator("button")).Click(); err != nil {
		return err
	}
	return sp.sessionDetails().WaitFor()
}

func (sp *SessionsPage) CancelSessionDetails(ctx context.Context) error {
	return sp.sessionDetailsAction("Cancel session termination").Click()
}

func (sp *SessionsPage) ConfirmTermination(ctx context.Context, serviceName string) error {
	return sp.sessionDetailsAction("Terminate session with " + serviceName).Click()
}

func (sp *SessionsPage) TakeDetailScreenshot(ctx context.Context, name string) error {
	return sp.TakeLocatorScreenshot(ctx, name, sp.sessionDetails())
}

func (sp *SessionsPage) WaitForSuccessMessage(ctx context.Context, message string) error {
	status := sp.page().GetByRole("status").Filter(playwright.LocatorFilterOptions{HasText: message}).Last()
	if err := status.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("success status containing %q did not appear: %w", message, err)
	}
	return nil
}

func (sp *SessionsPage) WaitForLoginButton(ctx context.Context) error {
	if err := sp.loginButtonLocator().First().WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("login button did not become visible: %w", err)
	}
	return nil
}

func (sp *SessionsPage) ClickLoginButton(ctx context.Context) error {
	if err := sp.loginButtonLocator().First().Click(); err != nil {
		return fmt.Errorf("failed to click login button: %w", err)
	}
	return nil
}

func (sp *SessionsPage) GetLoginButtonCount(ctx context.Context) (int, error) {
	count, err := sp.loginButtonLocator().Count()
	if err != nil {
		return 0, fmt.Errorf("failed to count login buttons: %w", err)
	}
	return count, nil
}

func (sp *SessionsPage) WaitForTerminateButton(ctx context.Context) error {
	if err := sp.terminateButtonLocator().First().WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("terminate button did not become visible: %w", err)
	}
	return nil
}

func (sp *SessionsPage) GetTerminateButtonCount(ctx context.Context) (int, error) {
	count, err := sp.terminateButtonLocator().Count()
	if err != nil {
		return 0, fmt.Errorf("failed to count terminate buttons: %w", err)
	}
	return count, nil
}

func (sp *SessionsPage) WaitForErrorMessage(ctx context.Context, message string) error {
	alert := sp.page().GetByRole("alert").Filter(playwright.LocatorFilterOptions{HasText: message})
	if err := alert.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("error alert containing %q did not appear: %w", message, err)
	}
	return nil
}

func (sp *SessionsPage) IsTextVisible(ctx context.Context, text string) (bool, error) {
	visible, err := sp.page().GetByText(text, playwright.PageGetByTextOptions{Exact: playwright.Bool(true)}).IsVisible()
	if err != nil {
		return false, fmt.Errorf("failed to check text %q: %w", text, err)
	}
	return visible, nil
}

func (sp *SessionsPage) IsRefreshTokenExpiryVisible(ctx context.Context) (bool, error) {
	count, err := sp.page().GetByText("Session might expire after").Count()
	if err != nil {
		return false, fmt.Errorf("failed to check refresh token expiry: %w", err)
	}
	return count > 0, nil
}

func (sp *SessionsPage) page() playwright.Page {
	return sp.GetPlaywrightPage()
}

func (sp *SessionsPage) waitForPageLoad(ctx context.Context) error {
	heading := sp.page().GetByRole(
		"heading",
		playwright.PageGetByRoleOptions{Name: "Third-Party Sessions", Level: playwright.Int(2)},
	).First()
	if err := heading.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("third-party sessions heading did not appear: %w", err)
	}
	return nil
}

func (sp *SessionsPage) loginButtonLocator() playwright.Locator {
	return sp.page().GetByRole("button", playwright.PageGetByRoleOptions{
		Name:  "Login",
		Exact: playwright.Bool(true),
	})
}

func (sp *SessionsPage) terminateButtonLocator() playwright.Locator {
	return sp.page().GetByRole("button", playwright.PageGetByRoleOptions{
		Name:  "Terminate",
		Exact: playwright.Bool(true),
	})
}

func (sp *SessionsPage) refreshButtonLocator() playwright.Locator {
	return sp.page().GetByRole("button", playwright.PageGetByRoleOptions{
		Name:  "Refresh",
		Exact: playwright.Bool(true),
	})
}

// NavigateToServiceSession opens the single-service page for a canonical ID or UUID and waits
// for the service heading.
func (sp *SessionsPage) NavigateToServiceSession(ctx context.Context, identifier, serviceName string) error {
	if err := sp.Navigate(ctx, thirdPartySessionsRoute+"/"+identifier); err != nil {
		return err
	}
	return sp.WaitForServiceHeading(ctx, serviceName)
}

// WaitForServiceHeading waits for the service detail heading.
func (sp *SessionsPage) WaitForServiceHeading(_ context.Context, serviceName string) error {
	heading := sp.page().GetByRole("heading", playwright.PageGetByRoleOptions{Name: serviceName, Level: playwright.Int(2), Exact: playwright.Bool(true)})
	if err := heading.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("service heading %q did not appear: %w", serviceName, err)
	}
	return nil
}

// ServiceSessionStatus returns the detail page's session status text.
func (sp *SessionsPage) ServiceSessionStatus(_ context.Context) (string, error) {
	text, err := sp.page().Locator("[data-testid='service-session-status']").InnerText()
	if err != nil {
		return "", fmt.Errorf("failed to read service session status: %w", err)
	}
	return text, nil
}

// DependentAgentNames returns the agents listed as depending on the service.
func (sp *SessionsPage) DependentAgentNames(_ context.Context) ([]string, error) {
	names, err := sp.page().Locator("[data-testid='service-dependent-agents'] li").AllInnerTexts()
	if err != nil {
		return nil, fmt.Errorf("failed to read dependent agents: %w", err)
	}
	return names, nil
}

// TerminateAndConfirm terminates the session through the existing confirmation dialog.
func (sp *SessionsPage) TerminateAndConfirm(_ context.Context, serviceName string) error {
	if err := sp.terminateButtonLocator().First().Click(); err != nil {
		return fmt.Errorf("failed to click terminate button: %w", err)
	}
	dialog := sp.page().GetByRole("dialog")
	if err := dialog.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "Terminate session with " + serviceName, Exact: playwright.Bool(true)}).Click(); err != nil {
		return fmt.Errorf("failed to confirm termination: %w", err)
	}
	return nil
}

// SessionStatusBadge returns the status badge text of the session card for the service.
func (sp *SessionsPage) SessionStatusBadge(_ context.Context, serviceName string) (string, error) {
	badge := sp.sessionCardWithStatus(serviceName).GetByText(sessionStatusPattern).First()
	if err := badge.WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return "", fmt.Errorf("status badge of %q did not appear: %w", serviceName, err)
	}
	text, err := badge.InnerText()
	if err != nil {
		return "", fmt.Errorf("failed to read status badge of %q: %w", serviceName, err)
	}
	return strings.TrimSpace(text), nil
}

func (sp *SessionsPage) sessionCard(serviceName string) playwright.Locator {
	return sp.page().GetByRole("heading", playwright.PageGetByRoleOptions{Name: serviceName, Exact: playwright.Bool(true)}).Locator("xpath=ancestor::div[.//button[normalize-space()='Terminate']][1]")
}

// sessionCardWithStatus returns the whole session card, including its status row. sessionCard
// returns only the card header with the heading and the actions.
func (sp *SessionsPage) sessionCardWithStatus(serviceName string) playwright.Locator {
	return sp.page().GetByRole("heading", playwright.PageGetByRoleOptions{Name: serviceName, Exact: playwright.Bool(true)}).Locator("xpath=ancestor::div[.//button[normalize-space()='Terminate'] and .//span[span[@aria-hidden='true']]][1]")
}

// sessionDetails returns the visible termination dialog panel. Headless UI puts the dialog role
// on a zero-size wrapper around fixed-position content, so the role element itself never counts
// as visible.
func (sp *SessionsPage) sessionDetails() playwright.Locator {
	return sp.page().GetByRole("dialog").Locator("[id^='headlessui-dialog-panel-']")
}

func (sp *SessionsPage) sessionDetailsAction(name string) playwright.Locator {
	return sp.sessionDetails().GetByRole("button", playwright.LocatorGetByRoleOptions{Name: name, Exact: playwright.Bool(true)})
}
