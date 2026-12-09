"use strict";
async function powerAction(action, doing, confirm = null, report = remoteError, id = screenView.profileID) {
  if (!id) return false;
  if (confirm && !(await ask({ title: confirm.title, message: confirm.message, input: false, ok: confirm.ok, danger: true }))) return false;
  if (confirm && opBusy(id)) return false;
  report("");
  try {
    const data = await post(profileURL(id, "power"), { action });
    void data;
    toast(doing);
    if (action === "reload") { if (id === screenView.profileID) loadChannels(true); return true; }
    window.setTimeout(() => {
      if (id === screenView.profileID) { screenRestart(); pollCurrent(true); }
      else if (typeof loadBrief === "function" && devices.status.get(id)?.state === "online") loadBrief(id);
    }, action === "wakeup" || action === "toggle" ? 2500 : 1200);
    return true;
  } catch (error) { report(error.message); return false; }
}

async function wakeOnLan(id, report = remoteError) {
  if (!id) return false;
  report("");
  try {
    await post(profileURL(id, "wake"), {});
    toast("Wake-up signal sent.");
    return true;
  } catch (error) { report(error.message); return false; }
}

const powerView = { gen: 0, busy: false, id: "" };
function powerDialogError(message) {
  const node = $("#powerError");
  node.textContent = message || "";
  node.hidden = !message;
}
function powerSetBusy(busy) {
  powerView.busy = busy;
  for (const button of $("#powerDialog").querySelectorAll(".power-btn, .slot-btn, #powerReload, #powerKey")) {
    if (busy) { button.dataset.wasDisabled = button.disabled ? "1" : ""; button.disabled = true; }
    else { button.disabled = button.dataset.wasDisabled === "1"; delete button.dataset.wasDisabled; }
  }
}
async function powerRun(task) {
  if (powerView.busy) return;
  powerDialogError("");
  powerSetBusy(true);
  let done = false;
  try { done = await task(); } finally { powerSetBusy(false); }
  if (done) $("#powerDialog").close();
}

function openPowerDialog(id = screenView.profileID) {
  if (!id) return;
  powerView.id = id;
  const here = id === screenView.profileID;
  const known = here ? ch.standby : deviceBrief.get(id)?.data?.signal?.standby;
  const state = devices.status.get(id)?.state;
  const offline = !here && !!state && state !== "online" && state !== "checking";
  const standby = known === true;
  $("#powerState").textContent = standby ? "In standby" : known === false ? "On" : "";
  $("#powerState").dataset.state = standby ? "standby" : known === false ? "on" : "";
  powerDialogError("");

  const act = (action, doing, confirm) => powerAction(action, doing, confirm, powerDialogError, id);
  const actions = [
    known === null || known === undefined ? { label: "Toggle standby", icon: "eye-off", title: "Toggle standby", run: () => act("toggle", "Toggle standby") }
      : standby ? { label: "Wake up", icon: "sun", title: "Wake the receiver up", run: () => act("wakeup", "Waking the receiver up…") }
      : { label: "Standby", icon: "eye-off", title: "Send the receiver to standby", run: () => act("standby", "Receiver goes to standby") },
    { label: "Restart GUI", icon: "screen", title: "Restart the interface (Enigma2)", run: () => act("restart_gui", "Restarting the interface…", { title: "Restart the interface?", message: "Enigma2 restarts. Recordings in progress may stop.", ok: "Restart GUI" }) },
    { label: "Reboot", icon: "refresh", title: "Reboot the receiver", run: () => act("reboot", "Rebooting the receiver…", { title: "Reboot the receiver?", message: "The receiver restarts.", ok: "Reboot" }) },
    { label: "Wake on LAN", icon: "signal", title: "Wake the receiver over the network (WOL)", run: () => wakeOnLan(id, powerDialogError) },
    { label: "Deep standby", icon: "power", title: "Shut the receiver down completely", danger: true, run: () => act("deep", "Shutting the receiver down…", { title: "Shut the receiver down?", message: "The receiver switches off completely.", ok: "Shut down" }) },
  ];
  $("#powerActions").replaceChildren(...actions.map((item) => h("button", {
    type: "button", class: `power-btn${item.danger ? " danger" : ""}`, title: item.title, onClick: () => powerRun(item.run),
    disabled: offline && item.label !== "Wake on LAN",
  }, icon(item.icon), h("span", { text: item.label }))));
  $("#powerBootCol").hidden = true;
  $("#sleepGroup").hidden = false;

  $("#powerReload").onclick = () => powerRun(() => powerAction("reload", "Channel lists reloaded on the receiver", null, powerDialogError, id));
  $("#powerKey").onclick = () => powerRun(async () => {
    if (here) { await sendRemoteKey("power", false, $("#remotePower")); return true; }
    try { await post(profileURL(id, "remote-key"), { key: "power" }); return true; } catch (error) { powerDialogError(error.message); return false; }
  });
  for (const button of [$("#powerReload"), $("#powerKey"), $("#sleepSet"), $("#sleepOff"), $("#recNow"), $("#recInfinite")]) button.disabled = offline;
  $("#powerClose").onclick = () => $("#powerDialog").close();

  if (!offline) { powerLoadSlots(id); powerLoadSleep(id); } else { $("#powerSlots").replaceChildren(); $("#powerSlotsNote").textContent = ""; $("#powerBootCol").hidden = true; }
  openDialog($("#powerDialog"));
  $("#powerActions").querySelector("button")?.focus({ preventScroll: true });
}

async function powerLoadSlots(id) {
  const gen = ++powerView.gen;
  const box = $("#powerSlots"), note = $("#powerSlotsNote");
  box.replaceChildren();
  note.textContent = "Looking for MultiBoot slots…";
  try {
    const data = await api(profileURL(id, "multiboot"));
    if (gen !== powerView.gen) return;
    const slots = data.slots || [];
    if (!slots.length) { note.textContent = ""; return; }
    note.textContent = "";
    $("#powerBootCol").hidden = false;
    box.replaceChildren(...slots.map((slot) => h("button", {
      type: "button", class: "slot-btn", title: slot.label, disabled: slot.current,
      "aria-current": slot.current ? "true" : null,
      onClick: () => powerRun(() => powerBoot(id, slot)),
    }, h("span", { class: "ellipsis", text: slot.label }))));
  } catch (error) {
    if (gen !== powerView.gen) return;
    note.textContent = "";
  }
}

async function powerBoot(id, slot) {
  const ok = await ask({
    title: "Restart into this slot?",
    message: `The receiver restarts into “${slot.label}”.`,
    input: false, ok: "Restart", danger: true,
  });
  if (!ok || opBusy(id)) return false;
  try {
    await post(profileURL(id, "multiboot"), { slot: slot.slot, code: slot.code });
    toast(`Restarting into ${slot.label}…`);
    return true;
  } catch (error) { powerDialogError(error.message); return false; }
}
function setStandby(value) {
  ch.standby = value === true ? true : value === false ? false : null;
  $("#nowBar").classList.toggle("standby", ch.standby === true);
  $("#nowStandby").hidden = ch.standby !== true;
  if (ch.standby === true) $("#screenWait").textContent = "The receiver is in standby.";
}

const sleepURL = (id) => profileURL(id, "sleeptimer");
function sleepShow(state) {
  const note = $("#sleepState"), select = $("#sleepMinutes");
  if (!state) { note.textContent = ""; return; }
  const minutes = Number(state.minutes) || 0;
  if (minutes && ![...select.options].some((o) => Number(o.value) === minutes)) {
    const option = h("option", { value: String(minutes), text: `${minutes} min` });
    select.append(option);
    [...select.options].sort((a, b) => Number(a.value) - Number(b.value)).forEach((o) => select.append(o));
  }
  if (minutes) select.value = String(minutes);
  $("#sleepAction").value = state.action === "shutdown" ? "shutdown" : "standby";
  note.textContent = state.enabled
    ? `The sleep timer is on: ${minutes} min, then ${state.action === "shutdown" ? "deep standby" : "standby"}.`
    : "The sleep timer is off.";
}
async function powerLoadSleep(id) {
  const gen = powerView.gen;
  $("#sleepState").textContent = "";
  try {
    const state = await api(sleepURL(id));
    if (gen === powerView.gen && id === powerView.id) sleepShow(state);
  } catch {
    if (gen === powerView.gen) { $("#sleepState").textContent = ""; $("#sleepGroup").hidden = true; }
  }
}
async function powerSleep(enabled) {
  const id = powerView.id;
  if (!id) return;
  powerDialogError("");
  for (const button of [$("#sleepSet"), $("#sleepOff")]) button.disabled = true;
  try {
    const state = await post(sleepURL(id), enabled
      ? { enabled: true, minutes: Number($("#sleepMinutes").value), action: $("#sleepAction").value }
      : { enabled: false });
    sleepShow(state);
    toast(enabled ? "Sleep timer started" : "Sleep timer cancelled");
  } catch (error) { powerDialogError(error.message); } finally {
    for (const button of [$("#sleepSet"), $("#sleepOff")]) button.disabled = false;
  }
}
async function powerRecordNow(infinite) {
  const id = powerView.id;
  if (!id) return;
  powerDialogError("");
  for (const button of [$("#recNow"), $("#recInfinite")]) button.disabled = true;
  try {
    await post(profileURL(id, "record-now"), { infinite });
    toast(infinite ? "Recording started: stop it from the Timers list" : "Recording started");
    guide.timersAt = 0;
    $("#powerDialog").close();
  } catch (error) { powerDialogError(error.message); } finally {
    for (const button of [$("#recNow"), $("#recInfinite")]) button.disabled = false;
  }
}
$("#sleepSet").addEventListener("click", () => powerSleep(true));
$("#sleepOff").addEventListener("click", () => powerSleep(false));
$("#recNow").addEventListener("click", () => powerRecordNow(false));
$("#recInfinite").addEventListener("click", () => powerRecordNow(true));
