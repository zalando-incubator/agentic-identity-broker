import * as a11yAnnotations from '@storybook/addon-a11y/preview';
import { composeStories, setProjectAnnotations } from '@storybook/react';
import { screen } from '@testing-library/react';
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import preview from '../../../.storybook/preview';
import { activityApi } from '../../services/api/activity';
import { consentApi } from '../../services/api/consent';
import * as timelineStories from './ActivityTimeline.stories';

vi.mock('../../styles/index.css', () => ({}));
vi.mock('../../services/api/activity', () => ({ activityApi: { list: vi.fn() } }));
vi.mock('../../services/api/consent', () => ({ consentApi: { getUserInfo: vi.fn() } }));

interface ComposedStory {
  run(): Promise<void>;
  parameters: { a11y?: { test?: string } };
  reporting: {
    reports: { type: string; status: string; result: { violations?: { id: string }[] } }[];
  };
}

const compose = (module: unknown) =>
  composeStories(module as typeof timelineStories) as unknown as Record<string, ComposedStory>;

/** The rules that the accessibility addon of Storybook reports as violated. */
async function violationsOf(story: ComposedStory) {
  await story.run();
  const reports = story.reporting.reports.filter((report) => report.type === 'a11y');
  expect(reports).toHaveLength(1);
  const violations = reports[0].result.violations?.map((violation) => violation.id);
  expect(reports[0].status).toBe(violations?.length === 0 ? 'passed' : 'failed');
  return violations;
}

/** Every rule still runs. Axe only describes no passing element, which takes minutes in jsdom. */
const violationsOnly = {
  parameters: { a11y: { options: { resultTypes: ['violations'] } } },
};

const LONGEST_NAME = 255;

const shownNames = () =>
  screen.getAllByRole('definition').flatMap((group) => group.textContent?.split(', '));

const expected: [
  name: string,
  entries: number,
  text: RegExp,
  checkContent?: () => void,
][] = [
  ['Loading', 0, /^Loading activity$/],
  ['NoActivity', 0, /^No activity yet$/],
  ['EntriesWithReferences', 1, /^GitHub Production$/],
  ['EntryWithoutReferences', 1, /^No older activity$/],
  ['SeveralReferencesOfOneType', 1, /^Services$/],
  ['UnknownEvent', 1, /^No older activity$/],
  ['OlderAvailable', 25, /^Load older activity$/],
  ['LoadingOlder', 25, /^Loading older activity$/],
  ['OlderFailed', 25, /^Older activity could not be loaded\.$/],
  ['FirstRequestFailed', 0, /^Activity could not be loaded\.$/],
  ['LimitReached', 200, /^Showing your 200 most recent events\./],
  ['EndOfHistory', 30, /^No older activity$/],
  ['NotAvailable', 0, /^Activity is not available\.$/],
  [
    'ManyReferences',
    200,
    /^Showing your 200 most recent events\./,
    () => {
      const names = shownNames();
      expect(names).toHaveLength(200 * 64);
      expect(names.every((name) => name?.length === LONGEST_NAME)).toBe(true);
    },
  ],
  [
    'LongName',
    1,
    /^No older activity$/,
    () => expect(shownNames()).toEqual([expect.stringMatching(new RegExp(`^\\S{${LONGEST_NAME}}$`))]),
  ],
];

describe('ActivityTimeline stories', () => {
  beforeAll(() => {
    setProjectAnnotations([preview, a11yAnnotations, violationsOnly]);
  });

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('has exactly the stories of the contract', () => {
    expect(Object.keys(compose(timelineStories)).sort()).toEqual(
      expected.map(([name]) => name).sort(),
    );
  });

  it.each(expected)(
    '%s shows its state without a request and without a violation',
    async (name, entries, text, checkContent) => {
      const story = compose(timelineStories)[name];
      expect(story).toBeDefined();
      expect(story.parameters.a11y?.test).toBe('error');

      expect(await violationsOf(story)).toEqual([]);

      expect(screen.getByText(text)).toBeInTheDocument();
      expect(screen.queryAllByTestId('activity-entry')).toHaveLength(entries);
      checkContent?.();
      expect(activityApi.list).not.toHaveBeenCalled();
      expect(consentApi.getUserInfo).not.toHaveBeenCalled();
    },
    60_000,
  );

  it('finds a violation in a story that has one', async () => {
    const { Violating } = compose({
      default: { title: 'Violating' },
      Violating: {
        parameters: { a11y: { test: 'error' } },
        render: () => <button type="button" />,
      },
    });
    expect(await violationsOf(Violating)).toEqual(['button-name']);
  });
});
