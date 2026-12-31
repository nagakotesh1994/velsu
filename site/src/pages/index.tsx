import type {ReactNode} from 'react';
import Link from '@docusaurus/Link';
import useBaseUrl from '@docusaurus/useBaseUrl';
import Layout from '@theme/Layout';
import CodeBlock from '@theme/CodeBlock';
import styles from './index.module.css';

const quickstartCode = `package main

import (
	"context"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/mcp"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
)

type CreateItemReq struct {
	Name string \`json:"name" validate:"required,min=2,max=50"\`
}

type ItemRes struct {
	ID   string \`json:"id"\`
	Name string \`json:"name"\`
}

func main() {
	app := velsu.New()
	openapi.Register(app, openapi.Config{Title: "Items API", Version: "0.1.0"})
	mcp.Register(app, mcp.Config{
		Name:           "items-api",
		AllowedOrigins: []string{"https://app.example.com"},
	})

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		return ItemRes{ID: "item-1", Name: req.Name}, nil
	}, velsu.WithStatus(http.StatusCreated), velsu.WithMCPTool("create_item", "Create an item"))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, ":8080"); err != nil {
		panic(err)
	}
}`;

type FeatureItem = {
  title: string;
  description: string;
};

const features: FeatureItem[] = [
  {
    title: 'Zero-Dependency Core',
    description:
      'Root go.mod has 0 external require entries—built strictly on Go standard library net/http, log/slog, encoding/json, and database/sql.',
  },
  {
    title: 'Typed Generic Handlers',
    description:
      'velsu.Handle[Req, Res] decodes JSON with body-size caps, single-value checks, null rejection, and encode-before-header HTTP 500 handling.',
  },
  {
    title: 'Validation & RFC 9457 Errors',
    description:
      'Recursive validation over structs, pointers, slices, and maps with exact int64/uint64 bounds and structured 422 Problem Details.',
  },
  {
    title: 'Auto OpenAPI 3.1 & /docs',
    description:
      'Reflects over frozen route metadata and Go structs to serve GET /openapi.json and a toggleable offline-friendly GET /docs viewer.',
  },
  {
    title: 'Hardened Dual-Version MCP',
    description:
      'Exposes opted-in routes over POST /mcp (2025-03-26 batches + stateless 2026-07-28) with Origin validation, unified Authorizers, and caller-scoped cancellation.',
  },
  {
    title: 'SSE, Telemetry & Migrations',
    description:
      'Deadline-safe Server-Sent Events, method-bounded Prometheus metrics, and zero-dep SQL/Go migrations (pkg/migrate) with advisory locks and checksums.',
  },
];

export default function Home(): ReactNode {
  const logoSrc = useBaseUrl('/img/velsu-icon.svg');

  return (
    <Layout
      title="Zero-Dependency Go API Framework"
      description="Velsu is a standalone, zero-dependency, type-safe, AI-native Go API framework built on net/http.">
      <header className={styles.hero}>
        <div className={`container ${styles.heroInner}`}>
          <div>
            <div className={styles.badges}>
              <span className={styles.badge}>Pre-release · Active Development</span>
              <span className={`${styles.badge} ${styles.badgeCyan}`}>Apache 2.0</span>
              <span className={styles.badge}>Go 1.24+ · 0 Core Deps</span>
            </div>
            <div className={styles.heroBrand}>
              <img src={logoSrc} alt="Velsu logo" className={styles.heroLogo} />
              <h1 className={styles.heroTitle}>Velsu</h1>
            </div>
            <p className={styles.heroSubtitle}>
              Zero-dependency, type-safe, AI-native Go API framework on standard <code>net/http</code>.
              One struct drives decoding, validation, OpenAPI 3.1, and MCP tools.
            </p>
            <div className={styles.installBox}>
              <code>go get github.com/nagakotesh1994/velsu</code>
            </div>
            <div className={styles.buttons}>
              <Link className="button button--lg button--velsu" to="/docs/getting-started/quickstart">
                Get Started
              </Link>
              <Link className="button button--lg button--outline button--info" to="/docs/tutorials/first-json-api">
                Tutorials
              </Link>
              <Link
                className="button button--lg button--secondary"
                href="https://github.com/nagakotesh1994/velsu">
                GitHub
              </Link>
            </div>
          </div>

          <div className={styles.heroCode}>
            <div className={styles.heroCodeHeader}>main.go</div>
            <CodeBlock language="go">{quickstartCode}</CodeBlock>
          </div>
        </div>
      </header>

      <main>
        <section className={styles.section}>
          <div className="container">
            <h2 className={styles.sectionHeading}>Built for Clarity, Safety & Longevity</h2>
            <p className={styles.sectionLead}>
              Every capability listed below exists in the Velsu repository today—no stubs, no hidden runtime dependencies.
            </p>
            <div className={styles.grid}>
              {features.map((f) => (
                <div key={f.title} className={styles.card}>
                  <h3>{f.title}</h3>
                  <p>{f.description}</p>
                </div>
              ))}
            </div>
          </div>
        </section>

        <section className={styles.sectionAlt}>
          <div className="container">
            <h2 className={styles.sectionHeading}>Zero-Dependency Core + Separate Integrations</h2>
            <p className={styles.sectionLead}>
              Third-party database drivers, SDK tests, and future heavy adapters live in isolated Go modules so core stays minimal.
            </p>
            <div className={styles.archGrid}>
              <div className={styles.archBox}>
                <h3>Core Module (<code>go.mod</code> — 0 external deps)</h3>
                <ul>
                  <li><code>velsu</code> — <code>New()</code>, <code>App</code>, <code>Handle[Req, Res]</code>, graceful shutdown</li>
                  <li><code>pkg/router</code> — <code>http.ServeMux</code> wrapper, groups, <code>Authorizer</code>, <code>Freeze()</code></li>
                  <li><code>pkg/middleware</code> — <code>RequestID</code>, <code>Logger</code>, <code>Recover</code>, <code>CORS</code></li>
                  <li><code>pkg/response</code> — Buffered JSON, RFC 9457 Problem Details, SSE</li>
                  <li><code>pkg/validate</code> & <code>pkg/openapi</code> — Validation & OpenAPI 3.1</li>
                  <li><code>pkg/mcp</code> — Dual-version MCP (<code>2025-03-26</code> & <code>2026-07-28</code>)</li>
                  <li><code>pkg/telemetry</code> — Atomic metrics & Prometheus exposition</li>
                  <li><code>pkg/migrate</code> & <code>cmd/velsu</code> — Migrations & CLI <em>(local uncommitted in working tree)</em></li>
                </ul>
              </div>
              <div className={`${styles.archBox} ${styles.archBoxCyan}`}>
                <h3>Isolated Modules (<code>integrations/*/go.mod</code>)</h3>
                <ul>
                  <li><code>integrations/mcpsdk</code> — Official <code>modelcontextprotocol/go-sdk v1.9.1</code> interop tests</li>
                  <li><code>integrations/migrate-tests</code> — Real <code>modernc.org/sqlite v1.64.0</code> + optional <code>pgx/v5 v5.14.1</code> tests</li>
                  <li><em>Planned:</em> <code>integrations/db</code>, <code>integrations/valkey</code>, <code>integrations/storage-s3</code>, <code>integrations/otel</code></li>
                </ul>
                <p>
                  <Link to="/docs/getting-started/architecture">Read the Architecture guide →</Link>
                </p>
              </div>
            </div>
          </div>
        </section>
      </main>
    </Layout>
  );
}
