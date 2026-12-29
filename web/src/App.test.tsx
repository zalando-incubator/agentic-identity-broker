import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { OpenFeature } from '@openfeature/web-sdk';
import { activityApi } from '@services/api/activity';
import { consentApi } from '@services/api/consent';
import { sessionsApi } from '@services/api/sessions';
import { startPreviewFlags } from '@services/flags/bootstrap';
import App from './App';

vi.mock('@services/api/activity', () => ({ activityApi: { list: vi.fn() } }));

vi.mock('@services/api/consent', () => ({
  consentApi: {
    getUserInfo: vi.fn(),
    getAgentDelegations: vi.fn(),
  },
}));

vi.mock('@services/api/sessions', () => ({
  sessionsApi: {
    listSessions: vi.fn(),
  },
}));

vi.mock('./pages/ConsentOverviewPage', () => ({
  default: () => <h1>My Agent Delegations</h1>,
}));

vi.mock('./pages/AgentGrantDetailPage', () => ({
  default: () => <h1>Agent grant detail</h1>,
}));

vi.mock('./pages/ToolAuthorizationsPage', () => ({
  default: () => <h1>Tool approvals</h1>,
}));

describe('App routes', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.history.replaceState({}, '', '/sessions');
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({
      principal: 'user@example.com',
      displayName: 'Test User',
      pictureUrl: 'https://example.com/avatar.png',
    });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
    vi.mocked(sessionsApi.listSessions).mockResolvedValue([]);
  });

  afterEach(() => {
    window.history.replaceState({}, '', '/');
  });

  it('renders the sessions view at /sessions', async () => {
    render(<App />);

    expect(
      await screen.findByRole(
        'heading',
        { name: 'No Sessions Found' },
        { timeout: 5_000 },
      ),
    ).toBeInTheDocument();
  });

  it('renders agent delegations at /delegations', async () => {
    window.history.replaceState({}, '', '/delegations');

    render(<App />);

    expect(
      await screen.findByRole(
        'heading',
        { name: 'My Agent Delegations' },
        { timeout: 5_000 },
      ),
    ).toBeInTheDocument();
  });

  it('redirects the root route to /delegations', async () => {
    window.history.replaceState({}, '', '/');

    render(<App />);

    await waitFor(() => {
      expect(window.location.pathname).toBe('/delegations');
    });
  });

  it('renders agent detail at /agents/:agentId', async () => {
    window.history.replaceState({}, '', '/agents/agent-123');

    render(<App />);

    expect(
      await screen.findByRole('heading', { name: 'Agent grant detail' }),
    ).toBeInTheDocument();
  });

  it('renders tool approvals at /approvals', async () => {
    window.history.replaceState({}, '', '/approvals');

    render(<App />);

    expect(
      await screen.findByRole('heading', { name: 'Tool approvals' }),
    ).toBeInTheDocument();
  });

  describe('at /activity', () => {
    beforeEach(() => {
      localStorage.clear();
      window.history.replaceState({}, '', '/activity');
      vi.mocked(activityApi.list).mockResolvedValue({ data: [] });
    });

    afterEach(async () => {
      localStorage.clear();
      await OpenFeature.clearProviders();
    });

    it('renders the Activity page while the flag is on', async () => {
      localStorage.setItem('feature.activity', 'true');
      startPreviewFlags();

      render(<App />);

      expect(
        await screen.findByRole('heading', { level: 1, name: 'Activity' }),
      ).toBeInTheDocument();
      expect(
        screen.getByText('What happened on your account, newest first.'),
      ).toBeInTheDocument();
    });

    it('renders the page for an unknown address while the flag is off', async () => {
      startPreviewFlags();

      render(<App />);

      expect(
        await screen.findByRole('heading', { name: 'Page Not Found' }),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole('heading', { name: 'Activity' }),
      ).not.toBeInTheDocument();
      expect(activityApi.list).not.toHaveBeenCalled();
    });
  });
});
