import { LocalStorageProvider } from '@openfeature/localstorage-provider';
import {
  OpenFeature,
  OpenFeatureProvider,
  OpenFeatureTestProvider,
} from '@openfeature/react-sdk';
import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { usePreviewFlag } from '@hooks/usePreviewFlag';
import { PreviewFlagsProvider } from './PreviewFlagsProvider';

const KEY = 'feature.activity';

function Caller({ name }: { name: string }) {
  return <p>{`${name}: ${usePreviewFlag('activity')}`}</p>;
}

const testTree = (flags: Record<string, boolean>, callers: string[]) => (
  <OpenFeatureTestProvider flagValueMap={flags}>
    <PreviewFlagsProvider>
      {callers.map((name) => (
        <Caller key={name} name={name} />
      ))}
    </PreviewFlagsProvider>
  </OpenFeatureTestProvider>
);

const productionTree = (callers: string[]) => (
  <OpenFeatureProvider>
    <PreviewFlagsProvider>
      {callers.map((name) => (
        <Caller key={name} name={name} />
      ))}
    </PreviewFlagsProvider>
  </OpenFeatureProvider>
);

describe('PreviewFlagsProvider', () => {
  it('is off when no provider knows the flag', () => {
    render(testTree({}, ['link']));
    expect(screen.getByText('link: false')).toBeInTheDocument();
  });

  it('gives every caller the same value', () => {
    render(testTree({ activity: true }, ['link', 'route']));
    expect(screen.getByText('link: true')).toBeInTheDocument();
    expect(screen.getByText('route: true')).toBeInTheDocument();
  });

  it('keeps the value when a caller mounts again', () => {
    const { rerender } = render(testTree({ activity: true }, ['link']));
    rerender(testTree({ activity: true }, []));
    expect(screen.queryByText(/link/)).not.toBeInTheDocument();
    rerender(testTree({ activity: true }, ['link']));
    expect(screen.getByText('link: true')).toBeInTheDocument();
  });

  describe('with the localStorage provider', () => {
    let provider: LocalStorageProvider;

    beforeEach(() => {
      localStorage.clear();
      provider = new LocalStorageProvider({ prefix: 'feature.' });
      OpenFeature.setProvider(provider);
    });

    afterEach(async () => {
      localStorage.clear();
      await OpenFeature.clearProviders();
    });

    it.each([
      [true, 'true', undefined],
      [false, null, true],
    ])(
      'keeps %s for the lifetime of the document',
      (value, stored, changed) => {
        if (stored !== null) localStorage.setItem(KEY, stored);
        const { rerender } = render(productionTree(['link']));
        expect(screen.getByText(`link: ${value}`)).toBeInTheDocument();

        act(() => provider.setFlags({ activity: changed }));
        rerender(productionTree(['link', 'route']));

        expect(screen.getByText(`link: ${value}`)).toBeInTheDocument();
        expect(screen.getByText(`route: ${value}`)).toBeInTheDocument();
      },
    );

    it('gives a new document the new value', () => {
      const first = render(productionTree(['link']));
      expect(screen.getByText('link: false')).toBeInTheDocument();
      first.unmount();

      localStorage.setItem(KEY, 'true');
      render(productionTree(['link']));
      expect(screen.getByText('link: true')).toBeInTheDocument();
    });
  });
});
