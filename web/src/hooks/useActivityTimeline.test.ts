import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { activityApi } from '@services/api/activity';
import { apiCache } from '@services/api/cache';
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

/** Answers like the broker: a cursor names the position after the last entry of a page. */
const serve = (stored: ActivityEntry[], size = 25) =>
  list.mockImplementation(async (options) => {
    const from = options?.cursor ? Number(options.cursor) : 0;
    const to = from + size;
    return page(stored.slice(from, to), to < stored.length ? String(to) : undefined);
  });

const failure = (status: number) => ({ status, code: 'CODE', message: 'detail' });
/** The interceptor of the API client rejects a 400 with the raw body, which has no status. */
const badRequest = { error: 'invalid_request', message: 'detail' };

/** Opens the page with the given first response. */
async function open(first: ActivityPage) {
  list.mockResolvedValueOnce(first);
  const view = renderTimeline();
  await settle();
  return view;
}

type View = Awaited<ReturnType<typeof open>>;

async function loadOlder({ result }: View) {
  act(() => result.current.loadOlder());
  await settle();
}

async function retry({ result }: View) {
  act(() => result.current.retry());
  await settle();
}

describe('useActivityTimeline: older activity', () => {
  it('sends the cursor of the last response and adds the entries at the end', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    list.mockResolvedValueOnce(page(entries(25, 25), 'cursor-2'));
    await loadOlder(view);
    expect(view.result.current).toMatchObject({
      status: 'ready',
      firstNewId: 'entry-25',
      addedCount: 25,
      user: alice,
    });

    list.mockResolvedValueOnce(page(entries(5, 50)));
    await loadOlder(view);
    expect(view.result.current).toMatchObject({
      status: 'end',
      firstNewId: 'entry-50',
      addedCount: 5,
    });
    expect(ids(view.result.current.entries)).toEqual(ids(entries(55)));
    expect(sentCursors()).toEqual([undefined, 'cursor-1', 'cursor-2']);
  });

  it('sends one request for two activations, and shows nothing before the user is confirmed', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    const response = deferred<ActivityPage>();
    const confirmation = deferred<UserInfo>();
    list.mockReturnValueOnce(response.promise);
    getUserInfo.mockReturnValueOnce(confirmation.promise);

    act(() => {
      view.result.current.loadOlder();
      view.result.current.loadOlder();
    });
    expect(view.result.current).toMatchObject({ status: 'loadingOlder', addedCount: 0 });
    expect(view.result.current.firstNewId).toBeUndefined();
    await loadOlder(view);
    expect(list).toHaveBeenCalledTimes(2);

    response.resolve(page(entries(5, 25)));
    await settle();
    expect(getUserInfo).toHaveBeenLastCalledWith(expect.objectContaining({ fresh: true }));
    expect(view.result.current.status).toBe('loadingOlder');
    expect(view.result.current.entries).toHaveLength(25);
    await loadOlder(view);
    expect(list).toHaveBeenCalledTimes(2);

    confirmation.resolve(alice);
    await settle();
    expect(view.result.current).toMatchObject({ status: 'end', addedCount: 5 });
    expect(view.result.current.entries).toHaveLength(30);
  });

  it.each([
    ['empty', page([])],
    ['end', page(entries(2))],
  ])('does nothing in the state "%s"', async (status, first) => {
    const view = await open(first);
    expect(view.result.current.status).toBe(status);
    await loadOlder(view);
    expect(list).toHaveBeenCalledOnce();
  });

  it('keeps the control and the new cursor after a response without entries', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    list.mockResolvedValueOnce(page([], 'cursor-2'));
    await loadOlder(view);
    expect(view.result.current).toMatchObject({ status: 'ready', addedCount: 0 });
    expect(view.result.current.firstNewId).toBeUndefined();
    expect(view.result.current.entries).toHaveLength(25);

    list.mockResolvedValueOnce(page([]));
    await loadOlder(view);
    expect(view.result.current).toMatchObject({ status: 'end', addedCount: 0 });
    expect(sentCursors()).toEqual([undefined, 'cursor-1', 'cursor-2']);
  });

  it('ignores entries that are already on the page', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    list.mockResolvedValueOnce(page([...entries(3, 23), ...entries(1, 25)], 'cursor-2'));
    await loadOlder(view);
    expect(ids(view.result.current.entries)).toEqual(ids(entries(26)));
    expect(view.result.current).toMatchObject({ firstNewId: 'entry-25', addedCount: 1 });
  });

  it.each([
    ['200 entries and a cursor', 175, page(entries(25, 175), 'more'), 'limitReached', 25],
    ['200 entries and no cursor', 175, page(entries(25, 175)), 'end', 25],
    ['190 and 15 new entries and a cursor', 190, page(entries(15, 190), 'more'), 'limitReached', 10],
    ['190 and 15 new entries and no cursor', 190, page(entries(15, 190)), 'limitReached', 10],
    ['190 and 10 new entries and no cursor', 190, page(entries(10, 190)), 'end', 10],
    ['a surplus of repeated entries only', 190, page(entries(25, 175)), 'end', 10],
  ])('with %s', async (_name, shown, response, status, added) => {
    const view = await open(page(entries(shown), 'cursor-1'));
    list.mockResolvedValueOnce(response);
    await loadOlder(view);
    expect(view.result.current).toMatchObject({ status, addedCount: added });
    expect(ids(view.result.current.entries)).toEqual(ids(entries(200)));

    await loadOlder(view);
    expect(list).toHaveBeenCalledTimes(2);
  });

  it('needs 8 requests for the 200 newest of 201 entries', async () => {
    serve(entries(201));
    const view = renderTimeline();
    await settle();
    for (let action = 0; action < 10; action += 1) await loadOlder(view);
    expect(view.result.current.status).toBe('limitReached');
    expect(ids(view.result.current.entries)).toEqual(ids(entries(200)));
    expect(list).toHaveBeenCalledTimes(8);
  });

  it('starts a new visit when another user is signed in', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    const nextUser = deferred<UserInfo>();
    getUserInfo
      .mockResolvedValueOnce(bob)
      .mockReturnValueOnce(nextUser.promise)
      .mockResolvedValue(bob);
    list.mockResolvedValueOnce(page(entries(5, 500), 'foreign'));

    await loadOlder(view);
    expect(view.result.current).toMatchObject({ status: 'loading', entries: [], user: null });

    list.mockResolvedValueOnce(page(entries(2, 900)));
    nextUser.resolve(bob);
    await settle();
    expect(view.result.current).toMatchObject({ status: 'end', user: bob, addedCount: 0 });
    expect(ids(view.result.current.entries)).toEqual(ids(entries(2, 900)));
    expect(view.seen.flatMap((state) => ids(state.entries))).not.toContain('entry-500');
    expect(sentCursors()).toEqual([undefined, 'cursor-1', undefined]);
  });
});

describe('useActivityTimeline: failures', () => {
  const nobody = { entries: [], user: null };

  it.each([
    ['404', failure(404), 'notAvailable', alice],
    ['400', badRequest, 'failed', alice],
    ['401', failure(401), 'failed', null],
    ['500', failure(500), 'failed', alice],
    ['no response', failure(0), 'failed', alice],
    ['no reason', undefined, 'failed', alice],
  ])('of the first request with %s', async (_name, reason, status, user) => {
    list.mockRejectedValueOnce(reason);
    const { result } = renderTimeline();
    await settle();
    expect(result.current).toMatchObject({ status, entries: [], user });
    expect(getUserInfo).toHaveBeenCalledOnce();
  });

  it.each([
    ['404', failure(404)],
    ['400', badRequest],
    ['401', failure(401)],
    ['500', failure(500)],
    ['no response', failure(0)],
  ])('of the user before the first request with %s', async (_name, reason) => {
    getUserInfo.mockReset().mockRejectedValue(reason);
    const { result } = renderTimeline();
    await settle();
    expect(result.current).toMatchObject({ status: 'failed', ...nobody });
    expect(list).not.toHaveBeenCalled();
  });

  it.each([
    ['404', failure(404), alice],
    ['401', failure(401), null],
    ['500', failure(500), alice],
  ])('of the user after the first response with %s', async (_name, reason, user) => {
    getUserInfo.mockResolvedValueOnce(alice).mockRejectedValueOnce(reason);
    const { result, seen } = await open(page(entries(3), 'cursor-1'));
    expect(result.current).toMatchObject({ status: 'failed', entries: [], user });
    expect(seen.every((state) => state.entries.length === 0)).toBe(true);
  });

  const olderFailures: [string, () => void][] = [
    ['400', () => void list.mockRejectedValueOnce(badRequest)],
    ['404', () => void list.mockRejectedValueOnce(failure(404))],
    ['500', () => void list.mockRejectedValueOnce(failure(500))],
    ['no response', () => void list.mockRejectedValueOnce(failure(0))],
    [
      'a failed read of the user after the response',
      () => {
        list.mockResolvedValueOnce(page(entries(5, 25)));
        getUserInfo.mockRejectedValueOnce(failure(500));
      },
    ],
  ];

  it.each(olderFailures)(
    'of older activity with %s keeps the entries, and a retry sends the same cursor',
    async (_name, fail) => {
      const view = await open(page(entries(25), 'cursor-1'));
      fail();
      await loadOlder(view);
      expect(view.result.current).toMatchObject({ status: 'olderFailed', user: alice, addedCount: 0 });
      expect(ids(view.result.current.entries)).toEqual(ids(entries(25)));

      await loadOlder(view);
      expect(list).toHaveBeenCalledTimes(2);

      list.mockResolvedValueOnce(page(entries(5, 25)));
      await retry(view);
      expect(view.result.current).toMatchObject({ status: 'end', firstNewId: 'entry-25' });
      expect(sentCursors()).toEqual([undefined, 'cursor-1', 'cursor-1']);
    },
  );

  it.each<[string, () => void]>([
    ['the request', () => void list.mockRejectedValueOnce(failure(401))],
    [
      'the read of the user after it',
      () => {
        list.mockResolvedValueOnce(page(entries(5, 25)));
        getUserInfo.mockRejectedValueOnce(failure(401));
      },
    ],
  ])('of older activity with 401 of %s removes everything', async (_name, fail) => {
    const view = await open(page(entries(25), 'cursor-1'));
    fail();
    await loadOlder(view);
    expect(view.result.current).toMatchObject({ status: 'failed', ...nobody });

    list.mockResolvedValueOnce(page(entries(1)));
    await retry(view);
    expect(view.result.current).toMatchObject({ status: 'end', user: alice });
    expect(sentCursors()).toEqual([undefined, 'cursor-1', undefined]);
  });

  it('retries the first request without a cursor', async () => {
    list.mockRejectedValueOnce(failure(500));
    const view = renderTimeline();
    await settle();
    const response = deferred<ActivityPage>();
    list.mockReturnValueOnce(response.promise);

    act(() => {
      view.result.current.retry();
      view.result.current.retry();
    });
    expect(view.result.current.status).toBe('loading');
    await retry(view);
    expect(sentCursors()).toEqual([undefined, undefined]);

    response.resolve(page(entries(2)));
    await settle();
    expect(view.result.current.status).toBe('end');
  });

  it.each([
    ['ready', page(entries(2), 'cursor-1')],
    ['end', page(entries(2))],
    ['empty', page([])],
  ])('retry does nothing in the state "%s"', async (status, first) => {
    const view = await open(first);
    await retry(view);
    expect(view.result.current.status).toBe(status);
    expect(list).toHaveBeenCalledOnce();
  });

  it('retry does nothing when activity is not available', async () => {
    list.mockRejectedValueOnce(failure(404));
    const view = renderTimeline();
    await settle();
    await retry(view);
    expect(view.result.current.status).toBe('notAvailable');
    expect(list).toHaveBeenCalledOnce();
  });

  it('starts a new visit when a retry for older activity finds another user', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    list.mockRejectedValueOnce(failure(500));
    await loadOlder(view);

    getUserInfo.mockResolvedValue(bob);
    list
      .mockResolvedValueOnce(page(entries(5, 500)))
      .mockResolvedValueOnce(page(entries(2, 900)));
    await retry(view);
    expect(view.result.current).toMatchObject({ status: 'end', user: bob });
    expect(ids(view.result.current.entries)).toEqual(ids(entries(2, 900)));
  });

  describe('when the user changes again in the new visit', () => {
    const carol: UserInfo = { principal: 'carol@example.com', displayName: 'Carol' };

    it('fails after two requests, and a retry can start a new visit again', async () => {
      getUserInfo
        .mockResolvedValueOnce(alice)
        .mockResolvedValueOnce(bob)
        .mockResolvedValueOnce(bob)
        .mockResolvedValueOnce(carol);
      list.mockResolvedValue(page(entries(2)));
      const view = renderTimeline();
      await settle();
      expect(view.result.current).toMatchObject({ status: 'failed', ...nobody });
      expect(list).toHaveBeenCalledTimes(2);

      getUserInfo.mockResolvedValueOnce(carol).mockResolvedValue(alice);
      await retry(view);
      expect(view.result.current).toMatchObject({ status: 'end', user: alice });
      expect(list).toHaveBeenCalledTimes(4);
    });

    it('fails without a third request after older activity found the first change', async () => {
      const view = await open(page(entries(25), 'cursor-1'));
      getUserInfo
        .mockResolvedValueOnce(bob)
        .mockResolvedValueOnce(bob)
        .mockResolvedValueOnce(carol);
      list.mockResolvedValue(page(entries(2, 500)));
      await loadOlder(view);
      expect(view.result.current).toMatchObject({ status: 'failed', ...nobody });
      expect(sentCursors()).toEqual([undefined, 'cursor-1', undefined]);
    });
  });
});

describe('useActivityTimeline: leaving the page', () => {
  const pageEvent = (type: 'pagehide' | 'pageshow', persisted: boolean) =>
    window.dispatchEvent(new PageTransitionEvent(type, { persisted }));

  const lastSignal = () => list.mock.calls.at(-1)?.[0]?.signal;

  it('aborts the read of the user and sends no activity request', async () => {
    const user = deferred<UserInfo>();
    getUserInfo.mockReset().mockReturnValueOnce(user.promise);
    const { unmount } = renderTimeline();
    unmount();
    expect(getUserInfo.mock.calls[0][0]?.signal?.aborted).toBe(true);
    user.resolve(alice);
    await settle();
    expect(list).not.toHaveBeenCalled();
  });

  it.each<[string, (response: ReturnType<typeof deferred<ActivityPage>>) => void]>([
    ['response', (response) => response.resolve(page(entries(2)))],
    ['failure', (response) => response.reject(failure(500))],
  ])('aborts the request and ignores a late %s', async (_name, finish) => {
    const response = deferred<ActivityPage>();
    list.mockReturnValueOnce(response.promise);
    const { unmount, seen } = renderTimeline();
    await settle();
    const rendered = seen.length;
    unmount();
    expect(lastSignal()?.aborted).toBe(true);
    finish(response);
    await settle();
    expect(seen).toHaveLength(rendered);
    expect(getUserInfo).toHaveBeenCalledOnce();
  });

  const situations: [string, () => Promise<View>][] = [
    [
      'ready after a second page',
      async () => {
        const view = await open(page(entries(25), 'cursor-1'));
        list.mockResolvedValueOnce(page(entries(25, 25), 'cursor-2'));
        await loadOlder(view);
        expect(view.result.current.status).toBe('ready');
        return view;
      },
    ],
    [
      'failed',
      async () => {
        list.mockRejectedValueOnce(failure(500));
        const view = renderTimeline();
        await settle();
        expect(view.result.current.status).toBe('failed');
        return view;
      },
    ],
  ];

  it.each(situations)('restores from "%s" with the newest activity only', async (_name, arrange) => {
    const view = await arrange();
    const sent = list.mock.calls.length;

    pageEvent('pagehide', true);
    expect(view.result.current).toMatchObject({ status: 'loading', entries: [], user: null });

    getUserInfo.mockResolvedValue(bob);
    list.mockResolvedValueOnce(page(entries(2, 900)));
    act(() => void pageEvent('pageshow', true));
    await settle();
    expect(view.result.current).toMatchObject({ status: 'end', user: bob });
    expect(ids(view.result.current.entries)).toEqual(ids(entries(2, 900)));
    expect(sentCursors().slice(sent)).toEqual([undefined]);
  });

  it('aborts a pending request for older activity and ignores its late response', async () => {
    const view = await open(page(entries(25), 'cursor-1'));
    const response = deferred<ActivityPage>();
    list.mockReturnValueOnce(response.promise);
    await loadOlder(view);
    expect(view.result.current.status).toBe('loadingOlder');

    pageEvent('pagehide', true);
    expect(view.result.current).toMatchObject({ status: 'loading', entries: [], user: null });
    expect(lastSignal()?.aborted).toBe(true);

    response.resolve(page(entries(5, 25)));
    await settle();
    expect(view.result.current).toMatchObject({ status: 'loading', entries: [], user: null });

    list.mockResolvedValueOnce(page(entries(1, 900)));
    act(() => void pageEvent('pageshow', true));
    await settle();
    expect(ids(view.result.current.entries)).toEqual(['entry-900']);
    expect(sentCursors()).toEqual([undefined, 'cursor-1', undefined]);
  });

  it('ignores the "pageshow" of a normal load', async () => {
    const view = await open(page(entries(1)));
    act(() => void pageEvent('pageshow', false));
    await settle();
    expect(view.result.current.status).toBe('end');
    expect(list).toHaveBeenCalledOnce();
  });

  it('listens to no event after the unmount', async () => {
    const view = await open(page(entries(1)));
    const rendered = view.seen.length;
    view.unmount();
    pageEvent('pagehide', true);
    pageEvent('pageshow', true);
    await settle();
    expect(view.seen).toHaveLength(rendered);
    expect(list).toHaveBeenCalledOnce();
  });

  it('writes to no storage, cache, address, or console', async () => {
    const spies = [
      vi.spyOn(Storage.prototype, 'setItem'),
      vi.spyOn(Storage.prototype, 'getItem'),
      vi.spyOn(Storage.prototype, 'removeItem'),
      vi.spyOn(apiCache, 'get'),
      vi.spyOn(apiCache, 'set'),
      vi.spyOn(window.history, 'pushState'),
      vi.spyOn(window.history, 'replaceState'),
      ...(['log', 'info', 'warn', 'error', 'debug'] as const).map((method) =>
        vi.spyOn(console, method),
      ),
    ];
    try {
      const view = await open(page(entries(25), 'cursor-1'));
      list.mockRejectedValueOnce(failure(500));
      await loadOlder(view);
      list.mockRejectedValueOnce(failure(401));
      await retry(view);
      list.mockRejectedValueOnce(failure(404));
      await retry(view);
      act(() => void pageEvent('pagehide', true));
      list.mockResolvedValueOnce(page([]));
      act(() => void pageEvent('pageshow', true));
      await settle();
      expect(view.result.current.status).toBe('empty');
      view.unmount();
      for (const spy of spies) expect(spy).not.toHaveBeenCalled();
    } finally {
      for (const spy of spies) spy.mockRestore();
    }
  });
});
