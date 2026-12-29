import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { activityApi } from '@services/api/activity';
import { consentApi } from '@services/api/consent';
import type { ActivityEntry, ActivityPage } from '../types/activity';
import type { UserInfo } from '../types/consent';
import { useActivityTimeline } from './useActivityTimeline';

vi.mock('@services/api/activity', () => ({ activityApi: { list: vi.fn() } }));
vi.mock('@services/api/consent', () => ({ consentApi: { getUserInfo: vi.fn() } }));

const alice: UserInfo = { principal: 'alice@example.com', displayName: 'Alice Smith' };
const bob: UserInfo = { principal: 'bob@example.com', displayName: 'Bob Jones' };

const list = vi.mocked(activityApi.list);
const getUserInfo = vi.mocked(consentApi.getUserInfo);

const entries = (count: number, from = 0): ActivityEntry[] =>
  Array.from({ length: count }, (_, index) => ({
    id: `entry-${from + index}`,
    event: 'consent.grant.revoked',
    occurred_at: '2026-12-02T10:15:00Z',
    attributes: {},
  }));

const page = (data: ActivityEntry[], next_cursor?: string): ActivityPage => ({
  data,
  ...(next_cursor !== undefined && { next_cursor }),
});

const ids = (items: ActivityEntry[]) => items.map((item) => item.id);

/** The cursor of each activity request, in order. */
const sentCursors = () => list.mock.calls.map(([options]) => options?.cursor);

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((onResolve, onReject) => {
    resolve = onResolve;
    reject = onReject;
  });
  return { promise, resolve, reject };
}

/** Lets every settled promise reach the hook. */
const settle = () => act(async () => void (await new Promise((done) => setTimeout(done, 0))));

/** Renders the hook and records every state that React rendered. */
function renderTimeline() {
  const seen: ReturnType<typeof useActivityTimeline>[] = [];
  const view = renderHook(() => {
    const timeline = useActivityTimeline();
    seen.push(timeline);
    return timeline;
  });
  return { ...view, seen };
}

beforeEach(() => {
  list.mockReset();
  getUserInfo.mockReset();
  getUserInfo.mockResolvedValue(alice);
});

describe('useActivityTimeline: first request', () => {
  it('reads the user first, then sends one request without a cursor', async () => {
    const user = deferred<UserInfo>();
    const response = deferred<ActivityPage>();
    getUserInfo.mockReturnValueOnce(user.promise);
    list.mockReturnValueOnce(response.promise);

    const { result } = renderTimeline();
    await settle();
    expect(getUserInfo).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ fresh: true }),
    );
    expect(list).not.toHaveBeenCalled();
    expect(result.current).toMatchObject({ status: 'loading', entries: [], user: null });

    user.resolve(alice);
    await settle();
    expect(sentCursors()).toEqual([undefined]);
    expect(result.current).toMatchObject({ status: 'loading', entries: [], user: alice });

    response.resolve(page(entries(3), 'cursor-1'));
    await settle();
    expect(result.current).toMatchObject({ status: 'ready', user: alice });
    expect(list).toHaveBeenCalledOnce();
  });

  it.each([
    ['empty', 'no entry', page([])],
    ['empty', 'no entry and a cursor', page([], 'cursor-1')],
    ['ready', 'entries and a cursor', page(entries(3), 'cursor-1')],
    ['end', 'entries and no cursor', page(entries(3))],
  ])('is "%s" after a response with %s', async (status, _name, response) => {
    list.mockResolvedValue(response);
    const { result } = renderTimeline();
    await waitFor(() => expect(result.current.status).toBe(status));
    expect(result.current.entries).toEqual(response.data);
    expect(result.current.addedCount).toBe(0);
    expect(result.current.firstNewId).toBeUndefined();
    expect(list).toHaveBeenCalledOnce();
  });

  it.each([
    ['with entries', page(entries(2)), 'end'],
    ['without entries', page([]), 'empty'],
  ])('stays "loading" until the user is confirmed, %s', async (_name, response, status) => {
    const confirmation = deferred<UserInfo>();
    getUserInfo.mockResolvedValueOnce(alice).mockReturnValueOnce(confirmation.promise);
    list.mockResolvedValue(response);

    const { result } = renderTimeline();
    await settle();
    expect(getUserInfo).toHaveBeenCalledTimes(2);
    expect(getUserInfo).toHaveBeenLastCalledWith(expect.objectContaining({ fresh: true }));
    expect(result.current).toMatchObject({ status: 'loading', entries: [] });

    confirmation.resolve(alice);
    await settle();
    expect(result.current.status).toBe(status);
  });

  it('discards the response of another user and starts one new visit', async () => {
    const confirmation = deferred<UserInfo>();
    const nextUser = deferred<UserInfo>();
    getUserInfo
      .mockResolvedValueOnce(alice)
      .mockReturnValueOnce(confirmation.promise)
      .mockReturnValueOnce(nextUser.promise)
      .mockResolvedValue(bob);
    list
      .mockResolvedValueOnce(page(entries(2, 100), 'foreign'))
      .mockResolvedValueOnce(page(entries(3)));

    const { result, seen } = renderTimeline();
    await settle();
    expect(result.current).toMatchObject({ status: 'loading', entries: [], user: alice });

    confirmation.resolve(bob);
    await settle();
    expect(result.current).toMatchObject({ status: 'loading', entries: [], user: null });
    expect(list).toHaveBeenCalledOnce();

    nextUser.resolve(bob);
    await settle();
    expect(result.current).toMatchObject({ status: 'end', user: bob });
    expect(ids(result.current.entries)).toEqual(ids(entries(3)));
    expect(seen.flatMap((state) => ids(state.entries))).not.toContain('entry-100');
    expect(sentCursors()).toEqual([undefined, undefined]);
    expect(getUserInfo).toHaveBeenCalledTimes(4);
  });
});
