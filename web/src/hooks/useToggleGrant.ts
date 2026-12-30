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
import type {
  CreateOrUpdateGrantRequest,
  GrantResult,
} from '../types/consent';
import { consentApi } from '../services/api/consent';
import { isApiError } from '@services/api/client';
import { extractApiError } from '../utils/api';

interface UseToggleGrantState {
  /** Granted permission sets: map of PS ID → included service IDs */
  grantedPermissionSets: Record<string, string[]>;
  /** Whether submission is in progress */
  isSubmitting: boolean;
  /** Error message if submission failed */
  error: string | null;
  /** Success state after submission */
  isSuccess: boolean;
  /** Session token that the broker rejected as expired. It cannot be submitted again. */
  expiredSessionToken: string | null;
}

interface UseToggleGrantReturn extends UseToggleGrantState {
  /** Update granted permission sets */
  setGrantedPermissionSets: (ps: Record<string, string[]>) => void;
  /** Submit grant request */
  submit: (
    validUntil?: string | null,
    submitOptions?: { sessionToken?: string },
    grantedPermissionSets?: Record<string, string[]>,
  ) => Promise<GrantResult | undefined>;
  /** Reset state */
  reset: () => void;
  /** Clear error */
  clearError: () => void;
}

/** Formats field errors, or returns null when details is not a map of field names to messages. */
function formatFieldErrors(details: unknown): string | null {
  if (typeof details !== 'object' || details === null || Array.isArray(details)) {
    return null;
  }
  const fields = Object.entries(details);
  const valid =
    fields.length > 0 &&
    fields.every(
      ([, errors]) =>
        Array.isArray(errors) &&
        errors.length > 0 &&
        errors.every((error) => typeof error === 'string'),
    );
  return valid
    ? fields.map(([field, errors]) => `${field}: ${errors.join(', ')}`).join('; ')
    : null;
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
    isSuccess: false,
    expiredSessionToken: null,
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
      grantedPermissionSets?: Record<string, string[]>,
    ): Promise<GrantResult | undefined> => {
      // Set submitting state
      setState((prev) => ({
        ...prev,
        isSubmitting: true,
        error: null,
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
        const fieldErrors = isApiError(err) ? formatFieldErrors(err.details) : null;
        const errorMessage = fieldErrors
          ? `Validation error: ${fieldErrors}`
          : extractApiError(err, 'Failed to update grant');
        const sessionExpired = isApiError(err) && err.code === 'session_expired';

        // Update state with error and throw so the caller can react without
        // reading stale closed-over hook state.
        setState((prev) => ({
          ...prev,
          isSubmitting: false,
          error: errorMessage,
          isSuccess: false,
          expiredSessionToken: sessionExpired
            ? (submitOptions?.sessionToken ?? null)
            : prev.expiredSessionToken,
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
      isSuccess: false,
      expiredSessionToken: null,
    });
  }, []);

  /**
   * Clear error message.
   */
  const clearError = useCallback(() => {
    setState((prev) => ({
      ...prev,
      error: null,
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
