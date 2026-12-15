import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { CapabilitySetCard } from './CapabilitySetCard';
import type { CapabilityOffer, ResolvedPermissionSetEntry } from '../../types/consent';

const cap = (
  id: string,
  name: string,
  group: string,
  readOnly: boolean,
  requirement: 'mandatory' | 'optional' = 'optional',
  serviceIds = ['google-id'],
): CapabilityOffer => ({
  id,
  name,
  description: `${name} in your account`,
  read_only: readOnly,
  requirement_type: requirement,
  group: { id: `group-${group}`, name: group },
  service_ids: serviceIds,
});

const workspace: ResolvedPermissionSetEntry = {
  permission_set: {
    id: 'workspace',
    name: 'Google Workspace',
    description: 'Work with your calendar, files and chat',
    service_scopes: [{ service_id: 'google-id', requirement_type: 'optional' }],
  },
  requirement_type: 'mandatory',
  capabilities: [
    cap('view-events', 'View events', 'Calendar', true, 'mandatory'),
    cap('edit-events', 'Create and edit events', 'Calendar', false),
    cap('delete-events', 'Delete events', 'Calendar', false),
    cap('view-files', 'View and download files', 'Drive', true),
    cap('edit-files', 'Create and edit files', 'Drive', false),
    cap('share-files', 'Share files', 'Drive', false),
    cap('read-messages', 'Read messages', 'Chat', true),
    cap('send-messages', 'Send messages', 'Chat', false),
  ],
  read_only_preset: ['view-events', 'view-files', 'read-messages'],
  required_service_ids: [],
};
const full = workspace.capabilities!.map((capability) => capability.id);
const readOnly = ['view-events', 'view-files', 'read-messages'];

const slack: ResolvedPermissionSetEntry = {
  permission_set: {
    id: 'slack',
    name: 'Slack Notifications',
    description: 'Post updates to incident channels',
    service_scopes: [{ service_id: 'slack-id', requirement_type: 'mandatory' }],
  },
  requirement_type: 'optional',
  capabilities: [cap('post-updates', 'Post updates', 'Channels', false, 'mandatory', ['slack-id'])],
  read_only_preset: ['post-updates'],
  required_service_ids: [],
};

function Harness({
  entry = workspace,
  initial = full as string[] | null,
  onChange = vi.fn(),
  onToggle,
}: {
  entry?: ResolvedPermissionSetEntry;
  initial?: string[] | null;
  onChange?: (ids: string[]) => void;
  onToggle?: (included: boolean) => void;
}) {
  const [selected, setSelected] = useState(initial ?? undefined);
  return (
    <CapabilitySetCard
      entry={entry}
      selected={selected}
      onChange={(ids) => {
        setSelected(ids);
        onChange(ids);
      }}
      onToggle={onToggle}
    />
  );
}

const preset = (name: string) =>
  within(screen.getByRole('radiogroup', { name: 'Preset for Google Workspace' })).getByRole(
    'radio',
    { name },
  );

describe('CapabilitySetCard', () => {
  it('shows the set without service chips or scopes', () => {
    const { container } = render(<Harness />);
    expect(screen.getByRole('heading', { level: 3, name: 'Google Workspace' })).toBeInTheDocument();
    expect(screen.getByText('Required')).toBeInTheDocument();
    expect(screen.getByText('Work with your calendar, files and chat')).toBeInTheDocument();
    expect(container).not.toHaveTextContent(/google-id|Services|scope/i);
    expect(screen.queryByRole('switch')).not.toBeInTheDocument();
  });

  it('shows the Full preset and switches to the read-only preset', () => {
    const onChange = vi.fn();
    render(<Harness onChange={onChange} />);
    expect(preset('Full')).toHaveAttribute('aria-checked', 'true');
    fireEvent.click(preset('Read-only'));
    expect(onChange).toHaveBeenCalledWith(readOnly);
    expect(preset('Read-only')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('button', { name: 'Show what Read-only includes' })).toBeInTheDocument();
  });

  it('shows Custom when the selection matches neither preset', () => {
    render(<Harness initial={[...readOnly, 'edit-events']} />);
    expect(screen.getByText('Custom')).toBeInTheDocument();
    expect(preset('Full')).toHaveAttribute('aria-checked', 'false');
    expect(preset('Read-only')).toHaveAttribute('aria-checked', 'false');
  });

  it('uses a design-system switch named for the set to include an optional set', () => {
    const onToggle = vi.fn();
    render(<Harness entry={slack} initial={['post-updates']} onToggle={onToggle} />);
    const toggle = screen.getByRole('switch', { name: 'Toggle Slack Notifications' });
    expect(toggle).toBeChecked();
    fireEvent.click(toggle);
    expect(onToggle).toHaveBeenCalledWith(false);
  });

  it('hides the preset control and details of an excluded set', () => {
    render(<Harness entry={slack} initial={null} onToggle={vi.fn()} />);
    expect(screen.getByRole('switch', { name: 'Toggle Slack Notifications' })).not.toBeChecked();
    expect(screen.queryByRole('radiogroup')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /show what/i })).not.toBeInTheDocument();
    expect(screen.queryByText('Keeps write access')).not.toBeInTheDocument();
  });

  it('names a mandatory write capability that read-only mode keeps', () => {
    render(<Harness entry={slack} initial={['post-updates']} onToggle={vi.fn()} />);
    expect(screen.getByText('Keeps write access')).toBeInTheDocument();
    expect(
      screen.getByText('Post updates is required in this set. Switch the set off to withhold it.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('radiogroup')).not.toBeInTheDocument();
  });

  describe('expanded row', () => {
    it('lists capabilities as checkboxes under group headings in set order', async () => {
      render(<Harness initial={readOnly} />);
      fireEvent.click(screen.getByRole('button', { name: 'Show what Read-only includes' }));
      expect(await screen.findByRole('button', { name: 'Hide details' })).toBeInTheDocument();
      expect(
        screen.getAllByRole('heading', { level: 4 }).map((heading) => heading.textContent),
      ).toEqual(['Calendar', 'Drive', 'Chat']);
      expect(screen.getAllByRole('checkbox')).toHaveLength(8);
      expect(screen.getByRole('checkbox', { name: 'View and download files' })).toBeChecked();
      expect(screen.getByRole('checkbox', { name: 'Send messages' })).not.toBeChecked();
    });

    it('locks a mandatory capability and says why', async () => {
      render(<Harness />);
      fireEvent.click(screen.getByRole('button', { name: 'Show what Full includes' }));
      const locked = await screen.findByRole('checkbox', { name: 'View events' });
      expect(locked).toBeChecked();
      expect(locked).toBeDisabled();
      expect(locked).toHaveAccessibleDescription(/Required by this agent/);
      expect(screen.getByRole('checkbox', { name: 'Delete events' })).toBeEnabled();
    });

    it('shows Custom after a capability is added to the read-only preset', async () => {
      const onChange = vi.fn();
      render(<Harness initial={readOnly} onChange={onChange} />);
      fireEvent.click(screen.getByRole('button', { name: 'Show what Read-only includes' }));
      fireEvent.click(await screen.findByRole('checkbox', { name: 'Create and edit events' }));
      expect(onChange).toHaveBeenLastCalledWith([
        'view-events',
        'edit-events',
        'view-files',
        'read-messages',
      ]);
      expect(screen.getByText('Custom')).toBeInTheDocument();
    });

    it('derives Read-only and Full again from hand-checked selections', async () => {
      render(<Harness initial={[...readOnly, 'edit-events']} />);
      fireEvent.click(screen.getByRole('button', { name: 'Show what Custom includes' }));
      fireEvent.click(await screen.findByRole('checkbox', { name: 'Create and edit events' }));
      expect(preset('Read-only')).toHaveAttribute('aria-checked', 'true');
      expect(screen.queryByText('Custom')).not.toBeInTheDocument();

      for (const name of [
        'Create and edit events',
        'Delete events',
        'Create and edit files',
        'Share files',
        'Send messages',
      ]) {
        fireEvent.click(screen.getByRole('checkbox', { name }));
      }
      expect(preset('Full')).toHaveAttribute('aria-checked', 'true');
    });
  });
});
