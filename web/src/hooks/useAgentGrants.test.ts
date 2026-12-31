import { act, renderHook, waitFor } from '@testing-library/react';
import { AxiosError, AxiosHeaders } from 'axios';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiClient } from '@services/api/client';
import { consentApi } from '@services/api/consent';
import type { AgentDetail } from '../types/consent';
import { useAgentGrants } from './useAgentGrants';

const originalAdapter = apiClient.defaults.adapter;

afterEach(() => {
  vi.restoreAllMocks();
  apiClient.defaults.adapter = originalAdapter;
});

function respondWithError(status: number, data: unknown): void {
  apiClient.defaults.adapter = async (config) => {
    throw new AxiosError(`Request failed with status code ${status}`, undefined, config, null, {
      status,
      data,
      statusText: '',
      headers: new AxiosHeaders(),
      config,
    });
  };
}

// These tests replace only the HTTP adapter, so they cover the client interceptor and the hook together.
describe('useAgentGrants errors', () => {
  it('reports an expired authorization session', async () => {
    respondWithError(400, { error: 'session_expired', message: 'authorization session has expired' });

    const { result } = renderHook(() => useAgentGrants('agent-1', { sessionToken: 'expired' }));
    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.sessionExpired).toBe(true);
    expect(result.current.error).toBeNull();
  });

  it('shows the broker message for another 400 response', async () => {
    respondWithError(400, { error: 'invalid_token', message: 'authorization session token is invalid' });

    const { result } = renderHook(() => useAgentGrants('agent-1', { sessionToken: 'invalid' }));
    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.sessionExpired).toBe(false);
    expect(result.current.error).toBe('authorization session token is invalid');
  });

  it('reports an unknown agent', async () => {
    respondWithError(404, { error: 'not found', message: 'agent not found' });

    const { result } = renderHook(() => useAgentGrants('agent-1'));
    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.error).toBe('Agent not found');
  });
});

describe('useAgentGrants superseded requests', () => {
  type Detail = Awaited<ReturnType<typeof consentApi.getAgentDetail>>;
  interface PendingDetail {
    agentId: string;
    resolve: (detail: Detail) => void;
    reject: (reason: unknown) => void;
  }

  function detail(agentId: string, displayName = agentId): Detail {
    return { agent: { agentId, displayName } as AgentDetail, services: [] };
  }

  function holdDetails(): PendingDetail[] {
    const pending: PendingDetail[] = [];
    vi.spyOn(consentApi, 'getAgentGrants').mockResolvedValue(null);
    vi.spyOn(consentApi, 'getAgentDetail').mockImplementation(
      (agentId) =>
        new Promise<Detail>((resolve, reject) => {
          pending.push({ agentId, resolve, reject });
        }),
    );
    return pending;
  }

  function renderAgent() {
    return renderHook(({ agentId }) => useAgentGrants(agentId, { sessionToken: 'token' }), {
      initialProps: { agentId: 'agent-a' },
    });
  }

  it.each([
    [
      'an expired session',
      (request: PendingDetail) => request.reject({ status: 400, code: 'session_expired', message: 'expired' }),
    ],
    [
      'another error',
      (request: PendingDetail) => request.reject({ status: 500, code: 'server_error', message: 'failed' }),
    ],
    ['a success', (request: PendingDetail) => request.resolve(detail('agent-a'))],
  ])('ignores %s that arrives late for the previous agent', async (_, settle) => {
    const pending = holdDetails();
    const { result, rerender } = renderAgent();
    rerender({ agentId: 'agent-b' });
    await act(async () => pending[1].resolve(detail('agent-b')));
    await act(async () => settle(pending[0]));

    expect(result.current.agent?.agentId).toBe('agent-b');
    expect(result.current.sessionExpired).toBe(false);
    expect(result.current.error).toBeNull();
    expect(result.current.loading).toBe(false);
  });

  it('ignores a refetch that the previous agent starts after the change', async () => {
    const pending = holdDetails();
    const { result, rerender } = renderAgent();
    await act(async () => pending[0].resolve(detail('agent-a')));
    const previousRefetch = result.current.refetch;
    rerender({ agentId: 'agent-b' });
    await act(async () => pending[1].resolve(detail('agent-b')));

    act(() => {
      void previousRefetch();
    });

    expect(pending.map((request) => request.agentId)).toEqual(['agent-a', 'agent-b']);
    expect(result.current.agent?.agentId).toBe('agent-b');
    expect(result.current.loading).toBe(false);
  });

  it('keeps the result of the latest refetch', async () => {
    const pending = holdDetails();
    const { result } = renderAgent();
    await act(async () => pending[0].resolve(detail('agent-a', 'initial')));
    act(() => {
      void result.current.refetch();
      void result.current.refetch();
    });
    await act(async () => pending[2].resolve(detail('agent-a', 'latest')));
    await act(async () => pending[1].resolve(detail('agent-a', 'older')));

    expect(result.current.agent?.displayName).toBe('latest');
  });
});
