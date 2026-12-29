import { useContext } from 'react';
import { PreviewFlagsContext } from '@components/flags/PreviewFlagsProvider';
import type { PreviewFlagName } from '@services/flags/previewFlags';

/** The only way for a component to ask for a Preview Flag. */
export function usePreviewFlag(name: PreviewFlagName): boolean {
  return useContext(PreviewFlagsContext)[name] ?? false;
}
