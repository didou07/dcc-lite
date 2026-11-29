"use strict";
(() => {
  const root = document.documentElement;
  const button = document.getElementById("themeToggle");
  if (!button) return;

  const setMode = (mode) => {
    root.dataset.theme = mode;
    try { localStorage.setItem("dcclite.theme", JSON.stringify(mode)); } catch { }
  };

  function reveal(mode) {
    const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!document.startViewTransition || calm) { setMode(mode); return; }
    const box = button.getBoundingClientRect();
    const x = box.left + box.width / 2, y = box.top + box.height / 2;
    const radius = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
    const transition = document.startViewTransition(() => setMode(mode));
    transition.ready.then(() => root.animate(
      { clipPath: [`circle(0 at ${x}px ${y}px)`, `circle(${radius}px at ${x}px ${y}px)`] },
      { duration: 520, easing: "cubic-bezier(.2, .7, .2, 1)", pseudoElement: "::view-transition-new(root)" },
    )).catch(() => { });
  }

  button.addEventListener("click", () => reveal(root.dataset.scheme === "dark" ? "light" : "dark"));
})();
