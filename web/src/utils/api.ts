import { isApiError } from '@services/api/client';

export function extractApiError(err: unknown, fallback: string): string {
  if (err instanceof Error) return err.message;
  if (isApiError(err) && err.message) return err.message;
  return fallback;
}
