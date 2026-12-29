import { render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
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

const statusRegion = () => screen.getByRole('status');
const footer = () => screen.queryByTestId('activity-footer');
const shownTitles = () =>
  screen
    .queryAllByTestId('activity-entry')
    .map((item) => item.firstElementChild?.textContent);

describe('ActivityTimeline', () => {
  it.each<[TimelineStatus, number]>([
    ['loading', 0],
    ['empty', 0],
    ['ready', 25],
    ['end', 3],
  ])('has exactly one status region in the state %s', (status, count) => {
    render(timeline(stateOf(status, { entries: entries(count) })));
    expect(statusRegion()).toHaveAttribute('data-testid', 'activity-status');
  });

  it('keeps the status region when the state changes', () => {
    const { rerender } = render(timeline(stateOf('loading')));
    const region = statusRegion();
    rerender(timeline(stateOf('end', { entries: entries(1) })));
    expect(statusRegion()).toBe(region);
    expect(region).toHaveTextContent(/^$/);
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
});
