import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { TimelineState, TimelineStatus } from '@hooks/useActivityTimeline';
import type { ActivityEntry } from '../../types/activity';
import { ActivityTimeline } from './ActivityTimeline';

const entries = (count: number, from = 0): ActivityEntry[] =>
  Array.from({ length: count }, (_, index) => ({
    id: `entry-${from + index}`,
    event: `event.number_${from + index}`,
    occurred_at: '2026-12-02T10:15:00Z',
    attributes: {},
  }));

const stateOf = (
  status: TimelineStatus,
  overrides: Partial<TimelineState> = {},
): TimelineState => ({ status, entries: [], addedCount: 0, ...overrides });

const onLoadOlder = vi.fn();
const onRetry = vi.fn();

const timeline = (state: TimelineState) => (
  <ActivityTimeline state={state} onLoadOlder={onLoadOlder} onRetry={onRetry} />
);

const button = (name: string) => screen.getByRole('button', { name });
const region = () => screen.getByTestId('activity-status').parentElement;

const statusRegion = () => screen.getByRole('status');
const footer = () => screen.queryByTestId('activity-footer');
const shownTitles = () =>
  screen
    .queryAllByTestId('activity-entry')
    .map((item) => item.firstElementChild?.textContent);

describe('ActivityTimeline', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it.each<[TimelineStatus, number]>([
    ['loading', 0],
    ['empty', 0],
    ['ready', 25],
    ['loadingOlder', 25],
    ['olderFailed', 25],
    ['end', 3],
    ['limitReached', 200],
    ['failed', 0],
    ['notAvailable', 0],
  ])('has exactly one status region in the state %s', (status, count) => {
    render(timeline(stateOf(status, { entries: entries(count) })));
    expect(statusRegion()).toHaveAttribute('data-testid', 'activity-status');
  });

  it('keeps the status region when the state changes', () => {
    const { rerender } = render(timeline(stateOf('loading')));
    const before = statusRegion();
    rerender(timeline(stateOf('end', { entries: entries(1) })));
    expect(statusRegion()).toBe(before);
    expect(before).toHaveTextContent(/^$/);
  });

  it('shows hidden placeholders and a status text while it loads', () => {
    render(timeline(stateOf('loading')));

    expect(statusRegion()).toHaveTextContent(/^Loading activity$/);
    const placeholders = screen.getAllByTestId('activity-placeholder');
    expect(placeholders.length).toBeGreaterThan(0);
    for (const placeholder of placeholders) {
      expect(placeholder).toHaveAttribute('aria-hidden', 'true');
      expect(placeholder).not.toHaveAttribute('role');
      expect(placeholder).not.toHaveAttribute('aria-label');
      expect(placeholder).not.toHaveAttribute('aria-live');
    }
    expect(screen.queryByText('No activity yet')).not.toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
    expect(footer()).not.toBeInTheDocument();
  });

  it('shows the empty state without a list or a control', () => {
    render(timeline(stateOf('empty')));

    expect(within(statusRegion()).getByText('No activity yet')).toBeInTheDocument();
    expect(
      within(statusRegion()).getByText(
        'Changes to the access that you gave to agents appear here.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('activity-placeholder')).not.toBeInTheDocument();
    expect(screen.queryByRole('list')).not.toBeInTheDocument();
    expect(footer()).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it.each<TimelineStatus>(['ready', 'end'])(
    'shows the entries in order in one list in the state %s',
    (status) => {
      render(timeline(stateOf(status, { entries: entries(3) })));

      const list = screen.getByTestId('activity-timeline');
      expect(list.tagName).toBe('OL');
      expect(list).toHaveAttribute('role', 'list');
      expect(shownTitles()).toEqual(['Event number 0', 'Event number 1', 'Event number 2']);
      expect(list.children).toHaveLength(3);
      expect(screen.queryByTestId('activity-placeholder')).not.toBeInTheDocument();
    },
  );

  it('shows the end of the history below the list', () => {
    render(timeline(stateOf('end', { entries: entries(1) })));
    expect(footer()).toHaveTextContent(/^No older activity$/);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  describe('older activity', () => {
    const ready = stateOf('ready', { entries: entries(25) });
    const loadingOlder = stateOf('loadingOlder', { entries: entries(25) });

    it.each<[string, (user: ReturnType<typeof userEvent.setup>) => Promise<void>]>([
      ['a click', (user) => user.click(button('Load older activity'))],
      ['the Enter key', (user) => user.keyboard('{Enter}')],
      ['the Space key', (user) => user.keyboard(' ')],
    ])('is requested with %s', async (_name, activate) => {
      const user = userEvent.setup();
      render(timeline(ready));
      expect(footer()).toContainElement(button('Load older activity'));
      await user.tab();
      expect(button('Load older activity')).toHaveFocus();
      await activate(user);
      expect(onLoadOlder).toHaveBeenCalledOnce();
      expect(onRetry).not.toHaveBeenCalled();
    });

    it('keeps the entries, the control, and its focus while it loads', async () => {
      const user = userEvent.setup();
      const { rerender } = render(timeline(ready));
      const control = button('Load older activity');
      control.focus();

      rerender(timeline(loadingOlder));
      expect(button('Loading older activity')).toBe(control);
      expect(control).toHaveFocus();
      expect(control).toHaveAttribute('aria-disabled', 'true');
      expect(control).not.toHaveAttribute('disabled');
      expect(control.querySelector('svg')).toBeNull();
      expect(shownTitles()).toHaveLength(25);

      await user.click(control);
      await user.keyboard('{Enter}');
      expect(onLoadOlder).not.toHaveBeenCalled();
      expect(onRetry).not.toHaveBeenCalled();

      rerender(timeline(ready));
      expect(control).not.toHaveAttribute('aria-disabled', 'true');
    });

    it.each([
      [5, '5 older events loaded'],
      [1, '1 older event loaded'],
    ])('adds %i below, moves focus to the first, and announces it', (count, text) => {
      const { rerender } = render(timeline(ready));
      const before = screen.getAllByTestId('activity-entry');
      button('Load older activity').focus();
      rerender(timeline(loadingOlder));
      const focus = vi.spyOn(HTMLElement.prototype, 'focus');
      try {
        rerender(
          timeline(
            stateOf('end', {
              entries: [...ready.entries, ...entries(count, 25)],
              firstNewId: 'entry-25',
              addedCount: count,
            }),
          ),
        );

        const after = screen.getAllByTestId('activity-entry');
        expect(after).toHaveLength(25 + count);
        before.forEach((item, index) => expect(after[index]).toBe(item));
        expect(after[25]).toHaveFocus();
        expect(focus).toHaveBeenCalledWith({ preventScroll: true });
        expect(statusRegion().textContent).toBe(text);
        expect(within(statusRegion()).getByText(text)).toHaveClass('sr-only');
      } finally {
        focus.mockRestore();
      }
    });

    it('announces nothing and keeps focus when nothing was added', () => {
      const { rerender } = render(timeline(ready));
      button('Load older activity').focus();
      rerender(timeline(loadingOlder));
      rerender(timeline(ready));
      expect(button('Load older activity')).toHaveFocus();
      expect(statusRegion()).toHaveTextContent(/^$/);
    });

    it.each<[string, TimelineState]>([
      [
        'entries were added',
        stateOf('end', { entries: entries(26), firstNewId: 'entry-25', addedCount: 1 }),
      ],
      ['the request failed', stateOf('olderFailed', { entries: entries(25) })],
      ['nothing was added', stateOf('end', { entries: entries(25) })],
      ['the entries were removed', stateOf('failed')],
    ])('keeps the focus of a user who left the timeline when %s', (_name, next) => {
      const page = (state: TimelineState) => (
        <>
          <a href="/sessions">Third-Party Sessions</a>
          {timeline(state)}
        </>
      );
      const { rerender } = render(page(ready));
      button('Load older activity').focus();
      rerender(page(loadingOlder));
      const link = screen.getByRole('link', { name: 'Third-Party Sessions' });
      link.focus();

      rerender(page(next));

      expect(link).toHaveFocus();
      expect(statusRegion().textContent).toBe(
        next.addedCount ? '1 older event loaded' : '',
      );
    });

    it('keeps the focus of a user who selected an entry while it loads', async () => {
      const user = userEvent.setup();
      const { rerender } = render(timeline(ready));
      button('Load older activity').focus();
      rerender(timeline(loadingOlder));
      const entry = screen.getAllByTestId('activity-entry')[3];
      await user.click(entry);
      expect(entry).toHaveFocus();

      rerender(
        timeline(
          stateOf('end', { entries: entries(26), firstNewId: 'entry-25', addedCount: 1 }),
        ),
      );

      expect(entry).toHaveFocus();
    });

    it('moves focus when a click on the control focused the timeline', () => {
      const { rerender } = render(timeline(loadingOlder));
      region()?.focus();
      rerender(
        timeline(
          stateOf('end', { entries: entries(26), firstNewId: 'entry-25', addedCount: 1 }),
        ),
      );
      expect(screen.getAllByTestId('activity-entry')[25]).toHaveFocus();
    });

    it.each<[TimelineStatus, string]>([
      ['end', 'No older activity'],
      ['limitReached', 'Showing your 200 most recent events. Older activity is not shown.'],
    ])('moves focus to the text of "%s" when nothing was added', (status, text) => {
      const { rerender } = render(timeline(ready));
      button('Load older activity').focus();
      rerender(timeline(loadingOlder));
      rerender(timeline(stateOf(status, { entries: entries(25) })));
      expect(footer()).toHaveTextContent(text);
      expect(screen.queryByRole('button')).not.toBeInTheDocument();
      expect(screen.getByText(text)).toHaveFocus();
      expect(screen.getByText(text)).toHaveAttribute('tabindex', '-1');
      expect(statusRegion()).toHaveTextContent(/^$/);
    });
  });

  describe('failures', () => {
    it('of the first request show an alert and a retry control, and move no focus', async () => {
      const { rerender } = render(timeline(stateOf('loading')));
      rerender(timeline(stateOf('failed')));

      expect(screen.getByRole('alert')).toHaveTextContent(/^Activity could not be loaded\.$/);
      expect(document.body).toHaveFocus();
      expect(screen.queryByRole('list')).not.toBeInTheDocument();
      expect(footer()).not.toBeInTheDocument();
      expect(statusRegion()).toHaveTextContent(/^$/);

      await userEvent.setup().click(button('Try again'));
      expect(onRetry).toHaveBeenCalledOnce();

      rerender(timeline(stateOf('loading')));
      expect(region()).toHaveFocus();
      expect(region()).toHaveAttribute('tabindex', '-1');
    });

    it('moves focus to the timeline when first-request retry starts without button focus', () => {
      const { rerender } = render(timeline(stateOf('failed')));
      fireEvent.click(button('Try again'));
      expect(onRetry).toHaveBeenCalledOnce();
      expect(button('Try again')).not.toHaveFocus();

      rerender(timeline(stateOf('loading')));
      expect(region()).toHaveFocus();
    });

    it('of a deployment without activity show no control', () => {
      render(timeline(stateOf('notAvailable')));
      expect(within(statusRegion()).getByText('Activity is not available.')).toBeInTheDocument();
      expect(
        within(statusRegion()).getByText('This installation does not offer activity.'),
      ).toBeInTheDocument();
      expect(screen.queryByRole('button')).not.toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      expect(screen.queryByText('Page Not Found')).not.toBeInTheDocument();
      expect(footer()).not.toBeInTheDocument();
    });

    it('of older activity keep the entries and move focus to the retry control', async () => {
      const { rerender } = render(timeline(stateOf('ready', { entries: entries(25) })));
      const control = button('Load older activity');
      rerender(timeline(stateOf('loadingOlder', { entries: entries(25) })));
      rerender(timeline(stateOf('olderFailed', { entries: entries(25) })));

      expect(shownTitles()).toHaveLength(25);
      const alert = screen.getByRole('alert');
      expect(alert).toHaveTextContent(/^Older activity could not be loaded\.$/);
      expect(footer()).toContainElement(alert);
      expect(button('Try again')).toBe(control);
      expect(control).toHaveFocus();
      expect(control).not.toHaveAttribute('aria-disabled', 'true');

      await userEvent.setup().keyboard('{Enter}');
      expect(onRetry).toHaveBeenCalledOnce();
      expect(onLoadOlder).not.toHaveBeenCalled();
    });

    it.each<TimelineStatus>(['loading', 'failed'])(
      'move focus to the timeline when older activity ends in "%s"',
      (status) => {
        const { rerender } = render(
          timeline(stateOf('loadingOlder', { entries: entries(25) })),
        );
        rerender(timeline(stateOf(status)));
        expect(region()).toHaveFocus();
      },
    );
  });

  describe('restored page', () => {
    it('moves focus to the timeline when the focused control was removed', () => {
      const { rerender } = render(timeline(stateOf('ready', { entries: entries(25) })));
      button('Load older activity').focus();
      rerender(timeline(stateOf('loading')));
      expect(region()).toHaveFocus();
    });

    it('does not move focus otherwise', () => {
      const { rerender } = render(timeline(stateOf('ready', { entries: entries(25) })));
      rerender(timeline(stateOf('loading')));
      expect(document.body).toHaveFocus();
    });
  });
});
