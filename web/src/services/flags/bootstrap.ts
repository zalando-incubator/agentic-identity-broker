import { LocalStorageProvider } from '@openfeature/localstorage-provider';
import {
  OpenFeature,
  StandardResolutionReasons,
  type JsonValue,
  type Provider,
} from '@openfeature/web-sdk';
import { readFeatureParameters } from './featureParameter';
import { PREVIEW_FLAGS } from './previewFlags';

const STORED_KEY_PREFIX = 'feature.';

function fragmentOf(href: string): string {
  const index = href.indexOf('#');
  return index === -1 ? '' : href.slice(index);
}

function failClosedFor(
  provider: LocalStorageProvider,
  failedFlags: ReadonlySet<string>,
): Provider {
  if (failedFlags.size === 0) return provider;
  return {
    metadata: provider.metadata,
    runsOn: provider.runsOn,
    events: provider.events,
    hooks: provider.hooks,
    resolveBooleanEvaluation(flagKey: string) {
      if (failedFlags.has(flagKey)) {
        return { value: false, reason: StandardResolutionReasons.ERROR };
      }
      return provider.resolveBooleanEvaluation(flagKey);
    },
    resolveStringEvaluation: (flagKey: string) =>
      provider.resolveStringEvaluation(flagKey),
    resolveNumberEvaluation: (flagKey: string) =>
      provider.resolveNumberEvaluation(flagKey),
    resolveObjectEvaluation: <U extends JsonValue>(flagKey: string) =>
      provider.resolveObjectEvaluation<U>(flagKey),
  };
}

/**
 * Applies the feature parameter of the address to the stored choice, removes it from the address,
 * and registers the flag provider. Never throws: without storage every Preview Flag is off.
 */
export function startPreviewFlags(): void {
  const provider = new LocalStorageProvider({ prefix: STORED_KEY_PREFIX });
  const { origin, pathname, search, href } = window.location;
  const parameters = readFeatureParameters(search);
  const failedFlags = new Set<string>();

  for (const flag of PREVIEW_FLAGS) {
    const value = parameters.switches[flag];
    if (value === undefined) continue;
    try {
      provider.setFlags({ [flag]: value || undefined });
    } catch {
      failedFlags.add(flag);
    }
  }

  if (parameters.search !== search) {
    // Without the origin, a path that starts with "//" names another host.
    window.history.replaceState(
      window.history.state,
      '',
      origin + pathname + parameters.search + fragmentOf(href),
    );
  }

  OpenFeature.setProvider(failClosedFor(provider, failedFlags));
}
