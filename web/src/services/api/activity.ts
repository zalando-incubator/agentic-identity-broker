import type { ActivityPage } from '../../types/activity';
import { apiClient } from './client';

/** Number of entries that one request asks for. */
export const ACTIVITY_PAGE_SIZE = 25;

export const activityApi = {
  /**
   * Reads one page of the signed-in user's activity, newest first. The result is for one user and
   * one moment, so it never enters the response cache.
   *
   * @throws {ApiError} if the request fails; a `400` rejects without a status
   */
  async list(options?: {
    cursor?: string;
    signal?: AbortSignal;
  }): Promise<ActivityPage> {
    const response = await apiClient.get<ActivityPage>('/me/activity', {
      params: { limit: ACTIVITY_PAGE_SIZE, cursor: options?.cursor },
      signal: options?.signal,
    });
    return response.data;
  },
};
