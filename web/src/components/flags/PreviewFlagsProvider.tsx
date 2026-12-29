import { useOpenFeatureClient } from '@openfeature/react-sdk';
import React, { createContext, useState } from 'react';
import {
  PREVIEW_FLAGS,
  type PreviewFlagName,
} from '@services/flags/previewFlags';

type PreviewFlagValues = Readonly<Partial<Record<PreviewFlagName, boolean>>>;

export const PreviewFlagsContext = createContext<PreviewFlagValues>({});

/**
 * Evaluates each registered Preview Flag at its first render and gives this fixed snapshot to its
 * children. A live value could remove the route of an open page.
 */
export function PreviewFlagsProvider({
  children,
}: {
  children: React.ReactNode;
}): React.ReactElement {
  const client = useOpenFeatureClient();
  const [values] = useState<PreviewFlagValues>(() =>
    Object.fromEntries(
      PREVIEW_FLAGS.map((name) => [name, client.getBooleanValue(name, false)]),
    ),
  );

  return (
    <PreviewFlagsContext.Provider value={values}>
      {children}
    </PreviewFlagsContext.Provider>
  );
}
