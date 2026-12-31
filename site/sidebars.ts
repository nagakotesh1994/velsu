import type {SidebarsConfig} from '@docusaurus/plugin-content-docs';

const sidebars: SidebarsConfig = {
  docsSidebar: [
    'intro',
    'upgrade-notes',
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
      label: 'Core Guides',
      collapsed: false,
      items: [
        'guides/routing-and-groups',
        'guides/middleware',
        'guides/typed-handlers',
        'guides/validation-and-errors',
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
      collapsed: false,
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
      items: ['roadmap', 'contributing'],
    },
  ],
};

export default sidebars;
