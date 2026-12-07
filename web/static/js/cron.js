// Cron: agendamentos e histórico de execuções.
import { state } from "./state.js";
import { $, esc, toast } from "./utils.js";
import { api } from "./api.js";
import { showView } from "./router.js";

export async function loadJobs() {
  showView("cron");
  try {
    const jobs = await api("GET", "/api/cron");
    const body = $("#jobs-body");
    $("#jobs-empty").classList.toggle("hidden", jobs.length > 0);
    body.innerHTML = jobs.map((j) => {
      const next = j.next_run ? new Date(j.next_run).toLocaleString("en-US") : "—";
      const status = j.enabled
        ? '<span class="state-badge state-running">active</span>'
        : '<span class="state-badge state-other">inactive</span>';
      return "<tr>" +
        "<td><strong>" + esc(j.name) + "</strong></td>" +
        '<td><span class="metric">' + esc(j.schedule) + "</span></td>" +
        '<td><span class="metric">' + esc(j.timeout_seconds) + "s</span></td>" +
        '<td><span class="metric">' + esc(next) + "</span></td>" +
        "<td>" + status + "</td>" +
        '<td class="row-actions">' +
        '<button class="btn btn-sm" data-action="run" data-id="' + esc(j.id) + '">▶ Run</button> ' +
        '<button class="btn btn-sm" data-action="runs" data-id="' + esc(j.id) + '" data-name="' + esc(j.name) + '">History</button> ' +
        '<button class="btn btn-sm" data-action="edit" data-id="' + esc(j.id) + '">Edit</button> ' +
        '<button class="btn btn-sm btn-danger" data-action="delete" data-id="' + esc(j.id) + '" data-name="' + esc(j.name) + '">Delete</button>' +
        "</td></tr>";
    }).join("");
    body.querySelectorAll("button[data-action]").forEach((b) =>
      b.addEventListener("click", () => {
        const action = b.getAttribute("data-action");
        const id = b.getAttribute("data-id");
        if (action === "run") runJobNow(id);
        else if (action === "runs") openRunsModal(id, b.getAttribute("data-name"));
        else if (action === "edit") openJobModal(id);
        else if (action === "delete") deleteJob(id, b.getAttribute("data-name"));
      })
    );
  } catch (e) {
    toast(e.message, "error");
  }
}

export async function openJobModal(id) {
  state.editingJobId = id || null;
  $("#job-modal-title").textContent = id ? "Edit schedule" : "New schedule";
  if (id) {
    try {
      const jobs = await api("GET", "/api/cron");
      const j = jobs.find((x) => x.id === id);
      if (!j) throw new Error("schedule not found");
      $("#job-name").value = j.name;
      $("#job-schedule").value = j.schedule;
      $("#job-command").value = j.command;
      $("#job-timeout").value = j.timeout_seconds;
      setJobEnabled(j.enabled);
    } catch (e) {
      toast(e.message, "error");
      return;
    }
  } else {
    $("#job-name").value = "";
    $("#job-schedule").value = "";
    $("#job-command").value = "";
    $("#job-timeout").value = 60;
    setJobEnabled(true);
  }
  $("#job-modal").classList.remove("hidden");
}

export function setJobEnabled(enabled) {
  $("#job-enabled").checked = enabled;
  const label = $("#job-enabled-label");
  label.textContent = enabled ? "Active" : "Inactive";
  label.className = "toggle-label " + (enabled ? "active" : "inactive");
}

export function closeJobModal() {
  $("#job-modal").classList.add("hidden");
  state.editingJobId = null;
}

export async function saveJob(ev) {
  ev.preventDefault();
  const payload = {
    name: $("#job-name").value.trim(),
    schedule: $("#job-schedule").value.trim(),
    command: $("#job-command").value,
    timeout_seconds: parseInt($("#job-timeout").value, 10),
    enabled: $("#job-enabled").checked,
  };
  try {
    if (state.editingJobId) {
      await api("PUT", "/api/cron/" + encodeURIComponent(state.editingJobId), payload);
      toast("Schedule updated");
    } else {
      await api("POST", "/api/cron", payload);
      toast("Schedule created");
    }
    closeJobModal();
    loadJobs();
  } catch (e) {
    toast(e.message, "error");
  }
}

export async function deleteJob(id, name) {
  if (!confirm('Delete the schedule "' + name + '"?')) return;
  try {
    await api("DELETE", "/api/cron/" + encodeURIComponent(id));
    toast("Schedule deleted");
    loadJobs();
  } catch (e) {
    toast(e.message, "error");
  }
}

export async function runJobNow(id) {
  try {
    await api("POST", "/api/cron/" + encodeURIComponent(id) + "/run");
    toast("Run started");
    setTimeout(loadJobs, 1500);
  } catch (e) {
    toast(e.message, "error");
  }
}

export async function openRunsModal(id, name) {
  $("#runs-modal-title").textContent = "Runs — " + name;
  $("#runs-list").innerHTML = '<div class="loading"><div class="spinner"></div><span>loading...</span></div>';
  $("#runs-modal").classList.remove("hidden");
  try {
    const runs = await api("GET", "/api/cron/" + encodeURIComponent(id) + "/runs");
    const list = $("#runs-list");
    if (runs.length === 0) {
      list.innerHTML = '<p class="empty">No runs recorded.</p>';
      return;
    }
    list.innerHTML = runs.map((r) => {
      const dur = ((new Date(r.ended_at) - new Date(r.started_at)) / 1000).toFixed(1);
      const cls = r.success ? "ok" : "fail";
      let label;
      if (r.success) label = "✔ success";
      else if (r.timed_out) label = "⏱ timeout";
      else label = "✖ failed (exit " + r.exit_code + ")";
      const out = r.output && r.output.trim() !== ""
        ? '<div class="run-output">' + esc(r.output) + "</div>"
        : '<div class="run-output empty">(no output)</div>';
      return '<div class="run-item">' +
        '<div class="run-header">' +
        '<span class="run-status ' + cls + '">' + label + "</span>" +
        '<span class="run-time">' + esc(new Date(r.started_at).toLocaleString("en-US")) + " · " + dur + "s</span>" +
        "</div>" + out + "</div>";
    }).join("");
  } catch (e) {
    $("#runs-list").innerHTML = '<p class="empty">' + esc(e.message) + "</p>";
  }
}

export function closeRunsModal() {
  $("#runs-modal").classList.add("hidden");
}
