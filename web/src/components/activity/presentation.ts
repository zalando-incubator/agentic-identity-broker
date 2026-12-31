import type { ActivityEntry } from '../../types/activity';

export interface ReferenceGroup {
  label: string;
  /** Alphabetical order. */
  names: string[];
}

/** Presentation of an Activity Entry that needs no knowledge of its event. */
export interface GenericTimelineEntry {
  id: string;
  title: string;
  /** The `occurred_at` value without a change. */
  instant: string;
  time: string;
  groups: ReferenceGroup[];
}

const REFERENCE_TYPES = [
  { type: 'agent', one: 'Agent', many: 'Agents' },
  { type: 'permission_set', one: 'Permission set', many: 'Permission sets' },
  { type: 'service', one: 'Service', many: 'Services' },
];

const nameOrder = new Intl.Collator();

function entryTitle(event: string): string {
  const words = event.replace(/[._]/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function entryTime(occurredAt: string): string {
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(new Date(occurredAt));
}

/** Later API versions can add reference types, so nothing about the shape is assumed. */
function referenceGroups(references: unknown): ReferenceGroup[] {
  if (!Array.isArray(references)) return [];

  return REFERENCE_TYPES.flatMap(({ type, one, many }) => {
    const names = references
      .filter((reference) => reference?.type === type)
      .map((reference): unknown => reference.display_name)
      .filter((name): name is string => typeof name === 'string' && name !== '')
      .sort(nameOrder.compare);
    if (names.length === 0) return [];
    return [{ label: names.length === 1 ? one : many, names }];
  });
}

export function toGenericTimelineEntry(
  entry: ActivityEntry,
): GenericTimelineEntry {
  return {
    id: entry.id,
    title: entryTitle(entry.event),
    instant: entry.occurred_at,
    time: entryTime(entry.occurred_at),
    groups: referenceGroups(entry.attributes?.references),
  };
}
