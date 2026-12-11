"use strict";

// Device logs tab.
const DL_ERR = /\b(?:errors?|fail(?:ed|ure|s)?|fatal|crash(?:ed)?|traceback|exception|segfault|panic|oops)\b/i;
const DL_WARN = /\bwarn(?:ing|ings)?\b/i;
const DL_MARKS_MAX = 5000;
const dl = { profileID: "", gen: 0, files: null, text: "", meta: null, query: "", only: false, hit: -1, marks: [], capped: false, loading: false, timer: 0, run: 0, idle: 0 };
const DL_FOLLOW_MS = [5000, 10000, 20000, 30000];

function dlError(message) {
  const node = $("#dlError");
  node.textContent = message || "";
  node.hidden = !message;
}

function dlSetBusy(busy) {
  dl.loading = busy;
  for (const node of $$("[data-dl]")) node.disabled = busy;
  if (busy) { $("#dlInfo").textContent = "Reading the log from the device…"; $("#dlNote").textContent = ""; }
}

function dlQuery(value) {
  if (value === "dmesg" || value === "syslog") return `source=${value}`;
  if (value.startsWith("file:")) return `source=file&path=${encodeURIComponent(value.slice(5))}`;
  return "";
}

function dlFileLabel(f) {
  const when = f.modified ? new Date(f.modified * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "";
  return `${f.name}${when ? ` · ${when}` : ""} · ${formatBytes(f.size)}`;
}

function dlBuildSources(files) {
  const select = $("#dlSource");
  const keep = select.value || store.get("dl.source", "");
  const group = (label, list) => (list.length ? h("optgroup", { label }, list.map((f) => h("option", { value: `file:${f.path}`, text: dlFileLabel(f) }))) : null);
  const crash = files.filter((f) => f.kind === "crash");
  select.replaceChildren(
    group(tr("Crash logs"), crash),
    group(tr("Enigma2 logs"), files.filter((f) => f.kind !== "crash")),
    h("optgroup", { label: tr("System") },
      h("option", { value: "dmesg", text: "Kernel messages (dmesg)" }),
      h("option", { value: "syslog", text: "System log" })),
  );
  const has = [...select.options].some((o) => o.value === keep);
  select.value = has ? keep : (select.options[0]?.value || "dmesg");
  $("#dlNote").textContent = crash.length ? "" : "No crash logs were found on the device.";
}

function dlRender(stay = false) {
  const pre = $("#dlText");
  const top = pre.scrollTop;
  const atEnd = pre.scrollHeight - top - pre.clientHeight < 40;
  const query = dl.query.toLowerCase();
  const lines = dl.text.split("\n");
  if (lines.length && lines[lines.length - 1] === "") lines.pop();
  dl.marks = [];
  dl.capped = false;
  const frag = document.createDocumentFragment();
  for (const line of lines) {
    const lower = query ? line.toLowerCase() : "";
    const hit = query && lower.includes(query);
    if (query && dl.only && !hit) continue;
    const row = document.createElement("span");
    row.className = DL_ERR.test(line) ? "dl-err" : DL_WARN.test(line) ? "dl-warn" : "";
    let from = 0;
    while (hit) {
      const at = lower.indexOf(query, from);
      if (at < 0) break;
      if (dl.marks.length >= DL_MARKS_MAX) { dl.capped = true; break; }
      if (at > from) row.append(line.slice(from, at));
      const mark = h("mark", { text: line.slice(at, at + query.length) });
      dl.marks.push(mark);
      row.append(mark);
      from = at + query.length;
    }
    row.append(line.slice(from), "\n");
    frag.append(row);
  }
  pre.replaceChildren(frag);
  const empty = !dl.text.trim();
  $("#dlEmpty").hidden = !empty;
  pre.hidden = empty;
  dl.hit = -1;
  dlHits();
  if (stay) pre.scrollTop = atEnd ? pre.scrollHeight : top;
  else if (query && dl.marks.length) dlGo(0);
  else if (!query) pre.scrollTop = pre.scrollHeight;
}

function dlHits() {
  const node = $("#dlHits");
  const count = dl.capped ? `${DL_MARKS_MAX}+` : dl.marks.length;
  if (!dl.query) node.textContent = "";
  else if (!dl.marks.length) node.textContent = "No matches";
  else node.textContent = dl.hit >= 0 ? `${dl.hit + 1} / ${count}` : `${count} matches`;
  $("#dlPrev").disabled = $("#dlNext").disabled = !dl.marks.length;
}

function dlGo(index) {
  if (!dl.marks.length) return;
  dl.marks[dl.hit]?.classList.remove("current");
  dl.hit = (index + dl.marks.length) % dl.marks.length;
  const mark = dl.marks[dl.hit];
  mark.classList.add("current");
  mark.scrollIntoView({ block: "center", inline: "nearest" });
  dlHits();
}

function dlShowMeta() {
  const meta = dl.meta;
  if (!meta) { $("#dlInfo").textContent = ""; return; }
  const shown = dl.text.split("\n").filter(Boolean).length;
  $("#dlInfo").textContent = !meta.truncated ? `${shown} lines in the log`
    : meta.size ? `Showing the last ${shown} lines of this ${formatBytes(meta.size)} log` : `Showing the last ${shown} lines`;
}

// quiet: a background refresh (Follow) that keeps the controls and the scroll position as they are
async function dlLoad(quiet = false) {
  const device = currentDevice();
  if (!device) { dlError("Add or choose a device first (Devices tab)."); return; }
  const query = dlQuery($("#dlSource").value);
  if (!query) return;
  const gen = ++dl.gen;
  if (!quiet) { dl.idle = 0; dlError(""); dlSetBusy(true); store.set("dl.source", $("#dlSource").value); }
  try {
    const data = await api(`/api/v1/profiles/${encodeURIComponent(device.id)}/syslogs/read?${query}&lines=${encodeURIComponent($("#dlLines").value)}`);
    if (gen !== dl.gen) return;
    dl.text = data.text || "";
    dl.meta = data;
    if (!quiet) dlSetBusy(false);
    dlShowMeta();
    dlRender(quiet);
  } catch (error) {
    if (gen !== dl.gen) return;
    if (quiet) dlFollow(false);
    else {
      dl.text = ""; dl.meta = null;
      dlSetBusy(false);
      $("#dlInfo").textContent = "";
      dlRender();
    }
    dlError(error.message);
  }
}

// every read opens a new Telnet session on the receiver, so Follow slows down while the log stands still
function dlFollow(on) {
  window.clearTimeout(dl.timer);
  dl.timer = 0;
  dl.idle = 0;
  const run = ++dl.run;
  $("#dlFollow").setAttribute("aria-pressed", String(on));
  if (!on) return;
  const pre = $("#dlText");
  pre.scrollTop = pre.scrollHeight;
  const next = () => {
    dl.timer = window.setTimeout(async () => {
      if (!document.hidden && !dl.loading && $("#logsPaneDevice").offsetParent && dl.profileID === currentDevice()?.id) {
        const before = dl.text;
        await dlLoad(true);
        if (run !== dl.run) return;
        dl.idle = dl.text === before ? Math.min(dl.idle + 1, DL_FOLLOW_MS.length - 1) : 0;
      }
      next();
    }, DL_FOLLOW_MS[dl.idle]);
  };
  next();
}

async function dlEnter() {
  const device = currentDevice();
  if (!device) { dlError("Add or choose a device first (Devices tab)."); return; }
  if (dl.profileID === device.id && dl.files) return;
  dl.profileID = device.id;
  dl.files = null;
  const gen = ++dl.gen;
  dlError("");
  dlSetBusy(true);
  let files = [];
  try {
    const data = await api(`/api/v1/profiles/${encodeURIComponent(device.id)}/syslogs`);
    if (gen !== dl.gen) return;
    files = data.files || [];
    dl.files = files;
  } catch (error) {
    if (gen !== dl.gen) return;
    dlBuildSources([]);
    dlSetBusy(false);
    $("#dlInfo").textContent = "";
    dlError(error.message);
    return;
  }
  dlBuildSources(files);
  dlSetBusy(false);
  dlLoad();
}

function dlReload() {
  dl.files = null;
  dl.profileID = "";
  dlEnter();
}

const dlSavedLines = String(store.get("dl.lines", "1000"));
if ([...$("#dlLines").options].some((o) => o.value === dlSavedLines)) $("#dlLines").value = dlSavedLines;

$("#dlSource").addEventListener("change", () => dlLoad());
$("#dlLines").addEventListener("change", () => { store.set("dl.lines", $("#dlLines").value); dlLoad(); });
$("#dlReload").addEventListener("click", dlReload);
$("#dlFollow").addEventListener("click", () => dlFollow($("#dlFollow").getAttribute("aria-pressed") !== "true"));
let dlSearchTimer = 0;
$("#dlSearch").addEventListener("input", (event) => {
  window.clearTimeout(dlSearchTimer);
  dlSearchTimer = window.setTimeout(() => { dl.query = event.target.value.trim(); dlRender(); }, 180);
});
$("#dlSearch").addEventListener("keydown", (event) => {
  if (event.key === "Enter") { event.preventDefault(); dlGo(dl.hit + (event.shiftKey ? -1 : 1)); }
});
$("#dlNext").addEventListener("click", () => dlGo(dl.hit + 1));
$("#dlPrev").addEventListener("click", () => dlGo(dl.hit - 1));
$("#dlOnly").addEventListener("click", (event) => {
  dl.only = !dl.only;
  event.currentTarget.setAttribute("aria-pressed", String(dl.only));
  dlRender();
});
$("#dlCopy").addEventListener("click", async () => {
  if (await clipboardWrite(dl.text)) toast("Log copied"); else toast("Could not copy", "error");
});
$("#dlDownload").addEventListener("click", () => {
  const device = currentDevice();
  const query = dlQuery($("#dlSource").value);
  if (device && query) window.location.assign(`/api/v1/profiles/${encodeURIComponent(device.id)}/syslogs/download?${query}`);
});

window.DCC_I18N?.add?.("ar", {
  "Device logs": "سجلات الجهاز",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "سجلات الجهاز: سجلات الانهيار وسجل enigma2 ورسائل النواة وسجل النظام",
  "Log source": "مصدر السجل",
  "Lines to show": "عدد الأسطر المعروضة",
  "{1} lines": "{1} سطر",
  "Search in the log": "بحث في السجل",
  "Previous match": "النتيجة السابقة",
  "Next match": "النتيجة التالية",
  "Only matching lines": "الأسطر المطابقة فقط",
  "Copy the text shown": "نسخ النص المعروض",
  "Download the whole log": "تنزيل السجل كاملاً",
  "The log is empty.": "السجل فارغ.",
  "Crash logs": "سجلات الانهيار",
  "Enigma2 logs": "سجلات enigma2",
  "Kernel messages (dmesg)": "رسائل النواة (dmesg)",
  "System log": "سجل النظام",
  "Showing the last {1} lines of this {2} log": "عرض آخر {1} سطر من سجل حجمه {2}",
  "Showing the last {1} lines": "عرض آخر {1} سطر",
  "{1} lines in the log": "{1} سطر في السجل",
  "{1} matches": "{1} نتيجة",
  "Unknown log.": "سجل غير معروف.",
  "No crash logs were found on the device.": "لم تُعثر على سجلات انهيار في الجهاز.",
  "Reading the log from the device…": "جارٍ قراءة السجل من الجهاز…",
  "This log does not exist on the device.": "هذا السجل غير موجود في الجهاز.",
  "Follow": "متابعة",
  "Follow the log: refresh every 5 seconds": "متابعة السجل: تحديث كل 5 ثوانٍ"
});
window.DCC_I18N?.add?.("fr", {
  "Device logs": "Journaux de l'appareil",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "Journaux de l'appareil : journaux de plantage, journal enigma2, messages du noyau et journal système",
  "Log source": "Source du journal",
  "Lines to show": "Lignes à afficher",
  "{1} lines": "{1} lignes",
  "Search in the log": "Rechercher dans le journal",
  "Previous match": "Résultat précédent",
  "Next match": "Résultat suivant",
  "Only matching lines": "Uniquement les lignes correspondantes",
  "Copy the text shown": "Copier le texte affiché",
  "Download the whole log": "Télécharger tout le journal",
  "The log is empty.": "Le journal est vide.",
  "Crash logs": "Journaux de plantage",
  "Enigma2 logs": "Journaux enigma2",
  "Kernel messages (dmesg)": "Messages du noyau (dmesg)",
  "System log": "Journal système",
  "Showing the last {1} lines of this {2} log": "Affichage des {1} dernières lignes de ce journal de {2}",
  "Showing the last {1} lines": "Affichage des {1} dernières lignes",
  "{1} lines in the log": "{1} lignes dans le journal",
  "{1} matches": "{1} résultats",
  "Unknown log.": "Journal inconnu.",
  "No crash logs were found on the device.": "Aucun journal de plantage trouvé sur l'appareil.",
  "Reading the log from the device…": "Lecture du journal depuis l'appareil…",
  "This log does not exist on the device.": "Ce journal n'existe pas sur l'appareil.",
  "Follow": "Suivre",
  "Follow the log: refresh every 5 seconds": "Suivre le journal : actualisation toutes les 5 secondes"
});
window.DCC_I18N?.add?.("es", {
  "Device logs": "Registros del dispositivo",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "Registros del dispositivo: registros de fallos, registro de enigma2, mensajes del kernel y registro del sistema",
  "Log source": "Origen del registro",
  "Lines to show": "Líneas a mostrar",
  "{1} lines": "{1} líneas",
  "Search in the log": "Buscar en el registro",
  "Previous match": "Coincidencia anterior",
  "Next match": "Coincidencia siguiente",
  "Only matching lines": "Solo las líneas que coinciden",
  "Copy the text shown": "Copiar el texto mostrado",
  "Download the whole log": "Descargar el registro completo",
  "The log is empty.": "El registro está vacío.",
  "Crash logs": "Registros de fallos",
  "Enigma2 logs": "Registros de enigma2",
  "Kernel messages (dmesg)": "Mensajes del kernel (dmesg)",
  "System log": "Registro del sistema",
  "Showing the last {1} lines of this {2} log": "Mostrando las últimas {1} líneas de este registro de {2}",
  "Showing the last {1} lines": "Mostrando las últimas {1} líneas",
  "{1} lines in the log": "{1} líneas en el registro",
  "{1} matches": "{1} coincidencias",
  "Unknown log.": "Registro desconocido.",
  "No crash logs were found on the device.": "No se encontraron registros de fallos en el dispositivo.",
  "Reading the log from the device…": "Leyendo el registro del dispositivo…",
  "This log does not exist on the device.": "Este registro no existe en el dispositivo.",
  "Follow": "Seguir",
  "Follow the log: refresh every 5 seconds": "Seguir el registro: se actualiza cada 5 segundos"
});
window.DCC_I18N?.add?.("de", {
  "Device logs": "Geräteprotokolle",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "Geräteprotokolle: Absturzprotokolle, enigma2-Protokoll, Kernel-Meldungen und Systemprotokoll",
  "Log source": "Protokollquelle",
  "Lines to show": "Anzuzeigende Zeilen",
  "{1} lines": "{1} Zeilen",
  "Search in the log": "Im Protokoll suchen",
  "Previous match": "Vorheriger Treffer",
  "Next match": "Nächster Treffer",
  "Only matching lines": "Nur passende Zeilen",
  "Copy the text shown": "Angezeigten Text kopieren",
  "Download the whole log": "Das ganze Protokoll herunterladen",
  "The log is empty.": "Das Protokoll ist leer.",
  "Crash logs": "Absturzprotokolle",
  "Enigma2 logs": "enigma2-Protokolle",
  "Kernel messages (dmesg)": "Kernel-Meldungen (dmesg)",
  "System log": "Systemprotokoll",
  "Showing the last {1} lines of this {2} log": "Die letzten {1} Zeilen dieses {2} großen Protokolls",
  "Showing the last {1} lines": "Die letzten {1} Zeilen",
  "{1} lines in the log": "{1} Zeilen im Protokoll",
  "{1} matches": "{1} Treffer",
  "Unknown log.": "Unbekanntes Protokoll.",
  "No crash logs were found on the device.": "Auf dem Gerät wurden keine Absturzprotokolle gefunden.",
  "Reading the log from the device…": "Protokoll wird vom Gerät gelesen…",
  "This log does not exist on the device.": "Dieses Protokoll existiert auf dem Gerät nicht.",
  "Follow": "Verfolgen",
  "Follow the log: refresh every 5 seconds": "Protokoll verfolgen: alle 5 Sekunden aktualisieren"
});
window.DCC_I18N?.add?.("tr", {
  "Device logs": "Cihaz günlükleri",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "Cihaz günlükleri: çökme günlükleri, enigma2 günlüğü, çekirdek iletileri ve sistem günlüğü",
  "Log source": "Günlük kaynağı",
  "Lines to show": "Gösterilecek satırlar",
  "{1} lines": "{1} satır",
  "Search in the log": "Günlükte ara",
  "Previous match": "Önceki eşleşme",
  "Next match": "Sonraki eşleşme",
  "Only matching lines": "Yalnızca eşleşen satırlar",
  "Copy the text shown": "Gösterilen metni kopyala",
  "Download the whole log": "Günlüğün tamamını indir",
  "The log is empty.": "Günlük boş.",
  "Crash logs": "Çökme günlükleri",
  "Enigma2 logs": "enigma2 günlükleri",
  "Kernel messages (dmesg)": "Çekirdek iletileri (dmesg)",
  "System log": "Sistem günlüğü",
  "Showing the last {1} lines of this {2} log": "{2} boyutundaki bu günlüğün son {1} satırı gösteriliyor",
  "Showing the last {1} lines": "Son {1} satır gösteriliyor",
  "{1} lines in the log": "Günlükte {1} satır",
  "{1} matches": "{1} eşleşme",
  "Unknown log.": "Bilinmeyen günlük.",
  "No crash logs were found on the device.": "Cihazda çökme günlüğü bulunamadı.",
  "Reading the log from the device…": "Günlük cihazdan okunuyor…",
  "This log does not exist on the device.": "Bu günlük cihazda yok.",
  "Follow": "Takip et",
  "Follow the log: refresh every 5 seconds": "Günlüğü takip et: 5 saniyede bir yenilenir"
});
window.DCC_I18N?.add?.("ru", {
  "Device logs": "Журналы устройства",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "Журналы устройства: журналы сбоев, журнал enigma2, сообщения ядра и системный журнал",
  "Log source": "Источник журнала",
  "Lines to show": "Сколько строк показать",
  "{1} lines": "{1} строк",
  "Search in the log": "Поиск в журнале",
  "Previous match": "Предыдущее совпадение",
  "Next match": "Следующее совпадение",
  "Only matching lines": "Только совпадающие строки",
  "Copy the text shown": "Скопировать показанный текст",
  "Download the whole log": "Скачать весь журнал",
  "The log is empty.": "Журнал пуст.",
  "Crash logs": "Журналы сбоев",
  "Enigma2 logs": "Журналы enigma2",
  "Kernel messages (dmesg)": "Сообщения ядра (dmesg)",
  "System log": "Системный журнал",
  "Showing the last {1} lines of this {2} log": "Последние {1} строк журнала размером {2}",
  "Showing the last {1} lines": "Последние {1} строк",
  "{1} lines in the log": "{1} строк в журнале",
  "{1} matches": "Совпадений: {1}",
  "Unknown log.": "Неизвестный журнал.",
  "No crash logs were found on the device.": "На устройстве журналы сбоев не найдены.",
  "Reading the log from the device…": "Чтение журнала с устройства…",
  "This log does not exist on the device.": "Этого журнала нет на устройстве.",
  "Follow": "Следить",
  "Follow the log: refresh every 5 seconds": "Следить за журналом: обновление каждые 5 секунд"
});
window.DCC_I18N?.add?.("zh", {
  "Device logs": "设备日志",
  "Device logs: crash logs, enigma2 log, kernel messages and system log": "设备日志：崩溃日志、enigma2 日志、内核消息和系统日志",
  "Log source": "日志来源",
  "Lines to show": "显示的行数",
  "{1} lines": "{1} 行",
  "Search in the log": "在日志中搜索",
  "Previous match": "上一个匹配",
  "Next match": "下一个匹配",
  "Only matching lines": "仅显示匹配的行",
  "Copy the text shown": "复制显示的文本",
  "Download the whole log": "下载完整日志",
  "The log is empty.": "日志为空。",
  "Crash logs": "崩溃日志",
  "Enigma2 logs": "enigma2 日志",
  "Kernel messages (dmesg)": "内核消息 (dmesg)",
  "System log": "系统日志",
  "Showing the last {1} lines of this {2} log": "显示此 {2} 日志的最后 {1} 行",
  "Showing the last {1} lines": "显示最后 {1} 行",
  "{1} lines in the log": "日志共 {1} 行",
  "{1} matches": "{1} 个匹配",
  "Unknown log.": "未知的日志。",
  "No crash logs were found on the device.": "设备上未找到崩溃日志。",
  "Reading the log from the device…": "正在从设备读取日志…",
  "This log does not exist on the device.": "设备上不存在此日志。",
  "Follow": "跟随",
  "Follow the log: refresh every 5 seconds": "跟随日志：每 5 秒刷新一次"
});
