import { describe, it, expect } from 'vitest';
import { extractApiError } from './api';

describe('extractApiError', () => {
  it('returns the message of an ApiError', () => {
    const err = { status: 400, code: 'bad_request', message: 'Not valid' };
    expect(extractApiError(err, 'fallback')).toBe('Not valid');
  });

  it('returns fallback when the ApiError message is empty', () => {
    const err = { status: 500, code: 'SERVER_ERROR', message: '' };
    expect(extractApiError(err, 'default error')).toBe('default error');
  });

  it('returns err.message for plain Error', () => {
    const err = new Error('something broke');
    expect(extractApiError(err, 'fallback')).toBe('something broke');
  });

  it('returns fallback for unrecognized value', () => {
    expect(extractApiError('not an error', 'fallback')).toBe('fallback');
    expect(extractApiError(null, 'fallback')).toBe('fallback');
    expect(extractApiError(42, 'fallback')).toBe('fallback');
  });
});
