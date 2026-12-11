import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import type { ToolApprovalDetail } from '../../types/approval';
import { ApprovalRequestSummary } from './ApprovalRequestSummary';

const source = '<svg xmlns="http://www.w3.org/2000/svg" width="9000" height="1"><text>Å &amp; 雲</text></svg>';
const approval: ToolApprovalDetail & { agent_icon_svg?: string | null } = {
  id: 'approval-1',
  principal: 'user@example.com',
  agent_id: 'agent-1',
  agent_display_name: 'Research Assistant',
  tool_name: 'read_file',
  arguments: { path: '/reports' },
  tool_pattern: 'read_file',
  params_pattern: {},
  pattern_preview: 'read_file(path=/reports)',
  description: 'Read a report',
  risk_level: 'low',
  status: 'pending',
  approval_url: '/approvals/approval-1',
  created_at: '2026-12-08T10:00:00Z',
  expires_at: '2026-12-08T10:10:00Z',
  agent_session_id: 'session-1',
};

describe('ApprovalRequestSummary Agent artwork', () => {
  it.each([undefined, null])('keeps the sm rounded initial and visible identity for %s', (agent_icon_svg) => {
    const detail = { ...approval, agent_icon_svg };
    render(<ApprovalRequestSummary approval={detail} />);

    expect(screen.getByText('R').parentElement).toHaveClass('w-8', 'h-8', 'rounded-md');
    expect(screen.getByText('Research Assistant')).toBeVisible();
    expect(screen.getByText('Read a report')).toBeVisible();
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });

  it('shows exact decorative encoded artwork without changing request details or focus targets', () => {
    const detail = { ...approval, agent_icon_svg: source };
    const { container } = render(<ApprovalRequestSummary approval={detail} showExpiry showSessionContext />);

    const image = screen.getByAltText('');
    expect(image).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(source)}`);
    expect(image.parentElement).toHaveClass('w-8', 'h-8');
    expect(screen.getByText('R').parentElement).toHaveClass('rounded-md');
    fireEvent.load(image);
    expect(image).toBeVisible();
    expect(image.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(image).toHaveProperty('tabIndex', -1);
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
    expect(screen.getByText('Research Assistant')).toBeVisible();
    expect(screen.getByText('Read a report')).toBeVisible();
    expect(screen.getByRole('heading', { name: 'read_file' })).toBeVisible();
    expect(screen.getByText('/reports')).toBeVisible();
    expect(screen.getByText('session-1')).toBeVisible();
    expect(screen.getByText(/^Expires:/)).toBeVisible();
    expect(container.querySelector('a, button, [tabindex], object, embed, iframe')).toBeNull();
  });

  it.each([undefined, null])('replaces previously rendered artwork with the initial on fresh absence %s', (agent_icon_svg) => {
    const detail = { ...approval, agent_icon_svg: source };
    const { rerender } = render(<ApprovalRequestSummary approval={detail} />);
    fireEvent.load(screen.getByAltText(''));

    const next = { ...approval, agent_icon_svg };
    rerender(<ApprovalRequestSummary approval={next} />);

    expect(screen.queryByAltText('')).not.toBeInTheDocument();
    expect(screen.getByText('R')).toBeVisible();
    expect(screen.getByText('Research Assistant')).toBeVisible();
  });

  it('isolates failed source recovery and removal from a peer and ignores conflicting remote logos in every state', () => {
    const replacement = '<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>';
    const detail = {
      ...approval,
      logoUrl: 'https://legacy.example.com/logo.png',
      cimd_metadata: { logo_uri: 'https://client.example.com/untrusted.png' },
    };
    const view = (agent_icon_svg?: string | null) => <>
      <section aria-label="Request"><ApprovalRequestSummary approval={{ ...detail, agent_icon_svg }} /></section>
      <section aria-label="Peer"><ApprovalRequestSummary approval={{ ...approval, agent_id: 'peer', agent_display_name: 'Peer Agent', agent_icon_svg: source }} /></section>
    </>;
    const { container, rerender } = render(view(source));
    const request = within(screen.getByRole('region', { name: 'Request' }));
    const peer = within(screen.getByRole('region', { name: 'Peer' }));
    const peerImage = peer.getByAltText('');
    fireEvent.load(peerImage);
    const assertIdentity = () => {
      expect(request.getByText('Research Assistant')).toBeVisible();
      expect(request.getByRole('heading', { name: 'read_file' })).toBeVisible();
      expect(request.getByText('/reports')).toBeVisible();
      expect(container.querySelector('img[src^="https:"]')).toBeNull();
      expect(peer.getByAltText('')).toBe(peerImage);
      expect(peerImage).toBeVisible();
      expect(peer.getByText('Peer Agent')).toBeVisible();
    };
    const first = request.getByAltText('');
    expect(first).not.toBeVisible();
    expect(request.getByText('R')).toBeVisible();
    assertIdentity();
    fireEvent.error(first);
    expect(request.queryByAltText('')).not.toBeInTheDocument();
    expect(request.getByText('R')).toBeVisible();
    assertIdentity();
    rerender(view(source));
    expect(request.queryByAltText('')).not.toBeInTheDocument();
    rerender(view(replacement));
    const next = request.getByAltText('');
    expect(next).not.toBe(first);
    expect(next).toHaveAttribute('src', `data:image/svg+xml;charset=utf-8,${encodeURIComponent(replacement)}`);
    expect(next).not.toBeVisible();
    expect(request.getByText('R')).toBeVisible();
    assertIdentity();
    fireEvent.load(next);
    expect(next).toBeVisible();
    expect(request.queryByText('R')).not.toBeInTheDocument();
    assertIdentity();
    for (const absent of [null, undefined]) {
      rerender(view(absent));
      expect(request.queryByAltText('')).not.toBeInTheDocument();
      expect(request.getByText('R')).toBeVisible();
      assertIdentity();
    }
  });

  it('retains the Agent ID identity when the Agent lookup supplies no display name or icon', () => {
    render(<ApprovalRequestSummary approval={{ ...approval, agent_display_name: undefined }} />);

    expect(screen.getByText('agent-1')).toBeVisible();
    expect(screen.getByText('A').parentElement).toHaveClass('w-8', 'h-8', 'rounded-md');
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });
});
