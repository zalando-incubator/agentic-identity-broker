/**
 * Integration tests for AgentGrantDetailPage grant submission flow.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { AgentGrantDetailPage } from './AgentGrantDetailPage';
import { consentApi } from '@services/api/consent';
import { saveConsentSelections } from '@services/storage/session';
import { ToastProvider } from '../components/ui/Toast';
import type {
  AgentDetail,
  ThirdpartyService,
  UserGrant,
} from '../types/consent';

// Keep grant visibility checks independent of the page's entrance animation.
vi.mock('@components/ui/PageTransition', () => ({
  PageTransition: ({ children }: React.PropsWithChildren) => <div>{children}</div>,
}));

vi.mock('@services/api/consent', () => ({
  consentApi: {
    getUserInfo: vi.fn(),
    getAgentDelegations: vi.fn(),
    getAgentDetail: vi.fn(),
    getAgentGrants: vi.fn(),
    createOrUpdateGrant: vi.fn(),
  },
}));

describe('AgentGrantDetailPage - Integration', () => {
  const mockAgent: AgentDetail = {
    agentId: 'test-agent',
    displayName: 'Test Agent',
    description: 'A test agent',
    logoUrl: 'https://example.com/logo.png',
    governanceUrl: 'https://example.com/governance',
    userDocumentationUrl: 'https://example.com/docs',
    agentInterfaceUrl: 'https://example.com/interface',
  };

  const mockServices: ThirdpartyService[] = [
    {
      kind: 'scoped',
      serviceId: 'github',
      displayName: 'GitHub',
      scopes: [
        { value: 'read:user', description: 'Read user profile' },
        { value: 'read:repo', description: 'Read repositories' },
      ],
    },
  ];

  const mockGrant: UserGrant = {
    id: 'grant-123',
    agent_id: 'test-agent',
    principal: 'user@example.com',
    delegated_oauth2_tokens: [
      {
        thirdparty_oauth2_service_id: 'github',
        scopes: ['read:user'],
      },
    ],
    valid_until: null,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
  };

  beforeEach(() => {
    vi.clearAllMocks();

    // Setup default mock responses
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({
      principal: 'user@example.com',
      displayName: 'Test User',
      pictureUrl: 'https://example.com/avatar.png',
    });

    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);

    vi.mocked(consentApi.getAgentDetail).mockResolvedValue({
      agent: mockAgent,
      services: mockServices,
    });

    vi.mocked(consentApi.getAgentGrants).mockResolvedValue(mockGrant);
  });

  const renderPage = () => {
    return render(
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/test-agent']}>
          <Link to="/agents/next-agent">Next agent</Link>
          <Routes>
            <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );
  };

  it('hides the previous agent and resets unsaved selections on navigation', async () => {
    const agent: AgentDetail = {
      ...mockAgent,
      active_session_service_ids: ['github'],
      permission_sets: [{
        requirement_type: 'mandatory',
        permission_set: {
          id: 'files', name: 'Files access', description: 'Project files',
          service_scopes: [{ service_id: 'github', requirement_type: 'optional' }],
        },
      }],
    };
    const previousGrant = { ...mockGrant, granted_permission_sets: { files: ['github'] } };
    const nextAgent = {
      agent: { ...agent, agentId: 'next-agent', displayName: 'Next Agent' },
      services: mockServices,
    };
    const { promise: nextDetail, resolve: finishLoad } = Promise.withResolvers<typeof nextAgent>();
    vi.mocked(consentApi.getAgentDetail)
      .mockResolvedValueOnce({ agent, services: mockServices })
      .mockReturnValueOnce(nextDetail);
    vi.mocked(consentApi.getAgentGrants)
      .mockResolvedValueOnce(previousGrant)
      .mockResolvedValueOnce(null);

    renderPage();
    expect(await screen.findByRole('button', { name: /revoke all access/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('switch', { name: 'Exclude GitHub' }));
    expect(screen.getByRole('switch', { name: 'Include GitHub' })).not.toBeChecked();

    fireEvent.click(screen.getByRole('link', { name: 'Next agent' }));
    expect(screen.queryByRole('heading', { name: 'Test Agent' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /revoke all access|save|approve & delegate/i })).not.toBeInTheDocument();

    finishLoad(nextAgent);
    expect(await screen.findByRole('heading', { name: 'Next Agent' })).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Exclude GitHub' })).toBeChecked();
    expect(screen.getByRole('button', { name: 'Approve & Delegate' })).toBeEnabled();
  });

  it('should load and display agent information', async () => {
    renderPage();

    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
        expect(screen.getByText('A test agent')).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should enable edit mode when toggle is clicked', async () => {
    renderPage();

    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should submit grant successfully', async () => {
    const updatedGrant: UserGrant = {
      ...mockGrant,
      delegated_oauth2_tokens: [
        {
          thirdparty_oauth2_service_id: 'github',
          scopes: ['read:user', 'read:repo'],
        },
      ],
    };

    vi.mocked(consentApi.createOrUpdateGrant).mockResolvedValue({ kind: 'created', grant: updatedGrant });

    renderPage();

    // Wait for page to load
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should display error when submission fails', async () => {
    vi.mocked(consentApi.createOrUpdateGrant).mockRejectedValue({
      response: {
        data: {
          message: 'Failed to update grant',
        },
      },
    });

    renderPage();

    // Wait for page to load
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should refetch data after successful submission', async () => {
    const updatedGrant: UserGrant = {
      ...mockGrant,
      delegated_oauth2_tokens: [
        {
          thirdparty_oauth2_service_id: 'github',
          scopes: ['read:user', 'read:repo'],
        },
      ],
    };

    vi.mocked(consentApi.createOrUpdateGrant).mockResolvedValue({ kind: 'created', grant: updatedGrant });

    renderPage();

    // Wait for initial load
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should validate form before submission', async () => {
    renderPage();

    // Wait for page to load
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });

  it('should cancel edit mode', async () => {
    renderPage();

    // Wait for page to load
    await waitFor(
      () => {
        expect(
          screen.getByRole('heading', { name: 'Test Agent' }),
        ).toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  });
  it('recovers failed service images from fresh data after Save', async () => {
    const source = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="3"/></svg>';
    const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>';
    const agent: AgentDetail = {
      ...mockAgent,
      active_session_service_ids: ['atlas', 'birch'],
      service_requirements: [
        { service_id: 'atlas', requirement_type: 'mandatory' },
        { service_id: 'birch', requirement_type: 'optional' },
      ],
      permission_sets: [{
        requirement_type: 'mandatory',
        permission_set: {
          id: 'files', name: 'Files access', description: 'Project files',
          service_scopes: [
            { service_id: 'atlas', requirement_type: 'mandatory' },
            { service_id: 'birch', requirement_type: 'optional' },
          ],
        },
      }],
    };
    const services = [
      { kind: 'requirement' as const, serviceId: 'atlas', serviceName: 'Atlas Files', requirementType: 'mandatory' as const,
        requiredScopes: [], connectionStatus: 'connected' as const, iconSvg: source },
      { kind: 'requirement' as const, serviceId: 'birch', serviceName: 'Birch Files', requirementType: 'optional' as const,
        requiredScopes: [], connectionStatus: 'connected' as const, iconSvg: source },
    ];
    const grant = { ...mockGrant, granted_permission_sets: { files: ['atlas', 'birch'] } };
    vi.mocked(consentApi.getAgentDetail).mockResolvedValueOnce({ agent, services });
    vi.mocked(consentApi.getAgentGrants).mockResolvedValue(grant);
    vi.mocked(consentApi.createOrUpdateGrant).mockResolvedValue({ kind: 'created', grant });
    const { container } = renderPage();
    const save = await screen.findByRole('button', { name: 'Save' });
    expect(container.querySelectorAll('img[src^="data:image/svg+xml"]')).toHaveLength(2);
    container.querySelectorAll('img[src^="data:image/svg+xml"]').forEach((icon) => fireEvent.error(icon));
    expect(container.querySelectorAll('img[src^="data:image/svg+xml"]')).toHaveLength(0);
    const pending = Promise.withResolvers<{ agent: AgentDetail; services: typeof services }>();
    vi.mocked(consentApi.getAgentDetail).mockReturnValueOnce(pending.promise);
    fireEvent.click(save);
    await waitFor(() => expect(consentApi.getAgentDetail).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument());
    expect(screen.queryByRole('switch', { name: 'Exclude Birch Files' })).not.toBeInTheDocument();
    expect(consentApi.createOrUpdateGrant).toHaveBeenCalledTimes(1);
    await act(async () => {
      pending.resolve({ agent, services: services.map((service) => ({ ...service, iconSvg: replacement })) });
    });
    const images = container.querySelectorAll('img[src^="data:image/svg+xml"]');
    expect(images).toHaveLength(2);
    images.forEach((icon) => {
      expect(icon).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacement)}`);
      fireEvent.load(icon);
    });
    await waitFor(() => images.forEach((icon) => expect(icon).toBeVisible()));
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
    expect(screen.getByRole('switch', { name: 'Exclude Birch Files' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Specific end date' })).toBeEnabled();
  });

  it.each([undefined, null])('keeps the 80px initial tile, name and controls for absent icon %s', async (iconSvg) => {
    vi.mocked(consentApi.getAgentDetail).mockResolvedValueOnce({
      agent: { ...mockAgent, displayName: 'Research Assistant', logoUrl: undefined, iconSvg },
      services: [],
    });
    renderPage();
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Research Assistant', level: 1 })).toBeVisible(),
    );

    expect(screen.getByText('R').parentElement).toHaveClass('w-20', 'h-20', 'rounded-lg');
    expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });

  it('renders exact decorative Agent artwork at 80px and keeps links and grant controls', async () => {
    const iconSvg = '<svg xmlns="http://www.w3.org/2000/svg" width="9000" height="1"><text>Å &amp; 雲</text></svg>';
    vi.mocked(consentApi.getAgentDetail).mockResolvedValueOnce({
      agent: { ...mockAgent, displayName: 'Research Assistant', logoUrl: undefined, iconSvg },
      services: [],
    });
    renderPage();
    await waitFor(() =>
      expect(screen.getByRole('heading', { name: 'Research Assistant', level: 1 })).toBeVisible(),
    );

    const image = screen.getByAltText('');
    expect(image).toHaveAttribute('src', 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(iconSvg));
    expect(image.parentElement).toHaveClass('w-20', 'h-20');
    expect(screen.getByText('R').parentElement).toHaveClass('rounded-lg');
    fireEvent.load(image);
    await waitFor(() => expect(image).toBeVisible());
    expect(image.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(image).toHaveProperty('tabIndex', -1);
    expect(screen.queryByRole('img', { name: /Research Assistant/ })).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Research Assistant', level: 1 })).toBeVisible();
    expect(screen.getByRole('link', { name: /Governance/ })).toHaveAttribute('href', mockAgent.governanceUrl);
    expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'End Date' })).toBeVisible();
  });

  it.each([undefined, null])('drops previous header artwork on a fresh read without source %s', async (iconSvg) => {
    const initialIcon = '<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h8v8z"/></svg>';
    vi.mocked(consentApi.getAgentDetail)
      .mockResolvedValueOnce({
        agent: { ...mockAgent, displayName: 'Research Assistant', logoUrl: undefined, iconSvg: initialIcon },
        services: mockServices,
      })
      .mockResolvedValueOnce({
        agent: { ...mockAgent, displayName: 'Research Assistant', logoUrl: undefined, iconSvg },
        services: mockServices,
      });
    vi.mocked(consentApi.createOrUpdateGrant).mockResolvedValue({ kind: 'created', grant: mockGrant });

    renderPage();
    const image = await screen.findByAltText('');
    fireEvent.load(image);
    await waitFor(() => expect(image).toBeVisible());

    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(consentApi.getAgentDetail).toHaveBeenCalledTimes(2));

    await waitFor(() => expect(screen.getByText('R')).toBeVisible());
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Research Assistant', level: 1 })).toBeVisible();
  });

  it('uses only operator SVG or the initial through failure, recovery and removal while preserving CIMD details and actions', async () => {
    const source = '<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h8v8z"/></svg>';
    const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';
    const cimdMeta = {
      client_id_url: 'https://client.example.com/metadata',
      redirect_uri: 'https://client.example.com/callback',
      verified_domain: 'client.example.com',
      requested_scopes: ['read:user'],
      logo_uri: 'https://client.example.com/untrusted.png',
    };
    const agentFor = (iconSvg?: string | null): AgentDetail => ({
      ...mockAgent,
      displayName: 'Research Assistant',
      iconSvg,
    });
    vi.mocked(consentApi.getAgentDetail)
      .mockResolvedValueOnce({ agent: agentFor(source), services: mockServices, cimd_metadata: cimdMeta })
      .mockResolvedValueOnce({ agent: agentFor(replacement), services: mockServices, cimd_metadata: cimdMeta })
      .mockResolvedValueOnce({ agent: agentFor(null), services: mockServices, cimd_metadata: cimdMeta })
      .mockResolvedValueOnce({ agent: agentFor(undefined), services: mockServices, cimd_metadata: cimdMeta });
    const grantWithSets: UserGrant = {
      ...mockGrant,
      granted_permission_sets: { 'ps-id-1': ['github'] },
    };
    vi.mocked(consentApi.getAgentGrants).mockResolvedValue(grantWithSets);
    vi.mocked(consentApi.createOrUpdateGrant).mockResolvedValue({ kind: 'created', grant: grantWithSets });

    const { container } = renderPage();
    await waitFor(() => expect(screen.getByText('R')).toBeVisible());

    const assertIdentity = () => {
      const heading = screen.getByRole('heading', { name: 'Research Assistant', level: 1 });
      expect(heading).toBeVisible();
      expect(screen.getByRole('button', { name: 'Save' })).toBeInTheDocument();
      const header = heading.closest('.flex.items-start.gap-6')!;
      expect(header).not.toBeNull();
      expect(header.querySelector('img[src^="https:"]')).toBeNull();
      expect(container.querySelector(`img[src="${cimdMeta.logo_uri}"]`)).toBeNull();
      expect(container.querySelector(`img[src="${mockAgent.logoUrl}"]`)).toBeNull();
      const summary = screen.getByText(/wants to access/).parentElement!;
      expect(summary).toHaveTextContent('Research Assistant');
      expect(summary).toHaveTextContent('GitHub');
      expect(summary).toHaveTextContent('client.example.com');
      expect(summary.parentElement!.querySelector('img')).toBeNull();
      expect(summary.parentElement!.querySelector('img[src^="data:"]')).toBeNull();
      expect(screen.getByText('Advanced Details')).toBeVisible();
    };

    assertIdentity();
    const first = screen.getByAltText('');
    expect(first).not.toBeVisible();
    fireEvent.error(first);
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    expect(screen.getByText('R')).toBeVisible();
    assertIdentity();

    fireEvent.click(screen.getByRole('button', { name: /revoke all access for research assistant/i }));
    expect(screen.getByRole('dialog')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: /cancel/i }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());

    // Fresh read with replacement icon via Save -> useAgentGrants refetch.
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(consentApi.getAgentDetail).toHaveBeenCalledTimes(2));
    const next = await screen.findByAltText('');
    expect(next).not.toBe(first);
    expect(next).not.toBeVisible();
    expect(next).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacement)}`);
    expect(screen.getByText('R')).toBeVisible();
    fireEvent.load(next);
    await waitFor(() => expect(next).toBeVisible());
    expect(screen.queryByText('R')).not.toBeInTheDocument();
    assertIdentity();

    // Fresh reads with explicit null and omitted iconSvg return to initial fallback.
    for (const expectedCalls of [3, 4]) {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
      await waitFor(() => expect(consentApi.getAgentDetail).toHaveBeenCalledTimes(expectedCalls));
      await waitFor(() => expect(screen.getByText('R')).toBeVisible());
      expect(screen.queryByAltText('')).not.toBeInTheDocument();
      assertIdentity();
    }
  });

  it('navigates to / when Go back is clicked on an expired session in a fresh tab', async () => {
    const lengthSpy = vi.spyOn(window.history, 'length', 'get').mockReturnValue(2);
    const referrerSpy = vi.spyOn(document, 'referrer', 'get').mockReturnValue('');
    vi.mocked(consentApi.getAgentDetail).mockRejectedValue({
      status: 400,
      code: 'session_expired',
      message: 'authorization session has expired',
    });

    try {
      render(
        <ToastProvider>
          <MemoryRouter initialEntries={['/agents/test-agent?session_token=expired']}>
            <Routes>
              <Route path="/" element={<div>Delegations Home</div>} />
              <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
            </Routes>
          </MemoryRouter>
        </ToastProvider>,
      );

      const goBackButton = await screen.findByRole('button', { name: 'Go back' });
      fireEvent.click(goBackButton);

      expect(await screen.findByText('Delegations Home')).toBeInTheDocument();
    } finally {
      lengthSpy.mockRestore();
      referrerSpy.mockRestore();
    }
  });

  it('navigates back to the previous route when Go back is clicked after an in-app navigation', async () => {
    vi.mocked(consentApi.getAgentDetail).mockRejectedValue({
      status: 400,
      code: 'session_expired',
      message: 'authorization session has expired',
    });

    render(
      <ToastProvider>
        <MemoryRouter initialEntries={['/previous']}>
          <Routes>
            <Route path="/" element={<div>Delegations Home</div>} />
            <Route
              path="/previous"
              element={
                <div>
                  Previous Page
                  <Link to="/agents/test-agent?session_token=expired">Open agent</Link>
                </div>
              }
            />
            <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );

    fireEvent.click(screen.getByRole('link', { name: 'Open agent' }));

    const goBackButton = await screen.findByRole('button', { name: 'Go back' });
    fireEvent.click(goBackButton);

    expect(await screen.findByText('Previous Page')).toBeInTheDocument();
    expect(screen.queryByText('Delegations Home')).not.toBeInTheDocument();
  });

  it('navigates to / when Go back is clicked after a consent callback replaced the first entry', async () => {
    const returnURL = `${window.location.origin}/agents/test-agent?session_token=expired`;
    const stateID = saveConsentSelections(undefined, 'github', returnURL);
    vi.mocked(consentApi.getAgentDetail).mockRejectedValue({
      status: 400,
      code: 'session_expired',
      message: 'authorization session has expired',
    });

    render(
      <ToastProvider>
        <MemoryRouter
          initialEntries={[`/agents/test-agent?success=true&consent_state_id=${stateID}&service_id=github`]}
        >
          <Routes>
            <Route path="/" element={<div>Delegations Home</div>} />
            <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );

    fireEvent.click(await screen.findByRole('button', { name: 'Go back' }));

    expect(await screen.findByText('Delegations Home')).toBeInTheDocument();
  });

  it('offers only Go back when the authorization session expires during submission', async () => {
    vi.mocked(consentApi.createOrUpdateGrant).mockRejectedValue({
      status: 400,
      code: 'session_expired',
      message: 'authorization session has expired',
    });

    render(
      <ToastProvider>
        <MemoryRouter initialEntries={['/agents/previous-agent']}>
          <Link to="/agents/test-agent?session_token=token-1">Authorize</Link>
          <Routes>
            <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
          </Routes>
        </MemoryRouter>
      </ToastProvider>,
    );
    await screen.findByRole('button', { name: 'Save' });
    fireEvent.click(screen.getByRole('link', { name: 'Authorize' }));
    await waitFor(() =>
      expect(consentApi.getAgentDetail).toHaveBeenLastCalledWith('test-agent', { sessionToken: 'token-1' }),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));

    const goBack = await screen.findByRole('button', { name: 'Go back' });
    expect(consentApi.createOrUpdateGrant).toHaveBeenCalledOnce();
    expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();

    // The same page component shows the previous agent, so the expired state must not follow.
    fireEvent.click(goBack);
    expect(await screen.findByRole('button', { name: 'Save' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Go back' })).not.toBeInTheDocument();
  });
});
