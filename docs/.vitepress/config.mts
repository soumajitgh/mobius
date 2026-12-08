import { defineConfig } from 'vitepress'

const pagesBasePath = process.env.PAGES_BASE_PATH?.replace(/\/$/, '') ?? ''

export default defineConfig({
  title: 'Mobius',
  description: 'An introduction to the Mobius Go server, dashboard, and Expo app.',
  base: pagesBasePath ? `${pagesBasePath}/` : '/',
  srcExclude: ['architecture.md', 'development.md', 'realtime.md'],
  themeConfig: {
    sidebar: [
      { text: 'Introduction', link: '/' },
      {
        text: 'Features',
        items: [
          { text: 'Project sandboxes', link: '/features/project-sandboxes' },
          { text: 'Sandbox provisioning implementation', link: '/sandbox-provisioning' },
        ],
      },
    ],
    socialLinks: [{ icon: 'github', link: 'https://github.com/soumajitgh/mobius' }],
  },
})
