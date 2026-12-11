/**
 * Tests for DelegationCard component — revoke action (T028).
 *
 * Covers:
 * - "Revoke" button rendered when onRevoke prop provided
 * - button absent when onRevoke not provided
 * - click calls onRevoke with correct agentId
 */

import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { DelegationCard } from './DelegationCard';
import type { AgentDelegation } from '../../types/consent';

const mockDelegation: AgentDelegation = {
  agentId: 'agent-abc',
  displayName: 'Research Assistant',
  logoUrl: 'https://legacy.example.com/logo.png',
  activeGrantCount: 2,
  lastModifiedAt: new Date('2024-01-15T10:00:00Z').toISOString(),
  expiresAt: null,
};

describe('DelegationCard — revoke action', () => {
  it('renders Revoke button when onRevoke prop is provided', () => {
    const onRevoke = vi.fn();

    render(
      <DelegationCard
        delegation={mockDelegation}
        onClick={vi.fn()}
        onRevoke={onRevoke}
      />,
    );

    expect(
      screen.getByRole('button', { name: /revoke access for research assistant/i }),
    ).toBeInTheDocument();
  });

  it('does not render Revoke button when onRevoke is not provided', () => {
    render(
      <DelegationCard delegation={mockDelegation} onClick={vi.fn()} />,
    );

    expect(
      screen.queryByRole('button', { name: /revoke/i }),
    ).not.toBeInTheDocument();
  });

  it('click calls onRevoke with the correct agentId', async () => {
    const onRevoke = vi.fn();
    const user = userEvent.setup();

    render(
      <DelegationCard
        delegation={mockDelegation}
        onClick={vi.fn()}
        onRevoke={onRevoke}
      />,
    );

    await user.click(
      screen.getByRole('button', { name: /revoke access for research assistant/i }),
    );

    expect(onRevoke).toHaveBeenCalledTimes(1);
    expect(onRevoke).toHaveBeenCalledWith('agent-abc');
  });

  it('clicking Revoke does not trigger the card onClick', async () => {
    const onClick = vi.fn();
    const onRevoke = vi.fn();
    const user = userEvent.setup();

    render(
      <DelegationCard
        delegation={mockDelegation}
        onClick={onClick}
        onRevoke={onRevoke}
      />,
    );

    await user.click(
      screen.getByRole('button', { name: /revoke access for research assistant/i }),
    );

    expect(onRevoke).toHaveBeenCalledTimes(1);
    // stopPropagation should prevent card click
    expect(onClick).not.toHaveBeenCalled();
  });
});

const iconSource = '<svg xmlns="http://www.w3.org/2000/svg" width="9000" height="1"><text>Å &amp; 雲</text></svg>';
const replacementSource = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';

describe('DelegationCard Agent artwork', () => {
  it.each([undefined, null])('keeps the lg rounded initial, name and revoke control for %s', (iconSvg) => {
    render(<DelegationCard delegation={{ ...mockDelegation, iconSvg }} onClick={vi.fn()} onRevoke={vi.fn()} />);

    expect(screen.getByText('R').parentElement).toHaveClass('w-12', 'h-12', 'rounded-md');
    expect(screen.getByRole('heading', { name: 'Research Assistant' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Revoke access for Research Assistant' })).toBeEnabled();
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });

  it('keeps artwork decorative and bounded without changing card or revoke actions', async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    const onRevoke = vi.fn();
    render(<DelegationCard delegation={{ ...mockDelegation, iconSvg: iconSource }} onClick={onClick} onRevoke={onRevoke} />);

    const image = screen.getByAltText('');
    expect(image).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(iconSource)}`);
    expect(image.parentElement).toHaveClass('w-12', 'h-12');
    expect(screen.getByText('R').parentElement).toHaveClass('rounded-md');
    fireEvent.load(image);
    expect(image).toBeVisible();
    expect(image.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(image).toHaveProperty('tabIndex', -1);
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Revoke access for Research Assistant' }));
    expect(onRevoke).toHaveBeenCalledWith('agent-abc');
    expect(onClick).not.toHaveBeenCalled();
    await user.click(screen.getByRole('heading', { name: 'Research Assistant' }));
    expect(onClick).toHaveBeenCalledOnce();
  });

  it('rerenders on source-only addition, replacement and removal with stable callbacks and timestamps', () => {
    const onClick = vi.fn();
    const initial = { ...mockDelegation, iconSvg: null };
    const { rerender } = render(<DelegationCard delegation={initial} onClick={onClick} />);
    expect(screen.getByText('R')).toBeVisible();

    rerender(<DelegationCard delegation={{ ...initial, iconSvg: iconSource }} onClick={onClick} />);
    expect(screen.getByAltText('')).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(iconSource)}`);
    rerender(<DelegationCard delegation={{ ...initial, iconSvg: replacementSource }} onClick={onClick} />);
    expect(screen.getByAltText('')).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacementSource)}`);
    rerender(<DelegationCard delegation={initial} onClick={onClick} />);
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    expect(screen.getByText('R')).toBeVisible();
  });

  it('never falls back to remote logos during loading, failure, recovery or removal and keeps revoke usable', () => {
    const onClick = vi.fn();
    const onRevoke = vi.fn();
    const delegation = {
      ...mockDelegation,
      cimd_metadata: { logo_uri: 'https://client.example.com/untrusted.png' },
    };
    const view = (iconSvg?: string | null) => <DelegationCard delegation={{ ...delegation, iconSvg }} onClick={onClick} onRevoke={onRevoke} />;
    const { container, rerender } = render(view(iconSource));
    const revoke = screen.getByRole('button', { name: 'Revoke access for Research Assistant' });
    const assertIdentity = () => {
      expect(screen.getByRole('heading', { name: 'Research Assistant' })).toBeVisible();
      expect(container.querySelector('img[src^="https:"]')).toBeNull();
      expect(screen.getByRole('button', { name: 'Revoke access for Research Assistant' })).toBe(revoke);
      fireEvent.click(revoke);
      expect(onRevoke).toHaveBeenLastCalledWith('agent-abc');
      expect(onClick).not.toHaveBeenCalled();
    };
    const first = screen.getByAltText('');
    expect(first).not.toBeVisible();
    expect(screen.getByText('R')).toBeVisible();
    assertIdentity();
    fireEvent.error(first);
    expect(screen.getByText('R')).toBeVisible();
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    assertIdentity();
    rerender(view(iconSource));
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    rerender(view(replacementSource));
    const next = screen.getByAltText('');
    expect(next).not.toBe(first);
    expect(next).not.toBeVisible();
    expect(screen.getByText('R')).toBeVisible();
    assertIdentity();
    fireEvent.load(next);
    expect(next).toBeVisible();
    expect(screen.queryByText('R')).not.toBeInTheDocument();
    assertIdentity();
    for (const absent of [null, undefined]) {
      rerender(view(absent));
      expect(screen.queryByAltText('')).not.toBeInTheDocument();
      expect(screen.getByText('R')).toBeVisible();
      assertIdentity();
    }
  });

  it('isolates a failed and replaced icon from a peer card sharing the original source', () => {
    const onClick = vi.fn();
    const peer = { ...mockDelegation, agentId: 'peer', displayName: 'Peer Agent', iconSvg: iconSource };
    const cards = (iconSvg: string) => <>
      <section aria-label="Research card"><DelegationCard delegation={{ ...mockDelegation, iconSvg }} onClick={onClick} /></section>
      <section aria-label="Peer card"><DelegationCard delegation={peer} onClick={onClick} /></section>
    </>;
    const { rerender } = render(cards(iconSource));
    const research = within(screen.getByRole('region', { name: 'Research card' }));
    const other = within(screen.getByRole('region', { name: 'Peer card' }));
    const peerImage = other.getByAltText('');
    fireEvent.load(peerImage);
    fireEvent.error(research.getByAltText(''));
    expect(research.getByText('R')).toBeVisible();
    expect(peerImage).toBeVisible();

    rerender(cards(replacementSource));
    const replacement = research.getByAltText('');
    expect(replacement).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacementSource)}`);
    fireEvent.load(replacement);
    expect(replacement).toBeVisible();
    expect(other.getByAltText('')).toBe(peerImage);
    expect(peerImage).toBeVisible();
    expect(other.getByRole('heading', { name: 'Peer Agent' })).toBeVisible();
  });
});
