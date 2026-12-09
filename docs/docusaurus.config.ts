import { writeFile } from 'node:fs/promises'
import path from 'node:path'
import type { Config, Plugin } from '@docusaurus/types'
import type * as Preset from '@docusaurus/preset-classic'
import { themes as prismThemes } from 'prism-react-renderer'

// GitHub Pages passes the project path (for example `/mobius`) through PAGES_BASE_PATH.
const pagesBasePath = process.env.PAGES_BASE_PATH?.replace(/\/$/, '') ?? ''

const siteUrl = 'https://soumajitgh.github.io'
const baseUrl = `${pagesBasePath}/`
const repoUrl = 'https://github.com/soumajitgh/mobius'
const description =
  'Mobius is a self-hosted control plane for project sandboxes, with a Go server, a web dashboard and an Expo mobile app.'

// Writes robots.txt with a sitemap URL that follows the deployed base path.
function robotsTxt(): Plugin {
  return {
    name: 'mobius-robots-txt',
    async postBuild({ outDir }) {
      const body = ['User-agent: *', 'Allow: /', '', `Sitemap: ${siteUrl}${baseUrl}sitemap.xml`, ''].join('\n')
      await writeFile(path.join(outDir, 'robots.txt'), body)
    },
  }
}

const config: Config = {
  title: 'Mobius',
  tagline: description,
  favicon: 'img/favicon.ico',
  url: siteUrl,
  baseUrl,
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
  headTags: [
    { tagName: 'link', attributes: { rel: 'icon', href: `${baseUrl}img/favicon.svg`, type: 'image/svg+xml' } },
    { tagName: 'link', attributes: { rel: 'apple-touch-icon', href: `${baseUrl}img/apple-touch-icon.png` } },
    { tagName: 'link', attributes: { rel: 'manifest', href: `${baseUrl}site.webmanifest` } },
  ],
  presets: [
    [
      'classic',
      {
        docs: {
          routeBasePath: 'docs',
          sidebarPath: './sidebars.ts',
          editUrl: `${repoUrl}/edit/main/docs/`,
          showLastUpdateTime: true,
        },
        blog: false,
        theme: { customCss: './src/css/custom.css' },
        sitemap: {
          lastmod: 'date',
          changefreq: null,
          priority: null,
          ignorePatterns: ['/search/**'],
        },
      } satisfies Preset.Options,
    ],
  ],
  plugins: [robotsTxt],
  themeConfig: {
    image: 'img/social-card.png',
    metadata: [
      { name: 'description', content: description },
      {
        name: 'keywords',
        content: 'mobius, self-hosted, control plane, sandboxes, docker, go, htmx, templ, expo, react native, documentation',
      },
      { name: 'theme-color', content: '#0a0a0a' },
      { name: 'color-scheme', content: 'dark light' },
      { property: 'og:type', content: 'website' },
      { property: 'og:site_name', content: 'Mobius' },
      { property: 'og:locale', content: 'en_US' },
      { property: 'og:image:width', content: '1200' },
      { property: 'og:image:height', content: '630' },
      { property: 'og:image:alt', content: 'Mobius: self-hosted control plane for project sandboxes' },
      { name: 'twitter:card', content: 'summary_large_image' },
      { name: 'twitter:image:alt', content: 'Mobius: self-hosted control plane for project sandboxes' },
    ],
    colorMode: { defaultMode: 'dark', respectPrefersColorScheme: false },
    navbar: {
      // Text wordmark, styled like the dashboard brand in custom.css.
      title: 'mobius',
      items: [
        { type: 'docSidebar', sidebarId: 'docs', position: 'left', label: 'Docs' },
        {
          href: repoUrl,
          position: 'right',
          className: 'header-github-link',
          'aria-label': 'GitHub repository',
        },
      ],
    },
    footer: {
      copyright: `© ${new Date().getFullYear()} Mobius`,
    },
    docs: { sidebar: { hideable: true } },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.vsDark,
      additionalLanguages: ['bash', 'go'],
    },
  } satisfies Preset.ThemeConfig,
}

export default config
