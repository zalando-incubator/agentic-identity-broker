/**
 * Live Save gate for services requested through Virtual Service Scopes
 * (specs/055-incremental-service-authorization, FR-009–FR-011).
 *
 * The server supplies, per requested service, its required scopes, baseline usability and every
 * covering permission set's supplied required scopes and contribution usability, all from one
 * verified session snapshot. This recombines them for the current unsaved selection. The server
 * re-evaluates the submitted selection afresh on Save.
 *
 * The per-service screen counts a covering set once it includes the service. The capability
 * screen counts only the checked covering capabilities of included sets (research R9), and its
 * sentences point to the capabilities marked Asked for rather than to scopes.
 */

import type {
  CoveringPermissionSet,
  RequestedServiceCoverage,
  RequestedServiceUsability,
} from '../../types/consent';

/** Whether the selection turns on covering sets that together supply every required scope */
export type RequestedServiceSelection = 'none' | 'incomplete' | 'on';

export interface RequestedServiceResult {
  serviceId: string;
  serviceName: string;
  satisfied: boolean;
  /** Baseline usability combined with every selected candidate's contribution */
  login: RequestedServiceUsability;
  selection: RequestedServiceSelection;
  missingScopes: string[];
  /** Empty when satisfied; otherwise one sentence naming every unmet condition */
  reason: string;
}

const loginPrecedence: RequestedServiceUsability[] = ['unavailable', 'missing', 'unusable'];

/** What the user turns on to allow a requested service */
export type RequestedServiceUnit = 'permission set' | 'capability';

/** The required scopes a covering set supplies under the selection, or undefined when it supplies none */
type Contribution = (
  service: RequestedServiceCoverage,
  candidate: CoveringPermissionSet,
) => string[] | undefined;

/** Per-service screen: selection maps each set to its included service IDs. */
export function evaluateRequestedServices(
  coverage: RequestedServiceCoverage[],
  selection: Record<string, string[]>,
  serviceNames: Record<string, string>,
): RequestedServiceResult[] {
  return evaluate(coverage, serviceNames, 'permission set', (service, candidate) =>
    selection[candidate.permission_set_id]?.includes(service.service_id)
      ? candidate.supplied_required_scopes
      : undefined,
  );
}

/** Capability screen: selection maps each included set to its checked capability IDs. */
export function evaluateRequestedServicesByCapability(
  coverage: RequestedServiceCoverage[],
  selection: Record<string, string[]>,
  serviceNames: Record<string, string>,
): RequestedServiceResult[] {
  return evaluate(coverage, serviceNames, 'capability', (_service, candidate) => {
    const checked = new Set(selection[candidate.permission_set_id] ?? []);
    const covering = (candidate.covering_capabilities ?? []).filter((capability) =>
      checked.has(capability.capability_id),
    );
    return covering.length > 0
      ? covering.flatMap((capability) => capability.supplied_required_scopes)
      : undefined;
  });
}

function evaluate(
  coverage: RequestedServiceCoverage[],
  serviceNames: Record<string, string>,
  unit: RequestedServiceUnit,
  contribution: Contribution,
): RequestedServiceResult[] {
  return coverage.map((service) => {
    const name = serviceNames[service.service_id] ?? service.service_id;

    const contributions = service.covering_permission_sets.map((candidate) => ({
      candidate,
      scopes: contribution(service, candidate),
    }));
    const selected = contributions
      .filter((entry) => entry.scopes !== undefined)
      .map((entry) => entry.candidate);
    const supplied = new Set(contributions.flatMap((entry) => entry.scopes ?? []));
    const missingScopes =
      selected.length === 0 ? [] : service.required_scopes.filter((scope) => !supplied.has(scope));
    const selectionState: RequestedServiceSelection =
      selected.length === 0 ? 'none' : missingScopes.length > 0 ? 'incomplete' : 'on';

    const usabilities = [service.usability, ...selected.map((candidate) => candidate.usability)];
    const login = loginPrecedence.find((state) => usabilities.includes(state)) ?? 'usable';

    const satisfied = selectionState === 'on' && login === 'usable';
    return {
      serviceId: service.service_id,
      serviceName: name,
      satisfied,
      login,
      selection: selectionState,
      missingScopes,
      reason: satisfied
        ? ''
        : unmetSentence(service, name, login, selectionState, missingScopes, unit),
    };
  });
}

function unmetSentence(
  service: RequestedServiceCoverage,
  name: string,
  login: RequestedServiceUsability,
  selection: RequestedServiceSelection,
  missingScopes: string[],
  unit: RequestedServiceUnit,
): string {
  if (service.covering_permission_sets.length === 0) {
    return `To save: ask an administrator to add a permission set that allows ${name}.`;
  }
  const steps: string[] = [];
  if (login === 'missing' || login === 'unusable') {
    steps.push(`log in to ${name} under Connect Your Accounts`);
  } else if (login === 'unavailable') {
    steps.push(`retry the ${name} check`);
  }
  if (unit === 'capability') {
    // The capability screen marks the covering capabilities instead of naming scopes (FR-001).
    if (selection === 'none') {
      steps.push(`turn on a capability marked Asked for under ${name}`);
    } else if (selection === 'incomplete') {
      steps.push(`turn on more capabilities marked Asked for under ${name}`);
    }
  } else if (selection === 'none') {
    steps.push(`turn on a permission set that allows ${steps.length > 0 ? 'it' : name}`);
  } else if (selection === 'incomplete') {
    steps.push(`turn on permission sets that together give ${name} ${missingScopes.join(', ')}`);
  }
  return `To save: ${steps.join(' and ')}.`;
}
