/** Names of the Preview Flags that the web UI knows. */
export const PREVIEW_FLAGS = ['activity'] as const;

export type PreviewFlagName = (typeof PREVIEW_FLAGS)[number];
