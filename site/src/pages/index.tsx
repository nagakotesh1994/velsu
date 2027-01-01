import {useState, type ReactNode} from 'react';
import Link from '@docusaurus/Link';
import Layout from '@theme/Layout';
import CodeBlock from '@theme/CodeBlock';
import styles from './index.module.css';

type CodeTab = {
  id: string;
  label: string;
  file: string;
  lang: string;
  summary: string;
  href: string;
  cta: string;
  code: string;
};

const codeTabs: CodeTab[] = [
  {
    id: 'routing',
    label: 'Routing',
    file: 'main.go',
    lang: 'go',
    summary: 'Open /items/42?lang=fr. Try /items/abc for a 400 or /items/0 for a 422.',
    href: '/docs/guides/routing-and-groups',
    cta: 'Routing guide',
    code: `package main

import (
	"context"
	"log"

	"github.com/nagakotesh1994/velsu"
)

type Lookup struct {
	ID   int64  \`path:"id" json:"id" validate:"min=1"\`
	Lang string \`query:"lang" json:"lang" validate:"omitempty,oneof=en fr"\`
}

func show(ctx context.Context, in Lookup) (Lookup, error) {
	return in, nil
}

func main() {
	app := velsu.New()
	velsu.Get(app, "/items/{id}", show, velsu.WithParams())
	if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
		log.Fatal(err)
	}
}`,
  },
  {
    id: 'api',
    label: 'Typed API',
    file: 'main.go',
    lang: 'go',
    summary: 'POST {"sku":"pen","quantity":2} to /api/v1/orders for a 201 response.',
    href: '/docs/guides/typed-handlers',
    cta: 'Typed handlers guide',
    code: `package main

import (
	"context"
	"log"
	"net/http"

	"github.com/nagakotesh1994/velsu"
)

type CreateOrderReq struct {
	SKU      string \`json:"sku" validate:"required,min=2"\`
	Quantity int    \`json:"quantity" validate:"min=1,max=100"\`
}

type OrderRes struct {
	ID  string \`json:"id"\`
	SKU string \`json:"sku"\`
}

func main() {
	app := velsu.New()
	api := app.Group("/api/v1")

	velsu.Post(api, "/orders",
		func(ctx context.Context, req CreateOrderReq) (OrderRes, error) {
			return OrderRes{ID: "ord-1", SKU: req.SKU}, nil
		},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithDisallowUnknownFields(),
	)

	if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
		log.Fatal(err)
	}
}`,
  },
  {
    id: 'mcp',
    label: 'MCP Tools',
    file: 'mcp.go',
    lang: 'go',
    summary: 'Expose opted-in routes as dual-version MCP tools with shared auth.',
    href: '/docs/guides/mcp',
    cta: 'MCP server guide',
    code: `mcp.Register(app, mcp.Config{
	Name:           "orders-api",
	Version:        "0.1.0",
	AllowedOrigins: []string{"https://app.example.com"},
	CancelScope:    verifiedPrincipalFromContext,
	Observer:       metrics, // *telemetry.Collector
})

orders := app.Group("/api/v1/orders")
orders.Authorize(requireMember) // Runs identically on REST & MCP

velsu.Post(orders, "/", createOrder,
	velsu.WithSummary("Create an order"),
	velsu.WithMCPTool("create_order", "Validate and create an order"),
)`,
  },
  {
    id: 'openapi',
    label: 'OpenAPI 3.1',
    file: 'openapi.go',
    lang: 'go',
    summary: 'One Go struct drives validation, RFC 9457 errors, and /openapi.json.',
    href: '/docs/guides/openapi',
    cta: 'OpenAPI 3.1 guide',
    code: `openapi.Register(app, openapi.Config{
	Title:       "Orders API",
	Version:     "1.0.0",
	Description: "Auto-generated from typed routes and validate tags.",
	DisableDocs: os.Getenv("DISABLE_DOCS") == "true",
})

// Automatic endpoints:
//   GET /openapi.json   → OpenAPI 3.1.0 schema (freezes router)
//   GET /docs           → Offline zero-CDN interactive API viewer
//
// Automatic runtime guarantees:
//   • Top-level JSON null & trailing data rejected (400)
//   • Validation errors return RFC 9457 Problem Details (422)
//   • Required pointers emit non-nullable schemas`,
  },
  {
    id: 'migrate',
    label: 'Migrations',
    file: 'migrations.go',
    lang: 'go',
    summary: 'Zero-dep SQL/Go migrations for Postgres, MySQL, and SQLite.',
    href: '/docs/guides/migrations-and-cli',
    cta: 'Migrations & CLI guide',
    code: `//go:embed database/migrations/*.sql
var migrationsFS embed.FS

code := migrate.RunCLI(ctx, os.Args[1:], migrate.CLIConfig{
	FS:  migrationsFS,
	Dir: "database/migrations",
	Env: os.Getenv("APP_ENV"),
	OpenDB: func(ctx context.Context) (*sql.DB, migrate.Dialect, error) {
		db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
		return db, migrate.PostgresDialect{}, err
	},
})

// $ ./your-app migrate --force
// $ ./your-app migrate:status
// $ ./your-app migrate:rollback --step=1 --force`,
  },
];

type Feature = {
  title: string;
  description: string;
  href: string;
  icon: ReactNode;
};

const features: Feature[] = [
  {
    title: 'Zero-Dependency Core',
    description: 'Root go.mod relies strictly on the Go standard library—zero third-party runtime bloat.',
    href: '/docs/getting-started/architecture',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="M12 2 2 7l10 5 10-5-10-5Z" />
        <path d="m2 17 10 5 10-5" />
        <path d="m2 12 10 5 10-5" />
      </svg>
    ),
  },
  {
    title: 'Type-Safe Routing',
    description: 'Bind path and query values with WithParams(), group routes, or register resource actions.',
    href: '/docs/guides/routing-and-groups',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="m16 18 6-6-6-6" />
        <path d="m8 6-6 6 6 6" />
      </svg>
    ),
  },
  {
    title: 'Validation & RFC 9457',
    description: 'Recursive struct/slice/map validation with exact int64 bounds and structured 422 errors.',
    href: '/docs/guides/validation-and-errors',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
        <path d="m9 12 2 2 4-4" />
      </svg>
    ),
  },
  {
    title: 'Auto OpenAPI 3.1',
    description: 'Reflects directly over Go structs to serve /openapi.json and an offline /docs viewer.',
    href: '/docs/guides/openapi',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z" />
        <path d="M14 2v6h6" />
        <path d="M16 13H8" />
        <path d="M16 17H8" />
      </svg>
    ),
  },
  {
    title: 'Dual-Version MCP',
    description: 'Supports 2025-03-26 and stateless 2026-07-28 with fail-closed auth and trusted cancellation.',
    href: '/docs/guides/mcp',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <circle cx="12" cy="12" r="3" />
        <path d="M12 2v4m0 12v4M4.93 4.93l2.83 2.83m8.48 8.48 2.83 2.83M2 12h4m12 0h4" />
      </svg>
    ),
  },
  {
    title: 'Migrations & Telemetry',
    description: 'Locked Postgres/MySQL/SQLite migrations, multi-format DSN redaction, and HTTP+MCP metrics.',
    href: '/docs/guides/migrations-and-cli',
    icon: (
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <ellipse cx="12" cy="5" rx="9" ry="3" />
        <path d="M3 5v14a9 3 0 0 0 18 0V5" />
        <path d="M3 12a9 3 0 0 0 18 0" />
      </svg>
    ),
  },
];

const packages = [
  {name: 'velsu', desc: 'App, Handle, graceful shutdown', href: '/docs/getting-started/quickstart'},
  {name: 'pkg/router', desc: 'ServeMux groups, Authorizer, Freeze', href: '/docs/guides/routing-and-groups'},
  {name: 'pkg/middleware', desc: 'RequestID, Logger, Recover, CORS', href: '/docs/guides/middleware'},
  {name: 'pkg/response', desc: 'JSON, Problem Details, SSE', href: '/docs/guides/sse-and-shutdown'},
  {name: 'pkg/validate', desc: 'Recursive tags, CompileType', href: '/docs/guides/validation-and-errors'},
  {name: 'pkg/openapi', desc: 'OpenAPI 3.1 & offline /docs', href: '/docs/guides/openapi'},
  {name: 'pkg/mcp', desc: 'JSON-RPC 2.0 dual-version MCP', href: '/docs/guides/mcp'},
  {name: 'pkg/migrate', desc: 'SQL/Go migrations & CLI', href: '/docs/guides/migrations-and-cli'},
];

export default function Home(): ReactNode {
  const [activeTab, setActiveTab] = useState(codeTabs[0].id);
  const [copied, setCopied] = useState(false);

  const currentTab = codeTabs.find((t) => t.id === activeTab) ?? codeTabs[0];
  const installCommand = 'go get github.com/nagakotesh1994/velsu@main';

  const handleCopy = () => {
    navigator.clipboard?.writeText(installCommand).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    });
  };

  return (
    <Layout
      title="Zero-Dependency Go API Framework"
      description="Velsu is a standalone, zero-dependency, type-safe, developer-first Go API framework built on net/http.">
      <div className={styles.page}>
        {/* Hero */}
        <header className={styles.hero}>
          <div className={styles.heroInner}>
            <Link to="/docs/upgrade-notes" className={styles.announcement}>
              <span className={styles.announcementDot} />
              <span>Pre-release · Simpler typed routes →</span>
            </Link>

            <h1 className={styles.heroTitle}>
              A Developer-First{' '}
              <span className={styles.heroTitleAccent}>Go Framework</span>
            </h1>

            <p className={styles.heroSubtitle}>
              Build APIs with ordinary Go functions and <code>net/http</code>.
              Get validation and OpenAPI from your types, with zero third-party dependencies in core.
              Add MCP tools when you need them.
            </p>

            <div className={styles.heroActions}>
              <Link className={styles.btnPrimary} to="/docs/getting-started/quickstart">
                Get Started
              </Link>
              <Link className={styles.btnSecondary} to="/docs/intro">
                Read the Docs
              </Link>
            </div>

            <div className={styles.installBar}>
              <span className={styles.installPrompt}>$</span>
              <span className={styles.installCmd}>{installCommand}</span>
              <button type="button" className={styles.copyBtn} onClick={handleCopy}>
                {copied ? 'Copied' : 'Copy'}
              </button>
            </div>
          </div>
        </header>

        {/* Stats Strip */}
        <div className={styles.statsStrip}>
          <div className={styles.statsGrid}>
            <div className={styles.statItem}>
              <div className={styles.statValue}>0</div>
              <div className={styles.statLabel}>Core External Deps</div>
            </div>
            <div className={styles.statItem}>
              <div className={styles.statValue}>Go 1.26+</div>
              <div className={styles.statLabel}>Required Go Version</div>
            </div>
            <div className={styles.statItem}>
              <div className={styles.statValue}>3</div>
              <div className={styles.statLabel}>Live-Tested SQL Dialects</div>
            </div>
            <div className={styles.statItem}>
              <div className={styles.statValue}>Apache 2.0</div>
              <div className={styles.statLabel}>Open-Source License</div>
            </div>
          </div>
        </div>

        {/* Interactive Code Showcase */}
        <section className={styles.section}>
          <div className={styles.container}>
            <div className={styles.sectionHeader}>
              <span className={styles.eyebrow}>Developer Experience</span>
              <h2 className={styles.sectionTitle}>Start with a typed route.</h2>
              <p className={styles.sectionLead}>
                Save either of the first two examples as <code>main.go</code> in a Go module with Velsu installed.
                Run <code>go run .</code> to start the server on <code>127.0.0.1:8080</code>.
              </p>
            </div>

            <div className={styles.showcase}>
              <div className={styles.tabBar} role="tablist" aria-label="Code examples">
                {codeTabs.map((tab) => (
                  <button
                    key={tab.id}
                    type="button"
                    role="tab"
                    aria-selected={tab.id === currentTab.id}
                    className={`${styles.tabBtn} ${tab.id === currentTab.id ? styles.tabBtnActive : ''}`}
                    onClick={() => setActiveTab(tab.id)}>
                    {tab.label}
                  </button>
                ))}
              </div>

              <div className={styles.editor}>
                <div className={styles.editorHeader}>
                  <div className={styles.editorDots}>
                    <span className={styles.editorDot} />
                    <span className={styles.editorDot} />
                    <span className={styles.editorDot} />
                  </div>
                  <span className={styles.editorFile}>{currentTab.file}</span>
                  <span />
                </div>
                <div className={styles.editorBody}>
                  <CodeBlock language={currentTab.lang}>{currentTab.code}</CodeBlock>
                </div>
              </div>

              <div className={styles.showcaseMeta}>
                <span>{currentTab.summary}</span>
                <Link to={currentTab.href} className={styles.showcaseLink}>
                  {currentTab.cta} →
                </Link>
              </div>
            </div>
          </div>
        </section>

        {/* Feature Grid */}
        <section className={styles.sectionMuted}>
          <div className={styles.container}>
            <div className={styles.sectionHeader}>
              <span className={styles.eyebrow}>Built-In Batteries</span>
              <h2 className={styles.sectionTitle}>Everything you need. Nothing you don&apos;t.</h2>
              <p className={styles.sectionLead}>
                Every capability below exists in the repository today and runs under Go&apos;s race
                detector in CI.
              </p>
            </div>

            <div className={styles.featureGrid}>
              {features.map((f) => (
                <Link key={f.title} to={f.href} className={styles.featureCard}>
                  <div className={styles.featureIcon}>{f.icon}</div>
                  <h3>{f.title}</h3>
                  <p>{f.description}</p>
                  <span className={styles.featureArrow}>Learn more →</span>
                </Link>
              ))}
            </div>
          </div>
        </section>

        {/* Core vs Isolated Modules */}
        <section className={styles.section}>
          <div className={styles.container}>
            <div className={styles.sectionHeader}>
              <span className={styles.eyebrow}>Architecture</span>
              <h2 className={styles.sectionTitle}>Clean core. Isolated integrations.</h2>
              <p className={styles.sectionLead}>
                Third-party database drivers and SDK tests live in separate Go modules under{' '}
                <code>integrations/</code> so your runtime stays lean.
              </p>
            </div>

            <div className={styles.archGrid}>
              <div className={styles.archCard}>
                <span className={styles.archBadge}>0 External Deps</span>
                <h3>Core Module</h3>
                <p>Strictly Go standard library packages in root go.mod.</p>
                <ul className={styles.archList}>
                  <li>
                    <code>velsu</code>
                    <span>App lifecycle &amp; graceful shutdown</span>
                  </li>
                  <li>
                    <code>pkg/router</code>
                    <span>ServeMux groups, Authorizer, Freeze()</span>
                  </li>
                  <li>
                    <code>pkg/validate</code>
                    <span>Recursive struct-tag validator</span>
                  </li>
                  <li>
                    <code>pkg/openapi</code>
                    <span>OpenAPI 3.1.0 &amp; offline /docs</span>
                  </li>
                  <li>
                    <code>pkg/mcp</code>
                    <span>Dual-version JSON-RPC 2.0 MCP</span>
                  </li>
                  <li>
                    <code>pkg/migrate</code>
                    <span>Postgres, MySQL &amp; SQLite migrations</span>
                  </li>
                </ul>
              </div>

              <div className={styles.archCard}>
                <span className={`${styles.archBadge} ${styles.archBadgeNeutral}`}>
                  Separate go.mod
                </span>
                <h3>Integration Modules</h3>
                <p>Opt-in drivers and interoperability suites kept out of core.</p>
                <ul className={styles.archList}>
                  <li>
                    <code>integrations/mcpsdk</code>
                    <span>Official Go MCP SDK v1.9.1 interop</span>
                  </li>
                  <li>
                    <code>modernc.org/sqlite</code>
                    <span>Real SQLite + cross-process lock tests</span>
                  </li>
                  <li>
                    <code>jackc/pgx/v5</code>
                    <span>Live PostgreSQL 16 test suite</span>
                  </li>
                  <li>
                    <code>go-sql-driver/mysql</code>
                    <span>Live MySQL 8 FK &amp; lock test suite</span>
                  </li>
                </ul>
                <p style={{marginTop: '1.25rem', marginBottom: 0}}>
                  <Link to="/docs/getting-started/architecture" className={styles.showcaseLink}>
                    Explore the architecture →
                  </Link>
                </p>
              </div>
            </div>
          </div>
        </section>

        {/* Package Ecosystem Strip */}
        <section className={styles.sectionMuted}>
          <div className={styles.container}>
            <div className={styles.sectionHeader}>
              <span className={styles.eyebrow}>Packages</span>
              <h2 className={styles.sectionTitle}>Modular by design</h2>
              <p className={styles.sectionLead}>Jump straight into any package guide.</p>
            </div>
            <div className={styles.pkgGrid}>
              {packages.map((p) => (
                <Link key={p.name} to={p.href} className={styles.pkgCard}>
                  <div className={styles.pkgName}>{p.name}</div>
                  <div className={styles.pkgDesc}>{p.desc}</div>
                </Link>
              ))}
            </div>
          </div>
        </section>

        {/* Final CTA */}
        <section className={styles.ctaBand}>
          <div className={styles.container}>
            <h2 className={styles.ctaTitle}>Build your next Go API with clarity.</h2>
            <p className={styles.ctaLead}>
              Start with a minimal REST endpoint and opt into validation, OpenAPI, MCP tools, and
              migrations as your app grows.
            </p>
            <div className={styles.heroActions}>
              <Link className={styles.btnPrimary} to="/docs/getting-started/quickstart">
                Get Started
              </Link>
              <Link className={styles.btnSecondary} to="/docs/tutorials/first-json-api">
                Follow the Tutorials
              </Link>
            </div>
          </div>
        </section>
      </div>
    </Layout>
  );
}
