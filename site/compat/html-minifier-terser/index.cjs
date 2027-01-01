// Docusaurus @docusaurus/bundler loads html-minifier-terser via CommonJS require()
// even when future.faster.swcHtmlMinimizer is enabled. The vulnerable upstream
// html-minifier-terser package is replaced with this shim; SWC handles HTML
// minification for Velsu's docs build.
function minify() {
  throw new Error(
    'html-minifier-terser is disabled in this site build; enable future.faster.swcHtmlMinimizer in docusaurus.config.ts'
  );
}

module.exports = { minify };
