// Roteamento por hash da SPA.
import { state } from "./state.js";
import { $, $$ } from "./utils.js";
import { stopPolling, showEditor, loadStacks } from "./stacks.js";
import { startContainersPolling, stopContainersPolling, closeLogsModal } from "./containers.js";
import { loadVolumes, loadDiskUsage } from "./volumes.js";
import { loadJobs } from "./cron.js";
import { loadRegistriesView } from "./registries.js";
import { loadTokensView } from "./tokens.js";
import { loadVersion, loadIPRules, selectSettingsTab } from "./settings.js";

export function route() {
  if (!state.loggedIn) return;
  const hash = location.hash || "#/";
  let current = "stacks";
  if (hash.startsWith("#/containers")) current = "containers";
  else if (hash.startsWith("#/volumes")) current = "volumes";
  else if (hash.startsWith("#/cron")) current = "cron";
  else if (hash.startsWith("#/tokens")) current = "tokens";
  else if (hash.startsWith("#/registries")) current = "registries";
  else if (hash.startsWith("#/settings")) current = "settings";
  $$(".menu-item").forEach((a) => a.classList.toggle("active", a.getAttribute("data-route") === current));
  stopPolling();
  stopContainersPolling();
  closeLogsModal();
  if (hash.startsWith("#/edit/")) {
    const preserveTerminal = state.preserveTerminalOnNextRoute;
    state.preserveTerminalOnNextRoute = false;
    showEditor(decodeURIComponent(hash.slice(7)), preserveTerminal);
  } else if (hash === "#/new") {
    showEditor(null);
  } else if (hash.startsWith("#/containers")) {
    showView("containers");
    startContainersPolling();
  } else if (hash.startsWith("#/volumes")) {
    showView("volumes");
    loadDiskUsage();
    loadVolumes();
  } else if (hash.startsWith("#/cron")) {
    loadJobs();
  } else if (hash.startsWith("#/registries")) {
    showView("registries");
    loadRegistriesView();
  } else if (hash.startsWith("#/tokens")) {
    showView("tokens");
    loadTokensView();
  } else if (hash.startsWith("#/settings")) {
    showView("settings");
    const tab = hash.slice("#/settings/".length);
    if (tab === "ip-rules" || tab === "about" || tab === "security") {
      selectSettingsTab(tab);
    } else {
      selectSettingsTab("security");
    }
    loadVersion();
    loadIPRules();
  } else {
    showView("stacks");
    loadStacks();
  }
}

export function showView(name) {
  $$(".view").forEach((v) => v.classList.add("hidden"));
  $("#view-" + name).classList.remove("hidden");
}
