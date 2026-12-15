import type { SidebarsConfig } from '@docusaurus/plugin-content-docs'
// Generated from api/openapi.yaml by `npm run gen-api`, which every dev, build and typecheck run calls first.
import apiReference from './docs/reference/sidebar'

const sidebars: SidebarsConfig = {
  docs: [
    { type: 'doc', id: 'index', label: 'Introduction' },
    {
      type: 'category',
      label: 'UI design guides',
      collapsible: false,
      items: [
        { type: 'doc', id: 'design/mobile', label: 'Mobile' },
        { type: 'doc', id: 'design/web', label: 'Web' },
      ],
    },
    {
      type: 'category',
      label: 'API guides',
      collapsible: false,
      link: { type: 'doc', id: 'api/index' },
      items: [
        'api/authentication',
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
