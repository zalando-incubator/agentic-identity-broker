import { memo, type Ref } from 'react';
import type { ActivityEntry } from '../../types/activity';
import { toGenericTimelineEntry } from './presentation';

interface TimelineEntryProps {
  entry: ActivityEntry;
  ref?: Ref<HTMLLIElement>;
}

/** Shows any Activity Entry without knowledge of its event. */
export const TimelineEntry = memo(function TimelineEntry({
  entry,
  ref,
}: TimelineEntryProps) {
  const { title, instant, time, groups } = toGenericTimelineEntry(entry);

  return (
    <li
      ref={ref}
      tabIndex={-1}
      data-testid="activity-entry"
      className="min-w-0 break-words rounded-lg border border-border-primary bg-bg-elevated p-4 focus:outline-none focus:ring-2 focus:ring-trust focus:ring-offset-2"
    >
      <div className="font-semibold text-trust-deep">{title}</div>
      <time dateTime={instant} className="block text-sm text-text-secondary">
        {time}
      </time>
      {groups.length > 0 && (
        <dl className="mt-3 space-y-1 text-sm">
          {groups.map(({ label, names }) => (
            <div
              key={label}
              className="flex flex-col sm:flex-row sm:gap-2"
            >
              <dt className="shrink-0 text-text-secondary">{label}</dt>
              <dd className="min-w-0 text-text-primary">{names.join(', ')}</dd>
            </div>
          ))}
        </dl>
      )}
    </li>
  );
});
