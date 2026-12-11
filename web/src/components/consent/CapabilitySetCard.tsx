/**
 * CapabilitySetCard — one permission set row on the capability consent screen
 * (specs/20261127-103502-consent-capability-narrowing, FR-001–FR-005).
 *
 * The row names the set, never a service or scope. An included set shows its Read-only / Full
 * preset control, a Custom badge when the selection matches neither preset, and an expandable
 * list of capability checkboxes under their group headings. Mandatory capabilities stay checked.
 * Capabilities a requested service needs carry an Asked for badge, never the service's name.
 */

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Accordion } from '@design-system/components/advanced/Accordion';
import { Avatar } from '@design-system/components/primitives/Avatar';
import { Badge } from '@design-system/components/primitives/Badge';
import { Checkbox } from '@design-system/components/inputs/Checkbox';
import { SegmentedControl } from '@design-system/components/inputs/SegmentedControl';
import { Switch } from '@design-system/components/inputs/Switch';
import type { ResolvedPermissionSetEntry } from '../../types/consent';
import {
  applyPreset,
  capabilityPreset,
  groupCapabilities,
  hasDistinctPresets,
  keepsWriteAccess,
  presetLabel,
  toggleCapability,
} from './capabilitySelection';

const presetOptions = [
  { value: 'read-only' as const, label: presetLabel['read-only'] },
  { value: 'full' as const, label: presetLabel.full },
];

export interface CapabilitySetCardProps {
  entry: ResolvedPermissionSetEntry;
  /** Checked capability IDs; undefined when the set is switched off */
  selected?: string[];
  onChange: (ids: string[]) => void;
  /** Include toggle of an optional set */
  onToggle?: (included: boolean) => void;
  /** Capabilities a requested service needs, marked Asked for */
  askedFor?: string[];
  /** Show the capability list when the set is included, as while a request is not yet allowed */
  openDetails?: boolean;
  isFirst?: boolean;
  isLast?: boolean;
}

function joinNames(names: string[]): string {
  return names.length < 2
    ? (names[0] ?? '')
    : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

export const CapabilitySetCard: React.FC<CapabilitySetCardProps> = ({
  entry,
  selected,
  onChange,
  onToggle,
  askedFor = [],
  openDetails = false,
  isFirst = false,
  isLast = false,
}) => {
  const { permission_set: permissionSet } = entry;
  const isMandatory = entry.requirement_type === 'mandatory';
  const isIncluded = selected !== undefined;
  const ids = selected ?? [];
  const preset = capabilityPreset(entry, ids);
  const keptWrites = isIncluded ? keepsWriteAccess(entry, ids) : [];
  const [isExpanded, setIsExpanded] = useState(openDetails);
  const expandedRef = useRef(openDetails);
  const handleExpandedChange = useCallback((open: string[]) => {
    expandedRef.current = open.length > 0;
    setIsExpanded(open.length > 0);
  }, []);
  // The accordion opens only on mount, so a request that becomes unmet after the row rendered
  // remounts it open. A request that becomes met leaves the list as the user has it.
  const [detailsMount, setDetailsMount] = useState(0);
  useEffect(() => {
    if (openDetails && !expandedRef.current) setDetailsMount((mount) => mount + 1);
  }, [openDetails]);
  const checkboxId = (capabilityId: string) => `capability-${permissionSet.id}-${capabilityId}`;
  const askedForId = (capabilityId: string) => `${checkboxId(capabilityId)}-asked-for`;
  const detailsId = `capabilities-${permissionSet.id}`;

  const details = (
    <div className="space-y-4">
      {groupCapabilities(entry.capabilities ?? []).map((group) => (
        <div key={group.id} className="space-y-2">
          <h4 className="text-sm font-semibold text-trust">{group.name}</h4>
          {group.capabilities.map((capability) => {
            const locked = capability.requirement_type === 'mandatory';
            const checked = ids.includes(capability.id);
            const asked = askedFor.includes(capability.id);
            const checkbox = (
              <Checkbox
                key={capability.id}
                id={checkboxId(capability.id)}
                label={capability.name}
                description={
                  locked
                    ? `Required by this agent. ${capability.description}`
                    : capability.description
                }
                aria-describedby={asked ? askedForId(capability.id) : undefined}
                checked={checked}
                disabled={locked}
                onChange={(event) =>
                  onChange(toggleCapability(entry, ids, capability.id, event.target.checked))
                }
              />
            );
            return asked ? (
              <div key={capability.id} className="flex items-start justify-between gap-3">
                {checkbox}
                <Badge
                  id={askedForId(capability.id)}
                  variant={checked ? 'success' : 'warning'}
                  size="sm"
                  shape="rounded"
                  className="flex-shrink-0"
                >
                  Asked for
                </Badge>
              </div>
            ) : (
              checkbox
            );
          })}
        </div>
      ))}
    </div>
  );

  return (
    <div
      data-testid={`permission-set-${isMandatory ? 'mandatory' : 'optional'}`}
      className={[
        'px-6 border-l-4 transition-colors duration-150',
        !isIncluded
          ? 'border-transparent'
          : keptWrites.length > 0
            ? 'border-warning-primary'
            : 'border-success-primary',
        isFirst ? 'pt-6' : 'pt-4',
        isLast ? 'pb-6' : 'pb-4',
        isIncluded ? 'bg-trust-light/20' : 'hover:bg-neutral-50',
      ].join(' ')}
    >
      <div className="flex items-start gap-4">
        <div className="flex-shrink-0">
          <Avatar initials={permissionSet.name.charAt(0).toUpperCase()} size="lg" shape="rounded" />
        </div>

        <div className="flex-1 min-w-0 space-y-3">
          <div>
            <div className="flex items-center gap-2 flex-wrap mb-1">
              <h3 className="text-base font-semibold text-trust-deep">{permissionSet.name}</h3>
              <Badge variant={isMandatory ? 'primary' : 'neutral'} size="sm" shape="rounded">
                {isMandatory ? 'Required' : 'Optional'}
              </Badge>
            </div>
            <p className="text-sm text-neutral-600">{permissionSet.description}</p>
          </div>

          {isIncluded && (
            <>
              <div className="flex flex-wrap items-center gap-3">
                {hasDistinctPresets(entry) && (
                  <SegmentedControl
                    aria-label={`Preset for ${permissionSet.name}`}
                    size="sm"
                    options={presetOptions}
                    value={preset === 'custom' ? null : preset}
                    onChange={(next) => onChange(applyPreset(entry, next))}
                  />
                )}
                {preset === 'custom' && (
                  <Badge variant="warning" size="sm" shape="rounded">
                    Custom
                  </Badge>
                )}
                {keptWrites.length > 0 && (
                  <Badge variant="warning" size="sm" shape="rounded">
                    Keeps write access
                  </Badge>
                )}
              </div>

              {keptWrites.length > 0 && (
                <p className="text-sm text-neutral-700">
                  {joinNames(keptWrites.map((capability) => capability.name))}{' '}
                  {keptWrites.length === 1 ? 'is' : 'are'} required in this set.
                  {!isMandatory &&
                    ` Switch the set off to withhold ${keptWrites.length === 1 ? 'it' : 'them'}.`}
                </p>
              )}

              <Accordion
                key={detailsMount}
                size="sm"
                onChange={handleExpandedChange}
                defaultOpen={openDetails ? detailsId : undefined}
                items={[
                  {
                    id: detailsId,
                    title: isExpanded ? 'Hide details' : `Show what ${presetLabel[preset]} includes`,
                    content: details,
                  },
                ]}
              />
            </>
          )}
        </div>

        {!isMandatory && onToggle && (
          <Switch
            checked={isIncluded}
            onChange={onToggle}
            aria-label={`Toggle ${permissionSet.name}`}
          />
        )}
      </div>
    </div>
  );
};

export default CapabilitySetCard;
