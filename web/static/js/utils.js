// Utilitários compartilhados pela SPA.
export const $ = (sel) => document.querySelector(sel);
export const $$ = (sel) => document.querySelectorAll(sel);

export function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

export function toast(msg, type) {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast " + (type || "success");
  setTimeout(() => el.classList.add("hidden"), 4000);
}

export function fmtBytes(b) {
  if (!b) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (b >= 1024 && i < units.length - 1) { b /= 1024; i++; }
  return b.toFixed(i === 0 ? 0 : 1) + " " + units[i];
}

export function metricCell(perc, text) {
  const cls = perc >= 90 ? "crit" : perc >= 70 ? "warn" : "";
  return '<div class="metric">' + text +
    '</div><div class="metric-bar ' + cls + '"><div style="width:' + Math.min(perc, 100).toFixed(1) + '%"></div></div>';
}
