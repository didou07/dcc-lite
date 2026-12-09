"use strict";
const remoteSig = { gen: 0, id: "", controller: null, wake: null, failures: 0 };
const rsigSleep = (ms) => new Promise((resolve) => { const timer = window.setTimeout(resolve, ms); remoteSig.wake = () => { window.clearTimeout(timer); resolve(); }; });
const rsigLevel = (snr) => (typeof sigLevel === "function" ? sigLevel(snr) : snr >= 60 ? "ok" : snr >= 35 ? "mid" : "low");

function rsigShow(reading) {
  const box = $("#remoteSig");
  const ready = !!(reading && reading.available);
  box.toggleAttribute("data-idle", !ready);
  const snr = ready ? Math.round(Number(reading.snr) || 0) : 0;
  $("#rsigSnrText").textContent = `SNR ${snr}%`;
  const snrBar = $("#rsigSnr");
  snrBar.style.width = `${Math.max(0, Math.min(100, snr))}%`;
  snrBar.dataset.level = ready && reading.locked ? rsigLevel(snr) : "low";
  box.title = ready ? [reading.tuner, reading.has_db ? `${reading.snr_db.toFixed(1)} dB` : "", reading.has_agc ? `AGC ${reading.agc}%` : "", reading.has_ber ? `BER ${reading.ber}` : "", reading.locked ? "" : "no lock"].filter(Boolean).join(" · ") : "Signal meter";
}

function remoteSigStop() {
  remoteSig.gen += 1;
  remoteSig.controller?.abort();
  remoteSig.wake?.();
}

async function remoteSigLoop(gen, id) {
  while (gen === remoteSig.gen) {
    if (document.hidden || !screenView.running || screenView.profileID !== id) {
      if (!screenView.running || screenView.profileID !== id) return;
      await rsigSleep(1000);
      continue;
    }
    const controller = new AbortController();
    remoteSig.controller = controller;
    let delay = 2000;
    try {
      const response = await fetchChecked(profileURL(id, "signal"), { signal: controller.signal, cache: "no-store" });
      const reading = await response.json();
      if (gen !== remoteSig.gen) return;
      remoteSig.failures = 0;
      rsigShow(reading);
    } catch (error) {
      if (gen !== remoteSig.gen) return;
      if (error.name === "AbortError") continue;
      if (error.auth) return;
      remoteSig.failures += 1;
      if (remoteSig.failures >= 2) rsigShow(null);
      delay = Math.min(20000, 3000 * remoteSig.failures);
    }
    await rsigSleep(delay);
  }
}

function remoteSigStart(id) {
  remoteSigStop();
  rsigShow(null);
  if (!id) return;
  Object.assign(remoteSig, { id, failures: 0 });
  remoteSigLoop(remoteSig.gen, id);
}
