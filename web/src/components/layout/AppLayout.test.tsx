import { OpenFeatureTestProvider } from '@openfeature/react-sdk';
import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PreviewFlagsProvider } from '@components/flags/PreviewFlagsProvider';
import { activityApi } from '@services/api/activity';
import { consentApi } from '@services/api/consent';
import { AppLayout } from './AppLayout';

vi.mock('@services/api/activity', () => ({ activityApi: { list: vi.fn() } }));
vi.mock('@services/api/consent', () => ({
  consentApi: { getUserInfo: vi.fn(), getAgentDelegations: vi.fn() },
}));

const renderLayout = (path: string, activity: boolean) =>
  render(
    <OpenFeatureTestProvider flagValueMap={{ activity }}>
      <PreviewFlagsProvider>
        <MemoryRouter initialEntries={[path]}>
          <AppLayout>content</AppLayout>
        </MemoryRouter>
      </PreviewFlagsProvider>
    </OpenFeatureTestProvider>,
  );

const links = () =>
  within(screen.getByRole('navigation'))
    .getAllByRole('link')
    .map((link) => [link.textContent, link.getAttribute('href')]);

const existingLinks = [
  ['Agent Delegations', '/delegations'],
  ['Tool Authorizations', '/approvals'],
  ['Third-Party Sessions', '/sessions'],
];

describe('AppLayout', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({
      principal: 'alice@example.com',
      displayName: 'Alice Smith',
    });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
  });

  describe('Activity link', () => {
    it('is the last link while the flag is on, and marks the current page', async () => {
      renderLayout('/activity', true);
      await screen.findByText('Alice Smith');

      expect(links()).toEqual([...existingLinks, ['Activity', '/activity']]);
      expect(screen.getByRole('link', { name: 'Activity' })).toHaveAttribute(
        'aria-current',
        'page',
      );
      expect(activityApi.list).not.toHaveBeenCalled();
    });

    it('is not the current page at another address', async () => {
      renderLayout('/delegations', true);
      await screen.findByText('Alice Smith');

      expect(
        screen.getByRole('link', { name: 'Activity' }),
      ).not.toHaveAttribute('aria-current');
      expect(
        screen.getByRole('link', { name: 'Agent Delegations' }),
      ).toHaveAttribute('aria-current', 'page');
    });

    it('is absent while the flag is off', async () => {
      renderLayout('/delegations', false);
      await screen.findByText('Alice Smith');

      expect(links()).toEqual(existingLinks);
      expect(activityApi.list).not.toHaveBeenCalled();
    });
  });
});
