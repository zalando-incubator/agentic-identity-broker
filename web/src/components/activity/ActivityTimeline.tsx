import { useLayoutEffect, useRef, type ComponentProps, type Ref } from 'react';
import { EmptyState } from '@design-system/components/feedback/EmptyState';
import { InlineError } from '@design-system/components/feedback/InlineError';
import { Skeleton } from '@design-system/components/feedback/Skeleton';
import { Stack } from '@design-system/components/layout/Stack';
import { Button } from '@design-system/components/primitives/Button';
import {
  ACTIVITY_ENTRY_LIMIT,
  type TimelineState,
  type TimelineStatus,
} from '@hooks/useActivityTimeline';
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
    case 'notAvailable':
      return (
        <EmptyState
          {...WITHOUT_LIVE_REGION}
          title="Activity is not available."
          description="This installation does not offer activity."
        />
      );
    default:
      return state.addedCount > 0 ? (
        <span className="sr-only">
          {state.addedCount === 1
            ? '1 older event loaded'
            : `${state.addedCount} older events loaded`}
        </span>
      ) : null;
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
      className="motion-reduce:animate-none"
    />
  ));
}

function TimelineButton(props: ComponentProps<typeof Button>) {
  return (
    <Button
      type="button"
      variant="outline"
      className="aria-disabled:cursor-not-allowed aria-disabled:opacity-60 motion-reduce:transition-none"
      {...props}
    />
  );
}

const CONTROL_LABELS: Partial<Record<TimelineStatus, string>> = {
  ready: 'Load older activity',
  loadingOlder: 'Loading older activity',
  olderFailed: 'Try again',
};

const FINAL_TEXTS: Partial<Record<TimelineStatus, string>> = {
  end: 'No older activity',
  limitReached: `Showing your ${ACTIVITY_ENTRY_LIMIT} most recent events. Older activity is not shown.`,
};

function Footer({
  status,
  onLoadOlder,
  onRetry,
  controlRef,
  finalTextRef,
}: {
  status: TimelineStatus;
  onLoadOlder(): void;
  onRetry(): void;
  controlRef: Ref<HTMLButtonElement>;
  finalTextRef: Ref<HTMLParagraphElement>;
}) {
  const controlLabel = CONTROL_LABELS[status];
  const finalText = FINAL_TEXTS[status];

  const handleClick = () => {
    if (status === 'ready') onLoadOlder();
    if (status === 'olderFailed') onRetry();
  };

  return (
    <Stack align="center" gap="sm" data-testid="activity-footer">
      {status === 'olderFailed' && (
        <InlineError message="Older activity could not be loaded." />
      )}
      {/* One element for the three states, and never "disabled": it must keep focus. */}
      {controlLabel && (
        <TimelineButton
          ref={controlRef}
          aria-disabled={status === 'loadingOlder' || undefined}
          onClick={handleClick}
        >
          {controlLabel}
        </TimelineButton>
      )}
      {finalText && (
        <p
          ref={finalTextRef}
          tabIndex={-1}
          className="rounded-md text-center text-text-secondary focus:outline-none focus:ring-2 focus:ring-trust focus:ring-offset-2"
        >
          {finalText}
        </p>
      )}
    </Stack>
  );
}

export function ActivityTimeline({
  state,
  onLoadOlder,
  onRetry,
}: ActivityTimelineProps) {
  const { status, entries, firstNewId } = state;
  const regionRef = useRef<HTMLDivElement>(null);
  const firstNewRef = useRef<HTMLLIElement>(null);
  const controlRef = useRef<HTMLButtonElement>(null);
  const finalTextRef = useRef<HTMLParagraphElement>(null);
  const focusedRef = useRef<Element | null>(null);
  const previousStatusRef = useRef(status);

  // A keyboard user keeps the reading position when the state replaces the focused part.
  useLayoutEffect(() => {
    const previousStatus = previousStatusRef.current;
    previousStatusRef.current = status;
    if (status === previousStatus) return;

    if (previousStatus === 'loadingOlder') {
      // The body is active when the focused element was removed. Safari does not focus a button on a
      // click, but the region around it.
      const waiting = [null, document.body, regionRef.current, controlRef.current];
      if (!waiting.some((element) => element === document.activeElement)) return;

      if (firstNewRef.current) firstNewRef.current.focus({ preventScroll: true });
      else if (status === 'olderFailed') controlRef.current?.focus();
      else if (finalTextRef.current) finalTextRef.current.focus();
      else if (status !== 'ready') regionRef.current?.focus();
    } else if (
      (previousStatus === 'failed' && status === 'loading') ||
      (focusedRef.current && !focusedRef.current.isConnected)
    ) {
      regionRef.current?.focus();
    }
  }, [status]);

  return (
    <Stack
      ref={regionRef}
      gap="md"
      tabIndex={-1}
      className="rounded-lg focus:outline-none focus:ring-2 focus:ring-trust focus:ring-offset-2"
      onFocus={(event) => {
        focusedRef.current = event.target;
      }}
      onBlur={() => {
        focusedRef.current = null;
      }}
    >
      <div role="status" data-testid="activity-status">
        <StatusMessage state={state} />
      </div>
      {status === 'loading' && <Placeholders />}
      {status === 'failed' && (
        <Stack align="center" gap="sm">
          <InlineError message="Activity could not be loaded." />
          <TimelineButton onClick={onRetry}>Try again</TimelineButton>
        </Stack>
      )}
      {entries.length > 0 && (
        <>
          {/* Safari drops the list semantics of a list without markers unless the role is explicit. */}
          {/* eslint-disable-next-line jsx-a11y/no-redundant-roles */}
          <ol role="list" data-testid="activity-timeline" className="space-y-4">
            {entries.map((entry) => (
              <TimelineEntry
                key={entry.id}
                ref={entry.id === firstNewId ? firstNewRef : undefined}
                entry={entry}
              />
            ))}
          </ol>
          <Footer
            status={status}
            onLoadOlder={onLoadOlder}
            onRetry={onRetry}
            controlRef={controlRef}
            finalTextRef={finalTextRef}
          />
        </>
      )}
    </Stack>
  );
}
