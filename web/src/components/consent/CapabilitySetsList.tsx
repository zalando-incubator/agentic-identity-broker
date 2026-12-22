/**
 * CapabilitySetsList — the permissions card of the capability consent screen
 * (specs/20261127-103502-consent-capability-narrowing, FR-001–FR-005).
 *
 * One Read-only mode switch narrows every included set to its read-only preset. ARIA switches
 * have no mixed state, so a Partly state shows the switch off with a visible badge that
 * describes it (aria-describedby). Rows group under requested services as on the per-service
 * screen; only those group headings name a service. Inside the rows, the capabilities a requested
 * service needs are marked Asked for, and a set opens while its request is not yet allowed.
 */

import React, { useEffect, useId, useRef, useState } from 'react';
import { Badge } from '@design-system/components/primitives/Badge';
import { Card } from '@design-system/components/data-display/Card';
import { Switch } from '@design-system/components/inputs/Switch';
import type { ResolvedPermissionSetEntry } from '../../types/consent';
import { CapabilitySetCard } from './CapabilitySetCard';
import { RequestedServiceGroup } from './RequestedServiceGroup';
import type { RequestedServiceEntry } from './PermissionSetsList';
import {
  applyReadOnlyMode,
  excludeSet,
  includeSet,
  readOnlyModeState,
  updateSet,
  type CapabilitySelections,
} from './capabilitySelection';

export interface CapabilitySetsListProps {
  permissionSets: ResolvedPermissionSetEntry[];
  /** Selection the list starts from when it mounts */
  initialSelection: CapabilitySelections;
  /** Whether Read-only mode starts on where the selection alone cannot tell (equal presets) */
  initialReadOnly?: boolean;
  /** Receives the selection and whether the user has Read-only mode on */
  onSelectionChange?: (selection: CapabilitySelections, readOnlyChosen: boolean) => void;
  agentName?: string;
  requestedServices?: RequestedServiceEntry[];
  onRequestedServiceRetry?: () => void;
}

const PartlyIcon = () => (
  <svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
    <path d="M8 1a7 7 0 100 14A7 7 0 008 1zm0 1.5v11a5.5 5.5 0 010-11z" />
  </svg>
);

export const CapabilitySetsList: React.FC<CapabilitySetsListProps> = ({
  permissionSets,
  initialSelection,
  initialReadOnly = false,
  onSelectionChange,
  agentName = 'This agent',
  requestedServices = [],
  onRequestedServiceRetry = () => {},
}) => {
  const headingId = useId();
  const [selection, setSelection] = useState<CapabilitySelections>(initialSelection);
  const [readOnlyChosen, setReadOnlyChosen] = useState(initialReadOnly);

  const hasMountEmitted = useRef(false);
  useEffect(() => {
    if (hasMountEmitted.current || !onSelectionChange) return;
    hasMountEmitted.current = true;
    onSelectionChange(selection, readOnlyChosen);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const change = (next: CapabilitySelections, nextReadOnly = readOnlyChosen) => {
    setSelection(next);
    setReadOnlyChosen(nextReadOnly);
    onSelectionChange?.(next, nextReadOnly);
  };

  const mode = readOnlyModeState(permissionSets, selection, readOnlyChosen);
  const orderedSets = [
    ...permissionSets.filter((entry) => entry.requirement_type === 'mandatory'),
    ...permissionSets.filter((entry) => entry.requirement_type === 'optional'),
  ];

  const placed = new Set<string>();
  const requestedGroups = requestedServices.map((entry) => {
    const covering = new Set(entry.coveringPermissionSetIds);
    const offered = orderedSets.filter((set) => covering.has(set.permission_set.id));
    const rows = offered.filter((set) => !placed.has(set.permission_set.id));
    const alsoAllowedBy = offered
      .filter((set) => placed.has(set.permission_set.id))
      .map((set) => set.permission_set.name);
    rows.forEach((set) => placed.add(set.permission_set.id));
    return { entry, offered, rows, alsoAllowedBy };
  });
  const ungroupedSets = orderedSets.filter((set) => !placed.has(set.permission_set.id));

  // A covering capability is marked in every set that offers it; a set opens while a request it
  // covers still lacks a checked covering capability.
  const askedFor = new Map<string, Set<string>>();
  const openForRequest = new Set<string>();
  for (const { result, coveringCapabilityIds = {} } of requestedServices) {
    for (const [setId, capabilityIds] of Object.entries(coveringCapabilityIds)) {
      const marked = askedFor.get(setId) ?? new Set<string>();
      capabilityIds.forEach((capabilityId) => marked.add(capabilityId));
      askedFor.set(setId, marked);
      if (result.selection !== 'on' && capabilityIds.length > 0) openForRequest.add(setId);
    }
  }

  const renderRow = (
    entry: ResolvedPermissionSetEntry,
    isFirst: boolean,
    isLast: boolean,
    inGroup = false,
  ) => (
    <CapabilitySetCard
      key={entry.permission_set.id}
      entry={entry}
      selected={selection[entry.permission_set.id]}
      onChange={(ids) => change(updateSet(selection, entry, ids))}
      onToggle={
        entry.requirement_type === 'optional'
          ? (included) =>
              change(
                included
                  ? includeSet(permissionSets, selection, entry, readOnlyChosen)
                  : excludeSet(selection, entry),
              )
          : undefined
      }
      askedFor={[...(askedFor.get(entry.permission_set.id) ?? [])]}
      openDetails={openForRequest.has(entry.permission_set.id)}
      inGroup={inGroup}
      isFirst={isFirst}
      isLast={isLast}
    />
  );

  return (
    <section aria-labelledby={headingId}>
      <h2 id={headingId} className="text-xl font-semibold text-trust-deep">
        Agent Permissions
      </h2>
      <div className="mt-1 mb-4 flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-neutral-600">Review what this agent may do on your behalf.</p>
        <Switch
          checked={mode === 'on'}
          onChange={(on) => change(applyReadOnlyMode(permissionSets, selection, on), on)}
          label="Read-only mode"
          status={
            mode === 'partly' && (
              <Badge variant="warning" size="sm" shape="rounded" iconBefore={<PartlyIcon />}>
                Partly
              </Badge>
            )
          }
        />
      </div>

      <Card padding="none" border="subtle" hover="none" className="overflow-hidden">
        {requestedGroups.map((group, groupIndex) => (
          <React.Fragment key={group.entry.result.serviceId}>
            {groupIndex > 0 && <hr className="border-neutral-200" />}
            <RequestedServiceGroup
              agentName={agentName}
              result={group.entry.result}
              hasCoveringSets={group.offered.length > 0}
              alsoAllowedBy={group.alsoAllowedBy}
              onRetry={onRequestedServiceRetry}
              unit="capability"
            >
              {group.rows.map((entry) => renderRow(entry, false, false, true))}
            </RequestedServiceGroup>
          </React.Fragment>
        ))}
        {ungroupedSets.map((entry, index) => (
          <React.Fragment key={entry.permission_set.id}>
            {(index > 0 || requestedGroups.length > 0) && <hr className="border-neutral-200" />}
            {renderRow(
              entry,
              index === 0 && requestedGroups.length === 0,
              index === ungroupedSets.length - 1,
            )}
          </React.Fragment>
        ))}
      </Card>
    </section>
  );
};

export default CapabilitySetsList;
