// The page's <div> tags must be balanced and the channel list must stay a sibling of the screen column;
// a stray closing tag once pushed the channel list out of place.
const fs = require("fs"), path = require("path"), assert = require("assert");
const html = fs.readFileSync(path.join(__dirname, "../../src/web/index.html"), "utf8").replace(/<!--[\s\S]*?-->/g, "").replace(/<(script|style)[\s\S]*?<\/\1>/g, "");
let depth = 0, channels = -1;
for (const m of html.matchAll(/<(\/?)div\b[^>]*>|<aside\b[^>]*id="channelPane"[^>]*>/g)) {
  if (m[0].startsWith("<aside")) { channels = depth; continue; }
  depth += m[1] ? -1 : 1;
  assert(depth >= 0, "extra closing </div> near: " + html.slice(Math.max(0, m.index - 80), m.index));
}
assert.strictEqual(depth, 0, "unbalanced <div> tags");
assert.strictEqual(channels, 1, "channel list must sit directly beside the screen column");
console.log("html structure: all checks passed");
