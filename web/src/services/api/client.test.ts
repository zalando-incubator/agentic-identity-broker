import { AxiosHeaders, type AxiosAdapter } from 'axios';
import { afterEach, describe, expect, it } from 'vitest';
import { apiClient, isApiError } from './client';

const originalAdapter = apiClient.defaults.adapter;

afterEach(() => {
  apiClient.defaults.adapter = originalAdapter;
});

function mockErrorResponse(status: number, data: unknown, statusText = 'Error'): AxiosAdapter {
  return async (config) => {
    const response = {
      data,
      status,
      statusText,
      headers: new AxiosHeaders(),
      config,
    };
    const err = Object.assign(new Error(`Request failed with status code ${status}`), {
      config,
      response,
      isAxiosError: true,
    });
    throw err;
  };
}

describe('apiClient', () => {
  it('should be configured with /api base URL', () => {
    expect(apiClient.defaults.baseURL).toBe('/api');
  });

  it('should have 30s timeout', () => {
    expect(apiClient.defaults.timeout).toBe(30000);
  });

  it.each([
    {
      status: 400,
      data: { error: 'bad_request', message: 'approval ID must be a valid UUID' },
      wantCode: 'bad_request',
      wantMessage: 'approval ID must be a valid UUID',
    },
    {
      status: 422,
      data: { error: 'invalid_pattern', message: 'pattern does not match' },
      wantCode: 'invalid_pattern',
      wantMessage: 'pattern does not match',
    },
    {
      status: 429,
      data: { error: 'rate_limited', message: 'too many requests', retry_after: 5 },
      wantCode: 'rate_limited',
      wantMessage: 'too many requests',
    },
  ])(
    'preserves HTTP status and normalizes $status broker error bodies',
    async ({ status, data, wantCode, wantMessage }) => {
      apiClient.defaults.adapter = mockErrorResponse(status, data);

      const err: unknown = await apiClient.get('/approvals/test').catch((e: unknown) => e);

      expect(isApiError(err)).toBe(true);
      expect(err).toMatchObject({
        status,
        code: wantCode,
        message: wantMessage,
        error: wantCode,
      });
      if ('retry_after' in data) {
        expect(err).toMatchObject({ retry_after: 5 });
      }
    },
  );

  it('keeps an existing code and overrides a conflicting status in the body', async () => {
    apiClient.defaults.adapter = mockErrorResponse(400, {
      status: 200,
      code: 'INVALID_REQUEST',
      message: 'bad payload',
      details: { field: ['required'] },
    });

    const err: unknown = await apiClient.post('/consent/agents/a/grants', {}).catch((e: unknown) => e);

    expect(isApiError(err)).toBe(true);
    expect(err).toMatchObject({
      status: 400,
      code: 'INVALID_REQUEST',
      message: 'bad payload',
      details: { field: ['required'] },
    });
  });

  it('normalizes an empty JSON object error body with fallback code and message', async () => {
    apiClient.defaults.adapter = mockErrorResponse(429, {});

    const err: unknown = await apiClient.get('/approvals/test').catch((e: unknown) => e);

    expect(isApiError(err)).toBe(true);
    expect(err).toMatchObject({
      status: 429,
      code: 'HTTP_ERROR',
      message: 'Request failed with status code 429',
    });
  });

  it('routes JSON array error bodies through the generic fallback', async () => {
    apiClient.defaults.adapter = mockErrorResponse(400, ['invalid input']);

    const err: unknown = await apiClient.get('/approvals/test').catch((e: unknown) => e);

    expect(isApiError(err)).toBe(true);
    expect(err).toMatchObject({
      status: 400,
      code: 'UNKNOWN_ERROR',
    });
    expect(err).not.toHaveProperty('0');
  });

  it('maps error_description when message is absent', async () => {
    apiClient.defaults.adapter = mockErrorResponse(400, {
      error: 'invalid_grant',
      error_description: 'grant has expired',
    });

    const err: unknown = await apiClient.get('/approvals/test').catch((e: unknown) => e);

    expect(isApiError(err)).toBe(true);
    expect(err).toMatchObject({
      status: 400,
      code: 'invalid_grant',
      message: 'grant has expired',
      error: 'invalid_grant',
      error_description: 'grant has expired',
    });
  });
});

describe('isApiError', () => {
  it('returns true for valid ApiError objects', () => {
    expect(isApiError({ status: 404, code: 'NOT_FOUND', message: 'not found' })).toBe(true);
  });

  it('returns false for non-ApiError values', () => {
    expect(isApiError(null)).toBe(false);
    expect(isApiError('string')).toBe(false);
    expect(isApiError({ status: 404 })).toBe(false);
  });
});
