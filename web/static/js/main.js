// Ponto de entrada da SPA: liga os eventos da interface e inicia a sessão.
import { state } from "./state.js";
import { $, $$, toast } from "./utils.js";
import { showLogin, showApp, doLogin, validateSetupToken, setupAdmin, doLogout, changePassword } from "./auth.js";
import { route } from "./router.js";
import { saveStack, applyStack, downStack, recreateStack, renameStack, toggleStatus, closeTerminalModal } from "./stacks.js";
import { closeLogsModal, loadContainers } from "./containers.js";
import { saveRegistry } from "./registries.js";
import { openJobModal, setJobEnabled, saveJob, closeJobModal, closeRunsModal } from "./cron.js";
import { createToken } from "./tokens.js";
import { selectSettingsTab, addIPRule, handleIPRuleAction, saveIPRules, selfUpdate, applySwap, closeUpdateModal } from "./settings.js";

$("#btn-new-stack").addEventListener("click", () => (location.hash = "#/new"));
$("#btn-back").addEventListener("click", () => (location.hash = "#/"));
$("#btn-save-stack").addEventListener("click", saveStack);
$("#btn-apply").addEventListener("click", applyStack);
$("#btn-down").addEventListener("click", downStack);
$("#btn-recreate").addEventListener("click", recreateStack);
$("#btn-rename").addEventListener("click", renameStack);
$("#status-checkbox").addEventListener("change", toggleStatus);
$("#btn-new-token").addEventListener("click", createToken);
$("#btn-copy-token").addEventListener("click", () => {
  navigator.clipboard.writeText($("#new-token-value").textContent).then(() => toast("Token copied"));
});
$("#login-form").addEventListener("submit", doLogin);
$("#setup-token-form").addEventListener("submit", validateSetupToken);
$("#setup-password-form").addEventListener("submit", setupAdmin);
$("#btn-logout").addEventListener("click", (ev) => { ev.preventDefault(); doLogout(); });
$("#password-form").addEventListener("submit", changePassword);
$("#ip-rule-form").addEventListener("submit", addIPRule);
$("#ip-rules-body").addEventListener("click", handleIPRuleAction);
$("#btn-save-ip-rules").addEventListener("click", saveIPRules);
$$("#view-settings .tab").forEach((t) =>
  t.addEventListener("click", () => selectSettingsTab(t.getAttribute("data-tab")))
);
$("#btn-self-update").addEventListener("click", selfUpdate);
$("#btn-update-swap").addEventListener("click", applySwap);
$("#btn-close-update").addEventListener("click", closeUpdateModal);
$("#update-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "update-modal") closeUpdateModal();
});
$("#containers-filter").querySelectorAll(".filter-btn").forEach((b) =>
  b.addEventListener("click", () => {
    state.containersFilter = b.getAttribute("data-filter");
    $$("#containers-filter .filter-btn").forEach((x) => x.classList.toggle("active", x === b));
    loadContainers();
  })
);
$("#btn-close-logs").addEventListener("click", closeLogsModal);
$("#logs-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "logs-modal") closeLogsModal();
});
$("#btn-close-terminal").addEventListener("click", closeTerminalModal);
$("#terminal-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "terminal-modal") closeTerminalModal();
});
$("#registry-form").addEventListener("submit", saveRegistry);
$("#btn-new-job").addEventListener("click", () => openJobModal(null));
$("#job-enabled").addEventListener("change", (ev) => setJobEnabled(ev.target.checked));
$("#job-form").addEventListener("submit", saveJob);
$("#btn-cancel-job").addEventListener("click", closeJobModal);
$("#btn-close-job").addEventListener("click", closeJobModal);
$("#job-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "job-modal") closeJobModal();
});
$("#btn-close-runs").addEventListener("click", closeRunsModal);
$("#runs-modal").addEventListener("click", (ev) => {
  if (ev.target.id === "runs-modal") closeRunsModal();
});
window.addEventListener("hashchange", route);

// verifica sessão existente e se a configuração inicial está pendente
(async () => {
  try {
    const res = await fetch("/api/auth/me");
    if (res.ok) {
      const data = await res.json();
      showApp(data.username);
      return;
    }
    const statusRes = await fetch("/api/auth/status");
    if (statusRes.ok) {
      const status = await statusRes.json();
      state.setupRequired = status.setup_required === true;
    }
  } catch (e) { /* sem conexão */ }
  showLogin();
})();
