/**
 * Requested-service consent from specs/055-incremental-service-authorization (FR-009–FR-011).
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Routes, Route } from 'react-router-dom';
import { AgentGrantDetailPage } from './AgentGrantDetailPage';
import { saveConsentSelections } from '../services/storage/session';
import { ToastProvider } from '../components/ui/Toast';
import { consentApi } from '@services/api/consent';
import type { AgentDetail, RequestedServiceCoverage, ThirdpartyService, UserGrant } from '../types/consent';

vi.mock('@services/api/consent', () => ({
  consentApi: {
    getUserInfo: vi.fn(),
    getAgentDelegations: vi.fn(),
    getAgentDetail: vi.fn(),
    getAgentGrants: vi.fn(),
    createOrUpdateGrant: vi.fn(),
  },
}));

const github = 'svc-github';
const identity = 'svc-identity';

const permissionSet = (id: string, name: string, serviceID: string, requirement: 'mandatory' | 'optional') => ({
  permission_set: { id, name, description: name, service_scopes: [{ service_id: serviceID, requirement_type: 'optional' as const }] },
  requirement_type: requirement,
  read_only_preset: [] as string[],
  required_service_ids: [] as string[],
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
  display_name: 'GitHub Production',
  required_scopes: ['repo', 'user:email'],
  usability,
  covering_permission_sets: [
    { permission_set_id: 'read', supplied_required_scopes: ['repo', 'user:email'], usability: readUsability },
    { permission_set_id: 'triage', supplied_required_scopes: ['repo'], usability },
  ],
});

const load = (detail: AgentDetail, options: { services?: ThirdpartyService[]; grant?: UserGrant } = {}) => {
  vi.mocked(consentApi.getAgentDetail).mockResolvedValue({ agent: detail, services: options.services ?? services, cimd_metadata: null });
  vi.mocked(consentApi.getAgentGrants).mockResolvedValue(options.grant ?? grant);
};

const renderPage = async (path = '/agents/agent-1?session_token=sealed') => {
  render(
    <ToastProvider>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
        </Routes>
      </MemoryRouter>
    </ToastProvider>,
  );
  await screen.findByRole('button', { name: 'Save' });
};

const renderWith = async (
  requested: RequestedServiceCoverage,
  options: { withoutMandatorySet?: boolean; granted?: UserGrant['granted_permission_sets'] } = {},
) => {
  const detail = agent(requested);
  if (options.withoutMandatorySet) {
    detail.permission_sets = detail.permission_sets?.filter((entry) => entry.requirement_type !== 'mandatory');
  }
  load(detail, { grant: options.granted ? { ...grant, granted_permission_sets: options.granted } : grant });
  await renderPage();
};

const saveReason = () => {
  const save = screen.getByRole('button', { name: 'Save' });
  const reasonID = save.getAttribute('aria-describedby');
  return reasonID ? document.getElementById(reasonID)?.textContent ?? '' : '';
};

describe('AgentGrantDetailPage — requested services', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({ principal: 'alice@example.com', displayName: 'Alice', pictureUrl: '' });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
  });

  const group = () =>
    screen.getByRole('group', { name: 'Data Analysis Assistant is asking for GitHub Production' });

  it('groups covering sets under the request, keeps them unselected and names every unmet condition', async () => {
    const user = userEvent.setup();
    await renderWith(coverage('missing'));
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
    await renderWith(coverage('usable'), { withoutMandatorySet: true, granted: { read: [github] } });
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
    await renderWith({ ...coverage('usable', 'unusable'), required_scopes: [] });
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

  it('keeps the connect reason for an unrelated service that still needs a login', async () => {
    load({ ...agent(coverage('missing')), active_session_service_ids: [] });
    await renderPage();
    expect(saveReason()).toBe(
      'Connect all required services before saving. To save: log in to GitHub Production under Connect Your Accounts and turn on a permission set that allows it.',
    );
  });

  it('offers the usual Login to reconnect a requested service whose existing session is unusable', async () => {
    const user = userEvent.setup();
    const submit = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});
    load(agent(coverage('unusable')), {
      services: services.map((service) =>
        service.serviceId === github ? { ...service, connectionStatus: 'connected' } : service,
      ) as ThirdpartyService[],
    });
    await renderPage();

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
    load(agent(coverage('unavailable')));
    await renderPage();
    let finishReload!: () => void;
    vi.mocked(consentApi.getAgentDetail).mockReturnValueOnce(
      new Promise((resolve) => {
        finishReload = () => resolve({ agent: agent(coverage('unavailable')), services, cimd_metadata: null });
      }),
    );

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    expect(consentApi.getAgentDetail).toHaveBeenCalledTimes(2);
    finishReload();

    await waitFor(() => expect(within(group()).getByRole('button', { name: 'Retry' })).toBeEnabled());
    expect(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' })).toHaveAttribute('aria-checked', 'true');
    expect(within(group()).getByTestId('requested-service-selection')).toHaveTextContent('Permission set on');
  });

  it('keeps the unsaved selection when the requested-service retry fails and a later reload recovers', async () => {
    const user = userEvent.setup();
    load(agent(coverage('unavailable')));
    await renderPage();
    vi.mocked(consentApi.getAgentDetail).mockRejectedValueOnce(new Error('network down'));

    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' }));
    await user.click(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' }));
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    await user.click(await screen.findByRole('button', { name: 'Try again' }));

    expect(await screen.findByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('switch', { name: 'Toggle GitHub Issue Triage' })).toHaveAttribute('aria-checked', 'true');
  });

  it('keeps the unsaved end date when the requested-service retry fails and a later reload recovers', async () => {
    const user = userEvent.setup();
    load(agent(coverage('unavailable')));
    await renderPage();
    vi.mocked(consentApi.getAgentDetail).mockRejectedValueOnce(new Error('network down'));

    await user.click(screen.getByRole('checkbox', { name: 'Specific end date' }));
    expect(screen.getByRole('checkbox', { name: 'Specific end date' })).toBeChecked();
    await user.click(within(group()).getByRole('button', { name: 'Retry' }));
    await user.click(await screen.findByRole('button', { name: 'Try again' }));

    expect(await screen.findByRole('checkbox', { name: 'Specific end date' })).toBeChecked();
  });

  it.each([
    ['restores an explicitly emptied selection', {}, 'false'],
    ['falls back to the saved grant when the selection was not changed', undefined, 'true'],
  ] as const)('after Login %s', async (_, selections, readChecked) => {
    const returnURL = `${window.location.origin}/agents/agent-1?session_token=sealed`;
    const stateID = saveConsentSelections(selections, github, returnURL);
    load(agent(coverage('usable')), { grant: { ...grant, granted_permission_sets: { identity: [identity], read: [github] } } });
    await renderPage(`/agents/agent-1?success=true&consent_state_id=${stateID}&service_id=${github}`);

    expect(screen.getByRole('switch', { name: 'Toggle GitHub Read Access' })).toHaveAttribute('aria-checked', readChecked);
  });

  it('names a requested service without a requirement and offers its Login', async () => {
    const detail = agent({ ...coverage('missing'), required_scopes: [] });
    detail.service_requirements = [];
    detail.active_session_service_ids = [];
    load(detail, { services: [] });
    await renderPage();

    expect(group()).toBeInTheDocument();
    expect(within(group()).queryByText(github)).not.toBeInTheDocument();
    const connectCard = screen.getByRole('article', { name: 'Service: GitHub Production' });
    expect(within(connectCard).getByText('Asked for')).toBeInTheDocument();
    expect(within(connectCard).getByRole('button', { name: 'Login' })).toBeInTheDocument();
  });

  it('explains that a request no offered set covers cannot be allowed here', async () => {
    await renderWith({ ...coverage('missing'), covering_permission_sets: [] });
    expect(group()).toHaveTextContent("None of this agent's permission sets include GitHub Production");
    expect(within(group()).queryByRole('switch')).not.toBeInTheDocument();
    expect(saveReason()).toBe('To save: ask an administrator to add a permission set that allows GitHub Production.');
  });
});

// Requested services on the capability screen (specs/20261127-103502-consent-capability-narrowing,
// research R9).
describe('AgentGrantDetailPage — requested services on the capability screen', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({ principal: 'alice@example.com', displayName: 'Alice', pictureUrl: '' });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
  });

  const capability = (id: string, name: string, readOnly: boolean) => ({
    id,
    name,
    description: `${name} in repositories`,
    read_only: readOnly,
    requirement_type: 'optional' as const,
    group: { id: 'repositories', name: 'Repositories' },
    service_ids: [github],
  });

  const renderCapabilityScreen = async () => {
    const detail = agent({
      service_id: github,
      display_name: 'GitHub Production',
      required_scopes: ['repo'],
      usability: 'usable',
      covering_permission_sets: [
        {
          permission_set_id: 'repo',
          supplied_required_scopes: ['repo'],
          usability: 'usable',
          covering_capabilities: [{ capability_id: 'triage-issues', supplied_required_scopes: ['repo'] }],
        },
      ],
    });
    detail.consent_granularity = 'capabilities';
    detail.permission_sets = [
      {
        ...permissionSet('repo', 'Repository Work', github, 'optional'),
        capabilities: [capability('read-code', 'Read code', true), capability('triage-issues', 'Triage issues', false)],
        read_only_preset: ['read-code'],
      },
    ];
    detail.service_requirements = [{ service_id: github, requirement_type: 'optional' }];
    detail.active_session_service_ids = [github];
    load(detail, {
      grant: {
        ...grant,
        granted_permission_sets: { repo: [github] },
        capability_selections: { repo: { intent: 'read_only', resolved_capability_ids: ['read-code'] } },
      },
    });
    await renderPage();
  };

  it('opens the covering set, marks the capability that allows the request and names no scope', async () => {
    const user = userEvent.setup();
    await renderCapabilityScreen();
    const group = screen.getByRole('group', { name: 'Data Analysis Assistant is asking for GitHub Production' });
    expect(within(group).getByTestId('requested-service-selection')).toHaveTextContent('Not allowed yet');
    const asked = within(group).getByRole('checkbox', { name: 'Triage issues' });
    expect(asked).not.toBeChecked();
    expect(asked).toHaveAccessibleDescription(/Asked for/);
    expect(within(group).getByRole('checkbox', { name: 'Read code' })).not.toHaveAccessibleDescription(/Asked for/);
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(saveReason()).toBe('To save: turn on a capability marked Asked for under GitHub Production.');
    expect(saveReason()).not.toContain('repo');

    await user.click(asked);
    expect(within(group).getByTestId('requested-service-selection')).toHaveTextContent('Allowed');
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });
});
