import { act, renderHook, waitFor } from '@testing-library/react';
import { AxiosError, AxiosHeaders, type InternalAxiosRequestConfig } from 'axios';
import { afterEach, describe, expect, it } from 'vitest';
import { apiClient } from '../services/api/client';
import { useApproval } from './useApproval';

const originalAdapter = apiClient.defaults.adapter;

afterEach(() => {
  apiClient.defaults.adapter = originalAdapter;
});

function rejectWith(config: InternalAxiosRequestConfig, status: number, data: unknown): never {
  throw new AxiosError(`Request failed with status code ${status}`, undefined, config, null, {
    status,
    data,
    statusText: '',
    headers: new AxiosHeaders(),
    config,
  });
}

// These tests replace only the HTTP adapter, so they cover the client interceptor and the hook together.
describe('useApproval error codes', () => {
  it.each([
    [400, 'bad_request', 'INVALID_REQUEST'],
    [404, 'not_found', 'NOT_FOUND'],
    [422, 'invalid_pattern', 'INVALID_PATTERN'],
    [429, 'rate_limit_exceeded', 'SERVER_ERROR'],
    [500, 'internal_error', 'SERVER_ERROR'],
  ])('maps a %i response with error %s to %s', async (status, error, wantCode) => {
    apiClient.defaults.adapter = async (config) => rejectWith(config, status, { error, message: 'broker text' });

    const { result } = renderHook(() => useApproval('approval-1'));
    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.errorCode).toBe(wantCode);
  });

  it('maps a request without a response to NETWORK_ERROR', async () => {
    apiClient.defaults.adapter = async (config) => {
      throw new AxiosError('Network Error', AxiosError.ERR_NETWORK, config);
    };

    const { result } = renderHook(() => useApproval('approval-1'));
    await waitFor(() => expect(result.current.loading).toBe(false));

    expect(result.current.errorCode).toBe('NETWORK_ERROR');
  });

  it('keeps the broker message when an approve request is rejected', async () => {
    apiClient.defaults.adapter = async (config) => {
      if (config.method === 'post') {
        rejectWith(config, 400, { error: 'invalid_request', message: 'params_pattern must be an object' });
      }
      return {
        status: 200,
        data: { data: { id: 'approval-1', status: 'pending' } },
        statusText: '',
        headers: new AxiosHeaders(),
        config,
      };
    };

    const { result } = renderHook(() => useApproval('approval-1'));
    await waitFor(() => expect(result.current.loading).toBe(false));
    await act(() => result.current.approve({ persistence: 'once' }));

    expect(result.current.errorCode).toBe('INVALID_REQUEST');
    expect(result.current.errorMessage).toBe('params_pattern must be an object');
    expect(result.current.approval?.status).toBe('pending');
  });
});
