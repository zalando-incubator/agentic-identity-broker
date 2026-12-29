/**
 * ActivityTimeline Stories
 *
 * One story for each state of the Activity Timeline. The states are fixed, so no story sends a
 * request. ActivityTimeline.stories.test.tsx runs each story with the accessibility check.
 */

import type { Meta, StoryObj } from '@storybook/react';
import type { TimelineState, TimelineStatus } from '@hooks/useActivityTimeline';
import type { ActivityEntry, EventReference } from '../../types/activity';
import { ActivityTimeline } from './ActivityTimeline';

const LONGEST_NAME = 255;
const MOST_REFERENCES = 64;
const NEWEST = Date.parse('2026-12-02T10:15:00Z');

const uuid = (number: number) =>
  `00000000-0000-4000-8000-${String(number).padStart(12, '0')}`;

const reference = (
  type: string,
  display_name: string,
  number = 1,
): EventReference => ({ type, id: uuid(number), display_name });

const agent = reference('agent', 'Data Analysis Assistant');
const permissionSet = reference('permission_set', 'GitHub Read Access');
const service = reference('service', 'GitHub Production');

/** Entry 0 is the newest, and each further entry is one minute older. */
const entry = (
  number: number,
  references?: EventReference[],
  event = 'consent.grant.revoked',
): ActivityEntry => ({
  id: uuid(number),
  event,
  occurred_at: new Date(NEWEST - number * 60_000).toISOString(),
  attributes: references ? { references } : {},
});

const history = (
  count: number,
  referencesOf: (number: number) => EventReference[] = () => [
    agent,
    permissionSet,
    service,
  ],
) =>
  Array.from({ length: count }, (_, number) =>
    entry(number, referencesOf(number)),
  );

const state = (
  status: TimelineStatus,
  entries: ActivityEntry[] = [],
): TimelineState => ({ status, entries, addedCount: 0 });

const longestReferences = (entryNumber: number) =>
  Array.from({ length: MOST_REFERENCES }, (_, index) => {
    const type = ['agent', 'permission_set', 'service'][index % 3];
    const name = `Name ${entryNumber}-${index} `.padEnd(LONGEST_NAME, 'long name ');
    return reference(type, `${name.slice(0, -1)}.`, index);
  });

const meta = {
  title: 'Activity/ActivityTimeline',
  component: ActivityTimeline,
  parameters: {
    layout: 'padded',
    a11y: { test: 'error' },
  },
  args: {
    onLoadOlder: () => {},
    onRetry: () => {},
  },
} satisfies Meta<typeof ActivityTimeline>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Loading: Story = { args: { state: state('loading') } };

export const NoActivity: Story = { args: { state: state('empty') } };

export const EntriesWithReferences: Story = {
  args: { state: state('end', [entry(0, [agent, permissionSet, service])]) },
};

export const EntryWithoutReferences: Story = {
  args: { state: state('end', [entry(0)]) },
};

export const SeveralReferencesOfOneType: Story = {
  args: {
    state: state('end', [
      entry(0, [
        agent,
        reference('agent', 'Document Processor', 2),
        service,
        reference('service', 'Atlas Files', 2),
      ]),
    ]),
  },
};

/** The generic entry needs no knowledge of the event. */
export const UnknownEvent: Story = {
  args: {
    state: state('end', [entry(0, [agent], 'agent.access_review.completed')]),
  },
};

export const OlderAvailable: Story = {
  args: { state: state('ready', history(25)) },
};

export const LoadingOlder: Story = {
  args: { state: state('loadingOlder', history(25)) },
};

export const OlderFailed: Story = {
  args: { state: state('olderFailed', history(25)) },
};

export const FirstRequestFailed: Story = { args: { state: state('failed') } };

export const LimitReached: Story = {
  args: { state: state('limitReached', history(200)) },
};

export const EndOfHistory: Story = {
  args: { state: state('end', history(30)) },
};

export const NotAvailable: Story = { args: { state: state('notAvailable') } };

/** The largest page that the API permits: about 3.3 MB of names. */
export const ManyReferences: Story = {
  args: { state: state('limitReached', history(200, longestReferences)) },
};

/** A name without a space wraps inside the entry. */
export const LongName: Story = {
  args: {
    state: state('end', [
      entry(0, [reference('agent', 'x'.repeat(LONGEST_NAME))]),
    ]),
  },
  decorators: [
    (Story) => (
      <div style={{ width: '320px' }}>
        <Story />
      </div>
    ),
  ],
};
