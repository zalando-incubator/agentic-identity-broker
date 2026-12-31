import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiCache } from '@services/api/cache';
import { apiClient } from '@services/api/client';
import type { ActivityEntry, ActivityPage as ActivityResponse } from '../types/activity';
import type { UserInfo } from '../types/consent';
import ActivityPage from './ActivityPage';

vi.mock('@services/api/client', () => ({ apiClient: { get: vi.fn() } }));

const alice: UserInfo = { principal: 'alice@example.com', displayName: 'Alice Smith' };
const bob: UserInfo = { principal: 'bob@example.com', displayName: 'Bob Jones' };

const entry = (owner: string, number: number): ActivityEntry => ({
  id: `${owner}-${number}`,
  event: `${owner}.event_${number}`,
  occurred_at: '2026-12-02T10:15:00Z',
  attributes: {},
});

const alicePage: ActivityResponse = {
  data: [entry('alice', 1), entry('alice', 2)],
  next_cursor: 'cursor-of-alice',
};
const bobPage: ActivityResponse = { data: [entry('bob', 1), entry('bob', 2)] };
const bobOlderPage: ActivityResponse = { data: [entry('bob', 3)] };

type Answer<T> = T | { fails: number };

/** The broker: the last answer of each list repeats. */
let users: Answer<UserInfo>[];
let activity: Answer<ActivityResponse>[];
let cursors: (string | undefined)[];

const next = <T,>(answers: Answer<T>[]): T => {
  const answer = answers.length > 1 ? answers.shift()! : answers[0];
  if (typeof answer === 'object' && answer !== null && 'fails' in answer) {
    throw { status: answer.fails, code: 'CODE', message: 'detail' };
  }
  return answer as T;
};

/** Every combination of header and entries that the document showed. */
let shown: string[];
let observer: MutationObserver;

const names = () =>
  [alice, bob].map((user) => user.displayName).filter((name) => screen.queryByText(name));
const titles = () =>
  screen.queryAllByTestId('activity-entry').map((item) => item.firstElementChild?.textContent);

const openPage = () => {
  render(
    <MemoryRouter initialEntries={['/activity']}>
      <ActivityPage />
    </MemoryRouter>,
  );
};

const waitForPage = async (user: UserInfo, expected: string[]) => {
  await waitFor(() => expect(titles()).toEqual(expected));
  expect(names()).toEqual([user.displayName]);
};

const hidePage = () => window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }));
const restorePage = () =>
  act(async () => void window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })));

const aliceTitles = ['Alice event 1', 'Alice event 2'];
const bobTitles = ['Bob event 1', 'Bob event 2'];

describe('ActivityPage', () => {
  beforeEach(() => {
    users = [alice];
    activity = [alicePage];
    cursors = [];
    shown = [];
    apiCache.clear();
    apiCache.set('/me', alice, 5 * 60 * 1000);
    vi.mocked(apiClient.get).mockReset().mockImplementation(async (url, config) => {
      if (url === '/me') return { data: { data: next(users) } };
      if (url === '/me/activity') {
        cursors.push(config?.params.cursor);
        return { data: next(activity) };
      }
      throw new Error(`unexpected request: ${url}`);
    });
    observer = new MutationObserver(() => {
      const text = document.body.textContent ?? '';
      shown.push(
        ['Alice Smith', 'Bob Jones', 'Alice event', 'Bob event']
          .filter((part) => text.includes(part))
          .join(' + '),
      );
    });
    observer.observe(document.body, { childList: true, subtree: true, characterData: true });
  });

  afterEach(() => {
    observer.disconnect();
    apiCache.clear();
    for (const combination of shown) {
      expect(['', 'Alice Smith', 'Bob Jones', 'Alice Smith + Alice event', 'Bob Jones + Bob event']).toContain(
        combination,
      );
    }
  });

  it('shows the new user only after a restore from the back/forward cache', async () => {
    openPage();
    await waitForPage(alice, aliceTitles);

    hidePage();
    expect(names()).toEqual([]);
    expect(titles()).toEqual([]);

    users = [bob];
    activity = [bobPage];
    await restorePage();
    await waitForPage(bob, bobTitles);
    expect(cursors).toEqual([undefined, undefined]);
  });

  it('never mixes two users when the user changes before older activity', async () => {
    openPage();
    await waitForPage(alice, aliceTitles);

    users = [bob];
    activity = [bobOlderPage, bobPage];
    await userEvent.setup().click(screen.getByRole('button', { name: 'Load older activity' }));
    await waitForPage(bob, bobTitles);
    expect(cursors).toEqual([undefined, 'cursor-of-alice', undefined]);
  });

  it('never mixes two users when the user changes before a retry for older activity', async () => {
    const user = userEvent.setup();
    activity = [alicePage, { fails: 500 }];
    openPage();
    await waitForPage(alice, aliceTitles);
    await user.click(screen.getByRole('button', { name: 'Load older activity' }));
    await screen.findByText('Older activity could not be loaded.');

    users = [bob];
    activity = [bobOlderPage, bobPage];
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitForPage(bob, bobTitles);
    expect(cursors).toEqual([undefined, 'cursor-of-alice', 'cursor-of-alice', undefined]);
  });

  it('shows the signed-in user and not the cached one', async () => {
    users = [bob];
    activity = [bobPage];
    openPage();
    await waitForPage(bob, bobTitles);
    expect(apiCache.get('/me')).toEqual(alice);
  });

  describe('when the user changes between the first read and the first response', () => {
    const changeDuringVisit = () => {
      users = [alice, bob];
      activity = [bobPage];
      cursors = [];
    };

    it('on open', async () => {
      changeDuringVisit();
      openPage();
      await waitForPage(bob, bobTitles);
      expect(cursors).toEqual([undefined, undefined]);
    });

    it('after a restore', async () => {
      openPage();
      await waitForPage(alice, aliceTitles);
      hidePage();
      changeDuringVisit();
      await restorePage();
      await waitForPage(bob, bobTitles);
      expect(cursors).toEqual([undefined, undefined]);
    });

    it('after a retry of the first request', async () => {
      activity = [{ fails: 500 }];
      openPage();
      await screen.findByText('Activity could not be loaded.');
      changeDuringVisit();
      await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
      await waitForPage(bob, bobTitles);
      expect(cursors).toEqual([undefined, undefined]);
    });
  });
});
