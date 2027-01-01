// Older Cheerio and css-select adapters import node predicates from domutils.
// v4 moved those exports to domhandler. Keep traversal on the patched v4 code.
module.exports = {...require('domhandler'), ...require('domutils-modern')};
