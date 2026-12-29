import { AxiosError, type InternalAxiosRequestConfig } from 'axios';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActivityPage } from '../../types/activity';
import { activityApi } from './activity';
import { apiCache } from './cache';
import { apiClient } from './client';

const page: ActivityPage = {
  data: [
    {
      id: '01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f',
      event: 'consent.grant.revoked',
      occurred_at: '2026-12-02T10:15:00.123456Z',
      attributes: {},
    },
  ],
  next_cursor: 'AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng',
};

/** The adapter replaces the network only, so the interceptor of the client runs. */
describe('activityApi.list', () => {
  const originalAdapter = apiClient.defaults.adapter;
  const adapter = vi.fn();

  const answer = (status: number, data: unknown) => {
    adapter.mockImplementation(async (config: InternalAxiosRequestConfig) => {
      const response = { data, status, statusText: '', headers: {}, config };
      if (status >= 400) {
        throw new AxiosError('failed', undefined, config, null, response);
      }
      return response;
    });
  };

  const sentUrl = () =>
    new URL(
      apiClient.getUri(adapter.mock.calls[0][0]),
      'https://broker.example.com',
    );

  beforeEach(() => {
    adapter.mockReset();
    apiClient.defaults.adapter = adapter;
    vi.spyOn(console, 'warn').mockImplementation(() => {});
  });

  afterEach(() => {
    apiClient.defaults.adapter = originalAdapter;
    vi.restoreAllMocks();
  });

  it('asks for the newest 25 entries and nothing else', async () => {
    answer(200, page);

    await expect(activityApi.list()).resolves.toEqual(page);

    expect(adapter).toHaveBeenCalledOnce();
    expect(adapter.mock.calls[0][0].method).toBe('get');
    expect(sentUrl().pathname).toBe('/api/me/activity');
    expect([...sentUrl().searchParams]).toEqual([['limit', '25']]);
  });

  it.each(['AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng', 'a+b/c==', 'x&limit=1#y'])(
    'sends the cursor %s as received',
    async (cursor) => {
      answer(200, page);
      await activityApi.list({ cursor });
      expect([...sentUrl().searchParams]).toEqual([
        ['limit', '25'],
        ['cursor', cursor],
      ]);
    },
  );

  it('gives the abort signal to the request', async () => {
    answer(200, page);
    const { signal } = new AbortController();
    await activityApi.list({ signal });
    expect(adapter.mock.calls[0][0].signal).toBe(signal);
  });

  it('does not use the response cache', async () => {
    const get = vi.spyOn(apiCache, 'get');
    const set = vi.spyOn(apiCache, 'set');
    answer(200, page);
    await activityApi.list();
    await activityApi.list();
    expect(adapter).toHaveBeenCalledTimes(2);
    expect(get).not.toHaveBeenCalled();
    expect(set).not.toHaveBeenCalled();
  });

  it.each([401, 404, 500])('rejects with the status %i', async (status) => {
    answer(status, { error: 'code', message: 'detail' });
    await expect(activityApi.list()).rejects.toMatchObject({ status });
  });

  it('rejects with the status 0 without a response', async () => {
    adapter.mockImplementation(async (config: InternalAxiosRequestConfig) => {
      throw new AxiosError('Network Error', 'ERR_NETWORK', config);
    });
    await expect(activityApi.list()).rejects.toMatchObject({ status: 0 });
  });

  it('rejects for a 400', async () => {
    answer(400, { error: 'invalid_request', message: 'detail' });
    await expect(activityApi.list()).rejects.toBeDefined();
  });
});
