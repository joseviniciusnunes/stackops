// Volumes e uso de disco do host.
import { $, esc, fmtBytes } from "./utils.js";
import { api } from "./api.js";

export async function loadVolumes() {
  $("#volumes-loading").classList.remove("hidden");
  $("#volumes-table").classList.add("hidden");
  $("#volumes-empty").classList.add("hidden");
  $("#volumes-error").classList.add("hidden");
  try {
    const volumes = await api("GET", "/api/volumes");
    const body = $("#volumes-body");
    const total = volumes.reduce((sum, v) => sum + (v.size || 0), 0);
    $("#volumes-total").textContent = volumes.length + " volumes · " + fmtBytes(total);
    body.innerHTML = volumes.map((v) =>
      "<tr>" +
      '<td class="vol-name" title="' + esc(v.name) + '"><strong>' + esc(v.name) + "</strong></td>" +
      '<td><span class="metric">' + (v.project ? esc(v.project) : "—") + "</span></td>" +
      '<td><span class="metric">' + esc(v.driver) + "</span></td>" +
      '<td><span class="metric">' + fmtBytes(v.size) + "</span></td>" +
      "<td>" + (v.in_use
        ? '<span class="state-badge state-running">in use</span>'
        : '<span class="state-badge state-other">unused</span>') + "</td>" +
      "</tr>"
    ).join("");
    $("#volumes-loading").classList.add("hidden");
    $("#volumes-table").classList.remove("hidden");
    $("#volumes-empty").classList.toggle("hidden", volumes.length > 0);
  } catch (e) {
    $("#volumes-loading").classList.add("hidden");
    const errEl = $("#volumes-error");
    errEl.textContent = "Failed to list volumes: " + e.message;
    errEl.classList.remove("hidden");
  }
}

export async function loadDiskUsage() {
  try {
    const d = await api("GET", "/api/disk");
    const bar = $("#disk-bar");
    const fill = $("#disk-fill");
    const pct = Math.min(d.used_percent || 0, 100);
    fill.style.width = pct.toFixed(1) + "%";
    fill.className = "disk-fill" + (pct >= 90 ? " crit" : pct >= 70 ? " warn" : "");
    $("#disk-text").textContent =
      fmtBytes(d.used) + " / " + fmtBytes(d.total) + " (" + pct.toFixed(1) + "%) · " +
      fmtBytes(d.free) + " free";
    bar.classList.remove("hidden");
  } catch (e) {
    $("#disk-bar").classList.add("hidden");
  }
}
