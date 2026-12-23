/**
 * Service session page from specs/055-incremental-service-authorization (FR-015–FR-016).
 */

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes, createMemoryRouter, RouterProvider } from 'react-router-dom';
import { ThirdPartySessionDetailPage } from './ThirdPartySessionDetailPage';
import { sessionsApi, type ServiceSessionDetail, type ServiceSessionStatus } from '@services/api/sessions';

vi.mock('@services/api/sessions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@services/api/sessions')>();
  return {
    ...actual,
    sessionsApi: {
      getServiceSessionDetail: vi.fn(),
      refreshSession: vi.fn(),
      terminateSession: vi.fn(),
    },
  };
});

const serviceID = '880e8400-e29b-41d4-a716-446655440010';

const detail = (session: ServiceSessionDetail['session']): ServiceSessionDetail => ({
  service: {
    id: serviceID,
    canonical_id: 'github',
    display_name: 'GitHub Production',
    scope_url: 'https://broker.example.com/sessions/github',
  },
  session,
  dependent_agents: [{ agent_id: 'agent-1', display_name: 'Data Analysis Assistant' }],
});

const activeSession: ServiceSessionStatus = {
  id: 'session-1',
  service_id: '880e8400-e29b-41d4-a716-446655440010',
  service_display_name: 'GitHub Production',
  token_type: 'Bearer',
  principal: 'alice@example.com',
  initiated_at: '2026-10-27T09:00:00Z',
  access_token_expires_at: '2099-10-27T10:00:00Z',
  created_at: '2026-10-27T09:00:00Z',
  updated_at: '2026-10-27T09:00:00Z',
  requires_reauthentication: false,
  access_token_expired: false,
  has_refresh_token: true,
  scope: ['repo', 'user:email'],
  dependent_agent_count: 1,
  is_encrypted: true,
};

const renderPage = (path = '/sessions/github') =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/sessions/:service" element={<ThirdPartySessionDetailPage />} />
      </Routes>
    </MemoryRouter>,
  );

describe('ThirdPartySessionDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('shows the service, the missing session and a Login action without granting anything', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail(null));
    renderPage();

    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.getByTestId('service-session-status')).toHaveTextContent('No active session');
    expect(within(screen.getByTestId('service-dependent-agents')).getByText('Data Analysis Assistant')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Login' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Terminate' })).not.toBeInTheDocument();
    expect(sessionsApi.getServiceSessionDetail).toHaveBeenCalledWith('github');
  });

  it('links from service details back to the sessions list', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail(null));
    renderPage();

    await screen.findByRole('heading', { level: 2, name: 'GitHub Production' });
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByRole('link', { name: 'Third-Party Sessions' })).toHaveAttribute('href', '/sessions');
  });

  it('marks a definitively unusable session as needing login', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail({ ...activeSession, requires_reauthentication: true }));
    renderPage();

    expect(await screen.findByTestId('service-session-status')).toHaveTextContent('Login required');
    expect(screen.getByRole('button', { name: 'Login' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Refresh' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Terminate' })).toBeInTheDocument();
  });

  it('shows an active session, refreshes it and terminates it after confirmation', async () => {
    const user = userEvent.setup();
    vi.mocked(sessionsApi.getServiceSessionDetail)
      .mockResolvedValueOnce(detail(activeSession))
      .mockResolvedValueOnce(detail({
        ...activeSession,
        access_token_expires_at: '2099-10-28T12:00:00Z',
        scope: ['repo', 'read:org'],
      }))
      .mockResolvedValue(detail(null));
    vi.mocked(sessionsApi.refreshSession).mockResolvedValue({} as never);
    vi.mocked(sessionsApi.terminateSession).mockResolvedValue();
    renderPage(`/sessions/${serviceID}`);

    const status = await screen.findByTestId('service-session-status');
    expect(status).toHaveTextContent('Active');
    expect(status).toHaveTextContent('Encrypted');
    expect(status).toHaveTextContent('Established');
    expect(status).toHaveTextContent('Refresh rejection');
    expect(status).toHaveTextContent('Not observed');
    expect(status).toHaveTextContent('user:email');
    expect(status).toHaveTextContent(new Date(activeSession.access_token_expires_at!).toLocaleString());
    expect(status).not.toHaveTextContent('read:org');

    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('Session token refreshed successfully.')).toBeInTheDocument();
    expect(sessionsApi.refreshSession).toHaveBeenCalledWith(serviceID);
    const refreshedStatus = screen.getByTestId('service-session-status');
    expect(refreshedStatus).toHaveTextContent('read:org');
    expect(refreshedStatus).not.toHaveTextContent('user:email');
    expect(refreshedStatus).toHaveTextContent(new Date('2099-10-28T12:00:00Z').toLocaleString());
    expect(refreshedStatus).not.toHaveTextContent(new Date(activeSession.access_token_expires_at!).toLocaleString());

    await user.click(screen.getByRole('button', { name: 'Terminate' }));
    await user.click(await screen.findByRole('button', { name: 'Terminate session with GitHub Production' }));
    await waitFor(() => expect(screen.getByTestId('service-session-status')).toHaveTextContent('No active session'));
    expect(sessionsApi.terminateSession).toHaveBeenCalledWith(serviceID);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Login' })).toHaveFocus());
  });

  it('offers Refresh only for a session with a refresh token, as the sessions list does', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail({ ...activeSession, has_refresh_token: false }));
    renderPage();
    expect(await screen.findByRole('button', { name: 'Terminate' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Refresh' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Login' })).not.toBeInTheDocument();
  });

  it('marks an expired access token instead of showing the session as active', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(
      detail({ ...activeSession, access_token_expired: true, access_token_expires_at: '2026-10-27T10:00:00Z' }),
    );
    renderPage();
    const status = await screen.findByTestId('service-session-status');
    expect(status).toHaveTextContent('Access Token Expired');
    expect(status).not.toHaveTextContent('Active');
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeInTheDocument();
  });

  it('keeps keyboard focus in confirmation and restores the trigger on cancel', async () => {
    const user = userEvent.setup();
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail(activeSession));
    renderPage();
    const terminate = await screen.findByRole('button', { name: 'Terminate' });
    terminate.focus();
    await user.keyboard('{Enter}');
    const dialog = await screen.findByRole('dialog');
    await waitFor(() => expect(dialog).toContainElement(document.activeElement as HTMLElement));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel session termination' }));
    await waitFor(() => expect(terminate).toHaveFocus());
    expect(sessionsApi.terminateSession).not.toHaveBeenCalled();
  });

  it('shows loading without presenting a missing or unknown session', () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockReturnValue(new Promise(() => {}));
    const { container } = renderPage();
    expect(container.querySelector('.animate-pulse')).toBeInTheDocument();
    expect(screen.queryByText('Service not found')).not.toBeInTheDocument();
    expect(screen.queryByText('No active session')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Login' })).not.toBeInTheDocument();
  });

  it('starts provider sign-in that returns to the same service page', async () => {
    const user = userEvent.setup();
    const assign = vi.fn();
    vi.stubGlobal('location', { ...window.location, origin: 'https://broker.example.com', assign });
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail(null));
    renderPage();

    await user.click(await screen.findByRole('button', { name: 'Login' }));
    expect(assign).toHaveBeenCalledWith(
      `/api/third-party/${serviceID}/oauth2/authorize?redirect_uri=${encodeURIComponent('https://broker.example.com/sessions/github')}`,
    );
    vi.unstubAllGlobals();
  });

  it('shows not found for an unknown service and a retry for other failures', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockRejectedValueOnce({ status: 404, code: 'NOT_FOUND', message: 'The requested resource was not found.' });
    renderPage('/sessions/unknown');
    expect(await screen.findByText('Service not found')).toBeInTheDocument();
  });

  it('offers a retry when the detail cannot be loaded', async () => {
    const user = userEvent.setup();
    vi.mocked(sessionsApi.getServiceSessionDetail)
      .mockRejectedValueOnce({ status: 500, code: 'SERVER_ERROR', message: 'Service temporarily unavailable. Please try again later.' })
      .mockResolvedValue(detail(null));
    renderPage();
    await user.click(await screen.findByRole('button', { name: 'Retry' }));
    expect(await screen.findByTestId('service-session-status')).toHaveTextContent('No active session');
  });

  it.each([
    ['response', (settle: { resolve: (value: ServiceSessionDetail) => void }) =>
      settle.resolve({ ...detail(null), service: { ...detail(null).service, display_name: 'Stale Service' } })],
    ['error', (settle: { reject: (reason: unknown) => void }) =>
      settle.reject({ status: 404, code: 'NOT_FOUND', message: 'The requested resource was not found.' })],
  ])('ignores a late %s for the previous service after navigating to another', async (_, settleStale) => {
    let settle!: { resolve: (value: ServiceSessionDetail) => void; reject: (reason: unknown) => void };
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) =>
      identifier === 'stale'
        ? new Promise<ServiceSessionDetail>((resolve, reject) => {
            settle = { resolve, reject };
          })
        : Promise.resolve(detail(activeSession)),
    );
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/stale'] },
    );
    render(<RouterProvider router={router} />);

    await act(() => router.navigate('/sessions/github'));
    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();

    await act(async () => settleStale(settle));
    expect(screen.getByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.queryByText('Stale Service')).not.toBeInTheDocument();
    expect(screen.queryByText('Service not found')).not.toBeInTheDocument();
  });
  it('ignores a refresh for the previous service that finishes after navigating to another', async () => {
    const user = userEvent.setup();
    const previous = { ...detail(activeSession), service: { ...detail(activeSession).service, display_name: 'Previous Service' } };
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) =>
      Promise.resolve(identifier === 'previous' ? previous : detail(activeSession)),
    );
    let finishRefresh!: () => void;
    vi.mocked(sessionsApi.refreshSession).mockImplementation(
      () => new Promise((resolve) => {
        finishRefresh = () => resolve({} as never);
      }),
    );
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/previous'] },
    );
    render(<RouterProvider router={router} />);
    await screen.findByRole('heading', { level: 2, name: 'Previous Service' });

    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await act(() => router.navigate('/sessions/github'));
    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();

    await act(async () => finishRefresh());
    await act(async () => {});
    expect(screen.getByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.queryByText('Previous Service')).not.toBeInTheDocument();
    expect(screen.queryByText('Session token refreshed successfully.')).not.toBeInTheDocument();
  });
  it('shows no alert for the previous service when navigation happens while its post-refresh reload is pending', async () => {
    const user = userEvent.setup();
    const previous = { ...detail(activeSession), service: { ...detail(activeSession).service, display_name: 'Previous Service' } };
    let finishReload!: () => void;
    let previousLoads = 0;
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) => {
      if (identifier !== 'previous') return Promise.resolve(detail(activeSession));
      previousLoads += 1;
      if (previousLoads === 1) return Promise.resolve(previous);
      return new Promise((resolve) => {
        finishReload = () => resolve(previous);
      });
    });
    vi.mocked(sessionsApi.refreshSession).mockResolvedValue({} as never);
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/previous'] },
    );
    render(<RouterProvider router={router} />);
    await screen.findByRole('heading', { level: 2, name: 'Previous Service' });

    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(previousLoads).toBe(2));
    await act(() => router.navigate('/sessions/github'));
    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();

    await act(async () => finishReload());
    await act(async () => {});
    expect(screen.getByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.queryByText('Session token refreshed successfully.')).not.toBeInTheDocument();
  });
  it('closes the termination dialog when navigating to another service while termination is pending', async () => {
    const user = userEvent.setup();
    const previous = { ...detail(activeSession), service: { ...detail(activeSession).service, display_name: 'Previous Service' } };
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) =>
      Promise.resolve(identifier === 'previous' ? previous : detail(activeSession)),
    );
    let finishTermination!: () => void;
    vi.mocked(sessionsApi.terminateSession).mockImplementation(
      () => new Promise<void>((resolve) => {
        finishTermination = resolve;
      }),
    );
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/previous'] },
    );
    render(<RouterProvider router={router} />);
    await screen.findByRole('heading', { level: 2, name: 'Previous Service' });

    await user.click(screen.getByRole('button', { name: 'Terminate' }));
    await user.click(await screen.findByRole('button', { name: 'Terminate session with Previous Service' }));
    await act(() => router.navigate('/sessions/github'));
    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await act(async () => finishTermination());
    await act(async () => {});
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText('Session terminated successfully.')).not.toBeInTheDocument();
  });
  it('keeps a refresh pending when a refresh from an earlier visit to the same service finishes', async () => {
    const user = userEvent.setup();
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) =>
      Promise.resolve(identifier === 'other' ? { ...detail(activeSession), service: { ...detail(activeSession).service, display_name: 'Other Service' } } : detail(activeSession)),
    );
    const finishes: Array<() => void> = [];
    vi.mocked(sessionsApi.refreshSession).mockImplementation(
      () => new Promise((resolve) => {
        finishes.push(() => resolve({} as never));
      }),
    );
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/github'] },
    );
    render(<RouterProvider router={router} />);
    await screen.findByRole('heading', { level: 2, name: 'GitHub Production' });

    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    await act(() => router.navigate('/sessions/other'));
    await screen.findByRole('heading', { level: 2, name: 'Other Service' });
    await act(() => router.navigate('/sessions/github'));
    await screen.findByRole('heading', { level: 2, name: 'GitHub Production' });
    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(finishes).toHaveLength(2);

    await act(async () => finishes[0]());
    await act(async () => {});
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled();
    expect(screen.queryByText('Session token refreshed successfully.')).not.toBeInTheDocument();

    await act(async () => finishes[1]());
    expect(await screen.findByText('Session token refreshed successfully.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled();
  });
  it('clears the previous service\'s alert after navigating to another', async () => {
    const user = userEvent.setup();
    const previous = { ...detail(activeSession), service: { ...detail(activeSession).service, display_name: 'Previous Service' } };
    vi.mocked(sessionsApi.getServiceSessionDetail).mockImplementation((identifier) =>
      Promise.resolve(identifier === 'previous' ? previous : detail(activeSession)),
    );
    vi.mocked(sessionsApi.refreshSession).mockResolvedValue({} as never);
    const router = createMemoryRouter(
      [{ path: '/sessions/:service', element: <ThirdPartySessionDetailPage /> }],
      { initialEntries: ['/sessions/previous'] },
    );
    render(<RouterProvider router={router} />);
    await screen.findByRole('heading', { level: 2, name: 'Previous Service' });

    await user.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('Session token refreshed successfully.')).toBeInTheDocument();
    await act(() => router.navigate('/sessions/github'));
    expect(await screen.findByRole('heading', { level: 2, name: 'GitHub Production' })).toBeInTheDocument();
    expect(screen.queryByText('Session token refreshed successfully.')).not.toBeInTheDocument();
  });
  it('shows the authorization result for the service the provider returned to', async () => {
    vi.mocked(sessionsApi.getServiceSessionDetail).mockResolvedValue(detail(activeSession));
    renderPage('/sessions/github?success=true');
    expect(await screen.findByText('Successfully connected to service.')).toBeInTheDocument();
  });
});
