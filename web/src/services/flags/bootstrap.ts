import { LocalStorageProvider } from '@openfeature/localstorage-provider';
import { OpenFeature } from '@openfeature/web-sdk';
import { readFeatureParameters } from './featureParameter';
import { PREVIEW_FLAGS } from './previewFlags';

const STORED_KEY_PREFIX = 'feature.';

/**
 * Applies the feature parameter of the address to the stored choice, removes it from the address,
 * and registers the flag provider. Never throws: without storage every Preview Flag is off.
 */
export function startPreviewFlags(): void {
  const provider = new LocalStorageProvider({ prefix: STORED_KEY_PREFIX });
  const { pathname, search, hash } = window.location;
  const parameters = readFeatureParameters(search);

  for (const flag of PREVIEW_FLAGS) {
    const value = parameters.switches[flag];
    if (value === undefined) continue;
    try {
      provider.setFlags({ [flag]: value || undefined });
    } catch {
      // The browser refuses storage access. The flag stays off (FR-009).
    }
  }

  if (parameters.search !== search) {
    window.history.replaceState(
      window.history.state,
      '',
      pathname + parameters.search + hash,
    );
  }

  OpenFeature.setProvider(provider);
}
