import { describe, expect, it, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { approvalApi } from '@services/api/approvals';
import { consentApi } from '@services/api/consent';
import { ApprovalPage } from './ApprovalPage';
import type { ToolApprovalSingleDetail } from '../types/approval';

vi.mock('@services/api/approvals', () => ({
  approvalApi: {
    getApproval: vi.fn(),
    approveApproval: vi.fn(),
    denyApproval: vi.fn(),
    previewApprovalScope: vi.fn(),
  },
}));

vi.mock('@services/api/consent', () => ({
  consentApi: {
    getUserInfo: vi.fn(),
    getAgentDelegations: vi.fn(),
  },
}));

const pendingApproval = {
  id: 'approval-1',
  principal: 'user@example.com',
  agent_id: 'agent-1',
  agent_display_name: 'Research Assistant',
  tool_name: 'read_file',
  arguments: { path: '/tmp/example' },
  tool_pattern: 'read_file',
  params_pattern: { path: '/tmp/example' },
  pattern_preview: 'read_file(path=/tmp/example)',
  status: 'pending',
  approval_url: 'https://broker.example.com/approvals/approval-1',
  created_at: '2026-03-29T00:00:00Z',
  expires_at: '2026-03-29T00:10:00Z',
} satisfies ToolApprovalSingleDetail;

describe('ApprovalPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(consentApi.getUserInfo).mockResolvedValue({
      principal: 'user@example.com',
      displayName: 'User',
    });
    vi.mocked(consentApi.getAgentDelegations).mockResolvedValue([]);
  });

  it('keeps the review form open after a 400 approval rejection and allows retry', async () => {
    const user = userEvent.setup();
    vi.mocked(approvalApi.getApproval).mockResolvedValue(pendingApproval);
    vi.mocked(approvalApi.approveApproval)
      .mockRejectedValueOnce({
        status: 400,
        code: 'invalid_request',
        message: 'params_pattern must be an object',
      })
      .mockResolvedValueOnce({
        id: 'approval-1',
        status: 'approved',
        persistence: 'once',
        approved_at: '2026-03-29T00:01:00Z',
      });

    render(
      <MemoryRouter initialEntries={['/approvals/approval-1']}>
        <Routes>
          <Route path="/approvals/:id" element={<ApprovalPage />} />
        </Routes>
      </MemoryRouter>,
    );

    const approveButton = await screen.findByRole('button', { name: /^approve$/i });
    await user.click(approveButton);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Invalid Request');
    expect(alert).toHaveTextContent('params_pattern must be an object');
    expect(screen.queryByRole('button', { name: /try again/i })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^approve$/i })).toBeEnabled();

    await user.click(screen.getByRole('button', { name: /^approve$/i }));

    expect(await screen.findByText(/decision recorded/i)).toBeInTheDocument();
    expect(approvalApi.approveApproval).toHaveBeenCalledTimes(2);
  });

  it('replaces a previous approval with the full-page error when navigating to a malformed ID', async () => {
    const user = userEvent.setup();
    vi.mocked(approvalApi.getApproval)
      .mockResolvedValueOnce(pendingApproval)
      .mockRejectedValueOnce({
        status: 400,
        code: 'invalid_request',
        message: 'approval ID must be a valid UUID',
      });

    render(
      <MemoryRouter initialEntries={['/approvals/approval-1']}>
        <Link to="/approvals/not-a-uuid">Go to malformed approval</Link>
        <Routes>
          <Route path="/approvals/:id" element={<ApprovalPage />} />
        </Routes>
      </MemoryRouter>,
    );

    expect(await screen.findByRole('button', { name: /^approve$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'read_file' })).toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: 'Go to malformed approval' }));

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('Invalid Request');
    });
    expect(screen.getByRole('alert')).toHaveTextContent('approval ID must be a valid UUID');
    expect(screen.queryByRole('button', { name: /^approve$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^deny$/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'read_file' })).not.toBeInTheDocument();
  });
});
