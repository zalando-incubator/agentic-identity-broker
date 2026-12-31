import { PREVIEW_FLAGS, type PreviewFlagName } from './previewFlags';

const PARAMETER_PREFIX = 'feature.';
const SWITCH_VALUES = new Map([
  ['on', true],
  ['off', false],
]);

export interface FeatureParameterResult {
  /** Switches to apply, at most one for each known flag. */
  switches: Partial<Record<PreviewFlagName, boolean>>;
  /** The query string for the address, with a leading "?" or empty. */
  search: string;
}

interface Segment {
  raw: string;
  name: string;
  value: string;
}

/** Decodes each segment for comparison only. The raw text stays available. */
function splitQuery(search: string): Segment[] {
  return search
    .replace(/^\?/, '')
    .split('&')
    .map((raw) => {
      // The leading "&" keeps URLSearchParams from dropping a "?" that belongs to the name.
      const [name, value] = [...new URLSearchParams(`&${raw}`)][0] ?? ['', ''];
      return { raw, name, value };
    });
}

/** Returns the input itself when no segment is removed, so untouched text keeps every byte. */
function withoutSegments(
  search: string,
  isRemoved: (segment: Segment) => boolean,
): string {
  const segments = splitQuery(search);
  const kept = segments.filter((segment) => !isRemoved(segment));
  if (kept.length === segments.length) return search;
  const query = kept.map((segment) => segment.raw).join('&');
  return query === '' ? '' : `?${query}`;
}

/**
 * Reads the switches of the known Preview Flags. A repeated parameter and any value other than
 * "on" and "off" switch nothing and stay in the query.
 */
export function readFeatureParameters(search: string): FeatureParameterResult {
  const segments = splitQuery(search);
  const switches: FeatureParameterResult['switches'] = {};
  const applied = new Set<string>();

  for (const flag of PREVIEW_FLAGS) {
    const name = PARAMETER_PREFIX + flag;
    const matches = segments.filter((segment) => segment.name === name);
    const value =
      matches.length === 1 ? SWITCH_VALUES.get(matches[0].value) : undefined;
    if (value !== undefined) {
      switches[flag] = value;
      applied.add(name);
    }
  }

  return {
    switches,
    search: withoutSegments(search, (segment) => applied.has(segment.name)),
  };
}

/** Removes each parameter with the prefix "feature.", known or not. */
export function removeFeatureParameters(search: string): string {
  return withoutSegments(search, (segment) =>
    segment.name.startsWith(PARAMETER_PREFIX),
  );
}
