import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { DelegationDetailPage } from './DelegationDetailPage';
import { ToastProvider } from '../components/ui/Toast';
import { consentApi } from '@services/api/consent';
import type { AgentDetail, CapabilityOffer, ThirdpartyService, UserGrant } from '../types/consent';

vi.mock('@services/api/consent', () => ({
  consentApi: {
    getAgentDetail: vi.fn(),
    getAgentGrants: vi.fn(),
    deleteGrant: vi.fn(),
  },
}));

const google = 'svc-google';
const zoom = 'svc-zoom';

const cap = (
  id: string,
  name: string,
  group: string,
  readOnly: boolean,
  serviceIds = [google],
): CapabilityOffer => ({
  id,
  name,
  description: name,
  read_only: readOnly,
  requirement_type: 'optional',
  group: { id: `group-${group}`, name: group },
  service_ids: serviceIds,
});

const agent = (overrides: Partial<AgentDetail> = {}): AgentDetail => ({
  agentId: 'agent-1',
  displayName: 'Workspace Assistant',
  description: 'Schedules meetings and drafts documents from your files',
  consent_granularity: 'capabilities',
  permission_sets: [
    {
      permission_set: {
        id: 'workspace',
        name: 'Google Workspace',
        description: 'Work with your calendar, files and chat',
        service_scopes: [{ service_id: google, requirement_type: 'optional' }],
      },
      requirement_type: 'mandatory',
      capabilities: [
        cap('view-events', 'View events', 'Calendar', true),
        cap('edit-events', 'Create and edit events', 'Calendar', false),
        cap('join-meetings', 'Join meetings', 'Meetings', false, [zoom]),
      ],
      read_only_preset: ['view-events'],
      required_service_ids: [],
    },
  ],
  active_session_service_ids: [google],
  ...overrides,
});

const services: ThirdpartyService[] = [
  { kind: 'requirement', serviceId: google, serviceName: 'Google', requirementType: 'mandatory', requiredScopes: [], connectionStatus: 'connected' },
  { kind: 'requirement', serviceId: zoom, serviceName: 'Zoom', requirementType: 'optional', requiredScopes: [], connectionStatus: 'not_connected' },
];

const grant = (overrides: Partial<UserGrant> = {}): UserGrant => ({
  id: 'grant-1',
  agent_id: 'agent-1',
  principal: 'alice@example.com',
  granted_permission_sets: { workspace: [google] },
  capability_selections: {
    workspace: { resolved_capability_ids: ['view-events', 'edit-events'] },
  },
  valid_until: null,
  created_at: '2026-11-27T12:00:00Z',
  updated_at: '2026-11-27T12:00:00Z',
  ...overrides,
});

const load = (detail: AgentDetail, stored: UserGrant | null = grant()) => {
  vi.mocked(consentApi.getAgentDetail).mockResolvedValue({ agent: detail, services, cimd_metadata: null });
  vi.mocked(consentApi.getAgentGrants).mockResolvedValue(stored);
};

const renderPage = () =>
  render(
    <ToastProvider>
      <MemoryRouter initialEntries={['/delegations/agent-1']}>
        <Routes>
          <Route path="/delegations/:agentId" element={<DelegationDetailPage />} />
          <Route path="/agents/:agentId" element={<p>Consent screen</p>} />
          <Route path="/" element={<p>My Agent Delegations</p>} />
        </Routes>
      </MemoryRouter>
    </ToastProvider>,
  );

describe('DelegationDetailPage', () => {
  let originalLocation: Location;

  beforeEach(() => {
    vi.clearAllMocks();
    originalLocation = window.location;
  });

  afterEach(() => {
    Object.defineProperty(window, 'location', {
      value: originalLocation,
      writable: true,
      configurable: true,
    });
  });

  it('loads the agent and grant and renders the summary, validity and actions', async () => {
    load(agent());
    renderPage();
    expect(await screen.findByRole('heading', { level: 1, name: 'Workspace Assistant' })).toBeInTheDocument();
    expect(consentApi.getAgentDetail).toHaveBeenCalledWith('agent-1', undefined);
    expect(consentApi.getAgentGrants).toHaveBeenCalledWith('agent-1');
    expect(screen.getByText('Active')).toBeInTheDocument();
    expect(screen.getByText('Granted on November 27, 2026 · no end date')).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'What this agent may do' })).toHaveTextContent(
      'View events · Create and edit events',
    );
    expect(screen.getByTestId('not-granted')).toHaveTextContent('Not granted: Join meetings');
    expect(screen.getByRole('button', { name: /Revoke all access/i })).toHaveTextContent('Revoke All Access');
    expect(screen.getByRole('button', { name: 'Change permissions' })).toBeInTheDocument();
  });

  it('shows the end date of a grant that expires', async () => {
    load(agent(), grant({ valid_until: '2026-12-31T12:00:00Z' }));
    renderPage();
    expect(await screen.findByText('Granted on November 27, 2026 · until December 31, 2026')).toBeInTheDocument();
  });

  it('marks a grant that needs a new approval instead of showing it as active', async () => {
    load(agent(), grant({ reconsent_required: true }));
    renderPage();
    expect(await screen.findByText('Needs approval')).toBeInTheDocument();
    expect(screen.queryByText('Active')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(
      'Workspace Assistant can do nothing with this delegation until you approve it again.',
    );
  });

  it('marks an expired grant as expired', async () => {
    load(agent(), grant({ valid_until: '2020-01-01T00:00:00Z' }));
    renderPage();
    expect(await screen.findByText('Expired')).toBeInTheDocument();
    expect(screen.queryByText('Active')).not.toBeInTheDocument();
  });

  it('opens the consent screen from Change permissions', async () => {
    const user = userEvent.setup();
    load(agent());
    renderPage();
    await user.click(await screen.findByRole('button', { name: 'Change permissions' }));
    expect(screen.getByText('Consent screen')).toBeInTheDocument();
  });

  it('revokes all access and returns to My Agent Delegations', async () => {
    const user = userEvent.setup();
    vi.mocked(consentApi.deleteGrant).mockResolvedValue(undefined);
    load(agent());
    renderPage();
    await user.click(await screen.findByRole('button', { name: /Revoke all access/i }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /^Revoke All Access$/i }));
    await waitFor(() => expect(consentApi.deleteGrant).toHaveBeenCalledWith('agent-1'));
    expect(await screen.findByText('My Agent Delegations')).toBeInTheDocument();
  });

  it('starts the usual login for a service that is not connected', async () => {
    const user = userEvent.setup();
    Object.defineProperty(window, 'location', {
      value: { href: 'http://localhost/delegations/agent-1', origin: 'http://localhost' },
      writable: true,
      configurable: true,
    });
    load(agent(), grant({
      capability_selections: {
        workspace: { intent: 'full', resolved_capability_ids: ['view-events', 'edit-events', 'join-meetings'] },
      },
    }));
    renderPage();
    const accounts = await screen.findByRole('region', { name: 'Connected accounts' });
    expect(within(accounts).getByText('Not connected')).toBeInTheDocument();
    await user.click(within(accounts).getByRole('button', { name: 'Login to Zoom' }));
    expect(window.location.href).toBe(
      `/api/third-party/${zoom}/oauth2/authorize?redirect_uri=${encodeURIComponent('http://localhost/delegations/agent-1')}`,
    );
  });

  it.each([
    ['a services agent', agent({ consent_granularity: 'services' }), grant()],
    ['an agent without a grant', agent(), null],
  ])('sends %s to the consent screen', async (_name, detail, stored) => {
    load(detail, stored);
    renderPage();
    expect(await screen.findByText('Consent screen')).toBeInTheDocument();
  });
});
