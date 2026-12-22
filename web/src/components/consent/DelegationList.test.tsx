import { describe, it, expect, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { DelegationList } from './DelegationList';
import type { AgentDelegation } from '../../types/consent';

describe('DelegationList', () => {
  const firstIcon = '<svg xmlns="http://www.w3.org/2000/svg"><rect width="8" height="8"/></svg>';
  const replacementIcon = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';
  const peerIcon = '<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h4v4z"/></svg>';

  const baseDelegations: AgentDelegation[] = [
    {
      agentId: 'agent-1',
      displayName: 'Alpha Agent',
      iconSvg: firstIcon,
      activeGrantCount: 1,
      lastModifiedAt: '2026-12-08T10:00:00Z',
    },
    {
      agentId: 'agent-2',
      displayName: 'Beta Agent',
      iconSvg: peerIcon,
      activeGrantCount: 1,
      lastModifiedAt: '2026-12-08T10:00:00Z',
    },
  ];

  it('propagates iconSvg replacement and removal when agentId order is unchanged', () => {
    const onDelegationClick = vi.fn();
    const onRevoke = vi.fn();
    const { rerender } = render(
      <DelegationList
        delegations={baseDelegations}
        onDelegationClick={onDelegationClick}
        onRevoke={onRevoke}
      />,
    );

    const initialImages = screen.getAllByAltText('');
    expect(initialImages).toHaveLength(2);
    expect(initialImages[0]).toHaveAttribute(
      'src',
      `data:image/svg+xml;charset=utf-8,${encodeURIComponent(firstIcon)}`,
    );
    expect(initialImages[1]).toHaveAttribute(
      'src',
      `data:image/svg+xml;charset=utf-8,${encodeURIComponent(peerIcon)}`,
    );
    initialImages.forEach((img) => fireEvent.load(img));

    rerender(
      <DelegationList
        delegations={[
          { ...baseDelegations[0], iconSvg: replacementIcon },
          baseDelegations[1],
        ]}
        onDelegationClick={onDelegationClick}
        onRevoke={onRevoke}
      />,
    );

    const replacedImages = screen.getAllByAltText('');
    expect(replacedImages).toHaveLength(2);
    expect(replacedImages[0]).toHaveAttribute(
      'src',
      `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacementIcon)}`,
    );
    expect(replacedImages[1]).toHaveAttribute(
      'src',
      `data:image/svg+xml;charset=utf-8,${encodeURIComponent(peerIcon)}`,
    );
    expect(replacedImages[0]).toHaveAttribute('hidden');
    expect(screen.getByText('A')).toBeInTheDocument();
    fireEvent.load(replacedImages[0]);
    expect(replacedImages[0]).not.toHaveAttribute('hidden');
    expect(screen.queryByText('A')).not.toBeInTheDocument();

    rerender(
      <DelegationList
        delegations={[
          { ...baseDelegations[0], iconSvg: undefined },
          baseDelegations[1],
        ]}
        onDelegationClick={onDelegationClick}
        onRevoke={onRevoke}
      />,
    );

    const remainingImages = screen.getAllByAltText('');
    expect(remainingImages).toHaveLength(1);
    expect(remainingImages[0]).toHaveAttribute(
      'src',
      `data:image/svg+xml;charset=utf-8,${encodeURIComponent(peerIcon)}`,
    );
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.queryByText('B')).not.toBeInTheDocument();
  });
});
