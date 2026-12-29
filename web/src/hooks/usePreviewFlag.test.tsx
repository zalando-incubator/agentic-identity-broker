import { OpenFeatureTestProvider } from '@openfeature/react-sdk';
import { renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';
import { PreviewFlagsProvider } from '@components/flags/PreviewFlagsProvider';
import { usePreviewFlag } from './usePreviewFlag';

const withFlag = (activity: boolean) =>
  function Wrapper({ children }: { children: ReactNode }) {
    return (
      <OpenFeatureTestProvider flagValueMap={{ activity }}>
        <PreviewFlagsProvider>{children}</PreviewFlagsProvider>
      </OpenFeatureTestProvider>
    );
  };

describe('usePreviewFlag', () => {
  it.each([true, false])('returns the value %s of the flag', (value) => {
    const { result } = renderHook(() => usePreviewFlag('activity'), {
      wrapper: withFlag(value),
    });
    expect(result.current).toBe(value);
  });

  it('is off without a provider', () => {
    const { result } = renderHook(() => usePreviewFlag('activity'));
    expect(result.current).toBe(false);
  });
});
