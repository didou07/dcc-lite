"use strict";
const term = {
  tabs: new Map(), active: "", groups: [], layoutSig: "",
  protocol: "telnet",
  fontSize: Math.max(9, Math.min(28, Number(store.get("termFont", 14)) || 14)),
  theme: store.get("termTheme", "black") === "light" ? "light" : "black",
};
const TERMINAL_KEYS = { "ctrl-c": "\u0003", "ctrl-d": "\u0004", tab: "\t", escape: "\u001b", up: "\u001b[A", down: "\u001b[B", right: "\u001b[C", left: "\u001b[D", home: "\u001b[H", end: "\u001b[F", pageup: "\u001b[5~", pagedown: "\u001b[6~" };
const COMMON_COMMANDS = [
  { id: "uptime", name: "Uptime", command: "uptime" },
  { id: "disk", name: "Disk usage", command: "df -h" },
  { id: "memory", name: "Memory", command: "free -m" },
  { id: "ip", name: "IP addresses", command: "ip -4 addr" },
  { id: "image", name: "Image version", command: "cat /etc/image-version 2>/dev/null; cat /etc/os-release 2>/dev/null" },
  { id: "ps", name: "Processes", command: "ps" },
  { id: "mount", name: "Mounted drives", command: "mount" },
  { id: "kernel", name: "Kernel", command: "uname -a" },
  { id: "cams", name: "Running softcams", command: "ps | grep -i -E 'oscam|ncam|cccam|gbox|mgcamd' | grep -v grep" },
  { id: "reload-bouquets", name: "Reload bouquets", command: "wget -qO- 'http://127.0.0.1/web/servicelistreload?mode=2'" },
  { id: "drop-caches", name: "Free memory caches", command: "sync; echo 3 > /proc/sys/vm/drop_caches" },
  { id: "hdd-free", name: "Recording disk space", command: "df -h /media/hdd /hdd 2>/dev/null" },
  { id: "reboot", name: "Reboot receiver", command: "reboot" },
];
const E2_SYSTEMD = "[ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1";
const E2_OPKG = "command -v opkg >/dev/null 2>&1";
const builtinCommands = () => [
  ...COMMON_COMMANDS.slice(0, 8),
  { id: "opkg", name: "Update package list", command: `if ${E2_OPKG}; then opkg update; else apt-get update; fi` },
  COMMON_COMMANDS[8],
  { id: "restart-gui", name: "Restart Enigma2 (GUI)", command: `if ${E2_SYSTEMD}; then systemctl restart enigma2; else init 4 && sleep 3 && init 3; fi` },
  { id: "kill-enigma2", name: "Force kill Enigma2 (restarts)", command: "killall -9 enigma2" },
  ...COMMON_COMMANDS.slice(9, 12),
  { id: "pkg-upgrade", name: "Upgrade packages", command: `if ${E2_OPKG}; then opkg upgrade; else apt-get upgrade -y; fi` },
  { id: "pkg-plugins", name: "Installed plugins", command: `if ${E2_OPKG}; then opkg list-installed | grep enigma2-plugin; else dpkg -l | grep enigma2-plugin; fi` },
  { id: "e2-status", name: "Enigma2 status", command: `if ${E2_SYSTEMD}; then systemctl status enigma2 --no-pager; else ps | grep -i enigma2 | grep -v grep; fi` },
  { id: "e2-logs", name: "Enigma2 log files", command: "ls -lt /home/root/logs/ /home/root/*crash*.log 2>/dev/null | head -20" },
  COMMON_COMMANDS[12],
];

function terminalTheme(name) {
  const dark = {
    black: "#3a434b", red: "#ff6b6b", green: "#5fd38d", yellow: "#f4c95d", blue: "#5db7ff", magenta: "#e3a46c", cyan: "#4fd8d8", white: "#dfe6eb",
    brightBlack: "#8b98a3", brightRed: "#ff8f8f", brightGreen: "#86e8ab", brightYellow: "#ffe08a", brightBlue: "#8ccdff", brightMagenta: "#f4bb88", brightCyan: "#86eded", brightWhite: "#ffffff",
  };
  if (name === "light") return { background: "#fbfcfc", foreground: "#101820", cursor: "#075985", cursorAccent: "#ffffff", selectionBackground: "#7fbbdc99",
    black: "#101820", red: "#b42318", green: "#176b3a", yellow: "#8a5a00", blue: "#0a5a9c", magenta: "#9a5a12", cyan: "#0e6f7a", white: "#d7dde1",
    brightBlack: "#52606b", brightRed: "#d92d20", brightGreen: "#1f8a4c", brightYellow: "#a86b00", brightBlue: "#0d72bd", brightMagenta: "#b86d18", brightCyan: "#118799", brightWhite: "#ffffff" };
  if (name === "black") return { ...dark, background: "#000000", foreground: "#f4f8fa", cursor: "#5eead4", cursorAccent: "#000000", selectionBackground: "#2f86b3aa" };
  return { ...dark, background: "#0b0e10", foreground: "#eef3f6", cursor: "#5eead4", cursorAccent: "#0b0e10", selectionBackground: "#2f86b3aa" };
}
const activeTab = () => term.tabs.get(term.active) || null;
const TERM_FONTS = {
  default: '"Cascadia Code", "Cascadia Mono", Consolas, "Liberation Mono", monospace',
  consolas: 'Consolas, "Liberation Mono", monospace',
  courier: '"Courier New", Courier, monospace',
  lucida: '"Lucida Console", Monaco, monospace',
  dejavu: '"DejaVu Sans Mono", "Liberation Mono", monospace',
  fira: '"Fira Code", "Fira Mono", monospace',
  jetbrains: '"JetBrains Mono", monospace',
  system: "monospace",
};
const TERM_CUSTOM_DEFAULT = { bg: "", fg: "", cursor: "", sel: "", font: "default", lineHeight: 1.25, weight: "500", cursorStyle: "bar", blink: true };
function loadTermCustom() {
  const raw = store.get("termCustom", {}), out = { ...TERM_CUSTOM_DEFAULT };
  if (!raw || typeof raw !== "object") return out;
  for (const key of ["bg", "fg", "cursor", "sel"]) if (/^#[0-9a-f]{6}$/i.test(raw[key] || "")) out[key] = raw[key];
  if (typeof raw.font === "string" && raw.font in TERM_FONTS) out.font = raw.font;
  const lineHeight = Number(raw.lineHeight);
  if (lineHeight >= 1 && lineHeight <= 2) out.lineHeight = lineHeight;
  if (["400", "500", "700"].includes(String(raw.weight))) out.weight = String(raw.weight);
  if (["bar", "block", "underline"].includes(raw.cursorStyle)) out.cursorStyle = raw.cursorStyle;
  if (typeof raw.blink === "boolean") out.blink = raw.blink;
  return out;
}
term.custom = loadTermCustom();
function terminalOptions() {
  const c = term.custom, theme = { ...terminalTheme(term.theme) };
  if (c.bg) { theme.background = c.bg; theme.cursorAccent = c.bg; }
  if (c.fg) theme.foreground = c.fg;
  if (c.cursor) theme.cursor = c.cursor;
  if (c.sel) theme.selectionBackground = `${c.sel}aa`;
  return {
    theme, fontFamily: TERM_FONTS[c.font] || TERM_FONTS.default, fontSize: term.fontSize, lineHeight: c.lineHeight,
    fontWeight: c.weight, cursorStyle: c.cursorStyle, cursorInactiveStyle: c.cursorStyle, cursorBlink: c.blink, minimumContrastRatio: c.bg || c.fg ? 1 : 4.5,
  };
}

function terminalInputChunks(data, maxBytes = 4096) {
  const encoder = new TextEncoder(), chunks = [];
  let chunk = "", bytes = 0;
  for (const character of data) {
    const size = encoder.encode(character).length;
    if (chunk && bytes + size > maxBytes) { chunks.push(chunk); chunk = ""; bytes = 0; }
    chunk += character; bytes += size;
  }
  if (chunk) chunks.push(chunk);
  return chunks;
}
function termSend(tab, data) {
  if (!tab || tab.socket?.readyState !== WebSocket.OPEN || typeof data !== "string" || !data) return false;
  try { for (const chunk of terminalInputChunks(data)) tab.socket.send(JSON.stringify({ type: "input", data: chunk })); return true; }
  catch (error) { toastError(error); return false; }
}
function replaceTerminalInput(tab, command, execute = false) {
  if (!tab || tab.state !== "connected" || typeof command !== "string" || !command) return false;

  const data = `\u0001\u000b${command}${execute ? "\r" : ""}`;
  if (!termSend(tab, data)) return false;

  tab.line = execute ? "" : command;
  tab.dirty = false;
  tab.histIndex = -1;
  tab.histDraft = "";
  return true;
}
function clearTerminal(tab) {
  if (!tab) return;
  const wipe = () => { tab.terminal.clear(); focusTab(tab); };
  if (termSend(tab, "\u0015")) window.setTimeout(wipe, 150);
  else wipe();
}
function bufferText(tab) {
  const buffer = tab.terminal.buffer.active, lines = [];
  for (let row = 0; row < buffer.length; row++) lines.push(buffer.getLine(row)?.translateToString(true) ?? "");
  while (lines.length && !lines[lines.length - 1]) lines.pop();
  return lines.join("\n");
}
function tabDimensions(tab) {
  try {
    const proposed = tab.fit.proposeDimensions?.();
    if (proposed?.cols && proposed?.rows) return { cols: Math.max(20, Math.min(240, proposed.cols)), rows: Math.max(5, Math.min(100, proposed.rows)) };
  } catch { }
  return { cols: Math.max(20, Math.min(240, tab.terminal.cols || 100)), rows: Math.max(5, Math.min(100, tab.terminal.rows || 30)) };
}
function fitTab(tab) {
  if (!tab || tab.screen.hidden || !tab.screen.clientWidth || !tab.screen.clientHeight) return;
  try {
    tab.fit.fit();
    const size = { cols: tab.terminal.cols, rows: tab.terminal.rows };
    if (tab.state === "connected" && tab.protocol === "telnet" && tab.socket?.readyState === WebSocket.OPEN && (tab.lastSize?.cols !== size.cols || tab.lastSize?.rows !== size.rows)) {
      tab.lastSize = size;
      tab.socket.send(JSON.stringify({ type: "resize", cols: size.cols, rows: size.rows }));
    }
  } catch { }
}

function tabTitle(tab) {
  if (tab.name) return tab.name;
  const device = deviceByID(tab.profileID);
  const same = [...term.tabs.values()].filter((t) => t.profileID === tab.profileID && t.protocol === tab.protocol);
  const index = same.indexOf(tab) + 1;
  return `${device ? device.name : "New tab"}${same.length > 1 ? ` #${index}` : ""}`;
}

const leaf = (tabId) => ({ kind: "leaf", tabId });
const treeHas = (node, id) => (node.kind === "leaf" ? node.tabId === id : treeHas(node.a, id) || treeHas(node.b, id));
function treeLeaves(node, out = []) { if (node.kind === "leaf") out.push(node.tabId); else { treeLeaves(node.a, out); treeLeaves(node.b, out); } return out; }
function treeSplit(node, id, dir, newId, before = false) {
  if (node.kind === "leaf") return node.tabId === id ? { kind: "split", dir, ratio: 0.5, a: before ? leaf(newId) : node, b: before ? node : leaf(newId) } : node;
  return { ...node, a: treeSplit(node.a, id, dir, newId, before), b: treeSplit(node.b, id, dir, newId, before) };
}
function treeRemove(node, id) {
  if (node.kind === "leaf") return node.tabId === id ? null : node;
  const a = treeRemove(node.a, id), b = treeRemove(node.b, id);
  if (!a) return b;
  if (!b) return a;
  return { ...node, a, b };
}
const treeShape = (node) => (node.kind === "leaf" ? node.tabId : `${node.dir}(${treeShape(node.a)},${treeShape(node.b)})`);
const groupOfTab = (id) => term.groups.find((g) => treeHas(g.root, id)) || null;
const groupLead = (group) => term.tabs.get(group.focus && treeHas(group.root, group.focus) ? group.focus : treeLeaves(group.root)[0]);
function setActive(id) {
  term.active = id;
  const group = groupOfTab(id);
  if (group) group.focus = id;
}

function renderTabs() {
  const list = $("#terminalTabs");
  list.replaceChildren();
  term.groups.forEach((group) => {
    const tab = groupLead(group);
    if (!tab) return;
    const count = treeLeaves(group.root).length, current = treeHas(group.root, term.active);
    const state = tab.state === "connected" ? "online" : tab.state === "connecting" ? "checking" : tab.state === "error" ? "error" : "unknown";
    const device = deviceByID(tab.profileID);
    list.append(h("div", { class: `tt${current ? " active" : ""}`, role: "tab", "aria-selected": String(current), dataset: { id: tab.id, color: device?.color || "" }, onClick: () => activateTab(tab.id),
      onDblclick: (event) => { event.preventDefault(); renameTab(tab); },
      onContextmenu: (event) => { event.preventDefault(); openTabMenu(tab, event.clientX, event.clientY); } },
      h("span", { class: "dot", dataset: { state } }),
      h("button", { class: "tt-label", type: "button", title: `${tabTitle(tab)} — ${protoName(tab.protocol)} · ${tab.host || "not connected"}`, text: tabTitle(tab) }),
      count > 1 ? h("span", { class: "tt-count", title: `${count} panels in this tab`, text: String(count) }) : null,
      iconButton("x", count > 1 ? `Close this tab and its ${count} panels` : "Close tab", (event) => { event.stopPropagation(); closeGroup(group); })));
  });
  layoutTerminals();
  updateTerminalBar();
}
async function closeGroup(group) { for (const id of treeLeaves(group.root)) await closeTab(id); }

function layoutTerminals() {
  const host = $("#terminalScreens");
  let layout = host.querySelector(":scope > .tlayout"), park = host.querySelector(":scope > .tparking");
  if (!layout) { layout = h("div", { class: "tlayout" }); host.append(layout); }
  if (!park) { park = h("div", { class: "tparking", hidden: true }); host.append(park); }
  const group = groupOfTab(term.active);
  const sig = group ? `${group.id}:${treeShape(group.root)}` : "";
  if (sig !== term.layoutSig) {
    term.layoutSig = sig;
    for (const tab of term.tabs.values()) { tab.screen.hidden = true; park.append(tab.screen); }
    layout.replaceChildren();
    if (group) layout.append(buildLayoutNode(group.root));
    requestAnimationFrame(() => { for (const id of group ? treeLeaves(group.root) : []) fitTab(term.tabs.get(id)); });
  }
  const many = group ? treeLeaves(group.root).length > 1 : false;
  layout.classList.toggle("multi", many);
  for (const tab of term.tabs.values()) {
    tab.screen.classList.toggle("focused", many && tab.id === term.active);
    const badge = tab.screen.parentElement?.querySelector(":scope > .tpane-badge");
    if (badge) {
      const device = deviceByID(tab.profileID);
      badge.dataset.state = tab.state;
      badge.dataset.color = device?.color || "";
      badge.querySelector(".tpane-name").textContent = tabTitle(tab);
    }
  }
}
function buildLayoutNode(node) {
  if (node.kind === "leaf") {
    const tab = term.tabs.get(node.tabId);
    const pane = h("div", { class: "tpane", dataset: { id: node.tabId } });
    tab.screen.hidden = false;
    pane.append(tab.screen,
      h("div", { class: "tpane-badge", dataset: { state: tab.state } },
        h("span", { class: "dot" }), h("span", { class: "tpane-name", text: tabTitle(tab) }),
        iconButton("x", "Close this panel (Ctrl+Shift+W)", (event) => { event.stopPropagation(); closeTab(tab.id); })));
    pane.addEventListener("pointerdown", () => { if (term.active !== tab.id) activateTab(tab.id); }, true);
    return pane;
  }
  const el = h("div", { class: `tsplit ${node.dir}` });
  const a = buildLayoutNode(node.a), b = buildLayoutNode(node.b);
  const apply = () => { a.style.flex = `${node.ratio} 1 0`; b.style.flex = `${1 - node.ratio} 1 0`; };
  apply();
  const bar = h("div", { class: "tbar", role: "separator", tabindex: "0", "aria-orientation": node.dir === "row" ? "vertical" : "horizontal", title: "Drag to resize (double-click to even out)" });
  bar.addEventListener("pointerdown", (event) => {
    event.preventDefault(); bar.setPointerCapture(event.pointerId); bar.classList.add("drag");
    const rect = el.getBoundingClientRect();
    const move = (e) => {
      const pos = node.dir === "row" ? (e.clientX - rect.left) / rect.width : (e.clientY - rect.top) / rect.height;
      node.ratio = Math.max(0.12, Math.min(0.88, pos)); apply();
    };
    const up = () => { bar.classList.remove("drag"); bar.removeEventListener("pointermove", move); bar.removeEventListener("pointerup", up); bar.removeEventListener("pointercancel", up); };
    bar.addEventListener("pointermove", move); bar.addEventListener("pointerup", up); bar.addEventListener("pointercancel", up);
  });
  bar.addEventListener("dblclick", () => { node.ratio = 0.5; apply(); });
  bar.addEventListener("keydown", (event) => {
    const step = event.key === (node.dir === "row" ? "ArrowRight" : "ArrowDown") ? 0.03 : event.key === (node.dir === "row" ? "ArrowLeft" : "ArrowUp") ? -0.03 : 0;
    if (!step) return;
    event.preventDefault(); node.ratio = Math.max(0.12, Math.min(0.88, node.ratio + step)); apply();
  });
  el.append(a, bar, b);
  return el;
}
function splitActive(dir, before = false) {
  const tab = activeTab();
  if (!tab) { createTerminalTab({ profileID: currentDevice()?.id || "", autoConnect: false }); return; }
  if (treeLeaves(groupOfTab(tab.id).root).length >= 8) { toast("A tab holds at most 8 panels"); return; }
  createTerminalTab({ profileID: tab.profileID, protocol: tab.protocol, port: tab.port, directory: tab.directory, split: { of: tab.id, dir, before }, autoConnect: !!tab.profileID });
}
function focusNeighbour(dir) {
  const group = groupOfTab(term.active);
  const ids = group ? treeLeaves(group.root) : [];
  if (ids.length < 2) return;
  const rect = (id) => term.tabs.get(id).screen.getBoundingClientRect();
  const from = rect(term.active), cx = from.left + from.width / 2, cy = from.top + from.height / 2;
  let best = null, bestScore = Infinity;
  for (const id of ids) {
    if (id === term.active) continue;
    const r = rect(id), x = r.left + r.width / 2, y = r.top + r.height / 2;
    const dx = x - cx, dy = y - cy;
    const ahead = dir === "left" ? dx < -4 : dir === "right" ? dx > 4 : dir === "up" ? dy < -4 : dy > 4;
    if (!ahead) continue;
    const score = dir === "left" || dir === "right" ? Math.abs(dx) + Math.abs(dy) * 2 : Math.abs(dy) + Math.abs(dx) * 2;
    if (score < bestScore) { bestScore = score; best = id; }
  }
  if (best) activateTab(best);
}
function updateTerminalBar() {
  const tab = activeTab();
  const state = tab?.state || "idle";
  const connected = state === "connected", busy = state === "connecting";
  $("#terminalDisconnect").hidden = true;
  $("#terminalPort").value = String(tab?.port || defaultPort(currentDevice(), term.protocol));
  $("#terminalPort").disabled = connected || busy;
  const statusText = !tab ? "No session" : connected ? `${tab.host || "Connected"} · ${protoName(tab.protocol)}` : busy ? (tab.reconnecting ? "Reconnecting…" : "Connecting…") : state === "error" ? (tab.error || "Connection error") : "Disconnected";
  $("#terminalStatus").dataset.state = connected ? "online" : busy ? "checking" : state === "error" ? "error" : "unknown";
  $("#terminalStatusText").textContent = statusText;
  $("#terminalStatusText").title = statusText;
  const connectBtn = $("#terminalConnect");
  connState(connectBtn, connected ? "on" : busy ? "busy" : state === "error" ? "error" : "off", connected ? `${statusText} — click to disconnect` : busy ? `${statusText} — click to cancel` : "Not connected — click to connect");
  connectBtn.disabled = !tab || (!connected && !busy && !deviceByID(tab.profileID));
  $("#terminalFiles").disabled = !tab || !deviceByID(tab.profileID);
  if (tab) tab.terminal.options.disableStdin = !connected;
}

function hardenTerminalInput(terminal) {
  const box = terminal.textarea;
  if (!box) return;
  const hints = {
    autocomplete: "off", autocorrect: "off", autocapitalize: "off", spellcheck: "false", writingsuggestions: "false",
    "aria-autocomplete": "none", "data-gramm": "false", "data-gramm_editor": "false", "data-enable-grammarly": "false",
    "data-lpignore": "true", "data-1p-ignore": "true", "data-form-type": "other", "data-bwignore": "true", name: "terminal-input",
  };
  for (const [name, value] of Object.entries(hints)) box.setAttribute(name, value);
}

// Arabic rows use plain spans so the browser orders the words (see .ar-row in app.css)
const ARABIC_ROW = /[\u0600-\u06FF\u0750-\u077F\uFB50-\uFDFF\uFE70-\uFEFF]/;
function arabicRows(screen, terminal) {
  const mark = (start, end) => {
    const rows = screen.querySelector(".xterm-rows")?.children;
    if (!rows) return;
    for (let i = Math.max(0, start); i <= end && i < rows.length; i++) rows[i].classList.toggle("ar-row", ARABIC_ROW.test(rows[i].textContent));
  };
  terminal.onRender(({ start, end }) => mark(start, end));
}

function createTerminalTab({ profileID = "", protocol = term.protocol, port = null, directory = "", initialCommand = "", autoConnect = true, split = null } = {}) {
  directory = directory || deviceByID(profileID)?.start_dir || "";
  if (!window.DCCXterm?.Terminal || !window.DCCXterm?.FitAddon) { toast("The bundled terminal engine could not be loaded.", "error"); return null; }
  const id = (crypto.randomUUID?.() || `t${Date.now()}${Math.random().toString(16).slice(2)}`).replace(/[^a-zA-Z0-9_-]/g, "");
  const screen = h("div", { class: "terminal-screen", id: `screen-${id}`, role: "tabpanel", hidden: true });
  let parking = $("#terminalScreens > .tparking");
  if (!parking) { parking = h("div", { class: "tparking", hidden: true }); $("#terminalScreens").append(parking); }
  parking.append(screen);
  const terminal = new window.DCCXterm.Terminal({
    cols: 100, rows: 30, cursorWidth: 2, cursorInactiveStyle: "bar", scrollback: 8000,
    fontWeightBold: "700", rightClickSelectsWord: false, allowTransparency: false,
    ...terminalOptions(),
  });
  const fit = new window.DCCXterm.FitAddon();
  terminal.loadAddon(fit);
  terminal.open(screen);
  hardenTerminalInput(terminal);
  arabicRows(screen, terminal);
  terminal.options.disableStdin = true;
  terminal.textarea?.addEventListener("focus", () => { if (term.tabs.has(id) && term.active !== id) activateTab(id); });
  const tab = {
    id, profileID, protocol, port: port || defaultPort(deviceByID(profileID), protocol), directory, initialCommand,
    screen, terminal, fit, decoder: new TextDecoder("utf-8"), socket: null, sessionID: "", state: "disconnected", host: "", error: "",
    lastSize: null, manualOff: !autoConnect, subs: [], observer: null, findRow: -1, name: "", line: "", dirty: false, histIndex: -1, histDraft: "", selTimer: 0,
    wsPath: "", rx: 0, sessionEnded: false, reconnecting: false, watchdog: 0, wake: null, lastRx: 0, pingSentAt: 0,
  };
  tab.subs.push(terminal.onData((data) => { if (tab.state === "connected") { tab.alt = null; trackTypedInput(tab, data); termSend(tab, data); } }));
  tab.subs.push(terminal.onResize(({ cols, rows }) => {
    if (tab.state !== "connected" || tab.protocol !== "telnet" || tab.socket?.readyState !== WebSocket.OPEN) return;
    if (tab.lastSize?.cols === cols && tab.lastSize?.rows === rows) return;
    tab.lastSize = { cols, rows };
    tab.socket.send(JSON.stringify({ type: "resize", cols, rows }));
  }));
  terminal.attachCustomKeyEventHandler((event) => {
    if (event.type !== "keydown") return true;
    if (event.ctrlKey && event.shiftKey && event.key.toLowerCase() === "t") { event.preventDefault(); newTabFromActive(); return false; }
    const key = event.key.toLowerCase();
    if (event.ctrlKey && event.shiftKey && !event.altKey && key === "d") { event.preventDefault(); splitActive("row"); return false; }
    if (event.ctrlKey && event.shiftKey && !event.altKey && key === "e") { event.preventDefault(); splitActive("col"); return false; }
    if (event.ctrlKey && event.shiftKey && !event.altKey && key === "w") { event.preventDefault(); closeTab(tab.id); return false; }
    if (event.altKey && event.shiftKey && !event.ctrlKey && event.key.startsWith("Arrow")) { event.preventDefault(); focusNeighbour(event.key.slice(5).toLowerCase()); return false; }
    if (tab.alt && (event.key === "ArrowUp" || event.key === "ArrowDown") && !event.ctrlKey && !event.altKey && !event.shiftKey && !event.metaKey) {
      event.preventDefault();
      const n = tab.alt.lines.length;
      tab.alt.index = (tab.alt.index + (event.key === "ArrowDown" ? 1 : n - 1)) % n;
      if (replaceTerminalInput(tab, tab.alt.lines[tab.alt.index])) toast(`Option ${tab.alt.index + 1} of ${n} — ↑/↓ to switch, Enter to run`);
      return false;
    }
    if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !event.ctrlKey && !event.altKey && !event.shiftKey && !event.metaKey && canRecallHistory(tab)) {
      event.preventDefault(); historyStep(tab, event.key === "ArrowUp" ? 1 : -1); return false;
    }
    if (event.ctrlKey && event.shiftKey && key === "c") { event.preventDefault(); copyTerminal(); return false; }
    if (event.ctrlKey && event.shiftKey && key === "h") { event.preventDefault(); openHistory(); return false; }
    if (event.ctrlKey && !event.shiftKey && !event.altKey && (key === "c" || key === "insert") && terminal.hasSelection()) { event.preventDefault(); copyTerminal(); return false; }
    if ((event.ctrlKey && key === "v") || (event.shiftKey && key === "insert")) return false;
    if (event.altKey && !event.ctrlKey && !event.shiftKey && /^[1-9]$/.test(event.key)) { event.preventDefault(); switchTabByNumber(Number(event.key)); return false; }
    return true;
  });
  if (typeof ResizeObserver !== "undefined") { tab.observer = new ResizeObserver(() => fitTab(tab)); tab.observer.observe(screen); }
  screen.addEventListener("click", () => { if (term.active !== tab.id) activateTab(tab.id); else focusTab(tab); });
  screen.addEventListener("contextmenu", (event) => {
    event.preventDefault(); event.stopPropagation();
    if (event.shiftKey) { openTerminalMenu(tab, event.clientX, event.clientY); return; }
    if (terminal.hasSelection()) copyTerminal();
    else pasteIntoTerminal(tab);
  }, true);
  tab.subs.push(terminal.onSelectionChange(() => {
    if (!store.get("termCopyOnSelect", false)) return;
    window.clearTimeout(tab.selTimer);
    tab.selTimer = window.setTimeout(() => { const text = terminal.getSelection(); if (text) clipboardWrite(text); }, 200);
  }));
  screen.addEventListener("wheel", (event) => {
    if (!event.ctrlKey) return;
    event.preventDefault();
    term.fontSize = Math.max(9, Math.min(28, term.fontSize + (event.deltaY < 0 ? 1 : -1)));
    applyTerminalLook();
  }, { passive: false });
  terminal.writeln("DCC Lite · Terminal");
  term.tabs.set(id, tab);
  const host = split ? groupOfTab(split.of) : null;
  if (host) { host.root = treeSplit(host.root, split.of, split.dir, id, !!split.before); }
  else term.groups.push({ id: `g${id}`, root: leaf(id), focus: id });
  setActive(id);
  renderTabs();
  globalThis.DccCommandPanel?.refreshHistory();
  requestAnimationFrame(() => { fitTab(tab); if (profileID && autoConnect) connectTab(tab); else terminal.writeln(profileID ? "Press Connect to sign in." : "Choose a device, then press Connect."); });
  return tab;
}
function newTabFromActive() {
  const tab = activeTab(), device = currentDevice();
  const profileID = tab?.profileID || device?.id || "";
  if (!profileID) { toast("Add a device first"); showView("devices"); return; }
  createTerminalTab({ profileID, protocol: tab?.protocol || term.protocol, port: tab?.port });
}
function focusTab(tab = activeTab()) {
  if (!tab || tab.id !== term.active || view.current !== "terminal") return;
  tab.terminal.options.disableStdin = tab.state !== "connected";
  tab.terminal.focus();
}
function activateTab(id) {
  if (!term.tabs.has(id)) return;
  setActive(id);
  const tab = activeTab();
  const device = deviceByID(tab.profileID);
  if (device && device.id !== devices.currentID) { devices.currentID = device.id; store.set("device", device.id); $("#deviceSelect").value = device.id; updateDeviceDot(); renderDeviceGrid(); fileDisconnect(true); }
  globalThis.DccCommandPanel?.refreshSystem?.();
  renderTabs();
  globalThis.DccCommandPanel?.refreshHistory();
  requestAnimationFrame(() => { fitTab(tab); focusTab(tab); });
}
async function closeTab(id) {
  const tab = term.tabs.get(id);
  if (!tab) return;
  const group = groupOfTab(id);
  const order = group ? treeLeaves(group.root) : [];
  await dropSession(tab);
  tab.observer?.disconnect();
  tab.subs.forEach((s) => s?.dispose?.());
  tab.terminal.dispose();
  tab.screen.remove();
  term.tabs.delete(id);
  let next = "";
  if (group) {
    const rest = treeRemove(group.root, id);
    if (rest) { group.root = rest; const left = treeLeaves(rest); next = left[Math.min(order.indexOf(id), left.length - 1)] || left[0]; group.focus = next; }
    else {
      const at = term.groups.indexOf(group);
      term.groups.splice(at, 1);
      const other = term.groups[at] || term.groups[at - 1];
      next = other ? groupLead(other)?.id || "" : "";
    }
  }
  if (term.active === id) { if (next) setActive(next); else term.active = ""; }
  term.layoutSig = "";
  if (!term.tabs.size) { const d = currentDevice(); createTerminalTab({ profileID: d?.id || "", protocol: term.protocol, autoConnect: false }); return; }
  renderTabs();
  requestAnimationFrame(() => { fitTab(activeTab()); focusTab(); });
}
function closeTabsOfDevice(profileID) {
  for (const tab of [...term.tabs.values()]) if (tab.profileID === profileID) closeTab(tab.id);
}
async function dropSession(tab) {
  const socket = tab.socket, sessionID = tab.sessionID;
  tab.socket = null; tab.sessionID = ""; tab.reconnecting = false;
  window.clearInterval(tab.watchdog); tab.wake?.();
  if (socket && socket.readyState === WebSocket.OPEN) { try { socket.send(JSON.stringify({ type: "close" })); } catch { } socket.close(); }
  else if (socket && socket.readyState !== WebSocket.CLOSED) socket.close();
  if (sessionID) await api(`/api/v1/terminal/sessions/${encodeURIComponent(sessionID)}`, { method: "DELETE" }).catch(() => {});
}
function setTabState(tab, state, message = "") {
  tab.state = state;
  tab.error = state === "error" ? message : "";
  if (message) tab.terminal.writeln(`\r\n[${message}]`);
  renderTabs();
  if (state === "error" && message) toast(message, "error");
}

const RECONNECT_DELAYS = [400, 1000, 2000, 3000, 5000];
const RECONNECT_WINDOW_MS = 170 * 60 * 1000;
const PING_EVERY_MS = 15000;

function openTerminalSocket(tab) {
  const url = new URL(tab.wsPath, window.location.href);
  url.protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
  if (tab.rx > 0) url.searchParams.set("offset", String(tab.rx));
  const socket = new WebSocket(url);
  tab.socket = socket;
  return new Promise((resolve, reject) => {
    const fail = (message) => { window.clearTimeout(timeout); if (tab.socket === socket) tab.socket = null; try { socket.close(); } catch { } reject(new Error(message)); };
    const timeout = window.setTimeout(() => fail("The terminal connection timed out."), 8000);
    socket.addEventListener("open", () => { window.clearTimeout(timeout); resolve(socket); }, { once: true });
    socket.addEventListener("error", () => fail("Could not open the terminal connection."), { once: true });
  });
}

function wireTerminalSocket(tab, socket) {
  tab.lastRx = performance.now(); tab.pingSentAt = 0;
  socket.addEventListener("message", (event) => {
    if (tab.socket !== socket) return;
    tab.lastRx = performance.now();
    let message;
    try { message = JSON.parse(event.data); } catch { return; }
    if (message.type === "output") {
      try {
        const bytes = Uint8Array.from(atob(message.data || ""), (c) => c.charCodeAt(0));
        tab.rx = Number.isFinite(message.end) ? message.end : tab.rx + bytes.length;
        tab.terminal.write(tab.decoder.decode(bytes, { stream: true }));
      } catch { tab.terminal.writeln("\r\n[Invalid terminal output]"); }
    } else if (message.type === "notice") toast(message.message);
    else if (message.type === "closed") { tab.sessionEnded = true; setTabState(tab, "disconnected", "Session closed by the device"); }
  });
  socket.addEventListener("close", () => {
    if (tab.socket !== socket) return;
    tab.socket = null;
    window.clearInterval(tab.watchdog);
    tab.terminal.write(tab.decoder.decode());
    if (tab.state === "connected" && !tab.sessionEnded && !tab.manualOff) reconnectTab(tab);
    else { tab.sessionID = ""; if (tab.state === "connected") setTabState(tab, "disconnected", "Disconnected"); }
  });
  window.clearInterval(tab.watchdog);
  tab.watchdog = window.setInterval(() => probeTab(tab, socket), PING_EVERY_MS);
}
function probeTab(tab, socket) {
  if (tab.socket !== socket) { window.clearInterval(tab.watchdog); return; }
  if (document.hidden) return;
  const now = performance.now();
  if (tab.pingSentAt && tab.lastRx < tab.pingSentAt && now - tab.pingSentAt > 15000) { abandonSocket(tab); return; }
  if (socket.readyState !== WebSocket.OPEN) return;
  tab.pingSentAt = now;
  try { socket.send(JSON.stringify({ type: "ping" })); } catch { abandonSocket(tab); }
}
function abandonSocket(tab) {
  const socket = tab.socket;
  tab.socket = null;
  window.clearInterval(tab.watchdog);
  try { socket?.close(); } catch { }
  if (tab.state === "connected" && !tab.sessionEnded && !tab.manualOff) reconnectTab(tab);
}
function reconnectWait(tab, ms) {
  return new Promise((resolve) => {
    const timer = window.setTimeout(done, ms);
    function done() { window.clearTimeout(timer); tab.wake = null; resolve(); }
    tab.wake = done;
  });
}
async function reconnectTab(tab) {
  if (tab.reconnecting) return;
  tab.reconnecting = true;
  const began = Date.now();
  tab.terminal.write("\r\n[Connection lost — reconnecting…]\r\n");
  setTabState(tab, "connecting");
  for (let attempt = 0; ; attempt += 1) {
    if (!term.tabs.has(tab.id) || tab.manualOff || !tab.sessionID) { tab.reconnecting = false; return; }
    if (Date.now() - began > RECONNECT_WINDOW_MS) {
      tab.reconnecting = false; tab.sessionID = "";
      setTabState(tab, "disconnected", "Could not reconnect. Press Connect to start a new session");
      return;
    }
    await reconnectWait(tab, RECONNECT_DELAYS[Math.min(attempt, RECONNECT_DELAYS.length - 1)]);
    if (!term.tabs.has(tab.id) || tab.manualOff || !tab.sessionID) { tab.reconnecting = false; return; }
    try {
      const status = await fetch(`/api/v1/terminal/sessions/${encodeURIComponent(tab.sessionID)}`, { cache: "no-store" });
      if (authExpired(status.status)) return;
      if (status.status === 404) {
        tab.reconnecting = false; tab.sessionID = "";
        setTabState(tab, "disconnected", "Session ended. Press Connect.");
        return;
      }
      if (!status.ok) throw new Error(`Status ${status.status}`);
      const socket = await openTerminalSocket(tab);
      if (!term.tabs.has(tab.id) || tab.manualOff || tab.socket !== socket) { socket.close(); tab.reconnecting = false; return; }
      tab.reconnecting = false; tab.lastSize = null;
      wireTerminalSocket(tab, socket);
      setTabState(tab, "connected", "Reconnected");
      fitTab(tab);
      requestAnimationFrame(() => focusTab(tab));
      return;
    } catch { }
  }
}
function wakeReconnects() { for (const tab of term.tabs.values()) tab.wake?.(); }
window.addEventListener("online", wakeReconnects);
document.addEventListener("visibilitychange", () => {
  if (document.hidden) return;
  wakeReconnects();
  for (const tab of term.tabs.values()) if (tab.socket?.readyState === WebSocket.OPEN) { tab.pingSentAt = 0; probeTab(tab, tab.socket); }
});

async function connectTab(tab) {
  if (!tab || tab.state === "connecting" || tab.state === "connected") return;
  const device = deviceByID(tab.profileID);
  if (!device) { toast("Choose a device first"); return; }
  const port = Number(tab.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) { toast("Enter a valid port", "error"); return; }
  tab.manualOff = false;
  tab.decoder = new TextDecoder("utf-8"); tab.lastSize = null;
  tab.terminal.reset();
  tab.terminal.writeln(`Connecting to ${device.host} (${protoName(tab.protocol)} ${port})…`);
  setTabState(tab, "connecting");
  const size = tabDimensions(tab);
  const payload = { profile_id: device.id, protocol: tab.protocol, port, columns: size.cols, rows: size.rows };
  if (tab.directory) payload.initial_directory = tab.directory;
  if (tab.initialCommand) payload.initial_command = tab.initialCommand;
  try {
    const created = await post("/api/v1/terminal/sessions", payload);
    if (!term.tabs.has(tab.id)) { api(`/api/v1/terminal/sessions/${encodeURIComponent(created.session.id)}`, { method: "DELETE" }).catch(() => {}); return; }
    tab.sessionID = created.session.id;
    tab.host = created.session.host || device.host;
    tab.wsPath = created.websocket;
    tab.rx = 0; tab.sessionEnded = false; tab.reconnecting = false;
    const socket = await openTerminalSocket(tab);
    if (!term.tabs.has(tab.id) || tab.socket !== socket) { socket.close(); return; }
    tab.initialCommand = ""; tab.directory = "";
    setTabState(tab, "connected");
    fitTab(tab);
    wireTerminalSocket(tab, socket);
    requestAnimationFrame(() => focusTab(tab));
  } catch (error) {
    await dropSession(tab);
    setTabState(tab, "error", error.message);
  }
}
async function disconnectTab(tab) {
  if (!tab) return;
  tab.manualOff = true;
  await dropSession(tab);
  setTabState(tab, "disconnected", "Disconnected");
}
function terminalEnter() {
  const device = currentDevice();
  if (!window.DCCXterm) { window.setTimeout(terminalEnter, 80); return; }
  if (device) {
    const own = [...term.tabs.values()].filter((t) => t.profileID === device.id);
    const current = activeTab();
    if (!current || current.profileID !== device.id) {
      if (own.length) { setActive(own[own.length - 1].id); renderTabs(); }
      else createTerminalTab({ profileID: device.id, protocol: term.protocol, port: defaultPort(device, term.protocol) });
    }
  } else if (!term.tabs.size) createTerminalTab({ profileID: "", autoConnect: false });
  renderTabs();
  requestAnimationFrame(() => { fitTab(activeTab()); focusTab(); });
}

$("#terminalNewTab").addEventListener("click", newTabFromActive);
$("#termSplitRight").addEventListener("click", () => splitActive("row"));
$("#termSplitDown").addEventListener("click", () => splitActive("col"));
$("#termSplitLeft").addEventListener("click", () => splitActive("row", true));
$("#termSplitUp").addEventListener("click", () => splitActive("col", true));
$("#terminalLauncher").addEventListener("click", (event) => {
  const rect = event.currentTarget.getBoundingClientRect();
  const items = [{ heading: "Open in a new tab" }];
  const sorted = sortedSites();
  if (!sorted.length) items.push({ label: "No saved devices yet", disabled: true });
  let lastGroup = null;
  for (const site of sorted) {
    const g = site.group || "";
    if (g !== lastGroup && g) items.push({ heading: g });
    lastGroup = g;
    items.push({ label: `${site.favorite ? "★ " : ""}${site.name}`, icon: "terminal", sub: site.host, run: () => createTerminalTab({ profileID: site.id, protocol: term.protocol, port: defaultPort(site, term.protocol), directory: site.start_dir || "" }) });
  }
  items.push("-", { label: "Manage saved devices…", icon: "devices", run: () => showView("devices") });
  openMenu(items, rect.left, rect.bottom + 4);
});
$("#terminalConnect").addEventListener("click", () => { const tab = activeTab(); if (tab?.state === "connected" || tab?.state === "connecting") disconnectTab(tab); else connectTab(tab); });
$("#terminalDisconnect").addEventListener("click", () => disconnectTab(activeTab()));
$("#terminalPort").addEventListener("change", () => { const tab = activeTab(); if (tab) tab.port = Number($("#terminalPort").value); });
$("#terminalFiles").addEventListener("click", () => { const tab = activeTab(); if (tab?.profileID) openDevice(tab.profileID, "files"); });
$$("#quickKeys button").forEach((button) => button.addEventListener("click", () => {
  const tab = activeTab(), key = button.dataset.key;
  if ((key === "up" || key === "down") && canRecallHistory(tab)) historyStep(tab, key === "up" ? 1 : -1);
  else termSend(tab, TERMINAL_KEYS[key]);
  focusTab(tab);
}));

async function copyTerminal() {
  const tab = activeTab();
  if (!tab) return;
  const selected = tab.terminal.getSelection();
  const ok = await clipboardWrite(selected || bufferText(tab));
  if (ok) { toast(selected ? "Selection copied" : "All output copied"); tab.terminal.clearSelection(); }
  else toast("Copy was blocked by the browser.", "error");
  focusTab(tab);
}
function openPasteBox(tab) {
  const dialog = $("#pasteDialog");
  $("#pasteText").value = "";
  openDialog(dialog);
  $("#pasteText").focus();
  const done = () => { dialog.removeEventListener("close", done); focusTab(tab); };
  dialog.addEventListener("close", done);
}
$("#pasteForm").addEventListener("submit", () => {
  const tab = activeTab(), text = $("#pasteText").value;
  if (window.termPasteHook) { if (text) window.termPasteHook(text); return; }
  if (tab && tab.state === "connected" && text) tab.terminal.paste(text);
});
$("#pasteCancel").addEventListener("click", () => $("#pasteDialog").close());
async function pasteIntoTerminal(tab = activeTab()) {
  if (!tab || tab.state !== "connected") { toast("Connect first"); return; }
  const text = await clipboardRead();
  if (text === null) { openPasteBox(tab); return; }
  if (text) tab.terminal.paste(text);
  focusTab(tab);
}
$("#termCopy").addEventListener("click", copyTerminal);
$("#termPaste").addEventListener("click", () => pasteIntoTerminal());

function openTerminalMenu(tab, x, y) {
  const connected = tab.state === "connected";
  openMenu([
    { label: "Copy", icon: "copy", sub: "Ctrl+Shift+C", disabled: !tab.terminal.hasSelection(), run: copyTerminal },
    { label: "Paste", icon: "paste", sub: "Ctrl+V", disabled: !connected, run: () => pasteIntoTerminal(tab) },
    { label: "Select all", icon: "select", run: () => { tab.terminal.selectAll(); } },
    { label: store.get("termCopyOnSelect", false) ? "✓ Copy when selecting" : "Copy when selecting", icon: "copy", run: () => { store.set("termCopyOnSelect", !store.get("termCopyOnSelect", false)); toast(store.get("termCopyOnSelect", false) ? "Selected text is copied automatically" : "Automatic copy is off"); } },
    "-",
    { label: "History…", icon: "history", sub: "Ctrl+Shift+H", run: openHistory },
    { label: "Copy all output", icon: "copy", run: () => { tab.terminal.clearSelection(); copyTerminal(); } },
    { label: "Clear screen", icon: "eraser", run: () => clearTerminal(tab) },
  ], x, y, { keepFocus: true });
}

async function renameTab(tab) {
  const value = await ask({ title: "Rename terminal tab", label: "Name (leave empty for the automatic name)", value: tab.name, ok: "Rename", validate: (v) => (v.length > 40 ? "Use at most 40 characters." : "") });
  if (value === null || value === undefined) return;
  tab.name = value.trim().slice(0, 40);
  renderTabs();
  focusTab(tab);
}
function openTabMenu(tab, x, y) {
  const group = groupOfTab(tab.id);
  const panels = group ? treeLeaves(group.root).length : 1;
  const others = term.groups.filter((g) => g !== group);
  openMenu([
    { label: "Rename…", icon: "edit", run: () => renameTab(tab) },
    { label: "Duplicate tab", icon: "copy", disabled: !tab.profileID, run: () => createTerminalTab({ profileID: tab.profileID, protocol: tab.protocol, port: tab.port }) },
    "-",
    { label: "Split right", icon: "split-h", sub: "Ctrl+Shift+D", run: () => { activateTab(tab.id); splitActive("row"); } },
    { label: "Split down", icon: "split-v", sub: "Ctrl+Shift+E", run: () => { activateTab(tab.id); splitActive("col"); } },
    { label: "Split left", icon: "term-split-l", run: () => { activateTab(tab.id); splitActive("row", true); } },
    { label: "Split up", icon: "term-split-u", run: () => { activateTab(tab.id); splitActive("col", true); } },
    { label: "Close this panel", icon: "x", sub: "Ctrl+Shift+W", disabled: panels < 2, run: () => closeTab(tab.id) },
    "-",
    { label: panels > 1 ? "Close tab and all its panels" : "Close tab", icon: "x", run: () => group && closeGroup(group) },
    { label: "Close other tabs", icon: "x", disabled: !others.length, danger: true, run: () => others.forEach((g) => closeGroup(g)) },
  ], x, y);
}
function switchTabByNumber(number) {
  const group = term.groups[number - 1];
  const tab = group && groupLead(group);
  if (tab) activateTab(tab.id);
}
$("#terminalTabList").addEventListener("click", (event) => {
  const rect = event.currentTarget.getBoundingClientRect();
  openMenu([{ heading: "Terminal tabs" }, ...term.groups.map((group, index) => {
    const tab = groupLead(group), count = treeLeaves(group.root).length;
    const status = { connected: "Connected", connecting: "Connecting…", error: "Failed" }[tab.state] || "";
    return {
      label: `${tabTitle(tab)}${count > 1 ? `  (${count} panels)` : ""}`,
      icon: treeHas(group.root, term.active) ? "record" : "terminal",
      sub: [status, index < 9 ? `Alt+${index + 1}` : ""].filter(Boolean).join(" · "),
      run: () => activateTab(tab.id),
    };
  })], rect.left, rect.bottom + 4);
});


const HISTORY_MAX = 300;
const historyKey = (profileID) => `cmdhist.${profileID || "none"}`;
function loadHistory(profileID) {
  const list = store.get(historyKey(profileID), []);
  return Array.isArray(list) ? list.filter((c) => typeof c === "string" && c) : [];
}
function rememberCommand(profileID, command) {
  if (!profileID || !command || command.length > 500) return;
  const list = loadHistory(profileID).filter((c) => c !== command);
  list.unshift(command);
  store.set(historyKey(profileID), list.slice(0, HISTORY_MAX));
}
function trackTypedInput(tab, data) {
  if (data.startsWith("\u001b")) { tab.dirty = true; return; }
  tab.histIndex = -1;
  const single = data === "\r" || data === "\n";
  for (const ch of data) {
    if (ch === "\r" || ch === "\n") {
      const command = tab.line.trim();
      const wasDirty = tab.dirty || tab.line !== tab.line.trimStart();
      tab.line = ""; tab.dirty = false;
      if (!command || wasDirty || command.length < 2) continue;
      if (single && !echoedOnScreen(tab, command)) continue;
      if (/^(passw(or)?d|login)\s*:?$/i.test(command)) continue;
      rememberCommand(tab.profileID, command);
    } else if (ch === "\u007f" || ch === "\b") tab.line = tab.line.slice(0, -1);
    else if (ch === "\u0003" || ch === "\u0015" || ch === "\u0004") { tab.line = ""; tab.dirty = false; }
    else if (ch === "\t") tab.dirty = true;
    else if (ch >= " ") tab.line += ch;
  }
}
function echoedOnScreen(tab, command) {
  try {
    const buffer = tab.terminal.buffer.active;
    const text = (buffer.getLine(buffer.baseY + buffer.cursorY)?.translateToString(true) || "").trimEnd();
    if (/(pass(word|phrase|wd)?|login|user ?name)[^#$>%]*:\s*$/i.test(text)) return false;
    return text.endsWith(command.slice(-Math.min(command.length, 4)));
  } catch { return false; }
}
function canRecallHistory(tab) {
  return Boolean(tab) && tab.state === "connected" && view.current === "terminal" && tab.terminal.buffer.active.type !== "alternate";
}
function historyStep(tab, direction) {
  if (!tab || typeof tab !== "object" || !tab.terminal || typeof tab.profileID !== "string") return;
  const line = typeof tab.line === "string" ? tab.line : "";
  const list = loadHistory(tab.profileID);
  if (tab.histIndex < 0 && direction > 0) tab.histDraft = tab.dirty ? "" : line;
  const next = tab.histIndex + direction;
  if (next < -1 || next >= list.length) return;
  const text = next === -1 ? tab.histDraft : list[next];
  const erase = tab.dirty ? "\u0005\u0015" : "\u007f".repeat([...line].length);
  termSend(tab, erase + text);
  tab.line = text; tab.dirty = false; tab.histIndex = next;
}
function renderHistory() {
  const tab = activeTab();
  $("#histSub").textContent = tab ? `${deviceByID(tab.profileID)?.name || "This tab"} — most recent first` : "No active terminal session";
  const filter = $("#histFilter").value.trim().toLowerCase();
  const all = loadHistory(tab?.profileID);
  const list = (filter ? all.filter((c) => c.toLowerCase().includes(filter)) : all).slice(0, 100);
  const box = $("#histList");
  box.replaceChildren();
  if (!list.length) { box.append(h("div", { class: "hist-empty", text: all.length ? "No command matches." : "No commands yet." })); return list; }
  for (const command of list) {
    box.append(h("div", { class: "hist-item", role: "listitem" },
      h("button", { class: "hist-cmd", type: "button", title: command, text: command, onClick: () => useHistoryCommand(command, false) }),
      iconButton("play", "Run now", () => useHistoryCommand(command, true)),
      iconButton("trash", "Remove from history", () => {
        const profileID = activeTab()?.profileID;
        store.set(historyKey(profileID), loadHistory(profileID).filter((c) => c !== command));
        renderHistory();
      })));
  }
  return list;
}
function useHistoryCommand(command, run) {
  const tab = activeTab();
  if (!tab || tab.state !== "connected") { toast("Connect first"); return; }
  if (!replaceTerminalInput(tab, command, run)) return;
  if (run) rememberCommand(tab.profileID, command);
  focusTab(tab);
}
function openHistory() {
  $("#histFilter").value = "";
  globalThis.DccCommandPanel?.show("history", true);
  renderHistory();
}
$("#histFilter").addEventListener("input", renderHistory);
$("#histFilter").addEventListener("keydown", (event) => {
  if (event.key !== "Enter") return;
  event.preventDefault();
  const first = $("#histList .hist-cmd")?.title;
  if (first) useHistoryCommand(first, event.shiftKey);
});
$("#histClear").addEventListener("click", async () => {
  const tab = activeTab();
  if (!tab || !loadHistory(tab.profileID).length) return;
  if (await ask({ title: "Clear the command history of this device?", input: false, ok: "Clear", danger: true })) { store.set(historyKey(tab.profileID), []); renderHistory(); }
});
$("#termClear").addEventListener("click", () => clearTerminal(activeTab()));
$("#termSave").addEventListener("click", () => {
  const tab = activeTab();
  if (!tab) return;
  const url = URL.createObjectURL(new Blob([bufferText(tab)], { type: "text/plain;charset=utf-8" }));
  const link = h("a", { href: url, download: `dcc-lite-${(tab.host || "terminal").replace(/[^a-zA-Z0-9_.-]/g, "_")}-${new Date().toISOString().replace(/[:.]/g, "-")}.txt` });
  document.body.append(link); link.click(); link.remove(); URL.revokeObjectURL(url);
  toast("Output saved");
});
function applyTerminalLook() {
  const options = terminalOptions(), frame = $("#terminalFrame");
  $("#termFontLabel").textContent = String(term.fontSize);
  for (const b of $$("#termTheme .term-swatch")) b.setAttribute("aria-checked", String(b.dataset.v === term.theme));
  frame.dataset.theme = term.theme;
  frame.style.background = term.custom.bg || "";
  for (const tab of term.tabs.values()) for (const [key, value] of Object.entries(options)) tab.terminal.options[key] = value;
  fitTab(activeTab());
  store.set("termFont", term.fontSize); store.set("termTheme", term.theme); store.set("termCustom", term.custom);
}
$("#termFontDown").addEventListener("click", () => { term.fontSize = Math.max(9, term.fontSize - 1); applyTerminalLook(); });
$("#termFontUp").addEventListener("click", () => { term.fontSize = Math.min(28, term.fontSize + 1); applyTerminalLook(); });
$("#termTheme").addEventListener("click", (event) => {
  const pick = event.target.closest(".term-swatch");
  if (!pick) return;
  term.theme = pick.dataset.v;
  Object.assign(term.custom, { bg: "", fg: "", cursor: "", sel: "" });
  applyTerminalLook();
});

const TERM_CFG_COLORS = { bg: "#termCfgBg", fg: "#termCfgFg", cursor: "#termCfgCursor", sel: "#termCfgSel" };
function termCfgPaint() {
  const o = terminalOptions(), preview = $("#termCfgPreview");
  Object.assign(preview.style, { background: o.theme.background, color: o.theme.foreground, fontFamily: o.fontFamily, fontSize: `${o.fontSize}px`, lineHeight: String(o.lineHeight), fontWeight: o.fontWeight });
  const caret = $("#termCfgCaret");
  caret.style.setProperty("--cc", o.theme.cursor);
  caret.dataset.shape = o.cursorStyle; caret.dataset.blink = String(o.cursorBlink);
}
function termCfgRefresh() {
  const o = terminalOptions(), c = term.custom;
  $("#termCfgBg").value = o.theme.background;
  $("#termCfgFg").value = o.theme.foreground;
  $("#termCfgCursor").value = o.theme.cursor;
  $("#termCfgSel").value = o.theme.selectionBackground.slice(0, 7);
  $("#termCfgFont").value = c.font;
  $("#termCfgSize").value = String(term.fontSize);
  $("#termCfgLine").value = String(c.lineHeight);
  $("#termCfgWeight").value = c.weight;
  $("#termCfgShape").value = c.cursorStyle;
  $("#termCfgBlink").checked = c.blink;
  termCfgPaint();
}
function termCfgChanged() { applyTerminalLook(); termCfgPaint(); }
for (const [key, selector] of Object.entries(TERM_CFG_COLORS)) $(selector).addEventListener("input", (event) => { term.custom[key] = event.target.value; termCfgChanged(); });
$("#termCfgFont").addEventListener("change", (event) => { term.custom.font = event.target.value; termCfgChanged(); });
$("#termCfgSize").addEventListener("change", (event) => { term.fontSize = Math.max(9, Math.min(28, Math.round(Number(event.target.value)) || 14)); event.target.value = String(term.fontSize); termCfgChanged(); });
$("#termCfgLine").addEventListener("change", (event) => { term.custom.lineHeight = Math.max(1, Math.min(2, Number(event.target.value) || 1.25)); event.target.value = String(term.custom.lineHeight); termCfgChanged(); });
$("#termCfgWeight").addEventListener("change", (event) => { term.custom.weight = event.target.value; termCfgChanged(); });
$("#termCfgShape").addEventListener("change", (event) => { term.custom.cursorStyle = event.target.value; termCfgChanged(); });
$("#termCfgBlink").addEventListener("change", (event) => { term.custom.blink = event.target.checked; termCfgChanged(); });
$("#termCfgReset").addEventListener("click", () => { term.custom = { ...TERM_CUSTOM_DEFAULT }; term.fontSize = 14; applyTerminalLook(); termCfgRefresh(); });
$("#termCustomize").addEventListener("click", () => { termCfgRefresh(); openDialog($("#termCfgDialog")); });
const arabicRowsButton = $("#termArabicRows");
const arabicRowsOn = () => store.get("termArabicRows", false) === true; // off until the user turns it on
function syncArabicRows() {
  const on = arabicRowsOn();
  document.documentElement.dataset.arabicRows = on ? "on" : "off";
  arabicRowsButton.classList.toggle("on", on);
  arabicRowsButton.setAttribute("aria-pressed", String(on));
}
arabicRowsButton.addEventListener("click", () => {
  store.set("termArabicRows", !arabicRowsOn());
  syncArabicRows();
  toast(arabicRowsOn() ? "Arabic text display is on" : "Arabic text display is off");
});
syncArabicRows();
$("#termFullscreen").addEventListener("click", async () => {
  const frame = $("#terminalFrame");
  try { if (document.fullscreenElement === frame) await document.exitFullscreen(); else await frame.requestFullscreen(); }
  catch { toast("Full screen is not available in this window", "error"); }
});
document.addEventListener("fullscreenchange", () => requestAnimationFrame(() => fitTab(activeTab())));
$("#termFind").addEventListener("keydown", (event) => {
  if (event.key !== "Enter") return;
  event.preventDefault();
  const tab = activeTab(), query = event.currentTarget.value;
  if (!tab || !query) return;
  const buffer = tab.terminal.buffer.active, needle = query.toLocaleLowerCase(), step = event.shiftKey ? 1 : -1;
  let row = tab.findRow >= 0 ? tab.findRow + step : (step < 0 ? buffer.length - 1 : 0);
  for (let n = 0; n < buffer.length; n++, row += step) {
    if (row < 0) row = buffer.length - 1; if (row >= buffer.length) row = 0;
    const text = buffer.getLine(row)?.translateToString(false) || "", at = text.toLocaleLowerCase().indexOf(needle);
    if (at < 0) continue;
    tab.findRow = row; tab.terminal.scrollToLine(Math.max(0, row - 3)); tab.terminal.select(at, row, query.length);
    return;
  }
  tab.findRow = -1; toast("Not found in the terminal output");
});
$("#termFind").addEventListener("input", () => { const tab = activeTab(); if (tab) tab.findRow = -1; });

const scan = { busy: false };
async function openScanDialog(presetRange = "", autoStart = false) {
  if (typeof presetRange !== "string") presetRange = "";
  $("#scanError").hidden = true;
  $("#scanStatus").textContent = "";
  $("#scanResults").replaceChildren();
  openDialog($("#scanDialog"));
  try {
    const { ranges } = await api("/api/v1/network/ranges");
    $("#scanRanges").replaceChildren(...ranges.map((range) => Object.assign(document.createElement("option"), { value: range })));
    if (!$("#scanRange").value && ranges.length) $("#scanRange").value = ranges[0];
    $("#scanNetList").replaceChildren(...ranges.map((range) => {
      const button = document.createElement("button");
      button.type = "button"; button.className = "btn sm"; button.textContent = range;
      button.title = `Scan ${range}`;
      button.addEventListener("click", () => { $("#scanRange").value = range; if (!scan.busy) $("#scanForm").requestSubmit(); });
      return button;
    }));
    $("#scanNets").hidden = !ranges.length;
  } catch { $("#scanNets").hidden = true; }
  if (presetRange) $("#scanRange").value = presetRange;
  $("#scanRange").focus();
  if (autoStart && $("#scanRange").value.trim() && !scan.busy) $("#scanForm").requestSubmit();
}
const emptyNets = { loaded: false, loading: false };
async function loadEmptyNetworks() {
  const box = $("#deviceEmptyNets"), list = $("#deviceEmptyRanges");
  if (emptyNets.loading) return;
  if (emptyNets.loaded) { box.hidden = !list.children.length; return; }
  emptyNets.loading = true;
  try {
    const { ranges } = await api("/api/v1/network/ranges");
    list.replaceChildren(...(ranges || []).map((range) => {
      const button = document.createElement("button");
      button.type = "button"; button.className = "btn sm"; button.textContent = range;
      button.title = `Scan ${range}`;
      button.addEventListener("click", () => openScanDialog(range, true));
      return button;
    }));
    emptyNets.loaded = true;
    box.hidden = !list.children.length;
  } catch { box.hidden = true; }
  finally { emptyNets.loading = false; }
}
$("#deviceScanEmpty").addEventListener("click", () => openScanDialog());
function renderScanResults(hosts) {
  const known = new Set(devices.list.map((device) => device.host));
  const list = $("#scanResults");
  list.replaceChildren();
  for (const host of hosts) {
    const item = document.createElement("li");
    const info = document.createElement("div");
    info.className = "scan-host";
    const ip = document.createElement("b");
    ip.textContent = host.ip;
    const detail = document.createElement("small");
    detail.textContent = host.banner || "No banner";
    info.append(ip, detail);
    const tags = document.createElement("div");
    tags.className = "scan-tags";
    for (const [flag, label] of [[host.ftp, "FTP"], [host.telnet, "Telnet"], [host.http, "Web"]]) {
      if (!flag) continue;
      const tag = document.createElement("span");
      tag.className = "badge";
      tag.textContent = label;
      tags.append(tag);
    }
    const action = document.createElement("button");
    action.type = "button";
    action.className = "btn sm";
    if (known.has(host.ip)) { action.textContent = "Saved"; action.disabled = true; }
    else {
      action.textContent = "Add";
      action.addEventListener("click", () => {
        $("#scanDialog").close();
        openDeviceDialog();
        $("#devHost").value = host.ip;
        $("#devName").value = `Receiver ${host.ip.split(".").pop()}`;
      });
    }
    item.append(info, tags, action);
    list.append(item);
  }
}
$("#devicesScan").addEventListener("click", () => openScanDialog());
$("#scanClose").addEventListener("click", () => $("#scanDialog").close());
$("#scanForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (scan.busy) return;
  scan.busy = true;
  $("#scanStart").disabled = true;
  $("#scanError").hidden = true;
  $("#scanResults").replaceChildren();
  $("#scanStatus").textContent = "Scanning… this can take up to a minute for large ranges.";
  try {
    const data = await api("/api/v1/network/scan", { method: "POST", body: JSON.stringify({ range: $("#scanRange").value.trim() }) });
    renderScanResults(data.hosts);
    $("#scanStatus").textContent = `${data.hosts.length} device${data.hosts.length === 1 ? "" : "s"} found in ${(data.duration_ms / 1000).toFixed(1)} s${data.complete ? "" : " (stopped early)"}.`;
  } catch (error) {
    $("#scanStatus").textContent = "";
    $("#scanError").textContent = error.message;
    $("#scanError").hidden = false;
  } finally {
    scan.busy = false;
    $("#scanStart").disabled = false;
  }
});


document.addEventListener("keydown", (event) => {
  if (event.ctrlKey && event.shiftKey && event.key.toLowerCase() === "t" && view.current === "terminal") { event.preventDefault(); newTabFromActive(); }
});
function fitVisible() { const g = groupOfTab(term.active); for (const id of g ? treeLeaves(g.root) : []) fitTab(term.tabs.get(id)); }
window.addEventListener("resize", fitVisible);
window.addEventListener("pagehide", (event) => {
  if (event.persisted) return;
  for (const tab of term.tabs.values()) {
    if (tab.sessionID) fetch(`/api/v1/terminal/sessions/${encodeURIComponent(tab.sessionID)}`, { method: "DELETE", keepalive: true }).catch(() => {});
    if (tab.socket?.readyState === WebSocket.OPEN) tab.socket.close();
  }
});
