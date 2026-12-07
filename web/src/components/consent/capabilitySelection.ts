/**
 * Derived views of the capability consent screen and delegation detail
 * (specs/20261127-103502-consent-capability-narrowing, data-model.md § Derived views).
 *
 * A selection maps each included permission set to its checked capability IDs. An optional set
 * without an entry is switched off. Nothing here is stored: presets and states are recomputed
 * from the offer and the selection.
 */

import type {
  CapabilityOffer,
  CapabilitySelection,
  CapabilitySelectionRequest,
  ResolvedPermissionSetEntry,
} from '../../types/consent';

export type CapabilitySelections = Record<string, string[]>;
export type CapabilityPreset = 'full' | 'read-only' | 'custom';
export type ReadOnlyModeState = 'on' | 'off' | 'partly';

export const presetLabel: Record<CapabilityPreset, string> = {
  full: 'Full',
  'read-only': 'Read-only',
  custom: 'Custom',
};

const setId = (set: ResolvedPermissionSetEntry) => set.permission_set.id;
const offered = (set: ResolvedPermissionSetEntry) => set.capabilities ?? [];
const isMandatory = (capability: CapabilityOffer) => capability.requirement_type === 'mandatory';

function sameIds(a: string[], b: string[]): boolean {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every((id) => right.has(id));
}

function inSetOrder(set: ResolvedPermissionSetEntry, ids: Iterable<string>): string[] {
  const chosen = new Set(ids);
  return offered(set)
    .filter((capability) => chosen.has(capability.id))
    .map((capability) => capability.id);
}

export function fullPreset(set: ResolvedPermissionSetEntry): string[] {
  return offered(set).map((capability) => capability.id);
}

export function readOnlyPreset(set: ResolvedPermissionSetEntry): string[] {
  return offered(set)
    .filter((capability) => capability.read_only || isMandatory(capability))
    .map((capability) => capability.id);
}

export function hasDistinctPresets(set: ResolvedPermissionSetEntry): boolean {
  return !sameIds(fullPreset(set), readOnlyPreset(set));
}

export function applyPreset(
  set: ResolvedPermissionSetEntry,
  preset: Exclude<CapabilityPreset, 'custom'>,
): string[] {
  return preset === 'full' ? fullPreset(set) : readOnlyPreset(set);
}

/** Full wins when both presets are equal. */
export function capabilityPreset(set: ResolvedPermissionSetEntry, ids: string[]): CapabilityPreset {
  if (sameIds(ids, fullPreset(set))) return 'full';
  if (sameIds(ids, readOnlyPreset(set))) return 'read-only';
  return 'custom';
}

function includedSets(sets: ResolvedPermissionSetEntry[], selection: CapabilitySelections) {
  return sets.filter((set) => selection[setId(set)] !== undefined);
}

/** Off wins when every included set's presets are equal. */
export function readOnlyModeState(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
): ReadOnlyModeState {
  const included = includedSets(sets, selection);
  if (included.every((set) => sameIds(selection[setId(set)], fullPreset(set)))) return 'off';
  if (included.every((set) => sameIds(selection[setId(set)], readOnlyPreset(set)))) return 'on';
  return 'partly';
}

export function applyReadOnlyMode(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  on: boolean,
): CapabilitySelections {
  const next: CapabilitySelections = {};
  for (const set of includedSets(sets, selection)) {
    next[setId(set)] = applyPreset(set, on ? 'read-only' : 'full');
  }
  return next;
}

/** The mandatory write capabilities a set keeps at its read-only preset. */
export function keepsWriteAccess(set: ResolvedPermissionSetEntry, ids: string[]): CapabilityOffer[] {
  if (!sameIds(ids, readOnlyPreset(set))) return [];
  return offered(set).filter((capability) => isMandatory(capability) && !capability.read_only);
}

export function toggleCapability(
  set: ResolvedPermissionSetEntry,
  ids: string[],
  capabilityId: string,
  checked: boolean,
): string[] {
  const capability = offered(set).find((offer) => offer.id === capabilityId);
  if (!capability || (!checked && isMandatory(capability))) return inSetOrder(set, ids);
  const next = new Set(ids);
  if (checked) next.add(capabilityId);
  else next.delete(capabilityId);
  return inSetOrder(set, next);
}

/** An optional set left with no capability is switched off. */
export function updateSet(
  selection: CapabilitySelections,
  set: ResolvedPermissionSetEntry,
  ids: string[],
): CapabilitySelections {
  if (ids.length === 0 && set.requirement_type === 'optional') return excludeSet(selection, set);
  return { ...selection, [setId(set)]: inSetOrder(set, ids) };
}

export function excludeSet(
  selection: CapabilitySelections,
  set: ResolvedPermissionSetEntry,
): CapabilitySelections {
  const next = { ...selection };
  delete next[setId(set)];
  return next;
}

/** A set joins at its read-only preset while Read-only mode is on, otherwise at Full. */
export function includeSet(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  set: ResolvedPermissionSetEntry,
): CapabilitySelections {
  const mode = readOnlyModeState(sets, selection);
  const hasIncluded = includedSets(sets, selection).length > 0;
  return {
    ...selection,
    [setId(set)]: applyPreset(set, hasIncluded && mode === 'on' ? 'read-only' : 'full'),
  };
}

export function servicesToConnect(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
): string[] {
  const services = new Set<string>();
  for (const set of includedSets(sets, selection)) {
    const chosen = new Set(selection[setId(set)]);
    offered(set)
      .filter((capability) => chosen.has(capability.id))
      .forEach((capability) => capability.service_ids.forEach((id) => services.add(id)));
  }
  return [...services];
}

/**
 * A set at its read-only preset is sent as Read-only intent, so a write capability added
 * later is never granted, even where the Read-only and Full presets are equal and Read-only
 * mode is on or the stored grant already holds Read-only intent. A set at Full is sent as Full
 * intent; any other selection as explicit capability IDs.
 */
export function capabilityGrantRequest(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  stored?: Record<string, CapabilitySelection> | null,
): Record<string, CapabilitySelectionRequest> {
  const mode = readOnlyModeState(sets, selection);
  const request: Record<string, CapabilitySelectionRequest> = {};
  for (const set of includedSets(sets, selection)) {
    const ids = selection[setId(set)];
    const atReadOnly = sameIds(ids, readOnlyPreset(set));
    const atFull = sameIds(ids, fullPreset(set));
    if (atReadOnly && (!atFull || mode === 'on' || stored?.[setId(set)]?.intent === 'read_only')) {
      request[setId(set)] = { intent: 'read_only' };
    } else if (atFull) {
      request[setId(set)] = { intent: 'full' };
    } else {
      request[setId(set)] = { granted_capability_ids: inSetOrder(set, ids) };
    }
  }
  return request;
}

export function capabilitySelectionErrors(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
): string[] {
  const included = includedSets(sets, selection);
  if (sets.length > 0 && included.length === 0) {
    return ['Please select at least one permission set'];
  }
  return included
    .filter((set) => selection[setId(set)].length === 0)
    .map((set) => `Choose at least one capability for ${set.permission_set.name}.`);
}

/**
 * First consent starts every set at Full. A stored grant is rebuilt from its capability
 * selections: capabilities no longer offered drop out and mandatory ones are added.
 */
export function initialCapabilitySelection(
  sets: ResolvedPermissionSetEntry[],
  stored: Record<string, CapabilitySelection> | null | undefined,
): CapabilitySelections {
  const selection: CapabilitySelections = {};
  for (const set of sets) {
    const id = setId(set);
    if (!stored) {
      selection[id] = fullPreset(set);
      continue;
    }
    const granted = stored[id];
    if (!granted) {
      if (set.requirement_type === 'mandatory') selection[id] = fullPreset(set);
      continue;
    }
    const mandatory = offered(set).filter(isMandatory).map((capability) => capability.id);
    const ids = inSetOrder(set, [...granted.resolved_capability_ids, ...mandatory]);
    if (ids.length > 0 || set.requirement_type === 'mandatory') selection[id] = ids;
  }
  return selection;
}

export interface CapabilityGroup {
  id: string;
  name: string;
  capabilities: CapabilityOffer[];
}

export function groupCapabilities(capabilities: CapabilityOffer[]): CapabilityGroup[] {
  const groups = new Map<string, CapabilityGroup>();
  for (const capability of capabilities) {
    const group = groups.get(capability.group.id) ?? {
      id: capability.group.id,
      name: capability.group.name,
      capabilities: [],
    };
    group.capabilities.push(capability);
    groups.set(group.id, group);
  }
  return [...groups.values()];
}

/** An explicit selection equal to the Full preset does not follow later additions. */
export function isFixedAtApproval(
  set: ResolvedPermissionSetEntry,
  stored: CapabilitySelection,
): boolean {
  return stored.intent === undefined && sameIds(stored.resolved_capability_ids, fullPreset(set));
}

/** The preset a stored grant shows: its intent decides, otherwise its capabilities. */
export function storedPreset(
  set: ResolvedPermissionSetEntry,
  stored: CapabilitySelection,
): CapabilityPreset {
  if (stored.intent === 'read_only') return 'read-only';
  if (stored.intent === 'full') return 'full';
  return capabilityPreset(set, stored.resolved_capability_ids);
}

export function withheldCapabilities(
  set: ResolvedPermissionSetEntry,
  ids: string[],
): CapabilityOffer[] {
  const granted = new Set(ids);
  return offered(set).filter((capability) => !granted.has(capability.id));
}
