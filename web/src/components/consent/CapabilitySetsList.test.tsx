import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { CapabilitySetsList } from './CapabilitySetsList';
import type { RequestedServiceEntry } from './PermissionSetsList';
import type { RequestedServiceResult } from './requestedServiceGate';
import type { CapabilityOffer, ResolvedPermissionSetEntry } from '../../types/consent';

const cap = (
  id: string,
  name: string,
  readOnly: boolean,
  requirement: 'mandatory' | 'optional',
  serviceId: string,
): CapabilityOffer => ({
  id,
  name,
  description: `${name} description`,
  read_only: readOnly,
  requirement_type: requirement,
  group: { id: `group-${serviceId}`, name: `${name} group` },
  service_ids: [serviceId],
});

const set = (
  id: string,
  name: string,
  requirement: 'mandatory' | 'optional',
  capabilities: CapabilityOffer[],
): ResolvedPermissionSetEntry => ({
  permission_set: { id, name, description: `${name} description`, service_scopes: [] },
  requirement_type: requirement,
  capabilities,
  read_only_preset: capabilities
    .filter((capability) => capability.read_only || capability.requirement_type === 'mandatory')
    .map((capability) => capability.id),
  required_service_ids: [],
});

const github = set('github', 'GitHub Repositories', 'mandatory', [
  cap('read-repos', 'Read repositories', true, 'optional', 'github-production'),
  cap('write-repos', 'Update pull requests', false, 'optional', 'github-production'),
]);
const incidents = set('incidents', 'Incident Timeline', 'optional', [
  cap('view-incidents', 'View incidents', true, 'optional', 'pagerduty'),
  cap('resolve-incidents', 'Resolve incidents', false, 'optional', 'pagerduty'),
]);
const slack = set('slack', 'Slack Notifications', 'optional', [
  cap('post-updates', 'Post updates', false, 'mandatory', 'slack'),
]);
const sets = [github, incidents, slack];
const fullSelection = {
  github: ['read-repos', 'write-repos'],
  incidents: ['view-incidents', 'resolve-incidents'],
  slack: ['post-updates'],
};

const readOnlySwitch = () => screen.getByRole('switch', { name: 'Read-only mode' });
const radio = (setName: string, name: string) =>
  within(screen.getByRole('radiogroup', { name: `Preset for ${setName}` })).getByRole('radio', {
    name,
  });

describe('CapabilitySetsList', () => {
  it('switches every included set to its read-only preset and back', () => {
    const onSelectionChange = vi.fn();
    render(
      <CapabilitySetsList
        permissionSets={sets}
        initialSelection={fullSelection}
        onSelectionChange={onSelectionChange}
      />,
    );
    expect(onSelectionChange.mock.lastCall?.[0]).toEqual(fullSelection);
    expect(readOnlySwitch()).not.toBeChecked();
    expect(radio('GitHub Repositories', 'Full')).toHaveAttribute('aria-checked', 'true');

    fireEvent.click(readOnlySwitch());
    expect(readOnlySwitch()).toBeChecked();
    expect(onSelectionChange.mock.lastCall?.[0]).toEqual({
      github: ['read-repos'],
      incidents: ['view-incidents'],
      slack: ['post-updates'],
    });
    expect(radio('GitHub Repositories', 'Read-only')).toHaveAttribute('aria-checked', 'true');
    expect(radio('Incident Timeline', 'Read-only')).toHaveAttribute('aria-checked', 'true');

    fireEvent.click(readOnlySwitch());
    expect(readOnlySwitch()).not.toBeChecked();
    expect(onSelectionChange.mock.lastCall?.[0]).toEqual(fullSelection);
  });

  it('turns Read-only mode on for sets whose presets are equal and reports the choice', () => {
    const reports = set('reports', 'Reports', 'mandatory', [
      cap('view-reports', 'View reports', true, 'optional', 'reports'),
    ]);
    const onSelectionChange = vi.fn();
    render(
      <CapabilitySetsList
        permissionSets={[reports]}
        initialSelection={{ reports: ['view-reports'] }}
        onSelectionChange={onSelectionChange}
      />,
    );
    expect(readOnlySwitch()).not.toBeChecked();
    expect(onSelectionChange).toHaveBeenLastCalledWith({ reports: ['view-reports'] }, false);

    fireEvent.click(readOnlySwitch());
    expect(readOnlySwitch()).toBeChecked();
    expect(onSelectionChange).toHaveBeenLastCalledWith({ reports: ['view-reports'] }, true);
  });

  it('starts with Read-only mode on when the stored grant chose it', () => {
    const reports = set('reports', 'Reports', 'mandatory', [
      cap('view-reports', 'View reports', true, 'optional', 'reports'),
    ]);
    render(
      <CapabilitySetsList
        permissionSets={[reports]}
        initialSelection={{ reports: ['view-reports'] }}
        initialReadOnly
      />,
    );
    expect(readOnlySwitch()).toBeChecked();
  });

  it('keeps the switch on without Partly when a set keeps a mandatory write capability', () => {
    render(<CapabilitySetsList permissionSets={sets} initialSelection={fullSelection} />);
    fireEvent.click(readOnlySwitch());
    expect(readOnlySwitch()).toBeChecked();
    expect(screen.queryByText('Partly')).not.toBeInTheDocument();
    expect(screen.getByText('Keeps write access')).toBeInTheDocument();
    expect(screen.getByText(/Post updates is required in this set/)).toBeInTheDocument();
  });

  it('shows Partly linked to an off switch when the sets differ', () => {
    render(
      <CapabilitySetsList
        permissionSets={sets}
        initialSelection={{ github: ['read-repos'], incidents: fullSelection.incidents }}
      />,
    );
    expect(readOnlySwitch()).not.toBeChecked();
    expect(screen.getByText('Partly')).toBeVisible();
    expect(readOnlySwitch()).toHaveAccessibleDescription(/Partly/);

    fireEvent.click(readOnlySwitch());
    expect(readOnlySwitch()).toBeChecked();
    expect(screen.queryByText('Partly')).not.toBeInTheDocument();
    expect(readOnlySwitch()).not.toHaveAccessibleDescription(/Partly/);
  });

  it('changes one set with its preset control', () => {
    render(<CapabilitySetsList permissionSets={sets} initialSelection={fullSelection} />);
    fireEvent.click(radio('Incident Timeline', 'Read-only'));
    expect(screen.getByText('Partly')).toBeInTheDocument();
    expect(radio('GitHub Repositories', 'Full')).toHaveAttribute('aria-checked', 'true');
  });

  it('switches an optional set off and on with a switch named for the set', () => {
    const onSelectionChange = vi.fn();
    render(
      <CapabilitySetsList
        permissionSets={sets}
        initialSelection={fullSelection}
        onSelectionChange={onSelectionChange}
      />,
    );
    expect(screen.queryByRole('switch', { name: 'Toggle GitHub Repositories' })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('switch', { name: 'Toggle Slack Notifications' }));
    expect(onSelectionChange.mock.lastCall?.[0]).toEqual({
      github: fullSelection.github,
      incidents: fullSelection.incidents,
    });
    expect(screen.getByRole('switch', { name: 'Toggle Slack Notifications' })).not.toBeChecked();
    expect(screen.queryByText('Keeps write access')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('switch', { name: 'Toggle Slack Notifications' }));
    expect(onSelectionChange.mock.lastCall?.[0]).toEqual(fullSelection);
  });

  it('shows no service name or scope on the permissions card', () => {
    const { container } = render(
      <CapabilitySetsList permissionSets={sets} initialSelection={fullSelection} />,
    );
    expect(container).not.toHaveTextContent(/github-production|pagerduty|Services/);
    expect(screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).toEqual([
      'GitHub Repositories',
      'Incident Timeline',
      'Slack Notifications',
    ]);
  });

  describe('when the agent asks for a service', () => {
    const requested = (overrides: Partial<RequestedServiceResult> = {}): RequestedServiceEntry => ({
      result: {
        serviceId: 'github-production',
        serviceName: 'GitHub Production',
        satisfied: false,
        login: 'usable',
        selection: 'none',
        missingScopes: [],
        reason: '',
        ...overrides,
      },
      coveringPermissionSetIds: ['github'],
      coveringCapabilityIds: { github: ['write-repos'] },
    });

    it('opens the covering set and marks the capabilities that allow the request', () => {
      render(
        <CapabilitySetsList
          permissionSets={sets}
          initialSelection={{ github: ['read-repos'] }}
          requestedServices={[requested()]}
          agentName="Data Analysis Assistant"
        />,
      );
      const asked = screen.getByRole('checkbox', { name: 'Update pull requests' });
      expect(asked).not.toBeChecked();
      expect(asked).toHaveAccessibleDescription(/Asked for/);
      expect(screen.getByRole('checkbox', { name: 'Read repositories' })).not.toHaveAccessibleDescription(
        /Asked for/,
      );
      expect(screen.getByText('Turn on at least one capability marked Asked for to allow it.')).toBeInTheDocument();
    });

    // The group's rail already marks the request's state, so its rows draw none of their own,
    // and Asked for stays an amber note beside the capability name, as on Connect Your Accounts.
    it('keeps Asked for amber beside the name and draws no row rail inside the group', () => {
      render(
        <CapabilitySetsList
          permissionSets={sets}
          initialSelection={{ github: ['read-repos', 'write-repos'] }}
          requestedServices={[requested({ satisfied: true, selection: 'on' })]}
          agentName="Data Analysis Assistant"
        />,
      );
      fireEvent.click(screen.getByRole('button', { name: /^Show what/ }));
      const asked = screen.getByRole('checkbox', { name: 'Update pull requests' });
      expect(asked).toBeChecked();
      const badge = screen.getByText('Asked for');
      expect(badge.className).toContain('bg-warning-primary');
      expect(badge.parentElement).toContainElement(screen.getByText('Update pull requests'));
      expect(asked.closest('[data-testid^="permission-set-"]')?.className).not.toContain('border-l-4');
    });

    it('opens the covering set when the request stops being allowed after it rendered', () => {
      const props = { permissionSets: sets, initialSelection: { github: ['read-repos', 'write-repos'] } };
      const { rerender } = render(
        <CapabilitySetsList {...props} requestedServices={[requested({ satisfied: true, selection: 'on' })]} />,
      );
      expect(screen.queryByRole('checkbox', { name: 'Update pull requests' })).not.toBeInTheDocument();

      rerender(<CapabilitySetsList {...props} requestedServices={[requested()]} />);
      expect(screen.getByRole('checkbox', { name: 'Update pull requests' })).toBeInTheDocument();

      rerender(
        <CapabilitySetsList {...props} requestedServices={[requested({ satisfied: true, selection: 'on' })]} />,
      );
      expect(screen.getByRole('checkbox', { name: 'Update pull requests' })).toBeInTheDocument();
    });

    it('keeps the covering set closed once the request is allowed', () => {
      render(
        <CapabilitySetsList
          permissionSets={sets}
          initialSelection={{ github: ['read-repos', 'write-repos'] }}
          requestedServices={[requested({ satisfied: true, selection: 'on' })]}
        />,
      );
      expect(screen.queryByRole('checkbox', { name: 'Update pull requests' })).not.toBeInTheDocument();
      expect(screen.getByTestId('requested-service-selection')).toHaveTextContent('Allowed');
    });
  });
});
