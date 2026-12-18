import { describe, expect, it } from 'vitest';
import type { CapabilityOffer, ResolvedPermissionSetEntry } from '../../types/consent';
import {
  applyPreset,
  applyReadOnlyMode,
  capabilityGrantRequest,
  capabilityPreset,
  capabilitySelectionErrors,
  excludeSet,
  groupCapabilities,
  hasDistinctPresets,
  includeSet,
  initialCapabilitySelection,
  initialReadOnlyMode,
  isFixedAtApproval,
  normalizeCapabilitySelection,
  keepsWriteAccess,
  readOnlyModeState,
  readOnlyPreset,
  fullPreset,
  servicesToConnect,
  storedPreset,
  toggleCapability,
  updateSet,
  withheldCapabilities,
} from './capabilitySelection';

const cap = (
  id: string,
  group: string,
  readOnly: boolean,
  requirement: 'mandatory' | 'optional' = 'optional',
  serviceIds = ['google'],
): CapabilityOffer => ({
  id,
  name: id,
  description: `${id} description`,
  read_only: readOnly,
  requirement_type: requirement,
  group: { id: group, name: group },
  service_ids: serviceIds,
});

// The broker sends read_only_preset and required_service_ids; the fixture sends the preset the
// broker would compute, unless a test overrides it.
const set = (
  id: string,
  requirement: 'mandatory' | 'optional',
  capabilities: CapabilityOffer[],
  server: Partial<Pick<ResolvedPermissionSetEntry, 'read_only_preset' | 'required_service_ids'>> = {},
): ResolvedPermissionSetEntry => ({
  permission_set: { id, name: id, description: `${id} description`, service_scopes: [] },
  requirement_type: requirement,
  capabilities,
  read_only_preset: capabilities
    .filter((capability) => capability.read_only || capability.requirement_type === 'mandatory')
    .map((capability) => capability.id),
  required_service_ids: [],
  ...server,
});

const workspace = set('workspace', 'mandatory', [
  cap('view-events', 'Calendar', true, 'mandatory'),
  cap('edit-events', 'Calendar', false),
  cap('delete-events', 'Calendar', false),
  cap('view-files', 'Drive', true),
  cap('edit-files', 'Drive', false),
  cap('share-files', 'Drive', false),
  cap('read-messages', 'Chat', true),
  cap('send-messages', 'Chat', false),
]);
const workspaceFull = workspace.capabilities!.map((capability) => capability.id);
const workspaceReadOnly = ['view-events', 'view-files', 'read-messages'];

const github = set('github', 'mandatory', [
  cap('read-repos', 'Repositories', true, 'optional', ['github']),
  cap('write-repos', 'Repositories', false, 'optional', ['github']),
]);
const incidents = set('incidents', 'optional', [
  cap('view-incidents', 'Incidents', true, 'optional', ['pagerduty']),
  cap('resolve-incidents', 'Incidents', false, 'optional', ['pagerduty']),
]);
const slack = set('slack', 'optional', [
  cap('post-updates', 'Channels', false, 'mandatory', ['slack']),
]);
const opsSets = [github, incidents, slack];
const deploys = set('deploys', 'optional', [
  cap('trigger-deploys', 'Deploys', false, 'optional', ['github']),
]);

describe('presets', () => {
  it('derives the Full preset from every offered capability and the read-only preset from read-only and mandatory ones', () => {
    expect(fullPreset(workspace)).toEqual(workspaceFull);
    expect(readOnlyPreset(workspace)).toEqual(workspaceReadOnly);
    expect(readOnlyPreset(slack)).toEqual(['post-updates']);
    expect(hasDistinctPresets(workspace)).toBe(true);
    expect(hasDistinctPresets(slack)).toBe(false);
  });

  it.each([
    ['the Full preset', workspaceFull, 'full'],
    ['the Full preset in another order', [...workspaceFull].reverse(), 'full'],
    ['the read-only preset', workspaceReadOnly, 'read-only'],
    ['a hand-checked read-only preset', ['read-messages', 'view-files', 'view-events'], 'read-only'],
    ['one write added to read-only', [...workspaceReadOnly, 'edit-events'], 'custom'],
    ['one capability removed from Full', workspaceFull.slice(0, -1), 'custom'],
  ])('derives the row state for %s', (_name, ids, expected) => {
    expect(capabilityPreset(workspace, ids)).toBe(expected);
  });

  it('shows Full when both presets are equal', () => {
    expect(capabilityPreset(slack, ['post-updates'])).toBe('full');
  });

  it('applies a preset in set order', () => {
    expect(applyPreset(workspace, 'read-only')).toEqual(workspaceReadOnly);
    expect(applyPreset(workspace, 'full')).toEqual(workspaceFull);
  });
});

describe('Read-only Mode state', () => {
  it.each([
    ['every included set at Full', { workspace: workspaceFull }, 'off'],
    ['every included set at read-only', { workspace: workspaceReadOnly }, 'on'],
    ['a custom set', { workspace: [...workspaceReadOnly, 'edit-events'] }, 'partly'],
    ['no included set', {}, 'off'],
  ])('is derived for %s', (_name, selection, expected) => {
    expect(readOnlyModeState([workspace], selection)).toBe(expected);
  });

  it('is off when every included set has equal presets', () => {
    expect(readOnlyModeState([slack], { slack: ['post-updates'] })).toBe('off');
  });

  it('follows the chosen mode when every included set has equal presets', () => {
    expect(readOnlyModeState([slack], { slack: ['post-updates'] }, true)).toBe('on');
    expect(readOnlyModeState([workspace], { workspace: workspaceFull }, true)).toBe('off');
  });

  it('is on when a set keeps a mandatory write capability at its read-only preset', () => {
    const selection = applyReadOnlyMode(opsSets, {
      github: fullPreset(github),
      incidents: fullPreset(incidents),
      slack: ['post-updates'],
    }, true);
    expect(selection).toEqual({
      github: ['read-repos'],
      incidents: ['view-incidents'],
      slack: ['post-updates'],
    });
    expect(readOnlyModeState(opsSets, selection)).toBe('on');
  });

  it('is partly when one set is at Full and another at read-only', () => {
    expect(
      readOnlyModeState(opsSets, { github: ['read-repos'], incidents: fullPreset(incidents) }),
    ).toBe('partly');
  });
});

describe('switching Read-only mode', () => {
  it('switches every included set to its read-only preset and leaves excluded sets out', () => {
    expect(applyReadOnlyMode(opsSets, { github: fullPreset(github) }, true)).toEqual({
      github: ['read-repos'],
    });
  });

  it('re-checks an optional read-only capability the user had unchecked, so the state is on', () => {
    const unchecked = { workspace: ['view-events', 'read-messages'] };
    const selection = applyReadOnlyMode([workspace], unchecked, true);
    expect(selection).toEqual({ workspace: workspaceReadOnly });
    expect(readOnlyModeState([workspace], selection)).toBe('on');
  });

  it('switches off an optional set with nothing read-only to offer', () => {
    const selection = applyReadOnlyMode(
      [github, deploys],
      { github: fullPreset(github), deploys: fullPreset(deploys) },
      true,
    );
    expect(selection).toEqual({ github: ['read-repos'] });
    expect(readOnlyModeState([github, deploys], selection)).toBe('on');
  });

  it('restores the Full preset when switched off', () => {
    expect(applyReadOnlyMode([workspace], { workspace: workspaceReadOnly }, false)).toEqual({
      workspace: workspaceFull,
    });
  });
});

describe('Keeps write access', () => {
  it('names the mandatory write capability of a set at its read-only preset', () => {
    expect(keepsWriteAccess(slack, ['post-updates']).map((capability) => capability.id)).toEqual([
      'post-updates',
    ]);
  });

  it('is empty for a set whose mandatory capabilities only read', () => {
    expect(keepsWriteAccess(workspace, workspaceReadOnly)).toEqual([]);
  });

  it('is empty for a set that is not at its read-only preset', () => {
    const writer = set('writer', 'mandatory', [
      cap('post', 'Channels', false, 'mandatory', ['slack']),
      cap('read', 'Channels', true, 'optional', ['slack']),
      cap('delete', 'Channels', false, 'optional', ['slack']),
    ]);
    expect(keepsWriteAccess(writer, ['post', 'read', 'delete'])).toEqual([]);
    expect(keepsWriteAccess(writer, ['post', 'read']).map((capability) => capability.id)).toEqual(['post']);
  });
});

describe('editing a selection', () => {
  it('checks and unchecks capabilities in set order and never unchecks a mandatory one', () => {
    expect(toggleCapability(workspace, workspaceReadOnly, 'edit-events', true)).toEqual([
      'view-events',
      'edit-events',
      'view-files',
      'read-messages',
    ]);
    expect(toggleCapability(workspace, workspaceReadOnly, 'view-files', false)).toEqual([
      'view-events',
      'read-messages',
    ]);
    expect(toggleCapability(workspace, workspaceReadOnly, 'view-events', false)).toEqual(
      workspaceReadOnly,
    );
  });

  it('switches an optional set off when its last capability is unchecked', () => {
    const selection = { github: ['read-repos'], incidents: ['view-incidents'] };
    expect(updateSet(selection, incidents, [])).toEqual({ github: ['read-repos'] });
    expect(updateSet(selection, github, [])).toEqual({ github: [], incidents: ['view-incidents'] });
    expect(excludeSet(selection, incidents)).toEqual({ github: ['read-repos'] });
  });

  it('includes a set at Full, or at read-only while Read-only mode is on', () => {
    expect(includeSet(opsSets, { github: fullPreset(github) }, incidents)).toEqual({
      github: fullPreset(github),
      incidents: fullPreset(incidents),
    });
    expect(includeSet(opsSets, { github: ['read-repos'] }, incidents)).toEqual({
      github: ['read-repos'],
      incidents: ['view-incidents'],
    });
  });

  it('includes a set with nothing read-only to offer at Full while Read-only mode is on', () => {
    expect(includeSet([github, deploys], { github: ['read-repos'] }, deploys)).toEqual({
      github: ['read-repos'],
      deploys: ['trigger-deploys'],
    });
  });
});

describe('services to connect', () => {
  it('unions the services of the selected capabilities in included sets', () => {
    expect(
      servicesToConnect(opsSets, { github: ['read-repos'], slack: ['post-updates'] }),
    ).toEqual(['github', 'slack']);
  });

  it('drops a service once no selected capability needs it', () => {
    const docs = set('docs', 'mandatory', [
      cap('read-docs', 'Docs', true, 'optional', ['drive']),
      cap('sync-docs', 'Docs', false, 'optional', ['drive', 'dropbox']),
    ]);
    expect(servicesToConnect([docs], { docs: ['read-docs', 'sync-docs'] })).toEqual([
      'drive',
      'dropbox',
    ]);
    expect(servicesToConnect([docs], { docs: ['read-docs'] })).toEqual(['drive']);
  });
});

describe('request body', () => {
  it('posts Full intent for a set at its Full preset', () => {
    expect(
      capabilityGrantRequest(opsSets, {
        slack: ['post-updates'],
        github: ['write-repos', 'read-repos'],
      }),
    ).toEqual({
      github: { intent: 'full' },
      slack: { intent: 'full' },
    });
  });

  it('posts Read-only intent for a set at its read-only preset', () => {
    expect(capabilityGrantRequest([workspace], { workspace: readOnlyPreset(workspace) })).toEqual({
      workspace: { intent: 'read_only' },
    });
  });

  // Review of PR #650: the server rejects Read-only intent for a set with a mandatory write
  // capability, so a read-only preset that keeps one goes as explicit IDs.
  it('posts a read-only preset that keeps a mandatory write capability as explicit IDs', () => {
    const writer = set('writer', 'mandatory', [
      cap('post', 'Channels', false, 'mandatory', ['slack']),
      cap('read', 'Channels', true, 'optional', ['slack']),
      cap('delete', 'Channels', false, 'optional', ['slack']),
    ]);
    expect(capabilityGrantRequest([writer], { writer: ['post', 'read'] })).toEqual({
      writer: { granted_capability_ids: ['post', 'read'] },
    });
    const selection = applyReadOnlyMode(opsSets, { slack: [], github: [] }, true);
    expect(capabilityGrantRequest(opsSets, selection, null, true).slack).toEqual({
      granted_capability_ids: ['post-updates'],
    });
  });

  it('posts any other selection as explicit IDs in set order', () => {
    expect(capabilityGrantRequest([workspace], { workspace: ['edit-events', 'view-events'] })).toEqual({
      workspace: { granted_capability_ids: ['view-events', 'edit-events'] },
    });
  });

  it('posts Read-only intent for equal presets while Read-only mode is on', () => {
    const readOnlyOnly = set('reports', 'optional', [cap('view-reports', 'Reports', true)]);
    const selection = applyReadOnlyMode([workspace, readOnlyOnly], { workspace: [], reports: [] }, true);
    expect(readOnlyModeState([workspace, readOnlyOnly], selection)).toBe('on');
    expect(capabilityGrantRequest([workspace, readOnlyOnly], selection)).toEqual({
      workspace: { intent: 'read_only' },
      reports: { intent: 'read_only' },
    });
  });

  it('keeps stored Read-only intent for equal presets', () => {
    const readOnlyOnly = set('reports', 'optional', [cap('view-reports', 'Reports', true)]);
    const selection = { reports: ['view-reports'] };
    expect(capabilityGrantRequest([readOnlyOnly], selection)).toEqual({ reports: { intent: 'full' } });
    expect(
      capabilityGrantRequest([readOnlyOnly], selection, {
        reports: { intent: 'read_only', resolved_capability_ids: ['view-reports'] },
      }),
    ).toEqual({ reports: { intent: 'read_only' } });
  });

  it('posts Read-only intent for equal presets once Read-only mode was chosen', () => {
    const readOnlyOnly = set('reports', 'optional', [cap('view-reports', 'Reports', true)]);
    const selection = applyReadOnlyMode([readOnlyOnly], { reports: ['view-reports'] }, true);
    expect(capabilityGrantRequest([readOnlyOnly], selection, null, true)).toEqual({
      reports: { intent: 'read_only' },
    });
  });

  it('names a service the broker requires that no selected capability of a set uses', () => {
    const ops = set(
      'ops',
      'mandatory',
      [cap('read-repos', 'Repositories', true, 'optional', ['github']), cap('page', 'Incidents', false, 'optional', ['pagerduty'])],
      { required_service_ids: ['pagerduty'] },
    );
    expect(capabilitySelectionErrors([ops], { ops: ['read-repos'] }, { pagerduty: 'PagerDuty' })).toEqual([
      'Choose a capability that uses PagerDuty in ops.',
    ]);
    expect(capabilitySelectionErrors([ops], { ops: ['read-repos', 'page'] }, { pagerduty: 'PagerDuty' })).toEqual([]);
  });

  // Architecture review of PR #650 (F2): the screen applies the broker's lists, so a service it
  // knows as mandatory, but the broker does not require for the set, never blocks the selection.
  it('requires only the services the broker names for the set', () => {
    const ops = set('ops', 'mandatory', [
      cap('read-repos', 'Repositories', true, 'optional', ['github']),
      cap('post', 'Channels', false, 'optional', ['slack']),
    ]);
    expect(capabilitySelectionErrors([ops], { ops: ['read-repos'] }, { slack: 'Slack' })).toEqual([]);
  });

  it('takes the Read-only preset from the broker', () => {
    const reports = set('reports', 'optional', [cap('view', 'Reports', true), cap('export', 'Reports', true)], {
      read_only_preset: ['view'],
    });
    expect(readOnlyPreset(reports)).toEqual(['view']);
    expect(capabilityPreset(reports, ['view'])).toBe('read-only');
  });

  it('reports a mandatory set without any capability', () => {
    expect(capabilitySelectionErrors(opsSets, { github: [] })).toEqual([
      'Choose at least one capability for github.',
    ]);
    expect(capabilitySelectionErrors(opsSets, { github: ['read-repos'] })).toEqual([]);
    expect(capabilitySelectionErrors([incidents], {})).toEqual([
      'Please select at least one permission set',
    ]);
  });
});

describe('initial selection', () => {
  it('starts first consent with every set at its Full preset', () => {
    expect(initialCapabilitySelection(opsSets, null)).toEqual({
      github: fullPreset(github),
      incidents: fullPreset(incidents),
      slack: ['post-updates'],
    });
  });

  it('starts first consent with an optional set that offers nothing switched off', () => {
    const empty = set('empty', 'optional', []);
    expect(initialCapabilitySelection([github, empty], null)).toEqual({ github: fullPreset(github) });
  });

  it('rebuilds a stored grant, adding mandatory capabilities and dropping capabilities no longer offered', () => {
    expect(
      initialCapabilitySelection([workspace, incidents], {
        workspace: { resolved_capability_ids: ['edit-events', 'retired'] },
      }),
    ).toEqual({ workspace: ['view-events', 'edit-events'] });
  });

  it('starts a mandatory set missing from the grant at Full', () => {
    expect(initialCapabilitySelection([github, incidents], {})).toEqual({
      github: fullPreset(github),
    });
  });
});

describe('restoring a selection', () => {
  it('drops unknown sets and capabilities no longer offered, and adds mandatory ones', () => {
    expect(
      normalizeCapabilitySelection([workspace, incidents], {
        workspace: ['edit-events', 'retired'],
        incidents: ['retired'],
        removed: ['view-events'],
      }),
    ).toEqual({ workspace: ['view-events', 'edit-events'] });
  });

  it('starts a mandatory set missing from the selection at Full', () => {
    expect(normalizeCapabilitySelection([github], {})).toEqual({ github: fullPreset(github) });
  });
});

describe('initial Read-only mode', () => {
  it('is chosen when every included set stores Read-only intent', () => {
    expect(
      initialReadOnlyMode({ reports: ['view-reports'] }, {
        reports: { intent: 'read_only', resolved_capability_ids: ['view-reports'] },
      }),
    ).toBe(true);
    expect(
      initialReadOnlyMode({ reports: ['view-reports'] }, {
        reports: { intent: 'full', resolved_capability_ids: ['view-reports'] },
      }),
    ).toBe(false);
    expect(initialReadOnlyMode({ reports: ['view-reports'] }, null)).toBe(false);
  });
});

describe('delegation detail views', () => {
  it('groups capabilities by group in set order', () => {
    expect(
      groupCapabilities(workspace.capabilities!).map((group) => [
        group.name,
        group.capabilities.map((capability) => capability.id),
      ]),
    ).toEqual([
      ['Calendar', ['view-events', 'edit-events', 'delete-events']],
      ['Drive', ['view-files', 'edit-files', 'share-files']],
      ['Chat', ['read-messages', 'send-messages']],
    ]);
  });

  it('marks an explicit selection equal to the Full preset as fixed at approval', () => {
    expect(isFixedAtApproval(workspace, { resolved_capability_ids: workspaceFull })).toBe(
      true,
    );
    expect(isFixedAtApproval(workspace, { intent: 'full', resolved_capability_ids: workspaceFull })).toBe(
      false,
    );
    expect(
      isFixedAtApproval(workspace, { resolved_capability_ids: workspaceReadOnly }),
    ).toBe(false);
  });

  it('shows the stored intent as the preset', () => {
    expect(storedPreset(workspace, { intent: 'read_only', resolved_capability_ids: workspaceFull })).toBe('read-only');
    expect(storedPreset(workspace, { intent: 'full', resolved_capability_ids: workspaceReadOnly })).toBe('full');
    expect(storedPreset(workspace, { resolved_capability_ids: workspaceReadOnly })).toBe('read-only');
  });

  it('lists withheld capabilities in set order', () => {
    expect(
      withheldCapabilities(workspace, [...workspaceReadOnly, 'edit-events']).map(
        (capability) => capability.id,
      ),
    ).toEqual(['delete-events', 'edit-files', 'share-files', 'send-messages']);
  });
});
