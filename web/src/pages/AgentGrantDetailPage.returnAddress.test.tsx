import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { BrowserRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../components/ui/Toast';
import { consentApi } from '../services/api/consent';
import { AgentGrantDetailPage } from './AgentGrantDetailPage';

vi.mock('../services/api/consent');

const ignored = 'feature.activity=yes';

const login = async () => {
  const address = window.location.href;
  render(
    <ToastProvider>
      <BrowserRouter>
        <Routes>
          <Route path="/agents/:agentId" element={<AgentGrantDetailPage />} />
        </Routes>
      </BrowserRouter>
    </ToastProvider>,
  );
  const card = await screen.findByRole('article', { name: 'Service: GitHub' });
  const button = within(card).getByRole('button', { name: 'Login' });
  expect(window.location.href).toBe(address);
  await userEvent.setup().click(button);
};

const storedReturnURLs = () =>
  Object.values({ ...sessionStorage }).map(
    (record) => new URL(JSON.parse(record).returnURL),
  );

describe('AgentGrantDetailPage - return address of a service login', () => {
  beforeEach(() => {
    sessionStorage.clear();
    vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});
    // jsdom reports the navigation of a login as not implemented.
    vi.spyOn(console, 'error').mockImplementation(() => {});
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({
      principal: 'user@example.com',
      displayName: 'Test User',
    });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
    vi.mocked(consentApi.getAgentGrants).mockResolvedValue(null);
    vi.mocked(consentApi.getAgentDetail).mockResolvedValue({
      agent: {
        agentId: 'agent-123',
        displayName: 'Research Assistant',
        description: 'AI agent that helps with research tasks',
      },
      services: [
        {
          kind: 'scoped',
          serviceId: 'github',
          displayName: 'GitHub',
          scopes: [{ value: 'read:user', description: 'Read user profile' }],
        },
      ],
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    sessionStorage.clear();
    window.history.replaceState(null, '', '/');
  });

  it('stores no feature parameter and keeps the rest of the address', async () => {
    const path = `/agents/agent-123?${ignored}&session_token=sealed&ref=mail&feature.other=on#grants`;
    window.history.replaceState(null, '', path);

    await login();

    expect(storedReturnURLs().map((url) => url.pathname + url.search + url.hash)).toEqual([
      '/agents/agent-123?session_token=sealed&ref=mail#grants',
    ]);
    expect(HTMLFormElement.prototype.submit).toHaveBeenCalledOnce();
  });

  it('stores no record when the address has feature parameters only', async () => {
    window.history.replaceState(null, '', `/agents/agent-123?${ignored}`);

    await login();

    expect(sessionStorage).toHaveLength(0);
    expect(HTMLFormElement.prototype.submit).not.toHaveBeenCalled();
  });
});
