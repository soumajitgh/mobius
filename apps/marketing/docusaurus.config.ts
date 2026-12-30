import { writeFile } from 'node:fs/promises'
import path from 'node:path'
import type { Config, Plugin } from '@docusaurus/types'
import type * as Preset from '@docusaurus/preset-classic'
import type * as OpenApiPlugin from 'docusaurus-plugin-openapi-docs'
import { themes as prismThemes } from 'prism-react-renderer'

// GitHub Pages serves the site at the root of its custom domain, set in the repository's Pages settings.
const siteUrl = 'https://mobius.soumajit.dev'
const baseUrl = '/'
const repoUrl = 'https://github.com/soumajitgh/mobius'
// The REST contract lives in packages/api and is shared across server, web, mobile and docs.
const specPath = '../../packages/api/openapi.yaml'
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
          // Generated API reference pages set no edit URL; change packages/api/openapi.yaml instead.
          editUrl: `${repoUrl}/edit/main/apps/marketing/`,
          showLastUpdateTime: true,
          // Renders generated `.api.mdx` and schema pages; other docs fall back to the default layout.
          docItemComponent: '@theme/ApiItem',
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
  plugins: [
    robotsTxt,
    [
      'docusaurus-plugin-openapi-docs',
      {
        id: 'openapi',
        docsPluginId: 'classic',
        config: {
          mobius: {
            specPath,
            // Generated on every dev, build and typecheck run and ignored by Git; see apps/marketing/.gitignore.
            outputDir: 'docs/reference',
            downloadUrl: `${repoUrl}/raw/main/packages/api/openapi.yaml`,
            // Keep the docs site read-only without interactive browser send buttons.
            hideSendButton: true,
            showSchemas: true,
            // The plugin's default page template, labelling each operation in the sidebar with its
            // summary; keep summaries in packages/api/openapi.yaml to two or three words.
            template: 'openapi/api.mustache',
            sidebarOptions: { groupPathsBy: 'tag', categoryLinkSource: 'tag' },
          } satisfies OpenApiPlugin.Options,
        },
      },
    ],
  ],
  themes: ['docusaurus-theme-openapi-docs'],
  themeConfig: {
    image: 'img/social-card.png',
    metadata: [
      { name: 'description', content: description },
      {
        name: 'keywords',
        content:
          'mobius, self-hosted, control plane, sandboxes, docker, go, react, expo, react native, documentation, rest api, openapi, websocket',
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
        { type: 'docSidebar', sidebarId: 'api', position: 'left', label: 'API reference' },
        {
          href: repoUrl,
          position: 'right',
          className: 'header-github-link',
          'aria-label': 'GitHub repository',
        },
      ],
    },
    footer: {
      links: [
        {
          title: 'Docs',
          items: [
            { label: 'Introduction', to: '/docs' },
            { label: 'API overview', to: '/docs/api' },
            { label: 'Authentication', to: '/docs/api/authentication' },
          ],
        },
        {
          title: 'Reference',
          items: [
            { label: 'API reference', to: '/docs/reference/mobius-api' },
            { label: 'OpenAPI document', href: `${repoUrl}/blob/main/packages/api/openapi.yaml` },
          ],
        },
        {
          title: 'Project',
          items: [{ label: 'GitHub', href: repoUrl }],
        },
        {
          title: 'Legal',
          items: [
            { label: 'Privacy policy', to: '/legal/privacy' },
            { label: 'Terms of service', to: '/legal/terms' },
          ],
        },
      ],
      copyright: `© ${new Date().getFullYear()} Mobius`,
    },
    docs: { sidebar: { hideable: true } },
    // Code sample tabs on API reference pages, in this order.
    languageTabs: [
      { highlight: 'bash', language: 'curl', logoClass: 'curl' },
      { highlight: 'javascript', language: 'javascript', logoClass: 'javascript' },
      { highlight: 'python', language: 'python', logoClass: 'python', variant: 'requests' },
      { highlight: 'go', language: 'go', logoClass: 'go' },
      { highlight: 'swift', language: 'swift', logoClass: 'swift' },
      { highlight: 'java', language: 'java', logoClass: 'java', variant: 'okhttp' },
    ],
    api: { authPersistence: false },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.vsDark,
      additionalLanguages: ['bash', 'go', 'json', 'http'],
    },
  } satisfies Preset.ThemeConfig,
}

export default config
