import { renderHook, waitFor } from '@testing-library/react';
import { AxiosError, AxiosHeaders } from 'axios';
import { afterEach, describe, expect, it } from 'vitest';
import { apiClient } from '../services/api/client';
import { useAgentGrants } from './useAgentGrants';

const originalAdapter = apiClient.defaults.adapter;

afterEach(() => {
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
