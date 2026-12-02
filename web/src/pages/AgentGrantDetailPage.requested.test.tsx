/**
 * Requested-service consent from specs/055-incremental-service-authorization (FR-009–FR-011).
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Routes, Route } from 'react-router-dom';
import { AgentGrantDetailPage } from './AgentGrantDetailPage';
import { saveConsentSelections } from '../services/storage/session';
import { ToastProvider } from '../components/ui/Toast';
import * as useAgentGrantsModule from '../hooks/useAgentGrants';
import * as useConsentModule from '../hooks/useConsent';
import type { AgentDetail, RequestedServiceCoverage, ThirdpartyService, UserGrant } from '../types/consent';

vi.mock('../hooks/useAgentGrants');
vi.mock('../hooks/useConsent');
vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual('react-router-dom');
  return { ...actual, useParams: () => ({ agentId: 'agent-1' }) };
});

const github = 'svc-github';
const identity = 'svc-identity';

const permissionSet = (id: string, name: string, serviceID: string, requirement: 'mandatory' | 'optional') => ({
  permission_set: { id, name, description: name, service_scopes: [{ service_id: serviceID, requirement_type: 'optional' as const }] },
  requirement_type: requirement,
});

const agent = (coverage: RequestedServiceCoverage): AgentDetail => ({
  agentId: 'agent-1',
  displayName: 'Data Analysis Assistant',
  description: 'Analyzes repositories',
  permission_sets: [
    permissionSet('identity', 'Identity Access', identity, 'mandatory'),
    permissionSet('read', 'GitHub Read Access', github, 'optional'),
    permissionSet('triage', 'GitHub Issue Triage', github, 'optional'),
  ],
  active_session_service_ids: coverage.usability === 'missing' ? [identity] : [identity, github],
  service_requirements: [
    { service_id: identity, requirement_type: 'mandatory' },
    { service_id: github, requirement_type: 'optional' },
  ],
  requested_service_ids: [github],
  requested_service_coverage: [coverage],
});

const services: ThirdpartyService[] = [
  { kind: 'requirement', serviceId: identity, serviceName: 'Corporate Identity', requirementType: 'mandatory', requiredScopes: [], connectionStatus: 'connected' },
  { kind: 'requirement', serviceId: github, serviceName: 'GitHub Production', requirementType: 'optional', requiredScopes: [], connectionStatus: 'not_connected' },
] as ThirdpartyService[];

const grant: UserGrant = {
  id: 'grant-1', agent_id: 'agent-1', principal: 'alice@example.com',
  granted_permission_sets: { identity: [identity] }, valid_until: null,
  created_at: '2026-10-27T00:00:00Z', updated_at: '2026-10-27T00:00:00Z',
};

const coverage = (usability: RequestedServiceCoverage['usability'], readUsability = usability): RequestedServiceCoverage => ({
  service_id: github,
  required_scopes: ['repo', 'user:email'],
  usability,
  covering_permission_sets: [
    { permission_set_id: 'read', supplied_required_scopes: ['repo', 'user:email'], usability: readUsability },
    { permission_set_id: 'triage', supplied_required_scopes: ['repo'], usability },
  ],
});

const renderWith = (
  requested: RequestedServiceCoverage,
  options: { withoutMandatorySet?: boolean; granted?: UserGrant['granted_permission_sets'] } = {},
) => {
  const detail = agent(requested);
  if (options.withoutMandatorySet) {
    detail.permission_sets = detail.permission_sets?.filter((entry) => entry.requirement_type !== 'mandatory');
  }
  vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockReturnValue({
    agent: detail,
    services,
    cimdMeta: null,
    grants: options.granted ? { ...grant, granted_permission_sets: options.granted } : grant,
    loading: false,
    error: null,
    refetch: vi.fn(),
  } as never);
  render(
    <ToastProvider>
      <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
        <Routes>
          <Route path="*" element={<AgentGrantDetailPage />} />
        </Routes>
      </MemoryRouter>
    </ToastProvider>,
  );
};

const saveReason = () => {
  const save = screen.getByRole('button', { name: 'Save' });
  const reasonID = save.getAttribute('aria-describedby');
  return reasonID ? document.getElementById(reasonID)?.textContent ?? '' : '';
};

describe('AgentGrantDetailPage — requested services', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.spyOn(useConsentModule, 'useConsent').mockReturnValue({ delegations: [], userInfo: null, loading: false, error: null, refetch: vi.fn() } as never);
  });

  const group = () =>
    screen.getByRole('group', { name: 'Data Analysis Assistant is asking for GitHub Production' });

  it('groups covering sets under the request, keeps them unselected and names every unmet condition', async () => {
    const user = userEvent.setup();
    renderWith(coverage('missing'));
    expect(screen.queryByText(/was requested/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Covers requested/)).not.toBeInTheDocument();
    expect(within(group()).getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', 'false');
    expect(within(group()).getByRole('switch', { name: 'Toggle GitHub Issue Triage' })).toBeInTheDocument();
    expect(within(group()).queryByRole('heading', { name: 'Identity Access' })).not.toBeInTheDocument();
    expect(within(group()).getByTestId('requested-service-status')).toHaveTextContent('Not connected');
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('No permission set on');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(saveReason()).toBe(
      'To save: log in to GitHub Production under Connect Your Accounts and turn on a permission set that allows it.',
    );
    expect(within(group()).queryByRole('button', { name: /Log in/ })).not.toBeInTheDocument();
    const connectCard = screen.getByRole('article', { name: 'Service: GitHub Production' });
    expect(within(connectCard).getByRole('button', { name: 'Login' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAccessibleDescription(saveReason());

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    expect(saveReason()).toContain('user:email');
    expect(saveReason()).not.toContain('Connect all required services');
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAccessibleDescription(saveReason());
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(saveReason()).toBe('To save: log in to GitHub Production under Connect Your Accounts.');
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAccessibleDescription(saveReason());
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('Permission set on');
    expect(group()).toHaveAttribute('data-state', 'pending');
    expect(screen.getAllByRole('button', { name: /Log in|^Login$/ })).toHaveLength(1);
    expect(within(connectCard).getByText('Asked for')).toBeInTheDocument();
    expect(within(connectCard).queryByText('Optional')).not.toBeInTheDocument();
  });

  it('updates the selection check when the last covering set is turned off', async () => {
    const user = userEvent.setup();
    renderWith(coverage('usable'), { withoutMandatorySet: true, granted: { read: [github] } });
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('Permission set on');
    expect(group()).toHaveAttribute('data-state', 'ready');

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('No permission set on');
    expect(group()).toHaveAttribute('data-state', 'pending');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(saveReason()).toBe('To save: turn on a permission set that allows GitHub Production.');
  });

  it('enables Save only while every selected candidate contribution is usable', async () => {
    const user = userEvent.setup();
    renderWith({ ...coverage('usable', 'unusable'), required_scopes: [] });
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(group()).getByTestId('requested-service-status')).toHaveTextContent('Needs reconnecting');
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-describedby');
    expect(group()).toHaveAttribute('data-state', 'ready');
    expect(within(group()).getByTestId('requested-service-status')).toHaveTextContent('Connected');
  });

  it('keeps the connect reason for an unrelated service that still needs a login', () => {
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockReturnValue({
      agent: { ...agent(coverage('missing')), active_session_service_ids: [] },
      services, cimdMeta: null, grants: grant, loading: false, error: null, refetch: vi.fn(),
    } as never);
    render(
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );
    expect(saveReason()).toBe(
      'Connect all required services before saving. To save: log in to GitHub Production under Connect Your Accounts and turn on a permission set that allows it.',
    );
  });

  it('offers the usual Login to reconnect a requested service whose existing session is unusable', async () => {
    const user = userEvent.setup();
    const submit = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockReturnValue({
      agent: agent(coverage('unusable')),
      services: services.map((service) =>
        service.serviceId === github ? { ...service, connectionStatus: 'connected' } : service,
      ),
      cimdMeta: null, grants: grant, loading: false, error: null, refetch: vi.fn(),
    } as never);
    render(
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );

    expect(saveReason()).toContain('log in to GitHub Production under Connect Your Accounts');
    const connectCard = screen.getByRole('article', { name: 'Service: GitHub Production' });
    expect(within(connectCard).getByText('Asked for')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /Log in|^Login$/ })).toHaveLength(1);
    await user.click(within(connectCard).getByRole('button', { name: 'Login' }));
    expect(submit).toHaveBeenCalledTimes(1);
    expect(submit.mock.contexts[0]).toHaveProperty('action', expect.stringContaining(`/api/third-party/${github}/oauth2/authorize`));
    expect(screen.queryByRole('article', { name: 'Service: Corporate Identity' })).not.toBeInTheDocument();
    submit.mockRestore();
  });

  it('keeps the unsaved selection while retrying the requested-service check', async () => {
    const user = userEvent.setup();
    const loaded = {
      agent: agent(coverage('unavailable')),
      services, cimdMeta: null, grants: grant, loading: false, error: null,
    };
    let current: Record<string, unknown> = { ...loaded };
    let finishReload!: () => void;
    const reloaded = new Promise<void>((resolve) => {
      finishReload = resolve;
    });
    const refetch = vi.fn(() => {
      current = { ...loaded, loading: true };
      return reloaded;
    });
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockImplementation(() => ({ ...current, refetch }) as never);
    const page = () => (
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    );
    const { rerender } = render(page());

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledTimes(1);
    rerender(page());
    current = { ...loaded };
    await act(async () => finishReload());
    rerender(page());

    expect(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' })).toHaveAttribute('aria-checked', 'true');
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('Permission set on');
  });

  it('keeps the unsaved selection when the requested-service retry fails and a later reload recovers', async () => {
    const user = userEvent.setup();
    const loaded = {
      agent: agent(coverage('unavailable')),
      services, cimdMeta: null, grants: grant, loading: false, error: null,
    };
    let current: Record<string, unknown> = { ...loaded };
    let failReload!: () => void;
    const reloaded = new Promise<void>((resolve) => {
      failReload = resolve;
    });
    const refetch = vi.fn(() => {
      current = { ...loaded, loading: true };
      return reloaded;
    });
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockImplementation(() => ({ ...current, refetch }) as never);
    const page = () => (
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    );
    const { rerender } = render(page());

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    rerender(page());
    current = { ...loaded, agent: null, error: 'Failed to load agent' };
    await act(async () => failReload());
    rerender(page());
    expect(screen.queryByRole('switch', { name: 'Toggle GitHub Read Access' })).not.toBeInTheDocument();

    current = { ...loaded };
    rerender(page());

    expect(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' })).toHaveAttribute('aria-checked', 'true');
  });

  it('keeps the unsaved end date when the requested-service retry fails and a later reload recovers', async () => {
    const user = userEvent.setup();
    const loaded = {
      agent: agent(coverage('unavailable')),
      services, cimdMeta: null, grants: grant, loading: false, error: null,
    };
    let current: Record<string, unknown> = { ...loaded };
    let failReload!: () => void;
    const reloaded = new Promise<void>((resolve) => {
      failReload = resolve;
    });
    const refetch = vi.fn(() => {
      current = { ...loaded, loading: true };
      return reloaded;
    });
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockImplementation(() => ({ ...current, refetch }) as never);
    const page = () => (
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/agent-1?session_token=sealed']}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    );
    const { rerender } = render(page());

    await user.click(screen.getByRole('checkbox', { name: 'Specific end date' }));
    expect(screen.getByRole('checkbox', { name: 'Specific end date' })).toBeChecked();
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    rerender(page());
    current = { ...loaded, agent: null, grants: null, error: 'Failed to load agent' };
    await act(async () => failReload());
    rerender(page());
    expect(screen.queryByRole('checkbox', { name: 'Specific end date' })).not.toBeInTheDocument();

    current = { ...loaded, grants: { ...grant } };
    rerender(page());

    expect(screen.getByRole('checkbox', { name: 'Specific end date' })).toBeChecked();
  });

  it.each([
    ['restores an explicitly emptied selection', {}, 'false'],
    ['falls back to the saved grant when the selection was not changed', undefined, 'true'],
  ] as const)('after Login %s', (_, selections, readChecked) => {
    const returnURL = `${window.location.origin}/agents/agent-1?session_token=sealed`;
    const stateID = saveConsentSelections(selections, github, returnURL);
    vi.spyOn(useAgentGrantsModule, 'useAgentGrants').mockReturnValue({
      agent: agent(coverage('usable')),
      services, cimdMeta: null,
      grants: { ...grant, granted_permission_sets: { identity: [identity], read: [github] } },
      loading: false, error: null, refetch: vi.fn(),
    } as never);
    render(
      <ToastProvider>
        <MemoryRouter initialEntries={[`/agents/agent-1?success=true&consent_state_id=${stateID}&service_id=${github}`]}>
          <Routes>
            <Route path="*" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );

    expect(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', readChecked);
  });

  it('explains that a request no offered set covers cannot be allowed here', () => {
    renderWith({ ...coverage('missing'), covering_permission_sets: [] });
    expect(group()).toHaveTextContent("None of this agent's permission sets include GitHub Production");
    expect(within(group()).queryByRole('switch')).not.toBeInTheDocument();
    expect(saveReason()).toBe('To save: ask an administrator to add a permission set that allows GitHub Production.');
  });
});
