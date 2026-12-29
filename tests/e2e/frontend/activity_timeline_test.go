package e2e_test

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/mxschmitt/playwright-go"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/pages"
)

const (
	activityLink     = "Activity"
	loadOlder        = "Load older activity"
	loadingOlder     = "Loading older activity"
	tryAgain         = "Try again"
	uuidPattern      = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`
	activityWait     = 10 * time.Second
	activityPolling  = 50 * time.Millisecond
	activityStaysOff = time.Second
)

var _ = Describe("Activity timeline", Label("built-frontend"), func() {
	var (
		ctx      context.Context
		server   *bootstrap.TestServer
		activity *pages.ActivityPage
		requests *pages.ActivityRequests
	)

	revokedAt := time.Date(2026, time.December, 2, 10, 15, 0, 123_456_000, time.UTC)

	startBroker := func(ledger bool) {
		GinkgoHelper()
		config := fixtures.OAuth2ConfigWithUpstream(GetMockUpstream().URL())
		fixtures.SetDomainEventLedger(config, ledger)
		builder, err := bootstrap.NewTestServerBuilder(config, GetTestStorage(), bootstrap.NewServerFactory(config, GetLogger()), GetLogger())
		Expect(err).NotTo(HaveOccurred())
		server, err = builder.Build()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(server.Close)
	}

	openBrowserPage := func(page playwright.Page) {
		GinkgoHelper()
		activity = pages.NewActivityPage(page, server.BaseURL())
		var err error
		requests, err = activity.ControlActivityRequests(ctx)
		Expect(err).NotTo(HaveOccurred())
	}

	revoke := func(at time.Time, references ...helpers.EventReference) {
		GinkgoHelper()
		principal := fixtures.DefaultPrincipal().String()
		attributes := helpers.GrantRevokedAttributes(id.NewAgentID())
		if len(references) > 0 {
			attributes = helpers.GrantRevokedAttributesWithReferences(id.NewAgentID(), references...)
		}
		helpers.AppendDomainEvent(GetTestStorage().DomainEvents(), "consent.grant.revoked", &principal, at, attributes)
	}

	revokeWithNames := func() {
		GinkgoHelper()
		revoke(revokedAt,
			helpers.EventReference{Type: "agent", ID: id.NewAgentID().String(), DisplayName: "Data Analysis Assistant"},
			helpers.EventReference{Type: "permission_set", ID: id.NewPermissionSetID().String(), DisplayName: "GitHub Read Access"},
			helpers.EventReference{Type: "service", ID: id.NewServiceID().String(), DisplayName: "GitHub Production"},
		)
	}

	// revokeEachMinute stores the revocations and returns their instants, newest first.
	revokeEachMinute := func(count int) []string {
		GinkgoHelper()
		instants := make([]string, count)
		for i := range count {
			at := revokedAt.Add(time.Duration(i) * time.Minute)
			revoke(at, helpers.EventReference{Type: "agent", ID: id.NewAgentID().String(), DisplayName: "Data Analysis Assistant"})
			instants[i] = at.Format(time.RFC3339Nano)
		}
		slices.Reverse(instants)
		return instants
	}

	navigationLinks := func() ([]string, error) { return activity.NavigationLinks(ctx) }
	entryInstants := func() ([]string, error) { return activity.EntryInstants(ctx) }
	statusText := func() (string, error) { return activity.StatusText(ctx) }
	controls := func() ([]string, error) { return activity.Controls(ctx) }
	pageNotFound := func() (bool, error) { return activity.HasHeading(ctx, "Page Not Found") }

	open := func(address string) {
		GinkgoHelper()
		Expect(activity.Navigate(ctx, address)).To(Succeed())
	}

	switchOn := func() {
		GinkgoHelper()
		open("/delegations?feature.activity=on")
		Eventually(navigationLinks, activityWait, activityPolling).Should(ContainElement(activityLink))
	}

	expectHidden := func() {
		GinkgoHelper()
		Eventually(pageNotFound, activityWait, activityPolling).Should(BeTrue())
		Expect(navigationLinks()).To(Equal([]string{"Agent Delegations", "Tool Authorizations", "Third-Party Sessions"}))
	}

	screenshot := func(name string) {
		GinkgoHelper()
		Expect(activity.TakeScreenshot(ctx, name)).To(Succeed())
	}

	BeforeEach(func() {
		ctx = context.Background()
	})

	Context("when the deployment records activity and the user looks at the page (User Story 1)", func() {
		BeforeEach(func() {
			startBroker(true)
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US1.1 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show the Activity link and the revocation entry", func() {
			revokeWithNames()
			switchOn()
			Expect(navigationLinks()).To(Equal([]string{"Agent Delegations", "Tool Authorizations", "Third-Party Sessions", activityLink}))
			screenshot("activity_nav_link")

			Expect(activity.SelectNavigationLink(ctx, activityLink)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(HaveLen(1))
			Expect(activity.Address()).To(Equal("/activity"))
			Expect(activity.CurrentPageLink(ctx)).To(Equal(activityLink))
			Expect(activity.HasHeading(ctx, "Activity")).To(BeTrue())
			Expect(activity.IsOrderedList(ctx)).To(BeTrue())

			entries, err := activity.Entries(ctx)
			Expect(err).NotTo(HaveOccurred())
			entry := entries[0]
			Expect(entry.Title).To(Equal("Consent grant revoked"))
			Expect(entry.Time).To(Equal("Dec 2, 2026, 10:15 AM"))
			Expect(entry.Instant).To(Equal("2026-12-02T10:15:00.123456Z"))
			Expect(entry.Groups).To(Equal([]pages.ActivityGroup{
				{Label: "Agent", Names: "Data Analysis Assistant"},
				{Label: "Permission set", Names: "GitHub Read Access"},
				{Label: "Service", Names: "GitHub Production"},
			}))
			Expect(entry.Controls).To(BeZero(), "an entry is not a link and has no control")
			screenshot("activity_timeline_one_entry")
		})

		// Scenario US1.2 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show the empty state when the user has no activity", func() {
			switchOn()
			open("/activity")

			Eventually(statusText, activityWait, activityPolling).Should(Equal("No activity yet Changes to the access that you gave to agents appear here."))
			Expect(entryInstants()).To(BeEmpty())
			Expect(activity.AlertTexts(ctx)).To(BeEmpty())
			Expect(controls()).To(BeEmpty())
			screenshot("activity_timeline_empty")
		})

		// Scenario US1.3 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show the title and the time only for an entry without references", func() {
			revoke(revokedAt)
			switchOn()
			open("/activity")

			Eventually(entryInstants, activityWait, activityPolling).Should(HaveLen(1))
			entries, err := activity.Entries(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(entries[0].Text).To(Equal("Consent grant revoked Dec 2, 2026, 10:15 AM"))
			Expect(entries[0].Groups).To(BeEmpty())
			Expect(activity.MainText(ctx)).NotTo(MatchRegexp(uuidPattern))
			screenshot("activity_entry_without_references")
		})

		// Scenario US1.4 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show a display name with markup characters as plain text", func() {
			const name = `<img src=x onerror=alert(1)>Analyst`
			var dialogs atomic.Int32
			GetTestPage().OnDialog(func(dialog playwright.Dialog) {
				dialogs.Add(1)
				_ = dialog.Dismiss()
			})
			revoke(revokedAt, helpers.EventReference{Type: "agent", ID: id.NewAgentID().String(), DisplayName: name})
			switchOn()
			open("/activity")

			Eventually(entryInstants, activityWait, activityPolling).Should(HaveLen(1))
			entries, err := activity.Entries(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(entries[0].Groups).To(Equal([]pages.ActivityGroup{{Label: "Agent", Names: name}}))
			Expect(entries[0].Images).To(BeZero())
			Consistently(dialogs.Load, activityStaysOff, activityPolling).Should(BeZero())
			screenshot("activity_entry_name_as_text")
		})

		// Scenario US1.5 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show the loading state until the first response arrives", func() {
			switchOn()
			requests.Hold()
			open("/activity")

			Eventually(requests.Count, activityWait, activityPolling).Should(Equal(1))
			Expect(statusText()).To(Equal("Loading activity"))
			Expect(activity.IsStatusVisible(ctx, "Loading activity")).To(BeTrue())
			Expect(activity.MainText(ctx)).NotTo(ContainSubstring("No activity yet"))
			screenshot("activity_timeline_loading")

			Expect(requests.Release()).To(Succeed())
			Eventually(statusText, activityWait, activityPolling).Should(ContainSubstring("No activity yet"))
			Expect(statusText()).NotTo(ContainSubstring("Loading activity"))
		})

		// Scenario US1.6 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 1)
		It("should show the timeline when the address is entered in a new tab", func() {
			revokeWithNames()
			switchOn()
			tab, err := GetTestContext().NewPage()
			Expect(err).NotTo(HaveOccurred())
			openBrowserPage(tab)
			open("/activity")

			Eventually(entryInstants, activityWait, activityPolling).Should(Equal([]string{"2026-12-02T10:15:00.123456Z"}))
			Expect(activity.CurrentPageLink(ctx)).To(Equal(activityLink))
			Expect(activity.MainText(ctx)).To(And(ContainSubstring("Consent grant revoked"), ContainSubstring("Data Analysis Assistant")))
			screenshot("activity_timeline_direct_address")
		})
	})

	Context("when the deployment records activity and the user switches the page (User Story 2)", func() {
		BeforeEach(func() {
			startBroker(true)
			revokeWithNames()
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US2.1 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should hide the link and the page by default and send no activity request", func() {
			open("/")
			Expect(navigationLinks()).To(Equal([]string{"Agent Delegations", "Tool Authorizations", "Third-Party Sessions"}))

			open("/activity")
			expectHidden()
			Consistently(requests.Count, activityStaysOff, activityPolling).Should(BeZero())
			screenshot("activity_hidden_page_not_found")
		})

		// Scenario US2.2 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should switch the page on with the parameter and clean the address", func() {
			open("/approvals")
			var documentLoads atomic.Int32
			GetTestPage().OnRequest(func(request playwright.Request) {
				if request.IsNavigationRequest() {
					documentLoads.Add(1)
				}
			})
			open("/delegations?feature.activity=on&ref=mail")
			Eventually(navigationLinks, activityWait, activityPolling).Should(ContainElement(activityLink))
			Expect(activity.Address()).To(Equal("/delegations?ref=mail"))
			Expect(documentLoads.Load()).To(BeEquivalentTo(1), "the switch needs no further page load")
			screenshot("activity_switched_on")

			Expect(activity.Back(ctx)).To(Succeed())
			Expect(activity.Address()).To(Equal("/approvals"))
			Expect(activity.Forward(ctx)).To(Succeed())
			Expect(activity.Address()).To(Equal("/delegations?ref=mail"))

			Expect(activity.SelectNavigationLink(ctx, activityLink)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal([]string{"2026-12-02T10:15:00.123456Z"}))
		})

		// Scenario US2.3 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should keep the choice in a new tab of the same browser", func() {
			switchOn()
			tab, err := GetTestContext().NewPage()
			Expect(err).NotTo(HaveOccurred())
			Expect(GetTestPage().Close()).To(Succeed())
			openBrowserPage(tab)

			open("/")
			Eventually(navigationLinks, activityWait, activityPolling).Should(ContainElement(activityLink))
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal([]string{"2026-12-02T10:15:00.123456Z"}))
			screenshot("activity_choice_kept")
		})

		// Scenario US2.4 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should switch the page off with the parameter and keep it off after a reload", func() {
			switchOn()
			open("/activity?feature.activity=off")
			expectHidden()
			Expect(activity.Address()).To(Equal("/activity"))

			Expect(activity.Reload(ctx)).To(Succeed())
			expectHidden()
			Expect(activity.Address()).To(Equal("/activity"))
			Consistently(requests.Count, activityStaysOff, activityPolling).Should(BeZero())
			screenshot("activity_switched_off")
		})

		// Scenario US2.5 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should not change the browser of another user", func() {
			switchOn()

			bob, err := suiteCtx.Browser.NewContext(playwright.BrowserNewContextOptions{
				Viewport:         &playwright.Size{Width: 1280, Height: 720},
				Locale:           playwright.String("en-US"),
				TimezoneId:       playwright.String("UTC"),
				ExtraHttpHeaders: map[string]string{"X-Remote-User": fixtures.AnotherPrincipal().String()},
			})
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() error { return bob.Close() })
			bobPage, err := bob.NewPage()
			Expect(err).NotTo(HaveOccurred())
			openBrowserPage(bobPage)

			open("/")
			Expect(navigationLinks()).To(Equal([]string{"Agent Delegations", "Tool Authorizations", "Third-Party Sessions"}))
			open("/activity")
			expectHidden()
			screenshot("activity_other_user_hidden")
		})

		// Scenario US2.6 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 2)
		It("should ignore other values, repeated parameters, and unknown names", func() {
			addresses := []string{
				"/delegations?feature.activity=yes",
				"/delegations?feature.activity=ON",
				"/delegations?feature.activity=on&feature.activity=off",
				"/delegations?feature.other=on",
			}
			for _, address := range addresses {
				open(address)
				Expect(navigationLinks()).NotTo(ContainElement(activityLink), "flag off: %s", address)
			}
			screenshot("activity_ignored_flag_off")

			switchOn()
			for _, address := range addresses {
				open(address)
				Expect(navigationLinks()).To(ContainElement(activityLink), "flag on: %s", address)
			}
			screenshot("activity_ignored_flag_on")
		})
	})

	Context("when the user has a long history (User Story 3)", func() {
		BeforeEach(func() {
			startBroker(true)
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US3.1 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 3)
		It("should add older entries below and show the end of the history", func() {
			instants := revokeEachMinute(30)
			switchOn()
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))
			Expect(controls()).To(Equal([]string{loadOlder}))
			screenshot("activity_first_page")

			Expect(activity.ActivateControl(ctx, loadOlder)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(controls()).To(BeEmpty())
			Expect(activity.FooterText(ctx)).To(Equal("No older activity"))
			screenshot("activity_end_of_history")
		})

		// Scenario US3.2 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 3)
		It("should send one request when the control is activated two times", func() {
			instants := revokeEachMinute(30)
			switchOn()
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))

			requests.Hold()
			Expect(activity.TabToControl(ctx, loadOlder)).To(Succeed())
			Expect(activity.PressKey(ctx, "Enter")).To(Succeed())
			Expect(activity.PressKey(ctx, "Enter")).To(Succeed())
			Eventually(controls, activityWait, activityPolling).Should(Equal([]string{loadingOlder}))
			Eventually(requests.OlderCount, activityWait, activityPolling).Should(Equal(1))
			Consistently(requests.OlderCount, activityStaysOff, activityPolling).Should(Equal(1))
			screenshot("activity_loading_older")

			Expect(requests.Release()).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(requests.OlderCount()).To(Equal(1))
		})

		// Scenario US3.3 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 3)
		It("should keep at most 200 entries and send 8 requests", func() {
			instants := revokeEachMinute(201)
			switchOn()
			open("/activity")
			for shown := 25; shown < 200; shown += 25 {
				Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:shown]))
				Expect(activity.ActivateControl(ctx, loadOlder)).To(Succeed())
			}
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:200]))
			Expect(controls()).To(BeEmpty())
			Expect(activity.FooterText(ctx)).To(Equal("Showing your 200 most recent events. Older activity is not shown."))
			Consistently(requests.Count, activityStaysOff, activityPolling).Should(Equal(8))
			screenshot("activity_limit_reached")
		})

		// Scenario US3.4 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 3)
		It("should keep the entries in place, move focus to the first new entry, and announce the result", func() {
			instants := revokeEachMinute(30)
			switchOn()
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))
			Expect(activity.RememberEntries(ctx)).To(Succeed())

			Expect(activity.TabToControl(ctx, loadOlder)).To(Succeed())
			Expect(activity.PressKey(ctx, "Enter")).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(activity.KeptEntries(ctx)).To(Equal(25))
			Expect(activity.FocusedEntry(ctx)).To(Equal(25), "the first new entry is the 26th")
			Expect(statusText()).To(Equal("5 older events loaded"))
			screenshot("activity_focus_first_new_entry")
		})
	})

	Context("when a request fails or the user leaves the page (User Story 4)", func() {
		BeforeEach(func() {
			startBroker(true)
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US4.1 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 4)
		It("should show an error with a retry control when the first request fails", func() {
			revokeWithNames()
			switchOn()
			requests.FailNext(http.StatusInternalServerError)
			open("/activity")

			Eventually(func() ([]string, error) { return activity.AlertTexts(ctx) }, activityWait, activityPolling).
				Should(Equal([]string{"Activity could not be loaded."}))
			Expect(controls()).To(Equal([]string{tryAgain}))
			Expect(entryInstants()).To(BeEmpty())
			Expect(activity.MainText(ctx)).NotTo(ContainSubstring("synthetic failure detail"))
			screenshot("activity_first_request_failed")

			Expect(activity.ActivateControl(ctx, tryAgain)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal([]string{"2026-12-02T10:15:00.123456Z"}))
			Expect(activity.AlertTexts(ctx)).To(BeEmpty())
			screenshot("activity_first_request_retried")
		})

		// Scenario US4.2 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 4)
		It("should keep the entries when a request for older activity fails", func() {
			instants := revokeEachMinute(30)
			switchOn()
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))

			requests.FailNext(http.StatusInternalServerError)
			Expect(activity.ActivateControl(ctx, loadOlder)).To(Succeed())
			Eventually(func() (string, error) { return activity.FooterText(ctx) }, activityWait, activityPolling).
				Should(Equal("Older activity could not be loaded. Try again"))
			Expect(activity.AlertTexts(ctx)).To(Equal([]string{"Older activity could not be loaded."}))
			Expect(entryInstants()).To(Equal(instants[:25]))
			screenshot("activity_older_request_failed")

			Expect(activity.ActivateControl(ctx, tryAgain)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(activity.AlertTexts(ctx)).To(BeEmpty())
			screenshot("activity_older_request_retried")
		})

		// Scenario US4.4 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 4)
		It("should ignore a response that arrives after the user left the page", func() {
			revokeWithNames()
			switchOn()
			requests.Hold()
			open("/activity")
			Eventually(requests.Count, activityWait, activityPolling).Should(Equal(1))

			Expect(activity.SelectNavigationLink(ctx, "Agent Delegations")).To(Succeed())
			Eventually(activity.Address, activityWait, activityPolling).Should(Equal("/delegations"))
			// The address changes first. The activity page stays until the code of the next page is there.
			Eventually(func() (bool, error) { return activity.HasHeading(ctx, "My Agent Delegations") }, activityWait, activityPolling).Should(BeTrue())
			Expect(requests.FailHeld(http.StatusInternalServerError)).To(Succeed())
			Consistently(func() (string, error) { return activity.MainText(ctx) }, activityStaysOff, activityPolling).
				ShouldNot(ContainSubstring("could not be loaded"))
			Expect(activity.CurrentPageLink(ctx)).To(Equal("Agent Delegations"))
			Expect(entryInstants()).To(BeEmpty())
			screenshot("activity_left_page_no_error")
		})
	})

	Context("when the deployment does not record activity (User Story 4)", func() {
		BeforeEach(func() {
			startBroker(false)
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US4.3 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 4)
		It("should show that activity is not available when the ledger is off", func() {
			switchOn()
			Expect(requests.Count()).To(BeZero())
			Expect(activity.SelectNavigationLink(ctx, activityLink)).To(Succeed())

			Eventually(statusText, activityWait, activityPolling).Should(Equal("Activity is not available. This installation does not offer activity."))
			Expect(navigationLinks()).To(ContainElement(activityLink))
			Expect(entryInstants()).To(BeEmpty())
			Expect(controls()).To(BeEmpty())
			Expect(pageNotFound()).To(BeFalse())
			Consistently(requests.Count, activityStaysOff, activityPolling).Should(Equal(1))
			screenshot("activity_not_available")
		})
	})

	Context("when the viewport is narrow or motion is reduced (User Story 5)", func() {
		var instants []string

		BeforeEach(func() {
			startBroker(true)
			instants = revokeEachMinute(29)
			newest := revokedAt.Add(29 * time.Minute)
			revoke(newest,
				helpers.EventReference{Type: "agent", ID: id.NewAgentID().String(), DisplayName: "Data Analysis Assistant for the Quarterly Finance Review"},
				helpers.EventReference{Type: "permission_set", ID: id.NewPermissionSetID().String(), DisplayName: "GitHub_Read_Access_For_All_Repositories_Of_The_Organization"},
				helpers.EventReference{Type: "service", ID: id.NewServiceID().String(), DisplayName: "GitHub Production"},
			)
			instants = slices.Insert(instants, 0, newest.Format(time.RFC3339Nano))
			openBrowserPage(GetTestPage())
		})

		AfterEach(func() {
			Expect(requests.Err()).NotTo(HaveOccurred())
		})

		// Scenario US5.1 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 5)
		It("should work at viewport widths of 320 and 1024 CSS pixels", func() {
			switchOn()
			Expect(activity.SetViewport(ctx, 320, 720)).To(Succeed())
			open("/activity")
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))
			Expect(activity.HorizontalOverflow(ctx)).To(BeEmpty())
			Expect(activity.CutOffTexts(ctx)).To(BeEmpty())
			Expect(controls()).To(Equal([]string{loadOlder}))
			screenshot("activity_narrow_viewport")

			Expect(activity.ActivateControl(ctx, loadOlder)).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(activity.HorizontalOverflow(ctx)).To(BeEmpty())
			Expect(activity.CutOffTexts(ctx)).To(BeEmpty())
			screenshot("activity_narrow_viewport_loaded")

			Expect(activity.SetViewport(ctx, 1024, 720)).To(Succeed())
			Eventually(func() (bool, error) { return activity.IsNavigationLinkVisible(ctx, activityLink) }, activityWait, activityPolling).Should(BeTrue())
			Expect(activity.DocumentOverflow(ctx)).To(BeZero())
			screenshot("activity_navigation_1024")
		})

		// Scenario US5.2 from specs/20261218-162810-activity-timeline-ui/spec.md (User Story 5)
		It("should run no animation with the reduced-motion preference", func() {
			Expect(activity.PreferReducedMotion(ctx)).To(Succeed())
			switchOn()
			requests.Hold()
			open("/activity")
			Eventually(requests.Count, activityWait, activityPolling).Should(Equal(1))
			Expect(activity.VisiblePlaceholders(ctx)).To(BeNumerically(">", 0))
			Expect(activity.IsStatusVisible(ctx, "Loading activity")).To(BeTrue())
			Expect(activity.RunningAnimations(ctx)).To(BeEmpty())
			screenshot("activity_reduced_motion_loading")

			Expect(requests.Release()).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants[:25]))
			Expect(activity.RunningAnimations(ctx)).To(BeEmpty())

			requests.Hold()
			Expect(activity.ActivateControl(ctx, loadOlder)).To(Succeed())
			Eventually(controls, activityWait, activityPolling).Should(Equal([]string{loadingOlder}))
			Expect(activity.RunningAnimations(ctx)).To(BeEmpty())
			screenshot("activity_reduced_motion_loading_older")

			Expect(requests.Release()).To(Succeed())
			Eventually(entryInstants, activityWait, activityPolling).Should(Equal(instants))
			Expect(activity.RunningAnimations(ctx)).To(BeEmpty())
		})
	})
})
