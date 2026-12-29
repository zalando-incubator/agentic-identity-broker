import type { StorybookConfig } from '@storybook/react-vite';
import { mergeConfig } from 'vite';
import path from 'path';
import { fileURLToPath } from 'url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

const config: StorybookConfig = {
  stories: [
    '../src/design-system/**/*.mdx',
    '../src/design-system/**/*.stories.@(js|jsx|ts|tsx)',
    '../src/components/activity/**/*.stories.@(ts|tsx)',
  ],
  addons: [
    '@storybook/addon-a11y',          // Accessibility testing
    '@storybook/addon-docs',          // MDX/Docs support
    '@storybook/addon-themes',        // Theme switcher (future dark mode)
  ],
  framework: {
    name: '@storybook/react-vite',
    options: {},
  },
  docs: {
    defaultName: 'Documentation',
  },
  viteFinal: async (config) => {
    return mergeConfig(config, {
      resolve: {
        alias: {
          '@design-system': path.resolve(__dirname, '../src/design-system'),
          '@components': path.resolve(__dirname, '../src/components'),
          '@services': path.resolve(__dirname, '../src/services'),
          '@hooks': path.resolve(__dirname, '../src/hooks'),
          '@utils': path.resolve(__dirname, '../src/utils'),
          '@types': path.resolve(__dirname, '../src/types'),
          '@styles': path.resolve(__dirname, '../src/styles'),
        },
      },
    });
  },
  staticDirs: ['../public'],
};

export default config;
