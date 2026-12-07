/* StackOps - SPA leve: gerenciamento de stacks docker compose via Traefik. */
(function () {
  "use strict";

  // ---------- utilitários ----------
  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => document.querySelectorAll(sel);

  function toast(msg, type) {
    const el = $("#toast");
    el.textContent = msg;
    el.className = "toast " + (type || "success");
    setTimeout(() => el.classList.add("hidden"), 4000);
  }

  async function api(method, url, body) {
    const opts = { method, headers: {} };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(url, opts);
    if (res.status === 401 && !url.startsWith("/api/auth/")) {
      showLogin();
      throw new Error("session expired");
    }
    if (res.status === 204) return null;
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || "error " + res.status);
    return data;
  }

  function esc(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  // ---------- estado ----------
  let editor = null;
  let envEditor = null;
  let currentStack = null; // nome da stack em edição (null = nova)
  let stackActionInProgress = false;
  let pollTimer = null;
  let logOffset = 0;
  let preserveTerminalOnNextRoute = false;
  let ipRules = [];
  let savingIPRules = false;

  // ---------- autenticação ----------
  let loggedIn = false;
  let setupRequired = false;
  let setupToken = "";

  function showLogin() {
    loggedIn = false;
    stopPolling();
    stopContainersPolling();
    $("#app-layout").classList.add("hidden");
    $("#view-login").classList.remove("hidden");
    $("#login-form").classList.toggle("hidden", setupRequired);
    $("#setup-token-form").classList.toggle("hidden", !setupRequired || !!setupToken);
    $("#setup-password-form").classList.toggle("hidden", !setupRequired || !setupToken);
  }

  function showApp(username) {
    loggedIn = true;
    $("#view-login").classList.add("hidden");
    $("#app-layout").classList.remove("hidden");
    $("#current-user").textContent = "👤 " + username;
    route();
  }

  async function doLogin(ev) {
    ev.preventDefault();
    const errEl = $("#login-error");
    errEl.classList.add("hidden");
    try {
      const res = await fetch("/api/auth/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          username: $("#login-username").value.trim(),
          password: $("#login-password").value,
        }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        errEl.textContent = data.error || "login failed";
        errEl.classList.remove("hidden");
        return;
      }
      $("#login-password").value = "";
      showApp(data.username);
    } catch (e) {
      errEl.textContent = "connection error";
      errEl.classList.remove("hidden");
    }
  }

  async function validateSetupToken(ev) {
    ev.preventDefault();
    const errEl = $("#setup-token-error");
    errEl.classList.add("hidden");
    try {
      const res = await fetch("/api/auth/setup/validate", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token: $("#setup-token").value.trim() }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        errEl.textContent = data.error || "invalid token";
        errEl.classList.remove("hidden");
        return;
      }
      setupToken = $("#setup-token").value.trim();
      $("#setup-token").value = "";
      $("#setup-password-form").classList.remove("hidden");
      $("#setup-token-form").classList.add("hidden");
      $("#setup-password").focus();
    } catch (e) {
      errEl.textContent = "connection error";
      errEl.classList.remove("hidden");
    }
  }

  async function setupAdmin(ev) {
    ev.preventDefault();
    const errEl = $("#setup-password-error");
    errEl.classList.add("hidden");
    try {
      const res = await fetch("/api/auth/setup", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          token: setupToken,
          password: $("#setup-password").value,
        }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        errEl.textContent = data.error || "could not set the password";
        errEl.classList.remove("hidden");
        return;
      }
      setupRequired = false;
      setupToken = "";
      $("#setup-password").value = "";
      showApp(data.username);
    } catch (e) {
      errEl.textContent = "connection error";
      errEl.classList.remove("hidden");
    }
  }

  async function doLogout() {
    await fetch("/api/auth/logout", { method: "POST" }).catch(() => {});
    showLogin();
  }

  async function changePassword(ev) {
    ev.preventDefault();
    try {
      await api("POST", "/api/auth/password", {
        current_password: $("#pw-current").value,
        new_password: $("#pw-new").value,
      });
      $("#pw-current").value = "";
      $("#pw-new").value = "";
      toast("Password changed");
    } catch (e) {
      toast(e.message, "error");
    }
  }

  // ---------- roteamento ----------
  function route() {
    if (!loggedIn) return;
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
      const preserveTerminal = preserveTerminalOnNextRoute;
      preserveTerminalOnNextRoute = false;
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
      loadVersion();
      loadIPRules();
    } else {
      showView("stacks");
      loadStacks();
    }
  }

  function showView(name) {
    $$(".view").forEach((v) => v.classList.add("hidden"));
    $("#view-" + name).classList.remove("hidden");
  }

  // versão exibida na tela de configuração (rota autenticada)
  async function loadVersion() {
    try {
      const v = await api("GET", "/api/version");
      $("#app-version").textContent = v.version || "dev";
      $("#app-commit").textContent = v.commit || "unknown";
    } catch (e) {
      $("#app-version").textContent = "—";
      $("#app-commit").textContent = "—";
    }
  }

  // troca a aba ativa da tela de configuração
  function selectSettingsTab(name) {
    $$("#view-settings .tab").forEach((t) =>
      t.classList.toggle("active", t.getAttribute("data-tab") === name)
    );
    $$("#view-settings .tab-panel").forEach((p) =>
      p.classList.toggle("hidden", p.getAttribute("data-panel") !== name)
    );
  }

  async function loadIPRules() {
    $("#ip-rules-error").classList.add("hidden");
    $("#ip-rules-empty").classList.add("hidden");
    $("#ip-rules-table").classList.add("hidden");
    try {
      ipRules = await api("GET", "/api/ip-rules");
      $("#ip-rules-error").classList.add("hidden");
      renderIPRules();
    } catch (e) {
      $("#ip-rules-error").textContent = "Could not load the rules: " + e.message;
      $("#ip-rules-error").classList.remove("hidden");
    }
  }

  function renderIPRules() {
    const body = $("#ip-rules-body");
    body.innerHTML = ipRules.map((rule, index) =>
      '<tr><td>' + (index + 1) + '</td><td><code>' + esc(rule.path) + '</code></td>' +
      '<td><code>' + esc(rule.cidr) + '</code></td><td>' +
      (rule.action === "allow" ? "Allow" : "Deny") + '</td><td><div class="row">' +
      '<button type="button" class="btn btn-sm" data-ip-rule-up="' + index + '"' +
      (savingIPRules || index === 0 ? " disabled" : "") + ' aria-label="Move rule up">↑</button>' +
      '<button type="button" class="btn btn-sm" data-ip-rule-down="' + index + '"' +
      (savingIPRules || index === ipRules.length - 1 ? " disabled" : "") + ' aria-label="Move rule down">↓</button>' +
      '<button type="button" class="btn btn-sm btn-danger" data-ip-rule-delete="' + index + '"' +
      (savingIPRules ? " disabled" : "") + '>Delete</button>' +
      '</div></td></tr>'
    ).join("");
    $("#ip-rules-empty").classList.toggle("hidden", ipRules.length > 0);
    $("#ip-rules-table").classList.toggle("hidden", ipRules.length === 0);
    $("#btn-save-ip-rules").disabled = savingIPRules;
    $("#ip-rule-form").querySelectorAll("input, select, button").forEach((el) => {
      el.disabled = savingIPRules;
    });
  }

  function addIPRule(ev) {
    ev.preventDefault();
    ipRules.push({
      path: $("#ip-rule-path").value.trim(),
      cidr: $("#ip-rule-cidr").value.trim(),
      action: $("#ip-rule-action").value,
    });
    $("#ip-rule-path").value = "";
    $("#ip-rule-cidr").value = "";
    renderIPRules();
  }

  async function saveIPRules() {
    if (savingIPRules) return;
    savingIPRules = true;
    renderIPRules();
    try {
      ipRules = await api("PUT", "/api/ip-rules", ipRules);
      $("#ip-rules-error").classList.add("hidden");
      renderIPRules();
      toast("Rules saved");
    } catch (e) {
      $("#ip-rules-error").textContent = "Could not save the rules: " + e.message;
      $("#ip-rules-error").classList.remove("hidden");
      toast(e.message, "error");
    } finally {
      savingIPRules = false;
      renderIPRules();
    }
  }

  function handleIPRuleAction(ev) {
    const button = ev.target.closest("button");
    if (!button) return;
    const moveUp = button.getAttribute("data-ip-rule-up");
    const moveDown = button.getAttribute("data-ip-rule-down");
    const remove = button.getAttribute("data-ip-rule-delete");
    const index = Number(moveUp ?? moveDown ?? remove);
    if (!Number.isInteger(index)) return;
    if (moveUp !== null && index > 0) {
      [ipRules[index - 1], ipRules[index]] = [ipRules[index], ipRules[index - 1]];
    } else if (moveDown !== null && index < ipRules.length - 1) {
      [ipRules[index], ipRules[index + 1]] = [ipRules[index + 1], ipRules[index]];
    } else if (remove !== null) {
      ipRules.splice(index, 1);
    }
    renderIPRules();
  }

  // ---------- stacks ----------
  async function loadStacks() {
    showView("stacks");
    const list = $("#stacks-list");
    try {
      const stacks = await api("GET", "/api/stacks");
      $("#stacks-empty").classList.toggle("hidden", stacks.length > 0);
      list.innerHTML = stacks
        .map(
          (s) => `
        <div class="card" data-name="${esc(s.name)}">
          <h3>📦 ${esc(s.name)}<span class="stack-status-badge ${s.active ? "active" : "inactive"}">${s.active ? "active" : "inactive"}</span></h3>
          <p>updated ${esc(new Date(s.updated_at).toLocaleString("en-US"))}</p>
          <div class="card-actions">
            <button class="btn btn-sm" data-action="edit">Edit</button>
            <button class="btn btn-sm btn-danger" data-action="delete">Delete</button>
          </div>
        </div>`
        )
        .join("");
      list.querySelectorAll(".card").forEach((card) => {
        const name = card.getAttribute("data-name");
        card.addEventListener("click", (ev) => {
          const action = ev.target.getAttribute("data-action");
          if (action === "delete") {
            ev.stopPropagation();
            deleteStack(name);
          } else {
            location.hash = "#/edit/" + encodeURIComponent(name);
          }
        });
      });
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function deleteStack(name) {
    if (!confirm('Delete the stack "' + name + '"?\n\nIf it is running, its containers will be stopped before deletion.')) return;
    try {
      await api("DELETE", "/api/stacks/" + encodeURIComponent(name));
      toast("Stack deleted");
      loadStacks();
    } catch (e) {
      toast(e.message, "error");
    }
  }

  // ---------- editor ----------
  const TEMPLATE = `services:
  app:
    image: nginx:alpine
    restart: unless-stopped
    env_file:
      - stack.env
    networks:
      - proxy
    labels:
      - traefik.enable=true
      - traefik.http.routers.my-app.rule=Host(\`my-app.example.com\`)
      - traefik.http.routers.my-app.entrypoints=websecure
      - traefik.http.routers.my-app.tls=true
      - traefik.http.routers.my-app.tls.certresolver=letsencrypt
      - traefik.http.services.my-app.loadbalancer.server.port=80
    logging:
      driver: json-file
      options:
        max-size: 10m
        max-file: "3"

networks:
  proxy:
    external: true
    name: traefik-proxy
`;

  function ensureEditor() {
    if (editor) return;
    editor = CodeMirror.fromTextArea($("#editor"), {
      mode: "yaml",
      theme: "material-darker",
      lineNumbers: true,
      indentUnit: 2,
      tabSize: 2,
      lineWrapping: false,
      styleActiveLine: true,
      matchBrackets: true,
    });
    envEditor = CodeMirror.fromTextArea($("#env-editor"), {
      mode: "properties",
      theme: "material-darker",
      lineNumbers: true,
      indentUnit: 2,
      tabSize: 2,
      lineWrapping: false,
      styleActiveLine: true,
      placeholder: "MY_VAR=value\nOTHER_VAR=other-value",
    });
  }

  async function showEditor(name, preserveTerminal = false) {
    showView("editor");
    ensureEditor();
    currentStack = name;
    if (!preserveTerminal) closeTerminalModal();
    $("#editor-title").textContent = name ? "Stack: " + name : "New Stack";
    setStackPath("");
    $("#field-name").classList.toggle("hidden", !!name);
    $("#btn-down").classList.toggle("hidden", !name);
    $("#btn-rename").classList.toggle("hidden", !name);
    $("#btn-recreate").classList.toggle("hidden", !name);
    $("#status-toggle").classList.toggle("hidden", !name);
    if (name) {
      try {
        const s = await api("GET", "/api/stacks/" + encodeURIComponent(name));
        editor.setValue(s.content);
        envEditor.setValue(s.env_content || "");
        setStackPath(s.path);
        setStatusToggle(s.active);
      } catch (e) {
        toast(e.message, "error");
        location.hash = "#/";
      }
    } else {
      $("#stack-name").value = "";
      editor.setValue(TEMPLATE);
      envEditor.setValue("");
    }
    setTimeout(() => { editor.refresh(); envEditor.refresh(); }, 0);
  }

  function setStackPath(path) {
    $("#stack-path").textContent = path || "";
    $("#stack-path-info").classList.toggle("hidden", !path);
  }

  async function saveStack() {
    const name = currentStack || $("#stack-name").value.trim();
    if (!name) {
      toast("Enter the stack name", "error");
      return;
    }
    if (stackActionInProgress) return;
    stackActionInProgress = true;
    $("#btn-save-stack").disabled = true;
    $("#btn-apply").disabled = true;
    try {
      const request = {
        name,
        content: editor.getValue(),
        env_content: envEditor.getValue(),
      };
      const saved = currentStack
        ? await api("PUT", "/api/stacks/" + encodeURIComponent(name), request)
        : await api("POST", "/api/stacks", request);
      currentStack = name;
      setStackPath(saved.path);
      const editHash = "#/edit/" + encodeURIComponent(name);
      if (location.hash !== editHash) location.hash = editHash;
      toast("Stack saved without running");
    } catch (e) {
      toast(e.message, "error");
    } finally {
      stackActionInProgress = false;
      $("#btn-save-stack").disabled = false;
      $("#btn-apply").disabled = false;
    }
  }

  async function applyStack() {
    const name = currentStack || $("#stack-name").value.trim();
    if (!name) {
      toast("Enter the stack name", "error");
      return;
    }
    if (stackActionInProgress) return;
    stackActionInProgress = true;
    const content = editor.getValue();
    const envContent = envEditor.getValue();
    $("#btn-save-stack").disabled = true;
    $("#btn-apply").disabled = true;
    openTerminalModal("Terminal — apply " + name);
    termLine("system", "$ apply " + name);
    try {
      const saved = currentStack
        ? await api("PUT", "/api/stacks/" + encodeURIComponent(name), { name, content, env_content: envContent })
        : await api("POST", "/api/stacks", { name, content, env_content: envContent });
      currentStack = name;
      setStackPath(saved.path);
      const editHash = "#/edit/" + encodeURIComponent(name);
      if (location.hash !== editHash) {
        preserveTerminalOnNextRoute = true;
        location.hash = editHash;
      }
      termLine("system", "compose gravado e validado. subindo stack...");
      await api("POST", "/api/stacks/" + encodeURIComponent(name) + "/up");
      startPolling(name);
    } catch (e) {
      termLine("stderr", "error: " + e.message);
      toast(e.message, "error");
    } finally {
      stackActionInProgress = false;
      $("#btn-save-stack").disabled = false;
      $("#btn-apply").disabled = false;
    }
  }

  function setStatusToggle(active) {
    $("#status-checkbox").checked = active;
    const label = $("#status-label");
    label.textContent = active ? "Active" : "Inactive";
    label.className = "toggle-label " + (active ? "active" : "inactive");
  }

  async function toggleStatus() {
    if (!currentStack) return;
    const active = $("#status-checkbox").checked;
    try {
      await api("PUT", "/api/stacks/" + encodeURIComponent(currentStack) + "/status", { active });
      setStatusToggle(active);
      toast(active ? "Stack activated" : "Stack deactivated: deploys will only update the image");
    } catch (e) {
      $("#status-checkbox").checked = !active; // reverte em caso de erro
      toast(e.message, "error");
    }
  }

  async function renameStack() {
    if (!currentStack) return;
    const newName = prompt(
      "New name for the stack:\n\n(the stack must be stopped — use Down first if it is running)",
      currentStack
    );
    if (!newName || newName.trim() === "" || newName.trim() === currentStack) return;
    try {
      await api("POST", "/api/stacks/" + encodeURIComponent(currentStack) + "/rename", {
        new_name: newName.trim(),
      });
      toast("Stack renamed to " + newName.trim());
      currentStack = newName.trim();
      location.hash = "#/edit/" + encodeURIComponent(currentStack);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function downStack() {
    if (!currentStack) return;
    if (!confirm('Bring down the stack "' + currentStack + '"? (docker compose down)')) return;
    openTerminalModal("Terminal — down " + currentStack);
    try {
      await api("POST", "/api/stacks/" + encodeURIComponent(currentStack) + "/down");
      startPolling(currentStack);
    } catch (e) {
      termLine("stderr", "error: " + e.message);
      toast(e.message, "error");
    }
  }

  async function recreateStack() {
    if (!currentStack) return;
    if (!confirm('Force recreation of the stack "' + currentStack + '"?\n\nThe containers will be brought down and recreated from scratch.')) return;
    openTerminalModal("Terminal — recriar " + currentStack);
    try {
      await api("POST", "/api/stacks/" + encodeURIComponent(currentStack) + "/recreate");
      startPolling(currentStack);
    } catch (e) {
      termLine("stderr", "error: " + e.message);
      toast(e.message, "error");
    }
  }

  // ---------- terminal ----------
  function openTerminalModal(title) {
    logOffset = 0;
    $("#terminal").innerHTML = "";
    $("#terminal-modal-title").textContent = title;
    $("#terminal-modal").classList.remove("hidden");
  }

  function closeTerminalModal() {
    stopPolling();
    $("#terminal-modal").classList.add("hidden");
  }

  function termLine(stream, line, time) {
    const term = $("#terminal");
    const div = document.createElement("div");
    div.className = "t-" + stream;
    const ts = time ? new Date(time).toLocaleTimeString("pt-BR") : new Date().toLocaleTimeString("pt-BR");
    div.innerHTML = '<span class="t-time">' + ts + "</span>" + esc(line);
    term.appendChild(div);
    term.scrollTop = term.scrollHeight;
  }

  function startPolling(name) {
    stopPolling();
    pollTimer = setInterval(() => pollLogs(name), 1000);
    pollLogs(name);
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  async function pollLogs(name) {
    try {
      const data = await api("GET", "/api/stacks/" + encodeURIComponent(name) + "/logs?offset=" + logOffset);
      data.logs.forEach((l) => termLine(l.stream, l.line, l.time));
      logOffset = data.next;
      if (!data.status.running && data.logs.length === 0 && data.status.exit_code === -1) {
        stopPolling();
      } else if (!data.status.running) {
        stopPolling();
      }
    } catch (e) {
      stopPolling();
    }
  }

  // ---------- registries ----------
  async function loadRegistriesView() {
    showView("registries");
    try {
      const regs = await api("GET", "/api/registries");
      renderRegistries(regs);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  function renderRegistries(regs) {
    const body = $("#registries-body");
    body.innerHTML = regs
      .map(
        (r) =>
          '<tr><td>' + esc(r.host) + "</td><td>" + esc(r.username) +
          "</td><td>" + esc(new Date(r.updated_at).toLocaleString("pt-BR")) +
          '</td><td><button class="btn btn-sm btn-danger" data-host="' + esc(r.host) + '">Remove</button></td></tr>'
      )
      .join("");
    $("#registries-empty").classList.toggle("hidden", regs.length > 0);
    body.querySelectorAll("button[data-host]").forEach((b) =>
      b.addEventListener("click", () => deleteRegistry(b.getAttribute("data-host")))
    );
  }

  async function saveRegistry(ev) {
    ev.preventDefault();
    const host = $("#registry-host").value.trim();
    const username = $("#registry-username").value.trim();
    const password = $("#registry-password").value;
    const btn = $("#registry-form button[type=submit]");
    btn.disabled = true;
    try {
      await api("POST", "/api/registries", { host, username, password });
      $("#registry-password").value = "";
      toast("Registry authenticated");
      renderRegistries(await api("GET", "/api/registries"));
    } catch (e) {
      toast(e.message, "error");
    } finally {
      btn.disabled = false;
    }
  }

  async function deleteRegistry(host) {
    if (!confirm('Remove the credentials for "' + host + '"?')) return;
    try {
      await api("DELETE", "/api/registries/" + encodeURIComponent(host));
      toast("Registry removed");
      renderRegistries(await api("GET", "/api/registries"));
    } catch (e) {
      toast(e.message, "error");
    }
  }

  // ---------- containers ----------
  let containersTimer = null;
  let containersPolling = false; // true enquanto a view de containers está ativa
  let containersFilter = "running"; // padrão: apenas em execução
  let containersLoaded = false; // controla o loading da primeira carga

  function startContainersPolling() {
    stopContainersPolling();
    containersPolling = true;
    containersLoaded = false;
    $("#containers-loading").classList.remove("hidden");
    $("#containers-table").classList.add("hidden");
    $("#containers-empty").classList.add("hidden");
    $("#containers-error").classList.add("hidden");
    loadContainers();
  }

  function stopContainersPolling() {
    containersPolling = false;
    if (containersTimer) {
      clearTimeout(containersTimer);
      containersTimer = null;
    }
  }

  function fmtBytes(b) {
    if (!b) return "0 B";
    const units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let i = 0;
    while (b >= 1024 && i < units.length - 1) { b /= 1024; i++; }
    return b.toFixed(i === 0 ? 0 : 1) + " " + units[i];
  }

  function metricCell(perc, text) {
    const cls = perc >= 90 ? "crit" : perc >= 70 ? "warn" : "";
    return '<div class="metric">' + text +
      '</div><div class="metric-bar ' + cls + '"><div style="width:' + Math.min(perc, 100).toFixed(1) + '%"></div></div>';
  }

  async function loadContainers() {
    // agenda o próximo ciclo somente após esta carga terminar: com setInterval,
    // uma resposta lenta (docker stats demora segundos) empilhava requests
    try {
      const all = await api("GET", "/api/containers");
      const containers = containersFilter === "running"
        ? all.filter((c) => c.state === "running")
        : all;
      const body = $("#containers-body");
      if (!containersLoaded) {
        containersLoaded = true;
        $("#containers-loading").classList.add("hidden");
        $("#containers-table").classList.remove("hidden");
      }
      $("#containers-error").classList.add("hidden");
      $("#containers-empty").textContent = containersFilter === "running"
        ? "No running containers."
        : "No containers found.";
      $("#containers-empty").classList.toggle("hidden", containers.length > 0);
      body.innerHTML = containers.map((c) => {
        const running = c.state === "running";
        const stateCls = running ? "state-running" : c.state === "exited" ? "state-exited" : "state-other";
        const cpu = running ? metricCell(c.cpu_perc, c.cpu_perc.toFixed(1) + "%") : '<span class="metric">—</span>';
        const mem = running
          ? metricCell(c.mem_perc, fmtBytes(c.mem_used) + " / " + fmtBytes(c.mem_limit))
          : '<span class="metric">—</span>';
        return "<tr>" +
          "<td><strong>" + esc(c.name) + "</strong>" + (c.project ? '<br><span class="metric">' + esc(c.project) + "</span>" : "") + "</td>" +
          '<td><span class="metric">' + esc(c.image) + "</span></td>" +
          '<td><span class="state-badge ' + stateCls + '">' + esc(c.state) + "</span><br>" +
          '<span class="metric">' + esc(c.status) + "</span></td>" +
          "<td>" + cpu + "</td>" +
          "<td>" + mem + "</td>" +
          '<td class="row-actions">' +
          '<button class="btn btn-sm" data-action="logs" data-id="' + esc(c.id) + '" data-name="' + esc(c.name) + '">Logs</button> ' +
          '<button class="btn btn-sm" data-action="restart" data-id="' + esc(c.id) + '"' + (running ? "" : " disabled") + ">↻ Reiniciar</button>" +
          "</td></tr>";
      }).join("");
      body.querySelectorAll("button[data-action]").forEach((b) =>
        b.addEventListener("click", () => {
          if (b.getAttribute("data-action") === "logs") {
            openLogsModal(b.getAttribute("data-id"), b.getAttribute("data-name"));
          } else {
            restartContainer(b.getAttribute("data-id"), b);
          }
        })
      );
    } catch (e) {
      // erro persistente (ex.: sem acesso ao socket do docker): encerra o
      // loading e mostra a causa em vez de girar para sempre
      if (!containersLoaded) {
        containersLoaded = true;
        $("#containers-loading").classList.add("hidden");
        $("#containers-table").classList.add("hidden");
      }
      const errEl = $("#containers-error");
      errEl.textContent = "Failed to list containers: " + e.message;
      errEl.classList.remove("hidden");
    } finally {
      // próximo ciclo só é agendado depois desta carga terminar e apenas se a
      // view ainda estiver ativa — nunca empilha requests pendentes
      if (containersPolling) {
        containersTimer = setTimeout(loadContainers, 2000);
      }
    }
  }

  async function restartContainer(id, btn) {
    btn.disabled = true;
    try {
      await api("POST", "/api/containers/" + encodeURIComponent(id) + "/restart");
      toast("Container restarted");
      setTimeout(loadContainers, 1500);
    } catch (e) {
      toast(e.message, "error");
      btn.disabled = false;
    }
  }

  // ---------- volumes ----------
  async function loadVolumes() {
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

  // ---------- disco do host ----------
  async function loadDiskUsage() {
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

  let logsSource = null;
  let logsReconnect = null;

  function closeLogsModal() {
    if (logsReconnect) {
      clearTimeout(logsReconnect.timer);
      logsReconnect.closed = true;
      logsReconnect = null;
    }
    if (logsSource) {
      logsSource.close();
      logsSource = null;
    }
    $("#logs-modal").classList.add("hidden");
  }

  function openLogsModal(id, name) {
    closeLogsModal();
    $("#logs-modal-title").textContent = "Logs — " + name;
    const term = $("#container-logs");
    term.innerHTML = '<div class="terminal-empty">connecting...</div>';
    $("#logs-modal").classList.remove("hidden");

    // streaming em tempo real via SSE (docker logs -f), com reconexão
    // automática quando a transmissão cai no meio do acompanhamento;
    // começa pelas últimas linhas em vez de despejar o backlog inteiro
    const url = "/api/containers/" + encodeURIComponent(id) + "/logs?follow=1&tail=100";
    const session = { closed: false, timer: null, attempts: 0 };
    logsReconnect = session;
    let first = true;
    let pendingChunks = [];
    let renderScheduled = false;
    const currentLines = { stdout: null, stderr: null };
    // estado do início de cada linha em construção: o timestamp do docker
    // pode chegar fatiado entre chunks, então acumulamos até reconhecê-lo
    const lineState = { stdout: null, stderr: null };
    const tsPattern = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z)\s/;
    const tsMaxLen = 32;

    function appendToLine(output, line, text) {
      let state = lineState[output];
      if (!state) {
        state = { pending: "", done: false };
        lineState[output] = state;
      }
      if (state.done) {
        line.appendChild(document.createTextNode(text));
        return;
      }
      state.pending += text;
      const match = tsPattern.exec(state.pending);
      if (match) {
        const span = document.createElement("span");
        span.className = "t-ts";
        span.textContent = match[1];
        line.appendChild(span);
        const rest = state.pending.slice(match[0].length);
        if (rest) line.appendChild(document.createTextNode(rest));
        state.pending = "";
        state.done = true;
        return;
      }
      // ainda pode ser um timestamp incompleto; se já passou do tamanho
      // máximo possível, não é timestamp e liberamos o texto
      if (state.pending.length > tsMaxLen) {
        line.appendChild(document.createTextNode(state.pending));
        state.pending = "";
        state.done = true;
      }
    }

    function flushPending(output, line) {
      const state = lineState[output];
      if (state && !state.done && state.pending) {
        line.appendChild(document.createTextNode(state.pending));
        state.pending = "";
        state.done = true;
      }
    }

    function renderPendingChunks() {
      renderScheduled = false;
      if (session.closed) {
        pendingChunks = [];
        return;
      }
      if (pendingChunks.length === 0) return;
      if (first) {
        term.replaceChildren();
        first = false;
      }
      const fragment = document.createDocumentFragment();
      pendingChunks.forEach(({ stream, chunk }) => {
        const output = stream === "stderr" ? "stderr" : "stdout";
        const parts = chunk.split("\n");
        parts.forEach((part, index) => {
          const endsLine = index < parts.length - 1;
          let line = currentLines[output];
          if (!line && (part.length > 0 || endsLine)) {
            line = document.createElement("div");
            line.className = "t-" + output;
            fragment.appendChild(line);
            currentLines[output] = line;
            lineState[output] = null;
          }
          if (line && part.length > 0) {
            appendToLine(output, line, part);
          }
          if (endsLine) {
            if (line) flushPending(output, line);
            currentLines[output] = null;
            lineState[output] = null;
          }
        });
      });
      pendingChunks = [];
      term.appendChild(fragment);
      while (term.childElementCount > 1000) {
        const firstChild = term.firstElementChild;
        if (currentLines.stdout === firstChild) currentLines.stdout = null;
        if (currentLines.stderr === firstChild) currentLines.stderr = null;
        firstChild.remove();
      }
      if ($("#logs-autoscroll").checked) {
        term.scrollTop = term.scrollHeight;
      }
    }

    function showStreamStatus(message) {
      renderPendingChunks();
      if (first) {
        term.replaceChildren();
        first = false;
      }
      const status = document.createElement("div");
      status.className = "terminal-empty";
      status.textContent = message;
      term.appendChild(status);
      if ($("#logs-autoscroll").checked) {
        term.scrollTop = term.scrollHeight;
      }
    }

    function connect() {
      if (session.closed) return;
      const source = new EventSource(url);
      logsSource = source;

      source.onopen = () => {
        if (session.closed || logsSource !== source) return;
        session.attempts = 0;
        if (first) {
          term.innerHTML = '<div class="terminal-empty">waiting for logs...</div>';
        }
      };

      source.onmessage = (ev) => {
        let chunk;
        try {
          const data = JSON.parse(ev.data);
          chunk = { stream: data.stream, chunk: data.chunk };
        } catch (e) {
          chunk = { stream: "stdout", chunk: ev.data };
        }
        if (typeof chunk.chunk !== "string") return;
        pendingChunks.push(chunk);
        if (!renderScheduled) {
          renderScheduled = true;
          requestAnimationFrame(renderPendingChunks);
        }
      };

      source.addEventListener("log-error", (ev) => {
        if (session.closed || logsSource !== source) return;
        let message = "Could not follow the logs.";
        try {
          message = JSON.parse(ev.data).message || message;
        } catch (e) { /* usa a mensagem padrão */ }
        showStreamStatus(message);
        source.close();
        if (logsSource === source) logsSource = null;
      });

      source.onerror = () => {
        if (session.closed || logsSource !== source) return;
        source.close();
        logsSource = null;
        if (first) {
          showStreamStatus("Could not load the logs. Try opening them again.");
          return;
        }
        // queda no meio da transmissão: reconecta sozinho com backoff
        session.attempts += 1;
        const delay = Math.min(1000 * session.attempts, 5000);
        showStreamStatus("Stream interrupted. Reconnecting...");
        session.timer = setTimeout(connect, delay);
      };
    }

    connect();
  }

  // ---------- cron / schedules ----------
  let editingJobId = null;

  async function loadJobs() {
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

  async function openJobModal(id) {
    editingJobId = id || null;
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

  function setJobEnabled(enabled) {
    $("#job-enabled").checked = enabled;
    const label = $("#job-enabled-label");
    label.textContent = enabled ? "Active" : "Inactive";
    label.className = "toggle-label " + (enabled ? "active" : "inactive");
  }

  function closeJobModal() {
    $("#job-modal").classList.add("hidden");
    editingJobId = null;
  }

  async function saveJob(ev) {
    ev.preventDefault();
    const payload = {
      name: $("#job-name").value.trim(),
      schedule: $("#job-schedule").value.trim(),
      command: $("#job-command").value,
      timeout_seconds: parseInt($("#job-timeout").value, 10),
      enabled: $("#job-enabled").checked,
    };
    try {
      if (editingJobId) {
        await api("PUT", "/api/cron/" + encodeURIComponent(editingJobId), payload);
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

  async function deleteJob(id, name) {
    if (!confirm('Delete the schedule "' + name + '"?')) return;
    try {
      await api("DELETE", "/api/cron/" + encodeURIComponent(id));
      toast("Schedule deleted");
      loadJobs();
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function runJobNow(id) {
    try {
      await api("POST", "/api/cron/" + encodeURIComponent(id) + "/run");
      toast("Run started");
      setTimeout(loadJobs, 1500);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function openRunsModal(id, name) {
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

  function closeRunsModal() {
    $("#runs-modal").classList.add("hidden");
  }

  // ---------- tokens ----------
  async function loadTokensView() {
    showView("tokens");
    try {
      const stacks = await api("GET", "/api/stacks");
      const sel = $("#token-stack");
      sel.innerHTML = stacks.map((s) => '<option value="' + esc(s.name) + '">' + esc(s.name) + "</option>").join("");
      await refreshTokensTable(stacks);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function refreshTokensTable(stacks) {
    const body = $("#tokens-body");
    const rows = [];
    for (const s of stacks) {
      const tokens = await api("GET", "/api/stacks/" + encodeURIComponent(s.name) + "/tokens");
      tokens.forEach((t) =>
        rows.push(
          '<tr><td>' + esc(t.stack) + "</td><td>" + esc(new Date(t.created_at).toLocaleString("en-US")) +
          '</td><td><button class="btn btn-sm btn-danger" data-id="' + esc(t.id) + '" data-stack="' + esc(t.stack) + '">Revoke</button></td></tr>'
        )
      );
    }
    body.innerHTML = rows.join("");
    $("#tokens-empty").classList.toggle("hidden", rows.length > 0);
    body.querySelectorAll("button").forEach((b) =>
      b.addEventListener("click", () => revokeToken(b.getAttribute("data-stack"), b.getAttribute("data-id")))
    );
  }

  async function createToken() {
    const name = $("#token-stack").value;
    if (!name) {
      toast("Create a stack first", "error");
      return;
    }
    try {
      const t = await api("POST", "/api/stacks/" + encodeURIComponent(name) + "/tokens");
      $("#new-token-box").classList.remove("hidden");
      $("#new-token-value").textContent = t.token;
      const stacks = await api("GET", "/api/stacks");
      await refreshTokensTable(stacks);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  async function revokeToken(stackName, id) {
    if (!confirm("Revoke this token?")) return;
    try {
      await api("DELETE", "/api/stacks/" + encodeURIComponent(stackName) + "/tokens/" + encodeURIComponent(id));
      toast("Token revoked");
      const stacks = await api("GET", "/api/stacks");
      await refreshTokensTable(stacks);
    } catch (e) {
      toast(e.message, "error");
    }
  }

  // ---------- eventos ----------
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
  $("#containers-filter").querySelectorAll(".filter-btn").forEach((b) =>
    b.addEventListener("click", () => {
      containersFilter = b.getAttribute("data-filter");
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
        setupRequired = status.setup_required === true;
      }
    } catch (e) { /* sem conexão */ }
    showLogin();
  })();
})();
