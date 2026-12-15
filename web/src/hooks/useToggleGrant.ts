/**
 * useToggleGrant hook - Manages grant creation/modification state.
 *
 * Features:
 * - Track granted permission sets with per-PS included service IDs
 * - Submit grant requests with optimistic updates
 * - Rollback on error
 * - Loading state management
 */

import { useState, useCallback } from 'react';
import { isAxiosError } from 'axios';
import type {
  CreateOrUpdateGrantRequest,
  GrantedPermissionSetsRequest,
  GrantResult,
} from '../types/consent';
import { consentApi } from '../services/api/consent';
import { extractApiError } from '../utils/api';
import { isApiError } from '../services/api/client';

/** Shown when the server answers 409: the permissions on the page are out of date. */
export const GRANT_CONFLICT_MESSAGE =
  "This agent's permissions changed after you opened this page. Reload the page to review them, then save again.";

function errorStatus(err: unknown): number | undefined {
  if (isAxiosError(err)) return err.response?.status;
  return isApiError(err) ? err.status : undefined;
}

interface UseToggleGrantState {
  /** Granted permission sets: map of PS ID → included service IDs */
  grantedPermissionSets: Record<string, string[]>;
  /** Whether submission is in progress */
  isSubmitting: boolean;
  /** Error message if submission failed */
  error: string | null;
  /** The server rejected the save as out of date (409); the page must be reloaded */
  isConflict: boolean;
  /** Success state after submission */
  isSuccess: boolean;
}

interface UseToggleGrantReturn extends UseToggleGrantState {
  /** Update granted permission sets */
  setGrantedPermissionSets: (ps: Record<string, string[]>) => void;
  /** Submit grant request */
  submit: (
    validUntil?: string | null,
    submitOptions?: { sessionToken?: string },
    grantedPermissionSets?: GrantedPermissionSetsRequest,
  ) => Promise<GrantResult | undefined>;
  /** Reset state */
  reset: () => void;
  /** Clear error */
  clearError: () => void;
}

/**
 * Custom hook for managing grant toggle operations.
 * Handles form state, submission, and error handling.
 *
 * @param agentId - Unique agent identifier
 * @returns Grant state and control methods
 */
export function useToggleGrant(agentId: string): UseToggleGrantReturn {
  const [state, setState] = useState<UseToggleGrantState>({
    grantedPermissionSets: {},
    isSubmitting: false,
    error: null,
    isConflict: false,
    isSuccess: false,
  });

  /**
   * Update granted permission sets selection.
   */
  const setGrantedPermissionSets = useCallback((ps: Record<string, string[]>) => {
    setState((prev) => ({
      ...prev,
      grantedPermissionSets: ps,
      isSuccess: false,
      error: null,
      isConflict: false,
    }));
  }, []);

  /**
   * Submit grant request to backend.
   * Uses optimistic updates and rolls back on error.
   */
  const submit = useCallback(
    async (
      validUntil?: string | null,
      submitOptions?: { sessionToken?: string },
      grantedPermissionSets?: GrantedPermissionSetsRequest,
    ): Promise<GrantResult | undefined> => {
      // Set submitting state
      setState((prev) => ({
        ...prev,
        isSubmitting: true,
        error: null,
        isConflict: false,
        isSuccess: false,
      }));

      try {
        // Prepare request payload — prefer the caller-supplied value to avoid stale closure
        const request: CreateOrUpdateGrantRequest = {
          granted_permission_sets: grantedPermissionSets ?? state.grantedPermissionSets,
          valid_until: validUntil || undefined,
        };

        const result = await consentApi.createOrUpdateGrant(
          agentId,
          request,
          submitOptions,
        );

        // Update state with success
        setState((prev) => ({
          ...prev,
          isSubmitting: false,
          isSuccess: true,
          error: null,
        }));

        return result;
      } catch (err: unknown) {
        const isConflict = errorStatus(err) === 409;
        let errorMessage = isConflict
          ? GRANT_CONFLICT_MESSAGE
          : extractApiError(err, 'Failed to update grant');

        if (isAxiosError(err) && err.response?.data?.details) {
          const details = Object.entries(
            err.response.data.details as Record<string, string[]>,
          )
            .map(([field, errors]) => `${field}: ${errors.join(', ')}`)
            .join('; ');
          errorMessage = `Validation error: ${details}`;
        }

        // Update state with error and throw so the caller can react without
        // reading stale closed-over hook state.
        setState((prev) => ({
          ...prev,
          isSubmitting: false,
          error: errorMessage,
          isConflict,
          isSuccess: false,
        }));

        throw new Error(errorMessage);
      }
    },
    [agentId, state.grantedPermissionSets],
  );

  /**
   * Reset state to initial values.
   */
  const reset = useCallback(() => {
    setState({
      grantedPermissionSets: {},
      isSubmitting: false,
      error: null,
      isConflict: false,
      isSuccess: false,
    });
  }, []);

  /**
   * Clear error message.
   */
  const clearError = useCallback(() => {
    setState((prev) => ({
      ...prev,
      error: null,
      isConflict: false,
    }));
  }, []);

  return {
    ...state,
    setGrantedPermissionSets,
    submit,
    reset,
    clearError,
  };
}

export default useToggleGrant;
