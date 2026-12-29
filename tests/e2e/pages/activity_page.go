package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/mxschmitt/playwright-go"
)

const (
	activityListTestID        = "activity-timeline"
	activityEntryTestID       = "activity-entry"
	activityFooterTestID      = "activity-footer"
	activityStatusTestID      = "activity-status"
	activityPlaceholderTestID = "activity-placeholder"

	activityRequestPattern = "**/api/me/activity*"
	maxTabPresses          = 60
)

// ActivityGroup is one label of an entry with its names, for example "Agent".
type ActivityGroup struct {
	Label string `json:"label"`
	Names string `json:"names"`
}

// ActivityEntry is what a user can read in one timeline entry.
type ActivityEntry struct {
	Title    string          `json:"title"`
	Time     string          `json:"time"`
	Instant  string          `json:"instant"`
	Groups   []ActivityGroup `json:"groups"`
	Text     string          `json:"text"`
	Controls int             `json:"controls"`
	Images   int             `json:"images"`
}

// ActivityPage is the page at /activity with the navigation around it.
type ActivityPage struct{ *Page }

func NewActivityPage(page playwright.Page, baseURL string) *ActivityPage {
	return &ActivityPage{Page: NewPage(page, baseURL)}
}

// Address returns the path, query, and fragment of the current address.
func (p *ActivityPage) Address() string {
	return strings.TrimPrefix(p.page.URL(), p.baseURL)
}

// NavigationLinks returns the texts of the main navigation in their order.
func (p *ActivityPage) NavigationLinks(ctx context.Context) ([]string, error) {
	_ = ctx
	links := p.page.GetByRole("navigation").GetByRole("link")
	if err := links.First().WaitFor(); err != nil {
		return nil, fmt.Errorf("navigation did not become visible: %w", err)
	}
	return links.AllInnerTexts()
}

// CurrentPageLink returns the text of the link that the navigation marks as the current page.
func (p *ActivityPage) CurrentPageLink(ctx context.Context) (string, error) {
	_ = ctx
	return p.page.GetByRole("navigation").Locator(`a[aria-current="page"]`).InnerText()
}

func (p *ActivityPage) navigationLink(name string) playwright.Locator {
	return p.page.GetByRole("navigation").GetByRole("link", playwright.LocatorGetByRoleOptions{
		Name: name, Exact: playwright.Bool(true),
	})
}

// SelectNavigationLink activates a link of the main navigation.
func (p *ActivityPage) SelectNavigationLink(ctx context.Context, name string) error {
	_ = ctx
	return p.navigationLink(name).Click()
}

// IsNavigationLinkVisible reports whether a link of the main navigation is visible.
func (p *ActivityPage) IsNavigationLinkVisible(ctx context.Context, name string) (bool, error) {
	_ = ctx
	return p.navigationLink(name).IsVisible()
}

// HasHeading reports whether the page shows a heading with exactly this text.
func (p *ActivityPage) HasHeading(ctx context.Context, name string) (bool, error) {
	_ = ctx
	return p.page.GetByRole("heading", playwright.PageGetByRoleOptions{
		Name: name, Exact: playwright.Bool(true),
	}).IsVisible()
}

// MainText returns the visible text of the main area.
func (p *ActivityPage) MainText(ctx context.Context) (string, error) {
	_ = ctx
	text, err := p.page.GetByRole("main").InnerText()
	return normalizeSpace(text), err
}

// Entries returns the entries in the order of the page.
func (p *ActivityPage) Entries(ctx context.Context) ([]ActivityEntry, error) {
	_ = ctx
	value, err := p.page.GetByTestId(activityEntryTestID).EvaluateAll(`items => items.map(item => {
		const lines = item.innerText.split('\n').map(line => line.trim()).filter(Boolean);
		const time = item.querySelector('time');
		return {
			title: lines[0] ?? '',
			time: time?.innerText ?? '',
			instant: time?.getAttribute('datetime') ?? '',
			groups: [...item.querySelectorAll('dt')].map(term => ({
				label: term.innerText,
				names: term.nextElementSibling?.innerText ?? '',
			})),
			text: item.innerText,
			controls: item.querySelectorAll('a, button, input, select, textarea, summary, [role="button"], [role="link"]').length,
			images: item.querySelectorAll('img').length,
		};
	})`)
	if err != nil {
		return nil, fmt.Errorf("failed to read the timeline entries: %w", err)
	}
	var entries []ActivityEntry
	if err := decodeEvaluation(value, &entries); err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].Time = normalizeSpace(entries[i].Time)
		entries[i].Text = normalizeSpace(entries[i].Text)
	}
	return entries, nil
}

// EntryInstants returns the machine-readable times of the entries in the order of the page.
func (p *ActivityPage) EntryInstants(ctx context.Context) ([]string, error) {
	entries, err := p.Entries(ctx)
	if err != nil {
		return nil, err
	}
	instants := make([]string, len(entries))
	for i, entry := range entries {
		instants[i] = entry.Instant
	}
	return instants, nil
}

// IsOrderedList reports whether the entries are the items of one list.
func (p *ActivityPage) IsOrderedList(ctx context.Context) (bool, error) {
	_ = ctx
	list := p.page.GetByRole("main").GetByRole("list")
	count, err := list.Count()
	if err != nil || count != 1 {
		return false, err
	}
	value, err := list.GetAttribute("data-testid")
	return value == activityListTestID, err
}

// StatusText returns the text of the status region.
func (p *ActivityPage) StatusText(ctx context.Context) (string, error) {
	_ = ctx
	text, err := p.page.GetByTestId(activityStatusTestID).InnerText()
	return normalizeSpace(text), err
}

// IsStatusVisible reports whether the status region shows this text.
func (p *ActivityPage) IsStatusVisible(ctx context.Context, text string) (bool, error) {
	_ = ctx
	return p.page.GetByTestId(activityStatusTestID).GetByText(text, playwright.LocatorGetByTextOptions{
		Exact: playwright.Bool(true),
	}).IsVisible()
}

// VisiblePlaceholders returns the number of visible loading placeholders.
func (p *ActivityPage) VisiblePlaceholders(ctx context.Context) (int, error) {
	_ = ctx
	return p.page.GetByTestId(activityPlaceholderTestID).Filter(playwright.LocatorFilterOptions{
		Visible: playwright.Bool(true),
	}).Count()
}

// AlertTexts returns the texts of the alerts in the main area.
func (p *ActivityPage) AlertTexts(ctx context.Context) ([]string, error) {
	_ = ctx
	texts, err := p.page.GetByRole("main").GetByRole("alert").AllInnerTexts()
	for i := range texts {
		texts[i] = normalizeSpace(texts[i])
	}
	return texts, err
}

// FooterText returns the visible text of the area below the entries.
func (p *ActivityPage) FooterText(ctx context.Context) (string, error) {
	_ = ctx
	text, err := p.page.GetByTestId(activityFooterTestID).InnerText()
	return normalizeSpace(text), err
}

// Controls returns the names of the buttons in the main area.
func (p *ActivityPage) Controls(ctx context.Context) ([]string, error) {
	_ = ctx
	return p.page.GetByRole("main").GetByRole("button").AllInnerTexts()
}

func (p *ActivityPage) control(name string) playwright.Locator {
	return p.page.GetByRole("main").GetByRole("button", playwright.LocatorGetByRoleOptions{
		Name: name, Exact: playwright.Bool(true),
	})
}

// ActivateControl selects a button in the main area with the pointer.
func (p *ActivityPage) ActivateControl(ctx context.Context, name string) error {
	_ = ctx
	return p.control(name).Click()
}

// TabToControl moves the keyboard focus with the Tab key until the button has it.
func (p *ActivityPage) TabToControl(ctx context.Context, name string) error {
	for range maxTabPresses {
		if err := p.PressKey(ctx, "Tab"); err != nil {
			return err
		}
		focused, err := p.FocusedControl(ctx)
		if err != nil {
			return err
		}
		if focused == name {
			return nil
		}
	}
	return fmt.Errorf("control %q did not get the focus after %d Tab presses", name, maxTabPresses)
}

// PressKey sends a key to the focused element.
func (p *ActivityPage) PressKey(ctx context.Context, key string) error {
	_ = ctx
	return p.page.Keyboard().Press(key)
}

// FocusedControl returns the name of the focused button, or an empty text.
func (p *ActivityPage) FocusedControl(ctx context.Context) (string, error) {
	_ = ctx
	value, err := p.page.Evaluate(`() => document.activeElement instanceof HTMLButtonElement ? document.activeElement.innerText : ''`)
	if err != nil {
		return "", err
	}
	name, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("unexpected focused control value: %T", value)
	}
	return name, nil
}

// FocusedEntry returns the index of the focused entry, or -1.
func (p *ActivityPage) FocusedEntry(ctx context.Context) (int, error) {
	_ = ctx
	return p.evaluateInt(`testId => [...document.querySelectorAll('[data-testid="' + testId + '"]')].indexOf(document.activeElement)`, activityEntryTestID)
}

// RememberEntries keeps the DOM nodes and the positions of the current entries for KeptEntries.
// It first waits for the entry animation of the page, which moves every entry.
func (p *ActivityPage) RememberEntries(ctx context.Context) error {
	_ = ctx
	_, err := p.page.Evaluate(`async testId => {
		const finite = document.getAnimations().filter(animation => animation.effect?.getTiming().iterations !== Infinity);
		await Promise.allSettled(finite.map(animation => animation.finished));
		window.__activityEntries = [...document.querySelectorAll('[data-testid="' + testId + '"]')]
			.map(node => ({ node, top: node.getBoundingClientRect().top + window.scrollY }));
	}`, activityEntryTestID)
	return err
}

// KeptEntries returns how many remembered entries are still the same DOM nodes at the same place.
func (p *ActivityPage) KeptEntries(ctx context.Context) (int, error) {
	_ = ctx
	return p.evaluateInt(`testId => {
		const current = [...document.querySelectorAll('[data-testid="' + testId + '"]')];
		return window.__activityEntries.filter(({ node, top }, index) =>
			current[index] === node && Math.abs(node.getBoundingClientRect().top + window.scrollY - top) < 1).length;
	}`, activityEntryTestID)
}

// HorizontalOverflow names the document, the main area, the footer area, and each entry that is
// wider than its visible width.
func (p *ActivityPage) HorizontalOverflow(ctx context.Context) ([]string, error) {
	_ = ctx
	return p.evaluateStrings(`([entryId, footerId]) => {
		const parts = [['document', document.documentElement], ['main', document.querySelector('main')],
			['footer', document.querySelector('[data-testid="' + footerId + '"]')],
			...[...document.querySelectorAll('[data-testid="' + entryId + '"]')].map((node, index) => ['entry ' + index, node])];
		return parts.filter(([, node]) => !node || node.scrollWidth > node.clientWidth)
			.map(([name, node]) => name + ': ' + (node ? node.scrollWidth + ' > ' + node.clientWidth : 'missing'));
	}`, activityEntryTestID, activityFooterTestID)
}

// DocumentOverflow returns by how many CSS pixels the document is wider than its visible width.
func (p *ActivityPage) DocumentOverflow(ctx context.Context) (int, error) {
	_ = ctx
	return p.evaluateInt(`() => document.documentElement.scrollWidth - document.documentElement.clientWidth`)
}

// CutOffTexts returns each text of an entry that is hidden, cut off, or outside its entry.
func (p *ActivityPage) CutOffTexts(ctx context.Context) ([]string, error) {
	_ = ctx
	return p.evaluateStrings(`([entryId]) => [...document.querySelectorAll('[data-testid="' + entryId + '"]')].flatMap(entry => {
		const outer = entry.getBoundingClientRect();
		const walker = document.createTreeWalker(entry, NodeFilter.SHOW_TEXT);
		const cut = [];
		while (walker.nextNode()) {
			const text = walker.currentNode;
			if (!text.data.trim()) continue;
			const range = document.createRange();
			range.selectNodeContents(text);
			const inner = range.getBoundingClientRect();
			const element = text.parentElement;
			const style = getComputedStyle(element);
			const visible = inner.width > 0 && inner.height > 0 && style.visibility === 'visible' && style.opacity !== '0';
			const inside = inner.left >= outer.left && inner.right <= outer.right + 0.5 && inner.top >= outer.top && inner.bottom <= outer.bottom + 0.5;
			const whole = element.scrollWidth <= element.clientWidth || style.display === 'inline';
			if (!visible || !inside || !whole || style.textOverflow === 'ellipsis') cut.push(text.data);
		}
		return cut;
	})`, activityEntryTestID)
}

// RunningAnimations returns the names of the animations and transitions of the document.
func (p *ActivityPage) RunningAnimations(ctx context.Context) ([]string, error) {
	_ = ctx
	return p.evaluateStrings(`() => document.getAnimations().map(animation =>
		(animation.animationName ?? animation.transitionProperty ?? 'animation') + ' on ' + (animation.effect?.target?.className ?? ''))`)
}

// PreferReducedMotion makes the browser report the reduced-motion preference.
func (p *ActivityPage) PreferReducedMotion(ctx context.Context) error {
	_ = ctx
	return p.page.EmulateMedia(playwright.PageEmulateMediaOptions{ReducedMotion: playwright.ReducedMotionReduce})
}

// SetViewport sets the viewport in CSS pixels.
func (p *ActivityPage) SetViewport(ctx context.Context, width, height int) error {
	_ = ctx
	return p.page.SetViewportSize(width, height)
}

// Reload loads the current address again.
func (p *ActivityPage) Reload(ctx context.Context) error {
	_ = ctx
	_, err := p.page.Reload()
	return err
}

// Back uses the Back button of the browser.
func (p *ActivityPage) Back(ctx context.Context) error {
	_ = ctx
	_, err := p.page.GoBack()
	return err
}

// Forward uses the Forward button of the browser.
func (p *ActivityPage) Forward(ctx context.Context) error {
	_ = ctx
	_, err := p.page.GoForward()
	return err
}

func (p *ActivityPage) evaluateInt(expression string, args ...string) (int, error) {
	var result int
	var value any
	var err error
	if len(args) == 1 {
		value, err = p.page.Evaluate(expression, args[0])
	} else {
		value, err = p.page.Evaluate(expression)
	}
	if err != nil {
		return 0, err
	}
	err = decodeEvaluation(value, &result)
	return result, err
}

func (p *ActivityPage) evaluateStrings(expression string, args ...string) ([]string, error) {
	value, err := p.page.Evaluate(expression, args)
	if err != nil {
		return nil, err
	}
	var result []string
	err = decodeEvaluation(value, &result)
	return result, err
}

func decodeEvaluation(value, target any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("failed to encode a browser value: %w", err)
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		return fmt.Errorf("failed to decode a browser value: %w", err)
	}
	return nil
}

// normalizeSpace writes each run of white space, also a narrow no-break space, as one space.
func normalizeSpace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// ActivityRequests controls and records the activity requests of one browser page.
type ActivityRequests struct {
	mu      sync.Mutex
	queries []url.Values
	hold    bool
	failure int
	held    []playwright.Route
	err     error
}

// ControlActivityRequests records each activity request of the page. The requests continue to the
// broker until Hold or FailNext is called.
func (p *ActivityPage) ControlActivityRequests(ctx context.Context) (*ActivityRequests, error) {
	_ = ctx
	requests := &ActivityRequests{}
	if err := p.page.Route(activityRequestPattern, requests.handle); err != nil {
		return nil, fmt.Errorf("failed to intercept activity requests: %w", err)
	}
	return requests, nil
}

func (r *ActivityRequests) handle(route playwright.Route) {
	r.mu.Lock()
	defer r.mu.Unlock()
	address, err := url.Parse(route.Request().URL())
	if err != nil {
		r.err = errors.Join(r.err, err)
		return
	}
	r.queries = append(r.queries, address.Query())
	switch {
	case r.hold:
		r.held = append(r.held, route)
	case r.failure != 0:
		status := r.failure
		r.failure = 0
		r.err = errors.Join(r.err, fulfillFailure(route, status))
	default:
		r.err = errors.Join(r.err, route.Continue())
	}
}

func fulfillFailure(route playwright.Route, status int) error {
	return route.Fulfill(playwright.RouteFulfillOptions{
		Status:      playwright.Int(status),
		ContentType: playwright.String("application/json"),
		Body:        `{"error":"internal_error","message":"synthetic failure detail"}`,
	})
}

// Hold keeps each later request pending until Release or FailHeld.
func (r *ActivityRequests) Hold() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hold = true
}

// Release lets the held requests and all later requests continue to the broker.
func (r *ActivityRequests) Release() error {
	return r.settle(func(route playwright.Route) error { return route.Continue() })
}

// FailHeld answers the held requests with the status. Later requests continue to the broker.
func (r *ActivityRequests) FailHeld(status int) error {
	return r.settle(func(route playwright.Route) error { return fulfillFailure(route, status) })
}

func (r *ActivityRequests) settle(answer func(playwright.Route) error) error {
	r.mu.Lock()
	held := r.held
	r.held = nil
	r.hold = false
	r.mu.Unlock()
	var err error
	for _, route := range held {
		err = errors.Join(err, answer(route))
	}
	return err
}

// FailNext answers the next request with the status.
func (r *ActivityRequests) FailNext(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failure = status
}

// Count returns the number of requests that the page sent.
func (r *ActivityRequests) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queries)
}

// OlderCount returns the number of requests for older activity.
func (r *ActivityRequests) OlderCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, query := range r.queries {
		if query.Has("cursor") {
			count++
		}
	}
	return count
}

// Err returns the errors of the interception.
func (r *ActivityRequests) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}
