import { useCallback, useEffect, useReducer, useRef } from 'react';
import { flushSync } from 'react-dom';
import { activityApi } from '../services/api/activity';
import { consentApi } from '../services/api/consent';
import type { ActivityEntry, ActivityPage } from '../types/activity';
import type { ApiError, UserInfo } from '../types/consent';

/** Number of entries that the page shows at most. */
export const ACTIVITY_ENTRY_LIMIT = 200;

export type TimelineStatus =
  | 'loading'
  | 'empty'
  | 'failed'
  | 'notAvailable'
  | 'ready'
  | 'loadingOlder'
  | 'olderFailed'
  | 'end'
  | 'limitReached';

export interface TimelineState {
  status: TimelineStatus;
  /** In response order, each `id` one time. */
  entries: ActivityEntry[];
  /** First entry that the last request for older activity added. */
  firstNewId?: string;
  /** Number of entries that the last request for older activity added. */
  addedCount: number;
}

interface VisitState extends TimelineState {
  /** The `next_cursor` of the last applied response. */
  cursor?: string;
  user: UserInfo | null;
}

type VisitAction =
  | { type: 'visitStarted' }
  | { type: 'userRead'; user: UserInfo }
  | { type: 'olderRequested' }
  | { type: 'pageConfirmed'; page: ActivityPage }
  | { type: 'visitFailed'; keepUser: boolean }
  | { type: 'olderFailed' }
  | { type: 'notAvailable' };

const NEW_VISIT: VisitState = {
  status: 'loading',
  entries: [],
  addedCount: 0,
  user: null,
};

/** Adds each entry one time, up to the limit. */
function addPage(state: VisitState, page: ActivityPage): VisitState {
  const knownIds = new Set(state.entries.map((entry) => entry.id));
  const newEntries = page.data.filter(({ id }) => {
    const isNew = !knownIds.has(id);
    knownIds.add(id);
    return isNew;
  });
  const added = newEntries.slice(0, ACTIVITY_ENTRY_LIMIT - state.entries.length);
  const entries = [...state.entries, ...added];
  const cursor = page.next_cursor;
  const isOlder = state.status === 'loadingOlder';

  let status: TimelineStatus = cursor ? 'ready' : 'end';
  if (entries.length === 0) {
    status = 'empty';
  } else if (
    added.length < newEntries.length ||
    (cursor && entries.length === ACTIVITY_ENTRY_LIMIT)
  ) {
    status = 'limitReached';
  }

  return {
    ...state,
    status,
    entries,
    cursor,
    firstNewId: isOlder ? added[0]?.id : undefined,
    addedCount: isOlder ? added.length : 0,
  };
}

function reducer(state: VisitState, action: VisitAction): VisitState {
  switch (action.type) {
    case 'visitStarted':
      return NEW_VISIT;
    case 'userRead':
      return { ...state, user: action.user };
    case 'olderRequested':
      return {
        ...state,
        status: 'loadingOlder',
        firstNewId: undefined,
        addedCount: 0,
      };
    case 'pageConfirmed':
      return addPage(state, action.page);
    case 'visitFailed':
      return {
        ...NEW_VISIT,
        status: 'failed',
        user: action.keepUser ? state.user : null,
      };
    case 'olderFailed':
      return { ...state, status: 'olderFailed' };
    case 'notAvailable':
      return { ...state, status: 'notAvailable' };
  }
}

/** What one user action does until it ends. */
interface Run {
  signal: AbortSignal;
  /** Changes the state only while the run is the pending one. */
  apply(action: VisitAction): void;
}

/** A rejection can have no status: the API client passes the body of a `400` through. */
const statusOf = (error: unknown) =>
  (error as Partial<ApiError> | undefined)?.status;

const readUser = (signal: AbortSignal) =>
  consentApi.getUserInfo({ fresh: true, signal });

/**
 * Reads the newest activity between two reads of the user. No activity response names its user, so
 * equal reads around it are the check that the entries belong to the user in the header. A change
 * of the user starts one new visit for each user action, and a second change fails.
 */
async function readNewest(run: Run, userChanged = false): Promise<void> {
  const { signal, apply } = run;
  apply({ type: 'visitStarted' });
  try {
    const user = await readUser(signal);
    if (signal.aborted) return;
    apply({ type: 'userRead', user });

    let page: ActivityPage;
    try {
      page = await activityApi.list({ signal });
    } catch (error) {
      if (statusOf(error) !== 404) throw error;
      apply({ type: 'notAvailable' });
      return;
    }
    if (signal.aborted) return;

    const reader = await readUser(signal);
    if (signal.aborted) return;
    if (reader.principal === user.principal) {
      apply({ type: 'pageConfirmed', page });
    } else if (userChanged) {
      apply({ type: 'visitFailed', keepUser: false });
    } else {
      await readNewest(run, true);
    }
  } catch (error) {
    apply({ type: 'visitFailed', keepUser: statusOf(error) !== 401 });
  }
}

/** Reads the next older page for the user of the visit. */
async function readOlder(
  run: Run,
  user: UserInfo | null,
  cursor: string | undefined,
): Promise<void> {
  const { signal, apply } = run;
  apply({ type: 'olderRequested' });
  try {
    const page = await activityApi.list({ cursor, signal });
    if (signal.aborted) return;
    const reader = await readUser(signal);
    if (signal.aborted) return;
    if (reader.principal === user?.principal) {
      apply({ type: 'pageConfirmed', page });
    } else {
      await readNewest(run, true);
    }
  } catch (error) {
    apply(
      statusOf(error) === 401
        ? { type: 'visitFailed', keepUser: false }
        : { type: 'olderFailed' },
    );
  }
}

/**
 * State of the Activity page. Entries and cursors exist only here: nothing goes to a storage, the
 * response cache, the address, or the console.
 */
export function useActivityTimeline(): TimelineState & {
  /** The user of the visit; null while the user is not known. */
  user: UserInfo | null;
  loadOlder(): void;
  retry(): void;
} {
  const [state, dispatch] = useReducer(reducer, NEW_VISIT);
  const pending = useRef<AbortController | null>(null);

  /** The ref changes in the same call, so two activations in one frame start one run. */
  const start = useCallback((read: (run: Run) => Promise<void>) => {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    const isPending = () => pending.current === controller;
    void read({
      signal: controller.signal,
      apply: (action) => {
        if (isPending()) dispatch(action);
      },
    }).then(() => {
      if (isPending()) pending.current = null;
    });
  }, []);

  useEffect(() => {
    const abort = () => {
      pending.current?.abort();
      pending.current = null;
    };
    // The browser can freeze the document directly after "pagehide" and show it again with Back,
    // also to another user. The entries must be out of the document before the event ends.
    const handlePageHide = () => {
      abort();
      flushSync(() => dispatch({ type: 'visitStarted' }));
    };
    const handlePageShow = (event: PageTransitionEvent) => {
      if (event.persisted) start((run) => readNewest(run));
    };

    start((run) => readNewest(run));
    window.addEventListener('pagehide', handlePageHide);
    window.addEventListener('pageshow', handlePageShow);
    return () => {
      window.removeEventListener('pagehide', handlePageHide);
      window.removeEventListener('pageshow', handlePageShow);
      abort();
    };
  }, [start]);

  const { status, entries, firstNewId, addedCount, cursor, user } = state;

  const loadOlder = useCallback(() => {
    if (status === 'ready') start((run) => readOlder(run, user, cursor));
  }, [start, status, user, cursor]);

  const retry = useCallback(() => {
    if (status === 'failed') start((run) => readNewest(run));
    if (status === 'olderFailed') start((run) => readOlder(run, user, cursor));
  }, [start, status, user, cursor]);

  return { status, entries, firstNewId, addedCount, user, loadOlder, retry };
}
