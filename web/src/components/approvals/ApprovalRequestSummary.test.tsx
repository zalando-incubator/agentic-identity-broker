import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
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

  it('retains the Agent ID identity when the Agent lookup supplies no display name or icon', () => {
    render(<ApprovalRequestSummary approval={{ ...approval, agent_display_name: undefined }} />);

    expect(screen.getByText('agent-1')).toBeVisible();
    expect(screen.getByText('A').parentElement).toHaveClass('w-8', 'h-8', 'rounded-md');
    expect(screen.queryByAltText('')).not.toBeInTheDocument();
  });
});
