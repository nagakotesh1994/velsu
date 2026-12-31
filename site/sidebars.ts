import type {SidebarsConfig} from '@docusaurus/plugin-content-docs';

const sidebars: SidebarsConfig = {
  docsSidebar: [
    'intro',
    {
      type: 'category',
      label: 'Getting Started',
      collapsed: false,
      items: [
        'getting-started/installation',
        'getting-started/quickstart',
        'getting-started/architecture',
      ],
    },
    {
      type: 'category',
      label: 'The basics',
      collapsed: false,
      items: [
        'guides/routing-and-groups',
        'guides/middleware',
        'guides/typed-handlers',
        'guides/validation-and-errors',
      ],
    },
    {
      type: 'category',
      label: 'API features',
      collapsed: false,
      items: [
        'guides/openapi',
        'guides/mcp',
        'guides/sse-and-shutdown',
        'guides/telemetry',
        'guides/migrations-and-cli',
      ],
    },
    {
      type: 'category',
      label: 'Tutorials',
      collapsed: true,
      items: [
        'tutorials/first-json-api',
        'tutorials/routing-middleware-errors',
        'tutorials/validation-and-openapi',
        'tutorials/mcp-tools',
        'tutorials/sse-streaming',
        'tutorials/testing-and-benchmarks',
        'tutorials/migrations-and-cli',
      ],
    },
    {
      type: 'category',
      label: 'Project',
      items: ['upgrade-notes', 'roadmap', 'contributing'],
    },
  ],
};

export default sidebars;
