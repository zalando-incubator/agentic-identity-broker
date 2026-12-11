/**
 * DelegationSummary — the body of the delegation detail (State E of
 * specs/20261127-103502-consent-capability-narrowing, FR-007).
 *
 * Per granted set: the derived preset, granted capabilities by group, and what was not granted.
 * An explicit selection that equals the Full preset is marked as fixed at approval, because it
 * does not follow capabilities added later. Connected accounts follow in their own section, with
 * a Login for every service the granted capabilities need that is not connected.
 */

import React, { useId } from 'react';
import { Badge } from '@design-system/components/primitives/Badge';
import { Button } from '@design-system/components/primitives/Button';
import { Card } from '@design-system/components/data-display/Card';
import type { CapabilitySelection, ResolvedPermissionSetEntry } from '../../types/consent';
import {
  groupCapabilities,
  isFixedAtApproval,
  storedPreset,
  presetLabel,
  servicesToConnect,
  withheldCapabilities,
} from './capabilitySelection';

/** Positive status colours of DECISION_TREES.md; small text needs 4.5:1, which white on success-primary misses */
export const positiveBadge = 'bg-success-light text-success-dark border-success-primary';

export interface DelegationSummaryProps {
  permissionSets: ResolvedPermissionSetEntry[];
  capabilitySelections: Record<string, CapabilitySelection>;
  serviceNames: Record<string, string>;
  connectedServiceIds: string[];
  onLogin: (serviceId: string) => void;
}

export const DelegationSummary: React.FC<DelegationSummaryProps> = ({
  permissionSets,
  capabilitySelections,
  serviceNames,
  connectedServiceIds,
  onLogin,
}) => {
  const grantedHeadingId = useId();
  const accountsHeadingId = useId();
  const grantedSets = permissionSets.filter(
    (entry) => capabilitySelections[entry.permission_set.id] !== undefined,
  );
  const granted = Object.fromEntries(
    grantedSets.map((entry) => [
      entry.permission_set.id,
      capabilitySelections[entry.permission_set.id].resolved_capability_ids,
    ]),
  );
  const accounts = servicesToConnect(grantedSets, granted);
  const connected = new Set(connectedServiceIds);

  return (
    <div className="space-y-6">
      <section aria-labelledby={grantedHeadingId} className="space-y-4">
        <h2 id={grantedHeadingId} className="text-xl font-semibold text-trust-deep">
          What this agent may do
        </h2>
        <Card padding="none" border="subtle" hover="none" className="overflow-hidden">
          {grantedSets.map((entry, index) => {
            const stored = capabilitySelections[entry.permission_set.id];
            const ids = new Set(stored.resolved_capability_ids);
            const preset = storedPreset(entry, stored);
            const groups = groupCapabilities(
              (entry.capabilities ?? []).filter((capability) => ids.has(capability.id)),
            );
            const withheld = withheldCapabilities(entry, stored.resolved_capability_ids);
            const isMandatory = entry.requirement_type === 'mandatory';
            return (
              <React.Fragment key={entry.permission_set.id}>
                {index > 0 && <hr className="border-neutral-200" />}
                <div data-testid="delegation-set" className="px-6 py-5 space-y-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="text-base font-semibold text-trust-deep">
                      {entry.permission_set.name}
                    </h3>
                    <Badge variant={isMandatory ? 'primary' : 'neutral'} size="sm" shape="rounded">
                      {isMandatory ? 'Required' : 'Optional'}
                    </Badge>
                    <Badge
                      variant={preset === 'custom' ? 'warning' : 'success'}
                      size="sm"
                      shape="rounded"
                      className={preset === 'custom' ? undefined : positiveBadge}
                    >
                      {presetLabel[preset]}
                    </Badge>
                  </div>
                  {isFixedAtApproval(entry, stored) && (
                    <p className="text-sm text-neutral-700">
                      Fixed at approval. New capabilities need your approval
                    </p>
                  )}
                  {stored.intent === 'read_only' && (
                    <p className="text-sm text-neutral-700">
                      Read-only. New write capabilities need your approval
                    </p>
                  )}
                  {groups.length > 0 && (
                    <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
                      {groups.map((group) => (
                        <React.Fragment key={group.id}>
                          <dt className="font-medium text-trust">{group.name}</dt>
                          <dd className="text-neutral-700">
                            {group.capabilities.map((capability) => capability.name).join(' · ')}
                          </dd>
                        </React.Fragment>
                      ))}
                    </dl>
                  )}
                  {withheld.length > 0 && (
                    <p data-testid="not-granted" className="text-sm text-neutral-600">
                      Not granted: {withheld.map((capability) => capability.name).join(', ')}
                    </p>
                  )}
                </div>
              </React.Fragment>
            );
          })}
        </Card>
      </section>

      {accounts.length > 0 && (
        <section aria-labelledby={accountsHeadingId} className="space-y-4">
          <h2 id={accountsHeadingId} className="text-xl font-semibold text-trust-deep">
            Connected accounts
          </h2>
          <Card padding="none" border="subtle" hover="none">
            <ul className="divide-y divide-neutral-200">
              {accounts.map((serviceId) => {
                const name = serviceNames[serviceId] ?? serviceId;
                return (
                  <li key={serviceId} className="flex items-center justify-between gap-3 px-6 py-4">
                    <span className="text-sm font-medium text-trust-deep">{name}</span>
                    {connected.has(serviceId) ? (
                      <Badge variant="success" size="sm" shape="rounded" className={positiveBadge}>
                        Connected
                      </Badge>
                    ) : (
                      <span className="flex items-center gap-3">
                        <span className="text-sm text-neutral-700">Not connected</span>
                        <Button
                          variant="primary"
                          size="sm"
                          aria-label={`Login to ${name}`}
                          onClick={() => onLogin(serviceId)}
                        >
                          Login
                        </Button>
                      </span>
                    )}
                  </li>
                );
              })}
            </ul>
          </Card>
        </section>
      )}
    </div>
  );
};

export default DelegationSummary;
