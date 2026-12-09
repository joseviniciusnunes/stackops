// Configurações: senha, regras de IP e informações da versão.
import { state } from "./state.js";
import { $, $$, esc, toast } from "./utils.js";
import { api } from "./api.js";

export async function loadVersion() {
  try {
    const v = await api("GET", "/api/version");
    $("#app-version").textContent = v.version || "dev";
    $("#app-commit").textContent = v.commit || "unknown";
  } catch (e) {
    $("#app-version").textContent = "—";
    $("#app-commit").textContent = "—";
  }
  // carrega status da atualização
  try {
    const u = await api("GET", "/api/self-update");
    const status = $("#self-update-status");
    if (u.running) {
      status.innerHTML = '<span style="color:var(--color-red)">●</span> Update in progress';
    } else {
      status.textContent = "Ready";
    }
  } catch (e) { /* endpoint pode não existir em versões antigas */ }
}

export function selectSettingsTab(name) {
  $$("#view-settings .tab").forEach((t) =>
    t.classList.toggle("active", t.getAttribute("data-tab") === name)
  );
  $$("#view-settings .tab-panel").forEach((p) =>
    p.classList.toggle("hidden", p.getAttribute("data-panel") !== name)
  );
}

export async function loadIPRules() {
  $("#ip-rules-error").classList.add("hidden");
  $("#ip-rules-empty").classList.add("hidden");
  $("#ip-rules-table").classList.add("hidden");
  try {
    state.ipRules = await api("GET", "/api/ip-rules");
    $("#ip-rules-error").classList.add("hidden");
    renderIPRules();
  } catch (e) {
    $("#ip-rules-error").textContent = "Could not load the rules: " + e.message;
    $("#ip-rules-error").classList.remove("hidden");
  }
}

function renderIPRules() {
  const body = $("#ip-rules-body");
  body.innerHTML = state.ipRules.map((rule, index) =>
    '<tr><td>' + (index + 1) + '</td><td><code>' + esc(rule.path) + '</code></td>' +
    '<td><code>' + esc(rule.cidr) + '</code></td><td>' +
    (rule.action === "allow" ? "Allow" : "Deny") + '</td><td><div class="row">' +
    '<button type="button" class="btn btn-sm" data-ip-rule-up="' + index + '"' +
    (state.savingIPRules || index === 0 ? " disabled" : "") + ' aria-label="Move rule up">↑</button>' +
    '<button type="button" class="btn btn-sm" data-ip-rule-down="' + index + '"' +
    (state.savingIPRules || index === state.ipRules.length - 1 ? " disabled" : "") + ' aria-label="Move rule down">↓</button>' +
    '<button type="button" class="btn btn-sm btn-danger" data-ip-rule-delete="' + index + '"' +
    (state.savingIPRules ? " disabled" : "") + '>Delete</button>' +
    '</div></td></tr>'
  ).join("");
  $("#ip-rules-empty").classList.toggle("hidden", state.ipRules.length > 0);
  $("#ip-rules-table").classList.toggle("hidden", state.ipRules.length === 0);
  $("#btn-save-ip-rules").disabled = state.savingIPRules;
  $("#ip-rule-form").querySelectorAll("input, select, button").forEach((el) => {
    el.disabled = state.savingIPRules;
  });
}

export function addIPRule(ev) {
  ev.preventDefault();
  state.ipRules.push({
    path: $("#ip-rule-path").value.trim(),
    cidr: $("#ip-rule-cidr").value.trim(),
    action: $("#ip-rule-action").value,
  });
  $("#ip-rule-path").value = "";
  $("#ip-rule-cidr").value = "";
  renderIPRules();
}

export async function saveIPRules() {
  if (state.savingIPRules) return;
  state.savingIPRules = true;
  renderIPRules();
  try {
    state.ipRules = await api("PUT", "/api/ip-rules", state.ipRules);
    $("#ip-rules-error").classList.add("hidden");
    renderIPRules();
    toast("Rules saved");
  } catch (e) {
    $("#ip-rules-error").textContent = "Could not save the rules: " + e.message;
    $("#ip-rules-error").classList.remove("hidden");
    toast(e.message, "error");
  } finally {
    state.savingIPRules = false;
    renderIPRules();
  }
}

export async function selfUpdate() {
  if (!confirm("Start the self-update? The StackOps container will be recreated. The process runs in a temporary container (stackops-updater) and does not affect other services.")) return;
  const btn = $("#btn-self-update");
  const status = $("#self-update-status");
  btn.disabled = true;
  status.textContent = "Starting updater...";
  try {
    const res = await api("POST", "/api/self-update");
    status.textContent = "Updater started — StackOps will be updated shortly.";
    toast("Update started in the background");
  } catch (e) {
    status.textContent = e.message;
    toast(e.message, "error");
    btn.disabled = false;
  }
}

export function handleIPRuleAction(ev) {
  const button = ev.target.closest("button");
  if (!button) return;
  const moveUp = button.getAttribute("data-ip-rule-up");
  const moveDown = button.getAttribute("data-ip-rule-down");
  const remove = button.getAttribute("data-ip-rule-delete");
  const index = Number(moveUp ?? moveDown ?? remove);
  if (!Number.isInteger(index)) return;
  if (moveUp !== null && index > 0) {
    [state.ipRules[index - 1], state.ipRules[index]] = [state.ipRules[index], state.ipRules[index - 1]];
  } else if (moveDown !== null && index < state.ipRules.length - 1) {
    [state.ipRules[index], state.ipRules[index + 1]] = [state.ipRules[index + 1], state.ipRules[index]];
  } else if (remove !== null) {
    state.ipRules.splice(index, 1);
  }
  renderIPRules();
}
