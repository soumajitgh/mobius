import type { SidebarsConfig } from '@docusaurus/plugin-content-docs'
// Generated from packages/api/openapi.yaml by `pnpm run gen-api`, which every dev, build and typecheck run calls first.
import apiReference from './docs/reference/sidebar'

const sidebars: SidebarsConfig = {
  docs: [
    { type: 'doc', id: 'index', label: 'Introduction' },
    { type: 'doc', id: 'guides/set-up-server', label: 'Set up a server' },
    {
      type: 'category',
      label: 'Design guides',
      collapsible: false,
      items: [
        { type: 'doc', id: 'design/database', label: 'Database' },
        { type: 'doc', id: 'design/mobile', label: 'Mobile' },
        { type: 'doc', id: 'design/web', label: 'Web' },
      ],
    },
    {
      type: 'category',
      label: 'How-to guides',
      collapsible: false,
      items: [
        { type: 'doc', id: 'guides/connect-git-provider', label: 'Connect a Git provider' },
        { type: 'doc', id: 'guides/connect-llm-provider', label: 'Connect an LLM provider' },
        { type: 'doc', id: 'guides/harness-versions', label: 'Update a harness' },
        { type: 'doc', id: 'guides/toolchain', label: 'Install a toolchain' },
        { type: 'doc', id: 'guides/sandbox-image', label: 'Use a project sandbox image' },
      ],
    },
    {
      type: 'category',
      label: 'API guides',
      collapsible: false,
      link: { type: 'doc', id: 'api/index' },
      items: [
        'api/authentication',
        'api/providers',
        'api/errors',
        'api/rate-limits',
        'api/pagination',
        'api/realtime',
        'api/monitoring',
        'api/projects',
        'api/browser',
      ],
    },
  ],
  api: apiReference,
}

export default sidebars
