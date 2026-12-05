package pages

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mxschmitt/playwright-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeScreenshotPage struct {
	waitErr         error
	evaluateErr     error
	evaluateResult  string
	screenshotErr   error
	screenshotData  []byte
	waitCalls       int
	evaluateCalls   []string
	screenshotCalls int
	screenshotOpts  []playwright.PageScreenshotOptions
	calls           []string
}

type fakeMouse struct {
	playwright.Mouse
	page *fakeScreenshotPage
}

func (m fakeMouse) Move(x, y float64, options ...playwright.MouseMoveOptions) error {
	m.page.calls = append(m.page.calls, fmt.Sprintf("mouse.move(%g,%g)", x, y))
	return nil
}

func (f *fakeScreenshotPage) BringToFront() error {
	f.calls = append(f.calls, "bringToFront")
	return nil
}

func (f *fakeScreenshotPage) Mouse() playwright.Mouse {
	return fakeMouse{page: f}
}

func (f *fakeScreenshotPage) WaitForLoadState(options ...playwright.PageWaitForLoadStateOptions) error {
	f.waitCalls++
	f.calls = append(f.calls, "waitForLoadState")
	return f.waitErr
}

func (f *fakeScreenshotPage) Evaluate(expression string, arg ...any) (any, error) {
	f.evaluateCalls = append(f.evaluateCalls, expression)
	return f.evaluateResult, f.evaluateErr
}

func (f *fakeScreenshotPage) Screenshot(options ...playwright.PageScreenshotOptions) ([]byte, error) {
	f.screenshotCalls++
	f.screenshotOpts = append(f.screenshotOpts, options...)
	f.calls = append(f.calls, "screenshot")
	if f.screenshotData == nil {
		f.screenshotData = []byte("fake-image")
	}
	return f.screenshotData, f.screenshotErr
}

func TestCaptureScreenshot_AllowsNetworkIdleTimeoutFallback(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "screenshots")
	page := &fakeScreenshotPage{
		waitErr: errors.New("timeout:Timeout 10000.00ms exceeded."),
	}

	err := captureScreenshot(page, dir, "networkidle-timeout")
	require.NoError(t, err)

	assert.Equal(t, 1, page.waitCalls)
	assert.GreaterOrEqual(t, len(page.evaluateCalls), 1)
	assert.Equal(t, 1, page.screenshotCalls)

	data, readErr := os.ReadFile(filepath.Join(dir, "networkidle-timeout.png"))
	require.NoError(t, readErr)
	assert.Equal(t, []byte("fake-image"), data)

	fileInfo, statErr := os.Stat(filepath.Join(dir, "networkidle-timeout.png"))
	require.NoError(t, statErr)
	assert.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())

	dirInfo, statErr := os.Stat(dir)
	require.NoError(t, statErr)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())
}

func TestCaptureScreenshot_RejectsUnavailableFont(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "unavailable-font.png")
	require.NoError(t, os.WriteFile(path, []byte("existing-image"), 0o600))
	page := &fakeScreenshotPage{evaluateResult: "Manrope"}

	err := captureScreenshot(page, dir, "unavailable-font")
	require.ErrorContains(t, err, "Manrope")
	assert.Equal(t, 0, page.screenshotCalls)
	data, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	assert.Equal(t, []byte("existing-image"), data)
}

func TestCaptureScreenshot_ReturnsErrorOnNonTimeoutLoadFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	page := &fakeScreenshotPage{
		waitErr: errors.New("navigation failed"),
	}

	err := captureScreenshot(page, dir, "load-failure")
	require.Error(t, err)
	require.ErrorContains(t, err, "failed waiting for network idle before screenshot load-failure")
	assert.Equal(t, 0, page.screenshotCalls)
}

func TestCaptureScreenshot_HidesTransientToastNotifications(t *testing.T) {
	t.Parallel()

	page := &fakeScreenshotPage{}

	require.NoError(t, captureScreenshot(page, t.TempDir(), "toast-hidden"))

	require.Len(t, page.screenshotOpts, 1)
	require.NotNil(t, page.screenshotOpts[0].Style)
	assert.Contains(t, *page.screenshotOpts[0].Style, `[role="region"][aria-label="Notifications"]`)
}

func TestCaptureScreenshot_FocusesPageAndParksPointerBeforeSettling(t *testing.T) {
	t.Parallel()

	page := &fakeScreenshotPage{}

	require.NoError(t, captureScreenshot(page, t.TempDir(), "foreground"))

	assert.Equal(t, []string{"bringToFront", "mouse.move(0,0)", "waitForLoadState", "screenshot"}, page.calls)
}

func TestCaptureScreenshot_RendersInlineMotionTransformsAtRest(t *testing.T) {
	t.Parallel()

	page := &fakeScreenshotPage{}

	require.NoError(t, captureScreenshot(page, t.TempDir(), "motion-at-rest"))

	require.Len(t, page.screenshotOpts, 1)
	require.NotNil(t, page.screenshotOpts[0].Style)
	style := *page.screenshotOpts[0].Style
	assert.Contains(t, style, `[style*="transform: translate"][style*="px)"] { transform: none !important; }`)
	assert.NotContains(t, style, `[style*="transform"] {`, "permanent inline rotations and percentage offsets must keep their transform")
}
