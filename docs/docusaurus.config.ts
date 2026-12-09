import type { Config } from '@docusaurus/types'
import type * as Preset from '@docusaurus/preset-classic'
import { themes as prismThemes } from 'prism-react-renderer'

// GitHub Pages passes the project path (for example `/mobius`) through PAGES_BASE_PATH.
const pagesBasePath = process.env.PAGES_BASE_PATH?.replace(/\/$/, '') ?? ''

const config: Config = {
  title: 'Mobius',
  tagline: 'An introduction to the Mobius Go server, dashboard, and Expo app.',
  favicon: 'img/favicon.svg',
  url: 'https://soumajitgh.github.io',
  baseUrl: `${pagesBasePath}/`,
  organizationName: 'soumajitgh',
  projectName: 'mobius',
  trailingSlash: false,
  onBrokenLinks: 'throw',
  onBrokenAnchors: 'throw',
  markdown: {
    // Parse .md files as CommonMark so `<placeholder>` text is never read as JSX.
    format: 'detect',
    hooks: { onBrokenMarkdownLinks: 'throw' },
  },
  i18n: { defaultLocale: 'en', locales: ['en'] },
  presets: [
    [
      'classic',
      {
        docs: {
          // Docs-only site: serve docs/docs at the site root.
          routeBasePath: '/',
          sidebarPath: './sidebars.ts',
          editUrl: 'https://github.com/soumajitgh/mobius/edit/main/docs/',
        },
        blog: false,
        pages: false,
        theme: { customCss: './src/css/custom.css' },
      } satisfies Preset.Options,
    ],
  ],
  themeConfig: {
    colorMode: { respectPrefersColorScheme: true },
    navbar: {
      title: 'Mobius',
      logo: { alt: 'Mobius', src: 'img/logo.svg' },
      items: [
        {
          href: 'https://github.com/soumajitgh/mobius',
          position: 'right',
          className: 'header-github-link',
          'aria-label': 'GitHub repository',
        },
      ],
    },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.dracula,
      additionalLanguages: ['bash', 'go'],
    },
  } satisfies Preset.ThemeConfig,
}

export default config
