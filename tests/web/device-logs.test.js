const fs = require("fs"), assert = require("assert"), path = require("path");
const { JSDOM } = require("jsdom");
const root = path.join(__dirname, "../../src/web");
const html = fs.readFileSync(root + "/index.html", "utf8");
const core = fs.readFileSync(root + "/js/core.js", "utf8");
const devlogs = fs.readFileSync(root + "/js/devlogs.js", "utf8");
const terminal = fs.readFileSync(root + "/js/terminal.js", "utf8");

const section = (id) => { const a = html.indexOf(`id="${id}"`); const open = html.lastIndexOf("<div", a); let depth = 0, i = open; for (const m of html.slice(open).matchAll(/<(\/?)div\b/g)) { depth += m[1] ? -1 : 1; if (!depth) { i = open + m.index + 6; break; } } return html.slice(open, i); };
const arA = terminal.indexOf("const arabicRowsButton");
const arabicSrc = terminal.slice(arA, terminal.indexOf("\nsyncArabicRows();", arA) + "\nsyncArabicRows();".length);
const arabicButton = html.match(/<button[^>]*id="termArabicRows"[\s\S]*?<\/button>/)[0];
assert(arabicButton.includes('aria-pressed="false"'), "the Arabic button starts unpressed");

function boot(storage = {}) {
  const dom = new JSDOM(`<body>${section("logsPaneDevice")}${arabicButton}</body>`, { url: "http://localhost/", pretendToBeVisual: true });
  const w = dom.window;
  w.Element.prototype.scrollIntoView = () => {}; // jsdom has no layout
  for (const [k, v] of Object.entries(storage)) w.localStorage.setItem(k, v);
  const storeSrc = core.slice(core.indexOf("const store = {"), core.indexOf("function authExpired"));
  const calls = { api: [], toasts: [] };
  const env = {
    $: (s) => w.document.querySelector(s), $$: (s) => [...w.document.querySelectorAll(s)],
    h: (tag, props = {}, ...kids) => { const n = w.document.createElement(tag); for (const [k, v] of Object.entries(props || {})) { if (v == null || v === false) continue; if (k === "text") n.textContent = v; else n.setAttribute(k, v); } n.append(...kids.flat().filter(Boolean)); return n; },
    tr: (s) => s, formatBytes: (n) => `${n} B`, clipboardWrite: async () => true,
    toast: (m) => calls.toasts.push(m), currentDevice: () => ({ id: "d1" }),
    api: async (url) => { calls.api.push(url); return url.includes("/syslogs/read") ? { text: calls.text, truncated: false } : { files: [] }; },
    document: w.document, window: w, localStorage: w.localStorage,
  };
  const names = Object.keys(env);
  const load = (src) => new Function(...names, src)(...names.map((n) => env[n]));
  const store = new Function("localStorage", storeSrc + "; return store;")(w.localStorage);
  env.store = store; names.push("store");
  const run = (src, ret) => new Function(...names, `${src}; return ${ret};`)(...names.map((n) => env[n]));
  return { w, calls, env, store, run, };
}

(async () => {
  // Arabic display: off at first, a click turns it on and the choice survives a restart.
  let a = boot();
  const onFirst = a.run(arabicSrc, "arabicRowsOn()");
  assert.strictEqual(onFirst, false);
  assert.strictEqual(a.w.document.documentElement.dataset.arabicRows, "off");
  assert.strictEqual(a.w.document.querySelector("#termArabicRows").getAttribute("aria-pressed"), "false");
  a.w.document.querySelector("#termArabicRows").click();
  assert.strictEqual(a.w.localStorage.getItem("dcclite.termArabicRows"), "true");
  assert.strictEqual(a.w.document.documentElement.dataset.arabicRows, "on");
  assert.deepStrictEqual(a.calls.toasts, ["Arabic text display is on"]);
  const saved = a.w.localStorage.getItem("dcclite.termArabicRows");
  a = boot({ "dcclite.termArabicRows": saved });
  a.run(arabicSrc, "0");
  assert.strictEqual(a.w.document.documentElement.dataset.arabicRows, "on", "still on after a restart");
  a.w.document.querySelector("#termArabicRows").click();
  assert.strictEqual(a.w.localStorage.getItem("dcclite.termArabicRows"), "false");
  assert.strictEqual(a.w.document.documentElement.dataset.arabicRows, "off");

  // Device logs: coloured lines, search marks, Follow.
  const d = boot({ "dcclite.dl.lines": '"2000"' });
  d.calls.text = "boot ok\nWARNING: low memory\nFATAL error in plugin\nall fine\n";
  const { dl, dlRender, dlFollow } = d.run(devlogs.replace(/window\.DCC_I18N[\s\S]*$/, ""), "{ dl, dlRender, dlFollow }");
  assert.strictEqual(d.w.document.querySelector("#dlLines").value, "2000", "line count is remembered");
  dl.text = d.calls.text;
  dlRender();
  const rows = [...d.w.document.querySelectorAll("#dlText > span")];
  assert.deepStrictEqual(rows.map((r) => r.className), ["", "dl-warn", "dl-err", ""]);
  dl.query = "error"; dl.only = true;
  dlRender();
  assert.strictEqual(d.w.document.querySelectorAll("#dlText > span").length, 1);
  assert.strictEqual(d.w.document.querySelectorAll("#dlText mark").length, 1);
  d.w.document.querySelector("#dlFollow").click();
  assert.strictEqual(d.w.document.querySelector("#dlFollow").getAttribute("aria-pressed"), "true");
  dlFollow(false);
  assert.strictEqual(d.w.document.querySelector("#dlFollow").getAttribute("aria-pressed"), "false");
  console.log("device logs + Arabic toggle: all checks passed");
  process.exit(0);
})().catch((e) => { console.error(e); process.exit(1); });
