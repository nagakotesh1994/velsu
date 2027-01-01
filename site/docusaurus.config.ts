import {themes as prismThemes} from 'prism-react-renderer';
import type {Config} from '@docusaurus/types';
import type * as Preset from '@docusaurus/preset-classic';

// Moving to a custom domain later (e.g. https://velsu.dev) only requires
// updating `url` and changing `baseUrl` from '/velsu/' to '/'.
const config: Config = {
  title: 'Velsu',
  tagline: 'Zero-dependency, type-safe, developer-first Go API framework on net/http',
  favicon: 'img/favicon-32x32.png',

  headTags: [
    {
      tagName: 'link',
      attributes: {
        rel: 'icon',
        type: 'image/png',
        sizes: '16x16',
        href: '/velsu/img/favicon-16x16.png',
      },
    },
    {
      tagName: 'link',
      attributes: {
        rel: 'apple-touch-icon',
        sizes: '180x180',
        href: '/velsu/img/apple-touch-icon.png',
      },
    },
    {
      tagName: 'link',
      attributes: {
        rel: 'manifest',
        href: '/velsu/site.webmanifest',
      },
    },
  ],

  future: {
    v4: true,
    faster: {swcHtmlMinimizer: true},
  },

  url: 'https://nagakotesh1994.github.io',
  baseUrl: '/velsu/',
  organizationName: 'nagakotesh1994',
  projectName: 'velsu',
  trailingSlash: false,

  onBrokenLinks: 'throw',
  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: 'throw',
    },
  },

  themes: [
    '@docusaurus/theme-mermaid',
    [
      '@easyops-cn/docusaurus-search-local',
      {
        hashed: true,
        language: ['en'],
        docsRouteBasePath: '/docs',
        indexBlog: false,
        highlightSearchTermsOnTargetPage: true,
      },
    ],
  ],

  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },

  presets: [
    [
      'classic',
      {
        docs: {
          sidebarPath: './sidebars.ts',
          routeBasePath: 'docs',
          editUrl: 'https://github.com/nagakotesh1994/velsu/tree/main/site/',
        },
        blog: false,
        theme: {
          customCss: ['./src/css/custom.css', './src/css/docs.css'],
        },
      } satisfies Preset.Options,
    ],
  ],

  themeConfig: {
    image: 'img/velsu-icon-512.png',
    colorMode: {
      defaultMode: 'light',
      disableSwitch: false,
      respectPrefersColorScheme: false,
    },
    navbar: {
      title: 'Velsu',
      logo: {
        alt: 'Velsu Logo',
        src: 'img/velsu-icon-192.png',
      },
      items: [
        {
          type: 'docSidebar',
          sidebarId: 'docsSidebar',
          position: 'left',
          label: 'Docs',
        },
        {
          to: '/docs/guides/mcp',
          position: 'left',
          label: 'MCP',
        },
        {
          to: '/docs/guides/migrations-and-cli',
          position: 'left',
          label: 'Migrations',
        },
        {
          to: '/docs/tutorials/first-json-api',
          position: 'left',
          label: 'Tutorials',
        },
        {
          to: '/docs/roadmap',
          position: 'left',
          label: 'Roadmap',
        },
        {
          href: 'https://github.com/nagakotesh1994/velsu',
          label: 'GitHub',
          position: 'right',
        },
      ],
    },
    footer: {
      style: 'dark',
      links: [
        {
          title: 'Documentation',
          items: [
            {label: 'Overview', to: '/docs/intro'},
            {label: 'Quickstart', to: '/docs/getting-started/quickstart'},
            {label: 'Architecture', to: '/docs/getting-started/architecture'},
          ],
        },
        {
          title: 'Tutorials',
          items: [
            {label: 'First JSON API', to: '/docs/tutorials/first-json-api'},
            {label: 'Validation & OpenAPI', to: '/docs/tutorials/validation-and-openapi'},
            {label: 'MCP Tools', to: '/docs/tutorials/mcp-tools'},
          ],
        },
        {
          title: 'Project',
          items: [
            {label: 'Roadmap', to: '/docs/roadmap'},
            {label: 'Contributing', to: '/docs/contributing'},
            {label: 'Apache 2.0 License', href: 'https://github.com/nagakotesh1994/velsu/blob/main/LICENSE'},
            {label: 'GitHub', href: 'https://github.com/nagakotesh1994/velsu'},
          ],
        },
      ],
      copyright: `Copyright © ${new Date().getFullYear()} Velsu Contributors. Pre-release software licensed under Apache 2.0.`,
    },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.dracula,
      additionalLanguages: ['go', 'bash', 'json', 'yaml', 'sql', 'powershell'],
    },
    mermaid: {
      theme: {light: 'neutral', dark: 'dark'},
    },
  } satisfies Preset.ThemeConfig,
};

export default config;
