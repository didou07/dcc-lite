"use strict";
(() => {
  const root = document.documentElement;
  const dark = matchMedia("(prefers-color-scheme: dark)");
  let mode = "light";
  try {
    const saved = JSON.parse(localStorage.getItem("dcclite.theme"));
    if (saved === "auto" || saved === "light" || saved === "dark") mode = saved;
  } catch { }
  root.dataset.theme = mode;
  const resolve = () => { root.dataset.scheme = root.dataset.theme === "auto" ? (dark.matches ? "dark" : "light") : root.dataset.theme; };
  resolve();
  new MutationObserver(resolve).observe(root, { attributes: true, attributeFilter: ["data-theme"] });
  dark.addEventListener?.("change", resolve);
})();
