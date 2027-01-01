# Website

This website uses [Docusaurus](https://docusaurus.io/). Use Node.js 22.13 or newer. The website dependencies are separate from the Go framework.

## Installation

```bash
npm ci
```

Run `npm run typecheck`, `npm run build` and `npm audit` when changing dependencies. Check search results after upgrading the HTML parser. The site uses SWC (`future.faster.swcHtmlMinimizer`) for static HTML minification. Local compatibility shims in `compat/` (packed as tiny `.tgz` tarballs for reliable `npm ci` resolution across platforms) replace `html-minifier-terser` (explicitly disabled so SWC handles HTML minification) and adapt `domutils` to the patched v4 release (`domhandler` + `domutils-modern`), so `npm audit` reports 0 vulnerabilities as of this commit. If you edit a shim under `compat/`, re-run `npm pack ./compat/<name> --pack-destination ./compat` followed by `npm install`. Re-run `npm audit` on every dependency update and do not expose the development server publicly.

## Local Development

```bash
npm run start
```

This command starts a local development server and opens up a browser window. Most changes are reflected live without having to restart the server.

## Build

```bash
npm run build
```

This command generates static content into the `build` directory and can be served using any static contents hosting service.

## Deployment

Pushing changes under `site/` or to `.github/workflows/docs.yml` on `main` triggers [Deploy Docs to GitHub Pages](https://github.com/nagakotesh1994/velsu/actions/workflows/docs.yml). The build verifies that each compatibility archive contains exactly its tracked `index.cjs` and `package.json`, installs locked dependencies, typechecks the site and uploads the static build.

The deployment job publishes that artifact to [the live site](https://nagakotesh1994.github.io/velsu/). Check both jobs before announcing an update. If a transient download failure interrupts deployment, rerun the failed job from GitHub Actions.
