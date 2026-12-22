import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { DelegationSummary } from './DelegationSummary';
import type {
  CapabilityOffer,
  CapabilitySelection,
  ResolvedPermissionSetEntry,
} from '../../types/consent';

const google = 'svc-google';
const zoom = 'svc-zoom';

const cap = (
  id: string,
  name: string,
  group: string,
  readOnly: boolean,
  requirement: 'mandatory' | 'optional' = 'optional',
  serviceIds = [google],
): CapabilityOffer => ({
  id,
  name,
  description: `${name} in your account`,
  read_only: readOnly,
  requirement_type: requirement,
  group: { id: `group-${group}`, name: group },
  service_ids: serviceIds,
});

const offers = [
  cap('view-events', 'View events', 'Calendar', true, 'mandatory'),
  cap('edit-events', 'Create and edit events', 'Calendar', false),
  cap('delete-events', 'Delete events', 'Calendar', false),
  cap('view-files', 'View and download files', 'Drive', true),
  cap('edit-files', 'Create and edit files', 'Drive', false),
  cap('share-files', 'Share files', 'Drive', false),
  cap('read-messages', 'Read messages', 'Chat', true),
  cap('send-messages', 'Send messages', 'Chat', false),
];
const allEight = offers.map((offer) => offer.id);

const workspace = (capabilities = offers): ResolvedPermissionSetEntry => ({
  permission_set: {
    id: 'workspace',
    name: 'Google Workspace',
    description: 'Work with your calendar, files and chat',
    service_scopes: [{ service_id: google, requirement_type: 'optional' }],
  },
  requirement_type: 'mandatory',
  capabilities,
  read_only_preset: capabilities
    .filter((capability) => capability.read_only || capability.requirement_type === 'mandatory')
    .map((capability) => capability.id),
  required_service_ids: [],
});

const renderSummary = (
  selection: CapabilitySelection,
  options: {
    capabilities?: CapabilityOffer[];
    connected?: string[];
    onLogin?: (serviceId: string) => void;
  } = {},
) =>
  render(
    <DelegationSummary
      permissionSets={[workspace(options.capabilities)]}
      capabilitySelections={{ workspace: selection }}
      serviceNames={{ [google]: 'Google', [zoom]: 'Zoom' }}
      connectedServiceIds={options.connected ?? [google]}
      onLogin={options.onLogin ?? vi.fn()}
    />,
  );

const setSummary = () => screen.getByRole('region', { name: 'What this agent may do' });
const accounts = () => screen.getByRole('region', { name: 'Connected accounts' });

describe('DelegationSummary', () => {
  it('summarises granted capabilities by group, the derived preset and what was not granted', () => {
    renderSummary({
      resolved_capability_ids: ['view-events', 'edit-events', 'view-files', 'read-messages'],
    });
    const summary = setSummary();
    expect(within(summary).getByRole('heading', { level: 3, name: 'Google Workspace' })).toBeInTheDocument();
    expect(within(summary).getByText('Required')).toBeInTheDocument();
    expect(within(summary).getByText('Custom')).toBeInTheDocument();
    expect(
      within(summary)
        .getAllByRole('term')
        .map((term) => [term.textContent, term.nextElementSibling?.textContent]),
    ).toEqual([
      ['Calendar', 'View events · Create and edit events'],
      ['Drive', 'View and download files'],
      ['Chat', 'Read messages'],
    ]);
    expect(within(summary).getByTestId('not-granted')).toHaveTextContent(
      'Not granted: Delete events, Create and edit files, Share files, Send messages',
    );
    expect(within(summary).queryByText(/Fixed at approval/)).not.toBeInTheDocument();
  });

  it('lists connected accounts in their own section', () => {
    renderSummary({ intent: 'full', resolved_capability_ids: allEight });
    const list = accounts();
    expect(within(list).getByText('Google')).toBeInTheDocument();
    expect(within(list).getByText('Connected')).toBeInTheDocument();
    expect(within(setSummary()).queryByText('Google')).not.toBeInTheDocument();
  });

  it('shows Read-only with a note for Read-only intent, even when every capability is granted', () => {
    renderSummary({ intent: 'read_only', resolved_capability_ids: allEight });
    expect(within(setSummary()).getByText('Read-only')).toBeInTheDocument();
    expect(
      within(setSummary()).getByText('Read-only. New write capabilities need your approval'),
    ).toBeInTheDocument();
    expect(within(setSummary()).queryByText(/Fixed at approval/)).not.toBeInTheDocument();
  });

  it('shows Full without a note for Full intent', () => {
    renderSummary({ intent: 'full', resolved_capability_ids: allEight });
    expect(within(setSummary()).getByText('Full')).toBeInTheDocument();
    expect(screen.queryByText(/Fixed at approval/)).not.toBeInTheDocument();
    expect(screen.queryByTestId('not-granted')).not.toBeInTheDocument();
  });

  it('shows Full with the fixed-at-approval note for an explicit entry equal to the Full preset', () => {
    renderSummary({ resolved_capability_ids: allEight });
    expect(within(setSummary()).getByText('Full')).toBeInTheDocument();
    expect(
      screen.getByText('Fixed at approval. New capabilities need your approval'),
    ).toBeInTheDocument();
  });

  it('shows Custom with the added capability under Not granted once the agent offers more', () => {
    renderSummary(
      { resolved_capability_ids: allEight },
      { capabilities: [...offers, cap('manage-spaces', 'Manage spaces', 'Chat', false)] },
    );
    expect(within(setSummary()).getByText('Custom')).toBeInTheDocument();
    expect(screen.getByTestId('not-granted')).toHaveTextContent('Not granted: Manage spaces');
    expect(screen.queryByText(/Fixed at approval/)).not.toBeInTheDocument();
  });

  it('offers Login for a service the grant needs that is not connected', () => {
    const onLogin = vi.fn();
    const withZoom = [...offers, cap('join-meetings', 'Join meetings', 'Meetings', false, 'optional', [zoom])];
    renderSummary(
      { intent: 'full', resolved_capability_ids: withZoom.map((offer) => offer.id) },
      { capabilities: withZoom, onLogin },
    );
    const zoomItem = within(accounts()).getByText('Zoom').closest('li')!;
    expect(within(zoomItem).getByText('Not connected')).toBeInTheDocument();
    fireEvent.click(within(zoomItem).getByRole('button', { name: 'Login to Zoom' }));
    expect(onLogin).toHaveBeenCalledWith(zoom);
    const googleItem = within(accounts()).getByText('Google').closest('li')!;
    expect(within(googleItem).queryByRole('button')).not.toBeInTheDocument();
  });
});
