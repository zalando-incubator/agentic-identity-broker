import { EmptyState } from '@design-system/components/feedback/EmptyState';
import { Skeleton } from '@design-system/components/feedback/Skeleton';
import { Stack } from '@design-system/components/layout/Stack';
import type { TimelineState } from '@hooks/useActivityTimeline';
import { TimelineEntry } from './TimelineEntry';

const PLACEHOLDER_COUNT = 3;

export interface ActivityTimelineProps {
  state: TimelineState;
  onLoadOlder(): void;
  onRetry(): void;
}

/** The status region is the only live region, so the parts inside it lose their own role. */
const WITHOUT_LIVE_REGION = { role: undefined, 'aria-live': undefined };

function StatusMessage({ state }: { state: TimelineState }) {
  switch (state.status) {
    case 'loading':
      return <p className="text-text-secondary">Loading activity</p>;
    case 'empty':
      return (
        <EmptyState
          {...WITHOUT_LIVE_REGION}
          title="No activity yet"
          description="Changes to the access that you gave to agents appear here."
        />
      );
    default:
      return null;
  }
}

function Placeholders() {
  return Array.from({ length: PLACEHOLDER_COUNT }, (_, index) => (
    <Skeleton
      key={index}
      {...WITHOUT_LIVE_REGION}
      aria-hidden="true"
      aria-label={undefined}
      data-testid="activity-placeholder"
      variant="rounded"
      height="96px"
    />
  ));
}

export function ActivityTimeline({ state }: ActivityTimelineProps) {
  const { status, entries } = state;

  return (
    <Stack gap="md">
      <div role="status" data-testid="activity-status">
        <StatusMessage state={state} />
      </div>
      {status === 'loading' && <Placeholders />}
      {entries.length > 0 && (
        <>
          {/* Safari drops the list semantics of a list without markers unless the role is explicit. */}
          {/* eslint-disable-next-line jsx-a11y/no-redundant-roles */}
          <ol role="list" data-testid="activity-timeline" className="space-y-4">
            {entries.map((entry) => (
              <TimelineEntry key={entry.id} entry={entry} />
            ))}
          </ol>
          <div data-testid="activity-footer" className="text-center">
            {status === 'end' && (
              <p className="text-text-secondary">No older activity</p>
            )}
          </div>
        </>
      )}
    </Stack>
  );
}
