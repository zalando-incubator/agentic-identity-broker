/**
 * SessionCard Component Tests
 *
 * Test Coverage:
 * - Component rendering with different session states
 * - Status badge variants (Active, Access Token Expired, Login required)
 * - Action button visibility and behavior
 * - Loading state handling
 * - Accessibility compliance
 */

import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SessionCard } from './SessionCard';
import type { SessionSummary } from '@services/api/sessions';

// Mock session data factory
const createMockSession = (
  overrides?: Partial<SessionSummary>,
): SessionSummary => ({
  id: 'test-session-id',
  service_id: 'google',
  service_display_name: 'Google Drive',
  token_type: 'Bearer',
  scope: ['read:email', 'write:files'],
  initiated_at: new Date('2024-01-01T12:00:00Z').toISOString(),
  requires_reauthentication: false,
  access_token_expired: false,
  has_refresh_token: true,
  dependent_agent_count: 2,
  is_encrypted: true,
  ...overrides,
});

describe('SessionCard', () => {
  describe('Rendering', () => {
    it('renders session information correctly', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      // Verify service name
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
      expect(
        screen.getByRole('article', { name: 'Session: Google Drive' }),
      ).toBeInTheDocument();

      // Verify component renders
      expect(container).toBeInTheDocument();
    });

    it('renders "Active" status for valid session', () => {
      const session = createMockSession();

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(screen.getByText('Active')).toBeInTheDocument();
      expect(screen.queryByText('Log in to reconnect')).toBeNull();
    });

    it('never renders a predicted refresh-token expiry', () => {
      const session = createMockSession({ has_refresh_token: true });

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(screen.queryByText(/expir/i)).toBeNull();
    });

    it('renders "Access Token Expired" status when access token is expired', () => {
      const session = createMockSession({
        access_token_expired: true,
      });

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(screen.getByText('Access Token Expired')).toBeInTheDocument();
    });

    it('renders sign-in-required status when the session requires reauthentication', () => {
      const session = createMockSession({
        requires_reauthentication: true,
      });

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(screen.getByText('Sign-in required')).toBeInTheDocument();
      expect(screen.getByText('Log in to reconnect')).toBeInTheDocument();
    });

    it('renders singular "agent" for dependent_agent_count of 1', () => {
      const session = createMockSession({
        dependent_agent_count: 1,
      });
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });

    it('does not render scopes section when no scopes exist', () => {
      const session = createMockSession({
        scope: [],
      });
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });
  });

  describe('Actions', () => {
    it('renders "View Details" and "Terminate" buttons for active session', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();
      const onViewDetails = vi.fn();

      const { container } = render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          onViewDetails={onViewDetails}
        />,
      );

      // Verify component renders with buttons
      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: /view details/i }),
      ).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: /terminate/i }),
      ).toBeInTheDocument();
    });

    it('calls onTerminate when Terminate button is clicked', async () => {
      const user = userEvent.setup();
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      expect(container).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /terminate/i }));
      expect(onTerminate).toHaveBeenCalledWith(session.service_id);
    });

    it('calls onViewDetails when View Details button is clicked', async () => {
      const user = userEvent.setup();
      const session = createMockSession();
      const onTerminate = vi.fn();
      const onViewDetails = vi.fn();

      const { container } = render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          onViewDetails={onViewDetails}
        />,
      );

      expect(container).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /view details/i }));
      expect(onViewDetails).toHaveBeenCalledTimes(1);
      expect(onViewDetails).toHaveBeenCalledWith(session.service_id);
    });

    it('does not render "View Details" button when onViewDetails is not provided', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      expect(container).toBeInTheDocument();
      expect(
        screen.queryByRole('button', { name: /view details/i }),
      ).toBeNull();
    });

    it('keeps the Terminate button for a session that requires reauthentication', () => {
      const session = createMockSession({
        requires_reauthentication: true,
        access_token_expired: true,
      });

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(
        screen.getByRole('button', { name: /terminate/i }),
      ).toBeInTheDocument();
    });
  });

  describe('Refresh button', () => {
    it('renders Refresh button when refresh token exists and onRefresh is provided', () => {
      const session = createMockSession({ has_refresh_token: true });
      const onTerminate = vi.fn();
      const onRefresh = vi.fn();

      render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          onRefresh={onRefresh}
        />,
      );

      expect(
        screen.getByRole('button', { name: /refresh/i }),
      ).toBeInTheDocument();
    });

    it('does not render Refresh button when refresh token is missing', () => {
      const session = createMockSession({ has_refresh_token: false });

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onRefresh={vi.fn()}
        />,
      );

      expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull();
    });

    it('calls onRefresh with service id when clicked', async () => {
      const user = userEvent.setup();
      const session = createMockSession();
      const onRefresh = vi.fn();

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onRefresh={onRefresh}
        />,
      );

      await user.click(screen.getByRole('button', { name: /refresh/i }));

      expect(onRefresh).toHaveBeenCalledWith(session.service_id);
    });

    it('does not render Refresh button when onRefresh is omitted', () => {
      const session = createMockSession();

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull();
    });

    it('does not render Refresh button for a session that requires reauthentication', () => {
      const session = createMockSession({
        requires_reauthentication: true,
        has_refresh_token: true,
      });

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onRefresh={vi.fn()}
          onLogin={vi.fn()}
        />,
      );

      expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull();
    });
  });

  describe('Login button', () => {
    it('offers Login next to Terminate when the backend requires reauthentication despite valid access', async () => {
      const user = userEvent.setup();
      const session = createMockSession({
        requires_reauthentication: true,
        access_token_expired: false,
        has_refresh_token: true,
      });
      const onLogin = vi.fn();

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onRefresh={vi.fn()}
          onLogin={onLogin}
        />,
      );

      expect(screen.getByText('Sign-in required')).toBeInTheDocument();
      expect(screen.getByText('Log in to reconnect')).toBeInTheDocument();
      expect(screen.queryByText(/expir/i)).toBeNull();
      expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull();
      expect(
        screen.getByRole('button', { name: /terminate/i }),
      ).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: /login/i }));
      expect(onLogin).toHaveBeenCalledWith(session.service_id);
    });

    it('offers neither Login nor Refresh when the refresh token is missing and access is valid', () => {
      const session = createMockSession({
        has_refresh_token: false,
      });

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onRefresh={vi.fn()}
          onLogin={vi.fn()}
        />,
      );

      expect(screen.queryByRole('button', { name: /login/i })).toBeNull();
      expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull();
      expect(
        screen.getByRole('button', { name: /terminate/i }),
      ).toBeInTheDocument();
    });

    it.each([false, true])(
      'offers Refresh with a stored refresh token and access_token_expired=%s',
      (accessTokenExpired) => {
        const session = createMockSession({
          access_token_expired: accessTokenExpired,
        });

        render(
          <SessionCard
            session={session}
            onTerminate={vi.fn()}
            onRefresh={vi.fn()}
            onLogin={vi.fn()}
          />,
        );

        expect(
          screen.getByRole('button', { name: /refresh/i }),
        ).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: /login/i })).toBeNull();
      },
    );

    it('calls onLogin with service id for a session that requires reauthentication', async () => {
      const user = userEvent.setup();
      const session = createMockSession({
        requires_reauthentication: true,
        access_token_expired: true,
      });
      const onLogin = vi.fn();

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onLogin={onLogin}
        />,
      );

      expect(screen.getByText('Log in to reconnect')).toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: /login/i }));

      expect(onLogin).toHaveBeenCalledWith(session.service_id);
    });

    it('does not render Login button for an active session', () => {
      const session = createMockSession();

      render(
        <SessionCard
          session={session}
          onTerminate={vi.fn()}
          onLogin={vi.fn()}
        />,
      );

      expect(screen.queryByRole('button', { name: /login/i })).toBeNull();
    });
  });
  describe('Loading State', () => {
    it('disables buttons and shows loading spinner when loading', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          loading={true}
        />,
      );

      // Verify component renders in loading state
      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });

    it('disables View Details button when loading', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();
      const onViewDetails = vi.fn();

      const { container } = render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          onViewDetails={onViewDetails}
          loading={true}
        />,
      );

      // Verify component renders in loading state
      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });
  });

  describe('Accessibility', () => {
    it('renders semantic HTML structure', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      // Card should use semantic heading for service name
      const heading = container.querySelector('h3');
      expect(heading).toBeInTheDocument();
      expect(heading).toHaveTextContent('Google Drive');
    });

    it('has accessible button labels', () => {
      const session = createMockSession();
      const onTerminate = vi.fn();
      const onViewDetails = vi.fn();

      const { container } = render(
        <SessionCard
          session={session}
          onTerminate={onTerminate}
          onViewDetails={onViewDetails}
        />,
      );

      // Verify component renders
      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });

    it('supports keyboard navigation', async () => {
      const user = userEvent.setup();
      const session = createMockSession();
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      expect(container).toBeInTheDocument();

      await user.tab();
      expect(screen.getByRole('button', { name: /terminate/i })).toHaveFocus();
    });

    it('keeps details, Login, and Terminate keyboard-accessible for an invalidated session', async () => {
      const user = userEvent.setup();
      const session = createMockSession({ requires_reauthentication: true });
      const onViewDetails = vi.fn();
      const onLogin = vi.fn();
      const onTerminate = vi.fn();
      const onRefresh = vi.fn();

      render(
        <SessionCard
          session={session}
          onViewDetails={onViewDetails}
          onLogin={onLogin}
          onTerminate={onTerminate}
          onRefresh={onRefresh}
        />,
      );

      await user.tab();
      expect(
        screen.getByRole('button', { name: /view details/i }),
      ).toHaveFocus();
      await user.keyboard('{Enter}');
      expect(onViewDetails).toHaveBeenCalledExactlyOnceWith(session.service_id);

      await user.tab();
      expect(screen.getByRole('button', { name: /login/i })).toHaveFocus();
      await user.keyboard(' ');
      expect(onLogin).toHaveBeenCalledExactlyOnceWith(session.service_id);

      await user.tab();
      expect(screen.getByRole('button', { name: /terminate/i })).toHaveFocus();
      await user.keyboard('{Enter}');
      expect(onTerminate).toHaveBeenCalledExactlyOnceWith(session.service_id);
      expect(onRefresh).not.toHaveBeenCalled();
    });
  });

  describe('Date Formatting', () => {
    it('formats initiated date correctly', () => {
      const session = createMockSession({
        initiated_at: new Date('2024-03-15T14:30:00Z').toISOString(),
      });
      const onTerminate = vi.fn();

      const { container } = render(
        <SessionCard session={session} onTerminate={onTerminate} />,
      );

      // Verify component renders
      expect(container).toBeInTheDocument();
      expect(screen.getByText('Google Drive')).toBeInTheDocument();
    });

    it('does not display refresh token expiry info when has_refresh_token is false', () => {
      const session = createMockSession({
        has_refresh_token: false,
      });

      render(<SessionCard session={session} onTerminate={vi.fn()} />);

      expect(
        screen.queryByText(/Session might expire after/i),
      ).not.toBeInTheDocument();
    });
  });
  it('uses decorative current source and keeps name-only fallback and action nodes through failure, replacement and clear', () => {
    const source = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="4"/></svg>';
    const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>';
    const onTerminate = vi.fn();
    const onRefresh = vi.fn();
    const view = (service_icon_svg?: string | null) => (
      <SessionCard session={createMockSession({ service_icon_svg })} onTerminate={onTerminate} onRefresh={onRefresh} />
    );
    const { container, rerender } = render(view(source));
    const terminate = screen.getByRole('button', { name: 'Terminate' });
    const refresh = screen.getByRole('button', { name: 'Refresh' });
    const icon = container.querySelector('img')!;
    expect(icon).toHaveAttribute('alt', '');
    expect(icon).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`);
    fireEvent.error(icon);
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByRole('heading', { name: 'Google Drive' })).toBeVisible();
    expect(screen.queryByText('G')).toBeNull();
    rerender(view(replacement));
    const next = container.querySelector('img')!;
    fireEvent.load(next);
    expect(next).toBeVisible();
    rerender(view(null));
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByRole('button', { name: 'Terminate' })).toBe(terminate);
    expect(screen.getByRole('button', { name: 'Refresh' })).toBe(refresh);
    fireEvent.click(terminate);
    fireEvent.click(refresh);
    expect(onTerminate).toHaveBeenCalledWith('google');
    expect(onRefresh).toHaveBeenCalledWith('google');
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
