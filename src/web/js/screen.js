"use strict";
const screenView = { profileID: "", running: false, gen: 0, paused: false, controller: null, wake: null, objectURL: "", blob: null, stamps: [], failures: 0, lastStart: -1e9, once: false };
const screenSleep = (ms) => new Promise((resolve) => { const timer = window.setTimeout(resolve, ms); screenView.wake = () => { window.clearTimeout(timer); resolve(); }; });

const screenIntervalMs = () => {
  const seconds = Number($("#screenSpeed").value);
  return Math.min(3600, Math.max(1, Number.isFinite(seconds) && seconds > 0 ? seconds : 30)) * 1000;
};
function screenQuery() {
  const params = new URLSearchParams({ mode: $("#screenMode").value, width: $("#screenWidth").value });
  if (typeof remote !== "undefined" && remote.watch) params.set("fresh", "1"); // just after a key press: skip the server's short cache
  return profileURL(screenView.profileID, `screen?${params}`);
}
const lagText = (ms) => `${Math.round(ms)} ms`;
function lagShow(kind, ms) {
  const node = kind === "pic" ? $("#lagPic") : null;
  if (node) node.textContent = typeof ms === "string" ? ms : lagText(ms);
}
function screenShowError(message) {
  const node = $("#screenError");
  node.hidden = !message;
  node.textContent = message || "";
}
function screenShowStats(extra = "") {
  const now = performance.now();
  screenView.stamps = screenView.stamps.filter((t) => now - t < 5000);
  const img = $("#screenImg");
  const shown = !img.hidden && Boolean(img.naturalWidth);
  $("#scrTime").hidden = !shown; $("#scrSize").hidden = !shown;
  if (shown) {
    $("#scrTimeText").textContent = new Date(screenView.shownAt || Date.now()).toLocaleTimeString("en-GB", { hour12: false });
    $("#scrSizeText").textContent = `${img.naturalWidth}×${img.naturalHeight}`;
  }
  $("#scrNote").hidden = !extra; $("#scrNote").textContent = extra;
}
async function screenDigest(blob) {
  const bytes = new Uint8Array(await blob.arrayBuffer());
  const stride = Math.max(1, bytes.length >> 15);
  let h = 2166136261 >>> 0;
  for (let i = 0; i < bytes.length; i += stride) h = Math.imul(h ^ bytes[i], 16777619) >>> 0;
  return `${bytes.length}.${h.toString(16)}`;
}
async function screenSetPicture(blob, gen) {
  const url = URL.createObjectURL(blob);
  try {
    const probe = new Image();
    if (probe.decode) {
      probe.src = url;
      await probe.decode();
    } else {
      await new Promise((resolve, reject) => {
        probe.onload = resolve;
        probe.onerror = () => reject(new Error("Invalid screenshot"));
        probe.src = url;
      });
    }
  } catch {
    URL.revokeObjectURL(url);
    throw new Error("The receiver returned an invalid picture.");
  }
  if (gen !== screenView.gen) { URL.revokeObjectURL(url); return false; }
  const previous = screenView.objectURL;
  screenView.objectURL = url;
  screenView.blob = blob;
  const img = $("#screenImg");
  img.src = url;
  img.hidden = typeof liveIsOn === "function" && liveIsOn();
  $("#screenWait").hidden = true;
  if (previous) window.setTimeout(() => URL.revokeObjectURL(previous), 1000);
  screenView.stamps.push(performance.now());
  screenView.shownAt = Date.now();
  screenView.digest = await screenDigest(blob);
  if (typeof remoteSeen === "function") remoteSeen(screenView.digest);
  return true;
}

async function screenLoop(gen) {
  while (gen === screenView.gen) {
    const auto = $("#screenAuto").checked;
    if ((screenView.paused && !screenView.once) || document.hidden || (typeof liveIsOn === "function" && liveIsOn())) { await screenSleep(500); continue; }
    if (!auto && !screenView.once) { await screenSleep(60000); continue; }
    const watching = typeof remote !== "undefined" && remote.watch;
    const floor = watching ? Math.max(200, Math.round((screenView.lastMs || 300) * 0.6)) : auto ? screenIntervalMs() : 1000;
    const since = performance.now() - screenView.lastStart;
    if (since < floor) {
      await sleep(floor - since);
      if (gen !== screenView.gen) return;
      if (screenView.paused || document.hidden) continue;
    }
    const began = performance.now();
    screenView.lastStart = began;
    const controller = new AbortController();
    screenView.controller = controller;
    let delay = screenIntervalMs();
    screenView.once = false;
    try {
      screenView.busy = true;
      const response = await fetchChecked(screenQuery(), { signal: controller.signal, cache: "no-store" });
      const blob = await response.blob();
      screenView.busy = false;
      if (gen !== screenView.gen) return;
      screenView.lastMs = performance.now() - began;
      const receiverMs = Number(response.headers.get("X-Receiver-Ms"));
      if (receiverMs > 0) lagShow("pic", receiverMs); // what the receiver itself took, without our queue
      else if (!screenView.lagShown) lagShow("pic", screenView.lastMs);
      screenView.lagShown = true;
      if (!(await screenSetPicture(blob, gen))) return;
      screenShowError("");
      screenView.failures = 0;
      screenShowStats();
    } catch (error) {
      screenView.busy = false;
      if (gen !== screenView.gen) return;
      if (error.name === "AbortError") continue;
      if (error.auth) return;
      screenView.failures += 1;
      screenShowError(error.message);
      screenShowStats("retrying…");
      if (error.fatal) { screenView.running = false; return; }
      delay = Math.min(20000, 2000 * screenView.failures);
    }
    if (!$("#screenAuto").checked || screenView.once) continue;
    await screenSleep(Math.max(250, delay - (performance.now() - began)));
  }
}

function setPauseLabel(paused) {
  $("#screenPause").title = paused ? "Resume" : "Pause";
  $("#screenPause").setAttribute("aria-label", paused ? "Resume" : "Pause");
  $("#screenPause use").setAttribute("href", paused ? "#i-play" : "#i-pause");
}
function screenStop() {
  if (typeof remoteSigStop === "function") remoteSigStop();
  channelsStop();
  screenView.running = false;
  if (typeof liveStop === "function") liveStop();
  screenView.gen += 1;
  screenView.controller?.abort();
  screenView.wake?.();
  if (screenView.objectURL) { URL.revokeObjectURL(screenView.objectURL); screenView.objectURL = ""; }
  screenView.blob = null;
  const img = $("#screenImg");
  img.removeAttribute("src");
  img.hidden = true;
}
function screenLeave() {
  if (typeof liveIsOn === "function" && liveIsOn()) {
    livePopClose();
    queueMicrotask(() => liveSyncNative(true));
    return;
  }
  screenStop();
}
function screenResume() {
  if (typeof remoteSigStart === "function") remoteSigStart(screenView.profileID);
  channelsEnter();
  if (typeof liveResume === "function") liveResume();
}
function screenRestart() {
  screenView.once = true;
  screenView.wake?.();
}
function screenRestartNow() {
  if (typeof liveOsdNow === "function" && liveOsdNow()) return;
  screenView.once = true;
  screenView.lastStart = -1e9;
  screenView.controller?.abort();
  screenView.wake?.();
}

function screenSetWidthOptions() {
  for (const option of $("#screenWidth").options) { option.hidden = false; option.disabled = false; }
}

function screenEnter() {
  const device = currentDevice();
  if (!device) {
    screenStop();
    screenView.profileID = "";
    channelsReset();
    $("#screenSub").textContent = "No device selected";
    $("#screenWait").hidden = false;
    $("#screenWait").textContent = "Choose a device in the list at the top.";
    return;
  }
  if (device.id === screenView.profileID && screenView.running) { screenResume(); return; }
  screenStop();
  Object.assign(screenView, { profileID: device.id, paused: false, stamps: [], failures: 0, lastStart: -1e9, running: true, once: true });
  $("#screenSub").textContent = `${device.name} · ${device.host}`;
  const savedMode = String(store.get("screen.mode", "all"));
  $("#screenMode").value = ["all", "video", "osd"].includes(savedMode) ? savedMode : "all";
  screenSetWidthOptions(device);
  const savedWidth = String(store.get("screen.width", "720"));
  const widthFallback = ["dreamos", "webinterface"].includes(String(device.web_kind || "").toLowerCase()) ? "1280" : "720";
  $("#screenWidth").value = [...$("#screenWidth").options].some((o) => o.value === savedWidth && !o.disabled) ? savedWidth : widthFallback;
  $("#screenAuto").checked = store.get("screen.auto", false) === true;
  $("#screenSpeed").value = String(Math.min(3600, Math.max(1, Number(store.get("screen.seconds", 30)) || 30)));
  $("#screenSpeed").disabled = !$("#screenAuto").checked;
  setPauseLabel(false);
  setRemoteOpen(store.get("remote.open", true) !== false);
  remoteLoadProfile(device);
  setChannelsOpen(store.get("channels.open", true) !== false);
  remoteError("");
  $("#screenSave").disabled = true;
  $("#screenWait").hidden = false;
  $("#screenWait").textContent = "Waiting for the first picture…";
  screenShowError("");
  { $("#scrTime").hidden = true; $("#scrSize").hidden = true; $("#scrNote").hidden = true; }
  screenLoop(screenView.gen);
  channelsEnter();
}

$("#screenMode").addEventListener("change", () => {
  store.set("screen.mode", $("#screenMode").value);
  screenSetWidthOptions(currentDevice());
  store.set("screen.width", $("#screenWidth").value);
  screenRestartNow();
});
$("#screenWidth").addEventListener("change", () => {
  store.set("screen.width", $("#screenWidth").value);
  screenRestartNow();
});
$("#screenSpeed").addEventListener("change", () => {
  const seconds = Math.min(3600, Math.max(1, Math.round(Number($("#screenSpeed").value)) || 30));
  $("#screenSpeed").value = String(seconds);
  store.set("screen.seconds", seconds);
  screenRestartNow();
});
$("#screenAuto").addEventListener("change", () => {
  const on = $("#screenAuto").checked;
  store.set("screen.auto", on);
  $("#screenSpeed").disabled = !on;
  if (on) screenRestartNow(); else screenShowStats();
});
$("#screenRefresh").addEventListener("click", () => screenRestartNow());
$("#screenPause").addEventListener("click", () => {
  screenView.paused = !screenView.paused;
  setPauseLabel(screenView.paused);
  if (screenView.paused) screenShowStats("paused"); else screenRestartNow();
});
async function screenSavePicture() {
  const button = $("#screenSave");
  const gen = screenView.gen;
  const profileID = screenView.profileID;
  const captureNow = (typeof liveIsOn === "function" && liveIsOn()) || !screenView.blob;
  button.disabled = true;
  try {
    let blob = screenView.blob;
    if (captureNow) {
      const response = await fetchChecked(screenQuery(), { cache: "no-store" });
      blob = await response.blob();
      if (gen !== screenView.gen || profileID !== screenView.profileID) return;
      if (!blob.size) throw new Error("The receiver returned an empty picture.");
      if (!(await screenSetPicture(blob, gen))) return;
      screenShowError("");
      screenShowStats();
    }
    if (!blob) throw new Error("The receiver has not returned a picture yet.");
    const d = new Date();
    const ext = blob.type.toLowerCase().includes("png") ? "png" : "jpg";
    downloadBlob(blob, `screen-${d.getFullYear()}${pad2(d.getMonth() + 1)}${pad2(d.getDate())}-${pad2(d.getHours())}${pad2(d.getMinutes())}${pad2(d.getSeconds())}.${ext}`);
  } catch (error) {
    if (error.name !== "AbortError") toastError(error);
  } finally {
    button.disabled = !screenView.profileID || (!(typeof liveIsOn === "function" && liveIsOn()) && !screenView.blob);
  }
}

$("#screenSave").addEventListener("click", screenSavePicture);
$("#screenImg").addEventListener("load", () => {
  $("#screenSave").disabled = !screenView.profileID || (!(typeof liveIsOn === "function" && liveIsOn()) && !screenView.blob);
});
document.addEventListener("visibilitychange", () => { if (!document.hidden && view.current === "screen") screenRestart(); });

$("#liveTabs").addEventListener("click", (event) => {
  const button = event.target.closest("button[data-tab]");
  if (!button) return;
  $("#livePanel").dataset.tab = button.dataset.tab;
  for (const b of $$("#liveTabs button")) b.setAttribute("aria-selected", String(b === button));
});
