// Configurações: senha, regras de IP, self-update e informações da versão.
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
    if (u.pulling || u.swapping) {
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

// --- Self-update ---

export async function selfUpdate() {
  if (!confirm("Start the update? StackOps will pull the latest image and swap the container. Other services are not affected.")) return;

  const modal = $("#update-modal");
  modal.classList.remove("hidden");
  const step = $("#update-step");
  const logs = $("#update-logs");
  const swapBtn = $("#btn-update-swap");
  const footerMsg = $("#update-footer-msg");
  const closeBtn = $("#btn-close-update");

  logs.textContent = "";
  step.textContent = "Starting pull...";
  swapBtn.classList.add("hidden");
  footerMsg.textContent = "";
  closeBtn.disabled = true;

  try {
    const res = await api("POST", "/api/self-update");
    if (res.status === "pull started") {
      step.textContent = "Downloading image: " + res.image;
    }

    // polling dos logs
    let lastCount = 0;
    let pullOk = false;

    while (true) {
      const data = await api("GET", "/api/self-update/logs");
      if (data.logs && data.logs.length > lastCount) {
        for (let i = lastCount; i < data.logs.length; i++) {
          logs.textContent += data.logs[i] + "\n";
        }
        lastCount = data.logs.length;
        logs.scrollTop = logs.scrollHeight;
      }
      if (data.done) {
        pullOk = data.exit_code === 0;
        step.textContent = pullOk ? "✅ Image downloaded successfully" : "❌ Pull failed (exit code " + data.exit_code + ")";
        break;
      }
      await new Promise((r) => setTimeout(r, 800));
    }

    closeBtn.disabled = false;

    if (pullOk) {
      step.textContent = "✅ Image pulled — ready to swap";
      swapBtn.classList.remove("hidden");
      footerMsg.textContent = 'Click "Apply update" to swap the container';
    }

  } catch (e) {
    logs.textContent += "Error: " + e.message + "\n";
    step.textContent = "❌ Failed";
    closeBtn.disabled = false;
  }
}

export async function applySwap() {
  const step = $("#update-step");
  const logs = $("#update-logs");
  const swapBtn = $("#btn-update-swap");
  const footerMsg = $("#update-footer-msg");

  swapBtn.disabled = true;
  footerMsg.textContent = "Starting updater container...";
  step.textContent = "Swapping container...";

  try {
    const res = await api("POST", "/api/self-update/swap");
    if (res.status === "swap started") {
      logs.textContent += "\nUpdater container started. StackOps will be recreated...\n";
      step.textContent = "✅ Update applied — the container is being replaced";
      footerMsg.textContent = "The page will reload automatically when the new container is ready";
      // tenta recarregar a página após alguns segundos (o novo container vai servir)
      setTimeout(() => { location.reload(); }, 8000);
    }
  } catch (e) {
    logs.textContent += "Error: " + e.message + "\n";
    step.textContent = "❌ Swap failed";
    swapBtn.disabled = false;
    footerMsg.textContent = e.message;
  }
}

export function closeUpdateModal() {
  $("#update-modal").classList.add("hidden");
  $("#btn-update-swap").classList.add("hidden");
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
