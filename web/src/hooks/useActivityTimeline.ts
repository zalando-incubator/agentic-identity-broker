import { useCallback, useEffect, useReducer, useRef } from 'react';
import { activityApi } from '@services/api/activity';
import { consentApi } from '@services/api/consent';
import type { ActivityEntry, ActivityPage } from '../types/activity';
import type { UserInfo } from '../types/consent';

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
  | { type: 'pageConfirmed'; page: ActivityPage };

const NEW_VISIT: VisitState = {
  status: 'loading',
  entries: [],
  addedCount: 0,
  user: null,
};

function addPage(state: VisitState, page: ActivityPage): VisitState {
  const entries = [...state.entries, ...page.data];
  const cursor = page.next_cursor;
  if (entries.length === 0) return { ...state, status: 'empty' };
  return { ...state, status: cursor ? 'ready' : 'end', entries, cursor };
}

function reducer(state: VisitState, action: VisitAction): VisitState {
  switch (action.type) {
    case 'visitStarted':
      return NEW_VISIT;
    case 'userRead':
      return { ...state, user: action.user };
    case 'pageConfirmed':
      return addPage(state, action.page);
  }
}

interface Visit {
  signal: AbortSignal;
  /** Changes the state only while the visit is the current one. */
  apply(action: VisitAction): void;
}

const readUser = (signal: AbortSignal) =>
  consentApi.getUserInfo({ fresh: true, signal });

/**
 * Reads the newest activity between two reads of the user. No activity response names its user, so
 * equal reads around it are the check that the entries belong to the user in the header.
 */
async function readNewest(visit: Visit): Promise<void> {
  const { signal, apply } = visit;
  apply({ type: 'visitStarted' });
  const user = await readUser(signal);
  if (signal.aborted) return;
  apply({ type: 'userRead', user });

  const page = await activityApi.list({ signal });
  if (signal.aborted) return;
  const reader = await readUser(signal);
  if (reader.principal !== user.principal) return readNewest(visit);
  apply({ type: 'pageConfirmed', page });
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

  const startVisit = useCallback(() => {
    const controller = new AbortController();
    pending.current = controller;
    void readNewest({
      signal: controller.signal,
      apply: (action) => {
        if (pending.current === controller) dispatch(action);
      },
    });
  }, []);

  useEffect(() => {
    startVisit();
    return () => {
      pending.current?.abort();
      pending.current = null;
    };
  }, [startVisit]);

  const { status, entries, addedCount, firstNewId, user } = state;
  return {
    status,
    entries,
    addedCount,
    firstNewId,
    user,
    loadOlder: () => {},
    retry: () => {},
  };
}
