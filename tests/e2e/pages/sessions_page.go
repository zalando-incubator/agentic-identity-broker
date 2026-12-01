package pages

import (
	"context"
	"fmt"

	"github.com/mxschmitt/playwright-go"
)

const thirdPartySessionsRoute = "/sessions"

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

func (sp *SessionsPage) LoginServiceWithKeyboard(_ context.Context, serviceName, key string) error {
	button := sp.serviceCard(serviceName).GetByRole("button", playwright.LocatorGetByRoleOptions{
		Name: "Login", Exact: playwright.Bool(true),
	})
	if err := button.Focus(); err != nil {
		return err
	}
	focused, err := button.Evaluate(`async element => {
		await Promise.all(element.getAnimations().map(animation => animation.finished));
		const style = getComputedStyle(element);
		return element === document.activeElement && style.boxShadow !== 'none' &&
			style.getPropertyValue('--tw-ring-shadow').trim() !== '' &&
			style.getPropertyValue('--tw-ring-shadow').trim() !== '0 0 #0000' &&
			style.getPropertyValue('--tw-ring-color').trim() !== '';
	}`, nil)
	if err != nil {
		return err
	}
	if focused != true {
		return fmt.Errorf("service %q login did not receive visible keyboard focus", serviceName)
	}
	return button.Press(key)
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

func (sp *SessionsPage) WaitForServiceStatus(_ context.Context, serviceName, status string) error {
	if err := sp.serviceCard(serviceName).GetByText(status, playwright.LocatorGetByTextOptions{
		Exact: playwright.Bool(true),
	}).WaitFor(playwright.LocatorWaitForOptions{
		State:   playwright.WaitForSelectorStateVisible,
		Timeout: playwright.Float(float64(sp.timeout.Milliseconds())),
	}); err != nil {
		return fmt.Errorf("service %q status %q did not appear: %w", serviceName, status, err)
	}
	return nil
}

func (sp *SessionsPage) IsServiceActionVisible(_ context.Context, serviceName, action string) (bool, error) {
	return sp.serviceCard(serviceName).GetByRole("button", playwright.LocatorGetByRoleOptions{
		Name: action, Exact: playwright.Bool(true),
	}).IsVisible()
}

func (sp *SessionsPage) serviceCard(serviceName string) playwright.Locator {
	return sp.page().GetByRole("article", playwright.PageGetByRoleOptions{
		Name: "Session: " + serviceName, Exact: playwright.Bool(true),
	})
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

func (sp *SessionsPage) sessionCard(serviceName string) playwright.Locator {
	return sp.page().GetByRole("heading", playwright.PageGetByRoleOptions{Name: serviceName, Exact: playwright.Bool(true)}).Locator("xpath=ancestor::div[.//button[normalize-space()='Terminate']][1]")
}

func (sp *SessionsPage) sessionDetails() playwright.Locator {
	return sp.page().GetByRole("dialog")
}

func (sp *SessionsPage) sessionDetailsAction(name string) playwright.Locator {
	return sp.sessionDetails().GetByRole("button", playwright.LocatorGetByRoleOptions{Name: name, Exact: playwright.Bool(true)})
}
