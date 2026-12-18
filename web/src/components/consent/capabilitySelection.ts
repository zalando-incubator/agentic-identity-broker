/**
 * Derived views of the capability consent screen and delegation detail
 * (specs/20261127-103502-consent-capability-narrowing, data-model.md § Derived views).
 *
 * A selection maps each included permission set to its checked capability IDs. An optional set
 * without an entry is switched off. Nothing here is stored: presets and states are recomputed
 * from the offer and the selection. The broker sends each set's Read-only preset and the services
 * a selection must keep (read_only_preset, required_service_ids), so these rules are applied
 * here, never re-derived.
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
  return inSetOrder(set, set.read_only_preset);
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

/**
 * When every included set is at both presets, as when its presets are equal, the selection
 * cannot tell the modes apart and the user's choice decides: readOnlyChosen.
 */
export function readOnlyModeState(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  readOnlyChosen = false,
): ReadOnlyModeState {
  const included = includedSets(sets, selection);
  const atFull = included.every((set) => sameIds(selection[setId(set)], fullPreset(set)));
  const atReadOnly = included.every((set) => sameIds(selection[setId(set)], readOnlyPreset(set)));
  if (atFull && atReadOnly) return readOnlyChosen && included.length > 0 ? 'on' : 'off';
  if (atFull) return 'off';
  if (atReadOnly) return 'on';
  return 'partly';
}

/** Read-only mode starts on when every included set stores Read-only intent. */
export function initialReadOnlyMode(
  selection: CapabilitySelections,
  stored: Record<string, CapabilitySelection> | null | undefined,
): boolean {
  const included = Object.keys(selection);
  return (
    !!stored &&
    included.length > 0 &&
    included.every((id) => stored[id]?.intent === 'read_only')
  );
}

export function applyReadOnlyMode(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  on: boolean,
): CapabilitySelections {
  let next: CapabilitySelections = {};
  for (const set of includedSets(sets, selection)) {
    next = updateSet(next, set, applyPreset(set, on ? 'read-only' : 'full'));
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

/**
 * A set joins at its read-only preset while Read-only mode is on, otherwise at Full. A set with
 * nothing read-only to offer joins at Full, since a switched-on set with no capability would be off.
 */
export function includeSet(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  set: ResolvedPermissionSetEntry,
  readOnlyChosen = false,
): CapabilitySelections {
  const mode = readOnlyModeState(sets, selection, readOnlyChosen);
  const hasIncluded = includedSets(sets, selection).length > 0;
  const readOnly = hasIncluded && mode === 'on' && readOnlyPreset(set).length > 0;
  return { ...selection, [setId(set)]: applyPreset(set, readOnly ? 'read-only' : 'full') };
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
 * mode is on (readOnlyChosen) or the stored grant already holds Read-only intent. A preset that
 * keeps a mandatory write capability is sent as explicit capability IDs instead, because the
 * server rejects Read-only intent for it with 409. A set at Full is sent as Full intent; any
 * other selection as explicit capability IDs.
 */
export function capabilityGrantRequest(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  stored?: Record<string, CapabilitySelection> | null,
  readOnlyChosen = false,
): Record<string, CapabilitySelectionRequest> {
  const mode = readOnlyModeState(sets, selection, readOnlyChosen);
  const request: Record<string, CapabilitySelectionRequest> = {};
  for (const set of includedSets(sets, selection)) {
    const ids = selection[setId(set)];
    const atReadOnly = sameIds(ids, readOnlyPreset(set));
    const atFull = sameIds(ids, fullPreset(set));
    if (atReadOnly && (!atFull || mode === 'on' || stored?.[setId(set)]?.intent === 'read_only')) {
      request[setId(set)] =
        keepsWriteAccess(set, ids).length > 0
          ? { granted_capability_ids: inSetOrder(set, ids) }
          : { intent: 'read_only' };
    } else if (atFull) {
      request[setId(set)] = { intent: 'full' };
    } else {
      request[setId(set)] = { granted_capability_ids: inSetOrder(set, ids) };
    }
  }
  return request;
}

/**
 * Each included set must keep a capability for every service in its required_service_ids, as the
 * broker requires. serviceNames maps service IDs to display names.
 */
export function capabilitySelectionErrors(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
  serviceNames: Record<string, string> = {},
): string[] {
  const included = includedSets(sets, selection);
  if (sets.length > 0 && included.length === 0) {
    return ['Please select at least one permission set'];
  }
  const errors: string[] = [];
  for (const set of included) {
    const chosen = new Set(selection[setId(set)]);
    if (chosen.size === 0) {
      errors.push(`Choose at least one capability for ${set.permission_set.name}.`);
      continue;
    }
    for (const serviceId of set.required_service_ids) {
      const uses = (capability: CapabilityOffer) => capability.service_ids.includes(serviceId);
      if (!offered(set).some((capability) => uses(capability) && chosen.has(capability.id))) {
        const name = serviceNames[serviceId] ?? serviceId;
        errors.push(`Choose a capability that uses ${name} in ${set.permission_set.name}.`);
      }
    }
  }
  return errors;
}

/**
 * Fits a selection made earlier, such as one kept across a login, to the current offer: sets
 * and capabilities no longer offered drop out, mandatory capabilities are added, and a
 * mandatory set missing from it starts at Full.
 */
export function normalizeCapabilitySelection(
  sets: ResolvedPermissionSetEntry[],
  selection: CapabilitySelections,
): CapabilitySelections {
  const normalized: CapabilitySelections = {};
  for (const set of sets) {
    const id = setId(set);
    const granted = selection[id];
    if (!granted) {
      if (set.requirement_type === 'mandatory') normalized[id] = fullPreset(set);
      continue;
    }
    const mandatory = offered(set).filter(isMandatory).map((capability) => capability.id);
    const ids = inSetOrder(set, [...granted, ...mandatory]);
    if (ids.length > 0 || set.requirement_type === 'mandatory') normalized[id] = ids;
  }
  return normalized;
}

/**
 * First consent starts every set at Full, except an optional set that offers nothing, which
 * starts switched off. A stored grant is rebuilt from its capability selections through
 * normalizeCapabilitySelection.
 */
export function initialCapabilitySelection(
  sets: ResolvedPermissionSetEntry[],
  stored: Record<string, CapabilitySelection> | null | undefined,
): CapabilitySelections {
  if (!stored) {
    return sets.reduce<CapabilitySelections>((selection, set) => updateSet(selection, set, fullPreset(set)), {});
  }
  return normalizeCapabilitySelection(
    sets,
    Object.fromEntries(
      Object.entries(stored).map(([id, granted]) => [id, granted.resolved_capability_ids]),
    ),
  );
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
